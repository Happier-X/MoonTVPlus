package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
)

// Keep the IDs and the JSON representation compatible with the web layout.
type homeModule struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Order   int    `json:"order"`
}

type homeSection struct {
	id, title, more string
}

var androidHomeSections = []homeSection{
	{"hotMovies", "热门电影", "/browse/movie"},
	{"hotDuanju", "热播短剧", "/shorts"},
	{"bangumiCalendar", "新番放送", "/browse/anime"},
	{"hotTvShows", "热门剧集", "/browse/tv"},
	{"hotVarietyShows", "热门综艺", "/browse/show"},
	{"upcomingContent", "即将上映", ""},
}

func normalizeHomeModules(saved []homeModule) []homeModule {
	order := slices.Clone(saved)
	slices.SortStableFunc(order, func(a, b homeModule) int { return cmp.Compare(a.Order, b.Order) })
	remaining := make(map[string]homeSection, len(androidHomeSections))
	for _, section := range androidHomeSections {
		remaining[section.id] = section
	}
	modules := make([]homeModule, 0, len(androidHomeSections))
	for _, module := range order {
		if section, ok := remaining[module.ID]; ok {
			modules = append(modules, homeModule{section.id, section.title, module.Enabled, len(modules)})
			delete(remaining, module.ID)
		}
	}
	for _, section := range androidHomeSections {
		if _, ok := remaining[section.id]; ok {
			modules = append(modules, homeModule{section.id, section.title, true, len(modules)})
		}
	}
	return modules
}

func decodeHomeModules(raw string) ([]homeModule, bool) {
	var modules []homeModule
	if json.Unmarshal([]byte(raw), &modules) != nil || modules == nil {
		return nil, false
	}
	return normalizeHomeModules(modules), true
}

func visibleHomeSections(modules []homeModule) []homeSection {
	var sections []homeSection
	for _, module := range modules {
		if module.Enabled {
			for _, section := range androidHomeSections {
				if section.id == module.ID {
					sections = append(sections, section)
					break
				}
			}
		}
	}
	return sections
}

func (a *app) androidHomePreferences(status *ui.Signal[string]) {
	save := func(modules []homeModule) {
		saved := a.store.loadSettings()
		saved.HomeModules = modules
		if err := a.store.saveSettings(saved); err != nil {
			status.Set(humanError(err))
			return
		}
		a.homeModules.Set(modules)
		status.Set("已保存本机首页布局")
	}
	ui.Text("首页模块 · 本机布局").Role(ui.RoleHeading).Level(3)
	ui.Dynamic(func() {
		modules := a.homeModules.Get()
		for index, module := range modules {
			ui.Row().Style(rowStyle, s.Wrap(true), s.Gap(4)).Children(func() {
				state := "隐藏"
				if module.Enabled {
					state = "显示"
				}
				ui.Button(module.Name + " · " + state).Style(touchStyle).OnClick(func() {
					next := slices.Clone(modules)
					next[index].Enabled = !module.Enabled
					save(next)
				})
				for _, move := range []struct {
					label string
					step  int
				}{{"上移", -1}, {"下移", 1}} {
					target := index + move.step
					ui.Button(move.label).Label(move.label + module.Name).Style(touchStyle).
						Disabled(target < 0 || target >= len(modules)).OnClick(func() {
						next := slices.Clone(modules)
						next[index], next[target] = next[target], next[index]
						next[index].Order, next[target].Order = index, target
						save(next)
					})
				}
			})
		}
	})
	ui.Button("恢复首页默认布局").Style(touchStyle).OnClick(func() { save(normalizeHomeModules(nil)) })
}

type androidHomeConfig struct {
	SiteName, TMDBImageBaseURL                  string
	CanWatchLive, AdvancedRecommendationEnabled bool
	EnableSourceSearch                          *bool
}

