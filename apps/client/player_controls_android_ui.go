package main

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type androidPlayback struct {
	render             *phoneRender
	subtitleDelay      *ui.Signal[int64]
	quick              int64
	buffer             *episodeBuffer
	buffered           *ui.Signal[int]
	boost              func(bool)
	level              func(string, float64)
	onBackground       func(func())
	readOnly           bool
	commentStyle       *ui.Signal[commentOptions]
	swipe              func(ui.Touch)
	subtitles          *ui.Signal[[]subtitleCue]
	publish            func(time.Duration, bool, float64)
	follow             *ui.Signal[roomVideo]
	short              bool
	comments           *ui.Signal[[]timedComment]
	title, episode     string
	picking            *ui.Signal[bool]
	recovery           *androidRecoveryHooks
	openFailureSources func()
	nextEpisode        func()
	canAdvance         func() bool
}

var (
	videoInk         = s.Hex("#f8fafc")
	videoAccent      = s.Hex("#4ade80")
	videoPlay        = playbackIcon("M8 5l12 7-12 7z")
	videoPause       = playbackIcon("M9 5v14m6-14v14")
	videoReplay      = playbackIcon("M4 11a8 8 0 1 1 2 6M4 5v6h6")
	videoExpand      = playbackIcon("M9 4H4v5m11-5h5v5M4 15v5h5m11-5v5h-5")
	videoCollapse    = playbackIcon("M4 9h5V4m11 5h-5V4M4 15h5v5m11-5h-5v5")
	videoList        = playbackIcon("M10 5h10m-10 7h10m-10 7h10M4 5h1m-1 7h1m-1 7h1")
	videoClose       = playbackIcon("M6 6l12 12M18 6 6 18")
	videoBackSeek    = playbackIcon("M8 5l-4 4 4 4M4 9h10a5 5 0 0 1 0 10h-2")
	videoForwardSeek = playbackIcon("M16 5l4 4-4 4m4-4H10a5 5 0 0 0 0 10h2")
	videoNext        = playbackIcon("M5 5l11 7-11 7zM19 5v14")
)

func playbackIcon(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="` + path + `" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
}

func playbackIconButton(label string, icon *ui.SVG, color s.Color, click func()) {
	ui.ButtonBase().Label(label).KeepFocus().Style(s.Width(48), s.Height(48), s.Radius(8)).
		OnClick(click).Children(func() {
		ui.Icon(icon).Style(s.Width(22), s.Height(22), s.TextColor(color))
	})
}

func (a *app) androidVideoFrame() ui.Element {
	return ui.Column().Style(s.Width(s.Fill), s.Background(s.Hex("#000000")), s.Dynamic(func() s.Attr {
		if a.fullscreen.Get() {
			return s.Of(s.Grow(1), s.MinHeight(0))
		}
		return s.Of(s.AspectRatio(16.0/9), s.MaxHeight(360), s.Shrink(0))
	}))
}

var videoOverlay = s.Of(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0))

func (a *app) androidVideoHeader(chrome androidPlayback) {
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
		s.Align(s.Center), s.Padding(0, 8, 12, 4),
		ui.GradientFill(ui.LinearGradient{From: s.RGBA(0, 0, 0, .92), To: s.RGBA(0, 0, 0, 0), Angle: 90})).Children(func() {
		playbackIconButton("返回", upIcon, videoInk, func() { a.androidPlaybackBack(chrome.picking) })
		size := ui.Current().Size()
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Dynamic(func() s.Attr {
			sz := size.Get()
			pad := float32(0)
			if a.showPipButton(chrome) {
				pad += 48
			}
			if a.fullscreen.Get() {
				pad += 48
			}
			if sz.Width >= 768 || sz.Width >= sz.Height {
				pad += 48
			}
			return s.Padding(0, pad, 0, 0)
		})).Children(func() {
			ui.Text(chrome.title).Style(s.TextColor(videoInk), s.SingleLine(true), s.FontWeight(s.Bold))
			if chrome.episode != "" {
				ui.Text(chrome.episode).Style(s.TextColor(videoInk), s.FontSize(12), s.SingleLine(true))
			}
		})
	})
}

