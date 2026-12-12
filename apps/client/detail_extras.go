package main

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

func (a *app) detailExtras(detail *searchResult) {
	if detail.DoubanID > 0 {
		id := strconv.FormatInt(detail.DoubanID, 10)
		if a.mobileConfig != nil {
			a.doubanInfo(id)
		} else {
			a.optionalDetail("豆瓣短评", func(ctx context.Context, client *apiClient) ([]string, error) {
				config, err := requestJSON[struct{ EnableComments bool }](ctx, client, "/api/server-config")
				if err != nil || !config.EnableComments {
					return nil, err
				}
				result, err := requestJSON[struct {
					Comments []struct{ UserName, Content string }
				}](ctx, client, "/api/douban-comments?id="+id+"&start=0&limit=8")
				var lines []string
				for _, item := range result.Comments {
					if content := plainDescription(item.Content); content != "" {
						lines = append(lines, strings.TrimSpace(item.UserName+"  "+content))
					}
				}
				return lines, err
			}, nil)
		}
		a.optionalDetail("相关推荐", func(ctx context.Context, client *apiClient) ([]string, error) {
			result, err := requestJSON[struct{ Recommendations []struct{ Title string } }](ctx, client, "/api/douban-recommendations?id="+id)
			var titles []string
			for _, item := range result.Recommendations {
				if item.Title != "" {
					titles = append(titles, item.Title)
				}
			}
			return titles, err
		}, func(title string) {
			a.query.Set(title)
			a.router.Push("/search")
			a.searchNow()
		})
	}
	if a.mobileConfig != nil {
		a.tmdbSheet(detail, func(i int) { a.openPlayback(*detail, i, 0) })
		return
	}
	a.optionalDetail("TMDB 补充资料", func(ctx context.Context, client *apiClient) ([]string, error) {
		return client.tmdbDetail(ctx, detail)
	}, nil)
}

func (a *app) optionalDetail(label string, fetch func(context.Context, *apiClient) ([]string, error), open func(string)) {
	expanded := ui.NewSignal(false)
	ui.Button(label).Style(touchStyle).OnClick(func() { expanded.Set(!expanded.Get()) })
	ui.Show(expanded, func() {
		lines := ui.NewSignalFunc[[]string](nil, nil)
		status := ui.NewSignal("正在加载…")
		ui.Text(status).Style(mutedStyle)
		ui.Dynamic(func() {
			for _, line := range lines.Get() {
				if open == nil {
					ui.Text(line)
				} else {
					ui.Button(line).Style(touchStyle).OnClick(func() { open(line) })
				}
			}
		})
		a.load(func(ctx context.Context, client *apiClient) func() {
			data, err := fetch(ctx, client)
			return func() {
				if err != nil {
					status.Set(humanError(err))
					return
				}
				if len(data) == 0 {
					status.Set("当前站点没有可用资料")
					return
				}
				status.Set("")
				lines.Set(data)
			}
		})
	})
}

func (c *apiClient) tmdbDetail(ctx context.Context, detail *searchResult) ([]string, error) {
	result, err := requestJSON[struct {
		Results []struct {
			ID           int
			MediaType    string `json:"media_type"`
			Title, Name  string
			ReleaseDate  string `json:"release_date"`
			FirstAirDate string `json:"first_air_date"`
		}
	}](ctx, c, "/api/tmdb/search?query="+url.QueryEscape(detail.Title))
	if err != nil {
		return nil, err
	}
	bestID, bestType, bestScore := 0, "", 0
	for _, item := range result.Results {
		if item.ID <= 0 || (item.MediaType != "movie" && item.MediaType != "tv") {
			continue
		}
		title, date := item.Title, item.ReleaseDate
		if item.MediaType == "tv" {
			title, date = item.Name, item.FirstAirDate
		}
		if !strings.EqualFold(title, detail.Title) {
			continue
		}
		score := 1
		if detail.Year != "" && strings.HasPrefix(date, detail.Year) {
			score++
		}
		if score > bestScore {
			bestID, bestType, bestScore = item.ID, item.MediaType, score
		}
	}
	if bestID == 0 {
		return nil, nil
	}
	item, err := requestJSON[struct {
		Overview     string
		Runtime      int
		ReleaseDate  string  `json:"release_date"`
		FirstAirDate string  `json:"first_air_date"`
		VoteAverage  float64 `json:"vote_average"`
	}](ctx, c, fmt.Sprintf("/api/tmdb/detail?id=%d&type=%s", bestID, bestType))
	if err != nil {
		return nil, err
	}
	var lines []string
	if item.VoteAverage > 0 {
		lines = append(lines, fmt.Sprintf("TMDB %.1f", item.VoteAverage))
	}
	date := item.ReleaseDate
	if date == "" {
		date = item.FirstAirDate
	}
	if date != "" {
		lines = append(lines, date)
	}
	if item.Runtime > 0 {
		lines = append(lines, fmt.Sprintf("%d 分钟", item.Runtime))
	}
	if item.Overview != "" {
		lines = append(lines, item.Overview)
	}
	return lines, nil
}
