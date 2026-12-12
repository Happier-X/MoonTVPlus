package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestEpisodeWebValues(t *testing.T) {
	f, e := decodeEpisodeFilter(`{"reverseMode":true,"rules":[{"keyword":"预告","type":"normal","enabled":false,"id":"v"},{"keyword":"第[12]集","type":"regex","enabled":true}]}`)
	if e != nil || !f.Reverse || len(f.Rules) != 2 || f.Rules[0].Enabled || !f.Rules[1].Regex {
		t.Fatal(f, e)
	}
	d := &searchResult{Episodes: make([]string, 3), EpisodeTitles: []string{"第1集", "预告", "第2集"}}
	if h := f.hidden(d); len(h) != 1 || !h[1] {
		t.Fatal(h)
	}
	exported, e := decodeEpisodeFilter(encodeEpisodeFilter(f))
	if e != nil || !reflect.DeepEqual(f, exported) {
		t.Fatal(exported, e)
	}
	for _, bad := range []string{"null", "{}", `{"rules":[{"type":"regex","enabled":true,"keyword":"(?<=第)1"}]}`, `{"rules":[{"type":"normal","keyword":"缺开关"}]}`} {
		if _, e := decodeEpisodeFilter(bad); e == nil {
			t.Fatal("invalid filter")
		}
	}
	c, e := decodeCorrection("同名", `{"别的":{"data":{"disabled":true}},"同名":{"ts":123,"data":{"tmdbId":23,"season":4,"startEpisode":7}}}`)
	if e != nil || c.ID != 23 || c.Season != 4 || c.Start != 7 {
		t.Fatal(c, e)
	}
	out := encodeCorrection("同名", c)
	if v, e := decodeCorrection("同名", out); e != nil || v != c || strings.Contains(out, "别的") {
		t.Fatal(out)
	}
	if _, e := decodeCorrection("同名2", out); e == nil {
		t.Fatal("cross-title correction")
	}
	for _, bad := range []string{`{"同名":{"data":{"tmdbId":-1}}}`, `{"同名":{}}`, `{"同名":{"data":{"season":99999}}}`} {
		if _, e := decodeCorrection("同名", bad); e == nil {
			t.Fatal("invalid correction")
		}
	}
}

func TestToolChainStatus(t *testing.T) {
	var line chatLine
	raw := `data: {"type":"tool","status":"start","name":"tmdb_lookup","args":{"trending":true}}
data: {"type":"tool","status":"start","name":"fetch_page","args":{"url":"https://example.test/q?token=hidden","unknown":"hidden"}}
data: {"type":"tool","status":"done","name":"tmdb_lookup","ok":false}
data: {"type":"tool","status":"start","name":"get_user_recent"}
data: {"type":"tool","status":"done","name":"get_user_recent","ok":true}
data: [DONE]
`
	if e := readAI(strings.NewReader(raw), true, line.update); e != nil || len(line.Tools) != 3 {
		t.Fatal(e)
	}
	_, key := chatTool{Name: "douban_lookup", Args: json.RawMessage(`{"id":"42"}`)}.summary()
	if key != "ID 42" {
		t.Fatal(key)
	}
	if _, key := (chatTool{Name: "get_user_favorites", Args: json.RawMessage(`{"query":"hidden"}`)}).summary(); key != "" {
		t.Fatal("private key")
	}
	for _, width := range []float32{320, 390} {
		func() {
			calls := ui.NewSignalFunc(line.Tools, nil)
			tt := ui.NewTester(func() {
				if width == 390 {
					ui.Current().SetTheme(ui.DarkTheme())
				}
				ui.Column().Style(pageStyle).Children(func() { ui.Dynamic(func() { chatSteps(calls.Get()) }) })
			}, width, 700)
			defer tt.Close()
			tt.Advance(time.Second)
			for _, label := range []string{"失败", "热榜", "最近观看", "完成", "执行中", "example.test"} {
				if b, ok := tt.Find(label); !ok || b.X+b.W > width {
					t.Fatal(label, tt.Texts())
				}
			}
			if strings.Contains(strings.Join(tt.Texts(), ","), "hidden") {
				t.Fatal("raw arguments exposed")
			}
			end := chatLine{Tools: append([]chatTool(nil), line.Tools...)}
			end.finishTools()
			calls.Set(end.Tools)
			tt.Advance(time.Second)
			if !tt.HasText("已中断") || tt.HasText("执行中") {
				t.Fatal(tt.Texts())
			}
		}()
	}
}
