# 播放已恢复但仍显示「播放中断 media error 1 (-1004)」

分支 `Happier-X/android-nsh-parity`，修复前头 `27b6bb4`，代码修复提交
`c075de9`；本报告是它上面的一次纯文档提交，分支头以 `git rev-parse HEAD` 为准。
只改 `apps/nsh-rust/src/{playback.rs,detail.rs}`；未动 `src/`、未改接口契约、未改
`nsh.json`（仍 1.9.42 / build 52）、未碰主检出 `C:/code/MoonTVPlus`。

## 1. 用户现象与它对应的事件时序

安卓横屏第 19 集，28:05 / 46:35，画面在播、按钮显示「暂停」，正中仍有
「播放中断：media error 1 (-1004)，没有其他包含本集的可用片源」；右上角另有
「弹幕搜索 HTTP 500 · 上游 HTTP 503」（与本问题无耦合，见 §5）。

修复前的完整时序（行号均为 `27b6bb4`）：

1. 自动/手动换上去试的那条片源（trial）报 media error。
   `on_error`（playback.rs:1104-1126）置 `media_failed`（:1113），然后调用
   `detail::Controller::reject_source`（detail.rs:924）。
2. `reject_source` 把 selection 换回原片源，并把报告写进 `source_notice`：
   `"{reason}，已恢复原片源"`（detail.rs:929）。自动换源已无其他候选时，
   `fail_source`（detail.rs:921）经 `fallback` 的终态（detail.rs:994
   「没有其他包含本集的可用片源」）把逗号拼进同一条提示——
   这正是用户看到的那一行（连字符全文一致）。
3. 原会话（source+id 没变）继续播到 28:05，这一条会话从头到尾没有失败，
   失败的只有被换掉的那一条。
4. `source_notice` 只在换源流程里被清（detail.rs:828 `cancel_source`、
   :855 `prepare_source` 开始、:1000 查找备用片源开始），**与播放状态无关**；
   全仓库没有任何一处「播起来之后撤掉它」——所以过期的中断牌永久驻留
   （渲染在 playback.rs:1547）。
5. 另一条表面 `error` 的同类问题：它只由 `on_load`（playback.rs:930-937，
   准备就绪）或「定位确认」（:983）清。前者是「能播」不是「在播」；后者是
   「跳到了哪儿」不是「在播」。同一会话真的恢复播放时没有任何清牌路径，
   所以 `error` 里的 media error 也会一直挂着（`Err(fallback)` 分支写在
   playback.rs:1126，文案带全角括号；用户看到的是逗号版，即 `source_notice`）。

**谁写的错误态**：`on_error`（playback.rs:1104-1126，写 `error`/`notice`）、
`reject_source`/`fail_source`/`fallback`（detail.rs:921/929/1018/1020/1025，写
`source_notice`）、20 秒加载超时（playback.rs:900-910，写 `error`）。
**谁本该清**：新会话真正恢复播放时；**为什么没清**：清牌条件全都绑在
「准备就绪 / 定位成功 / 换源流程开始」上，没有一条绑在「这条会话是否还在播」。
另外 `media_failed` 是单个 bool，`source_notice` 没有任何会话概念，旧会话的
报告无法归属，也就无法随会话结束而退场。

## 2. 修复（按验收项）

### 2.1 新增判据 `PlaybackRecovery`（唯一清牌依据）

`playback.rs:2394` 起的纯状态机，页面里只有一个实例（`playback.rs:178`）。
它只认一种证据：**同一媒体会话（`restart_attempt` 代次）内、多个采样点上
播放位置单调推进且间隔合理**（`RECOVERY_STEPS = 2` 次连续推进，采样间隔
0.005–5 秒，单步 ≥0.15 秒且不超过 `4 × 间隔 + 1` 秒）。满足时才返回
「这条会话真的在播」，并只返回一次（同一条提示只撤一次）。

框架语义核对（这是「为什么它代表真的在播」）：

- `on_progress` 的载荷是播放器自己的播放时钟：Android
  `VideoBox.progress()` 每 `progressInterval`（默认 250ms）把
  `MediaPlayer.getCurrentPosition()` 作为 `currentTime` 上报
  （`nsh-platform-android-0.7.2/java/com/longbridge/nsh/VideoBox.java:185`；
  默认间隔 `nsh-core-0.7.2/src/mount.rs:185`；类型
  `nsh-core-0.7.2/src/element/events.rs:197`，事件入口
  `nsh-core-0.7.2/src/element/host.rs:1882`）。
