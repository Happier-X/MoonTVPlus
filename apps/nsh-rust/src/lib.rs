//! MoonTVPlus pure-Rust app: batches 1–8 (playback, library, settings and updates).

mod account;
mod admin_users;
mod browse;
mod cast;
mod cast_relay;
mod danmaku;
mod detail;
mod duanju;
mod episodes;
mod install;
mod keep_awake;
mod library;
mod live;
mod notifications;
mod orientation;
mod offline;
mod playback;
mod recommendations;
mod proxy;
mod search;
mod update;
mod watch_room;
use std::future::Future;
use std::pin::pin;
use std::time::Duration;

use futures_util::future::{Either, join3, join_all, select};
use nsh_base::theme;
use nsh_core::element::{Owner, input};
use nsh_core::platform::Appearance;
use nsh_core::prelude::*;
use nsh_core::storage::Storage;
use serde_json::json;

const DEFAULT_SERVER: &str = "https://tv.370125.xyz";

/// The Android views this app registers (`#[native_components]`): the player
/// mounts `keep-awake` so the system does not sleep the screen mid-episode.
#[cfg(target_os = "android")]
#[nsh_core::element::native_components(android)]
fn android_components(components: &nsh::Components) {
    components.register("keep-awake", keep_awake::factory());
    components.register("orientation", orientation::factory());
}

/// Runs `future` as a background task that no page owns.
///
/// A task made with `spawn` ends with the owner it was made under, and a page
/// handler's owner dies with its page: a request started from a button that
/// then navigates away is dropped before it answers, leaving the screen that
/// asked for it loading forever. Work that must answer keeps its own owner.
pub fn bg<F: Future<Output = ()> + 'static>(future: F) {
    Owner::detached().run(move || {
        spawn(future);
    });
}

fn take_signal<T: Clone + PartialEq + 'static>(value: Signal<Option<T>>) -> Option<T> {
    let current = value.get_untracked();
    value.set(None);
    current
}

const PAGE_TIMEOUT: Duration = Duration::from_secs(30);
const TIMEOUT_ERROR: &str = "操作超时（30 秒），请检查网络后重试";

/// The losing future is dropped *inside* this helper, before cleanup can write
/// signals. A timed-out operation is never left running in another task.
async fn bounded<F: Future>(future: F, deadline: impl Future<Output = ()>) -> Result<F::Output, ()> {
    let future = pin!(future);
    let deadline = pin!(deadline);
    match select(future, deadline).await {
        Either::Left((value, _)) => Ok(value),
        Either::Right(_) => Err(()),
    }
}

fn bg_bounded(future: impl Future<Output = ()> + 'static, on_timeout: impl FnOnce() + 'static) {
    bg(async move {
        if bounded(future, timer(PAGE_TIMEOUT)).await.is_err() {
            on_timeout();
        }
    });
}

#[cfg(test)]
mod timeout_tests {
    use super::bounded;
    use std::{cell::Cell, future::{pending, ready, Future}, rc::Rc, task::{Context, Poll}};

    #[test]
    fn timeout_drops_operation_before_cleanup_and_retry() {
        struct Dropped(Rc<Cell<bool>>);
        impl Drop for Dropped {
            fn drop(&mut self) { self.0.set(true); }
        }
        let dropped = Rc::new(Cell::new(false));
        let late_write = Rc::new(Cell::new(false));
        let guard = Dropped(dropped.clone());
        let operation_late_write = late_write.clone();
        let operation = async move {
            let _guard = guard;
            pending::<()>().await;
            operation_late_write.set(true);
        };
        let mut task = std::pin::pin!(bounded(operation, ready(())));
        let mut cx = Context::from_waker(futures_util::task::noop_waker_ref());
        assert!(matches!(task.as_mut().poll(&mut cx), Poll::Ready(Err(()))));
        // The wrapper is still alive: cleanup can already observe cancellation.
        assert!(dropped.get());
        assert!(!late_write.get());
        let mut retry = std::pin::pin!(bounded(ready(42), pending()));
        assert!(matches!(retry.as_mut().poll(&mut cx), Poll::Ready(Ok(42))));
    }

    #[test]
    fn one_deadline_covers_sequential_work() {
        let completed = Cell::new(0);
        let operation = async {
            ready(()).await;
            completed.set(1);
            pending::<()>().await;
            completed.set(2);
        };
        let mut task = std::pin::pin!(bounded(operation, ready(())));
        let mut cx = Context::from_waker(futures_util::task::noop_waker_ref());
        assert!(matches!(task.as_mut().poll(&mut cx), Poll::Ready(Err(()))));
        assert_eq!(completed.get(), 1);
    }
}

const ICON_SEARCH: ImageAsset = asset!("icons/search.svg");
const ICON_HOME: ImageAsset = asset!("icons/home.svg");
const ICON_FILM: ImageAsset = asset!("icons/film.svg");
const ICON_TV: ImageAsset = asset!("icons/tv.svg");
const ICON_CAT: ImageAsset = asset!("icons/cat.svg");
const ICON_CLOVER: ImageAsset = asset!("icons/clover.svg");
const ICON_MOON: ImageAsset = asset!("icons/moon.svg");
const ICON_SUN: ImageAsset = asset!("icons/sun.svg");
const ICON_LINK: ImageAsset = asset!("icons/link.svg");
const ICON_LIST: ImageAsset = asset!("icons/list.svg");
const ICON_BELL: ImageAsset = asset!("icons/bell.svg");
const ICON_CHEVRON: ImageAsset = asset!("icons/chevron-right.svg");
const ICON_PLAY: ImageAsset = asset!("icons/play.svg");
const ICON_PAUSE: ImageAsset = asset!("icons/pause.svg");
const ICON_NEXT: ImageAsset = asset!("icons/next.svg");
const ICON_BACK: ImageAsset = asset!("icons/back.svg");
const ICON_PREV: ImageAsset = asset!("icons/prev.svg");
const ICON_FULLSCREEN: ImageAsset = asset!("icons/fullscreen.svg");
const ICON_FULLSCREEN_EXIT: ImageAsset = asset!("icons/fullscreen_exit.svg");

/// The web layout is drawn for 390dp; each screen scales from that.
const BASE_WIDTH: f32 = 390.0;
const CONTENT_GUTTER: f32 = 16.0;
const POSTER_GAP: f32 = 8.0;

fn mobile_width() -> f32 {
    let insets = safe_area();
    (window().width.0 - insets.left.0 - insets.right.0).max(1.0)
}

fn poster_width(content_width: f32) -> f32 {
    ((content_width - 2.0 * POSTER_GAP) / 3.0).max(1.0)
}
/// The web brand green, used for the wordmark, the selected tab and the rating badge.
const BRAND: AdaptiveColor = AdaptiveColor::rgb(0x22C55E, 0x22C55E);
/// Rating tiers copied from the web `.mtv-rate` palette (hi / mid / lo).
const RATE_HI: AdaptiveColor = AdaptiveColor::rgb(0xFF8A3D, 0xFF8A3D);
const RATE_HI_INK: AdaptiveColor = AdaptiveColor::rgb(0x4A2600, 0x4A2600);
const RATE_MID: AdaptiveColor = AdaptiveColor::rgb(0xEC4899, 0xEC4899);
const RATE_LO: AdaptiveColor = AdaptiveColor::rgb(0x9FB0CC, 0x9FB0CC);
const RATE_LO_INK: AdaptiveColor = AdaptiveColor::rgb(0x20283A, 0x20283A);

#[native_module("moontvplus-rust/native")]
fn exports(registry: &mut Registry) {
    registry.assets(assets!());
    registry.register::<App>();
}

#[derive(Clone, PartialEq, Default)]
struct Movie {
    id: String,
    title: String,
    poster: String,
    rate: String,
    year: String,
    /// Watch progress 0..=1 for continue-watching cards (0 hides the bar).
    progress: f64,
    /// Source display name (`source_name`) for continue watching.
    source_name: String,
    /// Watched time rendered the way the web shows it (e.g. `2分47秒`).
    elapsed: String,
    /// Exact authenticated record for the continue-watching handoff.
    resume: Option<History>,
    /// Episodes the source gained since this record was written (0 hides the
    /// badge), as the web's continue-watching card shows it
    /// (`src/components/ContinueWatching.tsx`).
    new_episodes: i64,
    release_date: Option<String>,
}

#[derive(Clone, PartialEq)]
struct Row {
    id: String,
    title: String,
    kind: String,
    items: Vec<Movie>,
}

#[derive(Clone, PartialEq, Default)]
struct History {
    key: String,
    title: String,
    cover: String,
    year: String,
    index: f64,
    play_time: f64,
    total_time: f64,
    save_time: f64,
    source_name: String,
    /// Record fields the web writes too: the episode count the record was
    /// written against, the count it already reported as new, and whether the
    /// title is a short drama (kept out of the episode-count refresh).
    total_episodes: i64,
    new_episodes: i64,
    is_duanju: bool,
}

enum ApiError {
    AuthExpired,
    Network(String),
}

async fn send_once(request: HttpRequest) -> Result<(u16, String), String> {
    let http = pin!(fetch(request));
    let wait = pin!(timer(Duration::from_secs(15)));
    match select(http, wait).await {
        Either::Left((result, _)) => result.map(|response| (response.status(), response.text())),
        Either::Right(_) => Err("请求超时 15s".to_owned()),
    }
}

async fn send(
    server: &str,
    token: &str,
    path: &str,
    method: &str,
    body: Option<String>,
    auth: bool,
) -> Result<(u16, String), String> {
    let url = format!("{}{}", server.trim_end_matches('/'), path);
    let mut last = String::new();
    for attempt in 0..2 {
        let mut request = match method {
            "GET" => HttpRequest::get(url.clone()),
            "POST" => {
                let request = HttpRequest::post(url.clone(), body.clone().unwrap_or_default());
                request.header("Content-Type", "application/json")
            }
            other => {
                // DELETE keeps its payload in the body, as the site reads it.
                let mut request = HttpRequest::new(other, url.clone());
                if let Some(body) = body.clone() {
                    request = request.body(body);
                }
                request.header("Content-Type", "application/json")
            }
        };
        request = request.header("Accept", "*/*");
        if auth && !token.is_empty() {
            request = request.header("Authorization", format!("Bearer {token}"));
        }
        match send_once(request).await {
            Ok(result) => return Ok(result),
            Err(error) => last = error,
        }
        if attempt == 0 {
            timer(Duration::from_millis(600)).await;
        }
    }
    Err(last)
}

async fn refresh(server: &str, token: &str) -> Result<Option<String>, ApiError> {
    let url = format!("{}/api/auth/refresh", server.trim_end_matches('/'));
    let request = HttpRequest::post(url, String::new())
        .header("Accept", "*/*")
        .header("Authorization", format!("Bearer {token}"));
    match send_once(request).await {
        Ok((200, text)) => {
            if let Ok(json) = serde_json::from_str::<serde_json::Value>(&text) {
                if json["ok"].as_bool() == Some(true) {
                    if let Some(value) = json["token"].as_str() {
                        return Ok(Some(value.to_owned()));
                    }
                }
            }
            Ok(None)
        }
        Ok((401, _)) => Err(ApiError::AuthExpired),
        Ok((status, body)) => Err(ApiError::Network(format!("refresh HTTP {status}: {body}"))),
        Err(error) => Err(ApiError::Network(error)),
    }
}

/// A request with one refresh-and-retry for authenticated 401s.
/// Public endpoints never clear the session; only a failed refresh logs out.
async fn api(
    server: &str,
    token: &str,
    path: &str,
    method: &str,
    body: Option<String>,
    auth: bool,
) -> Result<(u16, String, Option<String>), ApiError> {
    let (status, text) = send(server, token, path, method, body.clone(), auth)
        .await
        .map_err(ApiError::Network)?;
    if status != 401 || !auth {
        return Ok((status, text, None));
    }
    match refresh(server, token).await? {
        Some(next) => {
            let (status, text) = send(server, &next, path, method, body, true)
                .await
                .map_err(ApiError::Network)?;
            if status == 401 {
                Err(ApiError::AuthExpired)
            } else {
                Ok((status, text, Some(next)))
            }
        }
        None => Err(ApiError::Network("刷新未返回新 token".to_owned())),
    }
}

async fn login(server: &str, user: &str, password: &str) -> Result<String, String> {
    let body = json!({ "username": user, "password": password }).to_string();
    let (status, text) = send(server, "", "/api/login", "POST", Some(body), false).await?;
    if status == 401 {
        return Err("用户名或密码错误".to_owned());
    }
    let json: serde_json::Value =
        serde_json::from_str(&text).map_err(|_| format!("HTTP {status}"))?;
    if status == 200 && json["ok"].as_bool() == Some(true) {
        if let Some(token) = json["token"].as_str() {
            return Ok(token.to_owned());
        }
    }
    Err(json["message"]
        .as_str()
        .or_else(|| json["error"].as_str())
        .unwrap_or("登录失败")
        .to_owned())
}

/// Shown when the site refused or lost a play-record write, so the failure is
/// visible and retryable instead of only reaching the log.
const RECORD_FAILED: &str = "记录保存失败，可重试";

/// `is_anime` as the web writes it: `/动画|動漫|动漫|anime|アニメ/i` over the CMS
/// `type_name`.
fn is_anime_type(type_name: &str) -> bool {
    let text = type_name.to_lowercase();
    !text.is_empty() && ["动画", "動漫", "动漫", "anime", "アニメ"]
        .iter().any(|word| text.contains(word))
}

/// `is_duanju` as the web writes it (`isDuanjuTypeName`), so a record written by
/// the phone routes to the vertical short-drama player on the web too.
fn is_duanju_type(type_name: &str) -> bool {
    let text = type_name.to_lowercase();
    !text.is_empty() && ["短剧", "短视频", "微短剧"]
        .iter().any(|word| text.contains(word))
}

fn save_play_record(server: &str, token: &str, selection: &detail::Selection, position: f64, duration: f64,
    failed: Signal<String>) {
    // Unknown native duration must never overwrite a valid site record with 1 second.
    if !position.is_finite() || !duration.is_finite()
        || position < 0.0 || duration <= 0.0 || position > duration { return; }
    let mut record = json!({
        "title": selection.info.title,
        "source_name": selection.info.source_name,
        "year": selection.info.year,
        "cover": selection.info.poster,
        "index": selection.index + 1,
        "total_episodes": selection.info.episodes.len(),
        "play_time": position.max(0.0),
        "total_time": duration,
        // Milliseconds, as the web client writes it, so both sort together.
        "save_time": std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH)
            .map(|value| value.as_millis() as f64).unwrap_or(0.0),
        // The web needs this required field to rebuild a record card; the phone
        // keeps the title it opened, which is what the card searches with.
        "search_title": selection.info.title,
        "is_anime": is_anime_type(&selection.info.type_name),
    });
    // The web omits `is_duanju` when it cannot tell, so a record the vertical
    // page marked stays marked; only a short-drama type name writes it here.
    if is_duanju_type(&selection.info.type_name) {
        record["is_duanju"] = json!(true);
    }
    let body = json!({
        "key": format!("{}+{}", selection.info.source, selection.info.id),
        "record": record,
    }).to_string();
    let server = server.to_owned();
    let token = token.to_owned();
    bg(async move {
        match api(&server, &token, "/api/playrecords", "POST", Some(body), true).await {
            Ok((200..=299, _, Some(next))) => {
                let _ = Storage::set_item("token", &next);
                if failed.get() == RECORD_FAILED { failed.set(String::new()); }
            }
            Ok((200..=299, _, None)) => {
                if failed.get() == RECORD_FAILED { failed.set(String::new()); }
            }
            Ok((status, text, _)) => {
                eprintln!("play record HTTP {status}: {text}");
                failed.set(RECORD_FAILED.to_owned());
            }
            Err(ApiError::AuthExpired) => {
                eprintln!("play record: session expired");
                failed.set(RECORD_FAILED.to_owned());
            }
            Err(ApiError::Network(error)) => {
                eprintln!("play record failed: {error}");
                failed.set(RECORD_FAILED.to_owned());
            }
        }
    });
}

fn save_session(server: &str, user: &str, token: &str) {
    let _ = Storage::set_item("server", server);
    let _ = Storage::set_item("username", user);
    let _ = Storage::set_item("token", token);
}

fn clear_session() {
    proxy::stop();
    let _ = Storage::remove_item("token");
    let _ = Storage::remove_item("username");
}

fn parse_movies(text: &str) -> Vec<Movie> {
    let Ok(json) = serde_json::from_str::<serde_json::Value>(text) else {
        return Vec::new();
    };
    let Some(list) = json["list"].as_array() else {
        return Vec::new();
    };
    list.iter()
        .map(|item| Movie {
            id: item["id"].as_str().unwrap_or_default().to_owned(),
            title: item["title"].as_str().unwrap_or_default().to_owned(),
            poster: item["poster"].as_str().unwrap_or_default().to_owned(),
            rate: item["rate"].as_str().unwrap_or_default().to_owned(),
            year: item["year"].as_str().unwrap_or_default().to_owned(),
            progress: 0.0,
            ..Movie::default()
        })
        .filter(|movie| !movie.title.is_empty())
        .collect()
}

fn parse_bangumi(text: &str) -> Vec<Movie> {
    let Ok(json) = serde_json::from_str::<serde_json::Value>(text) else {
        return Vec::new();
    };
    let Some(days) = json.as_array() else {
        return Vec::new();
    };
    // 首页「新番放送」只展示当天放送的番剧，与网页 `src/app/page.tsx` 的
    // `todayAnimes`（`weekday.en === 今天`）一致，而不是把一周平铺。
    const WEEKDAYS: [&str; 7] = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
    use chrono::Datelike;
    let today = WEEKDAYS[chrono::Local::now().weekday().num_days_from_sunday() as usize];
    let mut movies = Vec::new();
    for day in days {
        if day["weekday"]["en"].as_str() != Some(today) {
            continue;
        }
        let Some(items) = day["items"].as_array() else {
            continue;
        };
        for item in items {
            let images = &item["images"];
            let poster = ["large", "common", "medium", "small"]
                .iter()
                .find_map(|key| images[*key].as_str())
                .unwrap_or_default()
                .to_owned();
            if poster.is_empty() {
                continue;
            }
            let title = item["name_cn"]
                .as_str()
                .filter(|value| !value.is_empty())
                .or_else(|| item["name"].as_str())
                .unwrap_or_default()
                .to_owned();
            if title.is_empty() {
                continue;
            }
            let air_date = item["air_date"].as_str().unwrap_or_default();
            movies.push(Movie {
                id: item["id"].as_u64().map(|value| value.to_string()).unwrap_or_default(),
                title,
                poster,
                rate: item["rating"]["score"]
                    .as_f64()
                    .filter(|score| *score > 0.0)
                    .map(|score| format!("{score:.1}"))
                    .unwrap_or_default(),
                year: air_date.get(0..4).unwrap_or_default().to_owned(),
                progress: 0.0,
                ..Movie::default()
            });
        }
    }
    movies
}

