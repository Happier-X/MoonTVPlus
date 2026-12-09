use super::*;
use chrono::{DateTime, Local, NaiveDateTime, TimeZone, Timelike};
use nsh_core::element::{ScrollEvent, Scrollable};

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
struct Program {
    start: String,
    end: String,
    title: String,
}

#[derive(Clone, Default, PartialEq)]
struct Listing {
    sources: Vec<(String, String)>,
    source: String,
    channels: Vec<Channel>,
    loading: bool,
    error: String,
    selected: String,
    selected_id: String,
    selected_name: String,
    selected_group: String,
    selected_publish: String,
    stream: String,
    stream_loading: bool,
    stream_error: String,
    published: String,
    epg: Vec<Program>,
    epg_loading: bool,
    epg_error: String,
    epg_for: String,
    media_generation: u64,
}

#[derive(Clone)]
pub struct Controller {
    server: Signal<String>,
    token: Signal<String>,
    state: Signal<Listing>,
    query: Signal<String>,
    group: Signal<String>,
    offset: Signal<f32>,
    generation: Signal<u64>,
    selection_generation: Signal<u64>,
    epg_generation: Signal<u64>,
    followed: Signal<String>,
    pending_follow: Signal<Option<String>>,
    web: bool,
}

fn channel_group(channel: &Channel) -> &str {
    if channel.group.trim().is_empty() {
        "其他"
    } else {
        &channel.group
    }
}

fn channel_key(channel: &Channel) -> String {
    format!("{}\u{1f}{}", channel_group(channel), channel.id)
}

fn group_names(channels: &[Channel]) -> Vec<String> {
    let mut names = Vec::new();
    for channel in channels {
        let group = channel_group(channel);
        if !names.iter().any(|name: &String| name.as_str() == group) {
            names.push(group.to_string());
        }
    }
    names
}

fn matches_query(channel: &Channel, needle: &str) -> bool {
    needle.is_empty() || channel.name.to_lowercase().contains(needle)
}

fn visible_channels(channels: &[Channel], group: &str, query: &str) -> Vec<Channel> {
    let groups = group_names(channels);
    let group = if group.is_empty() {
        groups.first().cloned().unwrap_or_default()
    } else {
        group.to_string()
    };
    let needle = query.trim().to_lowercase();
    let in_group = |name: &str| {
        channels
            .iter()
            .filter(|channel| channel_group(channel) == name && matches_query(channel, &needle))
            .cloned()
            .collect::<Vec<_>>()
    };
    let current = in_group(&group);
    if current.is_empty() && !needle.is_empty() {
        for name in groups {
            let rows = in_group(&name);
            if !rows.is_empty() {
                return rows;
            }
        }
    }
    current
}

fn platform_label(platform: &str) -> &str {
    match platform {
        "huya" => "虎牙",
        "bilibili" => "哔哩哔哩",
        "douyin" => "抖音",
        value => value,
    }
}

fn is_web_cue(locator: &str) -> bool {
    locator.split_once(':').is_some_and(|(platform, room)| {
        !platform.is_empty()
            && !room.is_empty()
            && !room.starts_with("//")
            && platform
                .bytes()
                .all(|byte| byte.is_ascii_alphanumeric() || matches!(byte, b'-' | b'_'))
    })
}

fn parse_program_time(raw: &str) -> Option<DateTime<Local>> {
    let raw = raw.trim();
    if raw.is_empty() {
        return None;
    }
    for format in [
        "%Y%m%d%H%M%S %z",
        "%Y-%m-%dT%H:%M:%S%z",
        "%Y-%m-%dT%H:%M:%S %z",
        "%Y-%m-%d %H:%M:%S %z",
    ] {
        if let Ok(value) = DateTime::parse_from_str(raw, format) {
            return Some(value.with_timezone(&Local));
        }
    }
    for format in ["%Y-%m-%dT%H:%M:%S", "%Y-%m-%d %H:%M:%S"] {
        if let Ok(value) = NaiveDateTime::parse_from_str(raw, format) {
            return Local.from_local_datetime(&value).single();
        }
    }
    None
}

fn clock(raw: &str) -> String {
    parse_program_time(raw)
        .map(|value| format!("{:02}:{:02}", value.hour(), value.minute()))
        .unwrap_or_else(|| raw.trim().to_string())
}

fn program_is_now(program: &Program) -> bool {
    match (
        parse_program_time(&program.start),
        parse_program_time(&program.end),
    ) {
        (Some(start), Some(end)) => {
            let now = Local::now();
            start <= now && now < end
        }
        _ => false,
    }
}

fn current_program(programs: &[Program]) -> Option<&Program> {
    programs.iter().find(|program| program_is_now(program))
}

