package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	pageStyle    = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12))
	titleStyle   = s.Of(s.FontSize(20), s.FontWeight(s.Bold))
	mutedStyle   = s.TextColor(s.Palette.TextMuted)
	dangerStyle  = s.TextColor(s.Palette.Danger)
	rowStyle     = s.Of(s.Width(s.Fill), s.Gap(10), s.Align(s.Center))
	touchStyle   = s.Of(s.MinHeight(48), s.Radius(24))
	brandStyle   = s.Of(s.FontSize(30), s.FontWeight(s.Bold), s.TextColor(s.Hex("#27ae60")))
	primaryStyle = s.Of(touchStyle, s.Radius(8), s.Width(s.Fill), s.Background(s.Hex("#15803d")), s.TextColor(s.Hex("#ffffff")))
)

type app struct {
	win            *mygo.Window
	fullscreen     *ui.Signal[bool]
	exitFullscreen func()
	overlay        *ui.Signal[bool]
	router         *ui.Router
	store          sessionStore
	api            *apiClient
	update         releaseUpdateUI

	confirmedPlain   string
	siteURL          *ui.Signal[string]
	username         *ui.Signal[string]
	password         *ui.Signal[string]
	signedIn         *ui.Signal[bool]
	notice           *ui.Signal[string]
	theme            *ui.Signal[mygo.ThemeSource]
	continueWatching *ui.Signal[bool]
	historyRevision  *ui.Signal[int]
	busy             *ui.Signal[bool]

	cancelSearch                 context.CancelFunc
	exactSearch, aggregateSearch *ui.Signal[bool]
	query, submittedQuery        *ui.Signal[string]
	results                      *ui.Signal[[]searchResult]
	searched                     *ui.Signal[bool]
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
		if runtime.GOOS == "android" {
			a.bindAndroidBack()
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func newApp() *app {
	store := newDeviceStore()
	if err := store.importNSHSession(); err != nil {
		// Legacy storage contains a token. Keep read/parse errors out of logs.
		log.Print("无法导入旧版站点或登录信息")
	}
	saved := store.loadSettings()
	token, err := store.loadToken()
	if err != nil {
		log.Printf("读取登录会话失败：%v", err)
	}

	// Revalidate the stored site for this build channel and retain the input for correction.
	site, siteErr := normalizeSiteURL(saved.SiteURL)
	startNotice := ""
	if siteErr != nil && strings.TrimSpace(saved.SiteURL) != "" {
		site = strings.TrimSpace(saved.SiteURL)
		startNotice = siteErr.Error()
		log.Printf("已保存的站点地址未通过校验，需要重新填写：%v", siteErr)
	}

	a := &app{
		router:         ui.NewRouter("/"),
		update:         newReleaseUpdateUI(),
		fullscreen:     ui.NewSignal(false),
		store:          store,
		api:            newAPIClient(site, token),
		siteURL:        ui.NewSignal(site),
		username:       ui.NewSignal(saved.Username),
		password:       ui.NewSignal(""),
		signedIn:       ui.NewSignal(token != "" && siteErr == nil),
		notice:         ui.NewSignal(startNotice),
		busy:           ui.NewSignal(false),
		query:          ui.NewSignal(saved.LastQuery),
		submittedQuery: ui.NewSignal(""),
		results:        ui.NewSignalFunc[[]searchResult](nil, nil),
		searched:       ui.NewSignal(false),
	}
	a.exactSearch = ui.NewSignal(saved.ExactSearch)
	a.aggregateSearch = ui.NewSignal(saved.AggregateSearch)
	a.historyRevision = ui.NewSignal(0)
	a.continueWatching = ui.NewSignal(!saved.HideContinueWatching)
	a.theme = ui.NewSignal(mygo.ThemeSource(saved.Theme))
	if saved.Theme == "" {
		a.theme.Set(mygo.ThemeSystem)
	}
	mygo.Theme.SetSource(a.theme.Get())
	a.bindSession(a.api)
	return a
}

// saveRenewedToken 把 /api/auth/refresh 换到的新 token 写回本地会话。
func (a *app) bindSession(client *apiClient) {
	client.onRenew = func(token string) {
		a.win.Update(func() {
			if a.api == client && a.signedIn.Get() && a.store.loadSettings().SiteURL == client.base {
				if err := a.store.saveToken(token); err != nil {
					log.Printf("保存续期会话失败：%v", err)
				}
			}
		})
	}
}

// view 是窗口的根视图：一个 Router，页面与控件都在 main.go 里。
func (a *app) view() {
	light := ui.LightTheme().WithAccent(s.Hex("#15803d"))
	dark := ui.DarkTheme().WithAccent(s.Hex("#4ade80"))
	light.Background = s.Hex("#f9fafb")
	light.Text = s.Hex("#111827")
	light.Surface = s.Hex("#ffffff")
	dark.Background = s.Hex("#030712")
	dark.Surface = s.Hex("#111827")
	view := ui.Current()
	fullscreenTheme := ui.DarkTheme().WithAccent(s.Hex("#4ade80"))
	fullscreenTheme.Background = s.Hex("#000000")
	ui.Effect(func() {
		if a.fullscreen.Get() {
			view.SetTheme(fullscreenTheme)
		} else {
			view.SetThemes(light, dark)
		}
	})
	ui.Show(a.fullscreen, func() {
		ui.Shortcut(0, ui.KeyBack, func() {
			if a.exitFullscreen != nil {
				a.exitFullscreen()
			}
		})
	})

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		ui.Show(a.signedIn, a.signedInRoutes, a.accountPage)
	})
}