fn parse_duanju(text: &str) -> Vec<Movie> {
    let Ok(json) = serde_json::from_str::<serde_json::Value>(text) else {
        return Vec::new();
    };
    let Some(list) = json["data"].as_array() else {
        return Vec::new();
    };
    list.iter()
        .map(|item| Movie {
            id: item["id"].as_str().unwrap_or_default().to_owned(),
            title: item["title"].as_str().unwrap_or_default().to_owned(),
            poster: item["poster"].as_str().unwrap_or_default().to_owned(),
            rate: String::new(),
            year: item["year"].as_str().unwrap_or_default().to_owned(),
            progress: 0.0,
            ..Movie::default()
        })
        .filter(|movie| !movie.title.is_empty() && !movie.poster.is_empty())
        .collect()
}

fn parse_upcoming(text: &str) -> Vec<Movie> {
    let Ok(json) = serde_json::from_str::<serde_json::Value>(text) else {
        return Vec::new();
    };
    let Some(list) = json["data"].as_array() else {
        return Vec::new();
    };
    let mut movies: Vec<Movie> = list
        .iter()
        .filter_map(|item| {
            let poster = item["poster_path"].as_str()?;
            Some(Movie {
                id: item["id"].as_u64().map(|value| value.to_string()).unwrap_or_default(),
                title: item["title"]
                    .as_str()
                    .or_else(|| item["name"].as_str())
                    .unwrap_or_default()
                    .to_owned(),
                poster: format!("https://image.tmdb.org/t/p/w500{poster}"),
                rate: item["vote_average"]
                    .as_f64()
                    .filter(|score| *score > 0.0)
                    .map(|score| format!("{score:.1}"))
                    .unwrap_or_default(),
                release_date: Some(item["release_date"].as_str().unwrap_or_default().to_owned()),
                year: item["release_date"]
                    .as_str()
                    .unwrap_or_default()
                    .get(0..4)
                    .unwrap_or_default()
                    .to_owned(),
                progress: 0.0,
                ..Movie::default()
            })
        })
        .collect();
    movies.sort_by(|a, b| a.release_date.cmp(&b.release_date));
    movies
}

/// Renders a duration the way the web's continue-watching cards do.
fn human_time(seconds: f64) -> String {
    let total = seconds.max(0.0) as i64;
    if total >= 3600 {
        format!("{}小时{}分", total / 3600, (total % 3600) / 60)
    } else if total >= 60 {
        format!("{}分{}秒", total / 60, total % 60)
    } else {
        format!("{total}秒")
    }
}

fn rating_style(rate: &str) -> (AdaptiveColor, AdaptiveColor) {
    match rate.parse::<f32>() {
        Ok(value) if value >= 8.0 => (RATE_HI, RATE_HI_INK),
        Ok(value) if value >= 6.5 => (RATE_MID, AdaptiveColor::rgb(0xFFFFFF, 0xFFFFFF)),
        _ => (RATE_LO, RATE_LO_INK),
    }
}

fn parse_history(text: &str) -> Vec<History> {
    let Ok(json) = serde_json::from_str::<serde_json::Value>(text) else {
        return Vec::new();
    };
    let Some(map) = json.as_object() else {
        return Vec::new();
    };
    let mut list: Vec<History> = map
        .iter()
        .map(|(key, value)| History {
            key: key.clone(),
            title: value["title"].as_str().unwrap_or_default().to_owned(),
            cover: value["cover"].as_str().unwrap_or_default().to_owned(),
            year: value["year"].as_str().unwrap_or_default().to_owned(),
            index: value["index"].as_f64().unwrap_or(0.0),
            play_time: value["play_time"].as_f64().unwrap_or(0.0),
            total_time: value["total_time"].as_f64().unwrap_or(0.0),
            save_time: value["save_time"].as_f64().unwrap_or(0.0),
            source_name: value["source_name"].as_str().unwrap_or_default().to_owned(),
            total_episodes: value["total_episodes"].as_i64().unwrap_or(0),
            new_episodes: value["new_episodes"].as_i64().unwrap_or(0),
            is_duanju: value["is_duanju"].as_bool().unwrap_or(false),
        })
        .filter(|item| !item.title.is_empty())
        .collect();
    list.sort_by(|a, b| b.save_time.partial_cmp(&a.save_time).unwrap_or(std::cmp::Ordering::Equal));
    list
}

/// Image URL through the local proxy, so the host can attach Authorization.
fn image_url(port: u16, site: &str, url: &str) -> String {
    if url.is_empty() || url.starts_with("asset:") {
        return url.to_owned();
    }
    // Douban and Bangumi reject hotlinks, so the site's image proxy (which sets
    // the right Referer) fetches them; the local proxy only adds the Bearer.
    let target = if url.contains("doubanio.com") || url.contains("bgm.tv") {
        format!(
            "{}/api/image-proxy?url={}",
            site.trim_end_matches('/'),
            urlencoding::encode(url)
        )
    } else {
        url.to_owned()
    };
    if port == 0 {
        return target;
    }
    format!(
        "http://127.0.0.1:{}/img?u={}",
        port,
        urlencoding::encode(&target)
    )
}

fn module_visible(id: &str, enabled: &[(String, bool)]) -> bool {
    enabled
        .iter()
        .find(|(key, _)| key == id)
        .map(|(_, value)| *value)
        .unwrap_or(true)
}

fn module_order(enabled: &[(String, bool)]) -> Vec<String> {
    match enabled.len() {
        0 => vec![
            "hotMovies".to_owned(),
            "hotDuanju".to_owned(),
            "bangumiCalendar".to_owned(),
            "hotTvShows".to_owned(),
            "hotVarietyShows".to_owned(),
            "upcomingContent".to_owned(),
        ],
        _ => enabled.iter().map(|(id, _)| id.clone()).collect(),
    }
}

