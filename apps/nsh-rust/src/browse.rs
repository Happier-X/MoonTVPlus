//! Category state lives above the page so details can unmount it without
//! losing filters, pages or the last native scroll offset. No TTL cache.
use super::*;
use nsh_core::element::{ScrollEvent, Scrollable};
use nsh_core::geometry::point;

const PAGE_SIZE: usize = 25;
const PREFETCH_DISTANCE: f32 = 120.0;
const WEEKDAYS: [&str; 7] = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"];
type OptionItem = (&'static str, &'static str);

#[derive(Clone, PartialEq)]
pub struct Filters {
    pub kind: String,
    pub category: String,
    pub type_value: String,
    pub weekday: String,
    pub region: String,
    pub year: String,
    pub platform: String,
    pub sort: String,
}

impl Default for Filters {
    fn default() -> Self {
        Self { kind: "movie".into(), category: "热门".into(), type_value: "全部".into(), weekday: "Mon".into(),
            region: "all".into(), year: "all".into(), platform: "all".into(), sort: "T".into() }
    }
}

impl Filters {
    fn schedule(&self) -> bool {
        self.kind == "anime" && self.category == "时刻表"
    }

    fn weekly(&self) -> bool {
        self.kind == "anime" && matches!(self.category.as_str(), "每日放送" | "时刻表")
    }
}

#[derive(Clone, PartialEq)]
struct ScheduleDay {
    label: String,
    slots: Vec<(String, Vec<Movie>)>,
    unknown: Vec<Movie>,
}

#[derive(Clone)]
pub struct Controller {
    pub filters: Signal<Filters>,
    pub items: Signal<Vec<Movie>>,
    schedule: Signal<Option<Vec<ScheduleDay>>>,
    pub loading: Signal<bool>,
    pub appending: Signal<bool>,
    pub error: Signal<String>,
    pub append_error: Signal<String>,
    pub more: Signal<bool>,
    pub offset: Signal<f32>,
    pub revision: Signal<u64>,
    next_start: Signal<usize>,
    initialized: Signal<bool>,
    server: Signal<String>,
    token: Signal<String>,
    page: Signal<&'static str>,
    site: Signal<String>,
}

impl Controller {
    pub fn new(server: Signal<String>, token: Signal<String>, page: Signal<&'static str>) -> Self {
        Self { filters: signal(Filters::default()), items: signal(Vec::new()),
            schedule: signal(None), loading: signal(false), appending: signal(false), error: signal(String::new()),
            append_error: signal(String::new()), more: signal(false), offset: signal(0.0),
            revision: signal(0), next_start: signal(0), initialized: signal(false),
            site: signal(String::new()), server, token, page }
    }

    pub fn open(&self, route: String) {
        let kind = match route.as_str() {
            "movie" | "电影" | "热门电影" => "movie",
            "tv" | "剧集" | "热门剧集" => "tv",
            "show" | "综艺" | "热门综艺" => "show",
            "anime" | "动漫" | "番剧" | "新番放送" => "anime",
            _ => {
                // Other home routes are outside batch 3, not fake movie lists.
                self.revision.set(self.revision.get() + 1);
                self.initialized.set(false);
                self.items.set(Vec::new());
                self.loading.set(false); self.appending.set(false);
                self.append_error.set(String::new());
                self.more.set(false);
                self.error.set("此列表尚未接入，请选择电影、剧集、动漫或综艺".into());
                self.page.set("browse");
                return;
            }
        };
        self.page.set("browse");
        if self.initialized.get() && self.filters.get().kind == kind && self.site.get() == self.server.get() { return; }
        let (category, type_value) = match kind {
            "movie" => ("热门", "全部"), "tv" => ("最近热门", "tv"),
            "show" => ("最近热门", "show"), _ => ("每日放送", "all"),
        };
        self.filters.set(Filters { kind: kind.into(), category: category.into(),
            type_value: type_value.into(), weekday: today(), ..Filters::default() });
        self.site.set(self.server.get());
        self.initialized.set(true);
        self.reload();
    }

