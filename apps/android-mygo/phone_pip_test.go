package main

import (
	"github.com/egoist/mygo/ui"
	"testing"
	"time"
)

func TestPhonePipOwnership(t *testing.T) {
	for _, full := range []bool{false, true} {
		a := &app{fullscreen: ui.NewSignal(full), pip: &phonePip{shown: ui.NewSignal(false), available: ui.NewSignal(false), failed: ui.NewSignal(false)}}
		if a.beginPip() != 0 {
			t.Fatal("unsupported")
		}
		a.pip.available.Set(true)
		key := a.beginPip()
		if key == 0 || !a.fullscreen.Peek() || !a.playbackActive() || a.beginPip() != 0 || a.showPipButton(androidPlayback{readOnly: true}) {
			t.Fatal("entry")
		}
		a.leavePip(key-1, true)
		if !a.inPip() {
			t.Fatal("stale event")
		}
		a.leavePip(key, false)
		if a.inPip() || a.fullscreen.Peek() != full || a.pip.stopped {
			t.Fatal("layout restore")
		}
		next := a.beginPip()
		a.leavePip(key, false)
		a.leavePip(next, true)
		if !a.pip.stopped || a.inPip() || a.fullscreen.Peek() != full {
			t.Fatal("dismiss")
		}
	}
}
func TestShortPreloadBudget(t *testing.T) {
	for _, tc := range []struct {
		sec, total, percent int
		ok                  bool
	}{{2, 3, 100, false}, {9, 15, 100, false}, {10, 15, 94, false}, {10, 15, 100, true}, {44, 60, 100, false}, {45, 60, 100, true}, {48, 60, -1, false}, {60, 60, 100, false}} {
		if preloadWindow(true, time.Duration(tc.sec)*time.Second, time.Duration(tc.total)*time.Second, tc.percent) != tc.ok {
			t.Fatal(tc)
		}
	}
	if preloadWindow(false, 45, 60, 100) {
		t.Fatal("VOD trigger changed")
	}
	c := newAPIClient("https://site.example", "")
	short := searchResult{short: true, Source: "s", ID: "a"}
	regular := short
	regular.short = false
	p := &preparedEpisode{client: c, detail: short, index: 2, player: new(platformPlayer), state: platformVideoState{Ready: true, Duration: time.Minute}, expires: time.Now().Add(time.Minute)}
	if p.matches(c, regular, 2) || !p.matches(c, short, 2) || p.matches(c, short, 1) {
		t.Fatal("short ownership")
	}
}