func (a *app) androidHomePage() {
	config := ui.NewSignal(androidHomeConfig{})
	sourceSearch := ui.NewSignal(false)
	tabWidth := func() int { width, _ := a.win.Size(); return max(56, width/5) }
	navWidth := ui.NewSignal(tabWidth())
	ui.OnCleanup(a.win.OnResize(func() { navWidth.Set(tabWidth()) }))
	homeTabStyle := s.Of(s.Shrink(0), s.Dynamic(func() s.Attr { return s.Width(navWidth.Get()) }))
	a.load(func(ctx context.Context, client *apiClient) func() {
		out, err := requestJSON[androidHomeConfig](ctx, client, "/api/server-config")
		return func() {
			if err == nil {
				config.Set(out)
			}
		}
	})
	a.load(func(ctx context.Context, client *apiClient) func() {
		out, err := requestJSON[struct{ Sources []catalogOption }](ctx, client, sourceSearchEndpoint+"/sources")
		return func() {
			sourceSearch.Set(err == nil && slices.ContainsFunc(out.Sources, func(option catalogOption) bool {
				return option.Key != "" && option.Name != ""
			}))
		}
	})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(rowStyle, s.Padding(8, 12), s.Background(s.Palette.Surface), s.Shrink(0)).Children(func() {
			ui.Button("搜索").Style(touchStyle).OnClick(func() { a.notice.Set(""); a.router.Push("/search") })
			ui.Text(func() string { return firstNonempty(config.Get().SiteName, "MoonTVPlus") }).
				Role(ui.RoleHeading).Level(1).Style(brandStyle, s.FontSize(20), s.SingleLine(true), s.TextAlign(s.Center), s.Grow(1), s.MinWidth(0))
			ui.Button("我的").Style(touchStyle).OnClick(func() { a.router.Push("/account") })
		})
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(24)).Children(func() {
				ui.Row().Style(rowStyle, s.Wrap(true), s.Justify(s.End)).Children(func() {
					ui.Button("直链播放").Style(touchStyle).OnClick(func() { a.router.Push("/direct") })
					ui.Show(func() bool {
						enabled := config.Get().EnableSourceSearch
						return sourceSearch.Get() && (enabled == nil || *enabled)
					}, func() {
						ui.Button("源站寻片").Style(touchStyle).OnClick(func() { a.router.Push("/source-search") })
					})
				})
				ui.Show(a.continueWatching, a.continueRow)
				ui.Dynamic(func() {
					for _, section := range visibleHomeSections(a.homeModules.Get()) {
						a.androidHomeSection(section, func() string { return config.Get().TMDBImageBaseURL })
					}
				})
			})
		})
		ui.Row().Role(ui.RoleScroll).Label("首页导航").Style(rowStyle, s.Overflow(s.ScrollX), s.Background(s.Palette.Surface), s.Gap(0), s.Shrink(0)).Children(func() {
			a.browseTabStyled("首页", "/", "M3 11l9-8 9 8v9h-6v-6H9v6H3z", homeTabStyle)
			for _, category := range browseCategories {
				a.browseTabStyled(category.label, category.path(), category.icon, homeTabStyle)
			}
			ui.Show(func() bool { return config.Get().CanWatchLive }, func() {
				a.browseTabStyled("电视直播", "/live", "M3 5h18v14H3z M10 9l5 3-5 3z", homeTabStyle)
			})
			ui.Show(func() bool { return config.Get().AdvancedRecommendationEnabled }, func() {
				a.browseTabStyled("高级推荐", "/advanced", "M12 3l2.8 5.7 6.2 .9-4.5 4.4 1.1 6.2L12 17.3l-5.6 2.9 1.1-6.2L3 9.6l6.2-.9z", homeTabStyle)
			})
		})
	})
}

func (a *app) homeHeading(title, more string) {
	ui.Row().Style(rowStyle, s.Justify(s.SpaceBetween)).Children(func() {
		ui.Text(title).Role(ui.RoleHeading).Level(2).Style(titleStyle, s.Grow(1), s.MinWidth(0))
		if more != "" {
			ui.Button("查看更多 ›").Label("查看更多" + title).Style(touchStyle).OnClick(func() { a.router.Push(more) })
		}
	})
}

func homeShelf[T any](label string, width int, items []T, render func(T)) {
	ui.Row().Role(ui.RoleScroll).Label(label).Style(rowStyle, s.Align(s.Start), s.Overflow(s.ScrollX)).Children(func() {
		for _, item := range items {
			ui.Column().Style(s.Width(width), s.Shrink(0), s.Gap(4)).Children(func() { render(item) })
		}
	})
}