    pub fn choose(&self, category: Option<String>, type_value: Option<String>, weekday: Option<String>) {
        let mut filters = self.filters.get();
        if let Some(category) = category {
            filters.category = category;
            filters.type_value = if filters.category == "全部" || filters.kind == "anime" { "all" }
                else { match filters.kind.as_str() { "tv" => "tv", "show" => "show", _ => "全部" } }.into();
        }
        if let Some(value) = type_value { filters.type_value = value; }
        if let Some(value) = weekday { filters.weekday = value; }
        let previous = self.filters.get_untracked();
        if filters == previous { return; }
        let reuse_week = previous.schedule() && filters.schedule() && self.schedule.get_untracked().is_some();
        self.filters.set(filters);
        if reuse_week { self.reset_view(); }
        else { self.reload(); }
    }

    pub fn choose_extra(&self, field: &str, value: String) {
        let mut filters = self.filters.get();
        let target = match field {
            "region" => &mut filters.region, "year" => &mut filters.year,
            "platform" => &mut filters.platform, "sort" => &mut filters.sort,
            _ => return,
        };
        if *target == value { return; }
        *target = value;
        self.filters.set(filters);
        self.reload();
    }

    pub fn reload(&self) {
        self.reset_view();
        self.schedule.set(None);
        self.load(false);
    }

    fn reset_view(&self) {
        self.revision.set(self.revision.get() + 1);
        self.offset.set(0.0);
        self.items.set(Vec::new());
        self.next_start.set(0);
        self.error.set(String::new()); self.append_error.set(String::new());
        self.loading.set(false); self.appending.set(false); self.more.set(false);
    }

    pub fn load(&self, append: bool) {
        if self.loading.get() || self.appending.get() || (append && !self.more.get()) { return; }
        if append { self.appending.set(true); self.append_error.set(String::new()); }
        else { self.loading.set(true); self.error.set(String::new()); }
        let this = self.clone();
        let revision = self.revision.get();
        let filters = self.filters.get();
        let start = if append { self.next_start.get() } else { 0 };
        let server = self.server.get(); let token = self.token.get();
        let timeout = self.clone();
        let timeout_server = server.clone();
        bg_bounded(async move {
            let path = request_path(&filters, start);
            // The site's middleware requires the session for every `/api` path,
            // the catalog included: without the token these answer 401.
            let response = api(&server, &token, &path, "GET", None, true).await;
            if this.revision.get() != revision || this.server.get() != server { return; }
            this.loading.set(false); this.appending.set(false);
            let result = match response {
                // Keep results tied to the original request, but leave the footer retryable.
                _ if this.token.get() != token => Err("登录状态已更新，请重试".into()),
                Ok((200, body, _)) if filters.schedule() => decode_schedule(&body).map(|days| {
                    this.schedule.set(Some(days));
                    Vec::new()
                }),
                Ok((200, body, _)) => decode(&filters, &body),
                Ok((status, _, _)) => Err(format!("加载失败 HTTP {status}")),
                Err(ApiError::Network(message)) => Err(message),
                Err(ApiError::AuthExpired) => Err("分类暂不可用".into()),
            };
            match result {
                Ok(page) => {
                    let received = page.len();
                    let mut items = if append { this.items.get() } else { Vec::new() };
                    let old_len = items.len();
                    for item in page {
                        if !items.iter().any(|old| old.id == item.id) { items.push(item); }
                    }
                    this.more.set(!filters.weekly() && received == PAGE_SIZE && items.len() > old_len);
                    // Advance by the server's page, not the deduplicated count.
                    this.next_start.set(start + PAGE_SIZE);
                    this.items.set(items);
                }
                Err(message) => {
                    if append { this.append_error.set(message); }
                    else { this.error.set(message); }
                }
            }
        }, move || {
            if timeout.revision.get() != revision || timeout.server.get() != timeout_server { return; }
            timeout.loading.set(false); timeout.appending.set(false);
            if append { timeout.append_error.set(TIMEOUT_ERROR.to_owned()); }
            else { timeout.error.set(TIMEOUT_ERROR.to_owned()); }
        });
    }
}

fn today() -> String {
    use chrono::Datelike;
    WEEKDAYS[chrono::Local::now().weekday().num_days_from_monday() as usize].to_owned()
}

