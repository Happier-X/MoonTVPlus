package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestNormalizeSiteURL(t *testing.T) {
	ok := []struct {
		name string
		in   string
		want string
	}{
		{"HTTP 带端口", "HTTP://127.0.0.1:8080/", "http://127.0.0.1:8080"},
		{"https 根地址", "https://tv.example.com", "https://tv.example.com"},
		{"https 末尾斜杠", "https://tv.example.com/", "https://tv.example.com"},
		{"https 带端口", "https://tv.example.com:8443/", "https://tv.example.com:8443"},
		{"https 子路径", "https://example.com/moontv/", "https://example.com/moontv"},
		{"没写 scheme 按 https 补全", "tv.example.com", "https://tv.example.com"},
		{"没写 scheme 且保留端口", "tv.example.com:8443", "https://tv.example.com:8443"},
		{"大写 scheme", "HTTPS://tv.example.com", "https://tv.example.com"},
		{"去掉查询串与片段", "https://tv.example.com/?a=1#x", "https://tv.example.com"},
		{"两侧空白", "  https://tv.example.com  ", "https://tv.example.com"},
	}
	for _, tc := range ok {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeSiteURL(tc.in)
			if err != nil {
				t.Fatalf("normalizeSiteURL(%q) 返回错误：%v", tc.in, err)
			}
			if got != tc.want {
				t.Fatalf("normalizeSiteURL(%q) = %q，期望 %q", tc.in, got, tc.want)
			}
		})
	}

	bad := []struct {
		name     string
		in       string
		wantText string
	}{
		{"ftp 拒绝", "ftp://tv.example.com", noticeSiteURLScheme},
		{"javascript 拒绝", "javascript:alert(1)", noticeSiteURLScheme},
		{"空值", "   ", noticeSiteURLMissing},
		{"带账号的地址拒绝", "https://someone@tv.example.com", noticeSiteURLUserInfo},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeSiteURL(tc.in)
			if err == nil {
				t.Fatalf("normalizeSiteURL(%q) 应当被拒绝，实际返回 %q", tc.in, got)
			}
			if err.Error() != tc.wantText {
				t.Fatalf("normalizeSiteURL(%q) 提示为 %q，期望 %q", tc.in, err.Error(), tc.wantText)
			}
			if got != "" {
				t.Fatalf("被拒绝时不应返回地址，实际 %q", got)
			}

		})
	}
}

func TestPlaybackURLProblem(t *testing.T) {
	allowed := []string{
		"http://cdn.example.com/a.m3u8",
		"HTTP://cdn.example.com/a.ts",
		"https://cdn.example.com/a.m3u8",
		"https://cdn.example.com/a.m3u8?sign=abc&t=1",
		"https://cdn.example.com/video/sample.mp4",
		"  https://cdn.example.com/a.m3u8  ",
		"HTTPS://cdn.example.com/a.m3u8",
	}
	for _, raw := range allowed {
		if problem := playbackURLProblem(raw); problem != "" {
			t.Fatalf("playbackURLProblem(%q) 应为空（放行），实际 %q", raw, problem)
		}
		if !isAllowedPlaybackURL(raw) {
			t.Fatalf("isAllowedPlaybackURL(%q) 应为 true", raw)
		}
	}

	rejected := []struct {
		name     string
		in       string
		wantText string
	}{
		{"站内相对地址", "/vod/a.m3u8", noticePlayScheme},
		{"相对文件名", "a.m3u8", noticePlayScheme},
		{"rtmp 地址", "rtmp://cdn.example.com/live", noticePlayScheme},
		{"空地址", "", noticePlayMissing},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			if problem := playbackURLProblem(tc.in); problem != tc.wantText {
				t.Fatalf("playbackURLProblem(%q) = %q，期望 %q", tc.in, problem, tc.wantText)
			}
			if isAllowedPlaybackURL(tc.in) {
				t.Fatalf("isAllowedPlaybackURL(%q) 应为 false", tc.in)
			}
		})
	}
}

func TestAPIHTTPAndDowngrade(t *testing.T) {
	var hits atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Cookie") != "auth=test-token" {
			t.Error("configured HTTP origin did not receive its own cookie")
		}
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer plain.Close()

	if _, err := newAPIClient(plain.URL, "test-token").search(context.Background(), "测试"); err != nil {
		t.Fatal(err)
	}
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL, http.StatusTemporaryRedirect)
	}))
	defer secure.Close()
	client := newAPIClient(secure.URL, "test-token")
	client.http.Transport = secure.Client().Transport
	if _, err := client.search(context.Background(), "测试"); !errors.Is(err, errRedirectPlain) {
		t.Fatalf("unexpected redirect result: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("downgrade contacted the HTTP origin: %d requests", hits.Load())
	}
}
