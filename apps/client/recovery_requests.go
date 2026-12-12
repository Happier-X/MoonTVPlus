package main

import (
	"context"
	"strings"
	"time"
)

func (c *apiClient) inPlaybackScope(source string, special bool) bool {
	return source != "" && source != "directplay" && c.scope.special(source) == special && (!special || c.scope.enabled())
}

// Only the exact original source and ID can supply missing history metadata.
// Never guess a year from the first other search result.
func historyIdentity(item searchResult, rows []searchResult) searchResult {
	for _, row := range rows {
		if row.Source != item.Source || row.ID != item.ID || (item.Title != "" && !compatibleTitle(item, row)) {
			continue
		}
		if identifiable(row) {
			return fillIdentity(row, item)
		}
	}
	return item
}

func (c *apiClient) discoverAndroid(ctx context.Context, item searchResult, special bool, emit func(searchResult, []searchResult)) error {
	if !c.inPlaybackScope(item.Source, special) {
		return errSpecialDisabled
	}
	if !identifiable(item) {
		// Old records with a title can stream results while the exact source
		// supplies a year or Douban ID. Both paths publish only to the UI queue.
		lookup := func(anchor searchResult) searchResult {
			meta, stop := context.WithTimeout(ctx, 3*time.Second)
			defer stop()
			d, err := c.detailMetadata(meta, anchor.Source, anchor.ID, false)
			if err == nil && (d.Source == "" || d.Source == anchor.Source) && (d.ID == "" || d.ID == anchor.ID) {
				d.Source, d.ID = anchor.Source, anchor.ID
				return historyIdentity(anchor, []searchResult{d})
			}
			return anchor
		}
		if strings.TrimSpace(item.Title) == "" {
			item = lookup(item)
			if identifiable(item) {
				emit(item, nil)
			}
		} else {
			done := make(chan struct{})
			go func(anchor searchResult) {
				defer close(done)
				if meta := lookup(anchor); ctx.Err() == nil && identifiable(meta) {
					emit(meta, nil)
				}
			}(item)
			defer func() { <-done }()
		}
	}
	if strings.TrimSpace(item.Title) == "" {
		return nil
	}
	return c.streamScoped(ctx, item.Title, special, func(batch []searchResult) {
		if ctx.Err() == nil && c.inPlaybackScope(item.Source, special) {
			if !identifiable(item) {
				item = historyIdentity(item, batch)
			}
			emit(item, batch)
		}
	})
}

func androidMediaKey(media string) string {
	// Fragments never reach the media server. Keep signed query strings intact.
	key, _, _ := strings.Cut(media, "#")
	return key
}

type androidResolved struct {
	detail                 searchResult
	media, direct, problem string
}

func (c *apiClient) resolveAndroid(ctx context.Context, item, original searchResult, index int, skip, alternate, special bool) androidResolved {
	var result androidResolved
	if item.Source != "directplay" && !c.inPlaybackScope(item.Source, special) || alternate && item.Source == "directplay" {
		result.problem = "当前来源不可用"
		return result
	}
	item.short = original.short
	d, err := c.episodeDetails(ctx, item, index, skip)
	if ctx.Err() != nil || err != nil {
		result.problem = "获取播放详情失败"
		if ctx.Err() == context.DeadlineExceeded {
			result.problem = "获取播放地址超时"
		}
		return result
	}
	if (d.Source != "" && d.Source != item.Source) || (d.ID != "" && d.ID != item.ID) {
		result.problem = "详情来源不匹配"
		return result
	}
	d = fillIdentity(d, item)
	if (item.Title != "" && !compatibleTitle(item, d)) || (alternate && !sameAndroidTitle(original, d)) || ((alternate || item.routeEpisode != "") && !sameEpisode(original, d, index)) {
		result.problem = "详情与当前影片或分集不匹配"
		return result
	}
	result.detail = d
	if !hasPlaybackEpisode(d, index) {
		result.problem = "该源缺少当前分集"
		return result
	}
	result.media = c.vodURL(&d, index)
	result.problem = mediaURLProblem(result.media, c.base)
	if result.problem != "" {
		result.direct = androidDirectVODFallback(&d, index, result.media, c.base)
	}
	return result
}

// Run only after a failure. The UI supplies a growing list of candidates,
// including late SSE batches. Limit fresh detail requests and cancel the
// losing requests when one is playable. Never probe media URLs here.
const androidDetailConcurrency = 2

type androidSourceRecovery struct {
	index        int
	position     int64
	generation   uint64
	tried, media map[string]bool
	alternates   int
	disabled     bool
}

func (r *androidSourceRecovery) begin(item searchResult) uint64 {
	r.generation++
	r.tried[detailPath(item.Source, item.ID)] = true
	return r.generation
}

func (r *androidSourceRecovery) next(items []searchResult) (searchResult, bool) {
	if !r.disabled {
		for _, item := range items {
			if !r.tried[detailPath(item.Source, item.ID)] {
				return item, true
			}
		}
	}
	return searchResult{}, false
}

func (r *androidSourceRecovery) observe(generation uint64, current videoState) {
	if generation == r.generation && current.Ready && current.DurationMS > 0 && !current.Live &&
		(current.PositionMS > 0 || current.Checkpoint) {
		r.position = max(0, current.PositionMS/1000)
	}
}
