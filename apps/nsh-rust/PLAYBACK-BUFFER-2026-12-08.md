# 安卓「持续缓冲」：已缓冲范围、缓冲提示过期与预缓冲评估

分支 `Happier-X/android-nsh-parity`，基线 `8bc072f`。本轮只改
`apps/nsh-rust/src/playback.rs` 与这份文档：未动 `src/`（网页端）、未改
`nsh.json`、未改任何依赖版本、未碰主检出 `C:/code/MoonTVPlus`。
下文行号都是本轮头的行号；标注「改造前」的是 `8bc072f` 的行号。
**本轮没有编译、没有测试、没有实机**（负责人本轮明确要求只做只读追查与
轻量静态检查），所以凡是需要跑起来才能确认的点，见 §5.3 与 §10。

## 1. 谁在播、它报了什么

### 1.1 播放组件

- Rust 侧挂的是 NSH 的 `video` 元素：`playback.rs:954`
  `video(move || { … })`，源是本地代理的播放列表
  `http://127.0.0.1:{port}/a.m3u8?u=…&q=…`（`proxy.rs:104-106`），直链片源走
  `is_direct_file`（`playback.rs:955-958`）。
- 安卓后端把它实现成 `VideoBox`：`MediaPlayer` 画进 `TextureView`
  （`nsh-platform-android-0.7.2/java/com/longbridge/nsh/VideoBox.java:23-24`、
  `:98-154`）。HLS 由系统 `MediaPlayer` 自己解：
  `NshView.setMediaSource` 只是 `player.setDataSource(Uri.parse(uri))`
  （`NshView.java:1399-1404`）。**NSH 没有自己的 ExoPlayer 封装、没有自己的
  缓冲 layer、没有缓存层**，缓冲完全由系统播放器管。
- 应用没挂平台控制器：`playback.rs:961` `.controls(false)`，所以
  `VideoBox` 里的 `MediaController` 从来没建（`VideoBox.java:82-89`，
  `getBufferPercentage()` 那个写死的 0 也没人读）。

### 1.2 平台对外暴露的事件与数值（Android / nsh-core 0.7.2）

| 事件 | Java 出处 | 平台给的字段 | nsh-core 解析 | Rust 侧消费 |
| --- | --- | --- | --- | --- |
| 就绪 `LOAD` | `VideoBox.java:103-111` `setOnPreparedListener` | `duration`、`width`、`height` | `VideoInfo`（`nsh-core-0.7.2/src/element/events.rs:186-194`） | `on_load`（`playback.rs:982`） |
| 缓冲 `BUFFER` | `VideoBox.java:128-136` `MEDIA_INFO_BUFFERING_START/END` | 只有一个 `isBuffering: bool` | `events::buffering`（`events.rs:720-722`） | `on_buffer`（`playback.rs:967-980`） |
| 进度 `PROGRESS` | `VideoBox.java:185-193`，每 250ms 一次 | `currentTime`、`duration` | `VideoProgress { current_time, duration }`（`events.rs:196-202`） | `on_progress`（`playback.rs:1008`） |
| 结束 `END` | `VideoBox.java:117-127` `setOnCompletionListener` | 无 | — | `on_end`（`playback.rs:1163`） |
| 错误 `ERROR` | `VideoBox.java:137-143` `setOnErrorListener` | `message` | `events::message` | `on_error`（`playback.rs:1191`） |

**没有的维度**（这是本轮的核心事实）：

- 没有「已缓冲到第几秒」，也没有「缓冲百分比」。
  `VideoBox.getBufferPercentage()` 直接 `return 0;`
  （`VideoBox.java:386-389`），`MediaPlayer.setOnBufferingUpdateListener`
  从未注册（全文件 grep 无此调用），`progress()` 只发
  `getCurrentPosition()`（`VideoBox.java:185-193`）。
