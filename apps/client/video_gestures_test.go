package main

import (
	"github.com/egoist/mygo/ui"
	"testing"
	"time"
)

func TestPictureGestures(t *testing.T) {
	for _, scenario := range []string{"portrait", "fullscreen", "live", "member", "roomLive", "short"} {
		t.Run(scenario, func(t *testing.T) {
			full := scenario == "fullscreen"
			a := &app{fullscreen: ui.NewSignal(full)}
			state := ui.NewSignal(platformVideoState{Ready: true, Playing: true, Duration: 200 * time.Second})
			progress := ui.NewSignal(.4)
			taps, seeks, skips := 0, 0, 0
			boost := false
			var levels []string
			c := androidPlayback{boost: func(on bool) { boost = on }, level: func(name string, d float64) {
				levels = append(levels, name)
				if d < 0 || d > 1 {
					t.Errorf("level %v", d)
				}
			}}
			if scenario == "roomLive" {
				c.readOnly = true
			}
			if scenario == "member" {
				c.follow = ui.NewSignal(roomVideo{})
			}
			if scenario == "short" {
				c.short = true
				c.swipe = shortSwipe(1, 3, func(i int) { skips++ })
			}
			w, h := 390, 844
			if full {
				w, h = 844, 390
			}
			tt := ui.NewTester(func() {
				a.androidVideoControls(nil, c, scenario == "live" || c.readOnly, state, ui.NewSignal(""), progress, ui.NewSignal(true), ui.NewSignal(false), ui.NewSignal(0), nil, nil, func() { taps++ }, func(int) {}, func() { seeks++ }, 10, func(int64) {})
			}, float32(w), float32(h))
			defer tt.Close()
			tt.Advance(5 * time.Second)
			touch := func(phase ui.TouchPhase, x, y float32) {
				tt.Touch(1, phase, ui.Point{X: x, Y: y})
				tt.Advance(time.Millisecond)
			}
			down, move, up := ui.TouchBegan, ui.TouchMoved, ui.TouchEnded
			allowed := scenario != "member" && scenario != "live" && !c.readOnly
			touch(down, 100, 90)
			touch(move, 295, 91)
			if seeks != 0 || progress.Peek() != .4 {
				t.Fatal("premature seek")
			}
			if allowed && !full && !tt.HasText("02:10  (+50 秒)") {
				t.Fatal(tt.Texts())
			}
			touch(up, 295, 91)
			if allowed && seeks != 1 || !allowed && seeks != 0 {
				t.Fatalf("seeks %d", seeks)
			}
			base := progress.Peek()
			touch(down, 100, 90)
			touch(move, 250, 90)
			touch(ui.TouchCanceled, 250, 90)
			touch(down, 5, 90)
			touch(up, 250, 90)
			touch(down, 100, 90)
			tt.Touch(2, down, ui.Point{X: 155, Y: 95})
			touch(up, 250, 90)
			tt.Touch(2, up, ui.Point{X: 155, Y: 95})
			if progress.Peek() != base || seeks > 1 {
				t.Fatal("cancel/edge/multitouch committed")
			}
			for _, x := range []float32{80, float32(w - 80)} {
				touch(down, x, 110)
				touch(move, x+2, 30)
				touch(up, x+2, 30)
			}
			if scenario == "short" {
				if skips != 2 || len(levels) != 0 {
					t.Fatalf("swipe %d %v", skips, levels)
				}
			} else if len(levels) < 2 || levels[0] != "亮度" || levels[len(levels)-1] != "音量" {
				t.Fatal(levels)
			}
			touch(down, 120, 90)
			tt.Advance(1100 * time.Millisecond)
			if boost != allowed {
				t.Fatal("hold", boost)
			}
			touch(up, 120, 90)
			if boost {
				t.Fatal("release rate stuck")
			}
			touch(down, 120, 90)
			tt.Advance(1100 * time.Millisecond)
			touch(ui.TouchCanceled, 120, 90)
			if boost {
				t.Fatal("rate stuck")
			}
			touch(down, 120, 90)
			tt.Advance(1100 * time.Millisecond)
			tt.SetWindowActive(false)
			tt.Advance(time.Millisecond)
			if boost {
				t.Fatal("background rate stuck")
			}
			tt.SetWindowActive(true)
			for range 2 {
				touch(down, 160, 90)
				touch(up, 160, 90)
			}
			if ((scenario == "member" || c.readOnly) && taps != 0) || (scenario != "member" && !c.readOnly && taps != 1) {
				t.Fatalf("toggle %d", taps)
			}
		})
	}
}
