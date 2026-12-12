package main

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Read presentation data only. Never load embedded fonts, drawings or media.
type subtitleStyle struct {
	color                           string
	size, align                     int
	bold, italic, underline, strike bool
	secondary, edge                 string
	outline                         int
}
type assReader struct {
	section                  string
	legacy                   bool
	styleFields, eventFields []string
	styles                   map[string]subtitleStyle
}

func assColor(value string) string {
	value = strings.ToUpper(strings.TrimSpace(value))
	if !strings.HasPrefix(value, "&H") {
		// Legacy SSA V4 stores BGR as signed or unsigned decimal.
		if n, err := strconv.ParseInt(value, 10, 64); err == nil && n >= -2147483648 && n <= 4294967295 {
			value = fmt.Sprintf("%06X", n&0xffffff)
		}
	}
	value = strings.TrimSuffix(strings.TrimPrefix(value, "&H"), "&")
	if len(value) < 6 || len(value) > 8 {
		return ""
	}
	if _, err := strconv.ParseUint(value, 16, 32); err != nil {
		return ""
	}
	v := value[len(value)-6:]
	return "#" + v[4:] + v[2:4] + v[:2]
}
func assRow(names []string, row string) map[string]string {
	if len(names) == 0 || len(names) > 64 {
		return nil
	}
	cols := strings.SplitN(row, ",", len(names))
	if len(cols) != len(names) {
		return nil
	}
	fields := make(map[string]string, len(names))
	for i, k := range names {
		fields[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(cols[i])
	}
	return fields
}
func (r *assReader) header(line string) bool {
	if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
		r.section = strings.ToLower(line)
		if r.section == "[v4 styles]" {
			r.legacy = true
		}
		return true
	}
	key, value, _ := strings.Cut(line, ":")
	switch strings.ToLower(key) {
	case "format":
		if r.section == "[events]" {
			r.eventFields = strings.Split(value, ",")
		} else {
			r.styleFields = strings.Split(value, ",")
		}
	case "style":
		f := assRow(r.styleFields, value)
		if f["name"] == "" {
			return true
		}
		if r.styles == nil {
			r.styles = map[string]subtitleStyle{}
		}
		a := atoi(f["alignment"])
		if r.legacy {
			a = map[int]int{1: 1, 2: 2, 3: 3, 5: 7, 6: 8, 7: 9, 9: 4, 10: 5, 11: 6}[a]
		}
		r.styles[f["name"]] = subtitleStyle{align: a, size: atoi(f["fontsize"]), bold: atoi(f["bold"]) != 0, italic: atoi(f["italic"]) != 0, color: assColor(f["primarycolour"]), secondary: assColor(f["secondarycolour"]), edge: assColor(f["outlinecolour"]), outline: atoi(f["outline"]), underline: atoi(f["underline"]) != 0, strike: atoi(f["strikeout"]) != 0}
	default:
		return false
	}
	return true
}

var assTags = regexp.MustCompile(`\{\\[^}\n]*\}`)
var assOverride = regexp.MustCompile(`\\(an|fs|bord|b|i|s|u|[123]?c|p|kf|ko|k|K)(-?\d+|&[Hh][a-fA-F0-9]+&?)`)

type assRun struct {
	text        string
	style       subtitleStyle
	highlightAt int64
}

var assEscapes = strings.NewReplacer(`\N`, "\n", `\n`, "\n", `\h`, " ")

func (r *assReader) dialogue(row string) (string, string, string, subtitleStyle, *[]assRun) {
	names := r.eventFields
	if len(names) == 0 {
		names = []string{"layer", "start", "end", "style", "name", "marginl", "marginr", "marginv", "effect", "text"}
	}
	f := assRow(names, row)
	style := r.styles[f["style"]]
	text := f["text"]
	var parts []assRun
	var result strings.Builder
	pos := 0
	var highlight, next int64
	left := 300
	add := func(raw string) {
		if raw == "" || left <= 0 {
			return
		}
		part := assEscapes.Replace(subtitleTags.ReplaceAllString(raw, ""))
		runes := []rune(part)
		if len(runes) > left {
			runes = runes[:left]
		}
		if len(runes) == 0 {
			return
		}
		left -= len(runes)
		part = string(runes)
		parts = append(parts, assRun{part, style, highlight})
		result.WriteString(part)
	}
	// Keep inline runs bounded even for malformed downloaded subtitles.
	tags := assTags.FindAllStringIndex(text, 65)
	if len(tags) > 64 {
		return "", "", "", subtitleStyle{}, nil
	}
	for _, loc := range tags {
		add(text[pos:loc[0]])
		tag := text[loc[0]:loc[1]]
		pos = loc[1]
		if tag == `{\r}` {
			style = r.styles[f["style"]]
		}
		for _, m := range assOverride.FindAllStringSubmatch(tag, 20) {
			switch m[1] {
			case "an":
				style.align = atoi(m[2])
			case "fs":
				style.size = atoi(m[2])
			case "b":
				style.bold = atoi(m[2]) != 0
			case "i":
				style.italic = atoi(m[2]) != 0
			case "k", "K", "kf", "ko":
				highlight = next
				next += 10 * int64(max(0, min(360000, atoi(m[2]))))
			case "u":
				style.underline = atoi(m[2]) != 0
			case "s":
				style.strike = atoi(m[2]) != 0
			case "bord":
				style.outline = atoi(m[2])
			case "2c":
				style.secondary = assColor(m[2])
			case "3c":
				style.edge = assColor(m[2])
			case "c", "1c":
				style.color = assColor(m[2])
			case "p":
				if atoi(m[2]) > 0 {
					return "", "", "", subtitleStyle{}, nil
				}
			}
		}
	}
	add(text[pos:])
	if len(parts) > 1 || len(parts) == 1 && parts[0].highlightAt > 0 {
		return f["start"], f["end"], result.String(), style, &parts
	}
	if len(parts) == 1 {
		style = parts[0].style
	}
	return f["start"], f["end"], result.String(), style, nil
}

