# 自适应画质的兼容性修订报告（面板互斥、手选固定档跨集/跨源保持、投屏独立固定档）

日期：2026-12-08　分支：`Happier-X/android-nsh-parity`　基线：`6ec1579`（工作区干净）

> 复审收口（基线 `bcd9ada` 之后的最小提交，见第 7 节）：① 兜底档不再退回下标 0，
> 高度未知的档不参与「最近高度」；② 单档源把固定下标安全收敛到唯一档，切集期间
> 不再拿旧多档表索引新表；③ 投屏独立选档 UI 与 `cast_quality` 偏好已**回退**
> （投屏仍是「当前源最高可用档 + 固定档」）。以下几节中与投屏选档 UI 相关的描述
> 已按回退结果更正，未改动的描述仍指上一轮（第 1–6 节的文件:行号按 `bcd9ada`，
> 本轮行号见第 7 节）。

本轮只改 Rust 播放页与投屏面板：`apps/nsh-rust/src/playback.rs`、`apps/nsh-rust/src/cast.rs`。
未改 `proxy.rs`（接口契约、鉴权、超时、Range、伪装片语义全部保持）、未改 `nsh.json`、
未编译、未打包、未跑测试、未起任何服务。

---

## 0. 结论

| 项 | 状态 | 位置 |
| --- | --- | --- |
| ① 画质面板「自动」与固定档同时高亮 | 已修（判据互斥） | `playback.rs:1951`、`playback.rs:1975` |
| ② 手选固定档跨集/换源保持 | 已修（按标签+高度找回，找不到取最近档） | `playback.rs:478`、`playback.rs:2813` |
| ③ 自动模式换新会话仍从低档起播 | 保持（未被②破坏） | `playback.rs:2838` |
| ④ 投屏档位（默认基线最高档、固定播放） | 保留（投屏独立选档 UI 已回退） | `cast.rs:410`、`cast.rs:528`、`playback.rs:2895` |
| 新增回归用例 | 6 条（只写，未执行） | `playback.rs:3137-3245` |

---

## 1. 基线行为核对（先查、后改）

### 1.1 面板选中态：确实会「自动」与某个固定档同时高亮（复审描述成立）

- 基线 `6ec1579:apps/nsh-rust/src/playback.rs:1923`：「自动」行 `if highlight.get()`（`highlight`
  就是 `quality_auto`），自动模式下亮。
- 基线 `6ec1579:apps/nsh-rust/src/playback.rs:1942`：固定档行 `if current.get() == index`，
  **完全没有 `auto` 判据**。
- 「自动」模式下当前档位会被代理改写：`6ec1579:apps/nsh-rust/src/playback.rs:520`
  `auto_played.set(index)`（`auto_played` 就是 `quality`）。所以自动模式跑起来以后，
  `quality` 落在某一档上，那一行也跟着亮 —— 两行同时高亮成立。
- 另有一处随之而来的文案不一致：`playback.rs:1839-1841`（基线）在手动模式且档位表为空时
  回落到「自动」。

### 1.2 手选固定档跨集/换源：基线 481bae5 是「每集回默认」，不记手选

- `481bae5:apps/nsh-rust/src/playback.rs:205` `let quality = signal(0_usize)`，没有模式信号。
- `481bae5:apps/nsh-rust/src/playback.rs:451`：`/qualities` 落地就 `selected_quality.set(default.min(...))`
  —— 每次换集/换源都把档位重置成 `default`。
- 当时的 `default` 是最高档：`481bae5:apps/nsh-rust/src/proxy.rs:274-276` `default_variant`
  `= max_by_key(height)`，`/qualities` 在 `:326` 用它当 `"default"`。
- 也就是说：**基线既不「记住手动档位」，也不是「低档默认」**，而是「每集回到最高档」。
  复审里「手选固定档跨集保持」是本轮新加的产品要求，不是基线已有的行为。
- `6ec1579` 的现状（本轮改前）：`playback.rs:456` `selected_quality.set(default.min(...))`
  + `playback.rs:458` `auto_state.set(true)`，`default` 已是**最低码率档**
  （`proxy.rs:632` `lowest_rung`）—— 换集/换源一律回自动、回低档。

