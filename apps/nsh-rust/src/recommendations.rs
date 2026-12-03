use super::*;

#[derive(Clone, Default, PartialEq)]
struct Catalog {
    sources: Vec<(String, String)>,
    source: String,
    items: Vec<search::SearchItem>,
    page: usize,
    more: bool,
    busy: bool,
    error: String,
}

#[derive(Clone)]
pub struct Controller {
    server: Signal<String>,
    token: Signal<String>,
    catalog: Signal<Catalog>,
    request: Signal<u64>,
}

impl Controller {
    pub fn new(server: Signal<String>, token: Signal<String>) -> Self {
        Self {
            server,
            token,
            catalog: signal(Catalog::default()),
            request: signal(0),
        }
    }

    pub fn clear(&self) {
        self.request.set(self.request.get_untracked() + 1);
        self.catalog.set(Catalog::default());
    }

    pub fn open(&self) {
        self.clear();
        let controller = self.clone();
        self.request(
            "/api/advanced-recommendation/sources".into(),
            move |state, value| {
                state.sources = value["sources"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .filter_map(|source| {
                        Some((
                            source["key"].as_str()?.to_owned(),
                            source["name"].as_str()?.to_owned(),
                        ))
                    })
                    .collect();
                let source = state.sources.first().map(|item| item.0.clone());
                if let Some(source) = source {
                    controller.catalog.set(state.clone());
                    controller.load(source, 1);
                }
            },
        );
    }

    fn load(&self, source: String, page: usize) {
        let mut state = self.catalog.get_untracked();
        if state.source != source {
            state.source = source.clone();
            state.items.clear();
            state.page = 0;
            state.more = false;
            self.catalog.set(state);
        }
        let path = format!(
            "/api/advanced-recommendation/videos?source={}&page={page}",
            search::encode_component(&source)
        );
        self.request(path, move |state, value| {
            if page == 1 {
                state.items.clear();
            }
            let mut keys: std::collections::HashSet<_> = state
                .items
                .iter()
                .map(|item| (item.source.clone(), item.id.clone()))
                .collect();
            state.items.extend(
                value["results"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .filter_map(search::parse_item)
                    .filter(|item| {
                        !item.id.is_empty()
                            && !item.source.is_empty()
                            && keys.insert((item.source.clone(), item.id.clone()))
                    }),
            );
            state.page = page;
            state.more = value["pageCount"].as_u64().unwrap_or(1) > page as u64;
        });
    }

    fn request(&self, path: String, apply: impl FnOnce(&mut Catalog, serde_json::Value) + 'static) {
        let id = self.request.get_untracked() + 1;
        self.request.set(id);
        let mut state = self.catalog.get_untracked();
        state.busy = true;
        state.error.clear();
        self.catalog.set(state);
        let site = self.server.get_untracked();
        let token = self.token.get_untracked();
        let task = self.clone();
        let timeout = self.clone();
        bg_bounded(
            async move {
                let result = api(&site, &token, &path, "GET", None, true).await;
                if task.request.get_untracked() != id {
                    return;
                }
                let mut state = task.catalog.get_untracked();
                state.busy = false;
                match result {
                    Ok((200, body, _)) => match serde_json::from_str(&body) {
                        Ok(value) => {
                            apply(&mut state, value);
                            if task.request.get_untracked() != id {
                                return;
                            }
                        }
                        Err(_) => state.error = "站点返回的数据无法读取".into(),
                    },
                    Ok((status, _, _)) => state.error = format!("站点返回 {status}"),
                    Err(ApiError::AuthExpired) => state.error = "登录已过期".into(),
                    Err(ApiError::Network(message)) => state.error = message,
                }
                task.catalog.set(state);
            },
            move || {
                if timeout.request.get_untracked() == id {
                    let mut state = timeout.catalog.get_untracked();
                    state.busy = false;
                    state.error = "推荐加载超时".into();
                    timeout.catalog.set(state);
                }
            },
        );
    }
}

pub fn page(
    controller: Controller,
    open: impl Fn(search::SearchItem) + Clone + 'static,
    back: impl Fn() + 'static,
    site: String,
    port: u16,
    scale: f32,
) -> impl IntoElement {
    let sources = controller.catalog.clone();
    let choice = controller.clone();
    let rows = controller.catalog.clone();
    let status = controller.catalog.clone();
    let footer = controller.catalog.clone();
    let retry = controller.clone();
    view()
        .flex_1()
        .gap_2()
        .p_3()
        .child(
            view()
                .flex_row()
                .items_center()
                .gap_2()
                .child(plain_button("返回", scale, back))
                .child(text("高级推荐").text_size(px(18.0 * scale))),
        )
        .child(
            scroll()
                .max_h(px(100.0))
                .child(view().flex_col().child(each(
                    move || sources.get().sources,
                    |source: &(String, String)| source.0.clone(),
                    move |source: ReadSignal<(String, String)>, _| {
                        let choice = choice.clone();
                        view()
                            .p_2()
                            .on_press({
                                let source = source.clone();
                                move || choice.load(source.get().0, 1)
                            })
                            .child(text(move || source.get().1).text_size(px(14.0 * scale)))
                    },
                ))),
        )
        .child(
            scroll().flex_1().child(
                view()
                    .gap_2()
                    .child(each(
                        move || {
                            rows.get()
                                .items
                                .chunks(3)
                                .map(|row| row.to_vec())
                                .collect::<Vec<_>>()
                        },
                        |row: &Vec<search::SearchItem>| (row[0].source.clone(), row[0].id.clone()),
                        move |row: ReadSignal<Vec<search::SearchItem>>, _| {
                            let site = site.clone();
                            let open = open.clone();
                            view().flex_row().gap_2().child(each(
                                move || row.get(),
                                |item: &search::SearchItem| (item.source.clone(), item.id.clone()),
                                move |item: ReadSignal<search::SearchItem>, _| {
                                    let model = item.get();
                                    let movie = Movie {
                                        title: model.title.clone(),
                                        year: model.year.clone(),
                                        poster: model.poster.clone(),
                                        ..Default::default()
                                    };
                                    let activate = {
                                        let open = open.clone();
                                        move |_| open(item.get())
                                    };
                                    card(movie, port, scale, 96.0 * scale, site.clone(), activate.clone(), activate)
                                },
                            ))
                        },
                    ))
                    .child(text(move || {
                        let state = status.get();
                        if state.busy {
                            "正在加载…".into()
                        } else if !state.error.is_empty() {
                            state.error
                        } else if state.sources.is_empty() {
                            "暂无可用的视频源脚本".into()
                        } else if state.items.is_empty() {
                            "暂无推荐内容".into()
                        } else {
                            String::new()
                        }
                    }))
                    .child(when(
                        move || {
                            let state = footer.get();
                            !state.busy && (state.more || !state.error.is_empty())
                        },
                        move || {
                            let state = retry.catalog.get();
                            let next = state.page + 1;
                            let label = if state.error.is_empty() {
                                "加载更多"
                            } else {
                                "重试"
                            };
                            let retry = retry.clone();
                            plain_button(label, scale, move || {
                                if state.source.is_empty() {
                                    retry.open();
                                } else {
                                    retry.load(state.source.clone(), next);
                                }
                            })
                        },
                    )),
            ),
        )
}
