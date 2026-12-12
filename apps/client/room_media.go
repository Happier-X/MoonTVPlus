package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var roomMediaSequence atomic.Uint64

type roomCommand map[string]any
type roomMedia struct {
	id, sid                                                       string
	room                                                          viewingRoom
	owner                                                         bool
	members                                                       *ui.Signal[[]roomMember]
	commands                                                      chan roomCommand
	send                                                          func(string)
	listening, mic, micBusy, watching, sharing, screenBusy, relay *ui.Signal[bool]
	status                                                        *ui.Signal[string]
	pending                                                       []roomCommand
}

func (m *roomMedia) call(op string, values roomCommand) {
	if values == nil {
		values = roomCommand{}
	}
	values["session"] = m.id
	values["op"] = op
	// Remote messages must not fill the slots needed to stop capture.
	if op == "signal" && len(m.commands) >= cap(m.commands)-8 {
		return
	}
	select {
	case m.commands <- values:
	default:
		if values["event"] != "voice:audio-chunk" {
			m.status.Set("媒体连接繁忙，请重试")
		}
	}
}
func (m *roomMedia) member(id string) (roomMember, bool) {
	for _, v := range m.members.Peek() {
		if id != "" && v.ID == id && id != m.sid {
			return v, true
		}
	}
	return roomMember{}, false
}
func (m *roomMedia) receive(event string, data json.RawMessage) {
	if event == "screen:start" || event == "screen:stop" {
		if m.room.RoomType == "screen" && !m.owner {
			m.sharing.Set(event == "screen:start")
			if event == "screen:stop" {
				m.watching.Set(false)
				m.call("stopScreen", nil)
			}
		}
		return
	}
	if len(data) > 128<<10 {
		return
	}
	var from struct{ UserID string }
	if json.Unmarshal(data, &from) != nil {
		return
	}
	peer, ok := m.member(from.UserID)
	if !ok {
		return
	}
	command := roomCommand{"event": event, "data": data}
	switch event {
	case "screen:viewer-ready", "screen:answer":
		if !m.owner || !m.sharing.Peek() {
			return
		}
	case "screen:offer":
		if m.owner || !peer.IsOwner || !m.watching.Peek() {
			return
		}
	case "screen:ice":
		if m.owner && !m.sharing.Peek() || !m.owner && (!peer.IsOwner || !m.watching.Peek()) {
			return
		}
	case "voice:offer", "voice:answer", "voice:ice", "voice:audio-chunk":
		if m.relay.Peek() && event != "voice:audio-chunk" {
			return
		}
		if !m.listening.Peek() {
			if event != "voice:audio-chunk" && len(m.pending) < 48 {
				m.pending = append(m.pending, command)
			}
			return
		}
	default:
		return
	}
	if strings.HasPrefix(event, "screen:") && m.room.RoomType != "screen" {
		return
	}
	m.call("signal", command)
}
func (m *roomMedia) nativeEvent(raw []byte) {
	var e struct {
		Session, Event string
		Data           json.RawMessage
	}
	if json.Unmarshal(raw, &e) != nil || e.Session != m.id {
		return
	}
	switch e.Event {
	case "error":
		var msg struct{ Message string }
		if json.Unmarshal(e.Data, &msg) == nil {
			m.status.Set(msg.Message)
		}
	case "micOn":
		m.micBusy.Set(false)
		m.mic.Set(true)
	case "micOff":
		m.micBusy.Set(false)
		m.mic.Set(false)
	case "screenOn":
		if !m.owner || m.room.RoomType != "screen" {
			m.call("stopScreen", nil)
			return
		}
		m.screenBusy.Set(false)
		m.sharing.Set(true)
		m.send(roomFrame("screen:start", "", map[string]any{"type": "screen", "status": "sharing", "hasAudio": false, "ownerName": m.room.OwnerName, "startedAt": time.Now().UnixMilli()}))
	case "screenOff":
		m.screenBusy.Set(false)
		if m.owner && m.sharing.Peek() {
			m.sharing.Set(false)
			m.send(roomFrame("screen:stop", ""))
		}
	case "voice:audio-chunk":
		if m.mic.Peek() && m.listening.Peek() && m.relay.Peek() {
			var body map[string]json.RawMessage
			if json.Unmarshal(e.Data, &body) != nil {
				return
			}
			body["roomId"], _ = json.Marshal(m.room.ID)
			m.send(roomFrame(e.Event, "", body))
		}
	case "voice:offer", "voice:answer", "voice:ice", "screen:offer", "screen:answer", "screen:ice":
		var target struct{ TargetUserID string }
		if json.Unmarshal(e.Data, &target) != nil {
			return
		}
		peer, ok := m.member(target.TargetUserID)
		if !ok {
			return
		}
		if strings.HasPrefix(e.Event, "voice:") {
			if !m.listening.Peek() || m.relay.Peek() {
				return
			}
		} else if m.room.RoomType != "screen" || m.owner && !m.sharing.Peek() || !m.owner && (!m.watching.Peek() || !peer.IsOwner) {
			return
		}
		m.send(roomFrame(e.Event, "", e.Data))
	}
}

