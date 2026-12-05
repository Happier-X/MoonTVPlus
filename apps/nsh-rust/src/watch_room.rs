use super::*;
use futures_util::{SinkExt, StreamExt};
use serde_json::Value;
use std::{cell::RefCell, rc::Rc, sync::mpsc};
use tokio::sync::mpsc as async_channel;
use tokio_tungstenite::tungstenite::{Message, client::IntoClientRequest};

const PATH: &str = "/socket.io/";

#[derive(Clone, Default, PartialEq)]
struct Transport {
    external: bool,
    endpoint: String,
}

#[derive(Clone, Default, PartialEq)]
struct Feed {
    source: String,
    id: String,
    title: String,
    index: usize,
    time: f64,
    playing: bool,
    rate: f32,
    seek: u64,
}

impl Feed {
    fn from_state(value: &Value) -> Option<Self> {
        if value["type"].as_str() != Some("play") {
            return None;
        }
        Some(Self {
            source: value["source"].as_str()?.to_owned(),
            id: value["videoId"].as_str()?.to_owned(),
            title: value["videoName"].as_str().unwrap_or_default().to_owned(),
            index: usize::try_from(value["episode"].as_u64().unwrap_or(1).saturating_sub(1))
                .ok()?,
            time: finite_time(&value["currentTime"]).unwrap_or(0.0),
            playing: value["isPlaying"].as_bool().unwrap_or(false),
            rate: value["playbackRate"]
                .as_f64()
                .filter(|rate| (0.25..=4.0).contains(rate))
                .unwrap_or(1.0) as f32,
            seek: 0,
        })
    }

    fn key(&self) -> (String, String, usize) {
        (self.source.clone(), self.id.clone(), self.index)
    }
}

fn finite_time(value: &Value) -> Option<f64> {
    value
        .as_f64()
        .filter(|time| time.is_finite() && *time >= 0.0)
}

#[derive(Clone, PartialEq)]
struct LiveFeed {
    id: String,
    name: String,
    locator: String,
}

#[derive(Clone, PartialEq)]
struct RoomListing {
    id: String,
    name: String,
    screen: bool,
}

impl LiveFeed {
    fn from_state(value: &Value) -> Option<Self> {
        if value["type"].as_str() != Some("live") { return None; }
        Some(Self {
            id: value["channelId"].as_str().filter(|id| !id.is_empty())?.to_owned(),
            name: value["channelName"].as_str().unwrap_or("直播").to_owned(),
            locator: value["channelUrl"].as_str().unwrap_or_default().to_owned(),
        })
    }

    fn key(&self) -> (String, String) {
        (self.id.clone(), self.locator.clone())
    }
}

enum Event {
    Ready,
    Acknowledged(u32, Value),
    Update(String, Value),
    Disconnected,
}

#[derive(Clone)]
pub struct Controller {
    site: Signal<String>,
    token: Signal<String>,
    username: Signal<String>,
    config: Signal<Option<Transport>>,
    socket: Rc<RefCell<Option<async_channel::Sender<String>>>>,
    epoch: Signal<u64>,
    rooms: Signal<Vec<RoomListing>>,
    browser_room: Signal<Option<String>>,
    room: Signal<String>,
    owns: Signal<bool>,
    room_id: Signal<String>,
    feed: Signal<Option<Feed>>,
    live: Signal<Option<LiveFeed>>,
    chat: Signal<Vec<(String, String)>>,
    status: Signal<String>,
    waiting: Signal<bool>,
    membership: Signal<Option<Membership>>,
    reconnects: Signal<u8>,
}

#[derive(Clone, PartialEq)]
struct Membership {
    id: String,
    password: String,
    owner_token: String,
}

impl Controller {
    pub fn new(site: Signal<String>, token: Signal<String>, username: Signal<String>) -> Self {
        Self {
            site,
            token,
            username,
            config: signal(None),
            socket: Rc::new(RefCell::new(None)),
            epoch: signal(0),
            rooms: signal(Vec::new()),
            browser_room: signal(None),
            room: signal(String::new()),
            owns: signal(false),
            room_id: signal(String::new()),
            feed: signal(None),
            live: signal(None),
            chat: signal(Vec::new()),
            status: signal(String::new()),
            waiting: signal(false),
            membership: signal(None),
            reconnects: signal(0),
        }
    }

    pub fn configure(&self, config: &Value) {
        let definition = if config["enabled"].as_bool() != Some(true) {
            None
        } else if config["serverType"].as_str() == Some("external") {
            config["externalServerUrl"]
                .as_str()
                .filter(|url| !url.is_empty())
                .map(|endpoint| Transport {
                    external: true,
                    endpoint: endpoint.to_owned(),
                })
        } else {
            Some(Transport {
                external: false,
                endpoint: self.site.get_untracked(),
            })
        };
        self.config.set(definition);
    }