fn request_path(filters: &Filters, start: usize) -> String {
    if filters.schedule() { return "/api/bangumi/schedule".into(); }
    if filters.kind == "anime" && filters.category == "每日放送" { return "/api/bangumi/calendar".into(); }
    let kind = if filters.kind == "movie" || (filters.kind == "anime" && filters.category == "剧场版") { "movie" } else { "tv" };
    let params = if filters.category == "全部" || filters.kind == "anime" {
        let format = match filters.kind.as_str() { "tv" => "电视剧", "show" => "综艺",
            "anime" if filters.category == "番剧" => "电视剧", _ => "" };
        let mut params = vec![("kind", kind), ("category", if filters.kind == "anime" { "动画" } else if filters.category == "全部" { &filters.type_value } else { "" }),
            ("format", format), ("region", &filters.region), ("year", &filters.year), ("platform", &filters.platform), ("sort", &filters.sort), ("label", "all")];
        if filters.kind == "tv" { params[1].1 = if filters.type_value == "all" { "" } else { &filters.type_value }; }
        params
    } else {
        // Match douban/page.tsx getRequestParams exactly.
        vec![("kind", kind), ("category", if filters.kind == "movie" { &filters.category } else { &filters.kind }),
            ("type", &filters.type_value)]
    };
    let endpoint = if filters.category == "全部" || filters.kind == "anime" { "recommends" } else { "categories" };
    let query = params.into_iter().map(|(key, value)| format!("{key}={}", urlencoding::encode(value))).collect::<Vec<_>>().join("&");
    format!("/api/douban/{endpoint}?{query}&start={start}&limit={PAGE_SIZE}")
}

fn decode(filters: &Filters, body: &str) -> Result<Vec<Movie>, String> {
    let value: serde_json::Value = serde_json::from_str(body).map_err(|_| "分类响应不是有效 JSON".to_owned())?;
    if filters.kind == "anime" && filters.category == "每日放送" {
        let days = value.as_array().ok_or("放送日历响应格式错误")?;
        let selected = days.iter().find(|day| day["weekday"]["en"].as_str() == Some(filters.weekday.as_str()));
        return Ok(selected.map(|day| parse_bangumi(&serde_json::json!([day]).to_string())).unwrap_or_default());
    }
    if value["code"].as_u64() != Some(200) || !value["list"].is_array() {
        return Err(value["message"].as_str().unwrap_or("分类响应缺少 list").to_owned());
    }
    Ok(parse_movies(body))
}

fn schedule_movies<'a>(items: impl Iterator<Item = &'a serde_json::Value>) -> Vec<Movie> {
    items.filter_map(|item| {
        let id = item["id"].as_str().filter(|id| !id.is_empty())?;
        let title = item["name_cn"].as_str().filter(|name| !name.is_empty()).or_else(|| item["name"].as_str())?;
        if title.is_empty() { return None; }
        let poster = ["large", "common", "medium", "small", "grid"].iter()
            .find_map(|key| item["images"][*key].as_str().filter(|value| !value.is_empty()))
            .unwrap_or_default();
        Some(Movie {
            id: id.to_owned(), title: title.to_owned(), poster: poster.to_owned(),
            rate: item["rating"].as_str().unwrap_or_default().to_owned(),
            year: item["air_date"].as_str().and_then(|date| date.get(..4)).unwrap_or_default().to_owned(),
            ..Movie::default()
        })
    }).collect()
}

fn decode_schedule(body: &str) -> Result<Vec<ScheduleDay>, String> {
    let value: serde_json::Value = serde_json::from_str(body).map_err(|_| "时刻表响应不是有效 JSON".to_owned())?;
    let days = value["days"].as_array().filter(|days| days.len() == WEEKDAYS.len()).ok_or("时刻表缺少星期数据")?;
    days.iter().enumerate().map(|(index, day)| {
        let slots = day["slots"].as_array().ok_or("时刻表缺少放送时段")?.iter().filter_map(|slot| {
            let time = slot["time"].as_str()?.to_owned();
            let items = schedule_movies(slot["items"].as_array()?.iter());
            (!items.is_empty()).then_some((time, items))
        }).collect();
        let unknown = if let Some(items) = day["unknown"].as_array() {
            schedule_movies(items.iter())
        } else {
            schedule_movies(value["unknown"].as_array().into_iter().flatten()
                .filter(|item| item["weekday"].as_u64() == Some(index as u64)))
        };
        Ok(ScheduleDay { label: day["cn"].as_str().unwrap_or(WEEKDAYS[index]).to_owned(), slots, unknown })
    }).collect()
}

fn primary(kind: &str) -> Vec<OptionItem> {
    match kind {
        "movie" => vec![("全部", "全部"), ("热门电影", "热门"), ("最新电影", "最新"), ("豆瓣高分", "豆瓣高分"), ("冷门佳片", "冷门佳片")],
        "anime" => vec![("每日放送", "每日放送"), ("时刻表", "时刻表"), ("番剧", "番剧"), ("剧场版", "剧场版")],
        _ => vec![("全部", "全部"), ("最近热门", "最近热门")],
    }
}

