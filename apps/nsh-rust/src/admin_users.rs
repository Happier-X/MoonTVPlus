use super::*;
use serde_json::Value;

#[derive(Clone, PartialEq)]
struct User {
    name: String,
    role: String,
    banned: bool,
    groups: Vec<String>,
}

#[derive(Clone, Copy, PartialEq)]
enum UserAction {
    Ban,
    Unban,
    SetAdmin,
    CancelAdmin,
}

impl UserAction {
    fn label(self) -> &'static str {
        match self {
            Self::Ban => "封禁",
            Self::Unban => "解封",
            Self::SetAdmin => "设为管理员",
            Self::CancelAdmin => "撤销管理员",
        }
    }

    fn api_action(self) -> &'static str {
        match self {
            Self::Ban => "ban",
            Self::Unban => "unban",
            Self::SetAdmin => "setAdmin",
            Self::CancelAdmin => "cancelAdmin",
        }
    }

    fn prompt(self, user: &User) -> String {
        match self {
            Self::Ban => format!("封禁 {} 并使其登录失效？", user.name),
            Self::Unban => format!("解除对 {} 的封禁？", user.name),
            Self::SetAdmin => format!("将 {} 设为管理员？", user.name),
            Self::CancelAdmin => format!("撤销 {} 的管理员权限并使其登录失效？", user.name),
        }
    }
}

#[derive(Clone, Default, PartialEq)]
struct Page {
    users: Vec<User>,
    number: u64,
    pages: u64,
    query: String,
    status: String,
    busy: bool,
    group_edit: Option<GroupEdit>,
    selected_users: Vec<String>,
    sources: Option<Vec<ManagedSource>>,
    source_form: Option<SourceForm>,
}

#[derive(Clone, PartialEq)]
struct GroupEdit {
    usernames: Vec<String>,
    choices: Vec<String>,
    selected: Vec<String>,
}

#[derive(Clone, Default, PartialEq)]
struct ManagedSource {
    key: String,
    name: String,
    disabled: bool,
    proxy: bool,
    special: bool,
    weight: u64,
    api: String,
    detail: String,
    custom: bool,
}

#[derive(Clone, PartialEq)]
struct SourceForm {
    new: bool,
    source: ManagedSource,
}

#[derive(Clone, Copy, PartialEq)]
enum SourceAction {
    Availability,
    Proxy,
    Special,
    Delete,
}

impl SourceAction {
    fn label(self, source: &ManagedSource) -> &'static str {
        match self {
            Self::Availability if source.disabled => "启用片源",
            Self::Availability => "停用片源",
            Self::Proxy if source.proxy => "关闭代理",
            Self::Proxy => "启用代理",
            Self::Special if source.special => "取消特殊源",
            Self::Special => "设为特殊源",
            Self::Delete => "删除自定义片源",
        }
    }
}

#[derive(Clone)]
pub struct Controller {
    server: Signal<String>,
    token: Signal<String>,
    username: Signal<String>,
    pub role: Signal<String>,
    state: Signal<Page>,
    epoch: Signal<u64>,
}

impl Controller {
    pub fn new(server: Signal<String>, token: Signal<String>, username: Signal<String>) -> Self {
        Self {
            server,
            token,
            username,
            role: signal(String::new()),
            state: signal(Page::default()),
            epoch: signal(0),
        }
    }

    pub fn clear(&self) {
        self.epoch.set(self.epoch.get_untracked() + 1);
        self.role.set(String::new());
        self.state.set(Page::default());
    }

    pub fn open(&self) {
        self.load(1, String::new());
    }

    fn allowed(&self, target: &User) -> bool {
        let role = self.role.get_untracked();
        matches!(role.as_str(), "owner" | "admin")
            && target.name != self.username.get_untracked()
            && (target.role == "user" || (target.role == "admin" && role == "owner"))
    }

