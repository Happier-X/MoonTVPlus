package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var hlsResolution = regexp.MustCompile(`(?:^|,)RESOLUTION=\d+x(\d+)`)
var hlsRate = regexp.MustCompile(`(?:^|,)BANDWIDTH=(\d+)`)

// Resolve relative paths at the final playlist URL, never at the site origin.
// Variants with a separate audio group must stay on the master playlist.
func phoneVariants(base *url.URL, text string) (variants []streamQuality, first string) {
	if !strings.HasPrefix(strings.TrimSpace(text), "#EXTM3U") {
		return
	}
	var attrs string
	seen := map[string]bool{}
	for _, row := range strings.Split(text, "\n") {
		line := strings.TrimSpace(row)
		if strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			attrs = strings.TrimPrefix(line, "#EXT-X-STREAM-INF:")
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		raw := attrs
		attrs = ""
		u, err := base.Parse(line)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || seen[u.String()] {
			continue
		}
		if first == "" {
			first = u.String()
		}
		if raw == "" || strings.Contains(raw, "AUDIO=") || strings.Contains(raw, "VIDEO=") {
			continue
		}
		label := ""
		if m := hlsResolution.FindStringSubmatch(raw); len(m) > 1 {
			label = m[1] + "p"
		}
		if m := hlsRate.FindStringSubmatch(raw); len(m) > 1 {
			bps, _ := strconv.Atoi(m[1])
			if bps > 0 {
				label = strings.TrimSpace(fmt.Sprintf("%s %d kbps", label, bps/1000))
			}
		}
		if label == "" {
			continue
		}
		seen[u.String()] = true
		variants = append(variants, streamQuality{Name: label, URL: u.String()})
		if len(variants) >= 24 {
			break
		}
	}
	return
}
func isPlaylist(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && strings.HasSuffix(strings.ToLower(u.Path), ".m3u8")
}

func readVariants(ctx context.Context, fetch movieFetch, raw string) ([]streamQuality, string, error) {
	resp, err := fetch(ctx, raw)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, "", errors.New("播放清单不可用")
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err != nil || len(b) > 1<<20 {
		return nil, "", errors.New("播放清单过大或无法读取")
	}
	base, _ := url.Parse(raw)
	if resp.Request != nil && resp.Request.URL != nil {
		base = resp.Request.URL
	}
	variants, first := phoneVariants(base, string(b))
	if first == "" {
		return nil, "", errors.New("播放清单为空")
	}
	return variants, first, nil
}
func (a *app) hlsPicker(master string, selected *ui.Signal[string]) {
	if !isPlaylist(master) || mediaURLProblem(master, a.api.base) != "" {
		return
	}
	choices := ui.NewSignalFunc([]streamQuality(nil), nil)
	t := a.task()
	ui.Dynamic(func() {
		if len(choices.Get()) == 0 {
			ui.Button("读取 HLS 画质").Style(touchStyle).Disabled(t.busy).OnClick(func() {
				if t.busy.Peek() {
					return
				}
				t.busy.Set(true)
				ctx, cancel := context.WithTimeout(t.ctx, 10*time.Second)
				a.runRequest(ctx, cancel, func(ctx context.Context, c *apiClient) func() {
					items, _, err := readVariants(ctx, (phoneMovie{}).fetcher(c), master)
					return func() {
						t.busy.Set(false)
						if err != nil || len(items) == 0 {
							t.status.Set("没有可独立切换的画质，保持自动选择")
							return
						}
						t.status.Set("")
						choices.Set(append([]streamQuality{{Name: "自动", URL: master}}, items...))
					}
				})
			})
		} else {
			ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
				for _, q := range choices.Get() {
					if mediaURLProblem(q.URL, a.api.base) == "" {
						ui.Button(q.Name).Style(touchStyle).Disabled(func() bool { return selected.Get() == q.URL }).OnClick(func() { selected.Set(q.URL) })
					}
				}
			})
		}
	})
	t.feedback()
}