    pub fn visible(&self) -> bool {
        self.config.get().is_some()
    }

    pub(super) fn live_cue(&self) -> Option<(String, String, String)> {
        if self.owns.get() {
            return None;
        }
        self.live
            .get()
            .map(|feed| (feed.id, feed.name, feed.locator))
    }

    pub fn clear(&self) {
        self.leave();
        self.config.set(None);
    }

    pub fn leave(&self) {
        self.epoch.set(self.epoch.get_untracked() + 1);
        if let Some(socket) = self.socket.borrow_mut().take() {
            let _ = socket.try_send("42[\"room:leave\"]".into());
        }
        self.room.set(String::new());
        self.owns.set(false);
        self.room_id.set(String::new());
        self.rooms.set(Vec::new());
        self.browser_room.set(None);
        self.feed.set(None);
        self.live.set(None);
        self.chat.set(Vec::new());
        self.waiting.set(false);
        self.membership.set(None);
        self.reconnects.set(0);
    }

    pub fn enter(&self) {
        if self.room.get_untracked().is_empty() && self.reconnects.get_untracked() == 0 {
            self.open();
        }
    }

    pub fn is_member(&self) -> bool {
        !self.room.get().is_empty() && !self.owns.get()
    }

    pub fn owns_room(&self) -> bool {
        self.owns.get()
    }

    pub fn publish(
        &self,
        selected: &detail::Selection,
        time: f64,
        playing: bool,
        rate: f32,
        change: bool,
    ) {
        if !self.owns.get_untracked() || selected.info.id.is_empty() || !time.is_finite() {
            return;
        }
        let event = json!([if change { "play:change" } else { "play:update" }, {
            "type": "play", "url": "", "currentTime": time, "isPlaying": playing,
            "playbackRate": rate, "videoId": selected.info.id, "videoName": selected.info.title,
            "videoYear": selected.info.year, "episode": selected.index + 1, "source": selected.info.source
        }]);
        self.send(format!("42{event}"));
    }

    pub fn owner_left_player(&self) {
        if self.owns.get_untracked() {
            self.send(format!("42{}", json!(["play:owner-leave"])));
        }
    }

    pub fn publish_live(&self, id: &str, title: &str, locator: &str) {
        if !self.owns.get_untracked() || id.is_empty() { return; }
        let frame = json!(["live:change", {
            "type": "live", "channelId": id, "channelName": title, "channelUrl": locator,
        }]);
        self.send(format!("42{frame}"));
    }

    pub fn open(&self) {
        self.leave();
        self.connect();
    }

    fn connect(&self) {
        let Some(config) = self.config.get_untracked() else {
            return;
        };
        let epoch = self.epoch.get_untracked();
        let site = self.site.get_untracked();
        let token = self.token.get_untracked();
        self.status.set("正在连接观影室…".into());
        let this = self.clone();
        bg(async move {
            let auth = if config.external {
                match bounded(
                    api(&site, &token, "/api/watch-room-auth", "GET", None, true),
                    timer(PAGE_TIMEOUT),
                )
                .await
                {
                    Ok(Ok((200, body, _))) => serde_json::from_str::<Value>(&body).ok(),
                    _ => None,
                }
            } else {
                Some(Value::Null)
            };
            if this.epoch.get_untracked() != epoch {
                return;
            }
            let Some(request) = auth.and_then(|auth| connection(config, &auth)) else {
                this.disconnected("无法读取观影室连接配置");
                return;
            };
            let (send, commands) = async_channel::channel(16);
            let (events, receive) = mpsc::sync_channel(64);
            this.socket.replace(Some(send));
            let started = std::thread::Builder::new()
                .name("watch-room".into())
                .spawn(move || {
                    if let Ok(runtime) = tokio::runtime::Builder::new_current_thread()
                        .enable_all()
                        .build()
                    {
                        runtime.block_on(transport(request, commands, &events));
                    }
                    let _ = events.try_send(Event::Disconnected);
                });
            if started.is_err() {
                this.socket.replace(None);
                this.disconnected("无法连接观影室");
                return;
            }
            loop {
                if this.epoch.get_untracked() != epoch {
                    break;
                }
                match receive.try_recv() {
                    Ok(Event::Disconnected) | Err(mpsc::TryRecvError::Disconnected) => {
                        this.disconnected("观影室连接已断开，请重新连接");
                        break;
                    }
                    Ok(event) => this.receive(event),
                    Err(mpsc::TryRecvError::Empty) => timer(Duration::from_millis(100)).await,
                }
            }
        });
    }

