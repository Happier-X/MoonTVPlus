//! Notification centre: the site's `/api/notifications`.
//!
//! `GET` answers `{ notifications: Notification[], unreadCount }` and already
//! drops the types of features that no longer exist; `POST` takes
//! `{ action, notificationId }` with `mark_read`, `delete` or `clear_all`
//! (`src/app/api/notifications/route.ts`). The web shows the unread count as a
//! red pill on the bell (`UserMenu.tsx`, cap `99+`) and the list in
//! `NotificationPanel.tsx`.

use super::*;

#[derive(Clone, PartialEq, Default)]
pub struct Notice {
    pub id: String,
    pub title: String,
    pub message: String,
    /// `type`; only used to word the card, the site filters dead types itself.
    pub kind: String,
    /// `timestamp`, milliseconds since the epoch.
    pub timestamp: i64,
    pub read: bool,
}

fn text_of(value: &serde_json::Value, key: &str) -> String {
    value
        .get(key)
        .and_then(serde_json::Value::as_str)
        .unwrap_or_default()
        .trim()
        .to_owned()
}

/// `{ notifications, unreadCount }` from the site. The badge uses the server's
/// `unreadCount`; only when that field is missing is it recounted from the
/// cards' own `read` flag, and a card without that flag is never counted as
/// unread. No count means no badge rather than a total.
pub fn parse(body: &str) -> (Vec<Notice>, usize) {
    let Ok(value) = serde_json::from_str::<serde_json::Value>(body) else {
        return (Vec::new(), 0);
    };
    let Some(items) = value.get("notifications").and_then(|it| it.as_array()) else {
        return (Vec::new(), 0);
    };
    let mut unread = 0usize;
    let cards = items
        .iter()
        .filter_map(|item| {
            let id = text_of(item, "id");
            if id.is_empty() {
                return None;
            }
            let read = item.get("read").and_then(serde_json::Value::as_bool);
            if read == Some(false) {
                unread += 1;
            }
            Some(Notice {
                id,
                title: text_of(item, "title"),
                message: text_of(item, "message"),
                kind: text_of(item, "type"),
                timestamp: item
                    .get("timestamp")
                    .and_then(serde_json::Value::as_i64)
                    .unwrap_or(0),
                // An unknown state is shown as read, so it never invents a badge.
                read: read.unwrap_or(true),
            })
        })
        .collect();
    let unread = value
        .get("unreadCount")
        .and_then(serde_json::Value::as_u64)
        .map(|count| count as usize)
        .unwrap_or(unread);
    (cards, unread)
}

/// `MM-DD HH:MM`, computed from the epoch so the list needs no date crate.
fn when_text(timestamp: i64) -> String {
    if timestamp <= 0 {
        return String::new();
    }
    let seconds = timestamp / 1000;
    let days = seconds.div_euclid(86_400);
    let clock = seconds.rem_euclid(86_400);
    // Civil-from-days (Howard Hinnant): 1970-01-01 is day 0, March-based years.
    let z = days + 719_468;
    let era = z.div_euclid(146_097);
    let doe = z.rem_euclid(146_097);
    let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365;
    let y = yoe + era * 400;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let day = doy - (153 * mp + 2) / 5 + 1;
    let month = if mp < 10 { mp + 3 } else { mp - 9 };
    let year = if month <= 2 { y + 1 } else { y };
    format!(
        "{}-{:02}-{:02} {:02}:{:02}",
        year,
        month,
        day,
        clock / 3600,
        (clock % 3600) / 60
    )
}

#[derive(Clone)]
pub struct Controller {
    pub items: Signal<Vec<Notice>>,
    pub unread: Signal<usize>,
    pub loading: Signal<bool>,
    pub error: Signal<String>,
    server: Signal<String>,
    token: Signal<String>,
    page: Signal<&'static str>,
}

impl Controller {
    pub fn new(
        server: Signal<String>,
        token: Signal<String>,
        page: Signal<&'static str>,
    ) -> Self {
        Self {
            items: signal(Vec::new()),
            unread: signal(0),
            loading: signal(false),
            error: signal(String::new()),
            server,
            token,
            page,
        }
    }

    fn accept(&self, next: Option<String>) {
        if let Some(next) = next {
            self.token.set(next);
        }
    }

