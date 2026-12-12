package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"slices"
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
	if runtime.GOOS != "android" && !a.router.InSystemStack() {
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

func (a *app) openPlayback(item searchResult, index int, position int64) {
	a.router.Push(playResultPath(item, index, position))
}

func playResultPath(item searchResult, index int, position int64) string {
	path := playPath(item.Source, item.ID, index, position)
	if item.short {
		path += "&short=1"
	}
	if runtime.GOOS == "android" && item.Source != "directplay" && item.Title != "" {
		path += "&title=" + url.QueryEscape(item.Title) + "&year=" + url.QueryEscape(item.Year)
		if item.DoubanID > 0 {
			path += fmt.Sprintf("&douban=%d", item.DoubanID)
		}
		if index >= 0 && index < len(item.EpisodeTitles) {
			path += "&episodeLabel=" + url.QueryEscape(item.EpisodeTitles[index])
		}
	}
	return path
}

func manualSourcePath(item searchResult, index int, position int64) string {
	path := playResultPath(item, index, position)
	if runtime.GOOS == "android" {
		path += "&manualSource=1"
	}
	return path
}

func (a *app) sourceChoices(detail *searchResult, choose func(searchResult)) {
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
	ui.Text("换源").Style(s.FontWeight(s.Bold))
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, item := range matches {
			ui.Button(item.SourceName).Style(touchStyle).OnClick(func() {
				choose(item)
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

type browseCategory struct {
	kind, label, heading, icon string
}

var browseCategories = []browseCategory{
	{"movie", "电影", "热门电影", "M3 4h18v16H3z M7 4v16 M17 4v16 M3 9h4 M3 15h4 M17 9h4 M17 15h4"},
	{"tv", "剧集", "热门剧集", "M3 5h18v13H3z M8 22h8 M8 1l4 4 4-4"},
	{"anime", "动漫", "今日新番放送", "M3 4l5 4h8l5-4v12l-4 4H7l-4-4z M8 13h1 M15 13h1"},
	{"show", "综艺", "热门综艺", "M12 12Q0 9 5 5Q9 0 12 12Q15 0 19 5Q24 9 12 12Q24 15 19 19Q15 24 12 12Q9 24 5 19Q0 15 12 12Z M12 12L2 22"},
}

func (c browseCategory) path() string { return "/browse/" + c.kind }

func (a *app) browseShell(title string, content func(*ui.ScrollState)) {
	if runtime.GOOS == "windows" {
		a.desktopBrowseShell(func() { content(nil) })
		return
	}
	a.mobileBrowseShell(title, func() {
		scroll := ui.NewScrollState()
		ui.ScrollView().TrackScroll(scroll).Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(12)).Children(func() { content(scroll) })
		})
	})
}

func (a *app) browseTabStyled(label, path, shape string, cell s.Attr) {
	icon := ui.MustParseSVG([]byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="%s" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round" stroke-linecap="round"/></svg>`, shape)))
	color := s.TextColor(func() s.Color {
		if a.router.Path() == path {
			return s.Palette.Accent
		}
		return s.Palette.TextMuted
	})
	ui.ButtonBase().Label(label).AccessSelected(func() bool { return a.router.Path() == path }).
		Style(s.Height(56), cell, s.Hover(s.Background(s.Palette.Border))).
		OnClick(func() {
			if a.router.Path() == path {
				return
			}
			a.router.Replace(path)
		}).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(4)).Children(func() {
			ui.Icon(icon).Style(s.Width(24), s.Height(24), color)
			ui.Text(label).Style(s.FontSize(12), color)
		})
	})
}

