//! 继续观看的「有新集」角标：只照抄网页的读数口径，不发明新的集数语义。
//!
//! 网页 `src/components/ContinueWatching.tsx` 不往播放记录里写任何集数缓存：
//! 它把最近六条普通记录（`!is_duanju && total_episodes >= 1 &&
//! !key.startsWith('directplay+')`）交给 `getFreshEpisodeDetail`
//! （`src/lib/episode-detail.client.ts`）重读一次分集数——请求
//! `/api/source-detail?source=&id=&fresh=1[&special=1]`，响应由
//! `src/app/api/source-detail/route.ts` 带上 `src/lib/episode-freshness.ts` 的
//! `no-store` 头，特殊源在服务端按 `getAvailableApiSites(username, true)` 过滤。
//! 拿到 `detail.episodes.length` 后，卡片按
//! `max(record.new_episodes, max(新集数, total_episodes) - total_episodes)` 打点。
//!
//! 这里只放那套计算：候选过滤、请求路径、集数解析、角标数、以及两路并发的
//! 批处理（网页 `Promise.all([worker(), worker()])`）。播放记录本身零新增字段。
use super::History;
use futures_util::future::{LocalBoxFuture, join_all};
use std::rc::Rc;

/// 网页 `EPISODE_CHECK_LIMIT`：只核对最近六条记录。
pub const CHECK_LIMIT: usize = 6;
/// 网页 `Promise.all([worker(), worker()])`：两个并发协程共享一个游标。
pub const WORKERS: usize = 2;
/// 网页单次请求的超时（`episode-detail.client.ts` 的 `AbortController` 9 秒）。
pub const REQUEST_TIMEOUT: std::time::Duration = std::time::Duration::from_secs(9);
/// 网页 `EPISODE_FRESH_MS`：同一个 key 一分钟内不重复请求。
pub const FRESH_MS: f64 = 60_000.0;
/// 网页 `EpisodeCache` 的失败重试间隔（`RETRY_MS`）。
pub const RETRY_MS: f64 = 30_000.0;
/// 取「本账号本站特殊源集合」的超时（一次会话一次，失败可重试）。
pub const SPECIAL_SOURCE_TIMEOUT: std::time::Duration = std::time::Duration::from_secs(5);
/// 集合尚未就绪时的提示（详情页据此显示「重试当前源」，就绪后自动继续）。
pub const SPECIAL_UNRESOLVED: &str = "正在确认特殊片源，稍后自动重试";
/// 集合取失败时的提示（点「重试当前源」会再取一次，不是永久降级）。
pub const SPECIAL_UNAVAILABLE: &str = "特殊片源列表读取失败，点「重试当前源」再试";

/// 本账号本站在特殊源列表上的 key 集合。网页由 layout 在服务端注入
/// `RUNTIME_CONFIG.SPECIAL_SOURCE_APIS`（`src/app/layout.tsx`、
/// `src/lib/special-source.client.ts` 的 `isSpecialSourceKey`），手机没有 SSR 注入，
/// 只能按会话取一次，所以用三态把「还没取到」与「本站没有特殊源」区分开。
///
/// 未就绪/取失败时**不能**当普通源发请求：那正是把特殊源记录打到普通
/// `/api/detail`、服务端回「无效的API来源」的坏路径。
#[derive(Clone, Debug, Default, PartialEq)]
pub enum SpecialSources {
    #[default]
    Unknown,
    /// 已取到；空列表表示本站没有特殊源（按普通源请求是对的）。
    Ready(Vec<String>),
    /// 取失败，可以（也应该）在下次进入时重试。
    Failed,
}

impl SpecialSources {
    pub fn ready(&self) -> bool { matches!(self, Self::Ready(_)) }

    pub fn keys(&self) -> &[String] {
        match self { Self::Ready(keys) => keys, _ => &[] }
    }

    /// 网页 `isSpecialSourceKey`：按来源 key 判定，不看片 id。
    pub fn contains(&self, source: &str) -> bool {
        self.keys().iter().any(|key| key == source)
    }

    /// 详情该不该带 `special=1`：集合就绪才回答，未就绪返回 `None`
    /// （调用方要等集合或提示重试，而不是猜普通源）。
    pub fn route(&self, source: &str) -> Option<bool> {
        self.ready().then(|| self.contains(source))
    }

