package main

// 播放器的平台边界。
//
// 首版实现：MyGo 官方插件 github.com/egoist/mygo/plugins/videoplayer。
// 它的包注释写明 Android 上用 MediaPlayer，并从 "a file or a URL they can read,
// HLS among them" 取流；因此首版不做 Media3/ExoPlayer 桥接。
//
// 以后要换 Media3（字幕、弹幕、码率切换、DRM、精确缓冲控制）时，只替换
// newVideoPlayer 与 videoPlayer 的实现，界面层不需要动。

import (
	"errors"
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"
)

var errPlayerUnsupported = errors.New("当前平台没有可用的内嵌播放器")

// videoState 是界面看到的播放状态，与具体播放器无关。
type videoState struct {
	Ready      bool
	Playing    bool
	Ended      bool
	PositionMS int64
	DurationMS int64
	Error      string
}

// videoPlayer 是 Go 侧唯一认识的播放器接口。
type videoPlayer interface {
	Mount() ui.Element
	State() videoState
	Play()
	Pause()
	Seek(ms int64)
	SetRate(float64)
	Close()
	OnState(func(videoState))
}

type pluginPlayer struct {
	inner *videoplayer.Player
}

func newVideoPlayer(win *mygo.Window, source string, autoplay bool) (videoPlayer, error) {
	if win == nil {
		return nil, errors.New("窗口尚未就绪")
	}
	inner, err := videoplayer.New(win, source, videoplayer.Options{AutoPlay: autoplay})
	if err != nil {
		return nil, fmt.Errorf("%w：%v", errPlayerUnsupported, err)
	}
	return &pluginPlayer{inner: inner}, nil
}

// MyGo beta.8 places mobile plugin surfaces through this adapter.
// The Android plugin supplies TextureView and MediaPlayer.
func (p *pluginPlayer) Mount() ui.Element { return ui.WebView(p.inner) }

func (p *pluginPlayer) State() videoState {
	state := p.inner.State()
	return videoState{
		Ready:      state.Ready,
		Playing:    state.Playing,
		Ended:      state.Ended,
		PositionMS: state.Position.Milliseconds(),
		DurationMS: state.Duration.Milliseconds(),
		Error:      state.Error,
	}
}

func (p *pluginPlayer) Play()                { p.inner.Play() }
func (p *pluginPlayer) Pause()               { p.inner.Pause() }
func (p *pluginPlayer) Close()               { p.inner.Destroy() }
func (p *pluginPlayer) SetRate(rate float64) { p.inner.SetRate(rate) }

func (p *pluginPlayer) Seek(ms int64) {
	p.inner.Seek(time.Duration(ms) * time.Millisecond)
}

func (p *pluginPlayer) OnState(fn func(videoState)) {
	p.inner.OnState(func(state videoplayer.State) {
		fn(videoState{
			Ready:      state.Ready,
			Playing:    state.Playing,
			Ended:      state.Ended,
			PositionMS: state.Position.Milliseconds(),
			DurationMS: state.Duration.Milliseconds(),
			Error:      state.Error,
		})
	})
}