func (a *app) desktopBrowseShell(content func()) {
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Width(170), s.Shrink(0), s.Padding(14), s.Gap(6), s.Background(s.Palette.Surface)).Children(func() {
			ui.Text("MoonTVPlus").Style(brandStyle, s.FontSize(22))
			type link struct{ label, path string }
			links := []link{{"首页", "/"}}
			for _, category := range browseCategories {
				links = append(links, link{category.label, category.path()})
			}
			links = append(links, link{"电视直播", "/live"}, link{"收藏", "/favorites"},
				link{"观看历史", "/history"}, link{"我的", "/account"})
			for _, link := range links {
				button := ui.Button(link.label)
				button.Style(s.Width(s.Fill), s.MinHeight(36)).OnClick(func() {
					if a.router.Path() != link.path {
						a.router.Push(link.path)
					}
				})
				button.Style(s.Dynamic(func() s.Attr {
					if a.router.Path() == link.path {
						return s.TextColor(s.Palette.Accent)
					}
					return s.TextColor(s.Palette.Text)
				}))
			}
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
			ui.Row().Style(rowStyle, s.Padding(14), s.Background(s.Palette.Surface)).Children(func() {
				a.backButton()
				ui.Button("搜索影片").Style(s.MinHeight(36)).OnClick(func() {
					a.notice.Set("")
					a.router.Push("/search")
				})
			})
			ui.ScrollView().Style(scrollBodyStyle).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(18), s.Gap(20)).Children(content)
			})
		})
	})
}

func (a *app) homePage() {
	if runtime.GOOS == "android" {
		a.androidHomePage()
		return
	}
	a.browseShell("MoonTVPlus", func(_ *ui.ScrollState) {
		ui.Button("直链播放").Style(touchStyle, s.AlignSelf(s.End)).OnClick(func() { a.router.Push("/direct") })
		ui.Show(a.continueWatching, a.continueRow)
		movie, tv, anime, show := browseCategories[0], browseCategories[1], browseCategories[2], browseCategories[3]
		a.recommendationSection(movie)
		a.homeShorts()
		a.recommendationSection(anime)
		a.recommendationSection(tv)
		a.recommendationSection(show)
		a.homeUpcoming()
	})
}

func (a *app) browsePage(kind string) {
	for _, category := range browseCategories {
		if category.kind == kind {
			a.browseShell(category.label, func(scroll *ui.ScrollState) { a.browseCatalog(category, scroll) })
			return
		}
	}
	ui.Text("分类不存在").Style(mutedStyle)
}

func (a *app) recommendationSection(category browseCategory) {
	reload := ui.NewSignal(0)
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(rowStyle, s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text(category.heading).Style(titleStyle)
			ui.Button("查看更多").Style(touchStyle).OnClick(func() {
				if runtime.GOOS == "android" {
					a.router.Replace(category.path())
				} else {
					a.router.Push(category.path())
				}
			})
		})
		ui.Dynamic(func() {
			reload.Get()
			listPage(a, func(ctx context.Context, client *apiClient) ([]recommendation, error) {
				return client.recommendations(ctx, category.kind)
			}, func() { reload.Set(reload.Get() + 1) }, func(items []recommendation) {
				mediaGrid(items[:min(6, len(items))], a.recommendationCard)
			})
		})
	})
}

func (a *app) continueRow() {
	reload := ui.NewSignal(0)
	result := ui.NewSignal[*pageResult[libraryEntry]](nil)
	ui.Dynamic(func() {
		reload.Get()
		a.historyRevision.Get()
		result.Set(nil)
		a.load(func(ctx context.Context, client *apiClient) func() {
			items, err := readLibrary(ctx, client, playRecordsPath)
			return func() { result.Set(&pageResult[libraryEntry]{items, err}) }
		})
	})
	a.continueSection(result, func() { reload.Set(reload.Get() + 1) })
}

