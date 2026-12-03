//! Per-source streaming search: `/api/search/ws` is an SSE endpoint, and the
//! host `fetch` cannot read a body incrementally, so the stream is consumed on
//! a plain thread with `ureq` and drained into the UI through a shared queue.

use std::{
    collections::{BTreeMap, HashMap, HashSet},
    io::{BufRead, BufReader},
    sync::{
        atomic::{AtomicBool, Ordering},
        Arc, Mutex,
    },
    time::{Duration, Instant},
};

use serde_json::Value;

use nsh_core::prelude::*;

use super::{api, bg, bg_bounded};

const CACHE_TTL: Duration = Duration::from_secs(5 * 60);

#[derive(Clone, PartialEq, Default, Debug)]
pub struct SearchItem {
    pub id: String,
    pub title: String,
    pub poster: String,
    pub year: String,
    pub type_name: String,
    pub remarks: String,
    pub source: String,
    pub source_name: String,
    pub episodes: usize,
    pub first_episode_title: String,
    pub special: bool,
}

#[derive(Clone, PartialEq, Default, Debug)]
pub struct SearchGroup {
    pub source: String,
    pub name: String,
    /// `done`, `error` or `timeout`.
    pub status: String,
    pub message: String,
    pub items: Vec<SearchItem>,
}

#[derive(Clone, PartialEq, Default, Debug)]
pub struct SearchSnapshot {
    pub query: String,
    pub total: usize,
    pub done: usize,
    pub complete: bool,
    pub error: String,
    pub groups: Vec<SearchGroup>,
    /// Time from starting the stream to the first source with results.
    pub first_ms: u64,
    /// Time from starting the stream to the complete event.
    pub total_ms: u64,
    /// True when the snapshot came from the five minute cache.
    pub cached: bool,
}

impl SearchSnapshot {
    pub fn result_count(&self) -> usize {
        self.groups.iter().map(|group| group.items.len()).sum()
    }

    pub fn related_sources(&self, item: &SearchItem) -> Vec<SearchItem> {
        let title = normalized_title(&item.title);
        let year = known_year(&item.year);
        let is_movie = movie_type(item);
        self.groups.iter().flat_map(|group| &group.items)
            .filter(|candidate| {
                normalized_title(&candidate.title) == title && movie_type(candidate) == is_movie
                    && (known_year(&candidate.year).is_none() || known_year(&candidate.year) == year)
            })
            .cloned().collect()
    }
}

fn normalized_title(title: &str) -> String {
    let normalized: String = title.chars().filter(|ch| {
        ch.is_ascii_alphanumeric() || *ch == '_' || ('\u{4e00}'..='\u{9fa5}').contains(ch)
    }).collect();
    if normalized.is_empty() { title.trim().to_owned() } else { normalized }
}

fn known_year(year: &str) -> Option<u16> {
    let year = year.trim();
    (year.len() == 4 && year.bytes().all(|byte| byte.is_ascii_digit()))
        .then(|| year.parse::<u16>().ok()).flatten()
}

fn movie_type(item: &SearchItem) -> bool {
    let kind = item.type_name.to_ascii_lowercase();
    if kind.contains("电影") || kind.contains("movie") || (kind.ends_with('片') && !kind.contains("动漫")) {
        return true;
    }
    if ["剧", "动漫", "综艺", "anime"].into_iter().any(|word| kind.contains(word)) {
        return false;
    }
    static EPISODE: std::sync::OnceLock<regex::Regex> = std::sync::OnceLock::new();
    let numbered = EPISODE.get_or_init(|| regex::Regex::new(r"(?i)(第[0-9]+[集话]|EP?[0-9]+)").unwrap());
    item.episodes == 1 && !numbered.is_match(&item.first_episode_title)
}

#[derive(Clone, Default, PartialEq)]
pub struct DisplayOptions {
    pub all: bool,
    pub list: bool,
    pub exact: bool,
    pub order: YearOrder,
    aggregated: FilterValues,
    individual: FilterValues,
}

