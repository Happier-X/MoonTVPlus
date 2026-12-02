//! 弹幕：按站点接口自动匹配当前剧集、取回弹幕，并按播放进度滚动。
//!
//! 站点与网页播放器用同一套接口（`/api/danmaku/*`），所以这里的匹配规则与
//! 网页一致：标题规范化后必须完全相同，年份只用来在同名条目之间取舍；找不到
//! 就不显示弹幕，绝不把别的番的弹幕铺在当前画面上。
use super::*;
use serde_json::Value;
use std::cell::{Cell, RefCell};
use std::rc::Rc;
use std::sync::LazyLock;

#[derive(Clone)]
struct RegexRule {
    pattern: String,
    compiled: fancy_regex::Regex,
}

impl PartialEq for RegexRule {
    fn eq(&self, other: &Self) -> bool {
        self.pattern == other.pattern
    }
}

impl RegexRule {
    fn new(pattern: &str) -> Option<Self> {
        let compiled = fancy_regex::RegexBuilder::new(pattern)
            .backtrack_limit(10_000)
            .build()
            .ok()?;
        Some(Self {
            pattern: pattern.to_owned(),
            compiled,
        })
    }
}

#[derive(Clone, PartialEq)]
struct MatchItem {
    id: u64,
    title: String,
}

#[derive(Clone, Default, PartialEq)]
enum Picker {
    #[default]
    Idle,
    Loading,
    Sources(Vec<MatchItem>),
    Episodes(Vec<MatchItem>),
    Message(String),
}

#[derive(Clone, Default, PartialEq)]
struct Video {
    title: String,
    year: String,
    index: usize,
    episode_title: String,
}

/// 一条弹幕从右边缘走到左边缘用的时间。
const TRAVEL: f64 = 8.0;
/// 重画间隔。10 帧/秒的滚动在手机上看不出跳格，又不必每帧都重画。
const TICK: Duration = Duration::from_millis(100);
/// 单集保留的弹幕上限，防极端弹幕池拖慢重画。
const LIMIT: usize = 3000;
/// 一条弹幕的文字上限，超长的直接丢掉。
const MAX_CHARS: usize = 80;

const TOP_MARGIN: f32 = 8.0;
const LANE_GAP: f64 = 12.0;
const SETTINGS_KEY: &str = "danmaku_settings";
const OPACITIES: [u8; 3] = [30, 60, 100];
const FONT_SIZES: [u8; 3] = [12, 15, 20];
const REGIONS: [u8; 3] = [25, 50, 75];

#[derive(Clone, PartialEq)]
struct Settings {
    opacity: u8,
    font_size: u8,
    region: u8,
    blocked_words: Rc<Vec<String>>,
    blocked_regex: Rc<Vec<RegexRule>>,
}

impl Settings {
    fn load() -> Self {
        let stored = Storage::get_item(SETTINGS_KEY)
            .and_then(|raw| serde_json::from_str::<Value>(&raw).ok())
            .unwrap_or_default();
        let read = |key: &str, choices: &[u8], default: u8| {
            stored[key]
                .as_u64()
                .and_then(|value| u8::try_from(value).ok())
                .filter(|value| choices.contains(value))
                .unwrap_or(default)
        };
        let mut blocked_keywords = Vec::new();
        if let Some(keywords) = stored["blockedKeywords"].as_array() {
            for keyword in keywords.iter().filter_map(Value::as_str).map(str::trim) {
                if !keyword.is_empty() && !blocked_keywords.iter().any(|item| item == keyword) {
                    blocked_keywords.push(keyword.to_owned());
                }
            }
        }
        Self {
            opacity: read("opacity", &OPACITIES, 100),
            font_size: read("fontSize", &FONT_SIZES, 15),
            region: read("region", &REGIONS, 50),
            blocked_words: Rc::new(blocked_keywords),
            blocked_regex: Rc::new(
                stored["blockedRegex"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .filter_map(Value::as_str)
                    .filter_map(RegexRule::new)
                    .collect(),
            ),
        }
    }

    fn save(&self) -> bool {
        Storage::set_item(
            SETTINGS_KEY,
            serde_json::json!({
                "opacity": self.opacity,
                "fontSize": self.font_size,
                "region": self.region,
                "blockedKeywords": self.blocked_words.as_ref(),
                "blockedRegex": self.blocked_regex.iter().map(|rule| &rule.pattern).collect::<Vec<_>>(),
            })
            .to_string(),
        )
        .is_ok()
    }
}

#[derive(Clone, PartialEq)]
pub struct Comment {
    pub at: f64,
    pub text: String,
}

#[derive(Clone, Copy, PartialEq)]
pub enum State {
    /// 还没开始取（未开播、弹幕关着）。
    Idle,
    Loading,
    Choose,
    /// 有弹幕可用。
    Ready,
    /// 接口正常，但没有这个标题/这一集的弹幕。
    None,
    /// 取失败（网络、接口错误）；只影响弹幕，不影响播放。
    Failed,
}

/// 一集的弹幕状态与滚动时钟。`playback` 每拿到一次播放进度就 `sync` 一次，
/// 弹幕靠自己的时钟在两次进度之间继续走，所以暂停时它也会停。
#[derive(Clone)]
pub struct Controller {
    enabled: Signal<bool>,
    settings: Signal<Settings>,
    settings_saved: Signal<bool>,
    state: Signal<State>,
    count: Signal<usize>,
    error: Signal<String>,
    comments: Signal<Rc<[Comment]>>,
    /// 画布尺寸（点），由弹幕画布的布局给出。
    area: Signal<(f32, f32)>,
    /// 当前播放时间：同步时取进度，之后按墙钟往前走。
    playhead: Signal<f64>,
    /// (上次的播放进度, 记下它时的墙钟秒)。
    anchor: Signal<(f64, f64)>,
    running: Signal<bool>,
    /// 播放器此刻是不是暂停：暂停时滚动也要停。
    paused: Signal<bool>,
    rate: Signal<f64>,
    toggled: Rc<Cell<bool>>,
    alive: Rc<Cell<bool>>,
    started: Rc<Cell<bool>>,
    request: Signal<u64>,
    /// 上一次要取的（标题、年份、集索引）：关掉再打开时还知道取哪一集。
    last: Signal<Video>,
    picker: Signal<Picker>,
    candidates: Signal<Vec<MatchItem>>,
    picker_request: Signal<u64>,
    manual: Signal<Option<u64>>,
    server: Signal<String>,
    account_rules: Signal<Rc<Vec<FilterRule>>>,
    rule_config: Signal<Option<Value>>,
    rule_status: Signal<String>,
    rule_saving: Signal<bool>,
    token: Signal<String>,
}

#[derive(Clone, PartialEq)]
enum FilterRule {
    Word(String),
    Regex(RegexRule),
}

impl FilterRule {
    fn blocks(&self, text: &str) -> bool {
        match self {
            Self::Word(word) => text.contains(word),
            Self::Regex(rule) => rule.compiled.is_match(text).unwrap_or(false),
        }
    }
}

impl Controller {
    pub fn new(server: Signal<String>, token: Signal<String>, enabled: bool) -> Self {
        let this = Self {
            // 网页默认开着弹幕；这里也一样，用户可以随时关掉。
            enabled: signal(enabled),
            settings: signal(Settings::load()),
            settings_saved: signal(true),
            state: signal(State::Idle),
            count: signal(0),
            error: signal(String::new()),
            comments: signal(Rc::from([])),
            area: signal((0.0_f32, 0.0_f32)),
            playhead: signal(0.0),
            anchor: signal((0.0, 0.0)),
            running: signal(false),
            paused: signal(false),
            rate: signal(1.0),
            toggled: Rc::new(Cell::new(false)),
            alive: Rc::new(Cell::new(true)),
            started: Rc::new(Cell::new(false)),
            request: signal(0_u64),
            last: signal(Video::default()),
            picker: signal(Picker::Idle),
            candidates: signal(Vec::new()),
            picker_request: signal(0),
            manual: signal(None),
            server,
            account_rules: signal(Rc::new(Vec::new())),
            rule_config: signal(None),
            rule_status: signal(String::new()),
            rule_saving: signal(false),
            token: token.clone(),
        };
        let account = this.clone();
        let site = account.server.get_untracked();
        let session = token.get_untracked();
        if !session.is_empty() {
            bg_bounded(
                async move {
                    let result =
                        api(&site, &session, "/api/danmaku-filter", "GET", None, true).await;
                    if account.alive.get() {
                        if let Ok((200, body, _)) = result {
                            if let Ok(config) = serde_json::from_str::<Value>(&body) {
                                account.apply_rule_config(config);
                            }
                        }
                    }
                },
                || {},
            );
        }
        this
    }

