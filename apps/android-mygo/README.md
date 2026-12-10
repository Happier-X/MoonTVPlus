# MoonTVPlus Android · MyGo

正式 Android 构建使用 `com.moontvplus.phone`、版本 1.9.46（versionCode 58）及既有发布证书。已安装 NSH 的用户首次启动 MyGo 时会导入站点、用户名、最近搜索和符合 HTTPS 要求的会话。正式版站点登录及播放使用 HTTPS。

`release/android-mygo-*` 分支上的 GitHub Actions 使用正式密钥构建，核验包名、版本、ABI 和证书并上传构建产物。以下预览构建使用独立包名和调试签名。

使用 MyGo v1.0.0-beta.8 的原生组件绘制界面。Android 播放插件在 TextureView 上使用 Media3 1.4.1，字幕由 Android SubtitleView 绘制。MyGo beta.8 的播放器挂载入口名为 `ui.WebView`，在这里接收 `NewPluginView` 提供的 Android 原生表面。

## 预览功能

- HTTPS 与显式确认的局域网 IP 站点配置、密码登录、会话续期和退出。Android 包名为 `com.moontvplus.mygo.preview`，可与 NSH 正式版并装。
- 站点推荐、短剧和高级推荐、首页继续观看、流式分源搜索、搜索建议与历史、详情、选集、换源、收藏与观看历史读写。
- HTTPS HLS 和 MP4、站内相对媒体地址、VOD 代理、直播、暂停、拖动、倍速、上一集和下一集、续播、横屏全屏和内嵌字幕/音轨选择。代理媒体请求仅向已配置站点的同源地址附加鉴权。
- 跟随系统、浅色和深色外观，首页继续观看开关。支持 D1 站点启用部分写入时手动读取和写入首页开关。

局域网 HTTP 需要输入私有 IP 并在登录页二次确认。继续观看、片名过滤与同名同年合并支持 D1 部分设置同步，支持已启用站点的 TVBox 订阅。网络直播、弹幕、外部字幕、画中画、投屏、离线、观影室、通知、扩展登录仍有差异。预览包使用调试签名。

### 目录和动漫

- 短剧按站点提供的片源和分类浏览并翻页。进入片源时优先选中服务端默认分类，随后按分类读取片单。没有有效分类时显示空状态。影片卡片使用站内详情；短剧页仅提供分类浏览。
- 高级推荐展示站点已启用的推荐脚本，支持切换来源与分页。影片卡片使用站内详情，可用片单取决于站点脚本。
- 首页「动漫」从站点的 Bangumi 日历读取设备当地日期的放送，并使用中文标题、海报和评分。点击条目后以片名搜索站内片源。

主按钮用较深的绿色，海报按手机触控行卡排列。Android 预览包通过 manifest 全局允许明文流量，站点的局域网 IP 与媒体同源鉴权限制由 Go 和 Media3 执行。系统密钥库无法存储的超长令牌会以明文写入应用私有文件，读取时该文件优先。首页继续观看按首页挂载独立读取，推荐重试与分类切换不会触发额外历史读取。

## 应用更新

正式版在账号页提供更新检查，支持登录前使用。更新来自 GitHub Releases 的公开正式客户端发行（`client-v*`）。下载时并发读取各来源的前 256 KiB，按通过校验的样本耗时依次尝试。下载完成后，应用核验大小、SHA-256、包名、版本名、构建号、发布证书和设备 ABI，再交给系统安装器。

发布新版本时，将 CI 输出的 `moontvplus-phone-<版本>-release-signed.apk.json` 与同名 APK 一并上传。清单包含版本、构建号、文件大小、完整 SHA-256 和前 256 KiB 的 SHA-256。旧发行可读取发行说明中的 versionCode 和 GitHub 资产摘要或 SHA256SUMS。

## 构建

在本目录运行：

```sh
go mod verify
go mod tidy -diff
go test ./...
./build-android.ps1
```