#[derive(Clone, Default, PartialEq)]
struct FilterValues {
    source: String,
    title: String,
    year: String,
}

#[derive(Clone, Copy, Default, PartialEq)]
pub enum YearOrder {
    #[default]
    Default,
    Newest,
    Oldest,
}

impl YearOrder {
    pub fn label(self) -> &'static str {
        match self {
            Self::Default => "默认顺序",
            Self::Newest => "年份从新到旧",
            Self::Oldest => "年份从旧到新",
        }
    }

    pub fn next(self) -> Self {
        match self {
            Self::Default => Self::Newest,
            Self::Newest => Self::Oldest,
            Self::Oldest => Self::Default,
        }
    }
}

#[derive(Clone, Copy, PartialEq)]
pub enum Filter {
    Source,
    Title,
    Year,
}

impl Filter {
    pub fn value(self, options: &DisplayOptions) -> &str {
        let values = if options.all { &options.individual } else { &options.aggregated };
        match self {
            Self::Source => &values.source,
            Self::Title => &values.title,
            Self::Year => &values.year,
        }
    }

    pub fn set(self, options: &mut DisplayOptions, value: String) {
        let values = if options.all { &mut options.individual } else { &mut options.aggregated };
        match self {
            Self::Source => values.source = value,
            Self::Title => values.title = value,
            Self::Year => values.year = value,
        }
    }

    fn item_value(self, item: &SearchItem) -> &str {
        match self {
            Self::Source => &item.source,
            Self::Title => &item.title,
            Self::Year => item.year.trim(),
        }
    }

    pub fn choices(self, snapshot: &SearchSnapshot, options: &DisplayOptions) -> Vec<(String, String)> {
        let mut choices = BTreeMap::new();
        for group in options.filtered_groups(snapshot, Some(self)) {
            let count = if matches!(self, Self::Source) { group.len() } else { 1 };
            for item in group.into_iter().take(count) {
                let key = self.item_value(item);
                if key.is_empty() || (matches!(self, Self::Year) && known_year(key).is_none()) {
                    continue;
                }
                let label = if matches!(self, Self::Source) && !item.source_name.is_empty() {
                    &item.source_name
                } else {
                    key
                };
                choices.entry(key.to_owned()).or_insert_with(|| label.to_owned());
            }
        }
        let mut choices: Vec<_> = choices.into_iter().collect();
        if matches!(self, Self::Year) {
            choices.sort_by_key(|(year, _)| std::cmp::Reverse(year.parse::<u16>().unwrap_or(0)));
        } else {
            choices.sort_by(|a, b| a.1.cmp(&b.1));
        }
        choices
    }
}

impl DisplayOptions {
    pub fn clear_filters(&mut self) {
        self.aggregated = FilterValues::default();
        self.individual = FilterValues::default();
    }

    fn filtered_groups<'a>(&self, snapshot: &'a SearchSnapshot, ignore: Option<Filter>) -> Vec<Vec<&'a SearchItem>> {
        let query = snapshot.query.trim().to_lowercase();
        let mut seen_items = HashSet::new();
        let items = snapshot.groups.iter().flat_map(|group| &group.items)
            .filter(|item| !self.exact || item.title.to_lowercase().contains(&query))
            .filter(|&item| seen_items.insert((item.source.as_str(), item.id.as_str())));
        let groups: Vec<_> = if self.all {
            items.map(|item| vec![item]).collect()
        } else {
            aggregate(items)
        };
        groups.into_iter().filter(|group| {
            [Filter::Source, Filter::Title, Filter::Year].into_iter().all(|filter| {
                let selected = filter.value(self);
                ignore == Some(filter) || selected.is_empty() || match filter {
                    Filter::Source => group.iter().any(|item| filter.item_value(item) == selected),
                    _ => filter.item_value(group[0]) == selected,
                }
            })
        }).collect()
    }

    pub fn items<'a>(&self, snapshot: &'a SearchSnapshot) -> Vec<&'a SearchItem> {
        let mut items: Vec<_> = self.filtered_groups(snapshot, None)
            .into_iter().filter_map(|group| group.first().copied()).collect();
        if self.order != YearOrder::Default {
            items.sort_by(|a, b| {
                let rank = |item: &SearchItem| {
                    let year = known_year(&item.year).map(i32::from);
                    let year_rank = year.map(|year| if self.order == YearOrder::Newest { -year } else { year });
                    (year_rank.is_none(), year_rank.unwrap_or_default(), item.title.trim() != snapshot.query.trim())
                };
                rank(a).cmp(&rank(b)).then_with(|| {
                    if self.order == YearOrder::Newest { b.title.cmp(&a.title) } else { a.title.cmp(&b.title) }
                })
            });
        }
        items
    }

    pub fn rows(&self, snapshot: &SearchSnapshot) -> Vec<Vec<SearchItem>> {
        let columns = if self.list { 1 } else { 3 };
        self.items(snapshot).chunks(columns)
            .map(|row| row.iter().map(|item| (*item).clone()).collect())
            .collect()
    }
}