    fn load(&self, number: u64, query: String) {
        let url = format!(
            "/api/admin/users?page={number}&limit=15&search={}",
            search::encode_component(&query)
        );
        self.request(url, None, move |state, body: Value| {
            let Some(users) = body["users"].as_array() else {
                state.status = "站点返回的用户列表无法读取".into();
                return;
            };
            state.users = users
                .iter()
                .filter_map(|user| {
                    let groups = user["tags"]
                        .as_array()
                        .into_iter()
                        .flatten()
                        .filter_map(Value::as_str)
                        .map(str::to_owned)
                        .collect();
                    Some(User {
                        name: user["username"].as_str()?.to_owned(),
                        role: user["role"].as_str().unwrap_or("user").to_owned(),
                        banned: user["banned"].as_bool().unwrap_or(false),
                        groups,
                    })
                })
                .collect();
            state.number = number;
            state.pages = body["totalPages"].as_u64().unwrap_or(0);
            state.query = query;
            state.selected_users.clear();
            state.group_edit = None;
            state.sources = None;
        });
    }

    fn load_sources(&self) {
        self.request("/api/admin/config".into(), None, |state, body| {
            let config = &body["Config"];
            let Some(sources) = config["SourceConfig"].as_array() else {
                state.status = "站点返回的片源列表无法读取".into();
                return;
            };
            let special: std::collections::HashSet<_> = config["SpecialSourceApis"].as_array()
                .into_iter().flatten().filter_map(Value::as_str).collect();
            state.sources = Some(sources.iter().filter_map(|source| {
                let key = source["key"].as_str()?;
                Some(ManagedSource {
                key: key.to_owned(),
                name: source["name"].as_str()?.to_owned(),
                disabled: source["disabled"].as_bool().unwrap_or(false),
                proxy: source["proxyMode"].as_bool().unwrap_or(false),
                special: special.contains(key),
                weight: source["weight"].as_u64().unwrap_or_default(),
                api: source["api"].as_str().unwrap_or_default().to_owned(),
                detail: source["detail"].as_str().unwrap_or_default().to_owned(),
                custom: source["from"].as_str() == Some("custom"),
            })}).collect());
            state.group_edit = None;
        });
    }

    fn change_source(&self, source: ManagedSource, change: SourceAction) {
        let action = match change {
            SourceAction::Availability if source.disabled => "enable",
            SourceAction::Availability => "disable",
            SourceAction::Proxy => "toggle_proxy_mode",
            SourceAction::Special => "toggle_special_source",
            SourceAction::Delete if source.custom => "delete",
            SourceAction::Delete => return,
        };
        let body = json!({"action": action, "key": source.key}).to_string();
        self.request("/api/admin/source".into(), Some(body), move |state, _| {
            if change == SourceAction::Delete {
                if let Some(list) = &mut state.sources {
                    list.retain(|row| row.key != source.key);
                }
                state.status = "已删除自定义片源".into();
                return;
            }
            if let Some(target) = state.sources.as_mut().and_then(|list| {
                list.iter_mut().find(|row| row.key == source.key)
            }) {
                match change {
                    SourceAction::Availability => target.disabled = !source.disabled,
                    SourceAction::Proxy => target.proxy = !source.proxy,
                    SourceAction::Special => target.special = !source.special,
                    SourceAction::Delete => {}
                }
            }
            state.status = "已更新站点片源".into();
        });
    }

    fn save_source_weight(&self, source: ManagedSource, weight: u8) {
        let body = json!({"action": "update_weight", "key": source.key, "weight": weight}).to_string();
        self.request("/api/admin/source".into(), Some(body), move |state, _| {
            if let Some(target) = state.sources.as_mut().and_then(|list| {
                list.iter_mut().find(|row| row.key == source.key)
            }) {
                target.weight = u64::from(weight);
            }
            state.status = "已更新片源权重".into();
        });
    }

    fn set_sources_enabled(&self, keys: Vec<String>, enabled: bool) {
        let page = self.state.get_untracked();
        let Some(sources) = page.sources else { return; };
        if keys.is_empty() || !keys.iter().all(|key| sources.iter().any(|source| &source.key == key)) {
            return;
        }
        let body = json!({
            "action": if enabled { "batch_enable" } else { "batch_disable" },
            "keys": keys,
        }).to_string();
        self.request("/api/admin/source".into(), Some(body), move |page, _| {
            if let Some(sources) = &mut page.sources {
                for source in sources.iter_mut().filter(|source| keys.contains(&source.key)) {
                    source.disabled = !enabled;
                }
            }
            page.status = format!("已更新 {} 个片源", keys.len());
        });
    }

