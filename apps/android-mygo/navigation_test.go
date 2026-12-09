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

func TestHistoryMutationsRespectSubmissionOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &apiClient{}
		app := &app{}
		var order []string
		stop := errors.New("skip UI notification in this test")
		save := app.historyMutation(client, func() error {
			order = append(order, "save")
			return stop
		})
		clear := app.historyMutation(client, func() error {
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
