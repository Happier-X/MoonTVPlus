package main

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type phoneTrailer struct {
	Key, Name, Site, Type string
	Official              bool
	Published             string `json:"published_at"`
}

func (u upcomingTitle) trailerPath() string {
	kind := "movie"
	if u.MediaType == "tv" {
		kind = "tv"
	}
	q := url.Values{"title": {firstNonempty(u.Title, u.Name)}, "type": {kind}}
	if u.ID > 0 {
		q.Set("id", strconv.Itoa(u.ID))
	}
	if d, e := time.Parse("2006-01-02", u.Date); e == nil {
		q.Set("year", d.Format("2006"))
	}
	return "/api/tmdb/videos?" + q.Encode()
}

var youtubeKey = regexp.MustCompile("^[A-Za-z0-9_-]{11}$")

func sortTrailers(items []phoneTrailer) []phoneTrailer {
	var out []phoneTrailer
	for _, v := range items {
		if v.Site == "YouTube" && youtubeKey.MatchString(v.Key) {
			out = append(out, v)
		}
	}
	slices.SortStableFunc(out, func(a, b phoneTrailer) int {
		if a.Official != b.Official {
			if a.Official {
				return -1
			}
			return 1
		}
		if (a.Type == "Trailer") != (b.Type == "Trailer") {
			if a.Type == "Trailer" {
				return -1
			}
			return 1
		}
		return strings.Compare(b.Published, a.Published)
	})
	return out
}

func releaseMessage(date string, now time.Time) string {
	d, e := time.Parse("2006-01-02", date)
	if e != nil {
		return "上映日期待定"
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	diff := int(d.Sub(today) / (24 * time.Hour))
	if diff > 0 {
		return fmt.Sprintf("%d天后上映", diff)
	}
	if diff == 0 {
		return "今日上映"
	}
	return "已上映"
}

func (a *app) upcomingCard(item upcomingTitle, poster string) {
	title := firstNonempty(item.Title, item.Name)
	show := ui.NewSignal(false)
	view := ui.Current()
	var stop func()
	ui.OnCleanup(func() {
		if stop != nil {
			stop()
		}
	})
	open := func() {
		if stop != nil {
			stop()
		}
		show.Set(true)
		stop = view.After(2*time.Second, func() { show.Set(false) })
	}
	hold := a.showCard(searchResult{Title: title, Poster: poster, Remarks: item.Date}, false, open, nil, &item)
	ui.Box().Style(s.Width(s.Fill)).Children(func() {
		phoneBadges{rating: strings.TrimPrefix(homeRating("", item.Rating), "★ "), style: a.mobileConfig.Get().RateBadgeStyle}.card(title, item.Date, poster, 2.0/3, -1, open, hold)
		ui.Show(show, func() {
			ui.Text(releaseMessage(item.Date, time.Now())).PassThrough(true).Style(s.Position(s.Absolute), s.Left(2), s.Right(2), s.Top(62), s.TextAlign(s.Center), s.TextColor(videoInk), s.Background(s.RGBA(0, 0, 0, .8)), s.Radius(8), s.Padding(6, 1), s.FontSize(12))
		})
	})
}

func trailerChoices(items []phoneTrailer, close func()) {
	view := ui.Current()
	status := ui.NewSignal("")
	ui.Text(status).Style(dangerStyle)
	for _, v := range items {
		label := firstNonempty(v.Name, "YouTube 预告片")
		meta := strings.Join(compactPlaybackMeta(v.Site, v.Type, v.Published), " · ")
		if v.Official {
			meta = "官方 · " + meta
		}
		ui.ButtonBase().Label(label).Style(s.Width(s.Fill), s.MinHeight(56), s.Padding(6), s.Gap(3)).OnClick(func() {
			view.OpenURLThen("https://www.youtube.com/watch?v="+v.Key, func(err error) {
				if err != nil {
					status.Set("无法打开 YouTube，请检查系统应用")
					return
				}
				close()
			})
		}).Children(func() { ui.Text(label).Style(s.MaxWidth(s.Fill)); ui.Text(meta).Style(mutedStyle) })
	}
}

func (a *app) trailerPicker(item upcomingTitle, close func()) {
	visible := ui.NewSignal(false)
	ui.Button("预告片").Style(touchStyle).OnClick(func() { visible.Set(!visible.Peek()) })
	ui.Show(visible, func() {
		epoch := ui.NewSignal(0)
		ui.Dynamic(func() {
			epoch.Get()
			listPage(a, func(ctx context.Context, c *apiClient) ([]phoneTrailer, error) {
				v, e := requestJSON[struct{ Videos []phoneTrailer }](ctx, c, item.trailerPath())
				return sortTrailers(v.Videos), e
			}, func() { epoch.Set(epoch.Peek() + 1) }, func(items []phoneTrailer) { trailerChoices(items, close) })
		})
	})
}
