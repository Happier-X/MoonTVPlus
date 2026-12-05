Batch 3 已完成本地实现与提交，按你的要求停止，没有开始批 5。

**提交**
- `93e21d92f42a3c658ddef38e838a6a8c7a70e7bc` — `feat(nsh-rust): complete category browsing and pagination`
- `e076cccf9ff7460ea48d6f1fb397a4809e9716ea` — `docs(nsh-rust): record batch 3 category browsing`

**实际改动**
- `apps/nsh-rust/src/browse.rs`（新增，约 292 行）：分类浏览状态/请求、四类筛选胶囊、分批加载、空/错误/重试及滚动偏移状态。使用 NSH 0.6.1；豆瓣请求只发 `kind=movie|tv`，从 route 的 `{code,message,list}` 读数据；不新增 TTL 缓存。
- `apps/nsh-rust/src/lib.rs`（净减 82 行）：替换原先最简分类页和临时列表状态，接入新浏览控制器，并保留批 4 的详情链路。
- `apps/nsh-rust/BATCH3.md`（新增，41 行）：记录接口边界、验收清单、未完成项和批 5 计划。

**批 3 落实情况**
- 四类入口和主要一级/二级横滑胶囊；切筛选会清首屏、旧请求按 revision 丢弃。
- 有首屏/追加加载状态，分别显示错误并可重试；每页请求 25 条、追加时按 ID 去重，并提供加载更多。
- 浏览控制器跨详情页面保存列表、筛选和偏移；按服务器地址防止复用另一服务器的列表。
- 动漫日历提供周一至周日选择；番剧/剧场版提供基础推荐入口。
- 尚未完整移植网页的动漫地区/年份/平台/排序/标签多级筛选；日历不可分页。接口响应不提供总数/游标，以满页判断能否继续，因此短于 25 条但服务端仍有后续的边界情况无法可靠识别。首页短剧/即将上映等来源不在这次补齐范围。详情返回偏移与分类内容还需用户运行时确认。

**静态检查（不是运行验收）**
- `cargo check --manifest-path apps/nsh-rust/Cargo.toml --offline`：成功，约 2.1 秒。存在三条 dead-code 警告：`proxy.rs::STORE`、`proxy.rs::reset_image_stats`、`search.rs::SearchSnapshot::result_count`。
- `git diff --check`：成功。
- 没有运行测试、浏览器、服务、模拟器、截图、Android 编译或打包；不代表运行时/UI 已验证。

**建议人工验收**：四分类切换与筛选、快速切换时旧响应不覆盖、连续加载更多/重复情况、首屏与追加失败重试、详情返回后筛选列表和滚动偏移、动漫工作日选择、浅/深色与窄屏横滑。

**工作区遗留**：仅 `apps/nsh-rust/src/proxy.rs` 仍有原先未提交的 Referer 修改（Referer 选择函数及相关测试）；保留原样，未纳入这两次提交，未运行其测试。

**批 5 计划（未开始）**：在你验收后再授权：实现播放/暂停、时间与 seek、错误重试；续播位置存取和进度上报；解析 HLS master 变体并提供 `quality` 清晰度切换，切档后 seek 回原位置；单码率不显示虚构档位。不顺带做弹幕、后台播放、PiP 或 JNI。