fn aggregate<'a>(items: impl Iterator<Item = &'a SearchItem>) -> Vec<Vec<&'a SearchItem>> {
    let mut by_title = HashMap::new();
    let mut preliminary: Vec<Vec<&SearchItem>> = Vec::new();
    for item in items {
        let key = (normalized_title(&item.title), movie_type(item));
        let index = *by_title.entry(key).or_insert_with(|| {
            preliminary.push(Vec::new());
            preliminary.len() - 1
        });
        preliminary[index].push(item);
    }
    let mut groups = Vec::new();
    for title in preliminary {
        let mut missing_year = Vec::new();
        let mut years: Vec<(u16, Vec<&SearchItem>)> = Vec::new();
        for item in title {
            match known_year(&item.year) {
                Some(year) => {
                    if let Some((_, group)) = years.iter_mut().find(|(existing, _)| *existing == year) {
                        group.push(item);
                    } else {
                        years.push((year, vec![item]));
                    }
                }
                None => missing_year.push(item),
            }
        }
        if years.is_empty() {
            groups.push(missing_year);
        } else {
            groups.extend(years.into_iter().map(|(_, mut group)| {
                group.extend(missing_year.iter().copied());
                group
            }));
        }
    }
    groups
}

pub enum Msg {
    Start(usize),
    Group(SearchGroup),
    Complete,
    Failed(String),
}

pub struct Handle {
    queue: Arc<Mutex<Vec<Msg>>>,
    cancel: Arc<AtomicBool>,
}

impl Handle {
    pub fn drain(&self) -> Vec<Msg> {
        let mut queue = self.queue.lock().unwrap();
        std::mem::take(&mut *queue)
    }

    pub fn cancel(&self) {
        self.cancel.store(true, Ordering::Relaxed);
    }
}

impl Drop for Handle {
    fn drop(&mut self) {
        self.cancel();
    }
}

struct CacheEntry {
    key: (String, [u8; 32], String),
    at: Instant,
    snapshot: SearchSnapshot,
}

static CACHE: Mutex<Vec<CacheEntry>> = Mutex::new(Vec::new());

fn cache_key(site: &str, token: &str, query: &str) -> (String, [u8; 32], String) {
    use sha2::{Digest, Sha256};
    (site.to_owned(), Sha256::digest(token.as_bytes()).into(), query.trim().to_lowercase())
}

pub fn cache_get(site: &str, token: &str, query: &str) -> Option<SearchSnapshot> {
    let key = cache_key(site, token, query);
    let cache = CACHE.lock().unwrap();
    cache
        .iter()
        .find(|entry| entry.key == key && entry.at.elapsed() < CACHE_TTL)
        .map(|entry| entry.snapshot.clone())
}

pub fn cache_put(site: &str, token: &str, snapshot: &SearchSnapshot) {
    let key = cache_key(site, token, &snapshot.query);
    let mut cache = CACHE.lock().unwrap();
    cache.retain(|entry| entry.key != key && entry.at.elapsed() < CACHE_TTL);
    cache.insert(
        0,
        CacheEntry {
            key,
            at: Instant::now(),
            snapshot: snapshot.clone(),
        },
    );
    cache.truncate(8);
}

