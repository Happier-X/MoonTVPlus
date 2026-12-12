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
	touchStyle   = s.Of(s.MinHeight(44), s.Radius(12))
	brandStyle   = s.Of(s.FontSize(30), s.FontWeight(s.Bold), s.TextColor(s.Hex("#27ae60")))
	primaryStyle = s.Of(touchStyle, s.Radius(8), s.Width(s.Fill), s.Background(s.Hex("#15803d")), s.TextColor(s.Hex("#ffffff")))
)

type app struct {
	prepared        *preparedEpisode
	chats           map[string][]chatLine
	chatKeys        []string
	cards           cardActions
	win             *mygo.Window
	fullscreen      *ui.Signal[bool]
	exitFullscreen  func()
	fullscreenCall  <-chan struct{}
	router          *ui.Router
	store           sessionStore
	api             *apiClient
	update          releaseUpdateUI
	screen          screenAwake
	mobileConfig    *ui.Signal[androidHomeConfig]
	unread          *ui.Signal[int]
	alerts          *ui.Signal[bool]
	inboxRevision   int
	episodeHistory  *episodeHistory
	pip             *phonePip
	loginBackground *ui.Signal[string]
	categories      *ui.Signal[[]customCategory]
	specialCount    *ui.Signal[int]

	confirmedPlain   string
	siteURL          *ui.Signal[string]
	username         *ui.Signal[string]
	password         *ui.Signal[string]
	signedIn         *ui.Signal[bool]
	notice           *ui.Signal[string]
	theme            *ui.Signal[mygo.ThemeSource]
	continueWatching *ui.Signal[bool]
	homeModules      *ui.Signal[[]homeModule]
	historyRevision  *ui.Signal[int]
	busy             *ui.Signal[bool]

	resultsClient                *apiClient
	cancelSearch                 context.CancelFunc
	exactSearch, aggregateSearch *ui.Signal[bool]
	query, submittedQuery        *ui.Signal[string]
	results                      *ui.Signal[[]searchResult]
	searched                     *ui.Signal[bool]
}

