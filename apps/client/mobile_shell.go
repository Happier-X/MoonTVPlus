package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type phoneTab struct{ label, path, icon string }

func phoneTabs(c androidHomeConfig, custom bool) []phoneTab {
	tabs := []phoneTab{{"首页", "/", "M3 11l9-8 9 8v9h-6v-6H9v6H3z"}}
	for _, cat := range browseCategories {
		tabs = append(tabs, phoneTab{cat.label, cat.path(), cat.icon})
	}
	for _, opt := range []struct {
		enabled           bool
		label, path, icon string
	}{
		{c.CanWatchLive, "电视直播", "/live", "M3 5h18v13H3z M10 9l5 3-5 3z M8 21h8"},
		{c.CanWatchWebLive, "网络直播", "/web-live", menuIconPaths["网络直播"]},
		{c.AdvancedRecommendationEnabled, "高级推荐", "/advanced", "M15 9a6 6 0 1 1-12 0 6 6 0 1 1 12 0 M21 15a6 6 0 1 1-12 0 6 6 0 1 1 12 0"},
		{c.WatchRoom.Enabled, "观影室", "/watch-room", menuIconPaths["用户管理"]},
		{custom, "自定义", "/custom", menuIconPaths["我的收藏"]},
	} {
		if opt.enabled {
			tabs = append(tabs, phoneTab{opt.label, opt.path, opt.icon})
		}
	}
	return tabs
}

