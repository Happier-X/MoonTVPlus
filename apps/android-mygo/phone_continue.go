package main

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// readLibrary already sorts by save time and excludes the special library.
func recentSeries(items []libraryEntry) []libraryEntry {
	var out []libraryEntry
	for _, e := range items {
		if e.Origin == "live" || e.IsShort || e.Source == "directplay" || e.TotalEpisodes < 1 || e.Source == "" || e.ID == "" {
			continue
		}
		out = append(out, e)
		if len(out) == 6 {
			break
		}
	}
	return out
}

func refreshSeries(ctx context.Context, c *apiClient, items []libraryEntry, emit func(string, int)) {
	work := recentSeries(items)
	var wg sync.WaitGroup
	for i := 0; i < min(2, len(work)); i++ {
		wg.Go(func() {
			for j := i; j < len(work) && ctx.Err() == nil; j += 2 {
				entry := work[j]
				fetch, stop := context.WithTimeout(ctx, 9*time.Second)
				d, err := c.detail(fetch, entry.Source, entry.ID, true)
				stop()
				if err == nil && ctx.Err() == nil {
					emit(entry.Source+"+"+entry.ID, len(d.Episodes))
				}
			}
		})
	}
	wg.Wait()
}

func (a *app) phoneContinue() {
	view := ui.Current()
	active := view.WindowActive()
	reload := ui.NewSignal(0)
	ui.Dynamic(func() {
		reload.Get()
		revision := a.historyRevision.Get()
		c := a.api
		ctx, stop := context.WithCancel(context.Background())
		ui.OnCleanup(stop)
		valid := func() bool { return ctx.Err() == nil && a.api == c && revision == a.historyRevision.Peek() }
		data := ui.NewSignal[*pageResult[libraryEntry]](nil)
		go func() {
			request, end := context.WithTimeout(ctx, 25*time.Second)
			defer end()
			items, err := readLibrary(request, c, playRecordsPath)
			view.Post(func() {
				if valid() {
					data.Set(&pageResult[libraryEntry]{items, err})
				}
			})
		}()
		ui.Dynamic(func() {
			result := data.Get()
			if result == nil {
				ui.Text("正在读取观看记录…").Style(mutedStyle)
				return
			}
			if result.err != nil {
				ui.Text("观看记录加载失败 · " + humanError(result.err)).Style(dangerStyle)
				if isSessionFailure(result.err) {
					ui.Button("前往账号").Style(touchStyle).OnClick(func() { a.router.Push("/account") })
				} else {
					ui.Button("重试").Style(touchStyle).OnClick(func() { reload.Set(reload.Peek() + 1) })
				}
				return
			}
			items := result.items
			if len(items) == 0 {
				return
			}
			busy, confirm, problem := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal("")
			counts := ui.NewSignalFunc(map[string]int{}, nil)
			ui.Dynamic(func() {
				if busy.Get() || !active.Get() || a.router.Path() != "/" || len(recentSeries(items)) == 0 {
					return
				}
				refresh, cancel := context.WithCancel(ctx)
				ui.OnCleanup(cancel)
				go func() {
					ticker := time.NewTicker(time.Minute)
					defer ticker.Stop()
					for {
						refreshSeries(refresh, c, items, func(key string, n int) {
							view.Post(func() {
								if !valid() || refresh.Err() != nil || busy.Peek() || counts.Peek()[key] == n {
									return
								}
								next := maps.Clone(counts.Peek())
								next[key] = n
								counts.Set(next)
							})
						})
						select {
						case <-ticker.C:
						case <-refresh.Done():
							return
						}
					}
				}()
			})
			ui.Column().Style(s.Width(s.Fill), s.Gap(16)).Children(func() {
				a.continueHeading(busy, confirm)
				ui.Show(func() bool { return problem.Get() != "" }, func() { ui.Text(problem.Get).Style(dangerStyle) })
				a.continueShelf(items, counts)
			})
			ui.AlertDialog(confirm, "清空播放记录", "确定清空全部普通播放记录？此操作无法撤销。",
				ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "确认清空", Destructive: true, OnClick: func() {
					keys := visibleSelection(items, nil)
					// An empty DELETE clears *both* libraries. Never send one.
					if !valid() || busy.Peek() || len(keys) == 0 {
						return
					}
					busy.Set(true)
					problem.Set("")
					remove := c.queueHistoryMutation(func() error {
						if c.currentToken() == "" {
							return errSessionExpired
						}
						request, end := context.WithTimeout(context.Background(), 15*time.Second)
						defer end()
						_, err := c.do(request, http.MethodDelete, playRecordsPath, map[string][]string{"keys": keys})
						return err
					})
					go func() {
						err := remove()
						view.Post(func() {
							if a.api != c {
								return
							}
							if err == nil {
								a.historyRevision.Set(a.historyRevision.Peek() + 1)
								return
							}
							if valid() {
								busy.Set(false)
								problem.Set("清空失败 · " + humanError(err))
							}
						})
					}()
				}})
		})
	})
}

func (a *app) continueHeading(busy, confirm *ui.Signal[bool]) {
	ui.Row().Style(rowStyle, s.Gap(4)).Children(func() {
		ui.Text("继续观看").Role(ui.RoleHeading).Level(2).Style(titleStyle, equalCellStyle)
		ui.ButtonBase().Label("清空").Style(s.Height(36), s.Padding(0, 6), s.Justify(s.Center)).Disabled(busy).OnClick(func() { confirm.Set(true) }).Children(func() {
			ui.Text(func() string {
				if busy.Get() {
					return "清空中…"
				}
				return "清空"
			}).Style(mutedStyle, s.FontSize(14))
		})
		ui.ButtonBase().Label("查看全部播放记录").Style(s.Width(32), s.Height(32), s.Align(s.Center), s.Justify(s.Center)).OnClick(func() { a.router.Push("/history") }).Children(func() { ui.Icon(playbackIcon("M9 6l6 6-6 6")).Style(s.Width(16), s.Height(16), mutedStyle) })
	})
}

func (a *app) androidHomeContinueCards(items []libraryEntry) {
	a.continueShelf(items, ui.NewSignalFunc(map[string]int{}, nil))
}
func (a *app) continueShelf(items []libraryEntry, counts *ui.Signal[map[string]int]) {
	homeShelf("继续观看", 192, items, func(entry libraryEntry) {
		open := func() { a.openHistoryEntry(entry) }
		item := searchResult{Source: entry.Source, SourceName: entry.SourceName, ID: entry.ID, Title: entry.Title, Year: entry.Year, Poster: entry.Cover, short: entry.IsShort}
		count := ui.NewMemo(func() int { return counts.Get()[entry.Source+"+"+entry.ID] })
		ui.Dynamic(func() {
			e := entry
			e.TotalEpisodes = max(entry.TotalEpisodes, count.Get())
			added := max(e.NewEpisodes, e.TotalEpisodes-entry.TotalEpisodes)
			ui.Box().Style(s.Width(s.Fill)).Children(func() {
				phoneBadges{source: e.SourceName}.card(e.Title, e.watchLabel(), e.Cover, 3.0/2, e.watchProgress(), open, a.holdCard(item, true, open))
				if added > 0 {
					ui.Text(fmt.Sprintf("+%d", added)).PassThrough(true).Style(s.Position(s.Absolute), s.Right(2), s.Top(2), s.MinWidth(28), s.TextAlign(s.Center), s.Padding(6, 4), s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(videoInk), s.Background(s.Hex("#0284c7")), s.Radius(14))
				}
			})
		})
	})
}