    fn set_items(&self, items: Vec<Notice>, unread: usize) {
        self.unread.set(unread);
        self.items.set(items);
    }

    pub fn open(&self) {
        self.page.set("notifications");
        self.load();
    }

    /// `GET /api/notifications`. Also refreshes the badge, so opening 我的 is
    /// enough to see the true count.
    pub fn load(&self) {
        if self.loading.get() || self.token.get().is_empty() {
            return;
        }
        self.loading.set(true);
        self.error.set(String::new());
        let this = self.clone();
        let timeout = self.clone();
        bg_bounded(
            async move {
                let result = api(
                    &this.server.get(),
                    &this.token.get(),
                    "/api/notifications",
                    "GET",
                    None,
                    true,
                )
                .await;
                this.loading.set(false);
                match result {
                    Ok((200, body, next)) => {
                        this.accept(next);
                        let (items, unread) = parse(&body);
                        this.set_items(items, unread);
                    }
                    Ok((401, _, _)) => this.error.set("登录已过期，通知无法加载".to_owned()),
                    Ok((status, _, _)) => this.error.set(format!("通知加载失败（HTTP {status}）")),
                    Err(_) => this.error.set("通知加载失败，请检查网络".to_owned()),
                }
            },
            move || {
                timeout.loading.set(false);
                timeout.error.set("通知加载超时，请重试".to_owned());
            },
        );
    }

    /// The badge only; used from 我的 so the count is right before opening.
    pub fn refresh_badge(&self) {
        if self.loading.get() || self.token.get().is_empty() {
            return;
        }
        self.load();
    }

    fn act(&self, action: &'static str, id: Option<String>) {
        let this = self.clone();
        let mut body = serde_json::json!({ "action": action });
        if let Some(id) = id {
            body["notificationId"] = serde_json::Value::String(id);
        }
        let body = body.to_string();
        bg(async move {
            match api(
                &this.server.get(),
                &this.token.get(),
                "/api/notifications",
                "POST",
                Some(body),
                true,
            )
            .await
            {
                Ok((200, _, next)) => this.accept(next),
                Ok((status, _, _)) => {
                    this.error.set(format!("通知操作失败（HTTP {status}），请重试"))
                }
                Err(_) => this.error.set("通知操作失败，请检查网络后重试".to_owned()),
            }
        });
    }

    /// `mark_read`: the card stays, its dot and the badge go.
    pub fn mark_read(&self, id: String) {
        if id.is_empty() {
            return;
        }
        let mut items = self.items.get();
        let mut unread = self.unread.get();
        for item in items.iter_mut() {
            if item.id == id && !item.read {
                item.read = true;
                unread = unread.saturating_sub(1);
            }
        }
        self.set_items(items, unread);
        self.act("mark_read", Some(id));
    }

    /// `delete`: the card leaves the list.
    pub fn remove(&self, id: String) {
        if id.is_empty() {
            return;
        }
        let mut items = self.items.get();
        let removed_unread = items.iter().any(|item| item.id == id && !item.read);
        let unread = if removed_unread { self.unread.get().saturating_sub(1) } else { self.unread.get() };
        items.retain(|item| item.id != id);
        self.set_items(items, unread);
        self.act("delete", Some(id));
    }

    /// `clear_all`.
    pub fn clear(&self) {
        self.set_items(Vec::new(), 0);
        self.act("clear_all", None);
    }
}