func (r assRun) color(elapsed int64) s.Color {
	raw := r.style.color
	if r.highlightAt > 0 && elapsed < r.highlightAt {
		raw = r.style.secondary
		if raw == "" {
			return s.Hex("#9ca3af")
		}
	}
	if raw != "" {
		return s.Hex(raw)
	}
	return videoInk
}

func (r assRun) draw(elapsed func() int64) {
	style := r.style
	label := ui.Text(r.text).PassThrough(true).Style(s.Italic(style.italic), s.Strikethrough(style.strike), s.Underline(style.underline))
	if style.size > 0 {
		label.Style(s.FontSize(max(12, min(30, style.size/2))))
	}
	if style.bold {
		label.Style(s.FontWeight(s.Bold))
	}
	if style.outline > 0 {
		ink := s.Hex("#000000")
		if style.edge != "" {
			ink = s.Hex(style.edge)
		}
		label.Style(ui.TextStroke(float32(min(3, style.outline)), ink))
	}
	if r.highlightAt > 0 {
		label.Style(s.Dynamic(func() s.Attr { return s.TextColor(r.color(elapsed())) }))
	} else {
		label.Style(s.TextColor(r.color(0)))
	}
}

func currentCues(cues []subtitleCue, ms int64) [8]subtitleCue {
	var active [8]subtitleCue
	stop, _ := slices.BinarySearchFunc(cues, ms+1, func(c subtitleCue, n int64) int { return int(c.start - n) })
	count := 0
	for j := stop - 1; j >= 0 && count < len(active); j-- {
		c := cues[j]
		if c.maxEnd > 0 && c.maxEnd <= ms {
			break
		}
		if ms < c.end {
			active[count] = c
			count++
		}
	}
	slices.Reverse(active[:count])
	return active
}

func phoneSubtitles(chrome androidPlayback, state *ui.Signal[platformVideoState]) {
	position := func() int64 {
		ms := state.Get().Position.Milliseconds()
		if chrome.subtitleDelay != nil {
			ms -= chrome.subtitleDelay.Get()
		}
		return ms
	}
	showing := ui.NewMemo(func() [8]subtitleCue {
		return currentCues(chrome.subtitles.Get(), position())
	})
	ui.Dynamic(func() {
		active := showing.Get()
		if active[0].text == "" {
			return
		}
		for row := 0; row < 3; row++ {
			var lines []subtitleCue
			for _, line := range active {
				if line.text == "" {
					break
				}
				if line.style.align < 1 || line.style.align > 9 {
					line.style.align = 2
				}
				if (line.style.align-1)/3 == row {
					lines = append(lines, line)
				}
			}
			if len(lines) == 0 {
				continue
			}
			box := ui.Column().PassThrough(true).Style(s.Position(s.Absolute), s.Left(10), s.Right(10), s.Gap(1))
			switch row {
			case 0:
				box.Style(s.Bottom(23))
			case 1:
				box.Style(s.Top(s.Percent(42)))
			case 2:
				box.Style(s.Top(12))
			}
			box.Children(func() {
				for _, line := range lines {
					opt := line.style
					align := s.Center
					if opt.align%3 == 1 {
						align = s.Start
					} else if opt.align%3 == 0 {
						align = s.End
					}
					ui.RichText(func() {
						if line.runs == nil {
							assRun{text: line.text, style: opt}.draw(nil)
							return
						}
						for _, r := range *line.runs {
							r.draw(func() int64 { return position() - line.start })
						}
					}).PassThrough(true).Style(s.AlignSelf(align), s.MaxWidth(s.Fill), s.Padding(2, 4), s.FontSize(16), s.TextAlign(align), s.Background(s.RGBA(0, 0, 0, .58)))
				}
			})
		}
	})
}

func subtitleTiming(delay *ui.Signal[int64]) {
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, option := range []struct {
			label string
			step  int64
		}{{"提前", -500}, {"复位", 0}, {"延后", 500}} {
			ui.Button(option.label).Style(touchStyle).OnClick(func() {
				value := int64(0)
				if option.step != 0 {
					value = max(-60000, min(60000, delay.Peek()+option.step))
				}
				delay.Set(value)
			})
		}
		ui.Text(func() string { return fmt.Sprintf("字幕 %+.1f 秒", float64(delay.Get())/1000) }).Style(mutedStyle)
	})
}
