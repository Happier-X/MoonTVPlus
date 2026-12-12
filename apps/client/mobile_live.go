package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type webChannel struct {
	Key, Name, Platform string
	RoomID              string
}

func (a *app) webLive() {
	if !a.mobileConfig.Peek().CanWatchWebLive {
		ui.Text("没有网络直播权限")
		return
	}
	reload := ui.NewSignal(0)
	filter, platform := ui.NewSignal(""), ui.NewSignal("全部平台")
	ui.Column().Style(pageStyle).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.TextInput(filter).Placeholder("搜索直播间或房间号").Style(equalCellStyle, s.MinHeight(44))
			ui.Button("刷新").Style(touchStyle).OnClick(func() { platform.Set("全部平台"); reload.Set(reload.Peek() + 1) })
		})
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Dynamic(func() {
					reload.Get()
					listPage(a, func(ctx context.Context, c *apiClient) ([]webChannel, error) {
						return requestJSON[[]webChannel](ctx, c, "/api/web-live/sources")
					}, func() { reload.Set(reload.Peek() + 1) }, func(items []webChannel) {
						a.webRooms(items, filter, platform)
					})
				})
			})
		})
	})
}

func (a *app) webStream(platform, id string) {
	if !a.mobileConfig.Peek().CanWatchWebLive {
		ui.Text("没有网络直播权限")
		return
	}
	reload := ui.NewSignal(0)
	ui.Column().Style(pageStyle, a.playPageStyle()).Children(func() {
		ui.Dynamic(func() {
			reload.Get()

			state := ui.NewSignal[*webStreamData](nil)
			problem := ui.NewSignal("")
			a.load(func(ctx context.Context, c *apiClient) func() {
				out, err := c.webStreamData(ctx, platform, id)
				return func() {
					if err != nil {
						problem.Set(humanError(err))
						return
					}
					state.Set(&out)
				}
			})
			ui.Dynamic(func() {
				v := state.Get()
				switch {
				case problem.Get() != "":
					ui.Text(problem.Get()).Style(dangerStyle)
				case v == nil:
					a.phoneLoader()
					ui.Text("正在获取直播流…").Style(mutedStyle)
					return
				default:
					title := firstNonempty(v.Title, v.Name, id)
					ui.Show(func() bool { return !a.fullscreen.Get() }, func() { ui.Text(title).Style(titleStyle); ui.Text(v.Name).Style(mutedStyle) })
					flv := strings.Contains(v.URL, "proxy.flv")
					if flv || !isAllowedPlaybackURL(v.OriginalURL) {
						ui.Text("该房间仅提供 FLV 或不兼容的直播地址，当前系统播放器无法播放。").Style(mutedStyle)
					} else {
						// MediaPlayer cannot send the session cookie to the site's stream proxy.
						a.playVideo(v.OriginalURL, true, title)
					}
					a.externalStream(v.OriginalURL, flv)
				}
				ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
					ui.Button("刷新直播地址").Style(touchStyle).OnClick(func() { reload.Set(reload.Peek() + 1) })
					ui.Button("返回直播间列表").Style(touchStyle).OnClick(a.router.Back)
				})
			})
		})
	})
}

func (a *app) epg(source, id string) {
	if id == "" {
		return
	}
	type program struct{ Start, End, Title string }
	reload := ui.NewSignal(0)
	ui.Text("节目单").Style(titleStyle)
	ui.ScrollView().Style(scrollBodyStyle).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Dynamic(func() {
				reload.Get()
				listPage(a, func(ctx context.Context, c *apiClient) ([]program, error) {
					out, err := requestJSON[struct{ Data struct{ Programs []program } }](ctx, c, "/api/live/epg?"+url.Values{"source": {source}, "tvgId": {id}}.Encode())
					return out.Data.Programs, err
				}, func() { reload.Set(reload.Peek() + 1) }, func(items []program) {
					for _, v := range items {
						ui.Column().Style(sectionStyle).Children(func() { ui.Text(v.Title); ui.Text(v.Start + " – " + v.End).Style(mutedStyle) })
					}
				})
			})
		})
	})
}