    fn disconnected(&self, reason: &str) {
        self.epoch.set(self.epoch.get_untracked() + 1);
        self.socket.replace(None);
        self.waiting.set(false);
        self.owns.set(false);
        self.room.set(String::new());
        self.room_id.set(String::new());
        self.feed.set(None);
        self.live.set(None);
        let attempt = self.reconnects.get_untracked() + 1;
        if !self.membership.get_untracked().is_some_and(|room| !room.id.is_empty()) || attempt > 5 {
            self.membership.set(None);
            self.reconnects.set(0);
            self.status.set(reason.to_owned());
            return;
        }
        self.reconnects.set(attempt);
        self.status.set(format!("正在恢复观影室连接（{attempt}/5）…"));
        let this = self.clone();
        let epoch = self.epoch.get_untracked();
        bg(async move {
            timer(Duration::from_secs(u64::from(attempt))).await;
            if this.epoch.get_untracked() == epoch {
                this.connect();
            }
        });
    }

    fn send(&self, frame: String) -> bool {
        self.socket
            .borrow()
            .as_ref()
            .is_some_and(|socket| socket.try_send(frame).is_ok())
    }

    fn join(&self, id: String, password: String) {
        let id = id.trim().to_ascii_uppercase();
        if id.is_empty() || self.waiting.get_untracked()
            || self.reconnects.get_untracked() > 0 || !self.room.get_untracked().is_empty()
        {
            return;
        }
        if self.rooms.get_untracked().iter().any(|room| room.id == id && room.screen) {
            self.browser_room.set(Some(id));
            self.status.set("屏幕共享房间请在网页打开".into());
            return;
        }
        self.browser_room.set(None);
        self.join_membership(Membership { id, password, owner_token: String::new() });
    }

    fn browser_room_url(&self, room: Option<&str>) -> Option<String> {
        let mut url = url::Url::parse(&self.site.get_untracked()).ok()?;
        if url.scheme() != "https" || !url.has_host() || !url.username().is_empty()
            || url.password().is_some() || url.query().is_some() || url.fragment().is_some()
        {
            return None;
        }
        url.set_path("/watch-room");
        if let Some(room) = room {
            url.query_pairs_mut().append_pair("room", room);
        }
        Some(url.into())
    }

    fn open_in_browser(&self, room: Option<&str>) {
        let Some(url) = self.browser_room_url(room) else { return; };
        let this = self.clone();
        let epoch = self.epoch.get_untracked();
        bg(async move {
            if !open_url(url).await && this.epoch.get_untracked() == epoch {
                this.status.set("无法打开网页观影室".into());
            }
        });
    }

    fn join_membership(&self, membership: Membership) {
        let frame = json!(["room:join", {
            "roomId": membership.id, "password": membership.password,
            "ownerToken": membership.owner_token, "userName": self.username.get_untracked()
        }]);
        self.submit_room(format!("421{frame}"), membership);
    }

    fn submit_room(&self, frame: String, membership: Membership) {
        if !self.send(frame) {
            self.status.set("请先连接观影室".into());
            return;
        }
        self.membership.set(Some(membership));
        self.waiting.set(true);
        self.status.set("正在加入…".into());
        let this = self.clone();
        let epoch = self.epoch.get_untracked();
        bg(async move {
            timer(PAGE_TIMEOUT).await;
            if this.epoch.get_untracked() == epoch && this.waiting.get_untracked() {
                if this.reconnects.get_untracked() > 0 {
                    this.disconnected("加入观影室超时，请重新连接");
                } else {
                    this.leave();
                    this.status.set("加入观影室超时，请重新连接".into());
                }
            }
        });
    }

    fn create(&self, name: String, password: String, public: bool) {
        let name = name.trim();
        if name.is_empty() || self.waiting.get_untracked()
            || self.reconnects.get_untracked() > 0 || !self.room.get_untracked().is_empty()
        {
            return;
        }
        let frame = json!(["room:create", {
            "name": name, "description": "", "password": password, "isPublic": public,
            "roomType": "sync", "userName": self.username.get_untracked()
        }]);
        self.submit_room(format!("422{frame}"), Membership {
            id: String::new(), password, owner_token: String::new(),
        });
    }