func (a *app) signedInRoutes() {
	a.router.View(func(r *ui.Route) {
		switch {
		case r.Match("/"):
			r.Title("MoonTVPlus")
			a.homePage()
		case r.Match("/browse/{kind}"):
			a.browsePage(r.Param("kind"))
		case r.Match("/account"):
			r.Title("我的")
			a.accountPage()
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
			a.playPage(r.Param("id"), r.Param("source"), r.Param("index"), r.Query("position"))
		case r.Match("/tvbox"):
			a.tvboxPage()
		case r.Match("/advanced"):
			a.siteCatalog("高级推荐", "/api/advanced-recommendation", false)
		case r.Match("/shorts"):
			a.siteCatalog("短剧", "/api/duanju", true)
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
	}).Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0))
}

// accountPage 是站点地址配置与登录页。
func (a *app) accountPage() {
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(pageStyle).Children(func() {
			ui.Show(a.signedIn, func() {
				a.backButton()
				ui.Column().Style(sectionStyle).Children(func() {
					ui.Text(func() string { return firstNonempty(a.username.Get(), "站点单密码模式") }).Style(titleStyle)
					ui.Text(a.api.base).Style(mutedStyle)
					a.homeNav()
					a.tvboxEntry()
				})
				ui.Text("本地设置").Style(titleStyle)
				ui.Column().Style(sectionStyle).Children(a.preferences)
				ui.Column().Style(sectionStyle).Children(func() {
					ui.Text("通用与首页设置").Style(titleStyle)
					a.syncPreferences()
				})
				ui.Button("退出登录").Style(touchStyle, s.Width(s.Fill)).OnClick(a.signOut)
			}, func() {
				ui.Text("MoonTVPlus").Style(brandStyle)
				ui.Text("登录").Style(titleStyle)
				ui.TextInput(a.siteURL).Placeholder("https://站点或 http://局域网 IP").Autocorrect(false).
					ReadOnly(a.busy).Label("站点地址").Style(s.Width(s.Fill), s.MinHeight(48), s.Radius(8))
				ui.TextInput(a.username).
					Placeholder("用户名（站点单密码模式可留空）").
					Autocorrect(false).ReadOnly(a.busy).Label("用户名").Style(s.Width(s.Fill), s.MinHeight(48), s.Radius(8))
				ui.TextInput(a.password).
					Placeholder("密码").
					Password(true).ReadOnly(a.busy).OnSubmit(a.signIn).Label("密码").Style(s.Width(s.Fill), s.MinHeight(48), s.Radius(8))
				ui.PrimaryButton("登录").Style(primaryStyle).Disabled(a.busy).OnClick(func() {
					a.signIn()
				})
			})

			if runtime.GOOS == "android" && previewLANHTTP != "1" {
				a.releaseUpdateControls()
			}
			a.noticeLine()
			ui.Show(a.busy, func() {
				ui.Text("请求中…").Style(mutedStyle)
			})
		})
	})
}