func shareableStream(site, raw string) bool {
	u, err := url.Parse(raw)
	base, e := url.Parse(site)
	if err != nil || e != nil || base.Hostname() == "" || u.Scheme != "https" || !isAllowedPlaybackURL(raw) || u.Fragment != "" || strings.Contains(raw, "\\") || strings.EqualFold(u.Hostname(), base.Hostname()) || privateHost(u.Hostname()) || !strings.Contains(u.Hostname(), ".") {
		return false
	}
	for k := range u.Query() {
		switch strings.ToLower(k) {
		case "auth", "cookie", "authorization":
			return false
		}
	}
	return true
}

type webStreamData struct{ Title, Name, OriginalURL, URL string }

func (c *apiClient) webStreamData(ctx context.Context, platform, id string) (webStreamData, error) {
	return requestJSON[webStreamData](ctx, c, "/api/web-live/stream?"+url.Values{"platform": {platform}, "roomId": {id}}.Encode())
}
func (a *app) externalStream(raw string, flv bool) {
	if shareableStream(a.api.base, raw) {
		ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
			t := a.task()
			confirm := ui.NewSignal(false)
			ui.Button("用其他播放器打开").Style(touchStyle).Disabled(t.busy).OnClick(func() { confirm.Set(true) })
			ui.AlertDialog(confirm, "打开直播", "所选应用将获得临时直播地址。请选择可信的播放器。", ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "选择播放器", OnClick: func() {
				t.busy.Set(true)
				ctx, cancel := context.WithTimeout(t.ctx, 8*time.Second)
				a.runRequest(ctx, cancel, func(ctx context.Context, _ *apiClient) func() {
					err := mygo.Native(moonAndroidPlugin).Call(ctx, "openLive", map[string]any{"url": raw, "flv": flv}, nil)
					return func() {
						t.busy.Set(false)
						if err != nil {
							t.status.Set("无法打开系统播放器选择器")
						}
					}
				})
			}})
			t.feedback()
		})
	}
}

func platformName(key string) string {
	return firstNonempty(map[string]string{"huya": "虎牙", "bilibili": "哔哩哔哩", "douyin": "抖音"}[key], key)
}
func (a *app) webRooms(items []webChannel, filter, platform *ui.Signal[string]) {
	tab := ui.NewSignal("直播间")
	categoryStrip("网络直播", []string{"直播间", "平台"}, tab)
	var keys []string
	counts := map[string]int{}
	for _, v := range items {
		if counts[v.Platform] == 0 {
			keys = append(keys, v.Platform)
		}
		counts[v.Platform]++
	}
	ui.Dynamic(func() {
		if tab.Get() == "平台" {
			for _, key := range keys {
				ui.Button(fmt.Sprintf("%s · %d 个房间", platformName(key), counts[key])).Style(touchStyle, s.Width(s.Fill)).OnClick(func() { platform.Set(key); tab.Set("直播间") })
			}
			return
		}
		if platform.Get() != "全部平台" {
			ui.Button(platformName(platform.Get()) + " · 查看全部平台").Style(touchStyle).OnClick(func() { platform.Set("全部平台") })
		}
		q := strings.ToLower(strings.TrimSpace(filter.Get()))
		found := false
		for _, v := range items {
			if platform.Get() != "全部平台" && platform.Get() != v.Platform || !strings.Contains(strings.ToLower(v.Name+" "+v.RoomID), q) {
				continue
			}
			found = true
			ui.ButtonBase().Label(v.Name + " " + v.RoomID).Style(sectionStyle).OnClick(func() {
				a.router.Push("/web-live/watch?" + url.Values{"platform": {v.Platform}, "roomId": {v.RoomID}}.Encode())
			}).Children(func() {
				ui.Text(v.Name).Style(s.FontWeight(s.Bold), s.SingleLine(true), s.Width(s.Fill))
				ui.Text(platformName(v.Platform)+" · "+v.RoomID).Style(mutedStyle, s.SingleLine(true))
			})
		}
		if !found {
			ui.Text("没有匹配的直播间").Style(mutedStyle)
		}
	})
}
