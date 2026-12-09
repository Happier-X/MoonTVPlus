package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	// Register the native library whose manifest supplies Android's transport policy.
	_ "github.com/Happier-X/MoonTVPlus/apps/android-mygo/modules/networkpolicy"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	pageStyle    = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12))
	titleStyle   = s.Of(s.FontSize(23), s.FontWeight(s.Bold))
	mutedStyle   = s.TextColor(s.Palette.TextMuted)
	dangerStyle  = s.TextColor(s.Palette.Danger)
	rowStyle     = s.Of(s.Width(s.Fill), s.Gap(10), s.Align(s.Center))
	touchStyle   = s.Of(s.MinHeight(48), s.Radius(24))
	brandStyle   = s.Of(s.FontSize(30), s.FontWeight(s.Bold), s.TextColor(s.Hex("#27ae60")))
	primaryStyle = s.Of(touchStyle, s.Width(s.Fill), s.Background(s.Hex("#197743")), s.TextColor(s.Hex("#ffffff")))
)

type app struct {
	win    *mygo.Window
	router *ui.Router
	store  sessionStore
	prefs  settings
	api    *apiClient

	siteURL  *ui.Signal[string]
	username *ui.Signal[string]
	password *ui.Signal[string]
	signedIn *ui.Signal[bool]
	notice   *ui.Signal[string]
	busy     *ui.Signal[bool]

	query           *ui.Signal[string]
	results         *ui.Signal[[]searchResult]
	searched        *ui.Signal[bool]
	historyRevision *ui.Signal[int]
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

	site, siteErr := normalizeSiteURL(saved.SiteURL)
	startNotice := ""
	if siteErr != nil && strings.TrimSpace(saved.SiteURL) != "" {
		site = strings.TrimSpace(saved.SiteURL)
		startNotice = siteErr.Error()
	}

	a := &app{
		router:          ui.NewRouter("/"),
		store:           store,
		prefs:           saved,
		api:             newAPIClient(site, token),
		siteURL:         ui.NewSignal(site),
		username:        ui.NewSignal(saved.Username),
		password:        ui.NewSignal(""),
		signedIn:        ui.NewSignal(token != "" && siteErr == nil),
		notice:          ui.NewSignal(startNotice),
		busy:            ui.NewSignal(false),
		query:           ui.NewSignal(saved.LastQuery),
		results:         ui.NewSignalFunc[[]searchResult](nil, nil),
		searched:        ui.NewSignal(false),
		historyRevision: ui.NewSignal(0),
	}
	a.bindSession(a.api)
	return a
}

// saveRenewedToken 把 /api/auth/refresh 换到的新 token 写回本地会话。
func (a *app) bindSession(client *apiClient) {
	client.onRenew = func(token string) {
		a.win.Update(func() {
			if a.api == client && a.signedIn.Get() {
				if err := a.store.saveToken(token); err != nil {
					log.Printf("保存续期会话失败：%v", err)
				}
			}
		})
	}
}

// view 是窗口的根视图：一个 Router，页面与控件都在 main.go 里。
func (a *app) view() {
	light := ui.LightTheme().WithAccent(s.Hex("#197743"))
	dark := ui.DarkTheme().WithAccent(s.Hex("#52c77a"))
	light.Background = s.Hex("#f8f9fa")
	dark.Background = s.Hex("#121212")
	switch a.prefs.Theme {
	case "light":
		ui.Current().SetTheme(light)
	case "dark":
		ui.Current().SetTheme(dark)
	default:
		ui.Current().SetThemes(light, dark)
	}
	// 手机上交给系统导航栈：顶部标题栏、Android 返回键都由系统处理。
	a.router.SystemStack = true

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		a.router.View(func(r *ui.Route) {
			switch {
			case r.Match("/"):
				r.Title("MoonTVPlus")
				ui.Show(a.signedIn, a.homePage, a.accountPage)
			case r.Match("/account"):
				r.Title("我的")
				a.accountPage()
			case r.Match("/settings"):
				r.Title("设置")
				a.settingsPage()
			case r.Match("/favorites"):
				r.Title("收藏")
				a.libraryPage(true)
			case r.Match("/history"):
				r.Title("观看历史")
				a.libraryPage(false)
			case r.Match("/search"):
				r.Title("搜索")
				a.searchPage()
			case r.Match("/detail/{source}/{id}"):
				r.Title("详情")
				a.detailPage(r.Param("id"), r.Param("source"))
			case r.Match("/play/{source}/{id}/{index}"):
				r.Title("播放")
				source, id, index := r.Param("source"), r.Param("id"), r.Param("index")
				// Router history keeps hidden pages alive. Unmount the player on departure.
				page, _, _ := strings.Cut(playPath(source, id, atoi(index), 0), "?")
				ui.Show(func() bool {
					location, _, _ := strings.Cut(a.router.Location(), "?")
					return location == page
				}, func() {
					ui.Dynamic(func() { a.playPage(id, source, index, r.Query("position")) })
				})
			case r.Match("/direct"):
				r.Title("直链播放")
				a.directPage()
			case r.Match("/live"):
				r.Title("电视直播")
				a.livePage("")
			case r.Match("/live/channels"):
				r.Title("频道")
				a.livePage(r.Query("source"))
			default:
				ui.Text("页面不存在").Style(mutedStyle)
			}
		}).Style(s.Width(s.Fill), s.Grow(1))
	})
}

