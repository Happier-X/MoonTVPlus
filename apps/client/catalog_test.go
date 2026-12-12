package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestCatalogContracts(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/douban/categories", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if query.Get("kind") != "tv" || query.Get("category") != "show" || query.Get("type") != "show" {
			t.Errorf("unexpected recommendation query %v", query)
		}
		fmt.Fprint(w, `{"list":[{"title":"综艺","poster":"https://example.test/poster.jpg","rate":"8.9"}]}`)
	})
	mux.HandleFunc("GET /api/favorites", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") == "cms+1" {
			fmt.Fprint(w, "null")
			return
		}
		fmt.Fprint(w, `{"cms+2":{"title":"影片","index":3,"play_time":17,"save_time":10},"live+4":{"origin":"live"}}`)
	})
	mux.HandleFunc("GET /api/live/channels", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("source") != "tv&1" {
			t.Errorf("unexpected live source %q", r.URL.RawQuery)
		}
		fmt.Fprint(w, `{"success":true,"data":[{"name":"频道","url":"https://example.test/live.m3u8"}]}`)
	})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing bearer session")
		}
		mux.ServeHTTP(w, r)
	}))
	defer server.Close()
	client := newAPIClient(server.URL, "test-token")
	client.http = server.Client()

	ctx := t.Context()
	items, err := client.recommendations(ctx, "show")
	if err != nil || len(items) != 1 || items[0].Title != "综艺" {
		t.Fatalf("recommendations: %+v, %v", items, err)
	}
	saved, err := client.isFavorite(ctx, "cms+1")
	if err != nil || saved {
		t.Fatalf("null favorite: saved=%v, err=%v", saved, err)
	}
	entries, err := readLibrary(ctx, client, "/api/favorites")
	if err != nil || len(entries) != 1 || entries[0].Source != "cms" || entries[0].Index != 3 {
		t.Fatalf("library: %+v, %v", entries, err)
	}
	channels, err := client.liveItems(ctx, "tv&1")
	if err != nil || len(channels) != 1 || channels[0].Name != "频道" {
		t.Fatalf("channels: %+v, %v", channels, err)
	}
}

func TestVodURLPreservesStreamQuery(t *testing.T) {
	client := newAPIClient("https://moon.example", "")
	raw := "https://cdn.example/movie.m3u8?token=encoded%2Bvalue"
	detail := &searchResult{Source: "cms", ProxyMode: true, Episodes: []string{raw}}
	result, err := url.Parse(client.vodURL(detail, 0))
	if err != nil {
		t.Fatal(err)
	}
	if result.Host != "moon.example" || result.Path != "/api/proxy/vod/m3u8" ||
		result.Query().Get("url") != raw || result.Query().Get("source") != "cms" {
		t.Fatalf("unexpected proxy URL %s", result)
	}
	detail.Episodes[0] = "https://moon.example/api/proxy-m3u8?url=existing"
	if result := client.vodURL(detail, 0); result != detail.Episodes[0] {
		t.Fatalf("existing proxy was wrapped again: %s", result)
	}
}
