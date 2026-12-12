package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestScopedSearchLibraryAndPlayback(t *testing.T) {
	c := newAPIClient("https://site.example", "")
	c.scope = &sourceScope{}
	ctx := context.Background()
	hits := 0
	c.http.Transport = updateRoundTrip(func(req *http.Request) (*http.Response, error) {
		hits++
		body := ""
		q := req.URL.Query()
		switch req.URL.Path {
		case "/":
			if hits == 1 {
				body = "<html>missing</html>"
			} else {
				body = `<head><script>window.RUNTIME_CONFIG = {"SPECIAL_SOURCE_APIS":["s"]};</script></head>`
			}
		case "/api/favorites":
			body = `{"s+1":{"title":"s"},"n+2":{"title":"n"}}`
		case "/api/search":
			body = `{"results":[{"source":"s"},{"source":"n"}]}`
		case "/api/detail", "/api/source-detail":
			if q.Get("special") != "1" || q.Get("source") != "s" {
				t.Fatal(req.URL)
			}
			body = `{"source":"s","episodes":["https://example.test/video"]}`
		default:
			t.Fatal(req.URL)
		}
		cookie, err := req.Cookie("special_source")
		if (err == nil && cookie.Value == "1") != (q.Get("special") == "1") {
			t.Fatal("scope cookie mismatch")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if _, err := readLibrary(ctx, c, "/api/favorites"); err == nil {
		t.Fatal("missing source config must not expose records")
	}
	regular, err := readLibrary(ctx, c, "/api/favorites")
	if err != nil || len(regular) != 1 || regular[0].Source != "n" {
		t.Fatal(regular, err)
	}
	if _, err := c.searchScoped(ctx, "abc", true); !errors.Is(err, errSpecialDisabled) {
		t.Fatal(err)
	}
	if _, err := c.detail(ctx, "s", "1", true); !errors.Is(err, errSpecialDisabled) {
		t.Fatal(err)
	}
	c.scope.until.Store(time.Now().Add(time.Hour).Unix())
	for _, special := range []bool{true, false} {
		results, err := c.searchScoped(ctx, "abc", special)
		if err != nil || len(results) != 1 || (results[0].Source == "s") != special {
			t.Fatal(results, err)
		}
		entries, err := readScopedLibrary(ctx, c, "/api/favorites", false, special)
		if err != nil || len(entries) != 1 || (entries[0].Source == "s") != special {
			t.Fatal(entries, err)
		}
		if _, err := c.detail(ctx, "s", "1", special); err != nil {
			t.Fatal(err)
		}
	}
}
