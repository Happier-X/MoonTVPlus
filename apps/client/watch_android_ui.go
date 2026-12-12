package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) androidPlaybackWhileVisible(path string, content func()) {
	// MyGo keeps pages on either side of the current history entry mounted.
	// Only the visible playback route should own the player and recovery work.
	ui.Show(func() bool { return a.router.Path() == path }, func() {
		ui.OnCleanup(func() {
			if !strings.HasPrefix(a.router.Path(), "/play/") && a.exitFullscreen != nil {
				a.exitFullscreen()
			}
		})
		content()
	})
}

func (a *app) androidPlaybackBack(picking *ui.Signal[bool]) {
	if picking != nil && picking.Peek() {
		picking.Set(false)
		return
	}
	if a.fullscreen.Peek() {
		if a.exitFullscreen != nil {
			a.exitFullscreen()
		}
		return
	}
	if a.router.CanGoBack() {
		a.router.Back()
	} else {
		a.router.Replace("/")
	}
}

func (a *app) androidPlaybackBackShortcut(picking *ui.Signal[bool]) {
	// MyGo offers Escape first for Android Back. Its dialogs dismiss before
	// this shortcut runs, and the shortcut lives only as long as this route.
	ui.Shortcut(0, ui.KeyEscape, func() { a.androidPlaybackBack(picking) })
}

func (a *app) androidPlaybackLoadingHeader(picking *ui.Signal[bool]) {
	ui.Row().Style(rowStyle, s.Padding(0, 8), s.Background(s.Palette.Surface)).Children(func() {
		playbackIconButton("返回", upIcon, s.Palette.Text, func() {
			a.androidPlaybackBack(picking)
		})
		ui.Text("播放").Style(titleStyle)
	})
}

func androidWatchEpisode(detail *searchResult, index int) string {
	if len(detail.Episodes) <= 1 {
		return ""
	}
	return episodeLabel(detail, index)
}

type androidWatchChoices struct {
	episodes      *phoneEpisodeView
	sources       *ui.Signal[[]searchResult]
	status        *ui.Signal[string]
	searching     *ui.Signal[bool]
	findSources   func()
	selectEpisode func(int)
	chooseSource  func(searchResult)
}

func (a *app) androidWatchDetails(detail *searchResult, index int, choice androidWatchChoices, sourceTab *ui.Signal[bool], tools func()) {
	if detail.Source == "directplay" {
		return
	}
	ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
		ui.Box().Style(scrollBodyStyle).Children(func() {
			choice.episodes.background()
			ui.ScrollView().Style(scrollBodyStyle).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(16)).Children(func() {
					ui.Column().Style(sectionStyle).Children(func() {
						ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
							ui.Text(strings.Join(compactPlaybackMeta(androidWatchEpisode(detail, index), searchSource(*detail)), " · ")).
								Style(s.Grow(1), s.MinWidth(0), s.FontWeight(s.Bold))
							if index > 0 {
								ui.Button("上一集").Style(touchStyle).OnClick(func() { choice.selectEpisode(index - 1) })
							}
							ui.Dynamic(func() {
								next := nextVisible(index, len(detail.Episodes), choice.episodes.hidden.Get())
								if next < len(detail.Episodes) {
									playbackIconButton("下一集", videoNext, s.Palette.Text, func() { choice.selectEpisode(next) })
								}
							})
						})
						watchChoiceTabs(detail, sourceTab, choice)
						height := 280
						if len(detail.Episodes) <= 1 {
							height = 146
						}
						ui.Column().Style(s.Width(s.Fill), s.Height(height), s.MinHeight(0)).Children(func() {
							watchChoiceBody(detail, index, sourceTab, choice)
						})
						tools()
					})
					ui.Column().Style(sectionStyle).Children(func() {
						ui.Text(detail.Title).Role(ui.RoleHeading).Level(2).Style(titleStyle, s.Width(s.Fill), s.FontSize(26), s.TextAlign(s.Center))
						if meta := compactPlaybackMeta(detail.Year, detail.TypeName, detail.Remarks); len(meta) > 0 {
							ui.Text(strings.Join(meta, " · ")).Style(mutedStyle)
						}
						ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
							a.aiButton(detail, index+1)
							a.favoriteButton(detail)
							ui.Button("详情").Style(touchStyle).OnClick(func() { a.openDetail(detail.Source, detail.ID) })
						})
						if desc := plainDescription(detail.Desc); desc != "" {
							ui.Text("简介").Role(ui.RoleHeading).Level(3).Style(s.FontWeight(s.Bold))
							ui.Text(desc).Style(mutedStyle)
						}
						a.tmdbSheet(detail, choice.selectEpisode)
						if detail.DoubanID > 0 {
							a.doubanInfo(fmt.Sprint(detail.DoubanID))
						}
					})
				})
			})
		})
	})
}