#[component]
pub fn App() -> impl IntoElement {
    let saved_server = Storage::get_item("server").unwrap_or_else(|| DEFAULT_SERVER.to_owned());
    let saved_token = Storage::get_item("token").unwrap_or_default();
    let saved_user = Storage::get_item("username").unwrap_or_default();
    let saved_theme = Storage::get_item("theme").unwrap_or_else(|| "light".to_owned());

    let page = signal(if saved_token.is_empty() { "login" } else { "home" });
    let server = signal(saved_server);
    let username = signal(saved_user);
    let password = signal(String::new());
    let token = signal(saved_token);
    let busy = signal(false);
    let message = signal(String::new());
    let error = signal(String::new());
    let dark = signal(saved_theme == "dark");
    let proxy_port = signal(0_u16);

    let movies = signal(Vec::<Movie>::new());
    let duanju = signal(Vec::<Movie>::new());
    let bangumi = signal(Vec::<Movie>::new());
    let tv_shows = signal(Vec::<Movie>::new());
    let variety = signal(Vec::<Movie>::new());
    let upcoming = signal(Vec::<Movie>::new());
    let history = signal(Vec::<History>::new());
    // Continue-watching badges read the newest records' episode counts from the
    // site, exactly as the web's ContinueWatching does; every result is stored
    // under 站点+用户+源+片 id+特殊源 so no account, site or route can see another's.
    let episode_entries = signal(Vec::<episodes::Entry>::new());
    // 本账号本站的特殊源集合（等价网页 layout 注入的 RUNTIME_CONFIG.SPECIAL_SOURCE_APIS，
    // `src/lib/special-source.client.ts`）。三态：未取到 / 就绪 / 取失败可重试；
    // 未就绪时继续观看的角标与「从记录点开详情」都不发请求（不猜普通源）。
    let special_sources = signal(episodes::SpecialSources::Unknown);
    let special_loading = signal(false);
    // The refresh pass in flight; a newer pass or a closed module stops it.
    let episode_pass = signal(0_u64);
    let search_query = signal(Storage::get_item("last_search").unwrap_or_default());
    let search_state = signal(search::SearchSnapshot::default());
    let search_origin = signal("home");
    let home_offset = signal(0.0_f32);
    let search_offset = signal(0.0_f32);
    let home_tools = signal(false);
    let mut initial_search_display = search::DisplayOptions::default();
    initial_search_display.list = Storage::get_item("search_result_display").as_deref() == Some("list");
    let search_display = signal(initial_search_display);
    let search_running = signal(false);
    let search_history = search::History::new(server.clone(), token.clone());
    let search_suggestions = signal(Vec::<String>::new());
    let suggest_revision = signal(0_u64);
    let modules = signal(Vec::<(String, bool)>::new());
    let home_loading = signal(false);
    let home_revision = signal(0_u64);
    let home_continue = signal(true);
    let search_preferences_loaded = signal(false);
    // The site's 评论 switch, and whether the app already asked for it.
    let comments_on = signal(true);
    let announcement = signal(None::<(String, Option<String>)>);
    let session_announcements = signal(std::collections::HashSet::<String>::new());
    let danmaku_default = signal(true);
    let direct_entry = signal(false);
    let registration = signal(false);
    let telegram_sign_in = signal(false);
    let recommendations_on = signal(false);
    let tvbox = signal(false);
    let admin = admin_users::Controller::new(server.clone(), token.clone(), username.clone());
    let offline = offline::Controller::new(server.clone(), token.clone());
    let watch_room = watch_room::Controller::new(server.clone(), token.clone(), username.clone());
    let live_on = signal(false);
    let live = live::Controller::new(server.clone(), token.clone(), false);
    let web_live_on = signal(false);
    let web_live = live::Controller::new(server.clone(), token.clone(), true);
    let recommendations = recommendations::Controller::new(server.clone(), token.clone());
    let config_asked = signal(false);
    // 取「本账号本站特殊源集合」：网页靠 layout 服务端注入，手机没有 SSR 注入，
    // 只能按会话取一次（`/api/source-search/sources?special=1`，与特殊源页同一接口）。
    // 失败写 `Failed`，下次进入详情或首页加载会再试，不会永久降级成普通源。
    let load_special_sources = {
        let server = server.clone();
        let token = token.clone();
        let username = username.clone();
        let special = special_sources.clone();
        let loading = special_loading.clone();
        let loader: std::rc::Rc<dyn Fn()> = std::rc::Rc::new(move || {
            if !episodes::should_load_special(&special.get_untracked(), loading.get_untracked()) { return; }
            let target = server.get_untracked();
            let session = token.get_untracked();
            let account = username.get_untracked();
            if target.is_empty() || session.is_empty() { return; }
            loading.set(true);
            let special = special.clone();
            let loading = loading.clone();
            let token_signal = token.clone();
            let site = server.clone();
            let user = username.clone();
            bg(async move {
                let read = bounded(
                    api(&target, &session, "/api/source-search/sources?special=1", "GET", None, true),
                    timer(episodes::SPECIAL_SOURCE_TIMEOUT)).await;
                // 换站/换号/退出登录后迟到的响应不写回。
                if site.get_untracked() != target || user.get_untracked() != account
                    || token_signal.get_untracked().is_empty() {
                    loading.set(false);
                    return;
                }
                let state = match read {
                    Ok(Ok((status, text, next))) if (200..=299).contains(&status) => {
                        if let Some(next) = next.filter(|_| token_signal.get_untracked() == session) {
                            token_signal.set(next.clone());
                            let _ = Storage::set_item("token", &next);
                        }
                        episodes::parse_sources(&text).map(episodes::SpecialSources::Ready)
                    }
                    // 站点没有这个路由（老站点）：它也没有特殊源页，等价于「本站没有
                    // 特殊源」，不是取失败——否则会把所有普通源的记录点开也卡住。
                    Ok(Ok((404, _, _))) => Some(episodes::SpecialSources::Ready(Vec::new())),
                    // 网络/超时/5xx/格式错误：`Failed`，下次还能再来一次。
                    _ => None,
                };
                special.set(state.unwrap_or(episodes::SpecialSources::Failed));
                loading.set(false);
            });
        });
        loader
    };
    let mut details = detail::Controller::new(server.clone(), token.clone(), username.clone(), page.clone(),
        proxy_port.clone(), special_sources.clone(), load_special_sources.clone());
    details.comments_enabled = comments_on.clone();
    let detail_origin = signal("home");
    let browse = browse::Controller::new(server.clone(), token.clone(), page.clone());
    let short_drama = duanju::Controller::new(server.clone(), token.clone(), page.clone(), "duanju");
    let source_catalog = duanju::Controller::new(server.clone(), token.clone(), page.clone(), "source-search");
    let special_catalog = duanju::Controller::new(server.clone(), token.clone(), page.clone(), "special-source");
    let stage = signal("idle".to_owned());
    let refreshing = signal(false);
    let rows = signal(Vec::<Row>::new());
    // One confirmation dialog for every destructive action.
    let confirm = signal("");
    let library = library::Controller::new(
        server.clone(),
        token.clone(),
        username.clone(),
        page.clone(),
        proxy_port.clone(),
        history.clone(),
        rows.clone(),
        confirm.clone(),
        message.clone(),
    );
    let notifications = notifications::Controller::new(server.clone(), token.clone(), page.clone());
    let update_notice = signal(String::new());
    let update = update::Controller::new(server.clone(), update_notice.clone());
    let download = install::Download::new();
    let scale = signal(1.0_f32);
    effect(move || {
        let width = window().width.0;
        if width > 0.0 {
            scale.set((width / BASE_WIDTH).clamp(0.85, 1.6));
        }
    });

    let theme_watch = dark.clone();
    effect(move || {
        set_color_scheme(if theme_watch.get() { Appearance::Dark } else { Appearance::Light });
    });

    let toggle_theme = {
        let dark = dark.clone();
        move || {
            let next = !dark.get();
            dark.set(next);
            let _ = Storage::set_item("theme", if next { "dark" } else { "light" });
        }
    };

    // One proxy for both images and playback.
    let proxy_watch_server = server.clone();
    let proxy_watch_token = token.clone();
    let proxy_watch_page = page.clone();
    let proxy_watch_port = proxy_port.clone();
    effect(move || {
        if page_get(&proxy_watch_page) == "login" {
            return;
        }
        if proxy_watch_port.get() > 0 {
            return;
        }
        if let Ok(port) = proxy::ensure(proxy_watch_server.get(), proxy_watch_token.get()) {
            proxy_watch_port.set(port);
        }
    });

    // One silent update check per launch, after the first signed-in screen.
    let update_started = signal(false);
    let update_watch = update.clone();
    let update_page = page.clone();
    effect(move || {
        if update_started.get() || page_get(&update_page) == "login" {
            return;
        }
        update_started.set(true);
        update_watch.check_silently();
    });

    // The search page lists the site's keywords while it is idle; load them
    // once per visit, after the token is known.
    let history_visit = signal(false);
    let history_page = page.clone();
    let history_controller = search_history.clone();
    let leave_suggestions = search_suggestions.clone();
    effect(move || {
        let on_search = page_get(&history_page) == "search";
        if on_search && !history_visit.get() && !history_controller.token_empty() {
            history_visit.set(true);
            history_controller.load();
        } else if !on_search && history_visit.get() {
            history_visit.set(false);
            // Suggestions belong to the box that asked for them.
            leave_suggestions.set(Vec::new());
        }
    });

    // 我的 shows the unread pill, so the count is fetched once per visit.
    let me_visit = signal(false);
    let me_page = page.clone();
    let me_notifications = notifications.clone();
    effect(move || {
        if page_get(&me_page) == "me" {
            if !me_visit.get() {
                me_visit.set(true);
                me_notifications.refresh_badge();
            }
        } else if me_visit.get() {
            me_visit.set(false);
        }
    });

    // 继续观看卡片的重建（只重建那一行）：网页拿到新集数后就地 setState，
    // 首页其它行不动；首屏与错误提示也不因它改变。
    let publish_history_row = {
        let history = history.clone();
        let entries = episode_entries.clone();
        let rows = rows.clone();
        let home_continue = home_continue.clone();
        let server = server.clone();
        let username = username.clone();
        std::rc::Rc::new(move || {
            if !home_continue.get_untracked() { return; }
            let session = episodes::session_scope(
                &server.get_untracked(), &username.get_untracked());
            let counts = episodes::counts(&entries.get_untracked(), &session);
            let row = library::history_row(&history.get_untracked(), &counts);
            rows.update(|list| {
                match list.iter().position(|item| item.kind == "history") {
                    Some(index) => match row.clone() {
                        Some(row) => list[index] = row,
                        None => { list.remove(index); }
                    },
                    None => if let Some(row) = row.clone() { list.insert(0, row) },
                }
            });
        })
    };

    // 首页首屏完成之后才排的角标刷新：网页 ContinueWatching 的第二次请求同样
    // 不参与首屏渲染，两个协程并发、单请求 9 秒超时、失败只保留记录里的集数。
    let refresh_episode_counts = {
        let server = server.clone();
        let token = token.clone();
        let username = username.clone();
        let history = history.clone();
        let entries = episode_entries.clone();
        let special_sources = special_sources.clone();
        let load_special = load_special_sources.clone();
        let pass = episode_pass.clone();
        let home_continue = home_continue.clone();
        let home_revision = home_revision.clone();
        let publish = publish_history_row.clone();
        let refresh: std::rc::Rc<dyn Fn()> = std::rc::Rc::new(move || {
            // 模块关闭/不显示，或没有记录：一条 detail 请求都不发。
            if !home_continue.get_untracked() || history.get_untracked().is_empty() { return; }
            let server_value = server.get_untracked();
            let user_value = username.get_untracked();
            let token_value = token.get_untracked();
            if server_value.is_empty() || user_value.is_empty() || token_value.is_empty() { return; }
            let session = episodes::session_scope(&server_value, &user_value);
            let revision = home_revision.get_untracked();
            let generation = pass.get_untracked().wrapping_add(1);
            pass.set(generation);
            let go_on = {
                let pass = pass.clone();
                let home_continue = home_continue.clone();
                let home_revision = home_revision.clone();
                move || pass.get_untracked() == generation
                    && home_continue.get_untracked()
                    && home_revision.get_untracked() == revision
            };
            let read = {
                let server = server.clone();
                let token = token.clone();
                move |candidate: episodes::Candidate|
                    -> futures_util::future::LocalBoxFuture<'static, Option<i64>> {
                    let server = server.clone();
                    let token = token.clone();
                    Box::pin(async move {
                        let path = episodes::fresh_detail_path(&candidate);
                        let sent = token.get_untracked();
                        let server_value = server.get_untracked();
                        let response = bounded(
                            api(&server_value, &sent, &path, "GET", None, true),
                            timer(episodes::REQUEST_TIMEOUT)).await;
                        match response {
                            Ok(Ok((status, text, next))) if (200..=299).contains(&status) => {
                                // 只在没有别的请求换过 token 时写回，别把新 token 退回旧的。
                                if let Some(next) = next.filter(|_| token.get_untracked() == sent) {
                                    token.set(next.clone());
                                    let _ = Storage::set_item("token", &next);
                                }
                                episodes::episode_count(&text)
                            }
                            // 失败静默：网页 catch 里也保留播放记录里的旧集数。
                            _ => None,
                        }
                    })
                }
            };
            let store = {
                let entries = entries.clone();
                let publish = publish.clone();
                let session = session.clone();
                move |candidate: &episodes::Candidate, count: Option<i64>| {
                    let entry = episodes::Entry {
                        scope: episodes::scope_key(&session, candidate),
                        key: candidate.key.clone(),
                        count,
                        checked_at: episodes::now_ms(),
                        failed: count.is_none(),
                    };
                    entries.update(|list| episodes::upsert(list, entry.clone()));
                    publish();
                }
            };
            let keep = go_on.clone();
            let history_signal = history.clone();
            let entries_signal = entries.clone();
            let kick_special = load_special.clone();
            bg(async move {
                // 特殊源集合没就绪就先取（会话内一次，失败可再试）；就绪后由
                // 下面的 effect 重排这一轮。未就绪时绝不按普通源发 detail。
                if !special_sources.get_untracked().ready() {
                    (*kick_special)();
                    return;
                }
                if !go_on() { return; }
                let planned = episodes::plan(
                    home_continue.get_untracked(),
                    &history_signal.get_untracked(),
                    &special_sources.get_untracked(),
                    &entries_signal.get_untracked(),
                    &session,
                    episodes::now_ms());
                if planned.is_empty() { return; }
                episodes::refresh_all(planned, read, store, keep).await;
            });
        });
        refresh
    };

    // 特殊源集合就绪后补一轮角标：首屏那次可能因为集合还没到而整轮跳过。
    {
        let special = special_sources.clone();
        let refresh = refresh_episode_counts.clone();
        effect(move || {
            if !special.get().ready() { return; }
            (*refresh)();
        });
    }

    let load_home = {
        let server = server.clone();
        let token = token.clone();
        let movies = movies.clone();
        let duanju = duanju.clone();
        let bangumi = bangumi.clone();
        let tv_shows = tv_shows.clone();
        let variety = variety.clone();
        let upcoming = upcoming.clone();
        let history = history.clone();
        let episode_entries = episode_entries.clone();
        let refresh_episode_counts = refresh_episode_counts.clone();
        let modules = modules.clone();
        let loading = home_loading.clone();
        let error = error.clone();
        let page = page.clone();
        let proxy_port = proxy_port.clone();
        let username = username.clone();
        let message = message.clone();
        let stage = stage.clone();
        let rows = rows.clone();
        move || {
            if loading.get() {
                return;
            }
            loading.set(true);
            error.set(String::new());
            let request = home_revision.get_untracked().wrapping_add(1);
            home_revision.set(request);
            let server_value = server.get();
            let token_value = token.get();
            let token = token.clone();
            let movies = movies.clone();
            let duanju = duanju.clone();
            let bangumi = bangumi.clone();
            let tv_shows = tv_shows.clone();
            let variety = variety.clone();
            let upcoming = upcoming.clone();
            let history = history.clone();
            let episode_entries = episode_entries.clone();
            let refresh_episodes = refresh_episode_counts.clone();
            let load_special = load_special_sources.clone();
            let home_server = server.clone();
            let home_user = username.clone();
            let modules = modules.clone();
            let loading = loading.clone();
            let error = error.clone();
            let page = page.clone();
            let proxy_port = proxy_port.clone();
            let username = username.clone();
            let message = message.clone();
            let stage_inner = stage.clone();
            let rows_inner = rows.clone();
            let timeout_loading = loading.clone();
            let timeout_error = error.clone();
            let timeout_stage = stage_inner.clone();
            bg_bounded(async move {
                stage_inner.set("start".to_owned());
                let publish_rows = || {
                    let mut list = Vec::new();
                    if home_continue.get_untracked() {
                        let session = episodes::session_scope(
                            &home_server.get_untracked(), &home_user.get_untracked());
                        let counts = episodes::counts(&episode_entries.get_untracked(), &session);
                        if let Some(row) = library::history_row(&history.get(), &counts) {
                            list.push(row);
                        }
                    }
                    let modules = modules.get();
                    let configured = module_order(&modules);
                    let mut candidates = [
                        ("hotMovies", "热门电影", movies.get(), "movie"),
                        ("hotDuanju", "热播短剧", duanju.get(), "duanju"),
                        ("bangumiCalendar", "新番放送", bangumi.get(), "anime"),
                        ("hotTvShows", "热门剧集", tv_shows.get(), "tv"),
                        ("hotVarietyShows", "热门综艺", variety.get(), "show"),
                        ("upcomingContent", "即将上映", upcoming.get(), "upcoming"),
                    ];
                    candidates.sort_by_key(|(id, _, _, _)| {
                        configured.iter().position(|key| key == *id).unwrap_or(99)
                    });
                    for (id, title, items, kind) in candidates {
                        if !items.is_empty() && module_visible(id, &modules) {
                            list.push(Row {
                                id: id.to_owned(),
                                title: title.to_owned(),
                                kind: kind.to_owned(),
                                items,
                            });
                        }
                    }
                    rows_inner.set(list);
                };

                let settings_future = async {
                    // Layout settings are optional: a 401 or a closed sync keeps defaults.
                    if let Ok(Ok((200, text, _))) = bounded(
                        api(&server_value, &token_value, "/api/local-settings-sync", "GET", None, true),
                        timer(Duration::from_secs(5)),
                    ).await
                    {
                        if home_revision.get_untracked() != request { return; }
                        if let Ok(json) = serde_json::from_str::<serde_json::Value>(&text) {
                            let data = &json["payload"]["data"];
                            let preference = |key: &str| match data[key].as_str() {
                                Some("true") => Some(true),
                                Some("false") => Some(false),
                                _ => None,
                            };
                            home_continue.set(preference("homeContinueWatchingEnabled").unwrap_or(true));
                            if !search_preferences_loaded.get_untracked() {
                                search_preferences_loaded.set(true);
                                if search_state.get_untracked().query.is_empty() {
                                    search_display.update(|display| {
                                        if let Some(aggregate) = preference("defaultAggregateSearch") {
                                            display.all = !aggregate;
                                        }
                                        if let Some(exact) = preference("exactSearch") {
                                            display.exact = exact;
                                        }
                                    });
                                }
                            }
                            if let Some(items) = data["homeModules"].as_str() {
                                if let Ok(list) = serde_json::from_str::<serde_json::Value>(items) {
                                    if let Some(array) = list.as_array() {
                                        let mut ordered: Vec<(f64, String, bool)> = array
                                            .iter()
                                            .filter_map(|item| {
                                                let id = item["id"].as_str()?.to_owned();
                                                Some((
                                                    item["order"].as_f64().unwrap_or(0.0),
                                                    id,
                                                    item["enabled"].as_bool().unwrap_or(true),
                                                ))
                                            })
                                            .collect();
                                        ordered.sort_by(|a, b| a.0.partial_cmp(&b.0).unwrap_or(std::cmp::Ordering::Equal));
                                        modules.set(
                                            ordered
                                                .into_iter()
                                                .map(|(_, id, enabled)| (id, enabled))
                                                .collect(),
                                        );
                                    }
                                }
                            }
                        }
                        publish_rows();
                    }
                };

                let get = |path: &'static str, target: &Signal<Vec<Movie>>, parse: fn(&str) -> Vec<Movie>| {
                    let server = server_value.clone();
                    let token = token_value.clone();
                    let target = target.clone();
                    let publish_rows = &publish_rows;
                    let home_revision = &home_revision;
                    async move {
                        let text = match bounded(
                            api(&server, &token, path, "GET", None, true),
                            timer(Duration::from_secs(12)),
                        ).await {
                            Ok(Ok((200, text, _))) => text,
                            _ => String::new(),
                        };
                        if home_revision.get_untracked() == request {
                            target.set(parse(&text));
                            publish_rows();
                        }
                        !text.is_empty()
                    }
                };

                let rows_future = join_all([
                    get("/api/douban/categories?kind=movie&category=%E7%83%AD%E9%97%A8&type=%E5%85%A8%E9%83%A8&limit=24", &movies, parse_movies),
                    get("/api/duanju/recommends", &duanju, parse_duanju),
                    get("/api/bangumi/calendar", &bangumi, parse_bangumi),
                    get("/api/douban/categories?kind=tv&category=tv&type=tv&limit=24", &tv_shows, parse_movies),
                    get("/api/douban/categories?kind=tv&category=show&type=show&limit=24", &variety, parse_movies),
                    get("/api/tmdb/upcoming", &upcoming, parse_upcoming),
                ]);
                let records_future = async {
                    let records = bounded(
                        api(&server_value, &token_value, "/api/playrecords", "GET", None, true),
                        timer(Duration::from_secs(12)),
                    ).await;
                    if home_revision.get_untracked() != request { return; }
                    match records {
                        Ok(Ok((status, text, next))) => {
                            if status == 401 {
                                error.set("登录已过期，请重新登录".to_owned());
                                history.set(Vec::new());
                            } else {
                                history.set(parse_history(&text));
                                publish_rows();
                            }
                            if let Some(next) = next {
                                token.set(next.clone());
                                let _ = Storage::set_item("token", &next);
                            }
                        }
                        Ok(Err(ApiError::AuthExpired)) => {
                            home_revision.set(request.wrapping_add(1));
                            clear_session();
                            token.set(String::new());
                            proxy_port.set(0);
                            modules.set(Vec::new());
                            // 另一账号不能看到上一账号的继续观看与角标。
                            history.set(Vec::new());
                            episode_entries.set(Vec::new());
                            special_sources.set(episodes::SpecialSources::Unknown);
                            special_loading.set(false);
                            episode_pass.set(episode_pass.get_untracked().wrapping_add(1));
                            home_continue.set(true);
                            search_preferences_loaded.set(false);
                            search_display.update(|display| {
                                display.all = false;
                                display.exact = false;
                                display.clear_filters();
                            });
                            page.set("login");
                            error.set("登录已过期，请重新登录".to_owned());
                            loading.set(false);
                            return;
                        }
                        Ok(Err(ApiError::Network(reason))) => {
                            error.set(format!("网络错误：{reason}"));
                        }
                        Err(()) => error.set("继续观看加载超时，可刷新重试".into()),
                    }
                };
                let (_, loaded, _) = join3(settings_future, rows_future, records_future).await;
                if home_revision.get_untracked() != request { return; }
                if loaded.into_iter().all(|loaded| !loaded) && error.get_untracked().is_empty() {
                    error.set("暂时无法加载首页内容，可刷新重试".into());
                }

                if proxy_port.get() == 0 {
                    if let Ok(port) = proxy::ensure(server_value.clone(), token.get()) {
                        proxy_port.set(port);
                    }
                }
                if username.get().is_empty() {
                    let _ = message;
                }
                stage_inner.set(format!(
                    "done m={} d={} b={} t={} v={} u={} h={}",
                    movies.get().len(), duanju.get().len(), bangumi.get().len(),
                    tv_shows.get().len(), variety.get().len(), upcoming.get().len(), history.get().len()
                ));
                loading.set(false);
                // 首屏已经渲染完（用的就是缓存/记录）：角标按网页 ContinueWatching
                // 的第二次请求在独立任务里补，慢源不参与首屏的成败与超时。
                // 特殊源集合（等价网页 layout 注入的那份）会话内取一次，
                // 之后从播放记录点开详情时要用它决定 special=1。
                (*load_special)();
                (*refresh_episodes)();
            }, move || {
                if home_revision.get_untracked() != request { return; }
                timeout_loading.set(false);
                timeout_error.set(format!("首页{TIMEOUT_ERROR}，点击刷新重试"));
                timeout_stage.set("timed out".to_owned());
            });
        }
    };

    // 豆瓣短评 and 相关推荐 are the site's to switch off; the web detail page
    // hides both, so the app asks once and passes the answer on.
    if !config_asked.get() && !token.get().is_empty() {
        config_asked.set(true);
        let site = server.clone();
        let session = token.clone();
        let account = username.clone();
        let on = comments_on.clone();
        let announcement = announcement.clone();
        let seen = session_announcements.clone();
        let danmaku = danmaku_default.clone();
        let advanced = recommendations_on.clone();
        let subscribe = tvbox.clone();
        let role = admin.role.clone();
        let offline_gate = offline.enabled.clone();
        let rooms = watch_room.clone();
        let media_details = details.clone();
        let live = live_on.clone();
        let web_live = web_live_on.clone();
        bg_bounded(async move {
            let target = site.get_untracked();
            let identity = account.get_untracked();
            let auth = session.get_untracked();
            let result = api(&target, &auth, "/api/server-config", "GET", None, true).await;
            if session.get_untracked() != auth || site.get_untracked() != target
                || account.get_untracked() != identity {
                return;
            }
            if let Ok((200, body, _)) = result {
                if let Ok(config) = serde_json::from_str::<serde_json::Value>(&body) {
                    if let Some(flag) = config["EnableComments"].as_bool() {
                        on.set(flag);
                    }
                    if let Some(content) = config["Announcement"].as_str().map(str::trim).filter(|text| !text.is_empty()) {
                        use sha2::{Digest, Sha256};
                        let digest = Sha256::new().chain_update(target.as_bytes())
                            .chain_update([0]).chain_update(content.as_bytes()).finalize();
                        let key = format!("announcement_{digest:x}");
                        let every = config["AnnouncementDisplayMode"].as_str() == Some("every");
                        let already_seen = if every {
                            seen.get_untracked().contains(&target)
                        } else {
                            Storage::get_item(&key).as_deref() == Some("seen")
                        };
                        if !already_seen {
                            announcement.set(Some((content.to_owned(), (!every).then_some(key))));
                            seen.update(|sites| { sites.insert(target.clone()); });
                        }
                    }
                    danmaku.set(config["DanmakuAutoLoadDefault"].as_bool().unwrap_or(true));
                    advanced.set(config["AdvancedRecommendationEnabled"].as_bool().unwrap_or(false));
                    rooms.configure(&config["WatchRoom"]);
                    media_details.set_tmdb_image_base(config["TMDBImageBaseUrl"].as_str().unwrap_or_default());
                    subscribe.set(config["TvboxSubscribeEnabled"].as_bool().unwrap_or(false));
                    role.set(config["ManageUsersRole"].as_str().unwrap_or_default().to_owned());
                    offline_gate.set(config["CanManageOfflineDownload"].as_bool().unwrap_or(false));
                    live.set(config["CanWatchLive"].as_bool().unwrap_or(false));
                    web_live.set(config["CanWatchWebLive"].as_bool().unwrap_or(false));
                }
            }
        }, || {});
    }

    // Started here, before any image URL is built: the port is stable for the
    // session and images cannot wait for a later update.
    if page.get() == "home" && proxy_port.get() == 0 && !token.get().is_empty() {
        if let Ok(port) = proxy::ensure(server.get(), token.get()) {
            proxy_port.set(port);
        }
    }

    // Spawned from the component body: here the task's owner is the component,
    // so the load is not cancelled (an effect's owner ends with the effect).
    if page.get() == "home" && !token.get().is_empty() {
        (load_home)();
    }

    let open_detail = {
        let details = details.clone();
        let page = page.clone();
        let origin = detail_origin.clone();
        move |movie: Movie, play: bool| {
            origin.set(page.get_untracked());
            if play {
                details.open_for_play(movie, None, Vec::new());
            } else {
                details.open(movie, None, Vec::new());
            }
        }
    };
    let play_movie = {
        let open = open_detail.clone();
        move |movie| open(movie, true)
    };
    let show_movie = {
        let open = open_detail.clone();
        move |movie| open(movie, false)
    };
    let open_search_detail = {
        let details = details.clone();
        let state = search_state.clone();
        let origin = detail_origin.clone();
        move |item: search::SearchItem, play: bool| {
            origin.set("search");
            // Preserve all providers behind this aggregated poster without
            // storing a partial stream under a different cache key.
            let extra = state.get().related_sources(&item);
            let movie = Movie { title: item.title.clone(), poster: item.poster.clone(),
                year: item.year.clone(), ..Default::default() };
            if play {
                details.open_for_play(movie, Some(item), extra);
            } else {
                details.open(movie, Some(item), extra);
            }
        }
    };
    let detail_back = {
        let page = page.clone();
        let origin = detail_origin.clone();
        let details = details.clone();
        move || {
            details.leave();
            page.set(origin.get_untracked());
        }
    };
    let load_browse = {
        let browse = browse.clone();
        let short_drama = short_drama.clone();
        move |kind: String| {
            // The web's home "more" for short drama is its own /duanju page.
            if kind == "duanju" { short_drama.open(); } else { browse.open(kind); }
        }
    };
    let open_browse = load_browse.clone();
    let duanju_open = {
        let details = details.clone();
        let origin = detail_origin.clone();
        let page = page.clone();
        move |movie: Movie, source: String, source_name: String| {
            origin.set(page.get_untracked());
            // The card already refused empty ids; the source comes from the
            // selected short-drama provider, not from the shared model.
            let item = search::SearchItem {
                id: movie.id.clone(), title: movie.title.clone(), poster: movie.poster.clone(),
                year: movie.year.clone(), source, source_name,
                special: page.get_untracked() == "special-source", ..Default::default()
            };
            details.open(movie, Some(item), Vec::new());
        }
    };
    let back_home = {
        let page = page.clone();
        move || page.set("home")
    };

    let clear_records = {
        let library = library.clone();
        move || library.request_clear("records")
    };

    let search_revision = signal(0u64);
    let run_search = {
        let revision = search_revision.clone();
        let server = server.clone();
        let token = token.clone();
        let query = search_query.clone();
        let state = search_state.clone();
        let display = search_display.clone();
        let running = search_running.clone();
        let history = search_history.clone();
        let suggestions = search_suggestions.clone();
        let suggest_revision = suggest_revision.clone();
        let search_offset = search_offset.clone();
        move |refresh: Option<String>| {
            let force = refresh.is_some();
            let value = refresh.unwrap_or_else(|| query.get().trim().to_owned());
            if value.is_empty() {
                return;
            }
            revision.set(revision.get() + 1);
            let request = revision.get();
            search_offset.set(0.0);
            let _ = Storage::set_item("last_search", &value);
            suggest_revision.update(|current| *current = current.wrapping_add(1));
            suggestions.set(Vec::new());
            if state.get_untracked().query != value {
                display.update(search::DisplayOptions::clear_filters);
            }
            history.add(&value);
            let site = server.get_untracked();
            let session = token.get_untracked();
            if let Some(mut snapshot) = (!force)
                .then(|| search::cache_get(&site, &session, &value)).flatten()
            {
                snapshot.cached = true;
                state.set(snapshot);
                running.set(false);
                return;
            }
            state.set(search::SearchSnapshot {
                query: value.clone(),
                ..Default::default()
            });
            running.set(true);
            let started = std::time::Instant::now();
            let handle = search::start(&site, &session, &value, force);
            let state = state.clone();
            let running = running.clone();
            let cache_key = value.clone();
            let timeout_state = state.clone();
            let timeout_running = running.clone();
            let timeout_revision = revision.clone();
            let revision = revision.clone();
            bg_bounded(async move {
                loop {
                    timer(Duration::from_millis(120)).await;
                    let messages = handle.drain();
                    let mut snapshot = state.get();
                    if revision.get() != request || snapshot.query != cache_key {
                        break;
                    }
                    let mut finished = false;
                    for message in messages {
                        match message {
                            search::Msg::Start(total) => snapshot.total = total,
                            search::Msg::Group(group) => {
                                snapshot.done += 1;
                                if snapshot.first_ms == 0 && !group.items.is_empty() {
                                    snapshot.first_ms = started.elapsed().as_millis() as u64;
                                }
                                snapshot.groups.push(group);
                            }
                            search::Msg::Complete => {
                                snapshot.complete = true;
                                snapshot.done = snapshot.total.max(snapshot.done);
                                snapshot.total_ms = started.elapsed().as_millis() as u64;
                                finished = true;
                            }
                            search::Msg::Failed(reason) => {
                                snapshot.error = reason;
                                snapshot.complete = true;
                                finished = true;
                            }
                        }
                    }
                    state.set(snapshot.clone());
                    if finished {
                        running.set(false);
                        if snapshot.error.is_empty() {
                            search::cache_put(&site, &session, &snapshot);
                        }
                        break;
                    }
                }
            }, move || {
                if timeout_revision.get() != request { return; }
                let mut snapshot = timeout_state.get();
                snapshot.error = format!("搜索{TIMEOUT_ERROR}，点击搜索重试");
                snapshot.complete = true;
                snapshot.total_ms = started.elapsed().as_millis() as u64;
                timeout_state.set(snapshot);
                timeout_running.set(false);
            });
        }
    };

    // A history chip runs the same search the keyboard submit does.
    let pick_search = {
        let query = search_query.clone();
        let suggestions = search_suggestions.clone();
        let run = run_search.clone();
        move |value: String| {
            query.set(value);
            suggestions.set(Vec::new());
            run(None);
        }
    };
    // 300ms debounce, as SearchSuggestions.tsx does: only the newest keystroke
    // queries, and an empty box never asks.
    let suggest_search = {
        let server = server.clone();
        let token = token.clone();
        let suggestions = search_suggestions.clone();
        let revision = suggest_revision.clone();
        move |value: String| {
            revision.set(revision.get() + 1);
            let request = revision.get();
            let trimmed = value.trim().to_owned();
            if trimmed.is_empty() {
                suggestions.set(Vec::new());
                return;
            }
            let latest = suggestions.clone();
            let revision = revision.clone();
            let server = server.clone();
            let token = token.clone();
            bg(async move {
                timer(Duration::from_millis(300)).await;
                if revision.get() != request {
                    return;
                }
                let path = search::suggestions_path(&trimmed);
                let Ok((200, text, _)) =
                    api(&server.get(), &token.get(), &path, "GET", None, true).await
                else {
                    return;
                };
                // A newer keystroke may have landed while this was in flight.
                if revision.get() != request {
                    return;
                }
                latest.set(search::parse_suggestions(&text));
            });
        }
    };
    let remove_history = {
        let history = search_history.clone();
        move |value: String| history.remove(&value)
    };
    let clear_history = {
        let history = search_history.clone();
        move || history.clear()
    };
    let history_items = search_history.items();
    let history_error = search_history.error();

    let server_input = server.clone();
    let user_input = username.clone();
    let password_input = password.clone();
    let login_page = page.clone();
    let registration_button = registration.clone();
    let busy_login = busy.clone();
    let login_message = message.clone();
    let login_error = error.clone();

    let login_action = {
        let server = server.clone();
        let username = username.clone();
        let password = password.clone();
        let token = token.clone();
        let page = page.clone();
        let busy = busy.clone();
        let message = message.clone();
        let error = error.clone();
        let load = load_home.clone();
        let episode_entries = episode_entries.clone();
        let special_sources = special_sources.clone();
        let special_loading = special_loading.clone();
        let episode_pass = episode_pass.clone();
        move || {
            if busy.get() {
                return;
            }
            busy.set(true);
            message.set("登录中…".to_owned());
            error.set(String::new());
            let server_value = server.get();
            let user_value = username.get();
            let password_value = password.get();
            let token = token.clone();
            let page = page.clone();
            let busy = busy.clone();
            let message = message.clone();
            let error = error.clone();
            let load = load.clone();
            let timeout_busy = busy.clone();
            let timeout_message = message.clone();
            let timeout_error = error.clone();
            let episode_entries = episode_entries.clone();
            let special_sources = special_sources.clone();
            let special_loading = special_loading.clone();
            let episode_pass = episode_pass.clone();
            bg_bounded(async move {
                match login(&server_value, &user_value, &password_value).await {
                    Ok(value) => {
                        save_session(&server_value, &user_value, &value);
                        token.set(value);
                        page.set("home");
                        message.set("登录成功".to_owned());
                        // 另一个账号（或另一台站）的继续观看与角标从头开始。
                        episode_entries.set(Vec::new());
                        special_sources.set(episodes::SpecialSources::Unknown);
                        special_loading.set(false);
                        episode_pass.set(episode_pass.get_untracked().wrapping_add(1));
                        // Load the home modules again after a logout/login.
                        load();
                    }
                    Err(reason) => {
                        error.set(reason);
                        message.set(String::new());
                    }
                }
                busy.set(false);
            }, move || {
                timeout_busy.set(false);
                timeout_message.set(String::new());
                timeout_error.set(format!("登录{TIMEOUT_ERROR}，点击登录重试"));
            });
        }
    };

    let self_check = {
        let rows = rows.clone();
        let proxy_port = proxy_port.clone();
        move || {
            let (count, hit, miss, fail) = proxy::image_stats();
            let _ = Storage::set_item(
                "imgstats",
                format!(
                    "count={count} hit={hit} miss={miss} fail={fail} rows={} port={}",
                    rows.get().len(),
                    proxy_port.get()
                ),
            );
        }
    };
    let logout = {
        let token = token.clone();
        let danmaku_default = danmaku_default.clone();
        let recommendations_on = recommendations_on.clone();
        let recommendations = recommendations.clone();
        let watch_room = watch_room.clone();
        let offline = offline.clone();
        let admin = admin.clone();
        let tvbox = tvbox.clone();
        let live_on = live_on.clone();
        let web_live_on = web_live_on.clone();
        let web_live = web_live.clone();
        let short_drama = short_drama.clone();
        let source_catalog = source_catalog.clone();
        let special_catalog = special_catalog.clone();
        let live = live.clone();
        let page = page.clone();
        let message = message.clone();
        let proxy_port = proxy_port.clone();
        let modules = modules.clone();
        let rows = rows.clone();
        let library = library.clone();
        let media_details = details.clone();
        let history = history.clone();
        let episode_entries = episode_entries.clone();
        let special_sources = special_sources.clone();
        let special_loading = special_loading.clone();
        let episode_pass = episode_pass.clone();
        move || {
            // clear_session stops the proxy and drops token/username.
            clear_session();
            token.set(String::new());
            home_revision.set(home_revision.get_untracked().wrapping_add(1));
            home_loading.set(false);
            home_continue.set(true);
            // 继续观看与新集角标都属于上一个账号/站点，不能漏给下一个人。
            history.set(Vec::new());
            episode_entries.set(Vec::new());
            special_sources.set(episodes::SpecialSources::Unknown);
            special_loading.set(false);
            episode_pass.set(episode_pass.get_untracked().wrapping_add(1));
            search_preferences_loaded.set(false);
            search_revision.set(search_revision.get_untracked() + 1);
            search_state.set(search::SearchSnapshot::default());
            search_running.set(false);
            home_offset.set(0.0);
            search_offset.set(0.0);
            home_tools.set(false);
            suggest_revision.update(|revision| *revision = revision.wrapping_add(1));
            search_display.update(|display| {
                display.all = false;
                display.exact = false;
                display.clear_filters();
            });
            // Leave the login page first, so the proxy effect cannot restart
            // with the empty token.
            page.set("login");
            proxy_port.set(0);
            modules.set(Vec::new());
            rows.set(Vec::new());
            library.reset();
            // Another account may have a different 评论 setting.
            config_asked.set(false);
            comments_on.set(true);
            announcement.set(None);
            session_announcements.set(std::collections::HashSet::new());
            danmaku_default.set(true);
            recommendations_on.set(false);
            recommendations.clear();
            watch_room.clear();
            media_details.set_tmdb_image_base("");
            offline.clear();
            admin.clear();
            tvbox.set(false);
            live_on.set(false);
            web_live_on.set(false);
            web_live.clear();
            live.clear();
            short_drama.clear();
            source_catalog.clear();
            special_catalog.clear();
            message.set("已退出登录".to_owned());
        }
    };
    effect({
        let page = page.clone();
        let overlay = library.overlay.clone();
        move || {
            if page.get() == "login" {
                overlay.set("");
            }
        }
    });

    let player_back = {
        let selection = details.selection.clone();
        let direct = details.direct_return.clone();
        let origin = detail_origin.clone();
        let page = page.clone();
        move || page.set(match selection.get_untracked().info.source.as_str() {
            "directplay" => "home",
            "live" => "live",
            "web-live" => "web-live",
            "offline-download" => "offline-download",
            _ if direct.get_untracked() => origin.get_untracked(),
            _ => "detail",
        })
    };

    #[cfg(target_os = "android")]
    on_back_press({
        let page = page.clone();
        let overlay = library.overlay.clone();
        let overlay_origin = library.overlay_origin.clone();
        let account_origin = library.account_origin.clone();
        let notification_origin = library.notification_origin.clone();
        let detail_back = detail_back.clone();
        let update = update.clone();
        let download = download.clone();
        move || {
            if update.show().get_untracked() {
                if download.reset() {
                    update.close();
                }
                return true;
            }
            if !confirm.get_untracked().is_empty() {
                confirm.set("");
                return true;
            }
            let layer = overlay.get_untracked();
            if layer == "menu" || (!layer.is_empty() && page.get_untracked() == overlay_origin.get_untracked()) {
                overlay.set("");
                return true;
            }
            for shown in [&direct_entry, &registration, &telegram_sign_in] {
                if shown.get_untracked() {
                    shown.set(false);
                    return true;
                }
            }
            let destination = match page.get_untracked() {
                "home" if announcement.get_untracked().is_some() => {
                    if let Some((_, Some(key))) = take_signal(announcement.clone()) {
                        let _ = Storage::set_item(&key, "seen");
                    }
                    return true;
                }
                // The playback modal handles Back and saves progress itself.
                "home" | "login" | "play" => return false,
                "detail" | "play-loading" => { detail_back(); return true; }
                "search" => search_origin.get_untracked(),
                "me" => account_origin.get_untracked(),
                "notifications" => notification_origin.get_untracked(),
                "password" | "devices" | "cloud-settings" | "tv-login-confirm"
                | "telegram-settings" | "email-settings" => "me",
                _ => "home",
            };
            page.set(destination);
            true
        }
    });

    let refresh = load_home.clone();
    let home_page = page.clone();
    let detail_page = page.clone();
    let browse_page = page.clone();
    let play_page = page.clone();

    let dark_for_ui = dark.clone();
    let port_for_ui = proxy_port.clone();

    view().flex_1().bg(move || theme().background).p_safe_area().child(
        view().flex_1().relative().text_color(move || theme().foreground)
        .child(
            view()
                .flex_1()
                .child(when(
                    {
                        let page = page.clone();
                        // The player is its own full-screen window: no top bar
                        // may take room from the picture.
                        move || !matches!(page.get(), "login" | "search" | "detail" | "play-loading" | "play")
                    },
                    {
                        let scale = scale.clone();
                        let dark = dark_for_ui.clone();
                        let toggle = toggle_theme.clone();
                        let page = page.clone();
                        let username = username.clone();
                        let self_check = self_check.clone();
                        let search_origin = search_origin.clone();
                        let library = library.clone();
                        move || {
                            top_bar(
                                scale.read_only(),
                                dark.read_only(),
                                toggle.clone(),
                                page.clone(),
                                username.clone(),
                                search_origin.clone(),
                                self_check.clone(),
                                {
                                    let library = library.clone();
                                    move || library.overlay.set("menu")
                                },
                            )
                        }
                    },
                ))
                .child(when(
                    {
                        let page = login_page.clone();
                        move || page.get() == "login"
                    },
                    move || {
                        view()
                            .p_4()
                            .gap_2()
                            .child(
                                input()
                                    .value({
                                        let server = server_input.clone();
                                        move || server.get()
                                    })
                                    .on_change({
                                        let server = server_input.clone();
                                        move |value: &str| server.set(value.to_owned())
                                    })
                                    .placeholder("服务器地址"),
                            )
                            .child(
                                input()
                                    .value({
                                        let user = user_input.clone();
                                        move || user.get()
                                    })
                                    .on_change({
                                        let user = user_input.clone();
                                        move |value: &str| user.set(value.to_owned())
                                    })
                                    .placeholder("用户名"),
                            )
                            .child(
                                input()
                                    .value({
                                        let password = password_input.clone();
                                        move || password.get()
                                    })
                                    .masked(true)
                                    .on_change({
                                        let password = password_input.clone();
                                        move |value: &str| password.set(value.to_owned())
                                    })
                                    .placeholder("密码"),
                            )
                            .child(
                                view()
                                    .px_4()
                                    .py_3()
                                    .rounded(px(8.0))
                                    .bg(move || theme().primary)
                                    .on_press({
                                        let login = login_action.clone();
                                        move || login()
                                    })
                                    .child(
                                        text({
                                            let busy = busy_login.clone();
                                            move || {
                                                if busy.get() {
                                                    "登录中…".to_owned()
                                                } else {
                                                    "登录".to_owned()
                                                }
                                            }
                                        })
                                        .text_color(move || theme().primary_foreground),
                                    ),
                            )
                            .child(plain_button("注册账号", 1.0, {
                                let show = registration_button.clone();
                                move || show.set(true)
                            }))
                            .child(plain_button("Telegram 登录", 1.0, move || {
                                if !busy_login.get_untracked() {
                                    telegram_sign_in.set(true);
                                }
                            }))
                            .child(account::oidc_browser_entry(server_input, busy_login, scale.get()))
                            .child(
                                text({
                                    let message = login_message.clone();
                                    move || message.get()
                                })
                                .text_color(move || theme().muted_foreground),
                            )
                            .child(
                                text({
                                    let error = login_error.clone();
                                    move || error.get()
                                })
                                .text_color(rgb(0xcc2222)),
                            )
                    },
                ))
                .child(when(
                    {
                        let page = home_page.clone();
                        move || page.get() == "home"
                    },
                    {
                        let loading = home_loading.clone();
                        let error = error.clone();
                        let rows = rows.clone();
                        let scale = scale.clone();
                        let port = port_for_ui.clone();
                        let server_value = server.clone();
                        let refreshing = refreshing.clone();
                        let refresh = refresh.clone();
                        let open = play_movie.clone();
                        let show = show_movie.clone();
                        let browse = open_browse.clone();
                        let direct_entry = direct_entry.clone();
                        let home_offset = home_offset.clone();
                        let home_tools = home_tools.clone();
                        let source_catalog = source_catalog.clone();
                        let special_catalog = special_catalog.clone();
                        let offline = offline.clone();
                        let admin = admin.clone();
                        let library = library.clone();
                        move || {
                            let sc = scale.get();
                            view()
                                .flex_1()
                                .child(
                                    scroll()
                                        .flex_1()
                                        .content_offset(point(px(0.0), px(home_offset.get_untracked())))
                                        .event_throttle(100.0)
                                        .on_scroll({
                                            let offset = home_offset.clone();
                                            move |event: &ScrollEvent| offset.set(event.offset.y.0.max(0.0))
                                        })
                                        .refreshing({
                                            let refreshing = refreshing.clone();
                                            move || refreshing.get()
                                        })
                                        .on_refresh({
                                            let refresh = refresh.clone();
                                            let refreshing = refreshing.clone();
                                            move || {
                                                refreshing.set(true);
                                                refresh();
                                                refreshing.set(false);
                                            }
                                        })
                                        .child(
                                            view()
                                                .gap_5()
                                                .pb_8()
                                                .child(
                                                    view()
                                                        .flex_row()
                                                        .items_center()
                                                        .justify_end()
                                                        .gap(px(8.0 * sc))
                                                        .px(px(12.0 * sc))
                                                        .child(quick_icon(ICON_LINK, sc, {
                                                            let direct_entry = direct_entry.clone();
                                                            move || direct_entry.set(true)
                                                        }))
                                                        .child(quick_icon(ICON_LIST, sc, {
                                                            let source_catalog = source_catalog.clone();
                                                            move || source_catalog.open()
                                                        }))
                                                        .child(plain_button("更多", sc, {
                                                            let open = home_tools.clone();
                                                            move || open.update(|value| *value = !*value)
                                                        })),
                                                )
                                                .child(when(
                                                    { let open = home_tools.clone(); move || open.get() },
                                                    {
                                                        let special_catalog = special_catalog.clone();
                                                        let admin = admin.clone();
                                                        let offline = offline.clone();
                                                        let home_page = home_page.clone();
                                                        move || {
                                                            let special_catalog = special_catalog.clone();
                                                            let admin = admin.clone();
                                                            let offline = offline.clone();
                                                            let home_page = home_page.clone();
                                                            view().gap_2().px_4()
                                                                .child(plain_button("特殊片源", sc, {
                                                                    let special_catalog = special_catalog.clone();
                                                                    move || special_catalog.open()
                                                                }))
                                                                .child(when(
                                                                    { let role = admin.role.clone(); move || !role.get().is_empty() },
                                                                    {
                                                                        let page = home_page.clone();
                                                                        let admin = admin.clone();
                                                                        move || plain_button("站点管理", sc, {
                                                                            let page = page.clone();
                                                                            let admin = admin.clone();
                                                                            move || {
                                                                                admin.open();
                                                                                page.set("admin-users");
                                                                            }
                                                                        })
                                                                    },
                                                                ))
                                                                .child(when(
                                                                    { let allowed = offline.enabled.clone(); move || allowed.get() },
                                                                    {
                                                                        let page = home_page.clone();
                                                                        let offline = offline.clone();
                                                                        move || plain_button("站点离线下载", sc, {
                                                                            let page = page.clone();
                                                                            let offline = offline.clone();
                                                                            move || {
                                                                                offline.refresh();
                                                                                page.set("offline-download");
                                                                            }
                                                                        })
                                                                    },
                                                                ))
                                                        }
                                                    },
                                                ))
                                                .child(when(
                                                    {
                                                        let loading = loading.clone();
                                                        move || loading.get()
                                                    },
                                                    || {
                                                        text("加载中…")
                                                            .px_4()
                                                            .text_color(move || theme().muted_foreground)
                                                    },
                                                ))
                                                .child(when(
                                                    {
                                                        let error = error.clone();
                                                        move || !error.get().is_empty()
                                                    },
                                                    {
                                                        let error = error.clone();
                                                        let retry = refresh.clone();
                                                        move || {
                                                            let retry = retry.clone();
                                                            view().gap_2()
                                                                .child(text({
                                                                    let error = error.clone();
                                                                    move || error.get()
                                                                }).px_4().text_color(rgb(0xcc2222)))
                                                                .child(view().p_3().on_press(move || retry()).child(text("刷新重试")))
                                                        }
                                                    },
                                                ))
                                                .child(each(
                                                    {
                                                        let rows = rows.clone();
                                                        move || rows.get()
                                                    },
                                                    |row: &Row| row.id.clone(),
                                                    {
                                                        let port = port.clone();
                                                        let scale = scale.clone();
                                                        let open = open.clone();
                                                        let show = show.clone();
                                                        let browse = browse.clone();
                                                        let library = library.clone();
                                                        let site_signal = server_value.clone();
                                                        let clear_records = clear_records.clone();
                                                        move |row: ReadSignal<Row>, _index| {
                                                            let kind = row.get().kind.clone();
                                                            let browse = browse.clone();
                                                            let library = library.clone();
                                                            row_view(
                                                                row,
                                                                port.get(),
                                                                scale.get(),
                                                                site_signal.get(),
                                                                open.clone(),
                                                                show.clone(),
                                                                move || {
                                                                    if kind == "history" {
                                                                        library.open_history();
                                                                    } else {
                                                                        browse(kind.clone());
                                                                    }
                                                                },
                                                                clear_records.clone(),
                                                            )
                                                        }
                                                    },
                                                )),
                                        ),
                                )
                        }
                    },
                ))
                .child(when(
                    {
                        let page = detail_page.clone();
                        move || page.get() == "detail"
                    },
                    {
                        let details = details.clone();
                        let port = port_for_ui.clone();
                        let site = server.clone();
                        let scale = scale.clone();
                        let back = detail_back.clone();
                        move || detail::view_detail(details.clone(), back.clone(), port.get(), site.get(), scale.get())
                    },
                ))
                .child(when(
                    { let page = page.clone(); move || page.get() == "play-loading" },
                    {
                        let details = details.clone();
                        let back = detail_back.clone();
                        move || {
                            let status = details.clone();
                            let failure = details.clone();
                            let show = details.clone();
                            view().flex_1().w_full().flex_col().bg(rgba(0x000000FF))
                                .child(view().flex_row().items_center().gap_2().px_3().py_2()
                                    .child(view().w(px(40.0)).h(px(40.0)).items_center().justify_center()
                                        .on_press(back.clone())
                                        .child(image(ICON_BACK).w(px(24.0)).h(px(24.0)).tint_color(rgba(0xFFFFFFFF))))
                                    .child(text({ let info = details.info.clone(); move || info.get().title })
                                        .flex_1().min_w(px(0.0)).number_of_lines(2).text_size(px(18.0)).text_color(rgba(0xFFFFFFFF))))
                                .child(view().flex_1().items_center().justify_center().gap_3().px_4()
                                    .child(text(move || {
                                        if status.discovering.get() { return "正在查找可用片源…".to_owned(); }
                                        if status.loading.get() { return "正在加载片源…".to_owned(); }
                                        let source_error = status.source_error.get();
                                        if !source_error.is_empty() { return source_error; }
                                        let error = status.error.get();
                                        if error.is_empty() { "正在准备播放…".to_owned() } else { error }
                                    }).text_size(px(14.0)).text_color(rgba(0xFFFFFFFF)))
                                    .child(when(move || !failure.loading.get() && !failure.discovering.get()
                                        && (!failure.error.get().is_empty() || !failure.source_error.get().is_empty()),
                                        move || primary_button("查看详情", scale.get(), {
                                            let show = show.clone();
                                            move || show.show_details()
                                        }))))
                        }
                    },
                ))
                .child(when(
                    {
                        let page = page.clone();
                        move || page.get() == "search"
                    },
                    {
                        let back = {
                            let page = page.clone();
                            let origin = search_origin.clone();
                            move || page.set(origin.get_untracked())
                        };
                        let offset = search_offset.clone();
                        let query = search_query.clone();
                        let state = search_state.clone();
                        let display = search_display.clone();
                        let running = search_running.clone();
                        let run = run_search.clone();
                        let open = open_search_detail.clone();
                        let port = port_for_ui.clone();
                        let site_signal = server.clone();
                        let scale = scale.clone();
                        let history = history_items.clone();
                        let history_error = history_error.clone();
                        let suggestions = search_suggestions.clone();
                        let suggest = suggest_search.clone();
                        let pick = pick_search.clone();
                        let remove = remove_history.clone();
                        let clear = clear_history.clone();
                        move || {
                            let sc = scale.get();
                            search_view(
                                query.clone(),
                                state.clone(),
                                display.clone(),
                                running.clone(),
                                history.clone(),
                                history_error.clone(),
                                offset.clone(),
                                suggestions.clone(),
                                suggest.clone(),
                                run.clone(),
                                pick.clone(),
                                remove.clone(),
                                clear.clone(),
                                back.clone(),
                                port.get(),
                                site_signal.get(),
                                sc,
                                open.clone(),
                            )
                        }
                    },
                ))
                .child(when(
                    {
                        let page = browse_page.clone();
                        move || page.get() == "browse"
                    },
                    {
                        let browse = browse.clone();
                        let open = play_movie.clone();
                        let show = show_movie.clone();
                        let port = proxy_port.clone();
                        let site = server.clone();
                        let scale = scale.clone();
                        move || browse::page(browse.clone(), open.clone(), show.clone(), {
                            let back = back_home.clone(); move || back()
                        }, port.get(), site.get(), scale.get())
                    },
                ))
                .child(when(
                    {
                        let page = page.clone();
                        move || matches!(page.get(), "duanju" | "source-search" | "special-source")
                    },
                    {
                        let short_drama = short_drama.clone();
                        let source_catalog = source_catalog.clone();
                        let special_catalog = special_catalog.clone();
                        let page = page.clone();
                        let open = duanju_open.clone();
                        let port = proxy_port.clone();
                        let site = server.clone();
                        let scale = scale.clone();
                        let back = back_home.clone();
                        move || {
                            let catalog = match page.get() {
                                "source-search" => &source_catalog,
                                "special-source" => &special_catalog,
                                _ => &short_drama,
                            };
                            duanju::page(catalog.clone(), open.clone(), {
                                let back = back.clone(); move || back()
                            }, port.get(), site.get(), scale.get())
                        }
                    },
                ))
                .child(when(
                    { let shown = page.clone(); move || shown.get() == "admin-users" },
                    {
                        let admin = admin.clone();
                        let back = back_home.clone();
                        let scale = scale.clone();
                        move || admin_users::page(admin.clone(), back.clone(), scale.get())
                    },
                ))
                .child(when(
                    { let page = page.clone(); move || page.get() == "offline-download" },
                    {
                        let offline = offline.clone();
                        let selection = details.selection.clone();
                        let page = page.clone();
                        let back = back_home.clone();
                        let scale = scale.clone();
                        move || offline::page(offline.clone(), {
                            let page = page.clone();
                            let selection = selection.clone();
                            move |title: String, url: String| {
                                selection.set(standalone_selection("offline-download", title, url));
                                page.set("play");
                            }
                        }, back.clone(), scale.get())
                    },
                ))
                .child(when(
                    { let page = page.clone(); move || page.get() == "watch-room" },
                    {
                        let room = watch_room.clone();
                        let port = proxy_port.clone();
                        let back = back_home.clone();
                        let scale = scale.clone();
                        move || watch_room::page(room.clone(), port.clone(), back.clone(), scale.get())
                    },
                ))
                .child(when(
                    { let page = page.clone(); move || matches!(page.get(), "live" | "web-live") },
                    {
                        let live = live.clone();
                        let web_live = web_live.clone();
                        let live_room = watch_room.clone();
                        let selection = details.selection.clone();
                        let page = page.clone();
                        let back = back_home.clone();
                        let scale = scale.clone();
                        move || {
                            let source = page.get();
                            let controller = if source == "web-live" { &web_live } else { &live };
                            live::page(
                                controller.clone(),
                                proxy_port.clone(),
                                {
                                    let selection = selection.clone();
                                    let page = page.clone();
                                    move |name: String, link: String, id: String, locator: String| {
                                        if page.get_untracked() != source { return; }
                                        selection.set(standalone_selection(source, name, link));
                                        page.set("play");
                                    }
                                },
                                {
                                    let live_room = live_room.clone();
                                    move |id: String, name: String, locator: String| {
                                        live_room.publish_live(&id, &name, &locator);
                                    }
                                },
                                {
                                    let live_room = live_room.clone();
                                    move || live_room.live_cue()
                                },
                                back.clone(),
                                scale.get(),
                            )
                        }
                    },
                ))
                .child(when(
                    { let page = page.clone(); move || page.get() == "recommendations" },
                    {
                        let controller = recommendations.clone();
                        let open = {
                            let details = details.clone();
                            let origin = detail_origin.clone();
                            move |item: search::SearchItem| {
                                origin.set("recommendations");
                                let movie = Movie {
                                    title: item.title.clone(), poster: item.poster.clone(),
                                    year: item.year.clone(), ..Default::default()
                                };
                                details.open(movie, Some(item), Vec::new());
                            }
                        };
                        let back = back_home.clone();
                        let site = server.clone();
                        let port = proxy_port.clone();
                        let scale = scale.clone();
                        move || recommendations::page(
                            controller.clone(), open.clone(), back.clone(),
                            site.get(), port.get(), scale.get(),
                        )
                    },
                ))
                .child(when(
                    {
                        let page = page.clone();
                        move || page.get() == "me"
                    },
                    {
                        let library = library.clone();
                        let scale = scale.clone();
                        let username = username.clone();
                        let server = server.clone();
                        let dark = dark_for_ui.clone();
                        let toggle = toggle_theme.clone();
                        let logout = logout.clone();
                        let page = page.clone();
                        let update = update.clone();
                        let notice = update_notice.clone();
                        let notifications = notifications.clone();
                        move || {
                            let back = {
                                let page = page.clone();
                                let origin = library.account_origin.clone();
                                move || page.set(origin.get_untracked())
                            };
                            library::me_page(
                                library.clone(),
                                notifications.clone(),
                                tvbox.clone(),
                                username.clone(),
                                server.clone(),
                                dark.read_only(),
                                toggle.clone(),
                                notice.read_only(),
                                update.checking(),
                                {
                                    let update = update.clone();
                                    move || update.check_now()
                                },
                                {
                                    let update = update.clone();
                                    move || update.open_link(library::REPO_URL)
                                },
                                {
                                    let logout = logout.clone();
                                    move || logout()
                                },
                                back,
                                scale.get(),
                            )
                        }
                    },
                ))
                .child(when(
                    {
                        let page = page.clone();
                        move || page.get() == "notifications"
                    },
                    {
                        let notifications = notifications.clone();
                        let scale = scale.clone();
                        let page = page.clone();
                        let origin = library.notification_origin.clone();
                        move || {
                            let back = {
                                let page = page.clone();
                                let origin = origin.clone();
                                move || page.set(origin.get_untracked())
                            };
                            notifications::page(notifications.clone(), back, scale.get())
                        }
                    },
                ))
                .child(when(
                    {
                        let page = page.clone();
                        move || page.get() == "password"
                    },
                    {
                        let library = library.clone();
                        let scale = scale.clone();
                        let page = page.clone();
                        move || {
                            let back = {
                                let page = page.clone();
                                move || page.set("me")
                            };
                            library::password_page(library.clone(), back, scale.get())
                        }
                    },
                ))
                .child(when(
                    { let shown = page.clone(); move || shown.get() == "tvbox-settings" },
                    {
                        let page = page.clone();
                        let site = server.clone();
                        let session = token.clone();
                        let scale = scale.clone();
                        move || account::tvbox_settings(site.get_untracked(), session.get_untracked(), {
                            let page = page.clone();
                            move || page.set("me")
                        }, scale.get())
                    },
                ))
                .child(when(
                    move || page.get() == "cloud-settings",
                    {
                        let reload = load_home.clone();
                        move || {
                            let display = search_display.get_untracked();
                            let before = [home_continue.get_untracked(), !display.all, display.exact];
                            let reload = reload.clone();
                            account::local_settings(server, token, before,
                                move |values, changed| {
                                    if changed[1] || changed[2] {
                                        search_display.update(|display| {
                                            if changed[1] { display.all = !values[1]; }
                                            if changed[2] { display.exact = values[2]; }
                                        });
                                    }
                                    if changed[0] {
                                        home_continue.set(values[0]);
                                        reload();
                                    }
                                },
                                move || page.set("me"), scale.get())
                        }
                    },
                ))
                .child(when(
                    { let shown = page.clone(); move || shown.get() == "tv-login-confirm" },
                    {
                        let page = page.clone();
                        let site = server.clone();
                        let session = token.clone();
                        let scale = scale.clone();
                        move || account::tv_login(site.get_untracked(), session.get_untracked(),
                            move || page.set("me"), scale.get())
                    },
                ))
                .child(when(
                    { let shown = page.clone(); move || shown.get() == "telegram-settings" },
                    {
                        let page = page.clone();
                        let site = server.clone();
                        let session = token.clone();
                        let scale = scale.clone();
                        move || account::telegram_settings(site.get_untracked(), session.get_untracked(), {
                            let page = page.clone();
                            move || page.set("me")
                        }, scale.get())
                    },
                ))
                .child(when(
                    { let page = page.clone(); move || page.get() == "email-settings" },
                    {
                        let page = page.clone();
                        let site = server.clone();
                        let session = token.clone();
                        let scale = scale.clone();
                        move || account::email_settings(site.get_untracked(), session.get_untracked(), {
                            let page = page.clone();
                            move || page.set("me")
                        }, scale.get())
                    },
                ))
                .child(when(
                    {
                        let page = page.clone();
                        move || page.get() == "devices"
                    },
                    {
                        let library = library.clone();
                        let scale = scale.clone();
                        let page = page.clone();
                        move || {
                            let back = {
                                let page = page.clone();
                                move || page.set("me")
                            };
                            library::devices_page(library.clone(), back, scale.get())
                        }
                    },
                ))
                .child(when(
                    {
                        let page = play_page.clone();
                        move || page.get() == "play"
                    },
                    {
                        let port = proxy_port.clone();
                        let server = server.clone();
                        let token = token.clone();
                        let selection = details.selection.clone();
                        let back = player_back.clone();
                        let actions = details.clone();
                        let room = watch_room.clone();
                        // Keyed by the source and title: when the player moves to
                        // another source, the page starts again from that one
                        // instead of keeping the state of the source that failed.
                        let key = {
                            let selection = selection.clone();
                            move || vec![format!("{}+{}",
                                selection.get().info.source, selection.get().info.id)]
                        };
                        move || {
                            let landscape = signal(false);
                            let paused = signal(false);
                            let cast_starting = std::rc::Rc::new(std::cell::Cell::new(false));
                            let room = room.clone();
                            let details = actions.clone();
                            nsh_core::element::reactive::cleanup({
                                let room = room.clone();
                                let selected = selection.get_untracked();
                                let details = details.clone();
                                move || {
                                    details.cancel_source();
                                    if !proxy::standalone_source(&selected.info.source) {
                                        room.owner_left_player();
                                    }
                                }
                            });
                            let port = port.clone();
                            let server = server.clone();
                            let token = token.clone();
                            let selection = selection.clone();
                            let back = back.clone();
                            let offline = offline.clone();
                            each(key.clone(), |key: &String| key.clone(), move |_, _| {
                                playback::page(port.clone(), server.clone(), token.clone(), danmaku_default.clone(),
                                    selection.clone(), back.clone(), details.clone(), room.clone(),
                                    offline.clone(), landscape.clone(), paused.clone(), cast_starting.clone())
                            })
                        }
                    },
                )),
        )
        .child(when(
            {
                let page = page.clone();
                // Same on the bottom: a playing picture covers the shell.
                move || !matches!(page.get(), "login" | "detail" | "play-loading" | "play")
            },
            {
                let page = page.clone();
                let title = browse.filters.clone();
                let active = {
                    let page = page.clone();
                    move || if page.get() == "browse" { title.get().kind } else { page.get().to_owned() }
                };
                let items = {
                    let room = watch_room.clone();
                    let live_on = live_on.clone();
                    let web_live_on = web_live_on.clone();
                    let recommendations_on = recommendations_on.clone();
                    move || {
                        let mut items = vec![
                            ("home", "首页", ICON_HOME), ("movie", "电影", ICON_FILM),
                            ("tv", "剧集", ICON_TV), ("anime", "动漫", ICON_CAT),
                            ("show", "综艺", ICON_CLOVER),
                        ];
                        if live_on.get() { items.push(("live", "电视直播", ICON_TV)); }
                        if web_live_on.get() { items.push(("web-live", "网络直播", ICON_LINK)); }
                        if recommendations_on.get() { items.push(("recommendations", "高级推荐", ICON_FILM)); }
                        if room.visible() { items.push(("watch-room", "观影室", ICON_PLAY)); }
                        items
                    }
                };
                let select = {
                    let live = live.clone();
                    let web_live = web_live.clone();
                    let room = watch_room.clone();
                    let recommendations = recommendations.clone();
                    let browse = load_browse.clone();
                    move |key: &'static str| match key {
                        "home" => page.set("home"),
                        "live" => { page.set("live"); live.open(); }
                        "web-live" => { page.set("web-live"); web_live.open(); }
                        "watch-room" => { room.enter(); page.set("watch-room"); }
                        "recommendations" => { page.set("recommendations"); recommendations.open(); }
                        _ => browse(key.to_owned()),
                    }
                };
                move || bottom_bar(items.clone(), active.clone(), select.clone())
            },
        ))
        .child(when(
            move || page.get() == "home" && announcement.get().is_some(),
            move || announcement_dialog(announcement, scale.get()),
        ))
        .child(when(
            move || page.get() == "login" && telegram_sign_in.get(),
            {
                let load = load_home.clone();
                move || {
                    let target = server.get_untracked();
                    let login_site = target.clone();
                    let load = load.clone();
                    account::telegram_login(target, move || telegram_sign_in.set(false),
                        move |user, auth| {
                            if page.get_untracked() != "login" || busy.get_untracked()
                                || server.get_untracked() != login_site {
                                return;
                            }
                            save_session(&login_site, &user, &auth);
                            username.set(user);
                            token.set(auth);
                            password.set(String::new());
                            telegram_sign_in.set(false);
                            error.set(String::new());
                            message.set("登录成功".into());
                            page.set("home");
                            load();
                        },
                        scale.get())
                }
            },
        ))
        .child(when(
            { let shown = registration.clone(); move || shown.get() },
            {
                let shown = registration.clone();
                let server = server.clone();
                let scale = scale.clone();
                move || account::registration(server.get_untracked(), {
                    let shown = shown.clone();
                    move || shown.set(false)
                }, scale.get())
            },
        ))
        .child(when(
            { let shown = direct_entry.clone(); move || shown.get() },
            {
                let shown = direct_entry.clone();
                let selection = details.selection.clone();
                let page = page.clone();
                let scale = scale.clone();
                move || direct_link_dialog(shown.clone(), selection.clone(), page.clone(), scale.get())
            },
        ))
        .child(when(
            {
                let overlay = library.overlay.clone();
                let token = token.clone();
                move || overlay.get() == "menu" && !token.get().is_empty()
            },
            {
                let library = library.clone();
                let notifications = notifications.clone();
                let page = page.clone();
                move || user_menu(library.clone(), notifications.clone(), page.clone(), scale.get())
            },
        ))
        .child(when(
            {
                let library = library.clone();
                let token = token.clone();
                let page = page.clone();
                move || library.overlay.get() == "favorites"
                    && library.overlay_origin.get() == page.get() && !token.get().is_empty()
            },
            {
                let library = library.clone();
                let port = proxy_port.clone();
                let site = server.clone();
                let open = show_movie.clone();
                move || {
                    let close = { let overlay = library.overlay.clone(); move || overlay.set("") };
                    let open = open.clone();
                    library::favorites_page(library.clone(), close, open, port.get(), site.get(), scale.get())
                }
            },
        ))
        .child(when(
            {
                let library = library.clone();
                let token = token.clone();
                let page = page.clone();
                move || library.overlay.get() == "history"
                    && library.overlay_origin.get() == page.get() && !token.get().is_empty()
            },
            {
                let library = library.clone();
                let port = proxy_port.clone();
                let site = server.clone();
                let open = play_movie.clone();
                move || {
                    let close = { let overlay = library.overlay.clone(); move || overlay.set("") };
                    let open = open.clone();
                    library::history_page(library.clone(), close, open, port.get(), site.get(), scale.get())
                }
            },
        ))
        .child(confirm_dialog(
            confirm.clone(),
            scale.read_only(),
            {
                let kind = confirm.clone();
                let library = library.clone();
                let logout = logout.clone();
                move || {
                    match kind.get() {
                        "favorites" => library.clear_favorites(),
                        "records" => library.clear_records(),
                        "logout" => logout(),
                        "logout_all" => {
                            library.logout_all();
                            logout();
                        }
                        _ => {}
                    }
                    kind.set("");
                }
            },
            {
                let kind = confirm.clone();
                move || kind.set("")
            },
        ))
        .child(update_dialog(
            update.show(),
            update.latest(),
            download.clone(),
            scale.read_only(),
            {
                let update = update.clone();
                move || update.open_page()
            },
            {
                let update = update.clone();
                let download = download.clone();
                move || {
                    if download.reset() {
                        update.close();
                    }
                }
            },
        ))
    )
}