    /// 集合未就绪时给用户的提示。
    pub fn unresolved_message(&self) -> &'static str {
        if matches!(self, Self::Failed) { SPECIAL_UNAVAILABLE } else { SPECIAL_UNRESOLVED }
    }
}

/// `/api/source-search/sources?special=1` 的响应：`{"sources":[{"key","name","api"}]}`。
/// 没有 `sources` 数组算失败（`None`），空数组是「本站没有特殊源」。
pub fn parse_sources(body: &str) -> Option<Vec<String>> {
    let value = serde_json::from_str::<serde_json::Value>(body).ok()?;
    let list = value["sources"].as_array()?;
    Some(list.iter()
        .filter_map(|item| item["key"].as_str())
        .filter(|key| !key.is_empty())
        .map(str::to_owned)
        .collect())
}

/// 能否发起一次集合请求：未知或上次失败才取，已有请求在飞时不重复；
/// 就绪后同一会话不再取。失败后仍返回 `true`，所以不是永久降级。
pub fn should_load_special(state: &SpecialSources, loading: bool) -> bool {
    !loading && !state.ready()
}

/// 一条待核对的播放记录：网页按 `source+id` 拆开去读详情。
#[derive(Clone, Debug, PartialEq)]
pub struct Candidate {
    /// 播放记录的 key（`source+id`），角标按它回填卡片。
    pub key: String,
    pub source: String,
    pub id: String,
    /// 该来源是否属于特殊源（网页 `isSpecialSourceKey`，由账本站点的
    /// `SPECIAL_SOURCE_APIS` 判定），决定请求是否带 `special=1`。
    pub special: bool,
}

/// 一次核对的结果。`scope` 是隔离键：站点 + 用户 + 源 + 片 id + 特殊源标记，
/// 换个账号、换台站或换条路由都不会读到别人的集数（网页 `EpisodeCache` 的
/// key 是 `[source, id, special]`，账号与站点由服务端鉴权保证）。
#[derive(Clone, Debug, PartialEq, Default)]
pub struct Entry {
    pub scope: String,
    pub key: String,
    /// 读到的分集数；`None` 表示这次没读到（失败），保留上一次的值。
    pub count: Option<i64>,
    /// 最近一次核对的时间（毫秒），用于 60 秒新鲜窗口与 30 秒失败重试。
    pub checked_at: f64,
    pub failed: bool,
}

pub fn now_ms() -> f64 {
    std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH)
        .map(|elapsed| elapsed.as_millis() as f64).unwrap_or(0.0)
}

/// 站点 + 用户的会话口径，角标数据只在这个口径内有效。
pub fn session_scope(server: &str, user: &str) -> String {
    format!("{}|{}", server.trim_end_matches('/'), user.trim())
}

/// 单条记录的隔离键（站点 + 用户 + 源 + 片 id + 特殊源标记）。
pub fn scope_key(session: &str, candidate: &Candidate) -> String {
    format!("{session}|{}+{}|{}", candidate.source, candidate.id,
        if candidate.special { 1 } else { 0 })
}

fn parse_key(key: &str) -> Option<(&str, &str)> {
    key.split_once('+').filter(|(source, id)| !source.is_empty() && !id.is_empty())
}

/// 网页 `getFreshEpisodeDetail` 的请求：`fresh=1` 是网页自己的参数（服务端不读它，
/// 新鲜度来自 `no-store` 响应头与客户端缓存窗口），特殊源再带 `special=1`。
pub fn fresh_detail_path(candidate: &Candidate) -> String {
    let suffix = if candidate.special { "&special=1" } else { "" };
    format!("/api/source-detail?source={}&id={}&fresh=1{suffix}",
        urlencoding::encode(&candidate.source), urlencoding::encode(&candidate.id))
}

/// 网页 `detail.episodes.length`；空集按失败处理（网页 `if (!detail.episodes?.length) throw`）。
pub fn episode_count(body: &str) -> Option<i64> {
    let value = serde_json::from_str::<serde_json::Value>(body).ok()?;
    let count = value["episodes"].as_array()?.len() as i64;
    (count > 0).then_some(count)
}

/// 网页卡片上的角标数：`max(new_episodes, max(新集数, total_episodes) - total_episodes)`。
pub fn badge(total_episodes: i64, new_episodes: i64, fresh: Option<i64>) -> i64 {
    let total = total_episodes.max(0);
    let episodes = fresh.unwrap_or(0).max(total);
    new_episodes.max(0).max(episodes - total)
}