func (a *app) mobileBrowseShell(title string, content func()) {
	cfg := a.mobileConfig
	menu := ui.NewSignal(false)
	view := ui.Current()
	size := view.Size()
	nav := ui.NewScrollState()
	tabs := func() []phoneTab { return phoneTabs(cfg.Get(), a.categories != nil && len(a.categories.Get()) > 0) }
	ui.Effect(func() {
		path := a.router.Path()
		for i, tab := range tabs() {
			if tab.path == path {
				nav.ScrollTo(float32(max(0, i-4))*size.Get().Width/5, 0)
				break
			}
		}
	})
	bars := func() bool { return a.fullscreen == nil || !a.fullscreen.Get() }
	cell := s.Of(s.Shrink(0), s.Dynamic(func() s.Attr { return s.Width(size.Get().Width / 5) }))
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Show(bars, func() {
			ui.Row().Style(rowStyle, s.Gap(0), s.Height(48), s.Padding(0, 16), s.Background(s.Palette.Surface), s.Shrink(0)).Children(func() {
				ui.Row().Style(s.Width(88), s.Gap(8)).Children(func() {
					headerButton("搜索", searchGlyph, s.Palette.Text, func() {
						if a.router.Path() != "/search" {
							a.notice.Set("")
							a.router.Push("/search")
						}
					})
					if title == "电视直播" {
						headerButton("返回上一级", upIcon, s.Palette.Text, func() {
							if a.router.CanGoBack() {
								a.router.Back()
							} else {
								a.router.Replace("/")
							}
						})
					}
				})
				ui.ButtonBase().Label("返回首页").Style(equalCellStyle).OnClick(func() {
					if a.router.Path() != "/" {
						a.router.Replace("/")
					}
				}).Children(func() {
					ui.Text(func() string { return firstNonempty(cfg.Get().SiteName, "MoonTVPlus") }).Role(ui.RoleHeading).Level(1).Style(brandStyle, s.TextColor(s.Palette.Accent), s.FontSize(24), s.SingleLine(true), s.TextAlign(s.Center), s.Width(s.Fill))
				})
				ui.Dynamic(func() {
					if view.Theme().Dark {
						headerButton("切换浅色", sunGlyph, s.Palette.Text, func() { a.setTheme(mygo.ThemeLight) })
					} else {
						headerButton("切换深色", moonGlyph, s.Palette.Text, func() { a.setTheme(mygo.ThemeDark) })
					}
				})
				ui.Box().Style(s.Width(8))
				ui.Box().Style(s.Width(40), s.Height(40)).Children(func() {
					headerButton("我的", accountGlyph, s.Palette.Accent, func() { menu.Set(true) })
					ui.Dynamic(func() {
						color := s.Hex("#eab308")
						if a.unread != nil && cfg.Get().hasInbox() && a.unread.Get() > 0 {
							color = s.Hex("#ef4444")
						} else if a.pendingUpdate() == "" {
							return
						}
						ui.Box().Label("新消息提醒").PassThrough(true).Style(s.Position(s.Absolute), s.Top(2), s.Right(2), s.Width(8), s.Height(8), s.Radius(4), s.Background(color))
					})
				})
			})
		})
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			phoneBackground(func() string {
				if !bars() || strings.HasPrefix(a.router.Path(), "/play") {
					return ""
				}
				return cfg.Get().HomeBackgroundImage
			}, true)
			content()
		})
		ui.Show(bars, func() {
			ui.Row().TrackScroll(nav).Role(ui.RoleScroll).Label(title+"导航").Style(rowStyle, s.Overflow(s.ScrollX), s.Background(s.Palette.Surface), s.Gap(0), s.Shrink(0)).Children(func() {
				ui.Dynamic(func() {
					for _, t := range tabs() {
						a.browseTabStyled(t.label, t.path, t.icon, cell)
					}
				})
			})
		})
	})
	safe := ui.Current().SafeArea()
	ui.DialogBase(menu, func(back, panel ui.Element) {
		if a.unread != nil && cfg.Peek().hasInbox() {
			a.loadUnread()
		}
		back.OnClick(func() { menu.Set(false) }).Style(s.Align(s.End), s.Justify(s.Start), s.Dynamic(func() s.Attr { in := safe.Get(); return s.Padding(64+in.Top, 24+in.Right, 16+in.Bottom, 16+in.Left) }))
		panel.OnClick(func() {}).Label("用户菜单").Style(s.Width(224), s.Shadow(s.BoxShadow{Y: 10, Blur: 24, Color: s.RGBA(0, 0, 0, .2)}), s.MaxWidth(s.Fill), s.MaxHeight(s.Fill), s.Radius(16), s.Overflow(s.Clip), s.Background(s.Palette.Surface)).Children(func() {
			ui.ScrollView().Style(s.Width(s.Fill), s.Shrink(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(4)).Children(func() {
					ui.ButtonBase().Label("个人中心").Style(s.Width(s.Fill), s.Padding(8, 10, 12), s.Background(s.Palette.Background), s.Radius(12)).OnClick(func() { menu.Set(false); a.router.Push("/account") }).Children(func() {
						ui.Row().Style(rowStyle, s.Width(s.Fill)).Children(func() {
							ui.Box().Style(s.Width(44), s.Height(44), s.Radius(22), s.Background(s.Hex("#3b82f6")), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
								ui.Text(func() string {
									name := firstNonempty(strings.TrimSpace(a.username.Get()), "D")
									return strings.ToUpper(string([]rune(name)[0]))
								}).Style(s.TextColor(s.Hex("#ffffff")), s.FontSize(18), s.FontWeight(s.Bold))
								ui.Dynamic(func() {
									role := map[string]string{"owner": "站长", "admin": "管理员"}[cfg.Get().ManageUsersRole]
									if role != "" {
										ui.Text(role).Style(s.Position(s.Absolute), s.Top(36), s.Radius(8), s.Padding(2, 5), s.Background(s.Hex("#1d4ed8")), s.TextColor(s.Hex("#ffffff")), s.FontSize(9))
									}
								})
							})
							ui.Text(func() string { return firstNonempty(a.username.Get(), "我的") }).Style(equalCellStyle, s.SingleLine(true), s.FontSize(14), s.FontWeight(s.Bold))
							ui.Column().Style(s.Align(s.End), s.MaxWidth(62)).Children(func() {
								ui.Text("数据存储").Style(mutedStyle, s.FontSize(10))
								ui.Text(func() string {
									v := cfg.Get().StorageType
									if v == "localstorage" {
										return "本地"
									}
									return v
								}).Style(mutedStyle, s.FontSize(10), s.SingleLine(true))
							})
						})
					})
					link := func(name, path string) { menuAction(name, func() { menu.Set(false); a.router.Push(path) }) }
					ui.Show(func() bool { return cfg.Get().hasInbox() }, func() {
						menuBadge("通知中心", func() { menu.Set(false); a.router.Push("/notifications") }, func() string {
							if a.unread == nil || a.unread.Get() < 1 {
								return ""
							}
							if a.unread.Get() > 99 {
								return "99+"
							}
							return fmt.Sprint(a.unread.Get())
						})
					})
					link("我的收藏", "/favorites")
					menuBadge("设置", func() { menu.Set(false); a.router.Push("/settings") }, a.pendingUpdate)
					ui.Show(func() bool { c := cfg.Get(); return c.canAdmin() && c.StorageType != "localstorage" }, func() { link("管理面板", "/admin/users") })
					ui.Show(func() bool { return cfg.Get().downloads() }, func() { link("离线下载", "/downloads") })
					link("电视访问", "/tv-access")
					a.ecoApps()
					more := ui.NewSignal(false)
					ui.Dynamic(func() {
						label := "更多"
						if more.Get() {
							label = "收起更多"
						}
						menuAction(label, func() { more.Set(!more.Peek()) })
					})
					ui.Show(more, func() {
						link("观看历史", "/history")
						link("账号与设置", "/account")
						link("本机下载", "/phone-downloads")
						link("短剧", "/shorts")
						link("直链播放", "/direct")
						a.mobileExtras(menu)
						ui.Show(func() bool { return cfg.Get().Announcement != "" }, func() {
							ui.Text(func() string { return plainDescription(cfg.Get().Announcement) }).Style(mutedStyle, s.Padding(10), s.FontSize(12))
						})
					})
					menuAction("登出", func() { menu.Set(false); a.signOut() })
					ui.Show(func() bool { return cfg.Get().Version != "" }, func() {
						ui.Text(func() string { return "站点 v" + cfg.Get().Version }).Style(mutedStyle, s.Padding(8), s.FontSize(11))
					})
				})
			})
		})
	})
}

