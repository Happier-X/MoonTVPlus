package main

import (
	"context"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
)

func phoneBackground(value func() string, shared ...bool) {
	ui.Dynamic(func() {
		var urls []string
		for _, raw := range strings.Split(value(), "\n") {
			src := strings.TrimSpace(raw)
			if strings.HasPrefix(src, "https://") && isAllowedPlaybackURL(src) {
				urls = append(urls, src)
			}
		}
		if len(urls) > 0 {
			opacity := float32(.225)
			if len(shared) > 0 && shared[0] {
				opacity = .45
			}
			netimage.Image(urls[rand.IntN(len(urls))], netimage.Options{MaxSide: 1280}).PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill), s.Opacity(opacity))
			if len(shared) > 0 && shared[0] {
				view := ui.Current()
				ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill), s.Dynamic(func() s.Attr {
					if view.Theme().Dark {
						return s.Background(s.RGBA(3, 7, 18, .5))
					}
					return s.Background(s.RGBA(255, 255, 255, .5))
				}))
			}
		}
	})
}
func (a *app) pendingUpdate() string {
	if previewLANHTTP == "1" || a.update.release == nil {
		return ""
	}
	return a.update.release.Get().Version
}
func (c androidHomeConfig) hasInbox() bool {
	return c.StorageType != "" && c.StorageType != "localstorage"
}
func (a *app) loadUnread() {
	if a.win == nil {
		return
	}
	a.inboxRevision++
	rev := a.inboxRevision
	a.load(func(ctx context.Context, c *apiClient) func() {
		box, err := requestJSON[inbox](ctx, c, notificationPath)
		return func() {
			if err == nil && rev == a.inboxRevision {
				a.unread.Set(max(0, box.UnreadCount))
			}
		}
	})
}

func (a *app) phoneDisplaySettings() {
	p := a.store.loadSettings()
	problem := ui.NewSignal("")
	toggle := func(label string, initial bool, set func(*settings, bool)) {
		flag := ui.NewSignal(initial)
		ui.Button(func() string {
			if flag.Get() {
				return label + " · 开"
			}
			return label + " · 关"
		}).Style(touchStyle, s.Width(s.Fill)).OnClick(func() {
			next := !flag.Peek()
			saved := a.store.loadSettings()
			set(&saved, next)
			err := a.store.saveSettings(saved)
			problem.Set(humanError(err))
			if err == nil {
				flag.Set(next)
			}
		})
	}
	toggle("禁用背景图渲染", p.DisableBackdrop, func(p *settings, b bool) { p.DisableBackdrop = b })
	toggle("禁用分集名获取", p.DisableEpisodeTitles, func(p *settings, b bool) { p.DisableEpisodeTitles = b })
	if a.alerts != nil && a.mobileConfig.Peek().hasInbox() {
		ui.Button(func() string {
			if a.alerts.Get() {
				return "前台未读提醒 · 开"
			}
			return "前台未读提醒 · 关"
		}).Style(touchStyle, s.Width(s.Fill)).OnClick(func() {
			p := a.store.loadSettings()
			p.PhoneNotifications = !a.alerts.Peek()
			if err := a.store.saveSettings(p); err != nil {
				problem.Set(humanError(err))
				return
			}
			a.alerts.Set(p.PhoneNotifications)
		})
		ui.Text("应用可见时每分钟检查，系统通知只显示未读数量。").Style(mutedStyle)
		a.backgroundInboxSettings()
	}
	toggle("保存电视直播记录", p.SaveLive, func(s *settings, b bool) { s.SaveLive = b })
	toggle("直播分组自动测速", p.LiveSpeed, func(s *settings, b bool) { s.LiveSpeed = b })
	toggle("短剧使用普通播放器布局", p.NoVertical, func(s *settings, b bool) { s.NoVertical = b })
	toggle("禁用自动加载弹幕", !p.autoComments(a.mobileConfig.Peek()), func(s *settings, b bool) { s.DisableDanmaku = &b })
	limit := ui.NewSignal(p.commentLimit())
	ui.Button(func() string {
		if limit.Get() == 0 {
			return "弹幕数量 · 不限"
		}
		return "弹幕数量 · " + strconv.Itoa(limit.Get())
	}).Style(touchStyle, s.Width(s.Fill)).OnClick(func() {
		values := []int{5000, 10000, 0, 1000, 3000}
		next := values[(slices.Index(values, limit.Peek())+1)%len(values)]
		p := a.store.loadSettings()
		p.DanmakuLimit = &next
		err := a.store.saveSettings(p)
		problem.Set(humanError(err))
		if err == nil {
			limit.Set(next)
		}
	})
	ui.Text("重新打开播放页生效。禁用 TMDB 背景会同时停止自动查询剧集 ID。").Style(mutedStyle, s.FontSize(12))
	ui.Text(problem.Get).Style(dangerStyle)
}