    fn save_source_form(&self) {
        let page = self.state.get_untracked();
        let Some(form) = page.source_form else { return; };
        if page.busy { return; }
        let new = form.new;
        let mut source = form.source;
        source.key = source.key.trim().to_owned();
        source.name = source.name.trim().to_owned();
        source.api = source.api.trim().to_owned();
        source.detail = source.detail.trim().to_owned();
        if source.key.is_empty() || source.name.is_empty() || live::playable_url(&source.api).is_none()
            || (!source.detail.is_empty() && live::playable_url(&source.detail).is_none())
        {
            self.state.update(|page| page.status = "请填写标识、名称和有效的 HTTP(S) 接口地址".into());
            return;
        }
        let body = json!({
            "action": if new { "add" } else { "update" },
            "key": source.key, "name": source.name, "api": source.api, "detail": source.detail,
        }).to_string();
        self.request("/api/admin/source".into(), Some(body), move |page, _| {
            if let Some(sources) = &mut page.sources {
                if new {
                    sources.push(source);
                } else if let Some(row) = sources.iter_mut().find(|row| row.key == source.key) {
                    row.name = source.name;
                    row.api = source.api;
                    row.detail = source.detail;
                }
            }
            page.source_form = None;
            page.status = "已保存站点片源".into();
        });
    }

    fn move_source(&self, key: &str, offset: isize) {
        let page = self.state.get_untracked();
        let Some(mut sources) = page.sources else { return; };
        let Some(index) = sources.iter().position(|source| source.key == key) else { return; };
        let Some(target) = index.checked_add_signed(offset).filter(|target| *target < sources.len()) else {
            return;
        };
        sources.swap(index, target);
        let order: Vec<_> = sources.iter().map(|source| source.key.as_str()).collect();
        let body = json!({"action": "sort", "order": order}).to_string();
        self.request("/api/admin/source".into(), Some(body), move |page, _| {
            page.sources = Some(sources);
            page.status = "已更新片源顺序".into();
        });
    }

    fn change_user(&self, user: User, action: UserAction) {
        let page = self.state.get_untracked();
        if !page.users.iter().any(|current| {
            current.name == user.name && current.role == user.role
                && current.banned == user.banned && self.allowed(current)
        }) {
            return;
        }
        if matches!(action, UserAction::SetAdmin | UserAction::CancelAdmin)
            && self.role.get_untracked() != "owner"
        {
            return;
        }
        let body = json!({"action": action.api_action(), "targetUsername": user.name}).to_string();
        self.request("/api/admin/user".into(), Some(body), move |state, _| {
            if let Some(target) = state.users.iter_mut().find(|row| row.name == user.name) {
                match action {
                    UserAction::Ban => target.banned = true,
                    UserAction::Unban => target.banned = false,
                    UserAction::SetAdmin => target.role = "admin".into(),
                    UserAction::CancelAdmin => target.role = "user".into(),
                }
            }
            state.status = format!("已更新 {} 的账号", user.name);
        });
    }

    fn can_edit_groups(&self, user: &User) -> bool {
        let role = self.role.get();
        role == "owner" || (role == "admin"
            && (user.role == "user" || user.name == self.username.get()))
    }

    fn edit_groups(&self, user: User) {
        self.edit_user_groups(vec![user]);
    }

    fn edit_user_groups(&self, users: Vec<User>) {
        if users.is_empty() || users.iter().any(|user| !self.can_edit_groups(user)) {
            return;
        }
        self.request("/api/admin/config".into(), None, move |state, value| {
            let config = &value["Config"]["UserConfig"];
            if !config.is_object() || !(config["Tags"].is_null() || config["Tags"].is_array()) {
                state.status = "站点返回的用户组配置无法读取".into();
                return;
            }
            let mut choices: Vec<_> = config["Tags"].as_array().into_iter().flatten()
                .filter_map(|tag| tag["name"].as_str())
                .map(str::to_owned)
                .chain(users.iter().flat_map(|user| user.groups.iter().cloned()))
                .collect();
            choices.sort();
            choices.dedup();
            if choices.is_empty() {
                state.status = "站点尚未配置用户组".into();
                return;
            }
            let selected = if users.len() == 1 { users[0].groups.clone() } else { Vec::new() };
            let usernames = users.into_iter().map(|user| user.name).collect();
            state.group_edit = Some(GroupEdit { usernames, choices, selected });
        });
    }