/// The update dialog: what the site's manifest says, and the download that
/// hands the APK to the system installer.
fn update_dialog(
    show: Signal<bool>,
    latest: Signal<update::Latest>,
    download: install::Download,
    scale: ReadSignal<f32>,
    open: impl Fn() + Clone + 'static,
    later: impl Fn() + Clone + 'static,
) -> impl IntoElement {
    when(
        {
            let show = show.clone();
            move || show.get()
        },
        {
            let open = open.clone();
            let later = later.clone();
            move || {
                let sc = scale.get();
                let info = latest.get();
                let subtitle = match info.version_code {
                    Some(code) => format!("当前 {} → {}（版本号 {}）", update::local_version(), info.version, code),
                    None => format!("当前 {} → {}", update::local_version(), info.version),
                };
                let notes = if info.notes.is_empty() {
                    "暂无更新说明".to_owned()
                } else {
                    info.notes.clone()
                };
                let dismiss = later.clone();
                let open_page = open.clone();
                let later_button = later.clone();
                view()
                    .absolute()
                    .inset_0()
                    .items_center()
                    .justify_center()
                    .child(
                        view()
                            .absolute()
                            .inset_0()
                            .bg(rgba(0x00000080))
                            .on_press(move || dismiss()),
                    )
                    .child(
                        view()
                            .w(px(300.0 * sc))
                            .rounded(px(14.0 * sc))
                            .bg(move || theme().background)
                            .p(px(20.0 * sc))
                            .gap(px(14.0 * sc))
                            .child(
                                text(format!("发现新版本 {}", info.version))
                                    .text_size(px(16.0 * sc))
                                    .font_weight(nsh_core::element::FontWeight::SEMIBOLD),
                            )
                            .child(
                                text(subtitle)
                                    .text_size(px(12.0 * sc))
                                    .text_color(move || theme().muted_foreground),
                            )
                            .child(
                                scroll().max_h(px(200.0 * sc)).child(
                                    text(notes)
                                        .text_size(px(12.0 * sc))
                                        .line_height(px(19.0 * sc))
                                        .text_color(move || theme().muted_foreground),
                                ),
                            )
                            .child(dynamic({
                                let state = download.state();
                                let size = info.apk_size;
                                move || {
                                    let (line, fraction) = install_status(&state.get(), size);
                                    view()
                                        .gap(px(6.0 * sc))
                                        .child(
                                            text(line)
                                                .text_size(px(11.0 * sc))
                                                .line_height(px(17.0 * sc))
                                                .text_color(move || theme().muted_foreground),
                                        )
                                        .child(when(
                                            move || fraction > 0.0,
                                            move || {
                                                view()
                                                    .h(px(4.0 * sc))
                                                    .rounded(px(2.0 * sc))
                                                    .bg(move || theme().muted)
                                                    .child(
                                                        view()
                                                            .w(px(260.0 * sc * fraction))
                                                            .h(px(4.0 * sc))
                                                            .rounded(px(2.0 * sc))
                                                            .bg(BRAND),
                                                    )
                                            },
                                        ))
                                }
                            }))
                            .child(dynamic({
                                let state = download.state();
                                let download = download.clone();
                                let start = info.clone();
                                let open_page = open_page.clone();
                                let later_button = later_button.clone();
                                move || {
                                    let row = view().flex_row().justify_end().gap(px(10.0 * sc));
                                    match state.get() {
                                        install::State::Running { .. } | install::State::Verifying => {
                                            let download = download.clone();
                                            row.child(plain_button("取消", sc, move || download.cancel()))
                                        }
                                        install::State::Ready(path) => {
                                            let dismiss = later_button.clone();
                                            let install = download.clone();
                                            row.child(plain_button("稍后", sc, move || dismiss()))
                                                .child(primary_button("安装", sc, move || install.install(path.clone())))
                                        }
                                        install::State::Failed(_) | install::State::Cancelled => {
                                            let dismiss = later_button.clone();
                                            let page = open_page.clone();
                                            row.child(plain_button("关闭", sc, move || dismiss()))
                                                .child(plain_button("打开下载页", sc, move || page()))
                                        }
                                        install::State::Idle => {
                                            let dismiss = later_button.clone();
                                            let install = download.clone();
                                            let start = start.clone();
                                            row.child(plain_button("稍后", sc, move || dismiss()))
                                                .child(primary_button("下载并安装", sc, move || {
                                                    install.start(
                                                        start.version.clone(),
                                                        start.page.clone(),
                                                        start.apk_size,
                                                        start.apk_sha256.clone(),
                                                        start.version_code,
                                                    )
                                                }))
                                        }
                                    }
                                }
                            })),
                    )
            }
        },
    )
    .otherwise(|| view())
}