func (a *app) androidPlaybackProblem(chrome androidPlayback, problem string, openPicker, retry func()) {
	a.androidVideoFrame().Children(func() {
		a.androidVideoHeader(chrome)
		a.androidVideoMessage(func() string { return problem }, failureSourceAction(chrome, openPicker), retry)
	})
}

func (a *app) androidVideoMessage(message func() string, openPicker, retry func()) {
	ui.Column().Style(videoOverlay, s.Top(52), s.Bottom(8), s.Padding(0, 16), s.Gap(4),
		s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(message).Role(ui.RoleStatus).Style(s.TextColor(videoInk), s.FontSize(13), s.TextAlign(s.Center))
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			if retry != nil {
				ui.PrimaryButton("重试播放").Style(touchStyle).OnClick(retry)
			}
			if openPicker != nil {
				ui.Button("手动换源").Style(touchStyle).OnClick(openPicker)
			}
		})
	})
}

func failureSourceAction(chrome androidPlayback, fallback func()) func() {
	if chrome.openFailureSources != nil {
		return chrome.openFailureSources
	}
	return fallback
}

func canScrubVideo(live bool, current platformVideoState, problem string) bool {
	return !live && current.Ready && current.Duration > 0 && problem == ""
}

func (a *app) androidVideoControls(view ui.NativeWebView, chrome androidPlayback, live bool,
	state *ui.Signal[platformVideoState], problem *ui.Signal[string], progress *ui.Signal[float64],
	wantPlay, scrubbing *ui.Signal[bool], rate *ui.Signal[int],
	openPicker, retry, togglePlay func(), changeRate func(int), seek func(), seekStep int64, jump func(int64)) {
	visible := ui.NewSignal(true)
	locked := ui.NewSignal(false)
	capture := a.task()
	ui.Effect(func() {
		if !a.fullscreen.Get() || problem.Get() != "" {
			locked.Set(false)
		}
	})
	interaction := ui.NewSignal(0)
	rateOpen := ui.NewSignal(false)
	playing := ui.NewMemo(func() bool {
		return state.Get().Playing && wantPlay.Get() && problem.Get() == ""
	})
	pinned := ui.NewMemo(func() bool {
		return !playing.Get() || scrubbing.Get() || rateOpen.Get() || capture.busy.Get() || capture.status.Get() != "" ||
			(chrome.picking != nil && chrome.picking.Get())
	})
	showControls := func() {
		visible.Set(true)
		interaction.Set(interaction.Peek() + 1)
	}
	type controlsState struct {
		pinned, fullscreen bool
		interaction        int
	}
	viewContext := ui.Current()
	ui.Watch(func() controlsState {
		return controlsState{pinned.Get(), a.fullscreen.Get(), interaction.Get()}
	}, func(current, previous controlsState) {
		if current.pinned || current.fullscreen != previous.fullscreen {
			visible.Set(true)
		}
		if !current.pinned {
			ui.OnCleanup(viewContext.After(4*time.Second, func() { visible.Set(false) }))
		}
	})

	seekable := ui.NewMemo(func() bool {
		return !chrome.readOnly && chrome.follow == nil && canScrubVideo(live, state.Get(), problem.Get())
	})
	ui.Watch(seekable.Get, func(allowed, _ bool) {
		if !allowed {
			scrubbing.Set(false)
		}
	})
	frame := a.androidVideoFrame()
	if chrome.short {
		frame.Style(s.Grow(1), s.MinHeight(0), s.MaxHeight(s.Fill), s.Shrink(1))
	}
	frame.Children(func() {
		// The Android host composites the Go surface above this native texture.
		// A clickable sibling adds a pointer cover to the native placement.
		ui.WebView(view).Style(videoOverlay)
		chrome.buffer.draw()
		ui.Show(func() bool { return !a.pipVisible() && !state.Get().Ready && problem.Get() == "" }, func() {
			ui.Box().PassThrough(true).Style(videoOverlay, s.Align(s.Center), s.Justify(s.Center)).Children(a.phoneLoader)
		})
		if a.pip != nil {
			ui.Show(a.pip.failed, func() {
				ui.Text("画中画不可用，请检查系统授权").Style(s.Position(s.Absolute), s.Top(50), s.Left(8), s.TextColor(videoInk), s.Background(s.Hex("#111827")))
				ui.OnCleanup(viewContext.After(3*time.Second, func() { a.pip.failed.Set(false) }))
			})
		}
		if chrome.subtitles != nil {
			ui.Show(func() bool { return chrome.render == nil || !chrome.render.advanced.Get() }, func() { phoneSubtitles(chrome, state) })
		}
		if chrome.comments != nil {
			if a.store != nil {
				limit := a.store.loadSettings().commentLimit()
				src := chrome.comments
				if limit > 0 {
					reduced := ui.NewSignalFunc([]timedComment(nil), nil)
					ui.Effect(func() { reduced.Set(limitComments(src.Get(), limit)) })
					chrome.comments = reduced
				}
			}
			renderComments(state, chrome, rate)
		}
		surface := ui.ButtonBase().Style(videoOverlay).Label(func() string {
			if visible.Get() {
				return "隐藏播放控件"
			}
			return "显示播放控件"
		})
		a.pictureGestures(frame, surface, chrome, live, state, problem, progress, playing.Get, func() bool { return a.pipVisible() || locked.Get() || rateOpen.Get() || scrubbing.Get() }, func() {
			if visible.Peek() {
				visible.Set(false)
			} else {
				showControls()
			}
		}, func() { showControls(); togglePlay() }, seek)
		ui.Show(locked, func() {
			ui.Box().Style(s.Position(s.Absolute), s.Left(10), s.Top(s.Percent(40)), s.Radius(24), s.Background(s.RGBA(0, 0, 0, .55))).Children(func() {
				playbackIconButton("解锁画面", playbackIcon("M5 10h14v11H5z M8 10V6a4 4 0 0 1 8 0v4 M12 14v3"), videoInk, func() { locked.Set(false); showControls() })
			})
		})
		ui.Show(func() bool { return !a.pipVisible() && visible.Get() && !locked.Get() }, func() {
			ui.Show(func() bool { return problem.Get() != "" }, func() {
				ui.Box().Style(videoOverlay, s.Background(s.RGBA(0, 0, 0, .75)))
			})
			a.androidVideoHeader(chrome)
			ui.Show(func() bool { return problem.Get() == "" && state.Get().Ready }, func() {
				size := viewContext.Size()
				ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Right(6), s.Radius(20), s.Background(s.RGBA(0, 0, 0, .65))).Children(func() {
					ui.Show(func() bool { return a.showPipButton(chrome) }, func() {
						playbackIconButton("画中画", playbackIcon("M3 5h18v14H3z M11 11h8v6h-8z"), videoInk, func() {
							a.enterPip()
						})
					})
					ui.Show(func() bool { sz := size.Get(); return sz.Width >= 768 || sz.Width >= sz.Height }, func() { a.frameCaptureButton(capture) })
					ui.Show(a.fullscreen, func() {
						playbackIconButton("锁定画面", playbackIcon("M5 10h14v11H5z M8 10V6a4 4 0 0 1 8 0 M12 14v3"), videoInk, func() { locked.Set(true) })
					})
				})
			})
			ui.Show(func() bool { return problem.Get() == "" }, func() {
				ui.Column().Style(s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0),
					s.Padding(4, 12, 2), ui.GradientFill(ui.LinearGradient{
						From: s.RGBA(0, 0, 0, 0), To: s.RGBA(0, 0, 0, .96), Angle: 90,
					})).Children(func() {
					ui.Show(seekable.Get, func() {
						ui.Row().Style(rowStyle, s.Gap(2)).Children(func() {
							playbackIconButton(fmt.Sprintf("快退 %d 秒", seekStep), videoBackSeek, videoInk, func() { showControls(); jump(-seekStep) })
							ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() { androidProgressSlider(progress, scrubbing, seek, chrome.buffered) })
							if chrome.quick > 0 && chrome.quick != seekStep {
								ui.ButtonBase().Label(fmt.Sprintf("快捷快进 %d 秒", chrome.quick)).Style(s.Height(44), s.MinWidth(40), s.Justify(s.Center)).OnClick(func() { showControls(); jump(chrome.quick) }).Children(func() { ui.Text(fmt.Sprintf("+%ds", chrome.quick)).Style(s.TextColor(videoInk), s.FontSize(12)) })
							}
							playbackIconButton(fmt.Sprintf("快进 %d 秒", seekStep), videoForwardSeek, videoInk, func() { showControls(); jump(seekStep) })
						})
					})
					ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
						ui.Show(func() bool { return !chrome.readOnly && chrome.follow == nil && state.Get().Ready }, func() {
							playbackToggleButton(state, wantPlay, func() { showControls(); togglePlay() })
						})
						ui.Text(func() string {
							duration := state.Get().Duration
							switch {
							case !state.Get().Ready:
								return "正在打开媒体…"
							case live:
								return "直播"
							case duration <= 0:
								return clock(state.Get().Position.Milliseconds())
							default:
								return clock(int64(progress.Get()*float64(duration)/float64(time.Millisecond))) + " / " + clock(duration.Milliseconds())
							}
						}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(videoInk), s.SingleLine(true))
						if !live {
							ui.Show(func() bool { return !chrome.readOnly && chrome.follow == nil && state.Get().Ready }, func() {
								ui.ButtonBase().Style(s.MinWidth(48), s.Height(48)).
									Label(func() string { return fmt.Sprintf("播放倍速 %g 倍", playbackRates[rate.Get()]) }).
									OnClick(func() { showControls(); rateOpen.Set(true) }).Children(func() {
									ui.Text(func() string { return fmt.Sprintf("%g×", playbackRates[rate.Get()]) }).Style(s.TextColor(videoInk))
								})
							})
						}
						if openPicker != nil {
							playbackIconButton("选集与换源", videoList, videoInk, func() { showControls(); openPicker() })
						}
						ui.Show(a.fullscreen, func() {
							ui.Show(func() bool { return chrome.nextEpisode != nil && (chrome.canAdvance == nil || chrome.canAdvance()) }, func() {
								playbackIconButton("下一集", videoNext, videoInk, chrome.nextEpisode)
							})
							playbackIconButton("退出全屏", videoCollapse, videoInk, func() { a.setVideoFullscreen(false) })
						}, func() {
							playbackIconButton("全屏", videoExpand, videoInk, func() { a.setVideoFullscreen(true) })
						})
					})
				})
			})
			ui.Show(func() bool { return problem.Get() != "" }, func() {
				a.androidVideoMessage(problem.Get, failureSourceAction(chrome, openPicker), retry)
			})
		})
	})
	ui.Dialog(rateOpen, func(panel ui.Element) {
		panel.Children(func() {
			ui.Text("播放倍速").Style(titleStyle)
			ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
				for index, speed := range playbackRates {
					ui.Button(fmt.Sprintf("%g×", speed)).Style(touchStyle).
						Disabled(func() bool { return rate.Get() == index }).OnClick(func() {
						changeRate(index)
						rateOpen.Set(false)
					})
				}
			})
		})
	})
}

