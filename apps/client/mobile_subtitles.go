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
	style      subtitleStyle
	runs       *[]assRun
	maxEnd     int64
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
	var ass assReader
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		var start, end, text string
		if ass.header(line) {
			continue
		}
		var style subtitleStyle
		var runs *[]assRun
		if row, ok := strings.CutPrefix(line, "Dialogue:"); ok {
			start, end, text, style, runs = ass.dialogue(row)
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
			out = append(out, subtitleCue{start: a, end: b, text: truncateRunes(text, 300), style: style, runs: runs})
		}
	}
	slices.SortStableFunc(out, func(a, b subtitleCue) int { return int(a.start - b.start) })
	var longest int64
	for i := range out {
		longest = max(longest, out[i].end)
		out[i].maxEnd = longest
	}
	return out
}

func subtitleAt(cues []subtitleCue, ms int64) string {
	var lines []string
	for _, c := range currentCues(cues, ms) {
		if c.text != "" {
			lines = append(lines, c.text)
		}
	}
	return strings.Join(lines, "\n")
}

func (a *app) projectionTools(cues *ui.Signal[[]subtitleCue], delay *ui.Signal[int64], render *phoneRender) {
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
			script := advancedScript(raw)
			return func() {
				t.busy.Set(false)
				if err != nil {
					t.status.Set("系统功能不可用或文件读取失败")
					return
				}
				if method != "pickSubtitle" || raw == "" {
					return
				}
				if len(parsed) == 0 && (script == "" || render == nil) {
					t.status.Set("请选择 2 MB 内的 UTF-8 字幕（SRT / VTT / ASS）")
					return
				}
				delay.Set(0)
				render.setSubtitle(script)
				cues.Set(parsed)
			}
		})
	}
	ui.Button("本地字幕").Style(touchStyle).Disabled(t.busy).OnClick(func() { run("pickSubtitle") })
	ui.Show(func() bool { return len(cues.Get()) > 0 || render != nil && render.script.Get() != "" }, func() {
		if render != nil {
			ui.Text(render.assStatus).Style(mutedStyle)
			ui.Show(func() bool { return render.script.Get() != "" && len(cues.Get()) > 0 }, func() {
				ui.Button("改用文字字幕").Style(touchStyle).OnClick(func() { render.setSubtitle("") })
			})
		}
		subtitleTiming(delay)
		ui.Button("关闭字幕").Style(touchStyle).OnClick(func() { render.setSubtitle(""); cues.Set(nil) })
	})
	ui.Button("系统投屏").Style(touchStyle).Disabled(t.busy).OnClick(func() { run("castSettings") })
	t.feedback()
}
