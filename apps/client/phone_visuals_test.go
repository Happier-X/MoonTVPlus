package main

import (
	"net/url"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestPhoneUpcomingAndRatings(t *testing.T) {
	for _, size := range [][2]float32{{320, 700}, {390, 844}} {
		for _, dark := range []bool{false, true} {
			func() {
				a := &app{router: ui.NewRouter("/"), mobileConfig: ui.NewSignal(androidHomeConfig{RateBadgeStyle: "medal"})}
				item := upcomingTitle{Title: longFixture, Rating: 8.7, Date: "2024-02-02", MediaType: "tv", ID: 39}
				tt := ui.NewTester(func() {
					if dark {
						ui.Current().SetTheme(ui.DarkTheme())
					} else {
						ui.Current().SetTheme(ui.LightTheme())
					}
					a.cardActions()
					ui.Column().Style(s.Width(96)).Children(func() { a.upcomingCard(item, "") })
					ui.Box().Style(s.Width(192), s.Height(68)).Children(func() { updateBadge(12) })
					a.phoneLoader()
				}, size[0], size[1])
				defer tt.Close()
				tt.Advance(250 * time.Millisecond)
				if box, ok := tt.Find("8.7"); !ok || box.X < 0 || box.X+box.W > 96 || !tt.HasText("+12") {
					t.Fatal(box, tt.Texts())
				}
				if err := tt.Click(longFixture + " " + item.Date); err != nil {
					t.Fatal(err)
				}
				tt.Advance(100 * time.Millisecond)
				if !tt.HasText("已上映") {
					t.Fatal(tt.Texts())
				}
				tt.Advance(2100 * time.Millisecond)
				if tt.HasText("已上映") {
					t.Fatal("countdown remained")
				}
				pt := ui.Point{X: 40, Y: 65}
				tt.FingerDown(pt)
				tt.Advance(time.Second)
				tt.FingerUp(pt)
				tt.Advance(time.Second)
				if !tt.HasText("预告片") || tt.HasText("立即播放") {
					t.Fatal(tt.Texts())
				}
			}()
		}
	}
}

func TestPhoneTrailerSelection(t *testing.T) {
	item := upcomingTitle{Title: "A & B", MediaType: "tv", ID: 123, Date: "2026-09-30"}
	path, err := url.Parse(item.trailerPath())
	if err != nil || path.Path != "/api/tmdb/videos" || path.Query().Get("type") != "tv" || path.Query().Get("id") != "123" || path.Query().Get("year") != "2026" || path.Query().Get("title") != item.Title {
		t.Fatal(path)
	}
	if releaseMessage("2026-09-30", time.Date(2026, 9, 29, 23, 59, 0, 0, time.UTC)) != "1天后上映" {
		t.Fatal("calendar day")
	}
	items := sortTrailers([]phoneTrailer{
		{Name: "片花", Key: "abc1234_a-c", Site: "YouTube", Type: "Teaser", Official: true},
		{Name: "伪造", Key: "abc&extra=true", Site: "YouTube"},
		{Name: "其他", Key: "abc1234_a-d", Site: "other"},
		{Name: "正式预告", Key: "abc1234_a-e", Site: "YouTube", Type: "Trailer", Official: true},
		{Name: "预告", Key: "abc1234_a-f", Site: "YouTube", Type: "Trailer"},
	})
	if len(items) != 3 || items[0].Name != "正式预告" || items[1].Name != "片花" {
		t.Fatal(items)
	}
	closed := false
	tt := ui.NewTester(func() {
		ui.Column().Style(pageStyle).Children(func() { trailerChoices(items, func() { closed = true }) })
	}, 320, 700)
	defer tt.Close()
	if err := tt.Click("正式预告"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !closed || len(tt.OpenedURLs()) != 1 || tt.OpenedURLs()[0] != "https://www.youtube.com/watch?v=abc1234_a-e" {
		t.Fatal(closed, tt.OpenedURLs())
	}
}

func TestPhoneCommentPage(t *testing.T) {
	var p commentPage
	p.appendPage(commentPage{Comments: []doubanComment{{UserName: longFixture, Content: longFixture, Votes: 9, Rating: 4}}, Total: 23, HasMore: true})
	if !p.HasMore || commentPath("321", len(p.Comments)) != "/api/douban-comments?id=321&start=1&limit=20" {
		t.Fatal(p)
	}
	p.appendPage(commentPage{Comments: []doubanComment{{UserName: "下一条", Rating: 1}}, Total: 23})
	if p.HasMore || len(p.Comments) != 2 || p.Comments[0].UserName != longFixture {
		t.Fatal(p)
	}
	for _, kind := range []string{"grid", "classic", "talisman"} {
		a := &app{mobileConfig: ui.NewSignal(androidHomeConfig{LoadingStyle: kind})}
		tt := ui.NewTester(func() {
			ui.Column().Style(pageStyle).Children(func() {
				a.phoneLoader()
				for _, c := range p.Comments {
					renderComment(c)
				}
			})
		}, 320, 700)
		tt.Advance(200 * time.Millisecond)
		if box, ok := tt.Find("9 有用"); !ok || box.X+box.W > 320 || !tt.HasText("★★★★☆") || !tt.HasText("下一条") {
			t.Fatal(kind, box, tt.Texts())
		}
		tt.Close()
	}
}
