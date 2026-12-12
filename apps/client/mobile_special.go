package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var errSpecialDisabled = errors.New("本机尚未开启特殊源")

// The server still decides which of these sources the account may use.
// Keys come from the signed-in site's layout, never from a route parameter.
type sourceScope struct {
	relayOnly  atomic.Bool
	mu         sync.Mutex
	keys       atomic.Pointer[[]string]
	categories []customCategory
	until      atomic.Int64
}

func (sc *sourceScope) load(ctx context.Context, c *apiClient) error {
	if sc == nil || sc.keys.Load() != nil {
		return nil
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.keys.Load() != nil {
		return nil
	}
	data, err := c.do(ctx, "GET", "/", nil)
	if err != nil {
		return err
	}
	items, keys, relayOnly := siteCategories(data)
	sc.relayOnly.Store(relayOnly)
	if keys == nil {
		return errors.New("无法读取站点来源范围，请重试")
	}
	sc.categories = items
	sc.keys.Store(&keys)
	return nil
}

func (sc *sourceScope) enabled() bool { return sc != nil && sc.until.Load() > time.Now().Unix() }
func (sc *sourceScope) special(key string) bool {
	if sc == nil || key == "" {
		return false
	}
	keys := sc.keys.Load()
	return keys != nil && slices.Contains(*keys, key)
}
func (sc *sourceScope) filter(items []searchResult, special bool) []searchResult {
	if sc == nil && !special {
		return items
	}
	return slices.DeleteFunc(items, func(v searchResult) bool { return sc.special(v.Source) != special })
}

func (a *app) specialSettings() {
	scope := a.api.scope
	open := ui.NewSignal(scope.enabled())
	ui.Show(func() bool { return a.specialCount.Get() < 0 }, func() {
		retry := ui.NewSignal(0)
		ui.Dynamic(func() {
			if retry.Get() == 0 {
				ui.Button("重新读取站点分类与来源").Style(touchStyle).OnClick(func() { retry.Set(1) })
				return
			}
			ui.Text("正在读取分类…").Style(mutedStyle)
			a.load(func(ctx context.Context, c *apiClient) func() {
				err := scope.load(ctx, c)
				return func() {
					if err != nil {
						retry.Set(0)
						a.notice.Set(humanError(err))
						return
					}
					a.categories.Set(scope.categories)
					a.specialCount.Set(len(*scope.keys.Load()))
				}
			})
		})
	})
	ui.Show(func() bool { return a.specialCount.Get() > 0 }, func() {
		ui.Column().Style(sectionStyle).Children(func() {
			ui.Text(func() string { return fmt.Sprintf("特殊源 · %d 个", a.specialCount.Get()) }).Style(titleStyle)
			ui.Text("只对本机当前站点生效，搜索、收藏和历史分开显示。").Style(mutedStyle)
			ui.Button(func() string {
				if open.Get() {
					return "关闭特殊源"
				}
				return "开启特殊源"
			}).Style(touchStyle).OnClick(func() {
				next := !open.Peek()
				prefs := a.store.loadSettings()
				prefs.SpecialSite = ""
				prefs.SpecialUntil = 0
				if next {
					prefs.SpecialSite = a.api.base
					prefs.SpecialUntil = time.Now().Add(365 * 24 * time.Hour).Unix()
				}
				if err := a.store.saveSettings(prefs); err != nil {
					a.notice.Set(humanError(err))
					return
				}
				scope.until.Store(prefs.SpecialUntil)
				open.Set(next)
			})
			ui.Show(open, func() { ui.Button("前往里世界").Style(touchStyle).OnClick(func() { a.router.Push("/under") }) })
		})
	})
}

func (a *app) specialSearch() {
	if !a.api.scope.enabled() {
		ui.Text("特殊源已关闭")
		return
	}
	keyword, query := ui.NewSignal(""), ui.NewSignal("")
	refresh := ui.NewSignal(0)
	submit := func() {
		q := strings.TrimSpace(keyword.Peek())
		if q != "" && q == query.Peek() {
			refresh.Set(refresh.Peek() + 1)
		} else {
			query.Set(q)
		}
	}
	ui.Column().Style(pageStyle).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.TextInput(keyword).Placeholder("仅搜索特殊源").OnSubmit(submit).Style(equalCellStyle, s.MinHeight(44))
			ui.Button("搜索").Style(touchStyle).OnClick(submit)
		})
		ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
			ui.Button("收藏").Style(touchStyle).OnClick(func() { a.router.Push("/under/favorites") })
			ui.Button("观看历史").Style(touchStyle).OnClick(func() { a.router.Push("/under/history") })
			a.searchToggle("聚合", a.aggregateSearch, func(p *settings, v bool) { p.AggregateSearch = v })
			a.searchToggle("精确", a.exactSearch, func(p *settings, v bool) { p.ExactSearch = v })
		})
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Dynamic(func() {
					q := query.Get()
					refresh.Get()
					if q == "" {
						ui.Text("输入片名搜索当前账号可用的特殊源").Style(mutedStyle)
						return
					}
					listPage(a, func(ctx context.Context, c *apiClient) ([]searchResult, error) { return c.searchScoped(ctx, q, true) }, submit, func(items []searchResult) {
						sources := searchOptions(items, allSources, searchSource)
						source := ui.NewSignal(sources[0])
						ui.Select(source, sources).Style(touchStyle)
						ui.Dynamic(func() {
							all := filterSearchResults(items, q, source.Get(), allYears, allTypes, defaultOrder, a.exactSearch.Get(), false)
							if len(all) == 0 {
								ui.Text("没有匹配的结果").Style(mutedStyle)
								return
							}
							if a.aggregateSearch.Get() {
								matches := filterSearchResults(items, q, source.Get(), allYears, allTypes, defaultOrder, a.exactSearch.Get(), true)
								a.mobileResults(matches, all)
							} else {
								mobileGrid(all, 8, a.resultCard)
							}
						})
					})
				})
			})
		})
	})
}
