//! Browse short dramas or an individual source through the corresponding site APIs.
//!
//! Nothing here invents data: sources, categories and pages all come from the
//! same three endpoints the web `/duanju` page uses, and a card without a
//! source or id refuses to open instead of showing an empty detail page.
use super::*;
use nsh_core::element::{ScrollEvent, Scrollable};
use nsh_core::geometry::point;

#[derive(Clone, PartialEq, Default)]
pub(crate) struct Source {
    key: String,
    name: String,
    type_id: String,
}

#[derive(Clone, PartialEq, Default)]
pub(crate) struct Category {
    id: String,
    name: String,
    pid: String,
}

#[derive(Clone)]
pub struct Controller {
    pub sources: Signal<Vec<Source>>,
    pub source: Signal<String>,
    pub categories: Signal<Vec<Category>>,
    pub parent: Signal<String>,
    pub category: Signal<String>,
    pub items: Signal<Vec<Movie>>,
    pub loading: Signal<bool>,
    pub appending: Signal<bool>,
    pub error: Signal<String>,
    pub append_error: Signal<String>,
    /// Refused card press, shown next to the list instead of opening a blank page.
    pub open_error: Signal<String>,
    pub page_no: Signal<usize>,
    pub page_count: Signal<usize>,
    pub more: Signal<bool>,
    pub offset: Signal<f32>,
    initialized: Signal<bool>,
    site: Signal<String>,
    server: Signal<String>,
    token: Signal<String>,
    page: Signal<&'static str>,
    namespace: &'static str,
    query: Signal<String>,
    draft: Signal<String>,
    generation: Signal<u64>,
}

impl Controller {
    fn endpoint(&self, path: &str) -> String {
        let api = if self.namespace == "special-source" { "source-search" } else { self.namespace };
        let base = format!("/api/{api}/{path}");
        if self.namespace != "special-source" { return base; }
        let separator = if path.contains('?') { '&' } else { '?' };
        format!("{base}{separator}special=1")
    }
    pub fn new(server: Signal<String>, token: Signal<String>, page: Signal<&'static str>, namespace: &'static str) -> Self {
        Self { sources: signal(Vec::new()), source: signal(String::new()),
            categories: signal(Vec::new()), parent: signal(String::new()),
            category: signal(String::new()), items: signal(Vec::new()),
            loading: signal(false), appending: signal(false),
            error: signal(String::new()), append_error: signal(String::new()),
            open_error: signal(String::new()), page_no: signal(0), page_count: signal(0),
            more: signal(false), offset: signal(0.0), initialized: signal(false),
            site: signal(String::new()), server, token, page, namespace,
            query: signal(String::new()), draft: signal(String::new()), generation: signal(0) }
    }

    pub fn clear(&self) {
        self.invalidate();
        self.initialized.set(false);
        self.sources.set(Vec::new());
        self.categories.set(Vec::new());
        self.items.set(Vec::new());
    }

    pub fn open(&self) {
        self.page.set(self.namespace);
        if self.initialized.get() && self.site.get() == self.server.get() { return; }
        self.initialized.set(true);
        self.site.set(self.server.get());
        self.invalidate();
        self.query.set(String::new());
        self.draft.set(String::new());
        self.sources.set(Vec::new());
        self.source.set(String::new());
        self.categories.set(Vec::new());
        self.parent.set(String::new());
        self.category.set(String::new());
        self.items.set(Vec::new());
        self.error.set(String::new());
        self.append_error.set(String::new());
        self.open_error.set(String::new());
        self.page_no.set(0);
        self.page_count.set(0);
        self.more.set(false);
        self.offset.set(0.0);
        self.load_sources();
    }

    pub fn reload(&self) {
        self.error.set(String::new());
        self.append_error.set(String::new());
        self.open_error.set(String::new());
        if self.sources.get().is_empty() { self.load_sources(); return; }
        if self.query.get().is_empty() && self.category.get().is_empty() { self.load_categories(); return; }
        self.offset.set(0.0);
        self.load_videos(false);
    }