- `BUFFER` 事件只有开始/结束，不带位置，也不保证成对到达。
- `video` 元素可配置的 props 只有 `source/paused/muted/volume/rate/repeat/
  controls/progress_interval/audio_session`（`nsh-core-0.7.2/src/element/host.rs:1819-1870`），
  没有任何缓冲长度、起播阈值、预读参数。

### 1.3 Rust 桥接：进来的是什么、丢了什么

进 `playback.rs` 的只有：`position`、`duration`、`loaded`、
`buffering_attempt`（`Some(代次)`）、`playing_attempt`、`last_valid_position`、
`error`、`media_failed`。**从平台到 UI 的整条链路上根本没有 buffered 这个维度**
——不是「取了 position/duration 而漏了 buffered」，而是平台侧就不存在这个值，
nsh-core 的 payload 也没有（`events.rs:196-202` 只有两个字段）。

改造前 `on_buffer` 只做了一件事（`8bc072f:playback.rs:939-946`）：
按 `isBuffering` 直接把 `buffering_attempt` 置成当前代次或 `None`。
这是一个「只有开始信号、没有位置、结束信号可能不到」的状态——§6.1 就是它
带来的问题。

## 2. UI：底部进度条画的是什么

- 轨道在 `playback.rs:1641-1669`：底轨 `rgba(0xFFFFFF3D)`（24% 白）+
  播放进度 `BRAND` 品牌色 + 白色圆点（`playback.rs:1664-1669`）+ 透明手势层
  （`:1607-1630`）。宽度来自 `bar_width`（`:1642` 的 `on_layout`），比例一律
  `ratio(position, duration)`（`fn ratio` 在 `playback.rs:2418-2420`）。
- 改造前**没有任何表示「已缓冲范围」的层次**，也没有这个数据源（§1.2）。
  所以用户看到的「进度条没有已缓冲进度」不是画错了，是这条链路上没有这个值。
- 本轮加了第三层（夹在底轨与播放进度之间，`playback.rs:1645-1660`）：
  条件 `buffered_ratio(buffered_end, position, duration).is_some()`，
  颜色 `rgba(0xFFFFFF8C)`（55% 白，比底轨亮、比品牌色淡），
  宽度与播放进度同源（`bar_width`）。数据源 `buffered_end` 见 §6.6。

## 3. HLS 代理参不参与进度/缓冲判断

不参与。`proxy.rs` 只做两件事：把上游 playlist 改写成指向
`http://127.0.0.1:{port}` 的本地播放列表（`handle`，`proxy.rs:278-410`），
以及把段读进来再写出去（`fetch`，`:559-596`）。它不知道播放位置，也不上报
任何东西给 UI。它的超时与重试情况：

- `fetch` 每次请求 `timeout(10s)`（`proxy.rs:565`），失败回 502/504；
  **没有重试**。
- 站点内段转发 `relay_site_segment_range` 用 `timeout_connect(8s)` /
  `timeout_read(10s)`（`proxy.rs:432-433`），同样不重试。
- 每个段都要「本机再转一次」：整段读进内存再写（`fetch` 的 `read_to_end`），
  比直连多一跳。
- 每次拿 `/a.m3u8` 都重新向上游取一遍 playlist（`proxy.rs:368-406`），
  主列表还要再取一次变体列表。上游慢时这会顶住起播/换画质，20 秒还没
  `LOAD` 就报「播放线路响应超时」（`playback.rs:939`）。

**代理不制造「缓冲百分比」，也不会重试出一个假的缓冲态**；它能造成的现象是
「更慢的段」和「更慢的起播」，那会更频繁地触发系统播放器自己的缓冲。

另外一条与「持续缓冲」直接相关、但属于**码率策略**的代码事实：
`default_variant` 取的是**最高**分辨率的变体（`proxy.rs:274-276`，
`max_by_key(height)`），而 `/a.m3u8` 只把选中的那一条变体列表改写回去
（`proxy.rs:381-400`）。也就是说 MediaPlayer 拿到的是一条**单码率**列表，
所谓「自动 / Auto」并没有自适应码率，弱网只能靠系统缓冲硬撑。
这是代码事实，**不是**对用户那一次卡顿的根因认定（真卡的根因需要 §5.3 的
实机证据）。本轮**没有改**这个默认值——它是画质策略，见 §7.3 的取舍。

