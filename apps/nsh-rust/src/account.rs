use super::*;

#[derive(Clone, Copy, Default, PartialEq)]
enum Stage {
    #[default]
    Loading,
    Unavailable,
    Web,
    Form {
        invite_required: bool,
    },
    Done,
}

pub fn registration(
    server: String,
    close: impl Fn() + Clone + 'static,
    scale: f32,
) -> impl IntoElement {
    let status = signal(String::new());
    let stage = signal(Stage::Loading);
    let pending = signal(false);
    let user = signal(String::new());
    let password = signal(String::new());
    let invite = signal(String::new());
    let alive = std::rc::Rc::new(std::cell::Cell::new(true));
    nsh_core::element::reactive::cleanup({
        let alive = alive.clone();
        move || alive.set(false)
    });
    let url = url::Url::parse(server.trim()).ok().filter(|url| {
        matches!(url.scheme(), "http" | "https")
            && url.has_host()
            && url.username().is_empty()
            && url.password().is_none()
            && url.query().is_none()
            && url.fragment().is_none()
    });
    if let Some(url) = &url {
        let server = url.as_str().to_owned();
        let active = alive.clone();
        let timeout_active = alive.clone();
        let outcome = stage.clone();
        let timeout = stage.clone();
        let message = status.clone();
        let slow = status.clone();
        bg_bounded(
            async move {
                let result = api(&server, "", "/api/server-config", "GET", None, false).await;
                if !active.get() {
                    return;
                }
                let Ok((200, body, _)) = result else {
                    message.set("无法读取站点注册配置".into());
                    outcome.set(Stage::Unavailable);
                    return;
                };
                let config = serde_json::from_str::<serde_json::Value>(&body).unwrap_or_default();
                let next = if config["EnableRegistration"].as_bool() != Some(true) {
                    message.set("站点未开放注册".into());
                    Stage::Unavailable
                } else if config["RegistrationRequireTurnstile"].as_bool() == Some(true) {
                    message.set("此站点要求在网页完成人机验证".into());
                    Stage::Web
                } else {
                    Stage::Form {
                        invite_required: config["RequireRegistrationInviteCode"].as_bool()
                            == Some(true),
                    }
                };
                outcome.set(next);
            },
            move || {
                if timeout_active.get() {
                    slow.set("读取站点配置超时".into());
                    timeout.set(Stage::Unavailable);
                }
            },
        );
    } else {
        status.set("请先填写有效的站点地址".into());
        stage.set(Stage::Unavailable);
    }
    let web_url = url
        .as_ref()
        .filter(|url| url.scheme() == "https")
        .map(|url| format!("{}/register", url.as_str().trim_end_matches('/')));
    let submit = {
        let status = status.clone();
        let pending = pending.clone();
        let stage = stage.clone();
        let user = user.clone();
        let password = password.clone();
        let invite = invite.clone();
        move || {
            if pending.get_untracked() {
                return;
            }
            let (Some(url), Stage::Form { invite_required }) = (&url, stage.get_untracked()) else {
                return;
            };
            let name = user.get_untracked();
            let name = name.trim();
            let secret = password.get_untracked();
            let code = invite.get_untracked();
            if !(3..=20).contains(&name.len())
                || !name.bytes().all(|c| c.is_ascii_alphanumeric() || c == b'_')
            {
                status.set("用户名须为 3 至 20 位字母、数字或下划线".into());
                return;
            }
            if secret.encode_utf16().count() < 6 || (invite_required && code.trim().is_empty()) {
                status.set(
                    if secret.encode_utf16().count() < 6 {
                        "密码至少需要 6 位"
                    } else {
                        "请输入邀请码"
                    }
                    .into(),
                );
                return;
            }
            pending.set(true);
            status.set("正在注册…".into());
            let body = json!({"username": name, "password": secret, "inviteCode": code.trim()})
                .to_string();
            let request = HttpRequest::post(
                format!("{}/api/register", url.as_str().trim_end_matches('/')),
                body,
            )
            .header("Content-Type", "application/json");
            let status = status.clone();
            let pending = pending.clone();
            let stage = stage.clone();
            let active = alive.clone();
            let password = password.clone();
            let invite = invite.clone();
            bg(async move {
                let result = send_once(request).await;
                if !active.get() {
                    return;
                }
                pending.set(false);
                match result {
                    Ok((http, body)) => {
                        let data =
                            serde_json::from_str::<serde_json::Value>(&body).unwrap_or_default();
                        if (200..300).contains(&http) && data["ok"].as_bool() == Some(true) {
                            password.set(String::new());
                            invite.set(String::new());
                            let detail = match data["telegramBind"]["code"].as_str() {
                                Some(code) => {
                                    format!("注册成功。请使用 Telegram 绑定码 {code} 完成绑定。")
                                }
                                None => "注册成功，可以返回登录".into(),
                            };
                            stage.set(Stage::Done);
                            status.set(detail);
                        } else {
                            status.set(data["error"].as_str().unwrap_or("注册失败").to_owned());
                        }
                    }
                    Err(message) => status.set(format!("未收到注册结果：{message}")),
                }
            });
        }
    };
    let show_form = stage.clone();
    let show_web = stage.clone();
    let web = web_url.clone();
    let loading = stage.clone();
    view()
        .absolute()
        .inset_0()
        .items_center()
        .justify_center()
        .bg(rgba(0x00000080))
        .child(
            view()
                .w(px(290.0 * scale))
                .p_4()
                .gap_3()
                .rounded(px(12.0))
                .bg(move || theme().background)
                .child(text("注册账号").text_size(px(18.0 * scale)))
                .child(when(
                    move || loading.get() == Stage::Loading,
                    || text("正在读取站点配置…"),
                ))
                .child(text(move || status.get()))
                .child(when(
                    move || matches!(show_form.get(), Stage::Form { .. }),
                    move || {
                        let invite_required = stage.clone();
                        let invite = invite.clone();
                        view()
                            .gap_2()
                            .child(field(user.clone(), "用户名", false))
                            .child(field(password.clone(), "密码", true))
                            .child(when(
                                move || {
                                    invite_required.get()
                                        == (Stage::Form {
                                            invite_required: true,
                                        })
                                },
                                move || field(invite.clone(), "邀请码", false),
                            ))
                            .child(primary_button("注册", scale, submit.clone()))
                    },
                ))
                .child(when(
                    move || web_url.is_some() && show_web.get() == Stage::Web,
                    move || {
                        let url = web.clone();
                        plain_button("打开站点注册页", scale, move || {
                            if let Some(url) = url.clone() {
                                bg(async move {
                                    let _ = open_url(url).await;
                                });
                            }
                        })
                    },
                ))
                .child(plain_button("返回登录", scale, close)),
        )
}