    fn invalidate(&self) -> u64 {
        let id = self.generation.get_untracked() + 1;
        self.generation.set(id);
        self.loading.set(false);
        self.appending.set(false);
        id
    }

    fn submit_search(&self, search: bool) {
        let query = if search { self.draft.get_untracked().trim().to_owned() } else { String::new() };
        if search && query.is_empty() {
            return;
        }
        self.query.set(query);
        self.offset.set(0.0);
        self.load_videos(false);
    }

    pub fn load_sources(&self) {
        if self.loading.get() { return; }
        let generation = self.invalidate();
        self.loading.set(true);
        self.error.set(String::new());
        self.items.set(Vec::new());
        self.more.set(false);
        let this = self.clone();
        let server = self.server.get();
        let token = self.token.get();
        let timeout = self.clone();
        let path = self.endpoint("sources");
        bg_bounded(async move {
            let response = api(&server, &token, &path, "GET", None, true).await;
            if this.generation.get() != generation || this.server.get() != server || this.token.get().is_empty() { return; }
            this.loading.set(false);
            let result = match response {
                Ok((200, body, _)) => decode_sources(&body),
                Ok((status, _, _)) => Err(format!("片源加载失败 HTTP {status}")),
                Err(ApiError::Network(message)) => Err(message),
                Err(ApiError::AuthExpired) => Err("登录已过期，请重新登录".to_owned()),
            };
            match result {
                Ok(list) if list.is_empty() => {
                    this.source.set(String::new());
                    this.error.set("没有可用片源".to_owned());
                }
                Ok(list) => {
                    let first = list[0].key.clone();
                    this.sources.set(list);
                    this.source.set(first);
                    this.load_categories();
                }
                Err(message) => this.error.set(message),
            }
        }, move || {
            if timeout.generation.get() != generation { return; }
            timeout.loading.set(false);
            timeout.error.set(TIMEOUT_ERROR.to_owned());
        });
    }

    pub fn choose_source(&self, key: String) {
        if key.is_empty() || key == self.source.get() { return; }
        self.source.set(key);
        self.query.set(String::new());
        self.draft.set(String::new());
        self.parent.set(String::new());
        self.category.set(String::new());
        self.categories.set(Vec::new());
        self.items.set(Vec::new());
        self.open_error.set(String::new());
        self.offset.set(0.0);
        self.load_categories();
    }

    pub fn load_categories(&self) {
        let source = self.source.get();
        if source.is_empty() { return; }
        let generation = self.invalidate();
        self.loading.set(true);
        self.error.set(String::new());
        self.items.set(Vec::new());
        self.more.set(false);
        let this = self.clone();
        let server = self.server.get();
        let token = self.token.get();
        let path = self.endpoint(&format!("categories?source={}", urlencoding::encode(&source)));
        let timeout = self.clone();

        bg_bounded(async move {
            let response = api(&server, &token, &path, "GET", None, true).await;
            if this.generation.get() != generation || this.server.get() != server || this.token.get().is_empty() { return; }
            this.loading.set(false);
            let result = match response {
                Ok((200, body, _)) => decode_categories(&body),
                Ok((status, _, _)) => Err(format!("分类加载失败 HTTP {status}")),
                Err(ApiError::Network(message)) => Err(message),
                Err(ApiError::AuthExpired) => Err("登录已过期，请重新登录".to_owned()),
            };
            match result {
                Ok(list) if list.is_empty() => {
                    this.categories.set(Vec::new());
                    this.parent.set(String::new());
                    this.category.set(String::new());
                    this.error.set("该采集源没有可用分类".to_owned());
                }
                Ok(list) => {
                    let preferred = this.sources.get().iter()
                        .find(|item| item.key == source).map(|item| item.type_id.clone())
                        .unwrap_or_default();
                    let (parent, category) = default_selection(&list, &preferred);
                    this.categories.set(list);
                    this.parent.set(parent);
                    this.category.set(category);
                    this.load_videos(false);
                }
                Err(message) => {
                    this.categories.set(Vec::new());
                    this.error.set(message);
                }
            }
        }, move || {
            if timeout.generation.get() != generation { return; }
            timeout.loading.set(false);
            timeout.error.set(TIMEOUT_ERROR.to_owned());
        });
    }

