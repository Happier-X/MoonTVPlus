package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
	"golang.org/x/net/html"
)

// A request belongs to the mounted page and to the client that started it.
func (a *app) load(work func(context.Context, *apiClient) func()) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	ui.OnCleanup(cancel)
	a.runRequest(ctx, cancel, work)
}

func (a *app) runRequest(ctx context.Context, cancel context.CancelFunc, work func(context.Context, *apiClient) func()) {
	client := a.api
	go func() {
		apply := work(ctx, client)
		a.win.Update(func() {
			defer cancel()
			if a.api == client && ctx.Err() != context.Canceled {
				apply()
			}
		})
	}()
}

func (a *app) backButton() {
	if !a.router.InSystemStack() {
		ui.Show(a.router.CanGoBack, func() {
			ui.Button("‹ 返回").Style(touchStyle, s.AlignSelf(s.Start)).OnClick(a.router.Back)
		})
	}
}

func detailPath(source, id string) string {
	return "/detail/" + url.PathEscape(source) + "/" + url.PathEscape(id)
}

func (a *app) openDetail(source, id string) {
	a.router.Push(detailPath(source, id))
}

func (a *app) openPlayback(source, id string, index int, position int64) {
	a.router.Push(playPath(source, id, index, position))
}

func (a *app) sourceChoices(detail *searchResult) {
	choices := ui.NewSignalFunc[[]searchResult](nil, nil)
	ui.Dynamic(func() {
		if len(choices.Get()) == 0 {
			return
		}
		ui.Text("其他片源").Style(s.FontWeight(s.Bold))
		ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
			for _, item := range choices.Get() {
				ui.Button(item.SourceName).Style(touchStyle).OnClick(func() {
					a.router.Replace(detailPath(item.Source, item.ID))
				})
			}
		})
	})
	a.load(func(ctx context.Context, client *apiClient) func() {
		results, _ := client.search(ctx, detail.Title)
		var matches []searchResult
		for _, item := range results {
			if item.Source != detail.Source && item.Year == detail.Year && item.Title == detail.Title {
				matches = append(matches, item)
			}
		}
		return func() { choices.Set(matches) }
	})
}

func (a *app) mediaRow(title, meta, poster string, open func()) {
	card := ui.Row().Style(rowStyle, s.Padding(8), s.Radius(16), s.Background(s.Palette.Surface))
	if open != nil {
		card.Role(ui.RoleButton).OnClick(open)
	}
	card.Children(func() {
		coverStyle := s.Of(s.Width(66), s.Height(96), s.Radius(10), s.Shrink(0))
		if isAllowedPlaybackURL(poster) {
			netimage.Image(poster, netimage.Options{MaxSide: 300}).Style(coverStyle)
		} else {
			ui.Box().Style(coverStyle, s.Background(s.Palette.Border))
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
			ui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Bold))
			if meta != "" {
				ui.Text(meta).Style(mutedStyle)
			}
		})
	})
}

func (a *app) homePage() {
	kind := ui.NewSignal("movie")
	config := ui.NewSignal(siteConfig{})
	a.load(func(ctx context.Context, client *apiClient) func() {
		value, _ := requestJSON[siteConfig](ctx, client, "/api/server-config")
		return func() { config.Set(value) }
	})
	reload := ui.NewSignal(0)
	ui.Column().Style(pageStyle).Children(func() {
		ui.Row().Style(rowStyle, s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text("MoonTVPlus").Style(brandStyle)
			ui.Button("我的").Style(touchStyle).OnClick(func() { a.router.Push("/account") })
		})
		ui.PrimaryButton("搜索电影、剧集").Style(primaryStyle).OnClick(func() {
			a.notice.Set("")
			a.router.Push("/search")
		})
		a.homeNav(config)
		if !a.prefs.HideContinue {
			a.latestPlayback()
		}
		ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
			for _, tab := range []struct{ key, title string }{
				{"movie", "电影"}, {"tv", "电视剧"}, {"show", "综艺"},
				{"anime", "新番"}, {"short", "短剧"}, {"upcoming", "即将上映"},
			} {
				ui.Button(tab.title).Style(touchStyle).Disabled(func() bool {
					return kind.Get() == tab.key
				}).OnClick(func() { kind.Set(tab.key) })
			}
		})
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Show(func() bool { return config.Get().Announcement != "" }, func() {
					ui.Text(func() string { return plainDescription(config.Get().Announcement) }).Style(mutedStyle)
				})
				ui.Dynamic(func() {
					current := kind.Get()
					reload.Get()
					a.recommendationList(current, func() { reload.Set(reload.Get() + 1) })
				})
			})
		})
	})
}

