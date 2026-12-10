package main

import (
	"strings"
	"testing"
)

func TestOfficialPlayerMediaURL(t *testing.T) {
	previous := previewLANHTTP
	previewLANHTTP = "1"
	t.Cleanup(func() { previewLANHTTP = previous })

	for _, tc := range []struct {
		url  string
		want string
	}{
		{"https://cdn.example/movie.m3u8?sign=value", ""},
		{" https://site.example/base/movie.mp4 ", ""},
		{"https://site.example/api/proxy-m3u8?url=media", ""},
		{"https://site.example/api/proxy/vod/m3u8?url=media", "VOD 代理"},
		{"https://site.example/base/api/proxy/vod/m3u8?url=media", "VOD 代理"},
		{"https://other.example/api/proxy/vod/m3u8?url=media", ""},
		{"http://192.168.1.2/movie.mp4", "HTTPS"},
		{"https://user:pass@site.example/movie.mp4", "没有有效"},
	} {
		t.Run(tc.url, func(t *testing.T) {
			got := mediaURLProblem(tc.url, "https://site.example/base")
			if (tc.want == "" && got != "") || (tc.want != "" && !strings.Contains(got, tc.want)) {
				t.Fatalf("mediaURLProblem = %q, want %q", got, tc.want)
			}
		})
	}
}