    fn apply_rule_config(&self, config: Value) {
        self.account_rules.set(Rc::new(parse_filter_rules(&config)));
        if config["rules"].is_array() {
            self.rule_config.set(Some(config));
        }
    }

    fn edit_rules(&self, edit: impl FnOnce(&mut Vec<Value>)) {
        if self.rule_saving.get_untracked() {
            return;
        }
        let Some(mut config) = self.rule_config.get_untracked() else {
            return;
        };
        let Some(rules) = config["rules"].as_array_mut() else {
            return;
        };
        edit(rules);
        self.rule_saving.set(true);
        self.rule_status.set("正在保存账号规则…".into());
        let site = self.server.get_untracked();
        let token = self.token.get_untracked();
        let done = self.clone();
        let slow = self.clone();
        let body = config.to_string();
        bg_bounded(
            async move {
                let response = api(
                    &site,
                    &token,
                    "/api/danmaku-filter",
                    "POST",
                    Some(body),
                    true,
                )
                .await;
                if !done.alive.get() {
                    return;
                }
                done.rule_saving.set(false);
                if let Ok((200, _, _)) = response {
                    done.apply_rule_config(config);
                    done.rule_status.set(String::new());
                } else {
                    done.rule_status.set("账号规则未能保存".into());
                }
            },
            move || {
                if slow.alive.get() {
                    slow.rule_saving.set(false);
                    slow.rule_status
                        .set("保存超时，请重新进入播放器后核对规则".into());
                }
            },
        );
    }

    /// 开着弹幕吗——播放器的开关按钮用它说话。
    pub fn enabled(&self) -> Signal<bool> {
        self.enabled.clone()
    }

    fn save_settings(&self, update: impl FnOnce(&mut Settings)) -> bool {
        let mut next = self.settings.get_untracked();
        update(&mut next);
        let saved = next.save();
        if saved {
            self.settings.set(next);
        }
        self.settings_saved.set(saved);
        saved
    }

    /// 关掉或打开弹幕；打开时若还什么都没有就重取一次。
    pub fn toggle(&self) {
        self.toggled.set(true);
        self.set_enabled(!self.enabled.get_untracked());
    }

    pub fn set_default(&self, enabled: bool) {
        if !self.toggled.get() {
            self.set_enabled(enabled);
        }
    }

    fn set_enabled(&self, next: bool) {
        if next == self.enabled.get_untracked() {
            return;
        }
        self.enabled.set(next);
        if !next {
            self.request.set(self.request.get_untracked() + 1);
            self.candidates.set(Vec::new());
            self.state.set(State::Idle);
            self.running.set(false);
            return;
        }
        self.running.set(!self.paused.get_untracked());
        self.reload();
    }

