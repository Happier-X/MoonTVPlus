package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (c *apiClient) streamSearch(ctx context.Context, query string, onSource func([]searchResult)) error {
	return c.streamScoped(ctx, query, false, onSource)
}

func (c *apiClient) streamScoped(ctx context.Context, query string, special bool, onSource func([]searchResult)) error {
	path := "/api/search/ws?q=" + url.QueryEscape(query)
	if special {
		if !c.scope.enabled() {
			return errSpecialDisabled
		}
		path += "&special=1"
	}
	token := c.currentToken()
	response, err := c.open(ctx, http.MethodGet, path, "text/event-stream", nil)
	if err != nil {
		return err
	}
	if response.StatusCode == http.StatusUnauthorized && token != "" {
		response.Body.Close()
		if err := c.refreshIfCurrent(ctx, token); err != nil {
			return err
		}
		response, err = c.open(ctx, http.MethodGet, path, "text/event-stream", nil)
		if err != nil {
			return err
		}
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusMethodNotAllowed ||
		(response.StatusCode == http.StatusOK && !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream")) {
		results, err := c.searchScoped(ctx, query, special)
		if err == nil {
			onSource(results)
		}
		return err
	}
	if response.StatusCode != http.StatusOK {
		return &apiError{Status: response.StatusCode, Message: http.StatusText(response.StatusCode)}
	}
	return readSearchStream(response.Body, func(items []searchResult) { onSource(c.scope.filter(items, special)) })
}

func readSearchStream(body io.Reader, onSource func([]searchResult)) error {
	scanner := bufio.NewScanner(io.LimitReader(body, maxAPIRead))
	scanner.Buffer(make([]byte, 32<<10), 2<<20)
	succeeded, failed := false, false
	for scanner.Scan() {
		payload, ok := strings.CutPrefix(scanner.Text(), "data:")
		if !ok {
			continue
		}
		var event struct {
			Type    string
			Results []searchResult
		}
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			return err
		}
		switch event.Type {
		case "source_result":
			succeeded = true
			if len(event.Results) > 0 {
				onSource(event.Results)
			}
		case "source_error":
			failed = true
		case "complete":
			if failed && !succeeded {
				return errors.New("所有片源搜索失败，请稍后重试")
			}
			return nil
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return errors.New("搜索连接提前断开")
}

func (a *app) searchHints(onEdit *func()) {
	pageCtx, stop := context.WithCancel(context.Background())
	ui.OnCleanup(stop)
	history := ui.NewSignalFunc[[]string](nil, nil)
	suggestions := ui.NewSignalFunc[[]string](nil, nil)
	reload := func() {
		ctx, cancel := context.WithTimeout(pageCtx, 10*time.Second)
		a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
			words, _ := requestJSON[[]string](ctx, client, "/api/searchhistory")
			return func() { history.Set(words) }
		})
	}
	reload()
	cancelPrevious := func() {}
	*onEdit = func() {
		cancelPrevious()
		suggestions.Set(nil)
		keyword := strings.TrimSpace(a.query.Get())
		if keyword == "" {
			reload()
			return
		}
		ctx, cancel := context.WithTimeout(pageCtx, 6*time.Second)
		cancelPrevious = cancel
		a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
			select {
			case <-ctx.Done():
				return func() {}
			case <-time.After(300 * time.Millisecond):
			}
			result, _ := requestJSON[struct {
				Suggestions []struct{ Text string }
			}](ctx, client, "/api/search/suggestions?q="+url.QueryEscape(keyword))
			words := make([]string, 0, len(result.Suggestions))
			for _, suggestion := range result.Suggestions {
				if suggestion.Text != "" {
					words = append(words, suggestion.Text)
				}
			}
			return func() {
				if strings.TrimSpace(a.query.Get()) == keyword && !a.busy.Get() {
					suggestions.Set(words)
				}
			}
		})
	}
	ui.Dynamic(func() {
		if a.busy.Get() {
			return
		}
		words := suggestions.Get()
		empty := strings.TrimSpace(a.query.Get()) == ""
		if empty {
			words = history.Get()
		}
		if len(words) == 0 && (!empty || a.mobileConfig == nil) {
			return
		}
		if empty {
			ui.Row().Style(rowStyle, s.Justify(s.SpaceBetween)).Children(func() {
				if a.mobileConfig != nil {
					ui.Text("搜索历史").Style(titleStyle)
				} else {
					ui.Text("搜索历史").Style(mutedStyle)
				}
				if len(words) == 0 {
					return
				}
				ui.Button("清空").Style(touchStyle).OnClick(func() {
					ctx, cancel := context.WithTimeout(pageCtx, 15*time.Second)
					a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
						_, err := client.do(ctx, http.MethodDelete, "/api/searchhistory", nil)
						return func() {
							if err != nil {
								a.notice.Set(humanError(err))
								return
							}
							history.Set(nil)
						}
					})
				})
			})
		}
		ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
			if !empty || a.mobileConfig == nil {
				words = words[:min(len(words), 5)]
			}
			for _, word := range words {
				if strings.TrimSpace(word) == "" {
					continue
				}
				wordStyle := touchStyle
				if a.mobileConfig != nil {
					wordStyle = s.Of(touchStyle, s.MaxWidth(s.Percent(82)), s.Radius(20), s.FontSize(14))
				}
				ui.Row().Style(s.Align(s.Center), s.MaxWidth(s.Fill)).Children(func() {
					ui.Button(word).Style(wordStyle).OnClick(func() {
						cancelPrevious()
						suggestions.Set(nil)
						a.query.Set(word)
						a.searchNow()
					})
					if empty && a.mobileConfig != nil {
						ui.Button("×").Label("删除历史 " + word).Style(s.MinHeight(44)).OnClick(func() {
							ctx, cancel := context.WithTimeout(pageCtx, 15*time.Second)
							a.runRequest(ctx, cancel, func(ctx context.Context, c *apiClient) func() {
								_, err := c.do(ctx, "DELETE", "/api/searchhistory?keyword="+url.QueryEscape(word), nil)
								return func() {
									if err != nil {
										a.notice.Set(humanError(err))
										return
									}
									history.Set(slices.DeleteFunc(slices.Clone(history.Peek()), func(v string) bool { return v == word }))
								}
							})
						})
					}
				})
			}
		})
	})
}