fn secondary(filters: &Filters) -> Vec<OptionItem> {
    if filters.kind == "anime" { return Vec::new(); }
    if filters.category == "全部" {
        let mut options = vec![("全部", "all")];
        options.extend(match filters.kind.as_str() {
            "show" => vec![("真人秀", "reality"), ("脱口秀", "talkshow"), ("音乐", "music"), ("歌舞", "musical")],
            "tv" => vec![("喜剧", "comedy"), ("爱情", "romance"), ("悬疑", "suspense"), ("武侠", "wuxia"), ("古装", "costume"), ("家庭", "family"), ("犯罪", "crime"), ("科幻", "sci-fi"), ("恐怖", "horror"), ("历史", "history"), ("战争", "war"), ("动作", "action"), ("冒险", "adventure"), ("传记", "biography"), ("剧情", "drama"), ("奇幻", "fantasy"), ("惊悚", "thriller"), ("灾难", "disaster"), ("歌舞", "musical"), ("音乐", "music")],
            _ => vec![("喜剧", "comedy"), ("爱情", "romance"), ("动作", "action"), ("科幻", "sci-fi"), ("悬疑", "suspense"), ("犯罪", "crime"), ("惊悚", "thriller"), ("冒险", "adventure"), ("音乐", "music"), ("历史", "history"), ("奇幻", "fantasy"), ("恐怖", "horror"), ("战争", "war"), ("传记", "biography"), ("歌舞", "musical"), ("武侠", "wuxia"), ("情色", "erotic"), ("灾难", "disaster"), ("西部", "western"), ("纪录片", "documentary"), ("短片", "short")],
        });
        return options;
    }
    match filters.kind.as_str() {
        "movie" => vec![("全部", "全部"), ("华语", "华语"), ("欧美", "欧美"), ("韩国", "韩国"), ("日本", "日本")],
        "tv" => vec![("全部", "tv"), ("国产", "tv_domestic"), ("欧美", "tv_american"), ("日本", "tv_japanese"), ("韩国", "tv_korean"), ("动漫", "tv_animation"), ("纪录片", "tv_documentary")],
        _ => vec![("全部", "show"), ("国内", "show_domestic"), ("国外", "show_foreign")],
    }
}

fn extra_options(field: &str, filters: &Filters) -> Vec<(String, String)> {
    let options = match field {
        "sort" => vec![("综合排序", "T"), ("近期热度", "U"), (if filters.kind == "tv" || filters.kind == "show" { "首播时间" } else { "首映时间" }, "R"), ("高分优先", "S")],
        "platform" => vec![("全部", "all"), ("腾讯视频", "tencent"), ("爱奇艺", "iqiyi"), ("优酷", "youku"), ("湖南卫视", "hunan_tv"), ("Netflix", "netflix"), ("HBO", "hbo"), ("BBC", "bbc"), ("NHK", "nhk"), ("CBS", "cbs"), ("NBC", "nbc"), ("tvN", "tvn")],
        "region" => {
            let movie = filters.kind == "movie" || filters.category == "剧场版";
            let mut items = vec![("全部", "all"), ("华语", "chinese"), ("欧美", "western")];
            if !movie { items.push(("国外", "foreign")); }
            items.extend(vec![("韩国", "korean"), ("日本", "japanese"), ("中国大陆", "mainland_china"), ("美国", "usa"), ("中国香港", "hong_kong"), ("中国台湾", "taiwan"), ("英国", "uk"), ("法国", "france"), ("德国", "germany"), ("意大利", "italy"), ("西班牙", "spain"), ("印度", "india"), ("泰国", "thailand"), ("俄罗斯", "russia"), ("加拿大", "canada"), ("澳大利亚", "australia"), ("爱尔兰", "ireland"), ("瑞典", "sweden"), ("巴西", "brazil"), ("丹麦", "denmark")]);
            items
        }
        _ => Vec::new(),
    };
    if field != "year" { return options.into_iter().map(|(label, value)| (label.into(), value.into())).collect(); }
    // Gregorian year from Unix days, avoiding a new date/time dependency.
    let days = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).unwrap_or_default().as_secs() / 86400;
    let z = days as i64 + 719468;
    let era = z / 146097;
    let doe = z - era * 146097;
    let yoe = (doe - doe / 1460 + doe / 36524 - doe / 146096) / 365;
    let mut year = yoe + era * 400;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    if mp >= 10 { year += 1; }
    let decade = year / 10 * 10;
    let mut result = vec![("全部".into(), "all".into()), (format!("{decade}年代"), format!("{decade}s"))];
    for value in (decade..=year).rev() { result.push((value.to_string(), value.to_string())); }
    for value in (196..decade / 10).rev().map(|value| value * 10) { result.push((format!("{value}年代"), format!("{value}s"))); }
    result.push(("更早".into(), "earlier".into()));
    result
}