// accountPage 是站点地址配置与登录页。
func (a *app) accountPage() {
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(pageStyle).Children(func() {
			a.backButton()
			ui.Text("MoonTVPlus").Style(brandStyle)

			ui.Show(a.signedIn, func() {
				ui.Text(a.api.base).Style(mutedStyle)
				ui.Text(func() string {
					if name := strings.TrimSpace(a.username.Get()); name != "" {
						return "账号：" + name
					}
					return "账号：站点单密码模式"
				}).Style(mutedStyle)
				ui.Button("设置").Style(touchStyle).OnClick(func() { a.router.Push("/settings") })
				ui.Button("退出登录").Style(touchStyle, s.Width(s.Fill)).OnClick(func() {
					a.signOut()
				})
			}, func() {
				ui.Text("登录你的站点").Style(titleStyle)
				ui.TextInput(a.siteURL).Placeholder("https:// 或 http:// 站点").Autocorrect(false).
					Label("站点地址").Style(s.Width(s.Fill), s.MinHeight(48))
				ui.TextInput(a.username).
					Placeholder("用户名（站点单密码模式可留空）").
					Autocorrect(false).Label("用户名").Style(s.Width(s.Fill), s.MinHeight(48))
				ui.TextInput(a.password).
					Placeholder("密码").
					Password(true).OnSubmit(a.signIn).Label("密码").Style(s.Width(s.Fill), s.MinHeight(48))
				ui.PrimaryButton("登录").Style(primaryStyle).Disabled(a.busy).OnClick(func() {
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

func (a *app) searchPage() {
	source, year := ui.NewSignal(""), ui.NewSignal("")
	ui.Effect(func() {
		if a.busy.Get() {
			source.Set("")
			year.Set("")
		}
	})
	ui.Column().Style(pageStyle).Children(func() {
		a.backButton()
		ui.Text("搜索").Style(titleStyle)
		ui.Row().Style(rowStyle).Children(func() {
			ui.TextInput(a.query).
				Placeholder("输入片名").
				Autocorrect(false).
				OnSubmit(func() {
					a.searchNow()
				}).
				Label("搜索").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(48))
			ui.PrimaryButton("搜索").Style(touchStyle).Disabled(a.busy).OnClick(func() {
				a.searchNow()
			})
		})

		a.searchSuggestions()
		ui.Show(a.searched, func() {
			ui.Row().Style(rowStyle).Children(func() {
				ui.TextInput(source).Placeholder("片源筛选").Label("片源筛选").Style(s.Grow(1), s.MinWidth(0))
				ui.TextInput(year).Placeholder("年份筛选").Label("年份筛选").Style(s.Grow(1), s.MinWidth(0))
			})
		})
		ui.Show(a.busy, func() { ui.Text("正在搜索…").Style(mutedStyle) })
		ui.Show(a.searched, func() {
			ui.Text(func() string {
				if count := len(a.results.Get()); count > 0 {
					return fmt.Sprintf("%d 条结果", count)
				}
				return "没有搜索到结果"
			}).Style(mutedStyle)
		})
		a.noticeLine()

		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Dynamic(func() {
					seen := make(map[[2]string]bool)
					for _, item := range a.results.Get() {
						if !matchesSearchFilter(item, source.Get(), year.Get()) {
							continue
						}
						if a.prefs.AggregateSearch && item.Year != "" && item.Year != "unknown" {
							key := [2]string{item.Title, item.Year}
							if seen[key] {
								continue
							}
							seen[key] = true
						}
						a.resultRow(item)
					}
				})
			})
		})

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
	a.mediaRow(item.Title, strings.Join(meta, " · "), item.Poster, func() {
		a.openDetail(item.Source, item.ID)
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
		a.backButton()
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

	a.load(func(ctx context.Context, client *apiClient) func() {
		res, err := client.detail(ctx, source, id, false)
		return func() {
			if err != nil {
				problem.Set(humanError(err))
				return
			}
			detail.Set(&res)
		}
	})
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
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
				a.mediaRow(detail.Title, strings.Join(meta, " · "), detail.Poster, nil)
				if desc := plainDescription(detail.Desc); desc != "" {
					ui.Text(desc)
				}
				a.favoriteButton(detail)
				a.detailExtras(detail)
				a.sourceChoices(detail)
				ui.Textf("选集 · %d 集", len(detail.Episodes)).Style(titleStyle)
				for index := range detail.Episodes {
					a.episodeRow(detail, index)
				}
			})
		})
	})
}

