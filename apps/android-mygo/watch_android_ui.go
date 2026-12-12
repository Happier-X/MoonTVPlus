package main

import (
	"fmt"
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
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(16)).Children(func() {
				ui.Column().Style(sectionStyle).Children(func() {
					ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
						ui.Text(strings.Join(compactPlaybackMeta(androidWatchEpisode(detail, index), searchSource(*detail)), " · ")).
							Style(s.Grow(1), s.MinWidth(0), s.FontWeight(s.Bold))
						if index > 0 {
							ui.Button("上一集").Style(touchStyle).OnClick(func() { choice.selectEpisode(index - 1) })
						}
						if index+1 < len(detail.Episodes) {
							playbackIconButton("下一集", videoNext, s.Palette.Text, func() { choice.selectEpisode(index + 1) })
						}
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
		episodeOrder(detail, index, choice.selectEpisode, true)
	})
}

func episodeOrder(detail *searchResult, current int, open func(int), scroll bool) {
	reverse := ui.NewSignal(false)
	ui.Row().Style(rowStyle).Children(func() {
		if !scroll {
			ui.Textf("选集 · %d 集", len(detail.Episodes)).Style(titleStyle, equalCellStyle)
		} else {
			ui.Text(fmt.Sprintf("共 %d 集", len(detail.Episodes))).Style(mutedStyle, equalCellStyle)
		}
		ui.Button(func() string {
			if reverse.Get() {
				return "正序"
			}
			return "倒序"
		}).Style(s.MinHeight(36)).OnClick(func() { reverse.Set(!reverse.Peek()) })
	})
	ui.Dynamic(func() {
		desc := reverse.Get()
		draw := func() { orderedEpisodes(detail, current, 0, len(detail.Episodes), open, desc) }
		if !scroll {
			draw()
			return
		}
		pos := ui.NewScrollState()
		row := current
		if desc {
			row = len(detail.Episodes) - 1 - current
		}
		pos.ScrollTo(0, float32(max(0, row/3-1)*50))
		ui.ScrollView().TrackScroll(pos).Style(scrollBodyStyle).Children(func() { ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(draw) })
	})
}

func androidEpisodeChoices(detail *searchResult, current, start, end int, selectEpisode func(int)) {
	orderedEpisodes(detail, current, start, end, selectEpisode, false)
}
func orderedEpisodes(detail *searchResult, current, start, end int, selectEpisode func(int), reverse bool) {
	for first := start; first < end; first += 3 {
		ui.Row().Style(rowStyle, s.Gap(4)).Children(func() {
			for slot := first; slot < min(first+3, end); slot++ {
				index := slot
				if reverse {
					index = end - 1 - (slot - start)
				}
				ui.Column().Style(equalCellStyle).Children(func() {
					label := episodeLabel(detail, index)
					if index == current {
						ui.Box().Label("正在播放 "+label).Style(touchStyle, s.Width(s.Fill), s.Radius(12), s.Background(s.Hex("#15803d")), s.Align(s.Center), s.Justify(s.Center), s.Padding(0, 8)).Children(func() {
							ui.Text(label).Style(s.TextColor(s.Hex("#ffffff")), s.SingleLine(true), s.FontWeight(s.Bold), s.FontSize(14))
						})
					} else {
						ui.ButtonBase().Label(label).Style(touchStyle, s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(0, 6), s.Background(s.Palette.Background)).OnClick(func() { selectEpisode(index) }).Children(func() { ui.Text(label).Style(s.FontSize(14), s.MaxWidth(s.Fill), s.SingleLine(true)) })
					}
				})
			}
			for pad := end - first; pad < 3; pad++ {
				ui.Box().Style(equalCellStyle)
			}
		})
	}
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
