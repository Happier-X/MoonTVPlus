package main

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
)

type phoneCorrection struct {
	Disabled, PreferDanmaku bool
	ID, Season, Start       int
}

type episodeGroup struct {
	label   string
	indices []int
}

var seasonEpisodeLabel = regexp.MustCompile(`(?i)s(\d+)e(\d{1,4}(?:\.\d+)?)`)
var shortEpisodePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)OVA\s*(\d+(?:\.\d+)?)`),
	seasonEpisodeLabel,
	regexp.MustCompile(`第?(\d+(?:\.\d+)?)[集话]`),
	regexp.MustCompile(`[\[(【](\d+(?:\.\d+)?)[\])】]`),
	regexp.MustCompile(`(?:^|[^a-zA-Z])(?:EP|E|ep|e)[.\s_-]*(\d+(?:\.\d+)?)`),
	regexp.MustCompile(`[_-](\d+(?:\.\d+)?)[_-]`),
	regexp.MustCompile(`^(\d+(?:\.\d+)?)(?:[^\d.]|$)`),
}

func rawEpisode(d *searchResult, i int) string {
	if i >= 0 && i < len(d.EpisodeTitles) {
		return strings.TrimSpace(d.EpisodeTitles[i])
	}
	return ""
}
func compactEpisode(d *searchResult, i int) string {
	title := rawEpisode(d, i)
	if title == "" {
		return strconv.Itoa(i + 1)
	}
	for j, re := range shortEpisodePatterns {
		if m := re.FindStringSubmatch(title); m != nil {
			if j == 0 {
				return "OVA " + m[1]
			}
			return m[len(m)-1]
		}
	}
	return title
}

func groupEpisodes(d *searchResult) []episodeGroup {
	seasons := map[int][]int{}
	var keys, other []int
	for i := range d.Episodes {
		m := seasonEpisodeLabel.FindStringSubmatch(rawEpisode(d, i))
		if m == nil {
			other = append(other, i)
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			other = append(other, i)
			continue
		}
		if _, ok := seasons[n]; !ok {
			keys = append(keys, n)
		}
		seasons[n] = append(seasons[n], i)
	}
	var groups []episodeGroup
	if len(d.Episodes)-len(other) >= 2 {
		slices.Sort(keys)
		for _, k := range keys {
			groups = append(groups, episodeGroup{fmt.Sprintf("S%02d", k), seasons[k]})
		}
		if len(other) > 0 {
			groups = append(groups, episodeGroup{"其他", other})
		}
	} else {
		for i := range d.Episodes {
			if i%50 == 0 {
				groups = append(groups, episodeGroup{label: fmt.Sprintf("%d-%d", i+1, min(i+50, len(d.Episodes)))})
			}
			g := &groups[len(groups)-1]
			g.indices = append(g.indices, i)
		}
	}
	return groups
}

var cleanEpisodePattern = regexp.MustCompile(`【[^】]*】|第\s*\d+\s*[集话話]`)
var animeCategory = regexp.MustCompile(`(?i)动画|動漫|动漫|anime|アニメ`)
var episodeNumberPattern = regexp.MustCompile(`\d+`)

func cleanEpisode(t string) string {
	return strings.Join(strings.Fields(cleanEpisodePattern.ReplaceAllString(t, "")), " ")
}
func danmakuNumber(t string, fallback int) int {
	if m := seasonEpisodeLabel.FindStringSubmatch(t); m != nil {
		t = m[2]
	}
	if n, err := strconv.Atoi(episodeNumberPattern.FindString(t)); err == nil {
		return n
	}
	return fallback
}

type phoneEpisodeView struct {
	history       *episodeHistory
	identity      string
	correctionKey string
	hidden        *ui.Signal[map[int]bool]
	focus         int
	correction    *ui.Signal[phoneCorrection]
	names         *ui.Signal[map[int]string]
	backdrop      *ui.Signal[string]
	reverse       *ui.Signal[bool]
	mode          *ui.Signal[string]
	group         *ui.Signal[int]
	groups        []episodeGroup
}

func newEpisodeView(d *searchResult, current int) *phoneEpisodeView {
	v := &phoneEpisodeView{focus: current, hidden: ui.NewSignalFunc(map[int]bool{}, nil), names: ui.NewSignalFunc(map[int]string{}, nil), backdrop: ui.NewSignal(""), reverse: ui.NewSignal(false), mode: ui.NewSignal(""), group: ui.NewSignal(0), groups: groupEpisodes(d)}
	v.focusGroup(current)
	return v
}
func (v *phoneEpisodeView) resume(i int) int64 {
	if v == nil {
		return 0
	}
	return v.history.position(v.identity, i)
}
func (v *phoneEpisodeView) focusGroup(current int) {
	for i, g := range v.groups {
		if slices.Contains(g.indices, current) {
			v.group.Set(i)
			break
		}
	}
}

func (c *apiClient) danmakuNames(ctx context.Context, d *searchResult) map[int]string {
	type match struct {
		AnimeID    int
		AnimeTitle string
	}
	data, err := requestJSON[struct{ Animes []match }](ctx, c, "/api/danmaku/search?keyword="+url.QueryEscape(d.Title))
	if err != nil {
		return nil
	}
	id := 0
	for _, m := range data.Animes {
		if m.AnimeID > 0 && strings.EqualFold(strings.TrimSpace(m.AnimeTitle), strings.TrimSpace(d.Title)) {
			if id != 0 && id != m.AnimeID {
				return nil
			}
			id = m.AnimeID
		}
	}
	if id == 0 {
		return nil
	}
	out, err := requestJSON[struct {
		Bangumi struct {
			Episodes []struct{ EpisodeTitle string }
		}
	}](ctx, c, "/api/danmaku/episodes?animeId="+strconv.Itoa(id))
	if err != nil {
		return nil
	}
	episodes := out.Bangumi.Episodes
	byNumber := map[int]string{}
	for _, ep := range episodes {
		n := danmakuNumber(ep.EpisodeTitle, -1)
		if n >= 0 && byNumber[n] == "" {
			byNumber[n] = ep.EpisodeTitle
		}
	}
	names := map[int]string{}
	for i := range d.Episodes {
		label := byNumber[danmakuNumber(rawEpisode(d, i), i+1)]
		if label == "" && i < len(episodes) {
			label = episodes[i].EpisodeTitle
		}
		if name := cleanEpisode(label); name != "" {
			names[i] = name
		}
	}
	return names
}

func (c *apiClient) episodeMetadata(ctx context.Context, d *searchResult, p settings, cor phoneCorrection, danmaku, play bool) (string, map[int]string) {
	var bg string
	names := map[int]string{}
	needNames := len(d.Episodes) > 1 && !p.DisableEpisodeTitles && !cor.Disabled
	var info phoneTMDB
	if !p.DisableBackdrop && (play || needNames && !cor.PreferDanmaku && cor.ID == 0) {
		info, _ = requestJSON[phoneTMDB](ctx, c, "/api/tmdb-details?title="+url.QueryEscape(d.Title))
		if play && isAllowedPlaybackURL(info.Backdrop) && strings.HasPrefix(info.Backdrop, "https://") {
			bg = info.Backdrop
		}
	}
	if !needNames {
		return bg, nil
	}
	multi := false
	groups := groupEpisodes(d)
	if len(groups) > 1 && strings.HasPrefix(groups[1].label, "S") {
		multi = true
	}
	first := cor.PreferDanmaku || cor.ID == 0 && !multi && animeCategory.MatchString(d.TypeName+" "+d.Class)
	if first && danmaku {
		names = c.danmakuNames(ctx, d)
	}
	if len(names) > 0 || cor.PreferDanmaku {
		return bg, names
	}
	id := cor.ID
	if raw, ok := strings.CutPrefix(info.TMDBID, "tv:"); ok && id == 0 {
		id = atoi(raw)
	}
	if id > 0 {
		season := cor.Season
		if season < 1 {
			season = phoneSeason(d.Title)
		}
		offset := max(0, cor.Start-1)
		eps, _ := c.phoneSeasonEpisodes(ctx, id, season, len(d.Episodes)+offset)
		names = map[int]string{}
		for _, ep := range eps {
			if name := cleanEpisode(ep.Name); name != "" && ep.Number > offset {
				names[ep.Number-1-offset] = name
			}
		}
	}
	if len(names) == 0 && !first && danmaku {
		names = c.danmakuNames(ctx, d)
	}
	return bg, names
}

func (a *app) phoneEpisodes(d *searchResult, current int, play bool) *phoneEpisodeView {
	v := newEpisodeView(d, current)
	if d.short || d.Source == "directplay" || d.Title == "" || a.store == nil || a.win == nil {
		return v
	}
	p := a.store.loadSettings()
	v.hidden.Set(p.EpisodeFilter.hidden(d))
	danmaku := p.autoComments(a.mobileConfig.Peek())
	v.correctionKey = phoneKey(a.api.base, a.username.Peek(), d.Title, d.Year)
	correction := ui.NewSignal(p.EpisodeCorrections[v.correctionKey])
	if a.api.scope.special(d.Source) {
		return v
	}
	v.history, v.identity = a.episodeHistory, progressIdentity(d)
	v.correction = correction
	ui.Dynamic(func() {
		cor := correction.Get()
		v.names.Set(nil)
		a.load(func(ctx context.Context, c *apiClient) func() {
			bg, names := c.episodeMetadata(ctx, d, p, cor, danmaku, play)
			return func() { v.names.Set(names); v.backdrop.Set(bg) }
		})
	})
	return v
}
func (v *phoneEpisodeView) background() {
	if v == nil {
		return
	}
	ui.Dynamic(func() {
		if bg := v.backdrop.Get(); bg != "" {
			netimage.Image(bg, netimage.Options{MaxSide: 1280}).PassThrough(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(s.Fill), s.Height(s.Fill), s.Opacity(.38))
		}
	})
}

func (a *app) correctionButton(d *searchResult, v *phoneEpisodeView) {
	if v == nil || v.correction == nil || len(d.Episodes) < 2 {
		return
	}
	a.filterEpisodes(v, d)
	show := ui.NewSignal(false)
	ui.Button("矫正分集名").Style(touchStyle).OnClick(func() { show.Set(true) })
	ui.Dialog(show, func(panel ui.Element) {
		panel.Style(s.Width(340), s.MaxWidth(s.Fill), s.MaxHeight(s.Percent(85)), s.Padding(14)).Children(func() {
			ui.ScrollView().Style(s.Width(s.Fill), s.MinHeight(0), s.Shrink(1)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text("矫正分集名").Style(titleStyle)
					ui.Text(d.Title).Style(mutedStyle)
					old := v.correction.Peek()
					field := func(label string, n int) *ui.Signal[string] {
						value := ui.NewSignal("")
						if n > 0 {
							value.Set(strconv.Itoa(n))
						}
						ui.Text(label).Style(mutedStyle)
						ui.TextInput(value).Label(label).Style(s.Width(s.Fill), s.MinHeight(40))
						return value
					}
					id := field("TMDB 剧集 ID（留空自动）", old.ID)
					season := field("季度", old.Season)
					start := field("起始集数", old.Start)
					problem := ui.NewSignal("")
					ui.Text(problem.Get).Style(dangerStyle)
					save := func(next phoneCorrection) {
						p := a.store.loadSettings()
						if p.EpisodeCorrections == nil {
							p.EpisodeCorrections = map[string]phoneCorrection{}
						}
						if next == (phoneCorrection{}) {
							delete(p.EpisodeCorrections, v.correctionKey)
						} else {
							p.EpisodeCorrections[v.correctionKey] = next
						}
						if err := a.store.saveSettings(p); err != nil {
							problem.Set(humanError(err))
							return
						}
						show.Set(false)
						v.correction.Set(next)
					}
					ui.Button("应用矫正").Style(primaryStyle).OnClick(func() {
						parse := func(field *ui.Signal[string], limit int) int {
							raw := strings.TrimSpace(field.Peek())
							if raw == "" {
								return 0
							}
							n, err := strconv.Atoi(raw)
							if err != nil || n < 1 || n > limit {
								return -1
							}
							return n
						}
						next := phoneCorrection{ID: parse(id, 2147483647), Season: parse(season, 9999), Start: parse(start, 10000)}
						if min(next.ID, next.Season, next.Start) < 0 {
							problem.Set("请填写有效正整数，或留空自动匹配")
							return
						}
						save(next)
					})
					ui.Button("只用弹幕分集名").Style(touchStyle).OnClick(func() { save(phoneCorrection{PreferDanmaku: true}) })
					ui.Button("本剧禁用分集名").Style(touchStyle).OnClick(func() { save(phoneCorrection{Disabled: true}) })
					ui.Button("恢复自动匹配").Style(touchStyle).OnClick(func() { save(phoneCorrection{}) })
					correctionTransfer(d.Title, old, save, problem)
					ui.Button("取消").OnClick(func() { show.Set(false) })
				})
			})
		})
	})
}
