package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestRecentSeriesRefresh(t *testing.T) {
	var rows []libraryEntry
	for i := range 10 {
		rows = append(rows, libraryEntry{Source: "src", ID: fmt.Sprint(i), playRecord: playRecord{TotalEpisodes: 1}})
	}
	rows[0].IsShort = true
	rows[1].Source = "directplay"
	rows[2].TotalEpisodes = 0
	c := newAPIClient("https://site.example", "test")
	var live, got atomic.Int32
	c.http = &http.Client{Transport: updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/source-detail" || r.URL.Query().Get("fresh") != "1" || r.Method != "GET" || !strings.Contains("345678", r.URL.Query().Get("id")) {
			t.Error(r.URL)
		}
		if live.Add(1) > 2 {
			t.Error("concurrency")
		}
		defer live.Add(-1)
		return updateResponse(200, `{"episodes":["1","2"]}`), nil
	})}
	refreshSeries(t.Context(), c, rows, func(key string, n int) {
		if n == 2 {
			got.Add(1)
		}
	})
	if got.Load() != 6 || rows[3].TotalEpisodes != 1 {
		t.Fatal("count or mutation")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	refreshSeries(ctx, c, rows, func(string, int) { t.Error("canceled") })
}

func TestPhoneContinueClear(t *testing.T) {
	c := newAPIClient("https://site.example", "test")
	var deletes atomic.Int32
	c.http = &http.Client{Transport: updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/source-detail" {
			return updateResponse(200, `{"episodes":["1","2","3"]}`), nil
		}
		if r.URL.Path != playRecordsPath {
			t.Error(r.URL)
		}
		if r.Method == "DELETE" {
			var body struct{ Keys []string }
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Keys) != 1 || body.Keys[0] != "src+1" {
				t.Error("unsafe clear")
			}
			if deletes.Add(1) == 1 {
				return updateResponse(503, "{}"), nil
			}
			return updateResponse(200, "{}"), nil
		}
		if deletes.Load() == 2 {
			return updateResponse(200, "{}"), nil
		}
		return updateResponse(200, `{"src+1":{"title":"测试影片","index":1,"total_episodes":1,"total_time":12.5,"play_time":3.2}}`), nil
	})}
	a := &app{api: c, historyRevision: ui.NewSignal(0), router: ui.NewRouter("/")}
	tt := ui.NewTester(func() { ui.Column().Style(pageStyle).Children(a.phoneContinue) }, 390, 844)
	defer tt.Close()
	wait := func(ok func() bool) {
		t.Helper()
		for range 150 {
			tt.Advance(time.Millisecond * 10)
			if ok() {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal(tt.Texts())
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(label, err, tt.Texts())
		}
		tt.Advance(time.Second)
	}
	wait(func() bool { return tt.HasText("+2") })
	click("清空")
	click("取消")
	if deletes.Load() != 0 {
		t.Fatal("premature delete")
	}
	click("清空")
	click("确认清空")
	wait(func() bool { return strings.Contains(strings.Join(tt.Texts(), ""), "清空失败") })
	if !tt.HasText("测试影片") {
		t.Fatal("lost snapshot")
	}
	click("清空")
	click("确认清空")
	wait(func() bool {
		return a.historyRevision.Peek() == 1 && !tt.HasText("继续观看") && !tt.HasText("正在读取观看记录…")
	})
}

