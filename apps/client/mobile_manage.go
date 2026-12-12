package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (c androidHomeConfig) canAdmin() bool {
	return c.ManageUsersRole == "owner" || c.ManageUsersRole == "admin"
}

func (c androidHomeConfig) downloads() bool {
	// Local storage omits ManageUsersRole. The server still checks the signed
	// account's owner/admin role when issuing CanManageOfflineDownload.
	return c.CanManageOfflineDownload && c.EnableOfflineDownload && (c.canAdmin() || c.StorageType == "localstorage")
}

func (a *app) manageUsers() {
	cfg := a.mobileConfig.Peek()
	if !cfg.canAdmin() {
		ui.Text("没有管理权限")
		return
	}
	type user struct {
		Username, Role    string
		Tags, EnabledApis []string
		Banned            bool
	}
	type pageData struct {
		Users             []user
		Total, TotalPages int
	}
	t := a.task()
	draft, search, page, reload := ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal(1), ui.NewSignal(0)
	submit := func() { page.Set(1); search.Set(strings.TrimSpace(draft.Peek())) }
	ui.Column().Style(pageStyle).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.TextInput(draft).Placeholder("用户名").OnSubmit(submit).Style(equalCellStyle, s.MinHeight(44))
			ui.Button("搜索").Style(touchStyle).OnClick(submit)
			ui.Button("站点与组").Style(touchStyle).OnClick(func() { a.router.Push("/admin/site") })
		})
		t.feedback()
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Dynamic(func() {
					n := page.Get()
					reload.Get()
					path := "/api/admin/users?" + url.Values{"page": {strconv.Itoa(n)}, "limit": {"20"}, "search": {search.Get()}}.Encode()
					listPage(a, func(ctx context.Context, c *apiClient) ([]pageData, error) {
						out, err := requestJSON[pageData](ctx, c, path)
						return []pageData{out}, err
					}, func() { reload.Set(reload.Peek() + 1) }, func(items []pageData) {
						data := items[0]
						ui.Text(fmt.Sprintf("共 %d 位用户", data.Total)).Style(mutedStyle)
						for _, v := range data.Users {
							ui.Column().Style(sectionStyle).Children(func() {
								ui.Row().Style(rowStyle).Children(func() {
									label := v.Username + " · " + v.Role
									if v.Banned {
										label += " · 已禁用"
									}
									ui.Text(label).Style(equalCellStyle)
									if v.Username != "" && (cfg.ManageUsersRole == "owner" || v.Role == "user" || v.Username == a.username.Peek()) {
										ui.Button("设备").Style(touchStyle).OnClick(func() { a.router.Push("/admin/devices?username=" + url.QueryEscape(v.Username)) })
									}
								})
								if canAssign(cfg.ManageUsersRole, a.username.Peek(), v.Role, v.Username) {
									a.userAccess(v.Username, v.Tags, v.EnabledApis, func() { reload.Set(reload.Peek() + 1) })
								}
								actions := userActions(cfg.ManageUsersRole, a.username.Peek(), v.Role, v.Username, v.Banned)
								if len(actions) > 0 {
									ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
										for _, op := range actions {
											confirm := ui.NewSignal(false)
											ui.Button(op.label).Style(touchStyle).Disabled(t.busy).OnClick(func() { confirm.Set(true) })
											msg := "目标账号 · " + v.Username
											if op.action == "ban" {
												msg += "\n该用户将立即退出登录。"
											}
											ui.AlertDialog(confirm, op.label, msg, ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "确认", Destructive: true, OnClick: func() {
												t.send("POST", "/api/admin/user", map[string]string{"targetUsername": v.Username, "action": op.action}, "操作已完成", func() { reload.Set(reload.Peek() + 1) })
											}})
										}
									})
								}
							})
						}
						ui.Row().Style(rowStyle).Children(func() {
							if n > 1 {
								ui.Button("上一页").OnClick(func() { page.Set(n - 1) })
							}
							if n < data.TotalPages {
								ui.Button("下一页").OnClick(func() { page.Set(n + 1) })
							}
						})
					})
				})
			})
		})
	})
}

const offlinePath = "/api/offline-download"

func siteDownloadable(raw string) bool {
	lower := strings.ToLower(raw)
	return isAllowedPlaybackURL(raw) && (strings.Contains(lower, ".m3u8") || strings.Contains(lower, "/m3u8/"))
}

func (c *apiClient) queueEpisode(ctx context.Context, d searchResult, index int) error {
	if index < 0 || index >= len(d.Episodes) || !siteDownloadable(d.Episodes[index]) {
		return errors.New("站点仅支持 HLS 下载")
	}
	title := fmt.Sprintf("%s_第%d集", d.Title, index+1)
	data, err := c.do(ctx, "POST", offlinePath, map[string]any{"source": d.Source, "videoId": d.ID, "episodeIndex": index, "title": title, "m3u8Url": d.Episodes[index],
		"metadata": map[string]any{"videoTitle": d.Title, "cover": d.Poster, "description": d.Desc, "year": d.Year, "totalEpisodes": len(d.Episodes)}})
	if err != nil {
		return err
	}
	var result struct{ Task struct{ ID string } }
	if json.Unmarshal(data, &result) != nil || result.Task.ID == "" {
		return errors.New("站点未返回任务编号")
	}
	return nil
}

