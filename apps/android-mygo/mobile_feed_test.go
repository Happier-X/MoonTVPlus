package main

import (
	"errors"
	"testing"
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
