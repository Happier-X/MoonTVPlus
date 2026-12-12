package main

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const sourceSearchEndpoint = "/api/source-search"

type catalogOption struct {
	ID, Key, Name, PID, TypeID string
}

type shortDramaCatalog struct {
	Data            []catalogOption
	DefaultCategory *catalogOption
}

func (c shortDramaCatalog) initialCategory() string {
	first := ""
	for _, category := range c.Data {
		if category.ID == "" {
			continue
		}
		if first == "" {
			first = category.ID
		}
		if c.DefaultCategory != nil && category.ID == c.DefaultCategory.ID {
			return category.ID
		}
	}
	return first
}

type catalogVideoPage struct {
	Results, Data []searchResult
	PageCount     int
}

func catalogVideoPath(endpoint, source, category string, page int, shortDrama bool) string {
	withCategory := shortDrama || endpoint == sourceSearchEndpoint
	if source == "" || (withCategory && category == "") {
		return ""
	}
	params := url.Values{"source": {source}, "page": {strconv.Itoa(page)}}
	if withCategory {
		params.Set("categoryId", category)
	}
	return endpoint + "/videos?" + params.Encode()
}

func (a *app) siteCatalog(title, endpoint string, shortDrama bool) {
	source := ui.NewSignal("")
	preferred := map[string]string{}
	sourceFilter := ui.NewSignal("")
	reload := ui.NewSignal(0)
	// 源站寻片额外提供关键词搜索：draft 是输入框，keyword 是已提交的关键词。
	searchable := endpoint == sourceSearchEndpoint
	draft, keyword := ui.NewSignal(""), ui.NewSignal("")
	revision := ui.NewSignal(0)
	scroll := ui.NewScrollState()
	submit := func() {
		text := strings.TrimSpace(draft.Get())
		if text == "" {
			return
		}
		keyword.Set(text)
		revision.Set(revision.Get() + 1)
	}
	leave := func() {
		keyword.Set("")
		draft.Set("")
	}
	ui.Column().Style(pageStyle).Children(func() {
		a.backButton()
		a.contentTitle(title)
		if searchable {
			ui.Show(func() bool { return source.Get() != "" }, func() {
				ui.Row().Style(rowStyle).Children(func() {
					ui.TextInput(draft).
						Placeholder("在所选来源中搜索…").
						Autocorrect(false).
						Keyboard(ui.KeyboardSearch).
						ReturnKey(ui.ReturnSearch).
						Search().
						OnSubmit(submit).
						Label("搜索").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(48))
					ui.PrimaryButton("搜索").Style(touchStyle).
						Disabled(func() bool { return strings.TrimSpace(draft.Get()) == "" }).
						OnClick(submit)
				})
			})
		}
		ui.ScrollView().TrackScroll(scroll).Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				ui.Dynamic(func() {
					reload.Get()
					options := ui.NewSignal[*pageResult[catalogOption]](nil)
					a.load(func(ctx context.Context, client *apiClient) func() {
						out, err := requestJSON[struct{ Sources, Data []catalogOption }](ctx, client, endpoint+"/sources")
						if shortDrama {
							out.Sources = out.Data
						}
						return func() {
							if a.mobileConfig != nil && shortDrama {
								for _, v := range out.Sources {
									preferred[v.Key] = v.TypeID
								}
							}
							options.Set(&pageResult[catalogOption]{out.Sources, err})
							if err == nil && len(out.Sources) > 0 {
								source.Set(out.Sources[0].Key)
							}
						}
					})
					ui.Dynamic(func() {
						result := options.Get()
						switch {
						case result == nil:
							ui.Text("正在加载来源…").Style(mutedStyle)
						case result.err != nil:
							a.catalogError(result.err, reload)
						case len(result.items) == 0:
							ui.Text("暂无可用来源").Style(mutedStyle)
						default:
							if a.mobileConfig != nil && searchable {
								ui.TextInput(sourceFilter).Placeholder("按名称筛选来源").Label("筛选来源").Style(s.Width(s.Fill), s.MinHeight(40))
								ui.Dynamic(func() {
									q := strings.ToLower(strings.TrimSpace(sourceFilter.Get()))
									var matches []catalogOption
									for _, site := range result.items {
										if strings.Contains(strings.ToLower(site.Name), q) {
											matches = append(matches, site)
										}
									}
									if len(matches) == 0 {
										ui.Text("没有匹配的来源").Style(mutedStyle)
										return
									}
									catalogOptions(matches, source, false)
								})
							} else {
								catalogOptions(result.items, source, false)
							}
						}
					})
				})
				ui.Dynamic(func() {
					key := source.Get()
					if key == "" {
						return
					}
					if searchable {
						if word := keyword.Get(); word != "" {
							a.sourceKeywordResults(endpoint, key, word, scroll, revision, leave)
							return
						}
						a.catalogCategories(endpoint, key, shortDrama, scroll, preferred[key])
						return
					}
					if shortDrama {
						a.catalogCategories(endpoint, key, shortDrama, scroll, preferred[key])
						return
					}
					a.catalogVideos(endpoint, key, "", false, scroll)
				})
			})
		})
	})
}