    fn save_groups(&self) {
        let page = self.state.get_untracked();
        let Some(edit) = page.group_edit else { return; };
        if !edit.usernames.iter().all(|name| {
            page.users.iter().any(|user| user.name == *name && self.can_edit_groups(user))
        }) {
            return;
        }
        let body = if edit.usernames.len() == 1 {
            json!({"action": "updateUserGroups", "targetUsername": edit.usernames[0], "userGroups": edit.selected})
        } else {
            json!({"action": "batchUpdateUserGroups", "usernames": edit.usernames, "userGroups": edit.selected})
        }.to_string();
        self.request("/api/admin/user".into(), Some(body), move |state, _| {
            for user in state.users.iter_mut().filter(|user| edit.usernames.contains(&user.name)) {
                user.groups = edit.selected.clone();
            }
            state.group_edit = None;
            state.selected_users.clear();
            state.status = "已更新用户组".into();
        });
    }

    fn request(
        &self,
        path: String,
        body: Option<String>,
        result: impl FnOnce(&mut Page, Value) + 'static,
    ) {
        if !matches!(self.role.get_untracked().as_str(), "owner" | "admin")
            || self.state.get_untracked().busy
        {
            return;
        }
        self.state.update(|state| {
            state.busy = true;
            state.status = "请求中…".into();
        });
        let epoch = self.epoch.get_untracked();
        let server = self.server.get_untracked();
        let token = self.token.get_untracked();
        let done = self.clone();
        let slow = self.clone();
        bg_bounded(
            async move {
                let method = if body.is_some() { "POST" } else { "GET" };
                let response = api(&server, &token, &path, method, body, true).await;
                if done.epoch.get_untracked() != epoch {
                    return;
                }
                done.state.update(|state| {
                    state.busy = false;
                    state.status.clear();
                    match response {
                        Ok((code, body, _)) => {
                            let value = serde_json::from_str(&body).unwrap_or_default();
                            if (200..300).contains(&code) {
                                result(state, value);
                            } else {
                                if matches!(code, 401 | 403) {
                                    state.users.clear();
                                    state.sources = None;
                                    state.source_form = None;
                                    state.group_edit = None;
                                }
                                state.status = value["error"]
                                    .as_str()
                                    .unwrap_or("站点拒绝了该操作")
                                    .to_owned();
                            }
                        }
                        Err(ApiError::AuthExpired) => {
                            state.users.clear();
                            state.sources = None;
                            state.source_form = None;
                            state.group_edit = None;
                            state.status = "登录已过期".into();
                        }
                        Err(ApiError::Network(error)) => state.status = error,
                    }
                });
            },
            move || {
                if slow.epoch.get_untracked() == epoch {
                    slow.state.update(|state| {
                        state.busy = false;
                        state.status = "请求超时".into();
                    });
                }
            },
        );
    }
}

