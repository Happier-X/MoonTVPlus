package main

import (
	"context"
	"net/http"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const continueWatchingKey = "homeContinueWatchingEnabled"

func (a *app) syncPreferences() {
	page, stop := context.WithCancel(context.Background())
	ui.OnCleanup(stop)
	canSync, busy := ui.NewSignal(false), ui.NewSignal(false)
	status := ui.NewSignal("")
	a.load(func(ctx context.Context, client *apiClient) func() {
		config, err := requestJSON[struct {
			Enabled, PartialWrite bool
			Mode                  string
		}](
			ctx, client, "/api/local-settings-sync?mode=config")
		return func() {
			if err == nil {
				canSync.Set(config.Enabled && config.Mode != "off" && config.PartialWrite)
			}
		}
	})
	setContinue := func(enabled bool) {
		saved := a.store.loadSettings()
		saved.HideContinueWatching = !enabled
		if err := a.store.saveSettings(saved); err != nil {
			status.Set(humanError(err))
			return
		}
		a.continueWatching.Set(enabled)
	}
	ui.Button(func() string {
		if a.continueWatching.Get() {
			return "首页继续观看 · 开"
		}
		return "首页继续观看 · 关"
	}).Style(touchStyle).OnClick(func() {
		status.Set("")
		setContinue(!a.continueWatching.Get())
	})
	ui.Show(canSync, func() {
		ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
			ui.Button("读取云端首页设置").Style(touchStyle).Disabled(busy).OnClick(func() {
				busy.Set(true)
				status.Set("")
				ctx, cancel := context.WithTimeout(page, 15*time.Second)
				a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
					out, err := requestJSON[struct {
						Payload *struct{ Data map[string]string }
					}](ctx, client, "/api/local-settings-sync")
					return func() {
						busy.Set(false)
						if err != nil {
							status.Set(humanError(err))
							return
						}
						if out.Payload != nil {
							if enabled, err := strconv.ParseBool(out.Payload.Data[continueWatchingKey]); err == nil {
								setContinue(enabled)
								return
							}
						}
						status.Set("云端没有首页设置")
					}
				})
			})
			ui.Button("保存首页设置到云端").Style(touchStyle).Disabled(busy).OnClick(func() {
				enabled := strconv.FormatBool(a.continueWatching.Get())
				busy.Set(true)
				status.Set("")
				ctx, cancel := context.WithTimeout(page, 15*time.Second)
				a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
					_, err := client.do(ctx, http.MethodPatch, "/api/local-settings-sync",
						map[string]any{"data": map[string]string{continueWatchingKey: enabled}})
					return func() {
						busy.Set(false)
						if err != nil {
							status.Set(humanError(err))
							return
						}
						status.Set("已保存到云端")
					}
				})
			})
		})
	})
	ui.Show(func() bool { return status.Get() != "" }, func() { ui.Text(status).Style(mutedStyle) })
}
