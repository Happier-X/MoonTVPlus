package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/camera"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

// Mutations are started by taps, outside the render scope. Bind their lifetime here.
type mobileTask struct {
	a      *app
	ctx    context.Context
	busy   *ui.Signal[bool]
	status *ui.Signal[string]
}

func (a *app) task() mobileTask {
	ctx, stop := context.WithCancel(context.Background())
	ui.OnCleanup(stop)
	return mobileTask{a, ctx, ui.NewSignal(false), ui.NewSignal("")}
}

func (t mobileTask) feedback() {
	ui.Show(t.busy, func() { ui.Text("请求中…").Style(mutedStyle) })
	ui.Show(func() bool { return t.status.Get() != "" }, func() { ui.Text(t.status) })
}

func (t mobileTask) send(method, path string, body any, success string, done func()) {
	if t.busy.Peek() {
		return
	}
	t.busy.Set(true)
	t.status.Set("")
	ctx, stop := context.WithTimeout(t.ctx, 20*time.Second)
	t.a.runRequest(ctx, stop, func(ctx context.Context, c *apiClient) func() {
		data, err := c.do(ctx, method, path, body)
		var result struct {
			OK, Success bool
			Message     string
		}
		if err == nil && (json.Unmarshal(data, &result) != nil || (!result.OK && !result.Success && !((strings.HasPrefix(path, offlinePath) || path == notificationPath) && result.Message != ""))) {
			err = errors.New("站点未确认操作成功")
		}
		return func() {
			t.busy.Set(false)
			if err != nil {
				t.status.Set(humanError(err))
				return
			}
			t.status.Set(success)
			if done != nil {
				done()
			}
		}
	})
}

func (a *app) registration() {
	open := ui.NewSignal(false)
	ui.Button("注册账号").Style(touchStyle, s.Width(s.Fill)).Disabled(a.busy).OnClick(func() {
		base, err := normalizeSiteURL(a.siteURL.Get())
		if err != nil || !strings.HasPrefix(base, "https://") {
			a.notice.Set("请先填写 HTTPS 站点地址")
			return
		}
		a.siteURL.Set(base)
		a.notice.Set("")
		open.Set(true)
	})
	mobile.Sheet(open, mobile.SheetOptions{Label: "注册", Detents: []float32{.85}}, func() {
		base := a.siteURL.Peek()
		client := newAPIClient(base, "")
		bg := ui.NewSignal("")
		phoneBackground(bg.Get)
		t := a.task()
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
				ui.Text("注册账号").Style(titleStyle)
				ui.Text(base).Style(mutedStyle)
				type config struct {
					RegisterBackgroundImage                                                         string
					EnableRegistration, RequireRegistrationInviteCode, RegistrationRequireTurnstile bool
				}
				state := ui.NewSignal[*config](nil)
				a.load(func(ctx context.Context, _ *apiClient) func() {
					c, err := requestJSON[config](ctx, client, "/api/server-config")
					return func() {
						if err != nil {
							t.status.Set(humanError(err))
							return
						}
						bg.Set(c.RegisterBackgroundImage)
						state.Set(&c)
					}
				})
				ui.Dynamic(func() {
					c := state.Get()
					if c == nil {
						if t.status.Get() == "" {
							ui.Text("读取注册设置…")
						}
						return
					}
					if !c.EnableRegistration {
						ui.Text("本站未开放注册")
						return
					}
					if c.RegistrationRequireTurnstile {
						ui.Text("本站要求 Turnstile 验证，请在本站注册页完成验证后登录。")
						return
					}
					name, pw, again, invite := ui.NewSignal(a.username.Peek()), ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal("")
					for _, v := range []struct {
						label  string
						value  *ui.Signal[string]
						secret bool
					}{{"用户名", name, false}, {"密码", pw, true}, {"确认密码", again, true}, {"邀请码", invite, false}} {
						if v.value == invite && !c.RequireRegistrationInviteCode {
							continue
						}
						ui.TextInput(v.value).Placeholder(v.label).Autocorrect(false).Password(v.secret).ReadOnly(t.busy).Label(v.label).Style(s.Width(s.Fill), s.MinHeight(46))
					}
					ui.PrimaryButton("提交注册").Style(primaryStyle).Disabled(t.busy).OnClick(func() {
						username, password, code := strings.TrimSpace(name.Peek()), pw.Peek(), strings.TrimSpace(invite.Peek())
						if username == "" || password == "" || password != again.Peek() || c.RequireRegistrationInviteCode && code == "" {
							t.status.Set("请填全信息并确认两次密码相同")
							return
						}
						t.busy.Set(true)
						t.status.Set("")
						ctx, cancel := context.WithTimeout(t.ctx, 20*time.Second)
						a.runRequest(ctx, cancel, func(ctx context.Context, _ *apiClient) func() {
							data, err := client.do(ctx, "POST", "/api/register", map[string]string{"username": username, "password": password, "inviteCode": code})
							var result loginResult
							return func() {
								t.busy.Set(false)
								if err != nil {
									t.status.Set(humanError(err))
									return
								}
								if json.Unmarshal(data, &result) != nil || !result.OK {
									t.status.Set("站点未确认注册成功")
									return
								}
								a.username.Set(username)
								a.password.Set("")
								a.notice.Set("注册成功，请登录")
								open.Set(false)
							}
						})
					})
				})
				t.feedback()
			})
		})
	})
}