fn extra_filter(c: Controller, field: &'static str, label: &'static str, scale: f32) -> impl IntoElement {
    let filters = c.filters.get();
    let selected = match field { "region" => filters.region.clone(), "year" => filters.year.clone(), "platform" => filters.platform.clone(), _ => filters.sort.clone() };
    view().child(text(label).text_size(px(13.0 * scale)).text_color(move || theme().muted_foreground))
        .child(scroll().horizontal().h(px(44.0 * scale)).child(view().flex_row().gap_2().children(
            extra_options(field, &filters).into_iter().map(move |(label, value)| {
                let c = c.clone(); let active = selected == value;
                view().px_3().py_2().rounded(px(16.0 * scale))
                    .bg(move || if active { BRAND } else { theme().muted })
                    .on_press(move || c.choose_extra(field, value.clone()))
                    .child(text(label).text_size(px(14.0 * scale)))
            })
        )))
}

fn pills(options: Vec<OptionItem>, selected: String, scale: f32,
    choose: impl Fn(String) + Clone + 'static) -> impl IntoElement {
    scroll().horizontal().h(px(44.0 * scale)).child(view().flex_row().gap(px(8.0 * scale))
        .px(px(16.0 * scale)).children(options.into_iter().map(move |(label, value)| {
            let choose = choose.clone(); let active = selected == value;
            view().px(px(12.0 * scale)).py(px(8.0 * scale)).rounded(px(16.0 * scale))
                .bg(move || if active { BRAND } else { theme().muted })
                .on_press(move || choose(value.into()))
                .child(text(label).text_size(px(14.0 * scale))
                    .text_color(move || if active { rgb(0xffffff).into() } else { theme().foreground }))
        })))
}