func (a *app) continueSection(result *ui.Signal[*pageResult[libraryEntry]], retry func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(rowStyle, s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text("继续观看").Role(ui.RoleHeading).Level(2).Style(titleStyle, s.Grow(1), s.MinWidth(0))
			ui.Button("观看历史").Style(touchStyle).OnClick(func() { a.router.Push("/history") })
		})
		ui.Dynamic(func() {
			data := result.Get()
			switch {
			case data == nil:
				ui.Text("正在读取观看记录…").Style(mutedStyle)
			case data.err != nil:
				ui.Text("观看记录加载失败 · " + humanError(data.err)).Style(dangerStyle)
				if isSessionFailure(data.err) {
					ui.Button("前往账号").Style(touchStyle, s.AlignSelf(s.Start)).OnClick(func() { a.router.Push("/account") })
				} else {
					ui.Button("重试").Style(touchStyle, s.AlignSelf(s.Start)).OnClick(retry)
				}
			case len(data.items) == 0:
				ui.Text("暂无观看记录").Style(mutedStyle)
			default:
				if runtime.GOOS == "android" {
					a.androidHomeContinueCards(data.items)
				} else {
					a.continueCards(data.items)
				}
			}
		})
	})
}

func (a *app) continueCards(items []libraryEntry) {
	const recentLimit = 10
	ui.Row().Role(ui.RoleScroll).Style(rowStyle, s.Overflow(s.ScrollX), s.Align(s.Start)).Children(func() {
		for _, entry := range items[:min(recentLimit, len(items))] {
			ui.Column().Style(s.Width(180), s.Shrink(0), s.Gap(4)).Children(func() {
				mediaPosterCard(entry.Title, entry.watchLabel(), entry.Cover, 3.0/2.0, func() {
					a.openHistoryEntry(entry)
				})
				if entry.TotalTime > 0 {
					ui.ProgressBar(entry.watchProgress()).Style(s.Width(s.Fill))
				}
			})
		}
	})
}

func (a *app) openHistoryEntry(entry libraryEntry) {
	if entry.Index <= 0 && entry.Source != "directplay" {
		a.openDetail(entry.Source, entry.ID)
		return
	}
	a.openPlayback(searchResult{short: entry.IsShort, Source: entry.Source, ID: entry.ID, Title: entry.Title, Year: entry.Year}, max(0, entry.Index-1), entry.resumeSeconds())
}

func (a *app) homeNav() {
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, link := range []struct{ title, path string }{
			{"我的收藏", "/favorites"}, {"观看历史", "/history"}, {"电视直播", "/live"}, {"直链播放", "/direct"}, {"高级推荐", "/advanced"}, {"短剧", "/shorts"},
		} {
			if runtime.GOOS == "android" && (link.path == "/live" || link.path == "/advanced") {
				continue
			}
			ui.Button(link.title).Style(touchStyle).OnClick(func() { a.router.Push(link.path) })
		}
		if runtime.GOOS == "android" {
			a.mobileExtras(nil)
		}
	})
}

type pageResult[T any] struct {
	items []T
	err   error
}

func listPage[T any](a *app, fetch func(context.Context, *apiClient) ([]T, error), retry func(), render func([]T)) {
	result := ui.NewSignal[*pageResult[T]](nil)
	ui.Dynamic(func() {
		data := result.Get()
		switch {
		case data == nil:
			ui.Row().Style(rowStyle, s.Justify(s.Center), s.Padding(20)).Children(func() { ui.Text("正在加载…").Style(mutedStyle) })
		case data.err != nil:
			ui.Text(humanError(data.err)).Style(dangerStyle)
			ui.Button("重试").Style(touchStyle).OnClick(retry)
		case len(data.items) == 0:
			ui.Text("暂无内容").Style(mutedStyle, s.Padding(20), s.AlignSelf(s.Center))
			ui.Button("刷新").Style(touchStyle, s.AlignSelf(s.Center)).OnClick(retry)
		default:
			render(data.items)
		}
	})
	a.load(func(ctx context.Context, client *apiClient) func() {
		items, err := fetch(ctx, client)
		return func() { result.Set(&pageResult[T]{items, err}) }
	})
}

func (a *app) recommendationCard(item recommendation) {
	meta := item.Year
	if item.Rate != "" {
		meta = strings.TrimSpace(meta + "  ★ " + item.Rate)
	}
	if a.mobileConfig != nil {
		a.ratedCard(item.Title, item.Year, item.Poster, item.Rate)
		return
	}
	posterCard(item.Title, meta, item.Poster, func() {
		a.query.Set(item.Title)
		a.router.Push("/search")
		a.searchNow()
	})
}

