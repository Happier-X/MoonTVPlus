package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestStreamSearchRenewsAndPublishes(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/search/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "auth=fresh" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("q") != "片名 + 年份" {
			t.Errorf("query: %q", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"type":"start"}`+"\n\n")
		fmt.Fprint(w, `data: {"type":"source_result","results":[{"id":"1","source":"a"}]}`+"\n\n")
		fmt.Fprint(w, `data: {"type":"source_result","results":[{"id":"2","source":"b"}]}`+"\n\n")
		fmt.Fprint(w, `data: {"type":"complete"}`+"\n\n")
	})
	mux.HandleFunc("POST /api/auth/refresh", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer expired" {
			t.Error("refresh did not use the existing token")
		}
		fmt.Fprint(w, `{"ok":true,"token":"fresh"}`)
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	client := newAPIClient(server.URL, "expired")
	client.http.Transport = server.Client().Transport
	var renewed string
	client.onRenew = func(token string) { renewed = token }
	var batches []string
	results, err := client.streamSearch(t.Context(), "片名 + 年份", func(items []searchResult) {
		batches = append(batches, items[0].ID)
	})
	if err != nil || len(results) != 2 || renewed != "fresh" || !reflect.DeepEqual(batches, []string{"1", "2"}) {
		t.Fatalf("results=%v batches=%v renewed=%q err=%v", results, batches, renewed, err)
	}
}

func TestAPIKeepsSessionOnSiteOrigin(t *testing.T) {
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("redirect forwarded site credentials to a different origin")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "auth=site-token" {
			t.Error("missing same-origin cookie")
		}
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer site.Close()
	client := newAPIClient(site.URL, "site-token")
	client.http.Transport = site.Client().Transport
	if _, err := client.do(t.Context(), http.MethodGet, "/api/server-config", nil); err != nil {
		t.Fatal(err)
	}
}
