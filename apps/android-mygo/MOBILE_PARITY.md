# 手机端对照

基线 125fe58。网页路径相对 src，原生路径相对本目录。排除 app/tv。下表是源码核对，未做设备、联网账号、同尺寸截图验收。后续批次按编号记录证据。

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

## 实施记录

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

## 验证证据

- 以 125fe582 为起点，工作树仅改 apps/android-mygo。版本及版本码保持 1.9.52 / 64，未发布。
- Go 1.27.5 的 go mod tidy -diff、go mod verify、go vet -p 1 ./... 和 Windows go build -p 1 -o NUL . 均通过。
- 首轮 go test -p 1 -timeout 45s -json ./... 通过 101 项（含子测试）。后续原生桥及交互增量测试 4 项通过。mobile_parity_test.go 包含注册与管理权限、390×844 聚合选源、菜单返回、二维码、脚本解析、短剧、片尾、弹幕、字幕、Telegram、AI 响应、观影室帧和自定义分类。测试用接口响应只在测试进程中使用。
- go tool mygo build -platform android/arm64 -debug 编译通过。最终构建 64 秒。aapt 确认 arm64-v8a、调试标记和 CAMERA 权限。DEX 包含 VideoPlayerPlugin、CameraPlugin、MoonAndroidPlugin、pickSubtitle 和 castSettings。相机权限使清单隐含了摄像头硬件特性，无摄像头的设备可能受分发过滤影响。
- 未运行正式签名、x86_64 构建、浏览器、模拟器或真实账号测试。Tester 验证交互状态，不验证实际视频合成、系统授权、手势细节或网页视觉一致性。仍需用同一站点、权限、数据和屏幕尺寸对照。
