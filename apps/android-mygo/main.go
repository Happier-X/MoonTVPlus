package main

// MoonTVPlus 的 MyGo 预览客户端（首版，最小可审查候选）。
//
// 界面形态：MyGo 原生 Go UI（package ui），不使用 WebView 套网页。
// 最短路径：站点地址 + 登录 -> 搜索 -> 详情 -> HLS 播放。
// 站点契约与字段见 api.go 顶部注释与 README。

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	pageStyle   = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12))
	titleStyle  = s.Of(s.FontSize(20), s.FontWeight(s.Bold))
	mutedStyle  = s.TextColor(s.Palette.TextMuted)
	dangerStyle = s.TextColor(s.Palette.Danger)
	rowStyle    = s.Of(s.Width(s.Fill), s.Gap(10), s.Align(s.Center))
)

type app struct {
	win    *mygo.Window
	router *ui.Router
	store  sessionStore
	api    *apiClient

	siteURL  *ui.Signal[string]
	username *ui.Signal[string]
	password *ui.Signal[string]
	signedIn *ui.Signal[bool]
	notice   *ui.Signal[string]
	busy     *ui.Signal[bool]

	query    *ui.Signal[string]
	results  *ui.Signal[[]searchResult]
	searched *ui.Signal[bool]

	player videoPlayer
	saved  map[string]int64 // source+"+"+id -> 已保存的毫秒位置（只在主线程读写）
}

func main() {
	mygo.App.WhenReady(func() {
		a := newApp()
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:   "MoonTVPlus",
			Width:   420,
			Height:  780,
			Content: ui.View(a.view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func newApp() *app {
	store := newDeviceStore()
	saved := store.loadSettings()
	token, err := store.loadToken()
	if err != nil {
		log.Printf("读取登录会话失败：%v", err)
	}

	// 站点地址按 HTTPS-only 复核：早先版本可能存过 http:// 站点，现在按"未配置"处理，
	// 但把原文回填到输入框，用户能直接改成 https 后重新登录。
	site, siteErr := normalizeSiteURL(saved.SiteURL)
	startNotice := ""
	if siteErr != nil && strings.TrimSpace(saved.SiteURL) != "" {
		site = strings.TrimSpace(saved.SiteURL)
		startNotice = siteErr.Error()
		log.Printf("已保存的站点地址不符合 HTTPS-only 规则，需要重新填写：%v", siteErr)
	}

	a := &app{
		router:   ui.NewRouter("/"),
		store:    store,
		api:      newAPIClient(site, token),
		siteURL:  ui.NewSignal(site),
		username: ui.NewSignal(saved.Username),
		password: ui.NewSignal(""),
		signedIn: ui.NewSignal(token != "" && siteErr == nil),
		notice:   ui.NewSignal(startNotice),
		busy:     ui.NewSignal(false),
		query:    ui.NewSignal(saved.LastQuery),
		results:  ui.NewSignal([]searchResult{}),
		searched: ui.NewSignal(false),
		saved:    map[string]int64{},
	}
	a.api.onRenew = a.saveRenewedToken
	return a
}

// saveRenewedToken 把 /api/auth/refresh 换到的新 token 写回本地会话。
func (a *app) saveRenewedToken(token string) {
	if err := a.store.saveToken(token); err != nil {
		log.Printf("保存续期会话失败：%v", err)
	}
}

// view 是窗口的根视图：一个 Router，页面与控件都在 main.go 里。
func (a *app) view() {
	// 手机上交给系统导航栈：顶部标题栏、Android 返回键都由系统处理。
	a.router.SystemStack = true

	// 离开播放页就销毁播放器，避免返回后声音继续。
	ui.Effect(func() {
		path := a.router.Path()
		if a.player != nil && !strings.HasPrefix(path, "/play/") {
			a.player.Close()
			a.player = nil
		}
	})

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		a.router.View(func(r *ui.Route) {
			switch {
			case r.Match("/"):
				r.Title("MoonTVPlus")
				a.accountPage()
			case r.Match("/search"):
				r.Title("搜索")
				a.searchPage()
			case r.Match("/detail/{id}"):
				r.Title("详情")
				a.detailPage(r.Param("id"), r.Query("source"))
			case r.Match("/play/{id}/{index}"):
				r.Title("播放")
				a.playPage(r.Param("id"), r.Query("source"), r.Param("index"))
			default:
				ui.Text("页面不存在").Style(mutedStyle)
			}
		})
	})
}

// accountPage 是站点地址配置与登录页。
func (a *app) accountPage() {
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(pageStyle).Children(func() {
			ui.Text("MoonTVPlus · MyGo 预览").Style(titleStyle)
			ui.Text("首版只接通一条路径：站点登录、搜索、详情、HLS 播放。").Style(mutedStyle)
			ui.Text("预览版只支持 HTTPS 站点：http:// 地址会被拒绝，也不会发出请求（见 ACCEPTANCE.md）。").Style(mutedStyle)

			ui.TextInput(a.siteURL).
				Placeholder("https://你的站点").
				Label("站点地址").
				Autocorrect(false)

			ui.Show(a.signedIn, func() {
				ui.Text("已保存登录会话").Style(mutedStyle)
				ui.Text(func() string {
					if name := strings.TrimSpace(a.username.Get()); name != "" {
						return "账号：" + name
					}
					return "账号：站点单密码模式"
				}).Style(mutedStyle)
				ui.Button("开始搜索").Style(s.Width(s.Fill)).OnClick(func() {
					a.notice.Set("")
					a.router.Push("/search")
				})
				ui.Button("清除会话并重新登录").Style(s.Width(s.Fill)).OnClick(func() {
					a.signOut()
				})
			}, func() {
				ui.TextInput(a.username).
					Placeholder("用户名（站点单密码模式可留空）").
					Label("用户名").
					Autocorrect(false)
				ui.TextInput(a.password).
					Placeholder("密码").
					Label("密码").
					Password(true)
				ui.Button("保存站点并登录").Style(s.Width(s.Fill)).OnClick(func() {
					a.signIn()
				})
			})

			a.noticeLine()
			ui.Show(a.busy, func() {
				ui.Text("请求中…").Style(mutedStyle)
			})
		})
	})
}

