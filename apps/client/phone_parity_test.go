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
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const longFixture = "一段很长的影片标题，用于检查截断"

func capturePhone(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("MYGO_PHONE_CAPTURE"); dir != "" {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPhoneComparison(t *testing.T) {
	for _, width := range []int{320, 390} {
		height := 700
		if width == 390 {
			height = 844
		}
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-%t", width, dark), func(t *testing.T) {
				d := &searchResult{Episodes: make([]string, 112)}
				selected := -1
				var query func() string
				tt := ui.NewTester(func() {
					if dark {
						ui.Current().SetTheme(ui.DarkTheme())
					} else {
						ui.Current().SetTheme(ui.LightTheme())
					}
					ui.Column().Style(pageStyle, s.Gap(8), s.Padding(16)).Children(func() {
						ui.Box().Style(s.Height(68))
						q := discoverFilters("anime")
						query = func() string { return q().Get("label") }
						mobileGrid([]phoneBadges{{rating: "8.5", style: "flag"}, {episodes: 112, source: "超长测试来源名称", year: "2025"}, {episodes: 112, source: "超长测试来源名称", year: "2025"}}, 8, func(b phoneBadges) { b.card(longFixture, "", "", 2.0/3, -1, func() {}) })
						ui.Column().Style(s.Width(s.Fill), s.Height(300), s.Gap(6)).Children(func() {
							v := newEpisodeView(d, 102)
							v.names.Set(map[int]string{102: longFixture})
							v.render(d, 102, func(i int) { selected = i }, true)
						})
					})
				}, float32(width), float32(height))
				defer tt.Close()
				click := func(s string) {
					t.Helper()
					if err := tt.Click(s); err != nil {
						t.Fatal(s, err, tt.Texts())
					}
					tt.Advance(time.Second)
				}
				tt.Advance(time.Second)
				capturePhone(t, tt, t.Name()[len("TestPhoneComparison/"):])
				cur, ok := tt.Find("正在播放 第 103 集 " + longFixture)
				if !ok || cur.Y < 0 || cur.Y+cur.H > float32(height) {
					t.Fatal(cur, ok)
				}
				if !tt.HasText("25年") || !tt.HasText("共112集") {
					t.Fatal(tt.Texts())
				}
				click("类型")
				anchor, _ := tt.Find("类型")
				popup, ok := tt.Find("类型筛选项")
				t.Logf("anchor %v popup %v current %v", anchor, popup, cur)
				if !ok || popup.X < 15 || popup.X+popup.W > float32(width-15) || popup.W != min(300, float32(width-32)) || popup.Y != anchor.Y+anchor.H {
					t.Fatalf("off anchor %v", popup)
				}
				capturePhone(t, tt, fmt.Sprintf("filter-%d-%t", width, dark))
				click("治愈")
				if query() != "治愈" {
					t.Fatal(query())
				}
				click("地区")
				tt.Key(0, ui.KeyEscape)
				tt.Advance(time.Second)
				if _, ok := tt.Find("地区筛选项"); ok || query() != "治愈" {
					t.Fatal("back changed selection")
				}
				// The filter strip scrolls horizontally when fallback fonts
				// make the last button extend past the viewport.
				tt.Scroll(ui.Point{X: anchor.X + anchor.W/2, Y: anchor.Y + anchor.H/2}, 100, 0)
				tt.Advance(time.Second)
				if reset, found := tt.Find("重置"); !found || reset.X < 16 || reset.X+reset.W > float32(width-16)+1 {
					t.Fatalf("reset outside filter strip after scrolling: %v", reset)
				}
				click("重置")
				if query() != "all" {
					t.Fatal(query())
				}
				click("网格")
				click("倒序")
				if rect, ok := tt.Find("第 112 集"); !ok || rect.W != 48 || rect.H != 40 {
					t.Fatal(rect)
				}
				click("第 112 集")
				if selected != 111 {
					t.Fatal(selected)
				}
				click("51-100")
				click("第 100 集")
				if selected != 99 {
					t.Fatal(selected)
				}
				click("定位当前集")
				if _, ok := tt.Find("正在播放 第 103 集"); !ok {
					t.Fatal("did not refocus")
				}

			})
		}
	}
}

