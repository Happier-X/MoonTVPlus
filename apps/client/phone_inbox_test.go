package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestBackgroundInboxBinding(t *testing.T) {
	for _, site := range []string{"http://site.example", "https://user@site.example", "https://site.example/?q=1", "https://site.example/#other", "https:///empty"} {
		if inboxBinding(newAPIClient(site, "session"), 0) != nil {
			t.Fatal("invalid endpoint")
		}
	}
	for _, token := range []string{"", "bad\nvalue", "bad\rvalue"} {
		if inboxBinding(newAPIClient("https://site.example", token), 0) != nil {
			t.Fatal("invalid token")
		}
	}
	session := "private-login-nonce"
	c := newAPIClient("https://site.example/path/", session)
	opt := inboxBinding(c, -1)
	target := "https://site.example/path/api/notifications"
	expected := fmt.Sprintf("%x", sha256.Sum256([]byte(target+"\n"+session)))
	b, _ := json.Marshal(opt)
	if opt["signature"] != expected || opt["count"] != 0 || opt["target"] != target || strings.Contains(string(b), session) {
		t.Fatal("background binding")
	}
	c.setToken("renewed")
	if inboxBinding(c, 1)["signature"] == expected || inboxBinding(newAPIClient("https://other.example", session), 0)["signature"] == expected {
		t.Fatal("binding reused")
	}
}

func TestDisabledScriptMetadata(t *testing.T) {
	c := newAPIClient("https://site.example", "")
	calls := 0
	c.http.Transport = updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || r.URL.Path != "/api/admin/source-script" {
			t.Fatal("unexpected request")
		}
		return updateResponse(200, `{"items":[{"id":"abc","key":"test","name":"甲","description":"旧说明","version":"v1","updatedAt":42,"enabled":false,"code":"mock opaque data"}]}`), nil
	})
	old := scriptSummary{ID: "abc", Key: "test", Name: "甲", Description: "旧说明", Version: "v1", UpdatedAt: 42}
	v, e := c.scriptMetadata(t.Context(), old, "乙", "新说明")
	if e != nil {
		t.Fatal(e)
	}
	body := v.(map[string]any)
	if body["key"] != "test" || body["name"] != "乙" || body["enabled"] != false || body["description"] != "新说明" || body["code"] != "mock opaque data" || body["action"] != "save" {
		t.Fatal("metadata mismatch")
	}
	current := old
	current.Enabled = true
	if _, err := c.scriptMetadata(t.Context(), current, "new", ""); err == nil || calls != 1 {
		t.Fatal("enabled script accepted")
	}
	current = old
	current.UpdatedAt++
	if _, err := c.scriptMetadata(t.Context(), current, "new", ""); err == nil || calls != 2 {
		t.Fatal("concurrent update")
	}
}