func (a *app) queueEpisodes(d searchResult, choices []int, busy *ui.Signal[bool]) {
	t := a.task()
	confirm := ui.NewSignal(false)
	label := fmt.Sprintf("提交 %d 集到站点", len(choices))
	ui.Button(label).Style(touchStyle).Disabled(busy).OnClick(func() { confirm.Set(true) })
	ui.AlertDialog(confirm, "下载到站点服务器", d.Title+" · "+label, ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "创建任务", OnClick: func() {
		if busy.Peek() || !a.mobileConfig.Peek().downloads() {
			return
		}
		busy.Set(true)
		t.status.Set("正在创建任务…")
		ctx, stop := context.WithCancel(t.ctx)
		a.runRequest(ctx, stop, func(ctx context.Context, c *apiClient) func() {
			count := 0
			last := ""
			for _, index := range choices {
				if ctx.Err() != nil {
					break
				}
				if err := c.queueEpisode(ctx, d, index); err != nil {
					last = fmt.Sprintf("第 %d 集 · %s", index+1, humanError(err))
					var problem *apiError
					if errors.As(err, &problem) && (problem.Status == 401 || problem.Status == 403) {
						break
					}
					continue
				}
				count++
			}
			return func() {
				busy.Set(false)
				t.status.Set(fmt.Sprintf("已创建 %d/%d 个任务  %s", count, len(choices), last))
			}
		})
	}})
	t.feedback()
}

func (a *app) downloadList() {
	if !a.mobileConfig.Peek().downloads() {
		ui.Text("没有下载管理权限")
		return
	}
	type job struct {
		ID, Title, Status, Source, VideoID string
		EpisodeIndex                       int
		Progress                           float64
	}
	t := a.task()
	reload := ui.NewSignal(0)
	refresh := func() { reload.Set(reload.Peek() + 1) }
	ui.Column().Style(pageStyle).Children(func() {
		ui.Button("刷新任务").Style(touchStyle).Disabled(t.busy).OnClick(refresh)
		t.feedback()
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Dynamic(func() {
					reload.Get()
					listPage(a, func(ctx context.Context, c *apiClient) ([]job, error) {
						out, err := requestJSON[struct{ Tasks []job }](ctx, c, offlinePath)
						return out.Tasks, err
					}, refresh, func(items []job) {
						for _, v := range items {
							ui.Column().Style(sectionStyle).Children(func() {
								ui.Text(v.Title)
								ui.Text(fmt.Sprintf("%s · %.1f%%", v.Status, v.Progress)).Style(mutedStyle)
								if v.ID == "" {
									return
								}
								if v.Status == "completed" && v.Source != "" && v.VideoID != "" && v.EpisodeIndex >= 0 {
									m := phoneMovie{Title: v.Title, Source: v.Source, ID: v.VideoID, Episode: v.EpisodeIndex, Server: true}
									a.phoneSaveControl("保存到本机", []phoneMovie{m}, searchResult{})
								}
								path := offlinePath + "?taskId=" + url.QueryEscape(v.ID)
								ui.Row().Style(rowStyle).Children(func() {
									if v.Status == "error" || v.Status == "paused" {
										ui.Button("重试").Disabled(t.busy).OnClick(func() { t.send("PUT", path+"&action=retry", nil, "已重试", refresh) })
									}
									confirm := ui.NewSignal(false)
									ui.Button("删除任务").Disabled(t.busy).OnClick(func() { confirm.Set(true) })
									ui.AlertDialog(confirm, "删除服务器任务及文件？", v.Title, ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "删除", Destructive: true, OnClick: func() { t.send("DELETE", path, nil, "任务已删除", refresh) }})
								})
							})
						}
					})
				})
			})
		})
	})
}

type userAction struct{ action, label string }

func userActions(operator, self, role, target string, banned bool) []userAction {
	if self == "" || target == "" || target == self || operator != "owner" && operator != "admin" || role != "user" && role != "admin" || role == "admin" && operator != "owner" {
		return nil
	}
	actions := []userAction{{"ban", "禁用账号"}}
	if banned {
		actions[0] = userAction{"unban", "启用账号"}
	}
	if operator == "owner" {
		if role == "admin" {
			actions = append(actions, userAction{"cancelAdmin", "取消管理员"})
		} else {
			actions = append(actions, userAction{"setAdmin", "设为管理员"})
		}
	}
	return actions
}
