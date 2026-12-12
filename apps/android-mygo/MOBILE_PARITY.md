# 手机端对照

基线 125fe58。网页路径相对 src，原生路径相对本目录。排除 app/tv。下表是源码核对，未做设备、联网账号、同尺寸截图验收。后续批次按编号记录证据。最新记录见[第四轮对照](#第四轮对照)，每轮仅覆盖列出的变化。

|编号与操作|移动网页来源|原生基线|差异与验证点|
|---|---|---|---|
|01 导航、主题、返回|components/PageLayout、MobileHeader、MobileBottomNav、MobileActionSheet、UserMenu|pages.go、navigation.go、main.go|首页与分类不同，缺菜单弹层、角色及开关一致性，检查安全区|
|02 首页、继续观看、更多|app/page、components/ContinueWatching、VideoCard|home_android_ui.go、preferences.go|已有模块排序、导入、进度，核对公告、快捷操作、更多与卡片|
|03 分类、筛选|app/douban|catalog.go、pages.go|分类翻页及放送已有，自定义和多维筛选需核对|
|04 搜索、历史和聚合|app/search|search.go、main.go|流式结果、建议和历史已有，核对单删、筛选与排序|
|05 详情、收藏、历史|components/VideoCard、UserMenu、app/play|detail_extras.go、pages.go|已有短评开关、增删与续播，缺库内检索等|
|06 全屏、选集、换源、倍速、片头尾|app/play|player.go、watch_android_ui.go、source_recovery.go|已有本地偏好和恢复，检查逐片配置与返回层级|
|07 弹幕、轨道、投屏、下载|app/play、api/danmaku、api/offline-download|player_platform.go|官方播放器接口与站点权限需分别核实|
|08 登录、注册、扫码确认|app/login、register、qr-login、oidc-register|main.go、api.go|仅密码，需识别验证码、邀请与外部登录|
|09 设置、设备、订阅|components/UserMenu|preferences.go、account_extras.go|已有主题、云端部分同步与 TVBox，缺设备与安全设置|
|10 源站、脚本推荐|app/source-search、advanced-recommendation|site_catalog.go、source_search.go|已有来源、分类、翻页及源站搜索，核对脚本解析|
|11 AI 问片|app/api/ai/chat、首页与播放组件|无|需分入口检查开关和流式消息|
|12 短剧列表、独立播放|app/duanju、duanju/play|site_catalog.go|当前复用点播，核对独立切集和推荐|
|13 电视直播、节目表|app/live|pages.go、catalog.go|已有频道播放，缺分组、检索和节目表|
|14 网络直播|app/web-live|无|需按用户权限取来源与流|
|15 观影室、同步放映|app/watch-room、watch-room/screen|无|需确认内外部服务、鉴权和实时协议|
|16 角色管理及特殊页面|app/admin、sp、warning、under|无|核对角色、特殊源及站点限制，禁止越权|

## 第一轮实施记录（截至 263de32）

“测试”只覆盖列出的断言。其余行为已接代码并参与编译，尚待真实服务、权限账号和手机验证。没有用桌面网页或电视页推断手机效果。

|编号|本次实现及接口|验证覆盖及剩余差异|
|---|---|---|
|01|mobile_shell.go 统一 48 高顶栏、五等宽可滚动 56 高底栏、24 图标和 12 字号。窗口根视图沿用 MyGo 安全区，mobile.Sheet 处理拖动和返回|390×844 Tester 检查菜单、权限变化及 Escape。未核验挖孔、输入法、系统手势、深浅色和站点 CSS|
|02|home_android_ui.go 保留 96 宽海报、3:2 继续观看、本地顺序与云端导入。统一网格卡片，公告按会话或内容摘要显示，接入短剧和 AI|原有模块与历史测试。缺逐卡长按操作、追更提示、网页主题素材和全部加载动画|
|03|mobile_discover.go 对接 /api/douban/recommends。mobile_categories.go 仅读取 layout.tsx 注入的公开分类 JSON，再请求 /api/douban。未运行网页脚本|测试分类解析和拒绝非 JSON。选项为客户端列表，分页按钮，未做无限滚动。自定义分类依赖服务端输出格式|
|04|search.go 沿用流式联想、聚合、年份、来源及排序。补 keyword 单删和同名同年分组选源面板|原有筛选测试。未覆盖全量历史管理和搜索卡片全部菜单|
|05|pages.go 收藏和历史按片名与来源本地检索，筛选时隐藏整库清空。详情增加带片名的 AI 问片|历史队列及小数进度测试。批量选择与网页详情扩展仍不完整|
|06|mobile_media.go 读取和保存 /api/skipconfigs，尊重负片尾秒数。保留来自播放器的全屏、换源重试、进度与常亮逻辑，新增上集|测试负片尾、禁用覆盖、手势返回、恢复。逐片设置下次播放生效|
|07|脚本清晰度、/api/danmaku/match 和 comment 的定时文字、文档选择器导入 UTF-8 SRT/VTT/ASS 文本、系统投屏设置。mobile_manage.go 提供站点 HLS 离线任务的创建、查看、重试与删除|测试字幕时间轴和弹幕定位。无 ASS 排版、滚动弹幕、完整弹幕搜索与过滤、音轨选择、DLNA 控制、本机离线播放。系统投屏能力取决于 ROM|
|08|mobile_login.go 与 mobile_account.go 按 server-config 展示注册、邀请码和 Telegram。官方 camera 识别同源 HTTPS /qr-login，人工确认或拒绝|测试二维码跨站、重复参数、Telegram 会话解码。需相机权限，未做扫码或 Bot 联调。OIDC 与 Turnstile 仍需网页|
|09|账号密码、邮件通知、/api/auth/devices 登录设备及撤销。保留 TVBox、主题和云端布尔设置|未接入全部订阅选项、绑定服务与主题高级设置|
|10|保留源站来源、关键字、分类及页码，脚本地址经同源 /api/source-script/play?format=json 解析|测试拒绝跨站解析、保留查询参数与过滤非法清晰度。未接入所有脚本自定义选项|
|11|mobile_ai.go 按首页、视频和播放权限接 /api/ai/chat，支持普通、流式文本与取消|测试 SSE 和 JSON 解析。未渲染工具调用卡片或持久对话|
|12|mobile_short.go 独立竖屏布局、切集、换源、自动续集、更多推荐和历史 is_duanju 标记|测试小数秒与历史标记。未实现纵向滑动切集或预加载|
|13|pages.go、mobile_live.go 增加分组、按 tvgId 获取 /api/live/epg、退出释放播放|未做直播预检、全量台标和收藏体验对齐|
|14|按 CanWatchWebLive 请求 /api/web-live/sources 和 stream，可筛平台、房间号并播放兼容的 originalUrl|官方 videoplayer 无请求头入口。FLV、依赖代理或防盗链的流不可保证播放，不将登录令牌附在媒体 URL|
|15|room_socket.go、mobile_room.go 对接 Socket.IO 默认命名空间，内置及外部服务分离认证。支持列表、私密建房、加入、离开、聊天、房主从历史选片及成员按本账号取片同步|测试帧与回执。未双端联调，缺重连恢复、屏幕共享、语音、直播同步和完整成员管理|
|16|mobile_manage.go 使用 ManageUsersRole、CanManageOfflineDownload 等开关，用户检索、翻页、按角色查看及撤销设备，服务端再次鉴权|测试菜单权限。未覆盖完整站点配置管理、特殊源 /sp 开关及 /warning、/under 的专用页面|

## 第一轮验证证据

- 以 125fe582 为起点，工作树仅改 apps/android-mygo。版本及版本码保持 1.9.52 / 64，未发布。
- Go 1.27.5 的 go mod tidy -diff、go mod verify、go vet -p 1 ./... 和 Windows go build -p 1 -o NUL . 均通过。
- 首轮 go test -p 1 -timeout 45s -json ./... 通过 101 项（含子测试）。后续原生桥及交互增量测试 4 项通过。mobile_parity_test.go 包含注册与管理权限、390×844 聚合选源、菜单返回、二维码、脚本解析、短剧、片尾、弹幕、字幕、Telegram、AI 响应、观影室帧和自定义分类。测试用接口响应只在测试进程中使用。
- go tool mygo build -platform android/arm64 -debug 编译通过。最终构建 64 秒。aapt 确认 arm64-v8a、调试标记和 CAMERA 权限。DEX 包含 VideoPlayerPlugin、CameraPlugin、MoonAndroidPlugin、pickSubtitle 和 castSettings。相机权限使清单隐含了摄像头硬件特性，无摄像头的设备可能受分发过滤影响。
- 未运行正式签名、x86_64 构建、浏览器、模拟器或真实账号测试。Tester 验证交互状态，不验证实际视频合成、系统授权、手势细节或网页视觉一致性。仍需用同一站点、权限、数据和屏幕尺寸对照。

## 第二轮对照

以下记录按 01–16 续接 263de32，覆盖第一轮表中已变化的判断。编号对应文首的网页源码。实现、自动检查、设备验收分开记录。没有用电视路由或 WebView 加载站点。

|编号|原生实现与网页依据|已检查的行为|仍需核验或开发|
|---|---|---|---|
|01|1d22ac3、f3e9cb9 的 mobile_shell.go 按 MobileHeader、MobileBottomNav 和 UserMenu 调整导航、浮层、头像、角色、存储类型及图标。底部操作面板沿用原生 Sheet|390×844 布局和渲染、菜单返回、底栏横滑和角色开关|真机状态栏、输入法、手势冲突、主题素材与网页毛玻璃|
|02|home_android_ui.go、mobile_actions.go 调整标题间距与快捷项。长按继续观看，可续播、移除、收藏、搜索及按权限问片|长按不同时触发点按。渲染长标题、进度和两行横向列表|真实封面加载、追更提示和自定义模块顺序跨端一致性|
|03|8522933 的 mobile_paging.go 给豆瓣、分类和自定义模块接入滚动追加、失败重试、旧请求取消|失败保留旧列表、同页重试、空页终止|筛选选项仍有本地列表。站点启用的全部分类组合未联调|
|04|search.go、mobile_categories.go 使用单层搜索框、聚合选源、普通和聚合卡片长按|暗色搜索框与选源面板渲染，同名同年才合并，选择后路由正确|联想服务实际数据和大列表流畅度|
|05|c5ab0f8 的 mobile_actions.go、pages.go 增加库内选中、全选与按键批量移除，按当前筛选范围构造请求。详情末行选集固定三列|筛选后的选中键、空选保护和末行宽度|未对真实账号执行删除。详情扩展信息仍需逐项对照|
|06|watch_android_ui.go 调整选集高亮和触摸区域。保留播放常亮、倍速、续播、逐片跳过与失败换源|检查全屏选集与换源不离开路由、系统返回和末行布局|设备解码、后台恢复、横竖屏与站点代理依赖|
|07|bfaecca 的 mobile_danmaku.go 接入弹幕搜索、剧集匹配、过滤、滚动及固定显示和本机偏好。MoonMediaTracks.java 通过官方 PlayerView 的现有 MediaPlayer 查询和选择音轨，按播放器实例及轨道类型检查选择|弹幕时间窗口、回退和过滤。APK 中存在音轨选择入口与官方插件|需要支持多音轨的真片。桥接依赖 beta.8 的包内类与 getter。未实现 ASS 排版、完整 DLNA 控制、本机离线播放器或任意 HLS 主清单选轨|
|08|沿用 mobile_login.go、mobile_account.go 的账号、注册、Telegram 与扫码授权|注册开关、扫码同源、会话 Cookie 解码|扫码与 Telegram 未外联。OIDC 回调和 Turnstile 验证仍依赖网页|
|09|24c26db 的 mobile_notifications.go 按 NotificationPanel、UserMenu 接入通知查看、已读、删除、清空、收藏更新跳转和 Telegram 绑定|管理账号菜单渲染，绑定意图已打包|未发送绑定请求、未删真实通知。浏览器推送订阅及全部个性化选项未覆盖|
|10|source_search.go、site_catalog.go 在源站关键字、分类、高级推荐和短剧列表复用分页控制。保留同源脚本解析|旧响应取消、末页、脚本来源与清晰度校验|源站脚本自定义控件仍有限|
|11|卡片按 AIEnableVideoCardEntry 显示问片，流式请求超时与 90 秒上下文一致|SSE 和 JSON 响应解析、入口条件|工具结果卡片与持久对话未实现|
|12|mobile_short.go 在独立短剧画面接入上下滑切集。延用短剧历史和自动续集|边界、短滑、斜滑、第二指、取消事件|未做相邻视频预加载。触摸与播放器控件竞争需真机检查|
|13|c57e600 的 mobile_tv.go 按 app/live 预检格式、按组检索、显示可用 HTTPS 台标、切台并读节目单。直播收藏使用 live_ 前缀和 origin=live|直连跳过预检、参数编码、收藏结构、无权限隐藏及重新定位键|电视代理的登录请求头和节目表时区需实流核验|
|14|mobile_live.go 保留官方播放器直连。FLV 等直播允许用户确认后将符合限制的 HTTPS 上游地址交给系统播放器选择器|检查同站、凭据、协议及私网地址限制，核对 DEX 的 openLive|系统是否有解码应用未知。带防盗链的流可能失败，未向媒体 URL 追加本站会话|
|15|c974173 的 mobile_room.go、room_socket.go、mobile_room_live.go 按 watch-room-hub.ts 和 useLiveSync、useWebLiveSync 接入公开建房、成员列表、复制房号、解散确认、电视与网络直播同步、同页断线重试。按 1、2、4 秒重入|仅创建回执可保存房主凭证，重入核对 socket ID，成员去重，按自己账号重取频道，拒绝直接播放对方 URL|未双端联调。没有跨进程恢复、屏幕共享、语音或服务端未支持的清场操作|
|16|mobile_manage.go 按 /api/admin/user 限制禁用、启用和授予或撤回管理员权限。afba6dc 的 mobile_special.go 使用 layout.tsx 发布的 SPECIAL_SOURCE_APIS 和设备开关。特殊搜索、详情、换源带 special=1，收藏与历史双向隔离|角色矩阵、自身账号保护、开关、站点范围读取失败与重试、记录隔离、详情参数测试|未对站点执行写操作。完整后台配置、用户组管理和独立 /warning 安全提示页仍有差异|

## 第二轮验证证据

- 远端 main 复核为 125fe582，版本 1.9.52 / 64。仅修改 apps/android-mygo，未触发发版。
- Go 1.27.5 执行 go vet -p 1 ./...、go test -p 1 -timeout 45s -json ./...、Windows go build -p 1 -o NUL .，分别用时约 5、2、2 秒，测试通过 117 项（含子测试）。随后新增 TestPhoneRaster 并单独通过。菜单及选集样式修正后，增量检查了渲染、布局、权限菜单、横屏选集、底栏与返回，go vet 和 Windows 编译通过。
- Android ARM64 Debug 完整构建用时 59 秒。检查 APK 的 arm64-v8a 库与 DEX 中的 VideoPlayerPlugin、PlayerView、MoonMediaTracks、audioTracks、selectTrack、getSelectedTrack、openLive、telegramBind。最后一批 Go 样式改动用 NDK 29、Android API 26 增量编译 ARM64 共享库，用时 10 秒。没有再次打包、签正式包或测试 R8。
- 390×844 的 MyGo Tester 实测顶部按钮 40×40、底栏每项 78×56、用户菜单左上角 (142,64) 且宽 224、搜索卡宽 114、详情末行单集宽 116.7、播放末行单集宽 127.3、画面框 390×219.4。对照网页 h-12、w-10、w-56、top-16、right-6 和 20vw 等样式。mobile_raster_test.go 在测试进程绘制浅色首页及账号菜单、深色聚合选源及选集。可将 MYGO_PHONE_CAPTURE 指向已有目录保存四张图。用例使用空封面和测试文本，黑框只检查尺寸。未运行真实网站、浏览器、模拟器或真机，未做同源数据截图对比。
- 真机优先验收顺序为同站点同账号的首页与菜单、聚合搜索与返回、换源及多轨播放、短剧滑动、扫码和权限撤销、直播收藏、双端观影室掉线重连。对权限和删除类操作使用可回收的测试账号。

## 第三轮对照

基线 b15d2dc，以下覆盖已有记录中的过期判断。已实现的条目仍按具体证据区分代码、组件、编译和真实环境。真实账号、网页与设备验收按用户最新要求跳过。以下记录不代表所有差异都已消除。

|编号与网页依据|原生行为与提交|已验证|实际缺实现或外部依赖|
|---|---|---|---|
|05、06 app/play、api/douban/detail、douban-comments、tmdb-details、tmdb/episodes|7cc8f41、974e761 的 phone_detail.go。资料、评分人数、别名、原名、地区、语言、演员和导演，按站点开关翻短评。详情与播放页按片名找 TMDB，输入季号，按 episode_number 选集|豆瓣字段、季度提取、乱序与缺集映射。保留 Windows 旧资料路径|待真实站点配置 TMDB、豆瓣接口及同名剧集核对。分集名在资料面板中，尚未自动合并至主选集网格|
|07 app/play、lib/m3u8-downloader、api/offline-download 与 local|9307784、abc8dda、c7f05ba、37ce56b 的 phone_download*.go、phone_hls.go、mobile_manage.go。本机批量下载、进度、取消、按站点账号分目录、删除、官方播放器本机播放和独立续播。授权管理员可批量建立站点 HLS 任务并导入完成项|验证同源分片限制、文件与进度、结束归零、AES-128 轮换与 IV、站点请求和任务编号。390×844 选集测试发现全选遍历空列表，修复后验证单选、清空、全选和确认|待真机媒体解码、断网播放与角色实测。前台下载支持直接文件和有限点播 TS 清单，缺 fMP4、字节范围及独立音频合并。密钥只在内存使用，不处理 DRM|
|07 app/play、官方 videoplayer|沿用 bfaecca 的 MoonMediaTracks.java 和系统投屏入口|已核对下方 R8 调用链。网页只启用浏览器远程播放条件及系统控件，未找到 SSDP、AVTransport、设备控制器或独立 DLNA 遥控界面|依赖多音轨真片与投屏接收器。未另造网页没有的独立 DLNA 控制台。系统投屏与浏览器媒体投放的接收端能力仍需实测|
|08 app/login、register、oidc-register、qr-login、api/auth/qr|7cc8f41、baded6e。phone_login.go 与 MoonAndroidPlugin.kt 只由本人打开 HTTPS 站点登录或注册，系统浏览器完成 OIDC 或 Turnstile，返回后再打开同站授权。站点确认后核对账号，再接收会话。中止时请求撤销二维码|验证来源、错误 Cookie、单双重转义、取消时的撤销请求|待同源站点、身份提供方及真人验证。现有回调返回网页，手机需要额外授权确认|
|11 components/AIChatPanel、lib/ai-tool-agent、api/ai/chat|e5d7bc1 的 mobile_ai.go 提供快捷问题、工具进度与结果、原生 Markdown、压缩摘要、追问和清空。按登录会话分片名保存最近 12 个上下文，每个最多 16 条，退出清理|文本、流式工具和摘要协议。390×844 恢复对话、展开工具结果、清空|待真实 AI 服务。流式协议无并发同名工具标识，按同名开始顺序配对。链接需确认复制，未自动访问外部页面|
|15 hooks/useVoiceChat、app/watch-room/screen、worker/watch-room-hub|84410ad、52f039a 的 room_media.go、MoonRoom、MoonPeer、MoonVoice、MoonProjection。手动加入、授权开麦、WebRTC 直连与 PCM 中转。房主确认系统录屏后共享，通知栏停止。观看者手动收取房主画面。原生 SurfaceViewRenderer 挂载在 MyGo 插件视图，无网页或 HTML|成员、角色、主动同意、过期回调、授权后开播、断开与停止指令队列。关麦保留远端接听，退出释放连接。编译已过|待双端通话、系统授权与后台中断。未做系统内录、外部辅助投屏发送端或直连自动切中转。当前可手选中转，server-only 限制为中转|
|16 app/admin、api/admin/config、site、user|7cc8f41、2fdcba3 的 phone_admin.go、phone_site.go。管理组、成员、个人和组采集源、功能权限。站点分区配置注册、默认组、验证、OIDC、数据源、代理、公告、弹幕及搜索。提交前重读角色及配置并检测冲突|角色、未编辑字段保留、并发冲突、失效组、邀请码、验证参数和密钥遮罩。未对线上账号写入|需测试管理员和普通账号。其他管理标签、站点统计与自定义脚本编辑未全部移植。整份配置接口没有条件更新版本号|
|16 app/warning、middleware.ts|37ce56b 的 api.go、main.go、phone_login.go 识别同源警告跳转，清空输入密码，单独展示风险、PASSWORD 配置建议和返回|同源重定向及 390×844 警告页返回|待未配置访问控制的隔离站点验证|

### 第三轮混淆证据

- 在 84410ad 后使用 Go 1.27.5 和 MyGo beta.8 本地构建 Android ARM64 非调试 release，耗时 154 秒。未提供正式签名密钥，使用本地回退签名。仅检查生成物，未发布。版本保持 1.9.52 / 64。
- 对照该构建的 mapping.txt 和解出的 classes.dex。videoplayer 仍注册。MoonMediaTracks.audioTracks 被合并至 z.g.b，z.g.e 检查可见的 j4.p1（PlayerView）与就绪状态，读取 j4.p1.W。官方 seekTo 和 setPlaybackParams 也使用这一 MediaPlayer 字段。DEX 可追到 getTrackInfo、selectTrack、getSelectedTrack。类名只适用于此次构建。此证据覆盖 R8 后的链接，设备切换效果需实播。
- APK 包含 libmygoapp.so、libjingle_peerconnection_so.so 和 org.webrtc.PeerConnectionFactory。MediaProjection 服务不导出，前台类型为 0x20。新增麦克风权限会影响无麦克风设备的分发筛选。后续关麦调整单独通过 :mygo:compileReleaseKotlin，30 秒，未重新打整包。
- 37ce56b 后完成最终增量检查。go vet -p 1 . 用时 8 秒，Windows go build -p 1 -o NUL . 用时 3 秒，Android NDK 29、API 26 的 ARM64 共享库编译用时 14 秒。均通过。最近一次完整 R8 打包早于新增的选集、设置分区、AI、关麦和资料面板调整。测试用组件与模拟接口的结果不能证明多端真实服务已经互通。
- 继续对照时还要检查 MobileHeader 的主题按钮、MobileBottomNav 可选项顺序、ContinueWatching 最近六条剧集的后台追更和首页清空、DoubanSelector 的时刻表与多级选项。其余未列出变化的项目沿用第二轮记录。

## 第四轮对照

本轮基线为 d050971，上一提交 8dc873e 已合入 PR #7。仅涉及 apps/android-mygo，保持正式版本号 1.9.53 和版本码 65。以下证据覆盖本轮变化，其余差异保留前几轮记录。

|编号与移动网页依据|原生实现|验证与边界|
|---|---|---|
|01 PageLayout、MobileHeader、ThemeToggle、MobileBottomNav、WatchRoomProvider、api/server-config|785431d。左右各留 88，站名居中截断，日月图标按当前主题切换，账号中可恢复跟随系统。首页、电影、剧集、动漫、综艺后依次按条件显示电视直播、网络直播、高级推荐、观影室、自定义。使用服务端已合并站点开关与用户权限的 CanWatchLive、CanWatchWebLive。外部观影室取认证成功才显示。选中项按路由着色并滚入视口。全屏隐藏上下栏|TestMobileTabsDoNotAddBackHistory、TestMobileMenuAccessAndBack、TestPhoneSettingsAndTheme、TestPhoneCatalogNarrow。验证设置落盘、权限增减、菜单返回和几何。真实外部服务、系统主题联动、状态栏和手势安全区未验|
|02 app/page、ContinueWatching、lib/episode-detail.client、VideoCard、api/playrecords|785431d。首页快捷入口加图标。普通历史按保存时间排序，排除短剧、直链和无总集数记录后取六条。可见时立即读取 source-detail 的 fresh=1，每分钟重查，最多两个并发，每项最多 9 秒。计数仅影响展示，取服务端 new_episodes 和新增集数中较大者。进度在标题上方。点清空确认后排队删除普通记录的完整非空键集，失败保留列表并可再试。绝不发送会清空特殊历史的空键集|TestRecentSeriesRefresh、TestPhoneContinueClear、TestPhoneHistoryOldResponse、TestContinueWatchingStatesAndResume。模拟接口验证过滤、请求、取消、失败后重试、空列表隐藏、旧读取晚到和续播。清空只针对确认时的普通记录快照。未实测其他终端同时写入、后台定时唤醒或 CDN 封面|
|03 app/douban、DoubanSelector、MultiLevelSelector、WeekdaySelector、BangumiScheduleTimeline|785431d。各类型使用网页一级、二级选项。电影保留地区，剧集与综艺返回热门时重置类型。全部、番剧、剧场版组合类型、地区、年代、适用平台及排序，动画固定 category=动画，标签走 label。分类按 25 条翻页，切换时取消旧请求。自定义先按电影或电视剧分组。每日放送走 calendar，时刻表走 /api/bangumi/schedule，保持星期，按时段横滑并兼容旧版 unknown|TestPhoneCatalogNarrow 验证周日、缺时间归组、暗色长标题、番剧标签及调用参数。320 宽复测选中星期滚入视口。选项在原生居中对话框内，网页为锚定下拉。未实测站点数据、节假日或全分类翻页|
|04 SearchPageClient、VideoCard|785431d。搜索保留移动顶底栏，历史不再截为五条，历史与结果共用纵向滚动。加刷新动作，保留聚合选源、筛选和单删。卡片标题与副行居中单行截断|TestMobileGeometry、TestPhoneRaster 和既有聚合选源测试。刷新重新提交已有搜索词，服务器缓存策略未变。网页的悬浮操作与封面角标未全部移植|
|05、06 app/play、EpisodeSelector|785431d。详情露出上次观看集数与时间，长标题独立居中。播放页选集和换源在扩展工具之前。详情、播放页及面板可倒序，按原始索引选集，播放面板滚到当前集附近。直链播放离开时卸载|TestReverseEpisodeMapping、TestAndroidFullscreenPickerKeepsPlaybackRoute、原有返回与布局测试。选集保留三列，分集名未自动改为网页列表，资料与评论仍分面板|
|06、07、15 app/play 的 fastForward、Artplayer 5.4.0、观影室权限|b7dae2e、964549f。原生画面单击显隐、双击播放暂停、横滑预览目标与偏移，抬手才提交，整屏距离对应半个时长。按网页默认长按 1 秒临时 3 倍，松手或中断回原速。12 点阈值，方向锁定，左右边缘各避开 24 点。左侧只改窗口亮度，退出或后台归还。右侧调媒体流音量，保留用户调整。短剧竖滑仍切集。直播无横滑和加速，房员禁改播放状态、进度和倍速。未新增权限|TestPictureGestures 的竖屏、横屏、直播、点播房员、直播房员和短剧场景，TestAndroidPlaybackControlsTouch 的按钮与滑杆冲突测试。Tester 用 Touch 发原始多指事件，用 FingerDown 等测合成指针。反馈层穿透触摸，防止连续操作被遮挡。亮度、音量、倍速通过回调验证，未实测系统音量限制、解码器支持、合成和系统返回|
|06、09 app/play 的 nextEpisodePreCache、UserMenu 播放设置、官方 VideoPlayerPlugin|798af3a、964549f。详情与逐片跳过配置并行，仍等配置后应用。现有 MediaPlayer 回报缓冲百分比并在 seek 完成时发送位置。下集开关默认关，普通点播推进到 90% 后仅在经验证且不计费的 Wi-Fi 上尝试一次。预解析下一集并校验片名、来源及 HTTPS，限一个非自动播放的官方实例，挂载 2 点原生画面触发 prepareAsync。准备约 12 秒未就绪或持有 5 分钟即放弃，每 2 秒复核网络。暂停、离页、后台、换源、拖动或当前集卡顿时释放，切下集时只交接一次，失败回到正常取址。无预播放进度写入|TestEpisodeRequestsOverlap 用相互等待的受控响应证明请求重叠。TestPreparedEpisodeOwnership 用占位实例验证同一指针、跨账号拒绝、取消与一次性交接。TestPreloadSafetyAndPlaybackPriority 覆盖地址、低缓冲和暂停。当前集由平台自行前向缓冲，未更改系统缓冲大小。没有独立分片缓存或字节上限。实机是否命中、HLS 拉取量、双解码器压力、首帧及拖动耗时未测，不能量化提速|
|09 UserMenu|785431d。通知、收藏、设置在管理与其他入口前。账号页按外观、通用与首页、播放设置分组折叠，减少首屏滚动|TestPhoneSettingsAndTheme 在临时目录验证主题和下集开关。仍保留原生独立账号页、下载与历史入口，未复刻网页所有设置面板、更新提示和主题背景|

### 第四轮验证证据

- ego-browser 离线加载本仓 MobileHeader、ThemeToggle、MobileBottomNav、DoubanSelector、WeekdaySelector、MultiLevelSelector 及 Tailwind 样式，使用测试站点配置、路由、主题上下文、用户按钮等替身。390×844 与 320×700 均实测顶栏高 48，主题按钮分别位于 (286,4) 和 (216,4)，均为 40×40。底栏项为 78×56 和 64×56，时刻表按钮 52×24。实点深色、时刻表、番剧和治愈，网页输出 label=治愈、sort=T。只验组件，未连接站点，未对整页做像素比较。
- 同尺寸 MyGo Tester 测得上述主题、底栏和时刻表按钮尺寸一致。390 宽播放框 390×219.4，详情末排单集宽 116.7，播放末排单集宽 127.3。TestPhoneRaster 和 TestPhoneCatalogNarrow 支持 MYGO_PHONE_CAPTURE 输出浅色首页与账号菜单、深色聚合选源、选集和两档时刻表。使用模拟数据、空封面及黑色画面框，未对接真实媒体。其余网页部分仅核对源码。
- Go 1.27.5 的 go test -p 1 -timeout 45s -json ./... 共通过 152 项（含子测试），约 4 秒。go vet -p 1 ./... 约 10 秒，Windows go build -p 1 -o NUL . 约 4 秒，均通过。Android ARM64 Debug 完整构建约 90 秒，覆盖 Kotlin、Java 及官方插件。后续 Go 改动用 NDK 29、API 26 的 ARM64 共享库增量编译通过，约 19 秒。未做正式签名、混淆、设备或账号验收，未发版。