func TestPhoneMetadata(t *testing.T) {
	c := newAPIClient("https://site.example", "")
	var calls []string
	c.http.Transport = updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.RequestURI())
		switch r.URL.Path {
		case "/api/tmdb-details":
			return updateResponse(200, `{"tmdbId":"tv:9","backdrop":"https://image.example/bg.jpg"}`), nil
		case "/api/tmdb/episodes":
			return updateResponse(200, `{"episodes":[{"episode_number":3,"name":"重逢"},{"episode_number":1,"name":"第1集"}]}`), nil
		case "/api/danmaku/search":
			return updateResponse(200, `{"animes":[{"animeId":18,"animeTitle":"剧 第2季"}]}`), nil
		case "/api/danmaku/episodes":
			return updateResponse(200, `{"bangumi":{"episodes":[{"episodeTitle":"【站点】 第2话 晨光"},{"episodeTitle":"第1话 夜晚"}]}}`), nil
		}
		return updateResponse(404, "{}"), nil
	})
	d := &searchResult{Title: "剧 第2季", Episodes: []string{"1", "2", "3"}, EpisodeTitles: []string{"第1集", "第2集", "第3集"}}
	bg, n := c.episodeMetadata(context.Background(), d, settings{}, phoneCorrection{}, true, true)
	if bg == "" || n[2] != "重逢" || len(n) != 1 || len(calls) != 2 || calls[1] != "/api/tmdb/episodes?id=9&season=2" {
		t.Fatal(bg, n, calls)
	}
	d.TypeName = "动画"
	_, n = c.episodeMetadata(context.Background(), d, settings{}, phoneCorrection{}, true, true)
	if n[0] != "夜晚" || n[1] != "晨光" {
		t.Fatal(n)
	}
	calls = nil
	bg, n = c.episodeMetadata(context.Background(), d, settings{DisableBackdrop: true, DisableEpisodeTitles: true}, phoneCorrection{}, true, true)
	if len(calls) != 0 || len(n) != 0 || bg != "" {
		t.Fatal(calls, n, bg)
	}
	_, n = c.episodeMetadata(context.Background(), d, settings{DisableBackdrop: true}, phoneCorrection{ID: 5, Start: 2, Season: 4}, false, true)
	if n[1] != "重逢" || len(calls) != 1 || !strings.Contains(calls[0], "id=5&season=4") {
		t.Fatal(calls, n)
	}
	d.EpisodeTitles = []string{"s02e12", "S01E03", "OVA 1.5"}
	v := newEpisodeView(d, 0)
	if len(v.groups) != 3 || v.groups[0].label != "S01" || v.group.Peek() != 1 || v.groups[2].label != "其他" || compactEpisode(d, 2) != "OVA 1.5" || compactEpisode(d, 1) != "03" {
		t.Fatal(v.groups)
	}
}

func TestPhoneCategoryTree(t *testing.T) {
	items := []catalogOption{{ID: "a", Name: "甲"}, {ID: "b", Name: "乙"}, {ID: "1", Name: "一", PID: "a"}, {ID: "2", Name: "二", PID: "b"}, {ID: "3", Name: "三", PID: "b"}}
	tree := phoneCategories(items, "3", true)
	if tree.parent != "b" || tree.selected != "3" {
		t.Fatal(tree)
	}
	chosen := ui.NewSignal(tree.selected)
	tt := ui.NewTester(func() { ui.Column().Style(pageStyle).Children(func() { tree.render(chosen) }) }, 320, 700)
	defer tt.Close()
	if tt.Click("甲") != nil || chosen.Peek() != "1" || tt.Click("乙") != nil || chosen.Peek() != "2" {
		t.Fatal(tt.Texts(), chosen.Peek())
	}
}

func TestEpisodeFilteringPreservesIndices(t *testing.T) {
	d := &searchResult{Episodes: make([]string, 6), EpisodeTitles: []string{"第1集", "预告", "花絮 3", "第4集", "", "预告"}}
	f := episodeFilter{Rules: []episodeRule{{"预告", false, true}, {`花絮 \d+`, true, true}, {"第4", false, false}}}
	hidden := f.hidden(d)
	if len(hidden) != 3 || nextVisible(0, 6, hidden) != 3 || nextVisible(4, 6, hidden) != 6 {
		t.Fatal(hidden)
	}
	f.Reverse = true
	if h := f.hidden(d); !h[0] || h[1] || h[4] {
		t.Fatal(h)
	}
	d.short = true
	if len(f.hidden(d)) != 0 {
		t.Fatal("short drama uses its own navigation")
	}
}