func compactPlaybackMeta(values ...string) []string {
	var meta []string
	for _, value := range values {
		if value != "" && value != "unknown" {
			meta = append(meta, value)
		}
	}
	return meta
}

func watchChoiceTabs(detail *searchResult, sourceTab *ui.Signal[bool], choice androidWatchChoices) {
	if len(detail.Episodes) <= 1 {
		return
	}
	ui.Row().Style(rowStyle).Children(func() {
		ui.Button(fmt.Sprintf("选集 · %d 集", len(detail.Episodes))).Style(touchStyle, equalCellStyle).
			Disabled(func() bool { return !sourceTab.Get() }).OnClick(func() { sourceTab.Set(false) })
		ui.Button("换源").Style(touchStyle, equalCellStyle).
			Disabled(sourceTab).OnClick(func() { sourceTab.Set(true); choice.findSources() })
	})
}

func watchChoiceBody(detail *searchResult, index int, sourceTab *ui.Signal[bool], choice androidWatchChoices) {
	ui.Show(sourceTab, func() {
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Text("当前来源 · " + searchSource(*detail)).Style(mutedStyle)
				ui.Show(func() bool { return choice.status.Get() != "" }, func() {
					ui.Text(choice.status.Get).Role(ui.RoleStatus).Style(mutedStyle)
				})
				ui.Dynamic(func() {
					items := choice.sources.Get()
					if len(items) > 0 {
						ui.Text(fmt.Sprintf("%d 个来源包含当前分集", len(items))).Style(mutedStyle)
					}
					for _, item := range items {
						ui.Button(searchSource(item)).Style(touchStyle, s.Width(s.Fill)).OnClick(func() { choice.chooseSource(item) })
					}
				})
				ui.Show(func() bool { return !choice.searching.Get() }, func() {
					ui.Button(func() string {
						if choice.status.Get() == "" && len(choice.sources.Get()) == 0 {
							return "查找其他来源"
						}
						return "重新查找"
					}).Style(touchStyle).OnClick(choice.findSources)
				})
			})
		})
	}, func() {
		choice.episodes.render(detail, index, choice.selectEpisode, true)
	})
}

func episodeOrder(detail *searchResult, current int, open func(int), scroll bool) {
	newEpisodeView(detail, current).render(detail, current, open, scroll)
}

