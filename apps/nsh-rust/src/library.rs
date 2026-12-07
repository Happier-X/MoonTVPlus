//! Batch 6: the site's own favorites and play records, plus the home
//! continue-watching row they feed.
use super::*;

#[derive(Clone, PartialEq, Default)]
pub struct FavoriteItem {
    pub key: String,
    pub title: String,
    pub cover: String,
    pub year: String,
    pub source_name: String,
    pub total_episodes: i64,
    pub save_time: f64,
    /// Episode from the matching play record, when the site has one.
    pub current_episode: Option<i64>,
}

impl FavoriteItem {
    fn movie(&self) -> Movie {
        Movie {
            id: self.key.clone(),
            title: self.title.clone(),
            poster: self.cover.clone(),
            year: self.year.clone(),
            ..Movie::default()
        }
    }
}

/// A continue-watching row built from play records; shared with the history
/// page so clearing there removes the home row too. `counts` holds the fresh
/// episode count read for a record's source after the records loaded.
pub fn history_row(records: &[History], counts: &[(String, i64)]) -> Option<Row> {
    let mut seen: Vec<String> = Vec::new();
    let items: Vec<Movie> = records
        .iter()
        .filter(|item| {
            if seen.iter().any(|title| title == &item.title) {
                false
            } else {
                seen.push(item.title.clone());
                true
            }
        })
        .map(|item| {
            // Same numbers as the web card: the newer of the stored total and
            // the count the source reports now, and the episodes gained since.
            let fresh = counts.iter().find(|(key, _)| key == &item.key)
                .map(|(_, count)| *count).unwrap_or(0);
            let episodes = fresh.max(item.total_episodes);
            Movie {
                id: item.key.clone(),
                title: item.title.clone(),
                poster: item.cover.clone(),
                rate: String::new(),
                year: item.year.clone(),
                progress: if item.total_time > 0.0 {
                    (item.play_time / item.total_time).clamp(0.0, 1.0)
                } else {
                    0.0
                },
                source_name: item.source_name.clone(),
                elapsed: human_time(item.play_time),
                new_episodes: item.new_episodes.max(episodes - item.total_episodes),
                resume: Some(item.clone()),
                release_date: None,
            }
        })
        .collect();
    if items.is_empty() {
        None
    } else {
        Some(Row {
            id: "history".to_owned(),
            title: "继续观看".to_owned(),
            kind: "history".to_owned(),
            items,
        })
    }
}

fn record_movie(item: &History) -> Movie {
    Movie {
        resume: Some(item.clone()),
        id: item.key.clone(),
        title: item.title.clone(),
        poster: item.cover.clone(),
        year: item.year.clone(),
        ..Movie::default()
    }
}

#[derive(Clone)]
pub struct Controller {
    pub favorites: Signal<Vec<FavoriteItem>>,
    pub records: Signal<Vec<History>>,
    pub favorites_loading: Signal<bool>,
    pub records_loading: Signal<bool>,
    pub favorites_error: Signal<String>,
    pub records_error: Signal<String>,
    pub clearing: Signal<bool>,
    /// Shared confirmation dialog the app renders: "", "favorites",
    /// "records" or "logout".
    pub confirm: Signal<&'static str>,
    pub overlay: Signal<&'static str>,
    pub overlay_origin: Signal<&'static str>,
    pub overlay_offset: Signal<f32>,
    pub account_origin: Signal<&'static str>,
    pub notification_origin: Signal<&'static str>,
    // 修改密码
    pub new_password: Signal<String>,
    pub repeat_password: Signal<String>,
    pub password_busy: Signal<bool>,
    pub password_error: Signal<String>,
    // 登录设备
    pub devices: Signal<Vec<Device>>,
    pub devices_loading: Signal<bool>,
    pub devices_error: Signal<String>,
    /// Token id being revoked, so that row alone shows the wait.
    pub revoking: Signal<String>,
    /// The app-wide toast.
    message: Signal<String>,
    server: Signal<String>,
    token: Signal<String>,
    username: Signal<String>,
    page: Signal<&'static str>,
    port: Signal<u16>,
    /// The home signals, kept in step so a clear/removal is visible there.
    home_history: Signal<Vec<History>>,
    home_rows: Signal<Vec<Row>>,
}

impl Controller {
    pub fn new(
        server: Signal<String>,
        token: Signal<String>,
        username: Signal<String>,
        page: Signal<&'static str>,
        port: Signal<u16>,
        home_history: Signal<Vec<History>>,
        home_rows: Signal<Vec<Row>>,
        confirm: Signal<&'static str>,
        message: Signal<String>,
    ) -> Self {
        Self {
            favorites: signal(Vec::new()),
            records: signal(Vec::new()),
            favorites_loading: signal(false),
            records_loading: signal(false),
            favorites_error: signal(String::new()),
            records_error: signal(String::new()),
            clearing: signal(false),
            confirm,
            new_password: signal(String::new()),
            repeat_password: signal(String::new()),
            password_busy: signal(false),
            password_error: signal(String::new()),
            devices: signal(Vec::new()),
            devices_loading: signal(false),
            devices_error: signal(String::new()),
            revoking: signal(String::new()),
            message,
            overlay: signal(""),
            overlay_origin: signal("home"),
            overlay_offset: signal(0.0),
            account_origin: signal("home"),
            notification_origin: signal("me"),
            server,
            token,
            username,
            page,
            port,
            home_history,
            home_rows,
        }
    }

    fn accept_token(&self, next: Option<String>) {
        if let Some(next) = next {
            save_session(&self.server.get(), &self.username.get(), &next);
            self.token.set(next.clone());
            if let Ok(port) = proxy::ensure(self.server.get(), next) {
                self.port.set(port);
            }
        }
    }

    fn fail(&self, error: ApiError) -> String {
        match error {
            ApiError::AuthExpired => {
                clear_session();
                self.token.set(String::new());
                self.port.set(0);
                self.overlay.set("");
                self.page.set("login");
                "登录已过期，请重新登录".to_owned()
            }
            ApiError::Network(message) => format!("网络错误：{message}"),
        }
    }

    pub fn open_me(&self) {
        let origin = self.page.get_untracked();
        if origin != "me" {
            self.account_origin.set(origin);
        }
        self.overlay.set("");
        self.notification_origin.set("me");
        self.page.set("me");
        self.confirm.set("");
        self.load_favorites(None);
        self.load_records(None);
    }

    /// Opens the shared confirmation dialog for a clear action.
    pub fn request_clear(&self, kind: &'static str) {
        self.confirm.set(kind);
    }

    /// Drops per-account data, for logout.
    pub fn reset(&self) {
        self.favorites.set(Vec::new());
        self.records.set(Vec::new());
        self.favorites_error.set(String::new());
        self.records_error.set(String::new());
        self.confirm.set("");
        self.overlay.set("");
        self.account_origin.set("home");
        self.notification_origin.set("me");
        self.new_password.set(String::new());
        self.repeat_password.set(String::new());
        self.password_error.set(String::new());
        self.devices.set(Vec::new());
        self.devices_error.set(String::new());
        self.revoking.set(String::new());
        self.home_history.set(Vec::new());
        self.home_rows
            .set(self.home_rows.get().into_iter().filter(|row| row.kind != "history").collect());
    }