func (a *app) searchPage() {
	onEdit := func() {}
	ui.Column().Style(pageStyle).Children(func() {
		a.backButton()
		ui.Text("搜索").Style(titleStyle)
		ui.Row().Style(rowStyle).Children(func() {
			ui.TextInput(a.query).
				Placeholder("搜索电影、电视剧…").
				Autocorrect(false).
				OnSubmit(func() {
					a.searchNow()
				}).
				OnChange(func() { onEdit() }).Label("搜索").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(48))
			ui.Show(func() bool { return a.query.Get() != "" }, func() {
				ui.Button("清除").Style(touchStyle).Disabled(a.busy).OnClick(func() {
					a.query.Set("")
					a.submittedQuery.Set("")
					a.results.Set(nil)
					a.searched.Set(false)
					a.notice.Set("")
					onEdit()
				})
			})
			ui.PrimaryButton("搜索").Style(touchStyle).Disabled(a.busy).OnClick(func() {
				a.searchNow()
			})
		})

		a.searchHints(&onEdit)
		a.noticeLine()

		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(a.searchResultsView)
		})
	})
}

func (a *app) resultCard(item searchResult) {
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
	posterCard(item.Title, strings.Join(meta, " · "), item.Poster, func() {
		a.openDetail(item.Source, item.ID)
	})
}

// detailPage 取 /api/detail，展示分集入口。
func (a *app) detailPage(id, source string) {
	if source == "" {
		ui.Text("缺少 source 参数，无法取详情").Style(dangerStyle)
		return
	}

	ui.Column().Style(pageStyle).Children(func() {
		a.backButton()
		a.loadDetail(source, id, false, "加载详情中…", a.detailBody)
	})
}

func (a *app) loadDetail(source, id string, fresh bool, loading string, render func(*searchResult)) {
	reload := ui.NewSignal(0)
	ui.Dynamic(func() {
		reload.Get()
		detail := ui.NewSignal[*searchResult](nil)
		problem := ui.NewSignal[error](nil)
		ui.Dynamic(func() {
			info, err := detail.Get(), problem.Get()
			switch {
			case err != nil:
				ui.Text(humanError(err)).Style(dangerStyle)
				ui.Button("重试").Style(touchStyle).OnClick(func() { reload.Set(reload.Get() + 1) })
			case info == nil:
				ui.Text(loading).Style(mutedStyle)
			default:
				render(info)
			}
		})
		a.load(func(ctx context.Context, client *apiClient) func() {
			info, err := client.detail(ctx, source, id, fresh)
			return func() {
				if err != nil {
					problem.Set(err)
				} else {
					detail.Set(&info)
				}
			}
		})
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
	resume := ui.NewSignal(libraryEntry{})
	ui.Dynamic(func() {
		a.historyRevision.Get()
		a.load(func(ctx context.Context, client *apiClient) func() {
			entries, err := readLibrary(ctx, client, playRecordsPath)
			return func() {
				if err == nil {
					for _, entry := range entries {
						if entry.Source == detail.Source && entry.ID == detail.ID && entry.Index > 0 && entry.Index <= len(detail.Episodes) {
							resume.Set(entry)
							return
						}
					}
					resume.Set(libraryEntry{})
				}
			}
		})
	})

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(10)).Children(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
				a.mediaRow(detail.Title, strings.Join(meta, " · "), detail.Poster, nil)
				ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
					if len(detail.Episodes) > 0 {
						ui.PrimaryButton(func() string {
							if resume.Get().Index > 0 {
								return "继续播放"
							}
							return "立即播放"
						}).Style(touchStyle).OnClick(func() {
							record := resume.Get()
							a.openPlayback(detail.Source, detail.ID, max(0, record.Index-1), record.resumeSeconds())
						})
					}
					a.favoriteButton(detail)
				})
				a.sourceChoices(detail, func(item searchResult) {
					a.router.Replace(detailPath(item.Source, item.ID))
				})
				a.episodeGrid(detail, -1, func(index int) {
					a.openPlayback(detail.Source, detail.ID, index, 0)
				})
				if desc := plainDescription(detail.Desc); desc != "" {
					ui.Column().Style(sectionStyle).Children(func() {
						ui.Text("简介").Style(titleStyle)
						ui.Text(desc)
					})
				}
				a.detailExtras(detail)
			})
		})
	})
}