pub fn page(controller: Controller, back: impl Fn() + 'static, scale: f32) -> impl IntoElement {
    let draft = signal(String::new());
    let target = signal(None::<(User, UserAction)>);
    let state = controller.state.clone();
    let list = state.clone();
    let confirm = controller.clone();
    let rows = controller.clone();
    let groups = controller.clone();
    let batch_groups = controller.clone();
    let show_groups = state.clone();
    let sources = controller.clone();
    let source_panel = controller.clone();
    let search = {
        let controller = controller.clone();
        move || controller.load(1, draft.get_untracked().trim().to_owned())
    };
    let load_page = move |offset: i64| {
        let state = controller.state.get_untracked();
        let number = state.number.saturating_add_signed(offset);
        if (1..=state.pages).contains(&number) {
            controller.load(number, state.query);
        }
    };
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
                .child(text("站点管理").text_size(px(18.0 * scale)))
                .child(plain_button("片源管理", scale, move || sources.load_sources())),
        )
        .child(when(
            move || show_groups.get().sources.is_some(),
            move || sources_panel(source_panel.clone(), scale),
        ))
        .child(when(
            move || show_groups.get().sources.is_none(),
            move || view()
                .flex_row()
                .gap_2()
                .child(
                    input()
                        .flex_1()
                        .placeholder("搜索用户名")
                        .value(move || draft.get())
                        .on_change(move |value: &str| draft.set(value.to_owned()))
                        .on_submit({
                            let search = search.clone();
                            move |_: &str| search()
                        }),
                )
                .child(primary_button("搜索", scale, search.clone())),
        ))
        .child(text(move || state.get().status))
        .child(when(
            move || show_groups.get().sources.is_none() && show_groups.get().group_edit.is_some(),
            move || group_editor(groups.clone(), scale),
        ))
        .child(when(
            move || show_groups.get().sources.is_none() && target.get().is_some(),
            move || {
                let confirm = confirm.clone();
                view()
                    .p_2()
                    .gap_2()
                    .child(text(move || {
                        target
                            .get()
                            .map(|(user, action)| action.prompt(&user))
                            .unwrap_or_default()
                    }))
                    .child(
                        view()
                            .flex_row()
                            .gap_2()
                            .child(plain_button("取消", scale, move || target.set(None)))
                            .child(primary_button("确认", scale, move || {
                                if !confirm.state.get_untracked().busy {
                                    if let Some((user, action)) = take_signal(target) {
                                        confirm.change_user(user, action);
                                    }
                                }
                            })),
                    )
            },
        ))
        .child(when(
            move || {
                let page = state.get();
                page.sources.is_none() && page.group_edit.is_none() && !page.selected_users.is_empty()
            },
            move || {
                let batch_groups = batch_groups.clone();
                search_option(
                    move || format!("为所选 {} 人分配用户组", state.get().selected_users.len()),
                    scale,
                    move || {
                        let page = state.get_untracked();
                        let selected = page.users.into_iter()
                            .filter(|user| page.selected_users.contains(&user.name)).collect();
                        batch_groups.edit_user_groups(selected);
                    },
                )
            },
        ))
        .child(scroll().flex_1().child(view().gap_2().child(each(
            move || {
                let page = list.get();
                if page.sources.is_some() { Vec::new() } else { page.users }
            },
            |user: &User| user.name.clone(),
            move |user: ReadSignal<User>, _| {
                let rows = rows.clone();
                let role_rows = rows.clone();
                let group_rows = rows.clone();
                let group_press = rows.clone();
                let select_rows = rows.clone();
                let role_user = user.clone();
                let group_user = user.clone();
                view()
                    .gap_2()
                    .p_2()
                    .child(text(move || user.get().name))
                    .child(when(move || select_rows.can_edit_groups(&user.get()), move || {
                        search_option(
                            move || if state.get().selected_users.contains(&user.get().name) {
                                "✓ 已选中".into()
                            } else {
                                "选入批量分组".into()
                            },
                            scale,
                            move || {
                                let name = user.get_untracked().name;
                                state.update(|page| {
                                    if page.busy || page.group_edit.is_some() { return; }
                                    if let Some(index) = page.selected_users.iter().position(|item| *item == name) {
                                        page.selected_users.remove(index);
                                    } else {
                                        page.selected_users.push(name);
                                    }
                                });
                            },
                        )
                    }))
                    .child(text(move || {
                        let current = user.get();
                        let role = match current.role.as_str() {
                            "owner" => "站长",
                            "admin" => "管理员",
                            _ => "用户",
                        };
                        let status = if current.banned {
                            "已封禁"
                        } else {
                            "正常"
                        };
                        if current.groups.is_empty() {
                            format!("{role} · {status}")
                        } else {
                            format!("{role} · {status} · {}", current.groups.join("、"))
                        }
                    }))
                    .child(when(
                        move || rows.allowed(&user.get()),
                        move || {
                            search_option(
                                move || if user.get().banned { UserAction::Unban } else { UserAction::Ban }.label().into(),
                                scale,
                                move || {
                                    let user = user.get_untracked();
                                    let action = if user.banned { UserAction::Unban } else { UserAction::Ban };
                                    target.set(Some((user, action)));
                                },
                            )
                        },
                    ))
                    .child(when(
                        { let user = group_user.clone(); move || group_rows.can_edit_groups(&user.get()) },
                        move || {
                            let controller = group_press.clone();
                            let user = group_user.clone();
                            plain_button("分配用户组", scale, move || controller.edit_groups(user.get_untracked()))
                        },
                    ))
                    .child(when(
                        {
                            let user = role_user.clone();
                            move || role_rows.role.get() == "owner" && role_rows.allowed(&user.get())
                        },
                        move || {
                            let user = role_user.clone();
                            search_option(
                                move || if user.get().role == "admin" {
                                    UserAction::CancelAdmin
                                } else {
                                    UserAction::SetAdmin
                                }.label().into(),
                                scale,
                                move || {
                                    let user = user.get_untracked();
                                    let action = if user.role == "admin" { UserAction::CancelAdmin } else { UserAction::SetAdmin };
                                    target.set(Some((user, action)));
                                },
                            )
                        },
                    ))
            },
        ))))
        .child(when(
            move || show_groups.get().sources.is_none(),
            move || view()
                .flex_row()
                .items_center()
                .gap_2()
                .child(plain_button("上一页", scale, {
                    let load_page = load_page.clone();
                    move || load_page(-1)
                }))
                .child(text(move || {
                    let page = state.get();
                    format!("{} / {}", page.number.max(1), page.pages.max(1))
                }))
                .child(plain_button("下一页", scale, {
                    let load_page = load_page.clone();
                    move || load_page(1)
                })),
        ))
}