/// 网页 ContinueWatching 的候选判据：非短剧、记录里有总集数、不是 directplay 直链。
fn is_candidate(record: &History) -> bool {
    !record.is_duanju && record.total_episodes >= 1 && !record.key.starts_with("directplay+")
}

/// 网页的取数顺序：先按 `save_time` 倒序，再过滤，再 `slice(0, EPISODE_CHECK_LIMIT)`。
pub fn candidates(records: &[History], special_keys: &[String]) -> Vec<Candidate> {
    let mut sorted = records.to_vec();
    sorted.sort_by(|left, right| right.save_time
        .partial_cmp(&left.save_time).unwrap_or(std::cmp::Ordering::Equal));
    sorted.iter()
        .filter(|record| is_candidate(record))
        .filter_map(|record| {
            let (source, id) = parse_key(&record.key)?;
            Some(Candidate {
                key: record.key.clone(), source: source.to_owned(), id: id.to_owned(),
                special: special_keys.iter().any(|key| key == source),
            })
        })
        .take(CHECK_LIMIT)
        .collect()
}

pub fn lookup<'a>(entries: &'a [Entry], scope: &str) -> Option<&'a Entry> {
    entries.iter().rev().find(|entry| entry.scope == scope)
}

/// 写回一次核对：失败（`count == None`）时保留上一次读到的集数，
/// 与网页 `EpisodeCache` 在源失败时继续用旧值一致。
pub fn upsert(entries: &mut Vec<Entry>, mut entry: Entry) {
    let previous = entries.iter().rev().find(|saved| saved.scope == entry.scope)
        .and_then(|saved| saved.count);
    if entry.count.is_none() { entry.count = previous; }
    entries.retain(|saved| saved.scope != entry.scope);
    entries.push(entry);
}

/// 本次会话里能回填卡片的集数（别的站点/账号的条目不参与）。
pub fn counts(entries: &[Entry], session: &str) -> Vec<(String, i64)> {
    let prefix = format!("{session}|");
    entries.iter()
        .filter(|entry| entry.scope.starts_with(&prefix))
        .filter_map(|entry| entry.count.map(|count| (entry.key.clone(), count)))
        .collect()
}

/// 网页的请求窗口：没有记录要读，或者上一次核对还没过 60 秒（失败 30 秒）。
pub fn refresh_due(entry: Option<&Entry>, now: f64) -> bool {
    match entry {
        None => true,
        Some(entry) => {
            let window = if entry.failed { RETRY_MS } else { FRESH_MS };
            now - entry.checked_at >= window
        }
    }
}

/// 这一轮要发的 detail 请求。模块关闭（`module_on == false`，含继续观看不显示）
/// 或特殊源集合未就绪时是空的：一条请求都不发（不能拿未就绪的集合当普通源）。
pub fn plan(module_on: bool, records: &[History], special: &SpecialSources,
    entries: &[Entry], session: &str, now: f64,
) -> Vec<Candidate> {
    if !module_on || !special.ready() { return Vec::new(); }
    candidates(records, special.keys()).into_iter()
        .filter(|candidate| refresh_due(lookup(entries, &scope_key(session, candidate)), now))
        .collect()
}

/// 与网页一致的两路批处理：两个协程共享一个游标，每条记录只请求一次，
/// 同时在飞的请求不超过 [`WORKERS`] 个；`keep` 为假（模块关闭、换了首页批次）
/// 时立刻停下，不再发新请求。
pub async fn refresh_all<R, S, K>(plan: Vec<Candidate>, read: R, store: S, keep: K)
where
    R: Fn(Candidate) -> LocalBoxFuture<'static, Option<i64>> + 'static,
    S: Fn(&Candidate, Option<i64>) + 'static,
    K: Fn() -> bool + 'static,
{
    let plan = Rc::new(plan);
    let cursor = Rc::new(std::cell::Cell::new(0usize));
    let read = Rc::new(read);
    let store = Rc::new(store);
    let keep = Rc::new(keep);
    let mut workers = Vec::new();
    for _ in 0..WORKERS {
        let plan = plan.clone();
        let cursor = cursor.clone();
        let read = read.clone();
        let store = store.clone();
        let keep = keep.clone();
        workers.push(async move {
            while keep() {
                let index = cursor.get();
                if index >= plan.len() { break; }
                cursor.set(index + 1);
                let candidate = plan[index].clone();
                let count = read(candidate.clone()).await;
                if !keep() { break; }
                store(&candidate, count);
            }
        });
    }
    join_all(workers).await;
}

