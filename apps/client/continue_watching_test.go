package main

import (
	"net/http"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestContinueWatchingStatesAndResume(t *testing.T) {
	a := &app{router: ui.NewRouter("/")}
	result := ui.NewSignal[*pageResult[libraryEntry]](nil)
	retried := false
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			a.continueSection(result, func() { retried = true })
		})
	}, 420, 780)
	defer tester.Close()

	assertVisible := func(labels ...string) {
		t.Helper()
		tester.Advance(time.Second)
		for _, label := range append(labels, "继续观看", "观看历史") {
			if _, ok := tester.Find(label); !ok {
				t.Fatalf("missing %q, visible text: %v", label, tester.Texts())
			}
		}
	}
	assertVisible("正在读取观看记录…")
	result.Set(&pageResult[libraryEntry]{})
	assertVisible("暂无观看记录")
	result.Set(&pageResult[libraryEntry]{err: &apiError{Status: 503, Message: "暂不可用"}})
	assertVisible("重试")
	if err := tester.Click("重试"); err != nil || !retried {
		t.Fatalf("retry callback: %v, clicked=%v", err, retried)
	}
	result.Set(&pageResult[libraryEntry]{err: errSessionExpired})
	assertVisible("前往账号")
	if err := tester.Click("观看历史"); err != nil || a.router.Location() != "/history" {
		t.Fatalf("history link: %s, %v", a.router.Location(), err)
	}

	payload := `{
		"cms+old":{"title":"旧影片","index":1,"save_time":20},
		"cms+show/id":{"title":"近期剧集","index":3,"total_episodes":8,"play_time":83.5,"total_time":167,"save_time":30},
		"cms+null":null,"bad":{"title":"无影片键"},"live+1":{"origin":"live","save_time":40}
	}`
	client := newAPIClient("https://site.example", "test-token")
	client.http = &http.Client{Transport: updateRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.Path != playRecordsPath || req.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("unexpected history request: %s %s", req.Method, req.URL)
		}
		return updateResponse(http.StatusOK, payload), nil
	})}
	items, err := readLibrary(t.Context(), client, playRecordsPath)
	if err != nil || len(items) != 2 || items[0].ID != "show/id" || items[0].watchProgress() != 0.5 {
		t.Fatalf("unexpected history: %+v, %v", items, err)
	}
	result.Set(&pageResult[libraryEntry]{items: items})
	assertVisible("近期剧集", "第 3 集 / 8 集 · 01:23")
	if err := tester.Click("近期剧集"); err != nil || a.router.Location() != "/play/cms/show%2Fid/2?position=83" {
		t.Fatalf("resume link: %s, %v", a.router.Location(), err)
	}
}

func TestDirectLinkFromWebHistory(t *testing.T) {
	client := newAPIClient("https://site.example", "")
	detail, err := client.detail(t.Context(), "directplay", "4CWoMo83vssWGMjeSbzE8mZCBDgzDocJR9gK", true)
	if err != nil || len(detail.Episodes) != 1 || detail.Episodes[0] != "https://cdn.example/v.m3u8" {
		t.Fatalf("direct link: %+v, %v", detail, err)
	}
}