    pub fn open(&self, selected: &detail::Selection) {
        let video = Video {
            title: selected.info.title.clone(),
            year: selected.info.year.clone(),
            index: selected.index,
            episode_title: selected
                .info
                .episode_titles
                .get(selected.index)
                .cloned()
                .unwrap_or_default(),
        };
        if self.last.get_untracked() == video {
            return;
        }
        self.last.set(video);
        self.picker_request
            .set(self.picker_request.get_untracked() + 1);
        self.picker.set(Picker::Idle);
        let remembered = Storage::get_item(&self.memory_key()).and_then(|raw| raw.parse().ok());
        self.manual.set(remembered);
        self.reload();
    }

    fn memory_key(&self) -> String {
        let video = self.last.get_untracked();
        format!(
            "danmaku_episode:{}",
            serde_json::json!([
                self.server.get_untracked(),
                normalize(&video.title),
                video.year,
                video.index
            ])
        )
    }

    fn source_key(&self) -> String {
        let video = self.last.get_untracked();
        format!(
            "danmaku_source:{}",
            serde_json::json!([
                self.server.get_untracked(),
                normalize(&video.title),
                video.year
            ])
        )
    }

    fn remember_source(&self, anime: u64) {
        let saved = Storage::set_item(&self.source_key(), &anime.to_string()).is_ok();
        self.settings_saved.set(saved);
        if saved {
            self.reload();
        }
    }

    fn reload(&self) {
        let request = self.request.get_untracked() + 1;
        self.request.set(request);
        let video = self.last.get_untracked();
        let manual = self.manual.get_untracked();
        self.candidates.set(Vec::new());
        self.comments.set(Rc::from([]));
        self.count.set(0);
        self.error.set(String::new());
        // 保持当前播放时间：中途打开弹幕也对得上画面。
        if self.started.get() && self.running.get_untracked() {
            self.playhead.set(self.position_at(wall()));
        }
        if !self.enabled.get_untracked() || video.title.trim().is_empty() {
            self.state.set(State::Idle);
            return;
        }
        self.state.set(State::Loading);
        let this = self.clone();
        let timeout = this.clone();
        bg_bounded(
            async move { this.fetch(request, video, manual).await },
            move || {
                timeout.finish(request, State::Failed, "弹幕加载超时");
            },
        );
    }

    fn pick(&self, path: String, parse: fn(&Value) -> Picker) {
        let request = self.picker_request.get_untracked() + 1;
        self.picker_request.set(request);
        self.picker.set(Picker::Loading);
        let server = self.server.get_untracked();
        let token = self.token.get_untracked();
        let result = self.clone();
        let timeout = self.clone();
        bg_bounded(
            async move {
                let outcome = get(&server, &token, &path).await;
                if result.alive.get() && result.picker_request.get_untracked() == request {
                    result.picker.set(match outcome {
                        Ok(value) => parse(&value),
                        Err(message) => Picker::Message(message),
                    });
                }
            },
            move || {
                if timeout.alive.get() && timeout.picker_request.get_untracked() == request {
                    timeout
                        .picker
                        .set(Picker::Message("弹幕匹配请求超时".into()));
                }
            },
        );
    }

    fn choose_episode(&self, episode: u64) {
        let saved = Storage::set_item(&self.memory_key(), &episode.to_string()).is_ok();
        self.settings_saved.set(saved);
        self.manual.set(Some(episode));
        self.toggled.set(true);
        self.enabled.set(true);
        self.reload();
    }

    fn reset_episode(&self) {
        Storage::remove_item(&self.memory_key());
        self.settings_saved.set(true);
        self.manual.set(None);
        self.reload();
    }

    /// 离开播放页：停掉时钟与还没回来的请求。
    pub fn clear(&self) {
        self.request.set(self.request.get() + 1);
        self.alive.set(false);
        self.running.set(false);
        self.comments.set(Rc::from([]));
        self.count.set(0);
        self.state.set(State::Idle);
    }

    /// 播放进度（秒）。暂停不在这里说：原生暂停之后不再有进度回调，
    /// 所以看 `set_paused`。
    pub fn sync(&self, position: f64) {
        if !position.is_finite() || position < 0.0 {
            return;
        }
        self.anchor.set((position, wall()));
        self.playhead.set(position);
        self.running
            .set(self.enabled.get_untracked() && !self.paused.get_untracked());
        if self.running.get_untracked() && !self.started.replace(true) {
            self.start_clock();
        }
    }

    pub fn set_transport(&self, paused: bool, rate: f64) {
        let now = wall();
        let position = if self.running.get_untracked() && self.started.get() {
            self.position_at(now)
        } else {
            self.playhead.get_untracked()
        };
        self.anchor.set((position, now));
        self.playhead.set(position);
        self.paused.set(paused);
        self.rate.set(rate);
        self.running.set(self.enabled.get_untracked() && !paused);
    }

    fn position_at(&self, now: f64) -> f64 {
        let (position, at) = self.anchor.get_untracked();
        position + (now - at).max(0.0) * self.rate.get_untracked()
    }

    /// 给播放器的开关按钮用的一句话：有几条、或者为什么没有。
    pub fn label(&self) -> String {
        if !self.enabled.get() {
            return "弹幕".to_string();
        }
        match self.state.get() {
            State::Ready => "弹幕".to_string(),
            State::Loading => "弹幕…".to_string(),
            State::Choose => "选弹幕源".to_string(),
            State::None => "无弹幕".to_string(),
            State::Failed => "弹幕×".to_string(),
            State::Idle => "弹幕".to_string(),
        }
    }

