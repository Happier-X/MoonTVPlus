package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	s "github.com/egoist/mygo/style"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Fetch only while the app is visible. No message contents, account names
// or server URLs are shown on the lock screen.
func (a *app) inboxAlerts() {
	view := ui.Current()
	active := view.WindowActive()
	client := a.api
	id := "inbox-" + phoneKey(client.base, a.username.Peek())
	toggled := ui.NewSignal(a.store.loadSettings().PhoneNotifications)
	a.alerts = toggled
	ui.Watch(a.unread.Get, func(count, _ int) {
		if !active.Peek() || a.api != client || !a.mobileConfig.Peek().hasInbox() {
			return
		}
		args := inboxBinding(client, count)
		if args != nil {
			args["action"] = "count"
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				var result string
				_ = mygo.Native(moonAndroidPlugin).Call(ctx, "backgroundInbox", args, &result)
			}()
		}
	})
	ui.OnCleanup(func() { a.alerts = nil })
	ui.OnCleanup(mygo.App.OnNotificationClick(func(key string) {
		if key == id && client == a.api && a.mobileConfig.Peek().hasInbox() && a.router.Path() != "/notifications" {
			if a.exitFullscreen != nil {
				a.exitFullscreen()
			}
			a.router.Push("/notifications")
		}
	}))
	ui.Dynamic(func() {
		if !toggled.Get() || !a.mobileConfig.Get().hasInbox() {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		var shown *mygo.Notification
		ui.OnCleanup(func() {
			cancel()
			if shown != nil {
				shown.Close()
			}
		})
		ui.Watch(a.unread.Get, func(count, previous int) {
			if count == 0 && shown != nil {
				shown.Close()
				shown = nil
			}
			if count <= previous || !active.Peek() || a.router.Path() == "/notifications" {
				return
			}
			shown = mygo.NewNotification(mygo.NotificationOptions{ID: id, Title: "MoonTVPlus", Body: fmt.Sprintf("有 %d 条未读通知", count), Silent: true})
			go func(n *mygo.Notification) {
				request, end := context.WithTimeout(ctx, 45*time.Second)
				defer end()
				if n.ShowContext(request) != nil {
					view.Post(func() {
						if ctx.Err() == nil {
							a.notice.Set("系统通知未送达，请检查应用通知权限")
						}
					})
				}
			}(shown)
		})
		reload := ui.NewSignal(0)
		ui.Dynamic(func() {
			reload.Get()
			if !active.Get() {
				return
			}
			if reload.Peek() > 0 {
				a.loadUnread()
			}
			ui.OnCleanup(view.After(time.Minute, func() { reload.Set(reload.Peek() + 1) }))
		})
	})
}

// Scope every opt-in to a single canonical endpoint and current credential.
// No token is sent to the scheduler or retained in notification preferences.
func inboxBinding(client *apiClient, count int) map[string]any {
	if client == nil {
		return nil
	}
	token := client.currentToken()
	u, err := url.Parse(client.base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || token == "" || strings.ContainsAny(token, "\r\n") {
		return nil
	}
	target := client.base + notificationPath
	return map[string]any{"target": target, "signature": fmt.Sprintf("%x", sha256.Sum256([]byte(target+"\n"+token))), "count": max(0, count)}
}

func stopInboxJob() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var result string
		_ = mygo.Native(moonAndroidPlugin).Call(ctx, "backgroundInbox", map[string]string{"action": "disable"}, &result)
	}()
}

func (a *app) backgroundInboxSettings() {
	if runtime.GOOS != "android" || a.unread == nil || inboxBinding(a.api, 0) == nil {
		return
	}
	task := a.task()
	enabled := ui.NewSignal(false)
	change := func(action string) {
		if task.busy.Peek() {
			return
		}
		args := inboxBinding(a.api, a.unread.Peek())
		if args == nil {
			return
		}
		args["action"] = action
		task.busy.Set(true)
		task.status.Set("")
		ctx, stop := context.WithTimeout(task.ctx, time.Minute)
		a.runRequest(ctx, stop, func(ctx context.Context, c *apiClient) func() {
			var response string
			_ = mygo.Native(moonAndroidPlugin).Call(ctx, "backgroundInbox", args, &response)
			return func() {
				task.busy.Set(false)
				switch response {
				case "on", "off":
					enabled.Set(response == "on")
				case "permission":
					task.status.Set("请在系统设置中允许应用通知和站点未读提醒")
				case "session":
					task.status.Set("当前会话未保存在系统密钥库，无法开启后台检查")
				default:
					task.status.Set("暂时无法设置后台检查")
				}
			}
		})
	}
	ui.Button(func() string {
		if enabled.Get() {
			return "后台未读提醒 · 开"
		}
		return "后台未读提醒 · 关"
	}).Style(touchStyle, s.Width(s.Fill)).Disabled(task.busy).OnClick(func() {
		if enabled.Peek() {
			change("disable")
		} else {
			change("enable")
		}
	})
	ui.Text("退出应用后，系统约每 30 分钟联网检查本站未读数量，省电模式可能延迟。仅本次加密会话有效，登录续期或重启设备后需重新开启。").Style(mutedStyle)
	ui.Text(task.status).Style(mutedStyle)
	change("status")
}