    fn receive(&self, event: Event) {
        match event {
            Event::Ready => {
                self.status.set("可选择公开房间，或输入房间号".into());
                self.send("420[\"room:list\"]".into());
                if self.reconnects.get_untracked() > 0 {
                    if let Some(room) = self.membership.get_untracked() {
                        self.join_membership(room);
                    }
                }
            }
            Event::Acknowledged(0, list) => {
                self.rooms.set(
                    list.as_array()
                        .into_iter()
                        .flatten()
                        .filter_map(|room| Some(RoomListing {
                            id: room["id"].as_str().filter(|id| !id.is_empty())?.to_owned(),
                            name: room["name"].as_str()?.to_owned(),
                            screen: room["roomType"].as_str() == Some("screen"),
                        }))
                        .collect(),
                );
            }
            Event::Acknowledged(id @ (1 | 2), answer) => {
                self.waiting.set(false);
                if answer["success"].as_bool() != Some(true) {
                    self.membership.set(None);
                    self.reconnects.set(0);
                    self.status.set(
                        answer["error"]
                            .as_str()
                            .unwrap_or("无法加入房间")
                            .to_owned(),
                    );
                    return;
                }
                let room = &answer["room"];
                if room["roomType"].as_str() == Some("screen") {
                    let room_id = room["id"].as_str().filter(|id| !id.is_empty()).map(str::to_owned);
                    self.leave();
                    self.browser_room.set(room_id);
                    self.status.set("已退出原生连接。屏幕共享房间请在网页打开".into());
                    return;
                }
                let room_id = room["id"].as_str().unwrap_or_default().to_owned();
                let owner_token = room["ownerToken"].as_str().unwrap_or_default();
                let mut owns = id == 2;
                self.membership.update(|membership| {
                    if let Some(membership) = membership {
                        owns |= !membership.owner_token.is_empty() && membership.owner_token == owner_token;
                        membership.id = room_id.clone();
                        if id == 2 {
                            membership.owner_token = owner_token.to_owned();
                        } else if !owns {
                            membership.owner_token.clear();
                        }
                    }
                });
                self.owns.set(owns);
                self.room_id.set(room_id);
                let restored = self.reconnects.get_untracked() > 0;
                self.reconnects.set(0);
                self.room.set(
                    room["name"]
                        .as_str()
                        .filter(|name| !name.is_empty())
                        .unwrap_or("观影室")
                        .to_owned(),
                );
                self.status.set(if restored {
                    "已恢复观影室连接".into()
                } else if owns {
                    "房间已创建，可以选择影片".into()
                } else {
                    "已加入，等待房主播放".into()
                });
                self.feed.set(Feed::from_state(&room["currentState"]));
                if !owns {
                    self.live.set(LiveFeed::from_state(&room["currentState"]));
                }
            }
            Event::Update(name, payload) if !self.room.get_untracked().is_empty() => {
                match name.as_str() {
                    "play:change" | "play:update" => {
                        if let Some(mut next) = Feed::from_state(&payload) {
                            self.live.set(None);
                            next.seek = self
                                .feed
                                .get_untracked()
                                .map_or(0, |previous| previous.seek);
                            self.feed.set(Some(next));
                        }
                    }
                    "live:change" if !self.owns.get_untracked() => {
                        if let Some(next) = LiveFeed::from_state(&payload) {
                            self.feed.set(None);
                            let current = self.live.get_untracked();
                            if current.as_ref() != Some(&next) {
                                self.live.set(Some(next));
                            }
                        }
                    }
                    "play:seek" => {
                        if let Some(time) = finite_time(&payload) {
                            self.feed.update(|feed| {
                                if let Some(feed) = feed {
                                    feed.time = time;
                                    feed.seek = feed.seek.wrapping_add(1);
                                }
                            });
                        }
                    }
                    "play:play" | "play:pause" | "play:owner-left" => {
                        self.feed.update(|feed| {
                            if let Some(feed) = feed {
                                feed.playing = name == "play:play";
                            }
                        });
                    }
                    "chat:message" => {
                        if let Some(content) = payload["content"].as_str() {
                            let author = payload["userName"].as_str().unwrap_or_default();
                            self.chat.update(|messages| {
                                if messages.len() >= 60 {
                                    messages.remove(0);
                                }
                                messages
                                    .push((author.to_owned(), content.chars().take(500).collect()));
                            });
                        }
                    }
                    "state:cleared" => {
                        self.feed.set(None);
                        self.live.set(None);
                    }
                    "room:deleted" | "room:left" => {
                        self.membership.set(None);
                        self.reconnects.set(0);
                        self.owns.set(false);
                        self.room_id.set(String::new());
                        self.feed.set(None);
                        self.live.set(None);
                        self.room.set(String::new());
                        self.status.set("已离开观影室".into());
                    }
                    _ => {}
                }
            }
            _ => {}
        }
    }
}

type Request = tokio_tungstenite::tungstenite::handshake::client::Request;

fn connection(config: Transport, auth: &Value) -> Option<(Request, Value)> {
    let mut url = url::Url::parse(&config.endpoint).ok()?;
    let scheme = match url.scheme() {
        "https" | "wss" => "wss",
        "http" | "ws"
            if !config.external
                || auth["externalServerAuth"]
                    .as_str()
                    .is_none_or(str::is_empty) =>
        {
            "ws"
        }
        _ => return None,
    };
    if !url.username().is_empty() || url.password().is_some() || !url.has_host() {
        return None;
    }
    url.set_scheme(scheme).ok()?;
    url.set_path(PATH);
    url.set_query(Some("EIO=4&transport=websocket"));
    url.set_fragment(None);
    let mut request = url.as_str().into_client_request().ok()?;
    let mut namespace = json!({});
    if config.external {
        if let Some(token) = auth["externalServerAuth"]
            .as_str()
            .filter(|token| !token.is_empty())
        {
            request
                .headers_mut()
                .insert("Authorization", format!("Bearer {token}").parse().ok()?);
            namespace["token"] = json!(token);
        }
        if let Some(app) = auth["externalAppId"].as_str() {
            namespace["appId"] = json!(app);
        }
    }
    Some((request, namespace))
}

