package main

import (
	"testing"
	"time"
)

func TestAndroidWatchEpisodePresentation(t *testing.T) {
	for _, detail := range []searchResult{
		{},
		{Source: "directplay", Episodes: []string{"url"}},
		{Source: "movie", Episodes: []string{"url"}},
	} {
		if label := androidWatchEpisode(&detail, 0); label != "" {
			t.Fatalf("single item label = %q", label)
		}
	}
	drama := searchResult{Episodes: []string{"a", "b"}, EpisodeTitles: []string{"开篇", "终篇"}}
	if label := androidWatchEpisode(&drama, 1); label != "终篇" {
		t.Fatalf("short drama label = %q", label)
	}
}

func TestAndroidSeekByClampsAndUsesDisplayedPosition(t *testing.T) {
	for _, tc := range []struct {
		progress float64
		jump     int64
		want     time.Duration
	}{
		{0.1, -15, 0}, {0.9, 15, 100 * time.Second}, {0.25, 10, 35 * time.Second},
	} {
		if got := androidSeekBy(tc.progress, 100*time.Second, tc.jump); got != tc.want {
			t.Errorf("seek %+v = %v", tc, got)
		}
	}
}
