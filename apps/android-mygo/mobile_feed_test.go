package main

import (
	"errors"
	"github.com/egoist/mygo/ui"
	"testing"
	"time"
)

func TestPhonePageRetryAndEnd(t *testing.T) {
	f := mobileFeed[int]{next: 1}
	if !f.begin() || f.begin() {
		t.Fatal("concurrent requests")
	}
	f.complete([]int{1, 2, 3, 4}, true, nil)
	if !f.begin() || f.next != 2 {
		t.Fatal("wrong second page")
	}
	f.complete(nil, false, errors.New("network"))
	if !f.begin() || f.next != 2 || len(f.items) != 4 {
		t.Fatal("retry replaced earlier results")
	}
	f.complete([]int{5}, false, nil)
	if f.begin() || len(f.items) != 5 || f.items[4] != 5 {
		t.Fatal("page append or stop failed")
	}
}
func TestPhoneSelectionScope(t *testing.T) {
	a, b := libraryEntry{Source: "a", ID: "1"}, libraryEntry{Source: "b", ID: "1"}
	keys := visibleSelection([]libraryEntry{a}, map[string]bool{"a+1": true, "b+1": true})
	if len(keys) != 1 || keys[0] != "a+1" {
		t.Fatal(keys)
	}
	if len(visibleSelection([]libraryEntry{b}, map[string]bool{})) != 0 {
		t.Fatal("empty selection")
	}
}
func TestPhoneHoldDoesNotActivateCard(t *testing.T) {
	a := &app{mobileConfig: ui.NewSignal(androidHomeConfig{}), router: ui.NewRouter("/")}
	clicked := false
	tt := ui.NewTester(func() {
		a.cardActions()
		tap := func() { clicked = true }
		homeCard("片名", "年份", "", 2.0/3, tap, a.holdCard(searchResult{Title: "片名"}, false, tap))
	}, 390, 844)
	defer tt.Close()
	p := ui.Point{X: 56, Y: 90}
	tt.FingerDown(p)
	tt.Advance(time.Second)
	tt.FingerUp(p)
	tt.Advance(time.Second)
	if clicked || !tt.HasText("搜索片名") {
		t.Fatal(clicked, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if a.cards.visible.Peek() {
		t.Fatal("card menu remained open")
	}
}
