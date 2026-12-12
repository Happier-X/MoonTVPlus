package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRoomRecoveryToken(t *testing.T) {
	var reply roomReply
	err := json.Unmarshal([]byte(`{"success":true,"room":{"id":"r","ownerToken":"test-secret","ownerId":"sid","currentState":{"type":"play","episode":4}},"members":[{"id":"sid","isOwner":true}]}`), &reply)
	if err != nil || reply.Room.CurrentState.Episode != 4 || len(reply.Members) != 1 {
		t.Fatal(err)
	}
	guest := roomSession{id: "r", user: "guest"}
	if guest.accept(false, "sid", reply) || strings.Contains(guest.join(), "ownerToken") {
		t.Fatal("guest took owner credential")
	}
	own := roomSession{user: "host", password: "word"}
	if !own.accept(true, "sid", reply) || !strings.Contains(own.join(), `"ownerToken":"test-secret"`) || !strings.Contains(own.join(), `"password":"word"`) {
		t.Fatal("rejoin credentials missing")
	}
	if !own.accept(false, "sid", reply) || own.accept(false, "other", reply) || own.token != "" {
		t.Fatal("wrong owner after reconnect")
	}
	m := changeMember(reply.Members, roomMember{ID: "new", IsOwner: true}, false)
	if len(m) != 1 || m[0].ID != "new" || len(changeMember(m, m[0], true)) != 0 {
		t.Fatal(m)
	}
}
func TestRoomLiveResolution(t *testing.T) {
	c := newAPIClient("https://test.example", "")
	hits := 0
	c.http.Transport = updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		hits++
		if r.URL.Host != "test.example" {
			t.Fatalf("followed peer URL %s", r.URL.Host)
		}
		var body string
		switch r.URL.RequestURI() {
		case "/api/live/sources":
			body = `{"data":[{"key":"test-tv"}]}`
		case "/api/live/channels?source=test-tv":
			body = `{"data":[{"id":"test-tv-1","url":"https://safe.example/tv.m3u8"}]}`
		case "/api/web-live/sources":
			body = `[{"key":"web","platform":"bilibili","roomId":"222"}]`
		case "/api/web-live/stream?platform=bilibili&roomId=222":
			body = `{"originalUrl":"https://safe.example/web.m3u8"}`
		default:
			t.Fatal(r.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	ctx := context.Background()
	tv := roomVideo{ChannelID: "test-tv-1", ChannelURL: "https://other.example/secret"}
	web := roomVideo{ChannelID: "web", ChannelURL: "bilibili:222"}
	for _, v := range []roomVideo{tv, web} {
		if _, err := c.resolveRoomLive(ctx, androidHomeConfig{}, v); err == nil || hits != 0 {
			t.Fatal("permission check missing")
		}
	}
	cfg := androidHomeConfig{CanWatchLive: true, CanWatchWebLive: true}
	for _, v := range []roomVideo{tv, web} {
		item, err := c.resolveRoomLive(ctx, cfg, v)
		if err != nil || !strings.HasPrefix(item.URL, "https://safe.example/") {
			t.Fatal(item, err)
		}
	}
	web.ChannelURL = "bilibili:223"
	if _, err := c.resolveRoomLive(ctx, cfg, web); err == nil {
		t.Fatal("unlisted channel")
	}
}