func (a *app) latestPlayback() {
	ui.Dynamic(func() {
		if a.router.Location() != "/" {
			return
		}
		a.historyRevision.Get()
		entry := ui.NewSignal(libraryEntry{})
		a.load(func(ctx context.Context, client *apiClient) func() {
			items, _ := readLibrary(ctx, client, "/api/playrecords")
			return func() {
				if len(items) > 0 {
					entry.Set(items[0])
				}
			}
		})
		ui.Dynamic(func() {
			latest := entry.Get()
			if latest.Index > 0 {
				ui.Button(fmt.Sprintf("继续观看 · %s · 第 %d 集", latest.Title, latest.Index)).
					Style(touchStyle, s.Width(s.Fill)).OnClick(func() {
					a.openPlayback(latest.Source, latest.ID, latest.Index-1, latest.PlayTime)
				})
			}
		})
	})
}

type siteConfig struct {
	Announcement string
	CanWatchLive bool
}

func (a *app) homeNav(config *ui.Signal[siteConfig]) {
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, link := range []struct{ title, path string }{
			{"收藏", "/favorites"}, {"继续观看", "/history"}, {"直链播放", "/direct"},
		} {
			ui.Button(link.title).Style(touchStyle).OnClick(func() { a.router.Push(link.path) })
		}
		ui.Show(func() bool { return config.Get().CanWatchLive }, func() {
			ui.Button("电视直播").Style(touchStyle).OnClick(func() { a.router.Push("/live") })
		})
	})
}

type pageResult[T any] struct {
	items []T
	err   error
}

func listPage[T any](a *app, fetch func(context.Context, *apiClient) ([]T, error), retry func(), row func(T)) {
	result := ui.NewSignal[*pageResult[T]](nil)
	ui.Dynamic(func() {
		data := result.Get()
		switch {
		case data == nil:
			ui.Text("正在加载…").Style(mutedStyle)
		case data.err != nil:
			ui.Text(humanError(data.err)).Style(dangerStyle)
			ui.Button("重试").Style(touchStyle).OnClick(retry)
		case len(data.items) == 0:
			ui.Text("暂无内容").Style(mutedStyle)
		default:
			for _, item := range data.items {
				row(item)
			}
		}
	})
	a.load(func(ctx context.Context, client *apiClient) func() {
		items, err := fetch(ctx, client)
		return func() { result.Set(&pageResult[T]{items, err}) }
	})
}

func (a *app) recommendationList(kind string, retry func()) {
	listPage(a, func(ctx context.Context, client *apiClient) ([]recommendation, error) {
		return client.recommendations(ctx, kind)
	}, retry, func(item recommendation) {
		meta := item.Year
		if item.Rate != "" {
			meta = strings.TrimSpace(meta + "  ★ " + item.Rate)
		}
		a.mediaRow(item.Title, meta, item.Poster, func() {
			a.query.Set(item.Title)
			a.router.Push("/search")
			a.searchNow()
		})
	})
}

func (a *app) libraryPage(favorite bool) {
	path, title := "/api/playrecords", "继续观看"
	if favorite {
		path, title = "/api/favorites", "收藏"
	}
	reload := ui.NewSignal(0)
	busy := ui.NewSignal(false)
	problem := ui.NewSignal("")
	confirmClear := ui.NewSignal(false)
	ctx, stop := context.WithCancel(context.Background())
	ui.OnCleanup(stop)
	remove := func(target string) {
		busy.Set(true)
		request, cancel := context.WithTimeout(ctx, 20*time.Second)
		client := a.api
		remove := func() error {
			_, err := client.do(request, http.MethodDelete, target, nil)
			return err
		}
		if !favorite {
			remove = a.historyMutation(client, remove)
		}
		a.runRequest(request, cancel, func(context.Context, *apiClient) func() {
			err := remove()
			return func() {
				busy.Set(false)
				problem.Set(humanError(err))
				if err == nil {
					reload.Set(reload.Get() + 1)
				}
			}
		})
	}
	ui.Column().Style(pageStyle).Children(func() {
		a.backButton()
		ui.Text(title).Style(titleStyle)
		ui.Text(problem).Style(dangerStyle)
		if !favorite {
			ui.Button("清空观看历史").Style(touchStyle).Disabled(busy).
				OnClick(func() { confirmClear.Set(true) })
			ui.Show(confirmClear, func() {
				ui.Row().Style(rowStyle).Children(func() {
					ui.Button("确认清空").Style(touchStyle).Disabled(busy).OnClick(func() {
						confirmClear.Set(false)
						remove(path)
					})
					ui.Button("取消").Style(touchStyle).OnClick(func() { confirmClear.Set(false) })
				})
			})
		}
		ui.Button("刷新").Style(touchStyle, s.AlignSelf(s.Start)).OnClick(func() { reload.Set(reload.Get() + 1) })
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Dynamic(func() {
					reload.Get()
					listPage(a, func(ctx context.Context, client *apiClient) ([]libraryEntry, error) {
						return readLibrary(ctx, client, path)
					}, func() { reload.Set(reload.Get() + 1) }, func(entry libraryEntry) {
						meta := entry.SourceName
						if !favorite && entry.Index > 0 {
							meta += fmt.Sprintf(" · 第 %d 集 · %s", entry.Index, clock(entry.PlayTime*1000))
						}
						a.mediaRow(entry.Title, meta, entry.Cover, func() {
							if favorite || entry.Index <= 0 {
								a.openDetail(entry.Source, entry.ID)
							} else {
								a.openPlayback(entry.Source, entry.ID, entry.Index-1, entry.PlayTime)
							}
						})
						label := "删除记录"
						if favorite {
							label = "取消收藏"
						}
						ui.Button(label).Style(touchStyle, s.AlignSelf(s.Start)).Disabled(busy).
							OnClick(func() { remove(path + "?key=" + url.QueryEscape(entry.Source+"+"+entry.ID)) })
					})
				})
			})
		})
	})
}