fn sources_panel(controller: Controller, scale: f32) -> impl IntoElement {
    let pending = signal(None::<(ManagedSource, SourceAction)>);
    let weight_source = signal(None::<ManagedSource>);
    let weight_input = signal(String::new());
    let weight_error = signal(false);
    let batch_keys = signal(Vec::<String>::new());
    let batch = signal(None::<(Vec<String>, bool)>);
    let state = controller.state.clone();
    let change = controller.clone();
    let edit_weight = controller.clone();
    let edit_source = controller.clone();
    let reorder = controller.clone();
    let apply_batch = controller.clone();
    view().gap_2().p_2()
        .child(view().flex_row().flex_wrap().items_center().gap_2()
            .child(text("站点片源"))
            .child(plain_button("新增片源", scale, move || {
                if state.get_untracked().busy { return; }
                pending.set(None);
                weight_source.set(None);
                state.update(|page| page.source_form = Some(SourceForm {
                    new: true, source: ManagedSource { custom: true, ..Default::default() },
                }));
            }))
            .child(plain_button("返回用户列表", scale, move || {
                state.update(|page| {
                    if !page.busy {
                        page.sources = None;
                        page.source_form = None;
                    }
                });
            })))
        .child(when(
            move || state.get().source_form.is_some(),
            move || source_form(edit_source.clone(), scale),
        ))
        .child(when(
            move || state.get().source_form.is_none() && !batch_keys.get().is_empty() && batch.get().is_none(),
            move || view().flex_row().flex_wrap().gap_2()
                .child(plain_button("批量启用", scale, move || {
                    batch.set(Some((batch_keys.get_untracked(), true)));
                }))
                .child(plain_button("批量停用", scale, move || {
                    batch.set(Some((batch_keys.get_untracked(), false)));
                }))
                .child(plain_button("清空选择", scale, move || batch_keys.set(Vec::new()))),
        ))
        .child(when(move || batch.get().is_some(), move || {
            let apply = apply_batch.clone();
            view().gap_2()
                .child(text(move || batch.get().map(|(keys, enabled)| {
                    let action = if enabled { "启用" } else { "停用" };
                    format!("{action}所选 {} 个片源？", keys.len())
                }).unwrap_or_default()))
                .child(view().flex_row().gap_2()
                    .child(plain_button("取消", scale, move || batch.set(None)))
                    .child(primary_button("确认批量操作", scale, move || {
                        if state.get_untracked().busy { return; }
                        if let Some((keys, enabled)) = take_signal(batch) {
                            apply.set_sources_enabled(keys, enabled);
                        }
                    })))
        }))
        .child(when(
            move || pending.get().is_some(),
            move || {
                let change = change.clone();
                view().gap_1()
                    .child(text(move || pending.get().map(|(source, action)| {
                        if action == SourceAction::Delete {
                            format!("删除 {}？站点会同时清除该片源的权限引用。", source.name)
                        } else {
                            format!("{} · {}？", action.label(&source), source.name)
                        }
                    }).unwrap_or_default()))
                    .child(view().flex_row().gap_2()
                        .child(plain_button("取消", scale, move || pending.set(None)))
                        .child(primary_button("确认", scale, move || {
                            if !state.get_untracked().busy {
                                if let Some((source, action)) = take_signal(pending) {
                                    change.change_source(source, action);
                                }
                            }
                        })))
            },
        ))
        .child(when(
            move || weight_source.get().is_some(),
            move || {
                let edit_weight = edit_weight.clone();
                view().gap_1()
                    .child(text(move || weight_source.get().map(|source| {
                        format!("{} 的优选权重", source.name)
                    }).unwrap_or_default()))
                    .child(input().value(move || weight_input.get()).placeholder("0 到 100")
                        .on_change(move |value: &str| {
                            weight_input.set(value.to_owned());
                            weight_error.set(false);
                        }))
                    .child(when(move || weight_error.get(), || text("请输入 0 到 100 之间的整数")))
                    .child(view().flex_row().gap_2()
                        .child(plain_button("取消", scale, move || weight_source.set(None)))
                        .child(primary_button("保存权重", scale, move || {
                            if state.get_untracked().busy { return; }
                            let Ok(weight) = weight_input.get_untracked().trim().parse::<u8>() else {
                                weight_error.set(true);
                                return;
                            };
                            if weight > 100 {
                                weight_error.set(true);
                                return;
                            }
                            if let Some(source) = take_signal(weight_source) {
                                edit_weight.save_source_weight(source, weight);
                            }
                        })))
            },
        ))
        .child(scroll().max_h(px(360.0 * scale)).child(view().gap_1().child(each(
            move || {
                let page = state.get();
                if page.source_form.is_some() { Vec::new() } else { page.sources.unwrap_or_default() }
            },
            |source: &ManagedSource| source.key.clone(),
            move |source: ReadSignal<ManagedSource>, _| {
                let reorder = reorder.clone();
                view().gap_1().p_2()
                    .child(search_option(move || if batch_keys.get().contains(&source.get().key) {
                        "✓ 已选中".into()
                    } else { "选入批量操作".into() }, scale, move || {
                        if state.get_untracked().busy || batch.get_untracked().is_some() { return; }
                        let key = source.get_untracked().key;
                        batch_keys.update(|keys| {
                            if keys.contains(&key) { keys.retain(|item| item != &key); }
                            else { keys.push(key); }
                        });
                    }))
                    .child(text(move || {
                        let source = source.get();
                        let status = if source.disabled { "已停用" } else { "已启用" };
                        let proxy = if source.proxy { "代理已开启" } else { "代理已关闭" };
                        let special = if source.special { " · 特殊源" } else { "" };
                        format!("{} · {status} · {proxy}{special}", source.name)
                    }))
                    .child(view().flex_row().flex_wrap().gap_2().children(
                        [SourceAction::Availability, SourceAction::Proxy, SourceAction::Special].into_iter().map(move |action| {
                            search_option(move || action.label(&source.get()).to_owned(), scale,
                                move || {
                                    weight_source.set(None);
                                    pending.set(Some((source.get_untracked(), action)));
                                })
                        }),
                    ).child(search_option(move || format!("权重 {}", source.get().weight), scale, move || {
                        let current = source.get_untracked();
                        pending.set(None);
                        weight_input.set(current.weight.to_string());
                        weight_error.set(false);
                        weight_source.set(Some(current));
                    })).child(when(move || source.get().custom, move || {
                        plain_button("编辑资料", scale, move || {
                            if state.get_untracked().busy { return; }
                            pending.set(None);
                            weight_source.set(None);
                            state.update(|page| page.source_form = Some(SourceForm {
                                new: false, source: source.get_untracked(),
                            }));
                        })
                    })).child(when(move || source.get().custom, move || {
                        plain_button("删除片源", scale, move || {
                            if state.get_untracked().busy { return; }
                            weight_source.set(None);
                            pending.set(Some((source.get_untracked(), SourceAction::Delete)));
                        })
                    })).children([("上移", -1), ("下移", 1)].into_iter().map(move |(label, offset)| {
                        let reorder = reorder.clone();
                        plain_button(label, scale, move || {
                            reorder.move_source(&source.get_untracked().key, offset);
                        })
                    })))
            },
        ))))
}