func qrLoginToken(base, raw string) string {
	site, err := url.Parse(base)
	if err != nil {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || site.Scheme != "https" || u.Scheme != site.Scheme || !strings.EqualFold(u.Host, site.Host) || u.Path != "/qr-login" || u.Fragment != "" {
		return ""
	}
	values, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(values["token"]) != 1 {
		return ""
	}
	return strings.TrimSpace(values.Get("token"))
}

func (a *app) scanLogin() {
	t := a.task()
	token := ui.NewSignal("")
	ui.Column().Style(pageStyle).Children(func() {
		ui.Text(a.api.base).Style(mutedStyle)
		ui.Dynamic(func() {
			code := token.Get()
			if code == "" {
				ui.Text("请扫描自己设备上显示的本站登录二维码。若无预览，请在系统设置中允许相机权限。")
				cam, err := camera.New(a.win, camera.Options{OnCode: func(c camera.Code) {
					if token.Peek() != "" || t.ctx.Err() != nil {
						return
					}
					value := qrLoginToken(a.api.base, c.Text)
					if value == "" {
						t.status.Set("请使用当前站点的登录二维码")
						return
					}
					t.status.Set("")
					token.Set(value)
				}})
				if err != nil {
					ui.Text("相机不可用").Style(dangerStyle)
					return
				}
				ui.OnCleanup(cam.Destroy)
				ui.WebView(cam).Style(s.Width(s.Fill), s.Grow(1))
				return
			}
			ui.Text("允许扫码设备登录为 " + a.username.Peek() + "？").Style(titleStyle)
			ui.Text("确认后对方将获得当前账号权限。仅授权你正在操作的设备。").Style(dangerStyle)
			for _, v := range []struct{ label, action string }{{"确认登录", "confirm"}, {"拒绝登录", "cancel"}} {
				ui.Button(v.label).Style(touchStyle, s.Width(s.Fill)).Disabled(t.busy).OnClick(func() {
					t.send("POST", "/api/auth/qr/"+v.action, map[string]string{"token": code}, v.label+"成功", func() { a.router.Back() })
				})
			}
			ui.Button("重新扫描").Style(touchStyle).Disabled(t.busy).OnClick(func() { token.Set(""); t.status.Set("") })
		})
		t.feedback()
	})
}

type accountDevice struct {
	TokenID, DeviceInfo string
	IsCurrent           bool
	CreatedAt, LastUsed int64
}

func (a *app) securityPage(target string) {
	path := "/api/auth/devices"
	query := ""
	if target != "" {
		path = "/api/admin/user-devices"
		query = "?username=" + url.QueryEscape(target)
	}
	t := a.task()
	reload := ui.NewSignal(0)
	ui.ScrollView().Style(scrollBodyStyle).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
			if target != "" {
				ui.Text(target).Style(titleStyle)
			} else if a.mobileConfig.Peek().ManageUsersRole != "owner" {
				pw, again := ui.NewSignal(""), ui.NewSignal("")
				ui.Text("修改密码").Style(titleStyle)
				ui.Text("修改后所有设备需要重新登录").Style(mutedStyle)
				ui.TextInput(pw).Password(true).ReadOnly(t.busy).Placeholder("新密码").Style(s.Width(s.Fill), s.MinHeight(44))
				ui.TextInput(again).Password(true).ReadOnly(t.busy).Placeholder("确认新密码").Style(s.Width(s.Fill), s.MinHeight(44))
				ui.Button("保存新密码").Style(touchStyle).Disabled(t.busy).OnClick(func() {
					if pw.Peek() == "" || pw.Peek() != again.Peek() {
						t.status.Set("请检查新密码与确认密码")
						return
					}
					t.send("POST", "/api/change-password", map[string]string{"newPassword": pw.Peek()}, "密码已修改", func() { pw.Set(""); again.Set(""); a.signOut(); a.notice.Set("密码已修改，请重新登录") })
				})
			}
			t.feedback()
			if target == "" {
				a.emailSettings()
				a.telegramBinding()
				all := ui.NewSignal(false)
				ui.Button("登出所有设备").Style(touchStyle).Disabled(t.busy).OnClick(func() { all.Set(true) })
				ui.AlertDialog(all, "登出所有设备", "包括当前设备，所有设备都需重新登录。", ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "确认登出", Destructive: true, OnClick: func() { t.send("POST", "/api/auth/devices", nil, "", a.signOut) }})
			}
			ui.Row().Style(rowStyle, s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text("登录设备").Style(titleStyle)
				ui.Button("刷新").Style(touchStyle).Disabled(t.busy).OnClick(func() { reload.Set(reload.Peek() + 1) })
			})
			ui.Dynamic(func() {
				reload.Get()
				listPage(a, func(ctx context.Context, c *apiClient) ([]accountDevice, error) {
					out, err := requestJSON[struct{ Devices []accountDevice }](ctx, c, path+query)
					return out.Devices, err
				}, func() { reload.Set(reload.Peek() + 1) }, func(items []accountDevice) {
					for _, d := range items {
						ui.Column().Style(sectionStyle).Children(func() {
							ui.Text(firstNonempty(d.DeviceInfo, "未知设备"))
							for _, v := range []struct {
								label string
								stamp int64
							}{{"登录", d.CreatedAt}, {"最后活动", d.LastUsed}} {
								if v.stamp > 0 {
									ui.Text(fmt.Sprintf("%s · %s", v.label, time.UnixMilli(v.stamp).Format("2006-01-02 15:04"))).Style(mutedStyle)
								}
							}
							if d.IsCurrent {
								ui.Text("当前设备").Style(s.TextColor(s.Palette.Accent))
								return
							}
							if d.TokenID == "" {
								return
							}
							confirm := ui.NewSignal(false)
							ui.Button("撤销登录").Disabled(t.busy).OnClick(func() { confirm.Set(true) })
							ui.AlertDialog(confirm, "撤销登录", d.DeviceInfo, ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "撤销", Destructive: true, OnClick: func() {
								body := map[string]string{"tokenId": d.TokenID}
								if target != "" {
									body["username"] = target
								}
								t.send("DELETE", path, body, "已撤销", func() { reload.Set(reload.Peek() + 1) })
							}})
						})
					}
				})
			})
		})
	})
}
