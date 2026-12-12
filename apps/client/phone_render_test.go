package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestPhoneRenderScript(t *testing.T) {
	data, err := os.ReadFile("render/fixture.ass")
	if err != nil {
		t.Fatal(err)
	}
	raw := strings.TrimSpace(string(data))
	if got := advancedScript("\ufeff" + raw); got != raw || !strings.Contains(got, `\move(`) {
		t.Fatal("ASS override blocks must reach libass unchanged")
	}
	vector := raw[:strings.LastIndex(raw, "Dialogue:")]
	if advancedScript(vector) == "" {
		t.Fatal("vector-only script rejected")
	}
	for _, bad := range []string{"WEBVTT\n\n" + raw, raw + "\x00", raw + "\xff", raw + strings.Repeat(" ", 2<<20), "[Events]"} {
		if advancedScript(bad) != "" {
			t.Fatal("invalid native script")
		}
	}
}

func TestPhoneRenderEvents(t *testing.T) {
	r := &phoneRender{key: 3, seq: map[string]int{"ass": 4, "gpu": 5},
		advanced: ui.NewSignal(false), assStatus: ui.NewSignal(""), gpuStatus: ui.NewSignal(""),
		script: ui.NewSignal("vector"), mode: ui.NewSignal("M")}
	r.receive(renderEvent{2, 4, "ass", "ready"})
	r.receive(renderEvent{3, 3, "ass", "ready"})
	r.receive(renderEvent{3, 4, "gpu", "fallback"})
	if r.advanced.Peek() || r.mode.Peek() != "M" {
		t.Fatal("stale session or command")
	}
	r.receive(renderEvent{3, 4, "ass", "ready"})
	r.receive(renderEvent{3, 5, "gpu", "ready"})
	if !r.advanced.Peek() || !strings.Contains(r.gpuStatus.Peek(), "M") {
		t.Fatal("render activation")
	}
	r.receive(renderEvent{3, 5, "gpu", "size"})
	if r.mode.Peek() != "" || !r.advanced.Peek() {
		t.Fatal("GPU fallback affected subtitles")
	}
	r.receive(renderEvent{3, 4, "ass", "fallback"})
	if r.advanced.Peek() || r.assStatus.Peek() == "" {
		t.Fatal("text fallback")
	}
	r.key = 0
	r.unavailable()
	r.setSubtitle("")
	r.receive(renderEvent{3, 4, "ass", "ready"})
	if r.advanced.Peek() || r.script.Peek() != "" || r.assStatus.Peek() != "" {
		t.Fatal("closed session resurrected")
	}
}

func TestAnimeMobilePresets(t *testing.T) {
	if mode, scale := animePrefs(settings{AnimeMode: "X", AnimeScale: 2.25}); mode != "A" || scale != 4 {
		t.Fatal(mode, scale)
	}
	for _, width := range []float32{320, 390} {
		store := &deviceStore{dir: t.TempDir()}
		if err := store.saveSettings(settings{NextEpisodePreCache: true}); err != nil {
			t.Fatal(err)
		}
		var r *phoneRender
		tt := ui.NewTester(func() {
			if width == 320 {
				ui.Current().SetTheme(ui.DarkTheme())
			} else {
				ui.Current().SetTheme(ui.LightTheme())
			}
			r = newPhoneRender(ui.NewSignal(int64(0)), store, store.loadSettings())
			r.liveMenu(ui.NewSignal(false))
		}, width, 740)
		for _, label := range []string{"直播超分", "CA 最高质量", "3×"} {
			if err := tt.Click(label); err != nil {
				t.Fatal(width, label, err, tt.Texts())
			}
			tt.Advance(time.Second)
		}
		saved := store.loadSettings()
		if !saved.NextEpisodePreCache || saved.AnimeMode != "CA" || saved.AnimeScale != 3 || r.mode.Peek() != "" {
			t.Fatal(width, saved)
		}
		tt.KeyPress(0, ui.KeyEscape)
		tt.Advance(time.Second)
		if tt.HasText("启用所选模式") {
			t.Fatal("live menu still open")
		}
		tt.Close()
	}
}
