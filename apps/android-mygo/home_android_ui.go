package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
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
	TVModeEnabled                                                                                    bool
	Version, HomeBackgroundImage, RateBadgeStyle                                                     string
	AIDefaultMessageNoVideo, AIDefaultMessageWithVideo                                               string
	DanmakuAutoLoadDefault                                                                           *bool
	TvboxSubscribeEnabled                                                                            bool
	externalRoomPending                                                                              bool
	EnableComments                                                                                   bool
	SiteName, TMDBImageBaseURL                                                                       string
	CanWatchLive, AdvancedRecommendationEnabled                                                      bool
	EnableSourceSearch                                                                               *bool
	CanWatchWebLive, AIEnabled, AIEnableHomepageEntry, AIEnableVideoCardEntry, AIEnablePlayPageEntry bool
	AnnouncementDisplayMode, Announcement, StorageType, ManageUsersRole                              string
	EnableOfflineDownload, CanManageOfflineDownload                                                  bool
	WatchRoom                                                                                        struct {
		Enabled                       bool
		ServerType, ExternalServerURL string
	}
}

func (a *app) androidHomePage() {
	config := a.mobileConfig
	sourceSearch := ui.NewSignal(false)
	a.load(func(ctx context.Context, client *apiClient) func() {
		out, err := requestJSON[struct{ Sources []catalogOption }](ctx, client, sourceSearchEndpoint+"/sources")
		return func() {
			sourceSearch.Set(err == nil && slices.ContainsFunc(out.Sources, func(option catalogOption) bool {
				return option.Key != "" && option.Name != ""
			}))
		}
	})
	a.mobileBrowseShell("首页", func() {
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12, 8), s.Gap(24)).Children(func() {
				ui.Row().Style(rowStyle, s.Wrap(true), s.Gap(8), s.Justify(s.End)).Children(func() {

					homeAction("直链播放", menuIconPaths["直链播放"], func() { a.router.Push("/direct") })
					ui.Show(func() bool {
						enabled := config.Get().EnableSourceSearch
						return sourceSearch.Get() && (enabled == nil || *enabled)
					}, func() {
						homeAction("源站寻片", "M3 5h18 M3 12h9 M3 19h9 M16 10l6 5-6 5z", func() { a.router.Push("/source-search") })
					})
					a.aiButton(nil, 0)
				})
				ui.Show(a.continueWatching, a.phoneContinue)
				ui.Dynamic(func() {
					for _, section := range visibleHomeSections(a.homeModules.Get()) {
						a.androidHomeSection(section, func() string { return config.Get().TMDBImageBaseURL })
					}
				})
			})
		})

	})
}

func homeAction(label, path string, click func()) {
	size := ui.Current().Size()
	ui.ButtonBase().Label(label).Style(s.Height(36), s.Radius(18), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Dynamic(func() s.Attr {
		if size.Get().Width < 360 {
			return s.Padding(0, 5)
		}
		return s.Padding(0, 14)
	})).OnClick(click).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Height(s.Fill)).Children(func() {
			ui.Icon(playbackIcon(path)).Style(s.Width(16), s.Height(16), mutedStyle)
			ui.Text(label).Style(s.FontSize(14), s.SingleLine(true))
		})
	})
}

func (a *app) homeHeading(title, more string) {
	ui.Row().Style(rowStyle, s.Justify(s.SpaceBetween)).Children(func() {
		ui.Text(title).Role(ui.RoleHeading).Level(2).Style(titleStyle, s.FontSize(18), s.Grow(1), s.MinWidth(0))
		if more != "" {
			ui.ButtonBase().Label("查看更多"+title).Style(s.MinHeight(44), s.Justify(s.Center), s.Padding(0, 10)).OnClick(func() { a.router.Push(more) }).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
					ui.Text("查看更多").Style(mutedStyle, s.FontSize(14))
					ui.Icon(playbackIcon("M9 6l6 6-6 6")).Style(s.Width(16), s.Height(16), mutedStyle)
				})
			})
		}
	})
}

