package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"testing"
	"time"
)

func TestMobileGeometry(t *testing.T) {
	a := &app{mobileConfig: ui.NewSignal(androidHomeConfig{SiteName: "MoonTVPlus", StorageType: "redis", CanWatchLive: true, CanWatchWebLive: true, AdvancedRecommendationEnabled: true}), router: ui.NewRouter("/"), api: newAPIClient("https://site.example", ""), username: ui.NewSignal("用户"), notice: ui.NewSignal(""), fullscreen: ui.NewSignal(false)}
	episodeWidth := float32(40)
	bounds := func(tt *ui.Tester, labels ...string) {
		t.Helper()
		for _, label := range labels {
			r, ok := tt.Find(label)
			if !ok {
				t.Errorf("missing %s", label)
				continue
			}
			if w := map[string]float32{"搜索": 40, "首页": 78, "用户菜单": 224, "第 4 集": episodeWidth, "视频画面": 390, "关键词": 270}[label]; w != 0 && (r.W < w-1 || r.W > w+1) {
				t.Errorf("%s width got %g want %g", label, r.W, w)
			}
			t.Logf("%s %.0f,%.0f %.1fx%.1f", label, r.X, r.Y, r.W, r.H)
		}
	}
	tt := ui.NewTester(func() {
		a.mobileBrowseShell("首页", func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12, 8), s.Gap(24)).Children(func() {
				a.homeHeading("热门电影", "/browse/movie")
				homeShelf("电影列表", 96, []string{"甲", "乙", "丙"}, func(v string) { homeCard(v, "2025", "", 2.0/3, func() {}) })
			})
		})
	}, 390, 844)
	bounds(tt, "搜索", "MoonTVPlus", "我的", "首页", "综艺", "热门电影", "甲 2025")
	if err := tt.Click("我的"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	bounds(tt, "用户菜单")
	if err := tt.Click("更多"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	bounds(tt, "我的收藏", "观看历史", "账号与设置", "账号安全")
	tt.Close()
	tt = ui.NewTester(func() {
		ui.Column().Style(pageStyle).Children(func() {
			a.query = ui.NewSignal("影片")
			a.busy = ui.NewSignal(false)
			a.mobileSearchField(func() {})
			mobileGrid([]string{"甲", "乙", "丙"}, 8, func(v string) { homeCard(v, "2025", "", 2.0/3, func() {}) })
		})
	}, 390, 844)
	bounds(tt, "提交搜索", "关键词", "清除", "甲 2025", "乙 2025", "丙 2025")
	tt.Close()
	tt = ui.NewTester(func() {
		ui.Column().Style(pageStyle).Children(func() {
			a.mediaRow("标题", "年份", "", nil)
			a.episodeGrid(&searchResult{Episodes: []string{"a", "b", "c", "d"}}, -1, func(int) {})
		})
	}, 390, 844)
	bounds(tt, "标题", "第 1 集", "第 4 集")
	tt.Close()
	tt = ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			a.androidVideoFrame().Label("视频画面")
			androidEpisodeChoices(&searchResult{Episodes: []string{"a", "b", "c", "d"}}, 0, 0, 4, func(int) {})
		})
	}, 390, 844)
	bounds(tt, "视频画面", "第 2 集", "第 4 集")
	tt.Close()
}