func (a *app) episodeRow(detail *searchResult, index int) {
	label := episodeLabel(detail, index)
	ui.Button(label).Style(touchStyle, s.Width(s.Fill)).OnClick(func() {
		a.openPlayback(detail.Source, detail.ID, index, 0)
	})
}

// playPage 取一次 fresh 分集（/api/source-detail），再交给平台播放器。
func (a *app) playPage(id, source, indexRaw, positionRaw string) {
	index := atoi(indexRaw)
	position, _ := strconv.ParseInt(positionRaw, 10, 64)
	detail := ui.NewSignal[*searchResult](nil)
	problem := ui.NewSignal("")
	ui.Column().Style(pageStyle).Children(func() {
		a.backButton()
		ui.Show(func() bool { return problem.Get() != "" }, func() {
			ui.Text(problem).Style(dangerStyle)
		})
		ui.Show(func() bool { return detail.Get() == nil && problem.Get() == "" }, func() {
			ui.Text("正在获取播放地址…").Style(mutedStyle)
		})
		ui.Show(func() bool { return detail.Get() != nil }, func() {
			a.playBody(detail.Get(), index, position)
		})
	})
	a.load(func(ctx context.Context, client *apiClient) func() {
		res, err := client.detail(ctx, source, id, true)
		return func() {
			if err != nil {
				problem.Set(humanError(err))
				return
			}
			detail.Set(&res)
		}
	})
}

func (a *app) playBody(detail *searchResult, index int, position int64) {
	if index < 0 || index >= len(detail.Episodes) {
		ui.Text("该分集已不可用").Style(dangerStyle)
		return
	}
	ui.Text(detail.Title + " · " + episodeLabel(detail, index)).Style(titleStyle)
	lastSaved := max(0, position) * 1000
	next := func() {
		a.router.Replace(playPath(detail.Source, detail.ID, index+1, 0))
	}
	advanced := false
	a.playVideo(a.api.vodURL(detail, index), position, func(current videoState) {
		if current.PositionMS >= 5000 && current.DurationMS > 0 &&
			absMilliseconds(current.PositionMS-lastSaved) >= 5000 {
			lastSaved = current.PositionMS
			a.saveProgress(detail, index, current)
		}
		if current.Ended && !advanced && a.prefs.AutoNext && index+1 < len(detail.Episodes) {
			advanced = true
			a.win.Update(next)
		}
	})
	if index+1 < len(detail.Episodes) {
		ui.Button("下一集").Style(touchStyle).OnClick(next)
	}
	ui.Button("换源或选集").Style(touchStyle).OnClick(a.router.Back)
}

