package main

import (
	"context"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func homeOptional[T any](a *app, endpoint string, show func([]T)) {
	items := ui.NewSignalFunc[[]T](nil, nil)
	a.load(func(ctx context.Context, client *apiClient) func() {
		result, err := requestJSON[struct {
			Code int
			Data []T
		}](ctx, client, endpoint)
		return func() {
			if err == nil && result.Code == 200 {
				items.Set(result.Data)
			}
		}
	})
	ui.Dynamic(func() {
		if values := items.Get(); len(values) > 0 {
			show(values)
		}
	})
}

func (a *app) homeShorts() {
	homeOptional(a, "/api/duanju/recommends", func(items []searchResult) {
		ui.Row().Style(rowStyle, s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text("热播短剧").Style(titleStyle)
			ui.Button("查看更多").Style(touchStyle).OnClick(func() { a.router.Push("/shorts") })
		})
		mediaGrid(items[:min(6, len(items))], a.resultCard)
	})
}

type upcomingTitle struct {
	ID        int
	MediaType string  `json:"media_type"`
	Rating    float64 `json:"vote_average"`
	Title     string
	Name      string
	Date      string `json:"release_date"`
	Poster    string `json:"poster_path"`
}

func (a *app) homeUpcoming() {
	homeOptional(a, "/api/tmdb/upcoming", func(items []upcomingTitle) {
		items = slices.Clone(items)
		slices.SortStableFunc(items, func(a, b upcomingTitle) int {
			return strings.Compare(firstNonempty(a.Date, "9999"), firstNonempty(b.Date, "9999"))
		})
		ui.Text("即将上映").Style(titleStyle)
		mediaGrid(items[:min(6, len(items))], func(item upcomingTitle) {
			poster := ""
			if strings.HasPrefix(item.Poster, "/") {
				poster = "https://image.tmdb.org/t/p/w342" + item.Poster
			}
			a.recommendationCard(recommendation{Title: firstNonempty(item.Title, item.Name), Poster: poster, Year: item.Date})
		})
	})
}
