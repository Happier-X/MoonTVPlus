package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

type recommendation struct {
	Title  string `json:"title"`
	Poster string `json:"poster"`
	Year   string `json:"year"`
	Rate   string `json:"rate"`
}

func requestJSON[T any](ctx context.Context, client *apiClient, path string) (T, error) {
	var result T
	body, err := client.do(ctx, http.MethodGet, path, nil)
	if err == nil {
		err = json.Unmarshal(body, &result)
	}
	return result, err
}

func (c *apiClient) recommendations(ctx context.Context, kind string) ([]recommendation, error) {
	switch kind {
	case "short":
		result, err := requestJSON[struct {
			Data []recommendation
		}](ctx, c, "/api/duanju/recommends")
		return result.Data, err
	case "anime":
		return c.animeCalendar(ctx)
	case "upcoming":
		return c.upcoming(ctx)
	}
	params := url.Values{"kind": {"movie"}, "category": {"热门"}, "type": {"全部"}, "limit": {"24"}}
	if kind != "movie" {
		params.Set("kind", "tv")
		params.Set("category", kind)
		params.Set("type", kind)
	}
	result, err := requestJSON[struct {
		List []recommendation `json:"list"`
	}](ctx, c, "/api/douban/categories?"+params.Encode())
	return result.List, err
}

func (c *apiClient) animeCalendar(ctx context.Context) ([]recommendation, error) {
	days, err := requestJSON[[]struct {
		Weekday struct{ ID int }
		Items   []struct {
			Name   string
			NameCN string `json:"name_cn"`
			Images struct{ Large string }
		}
	}](ctx, c, "/api/bangumi/calendar")
	var out []recommendation
	// Bangumi numbers Monday–Sunday as 1–7.
	today := (int(time.Now().Weekday())+6)%7 + 1
	for _, day := range days {
		if day.Weekday.ID != today {
			continue
		}
		for _, item := range day.Items {
			title := item.NameCN
			if title == "" {
				title = item.Name
			}
			if title != "" {
				out = append(out, recommendation{Title: title, Poster: item.Images.Large})
			}
		}
	}
	return out, err
}

func (c *apiClient) upcoming(ctx context.Context) ([]recommendation, error) {
	response, err := requestJSON[struct {
		Data []struct {
			Title  string
			Name   string
			Poster string `json:"poster_path"`
			Date   string `json:"release_date"`
		}
	}](ctx, c, "/api/tmdb/upcoming")
	var out []recommendation
	for _, item := range response.Data {
		title := item.Title
		if title == "" {
			title = item.Name
		}
		if title != "" {
			var poster string
			if strings.HasPrefix(item.Poster, "/") {
				poster = "https://image.tmdb.org/t/p/w500" + item.Poster
			}
			out = append(out, recommendation{Title: title, Poster: poster, Year: item.Date})
		}
	}
	return out, err
}

type libraryEntry struct {
	playRecord
	Source string
	ID     string
	Origin string `json:"origin"`
}

func readLibrary(ctx context.Context, client *apiClient, path string) ([]libraryEntry, error) {
	records, err := requestJSON[map[string]libraryEntry](ctx, client, path)
	if err != nil {
		return nil, err
	}
	entries := make([]libraryEntry, 0, len(records))
	for key, entry := range records {
		source, id, ok := strings.Cut(key, "+")
		if ok && source != "" && id != "" && entry.Origin != "live" {
			entry.Source, entry.ID = source, id
			entries = append(entries, entry)
		}
	}
	slices.SortFunc(entries, func(a, b libraryEntry) int {
		if a.SaveTime != b.SaveTime {
			if a.SaveTime > b.SaveTime {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Source+"+"+a.ID, b.Source+"+"+b.ID)
	})
	return entries, nil
}

func (c *apiClient) isFavorite(ctx context.Context, key string) (bool, error) {
	entry, err := requestJSON[*libraryEntry](ctx, c, "/api/favorites?key="+url.QueryEscape(key))
	var apiErr *apiError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return false, nil
	}
	return entry != nil, err
}

func (c *apiClient) setFavorite(ctx context.Context, detail *searchResult, remove bool) error {
	key := detail.Source + "+" + detail.ID
	if remove {
		_, err := c.do(ctx, http.MethodDelete, "/api/favorites?key="+url.QueryEscape(key), nil)
		return err
	}
	body := map[string]any{
		"key": key,
		"favorite": map[string]any{
			"title": detail.Title, "source_name": detail.SourceName, "year": detail.Year,
			"cover": detail.Poster, "total_episodes": len(detail.Episodes),
			"save_time": time.Now().UnixMilli(), "search_title": detail.Title,
			"vod_remarks": detail.Remarks,
		},
	}
	_, err := c.do(ctx, http.MethodPost, "/api/favorites", body)
	return err
}

func playPath(source, id string, index int, position int64) string {
	return fmt.Sprintf("/play/%s/%d?source=%s&position=%d",
		url.PathEscape(id), index, url.QueryEscape(source), position)
}

func (c *apiClient) vodURL(detail *searchResult, index int) string {
	raw := strings.TrimSpace(detail.Episodes[index])
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		base, err := url.Parse(c.base)
		if err == nil {
			return base.ResolveReference(parsed).String()
		}
	}
	if !detail.ProxyMode || !isAllowedPlaybackURL(raw) ||
		strings.HasPrefix(parsed.Path, "/api/proxy") ||
		!strings.HasSuffix(strings.ToLower(parsed.Path), ".m3u8") {
		return raw
	}
	params := url.Values{"url": {raw}, "source": {detail.Source}}
	return c.base + "/api/proxy/vod/m3u8?" + params.Encode()
}

type liveItem struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Group string `json:"group"`
	URL   string `json:"url"`
}

func (c *apiClient) liveItems(ctx context.Context, source string) ([]liveItem, error) {
	path := "/api/live/sources"
	if source != "" {
		path = "/api/live/channels?source=" + url.QueryEscape(source)
	}
	result, err := requestJSON[struct {
		Data []liveItem `json:"data"`
	}](ctx, c, path)
	return result.Data, err
}