// searchPage 是首版的内容入口（只做搜索，不做首页推荐）。
func (a *app) searchPage() {
	ui.Column().Style(pageStyle).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.TextInput(a.query).
				Placeholder("输入片名").
				Label("搜索").
				Autocorrect(false).
				OnSubmit(func() {
					a.searchNow()
				}).
				Style(s.Grow(1))
			ui.Button("搜索").OnClick(func() {
				a.searchNow()
			})
		})

		ui.Text(func() string {
			return fmt.Sprintf("%d 条结果", len(a.results.Get()))
		}).Style(mutedStyle)
		ui.Show(func() bool { return a.searched.Get() && len(a.results.Get()) == 0 }, func() {
			ui.Text("没有搜索到结果").Style(mutedStyle)
		})

		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Dynamic(func() {
					for _, item := range a.results.Get() {
						a.resultRow(item)
					}
				})
			})
		})

		a.noticeLine()
	})
}

func (a *app) resultRow(item searchResult) {
	meta := make([]string, 0, 3)
	if item.SourceName != "" {
		meta = append(meta, item.SourceName)
	}
	if item.Year != "" && item.Year != "unknown" {
		meta = append(meta, item.Year)
	}
	if item.Remarks != "" {
		meta = append(meta, item.Remarks)
	}
	label := item.Title
	if len(meta) > 0 {
		label += "  ·  " + strings.Join(meta, " · ")
	}

	ui.Button(label).Style(s.Width(s.Fill)).OnClick(func() {
		a.router.Push("/detail/" + url.PathEscape(item.ID) + "?source=" + url.QueryEscape(item.Source))
	})
}

