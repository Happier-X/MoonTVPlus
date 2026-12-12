package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	androidSourceTimeout = 9 * time.Second
	androidMaxAlternates = 3
	androidStallTimeout  = 20 * time.Second
)

type androidRecoveryHooks struct {
	prepared *preparedEpisode
	fail     func(reason string, automatic bool)
}

type androidPlaybackStall struct {
	position time.Duration
	since    time.Time
}

func (s *androidPlaybackStall) update(now time.Time, position time.Duration) {
	if position != s.position {
		s.position, s.since = position, now
	}
}

func (s *androidPlaybackStall) expired(now time.Time, eligible bool) bool {
	if !eligible {
		s.since = now
		return false
	}
	return now.Sub(s.since) >= androidStallTimeout
}

// This state belongs to one mounted playback route. Each attempt owns its
// callbacks and uses the same episode index and last confirmed resume time.
type androidSourceRecovery struct {
	index      int
	position   int64
	generation uint64
	tried      map[string]bool
	alternates int
	disabled   bool
}

func (r *androidSourceRecovery) begin(item searchResult) uint64 {
	r.generation++
	r.tried[detailPath(item.Source, item.ID)] = true
	return r.generation
}

func (r *androidSourceRecovery) next(items []searchResult) (searchResult, bool) {
	if r.disabled || r.alternates >= androidMaxAlternates {
		return searchResult{}, false
	}
	for _, item := range items {
		if !r.tried[detailPath(item.Source, item.ID)] {
			r.alternates++
			return item, true
		}
	}
	return searchResult{}, false
}

func (r *androidSourceRecovery) observe(generation uint64, current videoState) {
	if generation == r.generation && current.Ready && current.DurationMS > 0 && !current.Live {
		r.position = max(0, current.PositionMS/1000)
	}
}

func hasPlaybackEpisode(item searchResult, index int) bool {
	return index >= 0 && index < len(item.Episodes) && strings.TrimSpace(item.Episodes[index]) != ""
}

func sameAndroidTitle(a, b searchResult) bool {
	return a.Title == b.Title && a.Year == b.Year &&
		(a.DoubanID == 0 || b.DoubanID == 0 || a.DoubanID == b.DoubanID)
}

func androidSourceCandidates(original searchResult, index int, items []searchResult) []searchResult {
	ranked := matchingPlaybackSources(original, index, items, true)
	ranked = slices.DeleteFunc(ranked, func(item searchResult) bool {
		return item.Source == "directplay" || !sameAndroidTitle(original, item)
	})
	slices.SortStableFunc(ranked, func(a, b searchResult) int {
		return cmp.Or(cmp.Compare(b.Weight, a.Weight), cmp.Compare(searchSource(a), searchSource(b)),
			cmp.Compare(a.Source, b.Source), cmp.Compare(a.ID, b.ID))
	})
	return ranked
}

type androidPlayAttempt struct {
	prepared   *preparedEpisode
	detail     *searchResult
	media      string
	generation uint64
	message    string
	failed     bool
}

