use super::*;
use serde_json::Value;

const PATH: &str = "/api/offline-download";

#[derive(Clone, PartialEq)]
struct Task {
    id: String,
    title: String,
    source: String,
    video: String,
    episode: u64,
    status: String,
    progress: u64,
}

impl Task {
    fn from_value(value: &Value) -> Option<Self> {
        Some(Self {
            id: value["id"].as_str()?.to_owned(),
            title: value["title"].as_str()?.to_owned(),
            source: value["source"].as_str()?.to_owned(),
            video: value["videoId"].as_str()?.to_owned(),
            episode: value["episodeIndex"].as_u64()?,
            status: value["status"].as_str()?.to_owned(),
            progress: value["progress"].as_f64().unwrap_or(0.0).clamp(0.0, 100.0) as u64,
        })
    }
}

#[derive(Clone)]
pub struct Controller {
    site: Signal<String>,
    token: Signal<String>,
    pub enabled: Signal<bool>,
    tasks: Signal<Vec<Task>>,
    busy: Signal<bool>,
    status: Signal<String>,
    generation: Signal<u64>,
}

impl Controller {
    pub fn new(site: Signal<String>, token: Signal<String>) -> Self {
        Self {
            site,
            token,
            enabled: signal(false),
            tasks: signal(Vec::new()),
            busy: signal(false),
            status: signal(String::new()),
            generation: signal(0),
        }
    }

    pub fn clear(&self) {
        self.generation.set(self.generation.get_untracked() + 1);
        self.enabled.set(false);
        self.tasks.set(Vec::new());
        self.busy.set(false);
        self.status.set(String::new());
    }

    pub fn refresh(&self) {
        self.request("GET", PATH.to_owned(), None);
    }

    pub fn eligible(selection: &detail::Selection) -> bool {
        !selection.info.source.is_empty()
            && !selection.info.id.is_empty()
            && url::Url::parse(&selection.url).is_ok_and(|url| {
                let path = url.path().to_ascii_lowercase();
                matches!(url.scheme(), "http" | "https")
                    && url.has_host()
                    && url.username().is_empty()
                    && url.password().is_none()
                    && (path.ends_with(".m3u8") || path.contains("/m3u8/"))
            })
    }

    pub fn enqueue(&self, selection: &detail::Selection) {
        if !Self::eligible(selection) {
            return;
        }
        let info = &selection.info;
        let body = json!({
            "source": info.source, "videoId": info.id, "episodeIndex": selection.index,
            "title": format!("{}_第{}集", info.title, selection.index + 1),
            "m3u8Url": selection.url,
            "metadata": {
                "videoTitle": info.title, "cover": info.poster, "description": info.description,
                "year": info.year, "totalEpisodes": info.episodes.len(),
            }
        })
        .to_string();
        self.request("POST", PATH.to_owned(), Some(body));
    }

    fn request(&self, method: &'static str, path: String, body: Option<String>) {
        if !self.enabled.get_untracked() || self.busy.get_untracked() {
            return;
        }
        self.busy.set(true);
        self.status.set("请求中…".into());
        let site = self.site.get_untracked();
        let token = self.token.get_untracked();
        let epoch = self.generation.get_untracked();
        let done = self.clone();
        let slow = self.clone();
        bg_bounded(
            async move {
                let result = api(&site, &token, &path, method, body, true).await;
                if done.generation.get_untracked() != epoch {
                    return;
                }
                done.busy.set(false);
                match result {
                    Ok((code, body, _)) => {
                        let value = serde_json::from_str::<Value>(&body).unwrap_or_default();
                        if (200..300).contains(&code) {
                            if method == "GET" {
                                if let Some(tasks) = value["tasks"].as_array() {
                                    done.tasks
                                        .set(tasks.iter().filter_map(Task::from_value).collect());
                                    done.status.set(String::new());
                                } else {
                                    done.status.set("无法读取任务列表".into());
                                }
                            } else {
                                done.status
                                    .set(value["message"].as_str().unwrap_or("已提交").to_owned());
                                if method != "POST" {
                                    done.refresh();
                                }
                            }
                        } else {
                            done.status.set(
                                value["error"]
                                    .as_str()
                                    .or_else(|| value["message"].as_str())
                                    .unwrap_or("站点未接受任务请求")
                                    .to_owned(),
                            );
                        }
                    }
                    Err(ApiError::AuthExpired) => done.status.set("登录已过期".into()),
                    Err(ApiError::Network(error)) => done.status.set(error),
                }
            },
            move || {
                if slow.generation.get_untracked() == epoch {
                    slow.busy.set(false);
                    slow.status.set("任务请求超时，请刷新列表核对".into());
                }
            },
        );
    }