func (a *app) browseCatalog(category browseCategory, scroll *ui.ScrollState) {
	if runtime.GOOS == "android" {
		a.phoneCatalog(category, scroll)
		return
	}
	ui.Text(category.label).Style(titleStyle)
	a.browseBoard(category, scroll)
}
func (a *app) browseBoard(category browseCategory, scroll *ui.ScrollState) {
	mode, region := ui.NewSignal(category.heading), ui.NewSignal("全部")
	labels := []string{"全部"}
	regions := []string{category.kind}
	switch category.kind {
	case "anime":
		a.animeCatalog()
		return
	case "movie":
		labels = []string{"全部", "华语", "欧美", "韩国", "日本"}
		regions = labels
		ui.Select(mode, []string{"热门电影", "最新电影", "豆瓣高分", "冷门佳片"}).Label("电影榜单").Style(touchStyle)
	case "tv":
		labels = []string{"全部", "国产", "欧美", "日本", "韩国", "动漫", "纪录片"}
		regions = []string{"tv", "tv_domestic", "tv_american", "tv_japanese", "tv_korean", "tv_animation", "tv_documentary"}
	case "show":
		labels = []string{"全部", "国内", "国外"}
		regions = []string{"show", "show_domestic", "show_foreign"}
	}
	ui.Select(region, labels).Label("分类").Style(touchStyle)
	ui.Dynamic(func() {
		selection := regions[max(0, slices.Index(labels, region.Get()))]
		kind, board := "tv", category.kind
		if category.kind == "movie" {
			kind, board = "movie", strings.TrimSuffix(mode.Get(), "电影")
		}
		if scroll != nil {
			scrollFeed(a, scroll, func(ctx context.Context, c *apiClient, page int) ([]recommendation, bool, error) {
				items, err := c.doubanRecommendations(ctx, kind, board, selection, (page-1)*recommendationPageSize)
				return items, len(items) == recommendationPageSize, err
			}, a.recommendationCard)
			return
		}
		page, reload := ui.NewSignal(0), ui.NewSignal(0)
		ui.Dynamic(func() {
			reload.Get()
			offset := page.Get()
			listPage(a, func(ctx context.Context, client *apiClient) ([]recommendation, error) {
				return client.doubanRecommendations(ctx, kind, board, selection, offset)
			}, func() { reload.Set(reload.Get() + 1) }, func(items []recommendation) {
				mediaGrid(items, a.recommendationCard)
				if len(items) == recommendationPageSize {
					ui.Button("下一页").Style(touchStyle).OnClick(func() { page.Set(offset + recommendationPageSize) })
				}
			})
			if offset > 0 {
				ui.Button("上一页").Style(touchStyle).OnClick(func() { page.Set(offset - recommendationPageSize) })
			}
		})
	})
}

func (a *app) animeCatalog() {
	const today = "今天"
	days := []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六", today}
	day, reload := ui.NewSignal(today), ui.NewSignal(0)
	ui.Text("每日放送").Style(titleStyle)
	ui.Select(day, days).Label("放送日期").Style(touchStyle)
	ui.Dynamic(func() {
		reload.Get()
		selection := day.Get()
		listPage(a, func(ctx context.Context, client *apiClient) ([]recommendation, error) {
			weekday := time.Weekday(slices.Index(days, selection))
			if selection == today {
				var err error
				weekday, err = calendarWeekday(ctx)
				if err != nil {
					return nil, err
				}
			}
			return client.animeSchedule(ctx, weekday)
		}, func() { reload.Set(reload.Get() + 1) }, func(items []recommendation) {
			mediaGrid(items, a.recommendationCard)
		})
	})
}

