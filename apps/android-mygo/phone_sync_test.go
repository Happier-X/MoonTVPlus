package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestPhoneSharedSettings(t *testing.T) {
	p := settings{Username: "private-account", LastQuery: "private-search", DisableAutoSource: true, PhoneNotifications: true, HomeModules: normalizeHomeModules(nil)}
	n := readPhoneSettings(&p, map[string]string{"saveLivePlayRecords": "true", "liveAutoSpeedTest": "true", "nextEpisodePreCache": "true", "disableAutoLoadDanmaku": "false", "disableEpisodeTitleFetch": "true", "disableDuanjuVertical": "true", "tmdb_backdrop_disabled": "true", "quickForwardSeconds": "31.5", "seekStepSeconds": "17", "danmakuMaxCount": "0"})
	if n != 10 || !p.SaveLive || !p.LiveSpeed || !p.NoVertical || !p.DisableBackdrop || !p.NextEpisodePreCache || !p.DisableEpisodeTitles || p.quickSeconds() != 32 || p.seekSeconds() != 17 || p.commentLimit() != 0 || !p.autoComments(androidHomeConfig{}) {
		t.Fatal(n)
	}
	if readPhoneSettings(&p, map[string]string{"disableAutoLoadDanmaku": "0", "quickForwardSeconds": "NaN", "seekStepSeconds": "-1", "danmakuMaxCount": "-1"}) != 0 {
		t.Fatal("invalid cloud values")
	}
	c := newAPIClient("https://site.example", "")
	calls := 0
	c.http.Transport = updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != syncPath {
			t.Fatal(r.URL.Path)
		}
		if calls == 1 && r.Method == "GET" {
			return updateResponse(200, `{"payload":{"version":1,"data":{"bufferStrategy":"balanced","homeModules":"[{\"id\":\"extension\",\"enabled\":true}]"}}}`), nil
		}
		if r.Method != "PUT" {
			t.Fatal(r.Method)
		}
		raw, _ := io.ReadAll(r.Body)
		var result cloudSettings
		if json.Unmarshal(raw, &result) != nil || result.Payload == nil || strings.Contains(string(raw), "private-") || strings.Contains(string(raw), "phoneNotifications") {
			t.Fatal("unsafe backup")
		}
		d := result.Payload.Data
		if d["bufferStrategy"] != "balanced" || d["saveLivePlayRecords"] != "true" || d["seekStepSeconds"] != "17" || !strings.Contains(d["homeModules"], "extension") {
			t.Fatal("lost settings")
		}
		return updateResponse(200, `{"ok":true}`), nil
	})
	if err := c.savePhoneCloud(t.Context(), p); err != nil || calls != 2 {
		t.Fatal(err, calls)
	}
	var stamp int64
	if _, err := mergePhoneSettings(cloudSettings{UpdatedAt: &stamp}, p); err == nil {
		t.Fatal("overwrote broken copy")
	}
}
func TestPhoneStreamingChoices(t *testing.T) {
	base, _ := url.Parse("https://cdn.example/path/index.m3u8")
	text := "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=4000000,RESOLUTION=1920x1080\nhigh.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=10000,AUDIO=\"external\"\nlo.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=10000\nhttp://example.com/a"
	variants, first := phoneVariants(base, text)
	if len(variants) != 1 || variants[0].URL != "https://cdn.example/path/high.m3u8" || variants[0].Name != "1080p 4000 kbps" || first != variants[0].URL {
		t.Fatal(variants)
	}
	requests := 0
	speed := liveSpeed(t.Context(), func(ctx context.Context, raw string) (*http.Response, error) {
		requests++
		switch raw {
		case base.String():
			return updateResponse(200, text), nil
		case first:
			return updateResponse(200, "#EXTM3U\npart.ts"), nil
		case "https://cdn.example/path/part.ts":
			return updateResponse(206, strings.Repeat("a", 2048)), nil
		}
		t.Fatal("unexpected stream")
		return nil, nil
	}, base.String())
	if !strings.Contains(speed, "KB/s") || requests != 3 {
		t.Fatal(speed, requests)
	}
	source, id, r := liveRecord(liveItem{Key: "a", Name: "频道源"}, liveItem{ID: "a-1", Name: "频道"})
	b, _ := json.Marshal(r)
	var item libraryEntry
	if json.Unmarshal(b, &item) != nil || !validChannelKey(source, id) || item.Origin != "live" || item.Index != 1 || item.TotalEpisodes != 1 {
		t.Fatal(string(b))
	}
	if len(limitComments(make([]timedComment, 20), 5)) != 5 {
		t.Fatal("comment cap")
	}
}