/// The 我的 row: a bell, the unread pill and the newest notification as the
/// subtitle, so the screen says what happened without opening the list.
pub fn entry(controller: Controller, scale: f32) -> impl IntoElement {
    let unread = controller.unread.clone();
    let newest = controller.items.clone();
    let open = controller.clone();
    view()
        .flex_row()
        .items_center()
        .gap(px(12.0 * scale))
        .mx(px(16.0 * scale))
        .px(px(14.0 * scale))
        .py(px(12.0 * scale))
        .rounded(px(10.0 * scale))
        .bg(move || theme().muted)
        .on_press(move || open.open())
        .child(
            image(ICON_BELL)
                .w(px(20.0 * scale))
                .h(px(20.0 * scale))
                .tint_color(move || theme().foreground),
        )
        .child(
            view()
                .flex_1()
                .gap(px(2.0 * scale))
                .child(
                    text("通知中心")
                        .text_size(px(15.0 * scale))
                        .font_weight(nsh_core::element::FontWeight::SEMIBOLD),
                )
                .child(
                    text({
                        let newest = newest.clone();
                        move || {
                            newest
                                .get()
                                .first()
                                .map(|item| item.title.clone())
                                .unwrap_or_else(|| "暂无通知".to_owned())
                        }
                    })
                    .text_size(px(11.0 * scale))
                    .text_color(move || theme().muted_foreground),
                ),
        )
        .child(
            view()
                .min_w(px(22.0 * scale))
                .h(px(18.0 * scale))
                .px(px(6.0 * scale))
                .rounded(px(9.0 * scale))
                .items_center()
                .justify_center()
                .bg(move || if unread.get() > 0 { rgb(0xE5484D).into() } else { theme().muted })
                .child(
                    text({
                        let unread = unread.clone();
                        move || {
                            let count = unread.get();
                            if count > 99 {
                                "99+".to_owned()
                            } else {
                                count.to_string()
                            }
                        }
                    })
                    .text_size(px(11.0 * scale))
                    .text_color(move || {
                        if unread.get() > 0 {
                            rgb(0xffffff).into()
                        } else {
                            theme().muted_foreground
                        }
                    }),
                ),
        )
        .child(
            image(ICON_CHEVRON)
                .w(px(16.0 * scale))
                .h(px(16.0 * scale))
                .tint_color(move || theme().muted_foreground),
        )
}