    async fn fetch(&self, request: u64, video: Video, manual: Option<u64>) {
        let server = self.server.get_untracked();
        let episode = if let Some(episode) = manual {
            episode
        } else {
            let path = search_path(&video.title);
            let Some(matches) = self
                .step(&server, &path, request, |value| {
                    matching_anime(value, &video.title, &video.year)
                })
                .await
            else {
                return;
            };
            if request != self.request.get_untracked() {
                return;
            }
            let remembered =
                Storage::get_item(&self.source_key()).and_then(|value| value.parse::<u64>().ok());
            let Some(anime) = matches
                .iter()
                .find(|item| remembered == Some(item.id))
                .or_else(|| (matches.len() == 1).then(|| &matches[0]))
                .map(|item| item.id)
            else {
                self.candidates.set(matches);
                self.state.set(State::Choose);
                return;
            };
            let path = format!("/api/danmaku/episodes?animeId={anime}");
            let Some(episode) = self
                .step(&server, &path, request, |value| pick_episode(value, &video))
                .await
            else {
                return;
            };
            episode
        };
        let path = format!("/api/danmaku/comment?episodeId={episode}");
        if request != self.request.get() {
            return;
        }
        match get(&server, &self.token.get_untracked(), &path).await {
            Ok(value) => {
                let comments = parse_comments(&value);
                if request != self.request.get() {
                    return;
                }
                self.count.set(comments.len());
                if comments.is_empty() {
                    self.finish(request, State::None, "这一集没有弹幕");
                } else {
                    self.comments.set(comments.into());
                    self.state.set(State::Ready);
                }
            }
            Err(message) => self.finish(request, State::Failed, &message),
        }
    }

    /// 取一次接口并挑选结果；挑不到就给出「没有」的原因，出错就把原因留在
    /// 弹幕开关上——播放本身照常。
    async fn step<T>(
        &self,
        server: &str,
        path: &str,
        request: u64,
        pick: impl Fn(&Value) -> Option<T>,
    ) -> Option<T> {
        if request != self.request.get() {
            return None;
        }
        match get(server, &self.token.get_untracked(), path).await {
            Ok(value) => {
                if let Some(picked) = pick(&value) {
                    return Some(picked);
                }
                self.finish(request, State::None, "没有匹配到弹幕");
                None
            }
            Err(message) => {
                self.finish(request, State::Failed, &message);
                None
            }
        }
    }

    /// 只有还是这一次请求时才写得下状态，旧请求不许覆盖新的。
    fn finish(&self, request: u64, state: State, message: &str) {
        if request != self.request.get() {
            return;
        }
        self.state.set(state);
        self.error.set(message.to_string());
    }

