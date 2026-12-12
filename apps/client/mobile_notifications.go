package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const notificationPath = "/api/notifications"

type mobileNotification struct {
	ID, Title, Type, Message string
	Read                     bool
	Timestamp                int64
	Metadata                 struct{ Source, ID, Title string }
}
type inbox struct {
	Notifications []mobileNotification
	UnreadCount   int
}

func (a *app) notificationPage() {
	cfg := a.mobileConfig.Peek()
	if cfg.StorageType == "" || cfg.StorageType == "localstorage" {
		ui.Text("当前站点未启用账号通知")
		return
	}
	t := a.task()
	reload := ui.NewSignal(0)
	refresh := func() { reload.Set(reload.Peek() + 1) }
	mutate := func(action, id string, after func()) {
		body := map[string]string{"action": action}
		if id != "" {
			body["notificationId"] = id
		}
		t.send("POST", notificationPath, body, "", func() {
			refresh()
			if after != nil {
				after()
			}
		})
	}
	ui.Column().Style(pageStyle).Children(func() {
		t.feedback()
		ui.Dynamic(func() {
			reload.Get()
			listPage(a, func(ctx context.Context, c *apiClient) ([]inbox, error) {
				out, err := requestJSON[inbox](ctx, c, notificationPath)
				return []inbox{out}, err
			}, refresh, func(items []inbox) {
				box := items[0]
				if a.unread != nil {
					a.inboxRevision++
					a.unread.Set(max(0, box.UnreadCount))
				}
				ui.Row().Style(rowStyle).Children(func() {
					ui.Text(fmt.Sprintf("未读 %d", box.UnreadCount)).Style(equalCellStyle)
					ui.Button("刷新").Style(touchStyle).Disabled(t.busy).OnClick(refresh)
					if len(box.Notifications) > 0 {
						clear := ui.NewSignal(false)
						ui.Button("清空").Style(touchStyle).Disabled(t.busy).OnClick(func() { clear.Set(true) })
						ui.AlertDialog(clear, "清空通知", "所有通知都将删除。", ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "清空", Destructive: true, OnClick: func() { mutate("clear_all", "", nil) }})
					}
				})
				if len(box.Notifications) == 0 {
					ui.Text("暂无通知").Style(mutedStyle, s.AlignSelf(s.Center), s.Padding(22))
					return
				}
				ui.ScrollView().Style(scrollBodyStyle).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						for _, v := range box.Notifications {
							ui.Column().Style(sectionStyle).Children(func() {
								title := v.Title
								if !v.Read {
									title = "● " + title
								}
								ui.Text(title).Style(s.FontWeight(s.Bold))
								ui.Text(v.Message)
								if v.Timestamp > 0 {
									ui.Text(time.UnixMilli(v.Timestamp).Format("2006-01-02 15:04")).Style(mutedStyle)
								}
								ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
									if v.Type == "favorite_update" && v.Metadata.Source != "" && v.Metadata.ID != "" && v.Metadata.Source != "directplay" {
										ui.Button("去观看").Style(touchStyle).Disabled(t.busy).OnClick(func() {
											play := func() { a.router.Push(playPath(v.Metadata.Source, v.Metadata.ID, 0, 0)) }
											if !v.Read && v.ID != "" {
												mutate("mark_read", v.ID, play)
											} else {
												play()
											}
										})
									}
									if v.ID == "" {
										return
									}
									if !v.Read {
										ui.Button("标为已读").Style(touchStyle).Disabled(t.busy).OnClick(func() { mutate("mark_read", v.ID, nil) })
									}
									confirm := ui.NewSignal(false)
									ui.Button("删除").Style(touchStyle).Disabled(t.busy).OnClick(func() { confirm.Set(true) })
									ui.AlertDialog(confirm, "删除通知", v.Title, ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "删除", Destructive: true, OnClick: func() { mutate("delete", v.ID, nil) }})
								})
							})
						}
					})
				})
			})
		})
	})
}

type telegramInfo struct {
	Enabled bool
	Binding *struct {
		TelegramUsername, FirstName string
		NotificationsEnabled        bool
	}
}

func (a *app) telegramBinding() {
	t := a.task()
	reload := ui.NewSignal(0)
	refresh := func() { reload.Set(reload.Peek() + 1) }
	ui.Dynamic(func() {
		reload.Get()
		listPage(a, func(ctx context.Context, c *apiClient) ([]telegramInfo, error) {
			v, err := requestJSON[telegramInfo](ctx, c, "/api/telegram/bind")
			return []telegramInfo{v}, err
		}, refresh, func(items []telegramInfo) {
			v := items[0]
			if !v.Enabled && v.Binding == nil {
				return
			}
			ui.Row().Style(rowStyle, s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text("Telegram 绑定").Style(titleStyle)
				ui.Button("刷新状态").Style(touchStyle).Disabled(t.busy).OnClick(refresh)
			})
			if b := v.Binding; b != nil {
				status := "通知已关闭"
				if b.NotificationsEnabled {
					status = "通知已开启"
				}
				ui.Text(firstNonempty(b.TelegramUsername, b.FirstName, "已绑定") + " · " + status)
			}
			if !v.Enabled {
				return
			}
			confirm := ui.NewSignal(false)
			ui.Button("前往 Telegram 绑定").Style(touchStyle).Disabled(t.busy).OnClick(func() { confirm.Set(true) })
			ui.AlertDialog(confirm, "绑定 Telegram", "将在 Telegram 打开本站机器人，请核对账号后确认绑定。", ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "继续", OnClick: func() {
				t.busy.Set(true)
				t.status.Set("")
				ctx, cancel := context.WithTimeout(t.ctx, 20*time.Second)
				a.runRequest(ctx, cancel, func(ctx context.Context, c *apiClient) func() {
					var session struct{ Code, BotUsername string }
					data, err := c.do(ctx, "POST", "/api/telegram/bind", nil)
					if err == nil && (json.Unmarshal(data, &session) != nil || session.Code == "" || session.BotUsername == "") {
						err = errors.New("未获取绑定码")
					}
					if err == nil && ctx.Err() == nil {
						err = mygo.Native(moonAndroidPlugin).Call(ctx, "telegramBind", map[string]string{"bot": session.BotUsername, "token": session.Code}, nil)
					}
					return func() {
						t.busy.Set(false)
						if err != nil {
							t.status.Set("绑定请求失败，请检查站点及 Telegram 配置")
							return
						}
						t.status.Set("在 Telegram 确认后，点刷新状态查看结果")
					}
				})
			}})
		})
	})
	t.feedback()
}