func playbackToggleButton(state *ui.Signal[platformVideoState], wantPlay *ui.Signal[bool], toggle func()) {
	label := func() string {
		if state.Get().Ended {
			return "重播"
		}
		if wantPlay.Get() {
			return "暂停"
		}
		return "播放"
	}
	ui.ButtonBase().Label(label).KeepFocus().Style(s.Width(48), s.Height(48)).OnClick(toggle).Children(func() {
		ui.Icon(func() *ui.SVG {
			switch label() {
			case "重播":
				return videoReplay
			case "暂停":
				return videoPause
			default:
				return videoPlay
			}
		}).Style(s.Width(22), s.Height(22), s.TextColor(videoInk))
	})
}

func androidProgressSlider(progress *ui.Signal[float64], scrubbing *ui.Signal[bool], seek func(), buffered *ui.Signal[int]) {
	var start float64
	slider := ui.SliderBase(progress, 0, 1).Label("播放进度").Style(s.Width(s.Fill), s.Height(44), s.Padding(0, 6))
	slider.OnPointer(func(event ui.PointerEvent) {
		switch event.Kind {
		case ui.PointerPress:
			if event.Button == 0 {
				start = progress.Peek()
				scrubbing.Set(true)
			}
		case ui.PointerRelease:
			if scrubbing.Peek() {
				scrubbing.Set(false)
				seek()
			}
		case ui.PointerCancel:
			if scrubbing.Peek() {
				progress.Set(start)
				scrubbing.Set(false)
			}
		}
	}).OnChange(func() {
		if !scrubbing.Peek() {
			seek()
		}
	}).Draw(func(p *ui.Painter, r ui.Rect) {
		width := max(0, r.W-12)
		x, y := r.X+6, r.Y+r.H/2
		fill := width * float32(progress.Peek())
		p.Fill(ui.Rect{X: x, Y: y - 2, W: width, H: 4}, s.RGBA(255, 255, 255, .4), 2)
		p.Fill(ui.Rect{X: x, Y: y - 2, W: fill, H: 4}, videoAccent, 2)
		p.Fill(ui.Rect{X: x + fill - 5, Y: y - 5, W: 10, H: 10}, videoAccent, 5)
	})
	ui.Effect(func() {
		progress.Get()
		if buffered != nil {
			buffered.Get()
		}
		slider.Repaint()
	})
}