func TestPhoneHistoryOldResponse(t *testing.T) {
	c := newAPIClient("https://site.example", "test")
	start, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var requests atomic.Int32
	c.http = &http.Client{Transport: updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		if requests.Add(1) == 1 {
			close(start)
			<-release
			close(done)
			return updateResponse(200, `{"old+1":{"title":"上一轮"}}`), nil
		}
		return updateResponse(200, `{"new+2":{"title":"新记录"}}`), nil
	})}
	a := &app{api: c, historyRevision: ui.NewSignal(0), router: ui.NewRouter("/")}
	tt := ui.NewTester(func() { ui.Column().Style(pageStyle).Children(a.phoneContinue) }, 390, 844)
	defer tt.Close()
	select {
	case <-start:
	case <-time.After(time.Second):
		t.Fatal("request")
	}
	a.historyRevision.Set(1)
	for range 100 {
		tt.Advance(time.Millisecond)
		if tt.HasText("新记录") {
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	<-done
	for range 5 {
		tt.Advance(time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	if !tt.HasText("新记录") || tt.HasText("上一轮") {
		t.Fatal(tt.Texts())
	}
}

func TestPhoneCatalogNarrow(t *testing.T) {
	var data showTimes
	if err := json.Unmarshal([]byte(`{"days":[{"en":"Sun","cn":"周日","slots":[{"time":"19:30","items":[{"name_cn":"一段很长的影片标题，用于检查截断","rating":"8.5","air_date":"2026-05-09"},{"name":"第二部"}]}]}],"unknown":[{"weekday":6,"name_cn":"第三部"},{"weekday":0,"name":"周一节目"}]}`), &data); err != nil {
		t.Fatal(err)
	}
	cfg := androidHomeConfig{SiteName: "很长的站点名称 MoonTVPlus", CanWatchLive: true, CanWatchWebLive: true, AdvancedRecommendationEnabled: true}
	cfg.WatchRoom.Enabled = true
	tabs := phoneTabs(cfg, true)
	if len(tabs) != 10 || tabs[7].label != "高级推荐" || tabs[8].path != "/watch-room" || tabs[9].path != "/custom" || len(phoneTabs(androidHomeConfig{}, false)) != 5 {
		t.Fatal(tabs)
	}
	for _, w := range []int{320, 390} {
		h := 844
		if w == 320 {
			h = 700
		}
		a := &app{api: newAPIClient("https://site.example", ""), router: ui.NewRouter("/browse/anime"), mobileConfig: ui.NewSignal(cfg)}
		selected := ui.NewSignal("时刻表")
		var query func() string
		tt := ui.NewTester(func() {
			ui.Current().SetTheme(ui.DarkTheme().WithAccent(s.Hex("#4ade80")))
			a.mobileBrowseShell("动漫", func() {
				ui.ScrollView().Style(scrollBodyStyle).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(8)).Children(func() {
						ui.Text("动漫").Style(titleStyle, s.FontSize(24))
						ui.Text("来自 Bangumi 番组计划的精选内容").Style(mutedStyle, s.FontSize(14))
						ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Radius(16), s.Gap(8), s.Background(s.Palette.Surface)).Children(func() {
							categoryStrip("分类", []string{"每日放送", "时刻表", "番剧", "剧场版"}, selected)
							ui.Dynamic(func() {
								if selected.Get() == "时刻表" {
									categoryStrip("星期", weekLabels, ui.NewSignal("周日"))
									return
								}
								q := discoverFilters("anime")
								query = func() string { return q().Get("label") + q().Get("category") + q().Get("format") + q().Get("sort") }
							})
						})
						a.timeLine(data.day(6))
					})
				})
			})
		}, float32(w), float32(h))
		tt.Advance(time.Second)
		for label, expect := range map[string]float32{"切换浅色": 40, "首页": float32(w) / 5} {
			r, ok := tt.Find(label)
			t.Logf("%d %s %.1f %.1f %.1f %.1f", w, label, r.X, r.Y, r.W, r.H)
			if !ok || r.W < expect-1 || r.W > expect+1 || label == "切换浅色" && r.X != float32(w-104) {
				t.Errorf("bounds %s %+v", label, r)
			}
		}
		// The label uses the platform font. Check the actual text plus
		// both 8dp insets and the viewport, independent of glyph metrics.
		button, found := tt.Find("分类 时刻表")
		text, visible := tt.Find("时刻表")
		if !found || !visible || button.H != 24 || button.X < 32 || button.X+button.W > float32(w-32)+1 ||
			text.X-button.X < 7 || button.X+button.W-text.X-text.W < 7 || button.W > text.W+18 {
			t.Fatalf("category button %v text %v", button, text)
		}
		if r, ok := tt.Find("星期 周日"); !ok || r.X+r.W > float32(w-32)+1 {
			t.Errorf("weekday clipped %+v", r)
		}
		if tt.HasText("周一节目") || !tt.HasText("第三部") || !tt.HasText("19:30") {
			t.Fatal(tt.Texts())
		}
		if dir := os.Getenv("MYGO_PHONE_CAPTURE"); dir != "" {
			f, err := os.Create(filepath.Join(dir, fmt.Sprintf("schedule%d.png", w)))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, tt.Image())
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
		for _, button := range []string{"分类 番剧", "类型", "治愈"} {
			if err := tt.Click(button); err != nil {
				t.Fatal(button, err, tt.Texts())
			}
			tt.Advance(time.Second)
		}
		if query() != "治愈动画电视剧T" {
			t.Fatal(query())
		}
		tt.Close()
	}
}

func TestReverseEpisodeMapping(t *testing.T) {
	d := &searchResult{Episodes: make([]string, 4)}
	selected := -1
	tt := ui.NewTester(func() {
		ui.Column().Style(pageStyle).Children(func() { episodeOrder(d, -1, func(i int) { selected = i }, false) })
	}, 320, 700)
	defer tt.Close()
	if err := tt.Click("倒序"); err != nil {
		t.Fatal(err)
	}
	first, _ := tt.Find("第 4 集")
	last, _ := tt.Find("第 1 集")
	if first.Y != last.Y || first.X >= last.X || tt.Click("第 4 集") != nil || selected != 3 {
		t.Fatal(first, last, selected)
	}
}

func TestPhoneSettingsAndTheme(t *testing.T) {
	store := &deviceStore{dir: t.TempDir()}
	a := &app{api: newAPIClient("https://site.example", ""), router: ui.NewRouter("/"), theme: ui.NewSignal(mygo.ThemeSystem), store: store, notice: ui.NewSignal(""), mobileConfig: ui.NewSignal(androidHomeConfig{}), specialCount: ui.NewSignal(0)}
	tt := ui.NewTester(func() {
		ui.Current().SetTheme(ui.LightTheme())
		a.mobileBrowseShell("首页", func() {
			ui.ScrollView().Style(scrollBodyStyle).Children(func() { ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(a.phoneSettings) })
		})
	}, 390, 844)
	defer tt.Close()

	for _, label := range []string{"切换深色", "播放设置", "下集预缓冲 · 关"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(label, err, tt.Texts())
		}
		tt.Advance(time.Second)
	}
	if saved := store.loadSettings(); saved.Theme != string(mygo.ThemeDark) || !saved.NextEpisodePreCache {
		t.Fatal(saved)
	}
}