func (a *app) androidHomeSection(section homeSection, tmdbBase func() string) {
	switch section.id {
	case "hotDuanju":
		homeOptional(a, "/api/duanju/recommends", func(items []searchResult) {
			a.homeHeading(section.title, section.more)
			homeShelf(section.title, 96, items, func(item searchResult) {
				meta := firstNonempty(item.SourceName, item.Year)
				if len(item.Episodes) > 1 {
					meta = firstNonempty(item.Year, item.SourceName) + fmt.Sprintf(" · %d 集", len(item.Episodes))
				}
				homeCard(item.Title, meta, item.Poster, 2.0/3.0, func() { a.openDetail(item.Source, item.ID) })
			})
		})
	case "upcomingContent":
		homeOptional(a, "/api/tmdb/upcoming", func(items []upcomingTitle) {
			items = slices.Clone(items)
			slices.SortStableFunc(items, func(a, b upcomingTitle) int {
				return strings.Compare(firstNonempty(a.Date, "9999"), firstNonempty(b.Date, "9999"))
			})
			a.homeHeading(section.title, section.more)
			homeShelf(section.title, 96, items, func(item upcomingTitle) {
				title := firstNonempty(item.Title, item.Name)
				poster := ""
				if strings.HasPrefix(item.Poster, "/") {
					poster = strings.TrimRight(firstNonempty(tmdbBase(), "https://image.tmdb.org"), "/") + "/t/p/w342" + item.Poster
				}
				homeCard(title, homeRating(item.Date, item.Rating), poster, 2.0/3.0, func() { a.searchFromHome(title) })
			})
		})
	default:
		kind := strings.TrimPrefix(section.more, "/browse/")
		a.homeHeading(section.title, section.more)
		reload := ui.NewSignal(0)
		ui.Dynamic(func() {
			reload.Get()
			listPage(a, func(ctx context.Context, client *apiClient) ([]recommendation, error) {
				return client.recommendations(ctx, kind)
			}, func() { reload.Set(reload.Peek() + 1) }, func(items []recommendation) {
				if kind != "anime" {
					items = items[:min(20, len(items))]
				}
				homeShelf(section.title, 96, items, func(item recommendation) {
					meta := item.Year
					if item.Rate != "" {
						meta = strings.TrimSpace(meta + "  ★ " + item.Rate)
					}
					homeCard(item.Title, meta, item.Poster, 2.0/3.0, func() { a.searchFromHome(item.Title) })
				})
			})
		})
	}
}

func homeRating(date string, rating float64) string {
	if rating <= 0 {
		return date
	}
	return strings.TrimSpace(date + fmt.Sprintf("  ★ %.1f", rating))
}

func (a *app) searchFromHome(title string) {
	a.query.Set(title)
	a.router.Push("/search")
	a.searchNow()
}

func homeCard(title, meta, poster string, ratio float64, open func()) {
	ui.ButtonBase().Label(strings.TrimSpace(title+" "+meta)).Style(s.Width(s.Fill), s.Radius(12)).OnClick(open).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.AspectRatio(ratio), s.Radius(12), s.Overflow(s.Clip), s.Background(s.Palette.Border)).Children(func() {
				if isAllowedPlaybackURL(poster) {
					netimage.Image(poster, netimage.Options{MaxSide: 360}).Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(12))
				}
			})
			ui.Text(title).Style(s.FontWeight(s.Bold), s.SingleLine(true))
			if meta != "" {
				ui.Text(meta).Style(mutedStyle, s.FontSize(12), s.SingleLine(true))
			}
		})
	})
}

func (a *app) androidHomeContinueCards(items []libraryEntry) {
	homeShelf("继续观看", 192, items[:min(10, len(items))], func(entry libraryEntry) {
		meta := entry.watchLabel()
		if entry.TotalTime > 0 {
			meta += fmt.Sprintf(" · %.0f%%", 100*entry.watchProgress())
		}
		homeCard(entry.Title, meta, entry.Cover, 3.0/2.0, func() { a.openHistoryEntry(entry) })
		if entry.TotalTime > 0 {
			ui.ProgressBar(entry.watchProgress()).Label("观看进度").Style(s.Width(s.Fill), s.Height(4))
		}
	})
}