/// What the download line says, and how full its bar is (0 hides it).
fn install_status(state: &install::State, size: Option<u64>) -> (String, f32) {
    match state {
        install::State::Idle => (
            match size {
                Some(size) => format!(
                    "更新包 {}，下载后校验通过再交给系统安装器。",
                    install::human(size)
                ),
                None => "下载后校验通过再交给系统安装器。".to_owned(),
            },
            0.0,
        ),
        install::State::Running { done, total } => {
            let total = if *total == 0 { *done } else { *total };
            let fraction = if total == 0 {
                0.0
            } else {
                *done as f32 / total as f32
            };
            (
                format!(
                    "正在下载 {} / {}（{}%）",
                    install::human(*done),
                    install::human(total),
                    (fraction * 100.0).round() as i32
                ),
                fraction,
            )
        }
        install::State::Verifying => ("正在校验 SHA-256…".to_owned(), 1.0),
        install::State::Ready(_) => (
            "已下载并通过校验。若系统提示禁止安装，请在设置的「安装未知应用」里允许本应用，再点「安装」。"
                .to_owned(),
            1.0,
        ),
        install::State::Failed(message) => (message.clone(), 0.0),
        install::State::Cancelled => ("已取消更新。".to_owned(), 0.0),
    }
}

fn plain_button(label: &'static str, sc: f32, press: impl Fn() + 'static) -> impl IntoElement {
    view()
        .px(px(16.0 * sc))
        .py(px(8.0 * sc))
        .rounded(px(8.0 * sc))
        .bg(move || theme().muted)
        .on_press(press)
        .child(
            text(label)
                .text_size(px(14.0 * sc))
                .text_color(move || theme().foreground),
        )
}

