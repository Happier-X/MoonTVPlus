package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type integration map[string]any
type integrationField struct{ key, label, kind string }

var staleAdmin = errors.New("角色或配置已变化，请刷新后重试")

func integrationFields(kind string) []integrationField {
	switch kind {
	case "email":
		return []integrationField{
			{"enabled", "邮件服务", "flag"}, {"provider", "邮件服务商", "smtp|resend"},
			{"smtp.host", "SMTP 服务器", ""}, {"smtp.port", "SMTP 端口", "number"}, {"smtp.secure", "使用 TLS", "flag"},
			{"smtp.user", "SMTP 用户名", "secret"}, {"smtp.password", "SMTP 密码", "secret"}, {"smtp.from", "SMTP 发件人", ""},
			{"resend.apiKey", "Resend 密钥", "secret"}, {"resend.from", "Resend 发件人", ""},
		}
	case "telegram":
		return []integrationField{
			{"enabled", "Telegram 服务", "flag"}, {"botUsername", "机器人用户名", ""}, {"botToken", "机器人令牌", "secret"}, {"webhookSecret", "Webhook 密钥", "secret"},
			{"apiProxy", "API 代理", "privateURL"}, {"apiBaseUrl", "API 地址", "privateURL"},
			{"loginEnabled", "允许登录", "flag"}, {"bindingEnabled", "允许绑定", "flag"}, {"registrationEnabled", "允许注册", "flag"},
			{"notificationsEnabled", "允许通知", "flag"}, {"defaultNotifications", "默认通知", "flag"},
		}
	case "ai":
		fields := []integrationField{
			{"Enabled", "AI 问片", "flag"}, {"Provider", "主模型服务", "openai|claude|custom"}, {"EnableStreaming", "流式回复", "flag"},
			{"EnableHomepageEntry", "首页入口", "flag"}, {"EnableVideoCardEntry", "影片卡入口", "flag"}, {"EnablePlayPageEntry", "播放页入口", "flag"},
			{"EnableAIComments", "AI 评论", "flag"}, {"EnableAICommentsToolMode", "AI 评论工具模式", "flag"},
			{"DefaultMessageNoVideo", "通用欢迎语", "lines"}, {"DefaultMessageWithVideo", "影片欢迎语", "lines"},
			{"EnableDecisionModel", "决策模型", "flag"}, {"DecisionProvider", "决策服务", "openai|claude|custom"},
			{"EnableWebSearch", "联网搜索", "flag"}, {"WebSearchProvider", "搜索服务", "tavily|serper|serpapi|bing"},
			{"TavilyApiKey", "Tavily 密钥", "secret"}, {"SerperApiKey", "Serper 密钥", "secret"}, {"SerpApiKey", "SerpAPI 密钥", "secret"},
			{"EnableNewMode", "工具调用", "flag"}, {"NewProtocol", "工具协议", "openai-completions|openai-responses|claude"},
			{"MaxContext", "最大上下文", "number"}, {"CompressThreshold", "压缩阈值百分比", "number"}, {"Temperature", "温度", "number"}, {"MaxTokens", "最大输出长度", "number"}, {"SystemPrompt", "系统提示词", "lines"},
		}
		for _, prefix := range []string{"", "Decision"} {
			for _, provider := range []string{"OpenAI", "Claude", "Custom"} {
				label := provider
				if prefix != "" {
					label = "决策 " + label
				}
				key := prefix + provider
				fields = append(fields, integrationField{key + "Model", label + " 模型", ""}, integrationField{key + "BaseURL", label + " 地址", "privateURL"}, integrationField{key + "ApiKey", label + " 密钥", "secret"})
			}
		}
		return fields
	}
	return nil
}

