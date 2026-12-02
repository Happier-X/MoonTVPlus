use super::*;

#[derive(Clone, Default, PartialEq)]
struct Channel {
    id: String,
    key: String,
    name: String,
    tvg_id: String,
    group: String,
    url: String,
}

#[derive(Clone, Default, PartialEq)]
struct Listing {
    sources: Vec<(String, String)>,
    source: String,
    channels: Vec<Channel>,
    loading: bool,
    error: String,
}

#[derive(Clone)]
pub struct Controller {
    server: Signal<String>,
    token: Signal<String>,
    state: Signal<Listing>,
    generation: Signal<u64>,
    web: bool,
}

impl Controller {
    pub fn new(server: Signal<String>, token: Signal<String>, web: bool) -> Self {
        Self {
            server,
            token,
            state: signal(Listing::default()),
            generation: signal(0),
            web,
        }
    }

    pub fn clear(&self) {
        self.generation.set(self.generation.get_untracked() + 1);
        self.state.set(Listing::default());
    }

    pub fn open(&self) {
        self.clear();
        self.load(String::new());
    }

    fn load(&self, source: String) {
        let generation = self.generation.get_untracked() + 1;
        self.generation.set(generation);
        let mut state = self.state.get_untracked();
        state.source = source.clone();
        state.channels.clear();
        state.loading = true;
        state.error.clear();
        self.state.set(state);
        let site = self.server.get_untracked();
        let token = self.token.get_untracked();
        let task = self.clone();
        let timeout = self.clone();
        let path = if self.web {
            "/api/web-live/sources".to_owned()
        } else if source.is_empty() {
            "/api/live/sources".to_owned()
        } else {
            format!(
                "/api/live/channels?source={}",
                search::encode_component(&source)
            )
        };
        bg_bounded(
            async move {
                let response = api(&site, &token, &path, "GET", None, true).await;
                if generation != task.generation.get_untracked() {
                    return;
                }
                let mut state = task.state.get_untracked();
                state.loading = false;
                match response {
                    Ok((200, body, _)) => {
                        let value =
                            serde_json::from_str::<serde_json::Value>(&body).unwrap_or_default();
                        if task.web {
                            state.channels = value
                                .as_array()
                                .into_iter()
                                .flatten()
                                .filter_map(|room| {
                                    let id = room["roomId"].as_str().map(str::to_owned).or_else(
                                        || room["roomId"].as_u64().map(|id| id.to_string()),
                                    )?;
                                    Some(Channel {
                                        id,
                                        key: room["key"].as_str().unwrap_or_default().to_owned(),
                                        name: room["name"].as_str()?.to_owned(),
                                        group: room["platform"].as_str()?.to_owned(),
                                        ..Default::default()
                                    })
                                })
                                .collect();
                            task.state.set(state);
                            return;
                        }
                        if let Some(rows) = value["data"].as_array() {
                            if source.is_empty() {
                                state.sources = rows
                                    .iter()
                                    .filter_map(|row| {
                                        Some((
                                            row["key"].as_str()?.to_owned(),
                                            row["name"].as_str()?.to_owned(),
                                        ))
                                    })
                                    .collect();
                                let first = state.sources.first().map(|item| item.0.clone());
                                task.state.set(state);
                                if let Some(first) = first {
                                    task.load(first);
                                }
                                return;
                            }
                            let mut keys = std::collections::HashSet::new();
                            state.channels = rows
                                .iter()
                                .filter_map(|row| {
                                    let url = playable_url(row["url"].as_str()?)?;
                                    let id = row["id"].as_str().unwrap_or(&url).to_owned();
                                    let name = row["name"].as_str()?.to_owned();
                                    keys.insert((id.clone(), url.clone())).then(|| Channel {
                                        id,
                                        key: String::new(),
                                        name,
                                        tvg_id: row["tvgId"]
                                            .as_str()
                                            .unwrap_or_default()
                                            .to_owned(),
                                        url,
                                        group: row["group"].as_str().unwrap_or_default().to_owned(),
                                    })
                                })
                                .collect();
                        } else {
                            state.error = "无法读取站点直播数据".into();
                        }
                    }
                    Ok((403, _, _)) => {
                        state.channels.clear();
                        state.error = "当前账号没有此直播功能的权限".into();
                    }
                    Ok((code, _, _)) => state.error = format!("站点返回 {code}"),
                    Err(ApiError::AuthExpired) => state.error = "登录已过期".into(),
                    Err(ApiError::Network(error)) => state.error = error,
                }
                task.state.set(state);
            },
            move || {
                if generation == timeout.generation.get_untracked() {
                    let mut state = timeout.state.get_untracked();
                    state.loading = false;
                    state.error = "直播列表加载超时".into();
                    timeout.state.set(state);
                }
            },
        );
    }
}