func (a *app) episodeGrid(detail *searchResult, current int, open func(int)) {
	ui.Textf("选集 · %d 集", len(detail.Episodes)).Style(titleStyle)
	if len(detail.Episodes) == 0 {
		ui.Text("暂无可播放剧集").Style(mutedStyle)
		return
	}
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for index := range detail.Episodes {
			ui.Button(episodeLabel(detail, index)).Style(touchStyle, s.MaxWidth(s.Fill)).
				Disabled(index == current).OnClick(func() { open(index) })
		}
	})
}

// playPage 取一次 fresh 分集（/api/source-detail），再交给平台播放器。
func (a *app) playPage(id, source, indexRaw, positionRaw string) {
	index := atoi(indexRaw)
	position, _ := strconv.ParseInt(positionRaw, 10, 64)
	ui.Column().Style(pageStyle, a.playPageStyle()).Children(func() {
		ui.Show(func() bool { return !a.fullscreen.Get() }, a.backButton)
		a.loadDetail(source, id, true, "正在获取播放地址…", func(detail *searchResult) {
			a.playBody(detail, index, position)
		})
	})
}

func (a *app) playBody(detail *searchResult, index int, position int64) {
	if index < 0 || index >= len(detail.Episodes) {
		ui.Text("该分集已不可用").Style(dangerStyle)
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			a.episodeGrid(detail, -1, func(target int) {
				a.router.Replace(playPath(detail.Source, detail.ID, target, 0))
			})
		})
		return
	}
	client := a.api
	ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
		ui.Text(detail.Title).Style(titleStyle)
		ui.Text(episodeLabel(detail, index) + " · " + searchSource(*detail)).Style(mutedStyle)
	})
	lastSaved := max(0, position) * 1000
	lastPosition := max(0, position)
	picking := ui.NewSignal(false)
	a.trackOverlay(picking)
	prefs := a.store.loadSettings()
	next := func() { a.router.Replace(playPath(detail.Source, detail.ID, index+1, 0)) }
	advanced := false
	page, closePage := context.WithCancel(context.Background())
	ui.OnCleanup(closePage)
	sources := ui.NewSignalFunc([]searchResult(nil), nil)
	sourceStatus := ui.NewSignal("")
	searching := ui.NewSignal(false)
	searched := false
	findSources := func() {
		if searching.Get() {
			return
		}
		searching.Set(true)
		sourceStatus.Set("正在查找可换片源…")
		ctx, cancel := context.WithTimeout(page, 15*time.Second)
		a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
			items, err := client.search(ctx, detail.Title)
			return func() {
				searching.Set(false)
				if err != nil {
					sourceStatus.Set("查找片源失败 · " + humanError(err))
					return
				}
				searched = true
				matches := playbackSources(*detail, index, items)
				sources.Set(matches)
				if len(matches) == 0 {
					sourceStatus.Set("暂无包含当前分集的其他片源")
				} else {
					sourceStatus.Set("")
				}
			}
		})
	}
	openPicker := func() {
		a.openOverlay(picking)
		if !searched {
			findSources()
		}
	}
	a.playVideoWithSettings(a.api.vodURL(detail, index), position, prefs, false, openPicker, func(current videoState) {
		if current.Ready && !current.Live {
			lastPosition = max(0, current.PositionMS/1000)
		}
		if current.Ready && !current.Live && current.DurationMS > 0 &&
			(current.PositionMS >= 5000 || lastSaved >= 5000) &&
			(absMilliseconds(current.PositionMS-lastSaved) >= 5000 || (current.Checkpoint && current.PositionMS/1000 != lastSaved/1000)) {
			lastSaved = current.PositionMS
			a.saveProgress(client, detail, index, current)
		}
		if current.Ended && !current.Live && prefs.AutoNext && !advanced && index+1 < len(detail.Episodes) {
			advanced = true
			a.win.Update(func() {
				if page.Err() == nil {
					next()
				}
			})
		}
	})
	ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
		ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
			if index > 0 {
				ui.Button("上一集").Style(touchStyle).OnClick(func() { a.router.Replace(playPath(detail.Source, detail.ID, index-1, 0)) })
			}
			if index+1 < len(detail.Episodes) {
				ui.Button("下一集").Style(touchStyle).OnClick(next)
			}
			ui.PrimaryButton("选集 / 换源").Style(touchStyle).OnClick(openPicker)
		})
	})
	ui.Dialog(picking, func(panel ui.Element) {
		panel.Children(func() {
			ui.Button("关闭").Style(touchStyle, s.AlignSelf(s.End)).OnClick(func() { picking.Set(false) })
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(340)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text("选集").Style(s.FontWeight(s.Bold))
					a.episodeGrid(detail, index, func(target int) {
						picking.Set(false)
						a.router.Replace(playPath(detail.Source, detail.ID, target, 0))
					})
					ui.Text("换源").Style(s.FontWeight(s.Bold))
					ui.Show(func() bool { return sourceStatus.Get() != "" }, func() {
						ui.Text(sourceStatus).Style(mutedStyle)
						ui.Show(func() bool { return !searching.Get() }, func() {
							ui.Button("重新查找").Style(touchStyle).OnClick(findSources)
						})
					})
					ui.Dynamic(func() {
						ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
							for _, item := range sources.Get() {
								ui.Button(searchSource(item)).Style(touchStyle).OnClick(func() {
									picking.Set(false)
									a.router.Replace(playPath(item.Source, item.ID, index, lastPosition))
								})
							}
						})
					})
				})
			})
		})
	})
}

