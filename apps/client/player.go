package main

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const moonAndroidPlugin = "moonandroid"

var androidMediaErrorCode = regexp.MustCompile(`^MediaPlayer error (-?[0-9]{1,10}/-?[0-9]{1,10})$`)

func androidPlaybackFailure(err string) string {
	message := "媒体加载或解码失败。请重试，或在「选集 / 换源」中选择无需额外请求头的 HTTPS 片源。"
	// Native exception text can include a URL or a signed query string.
	if match := androidMediaErrorCode.FindStringSubmatch(err); match != nil {
		message += "（MediaPlayer " + match[1] + "）"
	}
	return message
}

type videoState struct {
	Checkpoint bool
	Ready      bool
	Live       bool
	Ended      bool
	PositionMS int64
	DurationMS int64
}

func mediaURLProblem(raw, site string) string {
	raw = strings.TrimSpace(raw)
	if problem := playbackURLProblem(raw); problem != "" {
		return problem
	}
	target, _ := url.Parse(raw)
	if target.Scheme != "https" {
		return "官方播放器仅支持 HTTPS 媒体地址，请选择 HTTPS 片源。"
	}
	base, _ := url.Parse(site)
	if isSiteVODProxy(target, base) {
		return "官方播放器无法为站点 VOD 代理附加登录凭据或 Referer，请换用可直接访问的 HTTPS 片源。"
	}
	return ""
}

func isSiteVODProxy(target, site *url.URL) bool {
	return target != nil && site != nil && strings.EqualFold(target.Host, site.Host) &&
		(strings.HasPrefix(target.Path, "/api/proxy/vod/") ||
			strings.HasPrefix(target.Path, site.Path+"/api/proxy/vod/"))
}

// Offer the original episode URL only when vodURL wrapped it in the site's
// authenticated proxy. Never unwrap an incoming proxy URL or pass site credentials.
func androidDirectVODFallback(detail *searchResult, index int, source, site string) string {
	target, _ := url.Parse(source)
	base, _ := url.Parse(site)
	if !detail.ProxyMode || !isSiteVODProxy(target, base) {
		return ""
	}
	raw := strings.TrimSpace(detail.Episodes[index])
	original, err := url.Parse(raw)
	if err != nil || original.Scheme != "https" || strings.EqualFold(original.Hostname(), base.Hostname()) ||
		mediaURLProblem(raw, site) != "" || target.Query().Get("url") != raw {
		return ""
	}
	return raw
}

func (a *app) playVideoWithSettings(episode string, position int64, prefs settings, live bool, openPicker func(), chrome androidPlayback, save func(videoState)) {
	episode = strings.TrimSpace(episode)
	if problem := platformMediaURLProblem(episode, a.api.base); problem != "" {
		if runtime.GOOS == "android" {
			a.androidPlaybackProblem(chrome, problem, openPicker, nil)
		} else {
			ui.Text(problem).Style(dangerStyle)
		}
		return
	}
	a.playVerifiedMedia(episode, position, prefs, live, openPicker, chrome, save)
}

// Call only after the network URL policy or the private download catalog has validated the source.
func (a *app) playVerifiedMedia(episode string, position int64, prefs settings, live bool, openPicker func(), chrome androidPlayback, save func(videoState)) {
	attempt := ui.NewSignal(0)
	rate := ui.NewSignal(prefs.speedIndex())
	if chrome.recovery != nil && chrome.recovery.rate != nil {
		rate = chrome.recovery.rate
	}
	if live {
		rate.Set(0)
	}
	resume := max(0, position)
	if runtime.GOOS != "android" || chrome.picking == nil {
		ui.OnCleanup(func() {
			if a.exitFullscreen != nil {
				a.exitFullscreen()
			}
		})
	}
	ui.Dynamic(func() {
		attempt.Get()
		a.mountVideo(episode, resume, prefs, live, rate, openPicker, chrome, func() {
			attempt.Set(attempt.Peek() + 1)
		}, func(current videoState) {
			if current.Ready && !current.Live && current.DurationMS > 0 {
				resume = current.PositionMS / 1000
			}
			save(current)
		})
	})
}

