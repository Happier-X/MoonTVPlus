# MoonTVPlus · MyGo 预览客户端 依赖可复现方案（DEPENDENCIES）

对象：`apps/android-mygo`（Go module `github.com/Happier-X/MoonTVPlus/apps/android-mygo`）。
本文**只产出可审阅的方案，不执行**：本轮不编译、不打包、不跑测试、不安装工具链、不新增 CI 工作流、不生成 `go.sum`。

## 0. 结论摘要

| 项 | 取值 | 状态 |
| --- | --- | --- |
| Go | **1.27.x**，构建用 **go1.27.5**（最低 **1.27.3**，见 §1.1） | 已定，未在本机验证 |
| MyGo | **v1.0.0-beta.8**（`go.mod` 已锁；`tool` 指令同版本） | 已锁 |
| 依赖来源 | `proxy.golang.org` / 官方模块路径（无 fork、无 `replace`、无本地路径） | 已定 |
| `go.sum` | **未生成，本轮阻塞**（本机没有 Go 工具链） | 阻塞，见 §6 |
| 生成方式 | 独立 CI 任务或另一台装了 Go 1.27.x 的机器跑 §3 的命令，**只上传 artifact**，人工核对后由开发提交 | 待执行 |

---

## 1. 固定版本声明与出处

### 1.1 Go 1.27.x：最低 1.27.3，构建用 1.27.5

