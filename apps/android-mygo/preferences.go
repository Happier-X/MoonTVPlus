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
	prefs := []struct {
		key, label string
		value      *ui.Signal[bool]
		save       func(*settings, bool)
	}{
		{continueWatchingKey, "首页继续观看", a.continueWatching, func(s *settings, b bool) { s.HideContinueWatching = !b }},
		{"exactSearch", "按片名过滤", a.exactSearch, func(s *settings, b bool) { s.ExactSearch = b }},
		{"defaultAggregateSearch", "合并同名同年结果", a.aggregateSearch, func(s *settings, b bool) { s.AggregateSearch = b }},
	}
	for _, pref := range prefs {
		ui.Button(func() string {
			if pref.value.Get() {
				return pref.label + " · 开"
			}
			return pref.label + " · 关"
		}).Style(touchStyle).OnClick(func() {
			enabled := !pref.value.Get()
			saved := a.store.loadSettings()
			pref.save(&saved, enabled)
			if err := a.store.saveSettings(saved); err != nil {
				status.Set(humanError(err))
				return
			}
			pref.value.Set(enabled)
			status.Set("")
		})
	}
	ui.Show(canSync, func() {
		ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
			ui.Button("读取云端浏览设置").Style(touchStyle).Disabled(busy).OnClick(func() {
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
						loaded := map[string]bool{}
						saved := a.store.loadSettings()
						if out.Payload != nil {
							for _, pref := range prefs {
								if value, err := strconv.ParseBool(out.Payload.Data[pref.key]); err == nil {
									pref.save(&saved, value)
									loaded[pref.key] = value
								}
							}
						}
						if len(loaded) == 0 {
							status.Set("云端没有浏览设置")
							return
						}
						if err := a.store.saveSettings(saved); err != nil {
							status.Set(humanError(err))
							return
						}
						for _, pref := range prefs {
							if value, ok := loaded[pref.key]; ok {
								pref.value.Set(value)
							}
						}
						status.Set("已读取云端浏览设置")

					}
				})
			})
			ui.Button("保存浏览设置到云端").Style(touchStyle).Disabled(busy).OnClick(func() {
				data := make(map[string]string, len(prefs))
				for _, pref := range prefs {
					data[pref.key] = strconv.FormatBool(pref.value.Get())
				}
				busy.Set(true)
				status.Set("")
				ctx, cancel := context.WithTimeout(page, 15*time.Second)
				a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
					_, err := client.do(ctx, http.MethodPatch, "/api/local-settings-sync",
						map[string]any{"data": data})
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