/// The list page. Every failure is a line above the list; the cards already
/// reflect what the user asked for, so a failed request never blocks them.
pub fn page(
    controller: Controller,
    back: impl Fn() + Clone + 'static,
    scale: f32,
) -> impl IntoElement {
    let items = controller.items.clone();
    let unread = controller.unread.clone();
    let error = controller.error.clone();
    let loading = controller.loading.clone();
    let header_clear = controller.clone();
    let rows = controller.clone();
    scroll()
        .flex_1()
        .child(
            view()
                .gap(px(10.0 * scale))
                .pb(px(24.0 * scale))
                .child(
                    view()
                        .flex_row()
                        .items_center()
                        .gap(px(8.0 * scale))
                        .px(px(12.0 * scale))
                        .py(px(8.0 * scale))
                        .child(
                            view()
                                .w(px(36.0 * scale))
                                .h(px(36.0 * scale))
                                .rounded(px(8.0 * scale))
                                .items_center()
                                .justify_center()
                                .on_press({
                                    let back = back.clone();
                                    move || back()
                                })
                                .child(
                                    image(ICON_CHEVRON)
                                        .w(px(20.0 * scale))
                                        .h(px(20.0 * scale))
                                        .rotate(deg(180.0))
                                        .tint_color(move || theme().foreground),
                                ),
                        )
                        .child(
                            text("通知中心")
                                .flex_1()
                                .text_size(px(18.0 * scale))
                                .font_weight(nsh_core::element::FontWeight::SEMIBOLD),
                        )
                        .child(when(
                            {
                                let items = items.clone();
                                move || !items.get().is_empty()
                            },
                            {
                                let unread = unread.clone();
                                move || {
                                    text({
                                        let unread = unread.clone();
                                        move || format!("{} 条未读", unread.get())
                                    })
                                    .text_size(px(12.0 * scale))
                                    .text_color(move || theme().muted_foreground)
                                }
                            },
                        ))
                        .child(when(
                            {
                                let items = items.clone();
                                move || !items.get().is_empty()
                            },
                            {
                                let clear = header_clear.clone();
                                move || {
                                    let clear = clear.clone();
                                    let reload = clear.clone();
                                    view()
                                        .flex_row()
                                        .items_center()
                                        .gap(px(6.0 * scale))
                                        .child(
                                            view()
                                                .px(px(8.0 * scale))
                                                .py(px(4.0 * scale))
                                                .rounded(px(6.0 * scale))
                                                .on_press(move || reload.load())
                                                .child(
                                                    text("刷新")
                                                        .text_size(px(12.0 * scale))
                                                        .text_color(move || theme().muted_foreground),
                                                ),
                                        )
                                        .child(
                                            view()
                                                .px(px(8.0 * scale))
                                                .py(px(4.0 * scale))
                                                .rounded(px(6.0 * scale))
                                                .on_press(move || clear.clear())
                                                .child(
                                                    text("清空全部")
                                                        .text_size(px(12.0 * scale))
                                                        .text_color(rgb(0xE5484D)),
                                                ),
                                        )
                                }
                            },
                        )),
                )
                .child(when(
                    {
                        let error = error.clone();
                        move || !error.get().is_empty()
                    },
                    {
                        let error = error.clone();
                        move || {
                            text({ let error = error.clone(); move || error.get() })
                                .mx(px(16.0 * scale))
                                .text_size(px(12.0 * scale))
                                .text_color(move || theme().muted_foreground)
                        }
                    },
                ))
                .child(when(
                    {
                        let items = items.clone();
                        let loading = loading.clone();
                        let error = error.clone();
                        move || items.get().is_empty() && !loading.get() && error.get().is_empty()
                    },
                    {
                        let reload = controller.clone();
                        move || {
                            let reload = reload.clone();
                            view()
                                .items_center()
                                .gap(px(10.0 * scale))
                                .py(px(56.0 * scale))
                                .child(
                                    image(ICON_BELL)
                                        .w(px(36.0 * scale))
                                        .h(px(36.0 * scale))
                                        .tint_color(move || theme().border),
                                )
                                .child(
                                    text("暂无通知")
                                        .text_size(px(14.0 * scale))
                                        .text_color(move || theme().muted_foreground),
                                )
                                .child(
                                    view()
                                        .px(px(12.0 * scale))
                                        .py(px(6.0 * scale))
                                        .rounded(px(8.0 * scale))
                                        .bg(move || theme().muted)
                                        .on_press(move || reload.load())
                                        .child(
                                            text("刷新")
                                                .text_size(px(12.0 * scale))
                                                .text_color(move || theme().foreground),
                                        ),
                                )
                        }
                    },
                ))
                .child(view().gap(px(8.0 * scale)).px(px(16.0 * scale)).child(each(
                    move || rows.items.get(),
                    |item: &Notice| item.id.clone(),
                    {
                        let act = controller.clone();
                        move |item: ReadSignal<Notice>, _| {
                            let notice = item.get();
                            let id_read = notice.id.clone();
                            let id_delete = notice.id.clone();
                            let act_read = act.clone();
                            let act_delete = act.clone();
                            view()
                                .gap(px(6.0 * scale))
                                .p(px(12.0 * scale))
                                .rounded(px(10.0 * scale))
                                .border_1()
                                .border_color(move || theme().border)
                                .bg(move || {
                                    if item.get().read {
                                        theme().background
                                    } else {
                                        theme().muted
                                    }
                                })
                                .on_press(move || act_read.mark_read(id_read.clone()))
                                .child(
                                    view()
                                        .flex_row()
                                        .items_center()
                                        .gap(px(6.0 * scale))
                                        .child(
                                            text(notice.title.clone())
                                                .flex_1()
                                                .text_size(px(14.0 * scale))
                                                .font_weight(nsh_core::element::FontWeight::SEMIBOLD),
                                        )
                                        .child(when(
                                            {
                                                let item = item.clone();
                                                move || !item.get().read
                                            },
                                            move || {
                                                text("未读")
                                                    .text_size(px(11.0 * scale))
                                                    .text_color(rgb(0x2FA45B))
                                            },
                                        )),
                                )
                                .child(
                                    text(notice.message.clone())
                                        .text_size(px(13.0 * scale))
                                        .text_color(move || theme().muted_foreground),
                                )
                                .child(
                                    view()
                                        .flex_row()
                                        .items_center()
                                        .justify_between()
                                        .child(
                                            text(when_text(notice.timestamp))
                                                .text_size(px(11.0 * scale))
                                                .text_color(move || theme().muted_foreground),
                                        )
                                        .child(
                                            view()
                                                .px(px(8.0 * scale))
                                                .py(px(3.0 * scale))
                                                .rounded(px(6.0 * scale))
                                                .bg(move || theme().muted)
                                                .on_press(move || {
                                                    act_delete.remove(id_delete.clone())
                                                })
                                                .child(
                                                    text("删除")
                                                        .text_size(px(11.0 * scale))
                                                        .text_color(move || theme().muted_foreground),
                                                ),
                                        ),
                                )
                        }
                    },
                ))),
        )
}