fn open_channel(
    controller: &Controller,
    channel: Channel,
    select: impl Fn(String, String, String, String) + 'static,
) {
    if !controller.web {
        select(channel.name, channel.url, channel.id, String::new());
        return;
    }
    let generation = controller.generation.get_untracked() + 1;
    controller.generation.set(generation);
    let mut state = controller.state.get_untracked();
    state.loading = true;
    state.error.clear();
    controller.state.set(state);
    let path = format!(
        "/api/web-live/stream?platform={}&roomId={}",
        search::encode_component(&channel.group),
        search::encode_component(&channel.id)
    );
    let site = controller.server.get_untracked();
    let token = controller.token.get_untracked();
    let done = controller.clone();
    let slow = controller.clone();
    bg_bounded(
        async move {
            let response = api(&site, &token, &path, "GET", None, true).await;
            if done.generation.get_untracked() != generation {
                return;
            }
            let mut state = done.state.get_untracked();
            state.loading = false;
            state.error = match response {
                Ok((code, body, _)) => {
                    let value =
                        serde_json::from_str::<serde_json::Value>(&body).unwrap_or_default();
                    if code == 200 {
                        let stream = value["url"].as_str().unwrap_or_default();
                        if stream.starts_with("/api/web-live/proxy/proxy.m3u8?") {
                            done.state.set(state);
                            let title = value["title"]
                                .as_str()
                                .filter(|title| !title.is_empty())
                                .unwrap_or(&channel.name);
                            select(
                                title.to_owned(),
                                format!("{}{stream}", site.trim_end_matches('/')),
                                channel.key,
                                format!("{}:{}", channel.group, channel.id),
                            );
                            return;
                        }
                        "该房间没有可供原生播放器使用的 HLS 线路".into()
                    } else {
                        value["error"]
                            .as_str()
                            .unwrap_or("获取直播流失败")
                            .to_owned()
                    }
                }
                Err(ApiError::AuthExpired) => "登录已过期".into(),
                Err(ApiError::Network(error)) => error,
            };
            done.state.set(state);
        },
        move || {
            if slow.generation.get_untracked() == generation {
                let mut state = slow.state.get_untracked();
                state.loading = false;
                state.error = "获取直播流超时".into();
                slow.state.set(state);
            }
        },
    );
}

fn request_guide(controller: &Controller, id: String, guide: Signal<(String, Vec<String>)>) {
    let source = controller.state.get_untracked().source;
    let generation = controller.generation.get_untracked();
    let path = format!(
        "/api/live/epg?source={}&tvgId={}",
        search::encode_component(&source),
        search::encode_component(&id)
    );
    guide.set((id.clone(), vec!["正在加载节目单…".into()]));
    let site = controller.server.get_untracked();
    let token = controller.token.get_untracked();
    let request_generation = controller.generation.clone();
    let timeout = guide.clone();
    let timeout_generation = request_generation.clone();
    let timeout_id = id.clone();
    bg_bounded(
        async move {
            let response = api(&site, &token, &path, "GET", None, true).await;
            if request_generation.get_untracked() != generation || guide.get_untracked().0 != id {
                return;
            }
            let mut programs = match response {
                Ok((200, body, _)) => serde_json::from_str::<serde_json::Value>(&body)
                    .ok()
                    .and_then(|value| {
                        Some(
                            value["data"]["programs"]
                                .as_array()?
                                .iter()
                                .filter_map(|program| {
                                    let title = program["title"].as_str()?;
                                    let start = program["start"].as_str().unwrap_or_default();
                                    Some(format!("{start}  {title}"))
                                })
                                .collect::<Vec<_>>(),
                        )
                    })
                    .unwrap_or_default(),
                _ => vec!["无法读取节目单".into()],
            };
            if programs.is_empty() {
                programs.push("暂无节目单".into());
            }
            guide.set((id, programs));
        },
        move || {
            if timeout_generation.get_untracked() == generation
                && timeout.get_untracked().0 == timeout_id
            {
                timeout.set((timeout_id, vec!["节目单加载超时".into()]));
            }
        },
    );
}

pub(super) fn playable_url(raw: &str) -> Option<String> {
    let url = url::Url::parse(raw).ok()?;
    if matches!(url.scheme(), "http" | "https")
        && url.has_host()
        && url.username().is_empty()
        && url.password().is_none()
    {
        Some(String::from(url))
    } else {
        None
    }
}

