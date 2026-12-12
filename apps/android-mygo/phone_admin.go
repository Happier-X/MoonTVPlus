package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

type adminGroup struct {
	Name                     string
	EnabledApis, Permissions []string
}
type adminSource struct {
	Key, Name string
	Disabled  bool
}
type adminSnapshot struct {
	Role   string
	Config struct {
		SiteConfig   map[string]json.RawMessage
		SourceConfig []adminSource
		UserConfig   struct{ Tags []adminGroup }
	}
}

func canAssign(operator, self, role, target string) bool {
	if target == "" || self == "" {
		return false
	}
	return operator == "owner" && (role == "owner" || role == "admin" || role == "user") || operator == "admin" && (role == "user" || role == "admin" && self == target)
}
func (c *apiClient) adminState(ctx context.Context, role string) (adminSnapshot, error) {
	var empty adminSnapshot
	if role != "owner" && role != "admin" {
		return empty, errors.New("没有管理权限")
	}
	out, err := requestJSON[adminSnapshot](ctx, c, "/api/admin/config")
	if err != nil {
		return empty, err
	}
	if out.Role != role || len(out.Config.SiteConfig) == 0 {
		return empty, errors.New("角色或站点配置已变化，请重新登录")
	}
	return out, nil
}
func (a *app) adminData(render func(adminSnapshot, func())) {
	role := a.mobileConfig.Peek().ManageUsersRole
	reload := ui.NewSignal(0)
	refresh := func() { reload.Set(reload.Peek() + 1) }
	ui.Dynamic(func() {
		reload.Get()
		listPage(a, func(ctx context.Context, c *apiClient) ([]adminSnapshot, error) {
			v, err := c.adminState(ctx, role)
			return []adminSnapshot{v}, err
		}, refresh, func(data []adminSnapshot) { render(data[0], refresh) })
	})
}
func adminChoices(title string, options []adminSource, initial []string) *ui.Signal[[]string] {
	values := ui.NewSignalFunc(append([]string{}, initial...), nil)
	expanded := ui.NewSignal(false)
	ui.Button(func() string { return fmt.Sprintf("%s · 已选 %d", title, len(values.Get())) }).Style(touchStyle, s.Width(s.Fill)).OnClick(func() { expanded.Set(!expanded.Peek()) })
	ui.Show(expanded, func() {
		for _, item := range options {
			if item.Key == "" {
				continue
			}
			name := firstNonempty(item.Name, item.Key)
			if item.Disabled {
				name += "（已停用）"
			}
			ui.Button(func() string {
				if slices.Contains(values.Get(), item.Key) {
					return "✓ " + name
				}
				return "○ " + name
			}).Style(touchStyle, s.Width(s.Fill)).OnClick(func() {
				list := slices.Clone(values.Peek())
				if n := slices.Index(list, item.Key); n >= 0 {
					list = slices.Delete(list, n, n+1)
				} else {
					list = append(list, item.Key)
				}
				values.Set(list)
			})
		}
		if len(options) == 0 {
			ui.Text("暂无可选项").Style(mutedStyle)
		}
	})
	return values
}
func confirmedAdminAction(t mobileTask, label, description string, run func()) {
	show := ui.NewSignal(false)
	ui.Button(label).Style(touchStyle).Disabled(t.busy).OnClick(func() { show.Set(true) })
	ui.AlertDialog(show, label, description, ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "确认", Destructive: true, OnClick: run})
}

