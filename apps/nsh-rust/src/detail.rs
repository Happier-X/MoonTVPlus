//! Batch 4: real source discovery, detail loading and episode handoff.
use super::*;

const MIGRATE_FAILED: &str = "记录迁移失败，继续观看可能仍显示旧片源（不影响播放）";

#[derive(Clone, PartialEq, Default)]
pub struct Info {
    pub title: String,
    pub poster: String,
    pub year: String,
    pub description: String,
    pub source: String,
    pub id: String,
    pub source_name: String,
    pub episodes: Vec<String>,
    pub episode_titles: Vec<String>,
    /// `/api/detail` extras (`type_name`, `vod_remarks`, `douban_id`); each one
    /// empties out when the source does not carry it.
    pub type_name: String,
    pub remarks: String,
    pub douban_id: String,
    /// Douban enrichment: rating out of ten plus how many people rated it.
    pub rating: String,
    pub rating_count: i64,
    pub genres: Vec<String>,
    pub countries: Vec<String>,
    pub languages: Vec<String>,
    pub directors: Vec<String>,
    pub actors: Vec<String>,
    /// TMDB stills as absolute image URLs; empty hides the strip.
    pub stills: Vec<String>,
    pub(super) tmdb: TmdbMetadata,
}

#[derive(Clone, Default, PartialEq)]
pub(super) struct TmdbMetadata {
    languages: Vec<String>,
    rating: String,
    rating_count: u64,
    directors: Vec<String>,
    actors: Vec<TmdbActor>,
    stills: Vec<String>,
}

#[derive(Clone, PartialEq)]
struct TmdbActor {
    name: String,
    character: String,
    portrait: String,
}

impl TmdbMetadata {
    fn merge(self, info: &mut Info) {
        if info.stills.is_empty() { info.stills = self.stills.clone(); }
        if info.directors.is_empty() { info.directors = self.directors.clone(); }
        if info.actors.is_empty() {
            info.actors = self.actors.iter().map(|actor| actor.name.clone()).collect();
        }
        if info.languages.is_empty() { info.languages = self.languages.clone(); }
        info.tmdb = self;
    }
}

#[derive(Clone, PartialEq, Default)]
pub struct Selection {
    pub info: Info,
    pub index: usize,
    pub url: String,
    pub resume: Option<History>,
}

/// One Douban short review; `rating` is 0 (unrated) or 1..=5 stars.
#[derive(Clone, PartialEq, Default)]
pub struct Comment {
    pub name: String,
    pub rating: i64,
    pub content: String,
    pub time: String,
    pub votes: i64,
}

/// One Douban "related" title; opening it searches the same title like any
/// catalogue card.
#[derive(Clone, PartialEq, Default)]
pub struct Reco {
    pub title: String,
    pub poster: String,
    pub rating: String,
}

#[derive(Clone)]
pub struct Controller {
    pub info: Signal<Info>,
    pub sources: Signal<Vec<search::SearchItem>>,
    pub loading: Signal<bool>,
    pub discovering: Signal<bool>,
    pub error: Signal<String>,
    pub source_error: Signal<String>,
    pub tab: Signal<&'static str>,
    pub selection: Signal<Selection>,
    /// Site favorite state for the loaded source (`source+id` key).
    pub favorite: Signal<bool>,
    pub favorite_busy: Signal<bool>,
    pub favorite_error: Signal<String>,
    /// Visible, non-blocking note when moving a play record to the new source
    /// fails; playback still continues.
    pub record_notice: Signal<String>,
    /// `(from_source, from_id, index, position, duration)` of a migration that
    /// failed, kept so the user can retry instead of leaving two records.
    migrate_retry: Signal<Option<(String, String, usize, f64, f64)>>,
    generation: Signal<u64>,
    request: Signal<u64>,
    pending_resume: Signal<Option<History>>,
    /// Episode the user last opened from this detail page, kept across a source
    /// switch so the new source can continue the same episode.
    last_index: Signal<Option<usize>>,
    /// `(index, position, total)` waiting for the next source to finish loading:
    /// the picture failed, and the same episode should continue elsewhere.
    continue_play: Signal<Option<(usize, f64, f64)>>,
    /// Sources already attempted for this title, so an automatic switch never
    /// returns to one that just failed.
    pub tried: Signal<Vec<String>>,
    /// `(source, id, index)` of the source being left, consumed by the next
    /// successful `load`.
    switch_from: Signal<Option<(String, String, usize)>>,
    /// Reuse the last TMDB result when switching sources of the same title.
    stills_cache: Signal<Option<(String, String, String, TmdbMetadata)>>,
    tmdb_image_base: Signal<String>,
    /// Douban short reviews, appended page by page (20 at a time).
    pub comments: Signal<Vec<Comment>>,
    pub comments_more: Signal<bool>,
    pub comments_loading: Signal<bool>,
    pub comments_error: Signal<String>,
    /// Douban's "related titles" strip; empty hides it.
    pub recos: Signal<Vec<Reco>>,
    /// The site's 豆瓣评论 switch. Off hides both the reviews and the
    /// related titles, exactly as the web detail page does.
    pub comments_enabled: Signal<bool>,
    server: Signal<String>,
    token: Signal<String>,
    username: Signal<String>,
    page: Signal<&'static str>,
    port: Signal<u16>,
}

impl Controller {
    pub fn new(server: Signal<String>, token: Signal<String>, username: Signal<String>,
        page: Signal<&'static str>, port: Signal<u16>) -> Self {
        Self { info: signal(Info::default()), sources: signal(Vec::new()),
            loading: signal(false), discovering: signal(false), error: signal(String::new()),
            source_error: signal(String::new()), tab: signal("episodes"),
            selection: signal(Selection::default()), favorite: signal(false),
            favorite_busy: signal(false), favorite_error: signal(String::new()),
            record_notice: signal(String::new()),
            migrate_retry: signal(None),
            generation: signal(0), request: signal(0), pending_resume: signal(None),
            last_index: signal(None), switch_from: signal(None),
            continue_play: signal(None), tried: signal(Vec::new()),
            stills_cache: signal(None),
            tmdb_image_base: signal(String::new()),
            comments: signal(Vec::new()), comments_more: signal(false),
            comments_loading: signal(false), comments_error: signal(String::new()),
            recos: signal(Vec::new()),
            comments_enabled: signal(true),
            server, token, username, page, port }
    }

    pub fn set_tmdb_image_base(&self, base: &str) {
        let base = url::Url::parse(base).ok().filter(|url| {
            matches!(url.scheme(), "http" | "https") && url.has_host()
                && url.username().is_empty() && url.password().is_none()
                && url.query().is_none() && url.fragment().is_none()
        }).map(|url| url.as_str().trim_end_matches('/').to_owned()).unwrap_or_default();
        if self.tmdb_image_base.get_untracked() != base {
            self.tmdb_image_base.set(base);
            self.stills_cache.set(None);
        }
    }

    fn accept_token(&self, next: Option<String>) {
        if let Some(next) = next {
            save_session(&self.server.get(), &self.username.get(), &next);
            self.token.set(next.clone());
            if let Ok(port) = proxy::ensure(self.server.get(), next) { self.port.set(port); }
        }
    }

    fn failure(&self, error: ApiError) -> String {
        match error {
            ApiError::AuthExpired => {
                clear_session();
                self.token.set(String::new());
                self.port.set(0);
                self.page.set("login");
                "登录已过期，请重新登录".to_owned()
            }
            ApiError::Network(message) => message,
        }
    }

