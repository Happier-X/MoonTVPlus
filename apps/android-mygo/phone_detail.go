package main

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

type doubanPerson struct{ Name string }
type doubanInfo struct {
	Original     string `json:"original_title"`
	EpisodeCount int    `json:"episodes_count"`
	EpisodeInfo  string `json:"episodes_info"`
	Rating       *struct {
		Value float64
		Count int
	}
	Subtitle                                              string `json:"card_subtitle"`
	Aka, Pubdate, Genres, Countries, Languages, Durations []string
	Directors, Actors                                     []doubanPerson
	Intro                                                 string
}

func (v doubanInfo) lines() []string {
	var lines []string
	if v.Rating != nil && v.Rating.Count > 0 {
		lines = append(lines, fmt.Sprintf("豆瓣 %.1f · %d 人评价", v.Rating.Value, v.Rating.Count))
	}
	if v.Subtitle != "" {
		lines = append(lines, v.Subtitle)
	}
	add := func(label string, values []string) {
		if len(values) > 0 {
			lines = append(lines, label+" · "+strings.Join(values, " / "))
		}
	}
	if v.Original != "" {
		add("原名", []string{v.Original})
	}
	if v.EpisodeCount > 0 {
		lines = append(lines, fmt.Sprintf("共 %d 集", v.EpisodeCount))
	}
	if v.EpisodeInfo != "" {
		lines = append(lines, v.EpisodeInfo)
	}
	add("别名", v.Aka)
	add("上映", v.Pubdate)
	add("类型", v.Genres)
	add("地区", v.Countries)
	add("语言", v.Languages)
	add("片长", v.Durations)
	names := func(people []doubanPerson) []string {
		var result []string
		for _, person := range people {
			if person.Name != "" {
				result = append(result, person.Name)
			}
		}
		return result
	}
	add("导演", names(v.Directors))
	add("演员", names(v.Actors))
	if v.Intro != "" {
		lines = append(lines, plainDescription(v.Intro))
	}
	return lines
}

type doubanComment struct {
	UserName, Time, Content string
	Rating                  int
}
type commentPage struct {
	Comments []doubanComment
	HasMore  bool
	Total    int
}

func (a *app) doubanInfo(id string) {
	a.optionalDetail("豆瓣资料", func(ctx context.Context, c *apiClient) ([]string, error) {
		v, err := requestJSON[doubanInfo](ctx, c, "/api/douban/detail?id="+id)
		return v.lines(), err
	}, nil)
	ui.Show(func() bool { return a.mobileConfig.Get().EnableComments }, func() {
		open := ui.NewSignal(false)
		ui.Button("豆瓣短评").Style(touchStyle).OnClick(func() { open.Set(!open.Peek()) })
		ui.Show(open, func() {
			offset := ui.NewSignal(0)
			reload := ui.NewSignal(0)
			ui.Dynamic(func() {
				start := offset.Get()
				reload.Get()
				listPage(a, func(ctx context.Context, c *apiClient) ([]commentPage, error) {
					out, err := requestJSON[commentPage](ctx, c, fmt.Sprintf("/api/douban-comments?id=%s&start=%d&limit=10", id, start))
					return []commentPage{out}, err
				}, func() { reload.Set(reload.Peek() + 1) }, func(pages []commentPage) {
					page := pages[0]
					if len(page.Comments) == 0 {
						ui.Text("暂无短评").Style(mutedStyle)
					}
					for _, v := range page.Comments {
						ui.Column().Style(sectionStyle).Children(func() {
							stars := strings.Repeat("★", min(5, max(0, v.Rating)))
							ui.Text(strings.Join(compactPlaybackMeta(v.UserName, v.Time, stars), " · ")).Style(mutedStyle)
							ui.Text(plainDescription(v.Content))
						})
					}
					ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
						if start > 0 {
							ui.Button("上一页").Style(touchStyle).OnClick(func() { offset.Set(max(0, start-10)) })
						}
						if page.Total > 0 {
							ui.Text(fmt.Sprintf("共 %d 条", page.Total)).Style(mutedStyle)
						}
						if page.HasMore && len(page.Comments) > 0 {
							ui.Button("下一页").Style(touchStyle).OnClick(func() { offset.Set(start + len(page.Comments)) })
						}
					})
				})
			})
		})
	})
}

var phoneSeasonPattern = regexp.MustCompile(`(?i)(?:第\s*([0-9]+)\s*[季部]|season\s*([0-9]+)|\bS([0-9]+)\b)`)

func phoneSeason(title string) int {
	match := phoneSeasonPattern.FindStringSubmatch(title)
	for i := 1; i < len(match); i++ {
		if n, err := strconv.Atoi(match[i]); err == nil && n > 0 {
			return n
		}
	}
	return 1
}

type phoneTMDB struct {
	Backdrop                                                        string
	TMDBID, MediaType, Title, Poster, Rating, ReleaseDate, Overview string
	Genres                                                          []struct{ Name string }
}

