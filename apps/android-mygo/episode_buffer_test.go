package main

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestEpisodeRequestsOverlap(t *testing.T) {
	c := newAPIClient("https://site.example", "test")
	skip, detail := make(chan struct{}), make(chan struct{})
	c.http = &http.Client{Transport: updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/skipconfigs":
			close(skip)
			select {
			case <-detail:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return updateResponse(200, `{"enable":true,"intro_time":12}`), nil
		case "/api/source-detail":
			if r.URL.Query().Get("fresh") != "1" {
				t.Error("not fresh")
			}
			close(detail)
			select {
			case <-skip:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return updateResponse(200, `{"episodes":["https://cdn.example/movie.mp4"]}`), nil
		}
		t.Errorf("unexpected %s", r.URL.Path)
		return updateResponse(404, ""), nil
	})}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	d, err := c.episodeDetails(ctx, searchResult{Source: "a", ID: "1"}, 0, true)
	if err != nil || d.skip == nil || d.skip.Intro != 12 {
		t.Fatal(err, d.skip)
	}
}

func TestPreparedEpisodeOwnership(t *testing.T) {
	if nearEpisodeEnd(89, 100) || !nearEpisodeEnd(90, 100) || nearEpisodeEnd(0, 0) || nearEpisodeEnd(100, 100) {
		t.Fatal("threshold")
	}
	c := newAPIClient("https://site.example", "test")
	item := searchResult{Source: "src", ID: "id"}
	fake := new(platformPlayer)
	p := &preparedEpisode{client: c, detail: item, index: 1, player: fake, state: platformVideoState{Ready: true, Duration: time.Minute}, expires: time.Now().Add(time.Minute)}
	if p.matches(newAPIClient(c.base, "other"), item, 1) || p.matches(c, item, 0) || p.matches(c, searchResult{Source: "other", ID: "id"}, 1) {
		t.Fatal("crossed scope")
	}
	p.state.Error = "failed"
	if p.matches(c, item, 1) {
		t.Fatal("accepted broken player")
	}
	p.state.Error = ""
	ctx, cancel := context.WithCancel(t.Context())
	a := &app{api: c}
	tt := ui.NewTester(func() {
		b := episodeBuffer{view: ui.Current(), staged: ui.NewSignal(p), cancel: cancel, current: item, client: c}
		p.stop = func() {}
		b.handoff(a)
		if b.staged.Peek() != nil || ctx.Err() == nil {
			t.Fatal("old work still attached")
		}
	}, 390, 844)
	defer tt.Close()
	if a.takePrepared(item, 1) != p || p.player != fake || a.takePrepared(item, 1) != nil {
		t.Fatal("handoff must transfer the same instance once")
	}
}
