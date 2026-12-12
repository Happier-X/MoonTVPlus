package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestReplaceDetailWithSameIDRemountsSource(t *testing.T) {
	router := ui.NewRouter("/search")
	var mounts []string
	var direct context.Context
	tester := ui.NewTester(func() {
		router.View(func(route *ui.Route) {
			if !route.Match("/detail/{source}/{id}") {
				return
			}
			source, id := route.Param("source"), route.Param("id")
			mounts = append(mounts, source+":"+id)
			ctx, cancel := context.WithCancel(context.Background())
			ui.OnCleanup(cancel)
			if source == "direct" {
				direct = ctx
			}
		})
	}, 420, 780)
	defer tester.Close()

	const id = "same/id"
	router.Push(detailPath("direct", id))
	tester.Advance(time.Second)
	router.Replace(detailPath("protected", id))
	tester.Advance(time.Second)

	if want := []string{"direct:same/id", "protected:same/id"}; !reflect.DeepEqual(mounts, want) {
		t.Fatalf("detail mounts = %v, want %v", mounts, want)
	}
	if direct == nil || !errors.Is(direct.Err(), context.Canceled) {
		t.Fatal("replaced detail request was not canceled")
	}
	router.Back()
	if location := router.Location(); location != "/search" {
		t.Fatalf("back after switching returned to %s", location)
	}
}

func TestMobileTabsDoNotAddBackHistory(t *testing.T) {
	a := &app{mobileConfig: ui.NewSignal(androidHomeConfig{CanWatchLive: true}), router: ui.NewRouter("/"), notice: ui.NewSignal("")}
	tester := ui.NewTester(func() {
		a.mobileBrowseShell("MoonTVPlus", func() {})
	}, 420, 780)
	defer tester.Close()

	for _, tab := range []struct{ label, path string }{
		{"电影", "/browse/movie"}, {"剧集", "/browse/tv"}, {"电视直播", "/live"},
	} {
		if tab.path == "/live" {
			tester.Scroll(ui.Point{X: 210, Y: 748}, 112, 0)
			tester.Advance(time.Second)
		}
		if err := tester.Click(tab.label); err != nil {
			t.Fatal(err)
		}
		if a.router.Location() != tab.path || a.router.CanGoBack() {
			t.Fatalf("tab %q left location %q, back = %t", tab.label, a.router.Location(), a.router.CanGoBack())
		}
	}
}

func TestPlaybackBackClosesDialogAndFullscreenBeforeRoute(t *testing.T) {
	a := &app{router: ui.NewRouter("/detail"), fullscreen: ui.NewSignal(false)}
	a.exitFullscreen = func() { a.fullscreen.Set(false) }
	open := ui.NewSignal(false)
	var playback context.Context
	tester := ui.NewTester(func() {
		a.fullscreenBackShortcut("android")
		a.router.View(func(r *ui.Route) {
			if r.Match("/play/{source}") {
				a.androidPlaybackWhileVisible(r.Path(), func() {
					ctx, cancel := context.WithCancel(context.Background())
					playback = ctx
					ui.OnCleanup(cancel)
					a.androidPlaybackBackShortcut(open)
					a.androidVideoFrame().Children(func() {
						a.androidVideoHeader(androidPlayback{title: "影片", picking: open})
						ui.Dialog(open, func(ui.Element) { ui.Text("换源") })
					})
				})
			}
		})
	}, 420, 780)
	defer tester.Close()

	a.router.Push("/play/original")
	a.router.Replace("/play/alternate")
	a.fullscreen.Set(true)
	open.Set(true)
	tester.Advance(time.Second)
	// MyGo translates one Android Back into Escape first, then Back if unhandled.
	tester.Key(0, ui.KeyEscape)
	if open.Get() || !a.fullscreen.Get() || a.router.Location() != "/play/alternate" {
		t.Fatal("the first back should only close the dialog")
	}
	tester.Advance(time.Second)
	tester.Key(0, ui.KeyEscape)
	if a.fullscreen.Get() || a.router.Location() != "/play/alternate" {
		t.Fatal("the second back should only leave fullscreen")
	}
	tester.Advance(time.Second)
	tester.Key(0, ui.KeyEscape)
	if a.router.Location() != "/detail" {
		t.Fatalf("the third back returned to %q", a.router.Location())
	}
	tester.Advance(time.Second)
	if !errors.Is(playback.Err(), context.Canceled) {
		t.Fatal("back must dispose the playback route and cancel its work")
	}

	a.router.Push("/play/original")
	tester.Advance(time.Second)
	if err := tester.Click("返回"); err != nil {
		t.Fatal(err)
	}
	if a.router.Location() != "/detail" {
		t.Fatalf("the playback arrow returned to %q", a.router.Location())
	}
}

func TestHistoryMutationsRespectSubmissionOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &apiClient{}

		var order []string
		stop := errors.New("test mutation error")
		save := client.queueHistoryMutation(func() error {
			order = append(order, "save")
			return stop
		})
		clear := client.queueHistoryMutation(func() error {
			order = append(order, "clear")
			return stop
		})
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			_ = clear()
		}()
		synctest.Wait()
		if len(order) != 0 {
			t.Fatalf("clear overtook the pending save: %v", order)
		}
		_ = save()
		<-finished
		if !reflect.DeepEqual(order, []string{"save", "clear"}) {
			t.Fatalf("mutation order = %v", order)
		}
	})
}
