package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func telegramSession(resp *http.Response) (loginResult, error) {
	defer resp.Body.Close()
	var out loginResult
	var status struct{ Status, Username string }
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 32768)).Decode(&status) != nil {
		return out, errors.New("无法读取 Telegram 登录状态")
	}
	switch status.Status {
	case "confirmed":
		for _, cookie := range resp.Cookies() {
			if cookie.Name != "auth" || cookie.Value == "" {
				continue
			}
			// NextResponse encodes the already escaped cookie once more.
			token, err := url.PathUnescape(cookie.Value)
			if err != nil || !strings.HasPrefix(strings.ToUpper(token), "%7B") || strings.ContainsAny(token, "; \r\n") {
				continue
			}
			out.OK = true
			out.Auth.Username = status.Username
			out.Token = token
			return out, nil
		}
		return out, errors.New("站点未返回有效会话")
	case "expired", "denied", "used":
		return out, errors.New("Telegram 登录已过期或被拒绝")
	}
	return out, nil
}

func (c *apiClient) telegram(ctx context.Context) (loginResult, error) {
	var zero loginResult
	cfg, err := requestJSON[struct{ EnableTelegramLogin bool }](ctx, c, "/api/server-config")
	if err != nil {
		return zero, err
	}
	if !cfg.EnableTelegramLogin {
		return zero, errors.New("站点未开启 Telegram 登录")
	}
	data, err := c.do(ctx, "POST", "/api/telegram/login/create", nil)
	if err != nil {
		return zero, err
	}
	var challenge struct{ Token, BotUsername string }
	if json.Unmarshal(data, &challenge) != nil || challenge.BotUsername == "" || challenge.Token == "" {
		return zero, errors.New("站点未返回 Telegram 登录请求")
	}
	if err = mygo.Native(moonAndroidPlugin).Call(ctx, "telegram", map[string]string{"bot": challenge.BotUsername, "token": challenge.Token}, nil); err != nil {
		return zero, errors.New("无法打开 Telegram")
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-tick.C:
			resp, err := c.open(ctx, "GET", "/api/telegram/login/status?token="+url.QueryEscape(challenge.Token), "application/json", nil)
			if err != nil {
				return zero, errors.New("无法获取 Telegram 确认结果")
			}
			result, err := telegramSession(resp)
			if err != nil || result.OK {
				return result, err
			}
		}
	}
}