async fn transport(
    (request, namespace): (Request, Value),
    mut commands: async_channel::Receiver<String>,
    events: &mpsc::SyncSender<Event>,
) {
    let connect = tokio_tungstenite::connect_async(request);
    let Ok(Ok((mut socket, _))) = tokio::time::timeout(Duration::from_secs(12), connect).await
    else {
        return;
    };
    let mut connected = false;
    let mut deadline = tokio::time::Instant::now() + Duration::from_secs(12);
    let mut last_heartbeat = tokio::time::Instant::now();
    loop {
        tokio::select! {
            cmd = commands.recv() => {
                let Some(cmd) = cmd else { break; };
                if !connected || send_frame(&mut socket, cmd).await.is_err() { break; }
            }
            next = socket.next() => {
                let Some(Ok(message)) = next else { break; };
                match message {
                    Message::Text(raw) => {
                        let frame = raw.as_str();
                        let response = if frame.starts_with('0') {
                            Some(format!("40{namespace}"))
                        } else if let Some(ping) = frame.strip_prefix('2') {
                            Some(format!("3{ping}"))
                        } else {
                            None
                        };
                        if let Some(response) = response {
                            if send_frame(&mut socket, response).await.is_err() { break; }
                        }
                        if frame.starts_with("40") && !connected {
                            connected = true;
                            if events.try_send(Event::Ready).is_err() { break; }
                        } else if let Some(event) = packet(frame) {
                            if events.try_send(event).is_err() { break; }
                        } else if frame.starts_with("44") || frame == "41" || frame == "1" {
                            break;
                        }
                        deadline = tokio::time::Instant::now() + Duration::from_secs(50);
                    }
                    Message::Close(_) => break,
                    _ => {}
                }
            }
            _ = tokio::time::sleep_until(deadline) => break,
            _ = tokio::time::sleep_until(last_heartbeat + Duration::from_secs(15)) => {
                last_heartbeat = tokio::time::Instant::now();
                if connected && send_frame(&mut socket, "42[\"heartbeat\"]".into()).await.is_err() { break; }
            }
        }
    }
}

async fn send_frame<S>(socket: &mut S, text: String) -> Result<(), ()>
where
    S: futures_util::Sink<Message> + Unpin,
{
    tokio::time::timeout(
        Duration::from_secs(5),
        socket.send(Message::Text(text.into())),
    )
    .await
    .map_err(|_| ())?
    .map_err(|_| ())
}

fn packet(frame: &str) -> Option<Event> {
    if let Some(payload) = frame.strip_prefix("42") {
        let values = serde_json::from_str::<Vec<Value>>(payload).ok()?;
        let name = values.first()?.as_str()?.to_owned();
        return Some(Event::Update(
            name,
            values.get(1).cloned().unwrap_or_default(),
        ));
    }
    let ack = frame.strip_prefix("43")?;
    let boundary = ack.find('[')?;
    let id = ack[..boundary].parse().ok()?;
    let values = serde_json::from_str::<Vec<Value>>(&ack[boundary..]).ok()?;
    Some(Event::Acknowledged(id, values.into_iter().next()?))
}

