package main

// urlcheck.go 的用例。本轮只写不执行（本机没有 Go 工具链，也没有 go.sum），
// 由 QA/审核侧在装好 Go 1.27.x 的机器上跑 `go test ./...`。
//
// 覆盖点：
//  1. 站点地址：https 放行；http 与其它 scheme 拒绝且不改写；空值/非法输入有提示；
//     带 userinfo（地址里写了账号）的地址拒绝；没写 scheme 时补 https。
//  2. 播放直链：只放行 https；http 直链给明确提示；相对地址/其它 scheme 拒绝。
//  3. 不发请求：API 客户端对 http 站点在拨号前就返回错误（httptest 服务器一次都收不到）。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNormalizeSiteURL(t *testing.T) {
	ok := []struct {
		name string
		in   string
		want string
	}{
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
		{"http 站点拒绝", "http://tv.example.com", noticeSiteURLHTTP},
		{"http 带端口拒绝", "http://192.168.1.7:3000", noticeSiteURLHTTP},
		{"大写 HTTP 拒绝", "HTTP://tv.example.com", noticeSiteURLHTTP},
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
			// HTTPS-only 的核心：http 输入不得被改写成 https 后放行。
			if strings.HasPrefix(tc.in, "http://") || strings.HasPrefix(strings.ToLower(tc.in), "http://") {
				if strings.HasPrefix(got, "https://") {
					t.Fatalf("http 输入被静默改写成了 %q", got)
				}
			}
		})
	}
}

func TestPlaybackURLProblem(t *testing.T) {
	allowed := []string{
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
		{"http 直链", "http://cdn.example.com/a.m3u8", noticePlayHTTP},
		{"大写 HTTP 直链", "HTTP://cdn.example.com/a.m3u8", noticePlayHTTP},
		{"http 无主机", "http://", noticePlayHTTP},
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

// TestAPIClientRefusesPlainHTTP 直接证明「http 站点不发任何请求」：
// httptest 服务器是 http://127.0.0.1:port，客户端必须在拨号前返回错误。
func TestAPIClientRefusesPlainHTTP(t *testing.T) {
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer server.Close()

	client := newAPIClient(server.URL, "test-token")
	if _, err := client.search(context.Background(), "测试"); err == nil {
		t.Fatal("http 站点应当被拒绝，实际发出了请求")
	} else if !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("拒绝提示应说明 HTTPS，实际：%v", err)
	}

	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Fatalf("http 站点不应收到请求，实际收到 %d 次", got)
	}
}
