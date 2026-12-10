package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) tvboxEntry() {
	available := ui.NewSignal(false)
	a.load(func(ctx context.Context, client *apiClient) func() {
		config, _ := requestJSON[struct{ TvboxSubscribeEnabled bool }](ctx, client, "/api/server-config")
		return func() { available.Set(config.TvboxSubscribeEnabled) }
	})
	ui.Show(available, func() {
		ui.Button("TVBox 订阅").Style(touchStyle).OnClick(func() { a.router.Push("/tvbox") })
	})
}

func (a *app) tvboxPage() {
	ctx, stop := context.WithCancel(context.Background())
	ui.OnCleanup(stop)
	busy, confirm := ui.NewSignal(false), ui.NewSignal(false)
	adFilter, yellowFilter := ui.NewSignal(false), ui.NewSignal(false)
	message := ui.NewSignal("")
	request := func(reset bool) {
		busy.Set(true)
		confirm.Set(false)
		message.Set("")
		ad, yellow := adFilter.Get(), yellowFilter.Get()
		request, cancel := context.WithTimeout(ctx, 15*time.Second)
		a.runRequest(request, cancel, func(ctx context.Context, client *apiClient) func() {
			method, path := http.MethodGet, "/api/user/tvbox-token"
			if reset {
				method, path = http.MethodPost, path+"/reset"
			}
			data, err := client.do(ctx, method, path, nil)
			var response struct{ Token string }
			if err == nil {
				err = json.Unmarshal(data, &response)
			}
			return func() {
				busy.Set(false)
				if err != nil {
					message.Set("订阅请求失败，请重试")
					return
				}
				if response.Token == "" {
					message.Set("站点未返回订阅凭据")
					return
				}
				params := url.Values{"token": {response.Token}}
				if ad {
					params.Set("adFilter", "true")
				}
				if yellow {
					params.Set("yellowFilter", "true")
				}
				mygo.Clipboard.WriteText(client.base + "/api/tvbox/subscribe?" + params.Encode())
				if reset {
					message.Set("旧订阅已失效，新链接已复制")
				} else {
					message.Set("订阅链接已复制")
				}
			}
		})
	}
	ui.Column().Style(pageStyle).Children(func() {
		a.backButton()
		ui.Text("TVBox 订阅").Style(titleStyle)
		ui.Checkbox(adFilter, "过滤广告")
		ui.Checkbox(yellowFilter, "过滤成人内容")
		ui.Button("复制订阅链接").Style(touchStyle).Disabled(busy).OnClick(func() { request(false) })
		ui.Button("重置订阅链接").Style(touchStyle).Disabled(busy).OnClick(func() { confirm.Set(true) })
		ui.Show(confirm, func() {
			ui.Button("确认重置并停用旧链接").Style(touchStyle).Disabled(busy).OnClick(func() { request(true) })
		})
		ui.Text(message).Style(s.TextColor(s.Palette.TextMuted))
	})
}