    pub fn open(&self, movie: Movie, seed: Option<search::SearchItem>, extra: Vec<search::SearchItem>) {
        self.generation.set(self.generation.get() + 1);
        // Invalidate a detail response belonging to the previously open title.
        self.request.set(self.request.get() + 1);
        self.info.set(Info { title: movie.title.clone(), poster: movie.poster,
            year: movie.year.clone(), ..Default::default() });
        self.sources.set(Vec::new());
        self.error.set(String::new());
        self.source_error.set(String::new());
        self.favorite.set(false);
        self.favorite_busy.set(false);
        self.favorite_error.set(String::new());
        self.record_notice.set(String::new());
        self.migrate_retry.set(None);
        self.comments.set(Vec::new());
        self.comments_more.set(false);
        self.comments_loading.set(false);
        self.comments_error.set(String::new());
        self.recos.set(Vec::new());
        self.loading.set(false);
        self.discovering.set(false);
        self.tab.set("episodes");
        self.page.set("detail");
        self.last_index.set(None);
        self.switch_from.set(None);
        self.continue_play.set(None);
        self.tried.set(Vec::new());
        self.pending_resume.set(movie.resume.clone());
        if let Some(record) = movie.resume {
            let Some((source, id)) = record.key.split_once('+').filter(|(source, id)| !source.is_empty() && !id.is_empty()) else {
                self.error.set("播放记录缺少有效片源标识，无法继续播放".to_owned());
                return;
            };
            let item = search::SearchItem {
                source: source.to_owned(), id: id.to_owned(), title: record.title,
                source_name: record.source_name, ..Default::default()
            };
            self.sources.set(vec![item.clone()]);
            self.load(item);
            return;
        }
        let mut candidates = search::cache_get(&self.server.get_untracked(), &self.token.get_untracked(), &movie.title).map(|snapshot| {
            snapshot.groups.into_iter().flat_map(|group| group.items).filter(|item| {
                item.title.trim() == movie.title.trim()
                    && (movie.year.is_empty() || item.year.is_empty() || item.year == movie.year)
            }).collect::<Vec<_>>()
        }).unwrap_or_default();
        candidates.extend(extra);
        if let Some(seed) = seed { candidates.insert(0, seed); }
        dedup_sources(&mut candidates);
        if let Some(first) = candidates.first().cloned() {
            self.sources.set(candidates);
            self.discovering.set(false);
            self.load(first);
        } else {
            self.discover();
        }
    }

    pub fn discover(&self) {
        if self.discovering.get() { return; }
        self.discovering.set(true);
        self.source_error.set(String::new());
        let this = self.clone();
        let generation = self.generation.get();
        let title = self.info.get().title;
        let timeout = self.clone();
        bg_bounded(async move {
            let path = format!("/api/search?q={}", urlencoding::encode(&title));
            let result = api(&this.server.get(), &this.token.get(), &path, "GET", None, true).await;
            if this.generation.get() != generation { return; }
            this.discovering.set(false);
            match result {
                Ok((status, body, next)) => {
                    this.accept_token(next);
                    if status != 200 {
                        this.source_error.set(format!("查找片源失败 HTTP {status}，请重试"));
                        return;
                    }
                    let parsed = serde_json::from_str::<serde_json::Value>(&body);
                    let mut items = match parsed.ok().and_then(|value| value["results"].as_array().cloned()) {
                        Some(items) => items.iter().filter_map(search::parse_item).collect::<Vec<_>>(),
                        None => {
                            this.source_error.set("片源响应格式错误，请重试".to_owned());
                            return;
                        }
                    };
                    let year = this.info.get().year;
                    items.retain(|item| item.title.trim() == title.trim()
                        && (year.is_empty() || item.year.is_empty() || item.year == year));
                    dedup_sources(&mut items);
                    let first = items.first().cloned();
                    this.sources.set(items);
                    if let Some(first) = first { this.load(first); }
                    else { this.source_error.set("未找到同名真实片源，可返回搜索其他片名".to_owned()); }
                }
                Err(error) => { let message = this.failure(error); this.source_error.set(message); }
            }
        }, move || {
            if timeout.generation.get() != generation { return; }
            timeout.discovering.set(false);
            timeout.source_error.set(format!("查找片源{TIMEOUT_ERROR}"));
        });
    }

    pub fn load(&self, item: search::SearchItem) {
        self.request.set(self.request.get() + 1);
        let request = self.request.get();
        self.loading.set(true);
        self.error.set(String::new());
        self.favorite.set(false);
        self.favorite_busy.set(false);
        self.favorite_error.set(String::new());
        let mut info = self.info.get();
        info.source = item.source.clone();
        info.id = item.id.clone();
        info.source_name = c_source_label(&item);
        info.episodes.clear();
        info.episode_titles.clear();
        info.description.clear();
        info.type_name.clear();
        info.remarks.clear();
        info.douban_id.clear();
        info.rating.clear();
        info.rating_count = 0;
        info.genres.clear();
        info.countries.clear();
        info.languages.clear();
        info.directors.clear();
        info.actors.clear();
        info.stills.clear();
        info.tmdb = TmdbMetadata::default();
        self.info.set(info);
        let this = self.clone();
        let timeout = self.clone();
        let request_server = self.server.get();
        let request_token = self.token.get();
        let request_username = self.username.get();
        bg_bounded(async move {
            let path = format!("/api/detail?source={}&id={}",
                urlencoding::encode(&item.source), urlencoding::encode(&item.id));
            let result = api(&this.server.get(), &this.token.get(), &path, "GET", None, true).await;
            // A source switch started from the player must land while the
            // player is still the page on screen.
            if this.request.get() != request
                || (this.page.get() != "detail" && this.page.get() != "play")
                || this.server.get() != request_server || this.token.get() != request_token
                || this.username.get() != request_username { return; }
            this.loading.set(false);
            match result {
                Ok((status, body, next)) => {
                    this.accept_token(next);
                    let value = serde_json::from_str::<serde_json::Value>(&body).unwrap_or_default();
                    if status != 200 {
                        let message = value["error"].as_str().unwrap_or("片源加载失败");
                        this.error.set(format!("{message}（HTTP {status}），请重试或换源"));
                        this.continue_play.set(None);
                        return;
                    }
                    let mut info = this.info.get();
                    // Some sources answer with empty metadata and only a logo as
                    // the poster; keep what the catalog gave us in that case.
                    if let Some(title) = value["title"].as_str().filter(|text| !text.is_empty()) { info.title = title.to_owned(); }
                    if info.poster.is_empty() {
                        if let Some(poster) = value["poster"].as_str().filter(|text| !text.is_empty()) { info.poster = poster.to_owned(); }
                    }
                    if let Some(year) = value["year"].as_str().filter(|text| !text.is_empty()) { info.year = year.to_owned(); }
                    let description = value["desc"].as_str().unwrap_or_default();
                    if !description.is_empty() { info.description = description.to_owned(); }
                    info.type_name = value["type_name"].as_str().unwrap_or_default().trim().to_owned();
                    info.remarks = value["vod_remarks"].as_str().unwrap_or_default().trim().to_owned();
                    info.douban_id = match &value["douban_id"] {
                        serde_json::Value::String(id) => id.trim().to_owned(),
                        serde_json::Value::Number(id) => id.to_string(),
                        _ => String::new(),
                    };
                    info.episodes = strings(&value["episodes"]);
                    info.episode_titles = strings(&value["episodes_titles"]);
                    if info.episodes.is_empty() { this.error.set("该源暂无集数，请重试或换源".to_owned()); }
                    let douban_id = info.douban_id.clone();
                    this.info.set(info);
                    this.check_favorite();
                    this.enrich(request, douban_id);
                    // An automatic source switch continues the episode that
                    // failed instead of starting the title over.
                    if let Some((index, position, total)) = this.continue_play.get() {
                        this.continue_play.set(None);
                        let count = this.info.get().episodes.len();
                        if count > 0 {
                            let target = index.min(count - 1);
                            if total.is_finite() && total > 0.0 {
                                let info = this.info.get();
                                this.pending_resume.set(Some(History {
                                    key: format!("{}+{}", info.source, info.id),
                                    title: info.title.clone(), cover: info.poster.clone(),
                                    year: info.year.clone(), index: (target + 1) as f64,
                                    play_time: position.clamp(0.0, total), total_time: total,
                                    save_time: 0.0, source_name: info.source_name.clone(),
                                }));
                            } else {
                                this.play(target);
                            }
                        }
                    }
                    // Carry the episode (and, for the same episode, the local
                    // progress) into the new source before consuming any
                    // pending continuation record.
                    if let Some((from_source, from_id, from_index)) = this.switch_from.get() {
                        this.switch_from.set(None);
                        let total = this.info.get().episodes.len();
                        if total > 0 {
                            let target = if from_index < total { from_index } else { 0 };
                            let carried = if target == from_index {
                                playback::episode_progress(&from_source, &from_id, target)
                            } else { None };
                            match carried {
                                Some((position, duration)) => {
                                    let info = this.info.get();
                                    this.pending_resume.set(Some(History {
                                        key: format!("{}+{}", info.source, info.id),
                                        title: info.title.clone(), cover: info.poster.clone(),
                                        year: info.year.clone(),
                                        index: (target + 1) as f64,
                                        play_time: position, total_time: duration,
                                        save_time: 0.0, source_name: info.source_name.clone(),
                                    }));
                                    this.migrate_record(&from_source, &from_id, target, position, duration);
                                }
                                None => this.last_index.set(Some(target)),
                            }
                        }
                    }
                    if let Some(record) = this.pending_resume.get() {
                        if !record.index.is_finite() || record.index < 1.0 || record.index.fract() != 0.0
                            || record.index > this.info.get().episodes.len() as f64 {
                            this.error.set("记录中的集数已不可用，请手动选集".to_owned());
                            return;
                        }
                        if !record.total_time.is_finite() || record.total_time <= 0.0
                            || !record.play_time.is_finite() || record.play_time < 0.0 {
                            this.error.set("记录中的播放时长无效，无法自动续播；可手动选集从头播放".to_owned());
                            return;
                        }
                        this.play(record.index as usize - 1);
                    }
                }
                Err(error) => { let message = this.failure(error); this.error.set(message); }
            }
        }, move || {
            if timeout.request.get() != request { return; }
            // A timed-out switch is retried as a plain reload of that source.
            timeout.switch_from.set(None);
            timeout.continue_play.set(None);
            timeout.loading.set(false);
            timeout.error.set(format!("加载片源{TIMEOUT_ERROR}，或切换片源"));
        });
    }

