package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) mobileBrowseShell(title string, content func()) {
	cfg := a.mobileConfig
	menu := ui.NewSignal(false)
	size := ui.Current().Size()
	cell := s.Of(s.Shrink(0), s.Dynamic(func() s.Attr { return s.Width(size.Get().Width / 5) }))
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(rowStyle, s.Height(48), s.Padding(0, 16), s.Background(s.Palette.Surface), s.Shrink(0)).Children(func() {
			headerButton("搜索", searchGlyph, s.Palette.Text, func() { a.notice.Set(""); a.router.Push("/search") })
			ui.ButtonBase().Label("返回首页").Style(equalCellStyle).OnClick(func() {
				if a.router.Path() != "/" {
					a.router.Replace("/")
				}
			}).Children(func() {
				ui.Text(func() string { return firstNonempty(cfg.Get().SiteName, "MoonTVPlus") }).Role(ui.RoleHeading).Level(1).Style(brandStyle, s.TextColor(s.Palette.Accent), s.FontSize(24), s.SingleLine(true), s.TextAlign(s.Center), s.Width(s.Fill))
			})
			headerButton("我的", accountGlyph, s.Palette.Accent, func() { menu.Set(true) })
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
	safe := ui.Current().SafeArea()
	ui.DialogBase(menu, func(back, panel ui.Element) {
		back.OnClick(func() { menu.Set(false) }).Style(s.Align(s.End), s.Justify(s.Start), s.Dynamic(func() s.Attr { in := safe.Get(); return s.Padding(64+in.Top, 24+in.Right, 16+in.Bottom, 16+in.Left) }))
		panel.OnClick(func() {}).Label("用户菜单").Style(s.Width(224), s.MaxWidth(s.Fill), s.MaxHeight(s.Fill), s.Radius(16), s.Overflow(s.Clip), s.Background(s.Palette.Surface)).Children(func() {
			ui.ScrollView().Style(s.Width(s.Fill), s.Shrink(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(4)).Children(func() {
					ui.Row().Style(rowStyle, s.Padding(10), s.Background(s.Palette.Background), s.Radius(12)).Children(func() {
						ui.Icon(accountGlyph).Style(s.Width(26), s.Height(26), s.TextColor(s.Palette.Accent))
						ui.Text(func() string { return firstNonempty(a.username.Get(), "我的") }).Style(equalCellStyle, s.SingleLine(true), s.FontSize(14), s.FontWeight(s.Bold))
						ui.Text(func() string {
							return map[string]string{"owner": "站长", "admin": "管理员"}[cfg.Get().ManageUsersRole]
						}).Style(mutedStyle, s.FontSize(12))
					})
					link := func(name, path string) { menuAction(name, func() { menu.Set(false); a.router.Push(path) }) }
					ui.Show(func() bool { c := cfg.Get(); return c.StorageType != "" && c.StorageType != "localstorage" }, func() { link("通知中心", "/notifications") })
					link("我的收藏", "/favorites")
					link("观看历史", "/history")
					link("账号与设置", "/account")
					a.mobileExtras(menu)
					ui.Show(func() bool { return cfg.Get().Announcement != "" }, func() {
						ui.Text(func() string { return plainDescription(cfg.Get().Announcement) }).Style(mutedStyle, s.Padding(10), s.FontSize(12))
					})
					menuAction("登出", func() { menu.Set(false); a.signOut() })
				})
			})
		})
	})
}

var accountGlyph = playbackIcon("M16 7a4 4 0 1 1-8 0 4 4 0 1 1 8 0 M4 21v-2a6 5 0 0 1 6-5h4a6 5 0 0 1 6 5v2")
var searchGlyph = playbackIcon("M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0 M15 15l6 6")

func headerButton(label string, icon *ui.SVG, color s.Color, click func()) {
	ui.ButtonBase().Label(label).Style(s.Width(40), s.Height(40), s.Radius(20), s.Align(s.Center), s.Justify(s.Center)).OnClick(click).Children(func() {
		ui.Icon(icon).Style(s.Width(24), s.Height(24), s.TextColor(color))
	})
}
func menuAction(name string, click func()) {
	path := map[string]string{"通知中心": "M18 8a6 6 0 0 0-12 0v6l-2 3h16l-2-3z M10 21h4", "我的收藏": "M12 3l3 6 6 .8-4.5 4.4 1 6.3-5.5-3-5.5 3 1-6.3L3 10l6-1z", "观看历史": "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0 M12 6v6l4 2", "登出": "M10 4H3v16h7 M10 12h11 M17 8l4 4-4 4", "扫码授权": "M3 9V3h6 M15 3h6v6 M21 15v6h-6 M9 21H3v-6 M3 12h18", "账号与设置": "M3 6h18 M3 12h18 M3 18h18 M8 4v4 M16 10v4 M10 16v4"}[name]
	if path == "" {
		path = "M4 5h16v14H4z M10 9l5 3-5 3z"
	}
	ui.ButtonBase().Label(name).Style(s.Width(s.Fill), s.MinHeight(40), s.Padding(0, 10), s.Radius(10)).OnClick(click).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.Icon(playbackIcon(path)).Style(s.Width(18), s.Height(18), mutedStyle)
			ui.Text(name).Style(s.FontSize(14))
		})
	})
}

func (a *app) mobileExtras(menu *ui.Signal[bool]) {
	ui.Dynamic(func() {
		c := a.mobileConfig.Get()
		link := func(name, path string) {
			if menu != nil {
				menuAction(name, func() { menu.Set(false); a.router.Push(path) })
				return
			}
			ui.Button(name).Style(touchStyle).OnClick(func() { a.router.Push(path) })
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