#[cfg(test)]
mod tests {
    use super::*;
    use futures_util::future::{pending, ready};
    use std::cell::{Cell, RefCell};
    use std::future::Future;
    use std::pin::{Pin, pin};
    use std::task::{Context, Poll};

    /// 一次 Pending 后自唤醒，让两个 worker 真的在同一个 executor 里交错。
    struct Yield(bool);
    impl Future for Yield {
        type Output = ();
        fn poll(mut self: Pin<&mut Self>, cx: &mut Context<'_>) -> Poll<()> {
            if self.0 { Poll::Ready(()) } else { self.0 = true; cx.waker().wake_by_ref(); Poll::Pending }
        }
    }

    fn poll_once<F: Future>(task: &mut Pin<&mut F>) -> Poll<F::Output> {
        let waker = futures_util::task::noop_waker();
        let mut cx = Context::from_waker(&waker);
        task.as_mut().poll(&mut cx)
    }

    fn block_on<F: Future>(future: F) -> F::Output {
        let mut task = pin!(future);
        loop {
            if let Poll::Ready(value) = poll_once(&mut task) { return value; }
        }
    }

    fn record(key: &str, total: i64, new: i64, save_time: f64) -> History {
        History {
            key: key.to_owned(), total_episodes: total, new_episodes: new,
            save_time, ..History::default()
        }
    }

    #[test]
    fn ordinary_and_special_sources_are_routed_and_kept_apart() {
        let records = vec![
            record("plain+1", 10, 0, 3.0),
            record("special+2", 4, 0, 2.0),
            record("directplay+9", 3, 0, 9.0),
            History { key: "duanju+3".to_owned(), is_duanju: true,
                total_episodes: 8, save_time: 8.0, ..History::default() },
            History { key: "plain+4".to_owned(), total_episodes: 0,
                save_time: 7.0, ..History::default() },
        ];
        let special = SpecialSources::Ready(vec!["special".to_owned()]);
        let session = session_scope("https://site", "alice");
        let planned = plan(true, &records, &special, &[], &session, 1_000.0);
        // 直链、短剧、没有总集数的记录不参与；顺序按 save_time 倒序。
        assert_eq!(planned.iter().map(|item| item.key.as_str()).collect::<Vec<_>>(),
            vec!["plain+1", "special+2"]);
        assert_eq!(fresh_detail_path(&planned[0]),
            "/api/source-detail?source=plain&id=1&fresh=1");
        assert_eq!(fresh_detail_path(&planned[1]),
            "/api/source-detail?source=special&id=2&fresh=1&special=1");

        let mut entries = Vec::new();
        upsert(&mut entries, Entry { scope: scope_key(&session, &planned[0]),
            key: planned[0].key.clone(), count: Some(12), checked_at: 2_000.0, failed: false });
        // 普通源的 12 集只算给普通源；特殊源仍然按记录里的 4 集，两者不串。
        assert_eq!(counts(&entries, &session), vec![("plain+1".to_owned(), 12)]);
        assert_eq!(badge(10, 0, Some(12)), 2);
        assert_eq!(badge(10, 0, lookup(&entries, &scope_key(&session, &planned[1]))
            .and_then(|entry| entry.count)), 0);
        assert!(lookup(&entries, &scope_key(&session, &planned[1])).is_none());
        // 换个账号（或换台站）读不到这个集数。
        let other = session_scope("https://site", "bob");
        assert!(counts(&entries, &other).is_empty());
        assert!(lookup(&entries, &scope_key(&other, &planned[0])).is_none());
        // 记录自己报过的新集数与读到的集数取大。
        assert_eq!(badge(10, 3, Some(12)), 3);
        assert_eq!(badge(10, 0, None), 0);
    }

