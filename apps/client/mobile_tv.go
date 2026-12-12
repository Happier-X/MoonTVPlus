package main

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
)

func validChannelKey(source, id string) bool {
	k, ok := strings.CutPrefix(source, "live_")
	return ok && k != "" && strings.HasPrefix(id, source+"-") && len(id) > len(source)+1
}

func channelFavorite(source, ch liveItem) searchResult {
	return searchResult{live: true, Title: ch.Name, Source: "live_" + source.Key, ID: "live_" + ch.ID, Poster: ch.Logo, SourceName: source.Name}
}

type liveCatalog struct {
	source   liveItem
	channels []liveItem
}

func (a *app) mobileTV(key, initial string) {
	cfg := a.mobileConfig.Peek()
	if key == "" || !cfg.CanWatchLive {
		ui.Text("无法访问这个直播源")
		return
	}
	reload := ui.NewSignal(0)
	ui.Column().Style(pageStyle, a.playPageStyle()).Children(func() {
		ui.Dynamic(func() {
			reload.Get()
			listPage(a, func(ctx context.Context, c *apiClient) ([]liveCatalog, error) {
				sources, err := c.liveItems(ctx, "")
				if err != nil {
					return nil, err
				}
				for _, source := range sources {
					if source.Key != key {
						continue
					}
					channels, err := c.liveItems(ctx, key)
					if len(channels) == 0 || err != nil {
						return nil, err
					}
					return []liveCatalog{{source, channels}}, nil
				}
				return nil, errors.New("直播源已停用")
			}, func() { reload.Set(reload.Peek() + 1) }, func(rows []liveCatalog) {
				source, channels := rows[0].source, rows[0].channels
				index := -1
				if initial != "" {
					index = slices.IndexFunc(channels, func(v liveItem) bool { return v.ID == initial })
				}
				selected := ui.NewSignal(index)
				group, query := ui.NewSignal("全部分组"), ui.NewSignal("")
				groups := []string{"全部分组"}
				known := map[string]bool{"": true}
				for _, v := range channels {
					if !known[v.Group] {
						known[v.Group] = true
						groups = append(groups, v.Group)
					}
				}
				ui.Dynamic(func() {
					i := selected.Get()
					if i < 0 {
						if initial != "" && index < 0 {
							ui.Text("收藏的频道已不在当前列表").Style(mutedStyle)
						}
						ui.Row().Style(rowStyle).Children(func() {
							ui.TextInput(query).Placeholder("搜索频道").Style(equalCellStyle, s.MinHeight(44))
							if len(groups) > 1 {
								ui.Select(group, groups).Label("频道分组").Style(touchStyle, s.MaxWidth(150))
							}
						})
						speeds := a.liveSpeedControls(channels, group, query)
						ui.ScrollView().Style(scrollBodyStyle).Children(func() {
							ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
								ui.Dynamic(func() {
									groupName, q := group.Get(), strings.ToLower(strings.TrimSpace(query.Get()))
									count := 0
									for n, ch := range channels {
										if ch.URL == "" || groupName != groups[0] && groupName != ch.Group || !strings.Contains(strings.ToLower(ch.Name+" "+ch.Group), q) {
											continue
										}
										count++
										ui.ButtonBase().Label(ch.Name).Style(s.Width(s.Fill), s.MinHeight(54), s.Padding(8), s.Radius(10), s.Background(s.Palette.Surface)).OnClick(func() { selected.Set(n) }).Children(func() {
											ui.Row().Style(rowStyle).Children(func() {
												if strings.HasPrefix(ch.Logo, "https://") && isAllowedPlaybackURL(ch.Logo) {
													netimage.Image(ch.Logo, netimage.Options{MaxSide: 128}).Style(s.Width(46), s.Height(34), s.Radius(6))
												}
												ui.Text(ch.Name).Style(equalCellStyle, s.SingleLine(true))
												ui.Text(func() string { return firstNonempty(speeds[n].Get(), ch.Group) }).Style(mutedStyle, s.SingleLine(true), s.MaxWidth(134), s.FontSize(11))
											})
										})
									}
									if count == 0 {
										ui.Text("没有匹配的频道").Style(mutedStyle)
									}
								})
							})
						})
						return
					}
					ch := channels[i]
					a.rememberLive(source, ch)
					stop := func() { selected.Set(-1) }
					ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
						ui.Shortcut(0, ui.KeyBack, stop)
						ui.Shortcut(0, ui.KeyEscape, stop)
						ui.Row().Style(rowStyle).Children(func() {
							ui.Text(ch.Name).Style(equalCellStyle, s.FontWeight(s.Bold), s.SingleLine(true))
							if cfg.StorageType != "" && cfg.StorageType != "localstorage" && ch.ID != "" {
								fav := channelFavorite(source, ch)
								a.favoriteButton(&fav)
							}
						})
					})
					a.checkedTV(source, ch)
					ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
						ui.Row().Style(rowStyle, s.Justify(s.SpaceBetween)).Children(func() {
							prev, next := adjacentChannels(channels, i, group.Get(), query.Get())
							ui.Button("上一台").Style(touchStyle).Disabled(prev < 0).OnClick(func() { selected.Set(prev) })
							ui.Button("频道列表").Style(touchStyle).OnClick(stop)
							ui.Button("下一台").Style(touchStyle).Disabled(next < 0).OnClick(func() { selected.Set(next) })
						})
						a.epg(source.Key, ch.TVGID)
					})
				})
			})
		})
	})
}

