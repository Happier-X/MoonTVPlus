# 两条失败用例归属核实 + GitHub Actions 出包路径只读核对

日期：2026-12-08　分支：`Happier-X/android-nsh-parity`　头：`b204368`
（历史：`6d05e1d` / `0699dc5` / `628779c` / `4c5da0e`）
目标源线：`apps/nsh-rust`

测试时的头就是 `b204368`（`git log --oneline -1` → `b204368 docs(nsh-rust): 修正对齐记录里的提交号并写明 App.test.tsx 结论`，`git status` 干净）；本报告作为唯一新增文件提交在它之上，因此提交后头变为「本报告的那一次提交」（直接位于 `b204368` 之上），其余文件零改动。

本文只做核实与只读核对：**未改任何源码，未 push，未派发 workflow，未发 Release，未部署，未合并任何分支**（KMP 移除提交 `fcbb3dd` 也没有合入）。

---

## 0. 环境

| 项目 | 值 |
| --- | --- |
| 开工时可用物理内存 | **1283 MB**（测试同事的模拟器 qemu 在跑） |
| 撰写本报告时可用物理内存 | 2396 MB |
| 编译并行度 | `CARGO_BUILD_JOBS=1`（全程） |
| 测试目标 | `cargo test --offline --lib cast_relay`（最小目标，复用同一份 `target/` 缓存） |
| 单条命令重试策略 | 失败最多重试一次；本次 6 次运行全部一次通过，未触发重试 |
| 工作区状态 | 全程 `git status` 干净；测试的接口全部走 `127.0.0.1`，不访问外网 |

**本机没有跑 APK 打包**（`nsh package --target android`）：
开工时可用内存仅 1.28 GB，而该命令要交叉编译 Rust `aarch64-linux-android` 并跑 Android SDK/NDK 的打包链，内存需求远超可用量；硬约束也明确禁止。所以出包路径改为**只读文件核对**（见第 2 部分），真机包后续交 GitHub Actions runner 出。

---

## 1. 两条失败用例的归属

上一轮 `CARGO_BUILD_JOBS=2 nsh test`：7 用例 5 过 2 失，失败的是
`cast_relay::tests::scoped_receiver_reads_current_episode_and_revokes_old_urls`（`Os { code: 10035, kind: WouldBlock }` + `Status(502, … http://127.0.0.1:10216/…)`）和 `App.test.tsx › counts taps`（期望 `Count: 0`，实际是登录页文案）。

### 1.1 测试命令与结果（3 次 × 2 个提交）

命令：`cd apps/nsh-rust && CARGO_BUILD_JOBS=1 cargo test --offline --lib cast_relay -- --nocapture`

| 提交 | 第 1 次 | 第 2 次 | 第 3 次 |
| --- | --- | --- | --- |
| 基线 `4c5da0e` | ok（1 passed / 0 failed，3.23s） | ok（1 passed / 0 failed，3.23s） | ok（1 passed / 0 failed，3.23s） |
| 本轮 `b204368` | ok（1 passed / 0 failed，3.23s） | ok（1 passed / 0 failed，3.25s） | ok（1 passed / 0 failed，3.25s） |

每次都是 `running 1 test` / `5 filtered out`，退出码 0。原文摘要（本轮第 1 次）：

```
running 1 test
test cast_relay::tests::scoped_receiver_reads_current_episode_and_revokes_old_urls ... ok
test result: ok. 1 passed; 0 failed; 0 ignored; 0 measured; 5 filtered out; finished in 3.23s
```

补充的一个数据点（不是结论表的一部分）：本轮头上跑了一次**整库 lib 测试**（6 个用例，默认并行）
`CARGO_BUILD_JOBS=1 cargo test --offline --lib` → `test result: ok. 6 passed; 0 failed`，3.36s。

### 1.2 为什么这条会「全链跑挂、最小目标跑过」——机理分析（只分析，未改代码）

- `src/proxy.rs:129`：代理监听器是 `TcpListener::bind("127.0.0.1:0")`，端口是**临时端口**，上一轮报的 `10216` 不是固定端口，也不是某处硬编码（`grep 10216 src/` 无命中）。
- `src/proxy.rs:118-160`：`ensure()` 是**进程内单例**（按 site + token 复用），切站时先 `stop()` 再重新 bind；`src/cast_relay.rs:480` 的用例依赖它拿端口，`src/cast_relay.rs:585` 结束时 `proxy::stop()`。
- `src/cast_relay.rs:424-480`：夹具是 `set_nonblocking(true)` 的监听器 + 5 ms 轮询 accept，**每个连接只处理一次请求就把 `stream` 丢掉**（连接随即关闭）；而客户端是 `ureq`，默认带 keep-alive 连接池，会复用这条已被对端关闭的连接。
- `src/proxy.rs:445-449`：relay 向上游（夹具）发起请求失败时直接回 **502**（`X-MoonTV-Stage: site-headers`）；Windows 上复用已关闭的 socket 读到 `WSAEWOULDBLOCK (10035, WouldBlock)` 正是典型表现——这与上一轮失败原文的 `Os { code: 10035, kind: WouldBlock }` + `Status(502, …)` 完全吻合。
- 单跑最小目标时进程里只有这一个用例、无并发争用，6 次（基线 3 + 本轮 3）都是稳定通过，说明失败来自**测试自身的时序/连接复用竞态**（Windows 上尤其容易），与提交改动无关。