func (a *app) playVideo(episode string, position int64, save func(videoState)) {
	reload := ui.NewSignal(0)
	problem := ui.NewSignal("")
	ui.Dynamic(func() {
		reload.Get()
		a.mountVideo(episode, position, save, func(player videoState) {
			position = player.PositionMS / 1000
			work := func(ctx context.Context, client *apiClient) func() {
				var err error
				if player.Unauthorized {
					err = client.refresh(ctx)
				}
				return func() {
					problem.Set(humanError(err))
					if err == nil {
						reload.Set(reload.Get() + 1)
					}
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			a.runRequest(ctx, cancel, work)
		})
	})
	ui.Show(func() bool { return problem.Get() != "" }, func() { ui.Text(problem).Style(dangerStyle) })
}

func (a *app) mountVideo(episode string, position int64, save func(videoState), retry func(videoState)) {
	episode = strings.TrimSpace(episode)
	if problem := playbackURLProblem(episode); problem != "" {
		ui.Text(problem).Style(dangerStyle)
		return
	}
	player, err := newVideoPlayer(a.win, a.api, episode, position, a.prefs)
	if err != nil {
		ui.Text("内嵌播放不可用").Style(dangerStyle)
		ui.Text(err.Error()).Style(mutedStyle)
		return
	}
	state := ui.NewSignal(videoState{})
	player.OnState(func(current videoState) {
		state.Set(current)
		save(current)
	})
	ui.OnCleanup(func() {
		save(player.State())
		player.Close()
	})
	ui.Show(func() bool { return state.Get().Error != "" }, func() {
		ui.Text(func() string { return "播放失败 · " + state.Get().Error }).Style(dangerStyle)
		ui.Button("重试播放").Style(touchStyle).OnClick(func() { retry(player.State()) })
	})
	ui.Show(func() bool { return !state.Get().Ready && state.Get().Error == "" }, func() {
		ui.Text("正在缓冲…").Style(mutedStyle)
	})
	player.Mount().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(160))
	ui.Show(func() bool { return state.Get().DurationMS > 0 }, func() {
		ui.ProgressBar(func() float64 {
			current := state.Get()
			return float64(current.PositionMS) / float64(max(1, current.DurationMS))
		}).Style(s.Width(s.Fill))
	})
	ui.Show(func() bool { return state.Get().DurationMS > 0 }, func() {
		fraction := ui.NewSignal(0.0)
		ui.Slider(fraction, 0, 1).Label("跳转位置").Style(s.Width(s.Fill))
		ui.Button("跳转").Style(touchStyle).OnClick(func() {
			player.SeekTo(int64(fraction.Get() * float64(player.State().DurationMS)))
		})
	})
	ui.Row().Style(rowStyle, s.Justify(s.Center)).Children(func() {
		ui.Button(fmt.Sprintf("−%d 秒", a.prefs.seekSeconds())).Style(touchStyle).OnClick(func() {
			player.SeekTo(max(0, player.State().PositionMS-a.prefs.seekSeconds()*1000))
		})
		ui.PrimaryButton(func() string {
			if state.Get().Playing {
				return "暂停"
			}
			return "播放"
		}).Style(touchStyle).Disabled(func() bool { return !state.Get().Ready }).OnClick(func() {
			if player.State().Playing {
				player.Pause()
			} else {
				player.Play()
			}
		})
		ui.Button(fmt.Sprintf("+%d 秒", a.prefs.seekSeconds())).Style(touchStyle).OnClick(func() {
			current := player.State()
			if current.DurationMS > 0 {
				player.SeekTo(min(current.DurationMS, current.PositionMS+a.prefs.seekSeconds()*1000))
			}
		})
	})
	fullscreen := ui.NewSignal(false)
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, track := range []struct {
			kind, label string
			available   func(videoState) bool
		}{
			{"video", "画质", func(v videoState) bool { return v.Video }},
			{"audio", "音轨", func(v videoState) bool { return v.Audio }},
			{"text", "字幕", func(v videoState) bool { return v.Text }},
		} {
			ui.Show(func() bool { return track.available(state.Get()) }, func() {
				ui.Button(track.label).Style(touchStyle).OnClick(func() { player.ChooseTracks(track.kind) })
			})
		}
		ui.Button(func() string {
			if fullscreen.Get() {
				return "退出全屏"
			}
			return "全屏"
		}).Style(touchStyle).OnClick(func() {
			fullscreen.Set(!fullscreen.Get())
			player.SetFullscreen(fullscreen.Get())
		})
	})
	rates := playbackRates
	rateIndex := ui.NewSignal(a.prefs.speedIndex())
	ui.Button(func() string { return fmt.Sprintf("%g×", rates[rateIndex.Get()]) }).
		Style(touchStyle, s.AlignSelf(s.Start)).
		Disabled(func() bool { return !state.Get().Ready }).
		OnClick(func() {
			next := (rateIndex.Get() + 1) % len(rates)
			rateIndex.Set(next)
			player.SetRate(rates[next])
		})
	ui.Text(func() string {
		current := state.Get()
		if current.DurationMS <= 0 {
			return clock(current.PositionMS)
		}
		return clock(current.PositionMS) + " / " + clock(current.DurationMS)
	}).Style(mutedStyle)
}