func (a *app) ecoApps() {
	open := ui.NewSignal(false)
	menuAction("生态应用", func() { open.Set(true) })
	ui.Dialog(open, func(panel ui.Element) {
		panel.Style(s.Width(300), s.MaxWidth(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
			ui.Text("生态应用").Style(titleStyle)
			status := ui.NewSignal("点按复制 GitHub 下载页")
			ui.Text(status.Get).Style(mutedStyle)
			for _, app := range []struct{ name, path string }{
				{"MoonTVPlus-PC", "MoonTVPlus-PC/releases"}, {"Selene", "Selene-Build/releases"}, {"OrionTV", "OrionTV_Build/tags"}, {"浏览器扩展", "moontvplus-extension/releases"},
			} {
				ui.Button(app.name).Style(touchStyle, s.Width(s.Fill)).OnClick(func() {
					mygo.Clipboard.WriteText("https://github.com/mtvpls/" + app.path)
					status.Set("已复制 " + app.name + " 地址")
				})
			}
			ui.Button("关闭").OnClick(func() { open.Set(false) })
		})
	})
}

type remoteDevice struct{ DeviceID, DeviceName, CurrentPath string }

func (a *app) tvAccess() {
	ui.ScrollView().Style(scrollBodyStyle).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
			ui.Dynamic(func() {
				cfg := a.mobileConfig.Get()
				if cfg.TvboxSubscribeEnabled {
					ui.Button("TVBox 订阅").Style(touchStyle).OnClick(func() { a.router.Push("/tvbox") })
				}
				if !cfg.TVModeEnabled {
					ui.Text("当前部署未开启 TV 模式").Style(mutedStyle)
					return
				}
				ui.Text("电视端打开本站 /tv 后扫码登录").Style(mutedStyle)
				if strings.HasPrefix(a.api.base, "https://") {
					ui.Button("扫码授权").Style(touchStyle).OnClick(func() { a.router.Push("/scan-login") })
				}
				ui.Text("远程电视遥控器").Style(titleStyle)
				t := a.task()
				reload := ui.NewSignal(0)
				selected := ui.NewSignal("")
				refresh := func() { reload.Set(reload.Peek() + 1) }
				ui.Button("刷新电视列表").Style(touchStyle).Disabled(t.busy).OnClick(refresh)
				ui.Dynamic(func() {
					reload.Get()
					listPage(a, func(ctx context.Context, c *apiClient) ([]remoteDevice, error) {
						out, err := requestJSON[struct{ Devices []remoteDevice }](ctx, c, "/api/tv-remote/devices")
						return out.Devices, err
					}, refresh, func(devices []remoteDevice) {
						remoteControls(devices, selected, t.busy, func(path string, payload map[string]any) {
							if a.router.Path() == "/tv-access" {
								t.send("POST", path, payload, "", nil)
							}
						})
						t.feedback()
					})
				})
			})
		})
	})
}

