package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type videoState struct {
	Checkpoint   bool
	Ready        bool
	Live         bool
	Ended        bool
	PositionMS   int64
	DurationMS   int64
	Error        string
	Unauthorized bool
}

type playerCommand struct {
	name string
	args map[string]any
}

type pluginPlayer struct {
	view     *mygo.PluginView
	state    videoState
	off      func()
	commands chan playerCommand
}

func newVideoPlayer(win *mygo.Window, client *apiClient, token, source string, position int64, prefs settings,
	live, hasEpisodes bool, onState func(videoState), onAction func(string)) (*pluginPlayer, error) {
	if win == nil {
		return nil, errors.New("窗口尚未就绪")
	}
	target, err := url.Parse(source)
	if err != nil {
		return nil, err
	}
	path := strings.ToLower(target.Path)
	hls := strings.HasSuffix(path, ".m3u8") || strings.HasSuffix(path, "/m3u8") ||
		strings.HasSuffix(path, "/proxy-m3u8")
	plainHost := ""
	if target.Scheme == "http" && allowLANHTTP(target.Hostname()) {
		plainHost = target.Hostname()
	}
	view, err := mygo.NewPluginView(win, "moonplayer", map[string]any{
		"source": source, "site": client.base, "token": token,
		"positionMS": position * 1000, "hls": hls, "plainHost": plainHost,
		"rate":  playbackRates[prefs.speedIndex()],
		"rates": playbackRates, "jumpSeconds": prefs.seekSeconds(), "live": live, "hasEpisodes": hasEpisodes,
		"introMs": prefs.IntroSeconds * 1000, "outroMs": prefs.OutroSeconds * 1000,
	})
	if err != nil {
		return nil, err
	}
	p := &pluginPlayer{view: view, commands: make(chan playerCommand, 32)}
	bridge := mygo.Native("moonplayer")
	offState := bridge.On("state", func(data []byte) {
		var event struct {
			ID int
			videoState
		}
		if json.Unmarshal(data, &event) != nil || event.ID != view.ID {
			return
		}
		p.state = event.videoState
		onState(p.state)
	})
	offAction := bridge.On("action", func(data []byte) {
		var event struct {
			ID   int
			Name string
		}
		if json.Unmarshal(data, &event) == nil && event.ID == view.ID {
			onAction(event.Name)
		}
	})
	p.off = func() {
		offAction()
		offState()
	}
	go func() {
		for command := range p.commands {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = mygo.Native("moonplayer").Call(ctx, command.name, command.args, nil)
			cancel()
		}
		win.Update(view.Destroy)
	}()
	return p, nil
}

// MyGo beta.8 mounts phone plugin surfaces with its surface adapter.
// The Android plugin creates a TextureView for Media3.
func (p *pluginPlayer) Mount() ui.Element { return ui.WebView(p.view) }

func (p *pluginPlayer) call(name string, args map[string]any) {
	if args == nil {
		args = make(map[string]any)
	}
	args["id"] = p.view.ID
	p.commands <- playerCommand{name, args}
}
func (p *pluginPlayer) Close() {
	p.off()
	p.call("dispose", nil)
	close(p.commands)
}