pub fn page(
    controller: Controller,
    port: Signal<u16>,
    back: impl Fn() + Clone + 'static,
    scale: f32,
) -> impl IntoElement {
    let create_name = signal(String::new());
    let create_password = signal(String::new());
    let public_room = signal(true);
    let show_create = signal(false);
    let owns = controller.owns.clone();
    let room_id = controller.room_id.clone();
    let chat_room = controller.room.clone();
    let chat_controller = controller.clone();
    let choose_video = back.clone();
    let create = {
        let controller = controller.clone();
        let name = create_name.clone();
        let password = create_password.clone();
        let public = public_room.clone();
        move || {
            controller.create(
                name.get_untracked(),
                password.get_untracked(),
                public.get_untracked(),
            )
        }
    };
    let id = signal(String::new());
    let password = signal(String::new());
    let list = controller.rooms.clone();
    let browser_room = controller.browser_room.clone();
    let browser_available = controller.browser_room_url(None).is_some();
    let browser = controller.clone();
    let browser_list = controller.clone();
    let room = controller.room.clone();
    let joined = room.clone();
    let unjoined = room.clone();
    let status = controller.status.clone();
    let select = id.clone();
    let reconnect = controller.clone();
    let leave = controller.clone();
    nsh_core::element::reactive::cleanup(move || {
        if !leave.owns.get_untracked() {
            leave.leave();
        }
    });
    let join = {
        let controller = controller.clone();
        let id = id.clone();
        let password = password.clone();
        move || controller.join(id.get_untracked(), password.get_untracked())
    };
    let feed = controller.feed.clone();
    let tracks = feed.clone();
    let live_feed = controller.live.clone();
    let live_controller = controller.clone();
    let live_port = port.clone();
    let watch = controller.clone();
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
                .child(text("观影室").text_size(px(18.0 * scale))),
        )
        .child(when(
            {
                let room = unjoined.clone();
                move || room.get().is_empty()
            },
            {
                let toggle = show_create.clone();
                move || {
                    plain_button(
                        if toggle.get() {
                            "返回加入房间"
                        } else {
                            "创建房间"
                        },
                        scale,
                        {
                            let toggle = toggle.clone();
                            move || toggle.set(!toggle.get_untracked())
                        },
                    )
                }
            },
        ))
        .child(when(
            {
                let room = unjoined.clone();
                let show = show_create.clone();
                move || room.get().is_empty() && show.get()
            },
            move || {
                let choice = public_room.clone();
                let label = public_room.clone();
                view()
                    .gap_2()
                    .child(field(create_name.clone(), "房间名称", false))
                    .child(field(create_password.clone(), "房间密码（可留空）", true))
                    .child(
                        view()
                            .p_2()
                            .on_press(move || choice.set(!choice.get_untracked()))
                            .child(text(move || {
                                if label.get() {
                                    "公开房间"
                                } else {
                                    "仅房间号加入"
                                }
                            })),
                    )
                    .child(primary_button("创建同步房间", scale, create.clone()))
            },
        ))
        .child(when(
            move || owns.get(),
            move || {
                let room_id = room_id.clone();
                view()
                    .gap_2()
                    .child(text(move || format!("房间号 {}", room_id.get())))
                    .child(primary_button("选择影片", scale, choose_video.clone()))
            },
        ))
        .child(when(
            move || unjoined.get().is_empty() && !show_create.get(),
            move || {
                let select = select.clone();
                let browser_list = browser_list.clone();
                view()
                    .gap_2()
                    .child(field(id.clone(), "房间号", false))
                    .child(field(password.clone(), "房间密码（如有）", true))
                    .child(
                        view()
                            .flex_row()
                            .gap_2()
                            .child(primary_button("加入", scale, join.clone()))
                            .child(plain_button("重新连接", scale, {
                                let reconnect = reconnect.clone();
                                move || reconnect.open()
                            })),
                    )
                    .child(scroll().max_h(px(150.0)).child(view().child(each(
                        {
                            let list = list.clone();
                            move || list.get()
                        },
                        |row: &RoomListing| row.id.clone(),
                        move |row: ReadSignal<RoomListing>, _| {
                            let select = select.clone();
                            let browser_list = browser_list.clone();
                            view()
                                .p_2()
                                .child(when(move || !row.get().screen, move || {
                                    view().on_press(move || select.set(row.get_untracked().id))
                                        .child(text(move || row.get().name))
                                }))
                                .child(when(move || row.get().screen, move || {
                                    let browser = browser_list.clone();
                                    view().gap_1()
                                        .child(text(move || format!("{} · 屏幕共享", row.get().name)))
                                        .child(when(move || browser_available, move || {
                                            let browser = browser.clone();
                                            plain_button("在网页打开", scale, move || {
                                                browser.open_in_browser(Some(&row.get_untracked().id));
                                            })
                                        }))
                                }))
                        },
                    ))))
            },
        ))
        .child(when(
            move || browser_available && unjoined.get().is_empty(),
            move || {
                let browser = browser.clone();
                plain_button("网页观影室", scale, move || {
                    browser.open_in_browser(browser_room.get_untracked().as_deref());
                })
            },
        ))
        .child(when(move || !joined.get().is_empty(), {
            let controller = controller.clone();
            move || {
                let room = room.clone();
                let controller = controller.clone();
                view()
                    .flex_row()
                    .items_center()
                    .gap_2()
                    .child(text(move || room.get()))
                    .child(plain_button("退出房间", scale, move || {
                        controller.open()
                    }))
            }
        }))
        .child(when(
            move || feed.get().is_none() && live_feed.get().is_none(),
            move || {
                text({
                    let status = status.clone();
                    move || status.get()
                })
            },
        ))
        .child(each(
            move || live_feed.get().into_iter().collect::<Vec<_>>(),
            LiveFeed::key,
            move |row: ReadSignal<LiveFeed>, _| {
                live_player(live_controller.clone(), live_port.clone(), row.get_untracked())
            },
        ))
        .child(each(
            move || {
                tracks
                    .get()
                    .map(|track| vec![track.key()])
                    .unwrap_or_default()
            },
            |key: &(String, String, usize)| key.clone(),
            move |key: ReadSignal<(String, String, usize)>, _| {
                player(watch.clone(), port.clone(), key.get_untracked())
            },
        ))
        .child(when(
            move || !chat_room.get().is_empty(),
            move || chat_panel(chat_controller.clone(), scale),
        ))
}