fn primary_button(label: &'static str, sc: f32, press: impl Fn() + 'static) -> impl IntoElement {
    view()
        .px(px(16.0 * sc))
        .py(px(8.0 * sc))
        .rounded(px(8.0 * sc))
        .bg(BRAND)
        .on_press(press)
        .child(
            text(label)
                .text_size(px(14.0 * sc))
                .text_color(rgb(0xffffff)),
        )
}

fn standalone_selection(source: &str, title: String, url: String) -> detail::Selection {
    detail::Selection {
        info: detail::Info {
            title: title.clone(),
            source: source.to_owned(),
            source_name: match source {
                "live" => "电视直播".into(),
                "web-live" => "网络直播".into(),
                _ => "直链".into(),
            },
            episodes: vec![url.clone()],
            episode_titles: vec![title],
            ..Default::default()
        },
        url,
        ..Default::default()
    }
}

fn announcement_dialog(
    announcement: Signal<Option<(String, Option<String>)>>,
    scale: f32,
) -> impl IntoElement {
    view().absolute().inset_0().items_center().justify_center()
        .child(view().absolute().inset_0().bg(rgba(0x00000080)))
        .child(view().w(px(300.0 * scale)).p_4().gap_3().rounded(px(14.0 * scale))
            .bg(move || theme().background)
            .child(text("站点公告").text_size(px(17.0 * scale)))
            .child(scroll().max_h(px(260.0 * scale)).child(text(move || {
                announcement.get().map(|(content, _)| content).unwrap_or_default()
            }).text_size(px(14.0 * scale))))
            .child(primary_button("知道了", scale, move || {
                if let Some((_, Some(key))) = take_signal(announcement) {
                    let _ = Storage::set_item(&key, "seen");
                }
            })))
}

fn direct_link_dialog(
    shown: Signal<bool>,
    selection: Signal<detail::Selection>,
    page: Signal<&'static str>,
    scale: f32,
) -> impl IntoElement {
    let draft = signal(String::new());
    let invalid = signal(false);
    let cancel = shown.clone();
    let dismiss = cancel.clone();
    let submit = {
        let draft = draft.clone();
        let invalid = invalid.clone();
        move || {
            let raw = draft.get_untracked();
            let link = url::Url::parse(raw.trim()).ok().filter(|url| {
                matches!(url.scheme(), "http" | "https")
                    && url.has_host() && url.username().is_empty() && url.password().is_none()
            });
            let Some(link) = link else {
                invalid.set(true);
                return;
            };
            let link = String::from(link);
            selection.set(standalone_selection("directplay", "直链播放".into(), link));
            shown.set(false);
            page.set("play");
        }
    };
    view().absolute().inset_0().items_center().justify_center()
        .child(view().absolute().inset_0().bg(rgba(0x00000080)).on_press(move || dismiss.set(false)))
        .child(view().w(px(280.0 * scale)).p_4().gap_3().rounded(px(14.0))
            .bg(move || theme().background)
            .child(text("直链播放").text_size(px(17.0 * scale)))
            .child(input().h(px(40.0 * scale)).placeholder("输入 HTTP 或 HTTPS 视频地址")
                .value({ let draft = draft.clone(); move || draft.get() })
                .on_change({ let invalid = invalid.clone(); move |value: &str| {
                    draft.set(value.to_owned());
                    invalid.set(false);
                }})
                .on_submit({ let submit = submit.clone(); move |_: &str| submit() }))
            .child(when(move || invalid.get(), || text("请输入有效的视频地址").text_color(rgb(0xCC2222))))
            .child(view().flex_row().justify_end().gap_2()
                .child(plain_button("取消", scale, move || cancel.set(false)))
                .child(primary_button("开始播放", scale, submit))))
}

/// The single confirmation dialog behind every destructive action.
fn confirm_dialog(
    kind: Signal<&'static str>,
    scale: ReadSignal<f32>,
    run: impl Fn() + Clone + 'static,
    cancel: impl Fn() + Clone + 'static,
) -> impl IntoElement {
    let show = kind.clone();
    when(
        move || !show.get().is_empty(),
        {
            let run = run.clone();
            let cancel = cancel.clone();
            let kind = kind.clone();
            move || {
                let message = match kind.get() {
                    "favorites" => "确定清空全部收藏？",
                    "records" => "确定清空全部播放记录？",
                    "logout" => "确定退出登录？",
                    "logout_all" => "确定在所有设备上退出登录？",
                    _ => "",
                };
                let sc = scale.get();
                let dismiss = cancel.clone();
                let dismiss_button = cancel.clone();
                let run = run.clone();
                view()
                    .absolute()
                    .inset_0()
                    .items_center()
                    .justify_center()
                    .child(
                        view()
                            .absolute()
                            .inset_0()
                            .bg(rgba(0x00000080))
                            .on_press(move || dismiss()),
                    )
                    .child(
                        view()
                            .w(px(280.0 * sc))
                            .rounded(px(14.0 * sc))
                            .bg(move || theme().background)
                            .p(px(20.0 * sc))
                            .gap(px(18.0 * sc))
                            .child(
                                text(message.to_owned())
                                    .text_size(px(15.0 * sc))
                                    .font_weight(nsh_core::element::FontWeight::SEMIBOLD),
                            )
                            .child(
                                view()
                                    .flex_row()
                                    .justify_end()
                                    .gap(px(10.0 * sc))
                                    .child(
                                        view()
                                            .px(px(16.0 * sc))
                                            .py(px(8.0 * sc))
                                            .rounded(px(8.0 * sc))
                                            .bg(move || theme().muted)
                                            .on_press(move || dismiss_button())
                                            .child(
                                                text("取消")
                                                    .text_size(px(14.0 * sc))
                                                    .text_color(move || theme().foreground),
                                            ),
                                    )
                                    .child(
                                        view()
                                            .px(px(16.0 * sc))
                                            .py(px(8.0 * sc))
                                            .rounded(px(8.0 * sc))
                                            .bg(rgb(0xCC2222))
                                            .on_press(move || run())
                                            .child(
                                                text("确认")
                                                    .text_size(px(14.0 * sc))
                                                    .text_color(rgb(0xffffff)),
                                            ),
                                    ),
                            ),
                    )
            }
        },
    )
    .otherwise(|| view())
}