### 1.3 投屏码率来源：基线 481bae5 默认最高档，`6ec1579` 变成手机瞬时档（复审描述成立）

- `481bae5:apps/nsh-rust/src/cast.rs:525-526` 传的是手机播放页的 `quality` 信号；
  而 481bae5 的 `quality` 在每次 `/qualities` 落地时被重置成 `default_variant`＝最高档
  （`:451` + `proxy.rs:274/326`）。所以基线投屏默认落在**最高可用档**。
- `6ec1579:apps/nsh-rust/src/cast.rs:525-526` 仍然传手机档位，但此时手机档位在自动模式下
  是代理按吞吐选的**当前档**（起播是最低档）—— 手机弱网起播时的低档会原样传给电视。
- 投屏自身没有任何档位选择 UI：`cast.rs:407` 只读 `quality`，全文件没有对它 `set`
  （`git show 481bae5:apps/nsh-rust/src/cast.rs | grep -n quality` 只有读），
  也就是「手选投屏档位单独记住」在基线里不存在。

---

## 2. 修改点

### 2.1 面板选中态互斥（`playback.rs`）

- 新增两个纯函数：`quality_auto_highlighted(auto)`、`quality_rung_highlighted(auto, current, index)`
  （`playback.rs:2768-2777`）。后者是 `!auto && current == index`：自动模式下一行固定档都不亮，
  因为那时 `quality` 是代理的状态而不是用户的选择。
- 「自动」行用前者（`playback.rs:1951`），固定档行用后者（`playback.rs:1975`）。
- 控件条文案 `quality_bar_text(auto)`（`playback.rs:2782`）：手动模式一律「画质」，
  不再在档位表为空时谎称「自动」。

### 2.2 手选固定档跨集/跨源保持（`playback.rs`）

- 新增 `QualityPick { label, height }`（`playback.rs:2750`）与 `manual_quality: Signal<Option<QualityPick>>`
  （`playback.rs:216`）：手选某一档时把「标签 + 主清单声明的分辨率高度」记下来。
  换集/换源后主清单下标会变，记忆必须按可比信息而不是下标。
- `/qualities` 落地处（`playback.rs:474-487`）改为调用纯函数
  `rung_after_listing(pick, labels, heights, default)`（`playback.rs:2838`）：
  - 有手选偏好 → `match_rung` 找回同一档，并**保持手动**（`auto = false`）；
  - 没有偏好 → 代理默认档 + 自动（`auto = true`），即现状不变。
- `match_rung`（`playback.rs:2813`）的匹配顺序：
  1) 同标签（两边都知道高度就得高度相同）；2) 同高度；3) 最近的档位
  （距离相同取更高的一档，再取靠前的一档）；4) 标签再试一次，最后才用调用方给的兜底档。
  它一定返回一个落在新列表里的下标，**不会返回「没有」**，所以调用方不可能把用户
  静默改回自动。
- 点「自动」时清掉偏好（`playback.rs:1958` `pick.set(None)`），点固定档时写入偏好
  （`playback.rs:1985`）。
- 新增 `quality_heights: Signal<Vec<u32>>`（`playback.rs:212`），与 `qualities` 同下标；
  来源是 `/qualities` 响应里**已有**的 `variants[].height` 字段（不是新加的接口字段）。

### 2.3 自动模式换新会话仍从低档起播（保持）

- `rung_after_listing(None, …)` 返回 `(default, true)`，`default` 仍是 `/qualities` 的
  `lowest_rung`（`proxy.rs:632`），媒体源仍不带 `q`，代理从最低档起步。
- 自动模式的每 5 秒 `/auto` 轮询、卡顿降档、连续达标升档逻辑一行未动。

### 2.4 投屏档位：默认最高可用档、固定播放（独立选档 UI 已回退）

- `cast::panel` 的面参回到「手机档位」之外的**最小形态**：只收当前档位高度表
  `heights: Signal<Vec<u32>>`（`cast.rs:410`），不再有 `cast_quality` 偏好、也不再有
  「最高 + 各固定档」那一行（面板布局回到基线）。