async fn live_json(site: &str, token: &str, path: &str) -> Result<Value, String> {
    match api(site, token, path, "GET", None, true).await {
        Ok((200, body, _)) => serde_json::from_str(&body).map_err(|_| "站点直播数据无法读取".into()),
        Ok((403, _, _)) => Err("当前账号没有直播权限".into()),
        Err(ApiError::AuthExpired) => Err("登录已过期".into()),
        _ => Err("无法读取站点直播线路".into()),
    }
}

async fn resolve_live(site: &str, token: &str, feed: &LiveFeed) -> Result<String, String> {
    // Room messages only identify the station. Resolve playback URLs through the viewer's account.
    if let Some((platform, room_id)) = feed.locator.split_once(':').filter(|(platform, room_id)| {
        !platform.is_empty() && !room_id.is_empty() && !room_id.starts_with("//")
            && platform.bytes().all(|byte| byte.is_ascii_alphanumeric() || matches!(byte, b'-' | b'_'))
    }) {
        let sources = live_json(site, token, "/api/web-live/sources").await?;
        let exists = sources.as_array().into_iter().flatten().any(|source| {
            source["key"].as_str() == Some(feed.id.as_str())
                && source["platform"].as_str() == Some(platform)
                && (source["roomId"].as_str() == Some(room_id)
                    || source["roomId"].as_u64().is_some_and(|id| id.to_string() == room_id))
        });
        if !exists { return Err("当前站点没有该网络直播房间".into()); }
        let path = format!("/api/web-live/stream?platform={}&roomId={}",
            search::encode_component(platform), search::encode_component(room_id));
        let response = live_json(site, token, &path).await?;
        return response["url"].as_str()
            .filter(|url| url.starts_with("/api/web-live/proxy/proxy.m3u8?"))
            .map(|url| format!("{}{url}", site.trim_end_matches('/')))
            .ok_or_else(|| "该房间没有原生播放器可用的 HLS 线路".into());
    }
    let (source, _) = feed.id.rsplit_once('-')
        .filter(|(key, index)| !key.is_empty() && index.parse::<usize>().is_ok())
        .ok_or("无法识别观影室直播频道")?;
    let sources = live_json(site, token, "/api/live/sources").await?;
    if !sources["data"].as_array().into_iter().flatten()
        .any(|entry| entry["key"].as_str() == Some(source))
    {
        return Err("当前站点没有该电视直播源".into());
    }
    let path = format!("/api/live/channels?source={}", search::encode_component(source));
    let response = live_json(site, token, &path).await?;
    response["data"].as_array().into_iter().flatten()
        .filter(|channel| channel["id"].as_str() == Some(feed.id.as_str()))
        .filter_map(|channel| live::playable_url(channel["url"].as_str()?))
        .next().ok_or_else(|| "当前站点没有该电视直播频道".into())
}

fn live_player(controller: Controller, port: Signal<u16>, feed: LiveFeed) -> impl IntoElement {
    let status = signal("正在加载观影室直播…".to_owned());
    let stream = signal(None::<String>);
    let alive = Rc::new(std::cell::Cell::new(true));
    nsh_core::element::reactive::cleanup({
        let alive = alive.clone();
        move || alive.set(false)
    });
    let site = controller.site.get_untracked();
    let token = controller.token.get_untracked();
    let title = feed.name.clone();
    let timeout_alive = alive.clone();
    bg_bounded(async move {
        let result = resolve_live(&site, &token, &feed).await;
        if !alive.get() { return; }
        match result {
            Ok(url) => {
                status.set(String::new());
                stream.set(Some(url));
            }
            Err(reason) => status.set(reason),
        }
    }, move || {
        if timeout_alive.get() { status.set("读取观影室直播超时".into()); }
    });
    view().flex_1().gap_2()
        .child(text(title))
        .child(text(move || status.get()))
        .child(when(move || stream.get().is_some() && port.get() != 0, move || {
            video(move || format!("http://127.0.0.1:{}/a.m3u8?u={}",
                port.get(), search::encode_component(&stream.get().unwrap_or_default())))
                .flex_1().controls(false).paused(false)
                .on_error(move |_: &str| status.set("观影室直播播放失败".into()))
        }))
}

