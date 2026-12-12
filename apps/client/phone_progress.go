package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Shared across source changes, but never across accounts or source scopes.
type episodeCheckpoint struct {
	Seconds, Updated int64
}
type episodeHistory struct {
	file  string
	shows map[string]map[int]episodeCheckpoint
}

func newEpisodeHistory(store sessionStore, site, user string) *episodeHistory {
	h := &episodeHistory{shows: map[string]map[int]episodeCheckpoint{}}
	if d, ok := store.(*deviceStore); ok && d.dir != "" {
		h.file = filepath.Join(d.dir, "episodes-"+phoneKey(site, user)+".json")
		var shows map[string]map[int]episodeCheckpoint
		if b, err := os.ReadFile(h.file); err == nil && json.Unmarshal(b, &shows) == nil && shows != nil {
			h.shows = shows
			h.prune(time.Now().Unix())
		}
	}
	return h
}
func progressIdentity(d *searchResult) string {
	if d == nil || d.short || d.live || d.Source == "directplay" || len(d.Episodes) <= 1 {
		return ""
	}
	if d.DoubanID > 0 {
		return phoneKey("douban", d.DoubanID)
	}
	if strings.TrimSpace(d.Title) == "" {
		return ""
	}
	return phoneKey(strings.ToLower(strings.TrimSpace(d.Title)), d.Year)
}
func (h *episodeHistory) prune(now int64) {
	for key, episodes := range h.shows {
		for index, ep := range episodes {
			if ep.Updated < now-120*24*3600 || ep.Seconds < 1 || index < 0 {
				delete(episodes, index)
			}
		}
		if len(episodes) == 0 {
			delete(h.shows, key)
		}
	}
	for len(h.shows) > 20 {
		oldest := ""
		var min int64
		for k, episodes := range h.shows {
			var last int64
			for _, ep := range episodes {
				last = max(last, ep.Updated)
			}
			if oldest == "" || last < min {
				oldest, min = k, last
			}
		}
		delete(h.shows, oldest)
	}
}
func (h *episodeHistory) position(key string, index int) int64 {
	if h == nil || key == "" {
		return 0
	}
	seconds := h.shows[key][index].Seconds
	if seconds <= 1 {
		return 0
	}
	return seconds
}

// Return an immutable disk snapshot so writes can share the existing ordered
// history queue without racing UI reads or a subsequent login.
func (h *episodeHistory) checkpoint(key string, index int, seconds int64) func() error {
	if h == nil || key == "" || index < 0 {
		return nil
	}
	now := time.Now().Unix()
	if h.shows[key] == nil {
		h.shows[key] = map[int]episodeCheckpoint{}
	}
	h.shows[key][index] = episodeCheckpoint{seconds, now}
	h.prune(now)
	if h.file == "" {
		return nil
	}
	b, err := json.Marshal(h.shows)
	if err != nil {
		return nil
	}
	path := h.file
	return func() error {
		f, err := os.CreateTemp(filepath.Dir(path), "episodes-*.tmp")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(b)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		return os.Rename(f.Name(), path)
	}
}