func main() {
	configurePlatform()
	mygo.App.WhenReady(func() {
		a := newApp()
		options := mygo.WindowOptions{
			Title:   "MoonTVPlus",
			Width:   420,
			Height:  780,
			Content: ui.View(a.view),
		}
		if runtime.GOOS == "windows" {
			options.Width, options.Height = 1240, 820
			options.MinWidth, options.MinHeight = 760, 560
			options.StateKey = "desktop"
		}
		a.win = mygo.NewWindow(options)
		if runtime.GOOS == "windows" {
			a.win.OnLeaveFullScreen(func() {
				a.exitFullscreen = nil
				a.fullscreen.Set(false)
			})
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
	a.homeModules = ui.NewSignalFunc(normalizeHomeModules(saved.HomeModules), nil)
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
	ui.Watch(a.theme.Get, func(mode, previous mygo.ThemeSource) {
		if previous != "" && mode != previous {
			mygo.Theme.SetSource(mode)
		}
	})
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
	a.fullscreenBackShortcut(runtime.GOOS)

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		ui.Show(a.signedIn, a.signedInRoutes, a.accountPage)
	})
}

func (a *app) fullscreenBackShortcut(platform string) {
	ui.Show(a.fullscreen, func() {
		key := ui.KeyBack
		if platform == "windows" || platform == "android" {
			// MyGo's Android surface offers Escape before the route's Back.
			key = ui.KeyEscape
		}
		ui.Shortcut(0, key, func() {
			if a.exitFullscreen != nil {
				a.exitFullscreen()
			}
		})
	})

}

func (a *app) signedInRoutes() {
	if runtime.GOOS == "android" {
		a.chats = make(map[string][]chatLine)
		ui.OnCleanup(func() { a.chats = nil; a.chatKeys = nil })
		a.mobileConfig = ui.NewSignal(androidHomeConfig{})
		a.unread = ui.NewSignal(0)
		a.bindPhonePip()
		a.inboxAlerts()
		a.episodeHistory = newEpisodeHistory(a.store, a.api.base, a.username.Peek())
		ui.OnCleanup(func() { a.episodeHistory = nil })
		ui.Dynamic(func() {
			if a.mobileConfig.Get().hasInbox() {
				a.loadUnread()
			}
		})
		a.categories = ui.NewSignalFunc([]customCategory(nil), nil)
		a.specialCount = ui.NewSignal(0)
		scope := &sourceScope{}
		prefs := a.store.loadSettings()
		if prefs.SpecialSite == a.api.base {
			scope.until.Store(prefs.SpecialUntil)
		}
		a.api.scope = scope
		a.load(func(ctx context.Context, c *apiClient) func() {
			err := scope.load(ctx, c)
			return func() {
				if err != nil {
					if errors.Is(err, errSiteWarning) {
						a.notice.Set(errSiteWarning.Error())
						a.signedIn.Set(false)
						return
					}
					a.specialCount.Set(-1)
					return
				}
				a.categories.Set(scope.categories)
				a.specialCount.Set(len(*scope.keys.Load()))
			}
		})
		a.siteAnnouncement()
		a.cardActions()
		a.load(func(ctx context.Context, client *apiClient) func() {
			cfg, err := requestJSON[androidHomeConfig](ctx, client, "/api/server-config")
			external := cfg.WatchRoom.Enabled && cfg.WatchRoom.ServerType == "external"
			if external {
				cfg.WatchRoom.Enabled = false
				cfg.externalRoomPending = true
			}
			return func() {
				if err == nil {
					a.mobileConfig.Set(cfg)
				}
			}
		})
		// External rooms are visible only after successful auth. Do not retain
		// credentials in the navigation state or block the other tabs.
		ui.Dynamic(func() {
			cfg := a.mobileConfig.Get()
			if cfg.WatchRoom.ServerType == "external" && !cfg.WatchRoom.Enabled && cfg.externalRoomPending {
				a.load(func(ctx context.Context, c *apiClient) func() {
					_, err := requestJSON[struct{}](ctx, c, "/api/watch-room-auth")
					return func() { cfg.WatchRoom.Enabled = err == nil; cfg.externalRoomPending = false; a.mobileConfig.Set(cfg) }
				})
			}
		})
		ui.OnCleanup(func() { a.setVideoFullscreen(false) })
	}
	a.router.View(func(r *ui.Route) {
		switch {
		case r.Match("/"):
			r.Title("MoonTVPlus")
			a.homePage()
		case runtime.GOOS == "android" && r.Match("/under"):
			a.subpage("特殊源", func() {
				ui.Show(func() bool { return a.router.Path() == r.Path() && !a.api.scope.enabled() }, func() { ui.Text("特殊源已关闭") }, a.specialSearch)
			})
		case runtime.GOOS == "android" && (r.Match("/under/favorites") || r.Match("/under/history")):
			favorite := r.Match("/under/favorites")
			a.subpage("特殊源", func() {
				if a.api.scope.enabled() {
					a.scopedLibrary(favorite, true)
				} else {
					ui.Text("特殊源已关闭")
				}
			})
		case runtime.GOOS == "android" && r.Match("/custom"):
			a.customPage()
		case r.Match("/browse/{kind}"):
			a.browsePage(r.Param("kind"))
		case runtime.GOOS == "android" && r.Match("/tv-access"):
			a.androidPlaybackWhileVisible(r.Path(), func() { a.subpage("电视访问", a.tvAccess) })
		case runtime.GOOS == "android" && r.Match("/settings"):
			a.androidPlaybackWhileVisible(r.Path(), func() {
				a.subpage("本地设置", func() {
					ui.ScrollView().Style(scrollBodyStyle).Children(func() { ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10)).Children(a.phoneSettings) })
				})
			})
		case runtime.GOOS == "android" && r.Match("/scan-login"):
			a.androidPlaybackWhileVisible(r.Path(), func() { a.subpage("扫码授权", a.scanLogin) })
		case runtime.GOOS == "android" && r.Match("/notifications"):
			a.androidPlaybackWhileVisible(r.Path(), func() { a.subpage("通知中心", a.notificationPage) })
		case runtime.GOOS == "android" && r.Match("/security"):
			a.subpage("账号安全", func() { a.securityPage("") })
		case runtime.GOOS == "android" && r.Match("/admin/site") && a.mobileConfig.Peek().canAdmin():
			a.androidPlaybackWhileVisible(r.Path(), func() { a.subpage("站点与用户组", a.adminSite) })
		case runtime.GOOS == "android" && r.Match("/admin/users"):
			a.subpage("用户管理", a.manageUsers)
		case runtime.GOOS == "android" && r.Match("/admin/devices") && a.mobileConfig.Peek().canAdmin():
			a.subpage("用户设备", func() { a.securityPage(r.Query("username")) })
		case runtime.GOOS == "android" && r.Match("/phone-play/{key}"):
			a.androidPlaybackWhileVisible(r.Path(), func() { a.subpage("本机播放", func() { a.phoneDownloads(r.Param("key")) }) })
		case runtime.GOOS == "android" && r.Match("/phone-downloads"):
			a.androidPlaybackWhileVisible(r.Path(), func() { a.subpage("本机下载", func() { a.phoneDownloads("") }) })
		case runtime.GOOS == "android" && r.Match("/downloads"):
			a.subpage("离线任务", a.downloadList)
		case r.Match("/account"):
			r.Title("我的")
			a.subpage("我的", a.accountPage)
		case r.Match("/favorites"):
			r.Title("收藏")
			a.subpage("我的收藏", func() { a.libraryPage(true) })
		case r.Match("/history"):
			r.Title("观看历史")
			a.subpage("观看历史", func() { a.libraryPage(false) })
		case r.Match("/search"):
			r.Title("搜索")
			if runtime.GOOS == "android" {
				a.mobileBrowseShell("搜索", a.searchPage)
			} else {
				a.searchPage()
			}
		case r.Match("/detail/{source}/{id}"):
			r.Title("详情")
			a.subpage("详情", func() { a.detailPage(r.Param("id"), r.Param("source")) })
		case r.Match("/play/{source}/{id}/{index}"):
			r.Title("播放")
			a.playPage(r)
		case r.Match("/tvbox"):
			a.subpage("TVBox 订阅", a.tvboxPage)
		case r.Match("/advanced"):
			advanced := func() { a.siteCatalog("高级推荐", "/api/advanced-recommendation", false) }
			if runtime.GOOS == "android" {
				a.mobileBrowseShell("高级推荐", advanced)
			} else {
				advanced()
			}
		case runtime.GOOS == "android" && r.Match("/source-search"):
			a.subpage("源站寻片", func() { a.siteCatalog("源站寻片", sourceSearchEndpoint, false) })
		case runtime.GOOS == "android" && r.Match("/short/{source}/{id}"):
			a.androidPlaybackWhileVisible(r.Path(), func() { a.resumeShort(r.Param("source"), r.Param("id")) })
		case r.Match("/shorts"):
			a.subpage("短剧", func() { a.siteCatalog("短剧", "/api/duanju", true) })
		case r.Match("/direct"):
			r.Title("直链播放")
			if runtime.GOOS == "android" {
				a.androidPlaybackWhileVisible(r.Path(), func() { a.androidSubpage("直链播放", a.directPage) })
			} else {
				a.directPage()
			}
		case runtime.GOOS == "android" && r.Match("/watch-room"):
			a.androidPlaybackWhileVisible(r.Path(), func() { a.mobileBrowseShell("观影室", a.roomPage) })
		case runtime.GOOS == "android" && r.Match("/web-live"):
			a.mobileBrowseShell("网络直播", a.webLive)
		case runtime.GOOS == "android" && r.Match("/web-live/watch"):
			a.androidPlaybackWhileVisible(r.Path(), func() { a.subpage("网络直播", func() { a.webStream(r.Query("platform"), r.Query("roomId")) }) })
		case r.Match("/live"):
			r.Title("电视直播")
			if runtime.GOOS == "android" {
				a.mobileBrowseShell("电视直播", func() { a.livePage("") })
			} else {
				a.livePage("")
			}
		case r.Match("/live/channels"):
			r.Title("频道")
			a.subpage("频道列表", func() {
				if runtime.GOOS == "android" {
					a.androidPlaybackWhileVisible(r.Path(), func() { a.mobileTV(r.Query("source"), r.Query("channel")) })
				} else {
					a.livePage(r.Query("source"))
				}
			})
		default:
			ui.Text("页面不存在").Style(mutedStyle)
		}
	}).Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0))
}