func (v *phoneEpisodeView) render(d *searchResult, current int, open func(int), scroll bool) {
	if v == nil {
		v = newEpisodeView(d, current)
	}
	if len(v.groups) == 0 {
		return
	}
	listMode := func() bool {
		mode := v.mode.Get()
		return mode == "list" || mode == "" && len(v.names.Get()) > 0
	}
	jump := ui.NewSignal(0)
	ui.Row().Style(rowStyle, s.Gap(4)).Children(func() {
		ui.Textf("共 %d 集", len(d.Episodes)).Style(equalCellStyle, mutedStyle, s.SingleLine(true), s.FontSize(12))
		if v.focus >= 0 && len(d.Episodes) > 12 {
			ui.Button("定位").Label("定位当前集").Style(s.Height(36), s.Padding(0, 8)).OnClick(func() {
				v.focusGroup(v.focus)
				jump.Set(jump.Peek() + 1)
			})
		}
		ui.Button(func() string {
			if listMode() {
				return "网格"
			}
			return "列表"
		}).Style(s.Height(36), s.Padding(0, 8)).OnClick(func() {
			if listMode() {
				v.mode.Set("grid")
			} else {
				v.mode.Set("list")
			}
		})
		ui.Button(func() string {
			if v.reverse.Get() {
				return "正序"
			}
			return "倒序"
		}).Style(s.Height(36), s.Padding(0, 8)).OnClick(func() { v.reverse.Set(!v.reverse.Peek()) })
	})
	if len(v.groups) > 1 {
		ui.Dynamic(func() {
			rev := v.reverse.Get()
			pos := ui.NewScrollState()
			strip := ui.Row().TrackScroll(pos).Role(ui.RoleScroll).Label("分集范围").Style(rowStyle, s.Overflow(s.ScrollX), s.Shrink(0))
			strip.Children(func() {
				for k := range v.groups {
					i := k
					if rev {
						i = len(v.groups) - 1 - k
					}
					active := func() bool { return i == v.group.Get() }
					b := ui.Button(v.groups[i].label).Style(s.Height(34), s.Shrink(0)).Disabled(active).OnClick(func() { v.group.Set(i) })
					ui.Effect(func() {
						if active() && pos.MaxX() > 0 {
							child, parent := b.Bounds(), strip.Bounds()
							pos.ScrollTo(ui.Untrack(pos.X)+child.X-parent.X-(parent.W-child.W)/2, 0)
						}
					})
				}
			})
		})
	}
	ui.Dynamic(func() {
		hidden := v.hidden.Get()
		indices := slices.DeleteFunc(slices.Clone(v.groups[v.group.Get()].indices), func(i int) bool { return hidden[i] })
		if len(indices) == 0 {
			ui.Text("本组分集已全部屏蔽").Style(mutedStyle)
			return
		}
		if v.reverse.Get() {
			slices.Reverse(indices)
		}
		names := v.names.Get()
		list := listMode()
		jump.Get()
		var focused ui.Element
		draw := func() {
			if !list {
				focused = v.episodeButtons(d, indices, current, open)
				return
			}
			for _, i := range indices {
				b := v.episodeCell(d, i, current, names, true, open)
				if i == v.focus {
					focused = b
				}
			}
		}
		if !scroll && len(indices) <= 12 {
			draw()
			return
		}
		pos := ui.NewScrollState()
		box := ui.ScrollView().TrackScroll(pos).Label("分集列表")
		if scroll {
			box.Style(scrollBodyStyle)
		} else {
			box.Style(s.Width(s.Fill), s.Height(296))
		}
		box.Children(func() { ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(draw) })
		// ScrollIntoView also moves the surrounding detail page. Track only the
		// inner viewport, after wrapping has produced the actual row heights.
		if slices.Contains(indices, v.focus) {
			ui.Effect(func() {
				if pos.MaxY() > 0 {
					child, parent := focused.Bounds(), box.Bounds()
					pos.ScrollTo(0, ui.Untrack(pos.Y)+child.Y-parent.Y-(parent.H-child.H)/2)
				}
			})
		}
	})
}

func androidEpisodeChoices(d *searchResult, current, start, end int, selectEpisode func(int)) {
	var indices []int
	for i := start; i < end; i++ {
		indices = append(indices, i)
	}
	v := newEpisodeView(d, current)
	v.episodeButtons(d, indices, current, selectEpisode)
}

