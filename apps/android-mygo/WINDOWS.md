# MoonTVPlus MyGo · Windows

需要 Windows 10/11 x64 和 Microsoft Edge WebView2 Evergreen Runtime。双击 `MoonTVPlus.exe` 即可启动。程序资源包含在 EXE 内，移动 EXE 即可重新使用。站点设置保存在当前 Windows 用户的应用数据中。会话优先写入系统凭据库，令牌超长或凭据库不可用时沿用共享客户端的本地会话文件回退。登录密码仅用于请求。

在登录页输入 MoonTVPlus 站点的 HTTPS 根地址和账号密码。单密码站点可留空用户名。登录后从首页推荐、电影、剧集、动漫、综艺或搜索进入详情并选集。播放页提供播放／暂停、进度拖动、快进退、倍速、全屏和选集／换源。可从左栏打开收藏、观看历史，也可从首页的继续观看入口按站点记录续播。键盘可用 Tab 和 Enter 操作控件，Esc 可退出应用全屏。

## 从源码构建

在本目录使用 PowerShell，需 Go 1.27.3 或更新版本。

```powershell
go test ./...
.\build-windows.ps1
# Go 未加入 PATH 时传入绝对路径
.\build-windows.ps1 -Go 'C:\path\to\go.exe' -OutputDirectory 'C:\packages\MoonTVPlus'
```

默认输出为 `%LOCALAPPDATA%\MoonTVPlusBuilds\Windows-amd64\MoonTVPlus.exe`，同目录附带 `HLS.js-LICENSE.txt`。构建使用 `go build`、`windows/amd64`、`CGO_ENABLED=0`，直接使用模块固定的 MyGo beta.8，无需 Node、Android SDK 或 Windows SDK。Windows 产物是未签名的便携程序，WebView2 运行时由系统提供。

原生页面、站点 API、登录续期、收藏和记录由同一个 Go 模块维护。Android 继续从 `apps/android-mygo` 使用原有命令、正式配置、签名和官方播放器。Windows 通过 MyGo 嵌入 WebView2。播放页由 `embed` 和 MyGo 私有协议提供，运行版无需监听本地 HTTP 端口。Go 仅向嵌入页发送媒体地址和控制指令，并读取播放状态。MyGo 禁用了该页的 Go 方法调用和跨站导航。

## 媒体兼容

- MP4 由 WebView2 解码，优先用常见的 H.264/AAC。HLS 通过本地打包的 HLS.js 和 Media Source Extensions，以 WebView2 的实际解码能力为准。
- 媒体入口、播放清单、分片、密钥和跳转目标须为 HTTPS。跨域媒体服务须允许播放器请求的 Origin（`http://mygo.localhost` 或匿名请求可用的 `*`）。播放器独立于站点登录，仅访问媒体直链，不附加站点 Cookie、Authorization 或自定义 Referer。
- 依赖登录态的 VOD 代理、站点 App 去广告代理、依赖特定 Referer 的源、DRM 和外部字幕暂未适配。需要上述条件的源请在站点网页播放或换用可直连片源。视频内容由用户配置的站点提供。
- 本地依赖与已有网页锁定版本一致。HLS.js 1.7.4 取自 npm 的 `dist/hls.light.min.js`，附带上游许可。压缩包完整性与仓库 `pnpm-lock.yaml` 一致。嵌入 JS 的 SHA-256 为 `482cccb3a224554f64d8c2cf0d335dba4a3819bdb726afbfddfe15de4c277d82`。