// accountPage 是站点地址配置与登录页。
func (a *app) accountPage() {
	if runtime.GOOS == "android" {
		ui.Show(func() bool { return !a.signedIn.Get() && a.notice.Get() == errSiteWarning.Error() }, a.siteWarning, a.accountForm)
		return
	}
	a.accountForm()
}

func (a *app) accountForm() {
	if runtime.GOOS == "android" && !a.signedIn.Peek() {
		a.loginBackground = ui.NewSignal("")
		phoneBackground(a.loginBackground.Get)
	}
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		form := ui.Column().Style(pageStyle)
		if runtime.GOOS == "windows" {
			form.Style(s.MaxWidth(680), s.AlignSelf(s.Center))
		}
		form.Children(func() {
			ui.Show(a.signedIn, func() {
				a.backButton()
				ui.Column().Style(sectionStyle).Children(func() {
					ui.Text(func() string { return firstNonempty(a.username.Get(), "站点单密码模式") }).Style(titleStyle)
					ui.Text(a.api.base).Style(mutedStyle)
					a.homeNav()
					a.tvboxEntry()
				})
				if runtime.GOOS == "android" {
					a.phoneSettings()
				} else {
					ui.Text("本地设置").Style(titleStyle)
					ui.Column().Style(sectionStyle).Children(a.preferences)
					ui.Column().Style(sectionStyle).Children(func() {
						ui.Text("通用与首页设置").Style(titleStyle)
						a.syncPreferences()
					})
				}
				ui.Button("退出登录").Style(touchStyle, s.Width(s.Fill)).OnClick(a.signOut)
			}, func() {
				ui.Text("MoonTVPlus").Style(brandStyle)
				ui.Text("登录").Style(titleStyle)
				sitePlaceholder := "https://站点或 http://局域网 IP"
				if runtime.GOOS == "windows" {
					sitePlaceholder = "https://站点"
				}
				ui.TextInput(a.siteURL).Placeholder(sitePlaceholder).Autocorrect(false).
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
				if runtime.GOOS == "android" {
					a.loginMethods()
				}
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
		a.contentTitle("搜索")
		if a.mobileConfig != nil {
			a.mobileSearchField(func() { onEdit() })
		} else {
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
		}

		if a.mobileConfig != nil {
			ui.ScrollView().Style(scrollBodyStyle).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
					a.searchHints(&onEdit)
					a.noticeLine()
					a.searchResultsView()
				})
			})
			return
		}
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
	if a.mobileConfig != nil {
		open := func() { a.openDetail(item.Source, item.ID) }
		phoneBadges{source: item.SourceName, year: item.Year, episodes: len(item.Episodes)}.card(item.Title, strings.Join(compactPlaybackMeta(item.Year, item.Remarks), " · "), item.Poster, 2.0/3, -1, open, a.holdCard(item, false, open))
		return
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

func (a *app) loadDetail(source, id string, fresh bool, loading string, render func(*searchResult), loadingHeader ...func()) {
	reload := ui.NewSignal(0)
	ui.Dynamic(func() {
		reload.Get()
		detail := ui.NewSignal[*searchResult](nil)
		problem := ui.NewSignal[error](nil)
		ui.Dynamic(func() {
			info, err := detail.Get(), problem.Get()
			if info == nil && len(loadingHeader) > 0 {
				loadingHeader[0]()
			}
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
			entries, err := readScopedLibrary(ctx, client, playRecordsPath, false, client.scope.special(detail.Source))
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
				if a.mobileConfig != nil {
					ui.Text(detail.Title).Role(ui.RoleHeading).Level(1).Style(titleStyle, s.FontSize(26), s.TextAlign(s.Center), s.Width(s.Fill))
					a.mediaRow(firstNonempty(detail.Remarks, fmt.Sprintf("共 %d 集", len(detail.Episodes))), strings.Join(meta, " · "), detail.Poster, nil)
					ui.Show(func() bool { return resume.Get().Index > 0 }, func() {
						ui.Text(func() string { return "上次看到  " + resume.Get().watchLabel() }).Style(mutedStyle, s.FontSize(13))
					})
				} else {
					a.mediaRow(detail.Title, strings.Join(meta, " · "), detail.Poster, nil)
				}
				ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
					if len(detail.Episodes) > 0 {
						ui.PrimaryButton(func() string {
							if resume.Get().Index > 0 {
								return "继续播放"
							}
							return "立即播放"
						}).Style(touchStyle).OnClick(func() {
							record := resume.Get()
							a.openPlayback(*detail, max(0, record.Index-1), record.resumeSeconds())
						})
					}
					a.aiButton(detail, 0)
					a.favoriteButton(detail)
				})
				a.sourceChoices(detail, func(item searchResult) {
					a.router.Replace(detailPath(item.Source, item.ID))
				})
				playIndex := func(index int) { a.openPlayback(*detail, index, 0) }
				if a.mobileConfig != nil && len(detail.Episodes) > 0 {
					v := a.phoneEpisodes(detail, -1, false)
					last := ui.NewMemo(func() int { return resume.Get().Index - 1 })
					ui.Dynamic(func() {
						i := last.Get()
						v.focus = i
						if i >= 0 {
							v.focusGroup(i)
						}
						v.render(detail, -1, func(target int) {
							pos := v.resume(target)
							if i == target && pos == 0 {
								pos = resume.Peek().resumeSeconds()
							}
							a.openPlayback(*detail, target, pos)
						}, false)
					})
					ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() { a.correctionButton(detail, v) })
				} else {
					a.episodeGrid(detail, -1, playIndex)
				}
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
	if a.mobileConfig != nil && len(detail.Episodes) > 0 {
		episodeOrder(detail, current, open, false)
		return
	}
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
func (a *app) playPage(route *ui.Route) {
	id, source := route.Param("id"), route.Param("source")
	index := atoi(route.Param("index"))
	position, _ := strconv.ParseInt(route.Query("position"), 10, 64)
	layout := a.playPageStyle()
	if runtime.GOOS == "android" {
		ui.Column().Style(pageStyle, s.Of(s.Padding(0), s.Gap(0))).Children(func() {
			a.androidPlaybackWhileVisible(route.Path(), func() {
				douban, _ := strconv.ParseInt(route.Query("douban"), 10, 64)
				item := searchResult{Source: source, ID: id, Title: route.Query("title"), Year: route.Query("year"), DoubanID: douban, short: route.Query("short") == "1"}
				item.routeEpisode = route.Query("episodeLabel")
				a.androidPlayPage(item, index, position, route.Query("manualSource") == "1")
			})
		})
		return
	}
	ui.Column().Style(pageStyle, layout).Children(func() {
		ui.Show(func() bool { return !a.fullscreen.Get() }, a.backButton)
		a.loadDetail(source, id, true, "正在获取播放地址…", func(detail *searchResult) {
			a.playBody(detail, index, position, "", nil, nil)
		})
	})
}

func (a *app) playBody(detail *searchResult, index int, position int64, media string,
	recovery *androidRecoveryHooks, observe func(videoState)) {
	if index < 0 || index >= len(detail.Episodes) {
		if runtime.GOOS == "android" {
			a.androidPlaybackLoadingHeader(nil)
		}
		ui.Text("该分集已不可用").Style(dangerStyle)
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			a.episodeGrid(detail, -1, func(target int) {
				a.router.Replace(playResultPath(*detail, target, 0))
			})
		})
		return
	}
	client := a.api
	if runtime.GOOS != "android" {
		ui.Show(func() bool { return !a.fullscreen.Get() }, func() {
			ui.Text(detail.Title).Style(titleStyle)
			ui.Text(episodeLabel(detail, index) + " · " + searchSource(*detail)).Style(mutedStyle)
		})
	}
	lastSaved := max(0, position) * 1000
	lastPosition := max(0, position)
	picking := ui.NewSignal(false)
	chrome := androidPlayback{title: detail.Title, episode: episodeLabel(detail, index), picking: picking, recovery: recovery}
	if runtime.GOOS == "android" {
		chrome.episode = androidWatchEpisode(detail, index)
	}
	prefs := applyVideoSkip(a.store.loadSettings(), detail.skip)
	if detail.short {
		prefs.AutoNext = true
		prefs.IntroSeconds = 0
		prefs.OutroSeconds = 0
	}
	var episodes *phoneEpisodeView
	if runtime.GOOS == "android" && detail.Source != "directplay" {
		episodes = a.phoneEpisodes(detail, index, true)
	}
	nextIndex := func() int {
		if episodes == nil {
			return index + 1
		}
		return nextVisible(index, len(detail.Episodes), episodes.hidden.Peek())
	}
	if runtime.GOOS == "android" && prefs.NextEpisodePreCache && detail.Source != "directplay" && !client.scope.special(detail.Source) && hasPlaybackEpisode(*detail, index+1) {
		chrome.buffer = &episodeBuffer{view: ui.Current(), current: *detail, index: index, client: client, staged: ui.NewSignal[*preparedEpisode](nil)}
	}
	if chrome.buffer != nil {
		ui.Effect(func() {
			chrome.buffer.blocked = episodes.hidden.Get()[index+1]
			if chrome.buffer.blocked {
				chrome.buffer.drop()
			}
		})
	}
	selectEpisode := func(target int) {
		if target < 0 || target >= len(detail.Episodes) {
			return
		}
		if target == index+1 && episodes.resume(target) == 0 {
			chrome.buffer.handoff(a)
		}
		picking.Set(false)
		a.router.Replace(playResultPath(*detail, target, episodes.resume(target)))
	}
	next := func() { selectEpisode(nextIndex()) }
	advanced := false
	page, closePage := context.WithCancel(context.Background())
	ui.OnCleanup(closePage)
	sources := ui.NewSignalFunc([]searchResult(nil), nil)
	sourceStatus := ui.NewSignal("")
	searching := ui.NewSignal(false)
	searched := false
	var cancelSources context.CancelFunc
	if recovery != nil {
		stop := func() {
			if cancelSources != nil {
				cancelSources()
				cancelSources = nil
				searching.Set(false)
			}
		}
		ui.OnCleanup(mygo.App.OnDidResignActive(stop))
		ui.Watch(picking.Get, func(open, previous bool) {
			if !open && previous {
				stop()
			}
		})
	}
	findSources := func() {
		if searching.Peek() {
			return
		}
		if recovery != nil {
			recovery.quiet()
		}
		searching.Set(true)
		sourceStatus.Set("正在查找可换片源…")
		ctx, cancel := context.WithTimeout(page, 15*time.Second)
		cancelSources = cancel
		a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
			items, err := client.searchScoped(ctx, detail.Title, client.scope.special(detail.Source))
			return func() {
				searching.Set(false)
				if err != nil {
					if runtime.GOOS == "android" {
						sourceStatus.Set("查找片源失败，请重试。")
					} else {
						sourceStatus.Set("查找片源失败 · " + humanError(err))
					}
					return
				}
				searched = true
				matches := playbackSources(*detail, index, items)
				if recovery != nil {
					recovery.remember(items)
					matches = androidManualSources(*detail, index, items)
				}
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
		picking.Set(true)
		if !searched {
			findSources()
		}
	}
	save := func(current videoState) {
		if observe != nil {
			observe(current)
		}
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
	}
	if media == "" {
		media = client.vodURL(detail, index)
	}
	chooseSource := func(item searchResult) {
		picking.Set(false)
		item.short = detail.short
		a.router.Replace(manualSourcePath(item, index, lastPosition))
	}
	if runtime.GOOS == "android" {
		if detail.Source == "directplay" {
			a.playVideoWithSettings(media, position, prefs, false, nil, chrome, save)
			return
		}
		sourceTab := ui.NewSignal(len(detail.Episodes) <= 1)
		pickerTab := ui.NewSignal(len(detail.Episodes) <= 1)
		choice := androidWatchChoices{episodes: episodes, sources: sources, status: sourceStatus, searching: searching, findSources: findSources, selectEpisode: selectEpisode, chooseSource: chooseSource}
		openChoices := func(showSources bool) {
			pickerTab.Set(showSources)
			picking.Set(true)
			if showSources && !searched {
				findSources()
			}
		}
		chrome.openFailureSources = func() { openChoices(true) }
		if index+1 < len(detail.Episodes) {
			chrome.nextEpisode = next
			chrome.canAdvance = func() bool {
				return nextVisible(index, len(detail.Episodes), episodes.hidden.Get()) < len(detail.Episodes)
			}
		}
		chrome.short = detail.short && !prefs.NoVertical
		chrome.quick = prefs.quickSeconds()
		if chrome.short {
			chrome.swipe = shortSwipe(index, len(detail.Episodes), selectEpisode)
		}
		chrome.commentStyle = ui.NewSignal(prefs.Comments.normalized())
		chrome.subtitleDelay = ui.NewSignal(int64(0))
		if recovery != nil {
			chrome.render = newPhoneRender(chrome.subtitleDelay, a.store, prefs)
		}
		chrome.subtitles = ui.NewSignalFunc([]subtitleCue(nil), nil)
		chrome.comments = ui.NewSignalFunc([]timedComment(nil), nil)
		if !detail.short && !client.scope.special(detail.Source) && prefs.autoComments(a.mobileConfig.Peek()) {
			a.load(func(ctx context.Context, c *apiClient) func() {
				items, err := c.comments(ctx, detail.Title, index)
				return func() {
					if err == nil && chrome.comments.Peek() == nil {
						chrome.comments.Set(items)
					}
				}
			})
		}
		selected := ui.NewSignal(media)
		ui.Dynamic(func() {
			url := selected.Get()
			a.playVideoWithSettings(url, lastPosition, prefs, false, func() { openChoices(len(detail.Episodes) <= 1) }, chrome, save)
		})
		tools := func() {
			if len(detail.qualities) == 0 {
				a.hlsPicker(media, selected)
			}
			if len(detail.qualities) > 0 {
				ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
					ui.Text("画质")
					for _, q := range detail.qualities {
						copyDetail := *detail
						copyDetail.Episodes = []string{q.URL}
						target := client.vodURL(&copyDetail, 0)
						if platformMediaURLProblem(target, client.base) == "" {
							ui.Button(q.Name).Style(touchStyle).Disabled(func() bool { return selected.Get() == target }).OnClick(func() { selected.Set(target) })
						}
					}
				})
			}
			ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
				a.correctionButton(detail, choice.episodes)
				a.commentButton(detail, index, chrome.comments)
				a.commentSettings(detail, chrome.commentStyle, chrome.comments)
				a.phoneDownloadButton(*detail, index, false)
				a.phoneDownloadButton(*detail, index, true)
				a.projectionTools(chrome.subtitles, chrome.subtitleDelay, chrome.render)
				a.audioButton()
				chrome.render.controls()
				a.videoEnhancement(selected)
				if c := a.mobileConfig.Peek(); !detail.short && c.StorageType != "" && c.StorageType != "localstorage" {
					a.skipPanel(detail, prefs, chrome.buffer)
				}
			})
		}
		if chrome.short {
			a.shortControls(detail, index, choice, openChoices, tools)
		} else {
			a.androidWatchDetails(detail, index, choice, sourceTab, tools)
		}
		a.androidWatchPicker(detail, index, picking, pickerTab, choice)
		return
	}
	a.playVideoWithSettings(media, position, prefs, false, openPicker, chrome, save)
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
					a.episodeGrid(detail, index, selectEpisode)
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
								ui.Button(searchSource(item)).Style(touchStyle).OnClick(func() { chooseSource(item) })
							}
						})
					})
				})
			})
		})
	})
}

