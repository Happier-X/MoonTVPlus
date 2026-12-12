# 手机端对照

基线 125fe58。网页路径相对 src，原生路径相对本目录。排除 app/tv。下表是源码核对，未做设备、联网账号、同尺寸截图验收。后续批次按编号记录证据。最新记录见[第九轮对照](#第九轮对照)，每轮仅覆盖列出的变化。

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

- 以 125fe582 为起点，工作树仅改 apps/client。版本及版本码保持 1.9.52 / 64，未发布。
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

- 远端 main 复核为 125fe582，版本 1.9.52 / 64。仅修改 apps/client，未触发发版。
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

本轮基线为 d050971，上一提交 8dc873e 已合入 PR #7。仅涉及 apps/client，保持正式版本号 1.9.53 和版本码 65。以下证据覆盖本轮变化，其余差异保留前几轮记录。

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

## 第五轮对照

基线为 main 的 cce52cf。PR #8 的 b7dae2e、798af3a、964549f 包含画面手势、下集预准备和当前播放保护，PR #9 的 a334c12 包含自动换源及续播保护。本轮沿用 MyGo 原生控件和官方播放器。仅改 apps/client，未改网站、Windows 端或版本号。下表按最初的 01–16 续记，右列保留下一轮可复核的差异。网页依据仍从 src 起算。

|编号与网页依据|已落实和复查入口|待处理或待实测|
|---|---|---|
|01 MobileHeader、UserMenu、PageLayout|mobile_shell.go 保留主题直切，头像菜单增加角色、存储、通知及更新状态。常用操作在首屏，历史和其他原生入口折入更多。TestMobileMenuAccessAndBack 检查权限变化和返回|系统安全区、软键盘、系统主题跟随仍需设备。原生设置使用子页|
|02 app/page、ContinueWatching、VideoCard|home_android_ui.go、phone_continue.go 按调用处区分 96 宽竖卡和 192 宽横卡，封面分别为 2∶3 和 3∶2。继续观看保留新增集数、进度和时间。热播短剧与短剧列表共用卡片，评分样式读取 RateBadgeStyle|原生奖牌、站点背景透明度和更新角标有样式差异，未复刻网页 CSS 动效及加载主题|
|03 app/douban、DoubanSelector、MultiLevelSelector|mobile_discover.go 用 PopoverBase 锚定选择器，限宽 300、高 260，左右留 16，靠底向上展开。筛选栏横滚、选项纵滚，当前值高亮，选择收起、返回保留、重置联动。TestPhoneFilterEdge、TestPhoneCatalogNarrow|只测手机宽度。网页 sm 从 640、md 从 768 开始，未验平板重排和全部网络翻页|
|04 SearchPageClient、VideoCard|mobile_categories.go 按非零集数出现频率取值，同票取先出现的值，来源名去重，全部缺名时退回来源键。mobile_actions.go 分开聚合选源、播放、查看详情、复制片名和搜索等长按动作。TestAggregateBadges、TestMobileAggregatedSourceSheet|原生动作表和网页浮层布局有别。未验远程海报、浏览器预告片或桌面悬停|
|05 FavoritesPanel、VideoCard、app/play|pages.go、mobile_actions.go 用来源和 ID 对应历史与收藏，异步显示当前集/总集，直播保留独立入口。长按取消收藏需再次确认。TestFavoriteCardProgressAndHold 验证同 ID 不同源及长按不误播|资料、短评仍分面板。保留原生批量选择和移除，未向真实站点写入|
|06 EpisodeSelector、app/play、lib/episode-filter|phone_episodes.go、watch_android_ui.go 对 TMDB/弹幕名字去掉占位集号，有实质名称自动列表，缺名回退，允许手动切换。SxxExx 分季或每 50 集分组，支持矫正、倒序、定位、屏蔽、全屏选集和换源。phone_progress.go 按站点账号隔离本机进度，最多 20 部、120 天。隐藏下集时停止对应预准备。TestPhoneMetadata、TestPhoneProgressIsolation、TestEpisodeFilteringPreservesIndices、TestPhoneEpisodeInnerScroll|弹幕自动匹配要求唯一同名。原生正则采用 Go 语法，屏蔽和矫正保存在本机。真实换源成功率、首帧、预准备命中和拖动延迟未测|
|07 app/play、官方 VideoPlayerPlugin|player_controls_android_ui.go、MoonMediaTracks.java、MoonAndroidPlugin.kt 加入全屏锁定和横屏或宽度至少 768 的截图入口。只读取唯一就绪画面，排除微型预准备视图，最长边 1920，使用系统文件选择器存 PNG。TestPhonePlaybackLock、TestPictureGestures 和原有字幕轨道测试|未验真实截图、音轨、投屏、权限和系统解码。画中画、Anime4K、浏览器 HLS 分片控制及完整 ASS 效果未覆盖|
|08 login、register、qr-login、oidc-register|mobile_login.go、mobile_account.go 在读取站点登录选项后使用站点背景，注册面板单独取背景，仅展示 HTTPS 图片。沿用扫码与角色隔离测试|冷启动未读取站点前无背景。OIDC、验证码及浏览器挑战未联调，未登录|
|09 UserMenu、tv/TVRemotePanel、api/server-config|phone_menu.go、main.go 接通本地设置分组、背景与分集名开关、已发现的 Android 更新提示、未读数上限 99+。TVModeEnabled 控制遥控，TvboxSubscribeEnabled 独立控制订阅。方向键长按连发，切目标、取消和后台停止。localstorage 使用服务端 CanManageOfflineDownload 与总开关，保留无管理面板限制。TestPhoneRemote、TestPhoneDisplayAndMenu、TestLocalDownloadPermission|未连真实电视和通知服务。生态应用提供复制地址。网页 Web Push、浏览器专用设置及全部云同步字段未覆盖|
|10 source-search、advanced-recommendation|site_catalog.go、phone_categories.go 按来源层级展示父子分类，切换父项同步子项，保留关键词搜索、翻页与旧请求取消。TestPhoneCategoryTree 和既有脚本解析测试|自定义脚本的全部浏览器运行环境未覆盖，未导入实际脚本|
|11 api/ai/chat、首页及播放组件|mobile_ai.go 读取有片与无片的站点欢迎语，按当前标题替换占位。TestPhoneChatSheet 验证原生面板|未实际调用模型，聊天仍按会话保留|
|12 duanju、duanju/play|mobile_short.go、site_catalog.go 按短剧来源默认分类和层级展示卡片，保留独立续播、竖滑切集和相关推荐。TestShortSwipeAndCancel、TestShortDramaInitialCategory|未实现相邻短剧双播放器预加载，未验真实短剧广告和视频流|
|13 live|mobile_tv.go 在当前分组和搜索结果内切换上下台，忽略空地址，返回停止播放。TestPhoneLiveNavigation、TestPhoneLiveFavoriteAndPrecheck|实际节目表、测速、直播投屏与解码未验|
|14 web-live|mobile_live.go 复核 CanWatchWebLive，增加房间和平台页签、平台房间计数、名称或房间号筛选与刷新。TestPhoneLiveNavigation|第三方平台鉴权、FLV 等流格式仍受平台限制|
|15 watch-room、watch-room/screen|mobile_room.go、room_socket.go 分开创建、加入、公开房间，密码隔离，增加描述、长度校验和公开房间选择。保留房员控制限制。既有房间恢复、协议与手势测试通过|未联调内外部房间、双端同步、语音和屏幕共享。新增表单仅源码与编译检查|
|16 admin、sp、warning、under|phone_admin_sources.go、phone_site.go 接入站点外观、视频源、电视源、网络直播和分类管理。修改前再读配置并检查角色、变动和确认，背景支持多行，保留未编辑字段。TestPhoneAdminChanges 使用内存快照。原有特殊来源与站点警告测试保留|未验证真实管理写入。脚本、邮件、AI、Telegram 管理及数据迁移等高级分区未完全移植|

### 第五轮验证证据

- ego-browser 使用当前仓库真实 TSX、React 及 Tailwind 离线渲染 DoubanSelector、MultiLevelSelector、WeekdaySelector、VideoCard、EpisodeSelector 和 UserMenu。路由、登录、站点配置、封面和依赖网络的面板使用替身，禁止页面联网。模拟 Redis 管理员、8 条未读、开启离线下载与 TV。320×700、390×844 各测浅色和深色。仅比较组件，未对整页逐像素验收。
- 网页点击番剧、类型、治愈后得到 label=治愈。两宽触发器均为 48×20，下拉左上角分别为 (16,170)、(18,170)，尺寸 288×207、300×207。MyGo 同尺寸 TestPhoneComparison 下拉分别为 288×206、300×206，均在触发器底边 (16,139) 展开。两套夹具上方留白不同。地区返回不改选择，重置回 all。TestPhoneFilterEdge 在 320 宽的 y=619 触发，面板从 y=359 向上展开，滚动后选中澳大利亚。
- 同一长标题、8.5 分、112 集、2025 年和超长来源。网页三列夹具卡面约 86×128、114×171，原生按可用宽度三等分，单行截断。网页与原生第 103 集在 101–112 组，切网格后倒序第 112 集按钮均 48×40，回调原始索引 111。原生长名行高 44，宽 288、358。切到 51–100 后点第 100 集返回 99，定位可回当前组。500 集夹具定位第 449 集，外层滚动由修正前 292 变为 0。
- 网页用户菜单 224×406，点击设置进入本地设置。原生 320 宽实测菜单 (72,64) 224×432，显示 99+ 和模拟更新版本，登出可见。TestPhoneComparison、TestPhoneDisplayAndMenu 可设置 MYGO_PHONE_CAPTURE 到临时目录输出图像。播放锁定另测 700×320。Tester 使用空封面、模拟请求、临时存储和播放状态，未安装 APK、未连接设备、未提交真实数据。
- Go 1.27.5 最终 go test -p 1 -timeout 60s -json ./... 通过 179 项（含子测试），约 3.1 秒。go vet -p 1 ./... 约 1.7 秒，go build -p 1 -o NUL . 约 4.7 秒。官方 MyGo Android ARM64 Debug 构建约 98.8 秒，生成调试 APK、AAB，覆盖 Java 和 Kotlin 桥接。此后仅 Go 代码调整，最终以 NDK 29、API 26、CGO、c-shared 复编 ARM64 共享库约 6.9 秒，均通过。未签正式包或触发发版。

## 第六轮对照

从第五轮 f3e9d90 继续。基线 cce52cf 含 PR #8 和 #9。下表按第五轮最后一列区分已实现的行为、仍有差异的部分和外部验收。第五轮已有的同尺寸网页测量沿用上节，本轮新增功能比对仓库源码与 MyGo Tester。未更改网站和 Windows 端。

|编号|这次实现或沿用|仍有功能或呈现差异|仅缺外部验收|
|---|---|---|---|
|01 导航|沿用头像菜单、主题切换和分层返回。画中画退出还原原布局|设置分组采用原生子页|安全区、键盘、系统主题变化|
|02 首页|继续观看保留进度与更新提示。同步首页顺序时保留扩展模块和额外字段|奖牌、背景透明度、更新动画和加载主题仍有样式差异|远端海报与多站主题|
|03 分类|沿用锚定、边界避让、滚动与父子重置|本次范围为手机，未扩展平板布局|不同分页源和 640、768 以上宽度|
|04 搜索|沿用来源去重、集数统计、播放与长按快捷操作|长按使用原生动作表，预告片路径有别|远端海报和预告片|
|05 收藏|继续按来源和 ID 匹配进度，长按移除需确认|资料与短评分面板展示，保留批量操作|真实账号跨端变更|
|06 选集与播放|按分集标题选择列表或网格，保留原始集号。修正自然播完时下一集预准备被提前释放。接入快进步长、自动弹幕开关和弹幕数量限制|正则使用 Go 语法，弹幕自动匹配限唯一同名，屏蔽和矫正保存在本机|首帧、真实换源续播、拖动延迟、预准备命中率|
|07 播放器|接入系统画中画、ASS/SSA 样式和校时、HLS 独立画质选择及可关闭的 Android 13+ GPU 线条增强|未接入 Anime4K 模型超分。ASS 不渲染嵌入字体、矢量绘图、卡拉 OK 和逐字动画。在线 HLS 分片缓冲由系统播放器控制，分离音轨交给主清单|系统画中画关闭与展开、GPU 着色器、解码、截图、音轨和投屏|
|08 账号|修改密码成功后退出，增加确认登出全部设备，普通退出只撤销捕获的本站会话|读取站点前无远端背景，浏览器挑战保留外部流程|OIDC、验证码、扫码、跨设备登出|
|09 设置和通知|用户确认后读取并合并云副本，保留网页专用字段。可选的前台未读提醒只显示条数，点击回到通知页|未实现应用关闭后的推送。站点现有订阅采用 Web Push，未提供 Android 设备推送通道。云端 PUT 无条件版本写入，多端同时保存仍可能竞争|系统权限、站点推送、云存储及电视联动|
|10 来源|沿用源站搜索和分类。受权管理页只显示脚本摘要，启停和删除需确认|未开放脚本上传、编辑或执行。没有引入浏览器脚本环境|可信来源的实际目录与分页|
|11 AI|沿用欢迎语和会话聊天，增加服务配置。网页 AIChatPanel 也采用会话存储|模型工具调用的全过程展示未做等效验收|模型回复和服务连接|
|12 短剧|沿用竖滑、续播和相关推荐。启用下一集预准备时，仅在合适的 Wi-Fi、当前播放稳定且接近片尾时准备已加载列表中的下一集。支持关闭竖屏模式|只准备下一集，不同时保留前后两集。预准备限定安全直连，已有续播位置时走正常路径|广告流、真实网络、双解码器资源与切集耗时|
|13 直播|按开关保存直播记录，和点播记录分开。分组切换可自动测速，手动支持重测。顺序读取短媒体样本，离开时取消|测速限制样本在 128 KiB、最多两层清单，不代表长时带宽|节目表、真实测速、投屏和解码|
|14 网络直播|沿用平台、房间筛选、刷新和权限校验|第三方鉴权及系统解码器不支持的 FLV 等仍受限|平台可用性和真实流|
|15 观影室|保留房主控制与同步限制，观影室不开放系统画中画|共享屏幕和多端语音未做完整对照|内外部房间、双端同步、语音和共享|
|16 管理|HTTPS 站点按角色开放邮件、AI、Telegram 配置与脚本管理。保存前复核权限和配置变化，密钥不回显。加密迁移仅站长可用，导入需复核站点并确认覆盖|未提供脚本执行、实际试发和全部服务联调工具。迁移文件限制 128 MiB|系统文件选择器、真实备份兼容性、服务配置写入和恢复|

### 实现与验收证据

- cba272e 通过 phone_pip.go 管理会话归属。画中画期间释放常亮、暂停预准备，换源沿用当前会话。TestPhonePipOwnership、TestShortPreloadBudget 和既有预准备所有权测试均通过。
- 1bfedd2 与 504c43e 对照 api/local-settings-sync 的 PATCH 和 PUT。共享项涵盖首页、搜索、短剧竖屏、背景、剧集名、预准备、直播记录与测速、弹幕自动加载和数量、快进及拖动步长。TestPhoneSharedSettings、TestPhoneBackupPreservesMetadata 检查私有字段隔离、缺失副本拒写和扩展字段保留。TestPhoneStreamingChoices、TestPhoneStreamSniff 用模拟媒体验证相对地址、无扩展名清单、循环和错误页。
- 2bea049 的 TestPhoneIntegrationIsolation、TestPhoneMigrationBoundaries 使用模拟配置与内存传输。未导入或运行脚本，未发送邮件、Telegram 消息或模型请求，未读取或写入真实备份。
- 2d0b8f6 的 TestPhoneASS 覆盖重叠字幕、时间边界、颜色、对齐、换行和跳过绘图。TestPhoneSubtitleControls 在 320×700、390×844 的明暗主题检查长字幕边界、提前和延后 0.5 秒以及复位。仅用模拟播放器状态。
- Go 1.27.5 全量测试 189 项含子测试通过，命令总计 91.6 秒，测试包执行 0.95 秒。go vet 9.6 秒，本机构建 4.4 秒。ARM64 调试 APK 和 AAB 构建 116.8 秒，aapt 检查 dev.mygo.MyGoActivity 的 supportsPictureInPicture 为 true。最后的 Go 同步和测速调整另用 NDK 29 交叉构建 c-shared 通过，耗时 6.3 秒。调试包未包含最后这两项调整。
- MyGo beta.8 构建会重写清单。预览脚本与 Android 签名构建使用 android-transport.init.gradle，在生成的主 Activity 上声明画中画。直接运行 go tool mygo build 需同样加载该脚本。本次未启动真机、模拟器、签名构建或发布流程，未登录或修改真实数据。

## 第七轮对照

在 PR #10 的 d577d44 基础上继续。以下项目替代第六轮对应描述。网页以当前仓库源码为准，复用第五轮的离线测量，本轮新增交互用 MyGo Tester 和模拟接口验证。未启动新网页会话、设备或正式发布。

|编号|新增实现与证据|仍需注意|
|---|---|---|
|02 首页|b97ee6c。VideoCard.tsx、globals.css 按 8 和 6.5 分档，窄屏奖牌采用圆盘、双飘带、星和渐变。ContinueWatching 的新增集数配 28 宽圆标和两层动画。PageLayout 的共享背景按 45% 图片叠 50% 浅色或深色遮罩。server-config.loadingStyle 驱动播放和网络直播的经典、格阵、符阵加载状态|沿用原生文字与图形，未逐帧对比动画或远程背景。首页列表骨架和播放器加载主题是两处不同的网页实现|
|04 预告片|b97ee6c。首页即将上映单击提示上映日期差，两秒后收起。长按选预告片，按 id、type、title 和 year 请求 /api/tmdb/videos。依 TrailerPickerDialog 依次优先官方、Trailer 和较新日期。只接受 YouTube 的有效视频键，使用固定观看地址|普通搜索和直播卡片未增加此入口。Tester 仅捕获跳转地址，未打开真实浏览器或访问外站|
|05 详情与评论|b97ee6c。详情页和播放页的豆瓣资料下方直接展示评论，受有效豆瓣 ID 和 EnableComments 限制。按 DoubanComments.tsx 每批追加 20 条，下一页按已读条数起算。保留评分、时间、有用数、头像和失败重试|资料可展开，未联调远端资料或评论。测试使用模拟短评及长用户名|
|06 分集设置|3945442。屏蔽面板可复制或粘贴网页 moontv_episode_filter_config 的 JSON，保留规则开关、类型和反向模式。矫正面板可从 episodeTitleCorrections 选择当前同名记录，确认后只替换本机当前剧集。复制仅含本片名及已保存的矫正|db.client.ts 和 episode-title-correction.ts 都写浏览器本地存储，local-settings-sync.ts 白名单不含这两个键。手动交换需要原始 JSON，网页没有对应导入按钮。自动同步需网页和服务端增加键，并约定同名不同年份、账号范围和冲突处理。Go 不支持的正则拒绝整批替换|
|07 字幕与画质|ae44344。ASS/SSA 增加行内颜色、粗斜体、下划线、删除线、描边和样式复位。按卡拉 OK 时间分段切换主副色，跟随拖动与字幕偏移。单条最多 300 字、64 个覆盖标签组。TestPhoneASSRuns 检查前进、回退、结束与颜色边界|尚无矢量、嵌入字体、精确定位、逐像素扫色和复杂变换。完整渲染需选择原生 libass、字体整形与字体来源，并处理字幕纹理合成。仓内 artplayer-plugin-jassub 是网页依赖。lib/anime4k.ts 使用 anime4k-webgpu 模型和逐帧纹理，当前官方播放器未暴露该帧接口，完整超分需 Android GPU 推理管线、模型和解码输出接入。现有线条增强不改变分辨率|
|09 系统通知|c9c9a38。新增独立的后台未读提醒，默认关闭。Android JobScheduler 约 30 分钟检查一次，复用 /api/notifications，仅在后台且数量增加时通知。仅允许 HTTPS，禁止重定向，按地址和当前会话摘要核验 MyGo 系统密钥库，不复制令牌到任务参数。登出撤销，失效会话停止。点击后台通知打开应用|未在设备上实测。依赖通知权限、系统调度和有效加密登录，私有文件回退会话不启用。设备重启或令牌变化后需重新开启，不保证强制停止后送达。实时推送需额外决定设备推送通道及服务端协议，现有 /api/notifications/push 要求 Web Push 的 endpoint、p256dh 和 auth|
|10、16 脚本管理|c9c9a38。展示版本和说明，只允许管理员或站长修改已停用脚本的名称、说明。确认后复核权限与整条元数据。现有 save 接口要求完整记录，提交时重读原文、保持键和原文不变且仍为停用。界面不接收脚本正文|未接入代码编辑、导入、测试或运行。变更原文会改变站点执行行为，需先明确可信来源、审核与隔离策略。接口没有原子版本条件，并行保存仍有竞态|
|11 AI 工具|3945442。对照 AIChatPanel 的七种工具名和实际 SSE 事件，展示执行中、完成、失败和已中断。检索词、热榜、数据 ID 和网址主机名作为摘要，网址不显示凭据和查询串。结果可展开，消息按会话保留|同名并发工具事件缺少调用 ID，按开始顺序配对。未调用真实模型|

### 本轮检查

- TestPhoneUpcomingAndRatings 在 320×700、390×844 各跑明暗两种主题，检查长标题、奖牌边界、更新数、点击收起和长按。TestPhoneTrailerSelection 验证排序、地址限制和模拟跳转。TestPhoneCommentPage 在 320 宽覆盖三种加载样式与追加评论。TestToolChainStatus 覆盖 320 浅色、390 深色以及失败、完成和中断状态。
- TestEpisodeWebValues、TestBackgroundInboxBinding、TestDisabledScriptMetadata 使用合成数据验证规则往返、同名隔离、拒绝不支持的表达式、会话变更、地址绑定、脚本停用和冲突。没有读写真实剪贴板、账号、脚本或服务端数据。
- 197 项 Go 测试含子测试通过，耗时 2.2 秒。go vet 8.4 秒，本机构建 3.4 秒。ARM64 调试 APK 和 AAB 构建 212.9 秒。aapt 核验 POST_NOTIFICATIONS、MoonInboxJob、BIND_JOB_SERVICE 及画中画声明。调试包生成后补充的 Go 脚本资料与字幕逻辑采用最终 NDK 29 ARM64 c-shared 交叉编译验证，15.4 秒。未用调试包代替最终代码的运行验收。
- 01、03、08、12–15 继续沿用上轮核对结果。账号挑战、系统返回与键盘、真实短剧流、直播和观影室仍缺外部验证。第三方平台鉴权与 FLV 流依赖可用平台接口或额外解封装、解码能力，未更换官方播放器。

## 第八轮对照

客户端共享目录迁到 `apps/client`。正式 Android 工作流合入 main 后改用 `android-release.yml` 调用 `android-build.yml`，旧标签按原目录读取。迁移前后的包名、签名校验、版本文件内容、APK 名称、升级渠道和本地存储位置保留。已用隔离 Git 仓和模拟 GitHub 响应演练准备、重入、发布及校验，未创建线上发行。

- 06 分集设置按网页本地能力验收。屏蔽和标题矫正均保存在本机，已有手动 JSON 交换。浏览器的两个键未进入云同步白名单，跨端自动同步不列入网页已有功能。正则仍受 Go 语法约束。
- 07 网页 `app/play/page.tsx` 默认 ModeA，另有 B、C、AA、BB、CA。`lib/anime4k.ts` 使用 anime4k-webgpu 1.0.0。不同组合包含高光限制、VL 修复或柔化、降噪放大、降采样及 M 放大等阶段。安卓官方播放器没有 WebGPU 纹理入口。现已基于同一 MediaPlayer 接入 GLES 3.0 的 Anime4K CNN ×2 S、M，默认关闭。未复刻网页的六条完整组合管线，未将原有线条增强折算为模型能力。
- 07 网页 ASS/SSA 走 artplayer-plugin-jassub 和站点 CJK 字体，PGS 另走位图渲染。安卓通过 ass-kt 0.5.1 将完整本地脚本交给 libass，支持样式、定位、矢量、旋转、移动和卡拉 OK。使用设备字体，允许切回文字字幕。不同设备字形、嵌入字体、复杂脚本的性能和图层遮挡尚未实测。未增加 PGS 解码。
- [渲染来源、回退和离线复现](render/README.md) 包含固定权重版本、依赖校验、许可、合成字幕及 GLES 像素测试。

### 本轮检查

1. 本机 ANGLE / Intel Iris Xe，192×108 放大至 384×216。与合成原图比较，双线性 22.306 dB，S 26.309 dB，M 27.214 dB。S、M 分别有 26194、25268 个像素与双线性不同。复生成的着色器文件摘要一致。仅适用于该合成素材。
2. FFmpeg/libass 参考图在 600、1200、2000 ms 的矢量横向中心分别为 65.0、141.6、245.7 像素。旋转跨度、淡入和分段高亮断言通过。0 和 3100 ms 均为空，重新取样 1200 ms 像素摘要一致。未把参考图当作安卓截图。
3. Go 测试含子测试 199 项通过，66.4 秒。新增 TestPhoneRenderScript、TestPhoneRenderEvents 覆盖原始矢量、无效输入、过期事件和独立回退。go vet 7.4 秒，Windows amd64 构建 3.2 秒。前几轮 320/390 明暗对照不重复计入本轮。
4. 使用本机缓存及核对摘要的 Maven AAR 离线构建双架构调试 APK、AAB，136.8 秒。aapt 核对 com.moontvplus.phone、1.9.53 (65)、画中画和通知服务。两种产物的 arm64-v8a 和 x86_64 均包含 libass、libasskt、libc++_shared 和 libmygoapp。各自 14 个原生库的 ELF LOAD 段对齐均为 16384，APK 通过 zipalign -c -P 16 4。签名工作流加缺库和对齐检查，未执行正式签名、发版或设备验收。

## 第九轮对照

- 对照网页 play 和 live 页及锁定的 anime4k-webgpu 1.0.0，点播和直播共享本地模式、倍率，默认 A、2×，新播放默认关闭。六档、四倍率组合见 [原生处理链](render/README.md)。设备预算不足或过载时尝试轻量 S，仍不可用则恢复原画。
- 从 Kotlin 实际处理链导出 26 组配置，97×55 合成输入在本机 GLES 完成 24 组网页组合和 2 组轻量回归。每档倍率内各模式输出均不同，尺寸和主要阶段顺序通过检查。没有以本机结果推断手机帧率或 WebGPU 像素完全相等。
- 双架构调试 APK 和 AAB 构建 185 秒，go vet、8 项增量测试通过，含 320 深色与 390 浅色 Tester 直播菜单、偏好、返回、预准备与自动换源。未用设备、真实账号和线上直播流，温控、硬件解码切换和持续帧率仍待实测。
