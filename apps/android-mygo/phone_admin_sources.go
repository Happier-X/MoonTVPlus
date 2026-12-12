package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func themeSection() siteSection {
	return siteSection{"个性化配置", "背景支持每行一个网址。Android 只显示 HTTPS 图片。", []siteField{
		{key: "loginBackgroundImage", kind: "lines", label: "登录背景"},
		{key: "registerBackgroundImage", kind: "lines", label: "注册背景"},
		{key: "homeBackgroundImage", kind: "lines", label: "首页背景"},
		{key: "loadingStyle", label: "加载样式", kind: "select", choices: []string{"classic", "grid", "talisman"}},
		{key: "rateBadgeStyle", label: "评分样式", kind: "select", choices: []string{"default", "flag", "medal"}},
		{key: "progressThumbType", label: "进度滑块", kind: "select", choices: []string{"default", "preset", "custom"}},
		{key: "progressThumbPresetId", label: "预设滑块 ID"},
		{key: "progressThumbCustomUrl", label: "自定义滑块地址"},
		{key: "enableCache", label: "网页样式缓存", kind: "flag"},
		{key: "cacheMinutes", label: "缓存分钟", kind: "number"},
	}}
}
func (d adminSnapshot) entries(kind string) []adminSource {
	switch kind {
	case "source":
		return d.Config.SourceConfig
	case "live":
		return d.Config.LiveConfig
	case "web-live":
		return d.Config.WebLiveConfig
	case "category":
		return d.Config.CustomCategories
	}
	return nil
}
func adminPatch(data, current adminSnapshot, kind string, values map[string]any) (any, error) {
	if data.Role != current.Role || (data.Role != "admin" && data.Role != "owner") {
		return nil, errors.New("管理权限已变更")
	}
	switch kind {
	case "theme":
		for _, key := range []string{"loginBackgroundImage", "registerBackgroundImage", "homeBackgroundImage"} {
			if value, ok := values[key].(string); ok {
				for _, line := range strings.Split(value, "\n") {
					raw := strings.TrimSpace(line)
					if raw != "" && !sourceAddress(raw) {
						return nil, errors.New("每行需填写有效的 HTTP 或 HTTPS 图片地址")
					}
				}
			}
		}
		cfg := current.Config.ThemeConfig
		if cfg == nil {
			cfg = map[string]json.RawMessage{}
		}
		patch, err := mergeSiteFields(data.Config.ThemeConfig, cfg, values)
		if err != nil {
			return nil, err
		}
		// The theme endpoint replaces the entire section and requires the CSS fields.
		for key, value := range map[string]any{"enableBuiltInTheme": false, "builtInTheme": "", "customCSS": "", "enableCache": false, "cacheMinutes": 60} {
			if _, ok := patch[key]; !ok {
				patch[key], _ = json.Marshal(value)
			}
		}
		return patch, nil
	case "category", "live", "web-live", "source":
		if !reflect.DeepEqual(data.entries(kind), current.entries(kind)) || kind == "web-live" && data.Config.WebLiveEnabled != current.Config.WebLiveEnabled {
			return nil, errors.New("配置已变更，请刷新后重试")
		}
		return values, nil
	}
	return nil, errors.New("未知管理分区")
}

func (a *app) applyAdminChange(data adminSnapshot, t mobileTask, refresh func(), kind string, values map[string]any) {
	if t.busy.Peek() {
		return
	}
	t.busy.Set(true)
	t.status.Set("")
	ctx, cancel := context.WithTimeout(t.ctx, 30*time.Second)
	a.runRequest(ctx, cancel, func(ctx context.Context, c *apiClient) func() {
		current, err := c.adminState(ctx, data.Role)
		if err == nil {
			var patch any
			patch, err = adminPatch(data, current, kind, values)
			if err == nil {
				var b []byte
				b, err = c.do(ctx, "POST", "/api/admin/"+kind, patch)
				var result struct{ OK, Success bool }
				if err == nil && (json.Unmarshal(b, &result) != nil || !(result.OK || result.Success)) {
					err = errors.New("站点未确认修改")
				}
			}
		}
		return func() {
			t.busy.Set(false)
			if err != nil {
				t.status.Set(humanError(err))
				return
			}
			t.status.Set("配置已保存，重新登录后刷新本机站点配置")
			refresh()
		}
	})
}

