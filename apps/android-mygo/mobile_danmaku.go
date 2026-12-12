package main

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

type commentOptions struct {
	Font, Duration, Alpha, Rows int
	Fixed                       bool
	Block                       string
}

func (o commentOptions) normalized() commentOptions {
	if o.Font < 12 || o.Font > 24 {
		o.Font = 16
	}
	if o.Duration < 4 || o.Duration > 12 {
		o.Duration = 6
	}
	if o.Alpha < 25 || o.Alpha > 100 {
		o.Alpha = 90
	}
	if o.Rows < 1 || o.Rows > 5 {
		o.Rows = 3
	}
	return o
}

type commentRule struct {
	Keyword, Type string
	Enabled       bool
}

func filterComments(items []timedComment, rules []commentRule) []timedComment {
	var tests []*regexp.Regexp
	for _, r := range rules {
		if !r.Enabled || r.Keyword == "" {
			continue
		}
		pattern := r.Keyword
		if r.Type != "regex" {
			pattern = regexp.QuoteMeta(pattern)
		}
		if expr, err := regexp.Compile(pattern); err == nil {
			tests = append(tests, expr)
		}
	}
	if len(tests) == 0 {
		return items
	}
	return slices.DeleteFunc(items, func(v timedComment) bool {
		for _, expr := range tests {
			if expr.MatchString(v.Text) {
				return true
			}
		}
		return false
	})
}