fn field(value: Signal<String>, label: &'static str, secret: bool) -> impl IntoElement {
    let current = value.clone();
    input()
        .placeholder(label)
        .masked(secret)
        .value(move || current.get())
        .on_change(move |text: &str| value.set(text.to_owned()))
}

async fn telegram_login_request(
    request: HttpRequest,
) -> Result<(serde_json::Value, Option<String>), String> {
    let response = bounded(fetch(request), timer(Duration::from_secs(15))).await
        .map_err(|_| "Telegram 登录请求超时".to_owned())??;
    let body: serde_json::Value = serde_json::from_str(&response.text())
        .map_err(|_| "站点返回的 Telegram 登录响应无法读取".to_owned())?;
    if !response.ok() {
        return Err(body["error"].as_str().unwrap_or("站点拒绝 Telegram 登录请求").to_owned());
    }
    let auth = response.head.headers.iter()
        .filter(|(name, _)| name.eq_ignore_ascii_case("set-cookie"))
        .filter_map(|(_, value)| value.split(';').next()?.trim().strip_prefix("auth="))
        .find(|value| !value.is_empty())
        .and_then(|value| urlencoding::decode(value).ok().map(|decoded| decoded.into_owned()));
    Ok((body, auth))
}

pub fn telegram_login(
    server: String,
    close: impl Fn() + 'static,
    signed_in: impl Fn(String, String) + Clone + 'static,
    scale: f32,
) -> impl IntoElement {
    let busy = signal(false);
    let status = signal(String::new());
    let alive = std::rc::Rc::new(std::cell::Cell::new(true));
    nsh_core::element::reactive::cleanup({
        let alive = alive.clone();
        move || alive.set(false)
    });
    let start = move || {
        if busy.get_untracked() { return; }
        busy.set(true);
        status.set("正在创建 Telegram 登录请求…".into());
        let alive = alive.clone();
        let signed_in = signed_in.clone();
        let server = server.trim_end_matches('/').to_owned();
        bg(async move {
            let result = async {
                let create = HttpRequest::post(format!("{server}/api/telegram/login/create"), String::new());
                let (body, _) = telegram_login_request(create).await?;
                if !alive.get() { return Err(String::new()); }
                let request_token = body["token"].as_str().filter(|value| !value.is_empty())
                    .ok_or("站点未返回 Telegram 登录凭据")?;
                let link = body["deepLink"].as_str().filter(|value| value.starts_with("https://t.me/"))
                    .ok_or("站点未返回可用的 Telegram 链接")?;
                if !open_url(link.to_owned()).await {
                    return Err("无法打开 Telegram 登录链接".to_owned());
                }
                if !alive.get() { return Err(String::new()); }
                status.set("请在 Telegram 确认登录".into());
                let path = format!("{server}/api/telegram/login/status?token={}", urlencoding::encode(request_token));
                let now = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH)
                    .unwrap_or_default().as_millis() as u64;
                let remaining = body["expiresAt"].as_u64().map(|expiry| expiry.saturating_sub(now))
                    .unwrap_or(300_000).min(300_000);
                let deadline = std::time::Instant::now() + Duration::from_millis(remaining);
                while alive.get() && std::time::Instant::now() < deadline {
                    timer(Duration::from_secs(2)).await;
                    if !alive.get() { return Err(String::new()); }
                    if std::time::Instant::now() >= deadline { break; }
                    let (body, auth) = telegram_login_request(HttpRequest::get(path.clone())).await?;
                    match body["status"].as_str() {
                        Some("pending" | "awaiting_confirm") => {}
                        Some("confirmed") => {
                            let username = body["username"].as_str().filter(|value| !value.is_empty())
                                .ok_or("站点未返回已确认的 Telegram 账号")?;
                            return auth.map(|token| (username.to_owned(), token))
                                .ok_or_else(|| "站点未返回原生登录所需的会话".to_owned());
                        }
                        Some("denied") => return Err("已在 Telegram 拒绝登录".into()),
                        Some("expired" | "used") => break,
                        _ => return Err("站点返回未知的 Telegram 登录状态".into()),
                    }
                }
                Err("Telegram 登录已过期，请重新发起".to_owned())
            }.await;
            if !alive.get() { return; }
            busy.set(false);
            match result {
                Ok((username, token)) => signed_in(username, token),
                Err(reason) => status.set(reason),
            }
        });
    };
    view().absolute().inset_0().items_center().justify_center()
        .child(view().absolute().inset_0().bg(rgba(0x00000080)).on_press(|| {}))
        .child(view().w(px(300.0 * scale)).p_4().gap_3().rounded(px(14.0 * scale))
            .bg(move || theme().background)
            .child(text("Telegram 登录").text_size(px(18.0 * scale)))
            .child(text(move || status.get()))
            .child(when(move || !busy.get(), move || primary_button("打开 Telegram", scale, start.clone())))
            .child(plain_button("返回登录", scale, close)))
}