    pub fn open_password(&self) {
        self.page.set("password");
        self.confirm.set("");
        self.new_password.set(String::new());
        self.repeat_password.set(String::new());
        self.password_error.set(String::new());
    }

    /// `POST /api/change-password { newPassword }`. The site signs every other
    /// device of this account out on success, so the app says so.
    pub fn submit_password(&self) {
        if self.password_busy.get() {
            return;
        }
        let password = self.new_password.get();
        let repeat = self.repeat_password.get();
        if password.len() < 6 {
            self.password_error.set("新密码至少 6 位".to_owned());
            return;
        }
        if password != repeat {
            self.password_error.set("两次输入的新密码不一致".to_owned());
            return;
        }
        self.password_error.set(String::new());
        self.password_busy.set(true);
        let this = self.clone();
        bg_bounded(async move {
            let body = serde_json::json!({ "newPassword": password }).to_string();
            let result = api(
                &this.server.get(),
                &this.token.get(),
                "/api/change-password",
                "POST",
                Some(body),
                true,
            )
            .await;
            this.password_busy.set(false);
            match result {
                Ok((200..=299, _, next)) => {
                    this.accept_token(next);
                    this.new_password.set(String::new());
                    this.repeat_password.set(String::new());
                    this.page.set("me");
                    this.message.set("密码已修改，其他设备已退出登录".to_owned());
                }
                Ok((status, body, _)) => {
                    let reason = serde_json::from_str::<serde_json::Value>(&body)
                        .ok()
                        .and_then(|value| {
                            value.get("error").and_then(|it| it.as_str()).map(str::to_owned)
                        })
                        .unwrap_or_else(|| format!("修改失败（HTTP {status}）"));
                    this.password_error.set(reason);
                }
                Err(_) => this.password_error.set("网络异常，请稍后重试".to_owned()),
            }
        }, || {});
    }

    pub fn open_devices(&self) {
        self.page.set("devices");
        self.confirm.set("");
        self.devices.set(Vec::new());
        self.load_devices();
    }

    /// `GET /api/auth/devices`.
    pub fn load_devices(&self) {
        if self.devices_loading.get() {
            return;
        }
        self.devices_loading.set(true);
        self.devices_error.set(String::new());
        let this = self.clone();
        bg_bounded(async move {
            let result = api(
                &this.server.get(),
                &this.token.get(),
                "/api/auth/devices",
                "GET",
                None,
                true,
            )
            .await;
            this.devices_loading.set(false);
            match result {
                Ok((200, body, next)) => {
                    this.accept_token(next);
                    this.devices.set(parse_devices(&body));
                }
                Ok((401, _, _)) => this.devices_error.set("登录已过期，请重新登录".to_owned()),
                Ok((status, _, _)) => this.devices_error.set(format!("加载失败（HTTP {status}）")),
                Err(_) => this.devices_error.set("网络异常，请稍后重试".to_owned()),
            }
        }, || {});
    }

    /// `DELETE /api/auth/devices { tokenId }`.
    pub fn revoke_device(&self, token_id: String) {
        if !self.revoking.get().is_empty() {
            return;
        }
        self.revoking.set(token_id.clone());
        let this = self.clone();
        bg_bounded(async move {
            let body = serde_json::json!({ "tokenId": token_id }).to_string();
            let result = api(
                &this.server.get(),
                &this.token.get(),
                "/api/auth/devices",
                "DELETE",
                Some(body),
                true,
            )
            .await;
            this.revoking.set(String::new());
            match result {
                Ok((200..=299, _, next)) => {
                    this.accept_token(next);
                    this.load_devices();
                }
                Ok((status, _, _)) => this.devices_error.set(format!("撤销失败（HTTP {status}）")),
                Err(_) => this.devices_error.set("网络异常，请稍后重试".to_owned()),
            }
        }, || {});
    }

    /// `POST /api/auth/devices` signs every device out; the caller then drops
    /// this session locally.
    pub fn logout_all(&self) {
        let this = self.clone();
        bg_bounded(async move {
            let _ = api(
                &this.server.get(),
                &this.token.get(),
                "/api/auth/devices",
                "POST",
                None,
                true,
            )
            .await;
        }, || {});
    }

    pub fn open_favorites(&self) {
        self.overlay_origin.set(self.page.get_untracked());
        self.overlay_offset.set(0.0);
        self.overlay.set("favorites");
        self.confirm.set("");
        self.load_favorites(None);
    }

    pub fn open_history(&self) {
        self.overlay_origin.set(self.page.get_untracked());
        self.overlay_offset.set(0.0);
        self.overlay.set("history");
        self.confirm.set("");
        self.load_records(None);
    }

    /// `GET /api/favorites` (all) plus `GET /api/playrecords`, whose episode
    /// numbers the favorites list shows like the web panel does.
    pub fn load_favorites(&self, notice: Option<String>) {
        if self.favorites_loading.get() {
            return;
        }
        self.favorites_loading.set(true);
        self.favorites_error.set(String::new());
        let this = self.clone();
        let timeout = self.clone();
        bg_bounded(async move {
            let server = this.server.get();
            let token = this.token.get();
            let favorites = api(&server, &token, "/api/favorites", "GET", None, true).await;
            let records = api(&server, &token, "/api/playrecords", "GET", None, true).await;
            this.favorites_loading.set(false);
            match favorites {
                Ok((status, body, next)) => {
                    this.accept_token(next);
                    if status == 401 {
                        this.favorites_error.set("登录已过期，请重新登录".to_owned());
                        return;
                    }
                    if status != 200 {
                        this.favorites_error
                            .set(format!("加载收藏失败（HTTP {status}），请重试"));
                        return;
                    }
                    let record_body = match records {
                        Ok((_, body, next)) => {
                            this.accept_token(next);
                            body
                        }
                        Err(_) => String::new(),
                    };
                    this.favorites.set(parse_favorites(&body, &record_body));
                    this.favorites_error.set(notice.unwrap_or_default());
                }
                Err(error) => {
                    let message = this.fail(error);
                    this.favorites_error.set(message);
                }
            }
        }, move || {
            timeout.favorites_loading.set(false);
            timeout.favorites_error.set(format!("加载收藏{TIMEOUT_ERROR}"));
        });
    }

    /// `GET /api/playrecords`, newest first.
    pub fn load_records(&self, notice: Option<String>) {
        if self.records_loading.get() {
            return;
        }
        self.records_loading.set(true);
        self.records_error.set(String::new());
        let this = self.clone();
        let timeout = self.clone();
        bg_bounded(async move {
            let result = api(
                &this.server.get(),
                &this.token.get(),
                "/api/playrecords",
                "GET",
                None,
                true,
            )
            .await;
            this.records_loading.set(false);
            match result {
                Ok((status, body, next)) => {
                    this.accept_token(next);
                    if status == 401 {
                        this.records_error.set("登录已过期，请重新登录".to_owned());
                        return;
                    }
                    if status != 200 {
                        this.records_error
                            .set(format!("加载播放记录失败（HTTP {status}），请重试"));
                        return;
                    }
                    this.records.set(parse_history(&body));
                    this.sync_home();
                    this.records_error.set(notice.unwrap_or_default());
                }
                Err(error) => {
                    let message = this.fail(error);
                    this.records_error.set(message);
                }
            }
        }, move || {
            timeout.records_loading.set(false);
            timeout.records_error.set(format!("加载记录{TIMEOUT_ERROR}"));
        });
    }

