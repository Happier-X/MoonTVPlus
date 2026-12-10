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
	if detail.Year == "" || detail.Year == "unknown" {
		return
	}
	var matches []searchResult
	for _, item := range a.results.Get() {
		if item.Source != detail.Source && item.Year == detail.Year && item.Title == detail.Title {
			matches = append(matches, item)
		}
	}
	if len(matches) == 0 {
		return
	}
	ui.Text("其他片源").Style(s.FontWeight(s.Bold))
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, item := range matches {
			ui.Button(item.SourceName).Style(touchStyle).OnClick(func() {
				a.router.Replace(detailPath(item.Source, item.ID))
			})
		}
	})
}

func (a *app) mediaRow(title, meta, poster string, open func()) {
	card := ui.Row().Style(rowStyle, s.Padding(8), s.Radius(16), s.Background(s.Palette.Surface))
	if open != nil {
		card.Role(ui.RoleButton).OnClick(open)
	}
	card.Children(func() {
		coverStyle := s.Of(s.Width(64), s.Height(96), s.Radius(16), s.Shrink(0))
		if isAllowedPlaybackURL(poster) {
			ui.Box().Style(coverStyle, s.Background(s.Palette.Border)).Children(func() {
				netimage.Image(poster, netimage.Options{MaxSide: 300}).Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(16))
			})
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
	reload := ui.NewSignal(0)
	ui.Column().Style(pageStyle, s.PaddingBottom(0)).Children(func() {
		ui.Row().Style(rowStyle, s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text("MoonTVPlus").Style(brandStyle, s.FontSize(24), s.Shrink(1))
			ui.Button("搜索").Style(touchStyle).OnClick(func() {
				a.notice.Set("")
				a.router.Push("/search")
			})
		})
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
				ui.Show(a.continueWatching, func() { a.continueRow(kind) })
				ui.Dynamic(func() {
					current := kind.Get()
					reload.Get()
					titles := map[string]string{"movie": "热门电影", "tv": "热门剧集", "anime": "今日新番放送", "show": "热门综艺"}
					ui.Text(titles[current]).Style(titleStyle)
					a.recommendationList(current, func() { reload.Set(reload.Get() + 1) })
				})
			})
		})
		ui.Row().Style(rowStyle, s.Background(s.Palette.Surface), s.MinHeight(56), s.Gap(2)).Children(func() {
			for _, tab := range []struct{ key, label, path string }{
				{"movie", "首页", "M3 11l9-8 9 8v9h-6v-6H9v6H3z"},
				{"tv", "剧集", "M3 5h18v13H3z M8 22h8 M8 1l4 4 4-4"},
				{"anime", "动漫", "M12 2l2.6 6.7 7.4.6-5.7 4.5 1.8 7.2-6.1-4-6.1 4 1.8-7.2L2 9.3l7.4-.6z"},
				{"show", "综艺", "M3 8h18v12H3z M3 8l17-5 M6 7l2 3 M13 5l2 3"},
				{"account", "我的", "M16 7a4 4 0 1 0-8 0 4 4 0 0 0 8 0z M4 21v-2a6 6 0 0 1 6-6h4a6 6 0 0 1 6 6v2"},
			} {
				icon := ui.MustParseSVG([]byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="%s" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round" stroke-linecap="round"/></svg>`, tab.path)))
				color := s.TextColor(func() s.Color {
					if kind.Get() == tab.key {
						return s.Palette.Accent
					}
					return s.Palette.TextMuted
				})
				ui.ButtonBase().Label(tab.label).
					Style(s.MinHeight(56), s.MinWidth(0), s.Basis(0), s.Grow(1), s.Radius(8),
						s.Hover(s.Background(s.Palette.Border)), s.Pressed(s.Background(s.Palette.Border))).
					OnClick(func() {
						if tab.key == "account" {
							a.router.Push("/account")
							return
						}
						kind.Set(tab.key)
					}).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(4)).Children(func() {
						ui.Icon(icon).Style(s.Width(24), s.Height(24), color)
						ui.Text(tab.label).Style(s.FontSize(12), color)
					})
				})
			}
		})
	})
}