    pub fn choose_parent(&self, id: String) {
        if id == self.parent.get() { return; }
        let categories = self.categories.get();
        let child = categories.iter().find(|item| item.pid == id).map(|item| item.id.clone())
            .unwrap_or_else(|| id.clone());
        self.query.set(String::new());
        self.parent.set(id);
        self.category.set(child);
        self.offset.set(0.0);
        self.open_error.set(String::new());
        self.load_videos(false);
    }

    pub fn choose_category(&self, id: String) {
        if id.is_empty() || id == self.category.get() { return; }
        self.query.set(String::new());
        self.category.set(id);
        self.offset.set(0.0);
        self.open_error.set(String::new());
        self.load_videos(false);
    }

    pub fn load_videos(&self, append: bool) {
        if append && (self.loading.get() || self.appending.get() || !self.more.get()) { return; }
        let source = self.source.get();
        let category = self.category.get();
        let query = self.query.get();
        if source.is_empty() || (category.is_empty() && query.is_empty()) { return; }
        let generation = self.invalidate();
        if append {
            self.appending.set(true);
            self.append_error.set(String::new());
        } else {
            self.loading.set(true);
            self.error.set(String::new());
            self.append_error.set(String::new());
            self.page_no.set(0);
            self.more.set(false);
            self.items.set(Vec::new());
        }
        let page_no = if append { self.page_no.get() + 1 } else { 1 };
        let this = self.clone();
        let server = self.server.get();
        let token = self.token.get();
        let source = urlencoding::encode(&source);
        let path = if query.is_empty() {
            self.endpoint(&format!("videos?source={source}&categoryId={}&page={page_no}",
                urlencoding::encode(&category)))
        } else {
            self.endpoint(&format!("search?source={source}&keyword={}&page={page_no}",
                urlencoding::encode(&query)))
        };
        let timeout = self.clone();
        bg_bounded(async move {
            let response = api(&server, &token, &path, "GET", None, true).await;
            if this.generation.get() != generation || this.server.get() != server || this.token.get().is_empty() { return; }
            this.loading.set(false);
            this.appending.set(false);
            let result = match response {
                Ok((200, body, _)) => decode_videos(&body),
                Ok((status, _, _)) => Err(format!("列表加载失败 HTTP {status}")),
                Err(ApiError::Network(message)) => Err(message),
                Err(ApiError::AuthExpired) => Err("登录已过期，请重新登录".to_owned()),
            };
            match result {
                Ok((page_items, page, page_count)) => {
                    let mut items = if append { this.items.get() } else { Vec::new() };
                    for item in page_items {
                        if !items.iter().any(|old| old.id == item.id) { items.push(item); }
                    }
                    this.page_no.set(page);
                    this.page_count.set(page_count);
                    this.more.set(page < page_count);
                    this.items.set(items);
                }
                Err(message) => {
                    if append { this.append_error.set(message); } else { this.error.set(message); }
                }
            }
        }, move || {
            if timeout.generation.get() != generation { return; }
            timeout.loading.set(false);
            timeout.appending.set(false);
            if page_no > 1 { timeout.append_error.set(TIMEOUT_ERROR.to_owned()); }
            else { timeout.error.set(TIMEOUT_ERROR.to_owned()); }
        });
    }
}

fn decode_sources(body: &str) -> Result<Vec<Source>, String> {
    let value: serde_json::Value = serde_json::from_str(body).map_err(|_| "短剧片源响应不是有效 JSON".to_owned())?;
    if value.get("code").is_some() && value["code"].as_u64() != Some(200) {
        return Err(value["message"].as_str().unwrap_or("短剧片源接口返回错误").to_owned());
    }
    let list = value["sources"].as_array().or_else(|| value["data"].as_array()).ok_or("短剧片源响应缺少 data")?;
    Ok(list.iter().filter_map(|item| {
        let key = item["key"].as_str().filter(|value| !value.is_empty())?;
        Some(Source {
            key: key.to_owned(),
            name: item["name"].as_str().unwrap_or(key).to_owned(),
            type_id: item["typeId"].as_str().unwrap_or_default().to_owned(),
        })
    }).collect())
}