fn chat_panel(controller: Controller, scale: f32) -> impl IntoElement {
    let draft = signal(String::new());
    let messages = controller.chat.clone();
    let send = move || {
        let value = draft.get_untracked();
        let content = value.trim();
        if content.is_empty() || content.chars().count() > 500 {
            return;
        }
        let frame = json!(["chat:message", { "content": content, "type": "text" }]);
        if controller.send(format!("42{frame}")) {
            draft.set(String::new());
        }
    };
    view()
        .gap_2()
        .child(scroll().max_h(px(86.0)).child(text(move || {
            messages
                .get()
                .iter()
                .rev()
                .take(12)
                .rev()
                .map(|(author, content)| format!("{author}：{content}"))
                .collect::<Vec<_>>()
                .join("\n")
        })))
        .child(
            view()
                .flex_row()
                .gap_2()
                .child(
                    input()
                        .flex_1()
                        .placeholder("房间消息")
                        .value(move || draft.get())
                        .on_change(move |value: &str| draft.set(value.to_owned()))
                        .on_submit({
                            let send = send.clone();
                            move |_: &str| send()
                        }),
                )
                .child(plain_button("发送", scale, send)),
        )
}

fn field(value: Signal<String>, label: &'static str, masked: bool) -> impl IntoElement {
    input()
        .placeholder(label)
        .masked(masked)
        .value({
            let value = value.clone();
            move || value.get()
        })
        .on_change(move |text: &str| value.set(text.to_owned()))
}

fn player(
    controller: Controller,
    port: Signal<u16>,
    key: (String, String, usize),
) -> impl IntoElement {
    let source = signal(None::<String>);
    let failure = signal(String::new());
    let site = controller.site.get_untracked();
    let token = controller.token.get_untracked();
    let output = source.clone();
    let error = failure.clone();
    let timeout = failure.clone();
    let video_feed = controller.feed.clone();
    let resolve_key = key.clone();
    bg_bounded(
        async move {
            let (provider, id, episode) = &resolve_key;
            let path = format!(
                "/api/detail?source={}&id={}",
                search::encode_component(provider),
                search::encode_component(id)
            );
            let result = api(&site, &token, &path, "GET", None, true).await;
            if video_feed.get_untracked().as_ref().map(Feed::key) != Some(resolve_key.clone()) {
                return;
            }
            let link = match result {
                Ok((200, body, _)) => serde_json::from_str::<Value>(&body).ok().and_then(|value| {
                    let raw = value["episodes"].get(*episode)?.as_str()?;
                    let url = url::Url::parse(raw).ok()?;
                    (matches!(url.scheme(), "http" | "https")
                        && url.has_host()
                        && url.username().is_empty()
                        && url.password().is_none())
                    .then(|| url.to_string())
                }),
                _ => None,
            };
            if let Some(link) = link {
                output.set(Some(link));
            } else {
                error.set("当前账号无法读取房主的影片或分集".into());
            }
        },
        move || timeout.set("加载观影室影片超时".into()),
    );
    let feed = controller.feed.clone();
    let title = feed.clone();
    let playing = feed.clone();
    let speed = feed.clone();
    let shown = source.clone();
    let error = failure.clone();
    let hint = failure.clone();
    view()
        .flex_1()
        .gap_2()
        .child(text(move || {
            title.get().map(|video| video.title).unwrap_or_default()
        }))
        .child(when(
            {
                let failure = failure.clone();
                move || !failure.get().is_empty()
            },
            move || {
                text({
                    let error = error.clone();
                    move || error.get()
                })
            },
        ))
        .child(when(
            move || shown.get().is_some(),
            move || {
                let source = source.clone();
                let feed = feed.clone();
                let playing = playing.clone();
                let speed = speed.clone();
                let port = port.clone();
                let hint = hint.clone();
                let handle = nsh_core::element::element_ref();
                let loaded = signal(false);
                let position = signal(0.0_f64);
                let last_seek = signal(None::<u64>);
                effect({
                    let handle = handle.clone();
                    let loaded = loaded.clone();
                    let feed = feed.clone();
                    let position = position.clone();
                    move || {
                        let state = feed.get();
                        if !loaded.get() {
                            return;
                        }
                        if let Some(state) = state {
                            if last_seek.get_untracked() != Some(state.seek)
                                || (position.get_untracked() - state.time).abs() > 2.0
                            {
                                last_seek.set(Some(state.seek));
                                handle.seek(state.time);
                            }
                        }
                    }
                });
                video(move || {
                    let url = source.get().unwrap_or_default();
                    format!(
                        "http://127.0.0.1:{}/a.m3u8?u={}",
                        port.get(),
                        search::encode_component(&url)
                    )
                })
                .flex_1()
                .controls(false)
                .paused(move || !playing.get().is_some_and(|video| video.playing))
                .rate(move || speed.get().map_or(1.0, |video| video.rate))
                .element_ref(&handle)
                .on_load(move |_: &nsh_core::element::VideoInfo| loaded.set(true))
                .on_progress(move |event: &nsh_core::element::VideoProgress| {
                    position.set(event.current_time as f64);
                })
                .on_error(move |_: &str| hint.set("观影室影片播放失败".into()))
            },
        ))
}