func (a *app) libraryPage(favorite bool) { a.scopedLibrary(favorite, false) }
func (a *app) scopedLibrary(favorite, special bool) {
	path, title := playRecordsPath, "观看历史"
	if favorite {
		path, title = "/api/favorites", "我的收藏"
	}
	reload := ui.NewSignal(0)
	mutating := ui.NewSignal(false)
	ui.Column().Style(pageStyle).Children(func() {
		a.backButton()
		a.contentTitle(title)
		filter := ui.NewSignal("")
		var positions *ui.Signal[map[string]int]
		if runtime.GOOS == "android" {
			if favorite {
				positions = a.favoriteProgress(special)
			}
			ui.TextInput(filter).Placeholder("搜索片名或来源").Label("筛选"+title).Style(s.Width(s.Fill), s.MinHeight(44))
		}
		ui.Button("刷新").Style(touchStyle, s.AlignSelf(s.Start)).Disabled(mutating).OnClick(func() { reload.Set(reload.Get() + 1) })
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Dynamic(func() {
					reload.Get()
					includeLive := runtime.GOOS == "android" && favorite && a.mobileConfig.Get().CanWatchLive
					if !favorite {
						a.historyRevision.Get()
					}
					listPage(a, func(ctx context.Context, client *apiClient) ([]libraryEntry, error) {
						return readScopedLibrary(ctx, client, path, includeLive && !special, special)
					}, func() { reload.Set(reload.Get() + 1) }, func(entries []libraryEntry) {
						ui.Dynamic(func() {
							q := strings.ToLower(strings.TrimSpace(filter.Get()))
							entries := slices.DeleteFunc(slices.Clone(entries), func(e libraryEntry) bool { return !strings.Contains(strings.ToLower(e.Title+" "+e.SourceName), q) })
							if len(entries) == 0 {
								ui.Text("没有匹配的内容").Style(mutedStyle)
								return
							}
							var controls func(libraryEntry)
							if a.mobileConfig != nil {
								controls = a.libraryManagement(entries, path, title, reload, mutating, q == "")
							} else {
								a.removeLibraryEntries("清空", "确定清空当前列表中的"+title+"？此操作不可恢复。", visibleSelection(entries, nil), path, reload, mutating)
							}
							openEntry := func(entry libraryEntry) {
								if entry.Origin == "live" {
									a.router.Push("/live/channels?" + url.Values{"source": {strings.TrimPrefix(entry.Source, "live_")}, "channel": {strings.TrimPrefix(entry.ID, "live_")}}.Encode())
								} else if favorite {
									a.openDetail(entry.Source, entry.ID)
								} else {
									a.openHistoryEntry(entry)
								}
							}
							if favorite && controls != nil {
								mobileGrid(entries, 8, func(e libraryEntry) {
									a.favoriteCard(e, positions, func() { openEntry(e) }, func(close func()) {
										a.removeLibraryEntries("取消收藏", "确定移除「"+e.Title+"」？", []string{e.Source + "+" + e.ID}, path, reload, mutating, close)
									})
									controls(e)
								})
								return
							}
							for _, entry := range entries {
								ui.Column().Style(sectionStyle).Children(func() {
									meta := entry.SourceName
									if entry.Origin == "live" {
										meta = "直播 · " + meta
									}
									if !favorite {
										meta = entry.watchLabel()
										if entry.SourceName != "" {
											meta = entry.SourceName + " · " + meta
										}
									}
									a.mediaRow(entry.Title, meta, entry.Cover, func() { openEntry(entry) })
									if !favorite && entry.TotalTime > 0 {
										ui.ProgressBar(entry.watchProgress()).Style(s.Width(s.Fill))
									}
									if controls != nil {
										controls(entry)
									} else {
										a.removeLibraryEntries("移除", "确定移除「"+entry.Title+"」？", []string{entry.Source + "+" + entry.ID}, path, reload, mutating)
									}
								})
							}
						})
					})
				})
			})
		})
	})
}