- 它**只在 prepared 且未暂停时**上报（同文件 :187 直接 `return`）：暂停不推进，
  缓冲卡住时位置不动，所以暂停/缓冲都无法凑出「连续推进」。
- `LOAD` 来自 `setOnPreparedListener`（同文件 :102），`BUFFER` 来自
  `MEDIA_INFO_BUFFERING_START/END`（同文件 :128）：都只是「能播 / 在等数据」。
- 单次 seek 是一条大跳变（步长远超 `4 × 间隔 + 1`），被当成「换了位置」，
  重新起算，不算证据。

### 2.2 清牌只发生在证据成立时

`on_progress`（`playback.rs:1000-1013`）：证据成立 →

- `media_failed = false`（同时放开被失败闸门挡住的进度）；
- `error` 若以这条失败的文案开头 → 清空（`text` / `text（reason）` 两种写法都覆盖）；
- `notice`（「{text}，正在尝试「X」」）同样按前缀清空；
- 调用新增的 `detail::Controller::retire_source_notice`
  （`detail.rs:941`）撤掉换源报告（「…，已恢复原片源」/
  「…，没有其他包含本集的可用片源」）。

`on_load`（`playback.rs:944-960`）不再清任何中断提示，只把 `media_failed`
放回 false（「进度可信」的闸门），注释写明准备就绪 ≠ 在播。
定位确认（`playback.rs:1026-1031`）不再无条件清 `error`：屏幕上是媒体失败
文案时保留，其它提示（定位超时、读记录失败）照旧在这里撤。

### 2.3 会话代次

- `on_error` 记录失败代次：`session_failed(generation, text)`
  （`playback.rs:1161`），旧代次回调除了原有 `valid()`（元素代次相等）之外
  再被 `PlaybackRecovery::failed` 挡一次（`playback.rs:2414`），返回 false 时
  直接 return，不动 `media_failed`、不换源、不置错。
- `PlaybackRecovery::observe`（`playback.rs:2438`）也丢弃代次更旧的进度采样，
  旧会话迟到的进度既不能给新会话凑证据，也不能把新会话的证据打断。

### 2.4 换源/换集/重试

- selection 变化（换源）时 `playback.rs:251` 新增 `media_failed = false`
  （错误文案原本就在这里清空），新会话不继承上一条会话的失败。
- 换集 `switch_episode` 与「重试播放」原本就清 `error`/`media_failed` 并 +1 代次，
  行为不变；`PlaybackRecovery` 按代次自动重新起算。
- 失败记录刻意**不**在新会话开始时丢弃：旧会话的换源报告正是靠它在新会话
  真的播起来时退场（否则 `source_notice` 又会永久驻留）。

### 2.5 暂停 / 真实失败

- 暂停、以及续播定位尚未落定（`target` 挂着或 `restore_pending`）的采样，
  一律不作为证据（`clock_settled`，`playback.rs:999`），并清掉锚点，
  避免把暂停前后的两点连成「在播」。
- 真正仍在失败的会话拿不到证据：提示与终态文案（「没有其他包含本集的可用片源」）
  原样保留，文案一字未改。

## 3. 回归（不需要真机）

`apps/nsh-rust/src/playback.rs` 的 `mod tests` 新增 8 个用例：

| 用例 | 覆盖 |
| --- | --- |
| `a_same_source_retry_that_really_plays_retires_the_media_error` | 同源重试后有播放进度 → 撤牌 |
| `a_source_switch_clears_the_banner_only_once_its_own_session_plays` | 手动/自动换源：新会话自己播起来才撤 |
| `a_late_error_from_an_old_session_never_reinstates_the_banner` | 旧会话迟到的 media error 不得置错（已在播 / 还没攒够证据两种时序） |
| `a_session_that_stays_broken_keeps_the_terminal_banner` | 无可用片源、持续失败 → 终态文案保留 |
| `a_paused_session_never_counts_as_recovery` | 反例：暂停不推进、暂停中拖进度条都不是证据；恢复播放后才撤 |
| `a_seek_that_does_not_play_on_is_not_recovery` | 反例：单次 seek 成功但随后卡住 → 保留 |
| `playable_and_buffer_events_alone_never_clear_the_banner` | 反例：仅「可播放」时刻/单条采样不清 |
| `advances_are_counted_within_one_session_only` | 跨会话不累计，旧代次采样不参与 |