## 4. 三种可能，以及哪些必须靠实机

| 可能 | 代码依据 | 本轮结论 |
| --- | --- | --- |
| ① 真的播不动（网络/上游/解码） | 平台只有 `BUFFERING_START/END`（`VideoBox.java:128-136`），时钟不推进；没有任何缓冲位置可看 | **无法用代码断定**。已修的只是「即使真卡也别让旧提示盖住已经恢复的画面」；真卡的根因要实机（§5.3） |
| ② 状态/提示过期（画面在播，提示没撤） | 改造前 `buffering_attempt` 只在 `BUFFER` 的「结束」时清（`8bc072f:playback.rs:939-946`），而结束信号不保证到；居中提示的显示条件里它是一票否决（`playback.rs:1244-1246`） | **已定位，已修**（§6.1-6.5） |
| ③ 缓冲值没传到 UI（永远 0） | §1.2：平台没有这个值，nsh-core 没有这个字段，UI 没有这一层 | **已确认**；按要求「保持未知」，只把层与接线点准备好（§6.6） |

### 4.1 必须实机取证、本轮不能声称的点

1. 那一次「持续缓冲」到底是 ① 还是 ②：要 `adb logcat` 里
   `MediaPlayer`/`NuPlayer` 的 `MEDIA_INFO_BUFFERING_START/END` 时序，配合
   进度条是否还在走。
2. `BUFFERING_END` 到底有没有丢：Logcat + 画面是否继续，才能确认 ② 的触发
   频率（修复是按「不保证到」设计的，不会因为 END 到得早而变差）。
3. 弱网下真卡的时长分布、段请求的失败率（代理日志 `HLS playlist request
   failed` / 502/504 是否出现）。
4. 起播时间（点开到第一帧）在正常网络/弱网下各是多少秒。
5. 默认取最高码率这条策略对弱网卡顿的实际贡献（§3 末）。
6. 缓冲提示撤掉的 1.0 秒阈值（`STALL_RESUME_STEP`）在真机上的手感：
   会不会出现「卡了但提示只闪一下」或「提示多挂 1 秒」。

## 5. 本轮究竟改了什么

只动状态，不碰播放器、不碰代理、不碰码率策略。

### 5.1 缓冲提示的生命周期（② 的修复）

新增 `BufferStall`（`playback.rs:2454-2491`），把「居中『正在缓冲…』」从
「一次布尔置位」改成**绑一条媒体会话、由播放时钟自己撤**：

- `start(代次)`（`:2465-2467`）：新会话开始，一律清空。挂在
  `playback.rs:924-930` 每个 `video` 元素的构建里，所以**切集、换源、
  换画质、重试**都走这条（它们都是把 `restart_attempt` 加一、重建元素，
  `playback.rs:252`、`:435`、`:682`、`:1522`、`:1801`）。
- `mark(代次, isBuffering, 位置)`（`:2471-2480`）：`BUFFER` 的开始记下
  「开始等数据时的播放位置」，结束直接清；旧代次迟到的缓冲事件不参与。
  接线在 `playback.rs:967-980`。
- `observe(代次, 当前播放位置)`（`:2482-2488`）：**时钟比卡住点多走了 1 秒**
  （`STALL_RESUME_STEP`，`:2439`；平台 250ms 一次 = 四个采样点）就判定
  「这一轮等数据结束了」，撤掉提示。接线在 `playback.rs:1085-1091`。
  卡住时进度事件照旧按 250ms 到来、位置不变（`VideoBox.java:185-193` 只
  看 `prepared && !paused`），所以真卡的提示**照旧挂着**——这个修复不会
  把真卡伪装成正常。
