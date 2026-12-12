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
func TestPhoneTMDBEpisodes(t *testing.T) {
	for title, want := range map[string]int{"片名 第 2 季": 2, "剧名 Season 3": 3, "标题 S04": 4, "片名": 1, "第0部": 1} {
		if phoneSeason(title) != want {
			t.Fatal(title)
		}
	}
	c := newAPIClient("https://site.example", "")
	c.http.Transport = updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.RequestURI() != "/api/tmdb/episodes?id=42&season=3" {
			t.Fatal(r.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"episodes":[{"episode_number":3,"name":"三"},{"episode_number":1,"name":"一"},{"episode_number":4,"name":"四"},{"episode_number":2,"name":" "}]}`))}, nil
	})
	episodes, err := c.phoneSeasonEpisodes(t.Context(), 42, 3, 3)
	if err != nil || len(episodes) != 2 || episodes[0].Name != "一" || episodes[1].Number != 3 {
		t.Fatal(episodes, err)
	}
}

func TestAdminSiteOptions(t *testing.T) {
	groups := []adminGroup{{Name: "学生"}}
	seen := map[string]siteField{}
	for _, section := range siteSections(groups) {
		for _, f := range section.fields {
			if seen[f.key].key != "" {
				t.Fatal("duplicate", f.key)
			}
			seen[f.key] = f
			if f.kind == "select" && len(f.choices) < 2 {
				t.Fatal("empty options", f.key)
			}
		}
	}
	check := func(cfg map[string]any, wantError bool) {
		t.Helper()
		raw, _ := json.Marshal(cfg)
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		if err := validateSiteChanges(m, cfg, groups); (err != nil) != wantError {
			t.Fatal("validation", err)
		}
	}
	check(map[string]any{"EnableOIDCLogin": true}, true)
	check(map[string]any{"OIDCTokenEndpoint": "http://example.org/api"}, true)
	check(map[string]any{"OIDCTokenEndpoint": "https://example.org/api"}, false)
	check(map[string]any{"OIDCMinTrustLevel": 5}, true)
	check(map[string]any{"RegistrationRequireTurnstile": true, "TurnstileSiteKey": "public"}, true)
	check(map[string]any{"LoginRequireTurnstile": true, "TurnstileSiteKey": "public", "TurnstileSecretKey": "example"}, false)
	check(map[string]any{"RequireRegistrationInviteCode": true, "RegistrationInviteCode": " "}, true)
	for _, v := range []string{"学生", "过期", ""} {
		x, err := seen["DefaultUserTags"].parse(v)
		if err != nil {
			t.Fatal(err)
		}
		check(map[string]any{"DefaultUserTags": x}, v == "过期")
	}
	for _, key := range []string{"TurnstileSecretKey", "RegistrationInviteCode", "OIDCClientSecret", "TMDBApiKey", "DanmakuApiToken"} {
		if seen[key].kind != "secret" {
			t.Fatal("unmasked", key)
		}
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