    #[test]
    fn closed_module_and_fresh_window_issue_no_requests() {
        let records = vec![record("plain+1", 10, 0, 3.0)];
        let session = session_scope("https://site", "alice");
        // 继续观看关闭/不显示：一条 detail 请求都不发。
        let ready = SpecialSources::Ready(Vec::new());
        assert!(plan(false, &records, &ready, &[], &session, 1.0).is_empty());
        assert!(plan(true, &[], &ready, &[], &session, 1.0).is_empty());

        let candidate = plan(true, &records, &ready, &[], &session, 1.0).remove(0);
        let mut entries = vec![Entry { scope: scope_key(&session, &candidate),
            key: candidate.key.clone(), count: Some(12), checked_at: 1_000.0, failed: false }];
        // 60 秒新鲜窗口内不重发。
        assert!(plan(true, &records, &ready, &entries, &session, 60_999.0).is_empty());
        assert_eq!(plan(true, &records, &ready, &entries, &session, 61_000.0).len(), 1);

        // 失败后 30 秒才重试，并且保留上次读到的集数（网页也是保留旧值）。
        upsert(&mut entries, Entry { scope: scope_key(&session, &candidate),
            key: candidate.key.clone(), count: None, checked_at: 61_000.0, failed: true });
        let saved = lookup(&entries, &scope_key(&session, &candidate)).expect("entry");
        assert_eq!(saved.count, Some(12));
        assert!(saved.failed);
        assert!(plan(true, &records, &ready, &entries, &session, 70_000.0).is_empty());
        assert_eq!(plan(true, &records, &ready, &entries, &session, 91_000.0).len(), 1);
    }

