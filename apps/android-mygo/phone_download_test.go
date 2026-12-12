package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPhoneMovieStorage(t *testing.T) {
	root := t.TempDir()
	m := phoneMovie{Source: "test", ID: "2", Episode: 0, Title: "电影"}
	ts := make([]byte, 188*2)
	ts[0] = 71
	ts[188] = 71
	fetch := func(ctx context.Context, raw string) (*http.Response, error) {
		req, _ := http.NewRequest("GET", raw, nil)
		data := ts
		switch raw {
		case "https://cdn.example/master":
			data = []byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=100\nvideo/stream")
		case "https://cdn.example/video/stream":
			data = []byte("#EXTM3U\n#EXTINF:2,\nfirst.ts?a=3\n/second.ts\n#EXT-X-ENDLIST")
		case "https://cdn.example/video/first.ts?a=3", "https://cdn.example/second.ts":
		default:
			t.Fatal(raw)
		}
		return &http.Response{Request: req, StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	}
	err := m.save(t.Context(), root, "https://cdn.example/master", fetch, func(int64) {})
	movies := phoneMovies(root)
	if err != nil || len(movies) != 1 || movies[0].Size != 752 {
		t.Fatal(err, movies)
	}
	stat, _ := os.Stat(filepath.Join(root, m.key()+".media"))
	if stat == nil || stat.Size() != 752 {
		t.Fatal(stat)
	}
	if err := m.save(t.Context(), root, "https://cdn.example/master", fetch, func(int64) {}); err == nil {
		t.Fatal("overwrote existing file")
	}
	m.Episode = 1
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := m.save(ctx, root, "https://cdn.example/master", fetch, func(int64) {}); err == nil {
		t.Fatal("ignored cancellation")
	}
	if entries, _ := os.ReadDir(root); len(entries) != 2 {
		t.Fatal(entries)
	}
}
func TestPhonePlaylistIsolation(t *testing.T) {
	u, _ := url.Parse("https://site.example/hls")
	for _, bad := range []string{"#EXT-X-KEY:METHOD=AES-128,URI=\"key\"\na.ts\n#EXT-X-ENDLIST", "http://cdn.example/x.ts\n#EXT-X-ENDLIST", "live.ts", "file:///x\n#EXT-X-ENDLIST", "#EXT-X-MAP:URI=\"init\"\nfile.ts\n#EXT-X-ENDLIST"} {
		if _, err := parseMoviePlaylist(u, strings.NewReader("#EXTM3U\n"+bad)); err == nil {
			t.Fatal(bad)
		}
	}
	v := phoneMovie{Source: "cms", ID: "x", Episode: 1, Server: true}
	site := "https://site.example"
	raw := v.serverURL(site)
	if _, err := v.serverPart(site, raw); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(raw, "site.", "other.", 1), strings.Replace(raw, "cms", "other", 1), strings.Replace(raw, "playlist.m3u8", "../file", 1), strings.Replace(raw, "local?", "abc?", 1)} {
		if _, err := v.serverPart(site, bad); err == nil {
			t.Fatal(bad)
		}
	}
}
