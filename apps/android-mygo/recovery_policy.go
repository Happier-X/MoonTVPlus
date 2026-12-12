package main

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	androidSourceTimeout = 9 * time.Second
	androidRecoveryLimit = 30 * time.Second
	androidWarmAfter     = 3 * time.Second
	androidSeekLimit     = 8 * time.Second
)

// Keep a high-water mark. Repeated ticks, jitter backwards and a seek landing
// are not proof that the decoder has started advancing the playback clock.
type androidPlaybackStall struct {
	since, growth time.Time
	position      time.Duration
	buffered      int
	started       bool
}

func (s *androidPlaybackStall) reset(now time.Time, position time.Duration, buffered int) {
	s.since, s.position, s.buffered, s.growth = now, position, buffered, time.Time{}
}
func (s *androidPlaybackStall) advance(now time.Time, position time.Duration) bool {
	if position < s.position+250*time.Millisecond {
		return false
	}
	s.started = true
	s.reset(now, position, s.buffered)
	return true
}

func (s *androidPlaybackStall) check(now time.Time, ready, seeking bool, percent int) (bool, string) {
	if percent > s.buffered {
		if s.buffered >= 0 {
			s.growth = now
		}
		s.buffered = percent
	}
	elapsed := now.Sub(s.since)
	limit, reason := 8*time.Second, "播放进度停滞"
	switch {
	case !ready:
		limit, reason = 9*time.Second, "等待媒体就绪超时"
	case seeking:
		limit, reason = androidSeekLimit, "未能定位到播放进度"
	case !s.started:
		limit, reason = 6*time.Second, "媒体就绪后未能起播"
	}
	// A growing buffer buys a short grace period, never an unlimited wait.
	if !seeking && now.Sub(s.growth) < 3*time.Second && elapsed < limit+4*time.Second {
		return false, ""
	}
	if elapsed >= limit {
		return false, reason
	}
	return elapsed >= androidWarmAfter, ""
}

func knownYear(y string) bool {
	y = strings.TrimSpace(y)
	return len(y) == 4 && atoi(y) > 0
}

func identifiable(v searchResult) bool {
	return strings.TrimSpace(v.Title) != "" && (knownYear(v.Year) || v.DoubanID > 0)
}

func titleKey(v string) string { return strings.Join(strings.Fields(v), "") }

// Preserve season markers in titles. A missing year requires the same
// positive Douban ID. Neither field may override a conflicting known value.
func compatibleTitle(a, b searchResult) bool {
	return titleKey(a.Title) != "" && titleKey(a.Title) == titleKey(b.Title) &&
		(!knownYear(a.Year) || !knownYear(b.Year) || strings.TrimSpace(a.Year) == strings.TrimSpace(b.Year)) &&
		(a.DoubanID <= 0 || b.DoubanID <= 0 || a.DoubanID == b.DoubanID)
}
func sameAndroidTitle(a, b searchResult) bool {
	return compatibleTitle(a, b) && ((knownYear(a.Year) && knownYear(b.Year)) || (a.DoubanID > 0 && a.DoubanID == b.DoubanID))
}

func fillIdentity(d, fallback searchResult) searchResult {
	if strings.TrimSpace(d.Title) == "" {
		d.Title = fallback.Title
	}
	if !knownYear(d.Year) {
		d.Year = fallback.Year
	}
	if d.DoubanID <= 0 {
		d.DoubanID = fallback.DoubanID
	}
	d.routeEpisode = fallback.routeEpisode
	d.Source, d.ID, d.short = fallback.Source, fallback.ID, fallback.short
	return d
}

func hasPlaybackEpisode(item searchResult, index int) bool {
	return index >= 0 && index < len(item.Episodes) && strings.TrimSpace(item.Episodes[index]) != ""
}

var episodeNumber = regexp.MustCompile("^(?:第|EP?|集)?0*([0-9]+)(?:集|话|期)?$")
var seasonEpisode = regexp.MustCompile("^S0*([0-9]+)E0*([0-9]+)$")

func episodeKey(v searchResult, index int) string {
	label := v.routeEpisode
	if index >= 0 && index < len(v.EpisodeTitles) {
		label = firstNonempty(v.EpisodeTitles[index], label)
	}
	label = strings.ToUpper(titleKey(label))
	if m := episodeNumber.FindStringSubmatch(label); m != nil {
		return m[1]
	}
	if m := seasonEpisode.FindStringSubmatch(label); m != nil {
		return m[1] + "/" + m[2]
	}
	return label
}

func sameEpisode(a, b searchResult, index int) bool {
	x, y := episodeKey(a, index), episodeKey(b, index)
	if index == 0 && len(a.Episodes) == 1 && len(b.Episodes) == 1 && atoi(x) < 0 && atoi(y) < 0 && !strings.Contains(x+y, "/") {
		return true
	}
	if x != "" && y != "" {
		return x == y
	}
	// With only one explicit number, require it to agree with the slot.
	label := x + y
	if strings.Contains(label, "/") {
		return false
	}
	if n := atoi(label); n >= 0 && label != "" {
		return n == index+1
	}
	return true
}

func androidSourceCandidates(original searchResult, index int, items []searchResult) []searchResult {
	if index < 0 || !identifiable(original) {
		return nil
	}
	var ranked []searchResult
	seen := map[string]bool{}
	for _, v := range items {
		key := detailPath(v.Source, v.ID)
		if strings.TrimSpace(v.Source) == "" || v.Source == "directplay" || v.live || v.Source == original.Source ||
			strings.TrimSpace(v.ID) == "" || seen[key] || !compatibleTitle(original, v) ||
			(len(v.Episodes) > 0 && !hasPlaybackEpisode(v, index)) || (index < len(v.EpisodeTitles) && !sameEpisode(original, v, index)) {
			continue
		}
		seen[key] = true
		ranked = append(ranked, v)
	}
	slices.SortStableFunc(ranked, func(a, b searchResult) int {
		return cmp.Or(cmp.Compare(b.Weight, a.Weight), cmp.Compare(searchSource(a), searchSource(b)), cmp.Compare(a.Source, b.Source), cmp.Compare(a.ID, b.ID))
	})
	return ranked
}

func androidManualSources(original searchResult, index int, items []searchResult) []searchResult {
	return slices.DeleteFunc(androidSourceCandidates(original, index, items), func(v searchResult) bool {
		return !hasPlaybackEpisode(v, index) || !sameAndroidTitle(original, v)
	})
}

// A tick outside this window cannot acknowledge the latest seek, even if
// the old position is moving. Zero is valid only for an explicit restart.
func androidSeekLanded(position, target time.Duration, resume bool) bool {
	delta := position - target
	return !(resume && position <= 0) && delta >= -time.Second && delta <= 2*time.Second
}