    /// Fill the fields the source cannot supply. `/api/douban/detail` adds the
    /// rating, genres, regions, directors and cast; TMDB stills come from
    /// `/api/tmdb/search` followed by `/api/tmdb/images`. Everything here is
    /// optional: a failure or a `400` (TMDB key not configured) leaves the
    /// fields empty and the page untouched, and the web simply hides them.
    fn enrich(&self, request: u64, douban_id: String) {
        let title = self.info.get().title.trim().to_owned();
        if title.is_empty() && douban_id.is_empty() { return; }
        let this = self.clone();
        let generation = self.generation.get();
        bg(async move {
            if !douban_id.is_empty() {
                let path = format!("/api/douban/detail?id={}", urlencoding::encode(&douban_id));
                let result = api(&this.server.get(), &this.token.get(), &path, "GET", None, false).await;
                if this.generation.get() != generation || this.request.get() != request { return; }
                if let Ok((200, body, _)) = result {
                    if let Ok(value) = serde_json::from_str::<serde_json::Value>(&body) {
                        this.merge_douban(&value);
                    }
                }
                let path = format!("/api/douban-recommendations?id={}",
                    urlencoding::encode(&douban_id));
                let result = api(&this.server.get(), &this.token.get(), &path, "GET", None, false).await;
                if this.generation.get() != generation || this.request.get() != request { return; }
                if let Ok((200, body, _)) = result {
                    this.recos.set(parse_recos(&body));
                }
            }
            // The cast is only a fallback for titles Douban does not know, so
            // it is fetched together with the stills and merged when empty.
            if title.is_empty() { return; }
            let year = this.info.get().year;
            let site = this.server.get_untracked();
            let metadata = match this.stills_cache.get() {
                Some((cached_site, key, cached_year, metadata))
                    if cached_site == site && key == title && cached_year == year => metadata,
                _ => {
                    let Some(metadata) = fetch_tmdb(&this, &title, &year).await else { return; };
                    metadata
                }
            };
            if this.generation.get() != generation || this.request.get() != request { return; }
            if metadata != TmdbMetadata::default() {
                this.stills_cache.set(Some((site, title, year, metadata.clone())));
            }
            let mut info = this.info.get();
            metadata.merge(&mut info);
            this.info.set(info);
        });
    }

    /// Appends the next page of Douban short reviews; the first page is only
    /// fetched when the user asks, as the web does.
    pub fn load_comments(&self) {
        let douban_id = self.info.get().douban_id;
        if douban_id.is_empty() || self.comments_loading.get() { return; }
        self.comments_loading.set(true);
        self.comments_error.set(String::new());
        let this = self.clone();
        let start = self.comments.get().len();
        let generation = self.generation.get();
        bg_bounded(async move {
            let path = format!("/api/douban-comments?id={}&start={start}&limit=20",
                urlencoding::encode(&douban_id));
            let result = api(&this.server.get(), &this.token.get(), &path, "GET", None, false).await;
            if this.generation.get() != generation { return; }
            this.comments_loading.set(false);
            match result {
                Ok((200, body, _)) => {
                    let (mut page, more) = parse_comments(&body);
                    let mut all = this.comments.get();
                    all.append(&mut page);
                    this.comments.set(all);
                    this.comments_more.set(more);
                }
                Ok((status, _, _)) => {
                    this.comments_error.set(format!("评论加载失败（HTTP {status}），请重试"));
                }
                Err(error) => {
                    let message = this.failure(error);
                    this.comments_error.set(message);
                }
            }
        }, {
            let timeout = self.clone();
            move || {
                timeout.comments_loading.set(false);
                timeout.comments_error.set(format!("评论加载{TIMEOUT_ERROR}"));
            }
        });
    }

