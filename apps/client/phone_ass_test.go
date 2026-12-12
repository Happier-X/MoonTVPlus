package main

import (
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestPhoneASS(t *testing.T) {
	cues := parseSubtitles(`[V4+ Styles]
Format: Name, Alignment, PrimaryColour, Fontsize, Bold, Italic
Style: Top,8,&H0000FFFF,40,-1,0
[Events]
Format: Start, End, Style, Text
Dialogue: 0:00:02.00,0:00:03.00,Top,{\an3\b0\i1\fs26\1c&HFF0000&}短句
Dialogue: 0:00:01.00,0:00:05.00,Top,第一句,有逗号\N第二行
Dialogue: 0:00:02.00,0:00:03.00,Top,{\p1}m 0 0 l 100 100
`)
	if len(cues) != 2 || cues[0].style != (subtitleStyle{align: 8, color: "#FFFF00", size: 40, bold: true}) || cues[1].style != (subtitleStyle{align: 3, color: "#0000FF", size: 26, italic: true}) {
		t.Fatal(cues)
	}
	const first = "第一句,有逗号\n第二行"
	for ms, want := range map[int64]string{999: "", 1000: first, 2999: first + "\n短句", 3000: first, 5000: ""} {
		if got := subtitleAt(cues, ms); got != want {
			t.Fatal(ms, got)
		}
	}
	if assColor("&Hzz0000&") != "" {
		t.Fatal("bad color")
	}
	legacy := parseSubtitles("[V4 Styles]\nFormat: Name, Alignment\nStyle: Top,6\n[Events]\nDialogue: 0,0:00:01.00,0:00:03.00,Top,,0,0,0,,hello")
	if len(legacy) != 1 || legacy[0].style.align != 8 {
		t.Fatal(legacy)
	}
}

func TestPhoneSubtitleControls(t *testing.T) {
	for _, dims := range [][2]float32{{320, 700}, {390, 844}} {
		for _, dark := range []bool{false, true} {
			func() {
				delay := ui.NewSignal(int64(0))
				chrome := androidPlayback{subtitleDelay: delay, subtitles: ui.NewSignalFunc(parseSubtitles("00:00:01.000 --> 00:00:02.000\n"+longFixture), nil)}
				state := ui.NewSignal(platformVideoState{Position: time.Second})
				tt := ui.NewTester(func() {
					if dark {
						ui.Current().SetTheme(ui.DarkTheme())
					} else {
						ui.Current().SetTheme(ui.LightTheme())
					}
					ui.Column().Style(pageStyle).Children(func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(215)).Children(func() { phoneSubtitles(chrome, state) })
						subtitleTiming(delay)
					})
				}, dims[0], dims[1])
				defer tt.Close()
				tt.Advance(time.Second)
				if b, ok := tt.Find(longFixture); !ok || b.X < 0 || b.X+b.W > dims[0] || b.Y < 0 || b.Y+b.H > 215 {
					t.Fatal(dims, dark, b, tt.Texts())
				}
				for _, step := range []struct {
					btn     string
					ms      int64
					visible bool
				}{{"延后", 500, false}, {"复位", 0, true}, {"提前", -500, true}} {
					if err := tt.Click(step.btn); err != nil {
						t.Fatal(err)
					}
					tt.Advance(time.Second)
					if delay.Peek() != step.ms || tt.HasText(longFixture) != step.visible {
						t.Fatal(step, tt.Texts())
					}
				}
			}()
		}
	}
}

func TestPhoneASSRuns(t *testing.T) {
	cues := parseSubtitles(`[V4+ Styles]
Format: Name,PrimaryColour,SecondaryColour,OutlineColour,Outline
Style: Default,&H0000FFFF,&H00FF0000,&H00000000,2
[Events]
Format: Start,End,Style,Text
Dialogue: 0:00:01.00,0:00:04.00,Default,{\k50\b1}春{\k50\b0\u1}夏{\r}秋{\s1}冬
`)
	if len(cues) != 1 || cues[0].runs == nil || cues[0].text != "春夏秋冬" {
		t.Fatal(cues)
	}
	runs := *cues[0].runs
	if len(runs) != 4 || !runs[0].style.bold || runs[1].style.bold || !runs[1].style.underline || runs[2].style.underline || !runs[3].style.strike {
		t.Fatal(runs)
	}
	if runs[1].color(499) != s.Hex("#0000FF") || runs[1].color(500) != s.Hex("#FFFF00") || assColor("65535") != "#FFFF00" || assColor("-1") != "#FFFFFF" {
		t.Fatal("color or timing")
	}
	if len(parseSubtitles("Dialogue: 0,0:00:01.00,0:00:04.00,Default,,0,0,0,,"+strings.Repeat(`{\b1}春`, 65))) != 0 {
		t.Fatal("run cap")
	}
	state := ui.NewSignal(platformVideoState{Position: time.Second})
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(320), s.Height(190)).Children(func() {
			phoneSubtitles(androidPlayback{subtitles: ui.NewSignalFunc(cues, nil)}, state)
		})
	}, 320, 700)
	defer tt.Close()
	for _, ms := range []int{1100, 1800, 1200, 4000} {
		state.Set(platformVideoState{Position: time.Duration(ms) * time.Millisecond})
		tt.Advance(time.Second)
		if strings.Contains(strings.Join(tt.Texts(), ""), "春夏秋冬") != (ms < 4000) {
			t.Fatal(ms, tt.Texts())
		}
	}
}