pub fn page(controller: Controller, open: impl Fn(Movie) + Clone + 'static,
    show: impl Fn(Movie) + Clone + 'static,
    back: impl Fn() + Clone + 'static, port: u16, site: String, scale: f32) -> impl IntoElement {
    let c = controller.clone();
    let refresh = controller.clone();
    view().flex_1().gap_2()
        .child(view().flex_row().items_center().justify_between().px_4()
            .child(plain_button("返回", scale, back))
            .child(text({ let filters = c.filters.clone(); move || match filters.get().kind.as_str() {
                "tv" => "剧集", "show" => "综艺", "anime" => "动漫", _ => "电影" } }).text_size(px(18.0 * scale)))
            .child(plain_button("刷新", scale, move || refresh.reload())))
        // Only this subtree remounts on filter reset. Native content_offset is
        // initial-only; a revision key resets it without remounting on append.
        .child(each({ let c = c.clone(); move || vec![c.revision.get()] }, |revision: &u64| *revision, move |_, _| {
            let filters = c.filters.get();
            let category = c.clone(); let type_value = c.clone(); let weekday = c.clone();
            let scrolled = c.clone(); let rows = c.items.clone(); let row_site = site.clone();
            let open = open.clone(); let show = show.clone(); let footer = c.clone();
            let timeline = c.schedule.clone();
            let schedule_mode = filters.schedule();
            let day = WEEKDAYS.iter().position(|weekday| *weekday == filters.weekday.as_str()).unwrap_or(0);
            let width = poster_width(mobile_width() - 2.0 * CONTENT_GUTTER);
            let revision = c.revision.get_untracked();
            let initial_offset = c.offset.get_untracked();
            let restoring = std::cell::Cell::new(initial_offset > 0.5);
            let requested_extent = std::cell::Cell::new(None::<f32>);
            let mounted = std::rc::Rc::new(std::cell::Cell::new(true));
            nsh_core::element::reactive::cleanup({
                let mounted = mounted.clone();
                move || mounted.set(false)
            });
            scroll().flex_1().content_offset(point(px(0.0), px(initial_offset)))
                .event_throttle(100.0)
                .on_scroll(move |event: &ScrollEvent| {
                    if !mounted.get() || scrolled.page.get_untracked() != "browse"
                        || scrolled.revision.get_untracked() != revision { return; }

                    let y = event.offset.y.0;
                    if !y.is_finite() { return; }
                    let (content, viewport) = (event.content_size.height.0, event.size.height.0);
                    let measured = content.is_finite() && viewport.is_finite() && content > 0.0 && viewport > 0.0;
                    let offset = if measured { y.clamp(0.0, (content - viewport).max(0.0)) }
                        else { y.max(0.0) };
                    if restoring.get() {
                        // Some hosts report zero before applying the restored offset.
                        if offset > 0.5 {
                            restoring.set(false);
                            scrolled.offset.set(offset);
                        }
                        return;
                    }

                    let previous = scrolled.offset.get_untracked();
                    scrolled.offset.set(offset);
                    if !measured || content <= viewport { return; }
                    if content - viewport - offset > PREFETCH_DISTANCE {
                        requested_extent.set(None);
                    } else if offset > previous + 0.5
                        && requested_extent.get().is_none_or(|last| (last - content).abs() > 1.0)
                        && scrolled.more.get_untracked() && !scrolled.loading.get_untracked()
                        && !scrolled.appending.get_untracked() && scrolled.append_error.get_untracked().is_empty()
                    {
                        requested_extent.set(Some(content));
                        scrolled.load(true);
                    }
                })
                .child(
                    view().gap_2().px(px(CONTENT_GUTTER)).pb_8()
                .child(pills(primary(&filters.kind), filters.category.clone(), scale, move |value| category.choose(Some(value), None, None)))
                .child(pills(secondary(&filters), filters.type_value.clone(), scale, move |value| type_value.choose(None, Some(value), None)))
                .child(when({ let f = filters.clone(); move || f.weekly() }, move || {
                    let c = weekday.clone();
                    pills(vec![("周一", "Mon"), ("周二", "Tue"), ("周三", "Wed"), ("周四", "Thu"), ("周五", "Fri"), ("周六", "Sat"), ("周日", "Sun")], c.filters.get().weekday, scale,
                        move |value| c.choose(None, None, Some(value)))
                }))
                .child(when({ let f = filters.clone(); move || f.category == "全部" || (f.kind == "anime" && !f.weekly()) }, {
                    let c = c.clone();
                    move || {
                        let f = c.filters.get();
                        let platform = f.kind == "tv" || f.kind == "show" || (f.kind == "anime" && f.category == "番剧");
                        view().gap_1()
                            .child(extra_filter(c.clone(), "region", "地区", scale))
                            .child(extra_filter(c.clone(), "year", "年代", scale))
                            .child(when(move || platform, { let c = c.clone(); move || extra_filter(c.clone(), "platform", "平台", scale) }))
                            .child(extra_filter(c.clone(), "sort", "排序", scale))
                    }
                }))
                        .child(when(move || schedule_mode && timeline.get().is_some(), {
                            let site = row_site.clone();
                            let open = open.clone();
                            let show = show.clone();
                            move || schedule_view(timeline, day, port, site.clone(), scale, open.clone(), show.clone())
                        }))
                        .child(each(move || rows.get().chunks(3).map(|row| row.to_vec()).collect::<Vec<_>>(),
                            |row: &Vec<Movie>| row.first().map(|item| item.id.clone()).unwrap_or_default(), {
                                let open = open.clone();
                                let show = show.clone();
                                move |row: ReadSignal<Vec<Movie>>, _| view().flex_row().gap(px(POSTER_GAP)).child(each(
                                    move || row.get(), |item: &Movie| item.id.clone(), {
                                        let open = open.clone(); let show = show.clone(); let site = row_site.clone();
                                        move |item: ReadSignal<Movie>, _| card(item.get(), port, scale, width, site.clone(), open.clone(), show.clone())
                                    }))
                            }))
                        .child(status(footer, scale)))
        }))
}