fn next_program(programs: &[Program]) -> Option<&Program> {
    let now = Local::now();
    programs
        .iter()
        .find(|program| parse_program_time(&program.start).is_some_and(|start| start > now))
}

impl Controller {
    pub fn new(server: Signal<String>, token: Signal<String>, web: bool) -> Self {
        Self {
            server,
            token,
            state: signal(Listing::default()),
            query: signal(String::new()),
            group: signal(String::new()),
            offset: signal(0.0_f32),
            generation: signal(0),
            selection_generation: signal(0),
            epg_generation: signal(0),
            followed: signal(String::new()),
            pending_follow: signal(None),
            web,
        }
    }

    pub fn clear(&self) {
        self.generation.set(self.generation.get_untracked() + 1);
        self.selection_generation
            .set(self.selection_generation.get_untracked() + 1);
        self.epg_generation
            .set(self.epg_generation.get_untracked() + 1);
        self.state.set(Listing::default());
        self.query.set(String::new());
        self.group.set(String::new());
        self.offset.set(0.0);
        self.followed.set(String::new());
        self.pending_follow.set(None);
    }

    pub fn open(&self) {
        self.clear();
        self.load(String::new());
    }

    pub fn refresh(&self) {
        let source = self.state.get_untracked().source;
        self.pending_follow.set(None);
        self.load(source);
    }