func sourceAddress(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}
func (item adminSource) identity(kind string) string {
	if kind == "category" {
		return item.Query + ":" + item.Type
	}
	return item.Key
}
func (item adminSource) action(kind, action string) map[string]any {
	if kind == "category" {
		return map[string]any{"action": action, "query": item.Query, "type": item.Type}
	}
	return map[string]any{"action": action, "key": item.Key}
}
func (a *app) sourceSections(data adminSnapshot, t mobileTask, refresh func()) {
	for _, section := range []struct{ kind, title string }{{"source", "视频源配置"}, {"live", "电视直播源配置"}, {"web-live", "网络直播配置"}, {"category", "分类配置"}} {
		kind := section.kind
		items := data.entries(kind)
		visible := ui.NewSignal(false)
		ui.Button(fmt.Sprintf("%s · %d", section.title, len(items))).Style(touchStyle, s.Width(s.Fill)).Disabled(t.busy).OnClick(func() { visible.Set(!visible.Peek()) })
		ui.Show(visible, func() {
			submit := func(values map[string]any) { a.applyAdminChange(data, t, refresh, kind, values) }
			if kind == "web-live" {
				label := "开启网络直播"
				if data.Config.WebLiveEnabled {
					label = "关闭网络直播"
				}
				confirmedAdminAction(t, label, "确认"+label+"？此操作影响全站。", func() { submit(map[string]any{"action": "toggleEnabled", "enabled": !data.Config.WebLiveEnabled}) })
			}
			sourceEditor(kind, adminSource{}, true, t, submit)
			search := ui.NewSignal("")
			ui.TextInput(search).Placeholder("按名称或标识查找").Label(section.title+"搜索").Style(s.Width(s.Fill), s.MinHeight(44))
			ui.Dynamic(func() {
				q := strings.ToLower(strings.TrimSpace(search.Get()))
				for i, item := range items {
					key := item.identity(kind)
					if key == "" || !strings.Contains(strings.ToLower(item.Name+" "+key), q) {
						continue
					}
					expanded := ui.NewSignal(false)
					label := firstNonempty(item.Name, key)
					if item.Disabled {
						label += " · 已停用"
					}
					ui.Button(label).Style(touchStyle, s.Width(s.Fill)).OnClick(func() { expanded.Set(!expanded.Peek()) })
					ui.Show(expanded, func() {
						ui.Text(key + " · " + item.From).Style(mutedStyle)
						ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
							op, text := "disable", "停用"
							if item.Disabled {
								op, text = "enable", "启用"
							}
							confirmedAdminAction(t, text, "确认"+text+"「"+label+"」？", func() { submit(item.action(kind, op)) })
							if item.From == "custom" {
								confirmedAdminAction(t, "删除", "确认删除「"+label+"」？此操作不可撤销。", func() { submit(item.action(kind, "delete")) })
							}
							for _, dir := range []int{-1, 1} {
								j := i + dir
								if j < 0 || j >= len(items) || q != "" {
									continue
								}
								move := "上移"
								if dir > 0 {
									move = "下移"
								}
								confirmedAdminAction(t, move, "确认"+move+"「"+label+"」？", func() {
									var order []string
									seen := map[string]bool{}
									for _, v := range items {
										id := v.identity(kind)
										if id == "" || seen[id] {
											t.status.Set("源标识异常，无法安全排序")
											return
										}
										seen[id] = true
										order = append(order, id)
									}
									order[i], order[j] = order[j], order[i]
									field := "order"
									if kind == "web-live" {
										field = "keys"
									}
									submit(map[string]any{"action": "sort", field: order})
								})
							}
						})
						if kind == "source" {
							action := "启用代理"
							if string(item.ProxyMode) == "true" {
								action = "关闭代理"
							}
							confirmedAdminAction(t, action, "确认对「"+label+"」"+action+"？", func() { submit(item.action(kind, "toggle_proxy_mode")) })
							weight := ui.NewSignal(strconv.FormatFloat(item.Weight, 'f', -1, 64))
							ui.TextInput(weight).Label("优选权重").Style(s.Width(s.Fill), s.MinHeight(44))
							confirmedAdminAction(t, "保存权重", "修改「"+label+"」的优选权重？", func() {
								n, err := strconv.Atoi(weight.Peek())
								if err != nil || n < 0 || n > 100 {
									t.status.Set("权重需为 0 到 100 的整数")
									return
								}
								submit(map[string]any{"action": "batch_update_weights", "weights": []map[string]any{{"key": item.Key, "weight": n}}})
							})
						}
						if kind == "live" {
							ui.Text("当前代理 " + string(item.ProxyMode)).Style(mutedStyle)
							ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
								for _, mode := range []struct{ key, label string }{{"full", "全量代理"}, {"m3u8-only", "仅清单"}, {"direct", "直连"}} {
									confirmedAdminAction(t, mode.label, "确认将「"+label+"」切换为"+mode.label+"？", func() {
										body := item.action(kind, "set_proxy_mode")
										body["proxyMode"] = mode.key
										submit(body)
									})
								}
							})
						}
						if item.From == "custom" && kind != "category" {
							sourceEditor(kind, item, false, t, submit)
						}
					})
				}
			})
		})
	}
}
func sourceEditor(kind string, item adminSource, adding bool, t mobileTask, submit func(map[string]any)) {
	label, op := "编辑", "edit"
	if adding {
		label, op = "新增", "add"
	} else if kind == "source" {
		op = "update"
	}
	show := ui.NewSignal(false)
	ui.Button(label).Style(touchStyle).Disabled(t.busy).OnClick(func() { show.Set(!show.Peek()) })
	ui.Show(show, func() {
		fields := map[string]*ui.Signal[string]{}
		field := func(key, text, raw string) {
			ui.Text(text).Style(mutedStyle)
			value := ui.NewSignal(raw)
			fields[key] = value
			ui.TextInput(value).Autocorrect(false).ReadOnly(t.busy).Label(text).Style(s.Width(s.Fill), s.MinHeight(44))
		}
		if adding && (kind == "source" || kind == "live") {
			field("key", "唯一标识", "")
		}
		field("name", "名称", item.Name)
		switch kind {
		case "source":
			field("api", "接口地址", item.API)
			field("detail", "详情地址（可选）", item.Detail)
		case "live":
			field("url", "直播清单", item.URL)
			field("ua", "User-Agent（可选）", item.UA)
			field("epg", "节目单（可选）", item.EPG)
		case "category":
			fields["type"] = ui.NewSignal("movie")
			ui.Select(fields["type"], []string{"movie", "tv"}).Label("分类类型").Style(touchStyle)
			field("query", "查询词", item.Query)
		case "web-live":
			fields["platform"] = ui.NewSignal(firstNonempty(item.Platform, "huya"))
			ui.Select(fields["platform"], []string{"huya", "bilibili", "douyin"}).Label("平台").Style(touchStyle)
			field("roomId", "房间号", item.RoomID)
		}
		confirmedAdminAction(t, "保存"+label, "确认提交当前配置？此操作影响全站。", func() {
			body := map[string]any{"action": op}
			if !adding {
				body["key"] = item.Key
			}
			for key, signal := range fields {
				value := strings.TrimSpace(signal.Peek())
				if value == "" && key != "detail" && key != "ua" && key != "epg" {
					t.status.Set("请填写必填项")
					return
				}
				if value != "" && (key == "api" || key == "detail" || key == "url" || key == "epg") && !sourceAddress(value) {
					t.status.Set("请输入有效的 HTTP 或 HTTPS 地址")
					return
				}
				body[key] = value
			}
			submit(body)
		})
	})
}
