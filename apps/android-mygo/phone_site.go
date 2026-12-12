package main

import (
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type siteField struct {
	key, label, kind string
	choices          []string
}
type siteSection struct {
	title, help string
	fields      []siteField
}

func siteSections(groups []adminGroup) []siteSection {
	text := func(k, l string) siteField { return siteField{key: k, label: l} }
	flag := func(k, l string) siteField { return siteField{key: k, label: l, kind: "flag"} }
	number := func(k, l string) siteField { return siteField{key: k, label: l, kind: "number"} }
	secret := func(k, l string) siteField { return siteField{key: k, label: l, kind: "secret"} }
	selectOne := func(k, l string, choices ...string) siteField {
		return siteField{key: k, label: l, kind: "select", choices: choices}
	}
	tags := []string{""}
	for _, g := range groups {
		if g.Name != "" {
			tags = append(tags, g.Name)
		}
	}
	return []siteSection{
		{"名称、公告与浏览设置", "", []siteField{
			text("SiteName", "站点名称"), text("Announcement", "公告"), selectOne("AnnouncementDisplayMode", "公告显示", "once", "every"),
			number("SearchDownstreamMaxPage", "搜索最大页数"), number("SiteInterfaceCacheTime", "接口缓存秒数"),
			flag("FluidSearch", "流式搜索"), flag("EnableComments", "豆瓣评论"), flag("DisableYellowFilter", "关闭内容过滤"),
			selectOne("LocalSettingsSyncMode", "偏好同步", "off", "manual", "auto"),
			selectOne("BannerDataSource", "轮播来源", "Douban", "TMDB", "TX"), selectOne("RecommendationDataSource", "推荐来源", "Mixed", "Douban", "TMDB"),
		}},
		{"注册与验证", "开放注册会允许新用户加入。未分组时默认拥有全部功能权限。启用验证前请核实站点密钥，避免无法登录。", []siteField{
			flag("EnableRegistration", "开放注册"), selectOne("DefaultUserTags", "新用户默认组", tags...),
			flag("RequireRegistrationInviteCode", "注册需要邀请码"), secret("RegistrationInviteCode", "邀请码"),
			flag("LoginRequireTurnstile", "登录验证"), flag("RegistrationRequireTurnstile", "注册验证"),
			text("TurnstileSiteKey", "Turnstile 站点密钥"), secret("TurnstileSecretKey", "Turnstile 服务端密钥"),
		}},
		{"OIDC 登录", "仅填写可信身份提供方的 HTTPS 地址。站点会向令牌端点发送客户端密钥。", []siteField{
			flag("EnableOIDCLogin", "启用 OIDC 登录"), flag("EnableOIDCRegistration", "允许 OIDC 注册"),
			text("OIDCIssuer", "签发方"), text("OIDCAuthorizationEndpoint", "授权端点"), text("OIDCTokenEndpoint", "令牌端点"),
			text("OIDCUserInfoEndpoint", "用户信息端点"), text("OIDCClientId", "客户端 ID"), secret("OIDCClientSecret", "客户端密钥"),
			text("OIDCButtonText", "登录按钮文字"), number("OIDCMinTrustLevel", "LinuxDo 最低信任等级（0–4）"),
		}},
		{"豆瓣与弹幕", "", []siteField{
			selectOne("DoubanProxyType", "豆瓣数据", "direct", "cors-proxy-zwei", "cmliussss-cdn-tencent", "cmliussss-cdn-ali", "custom"),
			text("DoubanProxy", "豆瓣自定义代理"), selectOne("DoubanImageProxyType", "图片代理", "server", "cmliussss-cdn-tencent", "cmliussss-cdn-ali", "custom", "direct", "img3"),
			text("DoubanImageProxy", "图片自定义代理"), flag("DanmakuAutoLoadDefault", "默认加载弹幕"),
			selectOne("DanmakuSourceType", "弹幕来源", "builtin", "custom"), text("DanmakuApiBase", "弹幕接口"), secret("DanmakuApiToken", "弹幕令牌"),
		}},
		{"TMDB、Bangumi 与 LiveChart", "", []siteField{
			secret("TMDBApiKey", "TMDB API 密钥"), text("TMDBProxy", "TMDB 代理"), text("TMDBReverseProxy", "TMDB 反向代理"), text("TMDBImageBaseUrl", "TMDB 图片地址"),
			selectOne("BangumiDataSource", "Bangumi 来源", "direct", "server-proxy", "custom-baseurl", "sakura"),
			text("BangumiApiBaseUrl", "Bangumi 接口"), text("BangumiImageBaseUrl", "Bangumi 图片地址"), text("BangumiProxy", "Bangumi 代理"), text("LiveChartProxy", "LiveChart 代理"),
		}},
	}
}

func validateSiteChanges(cfg map[string]json.RawMessage, changes map[string]any, groups []adminGroup) error {
	value := func(k string) string { return strings.TrimSpace(configValue[string](cfg, k)) }
	on := func(k string) bool { return configValue[bool](cfg, k) }
	for k := range changes {
		switch k {
		case "SiteName":
			if value(k) == "" {
				return errors.New("站点名称不能为空")
			}
		case "RegistrationInviteCode", "RequireRegistrationInviteCode", "EnableRegistration":
			if on("RequireRegistrationInviteCode") && value("RegistrationInviteCode") == "" {
				return errors.New("请填写注册邀请码")
			}
		case "DefaultUserTags":
			for _, name := range configValue[[]string](cfg, k) {
				if !slices.ContainsFunc(groups, func(g adminGroup) bool { return g.Name == name }) {
					return errors.New("用户组已变化，请刷新")
				}
			}
		case "LoginRequireTurnstile", "RegistrationRequireTurnstile", "TurnstileSiteKey", "TurnstileSecretKey":
			if (on("LoginRequireTurnstile") || on("RegistrationRequireTurnstile")) && (value("TurnstileSiteKey") == "" || value("TurnstileSecretKey") == "") {
				return errors.New("开启验证需填写两项 Turnstile 密钥")
			}
		case "OIDCMinTrustLevel":
			if n := configValue[int](cfg, k); n < 0 || n > 4 {
				return errors.New("信任等级应为 0 到 4")
			}
		}
		if strings.HasPrefix(k, "OIDC") || strings.HasPrefix(k, "EnableOIDC") {
			active := on("EnableOIDCLogin")
			for _, key := range []string{"OIDCAuthorizationEndpoint", "OIDCTokenEndpoint", "OIDCUserInfoEndpoint", "OIDCIssuer"} {
				if value(key) == "" && (!active || key == "OIDCIssuer") {
					continue
				}
				if _, edited := changes[key]; !active && !edited {
					continue
				}
				u, err := url.Parse(value(key))
				if err != nil || u.Hostname() == "" || u.Scheme != "https" || u.User != nil || u.Fragment != "" {
					return errors.New("请检查 OIDC 身份提供方和三个 HTTPS 端点")
				}
			}
			if active && (value("OIDCClientId") == "" || value("OIDCClientSecret") == "") {
				return errors.New("请填写 OIDC 客户端 ID 和密钥")
			}
		}
	}
	return nil
}

func (f siteField) initial(cfg map[string]json.RawMessage) string {
	if f.key == "DefaultUserTags" {
		if groups := configValue[[]string](cfg, f.key); len(groups) > 0 {
			return groups[0]
		}
		return ""
	}
	switch f.kind {
	case "flag":
		return strconv.FormatBool(configValue[bool](cfg, f.key))
	case "number":
		return strconv.Itoa(configValue[int](cfg, f.key))
	}
	return configValue[string](cfg, f.key)
}

func (f siteField) parse(raw string) (any, error) {
	if f.key == "DefaultUserTags" {
		if raw == "" {
			return []string{}, nil
		}
		return []string{raw}, nil
	}
	switch f.kind {
	case "flag":
		return strconv.ParseBool(raw)
	case "number":
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || n < 0 {
			return nil, errors.New(f.label + "需为非负整数")
		}
		return n, nil
	case "secret":
		if f.key != "RegistrationInviteCode" {
			return raw, nil
		}
	}
	return strings.TrimSpace(raw), nil
}

func (f siteField) option(value string) string {
	if f.key == "DefaultUserTags" && value != "" {
		return value
	}
	if translated, ok := map[string]string{"": "未设置", "true": "开", "false": "关", "once": "更新后一次", "every": "每次", "direct": "直连", "server": "服务器", "server-proxy": "服务器代理", "custom": "自定义", "custom-baseurl": "自定义地址", "sakura": "桜色镜像站", "off": "关闭", "manual": "手动", "auto": "自动", "Mixed": "混合", "Douban": "豆瓣", "builtin": "内置", "cmliussss-cdn-tencent": "腾讯云 CDN", "cmliussss-cdn-ali": "阿里云 CDN"}[value]; ok {
		return translated
	}
	return value
}

func (a *app) siteFields(data adminSnapshot, t mobileTask, refresh func()) {
	render := func(section siteSection, cfg map[string]json.RawMessage, theme bool) {
		show := ui.NewSignal(false)
		ui.Button(section.title).Style(touchStyle, s.Width(s.Fill)).Disabled(t.busy).OnClick(func() { show.Set(!show.Peek()) })
		ui.Show(show, func() {
			if section.help != "" {
				ui.Text(section.help).Style(mutedStyle)
			}
			inputs := map[string]*ui.Signal[string]{}
			for _, f := range section.fields {
				value := ui.NewSignal(f.initial(cfg))
				inputs[f.key] = value
				if f.kind == "flag" || f.kind == "select" {
					expanded := ui.NewSignal(false)
					ui.Button(func() string { return f.label + " · " + f.option(value.Get()) }).Style(touchStyle, s.Width(s.Fill)).Disabled(t.busy).OnClick(func() {
						if f.kind == "flag" {
							value.Set(strconv.FormatBool(value.Peek() != "true"))
							return
						}
						expanded.Set(!expanded.Peek())
					})
					ui.Show(expanded, func() {
						for _, option := range f.choices {
							ui.Button(f.option(option)).Style(touchStyle, s.Width(s.Fill)).Disabled(t.busy).OnClick(func() { value.Set(option); expanded.Set(false) })
						}
					})
				} else {
					ui.Text(f.label).Style(mutedStyle)
					if f.kind == "lines" {
						ui.TextArea(value).ReadOnly(t.busy).Label(f.label).Style(s.Width(s.Fill), s.Height(104))
						continue
					}
					ui.TextInput(value).Password(f.kind == "secret").Autocorrect(false).ReadOnly(t.busy).Label(f.label).Style(s.Width(s.Fill), s.MinHeight(44))
				}
			}
			confirmedAdminAction(t, "保存"+section.title, "确认保存「"+section.title+"」？变更会影响全站用户，刷新将清除其他区未保存的修改。", func() {
				values := map[string]any{}
				for _, f := range section.fields {
					raw := inputs[f.key].Peek()
					if raw == f.initial(cfg) {
						continue
					}
					value, err := f.parse(raw)
					if err != nil {
						t.status.Set(err.Error())
						return
					}
					values[f.key] = value
				}
				if len(values) == 0 {
					t.status.Set("没有修改")
					return
				}
				if theme {
					a.applyAdminChange(data, t, refresh, "theme", values)
				} else {
					a.saveSiteFields(data, t, refresh, values)
				}
			})
		})
	}
	for _, section := range siteSections(data.Config.UserConfig.Tags) {
		render(section, data.Config.SiteConfig, false)
	}
	render(themeSection(), data.Config.ThemeConfig, true)
}