const (
	allSources   = "全部来源"
	allYears     = "全部年份"
	allTypes     = "全部类型"
	defaultOrder = "默认排序"
	newestFirst  = "年份从新到旧"
	oldestFirst  = "年份从旧到新"
)

func (a *app) searchResultsView() {
	source, year, kind := ui.NewSignal(allSources), ui.NewSignal(allYears), ui.NewSignal(allTypes)
	order, showFilters := ui.NewSignal(defaultOrder), ui.NewSignal(false)
	ui.Effect(func() {
		a.submittedQuery.Get()
		source.Set(allSources)
		year.Set(allYears)
		kind.Set(allTypes)
		order.Set(defaultOrder)
	})

	ui.Show(func() bool { return a.submittedQuery.Get() != "" }, func() {
		ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
			ui.Text("搜索结果").Style(titleStyle, s.Grow(1))
			if a.mobileConfig != nil {
				ui.ButtonBase().Label("强制刷新搜索结果").Style(s.Width(40), s.Height(40), s.Align(s.Center), s.Justify(s.Center)).Disabled(a.busy).OnClick(func() { a.query.Set(a.submittedQuery.Peek()); a.searchNow() }).Children(func() {
					ui.Icon(playbackIcon("M20 11a8 8 0 1 0-1 6 M20 4v7h-7")).Style(s.Width(18), s.Height(18), mutedStyle)
				})
			}
			ui.Button(func() string {
				if showFilters.Get() {
					return "收起筛选"
				}
				return "筛选"
			}).Style(touchStyle).OnClick(func() { showFilters.Set(!showFilters.Get()) })
		})
		ui.Show(showFilters, func() {
			ui.Column().Style(sectionStyle).Children(func() {
				ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
					a.searchToggle("聚合", a.aggregateSearch, func(p *settings, value bool) { p.AggregateSearch = value })
					a.searchToggle("按片名过滤", a.exactSearch, func(p *settings, value bool) { p.ExactSearch = value })
				})
				ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
					values := []struct {
						label, all string
						target     *ui.Signal[string]
						value      func(searchResult) string
					}{
						{"来源", allSources, source, searchSource},
						{"年份", allYears, year, func(item searchResult) string { return item.Year }},
						{"类型", allTypes, kind, func(item searchResult) string { return item.TypeName }},
					}
					for _, option := range values {
						ui.Select(option.target, func() []string {
							return searchOptions(a.results.Get(), option.all, option.value)
						}).Label(option.label).Style(touchStyle, s.MaxWidth(s.Fill))
					}
					ui.Select(order, []string{defaultOrder, newestFirst, oldestFirst}).Label("排序").Style(touchStyle, s.MaxWidth(s.Fill))
				})
			})
		})
		ui.Dynamic(func() {
			items := a.results.Get()
			matches := filterSearchResults(items, a.submittedQuery.Get(), source.Get(), year.Get(), kind.Get(),
				order.Get(), a.exactSearch.Get(), a.aggregateSearch.Get())
			if a.busy.Get() {
				ui.Text("正在搜索…").Style(mutedStyle)
			} else if a.searched.Get() && len(matches) == 0 {
				ui.Text("未找到相关结果").Style(mutedStyle)
			}
			if len(matches) > 0 {
				ui.Text(fmt.Sprintf("%d 条结果 / 筛选前 %d 条", len(matches), len(items))).Style(mutedStyle)
				if a.mobileConfig != nil && a.aggregateSearch.Get() {
					all := filterSearchResults(items, a.submittedQuery.Get(), source.Get(), year.Get(), kind.Get(), order.Get(), a.exactSearch.Get(), false)
					a.mobileResults(matches, all)
				} else {
					if a.mobileConfig != nil {
						mobileGrid(matches, 8, a.resultCard)
					} else {
						mediaGrid(matches, a.resultCard)
					}
				}
			}
		})
	})
}

