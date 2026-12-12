package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPhoneLiveFavoriteAndPrecheck(t *testing.T) {
	ctx := context.Background()
	c := newAPIClient("https://site.example", "")
	source := liveItem{Key: "s-t", Name: "直播源", ProxyMode: "direct"}
	ch := liveItem{ID: "s-t-0", Name: "频道", URL: "https://cdn.example/play.m3u8?a=1&b=2"}
	calls := 0
	c.http.Transport = updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		body := "{}"
		switch r.URL.Path {
		case "/api/live/precheck":
			if r.URL.Query().Get("moontv-source") != source.Key || r.URL.Query().Get("url") != ch.URL {
				t.Fatal(r.URL)
			}
			body = `{"success":true,"type":"m3u8"}`
		case "/api/favorites":
			if r.Method == "POST" {
				var post struct {
					Key      string
					Favorite libraryEntry
				}
				if json.NewDecoder(r.Body).Decode(&post) != nil || post.Key != "live_s-t+live_s-t-0" || post.Favorite.Origin != "live" || post.Favorite.TotalEpisodes != 1 || post.Favorite.SourceName != source.Name {
					t.Fatal(post)
				}
			} else {
				body = `{"live_s-t+live_s-t-0":{"origin":"live"},"live_s-t+live_bad":{"origin":"live"}}`
			}
		default:
			t.Fatal(r.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if kind, err := c.precheckTV(ctx, source, ch); err != nil || kind != "direct" || calls != 0 {
		t.Fatal(kind, err)
	}
	source.ProxyMode = "full"
	if kind, err := c.precheckTV(ctx, source, ch); err != nil || kind != "m3u8" || calls != 1 {
		t.Fatal(kind, err)
	}
	d := channelFavorite(source, ch)
	if err := c.setFavorite(ctx, &d, false); err != nil {
		t.Fatal(err)
	}
	for _, allow := range []bool{true, false} {
		entries, err := readAccountLibrary(ctx, c, "/api/favorites", allow)
		if err != nil || allow && len(entries) != 1 || !allow && len(entries) != 0 {
			t.Fatal(entries, err)
		}
	}
}