pub fn telegram_settings(
    server: String,
    token: String,
    back: impl Fn() + 'static,
    scale: f32,
) -> impl IntoElement {
    let enabled = signal(false);
    let busy = signal(false);
    let message = signal(String::new());
    let alive = std::rc::Rc::new(std::cell::Cell::new(true));
    nsh_core::element::reactive::cleanup({
        let alive = alive.clone();
        move || alive.set(false)
    });
    let request = move |bind: bool| {
        if busy.get_untracked() || (bind && !enabled.get_untracked()) {
            return;
        }
        busy.set(true);
        message.set("请求中…".into());
        let server = server.clone();
        let token = token.clone();
        let done = alive.clone();
        let slow = alive.clone();
        bg_bounded(async move {
            let response = api(&server, &token, "/api/telegram/bind",
                if bind { "POST" } else { "GET" }, None, true).await;
            if !done.get() { return; }
            let status = match response {
                Ok((200, body, _)) => {
                    let value: serde_json::Value = serde_json::from_str(&body).unwrap_or_default();
                    if bind {
                        match value["deepLink"].as_str().filter(|url| url.starts_with("https://t.me/")) {
                            Some(url) => {
                                if open_url(url.to_owned()).await {
                                    "请在 Telegram 中确认绑定，返回后刷新状态".to_owned()
                                } else {
                                    "无法打开 Telegram 链接".to_owned()
                                }
                            }
                            None => "站点未返回有效的 Telegram 绑定链接".to_owned(),
                        }
                    } else {
                        let available = value["enabled"].as_bool().unwrap_or(false);
                        enabled.set(available);
                        if let Some(binding) = value["binding"].as_object() {
                            let name = binding.get("telegramUsername").and_then(serde_json::Value::as_str)
                                .map(|name| format!(" @{name}")).unwrap_or_default();
                            let notices = if binding.get("notificationsEnabled").and_then(serde_json::Value::as_bool) == Some(true) {
                                "已开启"
                            } else {
                                "已关闭"
                            };
                            format!("已绑定{name}。Telegram 通知{notices}，可在机器人中修改。")
                        } else if available {
                            "尚未绑定 Telegram".into()
                        } else {
                            "站点未开放 Telegram 绑定".into()
                        }
                    }
                }
                Ok((_, body, _)) => serde_json::from_str::<serde_json::Value>(&body).ok()
                    .and_then(|value| value["error"].as_str().map(str::to_owned))
                    .unwrap_or_else(|| "Telegram 账号请求失败".into()),
                Err(ApiError::AuthExpired) => "登录已过期".into(),
                Err(ApiError::Network(error)) => error,
            };
            if done.get() {
                busy.set(false);
                message.set(status);
            }
        }, move || {
            if slow.get() {
                busy.set(false);
                message.set("Telegram 账号请求超时".into());
            }
        });
    };
    request(false);
    let bind = request.clone();
    view().flex_1().p_3().gap_2()
        .child(plain_button("返回", scale, back))
        .child(text("Telegram 账号").text_size(px(18.0 * scale)))
        .child(text(move || message.get()))
        .child(when(move || enabled.get() && !busy.get(), move || {
            let bind = bind.clone();
            primary_button("打开 Telegram 绑定", scale, move || bind(true))
        }))
        .child(plain_button("刷新绑定状态", scale, move || request(false)))
}