- `seek()`（`:2490`）：定位/播完，卡住点作废。接线两处：定位
  `playback.rs:277-284`（`seek_target` 一有值就清，覆盖进度条拖动、手势拖动、
  快进 90 秒、续播定位、投屏定位、画质切换的全部入口），播完
  `playback.rs:1174-1176`。

### 5.2 清空旧缓冲值与旧提示

- 会话开始：`playback.rs:924-930` 同时清 `buffering_attempt` 与
  `buffered_end`。
- 定位：`playback.rs:280-283` 同样清两条。

这两条就是需求里「切集、换源、跳转时不要沿用上一集/上一段的缓冲比例」，
而且是**只用一个入口**（代次重建 / `seek_target` 变化），不是每个按钮各写一遍。

### 5.3 已缓冲范围：保持「未知」，只把层和接线点准备好

- `buffered_end: Signal<Option<f64>>`（`playback.rs:117`，注释里写清为什么
  手机上恒为 `None`）。
- `buffered_ratio`（`playback.rs:2427-2435`）：只有平台报出「已缓冲到第几秒」
  才算数；`None` → 不画。报告值落在播放位置之后才算数、超过总长按总长截断、
  `NaN`/总长未知一律当未知。
- UI 层：`playback.rs:1643-1661`。
- **明确没做**：没有用代理转发过的字节数、段数、下载速度去反推缓冲时间；
  没有用 `position` 加一个经验值假装缓冲。需求里这两条都是禁止项，而且
  MediaPlayer 的缓冲上限由系统决定，转发过的字节不等于播放器手里还在的
  字节，反推出来的一定是假数。

### 5.4 单测（本轮未执行，见 §8）

`playback.rs:2810-2876` 四个新用例，纯状态机 + 纯函数，不依赖平台：
缓冲提示会自己撤、旧代次不能污染新代次、定位作废旧卡住点、缓冲层只由
报告值驱动。

## 6. 预缓冲：有没有正式支持

**没有，本轮没有实现预缓冲**，也没有硬造。依据：

1. 安卓后端是 `MediaPlayer`（§1.1）。`MediaPlayer` 的公开 API 没有
   「向前缓冲多少秒」这种参数（`setBufferSizeInBytes` 之类的不是
   `MediaPlayer` 的公开接口）；`VideoBox` 也没有注册任何与缓冲长度相关的
   监听或属性，`configure()` 的参数表里没有一丝缓冲相关项
   （`VideoBox.java:54-96`）。
2. nsh-core 0.7.2 的 `video` 元素没有缓冲相关 prop（§1.2 末）。
3. 需求给的三条前置条件里，「有正式支持」这一条就已经不成立；「限定内存
   上限、限定流量、随切集/换源取消」更无从谈起（现在的缓冲完全在系统
   播放器里，应用无法观测也无法取消）。

### 6.1 如果要做，需要 NSH 侧先提供的能力（最小清单）

1. `progress`（或新的 `buffer` 事件）里带**已缓冲到的秒数**。安卓侧实现
   方式二选一：`MediaPlayer.setOnBufferingUpdateListener`（给百分比，
   需要乘时长，且对 HLS 常常是 0/100，可靠性有限）；或换 ExoPlayer，
   用 `Player.Listener.onEvents` + `player.getBufferedPosition()`。
2. `video` 元素再加三个可选参数：`min_buffer_ms`（起播前至少缓冲）、
   `max_buffer_ms`（向前缓冲上限）、`back_buffer_ms`（回看保留），
   并且**每次换源重建播放器时重新应用**（ExoPlayer 是
   `DefaultLoadControl`/`DefaultAllocator`）。三者都能表达「内存上限 + 流量
   上限」，取消靠现有的「换源就重建播放器」。
3. 语义上还得能区分「起播缓冲」和「卡顿重缓」，否则 UI 没法判断要不要
   显示提示。

在拿到 1 之前，UI 侧已经准备好（§5.3）：接线只需要把秒数写进
`buffered_end`，进度条会自己长出缓冲层，不需要再改画法。