/// Source names carry emoji the Android font cannot draw; drop them so the
/// list never shows tofu boxes.
fn clean_name(name: &str) -> String {
    let filtered: String = name
        .chars()
        .filter(|value| {
            let code = *value as u32;
            !(0x1F000..=0x1FAFF).contains(&code)
                && !(0x2600..=0x27BF).contains(&code)
                && !(0x2B00..=0x2BFF).contains(&code)
                && !(0x2190..=0x21FF).contains(&code)
                && code != 0xFE0F
        })
        .collect();
    filtered.trim().to_owned()
}

pub fn parse_item(value: &Value) -> Option<SearchItem> {
    let title = value["title"].as_str().unwrap_or_default().trim().to_owned();
    if title.is_empty() {
        return None;
    }
    Some(SearchItem {
        id: value["id"]
            .as_str()
            .map(str::to_owned)
            .or_else(|| value["id"].as_u64().map(|id| id.to_string()))
            .unwrap_or_default(),
        title,
        poster: value["poster"].as_str().unwrap_or_default().to_owned(),
        year: value["year"]
            .as_str()
            .map(str::to_owned)
            .or_else(|| value["year"].as_u64().map(|year| year.to_string()))
            .unwrap_or_default(),
        type_name: value["type_name"].as_str().unwrap_or_default().to_owned(),
        remarks: value["vod_remarks"].as_str().unwrap_or_default().to_owned(),
        source: value["source"].as_str().unwrap_or_default().to_owned(),
        source_name: value["source_name"].as_str().unwrap_or_default().to_owned(),
        episodes: value["episodes"].as_array().map(Vec::len).unwrap_or(0),
        first_episode_title: value["episodes_titles"].get(0).and_then(Value::as_str)
            .unwrap_or_default().to_owned(),
        special: false,
    })
}

fn apply(queue: &Mutex<Vec<Msg>>, payload: &str) {
    let Ok(value) = serde_json::from_str::<Value>(payload) else {
        return;
    };
    let mut queue = queue.lock().unwrap();
    match value["type"].as_str().unwrap_or_default() {
        "start" => queue.push(Msg::Start(value["totalSources"].as_u64().unwrap_or(0) as usize)),
        "source_result" => {
            let items = value["results"]
                .as_array()
                .map(|list| list.iter().filter_map(parse_item).collect())
                .unwrap_or_default();
            queue.push(Msg::Group(SearchGroup {
                source: value["source"].as_str().unwrap_or_default().to_owned(),
                name: clean_name(value["sourceName"].as_str().unwrap_or_default()),
                status: "done".to_owned(),
                message: String::new(),
                items,
            }));
        }
        "source_error" => {
            let message = value["error"].as_str().unwrap_or("搜索失败").to_owned();
            let status = if message.to_lowercase().contains("timeout") {
                "timeout"
            } else {
                "error"
            };
            queue.push(Msg::Group(SearchGroup {
                source: value["source"].as_str().unwrap_or_default().to_owned(),
                name: clean_name(value["sourceName"].as_str().unwrap_or_default()),
                status: status.to_owned(),
                message,
                items: Vec::new(),
            }));
        }
        "complete" => queue.push(Msg::Complete),
        _ => {}
    }
}