Windows 脚本构建 0.3.3 预览 APK，临时切换构建配置并启用局域网 HTTP。直接运行 `go tool mygo build -platform android` 使用正式包的 HTTPS 配置，带正式签名的 APK 由发布 CI 构建。Go 最低 1.27.3，Android SDK 36，NDK 29.0.13846066。预览 APK 位于 `build/preview/android/`，包括 arm64-v8a 和 x86_64。`ACCEPTANCE.md` 和 `DEPENDENCIES.md` 保留初始原型的验收与依赖背景。

## 原型历史记录

以下章节描述早期原型，供追溯方案和接口；当前行为以上文为准。

## 1. 方案决策

### 1.1 界面形态：MyGo 原生 Go UI（`package ui`），不用 WebView 套网页

**决定**：首版主界面全部用 MyGo 原生 UI 写（`ui.Column/Row/ScrollView/TextInput/Button/Show/Dynamic/WebView(播放器视图)`）。

理由：

1. **现有网页不能当手机本地静态资源复用。** MoonTVPlus 是 Next.js 应用：`src/app/api/*` 是服务端路由（登录、搜索、详情、播放记录都在服务端），`src/app/*` 的页面依赖服务端注入的运行时配置（如 `SPECIAL_SOURCE_APIS`）。把 `next build` 的产物塞进 APK 只能得到没有服务端的静态页，登录、搜索、详情全部失效。
2. **首版要的是"一条最短路径"，不是"再做一个浏览器壳"。** 原生 UI 没有前端构建链（不需要 Bun/Vite/`mygo generate`），一个 Go module 加 `mygo.json` 就能审阅和构建，构建面更小。
3. **播放器是原生视图，不需要网页。** 官方 `plugins/videoplayer` 提供原生播放视图（Android 用 `MediaPlayer`），直接嵌进原生 UI；走 WebView 反而要额外维护"网页 → 原生播放器"的桥。
4. **成本**：原生 UI 的代价是界面要重写，并且要接受平台差异（见第 6 节能力边界）。首版只做 4 个页面，成本可控；后续页面（首页推荐、收藏、直播、短剧）按同一模式增量加。