### 6.2 本轮没动、但可以给负责人拍板的两个杠杆（都不是预缓冲）

- **默认码率**：`proxy.rs:274-276` 现在取最高变体（§3 末）。若接受画质换
  流畅，可以改成「默认 ≤ 720p，画质面板仍可手动选到最高」，这是一行策略
  改动、不新增流量，但它改变所有人的默认画质，属产品决定，**本轮未改**。
- **加载超时/重试参数**：目前只有一条 20 秒的「新片源响应超时」
  （`playback.rs:939`）、`PAGE_TIMEOUT`（续播记录），代理侧无重试
  （§3）。这些是「失败多久算失败」，与「提前缓冲」不是一回事，本轮未动。

## 7. 本轮实际做了哪些静态检查

- 读了：`apps/nsh-rust/src/playback.rs`、`proxy.rs`（全文关键段）、
  `detail.rs` 的换源入口、`nsh-core-0.7.2` 的
  `element/{host.rs,events.rs}`、`nsh-platform-android-0.7.2` 的
  `java/com/longbridge/nsh/{VideoBox.java,NshView.java}`。
- `git status` / `git log` / `git diff` / `git diff --check`（无空白错误）。
- 纯文本 `grep`，限定在 `apps/nsh-rust` 与 `~/.cargo/registry` 的具体
  包目录内，排除 `target/`、`.git/`、`node_modules/`。
- 代码写完后主动没跑任何编译；经负责人单独批准，随后**跑了一次**
  `CARGO_BUILD_JOBS=1 nsh check`（复用 `target/`，同一时刻只这一个重任务）：

  ```
  $ CARGO_BUILD_JOBS=1 nsh check
  ✓ checked nsh-app-moontvplus-rust (20.0s, 4 warnings: -v shows them)
  ✓ built the Rust crate nsh-app-moontvplus-rust (47.6s, 2 warnings: -v shows them)
  warn moontvplus-rust/native exports one item without a doc comment, which TSX sees in its declarations: App
  ```

  通过（exit 0）。警告条数与基线（`8bc072f`）一致：4 条（其中 2 条是既有的
  `proxy.rs` dead-code：`STORE`、`reset_image_stats`——本轮用 grep 确认这两个
  名字在 `playback.rs` 之外仍然只出现在 `proxy.rs` 的定义处；另外 2 条是 nsh
  自身的既有提示）与 built 行 2 条，另加上面那条 TSX 声明提示，与
  `PLAYBACK-ERROR-2026-12-08.md:137-142` 记录的基线逐行同形。**`nsh check`
  不带 `-v` 不列出警告原文**，所以「就是这两条」是按基线与 grep 推断，不是
  本轮逐条读到的。
- **仍然没做**：`cargo test` / `nsh test` / `nsh package` / 浏览器 / 模拟器 /
  实机。因此本轮新增的四个单测**仍然没有被执行**，缓冲提示的 1.0 秒阈值、
  平台在 HLS 上是否真的发 `BUFFER` 事件，都还是未实测状态（§4.1/§9）。
- 没有启动任何常驻进程，没有留下临时目录，没有后台服务（§11）。

## 8. 给负责人的人工测试清单

前置：`nsh run --target android`（或安装包），准备一条正常网络、一条弱网
（限速/弱信号）各跑一遍。**注意预期**：本轮所有设备上的缓冲层都还不会
出现（平台不给值），这一项的验收是「不出现假进度」，不是「出现灰条」。

1. **正常网络**：点开一集 → 起播时间与改前相当（不应更慢，本轮没碰播放
   器参数）→ 播放时进度条只有品牌色一层 + 白点，**没有**第三层。
2. **起播提示**：刚点开时能看到「正在加载片源…/正在加载视频…」；第一帧
   出来后提示消失。
