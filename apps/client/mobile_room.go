package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) roomPage() {
	cfg := a.mobileConfig.Peek()
	if !cfg.WatchRoom.Enabled {
		return
	}
	reload := ui.NewSignal(0)
	var session roomSession
	retries := 0
	ui.Dynamic(func() {
		reload.Get()
		ctx, stop := context.WithCancel(context.Background())
		ui.OnCleanup(stop)
		window := ui.Current()
		var cancelTimer func()
		ui.OnCleanup(func() {
			if cancelTimer != nil {
				cancelTimer()
			}
		})
		var sid string
		var media *roomMedia
		var request roomSession
		members := ui.NewSignalFunc([]roomMember(nil), nil)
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
			session = roomSession{}
			request = roomSession{}
			members.Set(nil)
			room.Set(viewingRoom{})
			video.Set(roomVideo{})
			messages.Set(nil)
			owner = false
			pending = false
			status.Set("")
			refresh()
		}
		receive := func(frame string) {
			if strings.HasPrefix(frame, "ready") {
				var info struct{ SID string }
				_ = json.Unmarshal([]byte(frame[5:]), &info)
				sid = info.SID
				if session.id != "" {
					pending = true
					request = session
					status.Set("正在重新加入房间…")
					send(request.join())
					connected.Set(true)
					return
				}
				connected.Set(true)
				status.Set("")
				refresh()
				return
			}
			event, data := roomPacket(frame)
			v := video.Peek()
			switch event {
			case "screen:start", "screen:stop", "screen:viewer-ready", "screen:offer", "screen:answer", "screen:ice", "voice:audio-chunk", "voice:offer", "voice:answer", "voice:ice":
				if media != nil {
					media.receive(event, data)
				}
			case "list":
				var list []viewingRoom
				if json.Unmarshal(data, &list) == nil {
					rooms.Set(list)
				}
			case "create", "join":
				pending = false
				var result roomReply
				if json.Unmarshal(data, &result) != nil || !result.Success || result.Room.ID == "" {
					request = roomSession{}
					session = roomSession{}
					refresh()
					status.Set(firstNonempty(result.Error, "进入房间失败"))
					return
				}
				if event == "join" && result.Room.ID != request.id {
					request = roomSession{}
					session = roomSession{}
					send(roomFrame("room:leave", ""))
					status.Set("房间号不匹配")
					return
				}
				owner = request.accept(event == "create", sid, result)
				session = request
				retries = 0
				if event == "create" {
					result.Members = []roomMember{{ID: result.Room.OwnerID, Name: request.user, IsOwner: true}}
				}
				members.Set(result.Members)
				status.Set("")
				room.Set(result.Room.viewingRoom)
				video.Set(result.Room.CurrentState)
			case "room:member-joined":
				var member roomMember
				if json.Unmarshal(data, &member) == nil {
					members.Set(changeMember(members.Peek(), member, false))
				}
			case "room:member-left":
				var id string
				if json.Unmarshal(data, &id) == nil {
					members.Set(changeMember(members.Peek(), roomMember{ID: id}, true))
				}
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
			case "play:play", "play:pause", "play:owner-left":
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
					if session.id != "" && retries < 3 {
						delay := time.Second << retries
						retries++
						status.Set(fmt.Sprintf("连接中断，%d 秒后尝试重连（%d/3）", int(delay.Seconds()), retries))
						cancelTimer = window.After(delay, func() {
							if ctx.Err() == nil && client == a.api {
								reload.Set(reload.Peek() + 1)
							}
						})
					}
				}
			})
		}()
		ui.Column().Style(pageStyle, a.playPageStyle()).Children(func() {
			ui.Show(func() bool { return status.Get() != "" }, func() { ui.Text(status).Style(mutedStyle) })
			ui.Show(disconnected, func() {
				ui.Button("重新连接").Style(touchStyle).OnClick(func() { retries = 0; reload.Set(reload.Peek() + 1) })
			})
			ui.Show(connected, func() {
				ui.Dynamic(func() {
					r := room.Get()
					if r.ID == "" {
						tab := ui.NewSignal("创建房间")
						id, pw, joinPW, name, description := ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal("")
						public := ui.NewSignal(true)
						screenRoom := ui.NewSignal(false)
						user := firstNonempty(a.username.Peek(), "访客")
						enter := func(create bool) {
							if pending {
								return
							}
							password := strings.TrimSpace(joinPW.Peek())
							if create {
								password = strings.TrimSpace(pw.Peek())
							}
							if utf8.RuneCountInString(password) > 20 {
								status.Set("密码最多 20 个字符")
								return
							}
							data := map[string]any{"userName": user, "password": password}
							if create {
								if strings.TrimSpace(name.Peek()) == "" {
									status.Set("请输入房间名称")
									return
								}
								if utf8.RuneCountInString(name.Peek()) > 50 || utf8.RuneCountInString(description.Peek()) > 200 {
									status.Set("房间名最多 50 字，描述最多 200 字")
									return
								}
								data["description"] = strings.TrimSpace(description.Peek())
								data["name"] = strings.TrimSpace(name.Peek())
								data["roomType"] = "sync"
								if screenRoom.Peek() {
									data["roomType"] = "screen"
								}
								data["isPublic"] = public.Peek()
								request = roomSession{user: user, password: password}
								send(roomFrame("room:create", "2", data))
							} else {
								if strings.TrimSpace(id.Peek()) == "" {
									status.Set("请输入房间号")
									return
								}
								request = roomSession{id: strings.ToUpper(strings.TrimSpace(id.Peek())), user: user, password: password}
								send(request.join())
							}
							pending = true
							status.Set("等待房间确认…")
						}
						ui.ScrollView().Style(scrollBodyStyle).Children(func() {
							ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
								categoryStrip("观影室", []string{"创建房间", "加入房间", "公开房间"}, tab)
								ui.Dynamic(func() {
									switch tab.Get() {
									case "加入房间":
										ui.TextInput(id).Placeholder("房间号").Label("房间号").Style(s.Width(s.Fill), s.MinHeight(44))
										ui.TextInput(joinPW).Password(true).Placeholder("房间密码（可选）").Style(s.Width(s.Fill), s.MinHeight(44))
										ui.Button("确认加入").Style(touchStyle, s.Width(s.Fill)).OnClick(func() { enter(false) })
									case "创建房间":
										ui.TextInput(description).Placeholder("房间描述（可选）").Style(s.Width(s.Fill), s.MinHeight(44))
										ui.TextInput(pw).Password(true).Placeholder("房间密码（可选）").Style(s.Width(s.Fill), s.MinHeight(44))
										ui.Row().Style(rowStyle).Children(func() {
											ui.TextInput(name).Placeholder("房间名称").Style(equalCellStyle, s.MinHeight(44))
											ui.Button(func() string {
												if public.Get() {
													return "创建公开房"
												}
												return "创建私密房"
											}).Style(touchStyle).OnClick(func() { enter(true) })
										})
										ui.Button(func() string {
											if public.Get() {
												return "出现在公开列表  ✓"
											}
											return "出现在公开列表  ○"
										}).Style(touchStyle).OnClick(func() { public.Set(!public.Peek()) })
										ui.Button(func() string {
											if screenRoom.Get() {
												return "房间类型 · 屏幕共享"
											}
											return "房间类型 · 同步播放"
										}).Style(touchStyle).OnClick(func() { screenRoom.Set(!screenRoom.Peek()) })
									case "公开房间":
										ui.Row().Style(rowStyle).Children(func() { ui.Text("公开房间").Style(titleStyle); ui.Button("刷新").OnClick(refresh) })
										ui.Dynamic(func() {
											if len(rooms.Get()) == 0 {
												ui.Text("暂无公开房间").Style(mutedStyle)
											}
											for _, item := range rooms.Get() {
												label := item.Name
												if item.RoomType == "screen" {
													label = "共享 · " + label
												}
												ui.Button(fmt.Sprintf("%s · %s · %d 人", label, item.OwnerName, item.MemberCount)).Style(touchStyle, s.Width(s.Fill)).OnClick(func() { id.Set(item.ID); joinPW.Set(""); tab.Set("加入房间") })
												if item.Description != "" {
													ui.Text(item.Description).Style(mutedStyle)
												}
											}
										})
									}
								})
							})
						})
						return
					}
					ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
						ui.Row().Style(rowStyle).Children(func() {
							ui.ButtonBase().Label("复制邀请链接").Style(equalCellStyle, s.MinHeight(44)).OnClick(func() {
								mygo.Clipboard.WriteText(strings.TrimRight(a.api.base, "/") + "/watch-room?room=" + url.QueryEscape(r.ID))
							}).Children(func() {
								ui.Text(r.Name+" · "+r.ID).Style(s.MaxWidth(s.Fill), s.SingleLine(true))
								ui.Text("复制邀请链接").Style(mutedStyle, s.FontSize(11))
							})
							ui.Button("复制房号").Style(touchStyle).OnClick(func() { mygo.Clipboard.WriteText(r.ID) })
							exit := func() { send(roomFrame("room:leave", "")); leave() }
							if owner {
								confirm := ui.NewSignal(false)
								ui.Button("解散").Style(touchStyle).OnClick(func() { confirm.Set(true) })
								ui.AlertDialog(confirm, "解散房间", "所有成员都将退出当前房间。", ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "解散", Destructive: true, OnClick: exit})
							} else {
								ui.Button("离开").Style(touchStyle).OnClick(exit)
							}
						})
					})
					media = a.mountRoomMedia(r, sid, owner, members, send)
					ui.OnCleanup(func() { media = nil })
					if r.RoomType != "screen" {
						a.roomPlayer(video, owner, send)
					}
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
									if r.Description != "" {
										ui.Text(r.Description).Style(mutedStyle)
									}
									names := []string{}
									for _, m := range members.Get() {
										name := m.Name
										if m.IsOwner {
											name += "（房主）"
										}
										names = append(names, name)
									}
									ui.Text(fmt.Sprintf("成员 %d · %s", len(names), strings.Join(names, "、"))).Style(mutedStyle)
								})
								ui.Dynamic(func() {
									for _, msg := range messages.Get() {
										ui.Text(msg.UserName + " · " + msg.Content)
									}
								})
								if owner && r.RoomType != "screen" {
									a.roomLivePicker(func(v roomVideo) { video.Set(v); send(roomFrame("live:change", "", v)) })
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
	key := ui.NewMemo(func() roomMediaKey {
		v := video.Get()
		if v.Type == "live" {
			return roomMediaKey{Kind: v.Type, Source: v.ChannelURL, ID: v.ChannelID}
		}
		return roomMediaKey{v.Type, v.Source, v.ID, max(1, v.Episode)}
	})
	ui.Dynamic(func() {
		k := key.Get()
		if k.Kind == "live" {
			a.roomLive(video.Peek(), owner)
			return
		}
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
			if err == nil && !c.scope.special(k.Source) && hasPlaybackEpisode(d, index) && c.resolveScript(ctx, &d, index) == nil {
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
