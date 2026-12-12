package main

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func categoryStrip(name string, labels []string, selected *ui.Signal[string]) {
	ui.Text(name).Style(mutedStyle, s.FontSize(12))
	ui.Row().Role(ui.RoleScroll).Label(name+"选项").Style(s.Width(s.Fill), s.Overflow(s.ScrollX)).Children(func() {
		ui.Row().Style(s.Shrink(0), s.Padding(2), s.Radius(20), s.Background(s.Palette.Background)).Children(func() {
			for _, label := range labels {
				active := func() bool { return selected.Get() == label }
				button := ui.ButtonBase().Label(name+" "+label).AccessSelected(active).Style(s.Shrink(0), s.Radius(18), s.Height(24), s.Justify(s.Center), s.Padding(0, 8), s.Dynamic(func() s.Attr {
					if active() {
						return s.Of(s.Background(s.Palette.Surface), s.TextColor(s.Palette.Accent))
					}
					return mutedStyle
				})).OnClick(func() { selected.Set(label) }).Children(func() { ui.Text(label).Style(s.FontSize(12), s.SingleLine(true)) })
				ui.Effect(func() {
					if active() {
						button.ScrollIntoView(ui.ScrollIntoViewOptions{})
					}
				})
			}
		})
	})
}

func (a *app) phoneCatalog(category browseCategory, scroll *ui.ScrollState) {
	kind := category.kind
	primary := []string{"全部", "最近热门"}
	title := category.label
	switch kind {
	case "movie":
		primary = []string{"全部", "热门电影", "最新电影", "豆瓣高分", "冷门佳片"}
	case "tv":
		title = "电视剧"
	case "anime":
		primary = []string{"每日放送", "时刻表", "番剧", "剧场版"}
	}
	selection := ui.NewSignal(primary[1])
	if kind == "anime" {
		selection.Set(primary[0])
	}
	day := ui.NewSignal("")
	calendar := func() bool { return selection.Get() == "每日放送" || selection.Get() == "时刻表" }
	ui.Text(title).Role(ui.RoleHeading).Level(1).Style(titleStyle, s.FontSize(24))
	ui.Text(func() string {
		if calendar() {
			return "来自 Bangumi 番组计划的精选内容"
		}
		return "来自豆瓣的精选内容"
	}).Style(mutedStyle, s.FontSize(14))
	region := ui.NewSignal("全部")
	ui.Dynamic(func() {
		pick := selection.Get()
		var filters func() url.Values
		secondary := ui.NewSignal("全部")
		labels := []string{"全部", "国产", "欧美", "日本", "韩国", "动漫", "纪录片"}
		codes := []string{"tv", "tv_domestic", "tv_american", "tv_japanese", "tv_korean", "tv_animation", "tv_documentary"}
		if kind == "show" {
			labels = []string{"全部", "国内", "国外"}
			codes = []string{"show", "show_domestic", "show_foreign"}
		}
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(8), s.Radius(16), s.Background(s.Palette.Surface)).Children(func() {
			categoryStrip("分类", primary, selection)
			switch {
			case calendar():
				categoryStrip("星期", weekLabels, day)
			case pick == "全部" || kind == "anime":
				format := kind
				if pick == "剧场版" {
					format = "animeMovie"
				}
				filters = discoverFilters(format)
			case kind == "movie":
				categoryStrip("地区", []string{"全部", "华语", "欧美", "韩国", "日本"}, region)
			default:
				categoryStrip("类型", labels, secondary)
			}
		})
		if calendar() {
			if day.Peek() == "" {
				a.load(func(ctx context.Context, _ *apiClient) func() {
					weekday, err := calendarWeekday(ctx)
					return func() {
						if day.Peek() == "" {
							if err != nil {
								weekday = time.Now().Weekday()
							}
							day.Set(weekLabels[(int(weekday)+6)%7])
						}
					}
				})
			}
			a.broadcast(pick == "时刻表", day)
			return
		}
		if kind == "anime" {
			day.Set("")
		}
		ui.Dynamic(func() {
			if filters != nil {
				q := filters()
				a.doubanFeed(scroll, func(offset int) string {
					q.Set("start", strconv.Itoa(offset))
					return "/api/douban/recommends?" + q.Encode()
				})
				return
			}
			k, board, code := "tv", kind, codes[0]
			if kind == "movie" {
				k, board, code = "movie", strings.TrimSuffix(pick, "电影"), region.Get()
			} else {
				for i, label := range labels {
					if label == secondary.Get() {
						code = codes[i]
					}
				}
			}
			a.doubanFeed(scroll, func(offset int) string {
				return "/api/douban/categories?" + url.Values{"kind": {k}, "category": {board}, "type": {code}, "start": {strconv.Itoa(offset)}, "limit": {"25"}}.Encode()
			})
		})
	})
}

