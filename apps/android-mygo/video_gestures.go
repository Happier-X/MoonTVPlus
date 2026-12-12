package main

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type videoMotion int

const (
	motionTap videoMotion = iota
	motionSeek
	motionLight
	motionVolume
	motionFast
	motionSkip
	motionBlocked
)

// Keep a single native call in flight. Each move is absolute relative to
// the start of its drag, so superseded intermediate moves can be dropped.
type levelChange struct {
	Owner, Drag uint64
	Kind        string
	Delta       float64
}

var levelOwner uint64 // UI thread

func videoLevels(view *ui.Context, feedback *ui.Signal[string]) (func(string, float64), func(), func()) {
	levelOwner++
	owner := levelOwner
	var drag, revision uint64
	var running, changed bool
	var pending *levelChange
	var flush func()
	flush = func() {
		if running || pending == nil {
			return
		}
		req, rev := *pending, revision
		pending = nil
		running = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			var value int
			err := mygo.Native(moonAndroidPlugin).Call(ctx, "videoLevel", req, &value)
			view.Post(func() {
				running = false
				if rev == revision && req.Kind != "" {
					if err != nil {
						feedback.Set(req.Kind + "不可用")
					} else {
						feedback.Set(fmt.Sprintf("%s  %d%%", req.Kind, value))
					}
				}
				flush()
			})
		}()
	}
	set := func(kind string, delta float64) {
		changed = true
		pending = &levelChange{owner, drag, kind, delta}
		flush()
	}
	end := func() { revision++; drag++ }
	restore := func() {
		end()
		if changed {
			set("", 0)
			changed = false
		}
	}
	return set, end, restore
}