- 投屏起始档位 = `cast_rung_index(&heights)`（`cast.rs:528`；`playback.rs:2895`）＝
  `highest_rung_index`，与基线 `default_variant = max_by_key(height)` 同一判据
  （含「同高度取靠后一档」）。手机当前处于自动模式、当前是第 0 档，都不会传给投屏。
- 投屏一律 `proxy::playback_source(…, Some(档))`（`cast.rs:530`）：URL 总带 `q`，
  **不会在单档源上新建自动码率会话**。
- 会话失效判据是「投屏算出来的档位变了」（`cast.rs:561-566`），手机自动模式升降档
  不改变这张高度表，所以不再无谓地终止投屏。

---

## 3. 实际做过的静态检查（没有编译、没有跑测试）

- `rustfmt --edition 2024 --emit stdout src/playback.rs`、`src/cast.rs`：退出码 0，
  仅作语法解析（不写入文件、不视为格式检查）。
- `git diff --check`：干净（无空白错误、无冲突标记）。
- 限定目录 `grep`：`cast::panel` 的唯一调用点在 `playback.rs:2191`；`cast.rs` 内已无
  `quality` 旧参数残留；新增函数与用例名无重复。
- **未做**：`cargo check` / `cargo test` / `nsh check` / `nsh package` / 任何设备、模拟器、
  浏览器、服务。本报告的用例与逻辑均未经运行验证。

---

## 4. 新增回归用例（只写，未执行）

`apps/nsh-rust/src/playback.rs` 的 `mod tests`：

1. `the_auto_row_and_a_rung_row_never_light_up_together` —— 面板互斥 + 控件条文案。
2. `a_manual_pick_is_found_again_in_another_source` —— 换源按标签/高度找回同一档。
3. `a_new_source_without_that_rung_takes_the_nearest_rung` —— 无同档取最近档（含平局取更高、
   高度全缺时的兜底）。
4. `a_manual_pick_is_never_silently_switched_back_to_auto` —— 任何新源下列表下都保持手动、
   下标合法；没手选过才是自动且用代理默认档。
5. `the_cast_default_is_the_highest_rung_like_the_baseline` —— 投屏默认＝基线最高档
   （含同高度取靠后一档、空表不 panic）。
6. `the_cast_default_is_the_highest_rung_like_the_baseline` —— 投屏默认＝基线最高档
   （含同高度取靠后一档、空表不 panic），且投屏 URL 总带固定 `q`（单档源上也是 `q=0`）。

---

## 5. 给负责人的测试清单

1. **面板互斥**：任意 HLS 源进播放页 → 打开画质面板：只有「自动」一行亮；等 5–10 秒
   （代理可能升档）再看：仍然只有「自动」亮，控件条写「自动」。
2. **手选后仍互斥**：手点 720p（或中间档）：只有那一行亮，控件条写「画质」。
3. **跨集保持手选**：手选 720p → 下一集：仍手动、仍 720p 那一档高亮；再下一集同样。
4. **换源保持手选**：手选 720p → 换源（另一条线路）：若新源有同高度档，仍选同档且手动；
   若新源没有 720p，选最近可用档，**仍然是手动**（不出现「自动」高亮）。
5. **新源无同档的兜底不越界**：换到只有 1 档的源时确认不崩、不误报（见第 6 节不确定项）。
6. **自动模式换集仍低档起**：不手选，直接自动播 → 换集：起播档位是最低码率档，代理
   仍能按带宽升档。
7. **投屏默认最高档**：手机自动模式、当前低档 → 投屏：电视拿到的是最高可用档的流
   （可看代理日志 / 电视清晰度对比）；面板里没有新增的投屏画质行（已回退）。
8. **手机自动升降档不影响投屏**：投屏中手机侧自动升/降档，投屏会话不应因此被终止。
9. **单档源投屏固定档**：单档片源投屏，代理侧不应出现自动码率会话（URL 带 `q`）。