    fn sync_home(&self) {
        let records = self.records.get();
        self.home_history.set(records.clone());
        let mut rows = self.home_rows.get();
        if rows.is_empty() {
            return;
        }
        rows.retain(|row| row.kind != "history");
        if let Some(row) = history_row(&records, &[]) {
            rows.insert(0, row);
        }
        self.home_rows.set(rows);
    }

    /// `DELETE /api/favorites?key=source+id`.
    pub fn remove_favorite(&self, key: String) {
        if key.is_empty() || self.clearing.get() {
            return;
        }
        self.clearing.set(true);
        let previous = self.favorites.get();
        self.favorites.set(
            self.favorites
                .get()
                .into_iter()
                .filter(|item| item.key != key)
                .collect(),
        );
        let this = self.clone();
        let timeout = self.clone();
        bg_bounded(async move {
            let path = format!("/api/favorites?key={}", urlencoding::encode(&key));
            let result = api(
                &this.server.get(),
                &this.token.get(),
                &path,
                "DELETE",
                None,
                true,
            )
            .await;
            this.clearing.set(false);
            match result {
                Ok((200..=299, _, next)) => this.accept_token(next),
                Ok((status, body, _)) => {
                    eprintln!("favorite delete HTTP {status}: {body}");
                    this.load_favorites(Some(format!("取消收藏失败（HTTP {status}），请重试")));
                }
                Err(error) => {
                    let message = this.fail(error);
                    this.load_favorites(Some(message));
                }
            }
        }, move || {
            timeout.clearing.set(false);
            timeout.favorites.set(previous);
            timeout.favorites_error.set(format!("取消收藏{TIMEOUT_ERROR}；结果未确认，点击重试刷新列表"));
        });
    }

    /// `DELETE /api/favorites` with no key clears everything.
    pub fn clear_favorites(&self) {
        if self.favorites.get().is_empty() || self.clearing.get() {
            return;
        }
        self.clearing.set(true);
        let previous = self.favorites.get();
        self.favorites.set(Vec::new());
        let this = self.clone();
        let timeout = self.clone();
        bg_bounded(async move {
            let result = api(
                &this.server.get(),
                &this.token.get(),
                "/api/favorites",
                "DELETE",
                Some("{}".to_owned()),
                true,
            )
            .await;
            this.clearing.set(false);
            match result {
                Ok((200..=299, _, next)) => this.accept_token(next),
                Ok((status, body, _)) => {
                    eprintln!("favorites clear HTTP {status}: {body}");
                    this.load_favorites(Some(format!("清空收藏失败（HTTP {status}），请重试")));
                }
                Err(error) => {
                    let message = this.fail(error);
                    this.load_favorites(Some(message));
                }
            }
        }, move || {
            timeout.clearing.set(false);
            timeout.favorites.set(previous);
            timeout.favorites_error.set(format!("清空收藏{TIMEOUT_ERROR}；结果未确认，点击重试刷新列表"));
        });
    }

    /// `DELETE /api/playrecords?key=source+id`.
    pub fn remove_record(&self, key: String) {
        if key.is_empty() || self.clearing.get() {
            return;
        }
        self.clearing.set(true);
        let previous = self.records.get();
        let previous_home = self.home_history.get();
        let previous_rows = self.home_rows.get();
        self.records.set(
            self.records
                .get()
                .into_iter()
                .filter(|item| item.key != key)
                .collect(),
        );
        self.sync_home();
        let this = self.clone();
        let timeout = self.clone();
        bg_bounded(async move {
            let path = format!("/api/playrecords?key={}", urlencoding::encode(&key));
            let result = api(
                &this.server.get(),
                &this.token.get(),
                &path,
                "DELETE",
                None,
                true,
            )
            .await;
            this.clearing.set(false);
            match result {
                Ok((200..=299, _, next)) => this.accept_token(next),
                Ok((status, body, _)) => {
                    eprintln!("record delete HTTP {status}: {body}");
                    this.load_records(Some(format!("删除记录失败（HTTP {status}），请重试")));
                }
                Err(error) => {
                    let message = this.fail(error);
                    this.load_records(Some(message));
                }
            }
        }, move || {
            timeout.clearing.set(false);
            timeout.records.set(previous);
            timeout.home_history.set(previous_home);
            timeout.home_rows.set(previous_rows);
            timeout.records_error.set(format!("删除记录{TIMEOUT_ERROR}；结果未确认，点击重试刷新列表"));
        });
    }

    /// `DELETE /api/playrecords` with the visible keys, as the site does.
    pub fn clear_records(&self) {
        if self.clearing.get() {
            return;
        }
        let mut keys: Vec<String> = self
            .records
            .get()
            .iter()
            .map(|item| item.key.clone())
            .collect();
        for item in self.home_history.get() {
            if !keys.contains(&item.key) {
                keys.push(item.key.clone());
            }
        }
        if keys.is_empty() {
            self.records.set(Vec::new());
            self.sync_home();
            return;
        }
        self.clearing.set(true);
        let previous = self.records.get();
        let previous_home = self.home_history.get();
        let previous_rows = self.home_rows.get();
        self.records.set(Vec::new());
        self.sync_home();
        let this = self.clone();
        let timeout = self.clone();
        bg_bounded(async move {
            let body = serde_json::json!({ "keys": keys }).to_string();
            let result = api(
                &this.server.get(),
                &this.token.get(),
                "/api/playrecords",
                "DELETE",
                Some(body),
                true,
            )
            .await;
            this.clearing.set(false);
            match result {
                Ok((200..=299, _, next)) => this.accept_token(next),
                Ok((status, body, _)) => {
                    eprintln!("records clear HTTP {status}: {body}");
                    this.load_records(Some(format!("清空记录失败（HTTP {status}），请重试")));
                }
                Err(error) => {
                    let message = this.fail(error);
                    this.load_records(Some(message));
                }
            }
        }, move || {
            timeout.clearing.set(false);
            timeout.records.set(previous);
            timeout.home_history.set(previous_home);
            timeout.home_rows.set(previous_rows);
            timeout.records_error.set(format!("清空记录{TIMEOUT_ERROR}；结果未确认，点击重试刷新列表"));
        });
    }
}

/// Favorites keyed `source+id`, newest first; the matching play record adds
/// the episode number the web list shows.
/// One signed-in device, from `/api/auth/devices`.
#[derive(Clone, PartialEq, Default)]
pub struct Device {
    pub token_id: String,
    pub info: String,
    /// Milliseconds since the epoch.
    pub last_used: i64,
    pub current: bool,
}