func playbackSources(detail searchResult, index int, items []searchResult) []searchResult {
	return matchingPlaybackSources(detail, index, items, false)
}

func matchingPlaybackSources(detail searchResult, index int, items []searchResult, lazy bool) []searchResult {
	// Match the same title and year to avoid carrying progress into a remake.
	if index < 0 || detail.Year == "" || detail.Year == "unknown" {
		return nil
	}
	var matches []searchResult
	seen := make(map[string]bool)
	for _, item := range items {
		key := detailPath(item.Source, item.ID)
		if item.Source == "" || item.Source == detail.Source || item.ID == "" || seen[key] ||
			item.Title != detail.Title || item.Year != detail.Year ||
			(!hasPlaybackEpisode(item, index) && !(lazy && len(item.Episodes) == 0 && strings.HasPrefix(item.Source, "script:"))) {
			continue
		}
		seen[key] = true
		matches = append(matches, item)
	}
	return matches
}

func (a *app) playVideo(episode string, live bool, title string) {
	prefs := a.store.loadSettings()
	prefs.IntroSeconds, prefs.OutroSeconds = 0, 0
	chrome := androidPlayback{title: title}
	if live && runtime.GOOS == "android" {
		chrome.render = newPhoneRender(ui.NewSignal(int64(0)), a.store, prefs)
	}
	a.playVideoWithSettings(episode, 0, prefs, live, nil, chrome, func(videoState) {})
	if chrome.render != nil {
		chrome.render.liveMenu(a.fullscreen)
	}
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

	if detail.short {
		record.IsShort = true
	}
	source, id := detail.Source, detail.ID
	var local func() error
	if a.episodeHistory != nil && a.api == client && !client.scope.special(source) {
		local = a.episodeHistory.checkpoint(progressIdentity(detail), index, current.PositionMS/1000)
	}
	write := client.queueHistoryMutation(func() error {
		if local != nil {
			if err := local(); err != nil {
				log.Print("保存本机分集进度失败")
			}
		}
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
			a.finishLogin(base, username, result)
		})
	}()
}
func (a *app) finishLogin(base, username string, result loginResult) {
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
}