    /// Only fills what is still empty, so the source's own title, year, poster
    /// and summary always win over Douban's.
    fn merge_douban(&self, value: &serde_json::Value) {
        let mut info = self.info.get();
        if info.rating.is_empty() {
            if let Some(score) = value["rating"]["value"].as_f64().filter(|score| *score > 0.0) {
                info.rating = format!("{score:.1}");
                info.rating_count = value["rating"]["count"].as_i64().unwrap_or(0).max(0);
            }
        }
        if info.genres.is_empty() { info.genres = strings(&value["genres"]); }
        if info.countries.is_empty() { info.countries = strings(&value["countries"]); }
        if info.languages.is_empty() { info.languages = strings(&value["languages"]); }
        if info.directors.is_empty() { info.directors = names(&value["directors"]); }
        if info.actors.is_empty() {
            info.actors = names(&value["actors"]).into_iter().take(8).collect();
        }
        if info.description.is_empty() {
            if let Some(intro) = value["intro"].as_str().filter(|text| !text.trim().is_empty()) {
                info.description = intro.trim().to_owned();
            }
        }
        if info.year.is_empty() {
            if let Some(year) = value["year"].as_str().filter(|text| !text.is_empty()) {
                info.year = year.to_owned();
            }
        }
        if info.poster.is_empty() {
            if let Some(poster) = value["pic"]["large"].as_str().filter(|text| !text.is_empty()) {
                info.poster = poster.to_owned();
            }
        }
        self.info.set(info);
    }

    /// Switch to another source of the same title the way the web player does:
    /// keep the episode when the new source is long enough, otherwise fall back
    /// to the first episode without inheriting the old episode's progress.
    pub fn switch_source(&self, item: search::SearchItem) {
        let info = self.info.get();
        if info.source == item.source && info.id == item.id {
            self.load(item);
            return;
        }
        // Chained switches keep the origin, so rapid taps do not forget which
        // episode the user was on.
        let from = self.switch_from.get().or_else(|| {
            if info.source.is_empty() || info.id.is_empty() { None }
            else { Some((info.source.clone(), info.id.clone(), self.last_index.get().unwrap_or(0))) }
        });
        // A continuation record belonging to the previous source must never
        // auto-play after a switch; only progress carried by `switch_from` may.
        self.pending_resume.set(None);
        // A source the user picked by hand starts the automatic switching
        // over, and cancels one that was waiting for its source to load.
        self.continue_play.set(None);
        self.tried.set(Vec::new());
        self.switch_from.set(from);
        self.record_notice.set(String::new());
        self.migrate_retry.set(None);
        self.last_index.set(None);
        self.tab.set("episodes");
        self.load(item);
    }

    /// The site moves a play record to the source the user switched to
    /// (`migratePlayRecord`): write the new key first, then drop the old one.
    fn migrate_record(&self, from_source: &str, from_id: &str, index: usize,
        position: f64, duration: f64) {
        let info = self.info.get();
        if info.source.is_empty() || info.id.is_empty() { return; }
        let to_key = format!("{}+{}", info.source, info.id);
        let from_key = format!("{from_source}+{from_id}");
        if to_key == from_key {
            self.migrate_retry.set(None);
            self.record_notice.set(String::new());
            return;
        }
        let record = serde_json::json!({
            "title": info.title,
            "source_name": info.source_name,
            "year": info.year,
            "cover": info.poster,
            "index": index + 1,
            "total_episodes": info.episodes.len(),
            "play_time": position.max(0.0),
            "total_time": duration,
            "save_time": std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .map(|value| value.as_millis() as f64).unwrap_or(0.0),
        });
        let body = serde_json::json!({ "key": to_key, "record": record }).to_string();
        let path = format!("/api/playrecords?key={}", urlencoding::encode(&from_key));
        let server = self.server.get();
        let token = self.token.get();
        let notice = self.record_notice.clone();
        let retry = self.migrate_retry.clone();
        retry.set(Some((from_source.to_owned(), from_id.to_owned(), index, position, duration)));
        // Best effort, like the web client: a failure only leaves the old
        // record in place and tells the user; playback is never blocked.
        bg(async move {
            match api(&server, &token, "/api/playrecords", "POST", Some(body), true).await {
                Ok((200..=299, _, _)) => {
                    match api(&server, &token, &path, "DELETE", None, true).await {
                        Ok((200..=299, _, _)) => { retry.set(None); }
                        Ok((status, text, _)) => {
                            eprintln!("play record migrate delete HTTP {status}: {text}");
                            notice.set(MIGRATE_FAILED.to_owned());
                        }
                        Err(error) => {
                            eprintln!("play record migrate delete failed: {}", match error {
                                ApiError::AuthExpired => "session expired".to_owned(),
                                ApiError::Network(message) => message,
                            });
                            notice.set(MIGRATE_FAILED.to_owned());
                        }
                    }
                }
                Ok((status, text, _)) => {
                    eprintln!("play record migrate HTTP {status}: {text}");
                    notice.set(MIGRATE_FAILED.to_owned());
                }
                Err(_) => {
                    eprintln!("play record migrate failed");
                    notice.set(MIGRATE_FAILED.to_owned());
                }
            }
        });
    }

    /// Re-run a failed record migration; the notice clears on success only.
    pub fn retry_migrate(&self) {
        let Some((from_source, from_id, index, position, duration)) = self.migrate_retry.get() else { return; };
        self.record_notice.set(String::new());
        self.migrate_record(&from_source, &from_id, index, position, duration);
    }

    pub fn retry(&self) {
        let info = self.info.get();
        if let Some(item) = self.sources.get().into_iter()
            .find(|item| item.source == info.source && item.id == info.id) { self.load(item); }
        else { self.discover(); }
    }

    /// Moves the picture to the next source of the same title that has not been
    /// tried, keeping the episode and how far into it playback was. Returns the
    /// new source's key and label, or why there is nowhere to go.
    pub fn fallback(&self, index: usize, position: f64, total: f64) -> Result<(String, String), String> {
        let info = self.info.get();
        if info.source.is_empty() || info.id.is_empty() {
            return Err("没有可切换的片源".to_owned());
        }
        let current = format!("{}+{}", info.source, info.id);
        let mut tried = self.tried.get();
        if !tried.iter().any(|key| key == &current) { tried.push(current.clone()); }
        // Three switches is enough: past that the title itself is the problem,
        // and the user should choose rather than watch us guess.
        if tried.len() >= 4 {
            self.tried.set(tried);
            return Err("已自动尝试多个片源".to_owned());
        }
        let next = self.sources.get().into_iter().find(|item| {
            let key = format!("{}+{}", item.source, item.id);
            key != current && !tried.iter().any(|seen| seen == &key)
        });
        let Some(item) = next else {
            self.tried.set(tried);
            return Err("没有其他片源可换".to_owned());
        };
        let key = format!("{}+{}", item.source, item.id);
        let label = c_source_label(&item);
        tried.push(key.clone());
        self.tried.set(tried);
        self.continue_play.set(Some((index, position, total)));
        self.load(item);
        Ok((key, label))
    }

    fn favorite_key(info: &Info) -> String {
        if info.source.is_empty() || info.id.is_empty() { String::new() }
        else { format!("{}+{}", info.source, info.id) }
    }

    /// `GET /api/favorites?key=source+id` shows whether this source is saved.
    pub fn check_favorite(&self) {
        let key = Self::favorite_key(&self.info.get());
        if key.is_empty() || self.favorite_busy.get() { return; }
        self.favorite_busy.set(true);
        self.favorite_error.set(String::new());
        let request = self.request.get();
        let this = self.clone();
        let timeout = self.clone();
        bg_bounded(async move {
            let path = format!("/api/favorites?key={}", urlencoding::encode(&key));
            let result = api(&this.server.get(), &this.token.get(), &path, "GET", None, true).await;
            if this.request.get() != request { return; }
            this.favorite_busy.set(false);
            match result {
                Ok((status, body, next)) => {
                    this.accept_token(next);
                    if status != 200 {
                        this.favorite_error.set(format!("读取收藏失败（HTTP {status}），请刷新收藏状态"));
                        return;
                    }
                    let saved = serde_json::from_str::<serde_json::Value>(&body)
                        .ok()
                        .and_then(|value| value["title"].as_str().map(|title| !title.is_empty()))
                        .unwrap_or(false);
                    this.favorite.set(saved);
                }
                Err(error) => {
                    let message = this.failure(error);
                    this.favorite_error.set(message);
                }
            }
        }, move || {
            if timeout.request.get() != request { return; }
            timeout.favorite_busy.set(false);
            timeout.favorite_error.set(format!("读取收藏{TIMEOUT_ERROR}，请刷新收藏状态"));
        });
    }