    /// 让滚动在两次进度之间继续：只读锚点，不碰播放器。
    fn start_clock(&self) {
        let this = self.clone();
        let task = spawn(async move {
            loop {
                timer(TICK).await;
                if !this.alive.get() {
                    break;
                }
                if !this.running.get() || this.comments.with(|all| all.is_empty()) {
                    continue;
                }
                this.playhead.set(this.position_at(wall()));
            }
        });
        std::mem::forget(task);
    }
}

/// 弹幕画布：一张盖在画面上的透明画布，每 100ms 按播放时间重画一次。
/// 它不接收触摸，播放器的手势和控件都在它上面。
pub fn overlay(controller: &Controller) -> impl IntoElement {
    let area = controller.area.clone();
    let drawn = controller.clone();
    let measure = nsh_core::element::text_measurer();
    let layout = RefCell::new((
        None,
        Rc::<[Comment]>::from([]),
        Rc::new(Vec::new()),
        Rc::new(Vec::new()),
        Rc::new(Vec::new()),
        Vec::new(),
        String::new(),
    ));
    canvas(move || {
        let mut painter = Painter::new();
        if !drawn.enabled.get() {
            return painter;
        }
        let (width, height) = area.get();
        let settings = drawn.settings.get();
        let rules = drawn.account_rules.get();
        let now = drawn.playhead.get();
        if width <= 1.0 || height <= 1.0 || now <= 0.0 {
            return painter;
        }
        let font_size = f32::from(settings.font_size);
        let line_height = font_size + 9.0;
        let alpha = (u32::from(settings.opacity) * 255 + 50) / 100;
        drawn.comments.with(|all| {
            let key = (width, height, settings.font_size, settings.region);
            let width = f64::from(width);
            let mut layout = layout.borrow_mut();
            let (layout_key, layout_comments, words, patterns, account, placements, font) =
                &mut *layout;
            // 规则变化时从原始弹幕重新分轨，保留按时间索引的占位。
            if *layout_key != Some(key)
                || !Rc::ptr_eq(layout_comments, all)
                || !Rc::ptr_eq(words, &settings.blocked_words)
                || !Rc::ptr_eq(patterns, &settings.blocked_regex)
                || !Rc::ptr_eq(account, &rules)
            {
                *layout_key = Some(key);
                *layout_comments = all.clone();
                *words = settings.blocked_words.clone();
                *patterns = settings.blocked_regex.clone();
                *account = rules;
                *font = format!("500 {}px sans-serif", settings.font_size);
                let usable_height = height * f32::from(settings.region) / 100.0 - TOP_MARGIN;
                let lane_count = (usable_height / line_height).floor() as usize;
                placements.clear();
                placements.reserve(all.len());
                let mut lanes = vec![(f64::NEG_INFINITY, f64::NEG_INFINITY); lane_count];
                for comment in all.iter() {
                    if words
                        .iter()
                        .any(|word| comment.text.contains(word.as_str()))
                        || patterns
                            .iter()
                            .any(|rule| rule.compiled.is_match(&comment.text).unwrap_or(false))
                        || account.iter().any(|rule| rule.blocks(&comment.text))
                    {
                        placements.push(None);
                        continue;
                    }
                    let text_width = f64::from(measure(font, &comment.text).0);
                    let speed = (width + text_width + 32.0) / TRAVEL;
                    let lane = lanes.iter().position(|&(entry_clear_at, exit_at)| {
                        // 入场和前条出屏时均留出间距，两条匀速移动，中间也不会追上。
                        comment.at >= entry_clear_at
                            && comment.at + (width - LANE_GAP).max(0.0) / speed >= exit_at
                    });
                    placements.push(lane.map(|lane| {
                        lanes[lane] = (
                            comment.at + (text_width + LANE_GAP) / speed,
                            comment.at + (width + text_width) / speed,
                        );
                        (lane, speed)
                    }));
                }
            }
            painter = painter.fill_color(rgba(0xFFFFFF00 | alpha)).font(font);
            let first = all.partition_point(|comment| comment.at < now - TRAVEL);
            for (comment, placement) in all[first..].iter().zip(&placements[first..]) {
                if comment.at > now {
                    break;
                }
                let Some((lane, speed)) = *placement else {
                    continue;
                };
                let x = (width - (now - comment.at) * speed) as f32;
                let y = TOP_MARGIN + lane as f32 * line_height + font_size;
                painter = painter.fill_text(&comment.text, x, y);
            }
            painter
        })
    })
    .absolute()
    .inset_0()
    .pointer_events(PointerEvents::None)
    .on_layout(move |frame: &nsh_core::Bounds<nsh_core::Points>| {
        let size = frame.size;
        let next = (size.width.0, size.height.0);
        if area.get_untracked() != next {
            area.set(next);
        }
    })
}

/// 播放器顶栏上的开关；取弹幕失败时在旁边说一句原因，不影响播放。
pub fn toggle_button(
    controller: Controller,
    open_picker: impl Fn() + 'static,
) -> impl IntoElement {
    let enabled = controller.enabled();
    let clicked = controller.clone();
    let label = controller.clone();
    let reason = controller.clone();
    view()
        .flex_row()
        .items_center()
        .gap_2()
        .child(when(
            {
                let reason = reason.clone();
                move || reason.enabled.get() && matches!(reason.state.get(), State::Failed)
            },
            move || {
                let reason = reason.clone();
                text(move || reason.error.get())
                    .text_size(px(11.0))
                    .text_color(rgba(0xFFFFFF99))
            },
        ))
        .child(
            view()
                .px_3()
                .py_2()
                .rounded(px(8.0))
                .bg({
                    let enabled = enabled.clone();
                    move || {
                        if enabled.get() {
                            AdaptiveColor::from(rgba(0xFFFFFF33))
                        } else {
                            AdaptiveColor::from(rgba(0xFFFFFF12))
                        }
                    }
                })
                .on_press(move || {
                    if clicked.state.get_untracked() == State::Choose {
                        open_picker();
                    } else {
                        clicked.toggle();
                    }
                })
                .child(text(move || label.label()).text_size(px(12.0)).text_color({
                    let enabled = enabled.clone();
                    move || {
                        if enabled.get() {
                            rgba(0xFFFFFFFF)
                        } else {
                            rgba(0xFFFFFF80)
                        }
                    }
                })),
        )
}

pub fn settings_panel(controller: &Controller) -> impl IntoElement {
    let saved = controller.settings_saved.clone();
    view()
        .flex_col()
        .gap(px(4.0))
        .p_2()
        .rounded(px(12.0))
        .bg(rgba(0x000000E6))
        .child(setting_row(controller, "透明度", OPACITIES, "%", |s| {
            &mut s.opacity
        }))
        .child(setting_row(controller, "字号", FONT_SIZES, "", |s| {
            &mut s.font_size
        }))
        .child(setting_row(controller, "显示区域", REGIONS, "%", |s| {
            &mut s.region
        }))
        .child(filter_settings(controller))
        .child(account_settings(controller))
        .child(automatic_picker(controller))
        .child(manual_picker(controller))
        .child(when(
            move || !saved.get(),
            || {
                text("保存失败，请再点一次")
                    .text_size(px(12.0))
                    .text_color(rgba(0xFFFFFFFF))
            },
        ))
}

fn automatic_picker(controller: &Controller) -> impl IntoElement {
    let shown = controller.candidates.clone();
    let items = shown.clone();
    let choose = controller.clone();
    let toggle = controller.clone();
    when(
        move || !shown.get().is_empty(),
        move || {
            let choose = choose.clone();
            let toggle = toggle.clone();
            let items = items.clone();
            view()
                .flex_col()
                .gap(px(4.0))
                .child(text("选择自动匹配的弹幕源").text_color(rgba(0xFFFFFFFF)))
                .child(scroll().max_h(px(96.0)).child(view().flex_col().child(each(
                    move || items.get(),
                    |item: &MatchItem| item.id,
                    move |item: ReadSignal<MatchItem>, _| {
                        let choose = choose.clone();
                        view()
                            .p_2()
                            .on_press({
                                let item = item.clone();
                                move || choose.remember_source(item.get().id)
                            })
                            .child(text(move || item.get().title).text_color(rgba(0xFFFFFFFF)))
                    },
                ))))
                .child(keyword_button("关闭弹幕", move || toggle.toggle()))
        },
    )
}

fn manual_picker(controller: &Controller) -> impl IntoElement {
    let draft = signal(controller.last.get_untracked().title);
    let search = {
        let controller = controller.clone();
        let draft = draft.clone();
        move || {
            let keyword = draft.get_untracked();
            if !keyword.trim().is_empty() {
                controller.pick(search_path(&keyword), |value| {
                    let items = match_items(&value["animes"], "animeId", "animeTitle");
                    if items.is_empty() {
                        Picker::Message("未找到弹幕源".into())
                    } else {
                        Picker::Sources(items)
                    }
                });
            }
        }
    };
    let status = controller.picker.clone();
    let results = status.clone();
    let choose = controller.clone();
    let active = controller.manual.clone();
    let reset = controller.clone();
    view()
        .flex_col()
        .gap(px(4.0))
        .child(
            view()
                .flex_row()
                .items_center()
                .gap(px(4.0))
                .child(
                    input()
                        .flex_1()
                        .h(px(36.0))
                        .placeholder("搜索弹幕源")
                        .value({
                            let draft = draft.clone();
                            move || draft.get()
                        })
                        .on_change(move |value: &str| draft.set(value.to_owned()))
                        .on_submit({
                            let search = search.clone();
                            move |_: &str| search()
                        }),
                )
                .child(keyword_button("手动匹配", search)),
        )
        .child(when(
            move || active.get().is_some(),
            move || {
                let reset = reset.clone();
                keyword_button("恢复自动匹配", move || reset.reset_episode())
            },
        ))
        .child(
            text(move || match status.get() {
                Picker::Loading => "正在加载…".to_owned(),
                Picker::Sources(_) => "选择弹幕源".to_owned(),
                Picker::Episodes(_) => "选择当前视频对应的弹幕分集".to_owned(),
                Picker::Message(message) => message,
                Picker::Idle => String::new(),
            })
            .text_size(px(12.0))
            .text_color(rgba(0xFFFFFFFF)),
        )
        .child(
            scroll()
                .max_h(px(100.0))
                .child(view().flex_col().child(each(
                    move || match results.get() {
                        Picker::Sources(items) => {
                            items.into_iter().map(|item| (false, item)).collect()
                        }
                        Picker::Episodes(items) => {
                            items.into_iter().map(|item| (true, item)).collect()
                        }
                        _ => Vec::new(),
                    },
                    |(episode, item): &(bool, MatchItem)| (*episode, item.id),
                    move |item: ReadSignal<(bool, MatchItem)>, _| {
                        let choose = choose.clone();
                        view()
                            .px_2()
                            .py_2()
                            .child(
                                text({
                                    let item = item.clone();
                                    move || item.get().1.title
                                })
                                .text_size(px(12.0))
                                .text_color(rgba(0xFFFFFFFF)),
                            )
                            .on_press(move || {
                                let (episode, item) = item.get_untracked();
                                if episode {
                                    choose.choose_episode(item.id);
                                } else {
                                    choose.pick(
                                        format!("/api/danmaku/episodes?animeId={}", item.id),
                                        |value| {
                                            let items = match_items(
                                                &value["bangumi"]["episodes"],
                                                "episodeId",
                                                "episodeTitle",
                                            );
                                            if items.is_empty() {
                                                Picker::Message("该弹幕源没有分集".into())
                                            } else {
                                                Picker::Episodes(items)
                                            }
                                        },
                                    );
                                }
                            })
                    },
                ))),
        )
}

fn search_path(keyword: &str) -> String {
    format!(
        "/api/danmaku/search?keyword={}",
        crate::search::encode_component(keyword.trim())
    )
}

fn match_items(value: &Value, id: &str, title: &str) -> Vec<MatchItem> {
    let mut seen = std::collections::HashSet::new();
    value
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|item| {
            let id = item[id].as_u64()?;
            seen.insert(id).then(|| MatchItem {
                id,
                title: if title == "animeTitle" {
                    source_label(item)
                } else {
                    item[title].as_str().unwrap_or_default().to_owned()
                },
            })
        })
        .collect()
}