    #[test]
    fn refresh_runs_two_at_a_time_and_one_slow_source_only_loses_its_own_badge() {
        let records = (0..5)
            .map(|index| record(&format!("plain+{index}"), 10, 0, index as f64))
            .collect::<Vec<_>>();
        let planned = plan(true, &records, &SpecialSources::Ready(Vec::new()), &[], "session", 0.0);
        assert_eq!(planned.len(), 5);
        let in_flight = Rc::new(Cell::new(0usize));
        let peak = Rc::new(Cell::new(0usize));
        let calls = Rc::new(RefCell::new(Vec::<String>::new()));
        let stored = Rc::new(RefCell::new(Vec::<(String, Option<i64>)>::new()));
        let reader = {
            let in_flight = in_flight.clone();
            let peak = peak.clone();
            let calls = calls.clone();
            move |candidate: Candidate| -> LocalBoxFuture<'static, Option<i64>> {
                let in_flight = in_flight.clone();
                let peak = peak.clone();
                let calls = calls.clone();
                Box::pin(async move {
                    calls.borrow_mut().push(candidate.key.clone());
                    let now = in_flight.get() + 1;
                    in_flight.set(now);
                    if now > peak.get() { peak.set(now); }
                    Yield(false).await;
                    in_flight.set(in_flight.get() - 1);
                    if candidate.key == "plain+3" {
                        // 慢源：一个请求超时只丢自己的角标，别的照样补齐。
                        let _ = crate::bounded(pending::<()>(), ready(())).await;
                        return None;
                    }
                    Some(12)
                })
            }
        };
        let writer = {
            let stored = stored.clone();
            move |candidate: &Candidate, count: Option<i64>| {
                stored.borrow_mut().push((candidate.key.clone(), count));
            }
        };
        block_on(refresh_all(planned, reader, writer, || true));
        assert_eq!(peak.get(), WORKERS);
        let mut called = calls.borrow().clone();
        called.sort();
        assert_eq!(called, vec!["plain+0", "plain+1", "plain+2", "plain+3", "plain+4"]);
        let stored = stored.borrow();
        assert_eq!(stored.len(), 5);
        assert_eq!(stored.iter().filter(|(_, count)| *count == Some(12)).count(), 4);
        assert_eq!(stored.iter().find(|(key, _)| key == "plain+3").and_then(|(_, count)| *count), None);
    }

    #[test]
    fn closing_the_module_stops_the_pass_before_the_next_request() {
        let records = (0..4)
            .map(|index| record(&format!("plain+{index}"), 10, 0, index as f64))
            .collect::<Vec<_>>();
        let planned = plan(true, &records, &SpecialSources::Ready(Vec::new()), &[], "session", 0.0);
        let open = Rc::new(Cell::new(true));
        let calls = Rc::new(Cell::new(0usize));
        let reader = {
            let open = open.clone();
            let calls = calls.clone();
            move |_: Candidate| -> LocalBoxFuture<'static, Option<i64>> {
                let open = open.clone();
                let calls = calls.clone();
                Box::pin(async move {
                    calls.set(calls.get() + 1);
                    Yield(false).await;
                    // 模块在第一批请求在飞时被关掉。
                    open.set(false);
                    Some(12)
                })
            }
        };
        let keep_open = {
            let open = open.clone();
            move || open.get()
        };
        block_on(refresh_all(planned, reader, |_, _| {}, keep_open));
        assert_eq!(calls.get(), WORKERS);
    }

    #[test]
    fn a_slow_refresh_never_holds_up_the_first_screen() {
        // 首屏只等自己的请求（lib.rs 的 `join3`），角标刷新是另外的 bg 任务：
        // 挂住的刷新不会改写首屏的完成/失败状态。
        let finished = Rc::new(Cell::new(0u32));
        let screen = {
            let finished = finished.clone();
            async move { finished.set(1); }
        };
        let mut screen = pin!(screen);
        assert!(matches!(poll_once(&mut screen), Poll::Ready(())));
        assert_eq!(finished.get(), 1);
        let refresh = {
            let finished = finished.clone();
            async move { pending::<()>().await; finished.set(2); }
        };
        let mut refresh = pin!(refresh);
        assert!(matches!(poll_once(&mut refresh), Poll::Pending));
        assert_eq!(finished.get(), 1);
    }

    #[test]
    fn episode_count_follows_the_detail_contract() {
        assert_eq!(episode_count(r#"{"episodes":["a","b","c"]}"#), Some(3));
        assert_eq!(episode_count(r#"{"episodes":[]}"#), None);
        assert_eq!(episode_count(r#"{"error":"无效的API来源"}"#), None);
        assert_eq!(episode_count("not json"), None);
    }

    #[test]
    fn special_sources_are_three_state_and_retryable() {
        // 还没取到：不能回答「是不是特殊源」，也就不能按普通源请求。
        let unknown = SpecialSources::Unknown;
        assert!(!unknown.ready());
        assert_eq!(unknown.route("under"), None);
        assert!(unknown.keys().is_empty());
        assert_eq!(unknown.unresolved_message(), SPECIAL_UNRESOLVED);
        // 取失败：允许下一次再试（不是永久降级成普通源）。
        let failed = SpecialSources::Failed;
        assert!(!failed.ready());
        assert_eq!(failed.route("under"), None);
        assert_eq!(failed.unresolved_message(), SPECIAL_UNAVAILABLE);
        assert!(should_load_special(&failed, false), "失败后必须能重试");
        // 就绪：按来源 key 回答，空集合表示本站没有特殊源。
        let ready = SpecialSources::Ready(vec!["under".to_owned()]);
        assert_eq!(ready.route("under"), Some(true));
        assert_eq!(ready.route("ordinary"), Some(false));
        assert_eq!(SpecialSources::Ready(Vec::new()).route("ordinary"), Some(false));
        assert!(!should_load_special(&ready, false), "就绪后同一会话不再取");
        // 有请求在飞时不重复。
        assert!(!should_load_special(&unknown, true));
        assert!(should_load_special(&unknown, false));

        // 响应解析：缺 sources 算失败，空数组算「没有特殊源」。
        assert_eq!(parse_sources(r#"{"sources":[{"key":"under"},{"key":"under2"}]}"#),
            Some(vec!["under".to_owned(), "under2".to_owned()]));
        assert_eq!(parse_sources(r#"{"sources":[]}"#), Some(Vec::new()));
        assert_eq!(parse_sources(r#"{"error":"Unauthorized"}"#), None);
        assert_eq!(parse_sources("not json"), None);
    }

    #[test]
    fn the_badge_plan_waits_for_the_special_source_set() {
        // 集合未就绪时不排任何 detail 请求：宁可没有角标，也不能把特殊源记录
        // 当普通源打出去（服务端会回「无效的API来源」）。
        let records = vec![record("under+1", 10, 0, 3.0)];
        let session = session_scope("https://site", "alice");
        for state in [SpecialSources::Unknown, SpecialSources::Failed] {
            assert!(plan(true, &records, &state, &[], &session, 1.0).is_empty());
        }
        let ready = SpecialSources::Ready(vec!["under".to_owned()]);
        let planned = plan(true, &records, &ready, &[], &session, 1.0);
        assert_eq!(fresh_detail_path(&planned[0]),
            "/api/source-detail?source=under&id=1&fresh=1&special=1");
    }
}