func (a *app) frameCaptureButton(t mobileTask) {
	playbackIconButton("保存视频截图", playbackIcon("M3 7h4l2-3h6l2 3h4v13H3z M16 13a4 4 0 1 1-8 0 4 4 0 1 1 8 0"), videoInk, func() {
		if t.busy.Peek() {
			return
		}
		t.busy.Set(true)
		ctx, cancel := context.WithTimeout(t.ctx, 3*time.Minute)
		a.runRequest(ctx, cancel, func(ctx context.Context, _ *apiClient) func() {
			var saved bool
			err := mygo.Native(moonAndroidPlugin).Call(ctx, "saveVideoFrame", nil, &saved)
			return func() {
				t.busy.Set(false)
				if err != nil {
					t.status.Set("无法保存截图")
				} else if saved {
					t.status.Set("截图已保存")
				}
			}
		})
	})
	ui.Show(func() bool { return t.status.Get() != "" }, func() {
		ui.Text(t.status.Get).Style(s.Position(s.Absolute), s.Top(48), s.Right(0), s.Padding(6), s.Background(s.Hex("#111827")), s.TextColor(videoInk), s.SingleLine(true), s.FontSize(12))
		ui.OnCleanup(ui.Current().After(2*time.Second, func() { t.status.Set("") }))
	})
}

func (a *app) videoEnhancement(media *ui.Signal[string]) {
	ui.Dynamic(func() {
		media.Get()
		t := a.task()
		label := ui.NewSignal("动画线条增强")
		ui.Button(label).Style(touchStyle).Disabled(t.busy).OnClick(func() {
			t.busy.Set(true)
			ctx, cancel := context.WithTimeout(t.ctx, 3*time.Second)
			a.runRequest(ctx, cancel, func(ctx context.Context, _ *apiClient) func() {
				level := -1
				request := func(n int) bool {
					return mygo.Native(moonAndroidPlugin).Call(ctx, "enhanceVideo", map[string]int{"strength": n}, &level) == nil && level >= 0 && level <= 2
				}
				ok := request(-1) && request((level+1)%3)
				return func() {
					t.busy.Set(false)
					if !ok {
						t.status.Set("需 Android 13 及以上且视频已就绪")
						return
					}
					t.status.Set("")
					label.Set("动画线条增强 · " + []string{"关", "柔和", "清晰"}[level])
				}
			})
		})
		t.feedback()
	})
}