fn schedule_view(
    schedule: Signal<Option<Vec<ScheduleDay>>>, weekday: usize, port: u16, site: String, scale: f32,
    open: impl Fn(Movie) + Clone + 'static, show: impl Fn(Movie) + Clone + 'static,
) -> impl IntoElement {
    let day = schedule.get().and_then(|days| days.get(weekday).cloned());
    let heading = day.as_ref().map(|day| {
        let count = day.slots.iter().map(|(_, items)| items.len()).sum::<usize>() + day.unknown.len();
        if count == 0 { format!("{}暂无放送安排", day.label) }
        else { format!("{} · 北京时间 · 共 {count} 部", day.label) }
    }).unwrap_or_default();
    let slots = day.as_ref().map(|day| day.slots.clone()).unwrap_or_default();
    let unknown = day.map(|day| day.unknown).unwrap_or_default();
    let has_slots = !slots.is_empty();
    let unknown_count = unknown.len();
    let unknown_width = ((mobile_width() - 2.0 * CONTENT_GUTTER - POSTER_GAP) / 2.0).clamp(1.0, 128.0);
    let timeline_site = site.clone();
    let timeline_open = open.clone();
    let timeline_show = show.clone();
    view().gap_3().child(text(heading).text_size(px(16.0)))
        .child(when(move || has_slots, move || {
            let site = timeline_site.clone();
            let open = timeline_open.clone();
            let show = timeline_show.clone();
            let slots = slots.clone();
            view().relative()
                .child(view().absolute().left(px(60.0)).top_0().bottom_0().w(px(1.0)).bg(move || theme().border))
                .child(view().gap_3().child(each(move || slots.clone(), |slot: &(String, Vec<Movie>)| slot.0.clone(),
                    move |slot: ReadSignal<(String, Vec<Movie>)>, _| {
                        let site = site.clone();
                        let open = open.clone();
                        let show = show.clone();
                        view().flex_row()
                            .child(text(move || slot.get().0).w(px(52.0)).text_size(px(13.0)))
                            .child(view().w(px(16.0)).items_center().pt_1()
                                .child(view().w(px(8.0)).h(px(8.0)).rounded(px(4.0)).bg(BRAND)))
                            .child(scroll().horizontal().flex_1().min_w(px(0.0))
                                .child(view().flex_row().gap_2().child(each(move || slot.get().1,
                                    |movie: &Movie| movie.id.clone(), move |item: ReadSignal<Movie>, _| {
                                        view().flex_shrink_0().child(card(item.get(), port, scale, 128.0,
                                            site.clone(), open.clone(), show.clone()))
                                    }))))
                    })))
        }))
        .child(when(move || unknown_count > 0, move || {
            let site = site.clone();
            let open = open.clone();
            let show = show.clone();
            let unknown = unknown.clone();
            view().pt_3().gap_2().border_t(px(1.0)).border_color(move || theme().border)
                .child(text(format!("未知时间 · 共 {unknown_count} 部")).text_size(px(14.0)))
                .child(view().grid().grid_cols(2u16).gap(px(POSTER_GAP))
                    .child(each(move || unknown.clone(), |movie: &Movie| movie.id.clone(),
                        move |item: ReadSignal<Movie>, _| card(item.get(), port, scale, unknown_width,
                            site.clone(), open.clone(), show.clone()))))
        }))
}

fn status(c: Controller, scale: f32) -> impl IntoElement {
    let retry = c.clone(); let more = c.clone();
    view().items_center().gap_2().py(px(16.0 * scale))
        .child(text({ let c = c.clone(); move || {
            if c.loading.get() { "加载中…".into() }
            else if c.appending.get() { "正在加载更多…".into() }
            else if !c.error.get().is_empty() { c.error.get() }
            else if !c.append_error.get().is_empty() { format!("追加加载失败：{}", c.append_error.get()) }
            else if c.filters.get().schedule() { String::new() }
            else if c.items.get().is_empty() { "暂无内容，换个分类试试".into() }
            else if !c.more.get() { "已全部加载".into() } else { String::new() }
        }}).text_color(move || theme().muted_foreground).text_size(px(14.0 * scale)))
        .child(when({ let c = c.clone(); move || !c.error.get().is_empty() || !c.append_error.get().is_empty() }, move || {
            let c = retry.clone(); view().p_3().on_press(move || c.load(!c.append_error.get().is_empty())).child(text("重试"))
        }))
        .child(when(move || c.more.get() && !c.loading.get() && !c.appending.get() && c.append_error.get().is_empty(), move || {
            let c = more.clone(); view().p_3().rounded(px(8.0)).bg(BRAND)
                .on_press(move || c.load(true)).child(text("加载更多").text_color(rgb(0xffffff)))
        }))
}