3. **弱网真卡**：限速到会卡的档位，卡住期间正中「正在缓冲…」应该出现；
   数据到了之后**它应该自己消失**（这是本轮修的点），1 秒内撤掉。
   若出现「画面已在播、提示还挂着超过 2 秒」，说明 §6.1 的阈值或
   `BUFFER` 时序判断还不够，请记录并回报。
4. **缓冲层与播放层可区分**：本轮设备上缓冲层不出现（预期）。若由其它
   平台/后续 NSH 版本提供了缓冲值，应看到「底轨→浅灰（缓冲）→品牌色
   （已播）→白点」三段，浅灰那段总在品牌色右边。
5. **切集**：上一集若正在「正在缓冲…」，切下一集后提示必须消失、不能带
   过来；新一集起播前是「正在加载视频…」。
6. **换源**：手动换源、以及失败后的自动换源各一次；换源成败都不允许把
   上一段的缓冲提示/缓冲层留到新源上。
7. **拖动 seek**：进度条上拖动、画面上横向拖动各一次；松开后提示回到
   「正在加载视频…」并正常继续；**不允许**出现「拖动后进度条卡住不走」或
   「拖动后提示一直缓冲」。
8. **画质切换**：横屏打开画质面板切换 720p/1080p；切完应从当前进度继续，
   提示从「正在加载视频…」到正常播放，不残留缓冲提示。
9. **暂停/恢复**：暂停再恢复，缓冲提示不该被暂停吞掉后一直挂着。
10. **退出**：片尾退出、播放中退出各一次，播放记录写入正常（本轮没碰保存
    路径，属回归确认）。

## 9. 不确定项与复审重点

1. **`STALL_RESUME_STEP = 1.0` 秒是拍的**（依据是平台 250ms 的上报节奏）。
   真机上「1 秒不推进」是否等价于「还在缓冲」需要用 §8.3 验证。太大会让
   提示多挂一会儿（无害），太小会把慢但也还在走的播放误判成已恢复。
2. **`BUFFER` 开始事件里记的「卡住点」是最后一次进度上报的位置**，比真实
   卡住点晚至多 250ms；所以撤掉需要的时间可能比 1 秒略长。不影响正确性。
3. **代理多一跳 + 默认最高码率**（§3）是本轮唯一发现、但**没有修**的直接
   影响流畅度的因素。它不在「状态缺陷」范围内，需要负责人决定是否单独立项。
4. **预缓冲必须由 NSH 侧提供**（§6.1）。在拿到 buffered 秒数之前，任何
   「进度条显示已缓冲」的实现都只能是假的，本轮按需求明确拒绝。
5. 本轮改动**已过一次 `nsh check`**（§7，exit 0，警告数与基线一致），所以
   借用/闭包 `Fn` 性、`when()` 的类型推断、新增 `BufferStall` 的告警面都已
   收口；但**新增的四个单测没有执行**（`cargo test` 未获批准），它们只被
   `cargo check` 编译过——逻辑是否如注释所述仍是推断，要靠执行一次测试或
   实机确认。
6. 安卓 `MediaPlayer` 在 HLS 上是否也会发 `MEDIA_INFO_BUFFERING_START`——
   代码里注册了监听，但是否真的会在 HLS 卡顿时触发，只有实机 logcat 能证明。
   如果它在 HLS 下根本不触发，本轮修的是一个「未来的坑」，用户那次的
   「持续缓冲」就纯属 ①（真卡），需要按 §3/§6 处理。

## 10. 收尾自检

- 本轮启动的常驻进程：无。
- 本轮创建/遗留的临时目录、临时 profile、缓存目录：无。
- 本轮遗留的后台服务：无（代理是应用内线程，属应用运行时，本轮从未启动
  应用）。
- 本轮只跑过一次 `nsh check`（前台、带超时、同一时刻唯一的重任务），它自己
  在结束时退出，没有留下后台进程；构建产物只落在既有 `target/` 里（属复用，
  未另建目录）。
- 检查输出临时文件 `/tmp/nsh-check-1.log` 用完已删除。