func (a *app) signOut() {
	// Revoke only the captured Android session. Never retry with a new login.
	if runtime.GOOS == "android" && a.api.currentToken() != "" {
		session := newAPIClient(a.api.base, a.api.currentToken())
		stopInboxJob()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			_, _ = session.doOnce(ctx, "POST", "/api/logout", nil)
		}()
	}
	a.prepared.release()
	a.prepared = nil
	if a.cancelSearch != nil {
		a.cancelSearch()
		a.cancelSearch = nil
	}
	a.resultsClient = nil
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
					a.resultsClient = client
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
	case errors.Is(err, errSiteWarning):
		return errSiteWarning.Error()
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

func (a *app) phoneSettings() {
	ui.Text("设置").Role(ui.RoleHeading).Level(2).Style(titleStyle)
	for _, group := range []struct {
		label string
		draw  func()
	}{
		{"外观", a.appearanceOptions},
		{"通用设置", a.phoneDisplaySettings},
		{"首页与云同步", a.syncPreferences},
		{"播放设置", func() { a.playbackOptions(true) }},
	} {
		open := ui.NewSignal(group.label == "外观")
		ui.Column().Style(sectionStyle).Children(func() {
			ui.ButtonBase().Label(group.label).Style(s.Width(s.Fill), s.MinHeight(40), s.Justify(s.Center)).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
				ui.Row().Style(rowStyle).Children(func() {
					ui.Text(group.label).Style(equalCellStyle, s.FontWeight(s.Bold), s.FontSize(16))
					ui.Icon(func() *ui.SVG {
						if open.Get() {
							return settingsChevronUp
						}
						return settingsChevronDown
					}).Style(s.Width(18), s.Height(18), mutedStyle)
				})
			})
			ui.Show(open, group.draw)
		})
	}
	if a.update.release != nil && previewLANHTTP != "1" && a.router.Path() == "/settings" {
		ui.Column().Style(sectionStyle).Children(func() { ui.Text("应用更新").Style(titleStyle); a.releaseUpdateControls() })
	}
	a.specialSettings()
}

