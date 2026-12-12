# MoonTVPlus · 客户端预览版 首轮验收说明（ACCEPTANCE）

> 这是早期预览版的历史记录。当前共享模块位于 `apps/client`，Android 构建及发布以 [客户端说明](README.md) 为准，Windows 构建见 [Windows 说明](WINDOWS.md)。

适用范围：`apps/client` 的首轮预览候选（源码提交 `6f73cf3` + 本文件所在提交）。
本文是给负责人/质量审核工程师的验收口径，写清"这一轮承诺什么、不承诺什么、结论怎么记录"。

- 本轮**只写代码与文档**：未编译、未打包、未跑测试、未启动设备/模拟器/浏览器/服务、未安装工具链、未触发远端工作流。
- 本文所有运行结论一律以**审核侧构建 + 负责人实测**为准；本文件不对任何"能播/能登"下结论。
- 依赖与 `go.sum` 的生成方案见同目录 `DEPENDENCIES.md`；方案与契约见 `README.md`。

---

## 1. 首轮预览只支持 HTTPS（硬边界）

理由：预览版把会话（Bearer token / `auth` cookie）放在 HTTP 链路上没有意义；首轮也不打算为了局域网自测而放开明文。

### 1.1 站点地址

| 输入 | 结果 | 界面提示（逐字） |
| --- | --- | --- |
| `https://站点`、`https://站点/`、`https://站点:8443/`、`https://站点/base` | 接受，规整成 https 根地址（去掉末尾 `/`、查询串、片段） | — |
| 没写协议，如 `站点域名` | 按 `https://` 补全（唯一一处"补全"，不涉及改写显式协议） | — |
| `http://站点` 或 `HTTP://站点` | **拒绝**，不改写、不发请求 | 预览版只支持 HTTPS 站点：请把地址改成 https:// 开头，或先为站点启用 HTTPS。http:// 地址不会被自动改写，也不会发出任何请求。 |
| `ftp://…`、`javascript:…` 等其它 scheme | **拒绝**，不发请求 | 预览版只支持 HTTPS 站点：站点地址必须是 https:// 开头（当前填写的是其它协议）。 |
| 地址里写了账号（`https://someone@站点`） | **拒绝** | 站点地址不要带用户名或密码：请只填站点根地址，账号在下面的用户名/密码里填。 |
| 空 | 拒绝 | 请先填写站点地址 |
| 解析不出主机（如 `https://`） | 拒绝 | 站点地址无效：请填写完整域名，例如 https://tv.example.com |

实现与两道防线：

1. `normalizeSiteURL(raw)`（`urlcheck.go`）是唯一接受用户输入的入口；它在 UI 层（`main.go` 的 `signIn`）执行，返回错误时**不会**创建客户端、**不会**进入 `busy` 态、**不会**起 goroutine。
2. `apiClient.checkBase()`（`api.go`）在每次请求（含 `/api/auth/refresh`）拨号前复查 `base` 是否 `https://`；`newHTTPSClient()` 的 `CheckRedirect` 拒绝跟随到非 HTTPS 地址（防止"https 站点 302 到 http"把会话发到明文链路）。
3. 旧版本可能存过 `http://` 站点：启动时 `newApp` 会复核已保存地址，不通过则按"未配置"处理（显示登录表单，而不是显示"已保存登录会话"），并把原文回填到输入框，同时在首页显示上面那条提示。

### 1.2 播放直链 / 分片地址

| 输入（`SearchResult.episodes[]` 的一项） | 结果 | 界面提示（逐字） |
| --- | --- | --- |
| `https://cdn…/x.m3u8`（含 `?sign=…` 查询串） | 接受，交给播放器 | — |
| `http://cdn…/x.m3u8` | **拒绝**，不进播放器 | 预览版只支持 HTTPS 播放地址：该分集返回的是 http:// 直链，请站点启用 HTTPS 或改用 https 片源。首版不会尝试播放，也不会把地址降级成 http。 |
| 站内相对地址（`/vod/x.m3u8`、`x.m3u8`）、`rtmp://…` 等 | **拒绝** | 该分集的播放地址既不是 https:// 直链，也不是首版支持的格式（例如站内相对地址）。 |
| 空地址 | 拒绝 | 这一集没有播放地址 |

实现：`playbackURLProblem(raw)` / `isAllowedPlaybackURL(raw)`（`urlcheck.go`），在 `main.go` 的 `playBody` 中于创建播放器**之前**执行；被拒时页面上没有任何播放控件，也没有网络请求。

