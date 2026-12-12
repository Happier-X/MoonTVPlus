package main

import (
	"context"
	"fmt"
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
