package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type catalogOption struct {
	ID, Key, Name string
}

func (a *app) siteCatalog(title, endpoint string, shortDrama bool) {
	source, category, query, draft := ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal("")
	page, reload, categoryReload := ui.NewSignal(1), ui.NewSignal(0), ui.NewSignal(0)
	ui.Column().Style(pageStyle).Children(func() {
		a.backButton()
		ui.Text(title).Style(titleStyle)
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				sources := ui.NewSignalFunc[[]catalogOption](nil, nil)
				problem := ui.NewSignal("")
				a.load(func(ctx context.Context, client *apiClient) func() {
					out, err := requestJSON[struct{ Sources, Data []catalogOption }](ctx, client, endpoint+"/sources")
					return func() {
						if err != nil {
							problem.Set(humanError(err))
							return
						}
						if len(out.Sources) == 0 {
							out.Sources = out.Data
						}
						sources.Set(out.Sources)
						if len(out.Sources) > 0 {
							source.Set(out.Sources[0].Key)
						}
					}
				})
				ui.Show(func() bool { return problem.Get() != "" }, func() { ui.Text(problem).Style(dangerStyle) })
				ui.Dynamic(func() {
					if source.Get() == "" {
						return
					}
					catalogOptions(sources.Get(), source, func() {
						category.Set("")
						query.Set("")
						page.Set(1)
					})
				})
				if shortDrama {
					ui.Row().Style(rowStyle).Children(func() {
						submit := func() { query.Set(strings.TrimSpace(draft.Get())); page.Set(1) }
						ui.TextInput(draft).Placeholder("搜索短剧").OnSubmit(submit).Style(s.Grow(1), s.MinWidth(0))
						ui.Button("搜索").Style(touchStyle).OnClick(submit)
					})
					ui.Dynamic(func() {
						key := source.Get()
						categoryReload.Get()
						if key == "" {
							return
						}
						listPage(a, func(ctx context.Context, client *apiClient) ([]catalogOption, error) {
							out, err := requestJSON[struct{ Categories, Data []catalogOption }](ctx, client, endpoint+"/categories?source="+url.QueryEscape(key))
							if len(out.Categories) == 0 {
								out.Categories = out.Data
							}
							return out.Categories, err
						}, func() { categoryReload.Set(categoryReload.Get() + 1) }, func(option catalogOption) {
							ui.Button(option.Name).Style(touchStyle).OnClick(func() {
								category.Set(option.ID)
								query.Set("")
								page.Set(1)
							})
						})
					})
				}
				ui.Dynamic(func() {
					key, selected, keyword, index := source.Get(), category.Get(), query.Get(), page.Get()
					reload.Get()
					if key == "" {
						return
					}
					path := endpoint + "/videos"
					params := url.Values{"source": {key}, "page": {fmt.Sprint(index)}}
					if shortDrama && keyword != "" {
						path = endpoint + "/search"
						params.Set("keyword", keyword)
					} else if shortDrama && selected != "" {
						params.Set("categoryId", selected)
					}
					more := ui.NewSignal(false)
					listPage(a, func(ctx context.Context, client *apiClient) ([]searchResult, error) {
						result, err := requestJSON[struct {
							Results, Data []searchResult
							PageCount     int
						}](ctx, client, path+"?"+params.Encode())
						if err == nil {
							a.win.Update(func() { more.Set(result.PageCount > index) })
						}
						if len(result.Results) == 0 {
							result.Results = result.Data
						}
						return result.Results, err
					}, func() { reload.Set(reload.Get() + 1) }, a.resultRow)
					ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
						if index > 1 {
							ui.Button("上一页").Style(touchStyle).OnClick(func() { page.Set(index - 1) })
						}
						ui.Show(more, func() { ui.Button("下一页").Style(touchStyle).OnClick(func() { page.Set(index + 1) }) })
					})
				})
			})
		})
	})
}

func catalogOptions(options []catalogOption, selected *ui.Signal[string], onChange func()) {
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, option := range options {
			ui.Button(option.Name).Style(touchStyle).Disabled(func() bool { return selected.Get() == option.Key }).OnClick(func() {
				selected.Set(option.Key)
				onChange()
			})
		}
	})
}