func (a *app) userAccess(name string, groups, apis []string, refresh func()) {
	open := ui.NewSignal(false)
	ui.Button("用户组与采集源").Style(touchStyle).OnClick(func() { open.Set(true) })
	mobile.Sheet(open, mobile.SheetOptions{Label: "用户授权", Detents: []float32{.8, .95}}, func() {
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(14), s.Gap(8)).Children(func() {
				ui.Text(name).Style(titleStyle)
				t := a.task()
				t.feedback()
				a.adminData(func(data adminSnapshot, _ func()) {
					var labels []adminSource
					for _, v := range data.Config.UserConfig.Tags {
						labels = append(labels, adminSource{Key: v.Name})
					}
					group := adminChoices("所属用户组", labels, groups)
					ui.Text("普通用户不属于任何组时，默认拥有全部功能权限。").Style(mutedStyle)
					done := func() { open.Set(false); refresh() }
					confirmedAdminAction(t, "保存用户组", "更新 "+name+" 的全部组归属？取消所有组将恢复默认权限。", func() {
						t.send("POST", "/api/admin/user", map[string]any{"action": "updateUserGroups", "targetUsername": name, "userGroups": group.Peek()}, "已保存", done)
					})
					enabled := adminChoices("个人采集源", data.Config.SourceConfig, apis)
					ui.Text("单独选择的采集源优先于组配置。取消全部选择后按组配置。").Style(mutedStyle)
					confirmedAdminAction(t, "保存个人采集源", "更新 "+name+" 的采集源范围？", func() {
						t.send("POST", "/api/admin/user", map[string]any{"action": "updateUserApis", "targetUsername": name, "enabledApis": enabled.Peek()}, "已保存", done)
					})
				})
			})
		})
	})
}
func (a *app) adminSite() {
	t := a.task()
	ui.ScrollView().Style(scrollBodyStyle).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10)).Children(func() {
			t.feedback()
			a.adminData(func(data adminSnapshot, refresh func()) {
				ui.Row().Style(rowStyle).Children(func() {
					ui.Text("站点配置").Style(titleStyle, equalCellStyle)
					ui.Button("刷新").Disabled(t.busy).OnClick(refresh)
				})
				a.siteFields(data, t, refresh)
				ui.Text("用户组").Style(titleStyle)
				editGroup := func(g adminGroup, adding bool) {
					expanded := ui.NewSignal(false)
					label := g.Name
					if adding {
						label = "新建用户组"
					}
					ui.Button(label).Style(touchStyle, s.Width(s.Fill)).OnClick(func() { expanded.Set(!expanded.Peek()) })
					ui.Show(expanded, func() {
						name := ui.NewSignal(g.Name)
						if adding {
							ui.TextInput(name).Placeholder("组名").Style(s.Width(s.Fill), s.MinHeight(44))
						}
						features := adminChoices("功能权限", []adminSource{{Key: "ai_ask", Name: "AI 问片"}, {Key: "live", Name: "电视直播"}, {Key: "web_live", Name: "网络直播"}}, g.Permissions)
						apis := adminChoices("组内采集源", data.Config.SourceConfig, g.EnabledApis)
						submit := func(action string) {
							key := strings.TrimSpace(name.Peek())
							if key == "" {
								t.status.Set("请填写组名")
								return
							}
							t.send("POST", "/api/admin/user", map[string]any{"action": "userGroup", "groupAction": action, "groupName": key, "enabledApis": apis.Peek(), "permissions": features.Peek()}, "用户组已更新", refresh)
						}
						if adding {
							confirmedAdminAction(t, "创建用户组", "按选定的功能和采集源创建用户组？", func() { submit("add") })
						} else {
							confirmedAdminAction(t, "保存组配置", "修改将影响组内用户 · "+g.Name, func() { submit("edit") })
							confirmedAdminAction(t, "删除组", "删除 "+g.Name+" 并移除所有成员的该组归属。失去最后一个组的用户会恢复默认全部功能权限。", func() { submit("delete") })
						}
					})
				}
				editGroup(adminGroup{Permissions: []string{"ai_ask", "live", "web_live"}}, true)
				for _, group := range data.Config.UserConfig.Tags {
					editGroup(group, false)
				}
			})
		})
	})
}

func configValue[T any](fields map[string]json.RawMessage, key string) T {
	var v T
	_ = json.Unmarshal(fields[key], &v)
	return v
}

