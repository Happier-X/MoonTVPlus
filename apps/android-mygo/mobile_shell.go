package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

func (a *app) mobileBrowseShell(title string, content func()) {
	cfg := a.mobileConfig
	menu := ui.NewSignal(false)
	width := ui.NewSignal(66)
	if a.win != nil {
		resize := func() { w, _ := a.win.Size(); width.Set(max(60, w/5)) }
		resize()
		ui.OnCleanup(a.win.OnResize(resize))
	}
	cell := s.Of(s.Shrink(0), s.Dynamic(func() s.Attr { return s.Width(width.Get()) }))
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(rowStyle, s.Padding(0, 8), s.Background(s.Palette.Surface), s.Shrink(0)).Children(func() {
			playbackIconButton("搜索", playbackIcon("M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0 M15 15l6 6"), s.Palette.Text, func() { a.notice.Set(""); a.router.Push("/search") })
			ui.ButtonBase().Label("返回首页").Style(equalCellStyle).OnClick(func() {
				if a.router.Path() != "/" {
					a.router.Replace("/")
				}
			}).Children(func() {
				ui.Text(func() string { return firstNonempty(cfg.Get().SiteName, "MoonTVPlus") }).Role(ui.RoleHeading).Level(1).Style(brandStyle, s.FontSize(20), s.SingleLine(true), s.TextAlign(s.Center), s.Width(s.Fill))
			})
			playbackIconButton("我的", playbackIcon("M16 7a4 4 0 1 1-8 0 4 4 0 1 1 8 0 M4 21v-2a6 5 0 0 1 6-5h4a6 5 0 0 1 6 5v2"), s.Palette.Accent, func() { menu.Set(true) })
		})
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(content)
		ui.Row().Role(ui.RoleScroll).Label(title+"导航").Style(rowStyle, s.Overflow(s.ScrollX), s.Background(s.Palette.Surface), s.Gap(0), s.Shrink(0)).Children(func() {
			a.browseTabStyled("首页", "/", "M3 11l9-8 9 8v9h-6v-6H9v6H3z", cell)
			for _, c := range browseCategories {
				a.browseTabStyled(c.label, c.path(), c.icon, cell)
			}
			ui.Dynamic(func() {
				c := cfg.Get()
				if c.CanWatchLive {
					a.browseTabStyled("电视直播", "/live", "M3 5h18v14H3z M10 9l5 3-5 3z", cell)
				}
				if c.CanWatchWebLive {
					a.browseTabStyled("网络直播", "/web-live", "M2 12h20 M12 2a10 10 0 1 0 0 20 10 10 0 1 0 0-20 M12 2q-9 10 0 20 9-10 0-20", cell)
				}
				if a.categories != nil && len(a.categories.Get()) > 0 {
					a.browseTabStyled("自定义", "/custom", "M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 17h7 M17 14v7", cell)
				}
				if c.WatchRoom.Enabled {
					a.browseTabStyled("观影室", "/watch-room", "M3 4h18v13H3z M8 21h8 M12 17v4 M10 8l5 3-5 3z", cell)
				}
				if c.AdvancedRecommendationEnabled {
					a.browseTabStyled("高级推荐", "/advanced", "M12 3l2.8 5.7 6.2 .9-4.5 4.4 1.1 6.2L12 17.3l-5.6 2.9 1.1-6.2L3 9.6l6.2-.9z", cell)
				}
			})
		})
	})
	mobile.Sheet(menu, mobile.SheetOptions{Label: "我的", Detents: []float32{.64, .92}}, func() {
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
				ui.Text(func() string { return firstNonempty(a.username.Get(), "我的") }).Style(titleStyle)
				ui.Row().Style(rowStyle).Children(func() {
					for _, v := range []struct{ name, path string }{{"我的收藏", "/favorites"}, {"观看历史", "/history"}} {
						ui.Button(v.name).Style(touchStyle, equalCellStyle).OnClick(func() { menu.Set(false); a.router.Push(v.path) })
					}
				})
				ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() { a.mobileExtras(menu) })
				ui.Button("账号与设置").Style(primaryStyle).OnClick(func() { menu.Set(false); a.router.Push("/account") })
				ui.Show(func() bool { return cfg.Get().Announcement != "" }, func() {
					ui.Column().Style(sectionStyle).Children(func() {
						ui.Text("站点公告").Style(s.FontWeight(s.Bold))
						ui.Text(func() string { return plainDescription(cfg.Get().Announcement) }).Style(mutedStyle, s.FontSize(14))
					})
				})
			})
		})
	})
}

func (a *app) mobileExtras(menu *ui.Signal[bool]) {
	ui.Dynamic(func() {
		c := a.mobileConfig.Get()
		link := func(name, path string) {
			ui.Button(name).Style(touchStyle).OnClick(func() {
				if menu != nil {
					menu.Set(false)
				}
				a.router.Push(path)
			})
		}
		if c.WatchRoom.Enabled {
			link("观影室", "/watch-room")
		}
		if a.categories != nil && len(a.categories.Get()) > 0 {
			link("自定义", "/custom")
		}
		if c.canAdmin() {
			link("用户管理", "/admin/users")
		}
		if c.downloads() {
			link("离线任务", "/downloads")
		}
		if menu != nil {
			link("短剧", "/shorts")
			link("直链播放", "/direct")
		}
		if strings.HasPrefix(a.api.base, "https://") {
			link("扫码授权", "/scan-login")
		}
		if c.StorageType != "" && c.StorageType != "localstorage" {
			link("账号安全", "/security")
		}
		if c.CanWatchLive {
			link("电视直播", "/live")
		}
		if c.AdvancedRecommendationEnabled {
			link("高级推荐", "/advanced")
		}
		if c.CanWatchWebLive {
			link("网络直播", "/web-live")
		}
	})
}
