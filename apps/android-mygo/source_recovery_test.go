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
	for _, want := range []string{"b", "c", "d"} {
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
		t.Fatal("exceeded the alternate limit")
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
	stall := androidPlaybackStall{since: now}
	stall.update(now.Add(time.Second), 12*time.Second)
	if stall.expired(now.Add(androidStallTimeout), true) {
		t.Fatal("position advancement must reset the timeout")
	}
	now = now.Add(2 * androidStallTimeout)
	if stall.expired(now, false) || stall.expired(now.Add(time.Second), true) {
		t.Fatal("background, pause, seek or a picker must reset the timeout")
	}
	if !stall.expired(now.Add(androidStallTimeout), true) {
		t.Fatal("foreground playback with no position change should time out")
	}
}
