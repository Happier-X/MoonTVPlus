package main

import (
	"context"
	"net/url"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type catalogOption struct {
	ID, Key, Name string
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
	if source == "" || (shortDrama && category == "") {
		return ""
	}
	params := url.Values{"source": {source}, "page": {strconv.Itoa(page)}}
	if shortDrama {
		params.Set("categoryId", category)
	}
	return endpoint + "/videos?" + params.Encode()
}

func (a *app) siteCatalog(title, endpoint string, shortDrama bool) {
	source := ui.NewSignal("")
	reload := ui.NewSignal(0)
	ui.Column().Style(pageStyle).Children(func() {
		a.backButton()
		ui.Text(title).Style(titleStyle)
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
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
							catalogOptions(result.items, source, false)
						}
					})
				})
				ui.Dynamic(func() {
					key := source.Get()
					if key == "" {
						return
					}
					if shortDrama {
						a.shortDramaCategories(endpoint, key)
						return
					}
					a.catalogVideos(endpoint, key, "", false)
				})
			})
		})
	})
}

func (a *app) shortDramaCategories(endpoint, source string) {
	reload := ui.NewSignal(0)
	ui.Dynamic(func() {
		reload.Get()
		categories := ui.NewSignal[*shortDramaCatalog](nil)
		problem := ui.NewSignal[error](nil)
		selected := ui.NewSignal("")
		a.load(func(ctx context.Context, client *apiClient) func() {
			out, err := requestJSON[shortDramaCatalog](ctx, client, endpoint+"/categories?source="+url.QueryEscape(source))
			return func() {
				if err != nil {
					problem.Set(err)
					return
				}
				selected.Set(out.initialCategory())
				categories.Set(&out)
			}
		})
		ui.Dynamic(func() {
			data, err := categories.Get(), problem.Get()
			switch {
			case err != nil:
				a.catalogError(err, reload)
			case data == nil:
				ui.Text("正在加载分类…").Style(mutedStyle)
			case selected.Get() == "":
				ui.Text("暂无可用分类").Style(mutedStyle)
			default:
				catalogOptions(data.Data, selected, true)
			}
		})
		ui.Dynamic(func() {
			if category := selected.Get(); category != "" {
				a.catalogVideos(endpoint, source, category, true)
			}
		})
	})
}

func (a *app) catalogVideos(endpoint, source, category string, shortDrama bool) {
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
				for _, item := range data.Results {
					a.resultRow(item)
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