- 官方入门文档写明最低要求：「Install [Go](https://go.dev/dl/) **1.27 or later**」——<https://mygo.run/docs/getting-started.md>（2026-12-08 读取）。
- 更硬的约束来自依赖本身：`github.com/egoist/mygo v1.0.0-beta.8` 的 `go.mod` 声明 **`go 1.27.3`**（取回自 `https://proxy.golang.org/github.com/egoist/mygo/@v/v1.0.0-beta.8.mod`，2026-12-08）。Go 1.21 以后的规则是主模块的 `go` 行必须不低于任何依赖声明的版本，所以本模块的 `go.mod` 已把 `go 1.27` 改成 **`go 1.27.3`**——否则 `go mod tidy` 会自动抬高这一行，产生意料之外的 diff。
- 具体补丁版：用 **go1.27.5**（2026-12-08 时 1.27 系列最新稳定补丁，来源 <https://go.dev/dl/?mode=json&include=all>：`go1.27.5` 为 `stable: true`）。1.27 系列其它补丁版本也能构建，但**验收记录里必须写明实际 `go version` 原文**，不要只写"1.27"。
- 建议在流水线里设 `GOTOOLCHAIN=local`：不让 go 命令自动下载别的工具链，版本才是可复现的那个。

### 1.2 MyGo v1.0.0-beta.8

`go.mod` 现在的写法：

```
require github.com/egoist/mygo v1.0.0-beta.8
tool    github.com/egoist/mygo/cmd/mygo
```

- 版本锁定在 `require` 行，CLI 通过 `tool` 指令（Go 1.24+ 的 `tool` directive）从同一模块提供，因此 `go tool mygo …` 用的必然是 beta.8，与官方文档的 `go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.8` 指向同一版本（<https://mygo.run/docs/getting-started.md>，README §7）。
- 未取回的文件（如实登记）：`cmd/mygo/template/native/go.mod.tmpl` 的原文。本轮从 `raw.githubusercontent.com` 取该文件时连接被重置/超时（各试一次，未重试），所以"`tool` 行写法与官方 native 模板逐字一致"这一点**没有直接证据**，只与官方文档描述（"go.mod with the CLI as a tool"）和 Go 语言规范一致。QA 首次构建时用 `go tool mygo --version` 复核，若模板写法不同（例如带版本号后缀），以模板为准改一行。

### 1.3 依赖来源

- 一律走 `proxy.golang.org` 或模块的官方路径（`github.com/egoist/mygo`、`golang.org/x/*` 等）。
- **不用 fork、不用本地 `replace`、不用 `vendor`**（理由见 §5）。
- 不引入除 mygo 之外的直接依赖：现有 4 个 Go 源文件只用标准库 + `github.com/egoist/mygo`（含 `style`、`ui`、`plugins/videoplayer`）。

---

## 2. 环境要求（生成 `go.sum` 的机器）

| 项 | 建议值 | 说明 |
| --- | --- | --- |
| Go | go1.27.3 – 1.27.x（推荐 1.27.5），64 位 | `go version` 必须 ≥ 1.27.3 |
| `GOPROXY` | `https://proxy.golang.org,direct` | 需要能访问代理；受限网络见 §5 |
| `GOSUMDB` | `sum.golang.org`（默认，**保留**） | 校验和数据库；`off` 会让 `go.sum` 失去可验证性，只有内网镜像不可回源时临时用 |
| `GONOSUMDB` | 留空 | 只给私有/内网模块前缀用；本项目没有私有模块。不要用已废弃的 `GONOSUMCHECK` |
| `GOPRIVATE` / `GONOPROXY` | 留空 | 同上 |
| `GOFLAGS` | 留空 | 不要加 `-mod=mod`、`-mod=vendor` 或 `-insecure` |
| `GOTOOLCHAIN` | `local` | 固定用机器上的工具链，防自动切换 |
| `CGO_ENABLED` | `0` | 解析依赖不需要 cgo（MyGo 官方说明「MyGo needs no cgo」，<https://mygo.run/docs/getting-started.md>） |
| `GOMODCACHE` / `GOCACHE` | 独立目录（如 CI 的干净工作目录） | 便于事后测量体积、打包离线缓存、整目录删除 |
| 磁盘 | ≥ 1 GiB 空闲 | 下载 + 解压 + 构建缓存 |

Windows 上若用 Git Bash，`GOFLAGS= GOTOOLCHAIN=local …` 这种前置赋值语法可用；PowerShell 用 `$env:GOTOOLCHAIN='local'`。

---

## 3. 精确命令（只解析依赖，产出可复现的 `go.sum`）

在一个**干净 checkout**、只跑依赖解析的任务里执行，按顺序，一步失败就停（**不要**原样重跑同一条命令，先看报错）。

```sh
cd apps/android-mygo

# 0) 记录环境（贴进汇报，构成可复现的一部分）
git rev-parse HEAD
go version
go env GOPROXY GOSUMDB GONOSUMDB GOFLAGS GOTOOLCHAIN GOMODCACHE GOCACHE

# 1) 只下载，不改文件：先确认模块代理可用、版本能解析
GOFLAGS= GOTOOLCHAIN=local CGO_ENABLED=0 GOSUMDB=sum.golang.org \
  go mod download all

# 2) 生成 go.sum（唯一会写文件的步骤；也会补齐 require 的间接依赖）
GOFLAGS= GOTOOLCHAIN=local CGO_ENABLED=0 GOSUMDB=sum.golang.org \
  go mod tidy

# 3) 检查 go.mod 的 diff：只允许出现 `// indirect` 的 require 行与 require 分组括号，
#    `go` 行必须仍是 1.27.3，mygo 必须仍是 v1.0.0-beta.8，`tool` 行不变
git diff -- go.mod
git diff --stat -- go.mod go.sum

# 4) 可复现判据（幂等）：再跑一次 tidy，必须没有任何输出
GOFLAGS= GOTOOLCHAIN=local go mod tidy -diff     # Go 1.23+；无输出 = 结果稳定

# 5) 完整性校验与指纹
GOFLAGS= GOTOOLCHAIN=local go mod verify          # 应输出 "all modules verified"
go list -m all | wc -l                            # 记录模块数（构建列表规模）
sha256sum go.sum                                  # Windows: certutil -hashfile go.sum SHA256
```

要点：

- **`go mod tidy` 是唯一权威步骤。** `go mod download all` 单独也能写 `go.sum`，但它会留下 tidy 认为多余的条目；所以以 tidy 收尾，并用 `go mod tidy -diff` 证明幂等。
- `go mod tidy` 会**包含 `tool` 指令指向的包的依赖**（Go 1.24+），因此 `go.sum` 里会有 MyGo CLI 自己的依赖条目，这是预期行为，不要手工删减。
- **不要**手写哈希、不要在 APK 构建步骤里顺手生成 `go.sum`、不要让 CI 自动 commit（见 §4）。
- 若第 3 步发现 `toolchain` 行被写入（如 `toolchain go1.27.5`），先不要盲接受：它会把构建机钉到具体补丁版。建议**由审核侧决定**——要"钉死补丁版"就保留并在本文件登记；要"允许 1.27.x 任意补丁"就删掉该行，但记录所用的 `go version`。
- `go.sum` 的**可复现性判据**只有三条同时成立：`go mod tidy -diff` 无输出、`go mod verify` 全部通过、`go.sum` 的 `sha256` 与汇报一致。

---

## 4. 产物如何交付（CI 不直推、不自动提交）

1. CI 任务（`workflow_dispatch` 手动触发的最小子集即可）只做两件事：跑 §3 的命令，把 `go.sum` 作为 **artifact** 上传。
2. **CI 不 push、不 commit、不开 PR**；不写 `go.sum` 到仓库。
3. 下载 artifact 后，**开发在本地核对**：`sha256sum go.sum` 与 artifact 上报值一致，`git diff -- go.mod` 只有预期的间接依赖行，`go mod verify` 通过。
4. 核对通过后由开发用自己的签名提交（`go.sum` 单独一个提交，便于回滚与逐行审阅）。
5. **本轮不新增任何会在 push 时自动运行的 workflow 文件**（`apps/android-mygo/**` 里没有 `.github/workflows`；将来若加，必须 `workflow_dispatch` + 仅 artifact，权限 `contents: read`）。

### 4.1 草案：`mygo-deps-go-sum`（只生成 `go.sum`，未推送未触发）

- 草案文件：`.github/workflows/mygo-deps-go-sum.yml`（仓库级 workflows，**草案**，本轮未推送、未触发、未运行）。
- 唯一触发：`push` 到一次性非默认分支 **`mygo-deps/go-sum`**；job 级再校验 `github.ref == 'refs/heads/mygo-deps/go-sum'`。无 `schedule` / `workflow_dispatch` / `pull_request` / tag。
- 该分支**一次性**：由负责人在需要时创建，跑完**必须删除**；未创建前任何正常推送（含本工作区分支）都不会触发——即 §4 第 5 条的意图仍成立。
- 产物是 **artifact** `mygo-go-sum-<run_id>`（`go.sum`、`go.mod.diff`、`env.txt` 等，保留 7 天），**不是提交**：工作流 `permissions: contents: read`、`persist-credentials: false`，不 commit、不 push。
- 其余：`ubuntu-latest`、Go 固定 1.27.5、`GOTOOLCHAIN: local`、子树校验 `4f8167fcacc897bbbba1b94780fd2bddb0ce9e67`（不符即失败）、`timeout-minutes: 20`。下载 artifact 后的核对与提交步骤同 §4 第 3、4 条。

---

## 5. 资源估算（标明估算/实测）

**已实测的部分**（2026-12-08，`HEAD` 请求 `proxy.golang.org` 的模块 zip，取 `Content-Length`）：mygo v1.0.0-beta.8 的 `go.mod` 声明 **20 个模块**（10 直接 + 10 间接），其中 13 个能取到长度，合计 **33.1 MiB**；`golang.org/x/text` 7.0 MiB、`github.com/mewkiz/flac` 5.7 MiB、`golang.org/x/image` 5.2 MiB、`github.com/ulikunitz/xz` 4.1 MiB、`github.com/tphakala/go-aac` 3.4 MiB 是主要几块。剩下 7 个（`purego`、`go-text/typesetting`、`go-mp3`、`go-crypto`、`circl`、`klauspost/compress`、`mewpkg/term`）该端点上拿不到 `Content-Length`，未计入。

**估算**（标明为估算，不是实测）：

| 项 | 估算 | 依据 |
| --- | --- | --- |
| 模块数（`go list -m all`） | **30–60 个** | 上述 20 个 + mygo 自身 + MVS 选出的传递依赖 + CLI 包的依赖 |
| 下载流量 | **60–120 MiB** | 已知 33 MiB（13/20）+ 未知 7 个（约 20 MiB）+ mygo 模块 zip（含 Kotlin/Swift 插件与文档，估 5–20 MiB）+ 传递依赖 |
| 解压后 `GOMODCACHE` | **150–400 MiB** | 压缩包通常膨胀 2–4 倍 |
| 耗时 | **3–15 分钟** | 视链路与代理；以 `go mod download all` 的墙钟时间为准 |
| 内存 | < 1 GiB | `go mod tidy` 是轻任务，不涉及编译 |

**跑完可用这两条替换估算**（把输出写进汇报）：

```sh
du -sh "$(go env GOMODCACHE)"                       # 解压后体积
go list -m all | wc -l                              # 精确模块数
```

---

## 6. 当前阻塞：`go.sum` 无法在本机生成（最小操作与预计资源）

**阻塞事实**：本机没有安装任何 Go 工具链（`go`、`mygo` 都不存在），也没有 Docker/WSL/版本管理器提供的 Go，因此本轮**不可能**产出 `go.sum`，也**不手写哈希**替代。

**最小操作**（任选其一，都在本仓库之外执行）：

| 方案 | 操作 | 预计资源 |
| --- | --- | --- |
| A. 独立 CI 任务（推荐） | 在任一装了 Go 1.27.x 的 runner 上：`checkout` 冻结提交 → 设 `GOTOOLCHAIN=local`、`GOPROXY=https://proxy.golang.org,direct` → 跑 §3 的 1)–5) → 上传 `go.sum` 为 artifact → 汇报输出（`go version`、`go.sum` 的 `sha256`、`go list -m all` 行数、`go mod verify` 结果） | 1 个 job，5–15 分钟，60–120 MiB 流量，约 1 GiB 磁盘 |
| B. 另一台装了 Go 1.27.5 的机器 | `git clone` 到冻结提交 → 同上命令 → 把 `go.sum` 回传 | 同上，人工 10–20 分钟 |
| C. 审核侧本机装工具链 | 先装 Go（并由负责人授权），再同上 | 同上 + 安装工具链的时间 |

**拿到 `go.sum` 之后**：开发本地核对（§4 第 3 步）→ 单独提交 `go.sum`（必要时含 `go.mod` 的间接依赖行）→ 复审 → 新冻结 SHA 进验收记录。
在 `go.sum` 落地前后续任何"构建/播放"结论都不成立；`ACCEPTANCE.md` 的运行结论一律以审核侧构建为准。

---

## 7. 风险与替代（全部属**未验证**）

| 风险 | 影响 | 替代方案 | 状态 |
| --- | --- | --- | --- |
| `proxy.golang.org` 在 CI 环境不可达 | `go mod download all` 失败，拿不到 `go.sum` | ①换镜像：`GOPROXY=https://goproxy.cn,direct`（第三方镜像，需审核信任；`GOSUMDB` 仍为 `sum.golang.org`）；②自建 `athens` / Artifactory 代理，并把地址记进汇报 | 未验证 |
| 校验和数据库不可达（`GOSUMDB` 超时） | tidy 报 `sumdb` 相关错误 | 只有内网镜像无法回源时才 `GOSUMDB=off`；此时 `go.sum` 失去公共校验，**必须在汇报里写明并人工复核模块来源**。不要用 `GONOSUMDB` 全局关闭 | 未验证 |
| 用 `go mod vendor` 规避网络 | 会把 mygo 整个模块（含 Kotlin/Gradle/Swift 插件工程）复制进仓库，审阅面与仓库体积暴涨，且 **vendor 不能替代 `go.sum`** | 不采用；首轮只用 `go.sum` | 已评估，不采用 |
| 离线环境（无外网） | 无法一次性生成 | 在联网机器上 `go mod download all` 后把整个 `GOMODCACHE` 打包成镜像/缓存交付，并**同时记录 `go.sum` 的 sha256**；后续机器用 `GOMODCACHE` 指向该目录 + `GOFLAGS=-mod=mod` | 未验证 |
| `toolchain` 行或间接依赖被 tidy 改动 | `go.mod` 出现意料之外的 diff | 逐行审阅 `git diff -- go.mod`，只接受 `// indirect` 行；`tool`/`require` 的 mygo 版本不得变化 | 已写进 §3 第 3 步 |
| Go 1.27 系列内部补丁差异 | 极少见的工具链行为差异 | 汇报里必须写 `go version` 原文；如需严格复现，加 `toolchain go1.27.5` | 未验证 |

---

## 8. 未验证声明

本文件是**方案文档**，不是执行记录：文中所有命令**均未在本机执行**（本机没有 Go 工具链），模块数量、流量、耗时都是估算（§5 已标出哪些是实测样本）。`go.sum` 尚未存在，因此 `apps/android-mygo` 目前**不可编译**；这不属于代码缺陷，属于工具链/依赖生成前置条件缺失，处理方式见 §6。