func (a *app) continueRow(kind *ui.Signal[string]) {
	entries := ui.NewSignalFunc[[]libraryEntry](nil, nil)
	ui.Dynamic(func() {
		a.historyRevision.Get()
		a.load(func(ctx context.Context, client *apiClient) func() {
			values, err := readLibrary(ctx, client, "/api/playrecords")
			return func() {
				if err == nil {
					entries.Set(values[:min(len(values), 3)])
				}
			}
		})
	})
	ui.Dynamic(func() {
		items := entries.Get()
		if kind.Get() != "movie" || len(items) == 0 {
			return
		}
		ui.Text("继续观看").Style(titleStyle)
		for _, entry := range items {
			a.mediaRow(entry.Title, fmt.Sprintf("第 %d 集 · %s", entry.Index, clock(entry.PlayTime*1000)), entry.Cover, func() {
				a.openPlayback(entry.Source, entry.ID, max(0, entry.Index-1), entry.PlayTime)
			})
			if entry.TotalTime > 0 {
				ui.ProgressBar(min(1, float64(entry.PlayTime)/float64(entry.TotalTime))).Style(s.Width(s.Fill))
			}
		}
	})
}

func (a *app) homeNav() {
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, link := range []struct{ title, path string }{
			{"收藏", "/favorites"}, {"观看历史", "/history"}, {"电视直播", "/live"}, {"直链播放", "/direct"}, {"高级推荐", "/advanced"}, {"短剧", "/shorts"},
		} {
			ui.Button(link.title).Style(touchStyle).OnClick(func() { a.router.Push(link.path) })
		}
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
	ui.Column().Style(pageStyle).Children(func() {
		a.backButton()
		ui.Text(title).Style(titleStyle)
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
						a.removeLibraryEntry(entry, path, reload)
					})
				})
			})
		})
	})
}

func (a *app) removeLibraryEntry(entry libraryEntry, path string, reload *ui.Signal[int]) {
	ctx, stop := context.WithCancel(context.Background())
	ui.OnCleanup(stop)
	busy, problem := ui.NewSignal(false), ui.NewSignal("")
	ui.Button("移除").Style(touchStyle, s.AlignSelf(s.End)).Disabled(busy).OnClick(func() {
		busy.Set(true)
		request, cancel := context.WithTimeout(ctx, 15*time.Second)
		client := a.api
		remove := func() error {
			_, err := client.do(request, http.MethodDelete, path+"?key="+url.QueryEscape(entry.Source+"+"+entry.ID), nil)
			return err
		}
		history := path == "/api/playrecords"
		if history {
			remove = client.queueHistoryMutation(remove)
		}
		a.runRequest(request, cancel, func(context.Context, *apiClient) func() {
			err := remove()
			return func() {
				busy.Set(false)
				if err == nil {
					if history {
						a.historyRevision.Set(a.historyRevision.Get() + 1)
					}
					reload.Set(reload.Get() + 1)
					return
				}
				problem.Set(humanError(err))
			}
		})
	})
	ui.Show(func() bool { return problem.Get() != "" }, func() { ui.Text(problem).Style(dangerStyle) })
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
	ui.Column().Style(pageStyle, a.playPageStyle()).Children(func() {
		ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
			a.backButton()
			ui.Text("直链播放").Style(titleStyle)
			ui.TextInput(address).Placeholder("https://…").Autocorrect(false).
				Label("视频地址").Style(s.Width(s.Fill), s.MinHeight(48))
			ui.PrimaryButton("播放").Style(primaryStyle).OnClick(func() {
				playing.Set(strings.TrimSpace(address.Get()))
			})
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
	ui.Column().Style(pageStyle, a.playPageStyle()).Children(func() {
		ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
			a.backButton()
			ui.Text("电视直播").Style(titleStyle)
		})
		ui.Dynamic(func() {
			channel := selected.Get()
			if channel.URL == "" {
				return
			}
			ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
				ui.Text(channel.Name).Style(s.FontWeight(s.Bold))
			})
			a.playVideo(channel.URL, 0, func(videoState) {})
			ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
				ui.Button("返回频道列表").Style(touchStyle).OnClick(func() { selected.Set(liveItem{}) })
			})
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