func remoteControls(devices []remoteDevice, selected *ui.Signal[string], busy *ui.Signal[bool], post func(string, map[string]any)) {
	initial := ""
	for _, d := range devices {
		if d.DeviceID == "" {
			continue
		}
		if initial == "" || d.DeviceID == selected.Peek() {
			initial = d.DeviceID
		}
		ui.Button(firstNonempty(d.DeviceName, "电视")+" · "+d.CurrentPath).Style(touchStyle, s.Width(s.Fill)).Disabled(func() bool { return busy.Get() || selected.Get() == d.DeviceID }).OnClick(func() { selected.Set(d.DeviceID) })
	}
	selected.Set(initial)
	if initial == "" {
		ui.Text("没有在线的 Web 电视端")
		return
	}
	send := func(path string, command map[string]any) {
		if !busy.Peek() {
			post("/api/tv-remote/"+path, map[string]any{"deviceId": selected.Peek(), "command": command})
		}
	}
	mobileGrid([]string{"返回", "主页", "菜单", "", "上", "", "左", "确认", "右", "", "下", ""}, 6, func(label string) {
		if label == "" {
			return
		}
		key := map[string]string{"返回": "back", "主页": "home", "菜单": "menu", "上": "up", "左": "left", "确认": "ok", "右": "right", "下": "down"}[label]
		b := ui.Button(label).Label("遥控"+label).Style(touchStyle, s.Width(s.Fill))
		press := func(repeat bool) { send("key", map[string]any{"key": key, "repeat": repeat}) }
		switch key {
		case "up", "down", "left", "right":
			repeatDirection(b, selected, press)
		default:
			b.Disabled(busy).OnClick(func() { press(false) })
		}
	})
	ui.Row().Style(rowStyle, s.Overflow(s.ScrollX)).Children(func() {
		for _, digit := range strings.Split("1234567890", "") {
			ui.Button(digit).Style(touchStyle, s.MinWidth(40), s.Shrink(0)).Disabled(busy).OnClick(func() { send("key", map[string]any{"key": "digit", "digit": digit, "repeat": false}) })
		}
	})
	text := ui.NewSignal("")
	ui.TextInput(text).Placeholder("在电视上输入文字").Label("电视输入").Style(s.Width(s.Fill), s.MinHeight(44))
	ui.Row().Style(rowStyle).Children(func() {
		for _, op := range []struct{ label, mode string }{{"发送", "replace"}, {"退格", "backspace"}, {"清空", "clear"}} {
			ui.Button(op.label).Style(touchStyle, equalCellStyle).Disabled(busy).OnClick(func() {
				value := ""
				if op.mode == "replace" {
					value = text.Peek()
				}
				if op.mode == "clear" {
					text.Set("")
				}
				send("text", map[string]any{"mode": op.mode, "text": value})
			})
		}
	})
}

// Android delivers raw touch plus a synthetic click. Only the former repeats.
// Ignore ticks while a previous command is in flight, and stop on device change.
func repeatDirection(b ui.Element, device *ui.Signal[string], press func(bool)) {
	view := ui.Current()
	var tick, release func()
	var id uint64
	var touched bool
	stop := func() {
		if tick != nil {
			tick()
			tick = nil
		}
	}
	ui.OnCleanup(func() {
		stop()
		if release != nil {
			release()
		}
	})
	ui.OnCleanup(mygo.App.OnDidResignActive(stop))
	b.OnClick(func() {
		if !touched {
			press(false)
		}
	})
	b.OnTouch(func(t ui.Touch) {
		if t.Phase == ui.TouchBegan {
			if release != nil {
				release()
				release = nil
			}
			stop()
			id = t.ID
			touched = true
			target := device.Peek()
			press(false)
			var repeat func()
			repeat = func() {
				if target != device.Peek() {
					return
				}
				press(true)
				tick = view.After(130*time.Millisecond, repeat)
			}
			tick = view.After((360+130)*time.Millisecond, repeat)
			return
		}
		if t.ID != id {
			return
		}
		bounds := b.Bounds()
		if t.Phase >= ui.TouchEnded || t.X < 0 || t.Y < 0 || t.X >= bounds.W || t.Y >= bounds.H {
			stop()
		}
		if t.Phase >= ui.TouchEnded {
			release = view.After(80*time.Millisecond, func() { touched = false })
		}
	})
}