func (a *app) mountRoomMedia(r viewingRoom, sid string, owner bool, members *ui.Signal[[]roomMember], send func(string)) *roomMedia {
	scope := a.api.scope
	relayOnly := scope == nil || scope.keys.Load() == nil || scope.relayOnly.Load()
	m := &roomMedia{id: fmt.Sprint(roomMediaSequence.Add(1)), sid: sid, room: r, owner: owner, members: members, commands: make(chan roomCommand, 96), send: send,
		listening: ui.NewSignal(false), mic: ui.NewSignal(false), micBusy: ui.NewSignal(false), watching: ui.NewSignal(false),
		sharing:    ui.NewSignal(!owner && r.CurrentState.Type == "screen" && r.CurrentState.Status == "sharing"),
		screenBusy: ui.NewSignal(false), relay: ui.NewSignal(relayOnly), status: ui.NewSignal("")}
	plugin := mygo.Native(moonAndroidPlugin)
	ctx, cancel := context.WithCancel(context.Background())
	off := plugin.On("roomMedia", func(raw []byte) {
		if ctx.Err() == nil {
			m.nativeEvent(raw)
		}
	})
	ui.OnCleanup(func() { off(); cancel() })
	go func() {
		defer func() {
			closeCtx, stop := context.WithTimeout(context.Background(), 4*time.Second)
			defer stop()
			_ = plugin.Call(closeCtx, "roomMedia", roomCommand{"session": m.id, "op": "close"}, nil)
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case cmd := <-m.commands:
				if ctx.Err() != nil {
					return
				}
				if err := plugin.Call(ctx, "roomMedia", cmd, nil); err != nil {
					a.win.Update(func() {
						if ctx.Err() == nil {
							m.micBusy.Set(false)
							m.screenBusy.Set(false)
							m.status.Set("媒体服务不可用，请检查系统权限")
						}
					})
				}
			}
		}
	}()
	m.call("join", nil)
	ui.Effect(func() {
		ids := []string{}
		for _, v := range members.Get() {
			if v.ID != "" && v.ID != sid {
				ids = append(ids, v.ID)
			}
		}
		m.call("members", roomCommand{"members": ids})
	})
	ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
		ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
			consent := ui.NewSignal(false)
			ui.Button(func() string {
				if m.listening.Get() {
					return "退出语音"
				}
				return "加入语音"
			}).Style(touchStyle).OnClick(func() {
				if m.listening.Peek() {
					m.listening.Set(false)
					m.mic.Set(false)
					m.call("mute", nil)
					return
				}
				consent.Set(true)
			})
			ui.AlertDialog(consent, "加入语音", "直连会与房间成员建立网络连接。中转通过房间服务器传送语音。麦克风默认关闭。", ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "接听", OnClick: func() {
				m.status.Set("")
				m.listening.Set(true)
				m.call("listen", nil)
				queue := slices.Clone(m.pending)
				m.pending = nil
				for _, cmd := range queue {
					m.receive(cmd["event"].(string), cmd["data"].(json.RawMessage))
				}
			}})
			if !relayOnly {
				ui.Button(func() string {
					if m.relay.Get() {
						return "中转"
					}
					return "直连"
				}).Style(touchStyle).Disabled(m.listening).OnClick(func() { m.relay.Set(!m.relay.Peek()) })
			} else {
				ui.Text("中转").Style(mutedStyle)
			}
			ui.Show(m.listening, func() {
				ui.Button(func() string {
					if m.mic.Get() {
						return "关闭麦克风"
					}
					return "开启麦克风"
				}).Disabled(m.micBusy).Style(touchStyle).OnClick(func() {
					m.status.Set("")
					m.micBusy.Set(true)
					if m.mic.Peek() {
						m.call("stopMic", nil)
					} else {
						m.call("mic", roomCommand{"relay": m.relay.Peek()})
					}
				})
			})
		})
		ui.Show(func() bool { return m.status.Get() != "" }, func() { ui.Text(m.status).Style(mutedStyle) })
	})
	if r.RoomType == "screen" {
		a.roomScreen(m)
	}
	return m
}

func (a *app) roomScreen(m *roomMedia) {
	if m.owner {
		consent := ui.NewSignal(false)
		ui.Button(func() string {
			if m.sharing.Get() {
				return "停止共享屏幕"
			}
			return "开始共享屏幕"
		}).Disabled(m.screenBusy).Style(touchStyle).OnClick(func() {
			if m.sharing.Peek() {
				m.call("stopScreen", nil)
				return
			}
			consent.Set(true)
		})
		ui.AlertDialog(consent, "向房间成员共享屏幕", "当前和后续加入的成员可实时观看。请隐藏隐私内容，在系统授权窗口选择共享范围。仅共享画面，通知栏可停止。", ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "继续", OnClick: func() {
			m.status.Set("")
			m.screenBusy.Set(true)
			m.call("share", nil)
		}})
		return
	}
	ui.Show(m.sharing, func() {
		ui.Button(func() string {
			if m.watching.Get() {
				return "停止接收"
			}
			return "接收房主画面（直连）"
		}).Style(touchStyle).OnClick(func() {
			if m.watching.Peek() {
				m.watching.Set(false)
				m.call("stopScreen", nil)
				return
			}
			m.status.Set("")
			m.watching.Set(true)
		})
		ui.Show(m.watching, func() {
			view, err := mygo.NewPluginView(a.win, "moonScreen", map[string]string{"session": m.id})
			if err != nil {
				ui.Text("共享画面初始化失败").Style(dangerStyle)
				return
			}
			ui.OnCleanup(view.Destroy)
			// MyGo uses this layout primitive for native plugin views. No URL or HTML.
			ui.WebView(view).Style(s.Width(s.Fill), s.AspectRatio(16.0/9))
			m.send(roomFrame("screen:viewer-ready", ""))
		})
	}, func() { ui.Text("等待房主开始共享").Style(mutedStyle) })
}