/// `{ devices: [{ tokenId, deviceInfo, lastUsed, isCurrent }] }`.
fn parse_devices(body: &str) -> Vec<Device> {
    let Ok(value) = serde_json::from_str::<serde_json::Value>(body) else {
        return Vec::new();
    };
    let Some(items) = value.get("devices").and_then(|it| it.as_array()) else {
        return Vec::new();
    };
    items
        .iter()
        .filter_map(|item| {
            let token_id = item.get("tokenId").and_then(|it| it.as_str())?.trim().to_owned();
            if token_id.is_empty() {
                return None;
            }
            let info = item
                .get("deviceInfo")
                .and_then(|it| it.as_str())
                .unwrap_or_default()
                .trim()
                .to_owned();
            Some(Device {
                token_id,
                info: if info.is_empty() { "未知设备".to_owned() } else { info },
                last_used: item.get("lastUsed").and_then(|it| it.as_i64()).unwrap_or(0),
                current: item.get("isCurrent").and_then(|it| it.as_bool()).unwrap_or(false),
            })
        })
        .collect()
}

/// "刚刚使用 / 3 小时前使用 / 2 天前使用" for a device.
fn device_when(last_used: i64) -> String {
    if last_used <= 0 {
        return String::new();
    }
    let now = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|it| it.as_millis() as i64)
        .unwrap_or(0);
    let minutes = (now - last_used).max(0) / 60_000;
    match minutes {
        0 => "刚刚使用".to_owned(),
        m if m < 60 => format!("{m} 分钟前使用"),
        m if m < 60 * 24 => format!("{} 小时前使用", m / 60),
        m => format!("{} 天前使用", m / (60 * 24)),
    }
}

fn parse_favorites(favorites: &str, records: &str) -> Vec<FavoriteItem> {
    let Ok(json) = serde_json::from_str::<serde_json::Value>(favorites) else {
        return Vec::new();
    };
    let Some(map) = json.as_object() else {
        return Vec::new();
    };
    let saved = serde_json::from_str::<serde_json::Value>(records).unwrap_or_default();
    let mut list: Vec<FavoriteItem> = map
        .iter()
        .map(|(key, value)| FavoriteItem {
            key: key.clone(),
            title: value["title"].as_str().unwrap_or_default().to_owned(),
            cover: value["cover"].as_str().unwrap_or_default().to_owned(),
            year: value["year"].as_str().unwrap_or_default().to_owned(),
            source_name: value["source_name"].as_str().unwrap_or_default().to_owned(),
            total_episodes: value["total_episodes"].as_i64().unwrap_or(0),
            save_time: value["save_time"].as_f64().unwrap_or(0.0),
            current_episode: saved[key.as_str()]["index"].as_i64(),
        })
        .filter(|item| !item.title.is_empty())
        .collect();
    list.sort_by(|a, b| {
        b.save_time
            .partial_cmp(&a.save_time)
            .unwrap_or(std::cmp::Ordering::Equal)
    });
    list
}

fn page_header(
    title: &'static str,
    back: impl Fn() + Clone + 'static,
    scale: f32,
) -> impl IntoElement {
    view()
        .flex_row()
        .items_center()
        .gap(px(8.0 * scale))
        .px(px(12.0 * scale))
        .py(px(8.0 * scale))
        .child(
            view()
                .w(px(44.0))
                .h(px(44.0))
                .rounded(px(8.0 * scale))
                .items_center()
                .justify_center()
                .on_press(back)
                .child(
                    image(ICON_CHEVRON)
                        .w(px(20.0 * scale))
                        .h(px(20.0 * scale))
                        .rotate(deg(180.0))
                        .tint_color(move || theme().foreground),
                ),
        )
        .child(
            text(title)
                .flex_1()
                .text_size(px(18.0 * scale))
                .font_weight(nsh_core::element::FontWeight::SEMIBOLD),
        )
}

fn state_note(message: impl Fn() -> String + 'static, scale: f32) -> impl IntoElement {
    view().items_center().py(px(48.0 * scale)).child(
        text(message)
            .text_size(px(14.0 * scale))
            .text_color(move || theme().muted_foreground),
    )
}

fn retry_button(run: impl Fn() + Clone + 'static, scale: f32) -> impl IntoElement {
    view()
        .px(px(16.0 * scale))
        .py(px(8.0 * scale))
        .rounded(px(8.0 * scale))
        .bg(BRAND)
        .on_press(move || run())
        .child(
            text("重试")
                .text_size(px(14.0 * scale))
                .text_color(rgb(0xffffff)),
        )
}

/// "清空" opens the app-wide confirmation dialog; the dialog runs the clear.
fn clear_button(kind: &'static str, controller: Controller, scale: f32) -> impl IntoElement {
    view()
        .h(px(44.0)).justify_center().px(px(10.0 * scale))
        .py(px(6.0 * scale))
        .rounded(px(8.0 * scale))
        .on_press(move || controller.request_clear(kind))
        .child(
            text("清空")
                .text_size(px(13.0 * scale))
                .text_color(move || theme().muted_foreground),
        )
}

fn panel_poster_width() -> f32 {
    poster_width(mobile_width() - 4.0 * CONTENT_GUTTER)
}

fn library_panel(
    title: &'static str,
    kind: &'static str,
    controller: Controller,
    close: impl Fn() + Clone + 'static,
    scale: f32,
    content: impl IntoElement,
) -> impl IntoElement {
    let dismiss = close.clone();
    let offset = controller.overlay_offset.clone();
    let vertical_margin = || {
        let insets = safe_area();
        ((window().height.0 - insets.top.0 - insets.bottom.0) * 0.05).max(16.0)
    };
    view().absolute().inset_0()
        .child(view().absolute().inset_0().bg(rgba(0x00000080)).on_press(dismiss))
        .child(view().absolute().top(move || px(vertical_margin())).bottom(move || px(vertical_margin()))
            .left(px(CONTENT_GUTTER)).right(px(CONTENT_GUTTER))
            .rounded(px(16.0)).overflow_hidden().bg(move || theme().background)
            .child(view().flex_row().h(px(52.0)).px_4().items_center()
                .border_b(px(1.0)).border_color(move || theme().border)
                .child(text(title).flex_1().number_of_lines(1)
                    .font_weight(nsh_core::element::FontWeight::SEMIBOLD))
                .child(clear_button(kind, controller, scale))
                .child(view().w(px(44.0)).h(px(44.0)).items_center().justify_center()
                    .on_press(close).child(text("×").text_size(px(24.0)))))
            .child(scroll().flex_1()
                .content_offset(point(px(0.0), px(offset.get_untracked())))
                .event_throttle(100.0)
                .on_scroll(move |event: &ScrollEvent| offset.set(event.offset.y.0.max(0.0)))
                .child(content)))
}