fn filter_settings(controller: &Controller) -> impl IntoElement {
    let draft = signal(String::new());
    let error = signal(false);
    let add = {
        let controller = controller.clone();
        let draft = draft.clone();
        let error = error.clone();
        move |regex| {
            let value = draft.get_untracked();
            let pattern = value.trim();
            if pattern.is_empty() {
                return;
            }
            let compiled = if regex {
                let Some(rule) = RegexRule::new(pattern) else {
                    error.set(true);
                    return;
                };
                Some(rule)
            } else {
                None
            };
            error.set(false);
            let saved = controller.save_settings(|settings| {
                if let Some(rule) = compiled {
                    let rules = Rc::make_mut(&mut settings.blocked_regex);
                    if !rules.contains(&rule) {
                        rules.push(rule);
                    }
                } else {
                    let words = Rc::make_mut(&mut settings.blocked_words);
                    if !words.iter().any(|word| word == pattern) {
                        words.push(pattern.to_owned());
                    }
                }
            });
            if saved {
                draft.set(String::new());
            }
        }
    };
    let settings = controller.settings.clone();
    let remove = controller.clone();
    view()
        .flex_col()
        .gap(px(4.0))
        .child(
            view()
                .flex_row()
                .items_center()
                .gap(px(4.0))
                .child(
                    input()
                        .flex_1()
                        .h(px(36.0))
                        .placeholder("本机屏蔽规则")
                        .value({
                            let draft = draft.clone();
                            move || draft.get()
                        })
                        .on_change({
                            let error = error.clone();
                            move |value: &str| {
                                draft.set(value.to_owned());
                                error.set(false);
                            }
                        }),
                )
                .child(keyword_button("关键词", {
                    let add = add.clone();
                    move || add(false)
                }))
                .child(keyword_button("正则", move || add(true))),
        )
        .child(when(
            move || error.get(),
            || {
                text("正则表达式无效或不受支持")
                    .text_size(px(12.0))
                    .text_color(rgba(0xFFFFFFFF))
            },
        ))
        .child(scroll().max_h(px(88.0)).child(view().flex_col().child(each(
            move || {
                settings.with(|settings| {
                    settings
                        .blocked_words
                        .iter()
                        .cloned()
                        .map(|word| (false, word))
                        .chain(
                            settings
                                .blocked_regex
                                .iter()
                                .map(|rule| (true, rule.pattern.clone())),
                        )
                        .collect::<Vec<_>>()
                })
            },
            |rule: &(bool, String)| rule.clone(),
            move |rule: ReadSignal<(bool, String)>, _| {
                let remove = remove.clone();
                let label = rule.clone();
                view()
                    .flex_row()
                    .items_center()
                    .gap(px(4.0))
                    .child(
                        view().flex_1().child(
                            text(move || {
                                let (regex, pattern) = label.get();
                                if regex {
                                    format!("正则 · {pattern}")
                                } else {
                                    pattern
                                }
                            })
                            .text_size(px(12.0))
                            .text_color(rgba(0xFFFFFFFF)),
                        ),
                    )
                    .child(keyword_button("删除", move || {
                        let (regex, pattern) = rule.get_untracked();
                        remove.save_settings(|settings| {
                            if regex {
                                Rc::make_mut(&mut settings.blocked_regex)
                                    .retain(|rule| rule.pattern != pattern);
                            } else {
                                Rc::make_mut(&mut settings.blocked_words)
                                    .retain(|word| word != &pattern);
                            }
                        });
                    }))
            },
        ))))
}

