package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (p settings) quickSeconds() int64 {
	if p.QuickSeconds > 0 && p.QuickSeconds <= 3600 {
		return p.QuickSeconds
	}
	return 90
}
func (p settings) autoComments(cfg androidHomeConfig) bool {
	if p.DisableDanmaku != nil {
		return !*p.DisableDanmaku
	}
	return cfg.DanmakuAutoLoadDefault == nil || *cfg.DanmakuAutoLoadDefault
}
func (p settings) commentLimit() int {
	if p.DanmakuLimit != nil && *p.DanmakuLimit >= 0 {
		return *p.DanmakuLimit
	}
	return 5000
}
func limitComments(in []timedComment, n int) []timedComment {
	if n <= 0 || len(in) <= n {
		return in
	}
	out := make([]timedComment, n)
	for i := range out {
		out[i] = in[i*len(in)/n]
	}
	return out
}

func phoneCloudFlags(p *settings) map[string]*bool {
	return map[string]*bool{"saveLivePlayRecords": &p.SaveLive, "liveAutoSpeedTest": &p.LiveSpeed, "disableDuanjuVertical": &p.NoVertical, "tmdb_backdrop_disabled": &p.DisableBackdrop, "disableEpisodeTitleFetch": &p.DisableEpisodeTitles, "nextEpisodePreCache": &p.NextEpisodePreCache}
}
func readPhoneSettings(p *settings, data map[string]string) int {
	n := 0
	for k, v := range phoneCloudFlags(p) {
		if raw := data[k]; raw == "true" || raw == "false" {
			*v = raw == "true"
			n++
		}
	}
	if v := data["disableAutoLoadDanmaku"]; v == "true" || v == "false" {
		b := v == "true"
		p.DisableDanmaku = &b
		n++
	}
	for k, v := range map[string]*int64{"quickForwardSeconds": &p.QuickSeconds, "seekStepSeconds": &p.SeekSeconds} {
		if x, err := strconv.ParseFloat(data[k], 64); err == nil && x > 0 && x <= 3600 {
			*v = max(1, int64(math.Round(x)))
			n++
		}
	}
	if x, err := strconv.Atoi(data["danmakuMaxCount"]); err == nil && x >= 0 && x <= 100000 {
		p.DanmakuLimit = &x
		n++
	}
	return n
}

const syncPath = "/api/local-settings-sync"

type cloudSettings struct {
	Payload *struct {
		Version   int
		Data      map[string]string
		UpdatedAt int64
	}
	UpdatedAt *int64
}

// The server sends an explicit null for an empty backup. Missing keys may
// mean an unrelated response and must never authorize overwriting a copy.
func (c *cloudSettings) UnmarshalJSON(raw []byte) error {
	type alias cloudSettings
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if _, ok := fields["payload"]; !ok {
		return errors.New("未收到云端副本，已取消上传")
	}
	return json.Unmarshal(raw, (*alias)(c))
}

// Keep metadata and positions of web-only modules while ordering the
// Android modules within the remaining slots.
func mergeHomeModules(raw string, modules []homeModule) (string, error) {
	type entry map[string]json.RawMessage
	var previous []entry
	bad := errors.New("云端首页格式不兼容")
	if raw != "" && (json.Unmarshal([]byte(raw), &previous) != nil || previous == nil) {
		return "", bad
	}
	known := make(map[string]bool, len(modules))
	for _, m := range modules {
		known[m.ID] = true
	}
	fields := make(map[string]entry, len(previous))
	var slots []entry
	for _, old := range previous {
		var id string
		if json.Unmarshal(old["id"], &id) != nil || id == "" || fields[id] != nil {
			return "", bad
		}
		fields[id] = old
		if known[id] {
			old = nil
		}
		slots = append(slots, old)
	}
	fill := func(m homeModule, index int) entry {
		item := fields[m.ID]
		if item == nil {
			item = entry{}
		}
		item["id"], _ = json.Marshal(m.ID)
		item["enabled"], _ = json.Marshal(m.Enabled)
		item["order"], _ = json.Marshal(index)
		if _, ok := item["name"]; !ok {
			item["name"], _ = json.Marshal(m.Name)
		}
		return item
	}
	next := 0
	for i, e := range slots {
		if e == nil {
			slots[i] = fill(modules[next], i)
			next++
		}
	}
	for _, m := range modules[next:] {
		slots = append(slots, fill(m, len(slots)))
	}
	b, err := json.Marshal(slots)
	return string(b), err
}

