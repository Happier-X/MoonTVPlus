package main

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var playbackRates = []float64{1, 1.25, 1.5, 2, 0.75}
var playbackSteps = []int64{10, 15, 30, 60, 5}

func (p settings) speedIndex() int {
	if p.PlaybackSpeed < 0 || p.PlaybackSpeed >= len(playbackRates) {
		return 0
	}
	return p.PlaybackSpeed
}

func (p settings) seekSeconds() int64 {
	if p.SeekSeconds > 0 && p.SeekSeconds <= 3600 {
		return p.SeekSeconds
	}
	return playbackSteps[0]
}

func (a *app) playbackPreferences() {
	ui.Text("播放设置").Style(titleStyle)
	a.playbackOptions(runtime.GOOS == "android")
}
func (a *app) playbackOptions(phone bool) {
	prefs := a.store.loadSettings()
	problem := ui.NewSignal("")
	save := func(change func(*settings)) bool {
		saved := a.store.loadSettings()
		change(&saved)
		err := a.store.saveSettings(saved)
		problem.Set(humanError(err))
		return err == nil
	}
	autoNext := ui.NewSignal(prefs.AutoNext)
	ui.Button(func() string {
		if autoNext.Get() {
			return "自动连播 · 开"
		}
		return "自动连播 · 关"
	}).Style(touchStyle).OnClick(func() {
		next := !autoNext.Get()
		if save(func(p *settings) { p.AutoNext = next }) {
			autoNext.Set(next)
		}
	})
	if phone {
		cache := ui.NewSignal(prefs.NextEpisodePreCache)
		ui.Button(func() string {
			if cache.Get() {
				return "下集预缓冲 · Wi-Fi"
			}
			return "下集预缓冲 · 关"
		}).Style(touchStyle).OnClick(func() {
			next := !cache.Peek()
			if save(func(p *settings) { p.NextEpisodePreCache = next }) {
				cache.Set(next)
			}
		})
		ui.Text("短剧共用下集预缓冲开关，当前集缓冲充足才会准备下一集。").Style(mutedStyle)
		quick := ui.NewSignal(prefs.quickSeconds())
		ui.Button(func() string { return fmt.Sprintf("快捷快进 · %d 秒", quick.Get()) }).Style(touchStyle).OnClick(func() {
			values := []int64{90, 120, 15, 30, 60}
			next := values[(slices.Index(values, quick.Peek())+1)%len(values)]
			if save(func(p *settings) { p.QuickSeconds = next }) {
				quick.Set(next)
			}
		})
		disabled := ui.NewSignal(prefs.DisableAutoSource)
		ui.Button(func() string {
			if disabled.Get() {
				return "自动换源 · 关"
			}
			return "自动换源 · 开"
		}).Style(touchStyle).OnClick(func() {
			next := !disabled.Peek()
			if save(func(p *settings) { p.DisableAutoSource = next }) {
				disabled.Set(next)
			}
		})
	}
	speed := ui.NewSignal(prefs.speedIndex())
	ui.Button(func() string { return fmt.Sprintf("默认倍速 · %g×", playbackRates[speed.Get()]) }).Style(touchStyle).OnClick(func() {
		next := (speed.Get() + 1) % len(playbackRates)
		if save(func(p *settings) { p.PlaybackSpeed = next }) {
			speed.Set(next)
		}
	})
	jump := ui.NewSignal(prefs.seekSeconds())
	ui.Button(func() string { return fmt.Sprintf("快进快退 · %d 秒", jump.Get()) }).Style(touchStyle).OnClick(func() {
		index := slices.Index(playbackSteps, jump.Get())
		next := playbackSteps[(index+1)%len(playbackSteps)]
		if save(func(p *settings) { p.SeekSeconds = next }) {
			jump.Set(next)
		}
	})
	for _, input := range []struct {
		label string
		value func(*settings) *int64
	}{
		{"跳过片头（秒，0 关闭）", func(p *settings) *int64 { return &p.IntroSeconds }},
		{"跳过片尾（秒，0 关闭）", func(p *settings) *int64 { return &p.OutroSeconds }},
	} {
		value := ui.NewSignal(strconv.FormatInt(*input.value(&prefs), 10))
		ui.Text(input.label)
		ui.Row().Style(rowStyle).Children(func() {
			ui.TextInput(value).Label(input.label).Style(s.Grow(1), s.MinWidth(0))
			ui.Button("保存").Style(touchStyle).OnClick(func() {
				seconds, err := strconv.ParseInt(strings.TrimSpace(value.Get()), 10, 64)
				if err != nil || seconds < 0 || seconds > 600 {
					problem.Set("请输入 0 到 600 的整数秒")
					return
				}
				save(func(p *settings) { *input.value(p) = seconds })
			})
		})
	}
	ui.Text(problem).Style(dangerStyle)
}

const continueWatchingKey = "homeContinueWatchingEnabled"

func (a *app) syncPreferences() {
	page, stop := context.WithCancel(context.Background())
	ui.OnCleanup(stop)
	canSync, canRead, busy := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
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
				canRead.Set(canSync.Peek() || (runtime.GOOS == "android" && config.Enabled && config.Mode != "off"))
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
	if runtime.GOOS == "android" {
		a.androidHomePreferences(status)
	}
	ui.Show(canRead, func() {
		if runtime.GOOS == "android" {
			a.uploadPhoneSettings(page, busy, status)
		}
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
						var modules []homeModule
						var imported bool
						if runtime.GOOS == "android" && out.Payload != nil {
							modules, imported = decodeHomeModules(out.Payload.Data["homeModules"])
						}
						if imported {
							saved.HomeModules = modules
						}
						applied := 0
						if runtime.GOOS == "android" && out.Payload != nil {
							applied = readPhoneSettings(&saved, out.Payload.Data)
						}
						if len(loaded) == 0 && !imported && applied == 0 {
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
						if imported {
							a.homeModules.Set(modules)
						}
						status.Set("已读取云端设置，重新打开页面生效")

					}
				})
			})
			ui.Show(canSync, func() {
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
	})
	ui.Show(func() bool { return status.Get() != "" }, func() { ui.Text(status).Style(mutedStyle) })
}