// Match the web's group test: read a short prefix of playable media, not
// just a successful response to the playlist. No site session goes upstream.
func liveSpeed(ctx context.Context, fetch movieFetch, raw string) string {
	start := time.Now()
	for depth := 0; depth <= 2; depth++ {
		resp, err := fetch(ctx, raw)
		if err != nil {
			return "不可用"
		}
		if resp.StatusCode != 200 && resp.StatusCode != 206 {
			resp.Body.Close()
			return "不可用"
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
		resp.Body.Close()
		if err != nil || len(body) == 0 {
			return "不可用"
		}
		if bytes.HasPrefix(bytes.TrimSpace(body), []byte("#EXTM3U")) {
			base, err := url.Parse(raw)
			if err != nil {
				return "不可用"
			}
			if resp.Request != nil && resp.Request.URL != nil {
				base = resp.Request.URL
			}
			if len(body) == 128<<10 && body[len(body)-1] != '\n' {
				body = body[:bytes.LastIndexByte(body, '\n')+1]
			}
			_, child := phoneVariants(base, string(body))
			if child == "" || child == raw {
				return "不可用"
			}
			raw = child
			continue
		}
		contentType := strings.ToLower(resp.Header.Get("Content-Type"))
		if isPlaylist(raw) || strings.Contains(contentType, "mpegurl") || strings.HasPrefix(contentType, "text/") || strings.Contains(contentType, "json") || bytes.HasPrefix(bytes.TrimSpace(body), []byte("<")) {
			return "不可用"
		}
		elapsed := max(time.Since(start), time.Microsecond)
		return fmt.Sprintf("%d ms · %d KB/s", elapsed.Milliseconds(), int64(float64(len(body))/1024/elapsed.Seconds()))
	}
	return "不可用"
}

func (a *app) liveSpeedControls(channels []liveItem, group, query *ui.Signal[string]) []*ui.Signal[string] {
	results := make([]*ui.Signal[string], len(channels))
	for i := range results {
		results[i] = ui.NewSignal("")
	}
	automatic := a.store.loadSettings().LiveSpeed
	test := ui.NewSignal(automatic)
	if automatic {
		ui.Watch(group.Get, func(string, string) { test.Set(true) })
	}
	ui.Button(func() string {
		if test.Get() {
			return "停止分组测速"
		}
		return "测速当前分组"
	}).Style(touchStyle).OnClick(func() {
		if !test.Peek() {
			for i, ch := range channels {
				if group.Peek() == "全部分组" || ch.Group == group.Peek() {
					results[i].Set("")
				}
			}
		}
		test.Set(!test.Peek())
	})
	active := ui.Current().WindowActive()
	ui.Dynamic(func() {
		if !test.Get() || !active.Get() {
			return
		}
		g := group.Get()
		q := strings.ToLower(strings.TrimSpace(query.Get()))
		ctx, stop := context.WithCancel(context.Background())
		ui.OnCleanup(stop)
		view := ui.Current()
		client := a.api
		var indices []int
		for i, ch := range channels {
			if ch.URL != "" && (g == "全部分组" || ch.Group == g) && strings.Contains(strings.ToLower(ch.Name+" "+ch.Group), q) && results[i].Peek() == "" {
				indices = append(indices, i)
			}
		}
		// Sequential work is canceled when leaving the list or starting playback.
		go func() {
			fetch := (phoneMovie{}).fetcher(client)
			for _, i := range indices {
				if ctx.Err() != nil {
					return
				}
				work, cancel := context.WithTimeout(ctx, 10*time.Second)
				label := liveSpeed(work, fetch, channels[i].URL)
				cancel()
				view.Post(func() {
					if ctx.Err() == nil && a.api == client {
						results[i].Set(label)
					}
				})
			}
			view.Post(func() {
				if ctx.Err() == nil {
					test.Set(false)
				}
			})
		}()
	})
	return results
}

func liveRecord(source, ch liveItem) (string, string, playRecord) {
	item := channelFavorite(source, ch)
	return item.Source, item.ID, playRecord{LiveOrigin: "live", Title: ch.Name, SourceName: source.Name, Cover: ch.Logo, Index: 1, TotalEpisodes: 1, SaveTime: time.Now().UnixMilli()}
}
func (a *app) rememberLive(source, ch liveItem) {
	if !a.store.loadSettings().SaveLive || !a.mobileConfig.Peek().CanWatchLive {
		return
	}
	key, id, record := liveRecord(source, ch)
	if !validChannelKey(key, id) {
		return
	}
	c := a.api
	write := c.queueHistoryMutation(func() error {
		if c.currentToken() == "" {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		return c.savePlayRecord(ctx, key, id, record)
	})
	go func() {
		if write() == nil {
			a.win.Update(func() {
				if a.api == c {
					a.historyRevision.Set(a.historyRevision.Peek() + 1)
				}
			})
		}
	}()
}