func playbackSources(detail searchResult, index int, items []searchResult) []searchResult {
	// Match the same title and year to avoid carrying progress into a remake.
	if index < 0 || detail.Year == "" || detail.Year == "unknown" {
		return nil
	}
	var matches []searchResult
	seen := make(map[string]bool)
	for _, item := range items {
		key := detailPath(item.Source, item.ID)
		if item.Source == "" || item.Source == detail.Source || item.ID == "" || seen[key] ||
			item.Title != detail.Title || item.Year != detail.Year || index >= len(item.Episodes) ||
			strings.TrimSpace(item.Episodes[index]) == "" {
			continue
		}
		seen[key] = true
		matches = append(matches, item)
	}
	return matches
}

func (a *app) playVideo(episode string, live bool) {
	prefs := a.store.loadSettings()
	prefs.IntroSeconds, prefs.OutroSeconds = 0, 0
	a.playVideoWithSettings(episode, 0, prefs, live, nil, func(videoState) {})
}

func (a *app) playVideoWithSettings(episode string, position int64, prefs settings, live bool, openPicker func(), save func(videoState)) {
	episode = strings.TrimSpace(episode)
	if problem := playbackURLProblem(episode); problem != "" {
		ui.Text(problem).Style(dangerStyle)
		return
	}
	state := ui.NewSignal(videoState{})
	token := a.api.currentToken()
	var setFullscreen func(bool)
	player, err := newVideoPlayer(a.win, a.api, token, episode, position, prefs, live, openPicker != nil, func(current videoState) {
		state.Set(current)
		save(current)
	}, func(action string) {
		switch action {
		case "fullscreen":
			setFullscreen(!a.fullscreen.Get())
		case "episodes":
			if openPicker != nil {
				setFullscreen(false)
				openPicker()
			}
		}
	})
	if err != nil {
		ui.Text("内嵌播放不可用").Style(dangerStyle)
		return
	}
	lifetime, cancelPlayback := context.WithCancel(context.Background())
	retrying := ui.NewSignal(false)
	retryProblem := ui.NewSignal("")
	retry := func() {
		retryProblem.Set("")
		if !player.state.Unauthorized {
			player.call("retry", nil)
			return
		}
		retrying.Set(true)
		ctx, cancel := context.WithTimeout(lifetime, 15*time.Second)
		previous := token
		a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
			err := client.refreshIfCurrent(ctx, previous)
			renewed := client.currentToken()
			return func() {
				retrying.Set(false)
				if err != nil {
					retryProblem.Set(humanError(err))
					return
				}
				token = renewed
				player.call("retry", map[string]any{"token": token})
			}
		})
	}
	setFullscreen = func(enabled bool) {
		if enabled {
			a.exitFullscreen = func() {
				a.exitFullscreen = nil
				a.fullscreen.Set(false)
				player.call("fullscreen", map[string]any{"enabled": false})
			}
		} else {
			a.exitFullscreen = nil
		}
		a.fullscreen.Set(enabled)
		player.call("fullscreen", map[string]any{"enabled": enabled})
	}
	ui.OnCleanup(func() {
		cancelPlayback()
		if a.exitFullscreen != nil {
			a.exitFullscreen()
		}
		current := player.state
		current.Checkpoint = true
		save(current)
		player.Close()
	})
	player.Mount().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
		if a.fullscreen.Get() {
			return s.Of(s.Grow(1), s.MinHeight(0))
		}
		return s.Of(s.AspectRatio(1.2), s.MaxHeight(360), s.Shrink(1))
	}))
	ui.Show(func() bool { return state.Get().Error != "" }, func() {
		ui.Row().Style(rowStyle, s.Wrap(true), s.Padding(8)).Children(func() {
			ui.Text(func() string { return "播放失败 · " + state.Get().Error }).Style(dangerStyle)
			ui.Button(func() string {
				if retrying.Get() {
					return "正在恢复会话…"
				}
				return "重试播放"
			}).Style(touchStyle).Disabled(retrying).OnClick(retry)
		})
		ui.Show(func() bool { return retryProblem.Get() != "" }, func() {
			ui.Text(retryProblem).Style(dangerStyle)
		})
	})
}