    /// `POST /api/favorites` with `{key, favorite}` adds; `DELETE ?key=` removes.
    pub fn toggle_favorite(&self) {
        if self.favorite_busy.get() { return; }
        let info = self.info.get();
        let key = Self::favorite_key(&info);
        if key.is_empty() { return; }
        let saved = self.favorite.get();
        self.favorite_busy.set(true);
        self.favorite_error.set(String::new());
        let request = self.request.get();
        let this = self.clone();
        let timeout = self.clone();
        bg_bounded(async move {
            let (path, method, body) = if saved {
                (format!("/api/favorites?key={}", urlencoding::encode(&key)), "DELETE", None)
            } else {
                let favorite = serde_json::json!({
                    "title": info.title,
                    "source_name": info.source_name,
                    "year": info.year,
                    "cover": info.poster,
                    "total_episodes": info.episodes.len(),
                    // Milliseconds, as the web client writes it.
                    "save_time": std::time::SystemTime::now()
                        .duration_since(std::time::UNIX_EPOCH)
                        .map(|value| value.as_millis() as f64).unwrap_or(0.0),
                    "search_title": info.title,
                });
                let body = serde_json::json!({ "key": key, "favorite": favorite }).to_string();
                ("/api/favorites".to_owned(), "POST", Some(body))
            };
            let result = api(&this.server.get(), &this.token.get(), &path, method, body, true).await;
            if this.request.get() != request { return; }
            this.favorite_busy.set(false);
            match result {
                Ok((200..=299, _, next)) => {
                    this.accept_token(next);
                    this.favorite.set(!saved);
                }
                Ok((status, text, _)) => {
                    eprintln!("favorite toggle HTTP {status}: {text}");
                    this.favorite_error.set(if saved {
                        format!("取消收藏失败（HTTP {status}）")
                    } else {
                        format!("收藏失败（HTTP {status}）")
                    });
                }
                Err(error) => {
                    let message = this.failure(error);
                    this.favorite_error.set(message);
                }
            }
        }, move || {
            if timeout.request.get() != request { return; }
            timeout.favorite_busy.set(false);
            timeout.favorite_error.set(format!("收藏{TIMEOUT_ERROR}；结果未确认，请刷新收藏状态"));
        });
    }

    pub fn play(&self, index: usize) {
        if self.loading.get() { return; }
        let info = self.info.get();
        let Some(url) = info.episodes.get(index).cloned() else { return; };
        let url = if url.starts_with('/') { format!("{}{}", self.server.get().trim_end_matches('/'), url) } else { url };
        if !(url.starts_with("https://") || url.starts_with("http://")) {
            self.error.set("该集不是可交给现有播放器的 HTTP(S) 地址，请换源".to_owned());
            return;
        }
        self.last_index.set(Some(index));
        let resume = self.pending_resume.get();
        self.pending_resume.set(None);
        self.selection.set(Selection { info, index, url, resume });
        self.page.set("play");
    }
}

fn dedup_sources(items: &mut Vec<search::SearchItem>) {
    let mut seen = std::collections::HashSet::new();
    items.retain(|item| !item.source.is_empty() && !item.id.is_empty()
        && seen.insert((item.source.clone(), item.id.clone())));
}

/// `[{ name }]` from the Douban route, in order, blanks dropped.
fn names(value: &serde_json::Value) -> Vec<String> {
    value.as_array().map(|items| items.iter()
        .filter_map(|item| item["name"].as_str())
        .map(str::trim)
        .filter(|name| !name.is_empty())
        .map(str::to_owned)
        .collect()).unwrap_or_default()
}

/// Equality key for a title: letters and digits only (CJK counts as letters),
/// lowercased, so `流浪地球 2` and `流浪地球2` meet while different films do not.
fn normalize_title(title: &str) -> String {
    title.chars()
        .filter(|c| c.is_alphanumeric())
        .flat_map(char::to_lowercase)
        .collect()
}

/// TMDB for titles Douban cannot describe: `/api/tmdb/search` picks the title's
/// entry (a matching year wins over a remake), `/api/tmdb/images` lists
/// backdrops then posters, and `/api/tmdb/credits` supplies the cast when
/// Douban has none. A `400` means the site has no TMDB key; that and every
/// other failure simply returns nothing, which hides these fields.
async fn fetch_tmdb(
    controller: &Controller,
    title: &str,
    year: &str,
) -> Option<TmdbMetadata> {
    let image_base = controller.tmdb_image_base.get_untracked();
    let image_base = if image_base.is_empty() { "https://image.tmdb.org" } else { &image_base };
    let path = format!("/api/tmdb/search?query={}", urlencoding::encode(title));
    let (status, body, _) = api(&controller.server.get(), &controller.token.get(), &path,
        "GET", None, true).await.ok()?;
    if status != 200 { return None; }
    let value = serde_json::from_str::<serde_json::Value>(&body).ok()?;
    let wanted = normalize_title(title);
    let mut best: Option<(bool, i64, String)> = None;
    for item in value["results"].as_array()? {
        let Ok(kind) = item["media_type"].as_str().filter(|kind| *kind == "movie" || *kind == "tv")
            .map(str::to_owned).ok_or(()) else { continue; };
        let Some(id) = item["id"].as_i64().filter(|id| *id > 0) else { continue; };
        // Only a title that matches exactly once spaces, punctuation and case
        // are ignored may donate stills; a different film's gallery would
        // mislead the user, so no match means no strip at all.
        let names: Vec<String> = [&item["title"], &item["name"],
            &item["original_title"], &item["original_name"]]
            .iter()
            .filter_map(|name| name.as_str())
            .map(normalize_title)
            .collect();
        if wanted.is_empty() || !names.iter().any(|name| name == &wanted) { continue; }
        let date = item["release_date"].as_str().or_else(|| item["first_air_date"].as_str())
            .unwrap_or_default();
        let matches_year = !year.is_empty() && date.get(0..4) == Some(year);
        let candidate = (matches_year, id, kind);
        best = match best {
            Some(current) if current.0 || !matches_year => Some(current),
            _ => Some(candidate),
        };
        if matches_year { break; }
    }
    let (_, id, kind) = best?;
    let mut metadata = TmdbMetadata::default();
    let detail_path = format!("/api/tmdb/detail?id={id}&type={kind}");
    if let Ok((200, body, _)) = api(&controller.server.get(), &controller.token.get(),
        &detail_path, "GET", None, true).await
    {
        if let Ok(value) = serde_json::from_str::<serde_json::Value>(&body) {
            metadata.languages = value["spoken_languages"].as_array().into_iter().flatten()
                .filter_map(|language| language["name"].as_str().filter(|name| !name.is_empty())
                    .or_else(|| language["english_name"].as_str().filter(|name| !name.is_empty())))
                .map(str::to_owned)
                .collect();
            metadata.rating_count = value["vote_count"].as_u64().unwrap_or_default();
            if let Some(rating) = value["vote_average"].as_f64().filter(|score| *score > 0.0) {
                metadata.rating = format!("{rating:.1}");
            }
        }
    }
    let credits_path = format!("/api/tmdb/credits?id={id}&type={kind}");
    if let Ok((200, body, _)) = api(&controller.server.get(), &controller.token.get(),
        &credits_path, "GET", None, true).await
    {
        if let Ok(value) = serde_json::from_str::<serde_json::Value>(&body) {
            metadata.actors = value["cast"].as_array().into_iter().flatten()
                .filter_map(|person| {
                    let name = person["name"].as_str()?.trim();
                    if name.is_empty() { return None; }
                    let portrait = person["profile_path"].as_str()
                        .filter(|path| path.starts_with('/') && !path.starts_with("//"))
                        .map(|path| format!("{image_base}/t/p/w185{path}"))
                        .unwrap_or_default();
                    Some(TmdbActor {
                        name: name.to_owned(),
                        character: person["character"].as_str().unwrap_or_default().to_owned(),
                        portrait,
                    })
                }).take(8).collect();
            metadata.directors = value["crew"].as_array().into_iter().flatten()
                .filter(|person| matches!(person["job"].as_str(), Some("Director" | "Creator")))
                .filter_map(|person| person["name"].as_str().map(str::to_owned))
                .take(4)
                .collect();
        }
    }
    let path = format!("/api/tmdb/images?id={id}&type={kind}");
    let value: serde_json::Value = match api(&controller.server.get(), &controller.token.get(), &path,
        "GET", None, true).await
    {
        Ok((200, body, _)) => serde_json::from_str(&body).unwrap_or_default(),
        _ => serde_json::Value::Null,
    };
    let mut backdrops = Vec::new();
    let mut posters = Vec::new();
    for item in value["list"].as_array().into_iter().flatten() {
        let Some(path) = item["file_path"].as_str().filter(|path| !path.is_empty()) else { continue; };
        let url = if path.starts_with("http://") || path.starts_with("https://") {
            path.to_owned()
        } else {
            format!("{image_base}/t/p/w300{path}")
        };
        match item["imageType"].as_str() {
            Some("poster") => posters.push(url),
            _ => backdrops.push(url),
        }
    }
    let mut stills = backdrops;
    stills.append(&mut posters);
    stills.truncate(18);
    metadata.stills = stills;
    Some(metadata)
}

