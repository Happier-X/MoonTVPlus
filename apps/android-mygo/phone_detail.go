package main

import (
	"context"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type doubanPerson struct{ Name string }
type doubanInfo struct {
	Rating *struct {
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