> 这条机理是推断，没有通过改代码验证（约束要求不改源码）。若之后要彻底消除，建议另开工单：夹具对每个连接读完即主动 `Connection: close` 或按请求数限制 keep-alive，或用固定串行 `--test-threads=1` 跑本文件。

### 1.3 `App.test.tsx › counts taps`：不可能由本轮引入

- `git diff 4c5da0e b204368 -- apps/nsh-rust/App.test.tsx` → **空输出**（基线到本轮头，该文件一字未改）。
- `git log --oneline -- apps/nsh-rust/App.test.tsx` → 只有一条：`eb80c30 feat(nsh-rust): pure-Rust spike with login, HLS proxy and Video`，且 `git merge-base --is-ancestor eb80c30 4c5da0e` 为真（该提交早于基线，是脚手架引入）。
- 用例原文（`apps/nsh-rust/App.test.tsx`）：

```ts
test("counts taps", async () => {
  const app = await open(".");
  expect(app.texts()).toContain("Count: 0");
  await app.press("Tap");
  await app.press("Tap");
  expect(app.texts()).toContain("Count: 2");
});
```

- 实际值来源：`nsh.json` 的 `"root": "App"` 指向真实 App 根，首屏是登录页（登录 / Telegram 登录等文案，见 `src/lib.rs:1803-1816`），所以 `app.texts()` 里根本不会有 `Count: 0`。`Count: 0` / `Count: 2` 是 nsh 新建工程模板的计数器文本，脚手架提交后没被替换。

### 1.4 结论表

| 用例 | 基线 `4c5da0e`（3 次） | 本轮 `b204368`（3 次） | 判定 |
| --- | --- | --- | --- |
| `cast_relay::tests::scoped_receiver_reads_current_episode_and_revokes_old_urls` | 3/3 通过 | 3/3 通过 | **波动（全链并行/时序竞态）**，非本轮回归；上一轮失败也无法按最小目标在基线上复现 |
| `App.test.tsx › counts taps` | 未重跑（无需） | 未重跑（无需） | **脚手架遗留模板用例（既有问题）**，本轮无任何改动，不可能由本轮引入 |

判定口径说明：最小目标下基线与本轮**都通过**，因此既不构成「基线失败（既有）」（该用例本身是可用的），也不构成「疑似本轮回归」。上一轮的失败只能归入**波动**：整链 `nsh test` 并行跑 6 个 lib 用例（Windows 上还有 1 个 TS 用例同时起进程），把 1.2 的连接复用竞态放大了。

---

## 2. GitHub Actions 出包路径只读核对

只读文件，未执行任何 `gh` 写操作、未派发。

### 2.1 `.github/workflows/android-nsh-rust.yml` 的触发、参数与产物

- **触发方式**：只有 `workflow_dispatch`（第 3-4 行），文件内 `on:` 段没有 `push` / `pull_request` / `schedule`。
- **可输入参数**：
  - `version_name`（第 6-10 行）：required，默认 `'1.9.21'`；第 66-74 行校验正则 `^[0-9]+(\.[0-9]+){1,3}([-+][0-9A-Za-z.-]+)?$`，不合法直接 `::error::` 退出。
  - `version_code`（第 11-15 行）：required，默认 `'31'`；第 75-77 行校验必须是 `^[0-9]+$` 且 `>= 31`。
  - 第 67-80 行把两者写进 `apps/nsh-rust/nsh.json`（`version` / `build`，`id` 固定 `com.moontvplus.phone`）。
- **签名要求：必需，且证书指纹被钉死**。
  - 第 99-110 行 `Decode signing keystore`：`secrets.ANDROID_KEYSTORE_BASE64`、`ANDROID_KEYSTORE_PASSWORD`、`ANDROID_KEY_ALIAS` 缺任意一个就 `::error::` 失败。
  - 第 118-124 行用 `nsh package --target android --abi arm64-v8a --keystore …`（signed 打包，没有「无签名」分支）。
  - 第 132 行 `EXPECTED_CERT_SHA256: '31cd64c7…0b2e7e8d'`（1.9.20 的发布证书），第 157-165 行校验：不许 `CN=Android Debug`，证书 SHA-256 必须完全等于该值，否则失败（保证能覆盖升级）。
  - nsh CLI 版本也被钉在 `v0.7.2`（第 58-63 行）。
- **构建产物**：`actions/upload-artifact@v4`（第 169-175 行），artifact 名 `moontvplus-nsh-<version_name>-signed`，`path: dist/*`，`retention-days: 30`。
  **不只是 APK**：第 140-166 行会把 APK 复制成 `dist/moontvplus-phone-<version>-release-signed.apk`，同时生成 `<apk>.badging.txt`、`<apk>.verify.txt`，并在 `dist/SHA256SUMS` 里写 sha256 —— 即产物含 **APK + 校验文件（SHA256SUMS）+ 两个文本核验报告**。

