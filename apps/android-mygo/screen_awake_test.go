package main

import "testing"

func newFakeScreenAwake() (*screenAwake, *int, *int) {
	acquired, released := 0, 0
	return &screenAwake{acquire: func(string) func() {
		acquired++
		return func() { released++ }
	}}, &acquired, &released
}

func TestScreenAwakeHoldAndDrop(t *testing.T) {
	screen, acquired, released := newFakeScreenAwake()
	owner := screen.claim()
	screen.hold(owner, "play")
	screen.hold(owner, "play")
	if *acquired != 1 || *released != 0 {
		t.Fatalf("hold must acquire once: acquired=%d released=%d", *acquired, *released)
	}
	screen.drop(owner)
	screen.drop(owner)
	if *released != 1 {
		t.Fatalf("drop must release once: released=%d", *released)
	}
}

func TestScreenAwakeStaleOwnerCannotHoldOrDrop(t *testing.T) {
	screen, acquired, released := newFakeScreenAwake()
	stale := screen.claim()
	screen.hold(stale, "play")
	fresh := screen.claim()
	if *released != 1 {
		t.Fatalf("a new mount must release the previous hold: released=%d", *released)
	}
	screen.hold(stale, "play")
	if *acquired != 1 {
		t.Fatalf("a stale mount must not reacquire: acquired=%d", *acquired)
	}
	screen.drop(stale)
	if *released != 1 {
		t.Fatalf("a stale mount must not release the newest hold: released=%d", *released)
	}
	screen.hold(fresh, "play")
	if *acquired != 2 || *released != 1 {
		t.Fatalf("the newest mount must hold: acquired=%d released=%d", *acquired, *released)
	}
	screen.drop(fresh)
	if *released != 2 {
		t.Fatalf("dropping the newest mount must release: released=%d", *released)
	}
}

func TestScreenAwakeNilReleaseIsSafe(t *testing.T) {
	screen := &screenAwake{acquire: func(string) func() { return nil }}
	owner := screen.claim()
	screen.hold(owner, "play")
	screen.drop(owner)
	screen.drop(owner)
	if screen.held {
		t.Fatal("a platform without a keep-awake request must not stay held")
	}
}
