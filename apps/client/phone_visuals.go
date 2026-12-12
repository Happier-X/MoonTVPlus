package main

import (
	"fmt"
	"math"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func ratingColors(rating string) (s.Color, s.Color, s.Color) {
	n, err := strconv.ParseFloat(rating, 64)
	if err == nil && n >= 8 {
		return s.Hex("#ffd54a"), s.Hex("#ff8a3d"), s.Hex("#4a2600")
	}
	if err == nil && n < 6.5 {
		return s.Hex("#9fb0cc"), s.Hex("#6b7d9e"), s.Hex("#20283a")
	}
	return s.Hex("#ec4899"), s.Hex("#d6559a"), videoInk
}

func phoneRating(rating, kind string) {
	from, to, ink := ratingColors(rating)
	medal := kind == "medal"
	ui.Box().Label("评分 "+rating).PassThrough(true).Style(s.Position(s.Absolute), s.Right(2), s.Top(0), s.Width(34), s.Height(43)).Children(func() {
		top, corner, size := 0, 3, 11
		if medal {
			top, corner, size = 3, 14, 10
			for _, sign := range []int{-1, 1} {
				ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(12+sign*6), s.Top(22), s.Width(10), s.Height(16), s.Rotate(-sign*18), s.Background(to))
			}
		}
		ui.Column().PassThrough(true).Style(s.Position(s.Absolute), s.Left(3), s.Top(top), s.Width(28), s.Height(28), s.Radius(corner), s.Align(s.Center), s.Justify(s.Center), ui.GradientFill(ui.LinearGradient{From: from, To: to, Angle: 135})).Children(func() {
			ui.Text("★★★").PassThrough(true).Style(s.FontSize(6), s.TextColor(ink))
			ui.Text(rating).PassThrough(true).Style(s.FontSize(size), s.FontWeight(s.Bold), s.TextColor(ink), s.MaxWidth(27), s.SingleLine(true))
		})
	})
}

func phoneLoop(duration time.Duration, alternate bool) *ui.Animated {
	return ui.Keyframes([]ui.Keyframe{{Value: 0}, {At: duration, Value: 1}}, ui.KeyframeOptions{Repeat: ui.RepeatForever, Alternate: alternate})
}

func updateBadge(added int) {
	ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Right(2), s.Top(2), s.MinWidth(28), s.Height(28), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
		for i, period := range []time.Duration{1500 * time.Millisecond, 1250 * time.Millisecond} {
			phase := phoneLoop(period, i == 1)
			ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Width(28), s.Height(28), s.Radius(14), s.Background(s.Hex("#0ea5e9")),
				s.Dynamic(func() s.Attr { return s.Scale(1 + phase.Get()*[]float32{.6, .25}[i]) }),
				s.Dynamic(func() s.Attr { return s.Opacity(.55 * (1 - phase.Get())) }))
		}
		ui.Text(fmt.Sprintf("+%d", added)).PassThrough(true).Style(s.MinWidth(28), s.Height(28), s.TextAlign(s.Center), s.Padding(6, 4), s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(videoInk), ui.GradientFill(ui.LinearGradient{From: s.Hex("#0ea5e9"), To: s.Hex("#0284c7"), Angle: 135}), s.Radius(14))
	})
}

func (a *app) phoneLoader() {
	ui.Dynamic(func() {
		kind := "talisman"
		if a.mobileConfig != nil {
			kind = a.mobileConfig.Get().LoadingStyle
		}
		switch kind {
		case "classic":
			ui.Spinner().Label("正在加载").PassThrough(true)
		case "grid":
			phase := phoneLoop(1400*time.Millisecond, false)
			ui.Row().PassThrough(true).Label("加载格阵").Style(s.Gap(4)).Children(func() {
				for i := range 5 {
					ui.Box().PassThrough(true).Style(s.Width(12), s.Height(20), s.Radius(3), s.Background(s.Hex("#ec4899")), s.Dynamic(func() s.Attr {
						return s.Opacity(.35 + .65*float32((math.Cos(2*math.Pi*(float64(phase.Get())-float64(i)/5))+1)/2))
					}))
				}
			})
		default:
			phase := phoneLoop(14*time.Second, false)
			ui.Box().PassThrough(true).Label("加载符阵").Style(s.Width(86), s.Height(86), s.Radius(43), s.Background(s.RGBA(12, 16, 33, .78)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Box().PassThrough(true).Style(s.Width(86), s.Height(86), s.Dynamic(func() s.Attr { return s.Rotate(360 * phase.Get()) })).Children(func() {
					for i, c := range []rune("光影银幕片源剧集播放流媒综艺动漫") {
						angle := float64(i) * math.Pi / 8
						ui.Text(string(c)).PassThrough(true).Style(s.Position(s.Absolute), s.Left(38+34*math.Sin(angle)), s.Top(37-34*math.Cos(angle)), s.Rotate(float64(i)*22.5), s.FontSize(9), s.TextColor(s.Hex("#fde68a")))
					}
				})
				ui.Text("✧").PassThrough(true).Style(s.Position(s.Absolute), s.FontSize(32), s.TextColor(s.Hex("#fbbf24")))
			})
		}
	})
}