/// Starts the SSE search and returns the queue the UI drains.
pub fn start(server: &str, token: &str, query: &str, force: bool) -> Handle {
    let queue = Arc::new(Mutex::new(Vec::new()));
    let cancel = Arc::new(AtomicBool::new(false));
    let handle = Handle {
        queue: queue.clone(),
        cancel: cancel.clone(),
    };
    let url = format!(
        "{}/api/search/ws?q={}{}",
        server.trim_end_matches('/'),
        urlencoding::encode(query),
        if force { "&fresh=1&refresh=1" } else { "" },
    );
    let token = token.to_owned();
    std::thread::spawn(move || {
        let agent = ureq::AgentBuilder::new()
            .timeout_connect(Duration::from_secs(8))
            .timeout(Duration::from_secs(45))
            .build();
        let request = agent
            .get(&url)
            .set("Accept", "text/event-stream")
            .set("User-Agent", "moontvplus native");
        let request = if token.is_empty() {
            request
        } else {
            request.set("Authorization", &format!("Bearer {token}"))
        };
        let response = match request.call() {
            Ok(response) => response,
            Err(error) => {
                let message = match error {
                    ureq::Error::Status(status, _) => format!("搜索服务返回 {status}"),
                    other => format!("搜索失败：{other}"),
                };
                queue.lock().unwrap().push(Msg::Failed(message));
                return;
            }
        };
        let reader = BufReader::new(response.into_reader());
        for line in reader.lines() {
            if cancel.load(Ordering::Relaxed) {
                return;
            }
            let Ok(line) = line else { break };
            if let Some(payload) = line.strip_prefix("data:") {
                apply(&queue, payload.trim());
            }
        }
        if !cancel.load(Ordering::Relaxed) {
            queue.lock().unwrap().push(Msg::Complete);
        }
    });
    handle
}

// ---- Search history and suggestions (site APIs) -----------------------------

/// `HISTORY_LIMIT` in `src/app/api/searchhistory/route.ts`: the site keeps the
/// newest 20 keywords per user, so the optimistic list must not grow past it.
pub const HISTORY_LIMIT: usize = 20;

/// `encodeURIComponent`: everything outside its unreserved set is percent
/// encoded as UTF-8, which is what the site decodes back.
pub fn encode_component(value: &str) -> String {
    let mut out = String::with_capacity(value.len());
    for byte in value.as_bytes() {
        match byte {
            b'A'..=b'Z'
            | b'a'..=b'z'
            | b'0'..=b'9'
            | b'-'
            | b'_'
            | b'.'
            | b'!'
            | b'~'
            | b'*'
            | b'\''
            | b'('
            | b')' => out.push(*byte as char),
            _ => out.push_str(&format!("%{byte:02X}")),
        }
    }
    out
}

/// `GET /api/searchhistory` and `POST`/`DELETE` answer with `string[]`.
fn parse_keywords(body: &str) -> Vec<String> {
    serde_json::from_str::<Value>(body)
        .ok()
        .and_then(|value| {
            value.as_array().map(|items| {
                items
                    .iter()
                    .filter_map(|item| item.as_str())
                    .map(|item| item.trim().to_owned())
                    .filter(|item| !item.is_empty())
                    .collect()
            })
        })
        .unwrap_or_default()
}

/// `GET /api/search/suggestions?q=` answers `{ suggestions: [{ text, .. }] }`.
pub fn suggestions_path(query: &str) -> String {
    format!("/api/search/suggestions?q={}", encode_component(query.trim()))
}

pub fn parse_suggestions(body: &str) -> Vec<String> {
    serde_json::from_str::<Value>(body)
        .ok()
        .and_then(|value| {
            value
                .get("suggestions")
                .and_then(Value::as_array)
                .map(|items| {
                    items
                        .iter()
                        .filter_map(|item| item.get("text").and_then(Value::as_str))
                        .map(str::trim)
                        .filter(|text| !text.is_empty())
                        .map(str::to_owned)
                        .collect()
                })
        })
        .unwrap_or_default()
}

/// The signed-in user's search keywords, as the web's history section shows
/// them: newest first, tap to search again, one tap to forget one or all.
#[derive(Clone)]
pub struct History {
    items: Signal<Vec<String>>,
    loading: Signal<bool>,
    error: Signal<String>,
    server: Signal<String>,
    token: Signal<String>,
}

impl History {
    pub fn new(server: Signal<String>, token: Signal<String>) -> Self {
        Self {
            items: signal(Vec::new()),
            loading: signal(false),
            error: signal(String::new()),
            server,
            token,
        }
    }