func commentLanes(items []timedComment, second int, opt commentOptions) [5]timedComment {
	opt = opt.normalized()
	var lanes [5]timedComment
	i, _ := slices.BinarySearchFunc(items, second-opt.Duration+1, func(v timedComment, n int) int { return v.Second - n })
	// Keep one item per lane until it has traversed the screen.
	for ; i < len(items) && items[i].Second <= second; i++ {
		v := items[i]
		if opt.Block != "" && strings.Contains(v.Text, opt.Block) {
			continue
		}
		lane := (v.Second % opt.Duration) * opt.Rows / opt.Duration
		if lanes[lane].Text == "" {
			lanes[lane] = v
		}
	}
	return lanes
}
func renderComments(state *ui.Signal[platformVideoState], chrome androidPlayback, rate *ui.Signal[int]) {
	ui.Show(func() bool { return len(chrome.comments.Get()) > 0 }, func() {
		opt := chrome.commentStyle
		ctx := ui.Current()
		size := ctx.Size()
		current := ui.NewSignal(state.Peek().Position)
		ui.Dynamic(func() {
			st := state.Get()
			current.Set(st.Position)
			if !st.Playing || st.Ended || opt.Get().Fixed {
				return
			}
			speed := playbackRates[rate.Get()]
			start := time.Now()
			var frame func()
			var cancel func()
			frame = func() {
				elapsed := time.Since(start)
				if elapsed > 450*time.Millisecond {
					return
				}
				current.Set(st.Position + time.Duration(float64(elapsed)*speed))
				cancel = ctx.After(time.Second/30, frame)
			}
			cancel = ctx.After(time.Second/30, frame)
			ui.OnCleanup(func() { cancel() })
		})
		sec := ui.NewMemo(func() int { return int(current.Get() / time.Second) })
		ui.Box().Style(videoOverlay, s.Overflow(s.Clip)).Children(func() {
			ui.Dynamic(func() {
				style := opt.Get()
				rows := commentLanes(chrome.comments.Get(), sec.Get(), style)
				for lane, cue := range rows {
					if cue.Text == "" {
						continue
					}
					label := ui.Text(cue.Text).Style(s.Position(s.Absolute), s.Left(0), s.Top(46+lane*(style.Font+6)), s.SingleLine(true), s.FontSize(style.Font), s.TextColor(videoInk), s.FontWeight(s.Bold), s.Background(s.RGBA(0, 0, 0, .32)), s.Opacity(float32(style.Alpha)/100))
					if style.Fixed {
						label.Style(s.Width(s.Fill), s.TextAlign(s.Center))
						continue
					}
					label.Style(s.Dynamic(func() s.Attr {
						w := size.Get().Width
						length := float32(len([]rune(cue.Text)) * style.Font)
						p := (float32(current.Get().Seconds()) - float32(cue.Second)) / float32(style.Duration)
						return s.Translate(w-(w+length)*p, 0)
					}))
				}
			})
		})
	})
}
func (a *app) commentSettings(d *searchResult, style *ui.Signal[commentOptions], comments *ui.Signal[[]timedComment]) {
	open := ui.NewSignal(false)
	ui.Button("弹幕设置").Style(touchStyle).OnClick(func() { open.Set(true) })
	mobile.Sheet(open, mobile.SheetOptions{Label: "弹幕设置", Detents: []float32{.82}}, func() {
		t := a.task()
		update := func(o commentOptions) {
			style.Set(o)
			saved := a.store.loadSettings()
			saved.Comments = o
			if err := a.store.saveSettings(saved); err != nil {
				t.status.Set("无法保存弹幕设置")
			}
		}
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
				ui.Text("弹幕设置").Style(titleStyle)
				ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
					ui.Button(func() string {
						if style.Get().Fixed {
							return "固定"
						}
						return "滚动"
					}).Style(touchStyle).OnClick(func() { o := style.Peek(); o.Fixed = !o.Fixed; update(o) })
					for _, v := range []struct {
						label  string
						values []int
						field  func(*commentOptions) *int
					}{
						{"字号", []int{12, 14, 16, 18, 20, 22, 24}, func(o *commentOptions) *int { return &o.Font }},
						{"时长（秒）", []int{4, 6, 8, 10, 12}, func(o *commentOptions) *int { return &o.Duration }},
						{"不透明度 %", []int{25, 50, 75, 90, 100}, func(o *commentOptions) *int { return &o.Alpha }},
						{"行数", []int{1, 2, 3, 4, 5}, func(o *commentOptions) *int { return &o.Rows }},
					} {
						ui.Button(func() string { o := style.Get(); return fmt.Sprintf("%s · %d", v.label, *v.field(&o)) }).Style(touchStyle).OnClick(func() {
							o := style.Peek()
							p := v.field(&o)
							*p = v.values[(slices.Index(v.values, *p)+1)%len(v.values)]
							update(o)
						})
					}
				})
				block := ui.NewSignal(style.Peek().Block)
				ui.Row().Style(rowStyle).Children(func() {
					ui.TextInput(block).Placeholder("本机屏蔽词").Style(equalCellStyle, s.MinHeight(44))
					ui.Button("应用").OnClick(func() { o := style.Peek(); o.Block = strings.TrimSpace(block.Peek()); update(o) })
				})
				ui.Text("手动匹配弹幕").Style(titleStyle)
				selected := ui.NewSignal(0)
				draft, query := ui.NewSignal(d.Title), ui.NewSignal("")
				ui.Row().Style(rowStyle).Children(func() {
					ui.TextInput(draft).Style(equalCellStyle, s.MinHeight(44))
					ui.Button("搜索").OnClick(func() { selected.Set(0); query.Set(strings.TrimSpace(draft.Peek())) })
				})
				t.feedback()
				ui.Dynamic(func() {
					q := query.Get()
					if q == "" {
						return
					}
					id := selected.Get()
					retry := ui.NewSignal(0)
					ui.Dynamic(func() {
						retry.Get()
						if id == 0 {
							type anime struct {
								AnimeID    int
								AnimeTitle string
							}
							listPage(a, func(ctx context.Context, c *apiClient) ([]anime, error) {
								out, err := requestJSON[struct{ Animes []anime }](ctx, c, "/api/danmaku/search?keyword="+url.QueryEscape(q))
								return out.Animes, err
							}, func() { retry.Set(retry.Peek() + 1) }, func(items []anime) {
								for _, v := range items {
									ui.Button(v.AnimeTitle).Style(touchStyle, s.Width(s.Fill)).OnClick(func() { selected.Set(v.AnimeID) })
								}
							})
							return
						}
						ui.Button("返回匹配结果").OnClick(func() { selected.Set(0) })
						type episode struct {
							EpisodeID    int
							EpisodeTitle string
						}
						listPage(a, func(ctx context.Context, c *apiClient) ([]episode, error) {
							out, err := requestJSON[struct{ Bangumi struct{ Episodes []episode } }](ctx, c, "/api/danmaku/episodes?animeId="+strconv.Itoa(id))
							return out.Bangumi.Episodes, err
						}, func() { retry.Set(retry.Peek() + 1) }, func(items []episode) {
							for _, v := range items {
								ui.Button(firstNonempty(v.EpisodeTitle, strconv.Itoa(v.EpisodeID))).Style(touchStyle, s.Width(s.Fill)).Disabled(t.busy).OnClick(func() {
									t.busy.Set(true)
									ctx, cancel := context.WithTimeout(t.ctx, 20*time.Second)
									a.runRequest(ctx, cancel, func(ctx context.Context, c *apiClient) func() {
										items, err := c.episodeComments(ctx, v.EpisodeID)
										return func() {
											t.busy.Set(false)
											if err != nil {
												t.status.Set(humanError(err))
												return
											}
											comments.Set(items)
											open.Set(false)
										}
									})
								})
							}
						})
					})
				})
			})
		})
	})
}
