package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

type cardActions struct {
	visible *ui.Signal[bool]
	item    searchResult
	action  func()
	history bool
}

func (a *app) holdCard(item searchResult, history bool, open func()) func() {
	return func() {
		if a.cards.visible == nil {
			return
		}
		a.cards.item = item
		a.cards.action = open
		a.cards.history = history
		a.cards.visible.Set(true)
	}
}
func (a *app) cardActions() {
	visible := ui.NewSignal(false)
	a.cards = cardActions{visible: visible}
	ui.OnCleanup(func() {
		if a.cards.visible == visible {
			a.cards = cardActions{}
		}
	})
	mobile.Sheet(visible, mobile.SheetOptions{Label: "影片操作", Detents: []float32{.58, .9}}, func() {
		item := a.cards.item
		close := func() { visible.Set(false) }
		act := func(name string, fn func()) {
			ui.ButtonBase().Label(name).Style(s.Width(s.Fill), s.MinHeight(56), s.Padding(0, 12), s.Justify(s.Center)).OnClick(func() { close(); fn() }).Children(func() { ui.Text(name).Style(s.FontSize(16)) })
		}
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(4)).Children(func() {
				a.mediaRow(item.Title, strings.Join(compactPlaybackMeta(item.Year, searchSource(item), item.Remarks), " · "), item.Poster, nil)
				if a.cards.history {
					act("继续观看", a.cards.action)
				}
				if item.Source != "" && item.ID != "" && item.Source != "directplay" {
					if !a.cards.history {
						act("立即播放", func() {
							if item.short {
								a.openShort(item)
							} else {
								a.openPlayback(item, 0, 0)
							}
						})
					}
					act("查看详情", func() { a.openDetail(item.Source, item.ID) })
					a.favoriteButton(&item)
				}
				if item.Source != "directplay" && item.Title != "" {
					if a.api == nil || !a.api.scope.special(item.Source) {
						act("搜索片名", func() {
							if a.router.Path() == "/search" {
								a.query.Set(item.Title)
								a.searchNow()
							} else {
								a.searchFromHome(item.Title)
							}
						})
					}
					act("复制片名", func() { mygo.Clipboard.WriteText(item.Title) })
					a.aiButton(&item, 0)
				}
				if a.cards.history && item.Source != "" && item.ID != "" {
					a.removeLibraryEntries("移除观看记录", "移除「"+item.Title+"」的观看记录？", []string{item.Source + "+" + item.ID}, playRecordsPath, ui.NewSignal(0), ui.NewSignal(false), close)
				}
				ui.Button("取消").Style(touchStyle, s.Width(s.Fill)).OnClick(close)
			})
		})
	})
}
func visibleSelection(entries []libraryEntry, selected map[string]bool) []string {
	keys := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Source == "" || e.ID == "" {
			continue
		}
		key := e.Source + "+" + e.ID
		if selected == nil || selected[key] {
			keys = append(keys, key)
		}
	}
	return keys
}
func (a *app) libraryManagement(entries []libraryEntry, path, title string, reload *ui.Signal[int], busy *ui.Signal[bool], all bool) func(libraryEntry) {
	// Recreate selection whenever a filter or the server snapshot changes.
	editing := ui.NewSignal(false)
	selected := ui.NewSignalFunc(map[string]bool{}, nil)
	keys := visibleSelection(entries, nil)
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		ui.Button(func() string {
			if editing.Get() {
				return "完成"
			}
			return "批量管理"
		}).Style(touchStyle).Disabled(busy).OnClick(func() { editing.Set(!editing.Peek()); selected.Set(map[string]bool{}) })
		ui.Show(editing, func() {
			ui.Button(func() string {
				if len(selected.Get()) == len(keys) {
					return "取消全选"
				}
				return "全选"
			}).Style(touchStyle).Disabled(busy).OnClick(func() {
				next := map[string]bool{}
				if len(selected.Peek()) != len(keys) {
					for _, k := range keys {
						next[k] = true
					}
				}
				selected.Set(next)
			})
			ui.Dynamic(func() {
				chosen := visibleSelection(entries, selected.Get())
				if len(chosen) == 0 {
					ui.Text("请选择记录").Style(mutedStyle)
					return
				}
				a.removeLibraryEntries(fmt.Sprintf("移除 (%d)", len(chosen)), fmt.Sprintf("确定从%s中移除选中的 %d 条记录？", title, len(chosen)), chosen, path, reload, busy)
			})
		}, func() {
			if all {
				a.removeLibraryEntries("清空", "确定清空"+title+"？此操作不可恢复。", keys, path, reload, busy)
			} else {
				ui.Text(fmt.Sprintf("匹配 %d 条", len(keys))).Style(mutedStyle)
			}
		})
	})
	return func(e libraryEntry) {
		key := e.Source + "+" + e.ID
		ui.Show(editing, func() {
			ui.Button(func() string {
				if selected.Get()[key] {
					return "✓ 已选择"
				}
				return "选择"
			}).Label("选择 "+e.Title+" "+e.Source).Style(touchStyle, s.Width(s.Fill)).Disabled(busy).OnClick(func() {
				next := make(map[string]bool, len(selected.Peek())+1)
				for k, v := range selected.Peek() {
					if k != key {
						next[k] = v
					}
				}
				if !selected.Peek()[key] {
					next[key] = true
				}
				selected.Set(next)
			})
		}, func() {
			a.removeLibraryEntries("移除", "确定移除「"+e.Title+"」？", []string{key}, path, reload, busy)
		})
	}
}