func homeShelf[T any](label string, width int, items []T, render func(T)) {
	ui.Row().Role(ui.RoleScroll).Label(label).Style(rowStyle, s.Gap(8), s.Align(s.Start), s.Overflow(s.ScrollX)).Children(func() {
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
			homeShelf(section.title, 96, items, a.shortCard)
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
				a.ratedCard(title, item.Date, poster, homeRating("", item.Rating))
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
					a.ratedCard(item.Title, item.Year, item.Poster, item.Rate)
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

func homeCard(title, meta, poster string, ratio float64, open func(), hold ...func()) {
	phoneBadges{}.card(title, meta, poster, ratio, -1, open, hold...)
}

type phoneBadges struct {
	source, rating, style, year string
	episodes, current           int
}

func (b phoneBadges) draw() {
	// Keep both badges inside the cover, with a separate line for the subtitle.
	top := ""
	color := s.RGBA(0, 0, 0, .72)
	if b.rating != "" && b.rating != "0" && b.rating != "暂无评分" {
		top = "★ " + b.rating
		color = s.Hex("#be185d")
		if b.style == "flag" || b.style == "medal" {
			n, _ := strconv.ParseFloat(b.rating, 64)
			color = s.Hex("#047857")
			if n >= 8 {
				color = s.Hex("#a16207")
			} else if n > 0 && n < 6.5 {
				color = s.Hex("#475569")
			}
			if b.style == "medal" {
				top = "● " + b.rating
			}
		}
	} else if b.episodes > 1 {
		top = fmt.Sprintf("共%d集", b.episodes)
		if b.current > 0 {
			top = fmt.Sprintf("%d/%d", b.current, b.episodes)
		}
	}
	year := ""
	if b.episodes > 1 && b.year != "" && b.year != "unknown" {
		digits := strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, b.year)
		if digits != "" {
			digits = "0" + digits
			year = digits[len(digits)-2:] + "年"
		}
	}
	for _, badge := range []struct {
		label string
		edge  s.Attr
		bg    s.Color
	}{
		{top, s.Top(4), color}, {year, s.Top(26), s.RGBA(0, 0, 0, .72)}, {b.source, s.Bottom(4), s.RGBA(0, 0, 0, .72)},
	} {
		if badge.label == "" {
			continue
		}
		ui.Row().PassThrough(true).Style(s.Position(s.Absolute), badge.edge, s.Right(4), s.Left(4), s.Justify(s.End)).Children(func() {
			ui.Text(badge.label).PassThrough(true).Style(s.MaxWidth(s.Fill), s.SingleLine(true), s.Radius(7), s.Padding(3, 5), s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(videoInk), s.Background(badge.bg))
		})
	}
}

func (b phoneBadges) card(title, meta, poster string, ratio, progress float64, open func(), hold ...func()) {
	label := strings.TrimSpace(title + " " + meta)
	if b.source != "" {
		label = strings.Join(compactPlaybackMeta(label, b.source), " · ")
	}
	button := ui.ButtonBase().Label(label).Style(s.Width(s.Fill), s.Radius(12)).OnClick(open)
	if len(hold) > 0 {
		button.OnLongPress(hold[0])
	}
	button.Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.AspectRatio(ratio), s.Radius(12), s.Overflow(s.Clip), s.Background(s.Palette.Border)).Children(func() {
				if isAllowedPlaybackURL(poster) {
					netimage.Image(poster, netimage.Options{MaxSide: 360}).Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(12))
				}
				b.draw()
			})
			if progress >= 0 {
				ui.ProgressBar(progress).Label("观看进度").Style(s.Width(s.Fill), s.Height(4))
			}
			ui.Text(title).Style(s.Width(s.Fill), s.FontSize(14), s.TextAlign(s.Center), s.SingleLine(true))
			if meta != "" {
				ui.Text(meta).Style(s.Width(s.Fill), s.TextAlign(s.Center), mutedStyle, s.FontSize(12), s.SingleLine(true))
			}
		})
	})
}

func (a *app) siteAnnouncement() {
	open := ui.NewSignal(false)
	var message, key string
	ui.Watch(a.mobileConfig.Get, func(c, _ androidHomeConfig) {
		if c.Announcement == "" {
			return
		}
		message = plainDescription(c.Announcement)
		key = fmt.Sprintf("%x", sha256.Sum256([]byte(a.api.base+"\x00"+c.Announcement)))
		if message != "" && (c.AnnouncementDisplayMode == "every" || a.store.loadSettings().AnnouncementDigest != key) {
			open.Set(true)
		}
	})
	ui.Dialog(open, func(panel ui.Element) {
		panel.Style(s.Width(s.Percent(90)), s.MaxHeight(s.Percent(75)), s.Gap(12), s.Padding(16)).Children(func() {
			ui.Text("站点公告").Style(titleStyle)
			ui.ScrollView().Style(s.Width(s.Fill), s.MinHeight(0), s.Shrink(1)).Children(func() { ui.Text(message) })
			ui.Button("我知道了").Style(primaryStyle).OnClick(func() {
				p := a.store.loadSettings()
				p.AnnouncementDigest = key
				_ = a.store.saveSettings(p)
				open.Set(false)
			})
		})
	})
}
func (a *app) discoveryCard(title, meta, poster string) {
	a.ratedCard(title, meta, poster, "")
}
func (a *app) ratedCard(title, meta, poster, rating string) {
	open := func() { a.searchFromHome(title) }
	phoneBadges{rating: strings.TrimPrefix(rating, "★ "), style: a.mobileConfig.Get().RateBadgeStyle}.card(title, meta, poster, 2.0/3, -1, open, a.holdCard(searchResult{Title: title, Poster: poster, Remarks: strings.TrimSpace(meta + " " + rating)}, false, open))
}
