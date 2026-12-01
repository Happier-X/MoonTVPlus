//! 弹幕：按站点接口自动匹配当前剧集、取回弹幕，并按播放进度滚动。
//!
//! 站点与网页播放器用同一套接口（`/api/danmaku/*`），所以这里的匹配规则与
//! 网页一致：标题规范化后必须完全相同，年份只用来在同名条目之间取舍；找不到
//! 就不显示弹幕，绝不把别的番的弹幕铺在当前画面上。
use super::*;
use serde_json::Value;
use std::cell::{Cell, RefCell};
use std::rc::Rc;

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
    blocked_keywords: Rc<Vec<String>>,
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
            blocked_keywords: Rc::new(blocked_keywords),
        }
    }

    fn save(&self) -> bool {
        Storage::set_item(
            SETTINGS_KEY,
            serde_json::json!({
                "opacity": self.opacity,
                "fontSize": self.font_size,
                "region": self.region,
                "blockedKeywords": self.blocked_keywords.as_ref(),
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
    alive: Rc<Cell<bool>>,
    started: Rc<Cell<bool>>,
    request: Signal<u64>,
    /// 上一次要取的（标题、年份、集索引）：关掉再打开时还知道取哪一集。
    last: Signal<(String, String, usize)>,
    server: Signal<String>,
}

impl Controller {
    pub fn new(server: Signal<String>) -> Self {
        Self {
            // 网页默认开着弹幕；这里也一样，用户可以随时关掉。
            enabled: signal(true),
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
            alive: Rc::new(Cell::new(true)),
            started: Rc::new(Cell::new(false)),
            request: signal(0_u64),
            last: signal((String::new(), String::new(), 0_usize)),
            server,
        }
    }

    /// 开着弹幕吗——播放器的开关按钮用它说话。
    pub fn enabled(&self) -> Signal<bool> {
        self.enabled.clone()
    }

    fn save_keywords(&self, update: impl FnOnce(&mut Vec<String>)) -> bool {
        let mut next = self.settings.get_untracked();
        update(Rc::make_mut(&mut next.blocked_keywords));
        let saved = next.save();
        if saved {
            self.settings.set(next);
        }
        self.settings_saved.set(saved);
        saved
    }

    /// 关掉或打开弹幕；打开时若还什么都没有就重取一次。
    pub fn toggle(&self) {
        let next = !self.enabled.get();
        self.enabled.set(next);
        if !next {
            self.state.set(State::Idle);
            self.running.set(false);
            return;
        }
        self.running.set(!self.paused.get_untracked());
        let (title, year, index) = self.last.get_untracked();
        if !title.is_empty() && matches!(self.state.get_untracked(), State::Idle | State::Failed) {
            self.open(title, year, index);
        }
    }

    /// 开播或切集：清掉上一集，重新按标题取。
    pub fn open(&self, title: String, year: String, index: usize) {
        // 这里多半是在 effect 里被调用的：读到的信号一律不算依赖，否则写回
        // 请求号会把自己再触发一遍。
        let request = self.request.get_untracked() + 1;
        self.request.set(request);
        self.last.set((title.clone(), year.clone(), index));
        self.comments.set(Rc::from([]));
        self.count.set(0);
        self.error.set(String::new());
        // 保持当前播放时间：中途打开弹幕也对得上画面。
        self.playhead.set(self.anchor.get_untracked().0);
        if !self.enabled.get_untracked() || title.trim().is_empty() {
            self.state.set(State::Idle);
            return;
        }
        self.state.set(State::Loading);
        let this = self.clone();
        let timeout = this.clone();
        bg_bounded(
            async move { this.fetch(request, title, year, index).await },
            move || {
                timeout.finish(request, State::Failed, "弹幕加载超时");
            },
        );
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

    /// 暂停时弹幕停住，继续播时接着走。
    pub fn set_paused(&self, paused: bool) {
        self.paused.set(paused);
        self.running
            .set(self.enabled.get_untracked() && !paused);
    }

    /// 给播放器的开关按钮用的一句话：有几条、或者为什么没有。
    pub fn label(&self) -> String {
        if !self.enabled.get() {
            return "弹幕".to_string();
        }
        match self.state.get() {
            State::Ready => "弹幕".to_string(),
            State::Loading => "弹幕…".to_string(),
            State::None => "无弹幕".to_string(),
            State::Failed => "弹幕×".to_string(),
            State::Idle => "弹幕".to_string(),
        }
    }

    async fn fetch(&self, request: u64, title: String, year: String, index: usize) {
        let server = self.server.get();
        let path = format!(
            "/api/danmaku/search?keyword={}",
            crate::search::encode_component(title.trim())
        );
        let Some(anime) = self.step(&server, &path, request, |value| pick_anime(value, &title, &year)).await else {
            return;
        };
        let path = format!("/api/danmaku/episodes?animeId={anime}");
        let Some(episode) = self.step(&server, &path, request, |value| pick_episode(value, index)).await else {
            return;
        };
        let path = format!("/api/danmaku/comment?episodeId={episode}");
        if request != self.request.get() {
            return;
        }
        match get(&server, &path).await {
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
        match get(server, path).await {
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
                let (position, at) = this.anchor.get();
                this.playhead.set(position + (wall() - at).max(0.0));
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
            let (layout_key, layout_comments, layout_keywords, placements, font) = &mut *layout;
            // 规则变化时从原始弹幕重新分轨，保留按时间索引的占位。
            if *layout_key != Some(key)
                || !Rc::ptr_eq(layout_comments, all)
                || !Rc::ptr_eq(layout_keywords, &settings.blocked_keywords)
            {
                *layout_key = Some(key);
                *layout_comments = all.clone();
                *layout_keywords = settings.blocked_keywords.clone();
                *font = format!("500 {}px sans-serif", settings.font_size);
                let usable_height = height * f32::from(settings.region) / 100.0 - TOP_MARGIN;
                let lane_count = (usable_height / line_height).floor() as usize;
                placements.clear();
                placements.reserve(all.len());
                let mut lanes = vec![(f64::NEG_INFINITY, f64::NEG_INFINITY); lane_count];
                for comment in all.iter() {
                    if layout_keywords
                        .iter()
                        .any(|keyword| comment.text.contains(keyword.as_str()))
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
pub fn toggle_button(controller: &Controller) -> impl IntoElement {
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
                .on_press(move || clicked.toggle())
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
        .child(setting_row(controller, "透明度", OPACITIES, "%", |s| &mut s.opacity))
        .child(setting_row(controller, "字号", FONT_SIZES, "", |s| &mut s.font_size))
        .child(setting_row(controller, "显示区域", REGIONS, "%", |s| &mut s.region))
        .child(keyword_settings(controller))
        .child(when(
            move || !saved.get(),
            || text("保存失败，请再点一次").text_size(px(12.0)).text_color(rgba(0xFFFFFFFF)),
        ))
}

fn keyword_settings(controller: &Controller) -> impl IntoElement {
    let draft = signal(String::new());
    let add = {
        let controller = controller.clone();
        let draft = draft.clone();
        move || {
            let value = draft.get_untracked();
            let keyword = value.trim();
            if keyword.is_empty() {
                return;
            }
            let settings = controller.settings.get_untracked();
            if settings.blocked_keywords.iter().any(|item| item == keyword)
                || controller.save_keywords(|keywords| keywords.push(keyword.to_owned()))
            {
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
                        .placeholder("屏蔽关键词")
                        .value({
                            let draft = draft.clone();
                            move || draft.get()
                        })
                        .on_change(move |value: &str| draft.set(value.to_owned()))
                        .on_submit({
                            let add = add.clone();
                            move |_: &str| add()
                        }),
                )
                .child(keyword_button("添加", add)),
        )
        .child(scroll().max_h(px(88.0)).child(view().flex_col().child(each(
            move || settings.with(|settings| settings.blocked_keywords.as_ref().clone()),
            |keyword: &String| keyword.clone(),
            move |keyword: ReadSignal<String>, _| {
                let remove = remove.clone();
                let label = keyword.clone();
                view()
                    .flex_row()
                    .items_center()
                    .gap(px(4.0))
                    .child(view().flex_1().child(
                        text(move || label.get()).text_size(px(12.0)).text_color(rgba(0xFFFFFFFF)),
                    ))
                    .child(keyword_button("删除", move || {
                        let keyword = keyword.get_untracked();
                        remove.save_keywords(|keywords| keywords.retain(|item| item != &keyword));
                    }))
            },
        ))))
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
        view().w(px(56.0)).child(text(label).text_size(px(12.0)).text_color(rgba(0xFFFFFFFF))),
    );
    for choice in choices {
        let current = controller.settings.clone();
        let settings = current.clone();
        let saved = controller.settings_saved.clone();
        row = row.child(
            view().px_2().py_2().rounded(px(8.0))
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
                .child(text(format!("{choice}{unit}")).text_size(px(12.0)).text_color(rgba(0xFFFFFFFF))),
        );
    }
    row
}

// --- 接口 -------------------------------------------------------------------

async fn get(server: &str, path: &str) -> Result<Value, String> {
    match api(server, "", path, "GET", None, false).await {
        Ok((status, body, _)) if (200..300).contains(&status) => serde_json::from_str(&body)
            .map_err(|_| "弹幕接口返回了无法解析的数据".to_string()),
        Ok((status, _, _)) => Err(format!("弹幕接口返回 {status}")),
        Err(ApiError::AuthExpired) => Err("弹幕接口需要登录".to_string()),
        Err(ApiError::Network(message)) => Err(format!("弹幕接口不可用：{message}")),
    }
}

/// 标题去掉空白、转小写后必须完全相同；年份只用来在同名条目里挑。
fn pick_anime(value: &Value, title: &str, year: &str) -> Option<u64> {
    let wanted = normalize(title);
    if wanted.is_empty() {
        return None;
    }
    let animes = value["animes"].as_array()?;
    let mut fallback = None;
    for anime in animes {
        let Some(id) = anime["animeId"].as_u64() else {
            continue;
        };
        if normalize(anime["animeTitle"].as_str().unwrap_or("")) != wanted {
            continue;
        }
        let same_year = !year.is_empty()
            && anime["startDate"].as_str().unwrap_or("").starts_with(year);
        if same_year {
            return Some(id);
        }
        if fallback.is_none() {
            fallback = Some(id);
        }
    }
    fallback
}

/// 集数优先按索引对；索引超出弹幕分集时取最后一集，和网页一致。
fn pick_episode(value: &Value, index: usize) -> Option<u64> {
    let episodes = value["bangumi"]["episodes"].as_array()?;
    if episodes.is_empty() {
        return None;
    }
    let target = index.min(episodes.len() - 1);
    episodes[target]["episodeId"].as_u64()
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
