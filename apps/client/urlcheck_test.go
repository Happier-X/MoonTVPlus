package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func enablePreviewLANHTTP(t *testing.T) {
	t.Helper()
	previous := previewLANHTTP
	previewLANHTTP = "1"
	t.Cleanup(func() { previewLANHTTP = previous })
}

func TestNormalizeSiteURL(t *testing.T) {
	enablePreviewLANHTTP(t)
	ok := []struct {
		name string
		in   string
		want string
	}{
		{"http 局域网", "http://192.168.1.7:3000/", "http://192.168.1.7:3000"},
		{"http IPv6 局域网", "http://[fd00::1]:3000/", "http://[fd00::1]:3000"},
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
		{"http 公网 IP 拒绝", "http://1.1.1.1:3000", noticeSiteURLHTTP},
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
	enablePreviewLANHTTP(t)
	allowed := []string{
		"http://10.0.2.2:38443/a.m3u8",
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

func TestAPIClientLANHTTPByChannel(t *testing.T) {
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer server.Close()

	client := newAPIClient(server.URL, "test-token")
	if _, err := client.search(context.Background(), "测试"); err == nil || atomic.LoadInt32(&hits) != 0 {
		t.Fatal("正式版请求了明文站点")
	}
	if isAllowedPlaybackURL(server.URL + "/video.mp4") {
		t.Fatal("正式版接受了明文播放地址")
	}
	enablePreviewLANHTTP(t)
	if _, err := client.search(context.Background(), "测试"); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("请求次数 = %d，期望 1", got)
	}
}