pub fn oidc_browser_entry(
    site: Signal<String>,
    login_busy: Signal<bool>,
    scale: f32,
) -> impl IntoElement {
    let available = signal(None::<(String, String, String)>);
    let status = signal("");
    let revision = signal(0_u64);
    let alive = std::rc::Rc::new(std::cell::Cell::new(true));
    nsh_core::element::reactive::cleanup({
        let alive = alive.clone();
        move || alive.set(false)
    });
    effect({
        let alive = alive.clone();
        move || {
            let input = site.get();
            let request = revision.get_untracked().wrapping_add(1);
            revision.set(request);
            available.set(None);
            status.set("");
            let Ok(url) = url::Url::parse(input.trim()) else { return; };
            if url.scheme() != "https" || !url.has_host() || !url.username().is_empty()
                || url.password().is_some() || url.query().is_some() || url.fragment().is_some()
            {
                return;
            }
            let base = url.as_str().trim_end_matches('/').to_owned();
            let alive = alive.clone();
            bg(async move {
                timer(Duration::from_millis(400)).await;
                if !alive.get() || revision.get_untracked() != request { return; }
                let mut config_request = HttpRequest::get(format!("{base}/api/server-config"));
                config_request.follow_redirects = false;
                let result = send_once(config_request).await;
                if !alive.get() || revision.get_untracked() != request { return; }
                let Ok((200, body)) = result else { return; };
                let Ok(config) = serde_json::from_str::<serde_json::Value>(&body) else { return; };
                if config["EnableOIDCLogin"].as_bool() == Some(true) {
                    let label = config["OIDCButtonText"].as_str().map(str::trim)
                        .filter(|label| !label.is_empty()).unwrap_or("OIDC 登录");
                    available.set(Some((input, base, label.to_owned())));
                }
            });
        }
    });
    view().gap_1()
        .child(when(move || available.get().is_some(), move || {
            let alive = alive.clone();
            search_option(
                move || available.get().map(|(_, _, label)| format!("{label}（浏览器）")).unwrap_or_default(),
                scale,
                move || {
                    if login_busy.get_untracked() { return; }
                    let Some((input, base, _)) = available.get_untracked() else { return; };
                    if site.get_untracked() != input { return; }
                    let request = revision.get_untracked();
                    let alive = alive.clone();
                    bg(async move {
                        let opened = open_url(format!("{base}/api/auth/oidc/login")).await;
                        if !alive.get() || revision.get_untracked() != request { return; }
                        status.set(if opened {
                            "请在浏览器继续。此入口仅建立网页会话。"
                        } else {
                            "无法打开站点的 OIDC 登录页。"
                        });
                    });
                },
            )
        }))
        .child(when(move || !status.get().is_empty(), move || {
            text(move || status.get()).text_size(px(12.0 * scale))
                .text_color(move || theme().muted_foreground)
        }))
}