// detailPage 取 /api/detail，展示分集入口。
func (a *app) detailPage(id, source string) {
	if source == "" {
		ui.Text("缺少 source 参数，无法取详情").Style(dangerStyle)
		return
	}

	detail := ui.NewSignal[*searchResult](nil)
	problem := ui.NewSignal("")

	ui.Column().Style(pageStyle).Children(func() {
		ui.Show(func() bool { return problem.Get() != "" }, func() {
			ui.Text(problem).Style(dangerStyle)
		})
		ui.Show(func() bool { return detail.Get() == nil && problem.Get() == "" }, func() {
			ui.Text("加载详情中…").Style(mutedStyle)
		})
		ui.Show(func() bool { return detail.Get() != nil }, func() {
			a.detailBody(detail.Get())
		})
	})

	go func() {
		client := a.api
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		res, err := client.detail(ctx, source, id, false)
		a.win.Update(func() {
			if err != nil {
				problem.Set(humanError(err))
				return
			}
			detail.Set(&res)
		})
	}()
}

func (a *app) detailBody(detail *searchResult) {
	meta := make([]string, 0, 3)
	if detail.SourceName != "" {
		meta = append(meta, detail.SourceName)
	}
	if detail.Year != "" && detail.Year != "unknown" {
		meta = append(meta, detail.Year)
	}
	if detail.TypeName != "" {
		meta = append(meta, detail.TypeName)
	}

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(10)).Children(func() {
		ui.Text(detail.Title).Style(titleStyle)
		if len(meta) > 0 {
			ui.Text(strings.Join(meta, " · ")).Style(mutedStyle)
		}
		ui.Textf("共 %d 集", len(detail.Episodes)).Style(mutedStyle)

		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				for index := range detail.Episodes {
					a.episodeRow(detail, index)
				}
			})
		})
	})
}

func (a *app) episodeRow(detail *searchResult, index int) {
	label := episodeLabel(detail, index)
	ui.Button(label).Style(s.Width(s.Fill)).OnClick(func() {
		a.router.Push(fmt.Sprintf(
			"/play/%s/%d?source=%s",
			url.PathEscape(detail.ID), index, url.QueryEscape(detail.Source),
		))
	})
}

// playPage 取一次 fresh 分集（/api/source-detail），再交给平台播放器。
func (a *app) playPage(id, source, indexRaw string) {
	if source == "" {
		ui.Text("缺少 source 参数，无法播放").Style(dangerStyle)
		return
	}

	index := atoi(indexRaw)
	if index < 0 {
		ui.Text("分集序号无效").Style(dangerStyle)
		return
	}

	detail := ui.NewSignal[*searchResult](nil)
	problem := ui.NewSignal("")
	state := ui.NewSignal(videoState{})

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(8))).Children(func() {
		ui.Show(func() bool { return problem.Get() != "" }, func() {
			ui.Text(problem).Style(dangerStyle)
		})
		ui.Show(func() bool { return detail.Get() == nil && problem.Get() == "" }, func() {
			ui.Text("取播放地址中…").Style(mutedStyle)
		})
		ui.Show(func() bool { return detail.Get() != nil }, func() {
			a.playBody(detail.Get(), index, state)
		})
	})

	go func() {
		client := a.api
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		res, err := client.detail(ctx, source, id, true)
		a.win.Update(func() {
			if err != nil {
				problem.Set(humanError(err))
				return
			}
			detail.Set(&res)
		})
	}()
}

