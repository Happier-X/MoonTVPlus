package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type androidRecoveryHooks struct {
	prepared    *preparedEpisode
	fail        func(reason string, automatic bool)
	warm, quiet func()
	watch       func(time.Time)
	remember    func([]searchResult)
	rate        *ui.Signal[int]
}

type androidPlayAttempt struct {
	prepared   *preparedEpisode
	detail     *searchResult
	media      string
	generation uint64
	message    string
	failed     bool
}

// The visible route owns this session. Only immutable request inputs leave
// the UI thread. Search spans attempts until playback actually advances.
type androidRecoverySession struct {
	androidSourceRecovery
	page                                             context.Context
	client                                           *apiClient
	original, identity                               searchResult
	special, loadSkip, disableAuto, suppressPrepared bool
	seed, rows                                       []searchResult
	failures                                         []string
	direct                                           androidPlayAttempt
	waiting, searched                                bool
	searchCancel                                     context.CancelFunc
	searchID                                         uint64
	cancelWork                                       context.CancelFunc
	budget, slow                                     *time.Timer
	deadline                                         time.Time
	pending                                          map[string]bool
	work                                             context.Context

	post            func(func())
	active, visible func() bool
	show            func(androidPlayAttempt)
	notify          func(string)
	takePrepared    func(searchResult, int) *preparedEpisode
}

func (r *androidRecoverySession) valid(generation uint64) bool {
	return r.page.Err() == nil && r.visible() && generation == r.generation
}
func (r *androidRecoverySession) allowed() bool {
	return r.client.inPlaybackScope(r.original.Source, r.special)
}
func (r *androidRecoverySession) request(ctx context.Context, cancel context.CancelFunc, work func(context.Context, *apiClient) func()) {
	go func() {
		defer cancel()
		apply := work(ctx, r.client)
		if ctx.Err() != context.Canceled {
			r.post(apply)
		}
	}()
}
func (r *androidRecoverySession) stopSearch() {
	r.searchID++
	if r.searchCancel != nil {
		r.searchCancel()
		r.searchCancel = nil
	}
}

func (r *androidRecoverySession) quiet() {
	if r.searchCancel != nil {
		r.stopSearch()
	}
	if r.budget != nil {
		r.budget.Stop()
		r.budget = nil
		r.deadline = time.Time{}
	}
	r.notify("")
}

func (r *androidRecoverySession) stopWork() {
	if r.cancelWork != nil {
		r.cancelWork()
	}
	if r.slow != nil {
		r.slow.Stop()
		r.slow = nil
	}
	for k := range r.pending {
		delete(r.tried, k)
	}
	clear(r.pending)
	r.waiting = false
}

func (r *androidRecoverySession) close() {
	r.stopWork()
	r.stopSearch()
	if r.budget != nil {
		r.budget.Stop()
	}
}

func (r *androidRecoverySession) finish(reason string) {
	r.stopWork()
	r.quiet()
	r.generation++
	if len(r.failures) > 0 {
		reason += "\n" + strings.Join(r.failures[max(0, len(r.failures)-6):], "\n")
	}
	r.show(androidPlayAttempt{message: reason, failed: true})
}

func (r *androidRecoverySession) arm(since time.Time) {
	if r.budget != nil {
		return
	}
	until := since.Add(androidRecoveryLimit)
	r.deadline = until
	r.budget = time.AfterFunc(time.Until(until), func() {
		r.post(func() {
			if r.valid(r.generation) && r.deadline == until {
				r.finish("本轮等待已达上限，请重试或手动换源。")
			}
		})
	})
}

func (r *androidRecoverySession) candidates() []searchResult {
	if !r.allowed() {
		return nil
	}
	return androidSourceCandidates(r.identity, r.index, r.rows)
}

func (r *androidRecoverySession) discover() {
	if r.searchCancel != nil || r.searched || r.disabled || !r.allowed() {
		return
	}
	ctx, cancel := context.WithTimeout(r.page, androidSourceTimeout)
	r.searchCancel = cancel
	r.searchID++
	id, anchor := r.searchID, r.identity
	current := func() bool { return r.searchID == id && r.valid(r.generation) && r.active() }
	go func() {
		defer cancel()
		err := r.client.discoverAndroid(ctx, anchor, r.special, func(meta searchResult, batch []searchResult) {
			r.post(func() {
				if !current() || !r.allowed() {
					return
				}
				if !identifiable(r.identity) && identifiable(meta) {
					r.identity = meta
				}
				r.rows = append(r.rows, batch...)
				r.pump()
			})
		})
		r.post(func() {
			if !current() {
				return
			}
			r.searchCancel = nil
			r.searchID++
			r.searched = true
			if err != nil {
				r.failures = append(r.failures, "查找其他片源未完成")
			}
			r.pump()
		})
	}()
}

