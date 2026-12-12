package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

func (a *app) phoneDownloadButton(d searchResult, current int, server bool) {
	if d.Source == "" || d.ID == "" || d.Source == "directplay" || (!server && a.phoneDir() == "") {
		return
	}
	label, hint := "本机下载", "保存至应用私有目录。下载时请保持面板打开，关闭将取消未完成的下载。"
	eligible := func(i int) bool { return !server || siteDownloadable(d.Episodes[i]) }
	if server {
		if !a.mobileConfig.Peek().downloads() || !slices.ContainsFunc(d.Episodes, siteDownloadable) {
			return
		}
		label, hint = "下载到站点", "仅列出可提交的 HLS 剧集。关闭将停止后续提交，已创建的任务会继续运行。"
	}
	open := ui.NewSignal(false)
	ui.Button(label).Style(touchStyle).OnClick(func() { open.Set(true) })
	mobile.Sheet(open, mobile.SheetOptions{Label: "下载选集", Detents: []float32{.8, .95}}, func() {
		var selected []int
		if eligible(current) {
			selected = []int{current}
		}
		choices := ui.NewSignalFunc(selected, nil)
		busy := ui.NewSignal(false)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(8)).Children(func() {
			ui.Text(label).Style(titleStyle)
			ui.Text(hint).Style(mutedStyle)
			ui.Row().Style(rowStyle).Children(func() {
				ui.Button("全选").Style(touchStyle).Disabled(busy).OnClick(func() {
					all := make([]int, 0, len(d.Episodes))
					for i := range d.Episodes {
						if eligible(i) {
							all = append(all, i)
						}
					}
					choices.Set(all)
				})
				ui.Button("清空选择").Style(touchStyle).Disabled(busy).OnClick(func() { choices.Set(nil) })
			})
			ui.Dynamic(func() {
				if server {
					if selected := choices.Get(); len(selected) > 0 {
						a.queueEpisodes(d, selected, busy)
					}
					return
				}
				var movies []phoneMovie
				for _, i := range choices.Get() {
					movies = append(movies, phoneMovie{Source: d.Source, ID: d.ID, Title: d.Title, Episode: i})
				}
				if len(movies) > 0 {
					a.phoneSaveBatch(fmt.Sprintf("下载 %d 集", len(movies)), movies, d, busy)
				}
			})
			ui.ScrollView().Style(scrollBodyStyle).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					for i := range d.Episodes {
						if !eligible(i) {
							continue
						}
						ui.Button(func() string {
							label := episodeLabel(&d, i)
							if slices.Contains(choices.Get(), i) {
								return "✓ " + label
							}
							return label
						}).Style(touchStyle, s.Width(s.Fill)).Disabled(busy).OnClick(func() {
							old := slices.Clone(choices.Peek())
							if j := slices.Index(old, i); j >= 0 {
								choices.Set(slices.Delete(old, j, j+1))
							} else {
								choices.Set(append(old, i))
							}
						})
					}
				})
			})
		})
	})
}
func (a *app) phoneSaveControl(label string, movies []phoneMovie, d searchResult) {
	a.phoneSaveBatch(label, movies, d, ui.NewSignal(false))
}
func (a *app) phoneSaveBatch(label string, movies []phoneMovie, d searchResult, busy *ui.Signal[bool]) {
	t := a.task()
	dir := a.phoneDir()
	var cancel context.CancelFunc
	deferStop := func() {
		if cancel != nil {
			cancel()
		}
	}
	ui.OnCleanup(deferStop)
	ui.Button(func() string {
		if busy.Get() {
			return "取消下载"
		}
		return label
	}).Style(touchStyle).OnClick(func() {
		if busy.Peek() {
			deferStop()
			return
		}
		busy.Set(true)
		t.status.Set("开始下载…")
		c := a.api
		ctx, stop := context.WithCancel(t.ctx)
		cancel = stop
		go func() {
			defer stop()
			completed := 0
			problem := ""
			d := d
			d.Episodes = slices.Clone(d.Episodes)
			for _, movie := range movies {
				if ctx.Err() != nil {
					break
				}
				movie.Special = c.scope.special(movie.Source)
				raw := movie.serverURL(c.base)
				if !movie.Server {
					if err := c.resolveScript(ctx, &d, movie.Episode); err != nil {
						problem = "片源解析失败"
						continue
					}
					raw = d.Episodes[movie.Episode]
				}
				var last time.Time
				err := movie.save(ctx, dir, raw, movie.fetcher(c), func(n int64) {
					if time.Since(last) < 300*time.Millisecond {
						return
					}
					last = time.Now()
					msg := fmt.Sprintf("第 %d 集 · %.1f MB", movie.Episode+1, float64(n)/(1<<20))
					a.win.Update(func() {
						if ctx.Err() == nil && a.api == c {
							t.status.Set(msg)
						}
					})
				})
				if err != nil {
					problem = err.Error()
					continue
				}
				completed++
			}
			if ctx.Err() != nil {
				problem = "已取消"
			}
			msg := fmt.Sprintf("已保存 %d/%d 集  %s", completed, len(movies), problem)
			a.win.Update(func() {
				if a.api == c && t.ctx.Err() == nil {
					busy.Set(false)
					t.status.Set(msg)
				}
			})
		}()
	})
	ui.Show(func() bool { return t.status.Get() != "" }, func() { ui.Text(t.status).Style(mutedStyle) })
}