fn account_settings(controller: &Controller) -> impl IntoElement {
    let ready = controller.rule_config.clone();
    let controller = controller.clone();
    when(
        move || ready.get().is_some(),
        move || {
            let draft = signal(String::new());
            let config = controller.rule_config.clone();
            let status = controller.rule_status.clone();
            let editor = controller.clone();
            let add = {
                let controller = controller.clone();
                let draft = draft.clone();
                move |regex| {
                    let value = draft.get_untracked();
                    let pattern = value.trim();
                    if pattern.is_empty() {
                        return;
                    }
                    if regex && RegexRule::new(pattern).is_none() {
                        controller
                            .rule_status
                            .set("正则表达式无效或不受支持".into());
                        return;
                    }
                    let kind = if regex { "regex" } else { "normal" };
                    controller.edit_rules(|rules| {
                    if !rules.iter().any(|rule| rule["keyword"].as_str() == Some(pattern)
                        && rule["type"].as_str() == Some(kind)) {
                        rules.push(serde_json::json!({ "keyword": pattern, "type": kind, "enabled": true }));
                    }
                });
                }
            };
            view()
                .flex_col()
                .gap(px(4.0))
                .child(
                    view()
                        .flex_row()
                        .items_center()
                        .gap(px(4.0))
                        .child(
                            input()
                                .flex_1()
                                .h(px(36.0))
                                .placeholder("账号屏蔽规则")
                                .value({
                                    let draft = draft.clone();
                                    move || draft.get()
                                })
                                .on_change(move |value: &str| draft.set(value.to_owned())),
                        )
                        .child(keyword_button("关键词", {
                            let add = add.clone();
                            move || add(false)
                        }))
                        .child(keyword_button("正则", move || add(true))),
                )
                .child(
                    text(move || status.get())
                        .text_size(px(12.0))
                        .text_color(rgba(0xFFFFFFFF)),
                )
                .child(scroll().max_h(px(96.0)).child(view().flex_col().child(each(
                    move || {
                        config
                            .get()
                            .and_then(|config| config["rules"].as_array().cloned())
                            .unwrap_or_default()
                            .into_iter()
                            .enumerate()
                            .collect::<Vec<_>>()
                    },
                    |(index, _): &(usize, Value)| *index,
                    move |row: ReadSignal<(usize, Value)>, _| {
                        let toggle = editor.clone();
                        let delete = editor.clone();
                        view()
                            .flex_row()
                            .items_center()
                            .gap(px(4.0))
                            .child(
                                view().flex_1().child(
                                    text({
                                        let row = row.clone();
                                        move || {
                                            let (_, rule) = row.get();
                                            let pattern =
                                                rule["keyword"].as_str().unwrap_or_default();
                                            let kind = if rule["type"].as_str() == Some("regex") {
                                                "正则"
                                            } else {
                                                "关键词"
                                            };
                                            let state = if rule["enabled"].as_bool() == Some(true) {
                                                "启用"
                                            } else {
                                                "停用"
                                            };
                                            format!("{kind} · {state} · {pattern}")
                                        }
                                    })
                                    .text_size(px(12.0))
                                    .text_color(rgba(0xFFFFFFFF)),
                                ),
                            )
                            .child(keyword_button("启停", {
                                let row = row.clone();
                                move || {
                                    toggle.edit_rules(|rules| {
                                        if let Some(rule) = rules.get_mut(row.get_untracked().0) {
                                            let enabled =
                                                rule["enabled"].as_bool().unwrap_or(false);
                                            rule["enabled"] = Value::Bool(!enabled);
                                        }
                                    })
                                }
                            }))
                            .child(keyword_button("删除", move || {
                                delete.edit_rules(|rules| {
                                    let index = row.get_untracked().0;
                                    if index < rules.len() {
                                        rules.remove(index);
                                    }
                                })
                            }))
                    },
                ))))
        },
    )
}

fn parse_filter_rules(config: &Value) -> Vec<FilterRule> {
    config["rules"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|rule| {
            let pattern = rule["keyword"]
                .as_str()
                .filter(|pattern| !pattern.is_empty())?;
            if rule["enabled"].as_bool() != Some(true) {
                return None;
            }
            if rule["type"].as_str() == Some("regex") {
                RegexRule::new(pattern).map(FilterRule::Regex)
            } else {
                Some(FilterRule::Word(pattern.to_owned()))
            }
        })
        .collect()
}

fn keyword_button(label: &'static str, action: impl Fn() + 'static) -> impl IntoElement {
    view()
        .px_2()
        .py_2()
        .rounded(px(8.0))
        .bg(rgba(0xFFFFFF1A))
        .on_press(action)
        .child(text(label).text_size(px(12.0)).text_color(rgba(0xFFFFFFFF)))
}

fn setting_row(
    controller: &Controller,
    label: &'static str,
    choices: [u8; 3],
    unit: &str,
    field: fn(&mut Settings) -> &mut u8,
) -> impl IntoElement {
    let mut row = view().flex_row().items_center().gap(px(4.0)).child(
        view()
            .w(px(56.0))
            .child(text(label).text_size(px(12.0)).text_color(rgba(0xFFFFFFFF))),
    );
    for choice in choices {
        let current = controller.settings.clone();
        let settings = current.clone();
        let saved = controller.settings_saved.clone();
        row = row.child(
            view()
                .px_2()
                .py_2()
                .rounded(px(8.0))
                .bg(move || {
                    if *field(&mut current.get()) == choice {
                        BRAND
                    } else {
                        AdaptiveColor::from(rgba(0xFFFFFF1A))
                    }
                })
                .on_press(move || {
                    let mut next = settings.get_untracked();
                    *field(&mut next) = choice;
                    saved.set(next.save());
                    settings.set(next);
                })
                .child(
                    text(format!("{choice}{unit}"))
                        .text_size(px(12.0))
                        .text_color(rgba(0xFFFFFFFF)),
                ),
        );
    }
    row
}