func (r *androidRecoverySession) warm() {
	if r.disabled || !r.allowed() || !r.active() {
		return
	}
	r.arm(time.Now())
	if _, ok := r.next(r.candidates()); ok {
		r.notify("播放较慢，已有备用片源")
	} else if !r.searched {
		r.notify("播放较慢，正在查找备用片源…")
		r.discover()
	} else {
		r.notify("播放较慢，暂无其他匹配片源")
	}
}

func (r *androidRecoverySession) mount(result androidResolved, alternate bool) {
	r.stopWork()
	generation := r.begin(result.detail)
	r.media[androidMediaKey(result.media)] = true
	r.notify("")
	if alternate {
		r.alternates++
		r.notify(fmt.Sprintf("正在尝试第 %d 个备用源 · %s", r.alternates, searchSource(result.detail)))
	}
	r.show(androidPlayAttempt{detail: &result.detail, media: result.media, generation: generation})
}

func (r *androidRecoverySession) rememberFailure(item searchResult, result androidResolved) {
	if result.direct != "" && r.direct.detail == nil {
		r.direct = androidPlayAttempt{detail: &result.detail, media: result.direct}
	}
	r.failures = append(r.failures, searchSource(item)+" · "+result.problem)
}

func (r *androidRecoverySession) pump() {
	if !r.waiting {
		return
	}
	if !r.allowed() || !r.active() {
		r.finish("当前无法继续自动换源。")
		return
	}
	options := r.candidates()
	for len(r.pending) < androidDetailConcurrency {
		item, ok := r.next(options)
		if !ok {
			if len(r.pending) > 0 {
				return
			}
			if !r.searched {
				r.discover()
			} else {
				if !identifiable(r.identity) {
					r.finish("缺少可核对的影片信息，无法安全换源。")
				} else {
					r.finish("没有更多可自动尝试的片源。")
				}
			}
			return
		}
		key := detailPath(item.Source, item.ID)
		r.pending[key], r.tried[key] = true, true
		r.show(androidPlayAttempt{message: "正在核验当前分集 · " + searchSource(item)})
		generation, anchor := r.generation, r.identity
		ctx, cancel := context.WithTimeout(r.work, androidSourceTimeout)
		r.request(ctx, cancel, func(ctx context.Context, c *apiClient) func() {
			result := c.resolveAndroid(ctx, item, anchor, r.index, r.loadSkip, true, r.special)
			return func() {
				if !r.valid(generation) || !r.waiting {
					return
				}
				delete(r.pending, key)
				if !r.allowed() || !r.client.inPlaybackScope(item.Source, r.special) || !r.active() {
					r.finish("自动换源已暂停，请重试。")
					return
				}
				if result.problem == "" && r.media[androidMediaKey(result.media)] {
					result.problem = "与已失败的播放地址重复"
				}
				if result.problem == "" {
					r.mount(result, true)
					return
				}
				r.rememberFailure(item, result)
				r.pump()
			}
		})
	}
}

func (r *androidRecoverySession) failed(item searchResult, reason string) {
	r.stopWork()
	r.generation++
	r.failures = append(r.failures, searchSource(item)+" · "+reason)
	if r.disabled {
		r.finish("当前分集无法播放，自动换源已关闭。")
		return
	}
	if !r.allowed() || !r.active() {
		r.finish("当前分集无法播放。")
		return
	}
	r.arm(time.Now())
	r.notify("")
	r.waiting = true
	r.work, r.cancelWork = context.WithDeadline(r.page, r.deadline)
	// Give cached hits a head start. A slow cached detail must not block discovery.
	generation := r.generation
	r.slow = time.AfterFunc(500*time.Millisecond, func() {
		r.post(func() {
			if r.valid(generation) && r.waiting && r.active() {
				if _, ok := r.next(r.candidates()); !ok {
					r.discover()
				}
			}
		})
	})
	r.show(androidPlayAttempt{message: "正在查找包含当前分集的其他片源…"})
	r.pump()
}

