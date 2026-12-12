package main

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

type audioTrackList struct {
	Generation int
	Tracks     []struct {
		Index    int
		Language string
		Selected bool
	}
}

func (a *app) audioButton() {
	open := ui.NewSignal(false)
	ui.Button("音轨").Style(touchStyle).OnClick(func() { open.Set(true) })
	mobile.Sheet(open, mobile.SheetOptions{Label: "音轨", Detents: []float32{.5, .85}}, func() {
		t := a.task()
		list := ui.NewSignal[*audioTrackList](nil)
		fetch := func(args map[string]any) {
			if t.busy.Peek() {
				return
			}
			t.busy.Set(true)
			t.status.Set("")
			ctx, cancel := context.WithTimeout(t.ctx, 6*time.Second)
			a.runRequest(ctx, cancel, func(ctx context.Context, _ *apiClient) func() {
				var out audioTrackList
				err := mygo.Native(moonAndroidPlugin).Call(ctx, "audioTracks", args, &out)
				return func() {
					t.busy.Set(false)
					if err != nil {
						list.Set(nil)
						t.status.Set("暂时无法读取或切换音轨，请在起播后刷新")
						return
					}
					list.Set(&out)
				}
			})
		}
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
				ui.Row().Style(rowStyle, s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text("音轨").Style(titleStyle)
					ui.Button("刷新").Style(touchStyle).Disabled(t.busy).OnClick(func() { fetch(nil) })
				})
				t.feedback()
				ui.Dynamic(func() {
					current := list.Get()
					if current == nil {
						return
					}
					if len(current.Tracks) == 0 {
						ui.Text("系统播放器未提供可选音轨").Style(mutedStyle)
					}
					for i, v := range current.Tracks {
						label := fmt.Sprintf("音轨 %d · %s", i+1, firstNonempty(v.Language, "未知语言"))
						if v.Selected {
							label += "  ✓"
						}
						ui.Button(label).Style(touchStyle, s.Width(s.Fill)).Disabled(func() bool { return t.busy.Get() || v.Selected || len(current.Tracks) < 2 }).OnClick(func() { fetch(map[string]any{"generation": current.Generation, "index": v.Index}) })
					}
				})
			})
		})
		fetch(nil)
	})
}
