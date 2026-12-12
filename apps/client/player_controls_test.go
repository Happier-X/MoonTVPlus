package main

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestAndroidPlaybackControlsTouch(t *testing.T) {
	a := &app{fullscreen: ui.NewSignal(false)}
	state := ui.NewSignal(platformVideoState{Ready: true, Playing: true, Duration: 2 * time.Minute})
	problem := ui.NewSignal("")
	progress := ui.NewSignal(.2)
	wantPlay, dragging, picker := ui.NewSignal(true), ui.NewSignal(false), ui.NewSignal(false)
	rate := ui.NewSignal(0)
	seeks, retries := 0, 0
	var jump int64
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			a.androidVideoControls(nil, androidPlayback{title: "测试影片", episode: "第 2 集", picking: picker}, false,
				state, problem, progress, wantPlay, dragging, rate,
				func() { picker.Set(true) }, func() { retries++ }, func() { wantPlay.Set(!wantPlay.Peek()) }, rate.Set, func() { seeks++ }, 10, func(step int64) { jump = step })
		})
	}, 390, 780)
	defer tester.Close()
	tap := func(point ui.Point) {
		tester.FingerDown(point)
		tester.FingerUp(point)
	}
	find := func(label string) ui.Rect {
		t.Helper()
		bounds, ok := tester.Find(label)
		if !ok {
			t.Fatalf("missing %q", label)
		}
		return bounds
	}
	center := func(r ui.Rect) ui.Point { return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2} }
	absent := func(label string) {
		t.Helper()
		if _, ok := tester.Find(label); ok {
			t.Fatalf("unexpected %q", label)
		}
	}

	tester.Advance(5 * time.Second)
	absent("暂停")
	tap(ui.Point{X: 200, Y: 95})
	tap(center(find("暂停")))
	tester.Advance(5 * time.Second)
	find("播放")
	tap(center(find("播放")))

	tap(center(find("快退 10 秒")))
	if jump != -10 {
		t.Fatalf("quick seek = %d", jump)
	}
	slider := find("播放进度")
	left := ui.Point{X: slider.X + slider.W/3, Y: slider.Y + slider.H/2}
	right := ui.Point{X: slider.X + slider.W*3/4, Y: left.Y}
	tester.FingerDown(left)
	tester.FingerMove(right)
	tester.Advance(5 * time.Second)
	if !dragging.Peek() || seeks != 0 || progress.Peek() < .7 {
		t.Fatalf("drag preview: dragging=%v, seeks=%d, progress=%v", dragging.Peek(), seeks, progress.Peek())
	}
	tester.FingerUp(right)
	if dragging.Peek() || seeks != 1 {
		t.Fatalf("release: dragging=%v, seeks=%d", dragging.Peek(), seeks)
	}
	committed := progress.Peek()
	tester.FingerDown(left)
	tester.FingerCancel()
	if dragging.Peek() || seeks != 1 || progress.Peek() != committed {
		t.Fatalf("cancel: dragging=%v, seeks=%d, progress=%v", dragging.Peek(), seeks, progress.Peek())
	}

	tap(center(find("选集与换源")))
	tester.Advance(5 * time.Second)
	find("暂停")
	picker.Set(false)
	a.fullscreen.Set(true)
	tester.Resize(780, 390)
	find("退出全屏")
	state.Set(platformVideoState{Ready: true, Playing: true})
	tester.Advance(time.Millisecond)
	absent("播放进度")
	problem.Set("MediaPlayer 1/-1004")
	tester.Advance(5 * time.Second)
	tap(center(find("重试播放")))
	if !a.fullscreen.Peek() || retries != 1 {
		t.Fatalf("retry: fullscreen=%v, retries=%d", a.fullscreen.Peek(), retries)
	}
}

func TestAndroidLiveDisablesSeeking(t *testing.T) {
	video := platformVideoState{Ready: true, Duration: time.Minute}
	if canScrubVideo(true, video, "") || canScrubVideo(false, video, "媒体错误") {
		t.Fatal("live and failed playback must not seek")
	}
	video.Ready = false
	if canScrubVideo(false, video, "") {
		t.Fatal("playback must be ready before seeking")
	}
}

func TestAndroidFullscreenPickerKeepsPlaybackRoute(t *testing.T) {
	a := &app{fullscreen: ui.NewSignal(true)}
	open := ui.NewSignal(true)
	a.exitFullscreen = func() { a.fullscreen.Set(false) }
	detail := &searchResult{Title: "测试影片", SourceName: "原片源", Episodes: []string{"one", "two"}}
	sources := ui.NewSignalFunc([]searchResult{{Source: "alternate", SourceName: "备用片源"}}, nil)
	var episode int
	var source string
	tester := ui.NewTester(func() {
		a.fullscreenBackShortcut("android")
		a.androidWatchPicker(detail, 0, open, ui.NewSignal(false), androidWatchChoices{
			sources: sources, status: ui.NewSignal(""), searching: ui.NewSignal(false), findSources: func() {},
			selectEpisode: func(index int) { episode = index; open.Set(false) },
			chooseSource:  func(item searchResult) { source = item.Source; open.Set(false) },
		})
	}, 780, 390)
	defer tester.Close()
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	current, ok := tester.Find("正在播放 第 1 集")
	if !ok || current.X < 440 {
		t.Fatalf("current episode should be marked in the right panel: %v (%v)", current, ok)
	}
	click("第 2 集")
	if episode != 1 || open.Peek() || !a.fullscreen.Peek() {
		t.Fatal("episode choice should close the panel and preserve fullscreen")
	}
	open.Set(true)
	tester.Advance(time.Millisecond)
	click("换源")
	click("备用片源")
	if source != "alternate" || open.Peek() || !a.fullscreen.Peek() {
		t.Fatal("source choice should close the panel and preserve fullscreen")
	}
	open.Set(true)
	tester.Advance(time.Millisecond)
	edge := ui.Point{X: 4, Y: 150}
	tester.FingerDown(edge)
	tester.Advance(200 * time.Millisecond)
	if !open.Peek() {
		t.Fatal("a pending edge gesture must not dismiss the picker on touch down")
	}
	tester.FingerCancel()
	if !open.Peek() {
		t.Fatal("a canceled edge touch must leave the picker open for system back")
	}
	tester.Key(0, ui.KeyEscape)
	if open.Peek() || !a.fullscreen.Peek() {
		t.Fatal("first back should dismiss the panel")
	}
	tester.Key(0, ui.KeyEscape)
	if a.fullscreen.Peek() {
		t.Fatal("second back should exit fullscreen")
	}
}