### 2.2 这个 workflow 里有没有线上动作？

**没有。** 文件内 grep `gh release` / `action-gh-release` / `gh api` / Pages / Cloudflare / Docker / deploy 全部无命中；权限只有 `permissions: contents: read` + `actions: read`（第 21-23 行），本身也不可能创建 Release。
它唯一的「线上副作用」就是上传 Actions artifact（第 169-175 行）。

### 2.3 推送一个分支会不会触发任何线上流程？

把 `.github/workflows/` 下全部 **12 个** workflow 的 `on:` 段扫了一遍（`grep -n "^\s*push\s*:" *.yml`）：

| 文件 | 触发 | 会不会被 `Happier-X/android-nsh-parity` 命中 |
| --- | --- | --- |
| `cloudflare-deploy.yml:3-6` | **`push: branches: [main]`** + `workflow_dispatch` | ❌ 不命中（只匹配 `main`） |
| `android-nsh-rust.yml:3-4` | `workflow_dispatch` | ❌ |
| `android-nsh.yml:3-4` / `android-nsh-package.yml:3-4` / `android-nsh-release.yml:3-4` | `workflow_dispatch` | ❌ |
| `android-phone.yml:3-4` / `android-tv.yml:3-4` | `workflow_dispatch` | ❌ |
| `docker-image.yml:4-5` / `docker-image-lite.yml:4-5` | 只有 `workflow_dispatch`（注释写明「自动触发已关闭」） | ❌ |
| `docker-image-dev.yml:3-5` | `workflow_dispatch`；原 `push/pull_request: [dev]` 已被注释掉（第 12-15 行） | ❌ |
| `edgeone-deploy.yml:3-4` / `turso-migrate.yml:3-4` | `workflow_dispatch` | ❌ |

结论：**推送分支 `Happier-X/android-nsh-parity` 不会触发任何 workflow**（既不会构建，也不会部署/发 Release）。
唯一的 `push` 触发是 `cloudflare-deploy.yml`，且只认 `main`；万一以后推 `main`，它会 `pnpm` 构建并以 Cloudflare Pages 部署（`cloudflare-deploy.yml:20` job `Deploy to Cloudflare Pages`，权限含 `deployments: write` 第 15 行），还会跑 D1 迁移（第 233 行）并从最近的 `client-v*` Release 拉 APK 生成 `public/downloads/latest.json`（第 190-227 行）——那才是线上动作。

另外两个会产生 GitHub Release 的 workflow 也都只能手动触发，且必须显式填 `run_id`（`android-nsh-package.yml:4-9` 用 `gh release upload` 第 52 行；`android-nsh-release.yml:4-8`、第 44-51 行 `gh release create`），不存在「推分支就发版」的路径。

### 2.4 出测试 APK 能否「只上传 artifact、不触发任何线上流程」？

**能。** 做法：手动 `workflow_dispatch` 派发 `android-nsh-rust.yml`（ref 选 `Happier-X/android-nsh-parity`），完成后只从该次 run 下载 artifact，全程无 Release/部署。

前置条件：
1. **分支要先推到 GitHub**：`workflow_dispatch` 只能派发远端已存在的 ref；本地这个分支目前不推就没有该 ref 可选（从默认分支派发则必须合并，不建议）。
2. **需配好 secrets**：`ANDROID_KEYSTORE_BASE64`、`ANDROID_KEYSTORE_PASSWORD`、`ANDROID_KEY_ALIAS`，否则第 99-110 步直接失败。
3. **必须 signed，且必须复用现有发布 keystore**：证书 SHA-256 要等于 `31cd64c7…0b2e7e8d`（第 132、162 行），否则第 162 步失败。
4. **版本号**：`version_name` 合法（`x.y[.z[.w]]`，可带后缀）且 `version_code >= 31`；要能覆盖安装就得比线上已发的更大（例如 `1.9.43` / `53` 之类）。
5. 产物取自 run 页面的 artifact `moontvplus-nsh-<version_name>-signed`（含 SHA256SUMS，可直接校验）。
6. 注意别把结果推到 `main`：那是唯一会触发 Cloudflare Pages 线上部署的路径。

---

## 3. 结论与建议

1. `cast_relay` 那条：基线 3/3 过、本轮 3/3 过，**不是本轮回归**，上一轮全链失败判为波动（Windows 上 keep-alive 复用已关闭连接的竞态，`src/proxy.rs:129/445-449` + `src/cast_relay.rs:424-480`）。
2. `App.test.tsx › counts taps`：**脚手架遗留**（`eb80c30` 引入，早于基线），本轮改动文件列表里没有它，`Count: 0` 是模板文本，真实首屏是登录页。
3. 本次**不建议改代码**；若要把这两条彻底变绿，建议单独开两个小工单（清理/替换模板用例；夹具显式 `Connection: close` 或串行跑 `cast_relay`），并各自跑整链验证。
4. 出包：可以做到只产 artifact、零线上动作，前提是先推分支 + 备好签名 secrets + 填合法版本号/版本码。