func mergePhoneSettings(current cloudSettings, p settings) (map[string]string, error) {
	data := map[string]string{}
	if v := current.Payload; v != nil {
		if v.Version != 1 || v.Data == nil {
			return nil, errors.New("云端副本格式不兼容")
		}
		for k, value := range v.Data {
			data[k] = value
		}
	} else if current.UpdatedAt != nil {
		return nil, errors.New("云端副本损坏，未覆盖")
	}
	for k, v := range phoneCloudFlags(&p) {
		data[k] = strconv.FormatBool(*v)
	}
	data["exactSearch"] = strconv.FormatBool(p.ExactSearch)
	data["defaultAggregateSearch"] = strconv.FormatBool(p.AggregateSearch)
	data[continueWatchingKey] = strconv.FormatBool(!p.HideContinueWatching)
	data["quickForwardSeconds"] = strconv.FormatInt(p.quickSeconds(), 10)
	data["seekStepSeconds"] = strconv.FormatInt(p.seekSeconds(), 10)
	data["danmakuMaxCount"] = strconv.Itoa(p.commentLimit())
	if p.DisableDanmaku != nil {
		data["disableAutoLoadDanmaku"] = strconv.FormatBool(*p.DisableDanmaku)
	}
	if len(p.HomeModules) > 0 {
		merged, err := mergeHomeModules(data["homeModules"], normalizeHomeModules(p.HomeModules))
		if err != nil {
			return nil, err
		}
		data["homeModules"] = merged
	}
	return data, nil
}

func (c *apiClient) savePhoneCloud(ctx context.Context, p settings) error {
	current, err := requestJSON[cloudSettings](ctx, c, syncPath)
	if err != nil {
		return err
	}
	data, err := mergePhoneSettings(current, p)
	if err != nil {
		return err
	}
	payload := map[string]any{"version": 1, "data": data, "updatedAt": time.Now().UnixMilli()}
	raw, _ := json.Marshal(payload)
	if len(raw) > 64*1024 {
		return errors.New("设置超过 64 KB")
	}
	b, err := c.do(ctx, http.MethodPut, syncPath, map[string]any{"payload": payload})
	if err != nil {
		return err
	}
	var result struct{ OK bool }
	if json.Unmarshal(b, &result) != nil || !result.OK {
		return errors.New("服务器未确认备份")
	}
	return nil
}

func (a *app) uploadPhoneSettings(page context.Context, busy *ui.Signal[bool], status *ui.Signal[string]) {
	confirm := ui.NewSignal(false)
	ui.Button("备份本机共享设置").Style(touchStyle, s.Width(s.Fill)).Disabled(busy).OnClick(func() { confirm.Set(true) })
	ui.AlertDialog(confirm, "备份本机共享设置", "合并最新云端副本，覆盖共享的首页、搜索、直播、播放和弹幕偏好。请避免其他设备同时保存。不会上传账号或观看历史。", ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "确认备份", OnClick: func() {
		if busy.Peek() {
			return
		}
		busy.Set(true)
		status.Set("")
		p := a.store.loadSettings()
		ctx, cancel := context.WithTimeout(page, 20*time.Second)
		a.runRequest(ctx, cancel, func(ctx context.Context, c *apiClient) func() {
			err := c.savePhoneCloud(ctx, p)
			return func() {
				busy.Set(false)
				if err != nil {
					status.Set(fmt.Sprint("备份失败，", humanError(err)))
					return
				}
				status.Set("已合并备份共享设置")
			}
		})
	}})
}
