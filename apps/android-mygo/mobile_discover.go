package main

import (
	"context"
	"net/url"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) discover(kind string) {
	format := ""
	genres := []string{"全部", "喜剧", "爱情", "动作", "科幻", "悬疑", "犯罪", "惊悚", "冒险", "音乐", "历史", "奇幻", "恐怖", "战争", "传记", "歌舞", "武侠", "灾难", "西部", "纪录片", "短片"}
	switch kind {
	case "tv":
		format = "电视剧"
		genres = []string{"全部", "喜剧", "爱情", "悬疑", "武侠", "古装", "家庭", "犯罪", "科幻", "恐怖", "历史", "战争", "动作", "冒险", "传记", "剧情", "奇幻", "惊悚", "灾难", "歌舞", "音乐"}
	case "show":
		format = "综艺"
		kind = "tv"
		genres = []string{"全部", "真人秀", "脱口秀", "音乐", "舞蹈", "喜剧", "歌舞", "游戏", "访谈"}
	case "anime":
		format = "电视剧"
		kind = "tv"
		genres = []string{"动画"}
	case "animeMovie":
		kind = "movie"
		genres = []string{"动画"}
	}
	years := []string{"全部"}
	for y := time.Now().Year(); y >= 2010; y-- {
		years = append(years, strconv.Itoa(y))
	}
	for y := 2000; y >= 1920; y -= 10 {
		years = append(years, strconv.Itoa(y)+"年代")
	}
	fields := []struct {
		key, label string
		options    []string
	}{
		{"category", "类型", genres},
		{"region", "地区", []string{"全部", "华语", "欧美", "中国大陆", "中国香港", "中国台湾", "日本", "韩国", "美国", "英国", "法国", "德国", "意大利", "西班牙", "印度", "泰国", "加拿大", "澳大利亚"}},
		{"year", "年代", years},
		{"sort", "排序", []string{"综合排序", "近期热度", "最新上映", "高分优先"}},
	}
	if kind == "tv" {
		fields = append(fields, struct {
			key, label string
			options    []string
		}{"platform", "平台", []string{"全部", "腾讯视频", "爱奇艺", "优酷", "芒果TV", "哔哩哔哩", "Netflix", "HBO", "BBC", "NHK", "CBS", "NBC", "tvN"}})
	}
	selected := map[string]*ui.Signal[string]{}
	ui.Row().Style(rowStyle, s.Wrap(true), s.Gap(6)).Children(func() {
		for _, f := range fields {
			v := ui.NewSignal(f.options[0])
			selected[f.key] = v
			if len(f.options) > 1 {
				ui.Column().Style(s.Gap(2)).Children(func() {
					ui.Text(f.label).Style(mutedStyle, s.FontSize(12))
					ui.Select(v, f.options).Label(f.label).Style(touchStyle)
				})
			}
		}
		ui.Button("重置").Style(touchStyle).OnClick(func() {
			for _, f := range fields {
				selected[f.key].Set(f.options[0])
			}
		})
	})
	ui.Dynamic(func() {
		q := url.Values{"kind": {kind}, "format": {format}, "limit": {"25"}}
		for k, v := range selected {
			value := v.Get()
			if value == "全部" {
				value = "all"
			}
			if k == "sort" {
				value = map[string]string{"综合排序": "T", "近期热度": "U", "最新上映": "R", "高分优先": "S"}[value]
			}
			q.Set(k, value)
		}
		page, reload := ui.NewSignal(0), ui.NewSignal(0)
		ui.Dynamic(func() {
			offset := page.Get()
			reload.Get()
			q.Set("start", strconv.Itoa(offset))
			path := "/api/douban/recommends?" + q.Encode()
			prev := func() {
				if offset > 0 {
					ui.Button("上一页").Style(touchStyle).OnClick(func() { page.Set(offset - 25) })
				}
			}
			prev()
			listPage(a, func(ctx context.Context, c *apiClient) ([]recommendation, error) {
				out, err := requestJSON[struct{ List []recommendation }](ctx, c, path)
				return out.List, err
			}, func() { reload.Set(reload.Peek() + 1) }, func(items []recommendation) {
				mediaGrid(items, a.recommendationCard)
				if len(items) == 25 {
					ui.Button("下一页").Style(touchStyle).OnClick(func() { page.Set(offset + 25) })
				}
			})
		})
	})
}
