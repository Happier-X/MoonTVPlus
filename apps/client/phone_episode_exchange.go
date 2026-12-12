package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The web client uses two independent localStorage values. Neither key
// belongs to the local-settings-sync endpoint. Only transfer on a user tap.
type webEpisodeRule struct {
	Keyword string `json:"keyword"`
	Type    string `json:"type"`
	Enabled *bool  `json:"enabled"`
}
type webEpisodeFilter struct {
	Rules   []webEpisodeRule `json:"rules"`
	Reverse bool             `json:"reverseMode"`
}
type webCorrection struct {
	Disabled      bool `json:"disabled,omitempty"`
	PreferDanmaku bool `json:"preferDanmaku,omitempty"`
	ID            int  `json:"tmdbId,omitempty"`
	Season        int  `json:"season,omitempty"`
	Start         int  `json:"startEpisode,omitempty"`
}
type webCorrectionEntry struct {
	Data  webCorrection `json:"data"`
	Stamp int64         `json:"ts"`
}

func encodeEpisodeFilter(f episodeFilter) string {
	w := webEpisodeFilter{Rules: make([]webEpisodeRule, 0, len(f.Rules)), Reverse: f.Reverse}
	for _, r := range f.Rules {
		typ := "normal"
		if r.Regex {
			typ = "regex"
		}
		w.Rules = append(w.Rules, webEpisodeRule{r.Keyword, typ, &r.Enabled})
	}
	raw, _ := json.Marshal(w)
	return string(raw)
}
func decodeEpisodeFilter(raw string) (episodeFilter, error) {
	var w webEpisodeFilter
	if len(raw) > 256<<10 || json.Unmarshal([]byte(raw), &w) != nil || w.Rules == nil || len(w.Rules) > 256 {
		return episodeFilter{}, errors.New("需要网页集数屏蔽 JSON，最多 256 条、256 KiB")
	}
	f := episodeFilter{Reverse: w.Reverse}
	for i, r := range w.Rules {
		if strings.TrimSpace(r.Keyword) == "" || len(r.Keyword) > 2048 || r.Enabled == nil || (r.Type != "normal" && r.Type != "regex") {
			return episodeFilter{}, fmt.Errorf("第 %d 条规则格式无效", i+1)
		}
		if r.Type == "regex" {
			if _, err := regexp.Compile(r.Keyword); err != nil {
				return episodeFilter{}, fmt.Errorf("安卓不支持第 %d 条正则，未替换规则", i+1)
			}
		}
		f.Rules = append(f.Rules, episodeRule{r.Keyword, r.Type == "regex", *r.Enabled})
	}
	return f, nil
}
func encodeCorrection(title string, c phoneCorrection) string {
	raw, _ := json.Marshal(map[string]webCorrectionEntry{title: {webCorrection(c), time.Now().UnixMilli()}})
	return string(raw)
}
func decodeCorrection(title, raw string) (phoneCorrection, error) {
	var entries map[string]json.RawMessage
	if title == "" || len(raw) > 512<<10 || json.Unmarshal([]byte(raw), &entries) != nil || entries[title] == nil {
		return phoneCorrection{}, errors.New("没有找到本剧同名的网页矫正记录")
	}
	var e webCorrectionEntry
	if json.Unmarshal(entries[title], &e) != nil || e.Data == (webCorrection{}) || e.Data.ID < 0 || e.Data.ID > 2147483647 || e.Data.Season < 0 || e.Data.Season > 9999 || e.Data.Start < 0 || e.Data.Start > 10000 {
		return phoneCorrection{}, errors.New("本剧矫正记录无效，未改动")
	}
	return phoneCorrection(e.Data), nil
}

func filterTransfer(rules *ui.Signal[[]episodeRule], reverse *ui.Signal[bool], problem *ui.Signal[string]) {
	ui.Text("网页本地键 moontv_episode_filter_config。粘贴只替换草稿，保存后生效。").Style(mutedStyle)
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		ui.Button("复制规则").Style(touchStyle).OnClick(func() {
			mygo.Clipboard.WriteText(encodeEpisodeFilter(episodeFilter{reverse.Peek(), rules.Peek()}))
			problem.Set("已复制屏蔽规则 JSON")
		})
		ui.Button("粘贴规则").Style(touchStyle).OnClick(func() {
			f, err := decodeEpisodeFilter(mygo.Clipboard.ReadText())
			if err != nil {
				problem.Set(err.Error())
				return
			}
			reverse.Set(f.Reverse)
			rules.Set(f.Rules)
			problem.Set(fmt.Sprintf("已载入 %d 条，尚未保存", len(f.Rules)))
		})
	})
}

func correctionTransfer(title string, old phoneCorrection, save func(phoneCorrection), problem *ui.Signal[string]) {
	pending := ui.NewSignal(phoneCorrection{})
	ui.Text("网页本地键 episodeTitleCorrections。仅处理当前片名，复制内容含片名，请勿覆盖其他影片的记录。").Style(mutedStyle)
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		if old != (phoneCorrection{}) {
			ui.Button("复制本剧矫正").Style(touchStyle).OnClick(func() {
				mygo.Clipboard.WriteText(encodeCorrection(title, old))
				pending.Set(phoneCorrection{})
				problem.Set("已复制本剧已保存的矫正 JSON")
			})
		}
		ui.Button("粘贴本剧矫正").Style(touchStyle).OnClick(func() {
			next, err := decodeCorrection(title, mygo.Clipboard.ReadText())
			pending.Set(next)
			if err != nil {
				problem.Set(err.Error())
				return
			}
			problem.Set("")
		})
	})
	ui.Dynamic(func() {
		v := pending.Get()
		if v == (phoneCorrection{}) {
			return
		}
		mode := "自动匹配"
		if v.Disabled {
			mode = "禁用分集名"
		} else if v.PreferDanmaku {
			mode = "弹幕优先"
		}
		fields := []string{title, mode}
		if v.ID > 0 {
			fields = append(fields, fmt.Sprintf("TMDB %d", v.ID))
		}
		if v.Season > 0 {
			fields = append(fields, fmt.Sprintf("第 %d 季", v.Season))
		}
		if v.Start > 0 {
			fields = append(fields, fmt.Sprintf("从第 %d 集开始", v.Start))
		}
		ui.Text(strings.Join(fields, " · ")).Style(mutedStyle)
		ui.Button("确认替换本剧矫正").Style(primaryStyle).OnClick(func() { save(v) })
	})
}