// Only the uncovered picture receives these touches. Transport buttons
// and the slider are higher siblings with their own pointer handlers.
func (a *app) pictureGestures(frame, surface ui.Element, chrome androidPlayback, live bool,
	state *ui.Signal[platformVideoState], problem *ui.Signal[string], progress *ui.Signal[float64],
	playing func() bool, changing func() bool, single, double, seek func()) {
	view := ui.Current()
	feedback := ui.NewSignal("")
	setLevel, endLevel, restore := videoLevels(view, feedback)
	if chrome.level != nil {
		setLevel = chrome.level
	}
	var hold, tap, hide, releaseClick func()
	stop := func(timer *func()) {
		if *timer != nil {
			(*timer)()
			*timer = nil
		}
	}
	var last ui.Point
	var start, target float64
	mode := motionBlocked
	var suppressClick bool
	fingers := map[uint64]bool{}
	var id uint64
	var bounds ui.Rect
	resetMotion := func() {
		stop(&hold)
		if mode == motionFast {
			chrome.boost(false)
		}
		mode = motionBlocked
		endLevel()
		feedback.Set("")
	}
	cancel := func() {
		resetMotion()
		stop(&tap)
		stop(&hide)
		if chrome.swipe != nil {
			chrome.swipe(ui.Touch{Phase: ui.TouchCanceled, ID: id})
		}
	}
	active := view.WindowActive()
	blocked := func() bool {
		return !active.Get() || problem.Get() != "" || changing() || (chrome.picking != nil && chrome.picking.Get())
	}
	canSeek := func() bool {
		return !chrome.readOnly && chrome.follow == nil && canScrubVideo(live, state.Peek(), problem.Peek())
	}
	ui.Watch(func() bool { return a.fullscreen.Get() }, func(_, _ bool) { cancel() })
	ui.Effect(func() {
		if blocked() || (!playing() && mode == motionFast) {
			cancel()
		}
		if !active.Get() {
			restore()
			clear(fingers)
		}
	})
	if chrome.onBackground != nil {
		chrome.onBackground(func() { cancel(); restore(); clear(fingers) })
	}
	ui.OnCleanup(func() { cancel(); restore(); stop(&releaseClick) })
	// Touches starting on a transport button or slider go to the frame,
	// never to the picture sibling. A second finger there cancels a drag.
	frame.OnTouch(func(t ui.Touch) {
		if t.Phase == ui.TouchBegan {
			fingers[t.ID] = true
			cancel()
		} else if t.Phase >= ui.TouchEnded {
			delete(fingers, t.ID)
		}
	})
	surface.OnClick(func() {
		if !suppressClick && !blocked() {
			single()
		}
	})
	surface.OnTouch(func(t ui.Touch) {
		// Android emits both raw finger and synthetic pointer events.
		suppressClick = true
		stop(&releaseClick)
		if t.Phase == ui.TouchBegan {
			fingers[t.ID] = true
			bounds = surface.Bounds()
			if len(fingers) > 1 || blocked() || bounds.W <= 48 || bounds.H <= 0 || t.X < 24 || t.X > bounds.W-24 {
				cancel()
				return
			}
			id = t.ID
			mode = motionTap
			start = progress.Peek()
			stop(&hide)
			endLevel()
			feedback.Set("")
			if chrome.swipe != nil {
				chrome.swipe(t)
			}
			if canSeek() && playing() && chrome.boost != nil {
				hold = view.After(time.Second, func() {
					if mode == motionTap && canSeek() && playing() && !blocked() {
						stop(&tap)
						mode = motionFast
						chrome.boost(true)
						feedback.Set("快进  3×")
					}
				})
			}
			return
		}
		if t.Phase >= ui.TouchEnded {
			delete(fingers, t.ID)
			if len(fingers) == 0 {
				releaseClick = view.After(80*time.Millisecond, func() { suppressClick = false })
			}
		}
		if t.ID != id || mode == motionBlocked {
			return
		}
		if t.Phase == ui.TouchCanceled || blocked() {
			cancel()
			return
		}
		dx, dy := float64(t.X-t.StartX), float64(t.Y-t.StartY)
		x, y := math.Abs(dx), math.Abs(dy)
		if mode == motionFast && max(x, y) >= 12 {
			cancel()
			return
		}
		if mode == motionTap && max(x, y) >= 12 {
			stop(&hold)
			stop(&tap)
			switch {
			case x > 1.25*y && canSeek():
				mode = motionSeek
			case y > 1.25*x && chrome.swipe != nil:
				mode = motionSkip
			case y > 1.25*x:
				if t.StartX < bounds.W/2 {
					mode = motionLight
				} else {
					mode = motionVolume
				}
			default:
				cancel()
				return
			}
		}
		switch mode {
		case motionSeek:
			if !canSeek() {
				cancel()
				return
			}
			target = min(1, max(0, start+dx/float64(bounds.W)*.5))
			duration := float64(state.Peek().Duration)
			feedback.Set(fmt.Sprintf("%s  (%+.0f 秒)", clock(int64(target*duration/1e6)), (target-start)*duration/1e9))
		case motionLight, motionVolume:
			kind := "亮度"
			if mode == motionVolume {
				kind = "音量"
			}
			if feedback.Peek() == "" {
				feedback.Set(kind)
			}
			setLevel(kind, min(1, max(-1, -dy/float64(bounds.H))))
		}
		if t.Phase != ui.TouchEnded {
			return
		}
		action := mode
		if chrome.swipe != nil && action != motionSkip {
			chrome.swipe(ui.Touch{Phase: ui.TouchCanceled, ID: id})
		}
		stop(&hold)
		if action == motionFast {
			chrome.boost(false)
		}
		mode = motionBlocked
		hide = view.After(650*time.Millisecond, func() { feedback.Set(""); endLevel() })
		switch action {
		case motionTap:
			if tap != nil && math.Hypot(float64(t.X-last.X), float64(t.Y-last.Y)) < 40 {
				stop(&tap)
				if !chrome.readOnly && chrome.follow == nil && state.Peek().Ready {
					double()
				} else {
					single()
				}
			} else {
				stop(&tap)
				last = ui.Point{X: t.X, Y: t.Y}
				tap = view.After(280*time.Millisecond, func() { tap = nil; single() })
			}
		case motionSeek:
			if target != start {
				progress.Set(target)
				seek()
			}
		case motionSkip:
			chrome.swipe(t)
		case motionFast:
			feedback.Set("")
		}
	})
	ui.Show(func() bool { return feedback.Get() != "" }, func() {
		ui.Box().PassThrough(true).Style(videoOverlay, s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(feedback.Get).Style(s.TextColor(videoInk), s.FontWeight(s.Bold), s.FontSize(15), s.Background(s.RGBA(0, 0, 0, .72)), s.Radius(12), s.Padding(8, 14))
		})
	})
}