func (c *apiClient) precheckTV(ctx context.Context, source, ch liveItem) (string, error) {
	if !isAllowedPlaybackURL(ch.URL) {
		return "", errors.New(playbackURLProblem(ch.URL))
	}
	if source.ProxyMode == "direct" {
		return "direct", nil
	}
	out, err := requestJSON[struct {
		Success bool
		Type    string
	}](ctx, c, "/api/live/precheck?"+url.Values{"url": {ch.URL}, "moontv-source": {source.Key}}.Encode())
	if err != nil {
		return "", err
	}
	if !out.Success || !slices.Contains([]string{"mp4", "flv", "m3u8"}, out.Type) {
		return "", errors.New("不支持的直播格式")
	}
	return out.Type, nil
}

func (a *app) checkedTV(source, ch liveItem) {
	retry := ui.NewSignal(0)
	ui.Dynamic(func() {
		retry.Get()
		kind, problem := ui.NewSignal(""), ui.NewSignal("")
		a.load(func(ctx context.Context, c *apiClient) func() {
			result, err := c.precheckTV(ctx, source, ch)
			return func() {
				if err != nil {
					problem.Set(humanError(err))
					return
				}
				kind.Set(result)
			}
		})
		ui.Dynamic(func() {
			if text := problem.Get(); text != "" {
				ui.Text(text).Style(dangerStyle)
				if isAllowedPlaybackURL(ch.URL) {
					ui.Row().Style(rowStyle).Children(func() {
						ui.Button("重试预检").Style(touchStyle).OnClick(func() { retry.Set(retry.Peek() + 1) })
						ui.Button("尝试直连").Style(touchStyle).OnClick(func() { kind.Set("direct"); problem.Set("") })
					})
				}
				return
			}
			switch kind.Get() {
			case "":
				ui.Text("检查直播格式…").Style(mutedStyle)
			case "flv":
				ui.Text("系统播放器不支持 FLV 直播").Style(mutedStyle)
				a.externalStream(ch.URL, true)
			default:
				a.playVideo(ch.URL, true, ch.Name)
			}
		})
	})
}

func adjacentChannels(items []liveItem, index int, group, query string) (int, int) {
	prev, next := -1, -1
	q := strings.ToLower(strings.TrimSpace(query))
	for i, ch := range items {
		if ch.URL == "" || group != "全部分组" && group != ch.Group || !strings.Contains(strings.ToLower(ch.Name+" "+ch.Group), q) {
			continue
		}
		if i < index {
			prev = i
		}
		if i > index {
			next = i
			break
		}
	}
	return prev, next
}
