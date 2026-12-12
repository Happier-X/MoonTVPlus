package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
	"golang.org/x/net/html"
)

type customCategory struct{ Name, Type, Query string }

// layout.tsx publishes enabled categories only in a JSON assignment. Decode
// the data in the document head without evaluating scripts or loading assets.
func publicCategories(document []byte) []customCategory {
	z := html.NewTokenizer(bytes.NewReader(document))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return nil
		case html.StartTagToken:
			name, _ := z.TagName()
			if string(name) == "body" {
				return nil
			}
			if string(name) != "script" || z.Next() != html.TextToken {
				continue
			}
			raw, ok := strings.CutPrefix(strings.TrimSpace(string(z.Text())), "window.RUNTIME_CONFIG = ")
			if !ok {
				continue
			}
			var data struct {
				Categories []customCategory `json:"CUSTOM_CATEGORIES"`
			}
			if json.Unmarshal([]byte(strings.TrimSuffix(raw, ";")), &data) != nil {
				return nil
			}
			var valid []customCategory
			for _, v := range data.Categories {
				if (v.Type == "movie" || v.Type == "tv") && strings.TrimSpace(v.Query) != "" {
					valid = append(valid, v)
				}
			}
			return valid
		}
	}
}

func (a *app) customPage() {
	a.browseShell("自定义", func() {
		items := a.categories.Peek()
		if len(items) == 0 {
			ui.Text("暂无自定义分类")
			return
		}
		labels := []string{}
		for _, v := range items {
			labels = append(labels, firstNonempty(v.Name, v.Query))
		}
		selected := ui.NewSignal(0)
		ui.Row().Style(rowStyle, s.Overflow(s.ScrollX)).Children(func() {
			for i, label := range labels {
				ui.Button(label).Style(touchStyle, s.Shrink(0)).Disabled(func() bool { return selected.Get() == i }).OnClick(func() { selected.Set(i) })
			}
		})
		ui.Dynamic(func() {
			item := items[selected.Get()]
			page, reload := ui.NewSignal(0), ui.NewSignal(0)
			ui.Dynamic(func() {
				n := page.Get()
				reload.Get()
				path := "/api/douban?" + url.Values{"type": {item.Type}, "tag": {item.Query}, "pageSize": {"25"}, "pageStart": {strconv.Itoa(n)}}.Encode()
				if n > 0 {
					ui.Button("上一页").OnClick(func() { page.Set(n - 25) })
				}
				listPage(a, func(ctx context.Context, c *apiClient) ([]recommendation, error) {
					out, err := requestJSON[struct{ List []recommendation }](ctx, c, path)
					return out.List, err
				}, func() { reload.Set(reload.Peek() + 1) }, func(items []recommendation) {
					mediaGrid(items, a.recommendationCard)
					if len(items) >= 25 {
						ui.Button("下一页").OnClick(func() { page.Set(n + 25) })
					}
				})
			})
		})
	})
}

func (a *app) mobileResults(matches, all []searchResult) {
	type key struct{ title, year string }
	group := func(v searchResult) key { return key{strings.ToLower(strings.TrimSpace(v.Title)), v.Year} }
	groups := map[key][]searchResult{}
	for _, v := range all {
		k := group(v)
		if k.title != "" && k.year != "" && k.year != "unknown" {
			groups[k] = append(groups[k], v)
		}
	}
	open := ui.NewSignal(false)
	var choices []searchResult
	mobileGrid(matches, 8, func(item searchResult) {
		sources := groups[group(item)]
		if len(sources) < 2 {
			a.resultCard(item)
			return
		}
		homeCard(item.Title, fmt.Sprintf("%s · %d 个片源", item.Year, len(sources)), item.Poster, 2.0/3, func() { choices = sources; open.Set(true) })
	})
	mobile.Sheet(open, mobile.SheetOptions{Label: "选择片源", Detents: []float32{.6, .9}}, func() {
		if len(choices) == 0 {
			return
		}
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
				ui.Text(choices[0].Title).Style(titleStyle)
				a.aiButton(&choices[0], 0)
				for _, v := range choices {
					label := searchSource(v)
					if v.Remarks != "" {
						label += " · " + v.Remarks
					}
					ui.Button(label).Style(touchStyle, s.Width(s.Fill)).OnClick(func() { open.Set(false); a.openDetail(v.Source, v.ID) })
				}
			})
		})
	})
}