func (a *app) playBody(detail *searchResult, index int, state *ui.Signal[videoState]) {
	if index >= len(detail.Episodes) {
		ui.Textf("分集序号超出范围（共 %d 集）", len(detail.Episodes)).Style(dangerStyle)
		return
	}

	// HTTPS-only：http 直链、站内相对地址都在这里被拦下，不进播放器、不放行。
	episode := strings.TrimSpace(detail.Episodes[index])
	if problem := playbackURLProblem(episode); problem != "" {
		ui.Text(problem).Style(dangerStyle)
		return
	}

	if a.player != nil {
		a.player.Close()
		a.player = nil
	}

	player, err := newVideoPlayer(a.win, episode, true)
	if err != nil {
		ui.Text("内嵌播放不可用").Style(dangerStyle)
		ui.Text(err.Error()).Style(mutedStyle)
		ui.Text("首版内嵌播放依赖 MyGo videoplayer 插件（Android 上是 MediaPlayer）；桌面开发环境没有播放器属正常。").Style(mutedStyle)
		return
	}
	a.player = player

	player.OnState(func(current videoState) {
		state.Set(current)
		a.maybeSaveProgress(detail, index, current)
	})

	ui.Text(detail.Title + "  ·  " + episodeLabel(detail, index)).Style(s.FontSize(15), s.FontWeight(s.Bold))

	ui.Show(func() bool { return state.Get().Error != "" }, func() {
		ui.Text(func() string { return "播放器报错：" + state.Get().Error }).Style(dangerStyle)
	})

	ui.WebView(player.Element()).Style(s.Width(s.Fill), s.Grow(1))

	ui.Row().Style(rowStyle).Children(func() {
		ui.Button(func() string {
			if state.Get().Playing {
				return "暂停"
			}
			return "播放"
		}).OnClick(func() {
			if player.State().Playing {
				player.Pause()
			} else {
				player.Play()
			}
		})
		ui.Text(func() string {
			current := state.Get()
			if current.DurationMS <= 0 {
				return "时长未知"
			}
			return clock(current.PositionMS) + " / " + clock(current.DurationMS)
		}).Style(mutedStyle)
		ui.Button("关闭").OnClick(func() {
			player.Close()
			a.player = nil
			a.router.Back()
		})
	})

	ui.Text("首版不提供进度条拖动、字幕、弹幕与画质切换；暂停时会把进度写入站点播放记录。只播放 https:// 直链。").Style(mutedStyle)
}

// maybeSaveProgress 在暂停/停下时把进度写回 /api/playrecords，5 秒内的重复位置不重发。
func (a *app) maybeSaveProgress(detail *searchResult, index int, current videoState) {
	if current.Playing || current.Ended {
		return
	}
	if current.PositionMS < 5000 || current.DurationMS <= 0 {
		return
	}

	key := detail.Source + "+" + detail.ID
	if last, ok := a.saved[key]; ok && absMilliseconds(current.PositionMS-last) < 5000 {
		return
	}
	a.saved[key] = current.PositionMS

	record := playRecord{
		Title:         detail.Title,
		SourceName:    detail.SourceName,
		Cover:         detail.Poster,
		Year:          detail.Year,
		Index:         index + 1, // 与网页一致用 1 基索引（src/app/play/page.tsx:6619）
		TotalEpisodes: len(detail.Episodes),
		PlayTime:      current.PositionMS / 1000,
		TotalTime:     current.DurationMS / 1000,
		SaveTime:      time.Now().UnixMilli(),
		SearchTitle:   a.query.Get(),
	}

	client := a.api
	source, id := detail.Source, detail.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := client.savePlayRecord(ctx, source, id, record); err != nil {
			// 只记录失败类别与状态，不打印 token。
			log.Printf("保存播放进度失败：%v", err)
		}
	}()
}