**未覆盖的边界（诚实登记）**：一旦 https 直链交给平台播放器（Android `MediaPlayer`），播放器内部的 HLS 分片请求由系统媒体栈发起。若站点在 m3u8 里写的是 `http://` 分片，首版**拦不住**——校验只作用于 m3u8 入口地址。验收时若遇到这种片源，按"失败：片源分片非 HTTPS"记录，不要记为客户端缺陷。

### 1.3 为什么不放开 cleartext

- 产品口径：首轮预览只对 HTTPS 站点与 HTTPS 直链负责；放开明文会让会话与播放地址裸奔，也让"哪些站能用"变得不可界定。
- 本仓库**不添加** `android:usesCleartextTraffic="true"`、`networkSecurityConfig` 或任何等价的明文豁免；`mygo.json` 里也没有这类字段（**须审核侧确认**：MyGo v1.0.0-beta.8 的 `mygo.json` `android` 段官方字段为 `identifier / minSdk / versionCode / permissions / keystore / keyAlias / appLinks / adaptiveIcon / splash / extractNativeLibs / abis / v1Signing`，不含明文开关——见 <https://mygo.run/docs/configuration.md#android>，2026-12-08 读取）。
- 因此**需要 CI / 审核侧确认一件事**：MyGo 生成的 Android 清单里 `android:usesCleartextTraffic` 的默认值到底是 `false`（Android 9+ 默认）还是 MyGo 自行打开。若 MyGo 默认允许明文，这是**构建侧既成事实**，需要记录并由审核侧决定是否在后继版本收紧；**本轮不由我们主动打开**，也不在 APK 构建时改清单。
- 连带影响：局域网自测的 `http://192.168.x.x:3000` 站点在预览版上会被客户端直接拒绝（即上面的提示），不是网络不通。

---

## 2. 首轮预览仅 android/amd64（MuMu 模拟器 ABI）

| 项 | 口径 |
| --- | --- |
| 目标平台 | **Android，仅 `amd64`**（MuMu 模拟器的 x86_64 ABI） |
| 构建命令 | `go tool mygo build -platform android/amd64`（官方 `building.md`：`mygo build -platform android/arm64` 这类单 ABI 写法，ABI 取 `arm64 / arm / amd64`） |
| 产物 | `dist/android/<slug>-<version>.apk`（路径以 beta.8 实际输出为准；`out` 在 `mygo.json` 里是 `build`，README 不预设具体目录） |
| 不要做的事 | 不要用 `-platform android`（含全部 ABI）的包去"证明 amd64 通过"；不要在 arm64 真机上跑首轮结论 |
| ARM64 / 真机 | **后排**，单独一轮；需要时先加 `mygo.json` 的 `android.abis` 或直接 `-platform android/arm64`，按新提交复审 |
| 记录要求 | 验收记录里写明 `adb shell getprop ro.product.cpu.abi` 的实际输出（MuMu 应为 `x86_64`，对应 Go 的 `amd64`） |

> 本轮**没有**在 `mygo.json` 里加 `"abis": ["amd64"]`：那会让 CLI 拒绝其它 ABI 的构建，属于未经构建验证的配置改动。要硬约束时再加，并作为独立提交复审。

---

## 3. 播放链路验收：HLS 与 MP4 分开记录（HLS 单独结论）

**两个用例都要做，结论分开写。MP4 通过不能替代 HLS 通过。**

| 行 | 用例 | 要证明什么 | 通过判据 | 结论（验收人填） |
| --- | --- | --- | --- | --- |
| **A** | **HTTPS MP4** 对照基线 | 播放器 + 界面 + `State()` 这条链路本身是通的（与 HLS 无关） | 一个已知可用的 `https://…/sample.mp4`：出画面与声音，播放/暂停可切换，`位置/时长`文本在走 | 通过 / 失败（贴 `State().Error` 原文） |
| **B** | **HLS**（站点 `episodes[]` 里的 `https://…/x.m3u8`） | 首轮真正的播放能力：HLS 能不能播 | 该集出画面与声音，位置/时长在走，暂停/播放可用；离开页面后无残留声音 | 通过 / 失败（**单独一行结论**） |
| C | HTTPS 直链负例：`http://` 直链 | HTTPS-only 生效且不发请求 | 界面出现 1.2 的提示文案，页面无播放控件；站点访问日志/抓包中该地址**无请求** | 通过 / 失败 |
| D | 站点地址负例：`http://站点` | 不发任何请求 | 出现 1.1 的提示文案，停在登录页；站点侧无请求 | 通过 / 失败 |