func (a *app) searchToggle(label string, value *ui.Signal[bool], write func(*settings, bool)) {
	ui.Button(func() string {
		if value.Get() {
			return label + " · 开"
		}
		return label + " · 关"
	}).Style(touchStyle).OnClick(func() {
		next := !value.Get()
		saved := a.store.loadSettings()
		write(&saved, next)
		if err := a.store.saveSettings(saved); err != nil {
			a.notice.Set(humanError(err))
			return
		}
		value.Set(next)
	})
}

func searchSource(item searchResult) string { return firstNonempty(item.SourceName, item.Source) }

func searchOptions(items []searchResult, all string, value func(searchResult) string) []string {
	seen := map[string]bool{all: true, "": true, "unknown": true}
	options := []string{all}
	for _, item := range items {
		name := value(item)
		if !seen[name] {
			options = append(options, name)
			seen[name] = true
		}
	}
	slices.Sort(options[1:])
	return options
}

func filterSearchResults(items []searchResult, query, source, year, kind, order string, exact, aggregate bool) []searchResult {
	query = strings.ToLower(strings.TrimSpace(query))
	seen := make(map[[2]string]bool)
	visible := make([]searchResult, 0, len(items))
	for _, item := range items {
		if (source != allSources && searchSource(item) != source) ||
			(year != allYears && item.Year != year) ||
			(kind != allTypes && item.TypeName != kind) {
			continue
		}
		title := strings.ToLower(strings.TrimSpace(item.Title))
		if exact && !strings.Contains(title, query) {
			continue
		}
		key := [2]string{title, item.Year}
		if aggregate && title != "" && item.Year != "" && item.Year != "unknown" {
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		visible = append(visible, item)
	}
	if order != defaultOrder {
		slices.SortStableFunc(visible, func(a, b searchResult) int {
			if a.Year == "" || a.Year == "unknown" {
				if b.Year == "" || b.Year == "unknown" {
					return 0
				}
				return 1
			}
			if b.Year == "" || b.Year == "unknown" {
				return -1
			}
			if order == oldestFirst {
				return strings.Compare(a.Year, b.Year)
			}
			return strings.Compare(b.Year, a.Year)
		})
	}
	return visible
}
func (a *app) mobileSearchField(edit func()) {
	ui.Row().Style(rowStyle, s.Height(48), s.Radius(24), s.Padding(0, 4), s.Gap(0), s.Background(s.Palette.Surface)).Children(func() {
		headerButton("提交搜索", searchGlyph, s.Palette.Accent, func() {
			if !a.busy.Peek() {
				a.searchNow()
			}
		})
		ui.TextInput(a.query).Autocorrect(false).Placeholder("搜索电影、电视剧…").OnSubmit(a.searchNow).OnChange(edit).Label("关键词").Style(equalCellStyle, s.Height(44), s.FontSize(14), s.BorderWidth(0), s.Radius(22), s.Background(s.Palette.Surface))
		ui.Show(func() bool { return a.query.Get() != "" }, func() {
			headerButton("清除", videoClose, s.Palette.TextMuted, func() {
				if a.busy.Peek() {
					return
				}
				a.query.Set("")
				a.submittedQuery.Set("")
				a.results.Set(nil)
				a.searched.Set(false)
				a.notice.Set("")
				edit()
			})
		})
	})
}
