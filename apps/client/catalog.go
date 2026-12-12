package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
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
	if kind == "anime" {
		weekday, err := calendarWeekday(ctx)
		if err != nil {
			return nil, err
		}
		return c.animeSchedule(ctx, weekday)
	}
	if kind == "movie" {
		return c.doubanRecommendations(ctx, kind, "热门", "全部", 0)
	}
	return c.doubanRecommendations(ctx, "tv", kind, kind, 0)
}

const recommendationPageSize = 24

func (c *apiClient) doubanRecommendations(ctx context.Context, kind, category, region string, offset int) ([]recommendation, error) {
	params := url.Values{
		"kind": {kind}, "category": {category}, "type": {region},
		"limit": {strconv.Itoa(recommendationPageSize)}, "start": {strconv.Itoa(offset)},
	}
	result, err := requestJSON[struct {
		List []recommendation `json:"list"`
	}](ctx, c, "/api/douban/categories?"+params.Encode())
	return result.List, err
}

func (c *apiClient) animeSchedule(ctx context.Context, weekday time.Weekday) ([]recommendation, error) {
	days, err := requestJSON[[]bangumiDay](ctx, c, "/api/bangumi/calendar")
	if err != nil {
		return nil, err
	}
	return bangumiRecommendations(days, weekday), nil
}

// Go on Android defaults to UTC. Use the Activity platform's civil date.
func calendarWeekday(ctx context.Context) (time.Weekday, error) {
	if runtime.GOOS != "android" {
		return time.Now().Weekday(), nil
	}
	var weekday time.Weekday
	if err := mygo.Native(moonAndroidPlugin).Call(ctx, "calendarWeekday", nil, &weekday); err != nil {
		return 0, err
	}
	if weekday < time.Sunday || weekday > time.Saturday {
		return 0, errors.New("无法读取设备星期")
	}
	return weekday, nil
}

type bangumiDay struct {
	Weekday struct{ EN string }
	Items   []struct {
		Name    string
		NameCN  string `json:"name_cn"`
		AirDate string `json:"air_date"`
		Rating  struct{ Score float64 }
		Images  *struct{ Large, Common, Medium, Small, Grid string }
	}
}

func bangumiRecommendations(days []bangumiDay, weekday time.Weekday) []recommendation {
	var items []recommendation
	for _, day := range days {
		if day.Weekday.EN != weekday.String()[:3] {
			continue
		}
		for _, anime := range day.Items {
			title := firstNonempty(anime.NameCN, anime.Name)
			if title == "" || anime.Images == nil {
				continue
			}
			images := anime.Images
			year, _, _ := strings.Cut(anime.AirDate, "-")
			rating := ""
			if anime.Rating.Score > 0 {
				rating = strconv.FormatFloat(anime.Rating.Score, 'f', 1, 64)
			}
			items = append(items, recommendation{
				Title: title, Poster: firstNonempty(images.Large, images.Common, images.Medium, images.Small, images.Grid),
				Year: year, Rate: rating,
			})
		}
		break
	}
	return items
}

func firstNonempty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

type libraryEntry struct {
	Remarks     string `json:"vod_remarks"`
	NewEpisodes int    `json:"new_episodes"`
	playRecord
	Source string
	ID     string
	Origin string `json:"origin"`
}

const playRecordsPath = "/api/playrecords"

func (entry libraryEntry) resumeSeconds() int64 {
	seconds := max(0, entry.PlayTime)
	if entry.TotalTime > 0 {
		seconds = min(seconds, entry.TotalTime)
	}
	return int64(seconds)
}

func (entry libraryEntry) watchProgress() float64 {
	if entry.TotalTime <= 0 {
		return 0
	}
	return min(1, max(0, entry.PlayTime/entry.TotalTime))
}

func (entry libraryEntry) watchLabel() string {
	position := clock(entry.resumeSeconds() * 1000)
	if entry.Index <= 0 {
		return position
	}
	episode := fmt.Sprintf("第 %d 集", entry.Index)
	if entry.TotalEpisodes >= entry.Index {
		episode += fmt.Sprintf(" / %d 集", entry.TotalEpisodes)
	}
	return episode + " · " + position
}

func readLibrary(ctx context.Context, client *apiClient, path string) ([]libraryEntry, error) {
	return readAccountLibrary(ctx, client, path, false)
}
func readAccountLibrary(ctx context.Context, client *apiClient, path string, live bool) ([]libraryEntry, error) {
	return readScopedLibrary(ctx, client, path, live, false)
}
func readScopedLibrary(ctx context.Context, client *apiClient, path string, live, special bool) ([]libraryEntry, error) {
	if err := client.scope.load(ctx, client); err != nil {
		return nil, err
	}
	if special && !client.scope.enabled() {
		return nil, errSpecialDisabled
	}
	if path == playRecordsPath {
		if err := client.waitHistoryMutations(ctx); err != nil {
			return nil, err
		}
	}
	records, err := requestJSON[map[string]*libraryEntry](ctx, client, path)
	if err != nil {
		return nil, err
	}
	entries := make([]libraryEntry, 0, len(records))
	for key, entry := range records {
		source, id, ok := strings.Cut(key, "+")
		if ok && source != "" && id != "" && entry != nil && client.scope.special(source) == special && (entry.Origin != "live" || live && (path == "/api/favorites" || path == playRecordsPath) && validChannelKey(source, id)) {
			entry.Source, entry.ID = source, id
			entries = append(entries, *entry)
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
			"title": detail.Title, "source_name": firstNonempty(detail.SourceName, detail.Source), "year": detail.Year,
			"cover": detail.Poster, "total_episodes": len(detail.Episodes),
			"save_time": time.Now().UnixMilli(), "search_title": detail.Title,
			"vod_remarks": detail.Remarks,
		},
	}
	if detail.live {
		f := body["favorite"].(map[string]any)
		f["origin"] = "live"
		f["total_episodes"] = 1
		f["search_title"] = ""
	}
	_, err := c.do(ctx, http.MethodPost, "/api/favorites", body)
	return err
}

func playPath(source, id string, index int, position int64) string {
	return fmt.Sprintf("/play/%s/%s/%d?position=%d",
		url.PathEscape(source), url.PathEscape(id), index, position)
}

func (c *apiClient) vodURL(detail *searchResult, index int) string {
	raw := strings.TrimSpace(detail.Episodes[index])
	site, siteErr := url.Parse(c.base + "/")
	parsed, err := url.Parse(raw)
	if err != nil || siteErr != nil || raw == "" {
		return raw
	}
	if !parsed.IsAbs() {
		parsed = site.ResolveReference(parsed)
		raw = parsed.String()
	}
	if !detail.ProxyMode || parsed.User != nil || isDirectVideoFile(parsed.Path) ||
		(strings.EqualFold(parsed.Host, site.Host) && strings.HasPrefix(parsed.Path, "/api/proxy")) ||
		(parsed.Scheme != "https" && parsed.Scheme != "http") {
		return raw
	}
	params := url.Values{"url": {raw}, "source": {detail.Source}}
	return c.base + "/api/proxy/vod/m3u8?" + params.Encode()
}

type liveItem struct {
	Logo      string `json:"logo"`
	ProxyMode string `json:"proxyMode"`
	ID        string `json:"id"`
	TVGID     string `json:"tvgId"`
	Key       string `json:"key"`
	Name      string `json:"name"`
	Group     string `json:"group"`
	URL       string `json:"url"`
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

func isDirectVideoFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".m4v", ".mov", ".webm", ".mkv":
		return true
	}
	return false
}
