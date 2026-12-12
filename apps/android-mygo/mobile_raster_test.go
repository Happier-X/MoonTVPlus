package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Set MYGO_PHONE_CAPTURE to an existing directory for local inspection.
// These are isolated native components with test fixtures, not device shots.
func TestPhoneRaster(t *testing.T) {
	capture := func(tt *ui.Tester, name string) {
		t.Helper()
		tt.Advance(time.Second)
		frame := tt.Image()
		if frame.Bounds().Dx() != 390 || frame.Bounds().Dy() != 844 {
			t.Fatal(frame.Bounds())
		}
		colors := map[uint32]bool{}
		for y := 0; y < 844; y += 3 {
			for x := 0; x < 390; x += 3 {
				c := frame.RGBAAt(x, y)
				colors[uint32(c.R)<<16|uint32(c.G)<<8|uint32(c.B)] = true
			}
		}
		if len(colors) < 12 {
			t.Errorf("%s rendered only %d colors", name, len(colors))
		}
		if dir := os.Getenv("MYGO_PHONE_CAPTURE"); dir != "" {
			f, err := os.Create(filepath.Join(dir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err = png.Encode(f, frame); err != nil {
				t.Fatal(err)
			}
		}
	}
	cfg := androidHomeConfig{SiteName: "MoonTVPlus", StorageType: "redis", ManageUsersRole: "admin", CanWatchLive: true, CanWatchWebLive: true, AdvancedRecommendationEnabled: true}
	cfg.WatchRoom.Enabled = true
	a := &app{mobileConfig: ui.NewSignal(cfg), api: newAPIClient("https://site.example", ""), username: ui.NewSignal("管理员"), router: ui.NewRouter("/"), notice: ui.NewSignal(""), fullscreen: ui.NewSignal(false)}
	tt := ui.NewTester(func() {
		theme := ui.LightTheme().WithAccent(s.Hex("#15803d"))
		theme.Background = s.Hex("#f9fafb")
		theme.Text = s.Hex("#111827")
		theme.Surface = s.Hex("#ffffff")
		ui.Current().SetTheme(theme)
		a.mobileBrowseShell("首页", func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12, 8), s.Gap(12)).Children(func() {
				ui.Row().Style(rowStyle, s.Gap(8), s.Justify(s.End)).Children(func() {
					homeAction("直链播放", menuIconPaths["直链播放"], func() {})
					homeAction("源站寻片", "M3 5h18 M3 12h9 M3 19h9 M16 10l6 5-6 5z", func() {})
				})
				a.continueHeading(ui.NewSignal(false), ui.NewSignal(false))
				a.androidHomeContinueCards([]libraryEntry{{NewEpisodes: 2, playRecord: playRecord{Title: "一段很长的影片标题，用于检查截断", Index: 3, TotalEpisodes: 10, PlayTime: 88.5, TotalTime: 151}}, {playRecord: playRecord{Title: "第二部", Index: 1, TotalEpisodes: 5, PlayTime: 3, TotalTime: 50}}})
				for _, name := range []string{"热门电影", "热门剧集"} {
					a.homeHeading(name, "/browse/movie")
					homeShelf(name, 96, []string{"片名", "较长的片名检查换行", "第三部", "第四部"}, func(title string) { homeCard(title, "2025 · 评分 8.5", "", 2.0/3, func() {}) })
				}
			})
		})
	}, 390, 844)
	defer tt.Close()
	capture(tt, "home")
	if err := tt.Click("我的"); err != nil {
		t.Fatal(err)
	}
	capture(tt, "account")
	if !tt.HasText("通知中心") || !tt.HasText("用户管理") {
		t.Fatal("missing account entries")
	}
	search := ui.NewTester(func() {
		theme := ui.DarkTheme().WithAccent(s.Hex("#4ade80"))
		theme.Background = s.Hex("#030712")
		theme.Surface = s.Hex("#111827")
		ui.Current().SetTheme(theme)
		a.query = ui.NewSignal("片名")
		a.busy = ui.NewSignal(false)
		ui.Column().Style(pageStyle).Children(func() {
			a.mobileSearchField(func() {})
			items := []searchResult{{Title: "片名", Year: "2025", Source: "来源甲", ID: "a"}, {Title: "片名", Year: "2025", Source: "来源乙", ID: "b"}, {Title: "片名外传", Year: "2024", Source: "来源丙", ID: "c"}}
			a.mobileResults([]searchResult{items[0], items[2]}, items)
		})
	}, 390, 844)
	defer search.Close()
	if err := search.Click("片名 2025 · 2 个片源"); err != nil {
		t.Fatal(err)
	}
	capture(search, "sources")
	watch := ui.NewTester(func() {
		ui.Current().SetTheme(ui.DarkTheme().WithAccent(s.Hex("#4ade80")))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8)).Children(func() {
			a.androidVideoFrame().Label("视频画面")
			ui.Text("选集").Style(titleStyle)
			androidEpisodeChoices(&searchResult{Episodes: make([]string, 10)}, 1, 0, 10, func(int) {})
		})
	}, 390, 844)
	defer watch.Close()
	capture(watch, "episodes")
}
