package main

import (
	"context"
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
	reload := ui.NewSignal(0)
	filter, platform := ui.NewSignal(""), ui.NewSignal("全部平台")
	ui.Column().Style(pageStyle).Children(func() {
		ui.TextInput(filter).Placeholder("搜索直播间或房间号").Style(s.Width(s.Fill), s.MinHeight(44))
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Dynamic(func() {
					reload.Get()
					listPage(a, func(ctx context.Context, c *apiClient) ([]webChannel, error) {
						return requestJSON[[]webChannel](ctx, c, "/api/web-live/sources")
					}, func() { reload.Set(reload.Peek() + 1) }, func(items []webChannel) {
						labels := []string{"全部平台"}
						seen := map[string]bool{}
						for _, v := range items {
							if !seen[v.Platform] {
								labels = append(labels, v.Platform)
								seen[v.Platform] = true
							}
						}
						ui.Select(platform, labels).Label("直播平台").Style(touchStyle)
						ui.Dynamic(func() {
							found := false
							q := strings.ToLower(strings.TrimSpace(filter.Get()))
							for _, v := range items {
								if platform.Get() != labels[0] && v.Platform != platform.Get() || !strings.Contains(strings.ToLower(v.Name+" "+v.RoomID), q) {
									continue
								}
								found = true
								ui.Button(v.Name+" · "+v.Platform+" "+v.RoomID).Style(touchStyle, s.Width(s.Fill), s.Justify(s.Start)).OnClick(func() {
									a.router.Push("/web-live/watch?" + url.Values{"platform": {v.Platform}, "roomId": {v.RoomID}}.Encode())
								})
							}
							if !found {
								ui.Text("没有匹配的直播间").Style(mutedStyle)
							}
						})
					})
				})
			})
		})
	})
}

func (a *app) webStream(platform, id string) {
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
					if shareableStream(a.api.base, v.OriginalURL) {
						ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
							t := a.task()
							confirm := ui.NewSignal(false)
							ui.Button("用其他播放器打开").Style(touchStyle).Disabled(t.busy).OnClick(func() { confirm.Set(true) })
							ui.AlertDialog(confirm, "打开直播", "所选应用将获得临时直播地址。请选择可信的播放器。", ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "选择播放器", OnClick: func() {
								t.busy.Set(true)
								ctx, cancel := context.WithTimeout(t.ctx, 8*time.Second)
								a.runRequest(ctx, cancel, func(ctx context.Context, _ *apiClient) func() {
									err := mygo.Native(moonAndroidPlugin).Call(ctx, "openLive", map[string]any{"url": v.OriginalURL, "flv": flv}, nil)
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
