package main

import (
	"bytes"
	"slices"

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
	items, _, _ := siteCategories(document)
	return items
}
func siteCategories(document []byte) ([]customCategory, []string, bool) {
	z := html.NewTokenizer(bytes.NewReader(document))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return nil, nil, false
		case html.StartTagToken:
			name, _ := z.TagName()
			if string(name) == "body" {
				return nil, nil, false
			}
			if string(name) != "script" || z.Next() != html.TextToken {
				continue
			}
			raw, ok := strings.CutPrefix(strings.TrimSpace(string(z.Text())), "window.RUNTIME_CONFIG = ")
			if !ok {
				continue
			}
			var data struct {
				Voice      string           `json:"VOICE_CHAT_STRATEGY"`
				Categories []customCategory `json:"CUSTOM_CATEGORIES"`
				Special    []string         `json:"SPECIAL_SOURCE_APIS"`
			}
			if json.Unmarshal([]byte(strings.TrimSuffix(raw, ";")), &data) != nil {
				return nil, nil, false
			}
			var valid []customCategory
			for _, v := range data.Categories {
				if (v.Type == "movie" || v.Type == "tv") && strings.TrimSpace(v.Query) != "" {
					valid = append(valid, v)
				}
			}
			if data.Special == nil {
				data.Special = []string{}
			}
			return valid, data.Special, data.Voice == "server-only"
		}
	}
}

func (a *app) customPage() {
	a.browseShell("自定义", func(scroll *ui.ScrollState) {
		items := a.categories.Peek()
		if len(items) == 0 {
			ui.Text("暂无自定义分类")
			return
		}
		labels := []string{}
		for _, v := range items {
			label := "电影"
			if v.Type == "tv" {
				label = "电视剧"
			}
			if !slices.Contains(labels, label) {
				labels = append(labels, label)
			}
		}
		ui.Text("自定义").Style(titleStyle, s.FontSize(24))
		ui.Text("来自豆瓣的精选内容").Style(mutedStyle)
		kind := ui.NewSignal(labels[0])
		categoryStrip("分类", labels, kind)
		ui.Dynamic(func() {
			var names []string
			var options []customCategory
			for _, v := range items {
				if (kind.Get() == "电视剧") == (v.Type == "tv") {
					names = append(names, firstNonempty(v.Name, v.Query))
					options = append(options, v)
				}
			}
			selected := ui.NewSignal(names[0])
			categoryStrip("类型", names, selected)
			ui.Dynamic(func() {
				item := options[slices.Index(names, selected.Get())]
				a.doubanFeed(scroll, func(n int) string {
					return "/api/douban?" + url.Values{"type": {item.Type}, "tag": {item.Query}, "pageSize": {"25"}, "pageStart": {strconv.Itoa(n)}}.Encode()
				})
			})
		})
	})
}

// SearchPageClient counts distinct source names. For equal frequencies
// the first non-empty episode count wins, in source order.
func aggregateBadges(sources []searchResult, year string) phoneBadges {
	names := map[string]bool{}
	counts := map[int]int{}
	for _, s := range sources {
		if s.SourceName != "" {
			names[s.SourceName] = true
		}
		if n := len(s.Episodes); n > 0 {
			counts[n]++
		}
	}
	// Older responses can carry only source keys. Keep the picker
	// discoverable without counting a mixture of keys and display names.
	if len(names) == 0 {
		for _, s := range sources {
			if s.Source != "" {
				names[s.Source] = true
			}
		}
	}
	b := phoneBadges{year: year}
	if len(names) > 0 {
		b.source = fmt.Sprintf("%d 个片源", len(names))
	}
	for _, s := range sources {
		if n := len(s.Episodes); counts[n] > counts[b.episodes] {
			b.episodes = n
		}
	}
	return b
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
		pick := func() { choices = sources; open.Set(true) }
		badges := aggregateBadges(sources, item.Year)
		aggregate := searchResult{aggregate: true, Title: item.Title, Poster: item.Poster, Year: item.Year, Remarks: badges.source}
		badges.card(item.Title, item.Year, item.Poster, 2.0/3, -1, pick, a.holdCard(aggregate, false, pick))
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