fn decode_categories(body: &str) -> Result<Vec<Category>, String> {
    let value: serde_json::Value = serde_json::from_str(body).map_err(|_| "短剧分类响应不是有效 JSON".to_owned())?;
    if value.get("code").is_some() && value["code"].as_u64() != Some(200) {
        return Err(value["message"].as_str().unwrap_or("短剧分类接口返回错误").to_owned());
    }
    let list = value["categories"].as_array().or_else(|| value["data"].as_array()).ok_or("短剧分类响应缺少 data")?;
    Ok(list.iter().filter_map(|item| {
        let id = item["id"].as_str().filter(|value| !value.is_empty())?;
        Some(Category {
            id: id.to_owned(),
            name: item["name"].as_str().unwrap_or(id).to_owned(),
            pid: item["pid"].as_str().unwrap_or("0").to_owned(),
        })
    }).collect())
}

fn decode_videos(body: &str) -> Result<(Vec<Movie>, usize, usize), String> {
    let value: serde_json::Value = serde_json::from_str(body).map_err(|_| "短剧列表响应不是有效 JSON".to_owned())?;
    if value.get("code").is_some() && value["code"].as_u64() != Some(200) {
        return Err(value["message"].as_str().unwrap_or("短剧列表接口返回错误").to_owned());
    }
    let list = value["results"].as_array().or_else(|| value["data"].as_array()).ok_or("短剧列表响应缺少 data")?;
    // Only the fields the shared card needs; the rest stays with the detail page.
    let items = list.iter().filter_map(|item| {
        let item = search::parse_item(item)?;
        if item.id.is_empty() { return None; }
        Some(Movie {
            id: item.id,
            title: item.title,
            poster: item.poster,
            year: item.year,
            ..Movie::default()
        })
    }).collect::<Vec<_>>();
    let page = value["page"].as_u64().unwrap_or(1) as usize;
    let page_count = value["pageCount"].as_u64().unwrap_or(page as u64) as usize;
    Ok((items, page.max(1), page_count.max(page.max(1))))
}

/// Mirrors the web default: the source's own short-drama type when present,
/// otherwise the first parent (and its first child when it has one).
fn default_selection(list: &[Category], preferred: &str) -> (String, String) {
    let parents = list.iter().filter(|item| item.pid == "0" || item.pid.is_empty()).collect::<Vec<_>>();
    let has = |id: &str| list.iter().any(|item| item.id == id);
    if !preferred.is_empty() && has(preferred) {
        let item = list.iter().find(|item| item.id == preferred).cloned().unwrap_or_default();
        let parent = if item.pid == "0" || item.pid.is_empty() { String::new() } else { item.pid.clone() };
        let children = list.iter().filter(|child| child.pid == item.id).collect::<Vec<_>>();
        if parent.is_empty() && children.is_empty() { return (String::new(), item.id); }
        if parent.is_empty() {
            return (item.id.clone(), children[0].id.clone());
        }
        return (parent, if has(&item.pid) { item.id } else { item.pid });
    }
    if parents.is_empty() {
        return list.first().map(|item| (String::new(), item.id.clone())).unwrap_or_default();
    }
    let parent = parents[0].id.clone();
    let child = list.iter().find(|item| item.pid == parent).map(|item| item.id.clone())
        .unwrap_or_else(|| parent.clone());
    (parent, child)
}