func (d adminSnapshot) service(kind string) integration {
	switch kind {
	case "ai":
		return d.Config.AIConfig
	case "email":
		return d.Config.EmailConfig
	case "telegram":
		return d.Config.TelegramConfig
	}
	return nil
}
func (cfg integration) value(key string) string {
	parent, sub, nested := strings.Cut(key, ".")
	var value any
	if nested {
		m, _ := cfg[parent].(map[string]any)
		value = m[sub]
	} else {
		value = cfg[key]
	}
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}
func (f integrationField) masked() bool { return f.kind == "secret" || f.kind == "privateURL" }
func (f integrationField) initial(cfg integration) string {
	if f.masked() {
		return ""
	}
	if s := cfg.value(f.key); s != "" {
		return s
	}
	if f.kind == "flag" {
		switch f.key {
		case "loginEnabled", "bindingEnabled", "notificationsEnabled", "defaultNotifications", "EnableStreaming", "EnableNewMode":
			return "true"
		}
		return "false"
	}
	if strings.Contains(f.kind, "|") {
		return strings.Split(f.kind, "|")[0]
	}
	return ""
}
func (f integrationField) parse(raw string) (any, error) {
	bad := fmt.Errorf("请检查%s", f.label)
	switch f.kind {
	case "flag":
		if raw != "true" && raw != "false" {
			return nil, bad
		}
		return raw == "true", nil
	case "privateURL":
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
			return nil, bad
		}
	case "secret":
		if strings.TrimSpace(raw) == "" || raw == "******" {
			return nil, bad
		}
	case "number":
		n, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsInf(n, 0) || math.IsNaN(n) || n < 0 {
			return nil, bad
		}
		switch f.key {
		case "Temperature":
			if n > 2 {
				return nil, bad
			}
		case "CompressThreshold":
			if n > 100 {
				return nil, bad
			}
		default:
			if n == 0 || math.Trunc(n) != n || n > 1<<30 || f.key == "smtp.port" && n > 65535 {
				return nil, bad
			}
		}
		return n, nil
	default:
		if strings.Contains(f.kind, "|") && !strings.Contains("|"+f.kind+"|", "|"+raw+"|") {
			return nil, bad
		}
	}
	return raw, nil
}

func servicePatch(old, current adminSnapshot, kind string, changes map[string]string) (any, error) {
	fields := integrationFields(kind)
	if len(fields) == 0 || old.Role != current.Role || old.Role != "owner" && old.Role != "admin" || !reflect.DeepEqual(old.service(kind), current.service(kind)) {
		return nil, staleAdmin
	}
	cfg := integration{}
	for k, v := range current.service(kind) {
		if group, ok := v.(map[string]any); ok {
			clone := map[string]any{}
			for key, val := range group {
				clone[key] = val
			}
			cfg[k] = clone
		} else {
			cfg[k] = v
		}
	}
	edited := 0
	for _, f := range fields {
		raw, ok := changes[f.key]
		if !ok || raw == f.initial(current.service(kind)) {
			if kind == "ai" && f.kind == "flag" && cfg[f.key] == nil {
				cfg[f.key] = f.initial(nil) == "true"
			}
			if kind == "telegram" && f.kind == "flag" && cfg[f.key] == nil {
				cfg[f.key] = f.initial(nil) == "true"
			}
			continue
		}
		val, err := f.parse(raw)
		if err != nil {
			return nil, err
		}
		key, sub, nested := strings.Cut(f.key, ".")
		if nested {
			group, _ := cfg[key].(map[string]any)
			if group == nil {
				group = map[string]any{}
				cfg[key] = group
			}
			group[sub] = val
		} else {
			cfg[key] = val
		}
		edited++
	}
	if edited == 0 {
		return nil, errors.New("没有修改")
	}
	// Do not redirect previously stored credentials to an edited endpoint.
	for _, f := range fields {
		if f.kind != "privateURL" && f.key != "smtp.host" {
			continue
		}
		if current.service(kind).value(f.key) == cfg.value(f.key) {
			continue
		}
		secret := strings.TrimSuffix(f.key, "BaseURL") + "ApiKey"
		if kind == "telegram" {
			secret = "botToken"
		} else if kind == "email" {
			secret = "smtp.password"
		}
		if current.service(kind).value(secret) != "" && changes[secret] == "" {
			return nil, errors.New("修改服务地址时需重新输入对应密钥或密码")
		}
	}
	if kind == "ai" {
		return cfg, nil
	}
	if kind == "email" && cfg["provider"] == nil {
		cfg["provider"] = "smtp"
	}
	// The server understands these masks, so do not retransmit old secrets.
	for _, k := range []string{"botToken", "webhookSecret", "smtp.password", "resend.apiKey"} {
		if cfg.value(k) == "" || changes[k] != "" {
			continue
		}
		if obj, sub, ok := strings.Cut(k, "."); ok {
			cfg[obj].(map[string]any)[sub] = "******"
		} else {
			cfg[k] = "******"
		}
	}
	return map[string]any{"action": "save", "config": cfg}, nil
}

