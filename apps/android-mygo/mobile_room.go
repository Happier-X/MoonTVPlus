package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) roomPage() {
	cfg := a.mobileConfig.Peek()
	if !cfg.WatchRoom.Enabled {
		return
	}
	reload := ui.NewSignal(0)
	ui.Dynamic(func() {
		reload.Get()
		ctx, stop := context.WithCancel(context.Background())
		ui.OnCleanup(stop)
		client := a.api
		out := make(chan string, 32)
		status := ui.NewSignal("连接观影室…")
		connected, disconnected := ui.NewSignal(false), ui.NewSignal(false)
		rooms := ui.NewSignalFunc([]viewingRoom(nil), nil)
		room := ui.NewSignal(viewingRoom{})
		messages := ui.NewSignalFunc([]roomMessage(nil), nil)
		owner, pending := false, false
		video := ui.NewSignal(roomVideo{})
		send := func(frame string) {
			select {
			case out <- frame:
			default:
				status.Set("请求过多，请稍后重试")
			}
		}
		refresh := func() { send(roomFrame("room:list", "1")) }
		leave := func() {
			room.Set(viewingRoom{})
			video.Set(roomVideo{})
			messages.Set(nil)
			owner = false
			pending = false
			status.Set("")
			refresh()
		}
		receive := func(frame string) {
			if frame == "ready" {
				connected.Set(true)
				status.Set("")
				refresh()
				return
			}
			event, data := roomPacket(frame)
			v := video.Peek()
			switch event {
			case "list":
				var list []viewingRoom
				if json.Unmarshal(data, &list) == nil {
					rooms.Set(list)
				}
			case "create", "join":
				pending = false
				var result roomReply
				if json.Unmarshal(data, &result) != nil || !result.Success || result.Room.ID == "" {
					status.Set(firstNonempty(result.Error, "进入房间失败"))
					return
				}
				if result.Room.RoomType == "screen" {
					send(roomFrame("room:leave", ""))
					status.Set("暂不支持屏幕共享房间")
					return
				}
				owner = event == "create"
				status.Set("")
				room.Set(result.Room)
				video.Set(result.Room.CurrentState)
			case "room:deleted":
				leave()
				status.Set("房间已关闭")
			case "chat:message":
				var msg roomMessage
				if json.Unmarshal(data, &msg) == nil && msg.Content != "" {
					messages.Set(append([]roomMessage{msg}, messages.Peek()[:min(49, len(messages.Peek()))]...))
				}
			case "play:update", "play:change", "live:change":
				var next roomVideo
				if !owner && json.Unmarshal(data, &next) == nil {
					video.Set(next)
				}
			case "state:cleared":
				video.Set(roomVideo{})
			case "play:seek":
				if json.Unmarshal(data, &v.Time) == nil {
					video.Set(v)
				}
			case "play:play", "play:pause":
				v.Playing = event == "play:play"
				video.Set(v)
			case "error":
				pending = false
				status.Set("观影室操作失败")
			}
		}
		go func() {
			client.runRoom(ctx, cfg, out, func(frame string) {
				a.win.Update(func() {
					if ctx.Err() == nil && client == a.api {
						receive(frame)
					}
				})
			})
			a.win.Update(func() {
				if ctx.Err() == nil && client == a.api {
					connected.Set(false)
					disconnected.Set(true)
					status.Set("观影室连接已断开")
				}
			})
		}()
		ui.Column().Style(pageStyle, a.playPageStyle()).Children(func() {
			ui.Show(func() bool { return status.Get() != "" }, func() { ui.Text(status).Style(mutedStyle) })
			ui.Show(disconnected, func() { ui.Button("重新连接").Style(touchStyle).OnClick(func() { reload.Set(reload.Peek() + 1) }) })
			ui.Show(connected, func() {
				ui.Dynamic(func() {
					r := room.Get()
					if r.ID == "" {
						id, pw, name := ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal("")
						user := firstNonempty(a.username.Peek(), "访客")
						enter := func(create bool) {
							if pending {
								return
							}
							data := map[string]any{"userName": user, "password": strings.TrimSpace(pw.Peek())}
							if create {
								if strings.TrimSpace(name.Peek()) == "" {
									status.Set("请输入房间名称")
									return
								}
								data["name"] = strings.TrimSpace(name.Peek())
								data["roomType"] = "sync"
								data["isPublic"] = false
								send(roomFrame("room:create", "2", data))
							} else {
								if strings.TrimSpace(id.Peek()) == "" {
									status.Set("请输入房间号")
									return
								}
								data["roomId"] = strings.TrimSpace(id.Peek())
								send(roomFrame("room:join", "3", data))
							}
							pending = true
							status.Set("等待房间确认…")
						}
						ui.ScrollView().Style(scrollBodyStyle).Children(func() {
							ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
								ui.TextInput(pw).Password(true).Placeholder("房间密码（可选）").Style(s.Width(s.Fill), s.MinHeight(44))
								ui.Row().Style(rowStyle).Children(func() {
									ui.TextInput(id).Placeholder("房间号").Style(equalCellStyle, s.MinHeight(44))
									ui.Button("加入").Style(touchStyle).OnClick(func() { enter(false) })
								})
								ui.Row().Style(rowStyle).Children(func() {
									ui.TextInput(name).Placeholder("房间名称").Style(equalCellStyle, s.MinHeight(44))
									ui.Button("创建私密房").Style(touchStyle).OnClick(func() { enter(true) })
								})
								ui.Row().Style(rowStyle).Children(func() { ui.Text("公开房间").Style(titleStyle); ui.Button("刷新").OnClick(refresh) })
								ui.Dynamic(func() {
									if len(rooms.Get()) == 0 {
										ui.Text("暂无公开房间").Style(mutedStyle)
									}
									for _, item := range rooms.Get() {
										ui.Button(fmt.Sprintf("%s · %s · %d 人", item.Name, item.OwnerName, item.MemberCount)).Style(touchStyle, s.Width(s.Fill)).Disabled(item.RoomType == "screen").OnClick(func() { id.Set(item.ID); enter(false) })
									}
								})
							})
						})
						return
					}
					ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
						ui.Row().Style(rowStyle).Children(func() {
							ui.Text(r.Name+" · "+r.ID).Style(equalCellStyle, s.SingleLine(true))
							ui.Button("离开").Style(touchStyle).OnClick(func() { send(roomFrame("room:leave", "")); leave() })
						})
					})
					a.roomPlayer(video, owner, send)
					ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
						input := ui.NewSignal("")
						post := func() {
							if v := strings.TrimSpace(input.Peek()); v != "" {
								send(roomFrame("chat:message", "", map[string]string{"content": v, "type": "text"}))
								input.Set("")
							}
						}
						ui.Row().Style(rowStyle).Children(func() {
							ui.TextInput(input).Placeholder("说点什么…").OnSubmit(post).Style(equalCellStyle, s.MinHeight(44))
							ui.Button("发送").Style(touchStyle).OnClick(post)
						})
						ui.ScrollView().Style(scrollBodyStyle).Children(func() {
							ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
								ui.Dynamic(func() {
									for _, msg := range messages.Get() {
										ui.Text(msg.UserName + " · " + msg.Content)
									}
								})
								if owner {
									ui.Text("从观看历史选择影片").Style(titleStyle)
									retry := ui.NewSignal(0)
									ui.Dynamic(func() {
										retry.Get()
										listPage(a, func(ctx context.Context, c *apiClient) ([]libraryEntry, error) {
											return readLibrary(ctx, c, playRecordsPath)
										}, func() { retry.Set(retry.Peek() + 1) }, func(entries []libraryEntry) {
											for _, e := range entries {
												if e.Source == "directplay" || e.IsShort {
													continue
												}
												ui.Button(e.Title+" · "+e.watchLabel()).Style(touchStyle, s.Width(s.Fill)).OnClick(func() {
													v := roomVideo{Type: "play", ID: e.ID, Source: e.Source, Episode: max(1, e.Index), Time: float64(e.resumeSeconds()), Playing: true, Name: e.Title, Year: e.Year, Rate: 1}
													video.Set(v)
													send(roomFrame("play:change", "", v))
												})
											}
										})
									})
								}
							})
						})
					})
				})
			})
		})
	})
}

