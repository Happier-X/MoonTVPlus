package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type videoState struct {
	Ready        bool   `json:"ready"`
	Playing      bool   `json:"playing"`
	Ended        bool   `json:"ended"`
	Unauthorized bool   `json:"unauthorized"`
	PositionMS   int64  `json:"positionMs"`
	DurationMS   int64  `json:"durationMs"`
	Audio        bool   `json:"audio"`
	Text         bool   `json:"text"`
	Video        bool   `json:"video"`
	Error        string `json:"error"`
}

type videoPlayer interface {
	Mount() ui.Element
	State() videoState
	Play()
	Pause()
	SeekTo(ms int64)
	SetRate(float64)
	ChooseTracks(string)
	SetFullscreen(bool)
	Close()
	OnState(func(videoState))
}

type pluginPlayer struct {
	view    *mygo.PluginView
	state   videoState
	off     func()
	onState func(videoState)
}

const playerPlugin = "moonplayer"

func newVideoPlayer(win *mygo.Window, client *apiClient, source string, position int64, prefs settings) (videoPlayer, error) {
	if win == nil {
		return nil, errors.New("窗口尚未就绪")
	}
	u, err := url.Parse(source)
	if err != nil {
		return nil, err
	}
	path := strings.ToLower(u.Path)
	hls := strings.HasSuffix(path, ".m3u8") || path == "/api/proxy/vod/m3u8" || path == "/api/proxy-m3u8"
	view, err := mygo.NewPluginView(win, playerPlugin, map[string]any{
		"source": source, "positionMs": max(0, position) * 1000, "hls": hls,
		"site": client.base, "token": client.currentToken(),
		"rate": playbackRates[prefs.speedIndex()], "seekMs": prefs.seekSeconds() * 1000,
		"introMs": prefs.IntroSeconds * 1000, "outroMs": prefs.OutroSeconds * 1000,
	})
	if err != nil {
		return nil, err
	}
	p := &pluginPlayer{view: view}
	p.off = mygo.Native(playerPlugin).On("state", func(data []byte) {
		var event struct {
			ID int `json:"id"`
			videoState
		}
		if json.Unmarshal(data, &event) == nil && event.ID == view.ID {
			p.state = event.videoState
			if p.onState != nil {
				p.onState(p.state)
			}
		}
	})
	return p, nil
}

func (p *pluginPlayer) Mount() ui.Element           { return ui.WebView(p.view) }
func (p *pluginPlayer) State() videoState           { return p.state }
func (p *pluginPlayer) OnState(fn func(videoState)) { p.onState = fn }

func (p *pluginPlayer) call(method string, args map[string]any) {
	args["id"] = p.view.ID
	go mygo.Native(playerPlugin).Call(context.Background(), method, args, nil)
}

func (p *pluginPlayer) Play()                     { p.call("play", map[string]any{}) }
func (p *pluginPlayer) Pause()                    { p.call("pause", map[string]any{}) }
func (p *pluginPlayer) SeekTo(ms int64)           { p.call("seek", map[string]any{"ms": ms}) }
func (p *pluginPlayer) SetRate(rate float64)      { p.call("rate", map[string]any{"rate": rate}) }
func (p *pluginPlayer) ChooseTracks(track string) { p.call(track, map[string]any{}) }
func (p *pluginPlayer) SetFullscreen(enabled bool) {
	p.call("fullscreen", map[string]any{"enabled": enabled})
}

func (p *pluginPlayer) Close() {
	p.off()
	p.call("dispose", map[string]any{})
	p.view.Destroy()
}