func (a *app) phoneDownloads(play string) {
	dir := a.phoneDir()
	scope := a.api.scope
	reload := ui.NewSignal(0)
	ui.Column().Style(pageStyle, a.playPageStyle()).Children(func() {
		ui.Dynamic(func() {
			reload.Get()
			canImport := a.mobileConfig.Get().downloads()
			listPage(a, func(ctx context.Context, c *apiClient) ([]phoneMovie, error) {
				movies := phoneMovies(dir)
				return slices.DeleteFunc(movies, func(v phoneMovie) bool {
					return v.Server && !canImport || (v.Special || scope.special(v.Source)) && !scope.enabled()
				}), nil
			}, func() { reload.Set(reload.Peek() + 1) }, func(items []phoneMovie) {
				if play != "" {
					for _, m := range items {
						if play != m.key() {
							continue
						}
						ui.Show(func() bool { return !a.fullscreen.Get() }, func() { ui.Text(m.Title).Style(titleStyle) })
						prefs := a.store.loadSettings()
						prefs.IntroSeconds, prefs.OutroSeconds = 0, 0
						a.playVerifiedMedia(filepath.Join(dir, m.key()+".media"), m.Resume, prefs, false, nil, androidPlayback{title: m.Title, episode: fmt.Sprintf("第 %d 集", m.Episode+1)}, m.checkpoint(dir))
						return
					}
					ui.Text("文件已移除或不可用")
					return
				}
				ui.ScrollView().Style(scrollBodyStyle).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						for _, m := range items {
							ui.Column().Style(sectionStyle).Children(func() {
								ui.Text(m.Title)
								ui.Text(fmt.Sprintf("第 %d 集 · %.1f MB", m.Episode+1, float64(m.Size)/(1<<20))).Style(mutedStyle)
								ui.Row().Style(rowStyle).Children(func() {
									playLabel := "本机播放"
									if m.Resume > 0 {
										playLabel = "续播 " + clock(m.Resume*1000)
									}
									ui.Button(playLabel).Style(touchStyle).OnClick(func() { a.router.Push("/phone-play/" + m.key()) })
									confirm := ui.NewSignal(false)
									ui.Button("删除").Style(touchStyle).OnClick(func() { confirm.Set(true) })
									ui.AlertDialog(confirm, "删除本机文件", m.Title, ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "删除", Destructive: true, OnClick: func() {
										name := filepath.Join(dir, m.key())
										if os.Remove(name+".media") != nil {
											a.notice.Set("文件删除失败")
											return
										}
										os.Remove(name + ".json")
										os.Remove(name + ".position")
										reload.Set(reload.Peek() + 1)
									}})
								})
							})
						}
					})
				})
			})
		})
	})
}