fn pills(scale: f32, options: Vec<(String, String)>, selected: String,
    choose: impl Fn(String) + Clone + 'static) -> impl IntoElement {
    scroll().horizontal().h(px(44.0 * scale)).child(view().flex_row().gap(px(8.0 * scale)).children(
        options.into_iter().map(move |(label, value)| {
            let choose = choose.clone();
            let active = selected == value;
            view().px(px(12.0 * scale)).py(px(8.0 * scale)).rounded(px(16.0 * scale))
                .bg(move || if active { BRAND } else { theme().muted })
                .on_press(move || choose(value.clone()))
                .child(text(label).text_size(px(14.0 * scale))
                    .text_color(move || if active { rgb(0xffffff).into() } else { theme().foreground }))
        })))
}

pub fn page(controller: Controller, open: impl Fn(Movie, String, String) + Clone + 'static,
    back: impl Fn() + Clone + 'static, port: u16, site: String, scale: f32) -> impl IntoElement {
    let header = controller.clone();
    let refresh = controller.clone();
    let banner = controller.clone();
    let banner_text = controller.clone();
    let list_c = controller.clone();
    let searchable = controller.namespace != "duanju";
    let title = match controller.namespace {
        "special-source" => "特殊片源",
        "source-search" => "独立片源",
        _ => "短剧",
    };
    let search = controller.clone();
    let browse = controller.clone();
    view().flex_1().gap_2()
        .child(view().flex_row().items_center().justify_between().px_4()
            .child(view().on_press(move || back()).child(text("返回")))
            .child(text(title).text_size(px(18.0 * scale)))
            .child(view().on_press(move || refresh.reload()).child(text("刷新"))))
        .child(when(move || searchable, move || {
            let search = search.clone();
            let browse = browse.clone();
            let draft = search.draft.clone();
            let fill = draft.clone();
            view().flex_row().gap_2().px_4().items_center()
                .child(input().flex_1().placeholder("搜索当前片源")
                    .value(move || fill.get())
                    .on_change(move |value: &str| draft.set(value.to_owned()))
                    .on_submit({
                        let search = search.clone();
                        move |_: &str| search.submit_search(true)
                    }))
                .child(primary_button("搜索", scale, move || search.submit_search(true)))
                .child(plain_button("分类", scale, move || browse.submit_search(false)))
        }))
        .child(when(
            { let c = banner.clone(); move || !c.open_error.get().is_empty() },
            move || text({ let c = banner_text.clone(); move || c.open_error.get() })
                .text_size(px(13.0 * scale)).text_color(move || theme().muted_foreground),
        ))
        .child(each(
            {
                let c = header.clone();
                move || vec![(c.source.get(), c.parent.get(), c.category.get())]
            },
            |key: &(String, String, String)| format!("{}|{}|{}", key.0, key.1, key.2),
            move |_, _| {
                let c = list_c.clone();
                let sources = c.sources.get();
                let categories = c.categories.get();
                let parent_now = c.parent.get();
                let parents = categories.iter()
                    .filter(|item| item.pid == "0" || item.pid.is_empty())
                    .map(|item| (item.name.clone(), item.id.clone())).collect::<Vec<_>>();
                let children = if parent_now.is_empty() { Vec::new() } else {
                    categories.iter().filter(|item| item.pid == parent_now)
                        .map(|item| (item.name.clone(), item.id.clone())).collect::<Vec<_>>()
                };
                let source_list = sources.iter()
                    .map(|item| (item.name.clone(), item.key.clone())).collect::<Vec<_>>();
                let source_selected = c.source.get();
                let parent_selected = parent_now.clone();
                let category_selected = c.category.get();
                let source_count = source_list.len();
                let parent_count = parents.len();
                let child_count = children.len();
                let choose_source = c.clone();
                let choose_parent = c.clone();
                let choose_category = c.clone();
                let footer = c.clone();
                let rows = c.clone();
                let scrolled = c.clone();
                let press = open.clone();
                let guard = c.clone();
                let source_key = c.source.get();
                let source_name = sources.iter().find(|item| item.key == source_key)
                    .map(|item| item.name.clone()).unwrap_or_default();
                let row_site = site.clone();
                view().flex_1().gap_2()
                    .child(when(move || source_count > 1, move || {
                        let controller = choose_source.clone();
                        pills(scale, source_list.clone(), source_selected.clone(),
                            move |value| controller.choose_source(value))
                    }))
                    .child(when(move || parent_count > 1, move || {
                        let controller = choose_parent.clone();
                        pills(scale, parents.clone(), parent_selected.clone(),
                            move |value| controller.choose_parent(value))
                    }))
                    .child(when(move || child_count > 1, move || {
                        let controller = choose_category.clone();
                        pills(scale, children.clone(), category_selected.clone(),
                            move |value| controller.choose_category(value))
                    }))
                    .child(scroll().flex_1()
                        .content_offset(point(px(0.0), px(scrolled.offset.get())))
                        .event_throttle(100.0)
                        .on_scroll(move |event: &ScrollEvent| scrolled.offset.set(event.offset.y.0.max(0.0)))
                        .child(view().gap(px(12.0 * scale)).px(px(16.0 * scale)).pb_8()
                            .child(each(
                                move || rows.items.get().chunks(3).map(|row| row.to_vec()).collect::<Vec<_>>(),
                                |row: &Vec<Movie>| row.first().map(|item| item.id.clone()).unwrap_or_default(),
                                move |row: ReadSignal<Vec<Movie>>, _| {
                                    let press = press.clone();
                                    let guard = guard.clone();
                                    let source = source_key.clone();
                                    let name = source_name.clone();
                                    let row_site = row_site.clone();
                                    view().flex_row().gap(px(8.0 * scale)).child(each(
                                        move || row.get(), |item: &Movie| item.id.clone(),
                                        move |item: ReadSignal<Movie>, _| {
                                            let activate = {
                                                let press = press.clone();
                                                let guard = guard.clone();
                                                let source = source.clone();
                                                let name = name.clone();
                                                move |movie: Movie| {
                                                    // A card without a source or id must never
                                                    // open an empty detail page.
                                                    if source.is_empty() || movie.id.trim().is_empty() {
                                                        guard.open_error.set(
                                                            "这张卡片缺少片源标识，无法打开详情".to_owned());
                                                        return;
                                                    }
                                                    guard.open_error.set(String::new());
                                                    press(movie, source.clone(), name.clone());
                                                }
                                            };
                                            card(item.get(), port, scale, 96.0 * scale, row_site.clone(),
                                                activate.clone(), activate)
                                        },
                                    ))
                                },
                            ))
                            .child(status(footer, scale))))
            },
        ))
}

