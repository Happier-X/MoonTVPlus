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

const previewVersion = "0.2.3"
const previewBuild = 203
const previewPackage = "com.moontvplus.mygo.preview"

var playbackRates = []float64{1, 1.25, 1.5, 2, 0.75}

func (p settings) speedIndex() int {
	if p.PlaybackSpeed < 0 || p.PlaybackSpeed >= len(playbackRates) {
		return 0
	}
	return p.PlaybackSpeed
}
func (p settings) seekSeconds() int64 {
	if p.SeekSeconds < 5 || p.SeekSeconds > 60 {
		return 10
	}
	return p.SeekSeconds
}

func (a *app) playbackPreferences() {
	ui.Text("播放").Style(titleStyle)
	problem := ui.NewSignal("")
	save := func() {
		problem.Set(humanError(a.store.saveSettings(a.prefs)))
	}
	speed := ui.NewSignal(a.prefs.speedIndex())
	ui.Button(func() string { return fmt.Sprintf("默认倍速 · %g×", playbackRates[speed.Get()]) }).Style(touchStyle).OnClick(func() {
		next := (speed.Get() + 1) % len(playbackRates)
		speed.Set(next)
		a.prefs.PlaybackSpeed = next
		save()
	})
	jump := ui.NewSignal(a.prefs.seekSeconds())
	ui.Button(func() string { return fmt.Sprintf("快进快退 · %d 秒", jump.Get()) }).Style(touchStyle).OnClick(func() {
		next := map[int64]int64{5: 10, 10: 15, 15: 30, 30: 60, 60: 5}[jump.Get()]
		if next == 0 {
			next = 10
		}
		jump.Set(next)
		a.prefs.SeekSeconds = next
		save()
	})
	for _, input := range []struct {
		label string
		value *int64
	}{
		{"跳过片头（秒，0 关闭）", &a.prefs.IntroSeconds},
		{"跳过片尾（秒，0 关闭）", &a.prefs.OutroSeconds},
	} {
		value := ui.NewSignal(strconv.FormatInt(*input.value, 10))
		ui.Text(input.label)
		ui.Row().Style(rowStyle).Children(func() {
			ui.TextInput(value).Label(input.label).Style(s.Grow(1), s.MinWidth(0))
			ui.Button("保存").Style(touchStyle).OnClick(func() {
				seconds, err := strconv.ParseInt(strings.TrimSpace(value.Get()), 10, 64)
				if err != nil || seconds < 0 || seconds > 600 {
					problem.Set("请输入 0 到 600 的整数秒")
					return
				}
				*input.value = seconds
				save()
			})
		})
	}
	ui.Text(problem).Style(dangerStyle)
}

type updateManifest struct {
	Version     string
	VersionCode int
	PackageName string
	Notes       string
	APK         struct{ Name, PackageName string }
}

func updateStatus(item updateManifest) string {
	pkg := item.PackageName
	if pkg == "" {
		pkg = item.APK.PackageName
	}
	if pkg == "com.moontvplus.phone" || (pkg == "" && strings.HasPrefix(item.APK.Name, "moontvplus-phone-")) {
		return "站点提供正式版 " + item.Version + "。此设备上的 MyGo 预览包使用独立包名。"
	}
	if pkg != previewPackage || item.Version == "" || item.VersionCode <= 0 {
		return "站点未提供可识别的 MyGo 预览更新。"
	}
	if item.VersionCode <= previewBuild {
		return "MyGo 预览版已是最新版本。"
	}
	return "有 MyGo 预览更新 " + item.Version + "\n" + truncateRunes(item.Notes, 800)
}

func (a *app) updateCheck() {
	busy, message := ui.NewSignal(false), ui.NewSignal("")
	lifetime, stop := context.WithCancel(context.Background())
	ui.OnCleanup(stop)
	ui.Button("检查站点更新").Style(touchStyle).Disabled(busy).OnClick(func() {
		busy.Set(true)
		ctx, cancel := context.WithTimeout(lifetime, 15*time.Second)
		a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
			// The download manifest is public. Use a client without the signed-in session.
			result, err := requestJSON[updateManifest](ctx, newAPIClient(client.base, ""), "/downloads/latest.json")
			return func() {
				busy.Set(false)
				if err != nil {
					message.Set(humanError(err))
					return
				}
				message.Set(updateStatus(result))
			}
		})
	})
	ui.Text(message).Style(mutedStyle)
}

func (a *app) detailExtras(detail *searchResult) {
	if detail.DoubanID > 0 {
		id := strconv.FormatInt(detail.DoubanID, 10)
		a.optionalDetail("豆瓣短评", func(ctx context.Context, client *apiClient) ([]string, error) {
			config, err := requestJSON[struct{ EnableComments bool }](ctx, client, "/api/server-config")
			if err != nil || !config.EnableComments {
				return nil, err
			}
			result, err := requestJSON[struct {
				Comments []struct{ Author, Content string }
			}](ctx, client, "/api/douban-comments?id="+id+"&start=0&limit=8")
			var lines []string
			for _, item := range result.Comments {
				if content := plainDescription(item.Content); content != "" {
					lines = append(lines, strings.TrimSpace(item.Author+"  "+content))
				}
			}
			return lines, err
		}, nil)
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