fn strings(value: &serde_json::Value) -> Vec<String> {
    value.as_array().map(|items| items.iter().map(|item| item.as_str().unwrap_or_default().to_owned()).collect()).unwrap_or_default()
}

fn parse_comments(body: &str) -> (Vec<Comment>, bool) {
    let value = serde_json::from_str::<serde_json::Value>(body).unwrap_or_default();
    let comments = value["comments"].as_array().map(|items| items.iter().map(|item| Comment {
        name: item["userName"].as_str().unwrap_or_default().trim().to_owned(),
        rating: item["rating"].as_i64().unwrap_or(0),
        content: item["content"].as_str().unwrap_or_default().trim().to_owned(),
        time: item["time"].as_str().unwrap_or_default().trim().to_owned(),
        votes: item["votes"].as_i64().unwrap_or(0),
    }).filter(|comment| !comment.content.is_empty()).collect()).unwrap_or_default();
    (comments, value["hasMore"].as_bool().unwrap_or(false))
}

fn parse_recos(body: &str) -> Vec<Reco> {
    let value = serde_json::from_str::<serde_json::Value>(body).unwrap_or_default();
    value["recommendations"].as_array().map(|items| items.iter().filter_map(|item| {
        let title = item["title"].as_str().unwrap_or_default().trim().to_owned();
        if title.is_empty() { return None; }
        Some(Reco {
            title,
            poster: item["poster"].as_str().unwrap_or_default().to_owned(),
            rating: item["rating"].as_str().unwrap_or_default().trim().to_owned(),
        })
    }).collect()).unwrap_or_default()
}