func TestPhoneProgressIsolation(t *testing.T) {
	store := &deviceStore{dir: t.TempDir()}
	h := newEpisodeHistory(store, "site", "alice")
	d := searchResult{Source: "a", Title: "同名", Year: "2025", Episodes: make([]string, 3)}
	key := progressIdentity(&d)
	first := h.checkpoint(key, 1, 13)
	second := h.checkpoint(key, 2, 35)
	if first() != nil || second() != nil {
		t.Fatal("checkpoint")
	}
	d.Source = "b"
	restored := newEpisodeHistory(store, "site", "alice")
	if restored.position(progressIdentity(&d), 1) != 13 || restored.position(key, 2) != 35 || restored.position(key, 0) != 0 {
		t.Fatal(restored.shows)
	}
	if newEpisodeHistory(store, "site", "bob").position(key, 2) != 0 || newEpisodeHistory(store, "other", "alice").position(key, 1) != 0 {
		t.Fatal("wrong scope")
	}
	d.Year = "2026"
	if key == progressIdentity(&d) {
		t.Fatal("wrong year")
	}
	for i := range 25 {
		h.shows[fmt.Sprint(i)] = map[int]episodeCheckpoint{1: {10, int64(i + 1)}}
	}
	h.prune(26)
	if len(h.shows) != 20 || h.position("0", 1) != 0 {
		t.Fatal(h.shows)
	}
	h.prune(time.Now().Add(121 * 24 * time.Hour).Unix())
	if len(h.shows) != 0 {
		t.Fatal("stale progress")
	}
}

func TestLocalDownloadPermission(t *testing.T) {
	cfg := androidHomeConfig{StorageType: "localstorage", EnableOfflineDownload: true}
	if cfg.downloads() {
		t.Fatal("missing server permission")
	}
	cfg.CanManageOfflineDownload = true
	if !cfg.downloads() || cfg.canAdmin() {
		t.Fatal("local download and admin permissions must be independent")
	}
}

func TestPhoneDisplayAndMenu(t *testing.T) {
	a := &app{store: &deviceStore{dir: t.TempDir()}, router: ui.NewRouter("/"), api: newAPIClient("https://site.example", ""), username: ui.NewSignal("用户"), mobileConfig: ui.NewSignal(androidHomeConfig{StorageType: "redis", ManageUsersRole: "admin", EnableOfflineDownload: true, CanManageOfflineDownload: true}), update: newReleaseUpdateUI(), unread: ui.NewSignal(120)}
	a.update.release.Set(releaseManifest{Version: "1.2.3"})
	tt := ui.NewTester(func() {
		a.mobileBrowseShell("首页", func() { ui.Column().Style(pageStyle).Children(a.phoneDisplaySettings) })
	}, 320, 700)
	defer tt.Close()
	for _, label := range []string{"禁用背景图渲染 · 关", "禁用分集名获取 · 关", "我的"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
	}
	if p := a.store.loadSettings(); !p.DisableBackdrop || !p.DisableEpisodeTitles {
		t.Fatal(p)
	}
	if !tt.HasText("99+") || !tt.HasText("1.2.3") || !tt.HasText("离线下载") {
		t.Fatal(tt.Texts())
	}
	menu, ok := tt.Find("用户菜单")
	if !ok || menu.W != 224 || menu.Y+menu.H > 700 || tt.HasText("账号与设置") || !tt.HasText("登出") {
		t.Fatal(menu)
	}
	t.Log("menu", menu)
	capturePhone(t, tt, "menu-320")
	a.mobileConfig.Set(androidHomeConfig{StorageType: "localstorage"})
	tt.Advance(time.Second)
	if tt.HasText("通知中心") || tt.HasText("管理面板") || tt.HasText("离线下载") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("设置"); err != nil || a.router.Path() != "/settings" {
		t.Fatal(err, a.router.Path())
	}
}

func TestPhoneLiveNavigation(t *testing.T) {
	ch := []liveItem{{Group: "体育", URL: "1"}, {Group: "新闻", URL: "2"}, {Group: "体育", URL: "3"}, {Group: "体育"}, {Group: "体育", URL: "4"}}
	if p, n := adjacentChannels(ch, 2, "体育", ""); p != 0 || n != 4 {
		t.Fatal(p, n)
	}
	a := &app{router: ui.NewRouter("/web-live")}
	tt := ui.NewTester(func() {
		ui.Column().Style(pageStyle).Children(func() {
			a.webRooms([]webChannel{{Name: "A", Platform: "huya", RoomID: "123"}, {Name: "B", Platform: "douyin", RoomID: "44"}}, ui.NewSignal(""), ui.NewSignal("全部平台"))
		})
	}, 320, 700)
	defer tt.Close()
	for _, label := range []string{"网络直播 平台", "虎牙 · 1 个房间", "A 123"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
		tt.Advance(time.Second)
	}
	if tt.HasExactText("B") || a.router.Location() != "/web-live/watch?platform=huya&roomId=123" {
		t.Fatal(a.router.Location(), tt.Texts())
	}
}