func (a *app) removeLibraryEntries(label, message string, keys []string, path string, reload *ui.Signal[int], busy *ui.Signal[bool], done ...func()) {
	if len(keys) == 0 {
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	ui.OnCleanup(stop)
	problem := ui.NewSignal("")
	confirm := ui.NewSignal(false)
	ui.Button(label).Style(touchStyle, s.AlignSelf(s.End)).Disabled(busy).OnClick(func() { confirm.Set(true) })
	ui.AlertDialog(confirm, label, message,
		ui.AlertButton{Label: "取消"},
		ui.AlertButton{Label: label, Destructive: true, OnClick: func() {
			busy.Set(true)
			problem.Set("")
			client := a.api
			remove := func() error {
				request, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				if client.currentToken() == "" {
					return errSessionExpired
				}
				deletePath := path
				var body any = map[string][]string{"keys": keys}
				if len(keys) == 1 {
					deletePath += "?key=" + url.QueryEscape(keys[0])
					body = nil
				}
				_, err := client.do(request, http.MethodDelete, deletePath, body)
				return err
			}
			history := path == playRecordsPath
			if history {
				remove = client.queueHistoryMutation(remove)
			}
			go func() {
				err := remove()
				a.win.Update(func() {
					if a.api != client {
						return
					}
					busy.Set(false)
					if history && err == nil {
						a.historyRevision.Set(a.historyRevision.Peek() + 1)
					}
					if ctx.Err() != nil {
						return
					}
					if err == nil && len(done) > 0 {
						done[0]()
					}
					if err == nil {
						if !history {
							reload.Set(reload.Get() + 1)
						}
						return
					}
					problem.Set(humanError(err))
				})
			}()
		}})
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
			a.contentTitle("直链播放")
			ui.TextInput(address).Placeholder("https://…").Autocorrect(false).
				Label("视频地址").Style(s.Width(s.Fill), s.MinHeight(48))
			ui.PrimaryButton("播放").Style(primaryStyle).OnClick(func() {
				playing.Set(strings.TrimSpace(address.Get()))
			})
		})
		ui.Dynamic(func() {
			if video := playing.Get(); video != "" {
				a.playVideo(video, false, "直链播放")
			}
		})
	})
}

func (a *app) livePage(source string) {
	selected := ui.NewSignal(liveItem{})
	filter := ui.NewSignal("")
	reload := ui.NewSignal(0)
	ui.Column().Style(pageStyle, a.playPageStyle()).Children(func() {
		ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
			a.backButton()
			if source == "" {
				a.contentTitle("电视直播")
			} else {
				a.contentTitle("频道列表")
			}
		})
		ui.Dynamic(func() {
			channel := selected.Get()
			if channel.URL == "" {
				return
			}
			ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
				ui.Text(channel.Name).Style(s.FontWeight(s.Bold))
			})
			a.playVideo(channel.URL, true, channel.Name)
			stop := func() { selected.Set(liveItem{}) }
			ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
				ui.Button("返回频道列表").Style(touchStyle).OnClick(stop)
			})
		})
		ui.Show(func() bool { return selected.Get().URL == "" }, func() {
			if source != "" {
				ui.TextInput(filter).Placeholder("搜索频道").Label("搜索频道").Style(s.Width(s.Fill), s.MinHeight(48))
			}
			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Dynamic(func() {
						reload.Get()
						listPage(a, func(ctx context.Context, client *apiClient) ([]liveItem, error) {
							return client.liveItems(ctx, source)
						}, func() { reload.Set(reload.Get() + 1) }, func(items []liveItem) {
							ui.Dynamic(func() {
								query := strings.ToLower(strings.TrimSpace(filter.Get()))
								count := 0
								for _, item := range items {
									if source == "" {
										ui.Button(item.Name).Style(touchStyle, s.Width(s.Fill), s.Justify(s.Start)).OnClick(func() {
											a.router.Push("/live/channels?source=" + url.QueryEscape(item.Key))
										})
									} else if item.URL != "" && strings.Contains(strings.ToLower(item.Name+" "+item.Group), query) {
										count++
										ui.Button(strings.TrimSpace(item.Name+"  "+item.Group)).
											Style(touchStyle, s.Width(s.Fill), s.Justify(s.Start)).OnClick(func() { selected.Set(item) })
									}
								}
								if source != "" && count == 0 {
									ui.Text("没有匹配的频道").Style(mutedStyle)
								}
							})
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
