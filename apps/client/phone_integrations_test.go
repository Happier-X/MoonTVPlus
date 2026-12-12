package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestPhoneIntegrationIsolation(t *testing.T) {
	var d adminSnapshot
	d.Role = "admin"
	d.Config.AIConfig = integration{"OpenAIApiKey": "fake-value", "OpenAIBaseURL": "https://example.test"}
	d.Config.EmailConfig = integration{"smtp": map[string]any{"user": "fake-value", "password": "fake-value", "host": "mail.example"}}
	d.Config.TelegramConfig = integration{"botToken": "fake-value", "webhookSecret": "fake-value"}
	for _, kind := range []string{"ai", "email", "telegram"} {
		for _, f := range integrationFields(kind) {
			if f.masked() && f.initial(d.service(kind)) != "" {
				t.Fatal("prefilled hidden field")
			}
		}
		other := d
		other.Role = "user"
		if _, err := servicePatch(d, other, kind, nil); err == nil {
			t.Fatal("role changed")
		}
	}
	for _, kind := range []string{"email", "telegram"} {
		body, err := servicePatch(d, d, kind, map[string]string{"enabled": "true"})
		if err != nil {
			t.Fatal(err)
		}
		cfg := body.(map[string]any)["config"].(integration)
		if kind == "email" && cfg.value("smtp.password") != "******" || kind == "telegram" && cfg.value("botToken") != "******" {
			t.Fatal("failed to mask")
		}
	}
	if d.Config.EmailConfig.value("smtp.password") != "fake-value" {
		t.Fatal("mutated snapshot")
	}
	if _, err := servicePatch(d, d, "ai", map[string]string{"OpenAIBaseURL": "https://changed.example"}); err == nil {
		t.Fatal("reused key on another endpoint")
	}
	patched, err := servicePatch(d, d, "ai", map[string]string{"Enabled": "true", "Temperature": "0.4", "EnableHomepageEntry": "true"})
	if err != nil || patched.(integration)["OpenAIApiKey"] != "fake-value" || patched.(integration)["Enabled"] != true {
		t.Fatal("AI merge")
	}
	changed := d
	changed.Config.AIConfig = integration{"Enabled": true}
	if _, err := servicePatch(d, changed, "ai", map[string]string{"Enabled": "false"}); err == nil {
		t.Fatal("lost update")
	}
	a := &app{api: newAPIClient("https://site.example", "")}
	tt := ui.NewTester(func() {
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() { a.advancedAdmin(d, a.task(), func() {}) })
		})
	}, 320, 700)
	defer tt.Close()
	if tt.HasText("数据迁移 · 站长") || !tt.HasText("来源脚本管理") || tt.Click("邮件配置") != nil {
		t.Fatal("admin sections")
	}
	tt.Advance(time.Second)
	for _, v := range tt.Texts() {
		if strings.Contains(v, "fake-value") {
			t.Fatal("secret displayed")
		}
	}
}

func TestPhoneMigrationBoundaries(t *testing.T) {
	c := newAPIClient("https://site.example", "fixture")
	var calls int
	c.http.Transport = updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		switch r.URL.Path {
		case "/api/admin/config":
			return updateResponse(200, `{"Role":"owner","Config":{"SiteConfig":{"SiteName":"test"}}}`), nil
		case "/api/admin/data_migration/export":
			resp := updateResponse(200, "mock-encrypted-data")
			resp.Header.Set("Content-Type", "application/octet-stream")
			return resp, nil
		case "/api/admin/data_migration/import":
			if r.ParseMultipartForm(4096) != nil || r.FormValue("password") != "demo" {
				t.Fatal("bad form")
			}
			f, _, err := r.FormFile("file")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			b, _ := io.ReadAll(f)
			if string(b) != "mock-encrypted-data" {
				t.Fatal("bad payload")
			}
			return updateResponse(200, `{"importedUsers":2}`), nil
		case "/api/admin/source-script":
			if r.Method != "GET" {
				t.Fatal("script execution requested")
			}
			return updateResponse(200, `{"items":[{"id":"one","name":"name","code":"should-never-reach-ui","enabled":true}]}`), nil
		}
		t.Fatal("unexpected path")
		return nil, nil
	})
	if _, err := c.migrationRequest(t.Context(), "admin", "export", "demo", nil, 0); err == nil || calls != 0 {
		t.Fatal("admin cannot migrate")
	}
	dir := t.TempDir()
	var tmp string
	dest := filepath.Join(dir, "saved.dat")
	result := c.exportBackup(t.Context(), "demo", dir, func(path, name string) (string, error) {
		tmp = path
		b, err := os.ReadFile(path)
		if err != nil || !strings.HasSuffix(name, ".dat") {
			t.Fatal("file")
		}
		return dest, os.WriteFile(dest, b, 0600)
	})
	if !strings.HasPrefix(result, "已保存") {
		t.Fatal(result)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("temporary export remains")
	}
	if result := c.importBackup(t.Context(), "demo", dest); !strings.Contains(result, "2 个用户") || calls != 4 {
		t.Fatal(result, calls)
	}
	cleanPickedBackup(dir, dest)
	if _, err := os.Stat(dest); err != nil {
		t.Fatal("original file removed")
	}
	list, err := c.scriptSummaries(t.Context())
	raw, _ := json.Marshal(list)
	if err != nil || len(list) != 1 || strings.Contains(string(raw), "should-never-reach-ui") {
		t.Fatal("metadata only")
	}
}
