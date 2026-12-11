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

func (a *app) androidWatchDetails(detail *searchResult, index int, openPicker func(), selectEpisode func(int)) {
	ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(12)).Children(func() {
				ui.Text(detail.Title).Style(titleStyle)
				ui.Text(episodeLabel(detail, index) + " · " + searchSource(*detail)).Style(mutedStyle)
				ui.Column().Style(sectionStyle).Children(func() {
					ui.Row().Style(rowStyle, s.Gap(4)).Children(func() {
						ui.Text(fmt.Sprintf("选集 · %d 集", len(detail.Episodes))).Style(s.Grow(1), s.FontWeight(s.Bold))
						if index+1 < len(detail.Episodes) {
							playbackIconButton("下一集", videoNext, s.Palette.Text, func() { selectEpisode(index + 1) })
						}
						ui.Button("选集 / 换源").Style(touchStyle).OnClick(openPicker)
					})
					// Keep the current episode and nearby choices visible without a horizontal scroll.
					start := min(max(0, index-1), max(0, len(detail.Episodes)-3))
					androidEpisodeChoices(detail, index, start, min(start+3, len(detail.Episodes)), selectEpisode)
				})
				if desc := plainDescription(detail.Desc); desc != "" {
					ui.Text("简介").Style(s.FontWeight(s.Bold))
					ui.Text(desc).Style(mutedStyle)
				}
			})
		})
	})
}

func androidEpisodeChoices(detail *searchResult, current, start, end int, selectEpisode func(int)) {
	for first := start; first < end; first += 3 {
		ui.Row().Style(rowStyle, s.Gap(6)).Children(func() {
			for index := first; index < min(first+3, end); index++ {
				label := episodeLabel(detail, index)
				if index == current {
					ui.PrimaryButton(label).Label("正在播放 "+label).Style(touchStyle, equalCellStyle).Disabled(true)
				} else {
					ui.Button(label).Style(touchStyle, equalCellStyle).OnClick(func() { selectEpisode(index) })
				}
			}
		})
	}
}

func (a *app) androidWatchPicker(detail *searchResult, index int, open *ui.Signal[bool],
	sources *ui.Signal[[]searchResult], status *ui.Signal[string], searching *ui.Signal[bool],
	findSources func(), selectEpisode func(int), chooseSource func(searchResult), startOnSources bool) {
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		// A system edge swipe can start with a press on the backdrop and
		// then cancel it. Dismiss on a completed tap so Back closes one layer.
		backdrop.OnClick(func() { open.Set(false) }).Style(s.Background(s.RGBA(0, 0, 0, .55)), s.Dynamic(func() s.Attr {
			if a.fullscreen.Get() {
				return s.Of(s.Align(s.End), s.Justify(s.Center))
			}
			return s.Of(s.Align(s.Center), s.Justify(s.End))
		}))
		panel.OnClick(func() {}).Label("选集与换源").Style(s.Gap(8), s.Padding(12), s.Background(s.Palette.Surface), s.Radius(12),
			s.Dynamic(func() s.Attr {
				if a.fullscreen.Get() {
					return s.Of(s.Width(340), s.MaxWidth(s.Fill), s.Height(s.Fill))
				}
				return s.Of(s.Width(s.Fill), s.Height(s.Percent(68)))
			})).Children(func() {
			sourceTab := ui.NewSignal(startOnSources)
			ui.Row().Style(rowStyle).Children(func() {
				ui.Text(episodeLabel(detail, index)+" · "+searchSource(*detail)).
					Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontWeight(s.Bold))
				playbackIconButton("关闭选集与换源", videoClose, s.Palette.Text, func() { open.Set(false) })
			})
			ui.Row().Style(rowStyle).Children(func() {
				for _, tab := range []struct {
					title  string
					source bool
				}{{"选集", false}, {"换源", true}} {
					ui.Button(tab.title).Style(touchStyle, equalCellStyle).
						Disabled(func() bool { return sourceTab.Get() == tab.source }).
						OnClick(func() { sourceTab.Set(tab.source) })
				}
			})
			ui.Show(sourceTab, func() {
				ui.ScrollView().Style(scrollBodyStyle).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						ui.Show(func() bool { return status.Get() != "" }, func() {
							ui.Text(status).Style(mutedStyle)
							ui.Show(func() bool { return !searching.Get() }, func() {
								ui.Button("重新查找").Style(touchStyle).OnClick(findSources)
							})
						})
						ui.Dynamic(func() {
							for _, item := range sources.Get() {
								ui.Button(searchSource(item)).Style(touchStyle, s.Width(s.Fill)).
									OnClick(func() { chooseSource(item) })
							}
						})
					})
				})
			}, func() {
				ui.ScrollView().Style(scrollBodyStyle).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						androidEpisodeChoices(detail, index, 0, len(detail.Episodes), selectEpisode)
					})
				})
			})
		})
	})
}
