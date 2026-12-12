package main

import "testing"

func TestWindowsMediaURL(t *testing.T) {
	const site = "https://tv.example/base"
	for _, tc := range []struct {
		address string
		allowed bool
	}{
		{"https://cdn.example/vod/episode.m3u8?ticket=sample", true},
		{"https://cdn.example/vod/episode.mp4", true},
		{"https://tv.example/base/api/proxy-m3u8?url=media", false},
		{"https://tv.example/base/api/proxy/vod/m3u8?url=media", false},
		{"https://user:password@cdn.example/episode.mp4", false},
		{"http://cdn.example/vod/episode.mp4", false},
	} {
		if allowed := platformMediaURLProblem(tc.address, site) == ""; allowed != tc.allowed {
			t.Errorf("platformMediaURLProblem(%q) allowed = %v, want %v", tc.address, allowed, tc.allowed)
		}
	}
}