fn status(c: Controller, scale: f32) -> impl IntoElement {
    let retry = c.clone();
    let more = c.clone();
    view().items_center().gap_2().py(px(16.0 * scale))
        .child(text({ let c = c.clone(); move || {
            if c.loading.get() { "加载中…".into() }
            else if c.appending.get() { "正在加载更多…".into() }
            else if !c.error.get().is_empty() { c.error.get() }
            else if !c.append_error.get().is_empty() { format!("追加加载失败：{}", c.append_error.get()) }
            else if c.items.get().is_empty() { "暂无内容，换个分类试试".into() }
            else if !c.more.get() { "已全部加载".into() } else { String::new() }
        }}).text_color(move || theme().muted_foreground).text_size(px(14.0 * scale)))
        .child(when({ let c = c.clone(); move || !c.error.get().is_empty() || !c.append_error.get().is_empty() }, move || {
            let c = retry.clone();
            view().p_3().on_press(move || {
                if c.sources.get().is_empty() { c.load_sources(); }
                else if c.categories.get().is_empty() && c.query.get().is_empty() { c.load_categories(); }
                else { c.load_videos(c.page_no.get() > 0); }
            }).child(text("重试"))
        }))
        .child(when(move || c.more.get() && !c.loading.get() && !c.appending.get() && c.append_error.get().is_empty(), move || {
            let c = more.clone();
            view().p_3().rounded(px(8.0)).bg(BRAND)
                .on_press(move || c.load_videos(true)).child(text("加载更多").text_color(rgb(0xffffff)))
        }))
}