type roomMediaKey struct {
	Kind, Source, ID string
	Episode          int
}

func (a *app) roomPlayer(video *ui.Signal[roomVideo], owner bool, send func(string)) {
	key := ui.NewMemo(func() roomMediaKey { v := video.Get(); return roomMediaKey{v.Type, v.Source, v.ID, max(1, v.Episode)} })
	ui.Dynamic(func() {
		k := key.Get()
		if k.Kind == "" {
			ui.Text("等待房主选片").Style(mutedStyle)
			return
		}
		if k.Kind != "play" || k.Source == "" || k.Source == "directplay" || k.ID == "" || k.Episode > 100000 {
			ui.Text("房间内容不支持同步点播")
			return
		}
		// Never play a peer's raw URL. Resolve the source with this account.
		index := k.Episode - 1
		result := ui.NewSignal("")
		a.load(func(ctx context.Context, c *apiClient) func() {
			d, err := c.detail(ctx, k.Source, k.ID, true)
			media := "-"
			if err == nil && hasPlaybackEpisode(d, index) && c.resolveScript(ctx, &d, index) == nil {
				media = c.vodURL(&d, index)
			}
			return func() { result.Set(media) }
		})
		ui.Dynamic(func() {
			media := result.Get()
			if media == "" {
				ui.Text("正在读取房间影片…")
				return
			}
			if media == "-" {
				ui.Text("此账号无法获取房间影片")
				return
			}
			v := video.Peek()
			chrome := androidPlayback{title: v.Name, episode: fmt.Sprintf("第%d集", k.Episode)}
			if owner {
				var sent time.Time
				chrome.publish = func(pos time.Duration, playing bool, rate float64) {
					if playing == v.Playing && rate == v.Rate && time.Since(sent) < 3*time.Second {
						return
					}
					sent = time.Now()
					v.Time = pos.Seconds()
					v.Playing = playing
					v.Rate = rate
					send(roomFrame("play:update", "", v))
				}
			} else {
				chrome.follow = video
			}
			a.playVideoWithSettings(media, int64(v.Time), settings{}, false, nil, chrome, func(videoState) {})
		})
	})
}