fn source_form(controller: Controller, scale: f32) -> impl IntoElement {
    let state = controller.state;
    view().gap_2()
        .child(when(
            move || state.get().source_form.is_some_and(|form| form.new),
            move || source_field(state, "片源标识", |source| &mut source.key),
        ))
        .child(when(
            move || state.get().source_form.is_some_and(|form| !form.new),
            move || text(move || state.get().source_form.map(|form| form.source.key).unwrap_or_default()),
        ))
        .child(source_field(state, "片源名称", |source| &mut source.name))
        .child(source_field(state, "采集接口地址", |source| &mut source.api))
        .child(source_field(state, "详情地址（可选）", |source| &mut source.detail))
        .child(view().flex_row().gap_2()
            .child(plain_button("取消", scale, move || state.update(|page| {
                if !page.busy { page.source_form = None; }
            })))
            .child(primary_button("保存片源", scale, move || controller.save_source_form())))
}

fn source_field(
    state: Signal<Page>,
    label: &'static str,
    field: fn(&mut ManagedSource) -> &mut String,
) -> impl IntoElement {
    view().gap_1()
        .child(text(label))
        .child(input().placeholder(label)
            .value(move || state.get().source_form.map(|mut form| {
                std::mem::take(field(&mut form.source))
            }).unwrap_or_default())
            .on_change(move |value: &str| state.update(|page| {
                if !page.busy {
                    if let Some(form) = &mut page.source_form {
                        *field(&mut form.source) = value.to_owned();
                    }
                }
            })))
}