func (a *app) signIn() {
	if a.busy.Get() {
		return
	}
	base, err := normalizeSiteURL(a.siteURL.Get())
	if err != nil {
		a.notice.Set(err.Error())
		return
	}
	a.siteURL.Set(base)
	a.notice.Set("")
	a.busy.Set(true)

	username := strings.TrimSpace(a.username.Get())
	password := a.password.Get()

	go func() {
		client := newAPIClient(base, "")
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		result, loginErr := client.login(ctx, username, password)

		a.win.Update(func() {
			a.busy.Set(false)
			if loginErr != nil {
				a.notice.Set(humanError(loginErr))
				return
			}
			if result.Token == "" {
				a.notice.Set("站点没有返回登录 token（可能未启用 PASSWORD），首版无法继续")
				return
			}
			if err := a.store.saveToken(result.Token); err != nil {
				// 存不下来不拦本次会话：token 仍在内存里，下次启动需要重新登录。
				log.Printf("保存登录会话失败（本次会话仍可用）：%v", err)
			}
			if err := a.store.saveSettings(settings{
				SiteURL:   base,
				Username:  username,
				LastQuery: a.query.Get(),
			}); err != nil {
				log.Printf("保存站点设置失败：%v", err)
			}
			a.api = newAPIClient(base, result.Token)
			a.api.onRenew = a.saveRenewedToken
			a.password.Set("")
			a.signedIn.Set(true)
			a.notice.Set("")
			a.router.Push("/search")
		})
	}()
}

func (a *app) signOut() {
	if err := a.store.clearToken(); err != nil {
		log.Printf("清除登录会话失败：%v", err)
	}
	a.api = newAPIClient(a.siteURL.Get(), "")
	a.signedIn.Set(false)
	a.notice.Set("")
}

func (a *app) searchNow() {
	if a.busy.Get() {
		return
	}
	query := strings.TrimSpace(a.query.Get())
	if query == "" {
		a.notice.Set("请输入片名")
		return
	}

	a.notice.Set("")
	a.searched.Set(false)
	a.busy.Set(true)

	client := a.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		items, err := client.search(ctx, query)

		a.win.Update(func() {
			a.busy.Set(false)
			a.searched.Set(true)
			if err != nil {
				a.notice.Set(humanError(err))
				return
			}
			a.results.Set(items)
			if saveErr := a.store.saveSettings(settings{
				SiteURL:   a.siteURL.Get(),
				Username:  strings.TrimSpace(a.username.Get()),
				LastQuery: query,
			}); saveErr != nil {
				log.Printf("保存最近搜索失败：%v", saveErr)
			}
		})
	}()
}

func (a *app) noticeLine() {
	ui.Show(func() bool { return a.notice.Get() != "" }, func() {
		ui.Text(a.notice).Style(dangerStyle)
	})
}

func humanError(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "站点响应超时，请检查站点地址与网络"
	case errors.Is(err, errSessionExpired):
		return "登录会话已过期，请返回首页重新登录"
	case errors.Is(err, errBaseNotHTTPS), errors.Is(err, errRedirectPlain):
		// HTTPS-only 的两道防线，直接用中文原文。
		return err.Error()
	case isUnauthorized(err):
		return "站点判定未登录（401），请返回首页重新登录"
	}

	var apiErr *apiError
	if errors.As(err, &apiErr) {
		return apiErr.Error()
	}
	return "请求失败：" + truncateRunes(err.Error(), 160)
}

// 站点地址与播放直链的校验在 urlcheck.go（HTTPS-only，纯函数，带用例）。

func episodeLabel(detail *searchResult, index int) string {
	if index >= 0 && index < len(detail.EpisodeTitles) {
		if title := strings.TrimSpace(detail.EpisodeTitles[index]); title != "" {
			return title
		}
	}
	return fmt.Sprintf("第 %d 集", index+1)
}

func atoi(raw string) int {
	value := 0
	for _, char := range strings.TrimSpace(raw) {
		if char < '0' || char > '9' {
			return -1
		}
		value = value*10 + int(char-'0')
		if value > 1000000 {
			return -1
		}
	}
	return value
}

func absMilliseconds(value int64) int64 {
	if value < 0 {
		return -value
	}
	return value
}

// clock 把毫秒格式化成 mm:ss 或 h:mm:ss。
func clock(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	total := ms / 1000
	hours := total / 3600
	minutes := (total % 3600) / 60
	seconds := total % 60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	}
	return fmt.Sprintf("%02d:%02d", minutes, seconds)
}