func (a *app) saveProgress(client *apiClient, detail *searchResult, index int, current videoState) {
	record := playRecord{
		Title:         detail.Title,
		SourceName:    detail.SourceName,
		Cover:         detail.Poster,
		Year:          detail.Year,
		Index:         index + 1, // 与网页一致用 1 基索引（src/app/play/page.tsx:6619）
		TotalEpisodes: len(detail.Episodes),
		PlayTime:      float64(current.PositionMS) / 1000,
		TotalTime:     float64(current.DurationMS) / 1000,
		SaveTime:      time.Now().UnixMilli(),
		SearchTitle:   detail.Title,
	}

	source, id := detail.Source, detail.ID
	write := client.queueHistoryMutation(func() error {
		if client.currentToken() == "" {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return client.savePlayRecord(ctx, source, id, record)
	})
	go func() {
		if err := write(); err != nil {
			log.Print("保存播放进度失败")
			return
		}
		a.win.Update(func() {
			if a.api == client {
				a.historyRevision.Set(a.historyRevision.Get() + 1)
			}
		})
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
	if strings.HasPrefix(base, "http://") && a.confirmedPlain != base {
		a.confirmedPlain = base
		a.notice.Set("此局域网站点使用明文 HTTP，密码和会话可被同网设备读取。再次点登录确认。")
		return
	}
	a.confirmedPlain = ""

	a.siteURL.Set(base)
	a.notice.Set("")
	a.busy.Set(true)

	username := strings.TrimSpace(a.username.Get())
	password := a.password.Get()

	go func() {
		client := newAPIClient(base, "")
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, configErr := client.do(ctx, http.MethodGet, "/api/server-config", nil)
		var result loginResult
		loginErr := configErr
		if loginErr == nil {
			result, loginErr = client.login(ctx, username, password)
		}

		a.win.Update(func() {
			a.busy.Set(false)
			if loginErr != nil {
				a.notice.Set(humanError(loginErr))
				return
			}
			if !result.OK || result.Token == "" {
				a.notice.Set("站点没有返回客户端会话")
				return
			}
			if result.Auth.Username != "" {
				username = result.Auth.Username
				a.username.Set(username)
			}
			if err := a.saveAccountSettings(base, username, a.query.Get()); err != nil {
				log.Printf("保存站点设置失败：%v", err)
			} else if err := a.store.saveToken(result.Token); err != nil {
				// 存不下来不拦本次会话：token 仍在内存里，下次启动需要重新登录。
				log.Printf("保存登录会话失败（本次会话仍可用）：%v", err)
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
	if a.cancelSearch != nil {
		a.cancelSearch()
		a.cancelSearch = nil
	}
	a.api.setToken("")
	if err := a.store.clearToken(); err != nil {
		log.Printf("清除登录会话失败：%v", err)
	}
	a.api = newAPIClient(a.siteURL.Get(), "")
	a.router = ui.NewRouter("/")
	a.signedIn.Set(false)
	a.query.Set("")
	a.submittedQuery.Set("")
	a.results.Set(nil)
	a.searched.Set(false)
	a.busy.Set(false)
	a.notice.Set("")
}

func (a *app) searchNow() {
	query := strings.TrimSpace(a.query.Get())
	if query == "" {
		a.notice.Set("请输入片名")
		return
	}

	a.notice.Set("")
	a.searched.Set(false)
	a.submittedQuery.Set(query)
	a.busy.Set(true)
	a.results.Set(nil)

	if a.cancelSearch != nil {
		a.cancelSearch()
	}
	current, stop := context.WithCancel(context.Background())
	a.cancelSearch = stop
	client := a.api
	go func() {
		ctx, cancel := context.WithTimeout(current, 30*time.Second)
		defer cancel()
		go func() {
			historyCtx, stop := context.WithTimeout(current, 10*time.Second)
			defer stop()
			_, _ = client.do(historyCtx, http.MethodPost, "/api/searchhistory", map[string]string{"keyword": query})
		}()
		err := client.streamSearch(ctx, query, func(batch []searchResult) {
			a.win.Update(func() {
				if a.api == client && current.Err() == nil {
					a.results.Set(append(slices.Clone(a.results.Get()), batch...))
				}
			})
		})

		a.win.Update(func() {
			if a.api != client || current.Err() != nil {
				return
			}
			a.busy.Set(false)
			if err != nil {
				a.notice.Set(humanError(err))
				return
			}
			a.searched.Set(true)
			if saveErr := a.saveAccountSettings(a.siteURL.Get(), strings.TrimSpace(a.username.Get()), query); saveErr != nil {
				log.Printf("保存最近搜索失败：%v", saveErr)
			}
		})
	}()
}

func (a *app) saveAccountSettings(site, username, query string) error {
	saved := a.store.loadSettings()
	saved.SiteURL = site
	saved.Username = username
	saved.LastQuery = query
	saved.Theme = string(a.theme.Get())
	saved.HideContinueWatching = !a.continueWatching.Get()
	saved.ExactSearch = a.exactSearch.Get()
	saved.AggregateSearch = a.aggregateSearch.Get()
	return a.store.saveSettings(saved)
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
		return "登录会话已过期，请在「我的」退出后重新登录"
	case errors.Is(err, errBaseNotHTTPS), errors.Is(err, errRedirectPlain):
		// HTTPS-only 的两道防线，直接用中文原文。
		return err.Error()
	case isUnauthorized(err):
		return "站点判定未登录（401），请在「我的」退出后重新登录"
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

func (a *app) preferences() {
	ui.Text("外观").Style(titleStyle)
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, option := range []struct {
			mode  mygo.ThemeSource
			label string
		}{
			{mygo.ThemeSystem, "跟随系统"}, {mygo.ThemeLight, "浅色"}, {mygo.ThemeDark, "深色"},
		} {
			ui.Button(option.label).Style(touchStyle).Disabled(func() bool { return a.theme.Get() == option.mode }).OnClick(func() {
				mygo.Theme.SetSource(option.mode)
				a.theme.Set(option.mode)
				saved := a.store.loadSettings()
				saved.Theme = string(option.mode)
				a.notice.Set(humanError(a.store.saveSettings(saved)))
			})
		}
	})
	a.playbackPreferences()
}

func (a *app) playPageStyle() s.Attr {
	return s.Dynamic(func() s.Attr {
		if a.fullscreen.Get() {
			return s.Of(s.Padding(0), s.Gap(0), s.Background(s.Hex("#000000")))
		}
		return s.Of(s.Padding(16), s.Gap(12))
	})
}

func (a *app) bindAndroidBack() {
	bridge := mygo.Native("moonplayer")
	invoke := func(method string) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := bridge.Call(ctx, method, nil, nil); err != nil {
				log.Printf("Android 导航调用失败: %s", method)
			}
		}()
	}
	bridge.On("back", func([]byte) {
		if a.overlay != nil && a.overlay.Get() {
			a.overlay.Set(false)
		} else if a.exitFullscreen != nil {
			a.exitFullscreen()
		} else if a.router.CanGoBack() {
			a.router.Back()
		} else {
			invoke("background")
		}
	})
	mygo.App.OnDidBecomeActive(func() { invoke("attachNavigation") })
	invoke("attachNavigation")
}

func (a *app) trackOverlay(open *ui.Signal[bool]) {
	ui.OnCleanup(func() {
		if a.overlay == open {
			a.overlay = nil
		}
	})
}

func (a *app) openOverlay(open *ui.Signal[bool]) {
	a.overlay = open
	open.Set(true)
}
