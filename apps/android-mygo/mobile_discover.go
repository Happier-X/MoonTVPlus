package main

import (
	"net/url"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func discoverFilters(kind string) func() url.Values {
	anime := kind == "anime" || kind == "animeMovie"
	format := ""
	genres := []string{"全部", "喜剧", "爱情", "动作", "科幻", "悬疑", "犯罪", "惊悚", "冒险", "音乐", "历史", "奇幻", "恐怖", "战争", "传记", "歌舞", "武侠", "情色", "灾难", "西部", "纪录片", "短片"}
	switch kind {
	case "tv":
		format = "电视剧"
		genres = []string{"全部", "喜剧", "爱情", "悬疑", "武侠", "古装", "家庭", "犯罪", "科幻", "恐怖", "历史", "战争", "动作", "冒险", "传记", "剧情", "奇幻", "惊悚", "灾难", "歌舞", "音乐"}
	case "show":
		format = "综艺"
		kind = "tv"
		genres = []string{"全部", "真人秀", "脱口秀", "音乐", "歌舞"}
	case "anime":
		format = "电视剧"
		kind = "tv"

	case "animeMovie":
		kind = "movie"

	}
	year := time.Now().Year()
	decade := year / 10 * 10
	years := []string{"全部", strconv.Itoa(decade) + "年代"}
	for y := year; y >= decade; y-- {
		years = append(years, strconv.Itoa(y))
	}
	for y := decade - 10; y >= 1960; y -= 10 {
		years = append(years, strconv.Itoa(y)+"年代")
	}
	years = append(years, "更早")
	regions := []string{"全部", "华语", "欧美", "韩国", "日本", "中国大陆", "美国", "中国香港", "中国台湾", "英国", "法国", "德国", "意大利", "西班牙", "印度", "泰国", "俄罗斯", "加拿大", "澳大利亚", "爱尔兰", "瑞典", "巴西", "丹麦"}
	if kind == "tv" {
		regions = []string{"全部", "华语", "欧美", "国外", "韩国", "日本", "中国大陆", "中国香港", "美国", "英国", "泰国", "中国台湾", "意大利", "法国", "德国", "西班牙", "俄罗斯", "瑞典", "巴西", "丹麦", "印度", "加拿大", "爱尔兰", "澳大利亚"}
	}
	key := "category"
	if anime {
		key = "label"
		genres = []string{"全部", "黑色幽默", "历史", "歌舞", "励志", "恶搞", "治愈", "运动", "后宫", "情色", "国漫", "人性", "悬疑", "恋爱", "魔幻", "科幻"}
		if kind == "movie" {
			genres = []string{"全部", "定格动画", "传记", "美国动画", "爱情", "黑色幽默", "歌舞", "儿童", "二次元", "动物", "青春", "历史", "励志", "恶搞", "治愈", "运动", "后宫", "情色", "人性", "悬疑", "恋爱", "魔幻", "科幻"}
		}
	}
	type field struct {
		key, label string
		options    []string
	}
	fields := []field{{key, "类型", genres}, {"region", "地区", regions}, {"year", "年代", years}}
	date := "首映时间"
	if kind == "tv" {
		fields = append(fields, field{"platform", "平台", []string{"全部", "腾讯视频", "爱奇艺", "优酷", "湖南卫视", "Netflix", "HBO", "BBC", "NHK", "CBS", "NBC", "tvN"}})
		if !anime {
			date = "首播时间"
		}
	}
	fields = append(fields, field{"sort", "排序", []string{"综合排序", "近期热度", date, "高分优先"}})
	ui.Text("筛选").Style(mutedStyle, s.FontSize(12))
	selected := map[string]*ui.Signal[string]{}
	ui.Row().Style(rowStyle, s.Overflow(s.ScrollX), s.Gap(4)).Children(func() {
		for _, f := range fields {
			open := ui.NewSignal(false)
			v := ui.NewSignal(f.options[0])
			selected[f.key] = v
			anchor := ui.ButtonBase().Label(f.label).Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(2), s.Shrink(0), s.Padding(2, 6), s.Radius(14), s.Dynamic(func() s.Attr {
				if open.Get() || v.Get() != f.options[0] {
					return s.Background(s.Palette.Background)
				}
				return s.Background(s.Palette.Surface)
			})).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
				ui.Text(func() string {
					if v.Get() == f.options[0] {
						return f.label
					}
					return v.Get()
				}).Style(s.FontSize(12), s.SingleLine(true), s.TextColor(func() s.Color {
					if open.Get() || v.Get() != f.options[0] {
						return s.Palette.Accent
					}
					return s.Palette.Text
				}))
				ui.Icon(func() *ui.SVG {
					if open.Get() {
						return settingsChevronUp
					}
					return settingsChevronDown
				}).Style(s.Width(10), s.Height(10), mutedStyle)
			})
			ui.PopoverBase(anchor, open, func(panel ui.Element) {
				panel.Label(f.label+"筛选项").Style(s.Width(300), s.MaxHeight(260), s.Background(s.Palette.Surface), s.Radius(12), s.Padding(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
					ui.ScrollView().Style(s.Width(s.Fill), s.Shrink(1), s.MinHeight(0)).Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
							mobileGrid(f.options, 4, func(option string) {
								ui.ButtonBase().Label(option).AccessSelected(func() bool { return v.Get() == option }).Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 8), s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start), s.Radius(8), s.Dynamic(func() s.Attr {
									if v.Get() == option {
										return s.Background(s.Palette.Background)
									}
									return s.Background(s.Palette.Surface)
								})).OnClick(func() { v.Set(option); open.Set(false) }).Children(func() {
									ui.Text(option).Style(s.SingleLine(true), s.MaxWidth(s.Fill), s.FontSize(12), s.TextColor(func() s.Color {
										if v.Get() == option {
											return s.Palette.Accent
										}
										return s.Palette.Text
									}))
								})
							})
						})
					})
				})
			}, ui.Placement{EdgeMargin: 16})

		}
		ui.ButtonBase().Label("重置").Style(s.Padding(6), s.Shrink(0)).OnClick(func() {
			for _, f := range fields {
				selected[f.key].Set(f.options[0])
			}
		}).Children(func() {
			ui.Icon(playbackIcon("M4 4v6h6 M4 10a8 8 0 1 1 1 7")).Style(s.Width(14), s.Height(14), mutedStyle)
		})
	})
	return func() url.Values {
		q := url.Values{"kind": {kind}, "format": {format}, "limit": {"25"}, "platform": {"all"}, "label": {"all"}}
		for k, v := range selected {
			value := v.Get()
			if value == "全部" {
				value = "all"
			}
			if k == "sort" {
				value = map[string]string{"综合排序": "T", "近期热度": "U", date: "R", "高分优先": "S"}[value]
			}
			q.Set(k, value)
		}
		if anime {
			q.Set("category", "动画")
		}
		return q
	}
}