fn group_editor(controller: Controller, scale: f32) -> impl IntoElement {
    let state = controller.state.clone();
    let choices = state.clone();
    let selected = state.clone();
    let close = state.clone();
    view().p_2().gap_2()
        .child(text(move || state.get().group_edit.map(|edit| {
            format!("替换 {} 的现有用户组。未选组时会清空。", edit.usernames.join("、"))
        }).unwrap_or_default()))
        .child(scroll().max_h(px(160.0 * scale)).child(view().gap_1().child(each(
            move || choices.get().group_edit.map(|edit| edit.choices).unwrap_or_default(),
            |name: &String| name.clone(),
            move |name: ReadSignal<String>, _| {
                let selected = selected.clone();
                let toggle = selected.clone();
                let choice = name.clone();
                search_option(move || {
                    let name = name.get();
                    if selected.get().group_edit.is_some_and(|edit| edit.selected.contains(&name)) {
                        format!("✓ {name}")
                    } else {
                        name
                    }
                }, scale, move || {
                    let name = choice.get_untracked();
                    toggle.update(|page| {
                        if page.busy { return; }
                        if let Some(edit) = &mut page.group_edit {
                            if let Some(index) = edit.selected.iter().position(|value| value == &name) {
                                edit.selected.remove(index);
                            } else {
                                edit.selected.push(name);
                            }
                        }
                    });
                })
            },
        ))))
        .child(view().flex_row().gap_2()
            .child(plain_button("取消", scale, move || close.update(|page| {
                if !page.busy { page.group_edit = None; }
            })))
            .child(primary_button("确认替换用户组", scale, move || controller.save_groups())))
}