func TestPhoneAdminChanges(t *testing.T) {
	var data, current adminSnapshot
	raw := `{"Role":"admin","Config":{"ThemeConfig":{"customCSS":"keep","enableCache":true},"SourceConfig":[{"key":"one","from":"custom","proxyMode":true}],"LiveConfig":[{"key":"tv","proxyMode":"full"}]}}`
	for _, out := range []*adminSnapshot{&data, &current} {
		if err := json.Unmarshal([]byte(raw), out); err != nil {
			t.Fatal(err)
		}
	}
	patch, err := adminPatch(data, current, "theme", map[string]any{"rateBadgeStyle": "medal"})
	if err != nil || string(patch.(map[string]json.RawMessage)["customCSS"]) != `"keep"` {
		t.Fatal(patch, err)
	}
	if _, err = adminPatch(data, current, "theme", map[string]any{"homeBackgroundImage": "file:///bad"}); err == nil {
		t.Fatal("invalid URL")
	}
	current.Config.SourceConfig[0].Disabled = true
	if _, err = adminPatch(data, current, "source", nil); err == nil {
		t.Fatal("stale source")
	}
	current.Role = "user"
	if _, err = adminPatch(data, current, "category", nil); err == nil {
		t.Fatal("role changed")
	}
	category := adminSource{Type: "tv", Query: "国产"}
	if category.identity("category") != "国产:tv" || category.action("category", "disable")["query"] != "国产" {
		t.Fatal(category)
	}
}

func TestPhonePlaybackLock(t *testing.T) {
	a := &app{fullscreen: ui.NewSignal(true)}
	state := ui.NewSignal(platformVideoState{Ready: true, Playing: true, Duration: time.Minute})
	want := ui.NewSignal(true)
	seeks := 0
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			a.androidVideoControls(nil, androidPlayback{title: longFixture}, false, state, ui.NewSignal(""), ui.NewSignal(.25), want, ui.NewSignal(false), ui.NewSignal(0), nil, func() {}, func() { want.Set(!want.Peek()) }, func(int) {}, func() { seeks++ }, 10, func(int64) {})
		})
	}, 700, 320)
	defer tt.Close()
	if _, ok := tt.Find("保存视频截图"); !ok {
		t.Fatal("landscape capture absent")
	}
	if err := tt.Click("锁定画面"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if _, ok := tt.Find("播放进度"); ok {
		t.Fatal("locked controls still visible")
	}
	p := ui.Point{X: 240, Y: 145}
	tt.FingerDown(p)
	tt.FingerMove(ui.Point{X: 500, Y: 145})
	tt.FingerUp(ui.Point{X: 500, Y: 145})
	for range 2 {
		tt.FingerDown(p)
		tt.FingerUp(p)
		tt.Advance(80 * time.Millisecond)
	}
	if seeks != 0 || !want.Peek() {
		t.Fatal("lock leaked gesture")
	}
	if err := tt.Click("解锁画面"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Millisecond)
	if _, ok := tt.Find("暂停"); !ok {
		t.Fatal("controls not restored")
	}
}

func TestAggregateBadges(t *testing.T) {
	var group []searchResult
	for i, n := range []int{0, 5, 4, 4, 5, 4} {
		group = append(group, searchResult{SourceName: []string{"甲", "乙", "甲", "乙", "", "乙"}[i], Episodes: make([]string, n)})
	}
	if b := aggregateBadges(group[:5], "2025"); b.source != "2 个片源" || b.episodes != 5 {
		t.Fatal(b)
	}
	if b := aggregateBadges(group, "2025"); b.episodes != 4 {
		t.Fatal(b)
	}
}