func (a *app) advancedAdmin(data adminSnapshot, t mobileTask, refresh func()) {
	if (data.Role != "owner" && data.Role != "admin") || !strings.HasPrefix(a.api.base, "https://") {
		return
	}
	for _, section := range []struct{ label, kind string }{{"AI 问片配置", "ai"}, {"邮件配置", "email"}, {"Telegram 配置", "telegram"}} {
		open := ui.NewSignal(false)
		ui.Button(section.label).Style(touchStyle, s.Width(s.Fill)).Disabled(t.busy).OnClick(func() { open.Set(!open.Peek()) })
		ui.Show(open, func() {
			cfg := data.service(section.kind)
			ui.Text("敏感字段不回显。留空沿用原值，修改服务地址需重新输入凭据。").Style(mutedStyle)
			fields := integrationFields(section.kind)
			inputs := map[string]*ui.Signal[string]{}
			for _, f := range fields {
				input := ui.NewSignal(f.initial(cfg))
				inputs[f.key] = input
				if f.kind == "flag" {
					ui.Button(func() string {
						if input.Get() == "true" {
							return f.label + " · 开"
						}
						return f.label + " · 关"
					}).Style(touchStyle, s.Width(s.Fill)).Disabled(t.busy).OnClick(func() { input.Set(strconv.FormatBool(input.Peek() != "true")) })
					continue
				}
				ui.Text(f.label).Style(mutedStyle)
				if strings.Contains(f.kind, "|") {
					ui.Select(input, strings.Split(f.kind, "|")).Label(f.label).Style(touchStyle)
					continue
				}
				if f.kind == "lines" {
					ui.TextArea(input).ReadOnly(t.busy).Label(f.label).Style(s.Width(s.Fill), s.Height(90))
					continue
				}
				ui.TextInput(input).Password(f.masked()).Autocorrect(false).ReadOnly(t.busy).Label(f.label).Style(s.Width(s.Fill), s.MinHeight(44))
			}
			confirmedAdminAction(t, "保存"+section.label, "变更将影响全站。确认保存并刷新配置？", func() {
				changes := map[string]string{}
				for _, f := range fields {
					value := inputs[f.key].Peek()
					if value != f.initial(cfg) {
						changes[f.key] = value
					}
					if f.masked() {
						inputs[f.key].Set("")
					}
				}
				a.adminMutation(data, t, refresh, section.kind, func(_ context.Context, _ *apiClient, current adminSnapshot) (any, error) {
					return servicePatch(data, current, section.kind, changes)
				})
			})
			t.feedback()
		})
	}
	a.adminScripts(data, t, refresh)
	if data.Role == "owner" {
		a.adminMigration(data, t)
	}
}

// Re-authorize on the server immediately before each write. Never send
// arbitrary response bodies into the UI or logs, even on server errors.
func (a *app) adminMutation(data adminSnapshot, t mobileTask, refresh func(), kind string, prepare func(context.Context, *apiClient, adminSnapshot) (any, error)) {
	if t.busy.Peek() || !strings.HasPrefix(a.api.base, "https://") {
		return
	}
	t.busy.Set(true)
	t.status.Set("")
	ctx, cancel := context.WithTimeout(t.ctx, 30*time.Second)
	a.runRequest(ctx, cancel, func(ctx context.Context, c *apiClient) func() {
		message := "无法验证管理权限，请刷新"
		current, err := c.adminState(ctx, data.Role)
		if err == nil {
			body, e := prepare(ctx, c, current)
			if e != nil {
				message = e.Error()
			} else {
				raw, e := c.do(ctx, "POST", "/api/admin/"+kind, body)
				var result struct{ OK, Success bool }
				message = "站点未确认修改，请检查配置和权限"
				if e == nil && json.Unmarshal(raw, &result) == nil && (result.OK || result.Success) {
					message = ""
				}
			}
		}
		return func() {
			t.busy.Set(false)
			if message != "" {
				t.status.Set(message)
				return
			}
			t.status.Set("已保存")
			refresh()
		}
	})
}

type scriptSummary struct {
	ID, Name, Key, Description, Version string
	Enabled                             bool
	UpdatedAt                           int64
}

func (c *apiClient) scriptSummaries(ctx context.Context) ([]scriptSummary, error) {
	// Decode metadata only. Never render, import, test or execute script bodies.
	list, err := requestJSON[struct{ Items []scriptSummary }](ctx, c, "/api/admin/source-script")
	if err != nil {
		return nil, errors.New("读取脚本列表失败")
	}
	return list.Items, nil
}