记录模板（每个用例一行，缺字段视为未记录）：

```
用例: A / B / C / D
结果: 通过 | 失败
片源: <站点/source/id/index>，直链 scheme 与容器（m3u8 / mp4），只写 scheme+域名，不抄签名参数
ABI : ro.product.cpu.abi = ...
网络: Wi-Fi / 移动网络 / 是否代理或 VPN
遇到失败: State().Error 原文 + logcat 关键 5 行（脱敏）+ 冻结提交 SHA
```

必须分开写的原因：`plugins/videoplayer` 在 Android 上走系统 `MediaPlayer`，MP4 走的是"文件/渐进式"解码路径，HLS 走的是"清单 + 分片"路径，两条路径的解码器与网络行为不同；MP4 通过只说明界面与播放器视图没写错，**不说明**该设备能解 HLS。反之 HLS 失败时，A 行仍可作为"不是界面写错"的定位证据。

---

## 4. 已知功能边界（本轮不改，只登记）

| 边界 | 现状 | 首轮验收怎么处理 |
| --- | --- | --- |
| **后台播放** | 不支持。没有前台服务、没有媒体会话、没有通知栏控制；离开播放页（路由不再以 `/play/` 开头）会 `Destroy()` 播放器 | 切到后台/锁屏后声音停止属**符合预期**，不计缺陷；不测"后台继续播" |
| **自动续播记录** | 只写不读。暂停时（位置 ≥ 5 秒且时长有效）写一次 `POST /api/playrecords`（`index` 1 基、`play_time` 秒、`save_time` 毫秒），但首版**没有"继续观看"入口**，也不会自动 `Seek` 到上次位置 | 验收只查"站点侧记录有没有更新"（README §9 第 10 条），不查"能不能续播" |
| 进度条拖动 / 字幕 / 弹幕 / 画质切换 | 不支持 | 不测 |
| 海报与封面图 | 不加载 | 不测 |
| `proxyMode` 源 | 不支持（直连 `episodes[]` 原始 m3u8，防盗链源可能 403） | 遇 403 记录为"代理模式未支持"，不计播放器缺陷 |
| 只支持一条路径 | 站点配置 → 登录 → 搜索 → 详情 → 播放 | 首页推荐/收藏/直播/短剧/多源换源不测 |

---

## 5. 验收必须记录的条件

1. **实际网络**：Wi-Fi / 移动网络，是否走代理、VPN、公司网关；是否启用 DNS 过滤（会影响 `proxy.golang.org` 与站点域名解析）。
2. **ABI 与设备**：`adb shell getprop ro.product.cpu.abi`（MuMu 应为 `x86_64`）、Android 版本、MuMu 版本；确认装的是 `amd64` 包。
3. **账号条件**：站点是数据库账号还是单密码模式；用的是**专门的预览测试账号**。
   - **不触碰未授权账号数据**：不登录他人账号、不导出/覆盖他人播放记录；需要看"播放记录是否更新"时，只查本次测试账号自己的记录。
4. **包与数据隔离**：预览包是 `com.moontvplus.mygo.preview`；**不要覆盖、不要清理、不要卸载**正式版 `com.moontvplus.phone`（同机可共存，`README` §1.4）。安装前先 `adb shell pm list packages | grep moontvplus` 记录现状；不要 `pm clear` 非预览包。
5. **构建身份**：记录 `go version`（应为 1.27.x 具体版本）、冻结提交 SHA（40 位）、`go tool mygo --version`、`go.sum` 的 `sha256`。
6. **一次跑完**：同一时刻只做一个重任务；启动的模拟器/adb 相关进程在结束后确认消失；失败就贴报错，不反复重跑。

---

## 6. 本轮未执行（免责与边界）

未编译、未打包、未跑 `go test`（用例已写，见 `urlcheck_test.go`）、未启动模拟器/设备/浏览器/服务、未安装 Go 或 mygo CLI、未生成 `go.sum`、未触发任何远端工作流、未推送主干。
因本机没有 Go 工具链，`go.sum` 的生成被阻塞——最小操作、完整命令与资源估算见 `DEPENDENCIES.md` 第 6 节。
