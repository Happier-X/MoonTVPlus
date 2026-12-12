package main

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Metadata and per-title skip settings are independent. Preserve the same
// timeouts and wait for both before deciding where playback should start.
func (c *apiClient) episodeDetails(ctx context.Context, item searchResult, index int, skip bool) (searchResult, error) {
	var config chan *skipConfig
	if skip && !item.short && item.Source != "directplay" {
		config = make(chan *skipConfig, 1)
		go func() { config <- c.videoSkip(ctx, item.Source, item.ID) }()
	}
	d, err := c.detail(ctx, item.Source, item.ID, true)
	if err == nil && item.Source != "directplay" {
		err = c.resolveScript(ctx, &d, index)
		d.short = item.short
		if err == nil && config != nil {
			select {
			case d.skip = <-config:
			case <-ctx.Done():
				return d, ctx.Err()
			}
		}
	}
	return d, err
}

type preparedEpisode struct {
	client  *apiClient
	detail  searchResult
	index   int
	media   string
	player  *platformPlayer
	state   platformVideoState
	expires time.Time
	readyBy time.Time
	stop    func()
}

func (p *preparedEpisode) release() {
	if p == nil {
		return
	}
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
	if p.player != nil {
		p.player.Destroy()
		p.player = nil
	}
}
func (p *preparedEpisode) matches(client *apiClient, item searchResult, index int) bool {
	return p != nil && p.client == client && p.index == index && p.detail.Source == item.Source && p.detail.ID == item.ID &&
		p.detail.short == item.short && !client.scope.special(item.Source) && p.player != nil && p.state.Ready && !p.state.Ended && !p.state.Playing && p.state.Error == "" && p.state.Duration > 0 && time.Now().Before(p.expires)
}
func (a *app) takePrepared(item searchResult, index int) *preparedEpisode {
	p := a.prepared
	a.prepared = nil
	if !p.matches(a.api, item, index) {
		p.release()
		return nil
	}
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
	return p
}

type episodeBuffer struct {
	blocked  bool
	view     *ui.Context
	current  searchResult
	index    int
	client   *apiClient
	staged   *ui.Signal[*preparedEpisode]
	cancel   context.CancelFunc
	tried    bool
	previous time.Duration
}

func (b *episodeBuffer) drop() {
	if b == nil {
		return
	}
	if b.cancel != nil {
		b.cancel()
		b.cancel = nil
	}
	p := b.staged.Peek()
	b.staged.Set(nil)
	p.release()
}

func (b *episodeBuffer) handoff(a *app) {
	if b == nil {
		return
	}
	p := b.staged.Peek()
	if !p.matches(a.api, b.current, b.index+1) {
		return
	}
	b.staged.Set(nil)
	b.drop()
	a.prepared.release()
	p.detail.skip = b.current.skip
	a.prepared = p
	p.stop()
	p.stop = b.view.After(2*time.Second, func() {
		if a.prepared == p {
			a.prepared = nil
			p.release()
		}
	})
}

func wifiForVideo(ctx context.Context) bool {
	var ok bool
	return mygo.Native(moonAndroidPlugin).Call(ctx, "videoWifi", nil, &ok) == nil && ok
}