func (r *androidRecoverySession) load(item searchResult, allowPrepared bool) {
	r.stopWork()
	r.arm(time.Now())
	generation := r.begin(item)
	r.show(androidPlayAttempt{message: "正在获取播放地址…"})
	if allowPrepared && r.takePrepared != nil && !r.suppressPrepared && r.position == 0 {
		if p := r.takePrepared(item, r.index); p != nil {
			r.identity = fillIdentity(p.detail, item)
			r.show(androidPlayAttempt{detail: &p.detail, media: p.media, generation: generation, prepared: p})
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.page, androidSourceTimeout)
	r.cancelWork = cancel
	r.slow = time.AfterFunc(androidWarmAfter, func() {
		r.post(func() {
			if r.valid(generation) && ctx.Err() == nil {
				r.warm()
			}
		})
	})
	r.request(ctx, cancel, func(ctx context.Context, c *apiClient) func() {
		result := c.resolveAndroid(ctx, item, item, r.index, r.loadSkip, false, r.special)
		return func() {
			if !r.valid(generation) {
				return
			}
			if result.detail.Source != "" {
				if !identifiable(r.identity) || compatibleTitle(r.identity, result.detail) {
					r.identity = fillIdentity(result.detail, r.identity)
				} else {
					r.identity = result.detail
				}
			}
			if result.problem != "" {
				if result.direct != "" {
					r.direct = androidPlayAttempt{detail: &result.detail, media: result.direct}
				}
				r.failed(item, result.problem)
				return
			}
			if item.Source != "directplay" && !r.allowed() {
				r.finish("当前来源不可用。")
				return
			}
			r.mount(result, false)
		}
	})
}

func (r *androidRecoverySession) start(suppressAuto bool) {
	r.quiet()
	r.disabled = suppressAuto || r.disableAuto
	r.pending = map[string]bool{}
	r.tried, r.media = map[string]bool{}, map[string]bool{}
	r.alternates = 0
	r.searched, r.rows, r.failures = false, nil, nil
	if !r.special {
		for _, v := range r.seed {
			if r.client.inPlaybackScope(v.Source, r.special) {
				r.rows = append(r.rows, v)
			}
		}
		if !identifiable(r.identity) {
			r.identity = historyIdentity(r.identity, r.rows)
		}
	}
	r.direct = androidPlayAttempt{}
	r.load(r.identity, r.generation == 0)
}

func (a *app) androidPlayPage(original searchResult, index int, position int64, manualSource bool) {
	page, closePage := context.WithCancel(context.Background())
	client, location := a.api, a.router.Location()
	special := client.scope.special(original.Source)

	view := ui.NewSignal(androidPlayAttempt{message: "正在获取播放地址…"})
	notice := ui.NewSignal("")
	rate := ui.NewSignal(a.store.loadSettings().speedIndex())
	picking := ui.NewSignal(false)
	a.androidPlaybackBackShortcut(picking)
	manual := ui.NewSignalFunc([]searchResult(nil), nil)
	manualStatus := ui.NewSignal("")
	manualSearching := ui.NewSignal(false)

	r := &androidRecoverySession{
		androidSourceRecovery: androidSourceRecovery{index: index, position: max(0, position)},
		page:                  page, client: client,
		original: original, identity: original,
		special: special, suppressPrepared: manualSource,
		disableAuto: a.store.loadSettings().DisableAutoSource,
		loadSkip:    a.mobileConfig != nil && a.mobileConfig.Peek().StorageType != "" && a.mobileConfig.Peek().StorageType != "localstorage",
		visible:     func() bool { return a.api == client && a.router.Location() == location },
		active:      a.playbackActive, post: a.win.Update,
		show:         func(v androidPlayAttempt) { view.Set(v) },
		notify:       func(s string) { notice.Set(s) },
		takePrepared: a.takePrepared,
	}
	if a.resultsClient == client && a.results != nil {
		r.seed = a.results.Peek()
	}
	ui.OnCleanup(func() { closePage(); r.close() })
	retry := func() { r.start(manualSource) }
	var cancelManual context.CancelFunc
	ui.Watch(picking.Get, func(open, _ bool) {
		if !open && cancelManual != nil {
			cancelManual()
			manualSearching.Set(false)
		}
	})
	findManual := func() {
		if manualSearching.Peek() {
			return
		}
		manualStatus.Set("正在查找可换片源…")
		manualSearching.Set(true)
		ctx, cancel := context.WithTimeout(page, androidSourceTimeout)
		cancelManual = cancel
		generation := r.generation
		title := r.identity.Title
		a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
			items, err := client.searchScoped(ctx, title, special)
			return func() {
				if !r.valid(generation) || !picking.Peek() || !r.allowed() {
					return
				}
				manualSearching.Set(false)
				if err != nil {
					manualStatus.Set("查找片源失败，请重试。")
					return
				}
				matches := androidManualSources(r.identity, r.index, items)
				manual.Set(matches)
				manualStatus.Set("")
				if len(matches) == 0 {
					manualStatus.Set("暂无包含当前分集的其他片源")
				}
			}
		})
	}
	suspend := func() {
		if a.inPip() {
			return
		}
		if cancelManual != nil {
			cancelManual()
			manualSearching.Set(false)
		}
		r.quiet()
		current := view.Peek()
		if !current.failed && current.detail == nil {
			r.finish("已暂停加载，返回后可重试。")
		}
	}
	ui.OnCleanup(mygo.App.OnDidResignActive(suspend))
	if a.pip != nil {
		ui.Watch(a.pip.shown.Get, func(on, _ bool) {
			if !on && !mygo.App.IsActive() {
				suspend()
			}
		})
	}
	ui.Show(func() bool { return notice.Get() != "" && !a.pipVisible() }, func() {
		ui.Row().Style(rowStyle, s.Padding(4, 12)).Children(func() {
			ui.Text(notice).Style(mutedStyle, s.Grow(1))
			ui.Button("停止自动换源").Style(touchStyle).OnClick(func() {
				if notice.Peek() != "" {
					r.disabled = true
					if view.Peek().detail != nil {
						r.quiet()
					} else {
						r.finish("已停止本次自动换源。")
					}
				}
			})
		})
	})
	ui.Dynamic(func() {
		current := view.Get()
		if current.detail != nil {
			generation := current.generation
			preparedStarted := false
			hooks := &androidRecoveryHooks{prepared: current.prepared, rate: rate,
				remember: func(items []searchResult) {
					if r.valid(generation) && r.allowed() {
						r.rows = append(r.rows, items...)
					}
				},
				watch: func(since time.Time) {
					if r.valid(generation) {
						r.arm(since)
					}
				},
				warm: func() {
					if r.valid(generation) {
						r.warm()
					}
				},
				quiet: func() {
					if r.valid(generation) {
						r.quiet()
					}
				},
				fail: func(reason string, automatic bool) {
					if !r.valid(generation) {
						return
					}
					if automatic && current.prepared != nil && !r.disabled && !preparedStarted {
						r.load(r.identity, false)
					} else if automatic {
						r.failed(*current.detail, reason)
					} else {
						r.quiet()
					}
				}}
			a.playBody(current.detail, r.index, r.position, current.media, hooks, func(state videoState) {
				if state.Ready && !state.Checkpoint && state.PositionMS > 0 {
					preparedStarted = true
				}
				r.observe(generation, state)
			})
			return
		}
		// Snapshot metadata for the picker rendered with this state.
		detail := r.identity
		available := identifiable(detail) && r.allowed()
		var openPicker func()
		if available {
			openPicker = func() {
				if !current.failed {
					r.disabled = true
					r.finish("已转为手动换源。")
				}
				picking.Set(true)
				findManual()
			}
		}
		var retryPlayback func()
		if current.failed {
			retryPlayback = retry
		}
		// Keep navigation and actions accessible in both orientations.
		a.androidPlaybackLoadingHeader(picking)
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Padding(12), s.Gap(8)).Children(func() {
				ui.Text(current.message).Role(ui.RoleStatus)
				ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
					if retryPlayback != nil {
						ui.PrimaryButton("重试播放").Style(touchStyle).OnClick(retryPlayback)
					}
					if openPicker != nil {
						ui.Button("手动换源").Style(touchStyle).OnClick(openPicker)
					}
					if current.failed && r.direct.detail != nil {
						ui.Button("尝试 HTTPS 直连").Style(touchStyle).OnClick(func() {
							if !r.allowed() || !client.inPlaybackScope(r.direct.detail.Source, special) {
								return
							}
							r.arm(time.Now())
							attempt := r.direct
							attempt.generation = r.begin(*attempt.detail)
							view.Set(attempt)
						})
					}
					if !current.failed && r.waiting {
						ui.Button("停止自动换源").Style(touchStyle).OnClick(func() {
							r.disabled = true
							r.finish("已停止本次自动换源。")
						})
					}
				})
			})
		})
		if openPicker != nil {
			a.androidWatchPicker(&detail, r.index, picking, ui.NewSignal(true), androidWatchChoices{
				sources: manual, status: manualStatus, searching: manualSearching, findSources: findManual,
				selectEpisode: func(target int) { a.router.Replace(playResultPath(detail, target, 0)) },
				chooseSource: func(item searchResult) {
					item.short = r.original.short
					a.router.Replace(manualSourcePath(item, r.index, r.position))
				},
			})
		}
	})
	// Let the route r.finish mounting before starting the first request.
	a.win.Update(func() {
		if r.valid(0) {
			r.start(manualSource)
		}
	})
}