// /api/admin/site replaces SiteConfig. Merge only edited fields into a fresh
// copy to preserve settings and credentials not displayed on the phone.
func mergeSiteFields(original, current map[string]json.RawMessage, values map[string]any) (map[string]json.RawMessage, error) {
	changes := 0
	for k, v := range values {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		if string(original[k]) == string(raw) {
			continue
		}
		if string(original[k]) != string(current[k]) {
			return nil, errors.New("站点配置已变动，请刷新后重试")
		}
		current[k] = raw
		changes++
	}
	if changes == 0 {
		return nil, errors.New("没有修改")
	}
	return current, nil
}
func (a *app) siteFields(data adminSnapshot, t mobileTask, refresh func()) {
	show := ui.NewSignal(false)
	ui.Button("名称、公告与浏览设置").Style(touchStyle, s.Width(s.Fill)).OnClick(func() { show.Set(!show.Peek()) })
	ui.Show(show, func() {
		fields := data.Config.SiteConfig
		inputs := map[string]*ui.Signal[string]{}
		toggles := map[string]*ui.Signal[bool]{}
		for _, field := range []struct{ key, label string }{{"SiteName", "站点名称"}, {"Announcement", "公告"}, {"SearchDownstreamMaxPage", "搜索最大页数"}, {"SiteInterfaceCacheTime", "接口缓存秒数"}} {
			value := configValue[string](fields, field.key)
			if field.key != "SiteName" && field.key != "Announcement" {
				value = strconv.Itoa(configValue[int](fields, field.key))
			}
			signal := ui.NewSignal(value)
			inputs[field.key] = signal
			ui.Text(field.label).Style(mutedStyle)
			ui.TextInput(signal).ReadOnly(t.busy).Style(s.Width(s.Fill), s.MinHeight(44))
		}
		for _, v := range []struct{ key, label string }{{"EnableComments", "豆瓣评论"}, {"FluidSearch", "流式搜索"}, {"DanmakuAutoLoadDefault", "默认加载弹幕"}, {"EnableRegistration", "用户注册"}} {
			if _, ok := fields[v.key]; !ok {
				continue
			}
			on := ui.NewSignal(configValue[bool](fields, v.key))
			toggles[v.key] = on
			ui.Button(func() string {
				if on.Get() {
					return v.label + " · 开"
				}
				return v.label + " · 关"
			}).Style(touchStyle).Disabled(t.busy).OnClick(func() { on.Set(!on.Peek()) })
		}
		mode := ui.NewSignal(configValue[string](fields, "AnnouncementDisplayMode"))
		ui.Button(func() string {
			if mode.Get() == "every" {
				return "每次显示公告"
			}
			return "更新后显示一次"
		}).Style(touchStyle).Disabled(t.busy).OnClick(func() {
			if mode.Peek() == "every" {
				mode.Set("once")
			} else {
				mode.Set("every")
			}
		})
		confirmedAdminAction(t, "保存站点配置", "保存当前站点设置？此操作会影响全站用户。", func() {
			values := map[string]any{}
			for key, input := range inputs {
				if key == "SiteName" || key == "Announcement" {
					values[key] = input.Peek()
					continue
				}
				n, err := strconv.Atoi(strings.TrimSpace(input.Peek()))
				if err != nil || n < 0 {
					t.status.Set("页数和缓存秒数需为非负整数")
					return
				}
				values[key] = n
			}
			if strings.TrimSpace(inputs["SiteName"].Peek()) == "" {
				t.status.Set("站点名称不能为空")
				return
			}
			for key, on := range toggles {
				values[key] = on.Peek()
			}
			if mode.Peek() != "" {
				values["AnnouncementDisplayMode"] = mode.Peek()
			}
			t.busy.Set(true)
			t.status.Set("")
			ctx, cancel := context.WithTimeout(t.ctx, 20*time.Second)
			a.runRequest(ctx, cancel, func(ctx context.Context, c *apiClient) func() {
				current, err := c.adminState(ctx, data.Role)
				if err == nil {
					var patch map[string]json.RawMessage
					patch, err = mergeSiteFields(fields, current.Config.SiteConfig, values)
					if err == nil {
						var b []byte
						b, err = c.do(ctx, "POST", "/api/admin/site", patch)
						var reply struct{ OK bool }
						if err == nil && (json.Unmarshal(b, &reply) != nil || !reply.OK) {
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
					t.status.Set("站点已更新")
					refresh()
				}
			})
		})
	})
}