func (a *app) catalogCategories(endpoint, source string, shortDrama bool, scroll *ui.ScrollState, preferred string) {
	reload := ui.NewSignal(0)
	ui.Dynamic(func() {
		reload.Get()
		categories := ui.NewSignal[*shortDramaCatalog](nil)
		problem := ui.NewSignal[error](nil)
		selected := ui.NewSignal("")
		a.load(func(ctx context.Context, client *apiClient) func() {
			out, err := requestJSON[struct {
				shortDramaCatalog
				Categories []catalogOption
			}](ctx, client, endpoint+"/categories?source="+url.QueryEscape(source))
			if !shortDrama {
				out.Data = out.Categories
			} else if err != nil && preferred != "" && !isSessionFailure(err) {
				out.Data = []catalogOption{{ID: preferred, Name: "短剧"}}
				err = nil
			}
			return func() {
				if err != nil {
					problem.Set(err)
					return
				}
				initial := out.initialCategory()
				if a.mobileConfig != nil {
					initial = phoneCategories(out.Data, preferred, shortDrama).selected
				}
				selected.Set(initial)
				categories.Set(&out.shortDramaCatalog)
			}
		})
		ui.Dynamic(func() {
			data, err := categories.Get(), problem.Get()
			switch {
			case err != nil:
				a.catalogError(err, reload)
			case data == nil:
				ui.Text("正在加载分类…").Style(mutedStyle)
			case selected.Peek() == "":
				ui.Text("暂无可用分类").Style(mutedStyle)
			default:
				if a.mobileConfig != nil {
					phoneCategories(data.Data, preferred, shortDrama).render(selected)
				} else {
					catalogOptions(data.Data, selected, true)
				}
			}
		})
		ui.Dynamic(func() {
			if category := selected.Get(); category != "" {
				a.catalogVideos(endpoint, source, category, shortDrama, scroll)
			}
		})
	})
}

func (a *app) catalogVideos(endpoint, source, category string, shortDrama bool, scroll *ui.ScrollState) {
	if a.mobileConfig != nil {
		card := a.resultCard
		if shortDrama {
			card = a.shortCard
		}
		scrollFeed(a, scroll, func(ctx context.Context, c *apiClient, page int) ([]searchResult, bool, error) {
			path := catalogVideoPath(endpoint, source, category, page, shortDrama)
			if path == "" {
				return nil, false, nil
			}
			out, err := requestJSON[catalogVideoPage](ctx, c, path)
			if shortDrama {
				out.Results = out.Data
			}
			return out.Results, page < out.PageCount, err
		}, card)
		return
	}
	page, reload := ui.NewSignal(1), ui.NewSignal(0)
	ui.Dynamic(func() {
		index := page.Get()
		reload.Get()
		path := catalogVideoPath(endpoint, source, category, index, shortDrama)
		if path == "" {
			return
		}
		result := ui.NewSignal[*catalogVideoPage](nil)
		problem := ui.NewSignal[error](nil)
		a.load(func(ctx context.Context, client *apiClient) func() {
			out, err := requestJSON[catalogVideoPage](ctx, client, path)
			if shortDrama {
				out.Results = out.Data
			}
			return func() {
				if err != nil {
					problem.Set(err)
					return
				}
				result.Set(&out)
			}
		})
		ui.Dynamic(func() {
			data, err := result.Get(), problem.Get()
			switch {
			case err != nil:
				a.catalogError(err, reload)
			case data == nil:
				ui.Text("正在加载影片…").Style(mutedStyle)
			default:
				if len(data.Results) == 0 {
					ui.Text("暂无内容").Style(mutedStyle)
				}
				if shortDrama && a.mobileConfig != nil {
					mediaGrid(data.Results, a.shortCard)
				} else {
					mediaGrid(data.Results, a.resultCard)
				}
				ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
					if index > 1 {
						ui.Button("上一页").Style(touchStyle).OnClick(func() { page.Set(index - 1) })
					}
					if index < data.PageCount {
						ui.Button("下一页").Style(touchStyle).OnClick(func() { page.Set(index + 1) })
					}
				})
			}
		})
	})
}

func (a *app) catalogError(err error, reload *ui.Signal[int]) {
	ui.Text(humanError(err)).Style(dangerStyle)
	ui.Button("重试").Style(touchStyle).OnClick(func() { reload.Set(reload.Get() + 1) })
}

func catalogOptions(options []catalogOption, selected *ui.Signal[string], categories bool) {
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, option := range options {
			key := option.Key
			if categories {
				key = option.ID
			}
			if key == "" {
				continue
			}
			ui.Button(option.Name).Style(touchStyle).Disabled(func() bool { return selected.Get() == key }).OnClick(func() {
				selected.Set(key)
			})
		}
	})
}