    /// True before sign-in finishes; loading then would only 401.
    pub fn token_empty(&self) -> bool {
        self.token.get().is_empty()
    }

    pub fn items(&self) -> Signal<Vec<String>> {
        self.items.clone()
    }

    /// Shown under the chips; a failure here never blocks searching.
    pub fn error(&self) -> Signal<String> {
        self.error.clone()
    }

    fn accept(&self, next: Option<String>) {
        if let Some(next) = next {
            self.token.set(next);
        }
    }

    /// `GET /api/searchhistory`.
    pub fn load(&self) {
        if self.loading.get() {
            return;
        }
        self.loading.set(true);
        self.error.set(String::new());
        let this = self.clone();
        let timeout = self.clone();
        bg_bounded(
            async move {
                let result = api(
                    &this.server.get(),
                    &this.token.get(),
                    "/api/searchhistory",
                    "GET",
                    None,
                    true,
                )
                .await;
                this.loading.set(false);
                match result {
                    Ok((200, body, next)) => {
                        this.accept(next);
                        this.items.set(parse_keywords(&body));
                    }
                    Ok((401, _, _)) => this.error.set("登录已过期，搜索历史无法加载".to_owned()),
                    Ok((status, _, _)) => {
                        this.error.set(format!("搜索历史加载失败（HTTP {status}）"))
                    }
                    Err(_) => this.error.set("搜索历史加载失败，请检查网络".to_owned()),
                }
            },
            move || {
                timeout.loading.set(false);
                timeout.error.set("搜索历史加载超时".to_owned());
            },
        );
    }

    /// `POST /api/searchhistory { keyword }`. The list is updated first so a
    /// new keyword is tappable immediately; the server's answer wins.
    pub fn add(&self, keyword: &str) {
        let keyword = keyword.trim();
        if keyword.is_empty() || self.token.get().is_empty() {
            return;
        }
        let mut items = self.items.get();
        items.retain(|item| item != keyword);
        items.insert(0, keyword.to_owned());
        items.truncate(HISTORY_LIMIT);
        self.items.set(items);

        let this = self.clone();
        let body = serde_json::json!({ "keyword": keyword }).to_string();
        bg(async move {
            if let Ok((200, text, next)) = api(
                &this.server.get(),
                &this.token.get(),
                "/api/searchhistory",
                "POST",
                Some(body),
                true,
            )
            .await
            {
                this.accept(next);
                let list = parse_keywords(&text);
                if !list.is_empty() {
                    this.items.set(list);
                }
            }
        });
    }

    /// `DELETE /api/searchhistory?keyword=<kw>`.
    pub fn remove(&self, keyword: &str) {
        let keyword = keyword.trim();
        if keyword.is_empty() {
            return;
        }
        let mut items = self.items.get();
        items.retain(|item| item != keyword);
        self.items.set(items);

        let path = format!(
            "/api/searchhistory?keyword={}",
            encode_component(keyword)
        );
        let this = self.clone();
        bg(async move {
            match api(
                &this.server.get(),
                &this.token.get(),
                &path,
                "DELETE",
                None,
                true,
            )
            .await
            {
                Ok((200, _, next)) => this.accept(next),
                _ => {
                    // The chip came back into the list only if the site still
                    // has it; reload instead of guessing.
                    this.error.set("删除搜索历史失败，请重试".to_owned());
                    this.load();
                }
            }
        });
    }

    /// `DELETE /api/searchhistory` with no keyword empties the list.
    pub fn clear(&self) {
        let previous = self.items.get();
        self.items.set(Vec::new());
        let this = self.clone();
        bg(async move {
            match api(
                &this.server.get(),
                &this.token.get(),
                "/api/searchhistory",
                "DELETE",
                None,
                true,
            )
            .await
            {
                Ok((200, _, next)) => this.accept(next),
                _ => {
                    this.error.set("清空搜索历史失败，请重试".to_owned());
                    this.items.set(previous);
                }
            }
        });
    }
}
