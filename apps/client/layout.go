package main

import (
	"runtime"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
)

var (
	scrollBodyStyle = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	equalCellStyle  = s.Of(s.Basis(0), s.Grow(1), s.MinWidth(0))
	sectionStyle    = s.Of(s.Width(s.Fill), s.Padding(12), s.Gap(8), s.Radius(12), s.Background(s.Palette.Surface))
)

func mediaGrid[T any](items []T, card func(T)) {
	if runtime.GOOS == "windows" {
		ui.Row().Style(rowStyle, s.Wrap(true), s.Align(s.Start)).Children(func() {
			for _, item := range items {
				ui.Column().Style(s.Width(144), s.Shrink(0)).Children(func() { card(item) })
			}
		})
		return
	}
	mobileGrid(items, 12, card)
}
func mobileGrid[T any](items []T, gap int, card func(T)) {
	const columns = 3
	for row := range slices.Chunk(items, columns) {
		ui.Row().Style(rowStyle, s.Gap(gap), s.Align(s.Start)).Children(func() {
			for _, item := range row {
				ui.Column().Style(equalCellStyle).Children(func() { card(item) })
			}
			for i := len(row); i < columns; i++ {
				ui.Box().Style(equalCellStyle)
			}
		})
	}
}

func posterCard(title, meta, poster string, open func()) {
	mediaPosterCard(title, meta, poster, 2.0/3.0, open)
}

func mediaPosterCard(title, meta, poster string, aspectRatio float64, open func()) {
	if runtime.GOOS == "android" {
		homeCard(title, meta, poster, aspectRatio, open)
		return
	}
	ui.ButtonBase().Label(title).Style(s.Width(s.Fill), s.Radius(8)).
		OnClick(open).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.AspectRatio(aspectRatio), s.Radius(8), s.Background(s.Palette.Border)).Children(func() {
				if isAllowedPlaybackURL(poster) {
					netimage.Image(poster, netimage.Options{MaxSide: 360}).Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(8))
				}
			})
			ui.Text(title).Style(s.FontWeight(s.Bold), s.SingleLine(true))
			if meta != "" {
				ui.Text(meta).Style(mutedStyle, s.FontSize(11), s.SingleLine(true))
			}
		})
	})
}
