package main

import (
	"github.com/egoist/mygo/ui"
	"testing"
)

func TestShortSwipeAndCancel(t *testing.T) {
	for _, tc := range []struct {
		idx       int
		dx, dy    float32
		interrupt ui.TouchPhase
		want      int
	}{
		{1, 15, -80, ui.TouchMoved, 2}, {1, 10, 80, ui.TouchMoved, 0}, {1, 20, 71, ui.TouchMoved, -1}, {1, 62, 90, ui.TouchMoved, -1}, {2, 0, -80, ui.TouchMoved, -1}, {0, 0, 80, ui.TouchMoved, -1}, {1, 0, 100, ui.TouchCanceled, -1}, {1, 0, 100, ui.TouchBegan, -1},
	} {
		got := -1
		swipe := shortSwipe(tc.idx, 3, func(i int) { got = i })
		swipe(ui.Touch{ID: 1, Phase: ui.TouchBegan})
		if tc.interrupt == ui.TouchCanceled {
			swipe(ui.Touch{ID: 1, Phase: ui.TouchCanceled})
		}
		if tc.interrupt == ui.TouchBegan {
			swipe(ui.Touch{ID: 2, Phase: ui.TouchBegan})
		}
		swipe(ui.Touch{ID: 1, StartX: 100, StartY: 200, X: 100 + tc.dx, Y: 200 + tc.dy, Phase: ui.TouchEnded})
		if got != tc.want {
			t.Fatalf("%+v => %d", tc, got)
		}
	}
}
func TestDanmakuScheduling(t *testing.T) {
	items := []timedComment{{0, "old"}, {4, "spam12"}, {5, ".*"}, {6, "a"}, {6, "b"}, {8, "local"}, {9, "c"}, {11, "future"}}
	out := filterComments(items, []commentRule{{"spam[0-9]+", "regex", true}, {".*", "normal", true}, {"[", "regex", true}, {"a", "normal", false}})
	if len(out) != 6 {
		t.Fatal(out)
	}
	lanes := commentLanes(out, 10, commentOptions{Block: "local"})
	if lanes[0].Text != "a" || lanes[1].Text != "c" || lanes[2].Text != "" {
		t.Fatal(lanes)
	}
	if commentLanes(out, 0, commentOptions{})[0].Text != "old" {
		t.Fatal("rewind")
	}
}
func TestShareableStream(t *testing.T) {
	for _, raw := range []string{"http://cdn.example/x", "https://demo.example/api/web-live/proxy", "https://u:p@cdn.example/x", "https://cdn.example/x?auth=bad", "intent://example.com", "https://127.0.0.1/video"} {
		if shareableStream("https://demo.example", raw) {
			t.Fatal(raw)
		}
	}
	if !shareableStream("https://demo.example", "https://cdn.example/live.flv?wsTime=21") {
		t.Fatal("public stream")
	}
}