var settingsChevronUp = playbackIcon("M6 15l6-6 6 6")
var settingsChevronDown = playbackIcon("M6 9l6 6 6-6")

func (a *app) preferences() {
	ui.Text("外观").Style(titleStyle)
	a.appearanceOptions()
	a.playbackPreferences()
}
func (a *app) appearanceOptions() {
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, option := range []struct {
			mode  mygo.ThemeSource
			label string
		}{
			{mygo.ThemeSystem, "跟随系统"}, {mygo.ThemeLight, "浅色"}, {mygo.ThemeDark, "深色"},
		} {
			ui.Button(option.label).Style(touchStyle).Disabled(func() bool { return a.theme.Get() == option.mode }).OnClick(func() {
				a.setTheme(option.mode)
			})
		}
	})
}

func (a *app) setTheme(mode mygo.ThemeSource) {
	a.theme.Set(mode)
	saved := a.store.loadSettings()
	saved.Theme = string(mode)
	a.notice.Set(humanError(a.store.saveSettings(saved)))
}

func (a *app) playPageStyle() s.Attr {
	return s.Dynamic(func() s.Attr {
		if a.fullscreen.Get() {
			return s.Of(s.Padding(0), s.Gap(0), s.Background(s.Hex("#000000")))
		}
		return s.Of(s.Padding(16), s.Gap(12))
	})
}
