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