pub fn favorites_page(
    controller: Controller,
    back: impl Fn() + Clone + 'static,
    open: impl Fn(Movie) + Clone + 'static,
    port: u16,
    site: String,
    scale: f32,
) -> impl IntoElement {
    let card_w = panel_poster_width();
    let items = controller.favorites.clone();
    let loading = controller.favorites_loading.clone();
    let error = controller.favorites_error.clone();
    let retry = controller.clone();
    library_panel(
        "我的收藏", "favorites", controller.clone(), back, scale,
        view().gap(px(4.0 * scale)).pb(px(24.0 * scale))
            .child(when(
                {
                    let loading = loading.clone();
                    let items = items.clone();
                    move || loading.get() && items.get().is_empty()
                },
                {
                    let scale = scale;
                    move || state_note(|| "加载中…".to_owned(), scale)
                },
            ))
            .child(when(
                {
                    let error = error.clone();
                    move || !error.get().is_empty()
                },
                {
                    let error = error.clone();
                    let retry = retry.clone();
                    move || {
                        let message = error.get();
                        let retry = retry.clone();
                        view()
                            .items_center()
                            .gap(px(12.0 * scale))
                            .py(px(24.0 * scale))
                            .child(
                                text(message)
                                    .text_size(px(13.0 * scale))
                                    .text_color(move || theme().muted_foreground),
                            )
                            .child(retry_button(move || retry.load_favorites(None), scale))
                    }
                },
            ))
            .child(when(
                {
                    let items = items.clone();
                    let loading = loading.clone();
                    let error = controller.favorites_error.clone();
                    move || !loading.get() && error.get().is_empty() && items.get().is_empty()
                },
                {
                    move || {
                        view()
                            .items_center()
                            .gap(px(8.0 * scale))
                            .py(px(64.0 * scale))
                            .child(
                                image(ICON_LIST)
                                    .w(px(40.0 * scale))
                                    .h(px(40.0 * scale))
                                    .tint_color(move || theme().border),
                            )
                            .child(
                                text("还没有收藏，去详情页点「收藏」")
                                    .text_size(px(14.0 * scale))
                                    .text_color(move || theme().muted_foreground),
                            )
                    }
                },
            ))
            .child(each(
                move || {
                    items
                        .get()
                        .chunks(3)
                        .map(|row| row.to_vec())
                        .collect::<Vec<_>>()
                },
                |row: &Vec<FavoriteItem>| {
                    row.first()
                        .map(|item| item.key.clone())
                        .unwrap_or_default()
                },
                {
                    let controller = controller.clone();
                    let site = site.clone();
                    let open = open.clone();
                    move |row: ReadSignal<Vec<FavoriteItem>>, _index| {
                        let site = site.clone();
                        let open = open.clone();
                        let controller = controller.clone();
                        view()
                            .flex_row()
                            .gap(px(POSTER_GAP))
                            .px(px(CONTENT_GUTTER))
                            .pb(px(12.0 * scale))
                            .child(each(
                                move || row.get(),
                                |item: &FavoriteItem| item.key.clone(),
                                {
                                    let site = site.clone();
                                    let open = open.clone();
                                    let controller = controller.clone();
                                    move |item: ReadSignal<FavoriteItem>, _index| {
                                        favorite_card(
                                            item,
                                            controller.clone(),
                                            port,
                                            scale,
                                            card_w,
                                            site.clone(),
                                            open.clone(),
                                        )
                                    }
                                },
                            ))
                    }
                },
            )),
    )
}

#[allow(clippy::too_many_arguments)]
fn favorite_card(
    item: ReadSignal<FavoriteItem>,
    controller: Controller,
    port: u16,
    scale: f32,
    card_w: f32,
    site: String,
    open: impl Fn(Movie) + Clone + 'static,
) -> impl IntoElement {
    let selected = item.clone();
    let pick = open.clone();
    let remove = item.clone();
    let c = controller;
    let site_for_image = site;
    view()
        .w(px(card_w))
        .gap(px(6.0 * scale))
        .child(
            view()
                .w(px(card_w))
                .aspect_ratio(2.0 / 3.0)
                .rounded(px(8.0 * scale))
                .overflow_hidden()
                .bg(move || theme().muted)
                .on_press({
                    let selected = selected.clone();
                    let pick = pick.clone();
                    move || pick(selected.get().movie())
                })
                .child(
                    view()
                        .absolute()
                        .inset_0()
                        .items_center()
                        .justify_center()
                        .child(
                            image(ICON_FILM)
                                .w(px(28.0 * scale))
                                .h(px(28.0 * scale))
                                .tint_color(move || theme().border),
                        ),
                )
                .child(
                    image({
                        let item = item.clone();
                        let site = site_for_image.clone();
                        move || image_url(port, &site, &item.get().cover)
                    })
                    .absolute()
                    .inset_0()
                    .w_full()
                    .h_full(),
                )

        )
        .child(
            text(move || item.get().title.clone())
                .text_size(px(13.0 * scale))
                .font_weight(nsh_core::element::FontWeight::SEMIBOLD)
                .number_of_lines(1),
        )
        .child(
            text({
                let item = item.clone();
                move || {
                    let item = item.get();
                    match item.current_episode {
                        Some(index) if index > 0 && item.total_episodes > 0 => {
                            format!("看到第 {index} 集 / 共 {} 集", item.total_episodes)
                        }
                        _ => item.year.clone(),
                    }
                }
            })
            .text_size(px(11.0 * scale))
            .text_color(move || theme().muted_foreground)
            .number_of_lines(1),
        )
        .child(library_remove("取消收藏", scale, move || c.remove_favorite(remove.get_untracked().key)))
}

pub fn history_page(
    controller: Controller,
    back: impl Fn() + Clone + 'static,
    open: impl Fn(Movie) + Clone + 'static,
    port: u16,
    site: String,
    scale: f32,
) -> impl IntoElement {
    let card_w = panel_poster_width();
    let records = controller.records.clone();
    let loading = controller.records_loading.clone();
    let error = controller.records_error.clone();
    let retry = controller.clone();
    library_panel(
        "播放记录", "records", controller.clone(), back, scale,
        view().gap(px(4.0 * scale)).pb(px(24.0 * scale))
            .child(when(
                {
                    let loading = loading.clone();
                    let records = records.clone();
                    move || loading.get() && records.get().is_empty()
                },
                {
                    let scale = scale;
                    move || state_note(|| "加载中…".to_owned(), scale)
                },
            ))
            .child(when(
                {
                    let error = error.clone();
                    move || !error.get().is_empty()
                },
                {
                    let error = error.clone();
                    let retry = retry.clone();
                    move || {
                        let message = error.get();
                        let retry = retry.clone();
                        view()
                            .items_center()
                            .gap(px(12.0 * scale))
                            .py(px(24.0 * scale))
                            .child(
                                text(message)
                                    .text_size(px(13.0 * scale))
                                    .text_color(move || theme().muted_foreground),
                            )
                            .child(retry_button(move || retry.load_records(None), scale))
                    }
                },
            ))
            .child(when(
                {
                    let records = records.clone();
                    let loading = loading.clone();
                    let error = controller.records_error.clone();
                    move || !loading.get() && error.get().is_empty() && records.get().is_empty()
                },
                {
                    move || {
                        view()
                            .items_center()
                            .gap(px(8.0 * scale))
                            .py(px(64.0 * scale))
                            .child(
                                image(ICON_FILM)
                                    .w(px(40.0 * scale))
                                    .h(px(40.0 * scale))
                                    .tint_color(move || theme().border),
                            )
                            .child(
                                text("还没有播放记录")
                                    .text_size(px(14.0 * scale))
                                    .text_color(move || theme().muted_foreground),
                            )
                    }
                },
            ))
            .child(each(
                move || records.get().chunks(3).map(|row| row.to_vec()).collect::<Vec<_>>(),
                |row: &Vec<History>| row.first().map(|item| item.key.clone()).unwrap_or_default(),
                move |row: ReadSignal<Vec<History>>, _| {
                    let site = site.clone();
                    let open = open.clone();
                    let controller = controller.clone();
                    view().flex_row().gap(px(POSTER_GAP)).px(px(CONTENT_GUTTER)).pb_3()
                        .child(each(move || row.get(), |item: &History| item.key.clone(),
                            move |item: ReadSignal<History>, _| {
                                history_card(item, controller.clone(), open.clone(), port, site.clone(), scale, card_w)
                            }))
                },
            )),
    )
}