    fn load(&self, source: String) {
        let generation = self.generation.get_untracked() + 1;
        self.generation.set(generation);
        self.selection_generation
            .set(self.selection_generation.get_untracked() + 1);
        self.epg_generation
            .set(self.epg_generation.get_untracked() + 1);
        self.query.set(String::new());
        self.group.set(String::new());
        self.offset.set(0.0);
        let mut state = self.state.get_untracked();
        state.source = source.clone();
        state.channels.clear();
        state.loading = true;
        state.error.clear();
        state.selected.clear();
        state.selected_id.clear();
        state.selected_name.clear();
        state.selected_group.clear();
        state.selected_publish.clear();
        state.stream.clear();
        state.stream_loading = false;
        state.stream_error.clear();
        state.published.clear();
        state.epg.clear();
        state.epg_loading = false;
        state.epg_error.clear();
        state.epg_for.clear();
        state.media_generation = state.media_generation.wrapping_add(1);
        self.state.set(state);
        let site = self.server.get_untracked();
        let token = self.token.get_untracked();
        let task = self.clone();
        let timeout = self.clone();
        let path = if self.web {
            "/api/web-live/sources".to_string()
        } else if source.is_empty() {
            "/api/live/sources".to_string()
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
                                        key: room["key"].as_str().unwrap_or_default().to_string(),
                                        name: room["name"].as_str()?.to_string(),
                                        group: room["platform"].as_str()?.to_string(),
                                        ..Default::default()
                                    })
                                })
                                .collect();
                            task.group.set(
                                group_names(&state.channels)
                                    .first()
                                    .cloned()
                                    .unwrap_or_default(),
                            );
                            task.state.set(state);
                            return;
                        }
                        if let Some(rows) = value["data"].as_array() {
                            if source.is_empty() {
                                state.sources = rows
                                    .iter()
                                    .filter_map(|row| {
                                        Some((
                                            row["key"].as_str()?.to_string(),
                                            row["name"].as_str()?.to_string(),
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
                                    let id = row["id"].as_str().unwrap_or(&url).to_string();
                                    let name = row["name"].as_str()?.to_string();
                                    keys.insert((id.clone(), url.clone())).then(|| Channel {
                                        id,
                                        key: String::new(),
                                        name,
                                        tvg_id: row["tvgId"]
                                            .as_str()
                                            .filter(|value| !value.is_empty())
                                            .or_else(|| row["name"].as_str())
                                            .unwrap_or_default()
                                            .to_string(),
                                        url,
                                        group: row["group"]
                                            .as_str()
                                            .unwrap_or_default()
                                            .to_string(),
                                    })
                                })
                                .collect();
                            task.group.set(
                                group_names(&state.channels)
                                    .first()
                                    .cloned()
                                    .unwrap_or_default(),
                            );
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
                let state_ok = state.error.is_empty();
                task.state.set(state);
                if !task.web {
                    if state_ok {
                        if let Some(id) = task.pending_follow.get_untracked() {
                            let latest = task.state.get_untracked();
                            let found = latest
                                .channels
                                .iter()
                                .find(|channel| channel.id == id)
                                .cloned();
                            if let Some(channel) = found {
                                task.pending_follow.set(None);
                                task.select(channel, false);
                            } else if let Some((source, index)) = id.rsplit_once('-') {
                                let known = latest.sources.iter().any(|(key, _)| key == source);
                                if index.parse::<usize>().is_ok()
                                    && source != latest.source
                                    && known
                                {
                                    task.load(source.to_string());
                                } else {
                                    task.pending_follow.set(None);
                                }
                            } else {
                                task.pending_follow.set(None);
                            }
                        }
                    } else {
                        task.pending_follow.set(None);
                        task.followed.set(String::new());
                    }
                }
            },
            move || {
                if generation == timeout.generation.get_untracked() {
                    let mut state = timeout.state.get_untracked();
                    state.loading = false;
                    state.error = "直播列表加载超时".into();
                    timeout.state.set(state);
                    timeout.pending_follow.set(None);
                    timeout.followed.set(String::new());
                }
            },
        );
    }

    fn select(&self, channel: Channel, force: bool) {
        let key = channel_key(&channel);
        {
            let state = self.state.get_untracked();
            if !force
                && state.selected == key
                && (state.stream_loading
                    || (!state.stream.is_empty() && state.stream_error.is_empty()))
            {
                return;
            }
        }
        let generation = self.selection_generation.get_untracked() + 1;
        self.selection_generation.set(generation);
        let mut state = self.state.get_untracked();
        state.selected = key;
        state.selected_id = if self.web {
            if channel.key.is_empty() {
                channel.id.clone()
            } else {
                channel.key.clone()
            }
        } else {
            channel.id.clone()
        };
        state.selected_name = channel.name.clone();
        state.selected_group = channel_group(&channel).to_string();
        state.selected_publish = if self.web {
            format!("{}:{}", channel_group(&channel), channel.id)
        } else {
            String::new()
        };
        state.stream.clear();
        state.stream_loading = self.web;
        state.stream_error.clear();
        state.published.clear();
        state.epg.clear();
        state.epg_loading = false;
        state.epg_error.clear();
        state.epg_for.clear();
        state.media_generation = state.media_generation.wrapping_add(1);
        if !self.web {
            state.stream = channel.url.clone();
            state.stream_loading = false;
        }
        self.state.set(state);
        if self.web {
            self.resolve_web(channel, generation);
        } else {
            self.fetch_epg(channel);
        }
    }

    // Room cues only reach members, so following them never echoes back.
    fn follow(&self, id: String, locator: String) {
        let marker = format!("{id}\u{1f}{locator}");
        if self.followed.get_untracked() == marker {
            return;
        }
        let state = self.state.get_untracked();
        let channel = state
            .channels
            .iter()
            .find(|channel| {
                if self.web {
                    channel.key == id || (channel.key.is_empty() && channel.id == id)
                } else {
                    channel.id == id
                }
            })
            .cloned();
        if let Some(channel) = channel {
            self.followed.set(marker);
            self.select(channel, false);
            return;
        }
        if self.web {
            return;
        }
        if !state.error.is_empty() {
            self.followed.set(String::new());
            self.pending_follow.set(None);
            return;
        }
        let Some((source, index)) = id.rsplit_once('-') else {
            return;
        };
        let source = source.to_string();
        if index.parse::<usize>().is_err() {
            return;
        }
        if !state.sources.is_empty() && !state.sources.iter().any(|(key, _)| key == &source) {
            self.followed.set(String::new());
            self.pending_follow.set(None);
            return;
        }
        self.followed.set(marker);
        self.pending_follow.set(Some(id));
        if state.source.is_empty() || state.loading {
            return;
        }
        self.load(source);
    }

    fn change_source(&self, value: String) {
        self.pending_follow.set(None);
        self.load(value);
    }

    fn resolve_web(&self, channel: Channel, generation: u64) {
        let path = format!(
            "/api/web-live/stream?platform={}&roomId={}",
            search::encode_component(&channel.group),
            search::encode_component(&channel.id)
        );
        let key = channel_key(&channel);
        let timeout_key = key.clone();
        let site = self.server.get_untracked();
        let token = self.token.get_untracked();
        let done = self.clone();
        let slow = self.clone();
        bg_bounded(
            async move {
                let response = api(&site, &token, &path, "GET", None, true).await;
                if done.selection_generation.get_untracked() != generation {
                    return;
                }
                let mut state = done.state.get_untracked();
                if state.selected != key {
                    return;
                }
                state.stream_loading = false;
                let (stream, error) = match response {
                    Ok((code, body, _)) => {
                        let value =
                            serde_json::from_str::<serde_json::Value>(&body).unwrap_or_default();
                        if code == 200 {
                            let stream = value["url"].as_str().unwrap_or_default();
                            if stream.starts_with("/api/web-live/proxy/proxy.m3u8?") {
                                (
                                    Some(format!("{}{stream}", site.trim_end_matches('/'))),
                                    String::new(),
                                )
                            } else {
                                (None, "该房间没有可供原生播放器使用的 HLS 线路".to_string())
                            }
                        } else {
                            (
                                None,
                                value["error"]
                                    .as_str()
                                    .unwrap_or("获取直播流失败")
                                    .to_string(),
                            )
                        }
                    }
                    Err(ApiError::AuthExpired) => (None, "登录已过期".into()),
                    Err(ApiError::Network(error)) => (None, error),
                };
                if let Some(stream) = stream {
                    state.stream = stream;
                }
                state.stream_error = error;
                done.state.set(state);
            },
            move || {
                if slow.selection_generation.get_untracked() == generation {
                    let mut state = slow.state.get_untracked();
                    if state.selected == timeout_key {
                        state.stream_loading = false;
                        state.stream_error = "获取直播流超时".into();
                        slow.state.set(state);
                    }
                }
            },
        );
    }

    fn fetch_epg(&self, channel: Channel) {
        let key = channel_key(&channel);
        let timeout_key = key.clone();
        let generation = self.epg_generation.get_untracked() + 1;
        self.epg_generation.set(generation);
        let source = self.state.get_untracked().source;
        if channel.tvg_id.is_empty() || source.is_empty() {
            let mut state = self.state.get_untracked();
            if state.selected == key {
                state.epg_loading = false;
                state.epg_error = "暂无节目单".into();
                state.epg_for = key;
                self.state.set(state);
            }
            return;
        }
        {
            let mut state = self.state.get_untracked();
            if state.selected != key {
                return;
            }
            state.epg.clear();
            state.epg_loading = true;
            state.epg_error.clear();
            state.epg_for = key.clone();
            self.state.set(state);
        }
        let path = format!(
            "/api/live/epg?source={}&tvgId={}",
            search::encode_component(&source),
            search::encode_component(&channel.tvg_id)
        );
        let site = self.server.get_untracked();
        let token = self.token.get_untracked();
        let done = self.clone();
        let slow = self.clone();
        bg_bounded(
            async move {
                let response = api(&site, &token, &path, "GET", None, true).await;
                if done.epg_generation.get_untracked() != generation {
                    return;
                }
                let mut state = done.state.get_untracked();
                if state.selected != key {
                    return;
                }
                state.epg_loading = false;
                match response {
                    Ok((200, body, _)) => {
                        let value =
                            serde_json::from_str::<serde_json::Value>(&body).unwrap_or_default();
                        state.epg = value["data"]["programs"]
                            .as_array()
                            .into_iter()
                            .flatten()
                            .filter_map(|program| {
                                let title = program["title"].as_str()?.trim();
                                (!title.is_empty()).then(|| Program {
                                    start: program["start"]
                                        .as_str()
                                        .unwrap_or_default()
                                        .to_string(),
                                    end: program["end"].as_str().unwrap_or_default().to_string(),
                                    title: title.to_string(),
                                })
                            })
                            .collect();
                        if state.epg.is_empty() {
                            state.epg_error = "暂无节目单".into();
                        }
                    }
                    Ok((403, _, _)) => {
                        state.epg_error = "当前账号没有节目单权限".into();
                    }
                    Ok((code, _, _)) => {
                        state.epg_error = format!("节目单读取失败（{code}）");
                    }
                    Err(ApiError::AuthExpired) => state.epg_error = "登录已过期".into(),
                    Err(ApiError::Network(error)) => state.epg_error = error,
                }
                done.state.set(state);
            },
            move || {
                if slow.epg_generation.get_untracked() == generation {
                    let mut state = slow.state.get_untracked();
                    if state.selected == timeout_key {
                        state.epg_loading = false;
                        state.epg_error = "节目单加载超时".into();
                        slow.state.set(state);
                    }
                }
            },
        );
    }

    fn set_query(&self, value: String) {
        self.query.set(value.clone());
        self.offset.set(0.0);
        let needle = value.trim().to_lowercase();
        if needle.is_empty() {
            return;
        }
        let state = self.state.get_untracked();
        let current = self.group.get_untracked();
        let current_has = state.channels.iter().any(|channel| {
            channel_group(channel) == current.as_str() && matches_query(channel, &needle)
        });
        if !current_has {
            if let Some(next) = group_names(&state.channels).into_iter().find(|name| {
                state.channels.iter().any(|channel| {
                    channel_group(channel) == name.as_str() && matches_query(channel, &needle)
                })
            }) {
                self.group.set(next);
            }
        }
    }

    fn set_group(&self, value: String) {
        self.group.set(value);
        self.offset.set(0.0);
    }

    fn set_offset(&self, value: f32) {
        self.offset.set(value.max(0.0));
    }

    fn retry(&self) {
        let state = self.state.get_untracked();
        if state.selected.is_empty() || state.stream_loading {
            return;
        }
        if !state.stream.is_empty() {
            let mut next = state;
            next.stream_error.clear();
            next.media_generation = next.media_generation.wrapping_add(1);
            self.state.set(next);
            return;
        }
        if let Some(channel) = state
            .channels
            .iter()
            .find(|channel| channel_key(channel) == state.selected)
            .cloned()
        {
            self.select(channel, true);
        } else {
            let mut next = state;
            next.stream_error = "请重新选择频道".into();
            self.state.set(next);
        }
    }

    fn media_error(&self, message: &str) {
        let mut state = self.state.get_untracked();
        if state.selected.is_empty() {
            return;
        }
        state.stream_error = if message.trim().is_empty() {
            "播放失败".into()
        } else {
            format!("播放中断：{}", message.trim())
        };
        self.state.set(state);
    }

    fn media_loaded(&self) {
        let mut state = self.state.get_untracked();
        if state.stream_error.starts_with("播放") {
            state.stream_error.clear();
            self.state.set(state);
        }
    }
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
    port: Signal<u16>,
    play: impl Fn(String, String, String, String) + Clone + 'static,
    publish: impl Fn(String, String, String) + Clone + 'static,
    follow: impl Fn() -> Option<(String, String, String)> + 'static,
    back: impl Fn() + 'static,
    scale: f32,
) -> impl IntoElement {
    let web = controller.web;
    let state = controller.state.clone();
    let query = controller.query.clone();
    let group = controller.group.clone();
    let offset = controller.offset.clone();
    let select = controller.clone();
    let search = controller.clone();
    let change_group = controller.clone();
    let scroll_controller = controller.clone();
    let refresh = controller.clone();
    let retry = controller.clone();
    let full = controller.clone();
    let full_play = play.clone();
    let publish_controller = controller.clone();
    let publish_cb = publish.clone();
    let auto = controller.clone();
    let follow_controller = controller.clone();
    let follow_state = state.clone();
    effect(move || {
        let _ = follow_state.get();
        let Some((id, _name, locator)) = follow() else {
            follow_controller.pending_follow.set(None);
            follow_controller.followed.set(String::new());
            return;
        };
        if web != is_web_cue(&locator) {
            follow_controller.pending_follow.set(None);
            follow_controller.followed.set(String::new());
            return;
        }
        follow_controller.follow(id, locator);
    });
    effect(move || {
        let current = auto.state.get();
        if current.loading || !current.selected.is_empty() || current.channels.is_empty() {
            return;
        }
        if auto.pending_follow.get_untracked().is_some() {
            return;
        }
        let visible = visible_channels(&current.channels, &auto.group.get(), &auto.query.get());
        if let Some(channel) = visible
            .first()
            .cloned()
            .or_else(|| current.channels.first().cloned())
        {
            auto.select(channel, false);
        }
    });
    effect(move || {
        let current = publish_controller.state.get();
        if current.selected.is_empty() || current.stream.is_empty() || current.stream_loading {
            return;
        }
        let key = format!("{}|{}", current.selected, current.stream);
        if current.published == key {
            return;
        }
        publish_cb(
            current.selected_id.clone(),
            current.selected_name.clone(),
            current.selected_publish.clone(),
        );
        let mut next = publish_controller.state.get_untracked();
        if next.published != key {
            next.published = key;
            publish_controller.state.set(next);
        }
    });
    let header = view()
        .flex_row()
        .items_center()
        .gap_2()
        .child(plain_button("返回", scale, back))
        .child(text(if web { "网络直播" } else { "电视直播" }).text_size(px(18.0 * scale)))
        .child(view().flex_1())
        .child(plain_button("刷新", scale, move || refresh.refresh()));

    let player = view()
        .w_full()
        .aspect_ratio(16.0 / 9.0)
        .max_h(px(250.0 * scale))
        .rounded(px(10.0 * scale))
        .overflow_hidden()
        .relative()
        .bg(rgba(0x000000FF))
        .child(each(
            {
                let state = state.clone();
                move || {
                    let current = state.get();
                    if current.stream.is_empty() {
                        Vec::new()
                    } else {
                        vec![(current.stream, current.media_generation)]
                    }
                }
            },
            |item: &(String, u64)| format!("{}#{}", item.0, item.1),
            {
                let port = port.clone();
                let media = retry.clone();
                move |item: ReadSignal<(String, u64)>, _| {
                    let url = item.get_untracked().0;
                    let source = if web { "web-live" } else { "live" };
                    let video_url = url.clone();
                    let loaded = media.clone();
                    let failed = media.clone();
                    let port = port.clone();
                    video(move || {
                        if proxy::direct_file(source, &video_url) {
                            video_url.clone()
                        } else {
                            proxy::playback_source(port.get(), &video_url, Some(0))
                        }
                    })
                    .w_full()
                    .h_full()
                    .controls(true)
                    .paused(false)
                    .on_load(move |_info: &nsh_core::element::VideoInfo| loaded.media_loaded())
                    .on_error(move |message: &str| failed.media_error(message))
                }
            },
        ))
        .child(when(
            {
                let state = state.clone();
                move || {
                    let current = state.get();
                    current.selected.is_empty() && current.stream.is_empty()
                }
            },
            move || {
                view()
                    .absolute()
                    .inset_0()
                    .items_center()
                    .justify_center()
                    .child(
                        text("选择频道开始播放")
                            .text_size(px(13.0 * scale))
                            .text_color(rgba(0xFFFFFFB3)),
                    )
            },
        ))
        .child(when(
            {
                let state = state.clone();
                move || state.get().stream_loading
            },
            move || {
                view()
                    .absolute()
                    .inset_0()
                    .items_center()
                    .justify_center()
                    .bg(rgba(0x000000CC))
                    .child(
                        text("正在获取直播流…")
                            .text_size(px(13.0 * scale))
                            .text_color(rgb(0xFFFFFF)),
                    )
            },
        ))
        .child(when(
            {
                let state = state.clone();
                move || !state.get().stream_error.is_empty()
            },
            {
                let state = state.clone();
                let retry = retry.clone();
                move || {
                    let message = state.get().stream_error;
                    view()
                        .absolute()
                        .inset_0()
                        .items_center()
                        .justify_center()
                        .gap_2()
                        .bg(rgba(0x000000E6))
                        .child(
                            text(message)
                                .text_size(px(13.0 * scale))
                                .number_of_lines(3)
                                .text_color(rgb(0xFFB4B4)),
                        )
                        .child(
                            view()
                                .px(px(16.0 * scale))
                                .py(px(7.0 * scale))
                                .rounded(px(8.0 * scale))
                                .bg(BRAND)
                                .on_press({
                                    let retry = retry.clone();
                                    move || retry.retry()
                                })
                                .child(
                                    text("重试")
                                        .text_size(px(12.0 * scale))
                                        .text_color(rgb(0xFFFFFF)),
                                ),
                        )
                }
            },
        ));

    let channel_info = view()
        .gap_1()
        .child(
            view()
                .flex_row()
                .items_center()
                .justify_between()
                .gap_2()
                .child(
                    text({
                        let state = state.clone();
                        move || {
                            let current = state.get();
                            if current.selected_name.is_empty() {
                                (if web { "选择房间" } else { "选择频道" }).to_string()
                            } else {
                                current.selected_name
                            }
                        }
                    })
                    .flex_1()
                    .number_of_lines(1)
                    .text_size(px(15.0 * scale))
                    .font_weight(nsh_core::element::FontWeight::SEMIBOLD),
                )
                .child(when(
                    {
                        let state = state.clone();
                        move || {
                            let current = state.get();
                            !current.stream.is_empty() && !current.stream_loading
                        }
                    },
                    {
                        let full_play = full_play.clone();
                        let full = full.clone();
                        move || {
                            view()
                                .px(px(12.0 * scale))
                                .py(px(6.0 * scale))
                                .rounded(px(8.0 * scale))
                                .bg(move || theme().muted)
                                .on_press({
                                    let full_play = full_play.clone();
                                    let full = full.clone();
                                    move || {
                                        let current = full.state.get_untracked();
                                        if !current.stream.is_empty() {
                                            full_play(
                                                current.selected_name.clone(),
                                                current.stream.clone(),
                                                current.selected_id.clone(),
                                                current.selected_publish.clone(),
                                            );
                                        }
                                    }
                                })
                                .child(
                                    text("全屏")
                                        .text_size(px(12.0 * scale))
                                        .text_color(move || theme().foreground),
                                )
                        }
                    },
                )),
        )
        .child(
            text({
                let state = state.clone();
                move || {
                    let current = state.get();
                    if current.selected_name.is_empty() {
                        String::new()
                    } else if web {
                        format!("网络直播 · {}", platform_label(&current.selected_group))
                    } else {
                        format!("电视直播 · {}", current.selected_group)
                    }
                }
            })
            .text_size(px(11.0 * scale))
            .text_color(move || theme().muted_foreground),
        );

    let epg = when(
        {
            let state = state.clone();
            move || !web && !state.get().selected_name.is_empty()
        },
        {
            let state = state.clone();
            move || {
                let current = state.get();
                let now_title = current_program(&current.epg).map(|program| program.title.clone());
                let next_title = next_program(&current.epg).map(|program| program.title.clone());
                let message = if current.epg_loading {
                    "节目单加载中…".to_string()
                } else if !current.epg_error.is_empty() {
                    current.epg_error.clone()
                } else if let Some(title) = now_title {
                    format!("正在播出：{title}")
                } else {
                    "暂无节目单".to_string()
                };
                let has_next = next_title.is_some();
                let next_text = next_title.unwrap_or_default();
                view()
                    .gap_1()
                    .child(
                        text(message)
                            .text_size(px(12.0 * scale))
                            .number_of_lines(1)
                            .text_color(move || theme().muted_foreground),
                    )
                    .child(when(
                        {
                            let state = state.clone();
                            move || !state.get().epg.is_empty()
                        },
                        {
                            let state = state.clone();
                            move || {
                                scroll().horizontal().h(px(64.0 * scale)).child(
                                    view().flex_row().gap_2().child(each(
                                        {
                                            let state = state.clone();
                                            move || state.get().epg
                                        },
                                        |program: &Program| {
                                            format!("{}|{}", program.start, program.title)
                                        },
                                        move |program: ReadSignal<Program>, _| {
                                            let now = program_is_now(&program.get_untracked());
                                            let program_text = program.clone();
                                            let program_color = program.clone();
                                            view()
                                                .w(px(142.0 * scale))
                                                .p(px(8.0 * scale))
                                                .rounded(px(8.0 * scale))
                                                .gap_1()
                                                .bg(move || if now { BRAND } else { theme().muted })
                                                .child(
                                                    text(move || clock(&program_text.get().start))
                                                        .text_size(px(10.0 * scale))
                                                        .text_color(move || {
                                                            if now {
                                                                AdaptiveColor::from(rgba(
                                                                    0xFFFFFFCC,
                                                                ))
                                                            } else {
                                                                theme().muted_foreground
                                                            }
                                                        }),
                                                )
                                                .child(
                                                    text(move || program_color.get().title)
                                                        .text_size(px(12.0 * scale))
                                                        .number_of_lines(1)
                                                        .text_color(move || {
                                                            if now {
                                                                AdaptiveColor::rgb(
                                                                    0xFFFFFF, 0xFFFFFF,
                                                                )
                                                            } else {
                                                                theme().foreground
                                                            }
                                                        }),
                                                )
                                        },
                                    )),
                                )
                            }
                        },
                    ))
                    .child(when(
                        move || has_next,
                        move || {
                            text(format!("下一档：{}", next_text))
                                .text_size(px(11.0 * scale))
                                .number_of_lines(1)
                                .text_color(move || theme().muted_foreground)
                        },
                    ))
            }
        },
    );

    let source_tabs = when(
        {
            let state = state.clone();
            move || state.get().sources.len() > 1
        },
        {
            let state = state.clone();
            let change = controller.clone();
            move || {
                scroll()
                    .horizontal()
                    .h(px(40.0 * scale))
                    .child(view().flex_row().gap_2().child(each(
                        {
                            let state = state.clone();
                            move || state.get().sources
                        },
                        |source: &(String, String)| source.0.clone(),
                        {
                            let change = change.clone();
                            move |source: ReadSignal<(String, String)>, _| {
                                let state = state.clone();
                                let change = change.clone();
                                let active_state = state.clone();
                                let press_source = source.clone();
                                let label_source = source.clone();
                                view()
                                    .px(px(12.0 * scale))
                                    .py(px(7.0 * scale))
                                    .rounded(px(16.0 * scale))
                                    .bg(move || {
                                        if active_state.get().source == source.get().0 {
                                            BRAND
                                        } else {
                                            theme().muted
                                        }
                                    })
                                    .on_press({
                                        let change = change.clone();
                                        move || change.change_source(press_source.get_untracked().0)
                                    })
                                    .child(
                                        text(move || label_source.get().1.clone())
                                            .text_size(px(12.0 * scale))
                                            .text_color(move || {
                                                if state.get().source == source.get().0 {
                                                    AdaptiveColor::rgb(0xFFFFFF, 0xFFFFFF)
                                                } else {
                                                    theme().foreground
                                                }
                                            }),
                                    )
                            }
                        },
                    )))
            }
        },
    );

    let search_box = input()
        .placeholder(if web { "搜索房间" } else { "搜索频道" })
        .value(move || query.get())
        .on_change(move |value: &str| search.set_query(value.to_string()));

    let group_tabs =
        when(
            {
                let state = state.clone();
                move || group_names(&state.get().channels).len() > 1
            },
            {
                let state = state.clone();
                let group = group.clone();
                let change = change_group.clone();
                move || {
                    scroll().horizontal().h(px(38.0 * scale)).child(
                        view().flex_row().gap_2().child(each(
                            {
                                let state = state.clone();
                                move || group_names(&state.get().channels)
                            },
                            |name: &String| name.clone(),
                            {
                                let change = change.clone();
                                move |name: ReadSignal<String>, _| {
                                    let group = group.clone();
                                    let change = change.clone();
                                    let active_group = group.clone();
                                    let active_name = name.clone();
                                    let press_name = name.clone();
                                    let label_name = name.clone();
                                    let color_name = name.clone();
                                    view()
                                        .px(px(12.0 * scale))
                                        .py(px(6.0 * scale))
                                        .rounded(px(16.0 * scale))
                                        .bg(move || {
                                            if active_group.get() == active_name.get() {
                                                BRAND
                                            } else {
                                                theme().muted
                                            }
                                        })
                                        .on_press({
                                            let change = change.clone();
                                            move || change.set_group(press_name.get_untracked())
                                        })
                                        .child(
                                            text(move || {
                                                let value = label_name.get();
                                                if web {
                                                    platform_label(&value).to_string()
                                                } else {
                                                    value
                                                }
                                            })
                                            .text_size(px(12.0 * scale))
                                            .text_color(move || {
                                                if group.get() == color_name.get() {
                                                    AdaptiveColor::rgb(0xFFFFFF, 0xFFFFFF)
                                                } else {
                                                    theme().foreground
                                                }
                                            }),
                                        )
                                }
                            },
                        )),
                    )
                }
            },
        );

    let status = text({
        let state = state.clone();
        let query = query.clone();
        let group = group.clone();
        move || {
            let current = state.get();
            if current.loading && current.channels.is_empty() {
                "正在加载频道…".to_string()
            } else if !current.error.is_empty() {
                current.error
            } else if current.channels.is_empty() {
                "暂无可播放的频道".to_string()
            } else {
                let visible = visible_channels(&current.channels, &group.get(), &query.get());
                if visible.is_empty() {
                    if query.get().trim().is_empty() {
                        "该分组暂无频道".to_string()
                    } else {
                        "没有匹配的频道".to_string()
                    }
                } else {
                    String::new()
                }
            }
        }
    })
    .text_size(px(12.0 * scale))
    .text_color(move || theme().muted_foreground);

    let list = scroll()
        .flex_1()
        .content_offset(point(px(0.0), px(offset.get_untracked())))
        .on_scroll(move |event: &ScrollEvent| scroll_controller.set_offset(event.offset.y.0))
        .child(view().gap_1().child(each(
            {
                let state = state.clone();
                let group = group.clone();
                let query = query.clone();
                move || visible_channels(&state.get().channels, &group.get(), &query.get())
            },
            |channel: &Channel| channel_key(channel),
            {
                let state = state.clone();
                let select = select.clone();
                move |channel: ReadSignal<Channel>, _| {
                    let key = channel_key(&channel.get_untracked());
                    let key_bg = key.clone();
                    let key_text = key.clone();
                    let active_state = state.clone();
                    let text_state = state.clone();
                    let label_channel = channel.clone();
                    let group_channel = channel.clone();
                    let press_channel = channel.clone();
                    view()
                        .flex_row()
                        .items_center()
                        .justify_between()
                        .gap_2()
                        .p_2()
                        .rounded(px(8.0 * scale))
                        .bg(move || {
                            if active_state.get().selected == key_bg {
                                BRAND
                            } else {
                                theme().muted
                            }
                        })
                        .on_press({
                            let select = select.clone();
                            move || select.select(press_channel.get_untracked(), false)
                        })
                        .child(
                            text(move || label_channel.get().name.clone())
                                .flex_1()
                                .number_of_lines(1)
                                .text_size(px(13.0 * scale))
                                .text_color(move || {
                                    if text_state.get().selected == key_text {
                                        AdaptiveColor::rgb(0xFFFFFF, 0xFFFFFF)
                                    } else {
                                        theme().foreground
                                    }
                                }),
                        )
                        .child(
                            text(move || {
                                let item = group_channel.get();
                                let group = channel_group(&item);
                                if web {
                                    platform_label(group).to_string()
                                } else {
                                    group.to_string()
                                }
                            })
                            .text_size(px(10.0 * scale))
                            .text_color(move || theme().muted_foreground),
                        )
                }
            },
        )));

    view()
        .flex_1()
        .p_2()
        .gap_2()
        .child(header)
        .child(player)
        .child(channel_info)
        .child(epg)
        .child(source_tabs)
        .child(search_box)
        .child(group_tabs)
        .child(status)
        .child(list)
}
