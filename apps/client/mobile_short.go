package main

import (
	"context"
	"net/url"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

func (a *app) openShort(item searchResult) {
	a.router.Push("/short/" + url.PathEscape(item.Source) + "/" + url.PathEscape(item.ID))
}

func (a *app) shortCard(item searchResult) {
	item.short = true
	open := func() { a.openShort(item) }
	phoneBadges{year: item.Year, episodes: len(item.Episodes), source: item.SourceName}.card(item.Title, firstNonempty(item.Remarks, item.Year), item.Poster, 2.0/3, -1, open, a.holdCard(item, false, open))
}

func (a *app) resumeShort(source, id string) {
	ui.Text("读取短剧进度…").Style(mutedStyle)
	a.load(func(ctx context.Context, c *apiClient) func() {
		check, stop := context.WithTimeout(ctx, 3*time.Second)
		defer stop()
		records, _ := readLibrary(check, c, playRecordsPath)
		var entry libraryEntry
		for _, v := range records {
			if v.Source == source && v.ID == id {
				entry = v
				break
			}
		}
		return func() {
			a.router.Replace(playResultPath(searchResult{Source: source, ID: id, Title: entry.Title, Year: entry.Year, short: true}, max(0, entry.Index-1), entry.resumeSeconds()))
		}
	})
}
func shortSwipe(index, count int, choose func(int)) func(ui.Touch) {
	var id uint64
	var active, blocked bool
	return func(t ui.Touch) {
		switch t.Phase {
		case ui.TouchBegan:
			if active {
				blocked = true
				return
			}
			active = true
			blocked = false
			id = t.ID
		case ui.TouchCanceled:
			if t.ID == id {
				active = false
			}
		case ui.TouchEnded:
			if !active || t.ID != id {
				return
			}
			active = false
			dx, dy := t.X-t.StartX, t.Y-t.StartY
			if blocked || dy*dy < 72*72 || dy*dy < 4*dx*dx {
				return
			}
			if dy < 0 && index+1 < count {
				choose(index + 1)
			} else if dy > 0 && index > 0 {
				choose(index - 1)
			}
		}
	}
}

func (a *app) shortControls(d *searchResult, index int, choice androidWatchChoices, pick func(bool), tools func()) {
	ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
		more := ui.NewSignal(false)
		ui.Column().Style(s.Width(s.Fill), s.Padding(8), s.Gap(6), s.Shrink(0), s.Background(s.Hex("#000000"))).Children(func() {
			ui.Text(d.Title+" · "+androidWatchEpisode(d, index)).Style(s.TextColor(videoInk), s.FontWeight(s.Bold), s.SingleLine(true))
			ui.Row().Style(rowStyle, s.Gap(4)).Children(func() {
				for _, v := range []struct {
					name  string
					off   bool
					click func()
				}{
					{"上集", index == 0, func() { choice.selectEpisode(index - 1) }}, {"下集", index+1 >= len(d.Episodes), func() { choice.selectEpisode(index + 1) }},
					{"选集", false, func() { pick(false) }}, {"换源", false, func() { pick(true) }}, {"更多", false, func() { more.Set(true) }},
				} {
					ui.Button(v.name).Style(touchStyle, equalCellStyle, s.Padding(0)).Disabled(v.off).OnClick(v.click)
				}
			})
		})
		mobile.Sheet(more, mobile.SheetOptions{Label: "短剧更多", Detents: []float32{.72}}, func() {
			ui.ScrollView().Style(scrollBodyStyle).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10)).Children(func() {
					a.favoriteButton(d)
					tools()
					if desc := plainDescription(d.Desc); desc != "" {
						ui.Text(desc).Style(mutedStyle)
					}
					homeOptional(a, "/api/duanju/recommends", func(items []searchResult) {
						ui.Text("更多短剧").Style(titleStyle)
						mediaGrid(items, func(item searchResult) {
							phoneBadges{year: item.Year, episodes: len(item.Episodes), source: item.SourceName}.card(item.Title, item.Remarks, item.Poster, 2.0/3, -1, func() { more.Set(false); a.openShort(item) })
						})
					})
				})
			})
		})
	})
}