fn row_view(
    row: ReadSignal<Row>,
    port: u16,
    scale: f32,
    site: String,
    open: impl Fn(Movie) + Clone + 'static,
    show: impl Fn(Movie) + Clone + 'static,
    more: impl Fn() + Clone + 'static,
    clear: impl Fn() + Clone + 'static,
) -> impl IntoElement {
    let pad = px(16.0 * scale);
    let kind_row = row.clone();
    view()
        .gap(px(16.0 * scale))
        .child(
            view()
                .flex_row()
                .items_center()
                .justify_between()
                .px(pad)
                .child(
                    text(move || row.get().title.clone())
                        .text_size(px(20.0 * scale))
                        .font_weight(nsh_core::element::FontWeight::BOLD),
                )
                .child(when(
                    move || kind_row.get().kind == "history",
                    {
                        let clear_outer = clear.clone();
                        let more_outer = more.clone();
                        move || {
                            let clear = clear_outer.clone();
                            let more = more_outer.clone();
                            view()
                                .flex_row()
                                .items_center()
                                .gap(px(12.0 * scale))
                                .child(
                                    view()
                                        .flex_row()
                                        .items_center()
                                        .gap(px(4.0 * scale))
                                        .on_press(move || more())
                                        .child(
                                            text("全部")
                                                .text_size(px(14.0 * scale))
                                                .text_color(move || theme().muted_foreground),
                                        )
                                        .child(
                                            image(ICON_CHEVRON)
                                                .w(px(16.0 * scale))
                                                .h(px(16.0 * scale))
                                                .tint_color(move || theme().muted_foreground),
                                        ),
                                )
                                .child(
                                    view().on_press(move || clear()).child(
                                        text("清空")
                                            .text_size(px(14.0 * scale))
                                            .text_color(move || theme().muted_foreground),
                                    ),
                                )
                        }
                    },
                ))
                .child(when(
                    move || !matches!(kind_row.get().kind.as_str(), "history" | "upcoming"),
                    {
                        let more_outer = more.clone();
                        move || {
                            let more = more_outer.clone();
                            view().flex_row().items_center().on_press(move || more()).child(
                                text("查看更多")
                                    .text_size(px(14.0 * scale))
                                    .text_color(move || theme().muted_foreground),
                            )
                        }
                    },
                )),
        )
        .child(
            scroll().horizontal().child(
                view()
                    .flex_row()
                    .gap(px(8.0 * scale))
                    .px(pad)
                    .child(each(
                        move || row.get().items.clone(),
                        |movie: &Movie| movie.id.clone(),
                        {
                            let site = site.clone();
                            let kind_row = kind_row.clone();
                            move |movie: ReadSignal<Movie>, _index| {
                                let open = open.clone();
                                let watch = open.clone();
                                let show = show.clone();
                                let current_movie = movie;
                                let movie = current_movie.get();
                                let kind_row = kind_row.clone();
                                view().child(
                                    when(
                                        move || kind_row.get().kind == "history",
                                        {
                                            let site = site.clone();
                                            let watch_outer = watch.clone();
                                            move || dynamic({
                                                let site = site.clone();
                                                let watch_outer = watch_outer.clone();
                                                move || {
                                                    let watch = watch_outer.clone();
                                                    history_card(
                                                        current_movie.get(),
                                                        port,
                                                        scale,
                                                        site.clone(),
                                                        move |_| watch(current_movie.get_untracked()),
                                                    )
                                                }
                                            })
                                        },
                                    )
                                    .otherwise({
                                        let movie = movie.clone();
                                        let site = site.clone();
                                        let open_outer = open.clone();
                                        move || {
                                            let open = open_outer.clone();
                                            card(
                                                movie.clone(),
                                                port,
                                                scale,
                                                96.0,
                                                site.clone(),
                                                move |value| open(value),
                                                show.clone(),
                                            )
                                        }
                                    }),
                                )
                            }
                        },
                    )),
            ),
        )
}

#[allow(clippy::too_many_arguments)]
fn search_view(
    query: Signal<String>,
    state: Signal<search::SearchSnapshot>,
    display: Signal<search::DisplayOptions>,
    running: Signal<bool>,
    history: Signal<Vec<String>>,
    history_error: Signal<String>,
    offset: Signal<f32>,
    suggestions: Signal<Vec<String>>,
    suggest: impl Fn(String) + Clone + 'static,
    run: impl Fn(Option<String>) + Clone + 'static,
    pick: impl Fn(String) + Clone + 'static,
    remove_history: impl Fn(String) + Clone + 'static,
    clear_history: impl Fn() + Clone + 'static,
    back: impl Fn() + Clone + 'static,
    port: u16,
    site: String,
    scale: f32,
    open: impl Fn(search::SearchItem, bool) + Clone + 'static,
) -> impl IntoElement {
    let sc = scale;
    let content_width = (mobile_width() - 2.0 * CONTENT_GUTTER).max(1.0);
    let card_w = poster_width(content_width);
    let advanced = signal(false);
    let refresh_results = {
        let state = state.clone();
        let run = run.clone();
        let running = running.clone();
        move || {
            let submitted = state.get_untracked().query;
            if !running.get_untracked() && !submitted.is_empty() {
                run(Some(submitted));
            }
        }
    };
    let rows_state = state.clone();
    let rows_display = display.clone();
    let card_display = display.clone();
    let rows_site = site.clone();
    view()
        .flex_1()
        .child(
            view()
                .flex_row()
                .items_center()
                .gap(px(8.0 * sc))
                .px(px(16.0 * sc))
                .pt(px(8.0 * sc))
                .child(
                    view()
                        .w(px(44.0))
                        .h(px(44.0))
                        .rounded(px(8.0 * sc))
                        .items_center()
                        .justify_center()
                        .on_press(move || back())
                        .child(
                            image(ICON_CHEVRON)
                                .w(px(20.0 * sc))
                                .h(px(20.0 * sc))
                                .rotate(deg(180.0))
                                .tint_color(move || theme().foreground),
                        ),
                )
                .child(
                    view()
                        .flex_1()
                        .h(px(48.0))
                        .flex_row()
                        .items_center()
                        .gap(px(8.0 * sc))
                        .px(px(12.0 * sc))
                        .rounded(px(8.0 * sc))
                        .bg(move || theme().muted)
                        .child(
                            image(ICON_SEARCH)
                                .w(px(20.0 * sc))
                                .h(px(20.0 * sc))
                                .tint_color(move || theme().muted_foreground),
                        )
                        .child(
                            input()
                                .flex_1()
                                .h(px(48.0))
                                .value({
                                    let query = query.clone();
                                    move || query.get()
                                })
                                .on_change({
                                    let query = query.clone();
                                    let suggest = suggest.clone();
                                    move |value: &str| {
                                        query.set(value.to_owned());
                                        suggest(value.to_owned());
                                    }
                                })
                                .on_submit({
                                    let run = run.clone();
                                    move |_value: &str| run(None)
                                })
                                .placeholder("搜索电影、剧集、动漫…"),
                        )
                        .child(when(
                            { let query = query.clone(); move || !query.get().is_empty() },
                            {
                                let query = query.clone();
                                let suggest = suggest.clone();
                                move || {
                                    let query = query.clone();
                                    let suggest = suggest.clone();
                                    view().w(px(44.0)).h_full().items_center().justify_center()
                                        .on_press(move || {
                                            query.set(String::new());
                                            suggest(String::new());
                                        })
                                        .child(text("×").text_size(px(22.0)))
                                }
                            },
                        )),
                )
                .child(
                    view()
                        .h(px(48.0))
                        .px(px(14.0 * sc))
                        .rounded(px(8.0 * sc))
                        .items_center()
                        .justify_center()
                        .bg(BRAND)
                        .on_press({
                            let run = run.clone();
                            move || run(None)
                        })
                        .child(
                            text("搜索")
                                .text_size(px(14.0 * sc))
                                .font_weight(nsh_core::element::FontWeight::SEMIBOLD)
                                .text_color(rgb(0xffffff)),
                        ),
                ),
        )
        // The web's dropdown: the site's own suggestions for the current box,
        // shown while typing and gone once a search starts.
        .child(when(
            {
                let suggestions = suggestions.clone();
                let query = query.clone();
                move || !suggestions.get().is_empty() && !query.get().trim().is_empty()
            },
            {
                let suggestions = suggestions.clone();
                let pick = pick.clone();
                move || {
                    let list = suggestions.clone();
                    let pick = pick.clone();
                    view()
                        .mx(px(16.0 * sc))
                        .mt(px(6.0 * sc))
                        .rounded(px(8.0 * sc))
                        .border_1()
                        .border_color(move || theme().border)
                        .bg(move || theme().background)
                        .child(
                            scroll().max_h(px(216.0 * sc)).child(view().child(each(
                                move || list.get(),
                                |item: &String| item.clone(),
                                move |item: ReadSignal<String>, _| {
                                    let text_value = item.get();
                                    let choose = text_value.clone();
                                    let pick = pick.clone();
                                    view()
                                        .px(px(12.0 * sc))
                                        .py(px(10.0 * sc))
                                        .on_press(move || pick(choose.clone()))
                                        .child(
                                            text(text_value)
                                                .text_size(px(14.0 * sc))
                                                .text_color(move || theme().foreground),
                                        )
                                },
                            ))),
                        )
                }
            },
        ))
        // Progress is the only line that shows; once the stream ends it is gone.
        .child(when(
            {
                let state = state.clone();
                let running = running.clone();
                move || running.get() && state.get().error.is_empty()
            },
            {
                let state = state.clone();
                move || {
                    let snapshot = state.get();
                    let label = if snapshot.total == 0 {
                        "搜索中…".to_owned()
                    } else {
                        format!("搜索中… {}/{} 个源", snapshot.done, snapshot.total)
                    };
                    text(label)
                        .px(px(16.0 * sc))
                        .pt(px(8.0 * sc))
                        .text_size(px(12.0 * sc))
                        .text_color(move || theme().muted_foreground)
                }
            },
        ))
        .child(
            view().flex_1().child(
                scroll().flex_1()
                    .content_offset(point(px(0.0), px(offset.get_untracked())))
                    .event_throttle(100.0)
                    .on_scroll(move |event: &ScrollEvent| {
                        offset.set(event.offset.y.0.max(0.0));
                    })
                    .child(
                    view()
                        .gap(px(12.0 * sc))
                        .py(px(12.0 * sc))
                        .pb_8()
                        // The web shows keywords only while the page is idle:
                        // the sections disappear as soon as results arrive.
                        .child(when(
                            {
                                let history = history.clone();
                                let state = state.clone();
                                let running = running.clone();
                                move || {
                                    let snapshot = state.get();
                                    !running.get()
                                        && snapshot.error.is_empty()
                                        && snapshot.groups.is_empty()
                                        && !history.get().is_empty()
                                }
                            },
                            {
                                let history = history.clone();
                                let pick = pick.clone();
                                let remove = remove_history.clone();
                                let clear = clear_history.clone();
                                move || {
                                    let keyword = history.clone();
                                    let run = pick.clone();
                                    let forget = remove.clone();
                                    let wipe = clear.clone();
                                    view()
                                        .gap(px(8.0 * sc))
                                        .child(
                                            view()
                                                .flex_row()
                                                .items_center()
                                                .justify_between()
                                                .px(px(16.0 * sc))
                                                .child(
                                                    text("搜索历史")
                                                        .text_size(px(15.0 * sc))
                                                        .font_weight(
                                                            nsh_core::element::FontWeight::SEMIBOLD,
                                                        )
                                                        .text_color(move || theme().foreground),
                                                )
                                                .child(
                                                    view()
                                                        .px(px(8.0 * sc))
                                                        .py(px(4.0 * sc))
                                                        .rounded(px(6.0 * sc))
                                                        .on_press(move || wipe())
                                                        .child(
                                                            text("清空")
                                                                .text_size(px(12.0 * sc))
                                                                .text_color(move || {
                                                                    theme().muted_foreground
                                                                }),
                                                        ),
                                                ),
                                        )
                                        .child(
                                            view()
                                                .flex_row()
                                                .flex_wrap()
                                                .items_center()
                                                .gap(px(8.0 * sc))
                                                .px(px(16.0 * sc))
                                                .child(each(
                                                    move || keyword.get(),
                                                    |item: &String| item.clone(),
                                                    move |item: ReadSignal<String>, _| {
                                                        let word = item.get();
                                                        let search_word = word.clone();
                                                        let delete_word = word.clone();
                                                        let run = run.clone();
                                                        let forget = forget.clone();
                                                        view()
                                                            .flex_row()
                                                            .items_center()
                                                            .gap(px(4.0 * sc))
                                                            .pl(px(12.0 * sc))
                                                            .pr(px(6.0 * sc))
                                                            .py(px(6.0 * sc))
                                                            .rounded(px(999.0 * sc))
                                                            .bg(move || theme().muted)
                                                            .child(
                                                                view()
                                                                    .on_press(move || {
                                                                        run(search_word.clone())
                                                                    })
                                                                    .child(
                                                                        text(word)
                                                                            .text_size(px(13.0 * sc))
                                                                            .text_color(move || {
                                                                                theme().foreground
                                                                            }),
                                                                    ),
                                                            )
                                                            .child(
                                                                view()
                                                                    .w(px(18.0 * sc))
                                                                    .h(px(18.0 * sc))
                                                                    .items_center()
                                                                    .justify_center()
                                                                    .on_press(move || {
                                                                        forget(delete_word.clone())
                                                                    })
                                                                    .child(
                                                                        text("×")
                                                                            .text_size(px(13.0 * sc))
                                                                            .text_color(move || {
                                                                                theme()
                                                                                    .muted_foreground
                                                                            }),
                                                                    ),
                                                            )
                                                    },
                                                )),
                                        )
                                }
                            },
                        ))
                        .child(when(
                            {
                                let error = history_error.clone();
                                move || !error.get().is_empty()
                            },
                            {
                                let error = history_error.clone();
                                move || {
                                    text({ let error = error.clone(); move || error.get() })
                                        .px(px(16.0 * sc))
                                        .text_size(px(12.0 * sc))
                                        .text_color(move || theme().muted_foreground)
                                }
                            },
                        ))
                        .child(when(
                            {
                                let state = state.clone();
                                move || !state.get().error.is_empty()
                            },
                            {
                                let state = state.clone();
                                let run = run.clone();
                                move || {
                                    let message = state.get().error;
                                    let retry = run.clone();
                                    let submitted = state.get_untracked().query;
                                    view()
                                        .items_center()
                                        .gap(px(12.0 * sc))
                                        .py(px(48.0 * sc))
                                        .child(
                                            text(message)
                                                .text_size(px(14.0 * sc))
                                                .text_color(move || theme().muted_foreground),
                                        )
                                        .child(
                                            view()
                                                .px(px(16.0 * sc))
                                                .py(px(8.0 * sc))
                                                .rounded(px(8.0 * sc))
                                                .bg(BRAND)
                                                .on_press(move || retry(Some(submitted.clone())))
                                                .child(
                                                    text("重试")
                                                        .text_size(px(14.0 * sc))
                                                        .text_color(rgb(0xffffff)),
                                                ),
                                        )
                                }
                            },
                        ))
                        .child(when(
                            {
                                let state = state.clone();
                                let running = running.clone();
                                move || {
                                    let snapshot = state.get();
                                    !running.get()
                                        && snapshot.error.is_empty()
                                        && snapshot.groups.is_empty()
                                }
                            },
                            {
                                let query = query.clone();
                                let state = state.clone();
                                move || {
                                    let snapshot = state.get();
                                    let hint = if !snapshot.complete && snapshot.groups.is_empty() {
                                        if query.get().trim().is_empty() {
                                            "输入关键词开始搜索"
                                        } else {
                                            "按「搜索」开始查找"
                                        }
                                    } else {
                                        "没有找到相关内容，换个关键词试试"
                                    };
                                    view()
                                        .items_center()
                                        .gap(px(8.0 * sc))
                                        .py(px(64.0 * sc))
                                        .child(
                                            image(ICON_SEARCH)
                                                .w(px(40.0 * sc))
                                                .h(px(40.0 * sc))
                                                .tint_color(move || theme().border),
                                        )
                                        .child(
                                            text(hint)
                                                .text_size(px(14.0 * sc))
                                                .text_color(move || theme().muted_foreground),
                                        )
                                }
                            },
                        ))
                        .child(when(
                            {
                                let state = state.clone();
                                move || !state.get().query.is_empty()
                            },
                            move || search_controls(
                                state.clone(), display.clone(), advanced.clone(), refresh_results.clone(), sc,
                            ),
                        ))
                        .child(each(
                            move || rows_display.get().rows(&rows_state.get()),
                            |row: &Vec<search::SearchItem>| {
                                row.first()
                                    .map(|item| format!("{}:{}", item.source, item.id))
                                    .unwrap_or_default()
                            },
                            {
                                let site = rows_site.clone();
                                let open = open.clone();
                                move |row: ReadSignal<Vec<search::SearchItem>>, _index| {
                                    view()
                                        .flex_row()
                                        .gap(px(POSTER_GAP))
                                        .px(px(CONTENT_GUTTER))
                                        .child(each(
                                            move || row.get(),
                                            |item: &search::SearchItem| {
                                                format!("{}:{}", item.source, item.id)
                                            },
                                            {
                                                let site = site.clone();
                                                let open = open.clone();
                                                let display = card_display.clone();
                                                move |item: ReadSignal<search::SearchItem>, _index| {
                                                    let display_width = display.clone();
                                                    view().w(move || {
                                                        if display_width.get().list {
                                                            px(content_width)
                                                        } else {
                                                            px(card_w)
                                                        }
                                                    }).child(when(
                                                        { let display = display.clone(); move || display.get().list },
                                                        { let item = item.clone(); let open = open.clone(); move || {
                                                            search_list_row(item.clone(), sc, open.clone())
                                                        }},
                                                    )).child(
                                                        when(
                                                            { let display = display.clone(); move || !display.get().list },
                                                            { let site = site.clone(); let open = open.clone(); let display = display.clone(); move || {
                                                                search_grid_card(item.clone(), display.clone(), port, sc, card_w, site.clone(), open.clone())
                                                            }},
                                                        )
                                                    )
                                                }
                                            },
                                        ))
                                }
                            },
                        )),
                ),
            ),
        )
}