pub fn tv_login(
    server: String,
    token: String,
    back: impl Fn() + 'static,
    scale: f32,
) -> impl IntoElement {
    let draft = signal(String::new());
    let pending = signal(None::<String>);
    let busy = signal(false);
    let status = signal(String::new());
    let alive = std::rc::Rc::new(std::cell::Cell::new(true));
    nsh_core::element::reactive::cleanup({
        let alive = alive.clone();
        move || alive.set(false)
    });
    let prepare = {
        let server = server.clone();
        move || {
            let link = draft.get_untracked();
            let origin = url::Url::parse(&server).ok().map(|url| url.origin());
            let token = url::Url::parse(link.trim()).ok()
                .filter(|url| Some(url.origin()) == origin && url.path() == "/qr-login"
                    && matches!(url.scheme(), "http" | "https")
                    && url.username().is_empty() && url.password().is_none() && url.fragment().is_none())
                .and_then(|url| {
                    let mut tokens = url.query_pairs().filter(|(key, _)| key == "token");
                    let (_, token) = tokens.next()?;
                    (tokens.next().is_none() && !token.trim().is_empty()).then(|| token.into_owned())
                });
            if token.is_none() {
                status.set("请粘贴当前站点的电视登录链接".into());
            } else {
                draft.set(String::new());
                status.set(String::new());
            }
            pending.set(token);
        }
    };
    let paste = {
        let prepare = prepare.clone();
        let alive = alive.clone();
        move || {
            let prepare = prepare.clone();
            let alive = alive.clone();
            bg(async move {
                let link = nsh_core::element::clipboard_string().await;
                if !alive.get() || busy.get_untracked() || pending.get_untracked().is_some() { return; }
                draft.set(link);
                prepare();
            });
        }
    };
    let confirm = move || {
        if busy.get_untracked() { return; }
        let Some(qr_token) = take_signal(pending) else { return; };
        busy.set(true);
        status.set("正在确认电视登录…".into());
        let url = format!("{}/api/auth/qr/confirm", server.trim_end_matches('/'));
        let mut request = HttpRequest::post(url, json!({"token": qr_token}).to_string())
            .header("Content-Type", "application/json")
            .header("Cookie", format!("auth={}", urlencoding::encode(&token)));
        request.follow_redirects = false;
        let alive = alive.clone();
        bg(async move {
            let result = send_once(request).await;
            if !alive.get() { return; }
            busy.set(false);
            match result {
                Ok((200, _)) => {
                    draft.set(String::new());
                    status.set("已确认电视登录，请在电视端继续".into());
                }
                Ok((code, body)) => {
                    let message = serde_json::from_str::<serde_json::Value>(&body).ok()
                        .and_then(|body| body["error"].as_str().map(str::to_owned))
                        .unwrap_or_else(|| format!("电视登录确认失败（{code}）"));
                    status.set(message);
                }
                Err(_) => status.set("无法联系站点，请检查网络后重试".into()),
            }
        });
    };
    view().flex_1().p_3().gap_2()
        .child(plain_button("返回", scale, back))
        .child(text("确认电视登录").text_size(px(18.0 * scale)))
        .child(when(move || !busy.get() && pending.get().is_none(), move || {
            view().gap_2().child(field(draft, "粘贴电视二维码中的登录链接", true))
                .child(plain_button("从剪贴板读取链接", scale, paste.clone()))
                .child(primary_button("检查链接", scale, prepare.clone()))
        }))
        .child(when(move || pending.get().is_some(), move || {
            let confirm = confirm.clone();
            view().gap_2()
                .child(text("允许该电视以当前账号登录？"))
                .child(view().flex_row().gap_2()
                    .child(plain_button("取消", scale, move || pending.set(None)))
                    .child(primary_button("确认登录", scale, confirm)))
        }))
        .child(text(move || status.get()))
}