    pub fn feedback(&self) -> Signal<String> {
        self.status.clone()
    }
}

pub fn page(
    controller: Controller,
    play: impl Fn(String, String) + Clone + 'static,
    back: impl Fn() + 'static,
    scale: f32,
) -> impl IntoElement {
    let refresh = controller.clone();
    let tasks = controller.tasks.clone();
    let status = controller.status.clone();
    let confirm = signal(None::<(String, String)>);
    let show = confirm.clone();
    let delete = controller.clone();
    let site = controller.site.clone();
    let retry = controller.clone();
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
                .child(text("站点离线下载").text_size(px(18.0 * scale)))
                .child(plain_button("刷新", scale, move || refresh.refresh())),
        )
        .child(text(move || {
            let message = status.get();
            if message.is_empty() && tasks.get().is_empty() {
                "暂无任务".to_owned()
            } else {
                message
            }
        }))
        .child(when(
            move || show.get().is_some(),
            move || {
                let delete = delete.clone();
                view()
                    .p_2()
                    .gap_2()
                    .child(text(move || {
                        confirm
                            .get()
                            .map(|(_, title)| format!("删除「{title}」及站点已下载文件？"))
                            .unwrap_or_default()
                    }))
                    .child(
                        view()
                            .flex_row()
                            .gap_2()
                            .child(plain_button("取消", scale, move || confirm.set(None)))
                            .child(primary_button("确认删除", scale, move || {
                                if delete.busy.get_untracked() {
                                    return;
                                }
                                if let Some((id, _)) = confirm.get_untracked() {
                                    delete.request(
                                        "DELETE",
                                        format!("{PATH}?taskId={}", search::encode_component(&id)),
                                        None,
                                    );
                                    confirm.set(None);
                                }
                            })),
                    )
            },
        ))
        .child(scroll().flex_1().child(view().gap_2().child(each(
            move || tasks.get(),
            |task: &Task| task.id.clone(),
            move |task: ReadSignal<Task>, _| {
                let retry = retry.clone();
                let play = play.clone();
                view()
                    .p_2()
                    .gap_2()
                    .child(text(move || task.get().title))
                    .child(text(move || {
                        let row = task.get();
                        let state = match row.status.as_str() {
                            "pending" => "排队中",
                            "downloading" => "下载中",
                            "completed" => "已完成",
                            "error" => "失败",
                            "paused" => "已暂停",
                            _ => "未知状态",
                        };
                        format!("{state} · {}%", row.progress)
                    }))
                    .child(
                        view()
                            .flex_row()
                            .gap_2()
                            .child(when(
                                move || task.get().status == "completed",
                                move || {
                                    let play = play.clone();
                                    plain_button("播放", scale, move || {
                                        let row = task.get_untracked();
                                        // Only use task identifiers from the authenticated list.
                                        // Reject path delimiters even after URL decoding.
                                        let valid = |part: &str| {
                                            !part.is_empty()
                                                && part != "."
                                                && part != ".."
                                                && !part.contains(['/', '\\', '%'])
                                        };
                                        if !valid(&row.source) || !valid(&row.video) {
                                            return;
                                        }
                                        let url = format!(
                                            "{}/api/offline-download/local/{}/{}/{}/playlist.m3u8",
                                            site.get_untracked().trim_end_matches('/'),
                                            search::encode_component(&row.source),
                                            search::encode_component(&row.video),
                                            row.episode
                                        );
                                        play(row.title, url);
                                    })
                                },
                            ))
                            .child(when(
                                move || matches!(task.get().status.as_str(), "paused" | "error"),
                                move || {
                                    let retry = retry.clone();
                                    plain_button("重试", scale, move || {
                                        let id = task.get_untracked().id;
                                        retry.request(
                                            "PUT",
                                            format!(
                                                "{PATH}?taskId={}&action=retry",
                                                search::encode_component(&id)
                                            ),
                                            None,
                                        );
                                    })
                                },
                            ))
                            .child(plain_button("删除", scale, move || {
                                let row = task.get_untracked();
                                confirm.set(Some((row.id, row.title)));
                            })),
                    )
            },
        ))))
}