// The existing save endpoint requires the complete record. Re-read a disabled
// entry and preserve its key and script verbatim. The UI only holds metadata.
func (c *apiClient) scriptMetadata(ctx context.Context, expected scriptSummary, name, description string) (any, error) {
	name, description = strings.TrimSpace(name), strings.TrimSpace(description)
	if expected.Enabled || expected.ID == "" || expected.Key == "" || expected.UpdatedAt <= 0 || !strings.HasPrefix(c.base, "https://") {
		return nil, staleAdmin
	}
	if name == "" || len([]rune(name)) > 100 || len([]rune(description)) > 1000 || strings.ContainsAny(name, "\r\n") {
		return nil, errors.New("名称需为 1 至 100 个字符的单行文字，说明最多 1000 字")
	}
	if name == expected.Name && description == expected.Description {
		return nil, errors.New("名称和说明没有变化")
	}
	list, e := requestJSON[struct {
		Items []struct {
			scriptSummary
			Code string
		}
	}](ctx, c, "/api/admin/source-script")
	if e != nil {
		return nil, staleAdmin
	}
	for _, item := range list.Items {
		if item.scriptSummary == expected && item.Code != "" {
			return map[string]any{"action": "save", "id": item.ID, "key": item.Key, "name": name, "description": description, "enabled": false, "code": item.Code}, nil
		}
	}
	return nil, staleAdmin
}

func (a *app) scriptMetadataEditor(data adminSnapshot, t mobileTask, refresh func(), item scriptSummary) {
	edit := ui.NewSignal(false)
	ui.Button("编辑名称和说明").Style(touchStyle).Disabled(t.busy).OnClick(func() { edit.Set(!edit.Peek()) })
	ui.Show(edit, func() {
		name, desc := ui.NewSignal(item.Name), ui.NewSignal(item.Description)
		ui.TextInput(name).Label("脚本名称").Style(s.Width(s.Fill), s.MinHeight(44))
		ui.TextInput(desc).Placeholder("说明").Label("脚本说明").Style(s.Width(s.Fill), s.MinHeight(44))
		confirmedAdminAction(t, "保存脚本资料", "保存「"+item.Name+"」的名称和说明？站点将原样存回已有脚本并保持停用。", func() {
			title, description := name.Peek(), desc.Peek()
			a.adminMutation(data, t, refresh, "source-script", func(ctx context.Context, c *apiClient, _ adminSnapshot) (any, error) {
				return c.scriptMetadata(ctx, item, title, description)
			})
		})
	})
}

func (a *app) adminScripts(data adminSnapshot, t mobileTask, refresh func()) {
	open := ui.NewSignal(false)
	ui.Button("来源脚本管理").Style(touchStyle, s.Width(s.Fill)).OnClick(func() { open.Set(!open.Peek()) })
	ui.Show(open, func() {
		ui.Text("只管理站内已有脚本，仅启用自己审核过的可信来源。停用后可编辑名称和说明。").Style(mutedStyle)
		listPage(a, func(ctx context.Context, c *apiClient) ([]scriptSummary, error) { return c.scriptSummaries(ctx) }, refresh, func(items []scriptSummary) {
			for _, item := range items {
				if item.ID == "" {
					continue
				}
				ui.Text(item.Name+" · "+item.Key).Style(s.Width(s.Fill), s.FontWeight(s.Bold))
				if item.Version != "" {
					ui.Text("版本 " + item.Version).Style(mutedStyle)
				}
				if item.Description != "" {
					ui.Text(item.Description).Style(mutedStyle)
				}
				if !item.Enabled {
					a.scriptMetadataEditor(data, t, refresh, item)
				}
				ui.Row().Style(rowStyle).Children(func() {
					label := "启用"
					if item.Enabled {
						label = "停用"
					}
					for _, action := range []struct{ name, op string }{{label, "toggle_enabled"}, {"删除", "delete"}} {
						confirmedAdminAction(t, action.name, "确认"+action.name+"站内脚本「"+item.Name+"」？此操作影响全站。", func() {
							a.adminMutation(data, t, refresh, "source-script", func(ctx context.Context, c *apiClient, _ adminSnapshot) (any, error) {
								latest, err := c.scriptSummaries(ctx)
								if err == nil {
									for _, v := range latest {
										if v == item {
											return map[string]string{"id": item.ID, "action": action.op}, nil
										}
									}
								}
								return nil, staleAdmin
							})
						})
					}
				})
			}
		})
	})
}
