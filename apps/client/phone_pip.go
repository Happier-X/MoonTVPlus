package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Activity ownership survives replacement of the player and the playback
// route. A late native result must never restore a different session's layout.
type phonePip struct {
	available, shown, failed *ui.Signal[bool]
	previousFull, stopped    bool
	key                      int
	ctx                      context.Context
}

var pipSequence int

func (a *app) bindPhonePip() {
	ctx, stop := context.WithCancel(context.Background())
	p := &phonePip{available: ui.NewSignal(false), shown: ui.NewSignal(false), failed: ui.NewSignal(false), ctx: ctx}
	a.pip = p
	plugin := mygo.Native(moonAndroidPlugin)
	off := plugin.On("pipExit", func(raw []byte) {
		var ev struct {
			Key     int
			Stopped bool
		}
		if json.Unmarshal(raw, &ev) == nil && a.pip == p {
			a.leavePip(ev.Key, ev.Stopped)
		}
	})
	ui.OnCleanup(func() {
		stop()
		off()
		if a.pip == p {
			a.leavePip(p.key, true)
			a.pip = nil
		}
	})
	go func() {
		var ok bool
		req, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		if plugin.Call(req, "pipAvailable", nil, &ok) == nil {
			a.win.Update(func() {
				if a.pip == p {
					p.available.Set(ok)
				}
			})
		}
	}()
}

func (a *app) showPipButton(c androidPlayback) bool {
	return a.pip != nil && c.follow == nil && c.publish == nil && !c.readOnly && a.pip.available.Get()
}
func (a *app) inPip() bool          { return a.pip != nil && a.pip.shown.Peek() }
func (a *app) pipVisible() bool     { return a.pip != nil && a.pip.shown.Get() }
func (a *app) playbackActive() bool { return a.inPip() || mygo.App.IsActive() }

func (a *app) beginPip() int {
	p := a.pip
	if p == nil || !p.available.Peek() || p.shown.Peek() {
		return 0
	}
	pipSequence++
	p.key = pipSequence
	p.previousFull = a.fullscreen.Peek()
	p.stopped = false
	p.failed.Set(false)
	p.shown.Set(true)
	// Layout only. Do not force landscape or restart the official player.
	a.fullscreen.Set(true)
	return p.key
}
func (a *app) leavePip(key int, stopped bool) {
	p := a.pip
	if p == nil || p.key != key || !p.shown.Peek() {
		return
	}
	p.stopped = stopped
	p.shown.Set(false)
	a.fullscreen.Set(p.previousFull)
}
func (a *app) enterPip() {
	key := a.beginPip()
	if key == 0 {
		return
	}
	p := a.pip
	go func() {
		req, cancel := context.WithTimeout(p.ctx, 4*time.Second)
		defer cancel()
		var ok bool
		if mygo.Native(moonAndroidPlugin).Call(req, "enterPip", map[string]int{"key": key}, &ok) != nil || !ok {
			a.win.Update(func() {
				if a.pip == p && p.key == key {
					a.leavePip(key, false)
					p.failed.Set(true)
				}
			})
		}
	}()
}