fn history_card(
    item: ReadSignal<History>,
    controller: Controller,
    open: impl Fn(Movie) + Clone + 'static,
    port: u16,
    site: String,
    scale: f32,
    card_w: f32,
) -> impl IntoElement {
    let selected = item.clone();
    let pick = open.clone();
    let site_for_image = site;
    let key = item.get().key.clone();
    view()
        .w(px(card_w))
        .gap(px(6.0 * scale))
        .child(
            view()
                .gap(px(6.0 * scale))
                .on_press({
                    let pick = pick.clone();
                    let selected = selected.clone();
                    move || pick(record_movie(&selected.get()))
                })
                .child(
                    view()
                        .w(px(card_w))
                        .aspect_ratio(2.0 / 3.0)
                        .rounded(px(6.0 * scale))
                        .overflow_hidden()
                        .bg(move || theme().muted)
                        .child(
                            image({
                                let item = item.clone();
                                let site = site_for_image.clone();
                                move || image_url(port, &site, &item.get().cover)
                            })
                            .absolute()
                            .inset_0()
                            .w_full()
                            .h_full(),
                        ),
                )
                .child(
                    view().gap(px(4.0 * scale))
                        .child(
                            text(move || item.get().title.clone())
                                .text_size(px(14.0 * scale))
                                .font_weight(nsh_core::element::FontWeight::SEMIBOLD)
                                .number_of_lines(1),
                        )
                        .child(
                            text({
                                let item = item.clone();
                                move || {
                                    let item = item.get();
                                    let episode = if item.index > 0.0 {
                                        format!("第 {} 集", item.index as i64)
                                    } else {
                                        "第 1 集".to_owned()
                                    };
                                    if item.source_name.is_empty() {
                                        episode
                                    } else {
                                        format!("{episode} · {}", item.source_name)
                                    }
                                }
                            })
                            .text_size(px(11.0 * scale))
                            .text_color(move || theme().muted_foreground)
                            .number_of_lines(1),
                        )
                        .child(
                            text({
                                let item = item.clone();
                                move || {
                                    let item = item.get();
                                    let watched = human_time(item.play_time);
                                    if item.total_time > 0.0 {
                                        format!("已看 {watched} / {}", human_time(item.total_time))
                                    } else {
                                        format!("已看 {watched}")
                                    }
                                }
                            })
                            .text_size(px(11.0 * scale))
                            .text_color(move || theme().muted_foreground)
                            .number_of_lines(1),
                        ),
                ),
        )
        .child(library_remove("删除记录", scale, move || controller.remove_record(key.clone())))
}

fn library_remove(label: &'static str, scale: f32, remove: impl Fn() + 'static) -> impl IntoElement {
    view().h(px(44.0)).justify_center().items_center().on_press(remove)
        .child(text(label).text_size(px(12.0 * scale)).text_color(move || theme().muted_foreground))
}

pub(crate) const REPO_URL: &str = "https://github.com/Happier-X/MoonTVPlus";

/// The version comes from the app manifest, not a literal in this file.
pub(crate) fn app_version() -> String {
    serde_json::from_str::<serde_json::Value>(include_str!("../nsh.json"))
        .ok()
        .and_then(|value| value["version"].as_str().map(str::to_owned))
        .unwrap_or_else(|| "未知".to_owned())
}

