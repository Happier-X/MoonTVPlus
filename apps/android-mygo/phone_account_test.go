package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestSiteAuthorizationBoundary(t *testing.T) {
	for _, bad := range []string{"http://demo.example", "https://u@demo.example", "https://demo.example/path", "https://demo.example?next=xx", "https://demo.example#bad"} {
		if browserOrigin(bad) {
			t.Fatal(bad)
		}
	}
	c := newAPIClient("https://demo.example", "")
	c.http.Transport = updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"token":"abc","qrUrl":"https://other.example/qr-login?token=abc"}`))}, nil
	})
	if _, err := c.browserSession(t.Context(), func(string) error { t.Fatal("foreign handoff"); return nil }); err == nil {
		t.Fatal("accepted cross origin")
	}
	auth := url.PathEscape(`{"username":"示例","role":"user"}`)
	for _, cookie := range []string{auth, url.PathEscape(auth), "invalid"} {
		got, err := browserLoginStatus(&http.Response{StatusCode: 200, Header: http.Header{"Set-Cookie": {"auth=" + cookie + "; Path=/"}}, Body: io.NopCloser(strings.NewReader(`{"status":"confirmed"}`))})
		if cookie == "invalid" {
			if err == nil {
				t.Fatal("invalid auth")
			}
			continue
		}
		if err != nil || got.Auth.Username != "示例" || got.Token != auth {
			t.Fatal("unexpected login")
		}
	}
	u, _ := url.Parse("https://demo.example/warning")
	if !errors.Is(newHTTPSClient().CheckRedirect(&http.Request{URL: u}, nil), errSiteWarning) {
		t.Fatal("missed warning")
	}
}
func TestAdminScopeAndMerge(t *testing.T) {
	if canAssign("admin", "self", "admin", "other") || canAssign("admin", "self", "owner", "owner") || canAssign("user", "self", "user", "other") || !canAssign("admin", "self", "user", "other") || !canAssign("owner", "self", "admin", "other") {
		t.Fatal("permissions")
	}
	before := map[string]json.RawMessage{"SiteName": []byte(`"a"`)}
	current := map[string]json.RawMessage{"SiteName": []byte(`"a"`), "Unedited": []byte("true")}
	out, err := mergeSiteFields(before, current, map[string]any{"SiteName": "b"})
	if err != nil || string(out["Unedited"]) != "true" || string(out["SiteName"]) != `"b"` {
		t.Fatal(out)
	}
	if _, err := mergeSiteFields(before, current, map[string]any{"SiteName": "c"}); err == nil {
		t.Fatal("lost concurrent change")
	}
}
func TestPhoneDetailParsing(t *testing.T) {
	var v doubanInfo
	if err := json.Unmarshal([]byte(`{"rating":{"value":8.7,"count":500},"actors":[{"name":"演员甲"}],"aka":["别称"],"card_subtitle":"副标题","intro":"<p>介绍</p>"}`), &v); err != nil {
		t.Fatal(err)
	}
	labels := strings.Join(v.lines(), " ")
	for _, value := range []string{"8.7", "500", "演员甲", "副标题", "别称", "介绍"} {
		if !strings.Contains(labels, value) {
			t.Fatal(labels)
		}
	}
}

func TestSiteAuthorizationCancel(t *testing.T) {
	c := newAPIClient("https://demo.example", "")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	cancelled := false
	c.http.Transport = updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.URL.Host != "demo.example" {
			t.Fatal("foreign request")
		}
		body := `{"token":"abc","qrUrl":"https://demo.example/qr-login?token=abc"}`
		switch r.URL.Path {
		case "/api/auth/qr/create":
		case "/api/auth/qr/cancel":
			var msg struct{ Token string }
			cancelled = json.NewDecoder(r.Body).Decode(&msg) == nil && msg.Token == "abc" && r.Context().Err() == nil
			body = `{"ok":true}`
		default:
			t.Fatal(r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	_, err := c.browserSession(ctx, func(string) error { stop(); return nil })
	if !errors.Is(err, context.Canceled) || !cancelled {
		t.Fatal("challenge left open", err)
	}
}