func supportedPreload(raw, site string) bool {
	if mediaURLProblem(raw, site) != "" {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (isDirectVideoFile(u.Path) || strings.HasSuffix(strings.ToLower(u.Path), ".m3u8"))
}

func nearEpisodeEnd(position, duration time.Duration) bool {
	return duration > 0 && position >= duration-duration/10 && position < duration
}

// A short drama can end before a 90% trigger could prepare anything. Give
// it at most the last 15s, only after sustained playback and enough buffer.
func preloadWindow(short bool, position, duration time.Duration, buffered int) bool {
	if !short {
		return nearEpisodeEnd(position, duration)
	}
	return position >= 3*time.Second && position < duration && position >= duration-duration/3 &&
		duration-position <= 15*time.Second && buffered >= 95
}

// Only one non-playing TextureView. A URL alone does not prepare MyGo's
// MediaPlayer. Keep its Surface attached and hand that exact player over.
func (b *episodeBuffer) tick(a *app, cur platformVideoState, buffered int) {
	if b != nil && b.blocked {
		return
	}
	if b == nil || cur.Ended {
		return
	}
	advancing := cur.Position > b.previous && b.previous > 0
	b.previous = cur.Position
	if !cur.Playing || !preloadWindow(b.current.short, cur.Position, cur.Duration, buffered) {
		b.drop()
		return
	}
	if buffered >= 0 && buffered < 100 && cur.Duration*time.Duration(buffered)/100-cur.Position < min(8*time.Second, cur.Duration-cur.Position) {
		b.drop()
		return
	}
	if !advancing || b.tried || a.api != b.client {
		return
	}
	b.tried = true
	ctx, cancel := context.WithCancel(context.Background())
	b.cancel = cancel
	view := b.view
	client, item, index := b.client, b.current, b.index+1
	go func() {
		work, stop := context.WithTimeout(ctx, androidSourceTimeout)
		defer stop()
		if !wifiForVideo(work) {
			return
		}
		d := item
		if !item.short {
			var err error
			d, err = client.episodeDetails(work, item, index, false)
			if err != nil || !sameAndroidTitle(item, d) {
				return
			}
		}
		// Short episodes reuse the already loaded list, without invoking
		// a source script or an additional resolver in the background.
		if !hasPlaybackEpisode(d, index) {
			return
		}
		d.Source, d.ID, d.skip = item.Source, item.ID, item.skip
		media := client.vodURL(&d, index)
		if !supportedPreload(media, client.base) || !wifiForVideo(work) {
			return
		}
		view.Post(func() {
			if ctx.Err() != nil || a.api != client || !mygo.App.IsActive() || a.inPip() {
				return
			}
			player, err := newPlatformPlayer(a.win, media)
			if err != nil {
				return
			}
			p := &preparedEpisode{client: client, detail: d, index: index, media: media, player: player, expires: time.Now().Add(5 * time.Minute), readyBy: time.Now().Add(12 * time.Second)}
			player.OnState(func(st platformVideoState) {
				if p.player != nil {
					p.state = st
				}
			})
			b.staged.Set(p)
			var monitor func()
			monitor = func() {
				if ctx.Err() != nil {
					return
				}
				if time.Now().After(p.expires) || p.state.Playing || p.state.Error != "" || (!p.state.Ready && time.Now().After(p.readyBy)) {
					b.drop()
					return
				}
				go func() {
					check, end := context.WithTimeout(ctx, 2*time.Second)
					ok := wifiForVideo(check)
					end()
					view.Post(func() {
						if ctx.Err() != nil {
							return
						}
						if !ok {
							b.drop()
							return
						}
						p.stop = view.After(2*time.Second, monitor)
					})
				}()
			}
			p.stop = view.After(2*time.Second, monitor)
		})
	}()
}

func (b *episodeBuffer) draw() {
	if b == nil {
		return
	}
	ui.Dynamic(func() {
		if p := b.staged.Get(); p != nil {
			badge := s.Of(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(2), s.Height(2))
			ui.WebView(p.player.view()).Style(badge)
			ui.Box().PassThrough(true).Style(badge, s.Background(s.Hex("#000000")))
		}
	})
}

// Read the platform's own forward buffer without replacing its data source.
var bufferGeneration int

func watchVideoBuffer(render *phoneRender, live bool) (*ui.Signal[int], func()) {
	view := ui.Current()
	bufferGeneration++
	key := bufferGeneration
	percent := ui.NewSignal(-1)
	ctx, stop := context.WithCancel(context.Background())
	off := mygo.Native(moonAndroidPlugin).On("videoBuffer", func(data []byte) {
		var event struct{ Key, Percent int }
		if ctx.Err() == nil && json.Unmarshal(data, &event) == nil && event.Key == key {
			percent.Set(min(100, max(0, event.Percent)))
		}
	})
	ui.OnCleanup(func() { stop(); off(); render.release(key) })
	return percent, func() {
		go func() {
			request, end := context.WithTimeout(ctx, 2*time.Second)
			defer end()
			// A prepared player can become ready before its 2dp staging view
			// has been replaced by the visible TextureView.
			for attempt := 0; attempt < 4; attempt++ {
				if attempt > 0 {
					select {
					case <-request.Done():
						return
					case <-time.After(150 * time.Millisecond):
					}
				}
				var ok bool
				if mygo.Native(moonAndroidPlugin).Call(request, "videoBuffer", map[string]any{"key": key, "live": live}, &ok) == nil && ok {
					view.Post(func() {
						if ctx.Err() == nil {
							render.bind(key)
						}
					})
					return
				}
			}
			view.Post(func() {
				if render != nil && ctx.Err() == nil {
					render.unavailable()
				}
			})
		}()
	}
}
