package main

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) settingsPage() {
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(pageStyle).Children(func() {
			a.backButton()
			ui.Text("主题 · 重启后应用").Style(titleStyle)
			theme := ui.NewSignal(a.prefs.Theme)
			autoNext := ui.NewSignal(a.prefs.AutoNext)
			exact := ui.NewSignal(a.prefs.ExactSearch)
			aggregate := ui.NewSignal(a.prefs.AggregateSearch)
			continueWatching := ui.NewSignal(!a.prefs.HideContinue)
			problem := ui.NewSignal("")
			save := func() {
				a.prefs.Theme, a.prefs.AutoNext, a.prefs.ExactSearch = theme.Get(), autoNext.Get(), exact.Get()
				a.prefs.AggregateSearch, a.prefs.HideContinue = aggregate.Get(), !continueWatching.Get()
				if err := a.store.saveSettings(a.prefs); err != nil {
					problem.Set(humanError(err))
					return
				}
				problem.Set("")
			}
			ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
				for _, option := range []struct{ value, label string }{{"", "跟随系统"}, {"light", "浅色"}, {"dark", "深色"}} {
					ui.Button(option.label).Style(touchStyle).
						Disabled(func() bool { return theme.Get() == option.value }).
						OnClick(func() { theme.Set(option.value); save() })
				}
			})
			ui.Button(func() string { return settingLabel("自动连播", autoNext.Get()) }).
				Style(touchStyle).OnClick(func() { autoNext.Set(!autoNext.Get()); save() })
			ui.Button(func() string { return settingLabel("精确搜索", exact.Get()) }).
				Style(touchStyle).OnClick(func() { exact.Set(!exact.Get()); save() })
			ui.Button(func() string { return settingLabel("聚合同名同年结果", aggregate.Get()) }).
				Style(touchStyle).OnClick(func() { aggregate.Set(!aggregate.Get()); save() })
			ui.Button(func() string { return settingLabel("首页继续观看", continueWatching.Get()) }).
				Style(touchStyle).OnClick(func() { continueWatching.Set(!continueWatching.Get()); save() })
			a.cloudPreferences(exact, aggregate, continueWatching, save)
			a.playbackPreferences()
			ui.Text("MoonTVPlus MyGo " + previewVersion + " · 预览包").Style(mutedStyle)
			a.updateCheck()
			ui.Text(problem).Style(dangerStyle)
		})
	})
}

func settingLabel(name string, enabled bool) string {
	if enabled {
		return name + " · 开"
	}
	return name + " · 关"
}

func filterExact(items []searchResult, query string) []searchResult {
	var filtered []searchResult
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item.Title), query) {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func (a *app) searchSuggestions() {
	ui.Dynamic(func() {
		query := strings.TrimSpace(a.query.Get())
		if a.busy.Get() || a.searched.Get() {
			return
		}
		options := ui.NewSignalFunc[[]string](nil, nil)
		ui.Dynamic(func() {
			for i, word := range options.Get() {
				if i == 3 {
					break
				}
				ui.Button(word).Style(touchStyle).OnClick(func() {
					a.query.Set(word)
					a.searchNow()
				})
			}
		})
		a.load(func(ctx context.Context, client *apiClient) func() {
			if query == "" {
				history, _ := requestJSON[[]string](ctx, client, "/api/searchhistory")
				return func() { options.Set(history) }
			}
			timer := time.NewTimer(350 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return func() {}
			case <-timer.C:
			}
			data, _ := requestJSON[struct {
				Suggestions []struct{ Text string } `json:"suggestions"`
			}](ctx, client, "/api/search/suggestions?q="+url.QueryEscape(query))
			var words []string
			for _, item := range data.Suggestions {
				words = append(words, item.Text)
			}
			return func() { options.Set(words) }
		})
	})
}

func matchesSearchFilter(item searchResult, source, year string) bool {
	source = strings.ToLower(strings.TrimSpace(source))
	year = strings.TrimSpace(year)
	return (source == "" || strings.Contains(strings.ToLower(item.SourceName), source) ||
		strings.Contains(strings.ToLower(item.Source), source)) && (year == "" || item.Year == year)
}

const settingsSyncPath = "/api/local-settings-sync"

func (a *app) cloudPreferences(exact, aggregate, continueWatching *ui.Signal[bool], save func()) {
	type syncConfig struct {
		Enabled      bool
		Mode         string
		PartialWrite bool
	}
	config := ui.NewSignal(syncConfig{})
	busy := ui.NewSignal(false)
	status := ui.NewSignal("")
	a.load(func(ctx context.Context, client *apiClient) func() {
		cfg, _ := requestJSON[syncConfig](ctx, client, settingsSyncPath+"?mode=config")
		return func() { config.Set(cfg) }
	})
	ctx, stop := context.WithCancel(context.Background())
	ui.OnCleanup(stop)
	request := func(work func(context.Context, *apiClient) func()) {
		busy.Set(true)
		requestCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		a.runRequest(requestCtx, cancel, func(ctx context.Context, client *apiClient) func() {
			apply := work(ctx, client)
			return func() { busy.Set(false); apply() }
		})
	}
	ui.Show(func() bool { return config.Get().Enabled && config.Get().Mode != "off" }, func() {
		ui.Button("从云端读取首页与搜索偏好").Style(touchStyle).Disabled(busy).OnClick(func() {
			request(func(ctx context.Context, client *apiClient) func() {
				res, err := requestJSON[struct {
					Payload *struct{ Data map[string]string }
				}](ctx, client, settingsSyncPath)
				return func() {
					if err != nil {
						status.Set(humanError(err))
						return
					}
					if res.Payload == nil {
						status.Set("云端没有保存的设置")
						return
					}
					for key, signal := range map[string]*ui.Signal[bool]{
						"exactSearch": exact, "defaultAggregateSearch": aggregate,
						"homeContinueWatchingEnabled": continueWatching,
					} {
						if value, err := strconv.ParseBool(res.Payload.Data[key]); err == nil {
							signal.Set(value)
						}
					}
					save()
					status.Set("已读取云端偏好")
				}
			})
		})
		ui.Show(func() bool { return config.Get().PartialWrite }, func() {
			ui.Button("同步首页与搜索偏好到云端").Style(touchStyle).Disabled(busy).OnClick(func() {
				data := map[string]string{
					"exactSearch":                 strconv.FormatBool(exact.Get()),
					"defaultAggregateSearch":      strconv.FormatBool(aggregate.Get()),
					"homeContinueWatchingEnabled": strconv.FormatBool(continueWatching.Get()),
				}
				request(func(ctx context.Context, client *apiClient) func() {
					_, err := client.do(ctx, "PATCH", settingsSyncPath, map[string]any{"data": data})
					return func() {
						if err != nil {
							status.Set(humanError(err))
						} else {
							status.Set("已同步三个偏好")
						}
					}
				})
			})
		})
		ui.Text(status).Style(mutedStyle)
	})
}