func (a *app) favoriteButton(detail *searchResult) {
	ctx, stop := context.WithCancel(context.Background())
	ui.OnCleanup(stop)
	saved, busy := ui.NewSignal(false), ui.NewSignal(true)
	problem := ui.NewSignal("")
	a.load(func(ctx context.Context, client *apiClient) func() {
		value, err := client.isFavorite(ctx, detail.Source+"+"+detail.ID)
		return func() {
			busy.Set(false)
			problem.Set(humanError(err))
			saved.Set(value)
		}
	})
	ui.Button(func() string {
		if saved.Get() {
			return "取消收藏"
		}
		return "加入收藏"
	}).Style(touchStyle).Disabled(busy).OnClick(func() {
		remove := saved.Get()
		busy.Set(true)
		problem.Set("")
		request, cancel := context.WithTimeout(ctx, 20*time.Second)
		a.runRequest(request, cancel, func(ctx context.Context, client *apiClient) func() {
			err := client.setFavorite(ctx, detail, remove)
			return func() {
				busy.Set(false)
				problem.Set(humanError(err))
				if err == nil {
					saved.Set(!remove)
				}
			}
		})
	})
	ui.Show(func() bool { return problem.Get() != "" }, func() { ui.Text(problem).Style(dangerStyle) })
}

func (a *app) directPage() {
	address, playing := ui.NewSignal(""), ui.NewSignal("")
	ui.Column().Style(pageStyle).Children(func() {
		a.backButton()
		ui.Text("直链播放").Style(titleStyle)
		ui.TextInput(address).Placeholder("https:// 或 http:// 视频地址").Autocorrect(false).
			Label("视频地址").Style(s.Width(s.Fill), s.MinHeight(48))
		ui.PrimaryButton("播放").Style(primaryStyle).OnClick(func() {
			playing.Set(strings.TrimSpace(address.Get()))
		})
		ui.Dynamic(func() {
			if video := playing.Get(); video != "" {
				a.playVideo(video, 0, func(videoState) {})
			}
		})
	})
}

func (a *app) livePage(source string) {
	selected := ui.NewSignal(liveItem{})
	reload := ui.NewSignal(0)
	ui.Column().Style(pageStyle).Children(func() {
		a.backButton()
		ui.Text("电视直播").Style(titleStyle)
		ui.Dynamic(func() {
			channel := selected.Get()
			if channel.URL == "" {
				return
			}
			ui.Text(channel.Name).Style(s.FontWeight(s.Bold))
			a.playVideo(channel.URL, 0, func(videoState) {})
			ui.Button("返回频道列表").Style(touchStyle).OnClick(func() { selected.Set(liveItem{}) })
		})
		ui.Show(func() bool { return selected.Get().URL == "" }, func() {
			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Dynamic(func() {
						reload.Get()
						listPage(a, func(ctx context.Context, client *apiClient) ([]liveItem, error) {
							return client.liveItems(ctx, source)
						}, func() { reload.Set(reload.Get() + 1) }, func(item liveItem) {
							if source == "" {
								ui.Button(item.Name).Style(touchStyle, s.Width(s.Fill)).OnClick(func() {
									a.router.Push("/live/channels?source=" + url.QueryEscape(item.Key))
								})
								return
							}
							if item.URL != "" {
								ui.Button(strings.TrimSpace(item.Name+"  "+item.Group)).
									Style(touchStyle, s.Width(s.Fill)).OnClick(func() { selected.Set(item) })
							}
						})
					})
				})
			})
		})
	})
}

func plainDescription(desc string) string {
	tokenizer := html.NewTokenizer(strings.NewReader(desc))
	var text strings.Builder
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return strings.TrimSpace(text.String())
		case html.TextToken:
			text.Write(tokenizer.Text())
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := tokenizer.TagName()
			if string(name) == "br" || string(name) == "p" {
				text.WriteByte('\n')
			}
		}
	}
}