// --- 接口 -------------------------------------------------------------------

async fn get(server: &str, token: &str, path: &str) -> Result<Value, String> {
    let stage = match path.split('?').next() {
        Some("/api/danmaku/search") => "弹幕搜索",
        Some("/api/danmaku/episodes") => "弹幕分集",
        Some("/api/danmaku/comment") => "弹幕评论",
        _ => "弹幕接口",
    };
    match api(server, token, path, "GET", None, true).await {
        Ok((status, body, _)) if (200..300).contains(&status) => {
            serde_json::from_str(&body).map_err(|_| format!("{stage}返回无法解析的数据"))
        }
        Ok((status, body, _)) => {
            let details = serde_json::from_str::<Value>(&body).unwrap_or_default();
            let reason = details["errorMessage"].as_str().unwrap_or_default();
            let upstream = reason.strip_prefix("HTTP error! status: ")
                .and_then(|status| status.trim().parse::<u16>().ok())
                .filter(|status| (400..=599).contains(status));
            if let Some(upstream) = upstream {
                Err(format!("{stage} HTTP {status} · 上游 HTTP {upstream}"))
            } else if reason.starts_with("弹幕服务器请求超时") {
                Err(format!("{stage} HTTP {status} · 上游超时"))
            } else {
                Err(format!("{stage} HTTP {status}"))
            }
        }
        Err(ApiError::AuthExpired) => Err(format!("{stage}需要登录")),
        Err(ApiError::Network(_)) => Err(format!("{stage}请求失败")),
    }
}

/// 标题去掉空白、转小写后必须完全相同；年份只用来在同名条目里挑。
fn matching_anime(value: &Value, title: &str, year: &str) -> Option<Vec<MatchItem>> {
    let wanted = normalize(title);
    let animes = value["animes"].as_array()?;
    let has_year = |anime: &Value| {
        !year.is_empty()
            && anime["startDate"]
                .as_str()
                .unwrap_or_default()
                .starts_with(year)
    };
    let exact = |anime: &Value| {
        !wanted.is_empty() && normalize(anime["animeTitle"].as_str().unwrap_or_default()) == wanted
    };
    let prefer_year = animes
        .iter()
        .any(|anime| anime["animeId"].is_u64() && exact(anime) && has_year(anime));
    let mut seen = std::collections::HashSet::new();
    let matches: Vec<_> = animes
        .iter()
        .filter(|anime| exact(anime) && (!prefer_year || has_year(anime)))
        .filter_map(|anime| {
            let id = anime["animeId"].as_u64()?;
            seen.insert(id).then(|| MatchItem {
                id,
                title: source_label(anime),
            })
        })
        .collect();
    (!matches.is_empty()).then_some(matches)
}

fn source_label(item: &Value) -> String {
    let mut parts = ["animeTitle", "typeDescription", "startDate", "source"]
        .into_iter()
        .filter_map(|key| item[key].as_str())
        .filter(|value| !value.trim().is_empty())
        .collect::<Vec<_>>();
    if parts.is_empty() {
        parts.push("弹幕源");
    }
    let id = item["animeId"].as_u64().unwrap_or_default();
    format!("{} · #{id}", parts.join(" · "))
}

fn episode_number(title: &str) -> Option<u64> {
    static SEASON: LazyLock<regex::Regex> =
        LazyLock::new(|| regex::Regex::new(r"[Ss][0-9]+[Ee]([0-9]+)").unwrap());
    static NUMBER: LazyLock<regex::Regex> =
        LazyLock::new(|| regex::Regex::new(r"第?\s*([0-9]+)\s*[集话話]?").unwrap());
    SEASON.captures(title).or_else(|| NUMBER.captures(title))?[1]
        .parse()
        .ok()
}

fn pick_episode(value: &Value, video: &Video) -> Option<u64> {
    let episodes = value["bangumi"]["episodes"].as_array()?;
    if let Some(number) = episode_number(&video.episode_title) {
        if let Some(id) = episodes.iter().find_map(|episode| {
            let title = episode["episodeTitle"].as_str()?;
            (episode_number(title) == Some(number))
                .then(|| episode["episodeId"].as_u64())
                .flatten()
        }) {
            return Some(id);
        }
    }
    episodes.get(video.index.min(episodes.len().saturating_sub(1)))?["episodeId"].as_u64()
}

fn parse_comments(value: &Value) -> Vec<Comment> {
    let mut out = Vec::new();
    for item in value["comments"].as_array().into_iter().flatten() {
        let text = item["m"].as_str().unwrap_or("").trim();
        if text.is_empty() {
            continue;
        }
        // p = "时间,类型,字号,颜色,时间戳,弹幕池,用户,弹幕ID"
        let at = item["p"]
            .as_str()
            .unwrap_or("")
            .split(',')
            .next()
            .and_then(|part| part.trim().parse::<f64>().ok())
            .unwrap_or(-1.0);
        if !at.is_finite() || at < 0.0 {
            continue;
        }
        let text: String = text.chars().take(MAX_CHARS).collect();
        out.push(Comment { at, text });
    }
    out.sort_by(|a, b| a.at.partial_cmp(&b.at).unwrap_or(std::cmp::Ordering::Equal));
    out.truncate(LIMIT);
    out
}

fn normalize(title: &str) -> String {
    title
        .chars()
        .filter(|character| !character.is_whitespace())
        .flat_map(|character| character.to_lowercase())
        .collect()
}

fn wall() -> f64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|elapsed| elapsed.as_secs_f64())
        .unwrap_or(0.0)
}