type phoneEpisode struct {
	Number int `json:"episode_number"`
	Name   string
}

func (c *apiClient) phoneSeasonEpisodes(ctx context.Context, id, season, count int) ([]phoneEpisode, error) {
	out, err := requestJSON[struct{ Episodes []phoneEpisode }](ctx, c, fmt.Sprintf("/api/tmdb/episodes?id=%d&season=%d", id, season))
	if err != nil {
		return nil, err
	}
	names := map[int]string{}
	for _, ep := range out.Episodes {
		if ep.Number > 0 && ep.Number <= count && strings.TrimSpace(ep.Name) != "" {
			names[ep.Number] = strings.TrimSpace(ep.Name)
		}
	}
	var items []phoneEpisode
	for n := 1; n <= count; n++ {
		if name := names[n]; name != "" {
			items = append(items, phoneEpisode{Number: n, Name: name})
		}
	}
	return items, nil
}

func (a *app) tmdbSheet(d *searchResult, selectEpisode func(int)) {
	if d.Title == "" || d.short || d.live || d.Source == "directplay" {
		return
	}
	open := ui.NewSignal(false)
	ui.Button("TMDB 补充资料").Style(touchStyle).OnClick(func() { open.Set(true) })
	mobile.Sheet(open, mobile.SheetOptions{Label: "TMDB 补充资料", Detents: []float32{.84, .95}}, func() {
		reload := ui.NewSignal(0)
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
				ui.Text("TMDB · " + d.Title).Style(titleStyle)
				ui.Dynamic(func() {
					reload.Get()
					listPage(a, func(ctx context.Context, c *apiClient) ([]phoneTMDB, error) {
						info, err := requestJSON[phoneTMDB](ctx, c, "/api/tmdb-details?title="+url.QueryEscape(d.Title))
						if err != nil || info.TMDBID == "" {
							return nil, err
						}
						return []phoneTMDB{info}, nil
					}, func() { reload.Set(reload.Peek() + 1) }, func(items []phoneTMDB) {
						info := items[0]
						meta := compactPlaybackMeta(info.ReleaseDate, info.Rating)
						for _, g := range info.Genres {
							if g.Name != "" {
								meta = append(meta, g.Name)
							}
						}
						a.mediaRow(info.Title, strings.Join(meta, " · "), info.Poster, nil)
						if raw, ok := strings.CutPrefix(info.TMDBID, "movie:"); ok && info.MediaType == "movie" {
							if id, err := strconv.Atoi(raw); err == nil && id > 0 {
								duration := ui.NewSignal(0)
								a.load(func(ctx context.Context, c *apiClient) func() {
									meta, _ := requestJSON[struct{ Runtime int }](ctx, c, fmt.Sprintf("/api/tmdb/detail?id=%d&type=movie", id))
									return func() { duration.Set(meta.Runtime) }
								})
								ui.Show(func() bool { return duration.Get() > 0 }, func() { ui.Text(fmt.Sprintf("%d 分钟", duration.Peek())).Style(mutedStyle) })
							}
						}
						if info.Overview != "" {
							ui.Text(plainDescription(info.Overview))
						}
						raw, tv := strings.CutPrefix(info.TMDBID, "tv:")
						id, err := strconv.Atoi(raw)
						if !tv || err != nil || id <= 0 || info.MediaType != "tv" || len(d.Episodes) == 0 || selectEpisode == nil {
							return
						}
						season := ui.NewSignal(phoneSeason(d.Title))
						input := ui.NewSignal(strconv.Itoa(season.Peek()))
						retry := ui.NewSignal(0)
						ui.Row().Style(rowStyle).Children(func() {
							ui.Text("季度")
							ui.TextInput(input).Label("季度").Style(equalCellStyle, s.MinHeight(44))
							ui.Button("查看分集").Style(touchStyle).Disabled(func() bool { return atoi(input.Get()) < 1 }).OnClick(func() { season.Set(atoi(input.Peek())) })
						})
						ui.Dynamic(func() {
							n := season.Get()
							retry.Get()
							ui.Text(fmt.Sprintf("第 %d 季 · 按当前片源集号播放，请核对季度", n)).Style(mutedStyle)
							listPage(a, func(ctx context.Context, c *apiClient) ([]phoneEpisode, error) {
								return c.phoneSeasonEpisodes(ctx, id, n, len(d.Episodes))
							}, func() { retry.Set(retry.Peek() + 1) }, func(eps []phoneEpisode) {
								for _, ep := range eps {
									ui.Button(fmt.Sprintf("第 %d 集 · %s", ep.Number, ep.Name)).Style(touchStyle, s.Width(s.Fill)).OnClick(func() { open.Set(false); selectEpisode(ep.Number - 1) })
								}
							})
						})
					})
				})
			})
		})
	})
}