func (a *app) androidPlayPage(original searchResult, index int, position int64, manualSource bool) {
	page, closePage := context.WithCancel(context.Background())
	ui.OnCleanup(closePage)
	client := a.api
	recovery := androidSourceRecovery{index: index, position: max(0, position), tried: make(map[string]bool)}
	identity := original
	view := ui.NewSignal(androidPlayAttempt{message: "正在获取播放地址…"})
	notice := ui.NewSignal("")
	location := a.router.Location()
	valid := func(generation uint64) bool {
		return page.Err() == nil && a.api == client && a.router.Location() == location && recovery.generation == generation
	}
	var cancelWork context.CancelFunc = func() {}
	var candidates []searchResult
	var searched bool
	var failures []string
	var direct androidPlayAttempt
	picking := ui.NewSignal(false)
	a.androidPlaybackBackShortcut(picking)
	manual := ui.NewSignalFunc([]searchResult(nil), nil)
	manualStatus := ui.NewSignal("")
	manualSearching := ui.NewSignal(false)

	finish := func(reason string) {
		cancelWork()
		recovery.generation++
		notice.Set("")
		if len(failures) > 0 {
			reason += "\n" + strings.Join(failures, "\n")
		}
		view.Set(androidPlayAttempt{message: reason, failed: true})
	}

	var load func(searchResult, bool)
	var failed func(searchResult, string)
	failed = func(item searchResult, reason string) {
		cancelWork()
		recovery.generation++ // Retire the player before looking for another source.
		failures = append(failures, searchSource(item)+" · "+reason)
		switch {
		case recovery.disabled:
			finish("当前分集无法播放，自动换源已关闭。")
			return
		case original.Source == "directplay" || !mygo.App.IsActive():
			finish("当前分集无法播放。")
			return
		case searched:
			if next, ok := recovery.next(candidates); ok {
				load(next, true)
				return
			}
			finish("没有更多可自动尝试的片源。")
			return
		case identity.Title == "" || identity.Year == "" || identity.Year == "unknown":
			finish("缺少片名或年份，无法确认同片来源。")
			return
		}
		generation := recovery.generation
		view.Set(androidPlayAttempt{message: "正在查找包含当前分集的其他片源…"})
		ctx, cancel := context.WithTimeout(page, androidSourceTimeout)
		cancelWork = cancel
		title := identity.Title
		a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
			items, err := client.searchScoped(ctx, title, client.scope.special(original.Source))
			return func() {
				if !valid(generation) {
					return
				}
				if err != nil {
					finish("查找其他片源失败。")
					return
				}
				searched = true
				candidates = androidSourceCandidates(identity, recovery.index, items)
				if next, ok := recovery.next(candidates); ok {
					load(next, true)
				} else {
					finish("没有找到包含当前分集的其他片源。")
				}
			}
		})
	}
	load = func(item searchResult, alternate bool) {
		cancelWork()
		generation := recovery.begin(item)
		message := "正在获取播放地址…"
		if alternate {
			message = fmt.Sprintf("正在尝试第 %d 个备用源 · %s", recovery.alternates, searchSource(item))
		}
		notice.Set("")
		view.Set(androidPlayAttempt{message: message})
		ctx, cancel := context.WithCancel(page)
		cancelWork = cancel
		if generation == 1 && !alternate && !manualSource && position == 0 {
			if p := a.takePrepared(item, index); p != nil {
				identity = p.detail
				view.Set(androidPlayAttempt{detail: &p.detail, media: p.media, generation: generation, prepared: p})
				return
			}
		}
		loadSkip := a.mobileConfig != nil && a.mobileConfig.Peek().StorageType != "" && a.mobileConfig.Peek().StorageType != "localstorage"
		a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
			fresh, stopFresh := context.WithTimeout(ctx, androidSourceTimeout)
			item.short = original.short
			detail, err := client.episodeDetails(fresh, item, index, loadSkip)
			stopFresh()
			// Older entries can lack route metadata. Cached details can identify
			// the film even when a fresh episode request fails.
			metadata := item
			if err != nil && !alternate && item.Source != "directplay" &&
				(item.Title == "" || item.Year == "" || item.Year == "unknown") {
				metaCtx, stop := context.WithTimeout(ctx, androidSourceTimeout)
				defer stop()
				if cached, cachedErr := client.detail(metaCtx, item.Source, item.ID, false); cachedErr == nil {
					metadata = cached
				}
			}
			return func() {
				if !valid(generation) {
					return
				}
				if !alternate {
					if err == nil {
						metadata = detail
						metadata.Title = firstNonempty(detail.Title, item.Title)
						if metadata.Year == "" || metadata.Year == "unknown" {
							metadata.Year = item.Year
						}
					}
					identity = metadata
					identity.Source, identity.ID = item.Source, item.ID
				}
				if err != nil {
					failed(item, "获取播放详情失败")
					return
				}
				if alternate {
					detail.Title = firstNonempty(detail.Title, item.Title)
					if detail.Year == "" || detail.Year == "unknown" {
						detail.Year = item.Year
					}
				}
				if alternate && !sameAndroidTitle(identity, detail) {
					failed(item, "详情与当前影片不匹配")
					return
				}
				if !hasPlaybackEpisode(detail, recovery.index) {
					failed(item, "该源缺少当前分集")
					return
				}
				detail.Source, detail.ID = item.Source, item.ID
				media := client.vodURL(&detail, recovery.index)
				if problem := platformMediaURLProblem(media, client.base); problem != "" {
					if raw := androidDirectVODFallback(&detail, recovery.index, media, client.base); raw != "" && direct.detail == nil {
						direct = androidPlayAttempt{detail: &detail, media: raw}
					}
					failed(item, problem)
					return
				}
				if alternate {
					notice.Set(message)
				}
				view.Set(androidPlayAttempt{detail: &detail, media: media, generation: generation})
			}
		})
	}
	start := func(suppressAuto bool) {
		recovery.disabled = suppressAuto || a.store.loadSettings().DisableAutoSource
		recovery.tried = make(map[string]bool)
		recovery.alternates = 0
		searched, candidates, failures = false, nil, nil
		direct = androidPlayAttempt{}
		load(identity, false)
	}
	retry := func() { start(false) }
	findManual := func() {
		if manualSearching.Peek() {
			return
		}
		manualStatus.Set("正在查找可换片源…")
		manualSearching.Set(true)
		ctx, cancel := context.WithTimeout(page, androidSourceTimeout)
		title := identity.Title
		a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
			items, err := client.searchScoped(ctx, title, client.scope.special(original.Source))
			return func() {
				manualSearching.Set(false)
				if err != nil {
					manualStatus.Set("查找片源失败，请重试。")
					return
				}
				matches := playbackSources(identity, index, items)
				manual.Set(matches)
				manualStatus.Set("")
				if len(matches) == 0 {
					manualStatus.Set("暂无包含当前分集的其他片源")
				}
			}
		})
	}
	ui.OnCleanup(mygo.App.OnDidResignActive(func() {
		current := view.Peek()
		if len(failures) > 0 && !current.failed && current.detail == nil {
			finish("自动换源已暂停，返回后可重试。")
		}
	}))
	ui.Show(func() bool { return notice.Get() != "" }, func() {
		ui.Row().Style(rowStyle, s.Padding(4, 12)).Children(func() {
			ui.Text(notice).Style(mutedStyle, s.Grow(1))
			ui.Button("停止自动换源").Style(touchStyle).OnClick(func() {
				if notice.Peek() != "" {
					recovery.disabled = true
					finish("已停止本次自动换源。")
				}
			})
		})
	})
	ui.Dynamic(func() {
		current := view.Get()
		if current.detail != nil {
			generation := current.generation
			hooks := &androidRecoveryHooks{prepared: current.prepared, fail: func(reason string, automatic bool) {
				if !valid(generation) {
					return
				}
				if automatic && current.prepared != nil {
					load(identity, false)
				} else if automatic {
					failed(*current.detail, reason)
				} else {
					notice.Set("")
				}
			}}
			a.playBody(current.detail, index, recovery.position, current.media, hooks, func(state videoState) {
				recovery.observe(generation, state)
				if state.Ready && !state.Checkpoint && valid(generation) {
					notice.Set("")
				}
			})
			return
		}
		// Snapshot metadata for the picker rendered with this state.
		detail := identity
		available := detail.Title != "" && detail.Year != "" && detail.Year != "unknown" && original.Source != "directplay"
		var openPicker func()
		if current.failed && available {
			openPicker = func() {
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
					if current.failed && direct.detail != nil {
						ui.Button("尝试 HTTPS 直连").Style(touchStyle).OnClick(func() {
							attempt := direct
							attempt.generation = recovery.begin(*attempt.detail)
							view.Set(attempt)
						})
					}
					if !current.failed && len(failures) > 0 {
						ui.Button("停止自动换源").Style(touchStyle).OnClick(func() {
							recovery.disabled = true
							finish("已停止本次自动换源。")
						})
					}
				})
			})
		})
		if openPicker != nil {
			a.androidWatchPicker(&detail, index, picking, ui.NewSignal(true), androidWatchChoices{
				sources: manual, status: manualStatus, searching: manualSearching, findSources: findManual,
				selectEpisode: func(target int) { a.router.Replace(playResultPath(detail, target, 0)) },
				chooseSource:  func(item searchResult) { a.router.Replace(manualSourcePath(item, index, recovery.position)) },
			})
		}
	})
	// Let the route finish mounting before starting the first request.
	a.win.Update(func() {
		if valid(0) {
			start(manualSource)
		}
	})
}