func TestPhoneRemote(t *testing.T) {
	var sent []map[string]any
	tt := ui.NewTester(func() {
		ui.Column().Style(pageStyle).Children(func() {
			remoteControls([]remoteDevice{{"one", "客厅", "/tv"}, {"two", "卧室", "/tv"}}, ui.NewSignal(""), ui.NewSignal(false), func(path string, p map[string]any) {
				if path != "/api/tv-remote/key" || p["deviceId"] != "two" {
					t.Fatal(path, p)
				}
				sent = append(sent, p["command"].(map[string]any))
			})
		})
	}, 320, 700)
	defer tt.Close()
	for _, l := range []string{"卧室 · /tv", "遥控确认", "3"} {
		if err := tt.Click(l); err != nil {
			t.Fatal(err)
		}
	}
	rect, ok := tt.Find("遥控右")
	if !ok || rect.X+rect.W > 320 {
		t.Fatal(rect)
	}
	point := ui.Point{X: rect.X + 12, Y: rect.Y + 12}
	tt.Touch(1, ui.TouchBegan, point)
	tt.Advance(380 * time.Millisecond)
	if len(sent) != 3 || sent[0]["key"] != "ok" || sent[1]["digit"] != "3" || sent[2]["key"] != "right" || sent[2]["repeat"] != false {
		t.Fatal(sent)
	}
	tt.Advance(130 * time.Millisecond)
	tt.Touch(1, ui.TouchCanceled, point)
	tt.Advance(time.Second)
	if len(sent) != 4 || sent[3]["repeat"] != true {
		t.Fatal(sent)
	}
}

func TestPhoneFilterEdge(t *testing.T) {
	var region func() string
	tt := ui.NewTester(func() {
		ui.Column().Style(pageStyle, s.Padding(16)).Children(func() {
			ui.Box().Style(s.Height(560))
			q := discoverFilters("anime")
			region = func() string { return q().Get("region") }
		})
	}, 320, 700)
	defer tt.Close()
	if err := tt.Click("地区"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	panel, ok := tt.Find("地区筛选项")
	anchor, _ := tt.Find("地区")
	t.Log("region", panel, anchor)
	if !ok || panel.Y+panel.H > anchor.Y+1 || panel.Y < 16 || panel.X+panel.W > 304 {
		t.Fatal(panel, anchor)
	}
	tt.Scroll(ui.Point{X: panel.X + 50, Y: panel.Y + 100}, 0, 200)
	tt.Advance(time.Second)
	if err := tt.Click("澳大利亚"); err != nil || region() != "澳大利亚" {
		t.Fatal(err, region())
	}
}

func TestPhoneEpisodeInnerScroll(t *testing.T) {
	d := &searchResult{Episodes: make([]string, 500)}
	outer := ui.NewScrollState()
	tt := ui.NewTester(func() {
		ui.ScrollView().TrackScroll(outer).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
				ui.Box().Style(s.Height(610))
				newEpisodeView(d, 448).render(d, 448, func(int) {}, false)
			})
		})
	}, 320, 700)
	defer tt.Close()
	tt.Advance(time.Second)
	cell, ok := tt.Find("正在播放 第 449 集")
	panel, _ := tt.Find("分集列表")
	if !ok || cell.Y < panel.Y || cell.Y+cell.H > panel.Y+panel.H+1 || outer.Y() != 0 {
		t.Fatal(panel, cell, outer.Y())
	}
}

func TestFavoriteCardProgressAndHold(t *testing.T) {
	a := &app{router: ui.NewRouter("/favorites"), mobileConfig: ui.NewSignal(androidHomeConfig{})}
	e := libraryEntry{Source: "site", ID: "42"}
	e.Title, e.TotalEpisodes, e.Year = longFixture, 112, "2025"
	opened := false
	tt := ui.NewTester(func() {
		a.cardActions()
		ui.Column().Style(s.Width(90)).Children(func() {
			a.favoriteCard(e, ui.NewSignalFunc(map[string]int{"other+42": 12, "site+42": 103}, nil), func() { opened = true }, func(close func()) { ui.Button("取消收藏").OnClick(close) })
		})
	}, 320, 700)
	defer tt.Close()
	if !tt.HasText("103/112") || !tt.HasText("25年") {
		t.Fatal(tt.Texts())
	}
	point := ui.Point{X: 45, Y: 72}
	tt.FingerDown(point)
	tt.Advance(time.Second)
	tt.FingerUp(point)
	tt.Advance(time.Second)
	if opened || !tt.HasText("取消收藏") || !tt.HasText("立即播放") {
		t.Fatal(opened, tt.Texts())
	}
}
