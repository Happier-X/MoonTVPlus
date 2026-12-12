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

func browserLoginStatus(resp *http.Response) (loginResult, error) {
	defer resp.Body.Close()
	var zero loginResult
	var state struct{ Status string }
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&state) != nil {
		return zero, errors.New("本站无法确认授权")
	}
	switch state.Status {
	case "pending", "scanned":
		return zero, nil
	case "confirmed":
		for _, cookie := range resp.Cookies() {
			if cookie.Name != "auth" || cookie.Value == "" {
				continue
			}
			token := cookie.Value
			if strings.HasPrefix(strings.ToUpper(token), "%257B") {
				token, _ = url.PathUnescape(token)
			}
			raw, err := url.PathUnescape(token)
			var auth loginAuth
			if err != nil || !strings.HasPrefix(strings.ToUpper(token), "%7B") || strings.ContainsAny(token, "; \r\n") || json.Unmarshal([]byte(raw), &auth) != nil || strings.TrimSpace(auth.Username) == "" {
				continue
			}
			return loginResult{OK: true, Auth: auth, Token: token}, nil
		}
		return zero, errors.New("未收到可用的账号会话")
	default:
		return zero, errors.New("授权已过期或取消")
	}
}

func browserOrigin(base string) bool {
	u, err := url.Parse(base)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "" && !strings.Contains(base, "\\")
}
func (c *apiClient) browserSession(ctx context.Context, launch func(string) error) (loginResult, error) {
	var zero loginResult
	if !browserOrigin(c.base) {
		return zero, errors.New("网页授权需要 HTTPS 站点根地址")
	}
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	data, err := c.doOnce(ctx, "POST", "/api/auth/qr/create", nil)
	var challenge struct{ Token, QRURL string }
	if err != nil || json.Unmarshal(data, &challenge) != nil || challenge.Token == "" || len(challenge.Token) > 256 || qrLoginToken(c.base, challenge.QRURL) != challenge.Token {
		return zero, errors.New("站点未返回同源授权信息")
	}
	confirmed := false
	defer func() {
		if !confirmed {
			// The screen may already have closed. Invalidate the outstanding
			// challenge with a separate, short-lived request to the same site.
			abort, stop := context.WithTimeout(context.Background(), 4*time.Second)
			defer stop()
			_, _ = c.doOnce(abort, "POST", "/api/auth/qr/cancel", map[string]string{"token": challenge.Token})
		}
	}()
	if err = launch(challenge.Token); err != nil {
		return zero, errors.New("无法打开系统浏览器")
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-tick.C:
			resp, err := c.open(ctx, "GET", "/api/auth/qr/status?token="+url.QueryEscape(challenge.Token), "application/json", nil)
			if err != nil {
				return zero, errors.New("授权查询失败")
			}
			result, err := browserLoginStatus(resp)
			confirmed = result.OK
			if err != nil || confirmed {
				return result, err
			}
		}
	}
}

// The site keeps the OIDC and Turnstile flow in its browser. Use the
// existing same-origin QR confirmation only after the user returns.
func (a *app) siteLoginMethods(register bool) {
	base := a.siteURL.Peek()
	if !browserOrigin(base) {
		ui.Text("网页授权仅适用于 HTTPS 根站点").Style(mutedStyle)
		return
	}
	ui.Text("先在系统浏览器登录本站，完成验证后回到 App，再打开本站授权页确认账号。").Style(mutedStyle)
	t := a.task()
	launch := func(ctx context.Context, path, token string) error {
		return mygo.Native(moonAndroidPlugin).Call(ctx, "siteLogin", map[string]string{"base": base, "path": path, "token": token}, nil)
	}
	waiting := ui.NewSignal(false)
	var stop context.CancelFunc
	ui.OnCleanup(func() {
		if stop != nil {
			stop()
		}
		if waiting.Peek() {
			a.busy.Set(false)
		}
	})
	open := func(path string) {
		ctx, cancel := context.WithTimeout(t.ctx, 10*time.Second)
		t.busy.Set(true)
		a.runRequest(ctx, cancel, func(ctx context.Context, _ *apiClient) func() {
			err := launch(ctx, path, "")
			return func() {
				t.busy.Set(false)
				if err != nil {
					a.notice.Set("无法打开系统浏览器")
				}
			}
		})
	}
	disabled := func() bool { return t.busy.Get() || a.busy.Get() }
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		ui.Button("去网页登录").Style(touchStyle).Disabled(disabled).OnClick(func() { open("login") })
		if register {
			ui.Button("去网页注册").Style(touchStyle).Disabled(disabled).OnClick(func() { open("register") })
		}
	})
	pending := ui.NewSignal[*loginResult](nil)
	ui.Button(func() string {
		if waiting.Get() {
			return "取消授权等待"
		}
		return "已网页登录，打开授权页"
	}).Style(touchStyle, s.Width(s.Fill)).Disabled(func() bool { return !waiting.Get() && disabled() }).OnClick(func() {
		if waiting.Peek() {
			stop()
			waiting.Set(false)
			a.busy.Set(false)
			a.notice.Set("")
			return
		}
		waiting.Set(true)
		a.busy.Set(true)
		a.notice.Set("请在本站网页确认授权，限时两分钟")
		ctx, cancel := context.WithTimeout(t.ctx, 120*time.Second)
		stop = cancel
		go func() {
			out, err := newAPIClient(base, "").browserSession(ctx, func(token string) error { return launch(ctx, "qr-login", token) })
			a.win.Update(func() {
				defer cancel()
				if ctx.Err() == context.Canceled || a.signedIn.Peek() || a.siteURL.Peek() != base {
					return
				}
				waiting.Set(false)
				a.busy.Set(false)
				if err != nil {
					a.notice.Set(humanError(err))
					return
				}
				a.notice.Set("")
				pending.Set(&out)
			})
		}()
	})
	ui.Dynamic(func() {
		result := pending.Get()
		if result == nil {
			return
		}
		confirm := ui.NewSignal(true)
		ui.AlertDialog(confirm, "确认登录账号", base+"\n"+result.Auth.Username, ui.AlertButton{Label: "取消", OnClick: func() { pending.Set(nil) }}, ui.AlertButton{Label: "登录", OnClick: func() {
			if !a.signedIn.Peek() && a.siteURL.Peek() == base {
				a.finishLogin(base, result.Auth.Username, *result)
			}
		}})
	})
}

func (a *app) siteWarning() {
	a.password.Set("")
	back := func() { a.notice.Set("") }
	ui.Shortcut(0, ui.KeyEscape, back)
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(18), s.Gap(16)).Children(func() {
			ui.Text("安全合规配置警告").Style(titleStyle, dangerStyle)
			ui.Text(a.siteURL).Style(mutedStyle)
			ui.Column().Style(sectionStyle).Children(func() {
				ui.Text("站点未启用访问控制").Style(titleStyle)
				ui.Text("未经授权的访问可能导致内容被传播、服务器资源被滥用，影响正常服务。站点还可能收到权利方通知或被服务商停用。")
			})
			ui.Text("请联系站点管理员配置 PASSWORD 环境变量，启用访问控制后再登录。")
			ui.Button("返回站点设置").Style(touchStyle, s.Width(s.Fill)).OnClick(back)
		})
	})
}