var sunGlyph = playbackIcon("M17 12a5 5 0 1 1-10 0 5 5 0 1 1 10 0 M12 2v2 M12 20v2 M2 12h2 M20 12h2 M5 5l1 1 M18 18l1 1 M5 19l1-1 M18 6l1-1")
var moonGlyph = playbackIcon("M20.9 13.4A9 9 0 0 1 10.6 3.1 9 9 0 1 0 20.9 13.4Z")
var accountGlyph = playbackIcon("M16 7a4 4 0 1 1-8 0 4 4 0 1 1 8 0 M4 21v-2a6 5 0 0 1 6-5h4a6 5 0 0 1 6 5v2")
var searchGlyph = playbackIcon("M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0 M15 15l6 6")

func headerButton(label string, icon *ui.SVG, color s.Color, click func()) {
	ui.ButtonBase().Label(label).Style(s.Width(40), s.Height(40), s.Radius(20), s.Align(s.Center), s.Justify(s.Center)).OnClick(click).Children(func() {
		ui.Icon(icon).Style(s.Width(24), s.Height(24), s.TextColor(color))
	})
}

var menuIconPaths = map[string]string{
	"设置":    "M3 6h18 M3 12h18 M3 18h18 M8 4v4 M16 10v4 M10 16v4",
	"电视访问":  "M3 4h18v13H3z M8 21h8 M12 17v4",
	"本机下载":  "M6 2h12v20H6z M12 6v9 M9 12l3 3 3-3",
	"观影室":   "M3 4h18v13H3z M8 21h8 M12 17v4 M10 8l5 3-5 3z",
	"管理面板":  "M13 8a4 4 0 1 1-8 0 4 4 0 1 1 8 0 M2 21v-2a5 5 0 0 1 5-5h4a5 5 0 0 1 5 5v2 M16 4a4 4 0 0 1 0 8 M18 15q4 1 4 6",
	"账号安全":  "M12 2l8 3v6q0 7-8 11-8-4-8-11V5z M8 12l3 3 5-6",
	"短剧":    "M6 2h12v20H6z M10 8l5 4-5 4z",
	"直链播放":  "M10 14l4-4 M8 12l-3 3a4 4 0 0 0 6 6l3-3 M16 12l3-3a4 4 0 0 0-6-6l-3 3",
	"电视直播":  "M3 6h18v14H3z M8 2l4 4 4-4 M7 10v6 M11 10h6 M11 14h6",
	"网络直播":  "M12 2a10 10 0 1 0 0 20 10 10 0 1 0 0-20 M12 2q-9 10 0 20 9-10 0-20 M2 12h20",
	"高级推荐":  "M12 2l3 7 7 3-7 3-3 7-3-7-7-3 7-3z",
	"离线下载":  "M12 3v12 M7 10l5 5 5-5 M3 15v6h18v-6",
	"自定义":   "M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 17h7 M17 14v7",
	"通知中心":  "M18 8a6 6 0 0 0-12 0v6l-2 3h16l-2-3z M10 21h4",
	"我的收藏":  "M12 3l3 6 6 .8-4.5 4.4 1 6.3-5.5-3-5.5 3 1-6.3L3 10l6-1z",
	"观看历史":  "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0 M12 6v6l4 2",
	"登出":    "M10 4H3v16h7 M10 12h11 M17 8l4 4-4 4",
	"扫码授权":  "M3 9V3h6 M15 3h6v6 M21 15v6h-6 M9 21H3v-6 M3 12h18",
	"更多":    "M4 10l8 8 8-8",
	"收起更多":  "M4 16l8-8 8 8",
	"账号与设置": "M3 6h18 M3 12h18 M3 18h18 M8 4v4 M16 10v4 M10 16v4",
}

func menuAction(name string, click func()) { menuBadge(name, click, nil) }
func menuBadge(name string, click func(), badge func() string) {
	path := menuIconPaths[name]
	if path == "" {
		path = "M4 5h16v14H4z M10 9l5 3-5 3z"
	}
	ui.ButtonBase().Label(name).Style(s.Width(s.Fill), s.MinHeight(40), s.Padding(0, 10), s.Radius(10)).OnClick(click).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.Icon(playbackIcon(path)).Style(s.Width(16), s.Height(16), mutedStyle)
			ui.Text(name).Style(s.FontSize(14), equalCellStyle)
			if badge != nil {
				ui.Show(func() bool { return badge() != "" }, func() {
					ui.Text(badge).Style(s.MaxWidth(100), s.SingleLine(true), s.Radius(10), s.FontSize(11), s.Padding(2, 6), s.Background(s.Hex("#be123c")), s.TextColor(videoInk))
				})
			}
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
		if menu == nil {
			if c.canAdmin() && c.StorageType != "localstorage" {
				link("管理面板", "/admin/users")
			}
			if c.downloads() {
				link("离线下载", "/downloads")
			}
		}
		if c.WatchRoom.Enabled {
			link("观影室", "/watch-room")
		}
		if a.categories != nil && len(a.categories.Get()) > 0 {
			link("自定义", "/custom")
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