真实输出：

```
$ CARGO_BUILD_JOBS=1 cargo test --offline
...
test result: ok. 28 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 3.24s
```

```
$ CARGO_BUILD_JOBS=1 nsh check
✓ checked nsh-app-moontvplus-rust (11.9s, 4 warnings: -v shows them)
✓ built the Rust crate nsh-app-moontvplus-rust (25.3s, 2 warnings: -v shows them)
warn moontvplus-rust/native exports one item without a doc comment, which TSX sees in its declarations: App
```

两条 warning 都是既有的 `proxy.rs` dead code（`STORE`、`reset_image_stats`），
与本次改动无关（改动前后一致）。

## 4. 人工复现场景

**A. 报告的那一幕（换源失败后原会话继续播）**

1. 横屏播放《小城良方》第 19 集，等到「播放中断：media error 1 (-1004)」出现并
   伴随一次自动换源尝试（或直接在「换源」面板里选一条会失败的源）。
2. 换源失败后回到原片源，画面继续播（进度条继续走，按钮显示「暂停」）。
3. 改后应看到：中断牌与「…，已恢复原片源 / …，没有其他包含本集的可用片源」
   在恢复播放约 0.5–1 秒内自动消失（判据是连续两次真实推进），控制条随后
   按原逻辑 3 秒自动隐藏。
4. 怎么确认不是靠运气：把手机调成飞行模式再插回来看同一集，或让某条源必然
   失败——牌子的消失时刻应当与「进度条数字开始连续跳动」同一秒，而不是与
   「加载完成」或「点了哪里」同一秒；暂停后拖进度条（不继续播）牌子不会消失。

**B. 真正没救的失败（不能被消音）**

1. 选一条必坏且站内没有其他候选的源（或断网后点「重试播放」）。
2. 改后应看到：牌子与终态文案一直保留，直到用户换源/重试并真的播起来。

**C. 既有行为**

播放中暂停/继续、从片尾续播（含剩余 5 秒回退）、HLS 子清单代理、1.9.42 的直接
播放源、倍速与跳片头片尾都应保持原样；本次没有改这几条路径的代码。

## 5. 弹幕「HTTP 500 · 上游 HTTP 503」

`danmaku::Controller` 自己的 `error`（`src/danmaku.rs:168`，写入
`danmaku.rs:650`，由 `danmaku::overlay` 渲染 `danmaku.rs:802`，文案在
`danmaku.rs:1420` 组装 `"{stage} HTTP {status} · 上游 HTTP {upstream}"`）。
播放页只把 `paused`/`rate` 交给弹幕控制器（`playback.rs:35-49`），两者没有
共享错误态，确认与播放器错误无耦合；本次未改上游、未改弹幕链路。

## 6. 未解决项 / 复审重点

1. **判据阈值**：`0.005–5s` 的采样间隔、`≥0.15s` 单步、`4×间隔+1s` 的合理上限
   来自平台 250ms 上报与 2 倍速手势。若将来把 `progress_interval` 调到 5 秒以上，
   需要同步放宽 `RECOVERY_MAX_GAP`。
2. **没实测**（本机内存 1–3GB）：未出 APK、未跑整链 `nsh test`、未上真机。
   以上全是 `cargo check`/`cargo test` 与代码语义核对；真机上建议按 §4 走一遍，
   重点看「牌子消失与进度条跳动同刻」。
3. **保留的一处行为变化**：20 秒「播放线路响应超时」提示不再在 `LOAD` 时消失，
   而是等真实播放进度。若某源能加载但画面永久冻在第一帧，提示会留在屏幕上
   （带「重试播放」按钮）——这是按验收标准 2 的刻意选择，请复审确认。
4. **`retire_source_notice` 的时机**：只在「当前会话刚刚被证明在播」这一次转变
   上触发。证据是「同一条提示只撤一次」，因此当前会话已经确认在播之后新出现的
   换源报告（例如用户手动换源失败「片源加载失败，已保留原片源」）不会被撤掉。
   请复审关注这个时序假设。
5. `PlaybackRecovery::failure` 不在换源时清空（只在被播放证据撤掉或被新的失败覆盖），
   这是为了让换源报告能跨会话退场；如果将来把换源报告改成会话内状态，
   这里可以简化成同代次比较。
