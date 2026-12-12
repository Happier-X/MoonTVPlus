package main

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

//go:embed windows-player/index.html windows-player/player.js windows-player/player.css windows-player/hls.light.min.js windows-player/LICENSE
var windowsPlayerFiles embed.FS

// The embedded file server redirects /index.html to the root document.
const playerDocument = "mygo://localhost/"

func configurePlatform() {
	assets, err := fs.Sub(windowsPlayerFiles, "windows-player")
	if err != nil {
		panic(err)
	}
	mygo.App.SetName("MoonTVPlus")
	mygo.SetFrontend(assets)
}

func platformMediaURLProblem(source, site string) string {
	if problem := mediaURLProblem(source, site); problem != "" {
		return problem
	}
	target, _ := url.Parse(strings.TrimSpace(source))
	base, _ := url.Parse(site)
	if base != nil && strings.EqualFold(target.Host, base.Host) && strings.HasSuffix(target.Path, "/api/proxy-m3u8") {
		return "Windows 播放器需要允许跨域访问的 HTTPS 直链，请更换片源。"
	}
	return ""
}

type platformVideoState struct {
	Ready, Playing, Ended bool
	Position, Duration    time.Duration
	Error                 string
}

type playerCommand struct {
	ID    uint64  `json:"id"`
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

type playerReport struct {
	Ready, Playing, Ended bool
	Position, Duration    float64
	Error                 string
}

type platformPlayer struct {
	win    *mygo.Window
	web    *mygo.WebView
	source string
	cancel context.CancelFunc

	mu      sync.Mutex
	nextID  uint64
	pending []playerCommand
}

func newPlatformPlayer(win *mygo.Window, source string) (*platformPlayer, error) {
	web, err := win.NewWebView(mygo.WebViewOptions{
		BackgroundColor: "#000000",
		Page:            mygo.PageOptions{Untrusted: true},
	})
	if err != nil {
		return nil, err
	}
	page := web.Page()
	page.OnWillNavigate(func(event *mygo.NavigateEvent) {
		if event.URL != playerDocument {
			event.PreventDefault()
		}
	})
	if err := page.LoadURL(playerDocument); err != nil {
		web.Destroy()
		return nil, err
	}
	return &platformPlayer{win: win, web: web, source: source}, nil
}

func (p *platformPlayer) view() ui.NativeWebView { return p.web }

func (p *platformPlayer) Play()                 { p.command("play", 0) }
func (p *platformPlayer) Pause()                { p.command("pause", 0) }
func (p *platformPlayer) Seek(to time.Duration) { p.command("seek", to.Seconds()) }
func (p *platformPlayer) SetRate(rate float64)  { p.command("rate", rate) }

func (p *platformPlayer) command(name string, value float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nextID++
	// Keep only the latest pending command of each kind.
	for i, cmd := range p.pending {
		if cmd.Name == name || (name == "play" && cmd.Name == "pause") || (name == "pause" && cmd.Name == "play") {
			p.pending = append(p.pending[:i], p.pending[i+1:]...)
			break
		}
	}
	p.pending = append(p.pending, playerCommand{p.nextID, name, value})
}

func (p *platformPlayer) OnState(receive func(platformVideoState)) {
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	go func() {
		ticks := time.NewTicker(250 * time.Millisecond)
		defer ticks.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticks.C:
				state, ok := p.poll(ctx)
				if ok {
					p.win.Update(func() {
						if ctx.Err() == nil {
							receive(state)
						}
					})
				}
			}
		}
	}()
}

func (p *platformPlayer) poll(ctx context.Context) (platformVideoState, bool) {
	p.mu.Lock()
	commands := append([]playerCommand{}, p.pending...)
	p.mu.Unlock()
	payload, err := json.Marshal(struct {
		Source   string          `json:"source"`
		Commands []playerCommand `json:"commands"`
	}{p.source, commands})
	if err != nil {
		return platformVideoState{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// WebView2 maps the embedded MyGo scheme to http://mygo.localhost.
	// Do not deliver the media URL or commands to any other document.
	value, err := p.web.Page().EvalContext(ctx, `location.origin === "http://mygo.localhost" &&
		location.pathname === "/" && window.moonPlayer ? window.moonPlayer(`+string(payload)+`) : null`)
	if err != nil || value == nil {
		return platformVideoState{}, false
	}
	result, ok := value.(string)
	if !ok {
		return platformVideoState{}, false
	}
	var report playerReport
	if json.Unmarshal([]byte(result), &report) != nil {
		return platformVideoState{}, false
	}
	if len(commands) > 0 {
		ack := commands[len(commands)-1].ID
		p.mu.Lock()
		for len(p.pending) > 0 && p.pending[0].ID <= ack {
			p.pending = p.pending[1:]
		}
		p.mu.Unlock()
	}
	return platformVideoState{
		Ready: report.Ready, Playing: report.Playing, Ended: report.Ended, Error: report.Error,
		Position: time.Duration(report.Position * float64(time.Second)),
		Duration: time.Duration(report.Duration * float64(time.Second)),
	}, true
}

func (p *platformPlayer) Destroy() {
	if p.cancel != nil {
		p.cancel()
	}
	p.web.Destroy()
}
