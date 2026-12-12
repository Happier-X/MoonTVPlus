package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"regexp"
	"slices"
	"strings"
)

type episodeRule struct {
	Keyword        string
	Regex, Enabled bool
}
type episodeFilter struct {
	Reverse bool
	Rules   []episodeRule
}

// The filter changes presentation and forward navigation only. All indices
// continue to refer to the original episode array, including resume records.
func (f episodeFilter) hidden(d *searchResult) map[int]bool {
	if len(f.Rules) == 0 || d.short || d.Source == "directplay" {
		return nil
	}
	var patterns []*regexp.Regexp
	for _, rule := range f.Rules {
		if !rule.Enabled || rule.Keyword == "" {
			continue
		}
		pattern := rule.Keyword
		if !rule.Regex {
			pattern = regexp.QuoteMeta(pattern)
		}
		if re, err := regexp.Compile(pattern); err == nil {
			patterns = append(patterns, re)
		}
	}
	hidden := map[int]bool{}
	for i := range d.Episodes {
		title := rawEpisode(d, i)
		if title == "" {
			continue
		}
		match := slices.ContainsFunc(patterns, func(re *regexp.Regexp) bool { return re.MatchString(title) })
		if match != f.Reverse {
			hidden[i] = true
		}
	}
	return hidden
}
func nextVisible(index, count int, hidden map[int]bool) int {
	next := index + 1
	for next < count && hidden[next] {
		next++
	}
	return next
}
func (a *app) filterEpisodes(v *phoneEpisodeView, d *searchResult) {
	show := ui.NewSignal(false)
	ui.Button("集数屏蔽").Style(touchStyle).OnClick(func() { show.Set(true) })
	ui.Dialog(show, func(panel ui.Element) {
		f := a.store.loadSettings().EpisodeFilter
		rules := ui.NewSignalFunc(f.Rules, nil)
		reverse, regex := ui.NewSignal(f.Reverse), ui.NewSignal(false)
		keyword, problem := ui.NewSignal(""), ui.NewSignal("")
		panel.Style(s.Width(340), s.MaxWidth(s.Fill), s.MaxHeight(s.Percent(85)), s.Padding(12)).Children(func() {
			ui.ScrollView().Style(s.Width(s.Fill), s.MinHeight(0), s.Shrink(1)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text("集数屏蔽").Style(titleStyle)
					ui.Text("对本机普通点播的原始分集标题生效，下一集和自动连播将跳过隐藏集。").Style(mutedStyle)
					ui.Button(func() string {
						if reverse.Get() {
							return "仅显示匹配集"
						}
						return "隐藏匹配集"
					}).Style(touchStyle).OnClick(func() { reverse.Set(!reverse.Peek()) })
					ui.TextInput(keyword).Placeholder("关键词或正则表达式").Label("屏蔽关键词").Style(s.Width(s.Fill), s.MinHeight(44))
					ui.Row().Style(rowStyle).Children(func() {
						ui.Button(func() string {
							if regex.Get() {
								return "正则表达式"
							}
							return "普通关键词"
						}).Style(touchStyle).OnClick(func() { regex.Set(!regex.Peek()) })
						ui.Button("添加规则").Style(touchStyle).OnClick(func() {
							text := strings.TrimSpace(keyword.Peek())
							if text == "" {
								return
							}
							if regex.Peek() {
								if _, err := regexp.Compile(text); err != nil {
									problem.Set("不支持此正则表达式")
									return
								}
							}
							rules.Set(append(slices.Clone(rules.Peek()), episodeRule{text, regex.Peek(), true}))
							keyword.Set("")
							problem.Set("")
						})
					})
					ui.Dynamic(func() {
						list := rules.Get()
						for i, r := range list {
							ui.Row().Style(rowStyle).Children(func() {
								label := r.Keyword
								if r.Regex {
									label = "正则 · " + label
								}
								ui.Text(label).Style(equalCellStyle, s.SingleLine(true))
								action := "启用"
								if r.Enabled {
									action = "停用"
								}
								ui.Button(action).Style(touchStyle).OnClick(func() { clone := slices.Clone(list); clone[i].Enabled = !r.Enabled; rules.Set(clone) })
								ui.Button("删除").Style(touchStyle).OnClick(func() { rules.Set(slices.Delete(slices.Clone(list), i, i+1)) })
							})
						}
					})
					filterTransfer(rules, reverse, problem)
					ui.Text(problem.Get).Style(mutedStyle)
					ui.Row().Style(rowStyle).Children(func() {
						ui.Button("取消").Style(touchStyle).OnClick(func() { show.Set(false) })
						ui.Button("保存规则").Style(primaryStyle).OnClick(func() {
							p := a.store.loadSettings()
							p.EpisodeFilter = episodeFilter{reverse.Peek(), rules.Peek()}
							if err := a.store.saveSettings(p); err != nil {
								problem.Set(humanError(err))
								return
							}
							v.hidden.Set(p.EpisodeFilter.hidden(d))
							show.Set(false)
						})
					})
				})
			})
		})
	})
}