---

## 6. 不确定项与复审重点

1. ~~**单档片源时 `if labels.len() > 1` 守卫没动**~~ **本轮已收口**：`playback.rs:470`
   改成 `count > 0`，单档源把下标收敛到 0 并保持手动；切集时先清空旧表
   （`playback.rs:807`），URL 下标再经 `fixed_rung_index`（`playback.rs:2866`、
   `playback.rs:1075`）收在表内，不再用旧多档表的下标索引新表。
2. **`heights` 依赖主清单 `RESOLUTION`**：很多源的主清单不带分辨率，`height` 全为 0。
   这种情况下跨源「找回同一档」只能靠标签；标签也变了就落到调用方兜底档（手机＝代理默认
   低档、投屏＝最高档），但**始终仍是手动**。若希望更稳，下一轮可考虑在 `/qualities`
   里加 `bandwidth`（属于接口新增，本轮按约束未做）。
3. **`/qualities` 落地前打开面板会看到上一个源的表**（基线同样如此）：此时手选会按旧表
   记录偏好。切集路径已先清表（`playback.rs:807`），首集打开时表为空；未改面板刷新时序。
4. ~~**投屏面板新增了画质行**~~ **已回退**：面板布局回到基线，小屏换行问题不存在了。
5. **`quality_bar_text`** 在「手动但档位表为空」时由「自动」改成「画质」（`playback.rs:2806`）。
   这是为与面板一致；若复审认为该保持原样，改回一行即可。
6. 所有结论均基于静态阅读；`cargo test` 结果、真机表现、投屏实测均未取得。

---

## 7. 复审收口（基线 `bcd9ada` 之后）

三条复审意见的最小修正，只改 `playback.rs` 与 `cast.rs`（`proxy.rs` 一行未动）：

1. **兜底档不再退回下标 0**（`playback.rs:2837` `match_rung`）：「最近高度」候选
   先过滤掉高度未知（0）的档，全未知时直接用调用方给的兜底档
   （`fallback.min(labels.len() - 1)`，手机＝代理默认档）。优先级仍是
   同标签 → 同高度 → 最近的已知高度（等距取更高）→ 兜底档。
2. **单档源安全收敛**（`playback.rs:470`、`playback.rs:807`、`playback.rs:1075`、
   `playback.rs:2866`）：`/qualities` 落地改成 `count > 0`——单档源把下标收到 0、
   保持手动，并按既有行为清掉（不显示）多档控件；切集时先清空上一集的档位表、
   下标收 0，URL 下标再经 `fixed_rung_index` 收在表内（空表→0，仍带固定 `q`）；
   单档源只在确实要收敛时才重载，不为收敛凭空多一次重载。
3. **投屏独立选档 UI 回退**：`cast_quality` 信号与 `cast_default_highlighted` /
   `cast_rung_highlighted` 已删；`cast::panel` 只收 `heights`（`cast.rs:410`），
   面板布局回到基线；投屏仍取「当前源最高可用档」并固定播放（`cast.rs:528`），
   手机自动模式的瞬时低档不参与。

本轮实际做过的静态检查：`rustfmt --edition 2024 --emit stdout src/playback.rs`、
`src/cast.rs`（退出码 0，仅作语法解析）、`git diff --check`（干净）、限定目录 `grep`
（`cast_quality` / `cast_default_highlighted` / `cast_rung_highlighted` 已无残留，
`cast::panel` 唯一调用点参数已同步）。**未做**：`cargo check` / `cargo test` /
`nsh check` / 打包 / 任何设备、服务、浏览器。

新增用例（只写未跑，`playback.rs` `mod tests`）：

7. `unknown_heights_never_become_the_nearest_rung` —— 全未知高度 + 标签都不同时
   返回调用方兜底档；已知/未知混合时未知不被选为最近（含等距取更高）。
8. `a_single_rung_source_converges_to_the_only_rung_and_stays_fixed` —— 旧下标 3 +
   新源单档 → 收敛到 0 且仍是手动；固定下标不越界；手选 URL 带 `q`、不落自动。