fn search_controls(
    state: Signal<search::SearchSnapshot>,
    display: Signal<search::DisplayOptions>,
    advanced: Signal<bool>,
    refresh: impl Fn() + Clone + 'static,
    scale: f32,
) -> impl IntoElement {
    let list = display.clone();
    let exact = display.clone();
    let order = display.clone();
    let aggregate = display.clone();
    let reset = display.clone();
    let count_display = display.clone();
    let count_state = state.clone();
    view()
        .px(px(CONTENT_GUTTER))
        .gap_1()
        .child(view().flex_row().items_center().justify_between()
            .child(text({
                let state = state.clone();
                move || format!("搜索结果 ({})", state.get().result_count())
            }).font_weight(nsh_core::element::FontWeight::SEMIBOLD))
            .child(plain_button("刷新结果", scale, refresh)))
        .child(scroll().horizontal().h(px(44.0)).child(
            view().flex_row().gap_2()
                .child(search_option(move || if aggregate.get().all { "全部来源" } else { "聚合结果" }.into(), scale, {
                    let display = display.clone();
                    move || display.update(|options| options.all = !options.all)
                }))
                .child(search_option(move || if list.get().list { "列表" } else { "海报" }.into(), scale, {
                    let display = display.clone();
                    move || {
                        let is_list = !display.get_untracked().list;
                        display.update(|options| options.list = is_list);
                        let _ = Storage::set_item("search_result_display", if is_list { "list" } else { "card" });
                    }
                }))
                .child(search_option(move || if exact.get().exact { "精确匹配：开" } else { "精确匹配：关" }.into(), scale, {
                    let display = display.clone();
                    move || display.update(|options| options.exact = !options.exact)
                }))
                .child(search_option(move || order.get().order.label().into(), scale, {
                    let display = display.clone();
                    move || display.update(|options| options.order = options.order.next())
                }))
                .child(plain_button("重置筛选", scale, move || reset.update(search::DisplayOptions::clear_filters))),
        ))
        .child(search_option(
            { let advanced = advanced.clone(); move || if advanced.get() { "收起筛选" } else { "高级筛选" }.into() },
            scale,
            { let advanced = advanced.clone(); move || advanced.update(|open| *open = !*open) },
        ))
        .child(when(move || advanced.get(), move || view().gap_1()
            .child(search_filter_row("来源", state.clone(), display.clone(), search::Filter::Source, scale))
            .child(search_filter_row("片名", state.clone(), display.clone(), search::Filter::Title, scale))
            .child(search_filter_row("年份", state.clone(), display.clone(), search::Filter::Year, scale))))
        .child(text(move || {
            let count = count_display.get().items(&count_state.get()).len();
            if count == 0 { "当前筛选没有结果".into() } else { format!("显示 {count} 项结果") }
        }).text_size(px(12.0 * scale)).text_color(move || theme().muted_foreground))
}

fn search_filter_row(
    label: &'static str,
    state: Signal<search::SearchSnapshot>,
    display: Signal<search::DisplayOptions>,
    filter: search::Filter,
    scale: f32,
) -> impl IntoElement {
    let all = display.clone();
    scroll().horizontal().h(px(36.0 * scale)).child(
        view().flex_row().gap_2()
            .child(search_option({
                let display = display.clone();
                move || if filter.value(&display.get()).is_empty() {
                    format!("✓ 全部{label}")
                } else {
                    format!("全部{label}")
                }
            }, scale, move || all.update(|options| filter.set(options, String::new()))))
            .child(each(
                move || filter.choices(&state.get(), &display.get()),
                |entry: &(String, String)| entry.0.clone(),
                move |entry: ReadSignal<(String, String)>, _| {
                    let selected = display.clone();
                    let change = display.clone();
                    let choice = entry.clone();
                    search_option(move || {
                        let (key, title) = entry.get();
                        if filter.value(&selected.get()) == key { format!("✓ {title}") } else { title }
                    }, scale, move || {
                        change.update(|options| filter.set(options, choice.get_untracked().0));
                    })
                },
            )),
    )
}

fn search_option(
    label: impl Fn() -> String + 'static,
    scale: f32,
    press: impl Fn() + 'static,
) -> impl IntoElement {
    view().px(px(10.0 * scale)).py(px(5.0 * scale)).justify_center().rounded(px(8.0 * scale))
        .bg(move || theme().muted)
        .on_press(press)
        .child(text(label).text_size(px(12.0 * scale)))
}

fn search_list_row(
    item: ReadSignal<search::SearchItem>,
    scale: f32,
    open: impl Fn(search::SearchItem, bool) + Clone + 'static,
) -> impl IntoElement {
    let selected = item.clone();
    let show = open.clone();
    let details = item.clone();
    let title = item.clone();
    view()
        .flex_1()
        .gap_1()
        .p_2()
        .rounded(px(8.0 * scale))
        .bg(move || theme().muted)
        .on_press(move || open(selected.get(), true))
        .on_long_press(move || show(details.get(), false))
        .child(text(move || title.get().title).text_size(px(15.0 * scale)))
        .child(text(move || {
            let item = item.get();
            [item.year, item.source_name, item.remarks]
                .into_iter().filter(|part| !part.is_empty()).collect::<Vec<_>>().join(" · ")
        }).text_size(px(12.0 * scale)).text_color(move || theme().muted_foreground))
}

fn search_grid_card(
    item: ReadSignal<search::SearchItem>,
    display: Signal<search::DisplayOptions>,
    port: u16,
    scale: f32,
    card_w: f32,
    site: String,
    open: impl Fn(search::SearchItem, bool) + Clone + 'static,
) -> impl IntoElement {
    let poster_site = site;
    let selected = item.clone();
    let show = open.clone();
    let details = item.clone();
    view()
        .on_press(move || open(selected.get(), true))
        .on_long_press(move || show(details.get(), false))
        .w(px(card_w))
        .gap(px(8.0 * scale))
        .child(
            view()
                .w(px(card_w))
                .aspect_ratio(2.0 / 3.0)
                .rounded(px(8.0 * scale))
                .overflow_hidden()
                .bg(move || theme().muted)
                .child(
                    view()
                        .absolute()
                        .inset_0()
                        .items_center()
                        .justify_center()
                        .child(
                            image(ICON_FILM)
                                .w(px(28.0 * scale))
                                .h(px(28.0 * scale))
                                .tint_color(move || theme().border),
                        ),
                )
                .child(
                    image({
                        let item = item.clone();
                        let poster_site = poster_site.clone();
                        move || image_url(port, &poster_site, &item.get().poster)
                    })
                    .absolute()
                    .inset_0()
                    .w_full()
                    .h_full(),
                ),
        )
        .child(
            text(move || item.get().title)
                .text_size(px(14.0 * scale))
                .font_weight(nsh_core::element::FontWeight::SEMIBOLD)
                .number_of_lines(1),
        )
        .child(text(move || {
            let item = item.get();
            if display.get().all && !item.source_name.is_empty() {
                if item.year.is_empty() { item.source_name } else { format!("{} · {}", item.year, item.source_name) }
            } else {
                item.year
            }
        }).text_size(px(11.0 * scale)).text_color(move || theme().muted_foreground).number_of_lines(1))
}

fn quick_icon(
    icon: ImageAsset,
    scale: f32,
    on_press: impl Fn() + 'static,
) -> impl IntoElement {
    view()
        .w(px(44.0))
        .h(px(44.0))
        .rounded(px(8.0 * scale))
        .items_center()
        .justify_center()
        .on_press(on_press)
        .child(
            image(icon)
                .w(px(20.0 * scale))
                .h(px(20.0 * scale))
                .tint_color(move || theme().foreground),
        )
}

fn page_get(page: &Signal<&'static str>) -> &'static str {
    page.get()
}

fn card(
    movie: Movie,
    port: u16,
    scale: f32,
    card_width: f32,
    site: String,
    on_press: impl Fn(Movie) + 'static,
    on_details: impl Fn(Movie) + 'static,
) -> impl IntoElement {
    let poster = movie.poster.clone();
    let rate = movie.rate.clone();
    let progress = movie.progress;
    let release = movie.release_date.clone();
    let playable = release.is_none();
    let width = px(card_width);
    view()
        .w(width)
        .gap(px(8.0 * scale))
        .on_press({
            let movie = movie.clone();
            move || { if playable { on_press(movie.clone()); } }
        })
        .on_long_press({
            let movie = movie.clone();
            move || { if playable { on_details(movie.clone()); } }
        })
        .child(
            view()
                .w(width)
                .aspect_ratio(2.0 / 3.0)
                .rounded(px(8.0 * scale))
                .overflow_hidden()
                .bg(move || theme().muted)
                .child(
                    image(image_url(port, &site, &poster))
                        .absolute()
                        .inset_0()
                        .w_full()
                        .h_full(),
                )
                .child(
                    when(
                        {
                            let rate = rate.clone();
                            move || !rate.is_empty()
                        },
                        {
                            let rate = rate.clone();
                            move || {
                                let value = rate.clone();
                                let (background, ink) = rating_style(&value);
                                view()
                                    .absolute()
                                    .top(px(6.0 * scale))
                                    .left(px(6.0 * scale))
                                    .px(px(5.0 * scale))
                                    .py(px(2.0 * scale))
                                    .bg(background)
                                    .rounded(px(4.0 * scale))
                                    .child(
                                        text(value)
                                            .text_size(px(11.0 * scale))
                                            .font_weight(nsh_core::element::FontWeight::SEMIBOLD)
                                            .text_color(ink),
                                    )
                            }
                        },
                    ),
                )
                .child(when(
                    move || progress > 0.0,
                    move || {
                        view()
                            .absolute()
                            .bottom_0()
                            .left_0()
                            .w(px(card_width * progress as f32))
                            .h(px(3.0 * scale))
                            .bg(BRAND)
                    },
                )),
        )
        .child(
            text(movie.title.clone())
                .text_size(px(14.0 * scale))
                .font_weight(nsh_core::element::FontWeight::SEMIBOLD)
                .line_height(px(20.0 * scale))
                .number_of_lines(1),
        )
        .child(when({ let release = release.clone(); move || release.is_some() }, move || {
            let label = match release.as_deref() {
                Some(date) if !date.is_empty() => format!("{date} 上映"),
                _ => "上映日期待定".to_owned(),
            };
            text(label).text_size(px(12.0))
                .number_of_lines(1).text_color(move || theme().muted_foreground)
        }))
}

/// The web's continue-watching card: a 180x120 still with an information bar.
fn history_card(
    movie: Movie,
    port: u16,
    scale: f32,
    site: String,
    on_press: impl Fn(Movie) + 'static,
) -> impl IntoElement {
    let poster = movie.poster.clone();
    let progress = movie.progress as f32;
    // 新集数角标：网页 ContinueWatching 快照认为有新增集数时在封面右上角打点。
    let new_episodes = movie.new_episodes;
    let width = px(180.0 * scale);
    view()
        .w(width)
        .on_press({
            let movie = movie.clone();
            move || on_press(movie.clone())
        })
        .child(
            view()
                .w(width)
                .aspect_ratio(3.0 / 2.0)
                .rounded(px(8.0 * scale))
                .overflow_hidden()
                .bg(move || theme().muted)
                .child(
                    image(image_url(port, &site, &poster))
                        .absolute()
                        .inset_0()
                        .w_full()
                        .h_full(),
                )
                .child(
                    view()
                        .absolute()
                        .bottom_0()
                        .left_0()
                        .w_full()
                        .bg(rgba(0x000000A6))
                        .px(px(6.0 * scale))
                        .pt(px(14.0 * scale))
                        .pb(px(5.0 * scale))
                        .gap(px(2.0 * scale))
                        .child(
                            text(movie.title.clone())
                                .text_size(px(12.0 * scale))
                                .font_weight(nsh_core::element::FontWeight::SEMIBOLD)
                                .text_color(rgb(0xffffff))
                                .number_of_lines(1),
                        )
                        .child(
                            view()
                                .flex_row()
                                .items_center()
                                .justify_between()
                                .child(
                                    text(movie.elapsed.clone())
                                        .text_size(px(10.0 * scale))
                                        .text_color(rgba(0xFFFFFFB3)),
                                )
                                .child(
                                    view()
                                        .px(px(3.0 * scale))
                                        .rounded(px(2.0 * scale))
                                        .border(px(1.0))
                                        .border_color(rgba(0xFFFFFF80))
                                        .child(
                                            text(movie.source_name.clone())
                                                .text_size(px(10.0 * scale))
                                                .text_color(rgba(0xFFFFFFD9)),
                                        ),
                                ),
                        ),
                )
                .child(when(
                    move || new_episodes > 0,
                    move || {
                        view()
                            .absolute()
                            .top(px(4.0 * scale))
                            .right(px(4.0 * scale))
                            .w(px(18.0 * scale))
                            .h(px(18.0 * scale))
                            .items_center()
                            .justify_center()
                            .rounded(px(9.0 * scale))
                            .bg(rgba(0x0EA5E94D))
                            .child(
                                view()
                                    .w(px(9.0 * scale))
                                    .h(px(9.0 * scale))
                                    .rounded(px(4.5 * scale))
                                    .bg(rgba(0x0EA5E9FF)),
                            )
                    },
                ))
                .child(when(
                    move || progress > 0.0,
                    move || {
                        view()
                            .absolute()
                            .bottom_0()
                            .left_0()
                            .w(px(180.0 * scale * progress))
                            .h(px(2.0 * scale))
                            .bg(BRAND)
                    },
                )),
        )
}

#[allow(clippy::too_many_arguments)]
fn user_menu(
    library: library::Controller,
    notifications: notifications::Controller,
    page: Signal<&'static str>,
    scale: f32,
) -> impl IntoElement {
    let dismiss = library.overlay.clone();
    let personal = library.clone();
    let notice = library.clone();
    let favorites = library.clone();
    let history = library.clone();
    let sign_out = library.clone();
    view().absolute().inset_0()
        .child(view().absolute().inset_0().on_press(move || dismiss.set("")))
        .child(view().absolute().top(px(48.0)).right(px(12.0)).w(px(224.0))
            .p_2().gap_1().rounded(px(12.0)).border(px(1.0))
            .border_color(move || theme().border).bg(move || theme().background)
            .child(plain_button("个人中心与设置", scale, move || personal.open_me()))
            .child(plain_button("通知中心", scale, move || {
                notice.notification_origin.set(page.get_untracked());
                notice.overlay.set("");
                notifications.open();
            }))
            .child(plain_button("我的收藏", scale, move || favorites.open_favorites()))
            .child(plain_button("播放记录", scale, move || history.open_history()))
            .child(plain_button("退出登录", scale, move || sign_out.request_clear("logout"))))
}

fn top_bar(
    scale: ReadSignal<f32>,
    dark: ReadSignal<bool>,
    toggle: impl Fn() + 'static,
    page: Signal<&'static str>,
    username: Signal<String>,
    search_origin: Signal<&'static str>,
    self_check: impl Fn() + 'static,
    open_me: impl Fn() + 'static,
) -> impl IntoElement {
    let home = page.clone();
    view()
        .h(px(48.0))
        .flex_row()
        .items_center()
        .px(px(12.0))
        .bg(move || theme().background)
        .border_b(px(1.0))
        .border_color(move || theme().border)
        .child(
            view()
                .w(px(44.0))
                .h(px(44.0))
                .items_center()
                .justify_center()
                .on_press({
                    let page = page.clone();
                    move || {
                        search_origin.set(page.get_untracked());
                        page.set("search");
                    }
                })
                .child(
                    image(ICON_SEARCH)
                        .w(move || px(24.0 * scale.get()))
                        .h(move || px(24.0 * scale.get()))
                        .tint_color(move || theme().foreground),
                ),
        )
        .child(view().w(px(44.0)))
        .child(
            view()
                .flex_1()
                .items_center()
                .on_press(move || home.set("home"))
                .on_long_press(self_check)
                .child(
                    text("MoonTVPlus")
                        .text_size(px(18.0))
                        .number_of_lines(1)
                        .font_weight(nsh_core::element::FontWeight::BOLD)
                        .text_color(BRAND),
                ),
        )
        .child(
            view()
                .w(px(44.0))
                .h(px(44.0))
                .items_center()
                .justify_center()
                .on_press(toggle)
                .child(
                    image(move || if dark.get() { ICON_SUN } else { ICON_MOON })
                        .w(move || px(24.0 * scale.get()))
                        .h(move || px(24.0 * scale.get()))
                        .tint_color(move || theme().foreground),
                ),
        )
        .child(
            view()
                .w(px(44.0))
                .h(px(44.0))
                .rounded(move || px(20.0 * scale.get()))
                .items_center()
                .justify_center()
                .bg(move || theme().muted)
                .on_press(open_me)
                .child(
                    text({
                        let username = username.clone();
                        move || {
                            username
                                .get()
                                .chars()
                                .next()
                                .unwrap_or('M')
                                .to_uppercase()
                                .to_string()
                        }
                    })
                    .text_size(move || px(14.0 * scale.get()))
                    .font_weight(nsh_core::element::FontWeight::SEMIBOLD)
                    .text_color(move || theme().foreground),
                ),
        )
}

type NavItem = (&'static str, &'static str, ImageAsset);

fn bottom_bar(
    items: impl Fn() -> Vec<NavItem> + 'static,
    active: impl Fn() -> String + Clone + 'static,
    select: impl Fn(&'static str) + Clone + 'static,
) -> impl IntoElement {
    scroll().horizontal().h(px(56.0)).child(
        view().flex_row().h(px(56.0))
            .bg(move || theme().background)
            .border_t(px(1.0)).border_color(move || theme().border)
            .child(each(items, |item: &NavItem| item.0, move |item: ReadSignal<NavItem>, _| {
                let (key, label, icon) = item.get();
                let select = select.clone();
                let active = active.clone();
                let ink = move || if active() == key { BRAND } else { theme().muted_foreground };
                view().w(move || px(mobile_width() / 5.0)).h(px(55.0)).flex_shrink_0()
                    .items_center().justify_center().gap(px(2.0))
                    .on_press(move || select(key))
                    .child(image(icon).w(px(24.0)).h(px(24.0)).tint_color(ink.clone()))
                    .child(text(label).text_size(px(12.0)).text_color(ink))
            })),
    )
}