func (a *app) saveProgress(detail *searchResult, index int, current videoState) {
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
		SearchTitle:   detail.Title,
	}

	client := a.api
	source, id := detail.Source, detail.ID
	write := a.historyMutation(client, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return client.savePlayRecord(ctx, source, id, record)
	})
	go func() {
		if err := write(); err != nil {
			log.Printf("保存播放进度失败：%v", err)
		}
	}()
}

// Reserve mutations on the UI thread so a late save cannot recreate a deleted record.
func (a *app) historyMutation(client *apiClient, mutate func() error) func() error {
	previous := client.historyTail
	done := make(chan struct{})
	client.historyTail = done
	return func() error {
		if previous != nil {
			<-previous
		}
		defer close(done)
		err := mutate()
		if err == nil {
			a.win.Update(func() {
				if a.api == client {
					a.historyRevision.Set(a.historyRevision.Get() + 1)
				}
			})
		}
		return err
	}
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
				a.notice.Set("站点没有返回客户端会话")
				return
			}
			if err := a.store.saveToken(result.Token); err != nil {
				// 存不下来不拦本次会话：token 仍在内存里，下次启动需要重新登录。
				log.Printf("保存登录会话失败（本次会话仍可用）：%v", err)
			}
			if a.prefs.SiteURL != base || a.prefs.Username != username {
				a.query.Set("")
			}
			a.prefs.SiteURL, a.prefs.Username, a.prefs.LastQuery = base, username, a.query.Get()
			if err := a.store.saveSettings(a.prefs); err != nil {
				log.Printf("保存站点设置失败：%v", err)
			}
			a.api = newAPIClient(base, result.Token)
			a.bindSession(a.api)
			a.password.Set("")
			a.signedIn.Set(true)
			a.notice.Set("")
		})
	}()
}

func (a *app) signOut() {
	if err := a.store.clearToken(); err != nil {
		log.Printf("清除登录会话失败：%v", err)
	}
	a.api = newAPIClient(a.siteURL.Get(), "")
	a.signedIn.Set(false)
	a.query.Set("")
	a.results.Set(nil)
	a.searched.Set(false)
	a.busy.Set(false)
	a.router.Back()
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
	a.results.Set(nil)

	client := a.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		items, err := client.streamSearch(ctx, query, func(batch []searchResult) {
			a.win.Update(func() {
				if a.api != client {
					return
				}
				if a.prefs.ExactSearch {
					batch = filterExact(batch, query)
				}
				a.results.Set(append(append([]searchResult(nil), a.results.Get()...), batch...))
			})
		})
		if err == nil {
			_, _ = client.do(ctx, "POST", "/api/searchhistory", map[string]string{"keyword": query})
		}

		a.win.Update(func() {
			if a.api != client {
				return
			}
			a.busy.Set(false)
			if err != nil {
				a.notice.Set(humanError(err))
				return
			}
			if a.prefs.ExactSearch {
				items = filterExact(items, query)
			}
			a.results.Set(items)
			a.searched.Set(true)
			a.prefs.LastQuery = query
			if saveErr := a.store.saveSettings(a.prefs); saveErr != nil {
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
	case errors.Is(err, errRedirectPlain):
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
