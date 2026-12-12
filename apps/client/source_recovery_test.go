package main

import (
	"encoding/json"
	"testing"
	"time"
)

func TestAndroidSourceCandidates(t *testing.T) {
	original := searchResult{Source: "original", ID: "1", Title: "Series", Year: "2026", DoubanID: 42}
	item := func(source string, weight float64, episodes ...string) searchResult {
		return searchResult{Source: source, ID: "1", Title: original.Title, Year: original.Year, Weight: weight, Episodes: episodes}
	}
	wrongYear := item("remake", 100, "one", "two")
	wrongYear.Year = "1990"
	wrongID := item("different-series", 100, "one", "two")
	wrongID.DoubanID = 99
	in := []searchResult{
		original, item("missing", 100, "one"), item("blank", 100, "one", " "),
		wrongYear, wrongID, item("weaker", 1, "one", "two"),
		item("script:lazy", 20), item("best", 30, "one", "two"), item("best", 30, "one", "two"),
	}
	got := androidSourceCandidates(original, 1, in)
	if len(got) != 3 || got[0].Source != "best" || got[1].Source != "script:lazy" || got[2].Source != "weaker" {
		t.Fatalf("unexpected candidates: %+v", got)
	}
	// A lazy result must still pass fresh detail validation before mounting.
	if hasPlaybackEpisode(got[1], 1) || hasPlaybackEpisode(item("script:lazy", 20, "one"), 1) {
		t.Fatal("a missing second episode must never resolve to the first")
	}
}

func TestAndroidRecoveryRetainsEpisodeAndPosition(t *testing.T) {
	r := androidSourceRecovery{index: 3, position: 54, tried: make(map[string]bool)}
	original := searchResult{Source: "original", ID: "1"}
	old := r.begin(original)
	r.observe(old, videoState{Ready: true, PositionMS: 76000, DurationMS: 100000})
	options := []searchResult{original, {Source: "b"}, {Source: "b"}, {Source: "c"}, {Source: "d"}, {Source: "e"}}
	for _, want := range []string{"b", "c", "d", "e"} {
		next, ok := r.next(options)
		if !ok || next.Source != want {
			t.Fatalf("got %q (%v), want %q", next.Source, ok, want)
		}
		current := r.begin(next)
		r.observe(old, videoState{Ready: true, PositionMS: 1000, DurationMS: 100000})
		r.observe(current, videoState{})
		if r.index != 3 || r.position != 76 {
			t.Fatalf("attempt changed episode or resume point: %+v", r)
		}
		old = current
	}
	if _, ok := r.next(options); ok {
		t.Fatal("repeated an exhausted source")
	}
	if _, ok := (&androidSourceRecovery{tried: map[string]bool{detailPath("b", ""): true}}).next(options[1:3]); ok {
		t.Fatal("exhausted candidates could repeat")
	}
}

func TestAndroidAutoSourcePreference(t *testing.T) {
	for _, tt := range []struct {
		settings string
		wantTry  bool
	}{
		{`{"auto_next":true}`, true},
		{`{"disable_auto_source":true}`, false},
	} {
		var prefs settings
		if err := json.Unmarshal([]byte(tt.settings), &prefs); err != nil {
			t.Fatal(err)
		}
		r := androidSourceRecovery{disabled: prefs.DisableAutoSource}
		if _, ok := r.next([]searchResult{{Source: "alternate"}}); ok != tt.wantTry {
			t.Fatalf("%s: attempted=%v", tt.settings, ok)
		}
	}
}

func TestAndroidStallRequiresContinuousPlaybackIntent(t *testing.T) {
	now := time.Now()
	for _, tt := range []struct {
		ready, started, seeking bool
		seconds                 int
	}{{false, false, false, 9}, {true, false, false, 6}, {true, true, false, 8}, {true, false, true, 8}} {
		stall := androidPlaybackStall{since: now, started: tt.started}
		limit := time.Duration(tt.seconds) * time.Second
		for _, elapsed := range []time.Duration{0, 3*time.Second - time.Millisecond, 3 * time.Second, limit - time.Millisecond, limit} {
			warm, reason := stall.check(now.Add(elapsed), tt.ready, tt.seeking, 0)
			if (reason != "") != (elapsed >= limit) || warm != (elapsed >= 3*time.Second && elapsed < limit) {
				t.Fatalf("%+v at %v: %v %s", tt, elapsed, warm, reason)
			}
		}
		stall.reset(now.Add(time.Hour), 0, -1)
		if warm, reason := stall.check(now.Add(time.Hour+time.Second), tt.ready, tt.seeking, -1); warm || reason != "" {
			t.Fatal("pause, picker or background counted as a stall")
		}
	}
	s := androidPlaybackStall{since: now}
	if !s.advance(now, time.Second) || s.advance(now.Add(5*time.Second), 0) || s.advance(now.Add(7*time.Second), time.Second) {
		t.Fatal("jitter counted as progress")
	}
	for i := 1; i <= 12; i++ {
		warm, reason := s.check(now.Add(time.Duration(i)*time.Second), true, false, i)
		if warm || (reason != "") != (i == 12) {
			t.Fatalf("buffer grace at %d: %v %s", i, warm, reason)
		}
	}
	if !s.advance(now.Add(13*time.Second), 2*time.Second) {
		t.Fatal("failed to recover")
	}
	if warm, reason := s.check(now.Add(14*time.Second), true, false, 12); warm || reason != "" {
		t.Fatal("recovery did not reset watchdog")
	}
}

func TestAndroidResumeGate(t *testing.T) {
	r := androidSourceRecovery{position: 76, generation: 2}
	r.observe(2, videoState{Ready: true, DurationMS: 120000})
	if r.position != 76 {
		t.Fatal("unconfirmed zero overwrote progress")
	}
	for _, position := range []time.Duration{0, 3 * time.Second, 30 * time.Second, 90 * time.Second} {
		if androidSeekLanded(position, 76*time.Second, true) {
			t.Fatal("accepted stale tick", position)
		}
	}
	if !androidSeekLanded(76*time.Second, 76*time.Second, true) || androidSeekLanded(0, time.Second, true) || !androidSeekLanded(0, 0, false) {
		t.Fatal("resume or explicit restart")
	}
}

func TestAndroidSeasonAndUnknownYear(t *testing.T) {
	a := searchResult{Title: "剧名 第二季", Year: "unknown", DoubanID: 123, Source: "a", ID: "1", routeEpisode: "第02集"}
	b := searchResult{Title: "剧名第二季", Year: "2025", DoubanID: 123, Source: "b", ID: "1"}
	if !sameAndroidTitle(a, b) || len(androidSourceCandidates(a, 1, []searchResult{b})) != 1 {
		t.Fatal("ordinary summary with no episodes must be resolved")
	}
	b.EpisodeTitles = []string{"1", "EP02"}
	if !sameEpisode(a, b, 1) {
		t.Fatal("episode formatting")
	}
	b.EpisodeTitles[1] = "第1集"
	if sameEpisode(a, b, 1) {
		t.Fatal("swapped episode")
	}
	b.Title = "剧名第一季"
	if sameAndroidTitle(a, b) {
		t.Fatal("different season")
	}
	b.Title = a.Title
	b.DoubanID = 0
	if sameAndroidTitle(a, b) {
		t.Fatal("unknown year by title alone")
	}
	a.DoubanID = 0
	if identifiable(historyIdentity(a, []searchResult{b})) {
		t.Fatal("unrelated metadata")
	}
	b.Source = a.Source
	if !identifiable(historyIdentity(a, []searchResult{b})) {
		t.Fatal("same source metadata")
	}
}