pub fn local_settings(
    site: Signal<String>,
    session: Signal<String>,
    before: [bool; 3],
    saved: impl Fn([bool; 3], [bool; 3]) + Clone + 'static,
    back: impl Fn() + 'static,
    scale: f32,
) -> impl IntoElement {
    const KEYS: [&str; 3] = ["homeContinueWatchingEnabled", "defaultAggregateSearch", "exactSearch"];
    let draft = signal(before);
    let saved_values = signal(before);
    let status = signal("正在检查站点同步能力…".to_owned());
    let ready = signal(false);
    let busy = signal(false);
    let server = site.get_untracked();
    let token = session.get_untracked();
    let alive = std::rc::Rc::new(std::cell::Cell::new(true));
    nsh_core::element::reactive::cleanup({
        let alive = alive.clone();
        move || alive.set(false)
    });
    let current = {
        let alive = alive.clone();
        let server = server.clone();
        let token = token.clone();
        move || alive.get() && site.get_untracked() == server && session.get_untracked() == token
    };
    {
        let current = current.clone();
        let server = server.clone();
        let token = token.clone();
        bg(async move {
            let result = api(&server, &token, "/api/local-settings-sync?mode=config", "GET", None, true).await;
            if !current() { return; }
            let supported = matches!(result, Ok((200, body, _)) if
                serde_json::from_str::<serde_json::Value>(&body).ok()
                    .is_some_and(|value| value["partialWrite"].as_bool() == Some(true)));
            if !supported {
                status.set("此站点未提供安全的部分设置写入".into());
                return;
            }
            let result = api(&server, &token, "/api/local-settings-sync", "GET", None, true).await;
            if !current() { return; }
            let snapshot = match result {
                Ok((200, body, _)) => serde_json::from_str::<serde_json::Value>(&body).ok(),
                _ => None,
            };
            let Some(snapshot) = snapshot else {
                status.set("无法读取云端偏好，请重新打开此页".into());
                return;
            };
            let data = &snapshot["payload"]["data"];
            let values = std::array::from_fn(|index| match data[KEYS[index]].as_str() {
                Some("true") => true,
                Some("false") => false,
                _ => before[index],
            });
            draft.set(values);
            saved_values.set(values);
            ready.set(true);
            status.set("仅保存本页修改的偏好".into());
        });
    }
    let submit = move || {
        if !current() || !ready.get_untracked() || busy.get_untracked() { return; }
        let values = draft.get_untracked();
        let previous = saved_values.get_untracked();
        let changed: [bool; 3] = std::array::from_fn(|index| previous[index] != values[index]);
        if !changed.iter().any(|changed| *changed) { return; }
        let data: serde_json::Map<String, serde_json::Value> = KEYS.into_iter().enumerate()
            .filter(|(index, _)| changed[*index])
            .map(|(index, key)| (key.to_owned(), json!(values[index].to_string()))).collect();
        let body = json!({"data": data}).to_string();
        busy.set(true);
        let server = server.clone();
        let token = token.clone();
        let current = current.clone();
        let saved = saved.clone();
        bg(async move {
            let result = api(&server, &token, "/api/local-settings-sync", "PATCH", Some(body), true).await;
            if !current() { return; }
            busy.set(false);
            match result {
                Ok((200, _, _)) => {
                    saved_values.set(values);
                    saved(values, changed);
                    status.set("已同步修改的偏好".into());
                }
                Ok((409, _, _)) => status.set("服务器设置已变更或写入已关闭，请重新打开此页".into()),
                Err(ApiError::AuthExpired) => status.set("登录已过期".into()),
                _ => status.set("设置保存失败，请稍后重试".into()),
            }
        });
    };
    view().flex_1().p_3().gap_2()
        .child(plain_button("返回", scale, back))
        .child(text("云端偏好").text_size(px(18.0 * scale)))
        .child(text(move || status.get()))
        .child(when(move || ready.get(), move || {
            view().gap_2().children(["首页继续观看", "默认聚合搜索", "标题精确匹配"].into_iter()
                .enumerate().map(|(index, label)| {
                    search_option(move || format!("{label} · {}", if draft.get()[index] { "开" } else { "关" }),
                        scale, move || {
                            if !busy.get_untracked() { draft.update(|values| values[index] = !values[index]); }
                        })
                }))
                .child(primary_button("保存到当前站点", scale, submit.clone()))
        }))
}