pub fn view_detail(controller: Controller, back: impl Fn() + Clone + 'static,
    port: u16, site: String, scale: f32) -> impl IntoElement {
    let retry = controller.clone();
    let retry_migrate = controller.clone();
    let discover = controller.clone();
    let source_tab = controller.clone();
    let episode_tab = controller.clone();
    let source_items = controller.sources.clone();
    let episode_info = controller.info.clone();
    let select = controller.clone();
    let play = controller.clone();
    let meta = controller.info.clone();
    let stills_site = site.clone();
    scroll().flex_1().child(super::view().p_4().gap_3()
        .child(super::view().on_press(move || back()).child(text("返回")))
        .child(super::view().flex_row().gap_3()
            .child(image({ let info = controller.info.clone(); move || image_url(port, &site, &info.get().poster) }).w(px(96.0 * scale))
                .aspect_ratio(2.0 / 3.0).rounded(px(8.0 * scale)).bg(move || theme().muted))
            .child(super::view().flex_1().gap_2()
                .child(text({ let info = controller.info.clone(); move || info.get().title }).text_size(px(20.0 * scale)))
                .child(text({ let info = controller.info.clone(); move || info.get().year }).text_color(move || theme().muted_foreground))
                .child(text({ let info = controller.info.clone(); move || info.get().source_name }).text_size(px(12.0 * scale)))
                .child(when(
                    { let i = meta.clone(); move || !i.get().rating.is_empty() || !i.get().remarks.is_empty() },
                    {
                        let i = meta.clone();
                        move || super::view().flex_row().items_center().gap(px(6.0 * scale))
                            .child(when(
                                { let i = i.clone(); move || !i.get().rating.is_empty() },
                                {
                                    let i = i.clone();
                                    move || super::view().flex_row().items_center().gap(px(3.0 * scale))
                                        .child(text({ let i = i.clone(); move || i.get().rating })
                                            .text_size(px(15.0 * scale)).text_color(rgb(0xF5A623)))
                                        .child(when(
                                            { let i = i.clone(); move || i.get().rating_count > 0 },
                                            {
                                                let i = i.clone();
                                                move || text({ let i = i.clone(); move || format!("{}人评价", i.get().rating_count) })
                                                    .text_size(px(11.0 * scale))
                                                    .text_color(move || theme().muted_foreground)
                                            },
                                        ))
                                },
                            ))
                            .child(when(
                                { let i = i.clone(); move || !i.get().remarks.is_empty() },
                                {
                                    let i = i.clone();
                                    move || text({ let i = i.clone(); move || i.get().remarks })
                                        .text_size(px(11.0 * scale))
                                        .px(px(6.0 * scale)).py(px(2.0 * scale))
                                        .rounded(px(4.0 * scale)).bg(move || theme().muted)
                                },
                            ))
                    },
                ))
                .child(when(
                    { let i = meta.clone(); move || !i.get().type_name.is_empty() || !i.get().genres.is_empty() },
                    {
                        let i = meta.clone();
                        move || text({ let i = i.clone(); move || {
                            let info = i.get();
                            let mut parts = Vec::new();
                            if !info.type_name.is_empty() { parts.push(info.type_name); }
                            parts.extend(info.genres);
                            if parts.is_empty() { String::new() } else { format!("类型：{}", parts.join(" / ")) }
                        }}).text_size(px(11.0 * scale)).text_color(move || theme().muted_foreground)
                    },
                ))
                .child(when(
                    { let i = meta.clone(); move || !i.get().countries.is_empty() },
                    {
                        let i = meta.clone();
                        move || text({ let i = i.clone(); move || format!("地区：{}", i.get().countries.join(" / ")) })
                            .text_size(px(11.0 * scale)).text_color(move || theme().muted_foreground)
                    },
                ))
                .child(when(
                    { let i = meta.clone(); move || !i.get().languages.is_empty() },
                    {
                        let i = meta.clone();
                        move || text({ let i = i.clone(); move || format!("语言：{}", i.get().languages.join(" / ")) })
                            .text_size(px(11.0 * scale)).text_color(move || theme().muted_foreground)
                    },
                ))
                .child(when(
                    { let c = controller.clone(); move || !c.info.get().source.is_empty() },
                    {
                        let c = controller.clone();
                        move || {
                            let toggle = c.clone();
                            view().gap(px(4.0 * scale))
                                .child(view().px(px(10.0 * scale)).py(px(6.0 * scale))
                                    .rounded(px(8.0 * scale)).bg(move || theme().muted)
                                    .on_press(move || toggle.toggle_favorite())
                                    .child(text({ let c = c.clone(); move || {
                                        if c.favorite_busy.get() { "处理中…".to_owned() }
                                        else if c.favorite.get() { "已收藏".to_owned() }
                                        else { "收藏".to_owned() }
                                    }}).text_size(px(12.0 * scale))))
                                .child(text({ let c = c.clone(); move || c.favorite_error.get() })
                                    .text_size(px(11.0 * scale))
                                    .text_color(rgb(0xcc2222)))
                                .child(when({ let c = c.clone(); move || !c.favorite_error.get().is_empty() },
                                    { let c = c.clone(); move || {
                                        let c = c.clone();
                                        super::view().p_2().on_press(move || c.check_favorite())
                                            .child(text("刷新收藏状态"))
                                    }}))
                        }
                    },
                ))))
        .child(when(
            { let i = meta.clone(); move || !i.get().directors.is_empty() },
            {
                let i = meta.clone();
                move || text({ let i = i.clone(); move || format!("导演：{}", i.get().directors.join(" / ")) })
                    .text_size(px(12.0 * scale)).text_color(move || theme().muted_foreground)
            },
        ))
        .child(when(
            { let i = meta.clone(); move || !i.get().tmdb.rating.is_empty() },
            {
                let i = meta.clone();
                move || text({ let i = i.clone(); move || {
                    let tmdb = i.get().tmdb;
                    if tmdb.rating_count > 0 {
                        format!("TMDB {} · {} 人评价", tmdb.rating, tmdb.rating_count)
                    } else {
                        format!("TMDB {}", tmdb.rating)
                    }
                }}).text_size(px(12.0 * scale)).text_color(move || theme().muted_foreground)
            },
        ))
        .child(when(
            { let i = meta.clone(); move || {
                let info = i.get();
                !info.actors.is_empty() && !info.actors.iter().map(String::as_str)
                    .eq(info.tmdb.actors.iter().map(|actor| actor.name.as_str()))
            }},
            {
                let i = meta.clone();
                move || text({ let i = i.clone(); move || format!("主演：{}", i.get().actors.join(" / ")) })
                    .text_size(px(12.0 * scale)).text_color(move || theme().muted_foreground)
            },
        ))
        .child(when(
            { let i = meta.clone(); move || !i.get().tmdb.actors.is_empty() },
            {
                let i = meta.clone();
                let site = stills_site.clone();
                move || {
                    let i = i.clone();
                    let site = site.clone();
                    view().gap_1()
                        .child(text("TMDB 演员").text_size(px(12.0 * scale)))
                        .child(scroll().horizontal().h(px(148.0 * scale)).child(view().flex_row().gap_2()
                            .child(each(
                                move || i.get().tmdb.actors.into_iter().enumerate().collect::<Vec<_>>(),
                                |(index, _): &(usize, TmdbActor)| *index,
                                move |entry: ReadSignal<(usize, TmdbActor)>, _| {
                                    let site = site.clone();
                                    view().w(px(82.0 * scale)).p_1().gap_1().items_center()
                                        .rounded(px(6.0 * scale)).bg(move || theme().muted)
                                        .on_press(move || {
                                            let url = format!("https://baike.baidu.com/item/{}", urlencoding::encode(&entry.get_untracked().1.name));
                                            bg(async move { let _ = open_url(url).await; });
                                        })
                                        .child(view().w(px(68.0 * scale)).h(px(92.0 * scale))
                                            .items_center().justify_center().rounded(px(5.0 * scale)).overflow_hidden()
                                            .child(text(move || entry.get().1.name.chars().next().map(|initial| initial.to_string()).unwrap_or_default()))
                                            .child(when(move || !entry.get().1.portrait.is_empty(), move || {
                                                let site = site.clone();
                                                image(move || image_url(port, &site, &entry.get().1.portrait))
                                                    .absolute().inset_0().w_full().h_full()
                                            })))
                                        .child(text(move || entry.get().1.name).text_size(px(12.0 * scale)).number_of_lines(1))
                                        .child(text(move || entry.get().1.character).text_size(px(10.0 * scale))
                                            .text_color(move || theme().muted_foreground).number_of_lines(1))
                                },
                            ))))
                }
            },
        ))
        .child(text({ let info = controller.info.clone(); move || info.get().description }).text_size(px(14.0 * scale)).number_of_lines(8))
        .child(when(
            { let i = meta.clone(); move || !i.get().stills.is_empty() },
            {
                let i = meta.clone();
                let stills_scale = scale;
                let outer_site = stills_site.clone();
                move || {
                    let site = outer_site.clone();
                    super::view().gap(px(6.0 * scale))
                        .child(text("剧照").text_size(px(13.0 * scale)))
                        .child(scroll().horizontal().child(
                            super::view().flex_row().gap(px(6.0 * scale)).child(each(
                                { let i = i.clone(); move || i.get().stills },
                                |url: &String| url.clone(),
                                {
                                    let site = site.clone();
                                    move |url: ReadSignal<String>, _| {
                                        let site = site.clone();
                                        image({ let url = url.clone(); move || image_url(port, &site, &url.get()) })
                                            .w(px(160.0 * stills_scale)).h(px(90.0 * stills_scale))
                                            .rounded(px(6.0 * stills_scale)).bg(move || theme().muted)
                                    }
                                },
                            )),
                        ))
                }
            },
        ))
        .child(when(
            {
                let c = controller.clone();
                move || c.comments_enabled.get() && !c.recos.get().is_empty()
            },
            {
                let c = controller.clone();
                let reco_site = stills_site.clone();
                move || {
                    let site = reco_site.clone();
                    super::view().gap(px(6.0 * scale))
                        .child(text("相关推荐").text_size(px(13.0 * scale)))
                        .child(scroll().horizontal().child(
                            super::view().flex_row().gap(px(8.0 * scale)).child(each(
                                { let c = c.clone(); move || c.recos.get() },
                                |item: &Reco| item.title.clone(),
                                {
                                    let c = c.clone();
                                    let site = site.clone();
                                    move |item: ReadSignal<Reco>, _| {
                                        let open = c.clone();
                                        let click = item.clone();
                                        let site = site.clone();
                                        super::view().w(px(100.0 * scale)).gap(px(4.0 * scale))
                                            .on_press(move || {
                                                let reco = click.get();
                                                open.open(
                                                    Movie { title: reco.title.clone(),
                                                        poster: reco.poster.clone(),
                                                        ..Default::default() },
                                                    None, Vec::new());
                                            })
                                            .child(image({
                                                let item = item.clone();
                                                let site = site.clone();
                                                move || image_url(port, &site, &item.get().poster)
                                            }).w(px(100.0 * scale)).aspect_ratio(2.0 / 3.0)
                                                .rounded(px(6.0 * scale)).bg(move || theme().muted))
                                            .child(text({ let item = item.clone(); move || item.get().title })
                                                .text_size(px(11.0 * scale)).number_of_lines(2))
                                            .child(when(
                                                { let item = item.clone(); move || !item.get().rating.is_empty() },
                                                {
                                                    let item = item.clone();
                                                    move || text({ let item = item.clone(); move || item.get().rating })
                                                        .text_size(px(11.0 * scale)).text_color(rgb(0xF5A623))
                                                },
                                            ))
                                    }
                                },
                            )),
                        ))
                }
            },
        ))
        .child(when(
            {
                let c = controller.clone();
                move || c.comments_enabled.get() && !c.info.get().douban_id.is_empty()
            },
            {
                let c = controller.clone();
                move || {
                    super::view().gap(px(6.0 * scale))
                        .child(text("豆瓣短评").text_size(px(13.0 * scale)))
                        .child(when(
                            { let c = c.clone(); move || c.comments.get().is_empty() && !c.comments_loading.get() },
                            {
                                let c = c.clone();
                                move || {
                                    let press = c.clone();
                                    plain_button("查看评论", scale, move || press.load_comments())
                                }
                            },
                        ))
                        .child(when(
                            { let c = c.clone(); move || c.comments_loading.get() },
                            move || text("评论加载中…").text_size(px(11.0 * scale))
                                .text_color(move || theme().muted_foreground),
                        ))
                        .child(text({ let c = c.clone(); move || c.comments_error.get() })
                            .text_size(px(11.0 * scale)).text_color(rgb(0xcc2222)))
                        .child(super::view().gap(px(6.0 * scale)).child(each(
                            { let c = c.clone(); move || c.comments.get() },
                            |comment: &Comment| format!("{}|{}", comment.name, comment.content),
                            move |comment: ReadSignal<Comment>, _| {
                                super::view().gap(px(3.0 * scale)).p(px(8.0 * scale))
                                    .rounded(px(8.0 * scale)).bg(move || theme().muted)
                                    .child(super::view().flex_row().items_center().gap(px(6.0 * scale))
                                        .child(text({ let comment = comment.clone(); move || comment.get().name })
                                            .text_size(px(12.0 * scale)))
                                        .child(when(
                                            { let comment = comment.clone(); move || comment.get().rating > 0 },
                                            {
                                                let comment = comment.clone();
                                                move || text({ let comment = comment.clone(); move || {
                                                    let rating = comment.get().rating;
                                                    format!("{}{}", "★".repeat(rating as usize),
                                                        "☆".repeat((5 - rating) as usize))
                                                }}).text_size(px(11.0 * scale)).text_color(rgb(0xF5A623))
                                            },
                                        ))
                                        .child(text({ let comment = comment.clone(); move || comment.get().time })
                                            .text_size(px(10.0 * scale))
                                            .text_color(move || theme().muted_foreground)))
                                    .child(text({ let comment = comment.clone(); move || comment.get().content })
                                        .text_size(px(12.0 * scale)))
                                    .child(when(
                                        { let comment = comment.clone(); move || comment.get().votes > 0 },
                                        {
                                            let comment = comment.clone();
                                            move || text({ let comment = comment.clone();
                                                move || format!("{} 人有用", comment.get().votes) })
                                                .text_size(px(10.0 * scale))
                                                .text_color(move || theme().muted_foreground)
                                        },
                                    ))
                            },
                        )))
                        .child(when(
                            { let c = c.clone(); move || c.comments_more.get() && !c.comments_loading.get() },
                            {
                                let c = c.clone();
                                move || {
                                    let press = c.clone();
                                    plain_button("加载更多评论", scale, move || press.load_comments())
                                }
                            },
                        ))
                }
            },
        ))
        .child(super::view().flex_row().gap_3()
            .child(super::view().on_press(move || episode_tab.tab.set("episodes")).child(text("选集")))
            .child(super::view().on_press(move || source_tab.tab.set("sources")).child(text("换源"))))
        .child(when({ let c = controller.clone(); move || c.loading.get() || c.discovering.get() },
            || text("正在加载真实片源…").text_color(move || theme().muted_foreground)))
        .child(text({ let c = controller.clone(); move || c.error.get() })
            .text_color(move || theme().muted_foreground))
        .child(text({ let c = controller.clone(); move || c.record_notice.get() })
            .text_size(px(11.0 * scale)).text_color(move || theme().muted_foreground))
        .child(when({ let c = controller.clone(); move || !c.record_notice.get().is_empty() },
            move || { let c = retry_migrate.clone(); super::view().on_press(move || c.retry_migrate())
                .child(text("重试迁移记录")) }))
        .child(when({ let c = controller.clone(); move || !c.error.get().is_empty() },
            move || { let c = retry.clone(); super::view().on_press(move || c.retry()).child(text("重试当前源")) }))
        .child(text({ let c = controller.clone(); move || c.source_error.get() }))
        .child(when({ let c = controller.clone(); move || !c.source_error.get().is_empty() },
            move || { let c = discover.clone(); super::view().on_press(move || c.discover()).child(text("重新查找片源")) }))
        .child(when({ let c = controller.clone(); move || c.tab.get() == "sources" }, move || {
            let c = select.clone();
            let discover = select.clone();
            super::view().gap_2()
                .child(super::view().p_3().on_press(move || discover.discover()).child(text("重新查找同名片源")))
                .child(each(move || source_items.get(),
                |item: &search::SearchItem| format!("{}:{}", item.source, item.id),
                move |item: ReadSignal<search::SearchItem>, _| {
                    let c = c.clone(); let click_item = item.clone();
                    let selected_info = c.info.clone();
                    super::view().p_3().rounded(px(8.0)).bg(move || theme().muted)
                        .on_press(move || c.switch_source(click_item.get()))
                        .child(text(move || {
                            let item = item.get();
                            let info = selected_info.get();
                            let prefix = if info.source == item.source && info.id == item.id { "当前 · " } else { "" };
                            format!("{prefix}{}", c_source_label(&item))
                        }))
                }))
        }))
        .child(when({ let c = controller.clone(); move || c.tab.get() == "episodes" }, move || {
            let c = play.clone();
            super::view().gap_2().child(each(move || {
                let info = episode_info.get();
                (0..info.episodes.len()).map(|index| (index,
                    info.episode_titles.get(index).filter(|title| !title.is_empty()).cloned()
                        .unwrap_or_else(|| format!("第 {} 集", index + 1)))).collect::<Vec<_>>()
            }, |item: &(usize, String)| item.0, move |item: ReadSignal<(usize, String)>, _| {
                let c = c.clone(); let click = item.clone();
                super::view().p_3().rounded(px(8.0)).bg(move || theme().muted)
                    .on_press(move || c.play(click.get().0)).child(text(move || item.get().1))
            }))
        })))
}

fn c_source_label(item: &search::SearchItem) -> String {
    // Avoid unsupported emoji in provider display names on Android.
    let name: String = item.source_name.chars().filter(|c| {
        !matches!(*c as u32, 0x1F000..=0x1FAFF | 0x2600..=0x27BF | 0xFE0F | 0x200D)
    }).collect();
    if name.trim().is_empty() { item.source.clone() } else { name.trim().to_owned() }
}