func (v *phoneEpisodeView) episodeButtons(d *searchResult, indices []int, current int, selectEpisode func(int)) ui.Element {
	var focused ui.Element
	ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(12), s.Align(s.Start)).Children(func() {
		for _, i := range indices {
			b := v.episodeCell(d, i, current, nil, false, selectEpisode)
			if i == v.focus {
				focused = b
			}
		}
	})
	return focused
}

func (v *phoneEpisodeView) episodeCell(d *searchResult, i, current int, names map[int]string, list bool, selectEpisode func(int)) ui.Element {
	label := episodeLabel(d, i)
	display := compactEpisode(d, i)
	if list {
		display = firstNonempty(names[i], fmt.Sprintf("第 %d 集", i+1))
		label = fmt.Sprintf("第 %d 集 %s", i+1, display)
	}
	active := i == current
	if active {
		label = "正在播放 " + label
	}
	b := ui.ButtonBase().Label(label).AccessSelected(func() bool { return active }).Style(s.Width(s.Fill), s.Height(44), s.Radius(8), s.Padding(0, 6), s.Justify(s.Center), s.Background(s.Palette.Background))
	if !list {
		width := 24
		for _, r := range display {
			if r > 127 {
				width += 14
			} else {
				width += 8
			}
		}
		b.Style(s.Width(max(40, width)), s.MaxWidth(s.Fill), s.Height(40), s.Shrink(0))
	}
	color := s.Palette.Text
	if active {
		b.Style(s.Background(s.Hex("#15803d")))
		color = videoInk
	} else {
		if v.resume(i) > 1 || current < 0 && v.focus == i {
			b.Style(s.Background(s.RGBA(16, 185, 129, .17)), s.BorderColor(s.Hex("#059669")), s.BorderWidth(1))
		}
		b.OnClick(func() { selectEpisode(i) })
	}
	b.Children(func() {
		ui.Row().Style(rowStyle, s.Gap(6), s.Justify(s.Center)).Children(func() {
			if list {
				ui.Text(strconv.Itoa(i+1)).Style(s.MinWidth(28), s.FontSize(12), s.Padding(5), s.Radius(6), s.TextAlign(s.Center), s.Background(s.RGBA(0, 0, 0, .12)), s.TextColor(color))
			}
			txt := ui.Text(display).Style(s.MaxWidth(s.Fill), s.MinWidth(0), s.FontSize(14), s.SingleLine(true), s.TextColor(color))
			if list {
				txt.Style(equalCellStyle)
			}
		})
	})
	return b
}

func (a *app) androidWatchPicker(detail *searchResult, index int, open, sourceTab *ui.Signal[bool], choice androidWatchChoices) {
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		// Wait for a completed tap so an Android edge gesture closes only one layer.
		backdrop.OnClick(func() { open.Set(false) }).Style(s.Background(s.RGBA(0, 0, 0, .55)), s.Dynamic(func() s.Attr {
			if a.fullscreen.Get() {
				return s.Of(s.Align(s.End), s.Justify(s.Center))
			}
			return s.Of(s.Align(s.Center), s.Justify(s.End))
		}))
		panel.OnClick(func() {}).Label("播放来源与分集").Style(s.Gap(8), s.Padding(12), s.Background(s.Palette.Surface), s.Radius(12),
			s.Dynamic(func() s.Attr {
				if a.fullscreen.Get() {
					return s.Of(s.Width(340), s.MaxWidth(s.Fill), s.Height(s.Fill))
				}
				return s.Of(s.Width(s.Fill), s.Height(s.Percent(68)))
			})).Children(func() {
			ui.Row().Style(rowStyle).Children(func() {
				ui.Text(strings.Join(compactPlaybackMeta(androidWatchEpisode(detail, index), searchSource(*detail)), " · ")).
					Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontWeight(s.Bold))
				playbackIconButton("关闭选集与换源", videoClose, s.Palette.Text, func() { open.Set(false) })
			})
			watchChoiceTabs(detail, sourceTab, choice)
			watchChoiceBody(detail, index, sourceTab, choice)
		})
	})
}