func (a *app) mountVideo(episode string, resume int64, prefs settings, live bool, rate *ui.Signal[int], openPicker func(), chrome androidPlayback, retry func(), save func(videoState)) {
	var player *platformPlayer
	var err error
	var prepared platformVideoState
	if chrome.recovery != nil && chrome.recovery.prepared != nil {
		p := chrome.recovery.prepared
		chrome.recovery.prepared = nil
		if p.media == episode && p.state.Error == "" {
			player, prepared = p.player, p.state
			p.player = nil
		} else {
			p.release()
		}
	}
	if player == nil {
		player, err = newPlatformPlayer(a.win, episode)
	}
	if err != nil {
		if runtime.GOOS == "android" {
			if chrome.recovery != nil {
				a.win.Update(func() {
					chrome.recovery.fail("内嵌播放不可用", a.playbackActive() &&
						(chrome.picking == nil || !chrome.picking.Peek()))
				})
			}
			a.androidPlaybackProblem(chrome, "内嵌播放不可用", openPicker, retry)
			return
		}
		ui.Text("内嵌播放不可用").Style(dangerStyle)
		ui.Button("重试播放").Style(touchStyle).OnClick(retry)
		return
	}
	var attachBuffer func()
	if runtime.GOOS == "android" && (chrome.render != nil || !live && chrome.recovery != nil) {
		chrome.buffered, attachBuffer = watchVideoBuffer(chrome.render, live)
	}
	state := ui.NewSignal(platformVideoState{})
	problem := ui.NewSignal("")
	progress := ui.NewSignal(0.0)
	wantPlay := ui.NewSignal(true)
	scrubbing := ui.NewSignal(false)
	active := a.playbackActive()
	closed := false
	var last videoState
	var seekTimer *time.Timer
	var seekTarget time.Duration
	var seekDeadline time.Time
	var seekRevision int
	var rateDirty = rate.Peek() != 0
	firstPlay, outroHandled := true, false
	var confirmingResume bool
	stall := androidPlaybackStall{since: time.Now(), buffered: -1}
	buffered := func() int {
		if chrome.buffered != nil {
			return chrome.buffered.Peek()
		}
		return -1
	}
	interrupt := func() {
		stall.reset(time.Now(), state.Peek().Position, buffered())
		if chrome.recovery != nil {
			chrome.recovery.quiet()
		}
	}
	if chrome.recovery != nil {
		ui.Watch(func() bool {
			return scrubbing.Get() || !wantPlay.Get() || (chrome.picking != nil && chrome.picking.Get())
		}, func(blocked, wasBlocked bool) {
			// End-of-stream also clears wantPlay. Keep the prepared player
			// until the queued automatic episode selection can take ownership.
			if blocked && !(prefs.AutoNext && state.Peek().Ended) {
				chrome.buffer.drop()
			}
			if blocked || wasBlocked {
				interrupt()
			}
		})
	}
	outro := time.Duration(prefs.OutroSeconds) * time.Second

	checkpoint := func() {
		last.Checkpoint = true
		save(last)
	}
	applyPlay := func() {
		current := state.Peek()
		if current.Ready && problem.Peek() == "" {
			if active && wantPlay.Peek() {
				player.Play()
			} else if current.Playing {
				player.Pause()
			}
		}
	}
	// 常亮只跟"前台、仍要播放、未播完、未出错、没在选集/换源"的意图走，
	// 缓冲与等待就绪期间同样算作要播；暂停、播完、失败、后台和离页都归还。
	screenOwner := a.screen.claim()
	keepAwake := func() {
		if !a.pipVisible() && active && mygo.App.IsActive() && wantPlay.Get() && !state.Get().Ended &&
			problem.Get() == "" && (chrome.picking == nil || !chrome.picking.Get()) {
			a.screen.hold(screenOwner, screenAwakeReason)
			return
		}
		a.screen.drop(screenOwner)
	}
	ui.Effect(keepAwake)
	offActive := mygo.App.OnDidBecomeActive(func() {
		active = true
		interrupt()
		applyPlay()
		keepAwake()
	})
	var cancelMotion func()
	chrome.onBackground = func(fn func()) { cancelMotion = fn }
	boosted := false
	chrome.boost = func(on bool) {
		if closed || boosted == on {
			return
		}
		boosted = on
		if !active || !state.Peek().Playing || !wantPlay.Peek() {
			rateDirty = true
			return
		}
		if on {
			player.SetRate(3)
		} else {
			player.SetRate(playbackRates[rate.Peek()])
		}
	}
	if a.pip != nil {
		ui.Watch(a.pip.shown.Get, func(on, _ bool) {
			if closed {
				return
			}
			active = a.playbackActive()
			chrome.buffer.drop()
			if !on && a.pip.stopped {
				wantPlay.Set(false)
			}
			if !active {
				interrupt()
				checkpoint()
			}
			applyPlay()
			keepAwake()
		})
	}
	offInactive := mygo.App.OnDidResignActive(func() {
		active = a.inPip()
		interrupt()
		chrome.buffer.drop()
		if cancelMotion != nil {
			cancelMotion()
		}
		applyPlay()
		keepAwake()
		checkpoint()
	})
	seek := func(to time.Duration) {
		if to != state.Peek().Duration {
			chrome.buffer.drop()
		}
		seekTarget = to
		stall.since = time.Now()
		seekDeadline = stall.since.Add(androidSeekLimit)
		player.Seek(to)
	}
	eligible := func() bool {
		return active && a.playbackActive() && wantPlay.Peek() && !state.Peek().Ended &&
			!scrubbing.Peek() && (chrome.picking == nil || !chrome.picking.Peek())
	}
	fail := func(reason string) {
		checkpoint()
		problem.Set(reason)
		if chrome.recovery != nil {
			chrome.recovery.fail(reason, eligible())
		}
	}
	// beta.8 can fail setDataSource without emitting state. On Android VOD,
	// track actual position advancement too: Ready alone does not mean it played.
	var startup *time.Timer
	if chrome.recovery != nil {
		var check func()
		check = func() {
			startup = time.AfterFunc(time.Second, func() {
				a.win.Update(func() {
					if closed || problem.Peek() != "" {
						return
					}
					current := state.Peek()
					now := time.Now()
					if chrome.buffer != nil && now.Sub(stall.since) > 2*time.Second {
						chrome.buffer.drop()
					}
					if !eligible() {
						stall.reset(now, current.Position, buffered())
					} else {
						if now.Sub(stall.since) >= androidWarmAfter {
							chrome.recovery.watch(stall.since)
						}
						warm, reason := stall.check(now, current.Ready, !seekDeadline.IsZero(), buffered())
						if reason != "" {
							fail(reason)
							return
						}
						if warm {
							chrome.recovery.warm()
						}
					}
					check()
				})
			})
		}
		check()
	} else {
		startup = time.AfterFunc(25*time.Second, func() {
			a.win.Update(func() {
				if !closed && !state.Peek().Ready && problem.Peek() == "" {
					problem.Set("等待媒体就绪超时，请重试或换源。")
				}
			})
		})
	}
	if chrome.follow != nil {
		follow := func(v roomVideo) {
			wantPlay.Set(v.Playing)
			cur := state.Peek()
			if !cur.Ready {
				return
			}
			if v.Time >= 0 && v.Time < 86400 {
				target := time.Duration(v.Time * float64(time.Second))
				if target < cur.Duration && (target > cur.Position+2*time.Second || target+2*time.Second < cur.Position) {
					seek(target)
				}
			}
			if v.Playing && active && v.Rate >= .5 && v.Rate <= 3 {
				player.SetRate(v.Rate)
			}
			applyPlay()
		}
		wantPlay.Set(chrome.follow.Peek().Playing)
		ui.Watch(chrome.follow.Get, func(v, _ roomVideo) { follow(v) })
		ui.Watch(func() bool { return state.Get().Ready }, func(ok, _ bool) {
			if ok {
				follow(chrome.follow.Peek())
			}
		})
	}
	receive := func(current platformVideoState) {
		if closed || problem.Peek() != "" {
			return
		}
		previous := state.Peek()
		state.Set(current)

		if current.Error != "" {
			startup.Stop()
			if chrome.recovery == nil {
				checkpoint()
			}
			if runtime.GOOS == "windows" {
				problem.Set("媒体加载或解码失败，请重试，或换用允许跨域访问的 HTTPS 片源。")
			} else if runtime.GOOS == "android" {
				if chrome.recovery != nil {
					fail(androidPlaybackFailure(current.Error))
				} else {
					problem.Set(androidPlaybackFailure(current.Error))
				}
			} else {
				problem.Set("媒体加载或解码失败，请重试，或选择无需额外请求头的 HTTPS 片源。")
			}
			return
		}
		if !current.Ready {
			return
		}
		if !previous.Ready {
			if attachBuffer != nil {
				attachBuffer()
				attachBuffer = nil
			}
			if chrome.recovery != nil {
				stall.reset(time.Now(), current.Position, buffered())
			}
			if chrome.recovery == nil {
				startup.Stop()
			}
			applyPlay()
		}
		if chrome.recovery != nil && current.Ended && confirmingResume && !androidSeekLanded(current.Position, seekTarget, true) {
			fail("未能定位到播放进度")
			return
		}
		if current.Ended {
			wantPlay.Set(false)
		}
		if current.Playing && (!active || !wantPlay.Peek()) {
			player.Pause()
		}
		if current.Playing && active && wantPlay.Peek() {
			if rateDirty {
				player.SetRate(playbackRates[rate.Peek()])
				rateDirty = false
			}
			if firstPlay {
				if chrome.recovery != nil && resume > 0 && current.Duration <= 0 {
					return
				}
				firstPlay = false
				if !live && current.Duration > 0 {
					intro := time.Duration(prefs.IntroSeconds) * time.Second
					to := time.Duration(min(resume, int64(current.Duration/time.Second))) * time.Second
					if chrome.recovery != nil && resume >= int64(current.Duration/time.Second) && resume > 0 {
						to = max(0, current.Duration-time.Second)
					}
					if intro > to && intro < current.Duration {
						to = intro
					}
					if to > 0 && to < current.Duration {
						progress.Set(float64(to) / float64(current.Duration))
						confirmingResume = chrome.recovery != nil
						seek(to)
						return
					}
				}
			}
		}
		if firstPlay {
			return
		}

		seekComplete := false
		if !seekDeadline.IsZero() {
			// Seek callbacks and ticks can arrive out of order. Only accept
			// the position close to the latest requested target.
			delta := current.Position - seekTarget
			seekComplete = delta >= -time.Second && delta <= 2*time.Second
			if chrome.recovery != nil && !current.Ended && !androidSeekLanded(current.Position, seekTarget, confirmingResume) {
				// Keep the target armed. The watchdog handles a missing landing,
				// even if the decoder keeps sending ticks from the old position.
				return
			}
			if !seekComplete && !current.Ended && (!current.Playing || time.Now().Before(seekDeadline)) {
				return
			}
			seekDeadline = time.Time{}
		}
		if !live && current.Duration > 0 && seekTimer == nil && !scrubbing.Peek() {
			progress.Set(float64(clampVideoPosition(current.Position, current.Duration)) / float64(current.Duration))
		}
		confirmingResume = false
		if chrome.recovery != nil {
			if seekComplete {
				stall.reset(time.Now(), current.Position, buffered())
			} else if eligible() && current.Playing && stall.advance(time.Now(), current.Position) {
				chrome.recovery.quiet()
			}
			if !current.Ended && !seekComplete && (current.Position <= 0 || current.Position < stall.position || scrubbing.Peek()) {
				return
			}
		}
		last = videoState{
			Ready: true, Live: live, Ended: current.Ended,
			PositionMS: current.Position.Milliseconds(), DurationMS: current.Duration.Milliseconds(),
			Checkpoint: seekComplete || current.Ended,
		}
		save(last)
		if chrome.buffer != nil && active && !a.inPip() && !closed && !current.Ended && wantPlay.Peek() && !scrubbing.Peek() && (chrome.picking == nil || !chrome.picking.Peek()) && chrome.buffered != nil {
			chrome.buffer.tick(a, current, chrome.buffered.Peek())
		}
		if chrome.publish != nil {
			speed := playbackRates[rate.Peek()]
			if boosted {
				speed = 3
			}
			chrome.publish(current.Position, current.Playing && !current.Ended, speed)
		}
		if !live && current.Playing && !outroHandled && outro > 0 && outro < current.Duration &&
			current.Position >= current.Duration-outro && seekTimer == nil && !scrubbing.Peek() {
			outroHandled = true
			seek(current.Duration)
		}
	}
	player.OnState(receive)
	if prepared.Ready {
		receive(prepared)
	}
	ui.OnCleanup(func() {
		chrome.buffer.drop()
		closed = true
		startup.Stop()
		if seekTimer != nil {
			seekTimer.Stop()
		}
		offActive()
		offInactive()
		a.screen.drop(screenOwner)
		checkpoint()
		player.Destroy()
	})

	if runtime.GOOS == "android" {
		a.androidVideoControls(player.view(), chrome, live, state, problem, progress, wantPlay, scrubbing, rate, openPicker, retry,
			func() {
				wantPlay.Set(state.Peek().Ended || !wantPlay.Peek())
				interrupt()
				applyPlay()
				if !wantPlay.Peek() {
					chrome.buffer.drop()
					checkpoint()
				}
			},
			func(index int) {
				rate.Set(index)
				rateDirty = true
				if state.Peek().Playing && wantPlay.Peek() && active {
					player.SetRate(playbackRates[index])
					rateDirty = false
				}
			},
			func() {
				if current := state.Peek(); canScrubVideo(live, current, problem.Peek()) {
					interrupt()
					confirmingResume = false
					seek(time.Duration(progress.Peek() * float64(current.Duration)))
				}
			}, prefs.seekSeconds(), func(jump int64) {
				if current := state.Peek(); canScrubVideo(live, current, problem.Peek()) {
					interrupt()
					confirmingResume = false
					to := androidSeekBy(progress.Peek(), current.Duration, jump)
					progress.Set(float64(to) / float64(current.Duration))
					seek(to)
				}
			})
		return
	}

	ui.WebView(player.view()).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
		if a.fullscreen.Get() {
			return s.Of(s.Grow(1), s.MinHeight(0))
		}
		if runtime.GOOS == "windows" {
			return s.Of(s.Grow(1), s.MinHeight(160))
		}
		return s.Of(s.AspectRatio(1.2), s.MaxHeight(360), s.Shrink(1))
	}))
	seekable := func() bool { return !live && state.Get().Duration > 0 && problem.Get() == "" }
	ui.Show(seekable, func() {
		ui.Row().Style(rowStyle, s.Padding(4)).Children(func() {
			ui.Slider(progress, 0, 1).Label("播放进度").Style(s.Grow(1), s.MinWidth(80)).OnChange(func() {
				if seekTimer != nil {
					seekTimer.Stop()
				}
				seekRevision++
				revision := seekRevision
				to := time.Duration(progress.Peek() * float64(state.Peek().Duration))
				seekTimer = time.AfterFunc(180*time.Millisecond, func() {
					a.win.Update(func() {
						if !closed && revision == seekRevision {
							seekTimer = nil
							if problem.Peek() == "" {
								seek(to)
							}
						}
					})
				})
			})
			ui.Text(func() string {
				duration := state.Get().Duration
				return clock(int64(progress.Get()*float64(duration)/float64(time.Millisecond))) + " / " + clock(duration.Milliseconds())
			})
		})
	})
	ui.Row().Style(rowStyle, s.Wrap(true), s.Padding(4)).Children(func() {
		ui.Show(func() bool { return state.Get().Ready && problem.Get() == "" }, func() {
			ui.Button(func() string {
				if state.Get().Ended {
					return "重播"
				}
				if wantPlay.Get() {
					return "暂停"
				}
				return "播放"
			}).Style(touchStyle).OnClick(func() {
				wantPlay.Set(state.Peek().Ended || !wantPlay.Peek())
				applyPlay()
				if !wantPlay.Peek() {
					chrome.buffer.drop()
					checkpoint()
				}
			})
			if !live {
				ui.Button(func() string { return fmt.Sprintf("%g×", playbackRates[rate.Get()]) }).
					Label("切换播放倍速").Style(touchStyle).OnClick(func() {
					next := (rate.Peek() + 1) % len(playbackRates)
					rate.Set(next)
					rateDirty = true
					if state.Peek().Playing && wantPlay.Peek() && active {
						player.SetRate(playbackRates[next])
						rateDirty = false
					}
				})
			}
		})
		ui.Show(seekable, func() {
			step := prefs.seekSeconds()
			for _, jump := range []int64{-step, step} {
				ui.Button(fmt.Sprintf("%+d 秒", jump)).Style(touchStyle).OnClick(func() {
					if seekTimer != nil {
						seekTimer.Stop()
						seekTimer = nil
						seekRevision++
					}
					duration := state.Peek().Duration
					to := clampVideoPosition(time.Duration(progress.Peek()*float64(duration))+time.Duration(jump)*time.Second, duration)
					progress.Set(float64(to) / float64(duration))
					seek(to)
				})
			}
		})
		ui.Button(func() string {
			if a.fullscreen.Get() {
				return "退出全屏"
			}
			return "全屏"
		}).Style(touchStyle).OnClick(func() { a.setVideoFullscreen(!a.fullscreen.Peek()) })
		if openPicker != nil {
			ui.Show(a.fullscreen, func() {
				ui.Button("选集 / 换源").Style(touchStyle).OnClick(func() {
					a.setVideoFullscreen(false)
					openPicker()
				})
			})
		}
	})
	ui.Show(func() bool { return !state.Get().Ready && problem.Get() == "" }, func() {
		ui.Text("正在打开媒体…").Style(mutedStyle)
	})
	ui.Show(func() bool { return problem.Get() != "" }, func() {
		ui.Text(problem).Style(dangerStyle)
		ui.Button("重试播放").Style(touchStyle).OnClick(retry)
	})
}

func clampVideoPosition(position, duration time.Duration) time.Duration {
	return min(max(0, position), duration)
}

func (a *app) setVideoFullscreen(enabled bool) {
	if a.fullscreen.Peek() == enabled {
		return
	}
	a.exitFullscreen = nil
	if enabled {
		a.exitFullscreen = func() { a.setVideoFullscreen(false) }
	}
	a.fullscreen.Set(enabled)
	if runtime.GOOS == "windows" {
		a.win.SetFullScreen(enabled)
		return
	}

	// Keep orientation changes in the same order as the app's fullscreen state.
	previous := a.fullscreenCall
	done := make(chan struct{})
	a.fullscreenCall = done
	go func() {
		defer close(done)
		if previous != nil {
			<-previous
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = mygo.Native(moonAndroidPlugin).Call(ctx, "fullscreen", map[string]any{"enabled": enabled}, nil)
	}()
}

func androidSeekBy(progress float64, duration time.Duration, seconds int64) time.Duration {
	return clampVideoPosition(time.Duration(progress*float64(duration))+time.Duration(seconds)*time.Second, duration)
}