var weekLabels = []string{"周一", "周二", "周三", "周四", "周五", "周六", "周日"}

type showTimeItem struct {
	Name, Rating string
	NameCN       string `json:"name_cn"`
	AirDate      string `json:"air_date"`
	Weekday      int
	Images       struct{ Large, Common, Medium, Small, Grid string }
}
type showTimeSlot struct {
	Time  string
	Items []showTimeItem
}
type showTimeDay struct {
	EN, CN  string
	Slots   []showTimeSlot
	Unknown []showTimeItem
}
type showTimes struct {
	Days    []showTimeDay
	Unknown []showTimeItem
}

func (data showTimes) day(i int) showTimeDay {
	weekday := time.Weekday((i + 1) % 7).String()[:3]
	for j, d := range data.Days {
		if d.EN != weekday && !(d.EN == "" && j == i) {
			continue
		}
		if d.Unknown == nil {
			for _, item := range data.Unknown {
				if item.Weekday == i {
					d.Unknown = append(d.Unknown, item)
				}
			}
		}
		d.CN = firstNonempty(d.CN, weekLabels[i])
		return d
	}
	return showTimeDay{CN: weekLabels[i]}
}
func (a *app) broadcast(schedule bool, day *ui.Signal[string]) {
	reload := ui.NewSignal(0)
	ui.Dynamic(func() {
		reload.Get()
		var times showTimes
		var days []bangumiDay
		status := ui.NewSignal("加载中…")
		a.load(func(ctx context.Context, c *apiClient) func() {
			var err error
			if schedule {
				times, err = requestJSON[showTimes](ctx, c, "/api/bangumi/schedule")
			} else {
				days, err = requestJSON[[]bangumiDay](ctx, c, "/api/bangumi/calendar")
			}
			return func() {
				if err != nil {
					status.Set("放送信息加载失败")
					return
				}
				status.Set("")
			}
		})
		ui.Dynamic(func() {
			if status.Get() != "" {
				ui.Text(status.Get()).Style(mutedStyle)
				if status.Get() != "加载中…" {
					ui.Button("重新加载").OnClick(func() { reload.Set(reload.Peek() + 1) })
				}
				return
			}
			for i, label := range weekLabels {
				if label != day.Get() {
					continue
				}
				if schedule {
					a.timeLine(times.day(i))
					return
				}
				entries := bangumiRecommendations(days, time.Weekday((i+1)%7))
				if len(entries) == 0 {
					ui.Text(label + "暂无放送安排").Style(mutedStyle)
				}
				mobileGrid(entries, 12, a.recommendationCard)
			}
		})
	})
}

func (a *app) timeLine(d showTimeDay) {
	n := len(d.Unknown)
	for _, slot := range d.Slots {
		n += len(slot.Items)
	}
	if n == 0 {
		ui.Text(d.CN + "暂无放送安排").Style(mutedStyle)
		return
	}
	ui.Text(fmt.Sprintf("%s  %s · 共 %d 部", d.CN, d.EN, n)).Style(s.FontWeight(s.Bold))
	card := func(item showTimeItem) {
		im := item.Images
		year, _, _ := strings.Cut(item.AirDate, "-")
		a.recommendationCard(recommendation{Title: firstNonempty(item.NameCN, item.Name), Year: year, Rate: item.Rating, Poster: firstNonempty(im.Large, im.Common, im.Medium, im.Small, im.Grid)})
	}
	if len(d.Slots) == 0 {
		ui.Text("暂无固定放送时刻").Style(mutedStyle)
	}
	for _, slot := range d.Slots {
		ui.Row().Style(rowStyle, s.Gap(0), s.Align(s.Start)).Children(func() {
			ui.Text(slot.Time).Style(s.Width(72), s.Padding(6, 12, 0, 0), s.FontSize(14), s.TextAlign(s.End), mutedStyle)
			ui.Box().Style(s.Width(24), s.AlignSelf(s.Stretch), s.Align(s.Center), s.Padding(8, 0)).Children(func() {
				ui.Box().Style(s.Position(s.Absolute), s.Left(12), s.Top(0), s.Bottom(0), s.Width(1), s.Background(s.Palette.Border))
				ui.Box().Style(s.Width(10), s.Height(10), s.Radius(5), s.Background(s.Palette.Accent))
			})
			ui.Column().Style(equalCellStyle).Children(func() { homeShelf(slot.Time, 128, slot.Items, card) })
		})
	}
	if len(d.Unknown) > 0 {
		ui.Text(fmt.Sprintf("未知时间 · 共 %d 部", len(d.Unknown))).Style(s.FontWeight(s.Bold))
		ui.Row().Style(rowStyle, s.Wrap(true), s.Gap(12)).Children(func() {
			for _, item := range d.Unknown {
				ui.Column().Style(s.Width(128)).Children(func() { card(item) })
			}
		})
	}
}
