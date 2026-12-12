package main

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type subtitleCue struct {
	start, end int64
	text       string
}

var subtitleTags = regexp.MustCompile(`<[^>\n]*>|\{\\[^}\n]*\}`)

func subtitleTime(raw string) int64 {
	parts := strings.Split(strings.ReplaceAll(raw, ",", "."), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return -1
	}
	var ms int64
	for i, part := range parts {
		n, err := strconv.ParseFloat(part, 64)
		if err != nil || !(n >= 0 && n < 60) || i+1 < len(parts) && n != float64(int64(n)) {
			return -1
		}
		ms = ms*60 + int64(n*1000+.5)
	}
	return ms
}

func parseSubtitles(raw string) []subtitleCue {
	if len(raw) > 2<<20 || !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(raw, "\ufeff"), "\r", ""), "\n")
	var out []subtitleCue
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		var start, end, text string
		if row, ok := strings.CutPrefix(line, "Dialogue:"); ok {
			cols := strings.SplitN(row, ",", 10)
			if len(cols) != 10 {
				continue
			}
			start, end = cols[1], cols[2]
			text = strings.ReplaceAll(cols[9], `\N`, "\n")
		} else if l, r, ok := strings.Cut(line, "-->"); ok {
			fields := strings.Fields(r)
			if len(fields) == 0 {
				continue
			}
			start, end = strings.TrimSpace(l), fields[0]
			from := i + 1
			for i+1 < len(lines) && strings.TrimSpace(lines[i+1]) != "" {
				i++
			}
			text = strings.Join(lines[from:i+1], "\n")
		} else {
			continue
		}
		a, b := subtitleTime(start), subtitleTime(end)
		text = strings.TrimSpace(subtitleTags.ReplaceAllString(text, ""))
		if a >= 0 && b > a && text != "" {
			out = append(out, subtitleCue{a, b, truncateRunes(text, 300)})
		}
	}
	slices.SortStableFunc(out, func(a, b subtitleCue) int { return int(a.start - b.start) })
	return out
}

func subtitleAt(cues []subtitleCue, ms int64) string {
	i, _ := slices.BinarySearchFunc(cues, ms+1, func(c subtitleCue, n int64) int { return int(c.start - n) })
	if i > 0 && ms < cues[i-1].end {
		return cues[i-1].text
	}
	return ""
}

func (a *app) projectionTools(cues *ui.Signal[[]subtitleCue]) {
	t := a.task()
	run := func(method string) {
		t.busy.Set(true)
		t.status.Set("")
		ctx, cancel := context.WithTimeout(t.ctx, 3*time.Minute)
		a.runRequest(ctx, cancel, func(ctx context.Context, _ *apiClient) func() {
			var raw string
			var dst any
			if method == "pickSubtitle" {
				dst = &raw
			}
			err := mygo.Native(moonAndroidPlugin).Call(ctx, method, nil, dst)
			parsed := parseSubtitles(raw)
			return func() {
				t.busy.Set(false)
				if err != nil {
					t.status.Set("系统功能不可用或文件读取失败")
					return
				}
				if method != "pickSubtitle" || raw == "" {
					return
				}
				if len(parsed) == 0 {
					t.status.Set("请选择 2 MB 内的 UTF-8 字幕（SRT / VTT / ASS）")
					return
				}
				cues.Set(parsed)
			}
		})
	}
	ui.Button("本地字幕").Style(touchStyle).Disabled(t.busy).OnClick(func() { run("pickSubtitle") })
	ui.Show(func() bool { return len(cues.Get()) > 0 }, func() { ui.Button("关闭字幕").Style(touchStyle).OnClick(func() { cues.Set(nil) }) })
	ui.Button("系统投屏").Style(touchStyle).Disabled(t.busy).OnClick(func() { run("castSettings") })
	t.feedback()
}