pub fn email_settings(
    server: String,
    token: String,
    back: impl Fn() + 'static,
    scale: f32,
) -> impl IntoElement {
    let address = signal(String::new());
    let enabled = signal(false);
    let ready = signal(false);
    let busy = signal(false);
    let message = signal("正在读取通知设置…".to_owned());
    let alive = std::rc::Rc::new(std::cell::Cell::new(true));
    nsh_core::element::reactive::cleanup({
        let alive = alive.clone();
        move || alive.set(false)
    });
    let load = {
        let server = server.clone();
        let token = token.clone();
        let address = address.clone();
        let enabled = enabled.clone();
        let ready = ready.clone();
        let busy = busy.clone();
        let message = message.clone();
        let alive = alive.clone();
        move || {
            if busy.get_untracked() {
                return;
            }
            busy.set(true);
            message.set("正在读取通知设置…".into());
            let server = server.clone();
            let token = token.clone();
            let address = address.clone();
            let enabled = enabled.clone();
            let ready = ready.clone();
            let busy = busy.clone();
            let timeout_busy = busy.clone();
            let message = message.clone();
            let timeout_message = message.clone();
            let alive = alive.clone();
            let timeout_alive = alive.clone();
            bg_bounded(
                async move {
                    let response = api(
                        &server,
                        &token,
                        "/api/user/email-settings",
                        "GET",
                        None,
                        true,
                    )
                    .await;
                    if !alive.get() {
                        return;
                    }
                    busy.set(false);
                    let settings = match response {
                        Ok((200, body, _)) => serde_json::from_str::<serde_json::Value>(&body).ok(),
                        _ => None,
                    };
                    if let Some(settings) = settings {
                        address.set(settings["email"].as_str().unwrap_or_default().to_owned());
                        enabled.set(settings["emailNotifications"].as_bool().unwrap_or(false));
                        ready.set(true);
                        message.set(String::new());
                    } else {
                        message.set("无法读取通知设置".into());
                    }
                },
                move || {
                    if timeout_alive.get() {
                        timeout_busy.set(false);
                        timeout_message.set("读取通知设置超时".into());
                    }
                },
            );
        }
    };
    load();
    let save = {
        let address = address.clone();
        let enabled = enabled.clone();
        let busy = busy.clone();
        let message = message.clone();
        move || {
            if busy.get_untracked() {
                return;
            }
            let value = address.get_untracked();
            let email = value.trim();
            if email.is_empty() && enabled.get_untracked() {
                message.set("启用邮件通知前请填写邮箱".into());
                return;
            }
            let body =
                json!({"email": email, "emailNotifications": enabled.get_untracked()}).to_string();
            busy.set(true);
            message.set("正在保存…".into());
            let busy = busy.clone();
            let message = message.clone();
            let timeout_busy = busy.clone();
            let timeout_message = message.clone();
            let server = server.clone();
            let token = token.clone();
            let alive = alive.clone();
            let timeout_alive = alive.clone();
            bg_bounded(
                async move {
                    let response = api(
                        &server,
                        &token,
                        "/api/user/email-settings",
                        "POST",
                        Some(body),
                        true,
                    )
                    .await;
                    if !alive.get() {
                        return;
                    }
                    busy.set(false);
                    message.set(match response {
                        Ok((200, _, _)) => "已保存通知设置".into(),
                        Ok((_, body, _)) => serde_json::from_str::<serde_json::Value>(&body)
                            .ok()
                            .and_then(|value| value["error"].as_str().map(str::to_owned))
                            .unwrap_or_else(|| "无法保存通知设置".into()),
                        Err(ApiError::AuthExpired) => "登录已过期".into(),
                        Err(ApiError::Network(error)) => error,
                    });
                },
                move || {
                    if timeout_alive.get() {
                        timeout_busy.set(false);
                        timeout_message.set("保存超时，请重新读取核对".into());
                    }
                },
            );
        }
    };
    let loaded = ready.clone();
    let retry = busy.clone();
    view()
        .flex_1()
        .gap_3()
        .p_4()
        .child(
            view()
                .flex_row()
                .items_center()
                .gap_2()
                .child(plain_button("返回", scale, back))
                .child(text("邮件通知").text_size(px(18.0 * scale))),
        )
        .child(when(
            move || ready.get(),
            move || {
                let state = enabled.clone();
                let toggle = enabled.clone();
                let busy = busy.clone();
                view()
                    .gap_3()
                    .child(field(address.clone(), "邮箱地址", false))
                    .child(
                        view()
                            .p_2()
                            .on_press(move || {
                                if !busy.get_untracked() {
                                    toggle.set(!toggle.get_untracked());
                                }
                            })
                            .child(text(move || {
                                if state.get() {
                                    "邮件通知已开启"
                                } else {
                                    "邮件通知已关闭"
                                }
                                .to_owned()
                            })),
                    )
                    .child(primary_button("保存", scale, save.clone()))
            },
        ))
        .child(when(
            move || !loaded.get() && !retry.get(),
            move || plain_button("重新读取", scale, load.clone()),
        ))
        .child(text(move || message.get()))
}