pub fn me_page(
    controller: Controller,
    notifications: notifications::Controller,
    tvbox: Signal<bool>,
    username: Signal<String>,
    server: Signal<String>,
    dark: ReadSignal<bool>,
    toggle_theme: impl Fn() + Clone + 'static,
    notice: ReadSignal<String>,
    checking: ReadSignal<bool>,
    check_update: impl Fn() + Clone + 'static,
    open_repo: impl Fn() + Clone + 'static,
    ask_logout: impl Fn() + 'static,
    back: impl Fn() + Clone + 'static,
    scale: f32,
) -> impl IntoElement {
    let favorites = controller.favorites.clone();
    let records = controller.records.clone();
    let open_favorites = controller.clone();
    let open_history = controller.clone();
    view().flex_1().child(page_header("我的", back, scale))
        .child(scroll().flex_1().child(
        view().gap(px(10.0 * scale)).pb(px(24.0 * scale))
            .child(
                view()
                    .items_center()
                    .gap(px(8.0 * scale))
                    .py(px(12.0 * scale))
                    .child(
                        view()
                            .w(px(64.0 * scale))
                            .h(px(64.0 * scale))
                            .rounded(px(32.0 * scale))
                            .bg(BRAND)
                            .items_center()
                            .justify_center()
                            .child(
                                text({
                                    let username = username.clone();
                                    move || {
                                        username
                                            .get()
                                            .chars()
                                            .next()
                                            .unwrap_or('M')
                                            .to_uppercase()
                                            .to_string()
                                    }
                                })
                                .text_size(px(24.0 * scale))
                                .font_weight(nsh_core::element::FontWeight::SEMIBOLD)
                                .text_color(rgb(0xffffff)),
                            ),
                    )
                    .child(
                        text({
                            let username = username.clone();
                            move || username.get()
                        })
                        .text_size(px(16.0 * scale))
                        .font_weight(nsh_core::element::FontWeight::SEMIBOLD),
                    ),
            )
            .child(notifications::entry(notifications, scale))
            .child(section_title("账号", scale))
            .child(info_row(
                "用户名",
                {
                    let username = username.clone();
                    move || username.get()
                },
                scale,
            ))
            .child(info_row(
                "服务器",
                {
                    let server = server.clone();
                    move || server.get()
                },
                scale,
            ))
            .child(action_row("修改密码", String::new, {
                let c = controller.clone();
                move || c.open_password()
            }, scale))
            .child(action_row("登录设备", {
                let c = controller.clone();
                move || match c.devices.get().len() {
                    0 => "查看".to_owned(),
                    n => format!("{n} 台"),
                }
            }, {
                let c = controller.clone();
                move || c.open_devices()
            }, scale))
            .child(action_row("邮件通知", String::new, {
                let c = controller.clone();
                move || c.page.set("email-settings")
            }, scale))
            .child(action_row("Telegram 账号", String::new, {
                let c = controller.clone();
                move || c.page.set("telegram-settings")
            }, scale))
            .child(action_row("确认电视登录", String::new, {
                let c = controller.clone();
                move || c.page.set("tv-login-confirm")
            }, scale))
            .child(action_row("云端偏好", String::new, {
                let c = controller.clone();
                move || c.page.set("cloud-settings")
            }, scale))
            .child(when(move || tvbox.get(), {
                let controller = controller.clone();
                move || action_row("TVBox 订阅", String::new, {
                    let page = controller.page.clone();
                    move || page.set("tvbox-settings")
                }, scale)
            }))
            .child(section_title("内容", scale))
            .child(me_entry(
                ICON_LIST,
                "我的收藏",
                {
                    let favorites = favorites.clone();
                    move || format!("{} 部", favorites.get().len())
                },
                {
                    let c = open_favorites.clone();
                    move || c.open_favorites()
                },
                scale,
            ))
            .child(me_entry(
                ICON_FILM,
                "播放记录",
                {
                    let records = records.clone();
                    move || format!("{} 条", records.get().len())
                },
                {
                    let c = open_history.clone();
                    move || c.open_history()
                },
                scale,
            ))
            .child(section_title("外观", scale))
            .child(
                view()
                    .flex_row()
                    .items_center()
                    .gap(px(12.0 * scale))
                    .mx(px(16.0 * scale))
                    .px(px(14.0 * scale))
                    .py(px(12.0 * scale))
                    .rounded(px(10.0 * scale))
                    .bg(move || theme().muted)
                    .on_press({
                        let toggle = toggle_theme.clone();
                        move || toggle()
                    })
                    .child(
                        image(move || if dark.get() { ICON_SUN } else { ICON_MOON })
                            .w(px(20.0 * scale))
                            .h(px(20.0 * scale))
                            .tint_color(move || theme().foreground),
                    )
                    .child(
                        text("深色模式")
                            .flex_1()
                            .text_size(px(15.0 * scale))
                            .font_weight(nsh_core::element::FontWeight::SEMIBOLD),
                    )
                    .child(
                        when(
                            {
                                let dark = dark.clone();
                                move || dark.get()
                            },
                            move || switch_pill(true, scale),
                        )
                        .otherwise(move || switch_pill(false, scale)),
                    ),
            )
            .child(section_title("关于", scale))
            .child(info_row("版本", app_version, scale))
            .child(action_row(
                "开源地址",
                move || REPO_URL.to_owned(),
                open_repo,
                scale,
            ))
            .child(action_row(
                "检查更新",
                {
                    let notice = notice.clone();
                    let checking = checking.clone();
                    move || {
                        if checking.get() {
                            "检查中…".to_owned()
                        } else {
                            notice.get()
                        }
                    }
                },
                check_update,
                scale,
            ))
            .child(
                view()
                    .mx(px(16.0 * scale))
                    .mt(px(12.0 * scale))
                    .py(px(12.0 * scale))
                    .rounded(px(10.0 * scale))
                    .items_center()
                    .bg(move || theme().muted)
                    .on_press(move || ask_logout())
                    .child(
                        text("退出登录")
                            .text_size(px(15.0 * scale))
                            .font_weight(nsh_core::element::FontWeight::SEMIBOLD)
                            .text_color(rgb(0xCC2222)),
                    ),
            ),
    ))
}

fn switch_pill(on: bool, scale: f32) -> impl IntoElement {
    let pill = view()
        .w(px(44.0 * scale))
        .h(px(24.0 * scale))
        .rounded(px(12.0 * scale))
        .p(px(2.0 * scale))
        .flex_row()
        .items_center();
    let pill = if on {
        pill.bg(BRAND).justify_end()
    } else {
        pill.bg(move || theme().border).justify_start()
    };
    pill.child(
        view()
            .w(px(20.0 * scale))
            .h(px(20.0 * scale))
            .rounded(px(10.0 * scale))
            .bg(rgb(0xffffff)),
    )
}

fn section_title(title: &'static str, scale: f32) -> impl IntoElement {
    text(title)
        .px(px(16.0 * scale))
        .pt(px(8.0 * scale))
        .text_size(px(12.0 * scale))
        .text_color(move || theme().muted_foreground)
}

/// 修改密码, the site's own account page in miniature.
pub fn password_page(
    controller: Controller,
    back: impl Fn() + Clone + 'static,
    scale: f32,
) -> impl IntoElement {
    let c = controller;
    let typing = c.clone();
    let repeating = c.clone();
    let submit = c.clone();
    scroll().flex_1().child(
        view()
            .gap(px(10.0 * scale))
            .pb(px(24.0 * scale))
            .child(page_header("修改密码", back, scale))
            .child(
                text("修改后，其他已登录设备和网页会被退出登录。")
                    .mx(px(16.0 * scale))
                    .text_size(px(12.0 * scale))
                    .text_color(move || theme().muted_foreground),
            )
            .child(
                view()
                    .mx(px(16.0 * scale))
                    .p(px(12.0 * scale))
                    .rounded(px(10.0 * scale))
                    .bg(move || theme().muted)
                    .child(
                        input()
                            .value({
                                let c = typing.clone();
                                move || c.new_password.get()
                            })
                            .masked(true)
                            .on_change({
                                let c = typing.clone();
                                move |value: &str| c.new_password.set(value.to_owned())
                            })
                            .placeholder("新密码，至少 6 位"),
                    ),
            )
            .child(
                view()
                    .mx(px(16.0 * scale))
                    .p(px(12.0 * scale))
                    .rounded(px(10.0 * scale))
                    .bg(move || theme().muted)
                    .child(
                        input()
                            .value({
                                let c = repeating.clone();
                                move || c.repeat_password.get()
                            })
                            .masked(true)
                            .on_change({
                                let c = repeating.clone();
                                move |value: &str| c.repeat_password.set(value.to_owned())
                            })
                            .placeholder("再次输入新密码"),
                    ),
            )
            .child(
                text({
                    let c = c.clone();
                    move || c.password_error.get()
                })
                .mx(px(16.0 * scale))
                .text_size(px(12.0 * scale))
                .text_color(rgb(0xCC2222)),
            )
            .child(
                view()
                    .mx(px(16.0 * scale))
                    .py(px(12.0 * scale))
                    .rounded(px(10.0 * scale))
                    .items_center()
                    .bg({
                        let c = c.clone();
                        move || if c.password_busy.get() { theme().border } else { BRAND }
                    })
                    .on_press(move || submit.submit_password())
                    .child(
                        text({
                            let c = c.clone();
                            move || if c.password_busy.get() { "保存中…".to_owned() } else { "保存新密码".to_owned() }
                        })
                        .text_size(px(15.0 * scale))
                        .font_weight(nsh_core::element::FontWeight::SEMIBOLD)
                        .text_color(rgb(0xffffff)),
                    ),
            ),
    )
}

