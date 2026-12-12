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

func TestPhoneBackupPreservesMetadata(t *testing.T) {
	var c cloudSettings
	if json.Unmarshal([]byte("{}"), &c) == nil || json.Unmarshal([]byte("null"), &c) == nil {
		t.Fatal("missing payload")
	}
	if err := json.Unmarshal([]byte("{\"payload\":null,\"updatedAt\":null}"), &c); err != nil {
		t.Fatal(err)
	}
	x := []homeModule{{ID: "a", Enabled: true}, {ID: "b"}}
	raw, err := mergeHomeModules(`[{"id":"b","label":"keep"},{"id":"extra","custom":123},{"id":"a","name":"original","nested":{"active":true}}]`, x)
	var rows []map[string]any
	if err != nil || json.Unmarshal([]byte(raw), &rows) != nil || len(rows) != 3 || rows[1]["custom"] != float64(123) || rows[2]["label"] != "keep" || rows[2]["order"] != float64(2) || rows[0]["enabled"] != true || rows[0]["name"] != "original" || rows[0]["nested"] == nil {
		t.Fatal(raw, err)
	}
	for _, bad := range []string{"null", "[{}]", `[{"id":"a"},{"id":"a"}]`} {
		if _, err := mergeHomeModules(bad, x); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestPhoneStreamSniff(t *testing.T) {
	responses := map[string]string{"https://example.com/channel": "#EXTM3U\nvariant", "https://example.com/variant": "#EXTM3U\nsegment", "https://example.com/segment": strings.Repeat("x", 4096)}
	fetch := func(ctx context.Context, raw string) (*http.Response, error) {
		return updateResponse(200, responses[raw]), nil
	}
	if !strings.Contains(liveSpeed(t.Context(), fetch, "https://example.com/channel"), "KB/s") {
		t.Fatal("extensionless playlist")
	}
	for _, body := range []string{"<html>expired</html>", "#EXTM3U\nchannel", ""} {
		responses["https://example.com/segment"] = body
		if liveSpeed(t.Context(), fetch, "https://example.com/channel") != "不可用" {
			t.Fatal(body)
		}
	}
}