pub fn tvbox_settings(
    site: String,
    session: String,
    back: impl Fn() + 'static,
    scale: f32,
) -> impl IntoElement {
    let token = signal(String::new());
    let busy = signal(false);
    let confirm = signal(false);
    let ad = signal(false);
    let yellow = signal(false);
    let message = signal(String::new());
    let alive = std::rc::Rc::new(std::cell::Cell::new(true));
    nsh_core::element::reactive::cleanup({
        let alive = alive.clone();
        move || alive.set(false)
    });
    let request = {
        let site = site.clone();
        move |reset: bool| {
            if busy.get_untracked() {
                return;
            }
            busy.set(true);
            confirm.set(false);
            message.set("请求中…".into());
            let site = site.clone();
            let session = session.clone();
            let alive = alive.clone();
            let slow = alive.clone();
            bg_bounded(
                async move {
                    let path = if reset {
                        "/api/user/tvbox-token/reset"
                    } else {
                        "/api/user/tvbox-token"
                    };
                    let result = api(
                        &site,
                        &session,
                        path,
                        if reset { "POST" } else { "GET" },
                        None,
                        true,
                    )
                    .await;
                    if !alive.get() {
                        return;
                    }
                    busy.set(false);
                    let value = match result {
                        Ok((200, body, _)) => serde_json::from_str::<serde_json::Value>(&body).ok(),
                        _ => None,
                    };
                    if let Some(next) = value
                        .as_ref()
                        .and_then(|value| value["token"].as_str())
                        .filter(|token| !token.is_empty())
                    {
                        token.set(next.to_owned());
                        message.set(if reset {
                            "旧订阅链接已失效".into()
                        } else {
                            String::new()
                        });
                    } else {
                        if reset {
                            token.set(String::new());
                        }
                        message.set("无法读取订阅链接，请刷新核对".into());
                    }
                },
                move || {
                    if slow.get() {
                        busy.set(false);
                        if reset {
                            token.set(String::new());
                        }
                        message.set("请求超时，请刷新核对".into());
                    }
                },
            );
        }
    };
    request(false);
    let reload = request.clone();
    let copy = move || {
        let secret = token.get_untracked();
        let Ok(mut url) = url::Url::parse(&site) else {
            return;
        };
        url.set_path("/api/tvbox/subscribe");
        url.set_query(None);
        url.set_fragment(None);
        {
            let mut query = url.query_pairs_mut();
            query.append_pair("token", &secret);
            if ad.get_untracked() {
                query.append_pair("adFilter", "true");
            }
            if yellow.get_untracked() {
                query.append_pair("yellowFilter", "true");
            }
        }
        let answer = nsh_core::element::set_clipboard(url.to_string());
        bg(async move {
            let result = answer.await;
            message.set(match result {
                nsh_core::element::ClipboardWrite::Written => "已复制订阅链接".into(),
                nsh_core::element::ClipboardWrite::Requested => "已请求系统复制订阅链接".into(),
                nsh_core::element::ClipboardWrite::Failed => "无法复制到剪贴板".into(),
            });
        });
    };
    view()
        .flex_1()
        .gap_3()
        .p_4()
        .child(
            view()
                .flex_row()
                .items_center()
                .gap_2()
                .child(plain_button("返回", scale, back))
                .child(text("TVBox 订阅").text_size(px(18.0 * scale))),
        )
        .child(text(move || message.get()))
        .child(when(
            move || !token.get().is_empty(),
            move || {
                view()
                    .gap_2()
                    .child(
                        view()
                            .p_2()
                            .on_press(move || ad.set(!ad.get_untracked()))
                            .child(text(move || {
                                if ad.get() {
                                    "广告过滤已开启"
                                } else {
                                    "广告过滤已关闭"
                                }
                            })),
                    )
                    .child(
                        view()
                            .p_2()
                            .on_press(move || yellow.set(!yellow.get_untracked()))
                            .child(text(move || {
                                if yellow.get() {
                                    "黄色内容过滤已开启"
                                } else {
                                    "黄色内容过滤已关闭"
                                }
                            })),
                    )
                    .child(primary_button("复制订阅链接", scale, copy.clone()))
                    .child(plain_button("重置订阅链接", scale, move || {
                        confirm.set(true)
                    }))
            },
        ))
        .child(when(
            move || confirm.get(),
            move || {
                let request = request.clone();
                view()
                    .gap_2()
                    .child(text("重置后，已配置的旧订阅链接将失效。"))
                    .child(
                        view()
                            .flex_row()
                            .gap_2()
                            .child(plain_button("取消", scale, move || confirm.set(false)))
                            .child(primary_button("确认重置", scale, move || request(true))),
                    )
            },
        ))
        .child(plain_button("刷新", scale, move || reload(false)))
}