/// 登录设备: every signed-in device of this account, each one revocable.
pub fn devices_page(
    controller: Controller,
    back: impl Fn() + Clone + 'static,
    scale: f32,
) -> impl IntoElement {
    let c = controller;
    let list = c.clone();
    let retry = c.clone();
    let empty = c.clone();
    let all = c.clone();
    scroll().flex_1().child(
        view()
            .gap(px(10.0 * scale))
            .pb(px(24.0 * scale))
            .child(page_header("登录设备", back, scale))
            .child(when(
                {
                    let c = c.clone();
                    move || c.devices_loading.get() && c.devices.get().is_empty()
                },
                {
                    let scale = scale;
                    move || state_note(|| "加载中…".to_owned(), scale)
                },
            ))
            .child(when(
                {
                    let c = c.clone();
                    move || !c.devices_error.get().is_empty()
                },
                {
                    let retry = retry;
                    move || {
                        view()
                            .items_center()
                            .gap(px(10.0 * scale))
                            .child(
                                text({
                                    let c = retry.clone();
                                    move || c.devices_error.get()
                                })
                                .text_size(px(12.0 * scale))
                                .text_color(rgb(0xCC2222)),
                            )
                            .child(retry_button({
                                let c = retry.clone();
                                move || c.load_devices()
                            }, scale))
                    }
                },
            ))
            .child(
                view()
                    .gap(px(8.0 * scale))
                    .child(each(
                        {
                            let list = list.clone();
                            move || list.devices.get()
                        },
                        |device: &Device| device.token_id.clone(),
                        {
                            let rows = c.clone();
                            move |item: ReadSignal<Device>, _| {
                                let revoke = rows.clone();
                                let device = item.get();
                                let when = device_when(device.last_used);
                                let busy = !device.current && device.token_id == rows.revoking.get();
                                let row = view()
                                    .flex_row()
                                    .items_center()
                                    .gap(px(10.0 * scale))
                                    .mx(px(16.0 * scale))
                                    .px(px(14.0 * scale))
                                    .py(px(12.0 * scale))
                                    .rounded(px(10.0 * scale))
                                    .bg(move || theme().muted)
                                    .child(
                                        view()
                                            .flex_1()
                                            .gap(px(2.0 * scale))
                                            .child(
                                                text(device.info.clone())
                                                    .text_size(px(14.0 * scale))
                                                    .number_of_lines(1),
                                            )
                                            .child(
                                                text({
                                                    let tag = when.clone();
                                                    move || tag.clone()
                                                })
                                                .text_size(px(12.0 * scale))
                                                .text_color(move || theme().muted_foreground),
                                            ),
                                    );
                                if device.current {
                                    row.child(
                                        text("当前")
                                            .px(px(8.0 * scale))
                                            .py(px(4.0 * scale))
                                            .rounded(px(6.0 * scale))
                                            .text_size(px(11.0 * scale))
                                            .text_color(rgb(0xffffff))
                                            .bg(BRAND),
                                    )
                                } else {
                                    let id = device.token_id.clone();
                                    row.child(
                                        view()
                                            .px(px(10.0 * scale))
                                            .py(px(6.0 * scale))
                                            .rounded(px(8.0 * scale))
                                            .bg(move || theme().border)
                                            .on_press(move || {
                                                if !busy {
                                                    revoke.revoke_device(id.clone());
                                                }
                                            })
                                            .child(
                                                text(if busy { "撤销中…" } else { "退出该设备" })
                                                    .text_size(px(12.0 * scale))
                                                    .text_color(rgb(0xCC2222)),
                                            ),
                                    )
                                }
                            }
                        },
                    )),
            )
            .child(when(
                {
                    let c = empty.clone();
                    move || !c.devices.get().is_empty()
                },
                {
                    let c = all;
                    move || {
                        view()
                            .mx(px(16.0 * scale))
                            .py(px(12.0 * scale))
                            .rounded(px(10.0 * scale))
                            .items_center()
                            .bg(move || theme().muted)
                            .on_press({
                                let c = c.clone();
                                move || c.request_clear("logout_all")
                            })
                            .child(
                                text("退出所有设备")
                                    .text_size(px(15.0 * scale))
                                    .font_weight(nsh_core::element::FontWeight::SEMIBOLD)
                                    .text_color(rgb(0xCC2222)),
                            )
                    }
                },
            )),
    )
}

/// Like [`info_row`], but the whole row opens something.
fn action_row(
    label: &'static str,
    value: impl Fn() -> String + 'static,
    open: impl Fn() + Clone + 'static,
    scale: f32,
) -> impl IntoElement {
    view()
        .flex_row()
        .items_center()
        .gap(px(12.0 * scale))
        .mx(px(16.0 * scale))
        .px(px(14.0 * scale))
        .py(px(12.0 * scale))
        .rounded(px(10.0 * scale))
        .bg(move || theme().muted)
        .on_press(move || open())
        .child(
            text(label)
                .text_size(px(14.0 * scale))
                .text_color(move || theme().muted_foreground),
        )
        .child(
            text(value)
                .flex_1()
                .text_size(px(14.0 * scale))
                .number_of_lines(1),
        )
        .child(
            image(ICON_CHEVRON)
                .w(px(16.0 * scale))
                .h(px(16.0 * scale))
                .tint_color(move || theme().muted_foreground),
        )
}

fn info_row(
    label: &'static str,
    value: impl Fn() -> String + 'static,
    scale: f32,
) -> impl IntoElement {
    view()
        .flex_row()
        .items_center()
        .gap(px(12.0 * scale))
        .mx(px(16.0 * scale))
        .px(px(14.0 * scale))
        .py(px(12.0 * scale))
        .rounded(px(10.0 * scale))
        .bg(move || theme().muted)
        .child(
            text(label)
                .text_size(px(14.0 * scale))
                .text_color(move || theme().muted_foreground),
        )
        .child(
            text(value)
                .flex_1()
                .text_size(px(14.0 * scale))
                .number_of_lines(1),
        )
}

fn me_entry(
    icon: ImageAsset,
    label: &'static str,
    count: impl Fn() -> String + 'static,
    open: impl Fn() + Clone + 'static,
    scale: f32,
) -> impl IntoElement {
    view()
        .flex_row()
        .items_center()
        .gap(px(12.0 * scale))
        .mx(px(16.0 * scale))
        .px(px(14.0 * scale))
        .py(px(12.0 * scale))
        .rounded(px(10.0 * scale))
        .bg(move || theme().muted)
        .on_press(move || open())
        .child(
            image(icon)
                .w(px(20.0 * scale))
                .h(px(20.0 * scale))
                .tint_color(move || theme().foreground),
        )
        .child(
            text(label)
                .flex_1()
                .text_size(px(15.0 * scale))
                .font_weight(nsh_core::element::FontWeight::SEMIBOLD),
        )
        .child(
            text(count)
                .text_size(px(12.0 * scale))
                .text_color(move || theme().muted_foreground),
        )
        .child(
            image(ICON_CHEVRON)
                .w(px(16.0 * scale))
                .h(px(16.0 * scale))
                .tint_color(move || theme().muted_foreground),
        )
}