pub fn page(
    controller: Controller,
    select: impl Fn(String, String, String, String) + Clone + 'static,
    back: impl Fn() + 'static,
    scale: f32,
) -> impl IntoElement {
    let web = controller.web;
    let stream = controller.clone();
    let sources = controller.state.clone();
    let change = controller.clone();
    let reload = controller.clone();
    let channels = controller.state.clone();
    let status = controller.state.clone();
    let query = signal(String::new());
    let guide = signal((String::new(), Vec::<String>::new()));
    let reset_guide = guide.clone();
    let guide_panel = guide.clone();
    let schedule = controller.clone();
    let draft = query.clone();
    let current = sources.clone();
    view()
        .flex_1()
        .p_3()
        .gap_2()
        .child(
            view()
                .flex_row()
                .items_center()
                .gap_2()
                .child(plain_button("返回", scale, back))
                .child(text(if web { "网络直播" } else { "电视直播" }).text_size(px(18.0 * scale)))
                .child(plain_button("刷新", scale, move || reload.open())),
        )
        .child(
            scroll()
                .horizontal()
                .h(px(44.0 * scale))
                .child(view().flex_row().gap_2().child(each(
                    move || sources.get().sources,
                    |source: &(String, String)| source.0.clone(),
                    move |source: ReadSignal<(String, String)>, _| {
                        let change = change.clone();
                        let current = current.clone();
                        let reset_guide = reset_guide.clone();
                        view()
                            .p_2()
                            .rounded(px(8.0))
                            .bg({
                                let source = source.clone();
                                move || {
                                    if current.get().source == source.get().0 {
                                        BRAND
                                    } else {
                                        theme().muted
                                    }
                                }
                            })
                            .on_press({
                                let source = source.clone();
                                move || {
                                    reset_guide.set((String::new(), Vec::new()));
                                    change.load(source.get().0);
                                }
                            })
                            .child(text(move || source.get().1))
                    },
                ))),
        )
        .child(
            input()
                .placeholder("搜索频道或分组")
                .value(move || draft.get())
                .on_change({
                    let query = query.clone();
                    move |value: &str| query.set(value.to_owned())
                }),
        )
        .child(when(
            {
                let guide = guide_panel.clone();
                move || !guide.get().0.is_empty()
            },
            move || {
                let entries = guide_panel.clone();
                let close = guide_panel.clone();
                view()
                    .p_2()
                    .gap_2()
                    .child(plain_button("关闭节目单", scale, move || {
                        close.set((String::new(), Vec::new()))
                    }))
                    .child(
                        scroll()
                            .max_h(px(128.0))
                            .child(text(move || entries.get().1.join("\n"))),
                    )
            },
        ))
        .child(
            scroll().flex_1().child(
                view()
                    .gap_2()
                    .child(each(
                        move || {
                            let needle = query.get().trim().to_lowercase();
                            channels
                                .get()
                                .channels
                                .into_iter()
                                .filter(|channel| {
                                    channel.name.to_lowercase().contains(&needle)
                                        || channel.group.to_lowercase().contains(&needle)
                                })
                                .collect::<Vec<_>>()
                        },
                        |channel: &Channel| {
                            (
                                channel.id.clone(),
                                channel.url.clone(),
                                channel.group.clone(),
                            )
                        },
                        move |channel: ReadSignal<Channel>, _| {
                            let select = select.clone();
                            let stream = stream.clone();
                            let schedule = schedule.clone();
                            let guide = guide.clone();
                            let show_guide = channel.clone();
                            let guide_item = channel.clone();
                            view()
                                .flex_row()
                                .items_center()
                                .child(
                                    view()
                                        .flex_1()
                                        .p_2()
                                        .on_press({
                                            let channel = channel.clone();
                                            move || {
                                                open_channel(
                                                    &stream,
                                                    channel.get(),
                                                    select.clone(),
                                                );
                                            }
                                        })
                                        .child(text(move || {
                                            let item = channel.get();
                                            if item.group.is_empty() {
                                                item.name
                                            } else {
                                                format!("{} · {}", item.group, item.name)
                                            }
                                        })),
                                )
                                .child(when(
                                    move || !show_guide.get().tvg_id.is_empty(),
                                    move || {
                                        let item = guide_item.clone();
                                        let schedule = schedule.clone();
                                        let guide = guide.clone();
                                        plain_button("节目单", scale, move || {
                                            request_guide(
                                                &schedule,
                                                item.get().tvg_id,
                                                guide.clone(),
                                            )
                                        })
                                    },
                                ))
                        },
                    ))
                    .child(text(move || {
                        let state = status.get();
                        if state.loading {
                            "正在加载…".into()
                        } else if !state.error.is_empty() {
                            state.error
                        } else if state.channels.is_empty() {
                            "暂无可播放的频道".into()
                        } else {
                            String::new()
                        }
                    })),
            ),
        )
}