func (a *app) telegramLogin() {
	waiting := ui.NewSignal(false)
	var cancel context.CancelFunc
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	ui.Button(func() string {
		if waiting.Get() {
			return "取消 Telegram 登录"
		}
		return "Telegram 登录"
	}).Style(touchStyle, s.Width(s.Fill)).Disabled(func() bool { return a.busy.Get() && !waiting.Get() }).OnClick(func() {
		if waiting.Peek() {
			cancel()
			waiting.Set(false)
			a.busy.Set(false)
			a.notice.Set("")
			return
		}
		base, err := normalizeSiteURL(a.siteURL.Peek())
		if err != nil || !strings.HasPrefix(base, "https://") {
			a.notice.Set("请先填写 HTTPS 站点地址")
			return
		}
		a.siteURL.Set(base)
		waiting.Set(true)
		a.busy.Set(true)
		a.notice.Set("正在请求 Telegram 确认…")
		ctx, stop := context.WithTimeout(context.Background(), 2*time.Minute)
		cancel = stop
		go func() {
			result, err := newAPIClient(base, "").telegram(ctx)
			a.win.Update(func() {
				defer stop()
				if ctx.Err() == context.Canceled || a.signedIn.Peek() {
					return
				}
				waiting.Set(false)
				a.busy.Set(false)
				if err != nil {
					a.notice.Set(humanError(err))
					return
				}
				a.username.Set(result.Auth.Username)
				a.finishLogin(base, result.Auth.Username, result)
			})
		}()
	})
}
func (a *app) loginMethods() {
	type options struct {
		LoginBackgroundImage                                                                                          string
		EnableRegistration, EnableTelegramLogin, RegistrationRequireTurnstile, LoginRequireTurnstile, EnableOIDCLogin bool
	}
	discovered := ui.NewSignal[*options](nil)
	t := a.task()
	ui.Watch(a.siteURL.Get, func(_, _ string) {
		discovered.Set(nil)
		t.status.Set("")
		if a.loginBackground != nil {
			a.loginBackground.Set("")
		}
	})
	ui.Button("查看本站注册与登录方式").Style(touchStyle, s.Width(s.Fill)).Disabled(func() bool { return t.busy.Get() || a.busy.Get() }).OnClick(func() {
		base, err := normalizeSiteURL(a.siteURL.Peek())
		if err != nil || !strings.HasPrefix(base, "https://") {
			a.notice.Set("请先填写 HTTPS 站点地址")
			return
		}
		a.notice.Set("")
		a.siteURL.Set(base)
		t.busy.Set(true)
		t.status.Set("")
		ctx, stop := context.WithTimeout(t.ctx, 12*time.Second)
		a.runRequest(ctx, stop, func(ctx context.Context, _ *apiClient) func() {
			cfg, err := requestJSON[options](ctx, newAPIClient(base, ""), "/api/server-config")
			return func() {
				t.busy.Set(false)
				if a.siteURL.Peek() != base {
					return
				}
				if err != nil {
					t.status.Set("无法读取登录方式，请重试")
					return
				}
				if a.loginBackground != nil {
					a.loginBackground.Set(cfg.LoginBackgroundImage)
				}
				discovered.Set(&cfg)
			}
		})
	})
	t.feedback()
	ui.Dynamic(func() {
		cfg := discovered.Get()
		if cfg == nil {
			return
		}
		if cfg.EnableOIDCLogin || cfg.LoginRequireTurnstile || cfg.EnableRegistration && cfg.RegistrationRequireTurnstile {
			a.siteLoginMethods(cfg.EnableRegistration && cfg.RegistrationRequireTurnstile)
		}
		if cfg.LoginRequireTurnstile {
			ui.Text("本站密码登录需要网页人机验证").Style(mutedStyle)
		}
		if cfg.EnableOIDCLogin {
			ui.Text("本站另支持网页 OIDC 登录").Style(mutedStyle)
		}
		if cfg.EnableRegistration {
			if cfg.RegistrationRequireTurnstile {
				ui.Text("注册需要在本站网页完成人机验证").Style(mutedStyle)
			} else {
				a.registration()
			}
		}
		if cfg.EnableTelegramLogin {
			a.telegramLogin()
		}
		if !cfg.EnableRegistration && !cfg.EnableTelegramLogin && !cfg.EnableOIDCLogin && !cfg.LoginRequireTurnstile {
			ui.Text("本站仅开放密码登录").Style(mutedStyle)
		}
	})
}

func (a *app) emailSettings() {
	type emailConfig struct {
		Email              string
		EmailNotifications bool
	}
	t := a.task()
	value := ui.NewSignal[*emailConfig](nil)
	a.load(func(ctx context.Context, c *apiClient) func() {
		out, err := requestJSON[emailConfig](ctx, c, "/api/user/email-settings")
		return func() {
			if err != nil {
				t.status.Set(humanError(err))
				return
			}
			value.Set(&out)
		}
	})
	ui.Column().Style(sectionStyle).Children(func() {
		ui.Text("邮件通知").Style(titleStyle)
		ui.Dynamic(func() {
			cfg := value.Get()
			if cfg == nil {
				return
			}
			address, enabled := ui.NewSignal(cfg.Email), ui.NewSignal(cfg.EmailNotifications)
			ui.TextInput(address).Placeholder("邮箱地址").Autocorrect(false).ReadOnly(t.busy).Style(s.Width(s.Fill), s.MinHeight(44))
			ui.Row().Style(rowStyle).Children(func() {
				ui.Button(func() string {
					if enabled.Get() {
						return "通知已开启"
					}
					return "通知已关闭"
				}).Disabled(t.busy).OnClick(func() { enabled.Set(!enabled.Peek()) })
				ui.Button("保存通知设置").Disabled(t.busy).OnClick(func() {
					addr := strings.TrimSpace(address.Peek())
					if addr == "" && (enabled.Peek() || cfg.Email != "") {
						t.status.Set("请填写有效邮箱，此接口不支持解绑")
						return
					}
					t.send("POST", "/api/user/email-settings", map[string]any{"email": addr, "emailNotifications": enabled.Peek()}, "邮件设置已保存", func() { cfg.Email = addr })
				})
			})
		})
		t.feedback()
	})
}