**没有选 WebView 作为主界面的依据**：官方文档把两种形态并列（[frontend](https://mygo.run/docs/frontend.md)、[ui](https://mygo.run/docs/ui.md)），但 MoonTVPlus 的服务端契约（`src/app/api/**`）决定了网页产物无法脱离服务端运行；这是产品事实，不是 MyGo 的限制。负责人已定调"原生 UI 优先，不拿现有网页当主界面"，本候选照此执行。

### 1.2 WebView 的备用位置（只在被举证为必需时启用，不默认回退）

首版**不启动任何 WebView 承载主界面**。以下能力如果将来被证明原生做不到，才允许局部使用 WebView，且必须先写清依据再动手：

| 候选能力 | 为什么可能需要 WebView | 先要举证的依据 |
| --- | --- | --- |
| ASS/SSA 字幕渲染 | 原生 UI 没有 ASS 排版引擎；网页端用 jassub/WebAssembly | 官方 UI 文档是否有富文本/字幕能力；jassub 在 Android WebView 的实测开销 |
| DRM（Widevine） | 需要平台 DRM + 受保护 surface | `MediaPlayer`/Media3 是否提供，MyGo 插件是否暴露 |
| 复杂弹幕轨道 | 网页端现成的弹幕渲染管线 | 原生 UI 能否按 `State().Position` 节流绘制并在播放视图之上合成（MyGo 文档说内容可以画在插件视图之上） |

除此之外，**不要把播放塞回 WebView**：`ui.WebView` 的 HTML `<video>` 在 Android 上同样受系统媒体栈限制，且拿不到 `plugins/videoplayer` 的 `State()`（进度/缓冲/错误），反而更难保证播放质量。

### 1.3 播放器：用官方 `plugins/videoplayer`（Android = MediaPlayer），首版不做 Media3 桥接

**结论：首版用 `github.com/egoist/mygo/plugins/videoplayer`，它能播 HLS。** 依据是该插件 v1.0.0-beta.8 的源码包注释：

> "Package videoplayer plays videos and their sound in a window's native UI, on phones and tablets, with the system's decoders: AVPlayer on iOS, MediaPlayer on Android, from a file or a URL they can read, **HLS among them**."
>
> — `plugins/videoplayer/videoplayer.go`（tag `v1.0.0-beta.8`），用法 `ui.WebView(p)`

它在 Android 上是 Kotlin 原生模块（`plugins/videoplayer/android/VideoPlayerPlugin.kt`），Go 侧 API 已核对：`New(win, source, Options{AutoPlay, Loop, Muted})`、`State()`（`Ready/Playing/Ended/Position/Duration/Width/Height/Error`）、`Play/Pause/Seek/SetVolume/SetRate/Destroy`、`OnState(func(State))`。

**为什么不用 `ui/video`**：`ui/video`（系统视频框架）在 v1.0.0-beta.8 只有 macOS（`avf_darwin.go`）、Linux（`gst_linux.go`）、Windows（`mf_windows.go`）和浏览器（`element_js.go`）实现，仓库里**没有 Android 实现**；官方格式表也只列 macOS/iOS 模拟器/Windows/Linux。所以 Android 原生 UI 的播放必须走 `plugins/videoplayer`。

**隔离方式**（见 `player.go`）：界面只认识 `videoPlayer` 接口：

```go
type videoPlayer interface {
    Element() ui.NativeWebView   // 交给 ui.WebView 显示
    State() videoState           // Ready/Playing/Ended/Position/Duration/Error
    Play(); Pause(); Seek(ms int64); Close()
    OnState(func(videoState))
}
```

`pluginPlayer` 是首版唯一实现。以后换 Media3/ExoPlayer，只改 `newVideoPlayer` 与这个实现，界面层不动。

**Media3 桥接的成本与边界**（本轮不实现，写清以便复审）：

- 形态：一个 Kotlin 原生模块（`mygo native new -lang kotlin`，官方文档标注为 **Experimental**，API 可能破坏性变更），依赖 `androidx.media3:media3-exoplayer-hls`，用 `PluginHost.registerView` 注册原生视图，Go 侧通过 `mygo.NewPluginView` 嵌入原生 UI。
- 需要额外做：播放器实例生命周期、`State` 序列化回 Go（进度/缓冲/错误/码率）、网络请求头（Cookie/Referer，代理模式必需）、字幕轨道、DRM。
- 价值：代理模式 `/api/proxy/vod/m3u8` 需要带 `auth` cookie 的请求头，`MediaPlayer` 的 header 设置要么插件没暴露、要么不可靠；Media3 能明确控制请求头与缓冲策略。
- 风险：native module API 在 beta 阶段可能变；Gradle/NDK 依赖会增加 QA 构建面。

**能力边界（首版）**：能播 `http(s)` 直链 HLS（`episodes[]` 里的 `.m3u8`）；不保证所有片源的编码/封装都能播（`MediaPlayer` 的解码能力取决于设备，`State().Error` 是唯一错误通道）；不处理 `proxyMode` 改写（见第 6 节）。

### 1.4 包名

| 平台 | 包名/标识 | 说明 |
| --- | --- | --- |
| Android | `com.moontvplus.mygo.preview` | 独立预览线；`mygo dev` 的开发版会再加 `.dev` 后缀 |
| iOS（同工程，不发布） | `com.moontvplus.mygo.preview` | 本仓库只关心 Android |

与 NSH 正式线 `com.moontvplus.phone`（`apps/nsh-rust/nsh.json:3`、`apps/nsh-phone/android-host/app/build.gradle.kts:16`）不冲突，可同机安装。

---

## 2. 复用的契约与字段（只复用事实，不照搬代码）

| 用途 | 接口 | 关键事实 | 来源 |
| --- | --- | --- | --- |
| 登录 | `POST /api/login` | 单密码模式只读 `password`；数据库模式读 `username`+`password`；成功返回 `{ok:true, token, auth:{username, role, ...}}`，`token` 就是 `auth` cookie 的值 | `src/app/api/login/route.ts:184`（POST）、`:223`（单密码）、`:264`（数据库模式）、`:31-46`（响应含 token） |
| 会话载体 | `Authorization` / `Cookie: auth=` | 服务端优先读 `Authorization`（支持 `Bearer <token>`），否则读 `auth` cookie；App 现成做法是 **两者都带** | `src/lib/auth.ts:16-33`、`:64-82`；`apps/nsh-phone/src/lib.rs:313-314` |
| 搜索 | `GET /api/search?q=` | 必须登录；返回 `{results: SearchResult[]}`，按权重排序 | `src/app/api/search/route.ts:19`、`:26`、`:152` |
| 详情 | `GET /api/detail?source=&id=` | 必须登录；返回 `SearchResult`，附带 `proxyMode` | `src/app/api/detail/route.ts:15`、`:22-23`、`:87-90` |
| 播放取集 | `GET /api/source-detail?source=&id=&fresh=1` | 必须登录；`fresh=1` 只是绕缓存；响应带 `private, no-store` 头 | `src/app/api/source-detail/route.ts:94`、`:101-102`；`src/lib/episode-freshness.ts:8-12`；`apps/nsh-rust/src/episodes.rs:1-10` |
| 分集字段 | `SearchResult.episodes` / `episodes_titles` | 服务端已把 `vod_play_url` 拆成 m3u8 数组，两数组按下标对应 | `src/lib/types.ts:228-258`；`src/lib/downstream.ts:65-90` |
| 续期 | `POST /api/auth/refresh` | 带 `Authorization: Bearer`；单密码模式还要求请求带 `auth` cookie，否则 401 | `src/app/api/auth/refresh/route.ts:34`、`:44-60` |
| 播放记录 | `POST /api/playrecords` | 体为 `{key, record}`，`key = source + "+" + id` | `src/app/api/playrecords/route.ts:59`、`:79`；`src/lib/db.client.ts:657-659` |
| 播放记录字段 | `PlayRecord` | `title, source_name, cover, year, index(1 基), total_episodes, play_time(秒), total_time(秒), save_time(毫秒), search_title` | `src/lib/types.ts:4-22`；`src/app/play/page.tsx:6624`（`index + 1`） |
| 客户端去广告代理 | `source-detail` 的 UA 分支 | UA 小写包含 `moontvplus app` 或 `oriontv` 时，把 m3u8 改写成 `/api/proxy-m3u8` | `src/app/api/source-detail/route.ts:57`、`:71` |

**只复用了上述契约，没有复制 TS/Rust 代码。** 本客户端没有做：首页推荐、豆瓣、收藏、直播、短剧、弹幕、字幕、代理模式改写、特殊源（`special=1`）过滤、SRT/ASS、多源换源。`special=1` 未使用，因此搜索/详情返回的普通源集合与网页默认行为一致；特殊源在服务端是按账号过滤的，首版不声明支持。

### UA 决策

首版 UA 固定为 `MoonTVPlus-MyGo/0.1 (Android; preview)`（`api.go` 的 `appUserAgent`）。它**不含** `moontvplus app` / `oriontv`，所以服务端不会自动给 m3u8 套 `/api/proxy-m3u8` 去广告代理。是否复用该代理属产品决定，需要时改一行 UA 即可，但要同时接受它的行为与站点配置依赖。

---

## 3. 目录与文件

```
apps/android-mygo/
├── README.md         本文件（方案、契约、边界、QA 步骤、验收清单）
├── ACCEPTANCE.md     首轮验收说明：HTTPS-only、android/amd64、HLS/MP4 分开记录
├── DEPENDENCIES.md   依赖可复现方案：Go 版本、`go.sum` 生成命令、资源估算、当前阻塞
├── mygo.json         MyGo 应用配置（name/slug/identifier/version/android.minSdk）
├── go.mod            Go module（`go 1.27.3`、依赖 mygo v1.0.0-beta.8、`tool` 方式锁 CLI）
├── .gitignore        构建产物与本地产物
├── main.go           应用状态、窗口、Router、四个页面、错误文案
├── urlcheck.go       HTTPS-only 校验（`normalizeSiteURL` / `playbackURLProblem`，纯函数）
├── urlcheck_test.go  上述纯函数的用例（本轮只写不执行）
├── api.go            站点 API 客户端（登录/搜索/详情/播放取集/续期/播放记录）
├── session.go        会话存储边界：token 走 mygo.Secrets，设置走应用数据目录
└── player.go         播放器平台边界：videoPlayer 接口 + plugins/videoplayer 实现
```

界面只有四个页面（`main.go` 的 `view()`）：

| 路由 | 页面 | 说明 |
| --- | --- | --- |
| `/` | 站点地址 + 登录 | 保存站点、登录拿 token、已有会话可清除 |
| `/search` | 搜索 | `GET /api/search`，结果列表点进详情 |
| `/detail/{id}?source=` | 详情 | `GET /api/detail`，列出分集标题 |
| `/play/{id}/{index}?source=` | 播放 | `GET /api/source-detail?...&fresh=1`，取第 `index` 集交给播放器 |

`router.SystemStack = true`：手机上由系统导航栈提供标题栏与返回键（`mobile/interface.md`）。

---

## 4. 一条最短路径（给验收人看）

1. 打开应用 → 在「站点地址」填站点根地址（如 `https://你的站点`；不写协议时按 `https://` 补全）。
   **首轮预览只支持 HTTPS**：填 `http://` 会被拒绝并在首页给出提示，不会发出任何请求（详见 `ACCEPTANCE.md` §1）。
2. 填用户名/密码（站点为单密码模式时用户名留空）→「保存站点并登录」。
3. 登录成功后进入搜索页；输入片名 →「搜索」。
4. 点一条结果 → 详情页列出分集 → 点某一集。
5. 播放页取 fresh 分集后创建播放器：播放/暂停、位置/时长文本、关闭（写入一次播放记录）。

失败时页面显示中文错误（401、超时、站点 error 文案、非 HTTPS 地址），不会显示 token，也不会把 m3u8 地址打到界面或日志。

---

## 5. 安全与日志

- `token` 只存在两处：进程内存、`mygo.Secrets`（Android 上是应用私有存储 + keystore 加密的密钥）；超过 `mygo.MaxSecretSize`（2560 字节）或密钥库写入失败时，回退到应用私有目录下权限 `0600` 的 `session-token` 文件（README 记录该回退）。
- `token` 不打印、不写日志、不拼进错误文案；API 错误只取站点返回的 `error` 字段（截断 160 字符）。
- 播放地址（可能带签名参数）不显示在界面上，只在内存中传给播放器。
- 站点密码不落盘，只在登录请求中使用。
- 站点地址与用户名不是机密，存 `settings.json`（`0600`）。

---

## 6. 已知限制与能力边界

首版**明确不支持**（不做假实现，也不写假数据）：

| 能力 | 状态 | 原因/后续 |
| --- | --- | --- |
| 内嵌 HLS 播放 | 支持（依赖 `plugins/videoplayer` + 设备 MediaPlayer 解码能力） | 真机未验证，见第 9 节 |
| 海报/封面图 | 不加载 | 首版不做网络图片解码列（`ui.Image` 需要自行取字节 + 解码），避免未验证的图片管线 |
| 进度条拖动 | 不支持 | 首版只给播放/暂停；`Seek` 接口已留 |
| 字幕（SRT/VTT/ASS） | 不支持 | 需要字幕轨道能力；ASS 可能要 WebView/libass |
| 弹幕 | 不支持 | 需要渲染层与发送链路 |
| 画质/码率切换 | 不支持 | `MediaPlayer` 不暴露轨道；Media3 才可控 |
| 代理模式（`proxyMode`） | 不支持 | 网页对 `proxyMode` 源改写为 `/api/proxy/vod/m3u8?...`（`src/app/play/page.tsx:3398-3399`）；该代理要 `auth` cookie，播放器请求头需平台层支持。首版直连 `episodes[]` 原始 m3u8，防盗链源可能 403 |
| 客户端去广告代理（UA 分支） | 不启用 | 见第 2 节 UA 决策 |
| 站内相对播放地址 | 不支持 | 只接受 `https://` 绝对直链；http 直链、站内相对地址都给明确提示（`ACCEPTANCE.md` §1.2） |
| 首页推荐/收藏/直播/短剧/多源换源/特殊源 | 不支持 | 首版只做一条路径 |
| 后台音频、画中画、通知栏控制 | 不支持 | 需要平台生命周期与媒体会话 |
| 明文 HTTP 站点 / HTTP 直链 | **不支持（首轮 HTTPS-only）** | 站点地址、播放直链都只接受 `https://`；`http://` 明确拒绝、不改写、不降级（`ACCEPTANCE.md` §1）。不添加 `usesCleartextTraffic`/`networkSecurityConfig`；MyGo 生成的清单默认值需 CI/审核侧确认 |
| 站点"无 PASSWORD"开放模式 | 不支持 | `/api/login` 在该模式下不返回 token，后续接口仍要会话，首版会明确报错 |

已知行为细节：

- 暂停时写播放记录（位置 ≥ 5 秒、时长有效），5 秒内相同位置不重发；`index` 用 1 基，`save_time` 用毫秒，与网页一致。
- 离开播放页（Router 路径不再以 `/play/` 开头）会 `Destroy()` 播放器，避免返回后声音继续。
- 搜索只取一页（`/api/search` 默认），不做分页；结果多时用 `ScrollView` + `Dynamic` 渲染。

---

## 7. 待 QA 用 beta.8 校准的 MyGo API / 配置

以下写法来自官方文档（v1.0.0-beta.8 同期文档）与模板，但**本轮没有工具链，无法编译验证**，QA 首次构建时要逐条确认：

1. `mygo.json` 字段：`name/slug/identifier/version/out/ios.minimumSystemVersion/android.identifier/android.minSdk`（官方 configuration 文档与 `cmd/mygo/template/native/mygo.json.tmpl`）；未使用的 `icon` 未提供，若 CLI 要求图标需补 `resources/icon.png`。
2. `go.mod` 的 `tool github.com/egoist/mygo/cmd/mygo`、`go 1.27.3` 与 `require github.com/egoist/mygo v1.0.0-beta.8`：按 native 模板与 getting-started 文档；**没有 `go.sum`**，QA 需先按 `DEPENDENCIES.md` §3 生成。
3. `ui` API：`ui.NewRouter`/`Router.SystemStack`/`Route.Title`/`Route.Query`；`ui.Show`/`ui.Dynamic`/`ui.Effect`；`ui.Text(func() string)`、`ui.Button(func() string)`、`ui.Textf`；`ui.TextInput(...).Placeholder/Label/Autocorrect/Password/OnSubmit`；`ui.WebView(player)`；`s.Palette.TextMuted/Danger`。
4. `mygo.Secrets`（`ErrSecretNotFound`、`MaxSecretSize`）、`mygo.App.Path(mygo.PathUserData)`。
5. `plugins/videoplayer`：`New(win, source, Options{AutoPlay})`、`State()`、`OnState`、`Play/Pause/Seek/Destroy`；以及它在 Android 上的 HLS 实测。
6. `router.Param` 是否对路径段做 URL 解码（首版 id 只用 `[\w-]`，不受影响）。
7. Android 明文 HTTP：`mygo.json` 的 `android` 段官方字段（identifier/minSdk/versionCode/permissions/keystore/keyAlias/appLinks/adaptiveIcon/splash/extractNativeLibs/abis/v1Signing）里**没有**明文开关；`android:usesCleartextTraffic` 的默认值需审核侧在构建产物里确认。无论结果如何，**我们都不主动打开 cleartext**（见 `ACCEPTANCE.md` §1.3）。

---

## 8. 工具链要求与 QA 构建步骤（本轮未执行）

本机现状（如实注明）：**Go 未安装、mygo CLI 未安装、本轮未安装任何工具、未编译、未出包**。已确认本机有 Android SDK（NDK `28.2.13676358` / `29.0.13846066`）与 JDK 17（`C:/Program Files/Eclipse Adoptium/jdk-17.0.19.10-hotspot`）。

按官方文档，构建需要：

- **Go 1.27.3 或更高**（`getting-started.md`：Install Go 1.27 or later；下界 1.27.3 来自 mygo v1.0.0-beta.8 自己的 `go` 声明，见 `DEPENDENCIES.md` §1.1），建议用 go1.27.5
- **mygo CLI v1.0.0-beta.8**（`go tool mygo` 按 `go.mod` 的版本运行）
- **Android**：Android Studio 的 SDK、NDK；SDK 在默认位置或 `ANDROID_HOME`，NDK 在 SDK 内或 `ANDROID_NDK_HOME`，JDK 17+（`mobile.md`）
- 原生 UI 不需要 Bun/Vite/`mygo generate`
- **`go.sum` 尚未生成**：本机没有 Go 工具链，生成方案（隔离命令、资源估算、当前阻塞）见 `DEPENDENCIES.md`

建议 QA 顺序（每一步单独跑完再跑下一步，遵守"同一时刻一个重任务"）：

```sh
cd apps/android-mygo

# 1) 生成 go.sum（会访问 Go module 代理；命令与判据见 DEPENDENCIES.md §3）
go mod tidy
go mod tidy -diff   # 必须无输出
go mod verify

# 2) 跑纯函数用例（urlcheck_test.go；不需要设备与窗口）
go test ./...

# 3) 检查 SDK/NDK/JDK/设备
go tool mygo doctor

# 4) 桌面冒烟（可选）：能打开窗口、登录、搜索、详情；播放会提示当前平台无播放器
go tool mygo dev

# 5) Android 设备/模拟器
go tool mygo devices
go tool mygo dev -platform android

# 6) 出包（首轮只出 android/amd64，见 ACCEPTANCE.md §2）
go tool mygo build -platform android/amd64
```

产物按官方文档落在 `build/`（`dist/android/<slug>-<version>.apk` 与 `.aab`）——具体路径以 beta.8 实际输出为准，README 不预设。首轮只对 `android/amd64` 的产物作结论（`ACCEPTANCE.md` §2）。

构建失败时请记录：冻结提交、失败步骤、完整命令、关键日志（脱敏，不要贴 token），交回开发返工。

---

## 9. 负责人真机验收清单（MuMu 模拟器，候选出包后）

前置：使用独立预览包 `com.moontvplus.mygo.preview`，**不要覆盖/清理**正式线 `com.moontvplus.phone`；同一时刻只做一个重任务；安装与启动命令要能取到 PID 并记录结束方式，结束前确认进程消失。一次跑完记录结果，失败就贴报错，不反复重跑。ABI、网络、账号与包隔离的记录要求见 `ACCEPTANCE.md` §5。

| # | 检查 | 期望 |
| --- | --- | --- |
| 1 | 安装预览包并启动 | 应用正常启动，无崩溃；包名显示为 `com.moontvplus.mygo.preview` |
| 2 | 站点地址 + 登录（数据库模式） | 填 `https://站点` + 用户名/密码，进入搜索页，无 token 泄漏到日志 |
| 3 | 站点地址 + 登录（单密码模式） | 用户名留空可登录；若站点未启用 PASSWORD，显示明确提示而不是假成功 |
| 4 | 错误路径：错密码 | 显示站点错误文案（如"密码错误"），不崩溃 |
| 5 | 搜索 | 输入片名返回结果列表；无结果时显示"没有搜索到结果" |
| 6 | 详情 | 标题、来源、年份、类型、集数正确；分集标题与网页一致 |
| 7 | HLS 播放（单独结论） | 点某一集能出画面与声音；`State()` 位置/时长在走；暂停/播放可用。HLS 结论单独一行，MP4 通过不得当 HLS 通过（`ACCEPTANCE.md` §3） |
| 8 | 播放器错误通道 | 若设备解不了该流，界面显示 `State().Error` 文本，而不是黑屏无提示 |
| 9 | 返回与清理 | 系统返回键回详情/搜索；离开播放页后无残留声音 |
| 10 | 播放记录 | 暂停 ≥5 秒后，站点侧该片记录更新（`index` 1 基、`play_time` 秒、`save_time` 毫秒） |
| 11 | 会话持久化 | 杀掉应用重开，仍是已登录状态（token 从 Secrets 读回） |
| 12 | 明文 HTTP 站点（负例） | 填 `http://站点` 应显示「预览版只支持 HTTPS 站点…」并停在登录页，站点侧**无请求**；不得静默改写为 https |
| 13 | HTTP 播放直链（负例） | 若某集返回 `http://` 直链，应显示「预览版只支持 HTTPS 播放地址…」，页面无播放控件 |
| 14 | HTTPS MP4 对照基线 | 与 HLS 分开记录：MP4 通过只证明播放器视图与 `State()` 通路正常（`ACCEPTANCE.md` §3） |

---

## 10. 不确定项（复审重点）

1. `plugins/videoplayer` 在 Android 上对**具体 HLS 流**的兼容性（编码、TS/fMP4、鉴权头）未实测；插件注释只说 HLS among them。
2. `MediaPlayer` 不解码的流只能通过 `State().Error` 报错，首版没有降级/换源路径。
3. `mygo.json` 的 Android 明文 HTTP 开关未知（官方字段表里没有）；`android:usesCleartextTraffic` 默认值需在构建产物里确认，无论结果都不主动打开。
4. 原生 UI 在 MuMu 上的渲染/安全区表现（MyGo 文档说会自动处理安全区）未经本项目实测。
5. `ui.Show` 的分支在详情/播放页只构建一次，如果将来加"重试"按钮，需要换成可重建的结构（当前重试方式是返回再进）。
6. `Router.SystemStack = true` 在 Android 上的标题栏/返回行为按文档实现，未实测。
7. 首版没有 `go.sum`，QA 需按 `DEPENDENCIES.md` §3 生成；离线 CI 需要预热 module 缓存（`GOMODCACHE`）。
8. `auth` cookie 的值直接用登录返回的 token 原串（与 `apps/nsh-phone/src/lib.rs:314` 一致）；若某个站点/代理层会把 cookie 值做 `encodeURIComponent`，这里需要跟着编码，尚未实测。

---

## 11. 本轮做了什么 / 没做什么

做了：方案决策、`apps/android-mygo/` 源码候选（4 个 Go 文件 + `mygo.json` + `go.mod` + `.gitignore`）、站点 API 客户端、会话存储边界、播放器平台边界、本 README。
第二轮（HTTPS-only 候选）做了：`urlcheck.go`（HTTPS-only 纯函数）+ `urlcheck_test.go`（用例，本轮不执行）、`api.go` 的两道请求前防线与重定向策略、`main.go` 的提示文案与旧地址复核、`ACCEPTANCE.md`、`DEPENDENCIES.md`、`go.mod` 的 `go` 行改为 1.27.3。

没做：编译、`mygo build/dev/doctor`、出包、安装/启动模拟器或设备、截图、浏览器、任何常驻进程；没有新增依赖或工具链；没有触碰 `apps/nsh-rust`、`apps/nsh-phone`、`apps/android-tv`、`src/`、`migrations/`、服务端与 NSH 发行线；没有混入 `d8c2b46` 的自适应候选。

**未实测即未声称已验证**：本候选的一切运行结论都以 QA 构建 + 负责人验收为准。
