//! Batch 5 playback UI: native Video, seeking, site play records and HLS qualities.
use super::*;
use detail::Selection;

pub fn page(port: Signal<u16>, server: Signal<String>, token: Signal<String>, danmaku_default: Signal<bool>,
    selection: Signal<Selection>, back: impl Fn() + Clone + 'static, sources: detail::Controller,
    room: watch_room::Controller, offline: offline::Controller, landscape: Signal<bool>, paused: Signal<bool>,
    cast_starting: std::rc::Rc<std::cell::Cell<bool>>,
) -> impl IntoElement {
    let favorite = sources.favorite.clone();
    let favorite_busy = sources.favorite_busy.clone();
    let source_busy = sources.source_busy.clone();
    let source_notice = sources.source_notice.clone();
    let record_notice = sources.record_notice.clone();
    let toggle_favorite = { let sources = sources.clone(); move || {
        if !sources.source_busy.get_untracked() { sources.toggle_favorite(); }
    }};
    let rate = signal(1.0_f32);
    // 弹幕：一次播放页一个控制器，选集一变就重新按标题取这一集的弹幕。
    let danmaku = super::danmaku::Controller::new(
        server.clone(), token.clone(), danmaku_default.get_untracked(),
    );
    {
        let danmaku = danmaku.clone();
        effect(move || danmaku.set_default(danmaku_default.get()));
    }
    {
        let danmaku = danmaku.clone();
        let selection = selection.clone();
        effect(move || {
            let selected = selection.get();
            if !standalone(&selected) {
                danmaku.open(&selected);
            }
        });
    }
    // Landscape is the player's own full screen: a phone in a rotation lock
    // still turns when asked, and back leaves it before leaving the page.
    // The root's own size: portrait keeps the picture in a screen's shape and
    // leaves the rest for what is playing.
    let page_size = signal((0.0_f32, 0.0_f32));
    let initial = selection.get();
    let episode_picker = EpisodePicker::new(selection, &initial.info);
    let standalone_mode = standalone(&initial);
    let alive = std::sync::Arc::new(std::sync::atomic::AtomicBool::new(true));
    {
        let danmaku = danmaku.clone();
        let paused = paused.clone();
        let rate = rate.clone();
        effect(move || danmaku.set_transport(paused.get(), f64::from(rate.get())));
    }
    nsh_core::element::reactive::cleanup({
        let alive = alive.clone();
        let danmaku = danmaku.clone();
        move || {
            alive.store(false, std::sync::atomic::Ordering::Release);
            danmaku.clear();
        }
    });
    // The page identity is the source+id pair, not the episode: switching
    // episodes inside this page must not invalidate its own async work.
    let identity_key = format!("{}+{}", initial.info.source, initial.info.id);
    let current_instance = {
        let alive = alive.clone(); let selection = selection.clone();
        let server = server.clone(); let token = token.clone();
        let identity = identity_key.clone(); let site = server.get();
        // The session token is not part of this page's identity: the site
        // rotates it whenever any request refreshes, and a page that treated
        // the old value as "no longer me" stopped saving progress mid-episode.
        // A signed-out app still ends the page.
        move || alive.load(std::sync::atomic::Ordering::Acquire)
            && server.get() == site && !token.get().is_empty()
            && { let selected = selection.get();
                format!("{}+{}", selected.info.source, selected.info.id) == identity }
    };
    let carried = initial.resume.as_ref().filter(|record| {
        record.key == format!("{}+{}", initial.info.source, initial.info.id)
            && record.index == (initial.index + 1) as f64
            && record.total_time.is_finite() && record.total_time >= 0.0
            && record.play_time.is_finite() && record.play_time >= 0.0
    });
    let local = if standalone_mode { None } else { load_episode_progress(&initial.info, initial.index) };
    let (initial_position, initial_total) = match (carried, local) {
        (Some(record), Some((position, duration, saved_at))) if record.save_time > 0.0 && saved_at > record.save_time => {
            (position, duration)
        }
        (Some(record), _) => (if record.total_time > 0.0 {
            record.play_time.min(record.total_time)
        } else { record.play_time }, record.total_time),
        (None, Some((position, duration, _))) => (position, duration),
        (None, None) => (0.0, 0.0),
    };
    let position = signal(initial_position);
    // 网页 `EpisodeSelector` 也把播放记录里的那一集算作已看；记录由网页或另一台
    // 设备写下时，手机的绿点也不会缺。
    let watched_record = signal(carried.map(|record| (record.index as usize, record.play_time)));
    // The last position native playback actually reported. A media error can
    // leave the player reporting 0; retries and record writes must fall back
    // to this instead of overwriting a real record with the start of the episode.
    let last_valid_position = signal(initial_position);
    let cast_visible = signal(false);
    let cast_checkpoint = signal(None::<(u64, f64)>);
    let duration = signal(initial_total);
    let loaded = signal(false);
    // 居中「正在缓冲…」挂在哪个代次的媒体会话上（`Some(代次)` = 这条会话还在等
    // 数据）。它的过期由 `BufferStall` 判，见那里为什么需要。
    let buffering_attempt = signal(None::<u64>);
    let playing_attempt = signal(None::<u64>);
    // 底部进度条的「已缓冲到第几秒」。`None` = 未知：手机上现在一直是 `None`，
    // 因为 `VideoBox` 不上报缓冲位置——`getBufferPercentage()` 直接写死 0
    // （`nsh-platform-android-0.7.2/java/com/longbridge/nsh/VideoBox.java:386-389`），
    // 进度事件也只有 `currentTime`/`duration`（同文件 :185-193）。所以这条不拿
    // 代理转发过的字节数、也不拿播放进度去凑，界面保持「未知」（见 `buffered_ratio`）。
    //
    // 平台哪天报了缓冲位置，唯一的接线点就是这里 + 进度回调：把它的秒数写进
    // 这条信号（会话/定位处已经替它清过帐），进度条就会自己长出缓冲层。
    let buffered_end = signal(None::<f64>);
    // 缓冲事件与播放时钟的合账：`BUFFER` 只有开始/结束两条，结束不保证到。
    let buffer_stall = std::sync::Arc::new(std::sync::Mutex::new(BufferStall::default()));
    if !standalone_mode {
        effect({
            let room = room.clone();
            let selection = selection.clone();
            let position = position.clone();
            let paused = paused.clone();
            let rate = rate.clone();
            let loaded = loaded.clone();
            let previous = std::cell::RefCell::new(
                None::<(std::time::Instant, (String, String, usize), bool, f32, f64)>
            );
            move || {
                if !room.owns_room() || !loaded.get() || source_busy.get() { return; }
                let selected = selection.get();
                let time = position.get();
                let paused = paused.get();
                let rate = rate.get();
                let now = std::time::Instant::now();
                let key = (selected.info.source.clone(), selected.info.id.clone(), selected.index);
                let mut last = previous.borrow_mut();
                let change = last.as_ref().is_none_or(|(_, prior, _, _, _)| prior != &key);
                if let Some((at, _, was_paused, old_rate, old_time)) = last.as_ref() {
                    if !change && *was_paused == paused && *old_rate == rate
                        && (time - *old_time).abs() < 3.0
                        && now.duration_since(*at) < Duration::from_secs(1) {
                        return;
                    }
                }
                room.publish(&selected, time, !paused, rate, change);
                *last = Some((now, key, paused, rate, time));
            }
        });
    }
    // 跳过片头片尾: the site keeps an intro offset and a negative outro offset
    // per title, and the web player honours them while it plays.
    let skip_on = signal(false);
    let skip_intro = signal(0.0_f64);
    let skip_outro = signal(0.0_f64);
    let intro_skipped = signal(false);
    let outro_skipped = signal(false);
    {
        let server = server.clone(); let token = token.clone();
        let valid = current_instance.clone();
        let intro = skip_intro.clone(); let outro = skip_outro.clone();
        let switch_on = skip_on.clone();
        let source = initial.info.source.clone(); let id = initial.info.id.clone();
        if !source.is_empty() && !id.is_empty() {
            bg_bounded(async move {
                let path = format!("/api/skipconfigs?source={}&id={}",
                    urlencoding::encode(&source), urlencoding::encode(&id));
                let result = api(&server.get(), &token.get(), &path, "GET", None, true).await;
                if !valid() { return; }
                let Ok((200, body, _)) = result else { return; };
                let Ok(value) = serde_json::from_str::<serde_json::Value>(&body) else { return; };
                let on = value["enable"].as_bool().unwrap_or(false);
                switch_on.set(on);
                // Offsets only mean something with the switch on, as on the web.
                if !on { return; }
                intro.set(value["intro_time"].as_f64().unwrap_or(0.0).max(0.0));
                outro.set(value["outro_time"].as_f64().unwrap_or(0.0).min(0.0));
            }, || {});
        }
    }
    let error = signal(String::new());
    // Set by a native media error or by a load that never arrived. Progress
    // events from a failed player are ignored (they may report 0) until a new
    // media generation reports LOAD; the banner itself is only retired by real
    // playback evidence (`PlaybackRecovery`).
    let media_failed = signal(false);
    // 「画面真的在播」的判据，以及屏幕上这条中断提示属于哪一次媒体失败。
    // 提示跟着当前这条会话走，而不是跟着历史某一刻走：见 `PlaybackRecovery`。
    let recovery = std::sync::Arc::new(std::sync::Mutex::new(PlaybackRecovery::default()));
    let session_failed = { let recovery = recovery.clone(); move |generation: u64, text: String| -> bool {
        recovery.lock().unwrap_or_else(|error| error.into_inner()).failed(generation, text)
    }};
    // 屏幕上那条媒体失败的文案：在播的证据成立时，用它把同一段文案撤掉。
    let media_failure_text = { let recovery = recovery.clone(); move || -> Option<String> {
        recovery.lock().unwrap_or_else(|error| error.into_inner()).failure_text()
    }};
    // 记一次进度采样；返回 `Some(文案)` = 这条会话已被证明真的在播。
    let playback_recovered = { let recovery = recovery.clone(); move |generation: u64, position: f64, paused: bool| -> Option<String> {
        recovery.lock().unwrap_or_else(|error| error.into_inner())
            .observe(generation, position, now_seconds(), paused)
    }};
    let qualities = signal(Vec::<String>::new());
    let quality = signal(0_usize);
    // 「自动」= 档位由代理按这条会话的实测吞吐选（从最低码率起步）；
    // `false` = 用户手选了固定码率，自适应该让位。
    let quality_auto = signal(true);
    // 当前主清单每一档声明的分辨率高度，与 `qualities` 同下标。手选的固定档
    // 跨集/换源时靠它在新列表里找回同一档（见 `match_rung`）；投屏的默认
    // 最高档也用它（与基线 `default_variant` 同一判据）。
    let quality_heights = signal(Vec::<u32>::new());
    // 用户手选过的固定档（`None` = 没手选过，走「自动」）。它跨集、跨源保留：
    // 新片源没有同一档时用 `match_rung` 找最近可用档兜底，绝不因为找不到同档
    // 就静默把手动改成自动。
    let manual_quality = signal(None::<QualityPick>);
    let bar_width = signal(0.0_f32);
    let controls_height = signal(80.0_f32);
    let bar_start = signal(None::<f32>);
    let seek_target = signal(if initial_position > 0.0 {
        Some(resume_target_for(initial_position, initial_total))
    } else { None::<f64> });
    // Target remains pending until native progress confirms the seek.
    let seek_issued = signal(false);
    let manual_seek = signal(false);
    // An explicit seek to the start must not be mistaken for a failed player's
    // transient 0 when the record is written.
    let seek_to_start = signal(false);
    let restore_pending = signal(!standalone_mode && initial.resume.is_none());
    let restore_failed = signal(false);
    let seek_generation = signal(0_u64);
    let restart_attempt = signal(0_u64);
    let record_retry = signal(0_u64);
    let record_request = signal(0_u64);
    let record_failed = signal(false);
    // A source switch carries the last position in Selection::resume; apply it
    // before the new media prepares so the switch resumes instead of starting
    // over. Episode changes keep their own local-progress path.
    {
        let change = selection.clone();
        let position = position.clone();
        let duration = duration.clone();
        let target = seek_target.clone();
        let issued = seek_issued.clone();
        let loaded = loaded.clone();
        let error = error.clone();
        let restart = restart_attempt.clone();
        let last_valid = last_valid_position.clone();
        let manual = manual_seek.clone();
        let media_failed = media_failed.clone();
        let start = seek_to_start.clone();
        let failed = restore_failed.clone();
        let previous = std::cell::RefCell::new(format!("{}+{}", initial.info.source, initial.info.id));
        effect(move || {
            let selected = change.get();
            let key = format!("{}+{}", selected.info.source, selected.info.id);
            if *previous.borrow() == key { return; }
            *previous.borrow_mut() = key.clone();
            let resume = selected.resume.as_ref().filter(|record| {
                record.key == key && record.index == (selected.index + 1) as f64
                    && record.play_time.is_finite() && record.total_time.is_finite()
            }).map(|record| (record.play_time.max(0.0), record.total_time.max(0.0)));
            let (at, total) = resume.unwrap_or((0.0, 0.0));
            position.set(at);
            duration.set(total);
            last_valid.set(at);
            target.set(Some(at));
            issued.set(false);
            loaded.set(false);
            manual.set(false);
            start.set(false);
            failed.set(false);
            error.set(String::new());
            // 新会话不继承上一条会话的失败：进度从这一条重新算（代次也变了）。
            media_failed.set(false);
            restart.set(restart.get_untracked() + 1);
        });
    }
    // Each target change owns a deadline; obsolete deadlines cannot fail a newer seek.
    effect({
        let target = seek_target.clone(); let error = error.clone();
        let current_instance = current_instance.clone();
        let sources = sources.clone();
        let room = room.clone();
        let stall = buffer_stall.clone();
        move || {
            let pending = target.get();
            // 一次定位：旧位置上的卡住点与旧的已缓冲范围都不作数，等播放器按新
            // 位置重新报（不把上一段的缓冲比例沿用到这一段）。
            if pending.is_some() {
                stall.lock().unwrap_or_else(|error| error.into_inner()).seek();
                buffering_attempt.set(None);
                buffered_end.set(None);
            }
            let _attempt = restart_attempt.get();
            let is_paused = paused.get();
            let generation = seek_generation.get_untracked() + 1;
            seek_generation.set(generation);
            // Android 暂停时不发送进度事件，恢复播放后再开始等待定位确认。
            if pending.is_none() || is_paused { return; }
            let target = target.clone(); let error = error.clone();
            let valid = current_instance.clone();
            let sources = sources.clone();
            let room = room.clone();
            let task = spawn(async move {
                timer(PAGE_TIMEOUT).await;
                if valid() && seek_generation.get() == generation && target.get().is_some() {
                    if sources.reject_source("新片源进度恢复超时", Some(room)) { return; }
                    // Give the seek up instead of holding it forever: a target
                    // that never confirms freezes the clock and the save path.
                    target.set(None);
                    restore_failed.set(true);
                    error.set(if cast_checkpoint.get_untracked().is_some_and(|(attempt, _)| attempt == restart_attempt.get_untracked()) {
                        "恢复手机播放位置超时，已保留原进度".to_owned()
                    } else {
                        "恢复播放位置超时，已从当前位置继续".to_owned()
                    });
                }
            });
            std::mem::forget(task);
        }
    });
    let ref_handle = nsh_core::element::element_ref();
    let active_handle = signal(ref_handle);

    // Restore the active episode from the authenticated site's exact record key.
    let resume_selection = selection.clone();
    let resume_server = server.clone();
    let resume_token = token.clone();
    let resume_duration = duration.clone();
    let resume_position = position.clone();
    let resume_last_valid = last_valid_position.clone();
    let resume_target = seek_target.clone();
    let resume_loaded = loaded.clone();
    let resume_instance = current_instance.clone();
    let resume_watched = watched_record.clone();
    effect(move || {
        let _retry = record_retry.get();
        let selected = resume_selection.get();
        let request = record_request.get_untracked().wrapping_add(1);
        record_request.set(request);
        // A carried record initializes state before Video mounts: no late GET
        // may overwrite the user's subsequent seek or newly saved position.
        if standalone_mode || selected.resume.is_some() {
            restore_pending.set(false);
            return;
        }
        restore_pending.set(true);
        record_failed.set(false);
        let key = format!("{}+{}", selected.info.source, selected.info.id);
        if key.is_empty() { return; }
        let server = resume_server.get();
        let token = resume_token.get();
        let resume_duration = resume_duration.clone();
        let resume_position = resume_position.clone();
        let resume_last_valid = resume_last_valid.clone();
        let resume_target = resume_target.clone();
        let resume_loaded = resume_loaded.clone();
        let resume_index = selected.index + 1;
        let manual_seek = manual_seek.clone();
        let restore_pending = restore_pending.clone();
        let seek_issued = seek_issued.clone();
        let resume_error = error.clone();
        let current_instance = resume_instance.clone();
        let task = spawn(async move {
            let result = bounded(api(&server, &token, "/api/playrecords", "GET", None, true), timer(PAGE_TIMEOUT)).await;
            if !current_instance() || record_request.get_untracked() != request { return; }
            match result {
                Ok(Ok((200, text, _))) => {
                    restore_failed.set(false);
                    let json = match serde_json::from_str::<serde_json::Value>(&text) {
                        Ok(json) if json.is_object() => json,
                        _ => {
                            record_failed.set(true);
                            restore_failed.set(true);
                            restore_pending.set(false);
                            resume_error.set("续播记录响应格式错误，原记录已保留，请重试".to_owned());
                            return;
                        }
                    };
                    {
                        let record = &json[&key];
                        let watched = record["play_time"].as_f64().unwrap_or(0.0);
                        let total = record["total_time"].as_f64().unwrap_or(0.0);
                        let saved_index = record["index"].as_u64().unwrap_or(0) as usize;
                        let saved_at = record["save_time"].as_f64().unwrap_or(0.0);
                        resume_watched.set(if saved_index >= 1 && watched.is_finite() && watched > 1.0 {
                            Some((saved_index, watched))
                        } else { None });
                        let local_saved_at = load_episode_progress(&selected.info, selected.index)
                            .map_or(0.0, |(_, _, saved_at)| saved_at);
                        if !manual_seek.get() && saved_index == resume_index && watched.is_finite() && watched > 1.0
                            && (local_saved_at == 0.0 || saved_at > local_saved_at)
                            && total.is_finite() && total > 0.0
                            && resume_target_for(watched, total) > 1.0 {
                            // Retain the last known total while the native player prepares.
                            // 网页从片尾继续时回退到剩余五秒，不把最后一段当续播起点。
                            let target = resume_target_for(watched, total);
                            resume_duration.set(total);
                            resume_position.set(target);
                            resume_last_valid.set(target);
                            resume_target.set(Some(target));
                            if resume_loaded.get() { active_handle.get().seek(target); seek_issued.set(true); }
                        }
                    }
                }
                _ => {
                    record_failed.set(true);
                    restore_failed.set(true);
                    resume_error.set("读取续播记录失败或超时，原记录已保留，可重试读取".to_owned());
                }

            }
            restore_pending.set(false);
        });
        std::mem::forget(task);
    });

    // Fetch the exact master playlist's variant list via the local proxy.
    let quality_selected = selection.clone();
    let quality_port = port.clone();
    let quality_state = qualities.clone();
    let selected_quality = quality.clone();
    let switch_target = seek_target.clone();
    let switch_position = position.clone();
    let switch_loaded = loaded.clone();
    let switch_handle = ref_handle.clone();
    let switch_restart = restart_attempt.clone();
    let quality_revision = signal(0_u64);
    let quality_instance = current_instance.clone();
    let quality_auto_state = quality_auto.clone();
    let quality_heights_state = quality_heights.clone();
    let manual_state = manual_quality.clone();
    effect(move || {
        let revision = quality_revision.get_untracked() + 1;
        quality_revision.set(revision);
        let media_generation = restart_attempt.get_untracked();
        let selected = quality_selected.get();
        let quality_key = format!("{}+{}", selected.info.source, selected.info.id);
        if quality_key.is_empty() { return; }
        let quality_request_port = quality_port.get();
        if quality_request_port == 0 { return; }
        let port = quality_request_port;
        if selected.url.is_empty() || is_direct_file(&selected) { return; }
        let url = format!("http://127.0.0.1:{port}/qualities?u={}", urlencoding::encode(&selected.url));
        let state = quality_state.clone();
        let selected_quality = selected_quality.clone();
        let switch_target = switch_target.clone();
        let switch_position = switch_position.clone();
        let switch_loaded = switch_loaded.clone();
        let switch_handle = switch_handle.clone();
        let switch_restart = switch_restart.clone();
        let valid = quality_instance.clone();
        let auto_state = quality_auto_state.clone();
        let heights_state = quality_heights_state.clone();
        let pick_state = manual_state.clone();
        let task = spawn(async move {
            if let Ok(response) = fetch(HttpRequest::get(url)).await {
                if !valid() || quality_revision.get() != revision
                    || restart_attempt.get() != media_generation
                    || quality_port.get() != quality_request_port { return; }
                if response.status() == 200 {
                    if let Ok(json) = serde_json::from_str::<serde_json::Value>(&response.text()) {
                        if let Some(items) = json["variants"].as_array() {
                            let labels = items.iter().map(|item| item["label"].as_str().unwrap_or("Auto").to_owned()).collect::<Vec<_>>();
                            let heights = items.iter()
                                .map(|item| item["height"].as_u64().unwrap_or(0).min(u64::from(u32::MAX)) as u32)
                                .collect::<Vec<_>>();
                            let default = json["default"].as_u64().unwrap_or(0) as usize;
                            let count = labels.len();
                            if count > 0 {
                                // 没手选过固定档：换集/换源回到「自动」，新会话从
                                // 最低码率起步（`default` 就是代理的最低档）。
                                // 手选过的：在新列表里找回同一档，没有同档取最近
                                // 可用档兜底，仍然保持手动（`auto` 不为 true）。
                                // 单档源收敛到唯一档 0，但仍是固定档（URL 带 `q`）。
                                let (index, auto) = rung_after_listing(
                                    pick_state.get_untracked().as_ref(), &labels, &heights, default);
                                let changed = index != selected_quality.get_untracked()
                                    || auto != auto_state.get_untracked();
                                selected_quality.set(index);
                                auto_state.set(auto);
                                if count > 1 {
                                    state.set(labels);
                                    heights_state.set(heights);
                                } else {
                                    // 单档源没有多档控件可显示（既有行为）：清掉上一集
                                    // 的多档表，投屏的「最高可用档」也就落到唯一的 0 档，
                                    // 不会拿旧表的下标去索引这张新表。
                                    state.set(Vec::new());
                                    heights_state.set(Vec::new());
                                }
                                // 多档源沿用既有行为：按新档位重载一次。单档源只有在
                                // 下标真要收敛（旧的多档下标 → 0）时才重载，不为收敛
                                // 凭空多一次。
                                if count > 1 || changed {
                                    let position = switch_position.get();
                                    switch_target.set(Some(position));
                                    switch_loaded.set(false);
                                    switch_restart.set(switch_restart.get() + 1);
                                    let _ = switch_handle;
                                }
                            }
                        }
                    }
                }
            }
        });
        std::mem::forget(task);
    });

    // 「自动」画质的换档落地。代理是唯一看得见每条会话实测吞吐的地方（每次
    // 分片下载都算在它身上），这里每几秒问它一次该用哪一档；真的换了档就用
    // 现有的「按当前进度重载媒体」那条路（和手动换画质同一条），不另开一套
    // 播放逻辑。降档在卡顿/超时时由代理判定，升档要连续达标且有安全余量。
    {
        let auto = quality_auto.clone();
        let auto_port = port.clone();
        let auto_selection = selection.clone();
        let auto_played = quality.clone();
        let auto_restart = restart_attempt.clone();
        let auto_target = seek_target.clone();
        let auto_position = position.clone();
        let auto_paused = paused.clone();
        let auto_loaded = loaded.clone();
        let auto_buffering = buffering_attempt.clone();
        let auto_error = error.clone();
        let auto_valid = current_instance.clone();
        let task = spawn(async move {
            loop {
                timer(Duration::from_secs(5)).await;
                if !auto_valid() { break; }
                if !auto.get_untracked() || !auto_loaded.get_untracked() || auto_paused.get_untracked() {
                    continue;
                }
                // 失败的媒体会话交给播放器自己的错误处理（换源/重试），这里不插手
                // 自动重载，免得和中断提示抢同一条会话。
                if !auto_error.get_untracked().is_empty() { continue; }
                let request_port = auto_port.get_untracked();
                let current = auto_selection.get_untracked();
                if request_port == 0 || current.url.is_empty() || is_direct_file(&current) { continue; }
                // 卡顿信号（`BufferStall` 认为这一轮在等数据）交给代理当一次
                // 吞吐不足的样本，它据此降一档。
                let waiting = auto_buffering.get_untracked() == Some(auto_restart.get_untracked());
                let url = format!(
                    "http://127.0.0.1:{request_port}/auto?u={}&stall={}",
                    urlencoding::encode(&current.url),
                    if waiting { 1 } else { 0 }
                );
                let Ok(response) = fetch(HttpRequest::get(url)).await else { continue };
                if !auto_valid() || !auto.get_untracked() || response.status() != 200 { continue; }
                let Ok(json) = serde_json::from_str::<serde_json::Value>(&response.text()) else { continue };
                let Some(index) = json["index"].as_u64().map(|value| value as usize) else { continue };
                // 这段往返里换了集/换了源/退了自动：这条建议已经过期。
                if !auto_valid() || !auto.get_untracked()
                    || auto_selection.get_untracked().url != current.url { continue; }
                if index == auto_played.get_untracked() { continue; }
                auto_played.set(index);
                auto_target.set(Some(auto_position.get_untracked()));
                auto_restart.set(auto_restart.get_untracked() + 1);
            }
        });
        std::mem::forget(task);
    }

    let notice = signal(String::new());
    // Last play-record attempt, kept so a failed write can be retried instead of
    // disappearing into the log. Never blocks playback or episode switching.
    let save_notice = signal(String::new());
    let last_save = signal(None::<(Selection, f64, f64)>);
    let save_position = position.clone();
    let save_duration = duration.clone();
    let save_selection = selection.clone();
    let save_server = server.clone();
    let save_token = token.clone();
    let save_loaded = loaded.clone();
    let save_target = seek_target.clone();
    let save_last_valid = last_valid_position.clone();
    let save_seek_to_start = seek_to_start.clone();
    let last_saved = std::sync::Arc::new(std::sync::Mutex::new(0.0_f64));
    let save_progress = {
        let current_instance = current_instance.clone();
        let last_saved = last_saved.clone();
        let last_valid = save_last_valid.clone();
        let seek_to_start = save_seek_to_start.clone();
        let notice = save_notice.clone();
        let snapshot = last_save.clone();
        move |force: bool| {
        if !current_instance() { return; }
        let selected = save_selection.get();
        if selected.url.is_empty() || standalone(&selected) { return; }
        if !save_loaded.get() || source_busy.get() { return; }
        if restore_pending.get() && !force { return; }
        // A seek that is not confirmed yet means the user asked for that spot:
        // save where they are going, not where the picture still is.
        let target = save_target.get();
        let mut position = target.unwrap_or_else(|| save_position.get());
        // A failed player can report 0 (or a second or two) while the real
        // position is much further in. Never let that overwrite the last good
        // position; an explicit seek to 0 is left to the seek path, which does
        // not write a record.
        if position <= 1.0 && target != Some(0.0) && !seek_to_start.get_untracked() {
            let last = last_valid.get_untracked();
            if last > 1.0 { position = last; }
        }
        if position <= 1.0 { return; }
        let now = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH)
                .map(|value| value.as_secs_f64()).unwrap_or(0.0);
            let mut last = last_saved.lock().unwrap_or_else(|error| error.into_inner());
            if !force && now - *last < 5.0 { return; }
            *last = now;
            let duration = {
                let known = save_duration.get();
                if known.is_finite() && known > 0.0 {
                    known
                } else {
                    // Some sources never report a total. The record that brought
                    // the user here already knows it, so keep that instead of
                    // discarding the new position for lack of one number.
                    selected
                        .resume
                        .as_ref()
                        .map(|record| record.total_time)
                        .filter(|total| total.is_finite() && *total > 0.0)
                        .unwrap_or(0.0)
                }
            };
            if duration > 0.0 && position > duration {
                position = (duration - 0.5).max(0.0);
            }
            if position <= 1.0 { return; }
            snapshot.set(Some((selected.clone(), position, duration)));
            // 退出时先落本机。站点记录仍在读取时，暂缓覆盖站点进度。
            if !store_episode_progress(&selected.info, selected.index, position, duration) {
                if notice.get().is_empty() { notice.set("本机进度保存失败，可重试".to_owned()); }
            } else if notice.get() == "本机进度保存失败，可重试" {
                notice.set(String::new());
            }
            if !restore_pending.get() {
                save_play_record(&save_server.get(), &save_token.get(), &selected, position, duration, notice.clone());
            }
        }
    };

    let source_checkpoint = move || {
        let selected = selection.get_untracked();
        let last = last_valid_position.get_untracked();
        let start = seek_to_start.get_untracked();
        let time = seek_target.get_untracked().or_else(|| {
            cast_checkpoint.get_untracked().filter(|(attempt, _)| *attempt == restart_attempt.get_untracked())
                .map(|(_, checkpoint)| checkpoint)
        }).unwrap_or_else(|| {
            let current = position.get_untracked();
            if current <= 1.0 && last > 1.0 && !start { last } else { current }
        });
        let total = duration.get_untracked();
        store_episode_progress(&selected.info, selected.index, time, total);
        (time, total)
    };
    let cast_save_progress = save_progress.clone();
    let rate_probe = signal(None::<(f64, f64, f32)>);
    let rate_failures = signal(0_u32);
    // Bilibili-style controls: what a gesture is changing, the one panel the
    // controls have open, and the short line that says so.
    let volume = signal(1.0_f32);
    let brightness = signal(1.0_f32);
    let panel = signal("");
    let hint = signal(String::new());
    let hint_generation = signal(0_u64);
    let stage_width = signal(0.0_f32);
    let tap_last = signal(0.0_f64);
    let long_rate = signal(None::<f32>);
    let dragging = signal(false);
    let flash = {
        let hint = hint.clone();
        let generation = hint_generation.clone();
        move |text: String| {
            hint.set(text);
            let current = generation.get() + 1;
            generation.set(current);
            let hint = hint.clone();
            let generation = generation.clone();
            let task = spawn(async move {
                timer(Duration::from_millis(1200)).await;
                if generation.get() == current { hint.set(String::new()); }
            });
            std::mem::forget(task);
        }
    };
    // 跳过片头片尾 lives on the site per title, so the app writes the same
    // document the web player does.
    let save_skip = {
        let server = server.clone(); let token = token.clone(); let selection = selection.clone();
        let on = skip_on.clone(); let intro = skip_intro.clone(); let outro = skip_outro.clone();
        let intro_done = intro_skipped.clone(); let outro_done = outro_skipped.clone();
        let notice = notice.clone(); let flash = flash.clone();
        std::rc::Rc::new(move |enable: bool, intro_seconds: f64, outro_seconds: f64| {
            let selected = selection.get();
            if selected.info.source.is_empty() || selected.info.id.is_empty() { return; }
            let key = format!("{}+{}", selected.info.source, selected.info.id);
            on.set(enable);
            intro.set(intro_seconds);
            outro.set(outro_seconds);
            intro_done.set(false);
            outro_done.set(false);
            flash(if enable { "片头片尾设置已保存".to_owned() } else { "已关闭跳过片头片尾".to_owned() });
            let body = serde_json::json!({ "key": key, "config": {
                "enable": enable, "intro_time": intro_seconds, "outro_time": outro_seconds,
            }}).to_string();
            let server = server.clone(); let token = token.clone(); let notice = notice.clone();
            bg_bounded(async move {
                match api(&server.get(), &token.get(), "/api/skipconfigs", "POST", Some(body), true).await {
                    Ok((200..=299, _, _)) => {}
                    _ => notice.set("片头片尾设置未保存".to_owned()),
                }
            }, || {});
        })
    };
    let skip_panel = save_skip.clone();
    let skip_on_panel = skip_on.clone();
    let skip_intro_panel = skip_intro.clone();
    let skip_outro_panel = skip_outro.clone();
    let skip_position_panel = position.clone();
    let skip_duration_panel = duration.clone();
    let switch_notice = save_notice.clone();
    let switch_snapshot = last_save.clone();
    let switch_selection = selection.clone();
    let switch_server = server.clone();
    let switch_save = save_progress.clone();
    let switch_position = position.clone();
    let switch_duration = duration.clone();
    let switch_last_valid = last_valid_position.clone();
    let switch_seek_to_start = seek_to_start.clone();
    let switch_target = seek_target.clone();
    let switch_issued = seek_issued.clone();
    let switch_loaded = loaded.clone();
    let switch_pending = restore_pending.clone();
    let switch_failed = restore_failed.clone();
    let switch_error = error.clone();
    let switch_manual = manual_seek.clone();
    let switch_restart = restart_attempt.clone();
    let switch_media_failed = media_failed.clone();
    let switch_paused = paused.clone();
    let switch_intro_done = intro_skipped.clone();
    let switch_outro_done = outro_skipped.clone();
    let switch_sources = sources.clone();
    let switch_room = room.clone();
    let switch_qualities = qualities.clone();
    let switch_heights = quality_heights.clone();
    let switch_quality = quality.clone();
    let switch_episode = move |target_index: usize| -> bool {
        if switch_room.is_member() || switch_sources.source_trial() { return false; }
        let selected = switch_selection.get();
        let info = selected.info.clone();
        // An unknown episode never switches: no silent wrong-episode start.
        if target_index >= info.episodes.len() || target_index == selected.index { return false; }
        let raw = info.episodes[target_index].clone();
        let url = if raw.starts_with('/') {
            format!("{}{}", switch_server.get().trim_end_matches('/'), raw)
        } else { raw };
        if !(url.starts_with("https://") || url.starts_with("http://")) {
            switch_error.set("该集不是可交给现有播放器的 HTTP(S) 地址，请换源".to_owned());
            return false;
        }
        if switch_sources.source_busy.get_untracked() { switch_sources.cancel_source(); }
        // Keep the outgoing episode's record and local position first. A
        // failed local write must not block the switch, but it is kept for retry.
        switch_save(true);
        let outgoing_position = switch_target.get().unwrap_or_else(|| {
            let current = switch_position.get();
            if current <= 1.0 && !switch_seek_to_start.get_untracked() {
                switch_last_valid.get_untracked()
            } else {
                current
            }
        });
        let outgoing_duration = switch_duration.get();
        if outgoing_position > 1.0 {
            switch_snapshot.set(Some((selected.clone(), outgoing_position, outgoing_duration)));
        }
        if !store_episode_progress(&info, selected.index, outgoing_position, outgoing_duration) {
            switch_notice.set("上一集本机进度未保存，可重试".to_owned());
        } else if switch_notice.get().starts_with("上一集") {
            switch_notice.set(String::new());
        }
        let local = load_episode_progress(&info, target_index);
        let local_target = local.map(|(position, duration, _)| resume_target_for(position, duration));
        switch_position.set(local_target.unwrap_or(0.0));
        switch_duration.set(local.map(|(_, duration, _)| duration).unwrap_or(0.0));
        switch_last_valid.set(local_target.unwrap_or(0.0));
        switch_target.set(local_target);
        switch_issued.set(false);
        switch_loaded.set(false);
        switch_pending.set(true);
        switch_failed.set(false);
        switch_manual.set(false);
        switch_seek_to_start.set(false);
        switch_error.set(String::new());
        switch_media_failed.set(false);
        switch_paused.set(false);
        switch_intro_done.set(false);
        switch_outro_done.set(false);
        // 新一集的档位表还没到：上一集（可能是多档）的表对新一集无效，先清掉并把
        // 固定档下标收到 0。否则切集瞬间会拿旧多档表的下标去索引新表（单档源上
        // 就越界，代理侧 `q` 越界又被当成「自动」）。新表落地后再按 `match_rung`
        // 找回手选的那一档；这里不动 `quality_auto`，手选仍是手选。
        switch_qualities.set(Vec::new());
        switch_heights.set(Vec::new());
        switch_quality.set(0);
        switch_selection.set(Selection { info, index: target_index, url, resume: None });
        // A new media generation invalidates the previous episode's callbacks.
        switch_restart.set(switch_restart.get() + 1);
        true
    };

    let keep_position = position.clone();
    let video_restart = restart_attempt.clone();
    let danmaku_progress = danmaku.clone();
    let danmaku_overlay = danmaku.clone();
    let danmaku_toggle = danmaku.clone();
    let video_quality = quality.clone();
    let video_qualities = qualities.clone();
    let video_quality_auto = quality_auto.clone();
    let video_next_episode = switch_episode.clone();
    let make_source_port = port.clone();
    let make_source_selection = selection.clone();
    // The player is its own native window (full screen), not a region inside
    // the page: no top bar, no bottom navigation and no page padding can take
    // room from the picture.
    let controls_visible = signal(true);
    let hide_generation = signal(0_u64);
    // The controls column owns one clone of the switcher; the column below the
    // picture needs its own.
    let switch_below = switch_episode.clone();
    let poke = {
        let controls = controls_visible.clone();
        let generation = hide_generation.clone();
        let paused = paused.clone();
        let panel = panel.clone();
        let playback_error = error.clone();
        move || {
            controls.set(true);
            let current = generation.get() + 1;
            generation.set(current);
            let controls = controls.clone();
            let generation = generation.clone();
            let paused = paused.clone();
            let panel = panel.clone();
            let playback_error = playback_error.clone();
            let task = spawn(async move {
                timer(Duration::from_secs(3)).await;
                // A newer touch owns the next deadline; a paused player and an
                // open panel keep the controls where the user put them. An
                // error layer must outlive the auto-hide timer.
                if generation.get() == current && !paused.get() && !dragging.get()
                    && playback_error.get_untracked().is_empty()
                    && !source_busy.get_untracked() && panel.get().is_empty() {
                    controls.set(false);
                }
            });
            std::mem::forget(task);
        }
    };
    let has_other_source = {
        let sources = sources.clone();
        let selection = selection.clone();
        move || {
            let selected = selection.get();
            sources.sources.get().iter().any(|item| {
                item.source != selected.info.source || item.id != selected.info.id
            })
        }
    };
    let open_sources = {
        let room = room.clone();
        let sources = sources.clone();
        let poke = poke.clone();
        let flash = flash.clone();
        let has_other = has_other_source.clone();
        move || {
            if room.is_member() || sources.source_trial() { return; }
            if !has_other() {
                flash("暂无其他片源".to_string());
                return;
            }
            cast_visible.set(false);
            panel.set("sources");
            poke();
        }
    };
    let toggle_controls = {
        let controls = controls_visible.clone();
        let poke = poke.clone();
        let panel = panel.clone();
        let sources = sources.clone();
        let playback_error = error.clone();
        move || {
            if panel.get() == "sources" {
                sources.cancel_source();
                panel.set("");
                poke();
            } else if panel.get() == "danmaku" {
                panel.set("");
                poke();
            } else if controls.get() {
                if playback_error.get_untracked().is_empty() { controls.set(false); }
            } else {
                poke();
            }
        }
    };

    nsh_base::dialog()
        // A picture is not a page transition: no slide-in over a half-drawn shell.
        .animation(ModalAnimation::None)
        // The status bar is hidden for this window. NSH 0.7.2 exposes no
        // immersive API, so the navigation bar stays; the picture reaches
        // under it (the window is edge to edge) instead of being padded away.
        .status_bar(StatusBarSetting::default().hidden(true))
        // Back is answered here: it puts the controls away first, then leaves.
        .close_on_escape(false)
        .on_cancel({
            let save = save_progress.clone();
            let back = back.clone();
            let controls = controls_visible.clone();
            let landscape = landscape.clone();
            let panel = panel.clone();
            let poke = poke.clone();
            let sources = sources.clone();
            let playback_error = error.clone();
            move || {
                if sources.reject_source("已取消换源", None) { return; }
                if panel.get() == "sources" {
                    sources.cancel_source();
                    panel.set("");
                    poke();
                } else if matches!(panel.get(), "danmaku" | "episodes") {
                    panel.set("");
                    poke();
                } else if controls.get() && playback_error.get_untracked().is_empty() {
                    controls.set(false);
                } else if landscape.get() {
                    // Back out of full screen before leaving the episode.
                    landscape.set(false);
                } else {
                    save(true);
                    back();
                }
            }
        })
        .child(
            // The modal node is the window (the root of its own layout): the
            // picture fills all of it, and nothing here pads it.
            view().size_full().flex_col().bg(rgba(0x000000FF))
                .on_layout({
                    let page = page_size.clone();
                    move |bounds: &nsh_core::Bounds<nsh_core::Points>| {
                        let next = (bounds.size.width.0, bounds.size.height.0);
                        let (was_w, was_h) = page.get();
                        // Only a real change: writing every layout pass would
                        // make the height it feeds loop forever.
                        if (was_w - next.0).abs() > 0.5 || (was_h - next.1).abs() > 0.5 {
                            page.set(next);
                        }
                    }
                })
                // The picture is on screen: the system must not sleep it.
                .child(super::keep_awake::element())
                .child(super::orientation::element(landscape.clone()))
                .child(when({ let landscape = landscape.clone(); move || !standalone_mode && !landscape.get() }, {
                    let selection = selection.clone();
                    let sources = sources.clone();
                    let save = save_progress.clone();
                    let back = back.clone();
                    move || view().w_full().flex_row().items_center().gap_2().px_3().py_2().flex_shrink_0()
                        .child(view().w(px(40.0)).h(px(40.0)).flex_shrink_0().items_center().justify_center()
                            .on_press({
                                let sources = sources.clone();
                                let save = save.clone();
                                let back = back.clone();
                                move || {
                                    if !sources.source_trial() { sources.cancel_source(); }
                                    save(true);
                                    back();
                                }
                            })
                            .child(image(super::ICON_BACK).w(px(24.0)).h(px(24.0)).tint_color(rgba(0xFFFFFFFF))))
                        .child(text({
                            let selection = selection.clone();
                            move || {
                                let selected = selection.get();
                                if selected.info.episodes.len() > 1 {
                                    format!("{} · 第 {} 集", selected.info.title, selected.index + 1)
                                } else {
                                    selected.info.title
                                }
                            }
                        }).flex_1().min_w(px(0.0)).number_of_lines(2).text_size(px(18.0)).text_color(rgba(0xFFFFFFFF)))
                }))
                // 全屏和独立播放占满窗口。普通播放给标题与选集留出空间。
                .child(view().relative().w_full().overflow_hidden().flex_shrink_0()
                    .h({
                        let page = page_size.clone();
                        let landscape = landscape.clone();
                        move || {
                            if landscape.get() || standalone_mode {
                                relative(1.0)
                            } else {
                                let (width, height) = page.get();
                                if height > 1.0 && width > 1.0 {
                                    relative((width * 9.0 / 16.0 / height).min(0.7))
                                } else {
                                    relative(0.3)
                                }
                            }
                        }
                    })
                    .child(each(move || vec![video_restart.get()], |attempt: &u64| *attempt, {
            let save_progress = save_progress.clone(); let current_instance = current_instance.clone();
            let sources = sources.clone();
            let room = room.clone();
            let cast_in_flight = cast_starting.clone();
            move |attempt: ReadSignal<u64>, _| {
            let generation = attempt.get();
            let trial = sources.clone();
            let confirmed = sources.clone();
            let failure = sources.clone();
            let room = room.clone();
            let load_room = room.clone();
            let valid = { let identity = current_instance.clone(); move || identity() && restart_attempt.get() == generation };
            let ref_handle = nsh_core::element::element_ref();
            active_handle.set(ref_handle);
            loaded.set(false);
            seek_issued.set(false);
            // 新会话（切集/换源/换画质/重试）不继承上一段的缓冲提示与缓冲范围。
            {
                let stall = buffer_stall.clone();
                stall.lock().unwrap_or_else(|error| error.into_inner()).start(generation);
                buffering_attempt.set(None);
                buffered_end.set(None);
            }
            {
                let valid = valid.clone();
                let loaded = loaded.clone();
                let error = error.clone();
                let room = room.clone();
                let media_failed = media_failed.clone();
                let session_failed = session_failed.clone();
                bg(async move {
                    timer(Duration::from_secs(20)).await;
                    if valid() && !loaded.get_untracked() && error.get_untracked().is_empty() {
                        if trial.reject_source("新片源响应超时", Some(room.clone())) { return; }
                        let message = if standalone_mode || room.is_member() { "播放线路响应超时".to_owned() }
                            else { match trial.fallback(room, source_checkpoint()) {
                                Ok(status) => format!("播放线路响应超时，{status}"),
                                Err(reason) => format!("播放线路响应超时（{reason}）"),
                            } };
                        // 这条提示是这条媒体会话的失败，等它自己用播放证据清。
                        media_failed.set(true);
                        session_failed(generation, "播放线路响应超时".to_owned());
                        error.set(message);
                    }
                });
            }
            video(move || {
            let selected = make_source_selection.get();
            let attempt = generation;
            if is_direct_file(&selected) {
                return selected.url;
            }
            // 「自动」不带码率下标：代理按这条会话的实测吞吐选档。固定档必须落在
            // 当前这张档位表里：切集瞬间表已被清空或换成新表，旧下标绝不越界，
            // 越界在代理侧会被当成「自动」（那对单档源就等于新建自动码率会话）。
            let quality = if video_quality_auto.get() { None } else {
                Some(fixed_rung_index(video_quality.get(), video_qualities.get().len()))
            };
            format!("{}&r={attempt}", proxy::playback_source(make_source_port.get(), &selected.url, quality))
        }).flex_1().controls(false).paused({
            let paused = paused.clone();
            move || paused.get() || restore_pending.get() || (seek_target.get().is_some() && !seek_issued.get())
        }).rate(rate.clone())
            .volume(volume.clone())
            .element_ref(&ref_handle)
            .on_buffer({
                let valid = valid.clone();
                let stall = buffer_stall.clone();
                let position = position.clone();
                move |buffering: &bool| {
                    if valid() {
                        // 平台只给「开始/结束等数据」这一个布尔值（Android
                        // `VideoBox.java:128-136`），没有具体位置：卡住点用当前
                        // 播放位置记，靠真实播放进度撤（见 `BufferStall`）。
                        let waiting = stall.lock().unwrap_or_else(|error| error.into_inner())
                            .mark(generation, *buffering, position.get_untracked());
                        buffering_attempt.set(waiting.then_some(generation));
                    }
                }
            })
            .on_load({ let valid = valid.clone(); let seek_issued = seek_issued.clone(); let duration = duration.clone(); let loaded = loaded.clone(); let target = seek_target.clone(); let handle = ref_handle.clone();
                let media_failed = media_failed.clone(); let last_valid = last_valid_position.clone();
                move |info: &nsh_core::element::VideoInfo| {
                    if !valid() || (load_room.is_member() && confirmed.reject_source("房员不能切换片源", None)) { return; }
                    let total = info.duration as f64;
                    if total.is_finite() && total > 0.0 { duration.set(total); }
                    // 准备就绪（`MediaPlayer.setOnPreparedListener`，Android `LOAD`）
                    // 只说明「能播」，不是「在播」：这里只放开「进度可信」的闸门，
                    // 中断提示要等真实播放进度（`PlaybackRecovery`）才撤。
                    media_failed.set(false);
                    loaded.set(true);
                    if let Some(mut seconds) = target.get() {
                        // 网页 `video:canplay`：从片尾继续时回退到剩余五秒，
                        // 最后几秒不会被当成续播起点。
                        if total.is_finite() && total > 0.0 {
                            seconds = resume_target_for(seconds, total);
                            target.set(Some(seconds));
                            last_valid.set(seconds);
                        }
                        handle.seek(seconds);
                        seek_issued.set(true);
                    } else if confirmed.source_trial() {
                        confirmed.confirm_source(0.0, total);
                    }
                }
            })
            .on_progress({ let valid = valid.clone(); let target = seek_target.clone(); let issued = seek_issued.clone(); let position = position.clone(); let duration = duration.clone(); let save = save_progress.clone();
                let rate = rate.clone(); let probe = rate_probe.clone(); let failures = rate_failures.clone();
                let notice = notice.clone(); let paused = paused.clone();
                let intro = skip_intro.clone(); let outro = skip_outro.clone();
                let intro_done = intro_skipped.clone(); let outro_done = outro_skipped.clone();
                let handle = ref_handle.clone(); let flash = flash.clone();
                let danmaku = danmaku_progress.clone();
                let cast_in_flight = cast_in_flight.clone();
                let next_episode = video_next_episode.clone(); let selection = selection.clone();
                let confirmed = sources.clone();
                let room = room.clone();
                let media_failed = media_failed.clone();
                let last_valid = last_valid_position.clone();
                let seek_to_start = seek_to_start.clone();
                let restore_pending = restore_pending.clone();
                let playback_recovered = playback_recovered.clone();
                let media_failure_text = media_failure_text.clone();
                let stall = buffer_stall.clone();
                move |info: &nsh_core::element::VideoProgress| {
                    if !valid() || (room.is_member() && confirmed.reject_source("房员不能切换片源", None)) { return; }
                    let total = info.duration as f64;
                    let current = info.current_time as f64;
                    // Native preparation/seek events may report an unknown total (0).
                    if total.is_finite() && total > 0.0 { duration.set(total); }
                    // 「真的在播」的证据先于失败闸门：一条真的又播起来的会话，
                    // 唯一的证据就是它自己的进度。续播/定位还没落定时钟不作数
                    // （此时 `target` 挂着、播放器被暂停），暂停也不算。
                    let clock_settled = target.get().is_none() && !restore_pending.get();
                    if let Some(text) = playback_recovered(generation, current, paused.get() || !clock_settled) {
                        // 这条会话已被证明在播：它留下的中断提示到此为止。
                        // 真正还在失败的会话拿不到这个证据，提示照旧保留。
                        media_failed.set(false);
                        if !text.is_empty() && error.get_untracked().starts_with(&text) {
                            error.set(String::new());
                        }
                        if !text.is_empty() && notice.get_untracked().starts_with(&text) {
                            notice.set(String::new());
                        }
                        // 换源失败的报告讲的是被换掉的那条会话；原会话真的在播
                        // 就是过去时了（仍在失败/仍在换源时不会走到这里）。
                        confirmed.retire_source_notice();
                    }
                    // The failed generation must not replace the last good
                    // position with the 0 a dead MediaPlayer often reports.
                    if media_failed.get_untracked() { return; }
                    if let Some(expected) = target.get() {
                        if !issued.get() || !current.is_finite() || (current - expected).abs() > 2.0 { return; }
                        cast_checkpoint.set(None);
                        target.set(None);
                        issued.set(false);
                        restore_failed.set(false);
                        // 定位得到确认只说明「跳到了哪儿」，不是「在播」：媒体
                        // 失败的中断牌留给播放证据，其它提示（定位超时、读记录）
                        // 照旧在这里撤掉。
                        let media_failure_shown = media_failure_text()
                            .is_some_and(|text| !text.is_empty() && error.get_untracked().starts_with(&text));
                        if !media_failure_shown { error.set(String::new()); }
                    }
                    if let Some((attempt, checkpoint)) = cast_checkpoint.get_untracked() {
                        if attempt == generation && current.is_finite() && current < checkpoint - 2.0 {
                            // Native preparation can report the start of the stream.
                            if !paused.get() && !restore_failed.get() {
                                target.set(Some(checkpoint));
                                issued.set(true);
                                handle.seek(checkpoint);
                            }
                            return;
                        }
                        if attempt != generation || (!cast_in_flight.get() && !paused.get() && current.is_finite()) {
                            cast_checkpoint.set(None);
                        }
                    }
                    if current.is_finite() && current >= 0.0 {
                        if playing_attempt.get_untracked() != Some(generation) {
                            playing_attempt.set(Some(generation));
                        }
                        position.set(current);
                        // 时钟真的越过了卡住点：这一轮等数据已经结束，那条
                        // 「正在缓冲…」是过期的，不能再盖在正在播的面上。
                        let resumed = stall.lock().unwrap_or_else(|error| error.into_inner())
                            .observe(generation, current);
                        if resumed {
                            buffering_attempt.set(None);
                        }
                        if current > 1.0 {
                            last_valid.set(current);
                            seek_to_start.set(false);
                        }
                        if loaded.get_untracked() && target.get().is_none() {
                            confirmed.confirm_source(current, duration.get_untracked());
                        }
                    }
                    danmaku.sync(current);
                    // 跳过片头片尾: once per episode, and only when the site has
                    // offsets for this title — never against a position the
                    // viewer chose afterwards.
                    // A restore that is still being confirmed owns the position;
                    // skipping on top of it would fight the seek.
                    if current.is_finite() && current > 0.5 && target.get().is_none() {
                        if !intro_done.get() {
                            let offset = intro.get();
                            if offset > 1.0 && current < offset - 1.0 {
                                intro_done.set(true);
                                handle.seek(offset);
                                flash(format!("已跳过片头 {}", time(offset)));
                            }
                        }
                        if !outro_done.get() {
                            let offset = outro.get();
                            if offset < -1.0 && total.is_finite() && total > 0.0
                                && current > total + offset {
                                outro_done.set(true);
                                flash(format!("已跳过片尾 {}", time(-offset)));
                                let selected = selection.get();
                                if selected.index + 1 < selected.info.episodes.len() {
                                    next_episode(selected.index + 1);
                                } else {
                                    paused.set(true);
                                }
                            }
                        }
                    }
                    // Measure real advance: a rate the platform ignores must not
                    // leave a rate label that disagrees with playback.
                    let asked = rate.get();
                    if let Some((since, from, asked)) = probe.get() {
                        let elapsed = now_seconds() - since;
                        if elapsed >= 2.0 {
                            let measured = (current - from) / elapsed;
                            let near_one = (measured - 1.0).abs() < 0.15;
                            let matches = (measured - asked as f64).abs() < 0.3 * asked as f64;
                            if paused.get() || target.get().is_some() || !measured.is_finite() || measured <= 0.05 {
                                probe.set(Some((now_seconds(), current, asked)));
                            } else if (asked - 1.0).abs() > 0.2 && near_one && !matches {
                                let count = failures.get() + 1;
                                failures.set(count);
                                if count >= 2 {
                                    rate.set(1.0);
                                    failures.set(0);
                                    probe.set(None);
                                    notice.set("当前设备不支持倍速，已恢复 1x".to_owned());
                                } else {
                                    probe.set(Some((now_seconds(), current, asked)));
                                }
                            } else {
                                failures.set(0);
                                probe.set(Some((now_seconds(), current, asked)));
                            }
                        }
                    } else if (asked - 1.0).abs() > 0.2 && !paused.get() && target.get().is_none() {
                        probe.set(Some((now_seconds(), current, asked)));
                    }
                    save(false);
                }
            })
            .on_end({ let valid = valid.clone(); let position = position.clone(); let duration = duration.clone(); let save = save_progress.clone();
                let next_episode = video_next_episode.clone(); let selection = selection.clone();
                let media_failed = media_failed.clone();
                let stall = buffer_stall.clone();
                move || {
                    if !valid() || media_failed.get_untracked() { return; }
                    let ended_at = position.get();
                    let total = duration.get();
                    // Only a genuine end may replace the saved playback position.
                    if !(total.is_finite() && total > 0.0 && ended_at >= total - 1.5) { return; }
                    position.set(total);
                    // 播完就是播完，不是「正在缓冲」：别让尾部那条提示挂到下一集。
                    stall.lock().unwrap_or_else(|error| error.into_inner()).seek();
                    buffering_attempt.set(None);
                    save(true);
                    let next_episode = next_episode.clone();
                    let selection = selection.clone();
                    let valid = valid.clone();
                    let task = spawn(async move {
                        timer(Duration::from_millis(1000)).await;
                        if !valid() { return; }
                        let current = selection.get();
                        if current.index + 1 >= current.info.episodes.len() { return; }
                        next_episode(current.index + 1);
                    });
                    std::mem::forget(task);
                }
            })
            .on_error({ let valid = valid.clone(); let error = error.clone(); let notice = notice.clone();
                let selection = selection.clone();
                let controls = controls_visible.clone();
                let panel = panel.clone();
                let save = save_progress.clone();
                let media_failed = media_failed.clone();
                let session_failed = session_failed.clone();
                move |message: &str| {
                    if !valid() { return; }
                    let text = if message.is_empty() { "播放失败".to_owned() } else { format!("播放中断：{message}") };
                    panel.set("");
                    // Save the position the viewer actually reached before a
                    // failed player reports 0; the save path falls back to the
                    // last valid position.
                    save(true);
                    // 这条提示属于这条会话（代次）；迟到的旧回调已在 `valid()`
                    // 被挡掉，这里是第二道：旧代次的失败不能让新会话重新置错。
                    if !session_failed(generation, text.clone()) { return; }
                    media_failed.set(true);
                    controls.set(true);
                    if failure.reject_source(&text, Some(room.clone())) { return; }
                    error.set(text.clone());
                    if standalone(&selection.get_untracked()) || room.is_member()
                        || source_busy.get_untracked() || !source_notice.get_untracked().is_empty() { return; }
                    cast_visible.set(false);
                    match failure.fallback(room.clone(), source_checkpoint()) {
                        Ok(status) => {
                            // Keep the old error until the new source actually
                            // loads; a failed switch must still offer retry.
                            notice.set(format!("{text}，{status}"));
                        }
                        Err(reason) => error.set(format!("{text}（{reason}）")),
                    }
                }
            })
            }
        }))
        // Brightness is a black veil over the picture, as the web player dims
        // it; the veil sits under the gestures and takes no touch.
        .child(view().absolute().inset_0().bg({
            let brightness = brightness.clone();
            move || {
                let dark = ((1.0 - brightness.get()) * 200.0).round() as u32;
                rgba(dark)
            }
        }))
        // 弹幕铺在画面之上、手势之下：它不接收触摸，播放器的手势照旧。
        .child(super::danmaku::overlay(&danmaku_overlay))
        .child(when({
            let error = error.clone();
            let loaded = loaded.clone();
            let paused = paused.clone();
            let source_busy = source_busy.clone();
            move || error.get().is_empty() && (source_busy.get() || restore_pending.get() || !loaded.get()
                || (!paused.get() && (playing_attempt.get() != Some(restart_attempt.get())
                    || buffering_attempt.get() == Some(restart_attempt.get()))))
        }, {
            let loaded = loaded.clone();
            let paused = paused.clone();
            let source_busy = source_busy.clone();
            move || view().absolute().inset_0().items_center().justify_center()
                .pointer_events(nsh_core::PointerEvents::None)
                .bg({
                    let paused = paused.clone();
                    move || if restore_pending.get() || (!paused.get() && playing_attempt.get() != Some(restart_attempt.get())) {
                        rgba(0x000000FF)
                    } else { rgba(0x00000000) }
                })
                .child(view().px_4().py_2().rounded(px(20.0)).bg(rgba(0x000000B3))
                    .child(text(move || {
                        if source_busy.get() { "正在加载片源…" }
                        else if restore_pending.get() { "正在读取续播进度…" }
                        else if !loaded.get() || playing_attempt.get() != Some(restart_attempt.get()) { "正在加载视频…" }
                        else { "正在缓冲…" }
                    }).text_size(px(13.0)).text_color(rgba(0xFFFFFFFF))))
        }))
        // The picture's own gestures, as a player is used: a tap shows the
        // controls, a double tap pauses, a horizontal drag seeks, a vertical one
        // sets the volume (right half) or the brightness (left half), and a held
        // finger plays at 2x until it lifts.
        .child({
            let toggle = toggle_controls.clone();
            let paused = paused.clone();
            let save = save_progress.clone();
            let poke = poke.clone();
            let tap_last = tap_last.clone();
            let flash = flash.clone();
            let stage = stage_width.clone();
            let volume_signal = volume.clone();
            let brightness_signal = brightness.clone();
            let position = position.clone();
            let duration_gesture = duration.clone();
            let target = seek_target.clone();
            let issued = seek_issued.clone();
            let handle = active_handle.clone();
            let manual = manual_seek.clone();
            let seek_save = save_progress.clone();
            let rate_gesture = rate.clone();
            let probe = rate_probe.clone();
            let long_rate = long_rate.clone();
            let notice_gesture = notice.clone();
            view().absolute().inset_0()
                .on_layout(move |bounds: &nsh_core::Bounds<nsh_core::Points>| {
                    stage.set(bounds.size.width.0);
                })
                .on_press({
                    let paused = paused.clone();
                    let save = save.clone();
                    let poke = poke.clone();
                    let tap_last = tap_last.clone();
                    let toggle = toggle.clone();
                    move || {
                        let now = now_seconds();
                        let previous = tap_last.get();
                        tap_last.set(now);
                        // A second tap within 300 ms pauses instead of hiding.
                        if now - previous < 0.3 {
                            tap_last.set(0.0);
                            let next = !paused.get();
                            if next { save(true); }
                            paused.set(next);
                            poke();
                            return;
                        }
                        // The first tap waits to learn whether it is a double one.
                        let toggle = toggle.clone();
                        let tap_last = tap_last.clone();
                        let task = spawn(async move {
                            timer(Duration::from_millis(300)).await;
                            if tap_last.get() != now { return; }
                            toggle();
                        });
                        std::mem::forget(task);
                    }
                })
                .on_pan_end({
                    let stage = stage.clone();
                    let volume = volume_signal.clone();
                    let brightness = brightness_signal.clone();
                    let position = position.clone();
                    let duration = duration_gesture.clone();
                    let target = target.clone();
                    let issued = issued.clone();
                    let handle = handle.clone();
                    let manual = manual.clone();
                    let save = seek_save.clone();
                    let flash = flash.clone();
                    let poke = poke.clone();
                    move |event: &nsh_core::element::PanEvent| {
                        if event.cancelled { return; }
                        let dx = event.translation.x.0;
                        let dy = event.translation.y.0;
                        let width = stage.get().max(1.0);
                        if dx.abs() > dy.abs() {
                            if dx.abs() < 40.0 { return; }
                            let total = duration.get();
                            if !total.is_finite() || total <= 0.0 { return; }
                            // A drag across the picture moves 90 seconds.
                            let seconds = (dx / width) as f64 * 90.0;
                            let to = (position.get() + seconds).clamp(0.0, (total - 1.0).max(0.0));
                            manual.set(true);
                            target.set(Some(to));
                            issued.set(true);
                            handle.get().seek(to);
                            position.set(to);
                            save(true);
                            flash(format!("{} {}",
                                if seconds >= 0.0 { "快进" } else { "快退" },
                                time(seconds.abs())));
                            poke();
                        } else {
                            if dy.abs() < 40.0 { return; }
                            let delta = (-dy / 300.0) as f32;
                            if event.origin.x.0 > width / 2.0 {
                                let next = (volume.get() + delta).clamp(0.0, 1.0);
                                volume.set(next);
                                flash(format!("音量 {}%", (next * 100.0).round() as i32));
                            } else {
                                let next = (brightness.get() + delta).clamp(0.2, 1.0);
                                brightness.set(next);
                                flash(format!("亮度 {}%", (next * 100.0).round() as i32));
                            }
                            poke();
                        }
                    }
                })
                .on_long_press({
                    let rate = rate_gesture.clone();
                    let long_rate = long_rate.clone();
                    let notice = notice_gesture.clone();
                    let flash = flash.clone();
                    move |_: &nsh_core::PressEvent| {
                        if long_rate.get().is_some() { return; }
                        long_rate.set(Some(rate.get()));
                        rate.set(2.0);
                        notice.set(String::new());
                        flash("2 倍速播放中".to_owned());
                    }
                })
                .on_press_up({
                    let rate = rate_gesture.clone();
                    let long_rate = long_rate.clone();
                    move |_: &nsh_core::PressEvent| {
                        let Some(previous) = long_rate.get() else { return; };
                        long_rate.set(None);
                        rate.set(previous);
                        probe.set(None);
                    }
                })
        })
        .child(when({ let controls = controls_visible.clone(); move || controls.get() }, {
            let open_sources = open_sources.clone();
            let sources = sources.clone();
            let room = room.clone();
            let episode_picker = episode_picker.clone();
            let save_top = save_progress.clone();
            let back_top = back.clone();
            move || {
            // Each conditional below owns its captures (this closure is called
            // again on every build); the faces keep their own handles.
            let error_a = error.clone();
            let keep_a = keep_position.clone();
            let target_a = seek_target.clone();
            let paused_a = paused.clone();
            let restart_a = restart_attempt.clone();
            let record_failed_a = record_failed.clone();
            let switch_a = open_sources.clone();
            let room_a = room.clone();
            let last_valid_a = last_valid_position.clone();
            let media_failed_a = media_failed.clone();
            let seek_to_start_a = seek_to_start.clone();
            let retry_poke_a = poke.clone();
            let has_other_a = has_other_source.clone();
            let exit_sources = sources.clone();
            let retry_sources = sources.clone();
            let record_retry_a = record_retry.clone();
            let restore_failed_a = restore_failed.clone();
            let loaded_a = loaded.clone();
            let issued_a = seek_issued.clone();
            let notice_b = notice.clone();
            let save_notice_c = save_notice.clone();
            let last_save_c = last_save.clone();
            let server_c = server.clone();
            let token_c = token.clone();
            let selection_d = selection.clone();
            let watched_d = watched_record.clone();
            let switch_episode_d = switch_episode.clone();
            let panel_d = panel.clone();
            let hint_d = hint.clone();
            let dragging_d = dragging.clone();
            let seek_from_bar = {
                let save = save_progress.clone();
                let start = seek_to_start.clone();
                move |x: f32| {
                    let width = bar_width.get();
                    let total = duration.get();
                    if width <= 0.0 || !width.is_finite() || !x.is_finite() || !total.is_finite() || total <= 0.0 {
                        return;
                    }
                    let seconds = (x / width).clamp(0.0, 1.0) as f64 * total;
                    start.set(seconds <= 1.0);
                    manual_seek.set(true);
                    seek_target.set(Some(seconds));
                    seek_issued.set(true);
                    active_handle.get().seek(seconds);
                    position.set(seconds);
                    save(true);
                }
            };
            let qualities_e = qualities.clone();
            let quality_e = quality.clone();
            let quality_auto_e = quality_auto.clone();
            let quality_heights_e = quality_heights.clone();
            let manual_e = manual_quality.clone();
            let keep_e = keep_position.clone();
            let target_e = seek_target.clone();
            let restart_e = video_restart.clone();
            let rate_e = rate.clone();
            let rate_probe_e = rate_probe.clone();
            let rate_failures_e = rate_failures.clone();
            let notice_e = notice.clone();
            let bar_poke = poke.clone();
            let pause_poke = poke.clone();
            let speed_poke = poke.clone();
            let settings_poke = poke.clone();
            let danmaku_settings = danmaku_toggle.clone();
            view().absolute().inset_0().flex_col().p_safe_area().pointer_events(nsh_core::PointerEvents::BoxNone)
                .child(view().relative().flex_1().flex_col().pointer_events(nsh_core::PointerEvents::BoxNone)
                // The top bar carries the way out; in landscape it also says
                // what is playing, since the details are hidden there.
                .child(view().flex_row().items_center().gap_2().px_3().h(px(48.0)).flex_shrink_0()
                    .bg_linear(deg(180.0))
                    .gradient_from(rgba(0x000000CC))
                    .gradient_to(rgba(0x00000000))
                    .child(view().w(px(40.0)).h(px(40.0)).flex_shrink_0().items_center().justify_center()
                        .on_press({
                            let save = save_top.clone();
                            let back = back_top.clone();
                            move || {
                                if !exit_sources.source_trial() { exit_sources.cancel_source(); }
                                save(true);
                                back();
                            }
                        })
                        .child(image(super::ICON_BACK).w(px(24.0)).h(px(24.0)).tint_color(rgba(0xFFFFFFFF))))
                    .child(view().flex_1().min_w(px(0.0)).flex_col()
                        .child(when({ let landscape = landscape.clone(); move || landscape.get() }, {
                            let selection = selection.clone();
                            move || view().flex_col()
                                .child(text({ let selection = selection.clone(); move || selection.get().info.title })
                                    .number_of_lines(1).truncate().text_size(px(14.0)).text_color(rgba(0xFFFFFFFF)))
                                .child(text({ let selection = selection.clone(); move || {
                                    format!("第 {} 集", selection.get().index + 1)
                                }}).text_size(px(11.0)).text_color(rgba(0xFFFFFFA6)))
                        })))
                    .child(when(move || !standalone_mode, {
                        let danmaku_toggle = danmaku_toggle.clone();
                        let panel = panel_d.clone();
                        let poke = settings_poke.clone();
                        move || {
                            let panel = panel.clone();
                            let poke = poke.clone();
                            super::danmaku::toggle_button(danmaku_toggle.clone(), move || {
                                panel.set("danmaku");
                                poke();
                            })
                        }
                    }))
                    .child(when(move || !standalone_mode, {
                        let panel = panel_d.clone();
                        let settings_poke = settings_poke.clone();
                        move || view().px_2().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26))
                        .on_press({ let panel = panel.clone(); let settings_poke = settings_poke.clone(); move || {
                            panel.set(if panel.get() == "danmaku" { "" } else { "danmaku" });
                            settings_poke();
                        }})
                        .child(text("设置").text_size(px(12.0)).text_color(rgba(0xFFFFFFFF)))
                    })))
                // 中间的空白让手势穿透，错误面板内的按钮仍可点击。
                .child(view().flex_1().flex_col().items_center().justify_center().gap_3()
                    .pointer_events(nsh_core::PointerEvents::BoxNone)
                    .child(when({ let hint = hint_d.clone(); move || !hint.get().is_empty() }, move || {
                        let hint = hint_d.clone();
                        view().px_4().py_2().rounded(px(20.0)).bg(rgba(0x000000B3)).pointer_events(nsh_core::PointerEvents::None)
                            .child(text({ let hint = hint.clone(); move || hint.get() }).text_color(rgba(0xFFFFFFFF)))
                    }))
                    .child(when({ let error = error_a.clone(); move || !error.get().is_empty() }, {
                      let back_top = back_top.clone();
                      move || {
                        let retry_sources = retry_sources.clone();
                        let position = keep_a.clone(); let target = target_a.clone(); let paused = paused_a.clone();
                        view().flex_col().items_center().gap_2()
                            .child(text({ let error = error_a.clone(); move || error.get() }).text_color(rgba(0xFFFFFFCC)))
                            .child(view().flex_row().items_center().gap_2()
                              .child(view().px_4().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26))
                                .on_press({ let error = error_a.clone(); let restart = restart_a.clone();
                                    let position = position.clone(); let target = target.clone();
                                    let paused = paused.clone();
                                    let last_valid = last_valid_a.clone();
                                    let media_failed = media_failed_a.clone();
                                    let start = seek_to_start_a.clone();
                                    let retry_poke = retry_poke_a.clone();
                                    move || {
                                        if !retry_sources.source_trial() { retry_sources.cancel_source(); }
                                        error.set(String::new());
                                        if record_failed_a.get() && !media_failed.get_untracked() {
                                            record_retry_a.set(record_retry_a.get() + 1);
                                            return;
                                        }
                                        let now = target.get().unwrap_or_else(|| {
                                            let current = position.get();
                                            if current > 1.0 { current } else { last_valid.get_untracked() }
                                        });
                                        media_failed.set(false);
                                        paused.set(false);
                                        restore_failed_a.set(false);
                                        loaded_a.set(false);
                                        issued_a.set(false);
                                        target.set(Some(now));
                                        last_valid.set(now);
                                        if now > 1.0 { start.set(false); }
                                        restart.set(restart.get() + 1);
                                        retry_poke();
                                    }
                                }).child(text(move || if record_failed_a.get() && !media_failed_a.get() { "重试读取" } else { "重试播放" }).text_color(rgba(0xFFFFFFFF))))
                                .child(when({
                                    let has_other = has_other_a.clone();
                                    let room = room_a.clone();
                                    move || standalone_mode || room.is_member() || has_other()
                                }, {
                                    let switch = switch_a.clone();
                                    let back = back_top.clone();
                                    let room = room_a.clone();
                                    move || {
                                        let switch = switch.clone();
                                        let back = back.clone();
                                        let press_room = room.clone();
                                        let label_room = room.clone();
                                        view().px_4().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF1A))
                                            .on_press(move || if standalone_mode || press_room.is_member() { back() } else { switch() })
                                            .child(text(move || if standalone_mode || label_room.is_member() { "返回" } else { "换源" })
                                                .text_color(rgba(0xFFFFFFFF)))
                                    }
                                })))
                      }
                    }))
                    .child(when(move || panel_d.get() != "sources" && !source_busy.get() && !source_notice.get().is_empty(),
                        move || text(move || source_notice.get())
                            .text_color(rgba(0xFFFFFFCC))))
                    .child(when(move || !record_notice.get().is_empty(), move || {
                        text(move || record_notice.get()).text_color(rgba(0xFFFFFFCC))
                    }))
                    .child(when({ let notice = notice_b.clone(); move || !notice.get().is_empty() }, move || {
                        let notice = notice_b.clone();
                        text({ let notice = notice.clone(); move || notice.get() }).text_color(rgba(0xFFFFFFCC))
                    }))
                    .child(when({ let notice = save_notice_c.clone(); move || !notice.get().is_empty() }, move || {
                        let notice = save_notice_c.clone();
                        let snapshot = last_save_c.clone();
                        let server = server_c.clone();
                        let token = token_c.clone();
                        view().flex_row().items_center().gap_2()
                            .child(text({ let notice = notice.clone(); move || notice.get() }).text_color(rgba(0xFFFFFFCC)))
                            .child(view().px_3().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26))
                                .on_press(move || {
                                    let Some((selected, position, duration)) = snapshot.get() else { return; };
                                    if position <= 1.0 || !duration.is_finite() || duration <= 0.0 || position > duration {
                                        return;
                                    }
                                    // Retry is best effort again; nothing blocks playback here.
                                    save_play_record(&server.get(), &token.get(), &selected, position, duration, notice.clone());
                                    if store_episode_progress(&selected.info, selected.index, position, duration) {
                                        if notice.get() == "本机进度保存失败，可重试" || notice.get().starts_with("上一集") {
                                            notice.set(String::new());
                                        }
                                    }
                                })
                                .child(text("重试保存").text_color(rgba(0xFFFFFFFF))))
                    })))
                // The bar under the picture: one thin progress rail and one
                // row of controls, so a landscape picture keeps its height.
                .child(view().flex_col().px_2().pt_1().pb_1()
                    .on_layout(move |bounds: &nsh_core::Bounds<nsh_core::Points>| {
                        let height = bounds.size.height.0;
                        if (controls_height.get_untracked() - height).abs() > 0.5 { controls_height.set(height); }
                    })
                    .bg_linear(deg(0.0))
                    .gradient_from(rgba(0x00000000))
                    .gradient_to(rgba(0x000000D9))
                    // The visible rail stays thin. Keep the hit area and timestamps
                    // in place under the finger even while the slider is held.
                    .child(view().relative().h(px(28.0)).flex_shrink_0()
                        .child(view().absolute().inset_0().items_center()
                            .child(view().relative().w_full().h(px(4.0)).rounded(px(2.0)).bg(rgba(0xFFFFFF3D))
                                .on_layout(move |bounds: &nsh_core::Bounds<nsh_core::Points>| bar_width.set(bounds.size.width.0))
                                // 已缓冲的那一段：夹在底轨和播放进度之间，比底轨亮、
                                // 比品牌色的播放进度淡，一眼能分开。
                                // 手机上目前不画：平台不给缓冲位置（`buffered_end`
                                // 一直是未知），就不拿别的数凑一个（见 `buffered_ratio`）。
                                .child(when({
                                    let buffered = buffered_end.clone();
                                    let position = position.clone();
                                    let duration = duration.clone();
                                    move || buffered_ratio(buffered.get(), position.get(), duration.get()).is_some()
                                }, {
                                    let buffered = buffered_end.clone();
                                    let position = position.clone();
                                    let duration = duration.clone();
                                    move || view().absolute().left_0().top_0().h(px(4.0)).rounded(px(2.0))
                                        .bg(rgba(0xFFFFFF8C))
                                        .w(move || px(bar_width.get() * buffered_ratio(
                                            buffered.get(), position.get(), duration.get(),
                                        ).unwrap_or(0.0)))
                                }))
                                .child(view().absolute().left_0().top_0().h(px(4.0)).rounded(px(2.0)).bg(BRAND)
                                    .w(move || px(bar_width.get() * ratio(position.get(), duration.get()))))
                                .child(view().absolute().top(px(-4.0)).h(px(12.0)).w(px(12.0)).rounded(px(6.0)).bg(rgba(0xFFFFFFFF))
                                    .left(move || {
                                        let width = bar_width.get();
                                        px((width * ratio(position.get(), duration.get()) - 6.0)
                                            .clamp(0.0, (width - 12.0).max(0.0)))
                                    }))))
                        .on_press_down(move |event: &nsh_core::PressEvent| {
                            bar_start.set(Some(event.position.x.0));
                            dragging_d.set(true);
                        })
                        .on_press_up({
                            let poke = bar_poke.clone();
                            move || { dragging_d.set(false); poke(); }
                        })
                        .on_press({
                            let seek = seek_from_bar.clone();
                            let poke = bar_poke.clone();
                            move |event: &nsh_core::PressEvent| {
                                bar_start.set(None);
                                dragging_d.set(false);
                                seek(event.position.x.0);
                                poke();
                            }
                        })
                        .on_pan_end({
                            let poke = bar_poke.clone();
                            move |event: &nsh_core::element::PanEvent| {
                                dragging_d.set(false);
                                poke();
                                let Some(start) = take_signal(bar_start) else { return; };
                                if event.cancelled || event.translation.x.0.abs() < event.translation.y.0.abs() {
                                    return;
                                }
                                seek_from_bar(start + event.translation.x.0);
                            }
                        }))
                    .child(view().flex_row().items_center().gap(px(2.0))
                        .child(view().w(px(40.0)).h(px(40.0)).flex_shrink_0().items_center().justify_center()
                            .on_press({ let switch = switch_episode.clone(); let selection = selection.clone(); let poke = bar_poke.clone(); move || {
                                let selected = selection.get();
                                if selected.index > 0 { switch(selected.index - 1); }
                                poke();
                            }})
                            .child(image(super::ICON_PREV).w(px(22.0)).h(px(22.0)).tint_color(rgba(0xFFFFFFFF))))
                        .child(view().w(px(40.0)).h(px(40.0)).flex_shrink_0().items_center().justify_center()
                            .on_press({ let paused = paused.clone(); let save = save_progress.clone(); let poke = pause_poke.clone(); move || {
                                let next = !paused.get();
                                if next { save(true); }
                                paused.set(next);
                                poke();
                            }})
                            .child(when({ let paused = paused.clone(); move || paused.get() },
                                || image(super::ICON_PLAY).w(px(24.0)).h(px(24.0)).tint_color(rgba(0xFFFFFFFF))))
                            .child(when({ let paused = paused.clone(); move || !paused.get() },
                                || image(super::ICON_PAUSE).w(px(24.0)).h(px(24.0)).tint_color(rgba(0xFFFFFFFF)))))
                        .child(view().w(px(40.0)).h(px(40.0)).flex_shrink_0().items_center().justify_center()
                            .on_press({ let switch = switch_episode.clone(); let selection = selection.clone(); let poke = bar_poke.clone(); move || {
                                let selected = selection.get();
                                let next = selected.index + 1;
                                if next < selected.info.episodes.len() { switch(next); }
                                poke();
                            }})
                            .child(image(super::ICON_NEXT).w(px(22.0)).h(px(22.0)).tint_color(rgba(0xFFFFFFFF))))
                        .child(text({ let position = position.clone(); let duration = duration.clone();
                            move || format!("{} / {}", time(position.get()), time(duration.get())) })
                            .flex_1().min_w(px(0.0)).truncate().text_size(px(11.0)).text_color(rgba(0xFFFFFFB3)))
                        .child(when({ let landscape = landscape.clone(); move || landscape.get() }, {
                            let position = position.clone(); let duration = duration.clone();
                            let target = seek_target.clone(); let issued = seek_issued.clone();
                            let save = save_progress.clone(); let flash = flash.clone();
                            let poke = bar_poke.clone(); let handle = active_handle.clone();
                            let manual = manual_seek.clone();
                            move || {
                            // Fresh faces each build: the press handler takes them.
                            let position = position.clone(); let duration = duration.clone();
                            let target = target.clone(); let issued = issued.clone();
                            let save = save.clone(); let flash = flash.clone();
                            let poke = poke.clone(); let handle = handle.clone();
                            let manual = manual.clone();
                            view().w(px(40.0)).h(px(40.0)).items_center().justify_center()
                                .on_press(move || {
                                    let total = duration.get();
                                    let now = target.get().unwrap_or(position.get());
                                    let next = if total.is_finite() && total > 0.0 {
                                        (now + 90.0).min((total - 0.5).max(now))
                                    } else { now + 90.0 };
                                    if next <= now + 0.5 { return; }
                                    manual.set(true);
                                    target.set(Some(next)); issued.set(true);
                                    handle.get().seek(next); position.set(next); save(true);
                                    flash("快进 90 秒".to_string());
                                    poke();
                                })
                                .child(text("+90s").text_size(px(11.0)).text_color(rgba(0xFFFFFFFF)))
                            }
                        }))
                        .child(view().w(px(40.0)).h(px(40.0)).flex_shrink_0().items_center().justify_center()
                            .on_press({ let panel = panel_d.clone(); let poke = speed_poke.clone(); move || {
                                let open = panel.get() == "speed";
                                panel.set(if open { "" } else { "speed" });
                                poke();
                            }})
                            .child(text({ let rates = rate_e.clone(); move || format!("{}x", rates.get()) })
                                .text_size(px(12.0)).text_color(rgba(0xFFFFFFFF))))
                        .child(view().w(px(40.0)).h(px(40.0)).flex_shrink_0().items_center().justify_center()
                            .on_press({ let panel = panel_d.clone(); let poke = bar_poke.clone(); move || {
                                let open = panel.get() == "quality";
                                panel.set(if open { "" } else { "quality" });
                                poke();
                            }})
                            .child(text({ let auto = quality_auto_e.clone(); move || quality_bar_text(auto.get()) })
                                .text_size(px(12.0)).text_color(rgba(0xFFFFFFFF))))
                        .child(when({ let landscape = landscape.clone(); move || landscape.get() }, {
                            let panel = panel_d.clone();
                            let room = room.clone();
                            let poke = bar_poke.clone();
                            move || view().w(px(40.0)).h(px(40.0)).flex_shrink_0().items_center().justify_center()
                                .on_press({ let panel = panel.clone(); let poke = poke.clone(); move || {
                                    let open = panel.get() == "episodes";
                                    panel.set(if open { "" } else { "episodes" });
                                    poke();
                                }})
                                .child(text({
                                    let room = room.clone();
                                    move || if room.is_member() { "片头片尾" } else { "选集" }
                                }).text_size(px(12.0)).text_color(rgba(0xFFFFFFFF)))
                        }))
                        .child(when({ let room = room.clone(); let landscape = landscape.clone(); let has_other = has_other_source.clone();
                            let playback_error = error.clone();
                            move || landscape.get() && playback_error.get().is_empty()
                                && !standalone_mode && !room.is_member() && has_other() }, {
                            let open = open_sources.clone();
                            move || view().w(px(40.0)).h(px(40.0)).items_center().justify_center().on_press(open.clone())
                                .child(text("换源").text_size(px(12.0)).text_color(rgba(0xFFFFFFFF)))
                        }))
                        .child(view().w(px(40.0)).h(px(40.0)).flex_shrink_0().items_center().justify_center()
                            .on_press({ let landscape = landscape.clone(); let poke = bar_poke.clone(); move || {
                                landscape.set(!landscape.get());
                                poke();
                            }})
                            .child(when({ let landscape = landscape.clone(); move || landscape.get() },
                                || image(super::ICON_FULLSCREEN_EXIT).w(px(22.0)).h(px(22.0)).tint_color(rgba(0xFFFFFFFF))))
                            .child(when({ let landscape = landscape.clone(); move || !landscape.get() },
                                || image(super::ICON_FULLSCREEN).w(px(22.0)).h(px(22.0)).tint_color(rgba(0xFFFFFFFF)))))))
                .child(when({ let room = room.clone(); move || panel_d.get() == "sources" && !room.is_member() }, {
                    let sources = sources.clone();
                    let room = room.clone();
                    move || source_panel(sources.clone(), room.clone(), selection, controls_height, panel_d, source_checkpoint)
                }))
                .child(when({ let panel = panel_d.clone(); move || panel.get() == "danmaku" }, move || {
                    view().absolute().left(px(12.0)).right(px(12.0)).top(px(56.0)).bottom(move || px(controls_height.get()))
                        .child(scroll().size_full().child(super::danmaku::settings_panel(&danmaku_settings)))
                }))
                // One panel at a time, above the bar.
                .child(when({ let panel = panel_d.clone(); move || panel.get() == "speed" }, move || {
                    let rates = rate_e.clone(); let probe = rate_probe_e.clone(); let failures = rate_failures_e.clone();
                    let notice = notice_e.clone(); let panel = panel_d.clone(); let poke = bar_poke.clone();
                    scroll().absolute().top(px(48.0)).right(px(12.0)).bottom(move || px(controls_height.get()))
                        .child(view()
                        .flex_col().gap(px(2.0)).p_2().rounded(px(12.0)).bg(rgba(0x000000E6))
                        .child(each(
                            move || RATE_STEPS.to_vec(),
                            |step: &f32| (*step * 100.0) as i32,
                            move |item: ReadSignal<f32>, _| {
                                let rates = rates.clone(); let probe = probe.clone(); let failures = failures.clone();
                                let notice = notice.clone(); let panel = panel.clone(); let poke = poke.clone();
                                let step = item.get();
                                view().px_4().py_2().rounded(px(8.0))
                                    .bg(move || if (rates.get() - step).abs() < 0.001 { BRAND } else { AdaptiveColor::from(rgba(0x00000000)) })
                                    .on_press(move || {
                                        rates.set(step);
                                        probe.set(None);
                                        failures.set(0);
                                        notice.set(String::new());
                                        panel.set("");
                                        poke();
                                    })
                                    .child(text(format!("{step}x")).text_color(rgba(0xFFFFFFFF)))
                            }
                        )))
                }))
                .child(when({ let panel = panel_d.clone(); move || panel.get() == "quality" }, move || {
                    let labels = qualities_e.clone(); let current = quality_e.clone(); let position = keep_e.clone();
                    let target = target_e.clone(); let restart = restart_e.clone(); let panel = panel_d.clone();
                    let auto = quality_auto_e.clone();
                    let heights = quality_heights_e.clone(); let pick = manual_e.clone();
                    scroll().absolute().top(px(48.0)).right(px(12.0)).bottom(move || px(controls_height.get()))
                        .child(view()
                        .flex_col().gap(px(2.0)).p_2().rounded(px(12.0)).bg(rgba(0x000000E6))
                        // 「自动」永远在列表最上面：从最低码率起步，之后按实测带宽升降。
                        .child({
                            let panel = panel.clone(); let target = target.clone(); let restart = restart.clone();
                            let position = position.clone(); let auto = auto.clone(); let highlight = auto.clone();
                            let pick = pick.clone();
                            view().px_4().py_2().rounded(px(8.0))
                                .bg(move || if quality_auto_highlighted(highlight.get()) { BRAND } else { AdaptiveColor::from(rgba(0x00000000)) })
                                .on_press(move || {
                                    panel.set("");
                                    if auto.get() { return; }
                                    let now = position.get();
                                    auto.set(true);
                                    // 回到自动 = 不再手选：换集/换源以后也继续自动。
                                    pick.set(None);
                                    target.set(Some(now));
                                    restart.set(restart.get() + 1);
                                })
                                .child(text("自动").text_color(rgba(0xFFFFFFFF)))
                        })
                        .child(each(
                            move || labels.get().into_iter().enumerate().collect::<Vec<_>>(),
                            |item: &(usize, String)| item.0,
                            move |item: ReadSignal<(usize, String)>, _| {
                                let current = current.clone(); let target = target.clone(); let restart = restart.clone();
                                let position = position.clone(); let panel = panel.clone(); let auto = auto.clone();
                                let labels = labels.clone(); let heights = heights.clone(); let pick = pick.clone();
                                let index = item.get().0;
                                view().px_4().py_2().rounded(px(8.0))
                                    // 固定档只在手动模式下亮，且只亮当前那一档：
                                    // 自动模式里代理也会改当前下标，不能跟着亮。
                                    .bg(move || if quality_rung_highlighted(auto.get(), current.get(), index) {
                                        BRAND
                                    } else { AdaptiveColor::from(rgba(0x00000000)) })
                                    .on_press(move || {
                                        panel.set("");
                                        if !auto.get() && current.get() == index { return; }
                                        let now = position.get();
                                        // 手选了固定码率：自适应该让位，并把这一档记成
                                        // 手动偏好（跨集/换源按它找回同一档）。
                                        auto.set(false);
                                        pick.set(Some(quality_pick_at(&labels.get(), &heights.get(), index)));
                                        current.set(index);
                                        target.set(Some(now));
                                        restart.set(restart.get() + 1);
                                    })
                                    .child(text(move || item.get().1).text_color(rgba(0xFFFFFFFF)))
                            }
                        )))
                }))
                .child(when({ let panel = panel_d.clone(); move || panel.get() == "episodes" }, {
                    let skip = skip_panel.clone();
                    let skip_on_face = skip_on_panel.clone();
                    let skip_intro_face = skip_intro_panel.clone();
                    let skip_outro_face = skip_outro_panel.clone();
                    let skip_position = skip_position_panel.clone();
                    let skip_duration = skip_duration_panel.clone();
                    let picker = episode_picker.clone();
                    let room = room.clone();
                    move || {
                    let switch = switch_episode_d.clone();
                    let panel = panel_d.clone();
                    scroll().absolute().left(px(12.0)).right(px(12.0)).top(px(48.0)).bottom(move || px(controls_height.get()))
                        .child(view().w_full().flex_col()
                        .p_2().rounded(px(12.0)).bg(rgba(0x000000E6))
                        .child(episode_selector(picker.clone(), selection_d, room.clone(), watched_d.clone(), move |index| {
                            if switch(index) { panel.set(""); }
                        }))
                        // 跳过片头片尾, marked where the picture is now.
                        .child(view().flex_col().gap_2().pt_2()
                            .child(text({
                                let intro = skip_intro_face.clone(); let outro = skip_outro_face.clone();
                                move || format!("片头 {}   片尾 {}", time(intro.get()), time(-outro.get()))
                            }).text_size(px(12.0)).text_color(rgba(0xFFFFFFA6)))
                            .child(view().flex_row().flex_wrap().gap_2()
                                .child(view().px_3().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26))
                                    .on_press({
                                        let skip = skip.clone(); let position = skip_position.clone();
                                        let outro = skip_outro_face.clone();
                                        move || {
                                            let now = position.get();
                                            if now < 1.0 { return; }
                                            skip(true, now, outro.get());
                                        }
                                    })
                                    .child(text("设为片头").text_size(px(12.0)).text_color(rgba(0xFFFFFFFF))))
                                .child(view().px_3().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26))
                                    .on_press({
                                        let skip = skip.clone(); let position = skip_position.clone();
                                        let duration = skip_duration.clone(); let intro = skip_intro_face.clone();
                                        move || {
                                            let total = duration.get();
                                            let now = position.get();
                                            if !total.is_finite() || total <= 0.0 || now <= 0.0 { return; }
                                            let tail = (total - now).max(0.0);
                                            if tail < 1.0 { return; }
                                            skip(true, intro.get(), -tail);
                                        }
                                    })
                                    .child(text("设为片尾").text_size(px(12.0)).text_color(rgba(0xFFFFFFFF))))
                                .child(view().px_3().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26))
                                    .on_press({
                                        let skip = skip.clone(); let on = skip_on_face.clone();
                                        let intro = skip_intro_face.clone(); let outro = skip_outro_face.clone();
                                        move || skip(!on.get(), intro.get(), outro.get())
                                    })
                                    .child(text({
                                        let on = skip_on_face.clone();
                                        move || if on.get() { "关闭跳过" } else { "开启跳过" }
                                    }).text_size(px(12.0)).text_color(rgba(0xFFFFFFFF))))
                                .child(view().px_3().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF1A))
                                    .on_press({
                                        let skip = skip.clone();
                                        move || skip(false, 0.0, 0.0)
                                    })
                                    .child(text("清除").text_size(px(12.0)).text_color(rgba(0xFFFFFFB3)))))))
                    }
                })))
            }
        }))
                )
                // Portrait: what is playing, and the episodes to pick from.
                .child(when({ let landscape = landscape.clone(); move || !standalone_mode && !landscape.get() }, {
                    let selection = selection.clone();
                    let favorite = favorite.clone();
                    let favorite_busy = favorite_busy.clone();
                    let toggle_favorite = toggle_favorite.clone();
                    let switch_out = open_sources.clone();
                    let room = room.clone();
                    let picker = episode_picker.clone();
                    let offline = offline.clone();
                    let paused = paused.clone();
                    let position = position.clone();
                    let cast_starting = cast_starting.clone();
                    let save = cast_save_progress.clone();
                    move || {
                        let switch = switch_below.clone();
                        let shown = cast_visible;
                        let info = selection.get().info;
                        let meta = [info.year.clone(), info.rating.clone(), info.remarks.clone()]
                            .into_iter()
                            .filter(|part| !part.is_empty())
                            .collect::<Vec<_>>()
                            .join(" · ");
                        scroll().w_full().flex_1().child(
                            view().w_full().flex_col().gap(px(12.0)).px_4().pt_2().pb_safe_area_plus(px(16.0))
                                .child(when({ let meta = meta.clone(); move || !meta.is_empty() }, move || {
                                    text(meta.clone()).text_size(px(12.0)).text_color(rgba(0xFFFFFF99))
                                }))
                                .child(view().flex_row().flex_wrap().items_center().gap_2()
                                    .child(view().h(px(36.0)).px_3().justify_center().rounded(px(8.0))
                                        .bg({
                                            let busy = favorite_busy.clone();
                                            move || if busy.get() {
                                                AdaptiveColor::from(rgba(0xFFFFFF0F))
                                            } else {
                                                AdaptiveColor::from(rgba(0xFFFFFF1F))
                                            }
                                        })
                                        .on_press({
                                            let toggle = toggle_favorite.clone();
                                            let busy = favorite_busy.clone();
                                            move || { if !busy.get() { toggle(); } }
                                        })
                                        .child(text({
                                            let saved = favorite.clone();
                                            move || if saved.get() { "已收藏" } else { "收藏" }.to_string()
                                        }).text_size(px(13.0)).text_color(rgba(0xFFFFFFFF))))
                                    .child(view().h(px(36.0)).px_3().justify_center().rounded(px(8.0)).bg(rgba(0xFFFFFF1F)).on_press(move || {
                                        if !source_busy.get_untracked() { shown.set(!shown.get_untracked()); }
                                    }).child(text("投屏").text_size(px(13.0)).text_color(rgba(0xFFFFFFFF)))))
                                .child(view().w_full().flex_col().gap_2().p_3().rounded(px(12.0)).bg(rgba(0xFFFFFF12))
                                    .child(view().flex_row().items_center().gap_2()
                                        .child(text({
                                            let selection = selection.clone();
                                            move || {
                                                let source = selection.get().info.source_name;
                                                if source.is_empty() { "选集".to_owned() } else { format!("片源：{source}") }
                                            }
                                        }).flex_1().min_w(px(0.0)).truncate().text_size(px(14.0)).text_color(rgba(0xFFFFFFFF)))
                                        .child(when({
                                            let room = room.clone();
                                            let has_other = has_other_source.clone();
                                            move || !room.is_member() && has_other()
                                        }, {
                                            let switch = switch_out.clone();
                                            move || view().h(px(36.0)).px_3().justify_center().rounded(px(8.0))
                                                .bg(rgba(0xFFFFFF1F)).on_press(switch.clone())
                                                .child(text("换源").text_size(px(13.0)).text_color(rgba(0xFFFFFFFF)))
                                        })))
                                    .child(episode_selector(picker.clone(), selection, room.clone(), watched_record.clone(), move |index| {
                                        switch(index);
                                    })))
                                .child(when({
                                    let offline = offline.clone();
                                    let selection = selection.clone();
                                    move || offline.enabled.get() && offline::Controller::eligible(&selection.get())
                                }, {
                                    let offline = offline.clone();
                                    let selection = selection.clone();
                                    move || {
                                        let status = offline.feedback();
                                        view().gap_2()
                                            .child(plain_button("提交本集到站点离线下载", 1.0, {
                                                let offline = offline.clone();
                                                let selection = selection.clone();
                                                move || offline.enqueue(&selection.get_untracked())
                                            }))
                                            .child(text(move || status.get()).text_color(rgba(0xFFFFFFFF)))
                                    }
                                }))
                                .child({
                                    let selection = selection.clone();
                                    let paused = paused.clone();
                                    let position = position.clone();
                                    let cast_starting = cast_starting.clone();
                                    let save = save.clone();
                                    // 投屏面板在页面作用域，拿不到控制层闭包里的
                                    // `quality_heights_e`（152de45 在这里用了它，编译不过）；
                                    // 和同级兄弟分支一样，从页面作用域的 signal 克隆一份。
                                    let cast_heights = quality_heights.clone();
                                    when(move || shown.get(), move || {
                                        cast::panel(
                                            selection.clone(),
                                            position.clone(),
                                            {
                                                let save = save.clone();
                                                let position = position.clone();
                                                move || {
                                                    save(true);
                                                    cast_checkpoint.set(Some((
                                                        restart_attempt.get_untracked(),
                                                        position.get_untracked(),
                                                    )));
                                                }
                                            },
                                            {
                                                let save = save.clone();
                                                let position = position.clone();
                                                let paused = paused.clone();
                                                move || {
                                                    save(true);
                                                    cast_checkpoint.set(Some((
                                                        restart_attempt.get_untracked(),
                                                        position.get_untracked(),
                                                    )));
                                                    paused.set(true);
                                                }
                                            },
                                            port.clone(),
                                            cast_heights.clone(),
                                            server.clone(),
                                            cast_starting.clone(),
                                        )
                                    })
                                })
                                .child(when({ let info = info.clone(); move || !info.description.is_empty() }, move || {
                                    let info = info.clone();
                                    view().flex_col().gap_2()
                                        .child(text("简介").text_size(px(15.0)).text_color(rgba(0xFFFFFFE6)))
                                        .child(text({ let info = info.clone(); move || info.description.clone() })
                                            .text_size(px(13.0)).text_color(rgba(0xFFFFFFA6)))
                                }))
                        )
                    }
                }))
        )
}

const EPISODES_PER_GROUP: usize = 50;

fn episode_groups(info: &detail::Info) -> Vec<(String, Vec<usize>)> {
    static SEASON: std::sync::LazyLock<regex::Regex> = std::sync::LazyLock::new(|| {
        regex::Regex::new(r"[Ss]([0-9]+)[Ee][0-9]{1,4}(?:\.[0-9]+)?").unwrap()
    });
    let total = info.episodes.len();
    let mut seasons = std::collections::BTreeMap::<usize, Vec<usize>>::new();
    let mut others = Vec::new();
    for index in 0..total {
        let season = info.episode_titles.get(index)
            .and_then(|title| SEASON.captures(title))
            .and_then(|captures| captures[1].parse::<usize>().ok());
        if let Some(season) = season {
            seasons.entry(season).or_default().push(index);
        } else {
            others.push(index);
        }
    }
    if total - others.len() >= 2 {
        let mut groups: Vec<_> = seasons.into_iter()
            .map(|(season, episodes)| (format!("S{season:02}"), episodes)).collect();
        if !others.is_empty() { groups.push(("其他".into(), others)); }
        return groups;
    }
    (0..total).step_by(EPISODES_PER_GROUP).map(|start| {
        let end = (start + EPISODES_PER_GROUP).min(total);
        (format!("{}-{end}", start + 1), (start..end).collect())
    }).collect()
}

#[derive(Clone)]
struct EpisodePicker {
    groups: std::rc::Rc<Vec<(String, Vec<usize>)>>,
    browsing: Signal<Option<usize>>,
    descending: Signal<bool>,
}

impl EpisodePicker {
    fn new(selection: Signal<Selection>, info: &detail::Info) -> Self {
        let browsing = signal(None);
        effect(move || {
            let _ = selection.get().index;
            browsing.set(None);
        });
        Self { groups: std::rc::Rc::new(episode_groups(info)), browsing, descending: signal(false) }
    }

    fn current_group(&self, index: usize) -> usize {
        self.groups.iter().position(|(_, episodes)| episodes.contains(&index)).unwrap_or(0)
    }

    fn visible_group(&self, index: usize) -> usize {
        self.browsing.get().unwrap_or_else(|| self.current_group(index))
    }
}

fn episode_selector(
    picker: EpisodePicker, selection: Signal<Selection>, room: watch_room::Controller,
    watched_record: Signal<Option<(usize, f64)>>,
    play: impl Fn(usize) + Clone + 'static,
) -> impl IntoElement {
    let allowed = room.clone();
    when(move || !allowed.is_member(), move || {
        let current = picker.clone();
        let chooser = picker.clone();
        let sort = picker.descending;
        let browse = picker.browsing;
        let group_order = {
            let count = picker.groups.len();
            move || {
                let mut indices = (0..count).collect::<Vec<_>>();
                if sort.get() { indices.reverse(); }
                indices
            }
        };
        let groups = picker.groups.clone();
        let cells = picker.clone();
        let play = play.clone();
        let room = room.clone();
        let watched_record = watched_record.clone();
        let tabs = nsh_core::element::element_ref();
        let tabs_width = signal(0.0_f32);
        let locate = signal(0_u64);
        effect({
            let current = current.clone();
            move || {
                let _ = locate.get();
                let count = current.groups.len();
                let width = tabs_width.get();
                if count < 2 || width <= 0.0 { return; }
                let group = current.visible_group(selection.get().index);
                let display = if sort.get() { count - 1 - group } else { group };
                // A chip is 72dp wide, with a 6dp gap between chips.
                let x = (display as f32 * 78.0 + 36.0 - width / 2.0).max(0.0);
                tabs.scroll_to(point(px(x), px(0.0)), true);
            }
        });
        view().gap(px(6.0))
            .child(view().flex_row().items_center().gap_1()
                .child(text(move || format!("当前第 {} 集", selection.get().index + 1))
                    .flex_1().min_w(px(0.0)).truncate().text_size(px(12.0)).text_color(rgba(0xFFFFFFFF)))
                .child(view().h(px(36.0)).px_2().justify_center().on_press(move || {
                    browse.set(None);
                    locate.update(|value| *value = value.wrapping_add(1));
                })
                    .child(text("定位当前集").text_size(px(12.0)).text_color(rgba(0xFFFFFFFF))))
                .child(view().h(px(36.0)).px_2().justify_center().on_press(move || sort.update(|value| *value = !*value))
                    .child(text(move || if sort.get() { "倒序" } else { "正序" })
                        .text_size(px(12.0)).text_color(rgba(0xFFFFFFFF)))))
            .child(when(move || groups.len() > 1, move || {
                let chooser = chooser.clone();
                let group_order = group_order.clone();
                scroll().horizontal().h(px(36.0)).element_ref(&tabs)
                    .on_layout(move |bounds: &nsh_core::Bounds<nsh_core::Points>| tabs_width.set(bounds.size.width.0))
                    .child(view().flex_row().gap(px(6.0)).child(each(group_order, |group: &usize| *group,
                        move |group: ReadSignal<usize>, _| {
                            let index = group.get_untracked();
                            let chooser = chooser.clone();
                            let label = chooser.groups[index].0.clone();
                            view().w(px(72.0)).h(px(36.0)).flex_shrink_0().items_center().justify_center().rounded(px(8.0))
                                .bg(move || if chooser.visible_group(selection.get().index) == index { BRAND }
                                    else { AdaptiveColor::from(rgba(0xFFFFFF26)) })
                                .on_press(move || browse.set(Some(index)))
                                .child(text(label).text_size(px(12.0)).text_color(rgba(0xFFFFFFFF)))
                        })))
            }))
            .child(view().grid().grid_cols(4u16).gap(px(6.0)).child(each(
                move || {
                    let selected = selection.get();
                    let Some((_, group)) = cells.groups.get(cells.visible_group(selected.index)) else { return Vec::new(); };
                    // 网页选集把本地进度超过一秒的集，以及播放记录指向的那一集
                    // 标成「已观看过」（`EpisodeSelector` 的 watchedEpisodes）。
                    let watched = watched_episodes(&selected.info, watched_record.get());
                    let mut episodes = group.iter().map(|&index| {
                        let title = selected.info.episode_titles.get(index).map(|value| value.trim())
                            .filter(|title| !title.is_empty()).map(str::to_owned)
                            .unwrap_or_else(|| format!("第 {} 集", index + 1));
                        (index, title, watched.contains(&index))
                    }).collect::<Vec<_>>();
                    if sort.get() { episodes.reverse(); }
                    episodes
                },
                |item: &(usize, String, bool)| item.0,
                move |item: ReadSignal<(usize, String, bool)>, _| {
                    let index = item.get_untracked().0;
                    let room = room.clone();
                    let play = play.clone();
                    let style = item.clone();
                    let dot = item.clone();
                    let ink = item.clone();
                    view().relative().min_w(px(0.0)).h(px(36.0)).px_1().items_center().justify_center().rounded(px(8.0))
                        .bg(move || {
                            let (index, _, watched) = style.get();
                            if selection.get().index == index { BRAND }
                            else if watched { AdaptiveColor::from(rgba(0x10B98126)) }
                            else { AdaptiveColor::from(rgba(0xFFFFFF26)) }
                        })
                        .on_press(move || {
                            if !room.is_member() && selection.get_untracked().index != index { play(index); }
                        })
                        .child(text(move || ink.get().1).number_of_lines(2).text_size(px(12.0))
                            .text_color(move || {
                                let (index, _, watched) = item.get();
                                if watched && selection.get().index != index { rgba(0x6EE7B7FF) }
                                else { rgba(0xFFFFFFFF) }
                            }))
                        .child(when(
                            move || { let (index, _, watched) = dot.get(); watched && selection.get().index != index },
                            move || view().absolute().top(px(3.0)).right(px(3.0))
                                .w(px(6.0)).h(px(6.0)).rounded(px(3.0)).bg(rgba(0x10B981FF)),
                        ))
                },
            )))
    })
}

// Same order as the web rate control.
const RATE_STEPS: [f32; 5] = [0.75, 1.0, 1.25, 1.5, 2.0];
const EPISODE_PROGRESS_PREFIX: &str = "ep_progress:";
// Bounded so the store cannot grow without limit; the newest entries stay.
const EPISODE_PROGRESS_MAX_KEYS: usize = 300;

fn progress_key(info: &detail::Info, index: usize) -> String {
    format!("{EPISODE_PROGRESS_PREFIX}{}+{}:{}", info.source, info.id, index)
}

fn prune_episode_progress() {
    let mut entries = Storage::get_all_keys().into_iter()
        .filter(|key| key.starts_with(EPISODE_PROGRESS_PREFIX))
        .map(|key| {
            let saved = Storage::get_item(&key)
                .and_then(|value| value.rsplit('|').next().and_then(|text| text.parse::<u64>().ok()))
                .unwrap_or(0);
            (saved, key)
        })
        .collect::<Vec<_>>();
    if entries.len() <= EPISODE_PROGRESS_MAX_KEYS { return; }
    entries.sort_by_key(|(saved, _)| *saved);
    let excess = entries.len() - EPISODE_PROGRESS_MAX_KEYS;
    for (_, key) in entries.into_iter().take(excess) { Storage::remove_item(&key); }
}

fn store_episode_progress(info: &detail::Info, index: usize, position: f64, duration: f64) -> bool {
    if info.source.is_empty() || info.id.is_empty() { return true; }
    if !usable_progress(position, duration) { return true; }
    // 网页 `saveLocalEpisodeProgress` 只看 `playTime > 0`：播到片尾也记下来，
    // 已看标记才有「刚看完这一集」；续播跳转由 `resume_target_for` 回退，
    // 所以存到片尾并不意味着下次从片尾开始播。
    let saved_at = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH)
        .map(|value| value.as_millis() as u64).unwrap_or(0);
    if Storage::set_item(&progress_key(info, index), format!("{position}|{duration}|{saved_at}")).is_err() {
        return false;
    }
    prune_episode_progress();
    true
}

/// Local progress of an episode saved under another source, so a source switch
/// on the detail page can resume the same episode on the new source.
pub(crate) fn episode_progress(source: &str, id: &str, index: usize) -> Option<(f64, f64, f64)> {
    if source.is_empty() || id.is_empty() { return None; }
    load_episode_progress(&detail::Info { source: source.to_owned(), id: id.to_owned(),
        ..Default::default() }, index)
}

/// 本机分集进度写成什么样才算数：网页 `saveLocalEpisodeProgress` 只要求
/// `playTime > 0`（这里一集以内超过一秒），并拉得过总时长的不算进度。
fn usable_progress(position: f64, duration: f64) -> bool {
    position.is_finite() && duration.is_finite()
        && position > 1.0 && duration > 0.0 && position <= duration + 0.5
}

/// 已看集的最终口径：本机分集进度（0 起的集索引）加上播放记录指向的那一集
/// （网页 `EpisodeSelector` 的 watchedEpisodes）。
fn watched_markers(mut indices: Vec<usize>, record: Option<(usize, f64)>) -> Vec<usize> {
    if let Some((index, play_time)) = record
        && index >= 1 && play_time > 1.0 {
        indices.push(index - 1);
    }
    indices.sort_unstable();
    indices.dedup();
    indices
}

/// Episodes already watched on this source+id, the way the web's
/// `EpisodeSelector` green dot decides it: local episode progress past one
/// second, plus the episode the site's play record points at (so a record
/// written by the web still shows its green dot here).
fn watched_episodes(info: &detail::Info, record: Option<(usize, f64)>) -> Vec<usize> {
    if info.source.is_empty() || info.id.is_empty() { return Vec::new(); }
    let prefix = format!("{EPISODE_PROGRESS_PREFIX}{}+{}:", info.source, info.id);
    let saved = Storage::get_all_keys().into_iter()
        .filter_map(|key| key.strip_prefix(&prefix).map(str::to_owned))
        .filter_map(|index| index.parse::<usize>().ok())
        .filter(|index| load_episode_progress(info, *index).is_some())
        .collect::<Vec<_>>();
    watched_markers(saved, record)
}

fn load_episode_progress(info: &detail::Info, index: usize) -> Option<(f64, f64, f64)> {
    if info.source.is_empty() || info.id.is_empty() { return None; }
    let text = Storage::get_item(&progress_key(info, index))?;
    let mut parts = text.split('|');
    let position = parts.next()?.parse::<f64>().ok()?;
    let duration = parts.next()?.parse::<f64>().ok()?;
    let saved_at = parts.next().and_then(|value| value.parse::<f64>().ok()).unwrap_or(0.0);
    // 网页 `loadLocalEpisodeProgress` 只要求 playTime > 1；片尾位置也算进度，
    // 跳转时由 `resume_target_for` 回退到剩余五秒。
    if !usable_progress(position, duration) { return None; }
    Some((position, duration, saved_at))
}

fn source_panel(
    sources: detail::Controller, room: watch_room::Controller, selection: Signal<Selection>,
    bar_height: Signal<f32>, panel: Signal<&'static str>,
    checkpoint: impl Fn() -> (f64, f64) + Clone + 'static,
) -> impl IntoElement {
    let candidates = sources.sources.clone();
    let notice = sources.source_notice.clone();
    let busy = sources.source_busy.clone();
    let close = sources.clone();
    let others = {
        let candidates = candidates.clone();
        let selection = selection.clone();
        move || {
            let selected = selection.get();
            candidates.get().into_iter().filter(|item| {
                item.source != selected.info.source || item.id != selected.info.id
            }).collect::<Vec<_>>()
        }
    };
    let empty = { let others = others.clone(); move || others().is_empty() };
    scroll().absolute().left(px(12.0)).right(px(12.0)).top(px(48.0))
        .bottom(move || px(bar_height.get()))
        .child(view().p_2().gap_1().rounded(px(12.0)).bg(rgba(0x000000E6))
            .child(view().h(px(44.0)).px_2().justify_center().on_press(move || {
                close.cancel_source();
                panel.set("");
            }).child(text("关闭换源").text_color(rgba(0xFFFFFFFF))))
            .child(text(move || if busy.get() { "正在加载片源…".to_owned() }
                else if empty() { "暂无其他片源".to_owned() }
                else { notice.get() }).text_color(rgba(0xFFFFFFCC)))
            .child(each(others, |item: &search::SearchItem| (item.source.clone(), item.id.clone()),
                move |item: ReadSignal<search::SearchItem>, _| {
                    let source = sources.clone();
                    let room = room.clone();
                    let checkpoint = checkpoint.clone();
                    view().h(px(44.0)).px_2().justify_center()
                        .on_press(move || {
                            source.choose_source(item.get_untracked(), room.clone(), checkpoint.clone());
                            panel.set("");
                        })
                        .child(text(move || {
                            let item = item.get();
                            if item.source_name.is_empty() { item.source.clone() } else { item.source_name.clone() }
                        }).number_of_lines(1).text_color(rgba(0xFFFFFFFF)))
                })))
}

fn now_seconds() -> f64 {
    std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH)
        .map(|value| value.as_secs_f64()).unwrap_or(0.0)
}

fn time(seconds: f64) -> String {
    let seconds = seconds.max(0.0) as u64;
    format!("{:02}:{:02}", seconds / 60, seconds % 60)
}

fn ratio(position: f64, duration: f64) -> f32 {
    if duration <= 0.0 { 0.0 } else { (position / duration).clamp(0.0, 1.0) as f32 }
}

/// 已缓冲范围画到进度条上的比例；`None` = 未知，那一层就不画。
///
/// 只认平台报的「已缓冲到第几秒」：没有就是没有，不拿代理转发过的字节数、
/// 也不拿播放进度去推一个范围。报告值落在播放位置后面时那一段已经放完了，
/// 画出来是假的，同样按未知处理；超过总长的按总长截断。
fn buffered_ratio(buffered: Option<f64>, position: f64, duration: f64) -> Option<f32> {
    let end = buffered?;
    if !end.is_finite() || !position.is_finite() || !duration.is_finite() || duration <= 0.0 {
        return None;
    }
    let end = end.min(duration);
    if end <= position.max(0.0) { return None; }
    Some((end / duration).clamp(0.0, 1.0) as f32)
}

/// 时钟要比卡住点多走这么多秒，才算「这一轮等数据结束了」：平台 250ms
/// 上报一次，这是四个采样点；一次 0.15 秒的抖动不够。
const STALL_RESUME_STEP: f64 = 1.0;

/// 居中「正在缓冲…」这块提示的生命周期：绑一条媒体会话，并由播放时钟
/// 真的越过卡住点撤掉。
///
/// 为什么需要它：`BUFFER` 只有「开始/结束等数据」两条
/// （`nsh-platform-android-0.7.2/java/com/longbridge/nsh/VideoBox.java:128-136`），
/// 而结束那条不保证一定到（暂停中 seek、失音频焦点、播放器在缓冲中被
/// 换掉都可能只来开始）。只按「开始」置、按「结束」清的旧写法，于是能把
/// 「正在缓冲…」永久留在正在播的画面上。进度每秒 4 次上报
/// （同文件 :185-193），时钟越过卡住点 `STALL_RESUME_STEP` 秒，就说明这一轮
/// 等数据已经结束了——这和「画面真在播」是同一份证据（`PlaybackRecovery`）。
///
/// 它不参与「画面卡没卡」的判断：真卡住时时钟不推进，这块提示照旧挂着。
#[derive(Clone, Copy, Debug, Default, PartialEq)]
struct BufferStall {
    /// 这块状态属于哪条媒体会话（`restart_attempt` 的代次）。
    generation: Option<u64>,
    /// 开始等数据时的播放位置（秒）。
    since: f64,
    /// 这一轮还在等数据。
    waiting: bool,
}

impl BufferStall {
    /// 新会话开始：上一段等数据的提示一律作废（切集、换源、换画质、重试）。
    fn start(&mut self, generation: u64) {
        *self = BufferStall { generation: Some(generation), since: 0.0, waiting: false };
    }

    /// `BUFFER` 的 `isBuffering`，`position` 是此刻的播放位置（开始等数据的那一点）。
    /// 返回这块提示是否该挂着。
    fn mark(&mut self, generation: u64, buffering: bool, position: f64) -> bool {
        // 旧会话迟到的缓冲事件不改写新会话这块状态。
        if self.generation != Some(generation) { return false; }
        self.waiting = buffering;
        if buffering {
            self.since = if position.is_finite() && position > 0.0 { position } else { 0.0 };
        }
        self.waiting
    }

    /// 一次播放进度采样。返回 `true` = 刚刚判定「这一轮等数据结束了」。
    fn observe(&mut self, generation: u64, position: f64) -> bool {
        if self.generation != Some(generation) || !self.waiting { return false; }
        if !position.is_finite() || position < self.since + STALL_RESUME_STEP { return false; }
        self.waiting = false;
        true
    }

    /// 一次定位（或一集播完）：卡住点是旧位置上的事，作废等新一轮上报。
    fn seek(&mut self) { self.waiting = false; }
}

/// 网页 `video:canplay` 的续播跳转：走到片尾前两秒以内时，从片尾前五秒继续
/// （`src/app/play/page.tsx` 的 `if (duration && target >= duration - 2)
/// target = Math.max(0, duration - 5)`）。
///
/// 已看标记（本机分集进度、播放记录）可以把一集记到片尾，但播回时不会停在
/// 最后一瞬，也不会因为这一点把「下一集」提前触发。
fn resume_target_for(position: f64, duration: f64) -> f64 {
    if !position.is_finite() || position <= 0.0 { return 0.0; }
    if duration.is_finite() && duration > 0.0 && position >= duration - 2.0 {
        return (duration - 5.0).max(0.0);
    }
    position
}

/// 一次播放进度采样至少要推进这么多秒才算「动了」（抖动不算）。
const RECOVERY_MIN_STEP: f64 = 0.15;
/// 两个采样点之间的墙钟间隔（秒）：太近的数不出来，太远的不算「连续」。
/// 平台默认 250ms 上报一次（`progress_interval_ms`）。
const RECOVERY_MIN_GAP: f64 = 0.005;
const RECOVERY_MAX_GAP: f64 = 5.0;
/// 播放时间不会比墙钟跳得更快：2 倍速手势之外都当成跳转（seek）。
const RECOVERY_MAX_RATE: f64 = 4.0;
/// 同一会话里连续推进几个采样点才算证据。
const RECOVERY_STEPS: u32 = 2;

/// 「画面真的在播」的判据，绑定到一条媒体会话（`restart_attempt` 的代次）。
///
/// 框架语义（Android 后端）：`VideoBox.progress()` 每 `progressInterval`
/// （默认 250ms）把 `MediaPlayer.getCurrentPosition()` 作为 `currentTime` 上报，
/// 且只在这个播放器已 prepared 且未暂停时上报
/// （`nsh-platform-android-0.7.2/java/com/longbridge/nsh/VideoBox.java:185`；
/// 间隔默认值见 `nsh-core-0.7.2/src/mount.rs:185`）。那是播放器的播放时钟，
/// 不是「准备就绪」：`LOAD` 来自 `setOnPreparedListener`（同文件 :102）、
/// `BUFFER` 来自 `MEDIA_INFO_BUFFERING_START/END`（同文件 :128），两者都只能
/// 说明「能播 / 在等数据」。所以只认同一会话里多点上的单调推进：暂停不推进
/// （同文件 :187 直接 return），单次 seek 是一条跳变（间隔不合理），
/// 都不能当成恢复。
#[derive(Clone, Debug, Default, PartialEq)]
struct PlaybackRecovery {
    /// 当前最新的媒体会话代次。
    current: Option<u64>,
    /// 上一次采样：(会话代次, 播放位置, 墙钟秒)。
    anchor: Option<(u64, f64, f64)>,
    /// 同一会话里连续推进的采样次数。
    advances: u32,
    /// 已用证据确认在播的会话。
    playing: Option<u64>,
    /// 屏幕上这条中断提示属于哪次媒体失败：(代次, 写进提示里的文案)。
    /// 新会话开始时页面会先把旧提示清掉，但这条记录保留到它自己被证据
    /// 撤掉，所以换源后迟到的旧回调也有代次可比。
    failure: Option<(u64, String)>,
}

impl PlaybackRecovery {
    /// 一条媒体会话报错：置提示、作废它的播放证据（它要再播起来得重新攒）。
    ///
    /// 返回是否被采纳：旧代次迟到的回调在这里丢掉，不让旧会话把已经正常
    /// 播放的新会话重新拖进错误态。
    fn failed(&mut self, generation: u64, text: String) -> bool {
        if self.current.is_some_and(|current| generation < current) { return false; }
        self.current = Some(generation);
        self.anchor = None;
        self.advances = 0;
        self.playing = None;
        self.failure = Some((generation, text));
        true
    }

    /// 屏幕上那条媒体失败的文案（`None`：没有媒体失败提示）。
    fn failure_text(&self) -> Option<String> {
        self.failure.as_ref().map(|(_, text)| text.clone())
    }

    /// 这条会话是否已用播放证据确认在播。
    #[cfg(test)]
    fn playing(&self, generation: u64) -> bool { self.playing == Some(generation) }

    /// 记一次播放进度采样。
    ///
    /// 返回 `Some(文案)`：这条会话刚刚被证明真的在播，屏幕上那条媒体失败的
    /// 提示是过去时了（同一条提示只撤一次）。真正还在失败的会话拿不到这个
    /// 证据，提示就继续挂着。
    fn observe(&mut self, generation: u64, position: f64, wall: f64, paused: bool) -> Option<String> {
        // 旧会话迟到的进度也不能给新会话凑证据。
        if self.current.is_some_and(|current| generation < current) { return None; }
        self.current = Some(self.current.map_or(generation, |current| current.max(generation)));
        // 暂停不是恢复证据：暂停时播放器不推进，采样也不能把暂停前后连成
        // 「在播」；无效采样同样不能。
        if paused || !position.is_finite() || !wall.is_finite() {
            self.anchor = None;
            self.advances = 0;
            return None;
        }
        let Some((anchor_generation, anchor_position, anchor_wall)) = self.anchor else {
            self.anchor = Some((generation, position, wall));
            self.advances = 0;
            return None;
        };
        self.anchor = Some((generation, position, wall));
        if anchor_generation != generation {
            // 换了会话：从这一条重新数，两条会话的进度不能接起来。
            self.advances = 0;
            return None;
        }
        let gap = wall - anchor_wall;
        let step = position - anchor_position;
        let advanced = step >= RECOVERY_MIN_STEP
            && gap >= RECOVERY_MIN_GAP && gap <= RECOVERY_MAX_GAP
            && step <= RECOVERY_MAX_RATE * gap + 1.0;
        if !advanced {
            // 没动（缓冲/卡死）、倒退或跳得太远（seek、换了位置）：重新起算。
            // 跳转成功只说明「到了新的位置」，不说明画面在动。
            self.advances = 0;
            return None;
        }
        self.advances += 1;
        if self.advances < RECOVERY_STEPS || self.playing == Some(generation) { return None; }
        self.playing = Some(generation);
        self.failure.take().map(|(_, text)| text)
    }
}

pub(super) fn is_direct_file(selected: &Selection) -> bool {
    proxy::direct_file(&selected.info.source, &selected.url)
}

// ---- 画质面板的选中态、手选档跨源保持、投屏独立固定档 ----------------------

/// 用户手选过的固定档。跨集/换源后主清单的下标会变，所以记的是这一档的
/// 可比信息（标签 + 分辨率高度），靠 [`match_rung`] 在新列表里找回来。
#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct QualityPick {
    /// 主清单里那一档的标签（`Variant.label`）。
    pub label: String,
    /// 同一档声明的分辨率高度；缺省 0 = 不知道。
    pub height: u32,
}

/// 画质面板某一档的「手选偏好」：标签取不到时为空串，高度取不到时为 0。
pub(super) fn quality_pick_at(labels: &[String], heights: &[u32], index: usize) -> QualityPick {
    QualityPick {
        label: labels.get(index).cloned().unwrap_or_default(),
        height: heights.get(index).copied().unwrap_or(0),
    }
}

/// 「自动」行该不该高亮：只在自动模式下。
///
/// 与 [`quality_rung_highlighted`] 互斥：两者不可能同时为真。
fn quality_auto_highlighted(auto: bool) -> bool { auto }

/// 固定档行该不该高亮：只在手动模式下，且就是当前这一档。
///
/// 自动模式下代理升/降档会改写当前下标，那个下标是代理的状态，不是用户的
/// 选择，所以一行固定档都不亮。
fn quality_rung_highlighted(auto: bool, current: usize, index: usize) -> bool {
    !auto && current == index
}

/// 控件条上的画质按钮文案：自动模式说「自动」，手动模式说「画质」。
///
/// 手动时即使新片源的档位表还没到，也不能说自己处于「自动」（面板里当时
/// 没有任何一行高亮，文案与面板不能相对）。
fn quality_bar_text(auto: bool) -> String {
    if auto { "自动".to_owned() } else { "画质".to_owned() }
}

/// 基线（481bae5）`default_variant` 的语义：最高可用档。
///
/// 原实现是 `max_by_key(height)`，同高度时取主清单里**靠后**的一档；这里
/// 把下标也加进比较键，保持同一选择，而不是依赖迭代器的偶然行为。档位表为
/// 空（还没拿到主清单）时回 0。
fn highest_rung_index(heights: &[u32]) -> usize {
    heights
        .iter()
        .enumerate()
        .max_by_key(|(index, height)| (**height, *index))
        .map(|(index, _)| index)
        .unwrap_or(0)
}

/// 手选的固定档在新片源里该用哪个下标（找不到同档时的兜底是 `fallback`）。
///
/// 顺序从最可靠的证据到最不可靠：
///
/// 1. 同标签（两边都知道高度就得高度也相同）：同一档换了列表位置；
/// 2. 同高度：换了标签但档位大小一样；
/// 3. 最近的一个**已知**高度：距离相同取更高的那一档（画质更好、也不至于掉出
///    可用范围），再相同取靠前的一档；高度未知（0）的档**不参与**这一步——
///    它的「距离」恒等于 `pick` 的高度，会把兜底变成「永远取下标 0」；
/// 4. 以上都对不上时用调用方给的兜底档（代理的默认档）。
///
/// 它一定会返回一个合法下标（列表非空时），从不返回「没有」——调用方据此
/// 保持手动模式，不会因为新源没同档就静默改成自动。
pub(super) fn match_rung(pick: &QualityPick, labels: &[String], heights: &[u32], fallback: usize) -> usize {
    // 档位表还没到：没有合法下标可选（调用方也不会拿它去索引）。
    if labels.is_empty() { return 0; }
    let height_at = |index: usize| heights.get(index).copied().unwrap_or(0);
    let same_label = labels.iter().enumerate().find(|(index, label)| {
        **label == pick.label && (pick.height == 0 || height_at(*index) == 0 || height_at(*index) == pick.height)
    });
    if let Some((index, _)) = same_label { return index; }
    if pick.height > 0 {
        if let Some(index) = (0..labels.len()).find(|index| height_at(*index) == pick.height) {
            return index;
        }
        let nearest_known = (0..labels.len())
            .filter(|index| height_at(*index) > 0)
            .min_by_key(|index| {
                (height_at(*index).abs_diff(pick.height), std::cmp::Reverse(height_at(*index)), *index)
            });
        if let Some(index) = nearest_known { return index; }
    }
    // 标签不同、高度也不可比（本地没记到高度，或新主清单全都没写 `RESOLUTION`）：
    // 用调用方给的合法兜底档（代理的默认档），而不是下标 0。
    fallback.min(labels.len() - 1)
}

/// 固定档下标在当前档位表里的安全落点。
///
/// 切集瞬间表已被清空或换成新表：旧的下标绝不能越界到新表上（代理侧 `q` 越界
/// 会被当成「自动」，单档源上就是新建了自动码率会话）。表为空时（单档源或新表
/// 还没到）落到唯一的 0 档，仍是固定档。
fn fixed_rung_index(index: usize, count: usize) -> usize {
    match count {
        0 => 0,
        count => index.min(count - 1),
    }
}

/// 新主清单落地后该用哪一档、是否仍在自动模式。
///
/// 手选过固定档就用手动（`auto == false`，下标由 [`match_rung`] 找回）；
/// 没手选过就是自动，下标是代理的默认档（最低码率）——新会话仍从低档起播。
/// 手动偏好永远优先，新源没同档也不会把用户静默改回自动。
fn rung_after_listing(
    pick: Option<&QualityPick>,
    labels: &[String],
    heights: &[u32],
    default: usize,
) -> (usize, bool) {
    match pick {
        Some(pick) => (match_rung(pick, labels, heights, default), false),
        None if labels.is_empty() => (0, true),
        None => (default.min(labels.len() - 1), true),
    }
}

/// 投屏该用哪一档：基线默认的最高可用档（`baseline` 的 `default_variant`
/// = `max_by_key(height)`）。手机播放页当前的档位（尤其是自动模式下的低档）
/// 不参与；投屏总是固定这一档（`proxy::playback_source(…, Some(档))`），
/// 不会在单档源上新建自动码率会话。
pub(super) fn cast_rung_index(heights: &[u32]) -> usize { highest_rung_index(heights) }

fn standalone(selected: &Selection) -> bool {
    proxy::standalone_source(&selected.info.source)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_finished_episode_is_kept_as_watched_but_does_not_resume_at_the_very_end() {
        // 播到片尾：已看标记照写（网页 `saveLocalEpisodeProgress` 也允许），
        // 但打开时从片尾前五秒开始，不是最后一瞬，也不会立刻触发下一集。
        assert!(usable_progress(1200.0, 1200.0));
        assert_eq!(resume_target_for(1200.0, 1200.0), 1195.0);
        assert_eq!(resume_target_for(1198.0, 1200.0), 1195.0);
        // 还在看：原样续播。
        assert!(usable_progress(300.0, 1200.0));
        assert_eq!(resume_target_for(300.0, 1200.0), 300.0);
        // 未知总时长：不猜片尾，等播放器报出总长再按同一规则回退。
        assert_eq!(resume_target_for(300.0, 0.0), 300.0);
        // 片尾回退不会越过开头。
        assert_eq!(resume_target_for(4.0, 4.0), 0.0);
        // 无效进度不写、不读：没有总时长、太短、超过总时长都不算。
        assert!(!usable_progress(5.0, 0.0));
        assert!(!usable_progress(1.0, 1200.0));
        assert!(!usable_progress(1300.0, 1200.0));
        assert!(!usable_progress(f64::NAN, 1200.0));
    }

    #[test]
    fn watched_markers_cover_local_progress_and_the_site_record() {
        // 本机进度（刚看完第 1 集，第 3 集看到一半）加上记录指向的第 4 集。
        assert_eq!(watched_markers(vec![0, 2], Some((4, 90.0))), vec![0, 2, 3]);
        // 记录里的播放时间太短：不算已看。
        assert_eq!(watched_markers(Vec::new(), Some((1, 0.5))), Vec::<usize>::new());
        // 没有记录：只看本机进度，且不重复。
        assert_eq!(watched_markers(vec![1, 1], None), vec![1]);
    }

    #[test]
    fn episode_progress_is_scoped_to_one_source_and_title() {
        // 已看标记按 source+id 存：同一部片换源后各算各的，不会把 A 源的第 5 集
        // 标成 B 源的第 5 集。
        let first = detail::Info { source: "a".to_owned(), id: "1".to_owned(),
            title: "片名".to_owned(), ..detail::Info::default() };
        let second = detail::Info { source: "b".to_owned(), ..first.clone() };
        assert_eq!(progress_key(&first, 4), "ep_progress:a+1:4");
        assert_eq!(progress_key(&second, 4), "ep_progress:b+1:4");
        assert_ne!(progress_key(&first, 4), progress_key(&second, 4));
    }

    // ---- 播放中断提示只在「当前会话真的在播」时撤 --------------------------
    // 用户看到的：横屏第 19 集播到 28:05，画面正常、按钮是「暂停」，正中却
    // 还挂着「播放中断：media error 1 (-1004)，没有其他包含本集的可用片源」。
    // 下面这些时序把「谁写提示/谁能撤」的判据固定下来，不依赖真机。

    const MEDIA_ERROR: &str = "播放中断：media error 1 (-1004)";

    /// 一条已播起来的会话：连续三个采样点，每个推进 0.25 秒（平台 250ms 上报）。
    fn playing(recovery: &mut PlaybackRecovery, generation: u64, from: f64, wall: f64) -> Option<String> {
        assert_eq!(recovery.observe(generation, from, wall, false), None, "第一个采样点只立锚点");
        assert_eq!(recovery.observe(generation, from + 0.25, wall + 0.25, false), None, "一次推进还不够");
        recovery.observe(generation, from + 0.5, wall + 0.5, false)
    }

    #[test]
    fn a_same_source_retry_that_really_plays_retires_the_media_error() {
        let mut recovery = PlaybackRecovery::default();
        assert!(recovery.failed(0, MEDIA_ERROR.to_owned()));
        assert_eq!(recovery.failure_text(), Some(MEDIA_ERROR.to_owned()));
        // 「重试播放」= 同一路 URL 上新的一代播放器（`restart_attempt` 加一），
        // 从暂停的那一秒接着播。
        let retired = playing(&mut recovery, 1, 1685.0, 100.0);
        assert_eq!(retired, Some(MEDIA_ERROR.to_owned()));
        assert_eq!(recovery.failure_text(), None, "同一段提示只撤一次");
        // 新的一次失败要重新上报，不会被上一条的「已恢复」吃掉。
        assert!(recovery.failed(1, "播放中断：media error 1 (-1004)".to_owned()));
        assert_eq!(recovery.failure_text(), Some(MEDIA_ERROR.to_owned()));
    }

    #[test]
    fn a_source_switch_clears_the_banner_only_once_its_own_session_plays() {
        // 手动换源：selection 一变就断旧会话，提示先挂在屏幕上。
        let mut recovery = PlaybackRecovery::default();
        assert!(recovery.failed(0, MEDIA_ERROR.to_owned()));
        // 新源刚挂上去：第一条进度采样不是证据（准备就绪/首帧不算）。
        assert_eq!(recovery.observe(1, 0.0, 200.0, false), None);
        assert_eq!(recovery.failure_text(), Some(MEDIA_ERROR.to_owned()));
        // 真播起来才撤。
        let retired = playing(&mut recovery, 1, 0.0, 201.0);
        assert_eq!(retired, Some(MEDIA_ERROR.to_owned()));

        // 自动换源同样只认新会话自己的进度。
        let mut automatic = PlaybackRecovery::default();
        assert!(automatic.failed(0, MEDIA_ERROR.to_owned()));
        assert_eq!(automatic.observe(1, 1685.0, 300.0, false), None);
        assert_eq!(automatic.failure_text(), Some(MEDIA_ERROR.to_owned()));
        assert_eq!(playing(&mut automatic, 1, 1685.0, 301.0), Some(MEDIA_ERROR.to_owned()));
    }

    #[test]
    fn a_late_error_from_an_old_session_never_reinstates_the_banner() {
        let mut recovery = PlaybackRecovery::default();
        assert!(recovery.failed(0, MEDIA_ERROR.to_owned()));
        // 新会话已经在播，提示被撤。
        assert_eq!(playing(&mut recovery, 1, 10.0, 300.0), Some(MEDIA_ERROR.to_owned()));
        // 旧会话迟到的 media error（回调里带的是旧代次）：不置错。
        assert!(!recovery.failed(0, MEDIA_ERROR.to_owned()));
        assert_eq!(recovery.failure_text(), None);

        // 新会话刚开始（还没攒够证据）时到达也一样。
        let mut early = PlaybackRecovery::default();
        assert!(early.failed(0, MEDIA_ERROR.to_owned()));
        assert_eq!(early.observe(1, 30.0, 400.0, false), None);
        assert!(!early.failed(0, MEDIA_ERROR.to_owned()));
        assert_eq!(early.failure_text(), Some(MEDIA_ERROR.to_owned()),
            "旧代次的回调不推翻屏幕上那条（它属于代次 0）");
    }

    #[test]
    fn a_session_that_stays_broken_keeps_the_terminal_banner() {
        // 没有其他包含本集的可用片源：终态文案必须留着，不能为了消音而藏。
        let terminal = "播放中断：media error 1 (-1004)（没有其他包含本集的可用片源）";
        let mut recovery = PlaybackRecovery::default();
        assert!(recovery.failed(3, terminal.to_owned()));
        // 死掉的播放器反复报 0 / 停在原地 / 倒退：都不是在播。
        assert_eq!(recovery.observe(3, 0.0, 400.0, false), None);
        assert_eq!(recovery.observe(3, 0.0, 400.25, false), None);
        assert_eq!(recovery.observe(3, 0.0, 400.5, false), None);
        assert_eq!(recovery.observe(3, 1.0, 401.0, false), None);
        assert_eq!(recovery.observe(3, 0.5, 401.25, false), None);
        assert_eq!(recovery.failure_text(), Some(terminal.to_owned()));
    }

    #[test]
    fn a_paused_session_never_counts_as_recovery() {
        let mut recovery = PlaybackRecovery::default();
        assert!(recovery.failed(0, MEDIA_ERROR.to_owned()));
        // 暂停：进度不推进，暂停/参数切换都不算恢复证据。
        for (position, wall) in [(28.0, 500.0), (28.0, 500.25), (28.0, 501.0)] {
            assert_eq!(recovery.observe(1, position, wall, true), None);
        }
        // 暂停中拖了进度条（位置跳了）：仍然不是证据。
        assert_eq!(recovery.observe(1, 100.0, 502.0, true), None);
        assert_eq!(recovery.failure_text(), Some(MEDIA_ERROR.to_owned()));
        // 继续播放并且真的推进，才撤。
        assert_eq!(playing(&mut recovery, 1, 100.0, 503.0), Some(MEDIA_ERROR.to_owned()));
    }

    #[test]
    fn a_seek_that_does_not_play_on_is_not_recovery() {
        let mut recovery = PlaybackRecovery::default();
        assert!(recovery.failed(0, MEDIA_ERROR.to_owned()));
        assert_eq!(recovery.observe(1, 28.0, 600.0, false), None);
        // 单次 seek 返回成功：一条 90 秒的跳变，间隔不合理，不算在播。
        assert_eq!(recovery.observe(1, 118.0, 600.25, false), None);
        // 跳过去以后卡住（同一位置重复上报）。
        assert_eq!(recovery.observe(1, 118.0, 600.5, false), None);
        assert_eq!(recovery.observe(1, 118.0, 601.0, false), None);
        assert_eq!(recovery.failure_text(), Some(MEDIA_ERROR.to_owned()));
    }

    #[test]
    fn playable_and_buffer_events_alone_never_clear_the_banner() {
        // `on_load`（准备就绪）与 `on_buffer`（缓冲切换）根本不会给这块状态
        // 喂事件：这里用「新会话的第一个进度采样」代表那种「已经就绪」的时刻。
        let mut recovery = PlaybackRecovery::default();
        assert!(recovery.failed(0, MEDIA_ERROR.to_owned()));
        assert_eq!(recovery.observe(1, 900.0, 700.0, false), None);
        assert_eq!(recovery.failure_text(), Some(MEDIA_ERROR.to_owned()));
    }

    #[test]
    fn advances_are_counted_within_one_session_only() {
        let mut recovery = PlaybackRecovery::default();
        assert_eq!(recovery.observe(0, 10.0, 100.0, false), None);
        assert_eq!(recovery.observe(0, 10.25, 100.25, false), None); // 代次 0 的第一次推进
        // 换会话：从这一条重新数，不把两条会话的进度接成「在播」。
        assert_eq!(recovery.observe(1, 10.5, 100.5, false), None);
        assert!(!recovery.playing(1));
        assert_eq!(recovery.observe(1, 10.75, 100.75, false), None);
        assert!(!recovery.playing(1), "换会话后要重新攒够连续推进");
        // 旧代次迟到的进度采样也不参与计数（不推进也不打断）。
        assert_eq!(recovery.observe(0, 99.0, 101.0, false), None);
        assert!(!recovery.playing(1));
        assert_eq!(recovery.observe(1, 11.0, 101.25, false), None);
        assert!(recovery.playing(1));
    }

    // ---- 缓冲提示会过期、已缓冲范围不能猜 ----------------------------------

    #[test]
    fn buffering_that_really_resumes_stops_saying_so() {
        // 用户看到的：弱网卡了一下，开始等数据；数据到了画面继续，但
        // 「正在缓冲…」一直盖在画面上（`BUFFERING_END` 没到）。
        let mut stall = BufferStall::default();
        stall.start(0);
        assert!(stall.mark(0, true, 30.0), "开始等数据，提示挂着");
        // 卡住时时钟不推进：提示该挂着。
        assert!(!stall.observe(0, 30.0));
        assert!(!stall.observe(0, 30.25));
        // 时钟越过了卡住点 `STALL_RESUME_STEP` 秒：这一轮等完了，提示撤掉。
        assert!(!stall.observe(0, 30.5), "四个采样点之前不算");
        assert!(stall.observe(0, 31.0), "真的能往前走，就不是在缓冲");
        // 同一条会话里不会再撤第二次，免得反复刷界面。
        assert!(!stall.observe(0, 32.0));
        // 正常到达的结束事件也清一块已经判过的状态。
        assert!(!stall.mark(0, false, 32.0));
    }

    #[test]
    fn a_buffer_event_of_an_old_session_cannot_mask_the_new_one() {
        // 切集/换源：新会话开始清空旧缓冲提示。
        let mut stall = BufferStall::default();
        stall.start(0);
        assert!(stall.mark(0, true, 100.0));
        stall.start(1);
        assert!(!stall.mark(1, false, 0.0));
        // 旧代次迟到的「开始等数据」不能把新会话拖进缓冲提示。
        assert!(!stall.mark(0, true, 500.0));
        // 旧代次迟到的进度也不能凑成新会话的「已经继续」。
        assert!(stall.mark(1, true, 2.0));
        assert!(!stall.observe(0, 900.0));
        assert!(stall.observe(1, 3.0));
    }

    #[test]
    fn a_seek_retires_the_point_the_clock_was_waiting_at() {
        let mut stall = BufferStall::default();
        stall.start(0);
        assert!(stall.mark(0, true, 10.0));
        // 拖到 120 秒：10 秒那个卡住点作废，不靠「位置差很大」去蒙。
        stall.seek();
        assert!(!stall.observe(0, 120.0), "定位不是「等数据结束」的证据");
        // 定位后的新一轮等数据照旧能立住、也能自己撤。
        assert!(stall.mark(0, true, 120.0));
        assert!(!stall.observe(0, 120.5));
        assert!(stall.observe(0, 121.0));
    }

    #[test]
    fn the_buffered_layer_is_only_drawn_from_a_reported_range() {
        // 平台没有可信用值：进度条不画缓冲层（不拿下载字节数、不拿播放进度猜）。
        assert_eq!(buffered_ratio(None, 100.0, 1200.0), None);
        assert_eq!(buffered_ratio(None, 0.0, 0.0), None);
        // 报了就用它，态度与播放进度分开。
        assert_eq!(buffered_ratio(Some(300.0), 100.0, 1200.0), Some(0.25));
        // 报告值落在播放位置后面：那一段已经放完了，画出来是假的。
        assert_eq!(buffered_ratio(Some(90.0), 100.0, 1200.0), None);
        assert_eq!(buffered_ratio(Some(100.0), 100.0, 1200.0), None);
        // 超过总长按总长截断，总长未知/怪值当未知。
        assert_eq!(buffered_ratio(Some(5000.0), 100.0, 1200.0), Some(1.0));
        assert_eq!(buffered_ratio(Some(300.0), 100.0, 0.0), None);
        assert_eq!(buffered_ratio(Some(f64::NAN), 100.0, 1200.0), None);
        assert_eq!(buffered_ratio(Some(300.0), f64::NAN, 1200.0), None);
        assert_eq!(buffered_ratio(Some(300.0), -5.0, 1200.0), Some(0.25));
    }

    // ---- 画质面板选中态、手选固定档跨源保持、投屏独立固定档 ------------------

    /// 主清单的一张档位表：`(标签, 分辨率高度)`，下标就是 `/qualities` 的顺序。
    fn rungs_of(pairs: &[(&str, u32)]) -> (Vec<String>, Vec<u32>) {
        (
            pairs.iter().map(|(label, _)| (*label).to_owned()).collect(),
            pairs.iter().map(|(_, height)| *height).collect(),
        )
    }

    #[test]
    fn the_auto_row_and_a_rung_row_never_light_up_together() {
        // 自动模式：代理升/降档会把当前下标改到别的档，但那不是用户的选择，
        // 所以任何下标下都只有「自动」行亮、固定档一行都不亮。
        for current in 0..3 {
            assert!(quality_auto_highlighted(true));
            assert!(!quality_rung_highlighted(true, current, 0));
            assert!(!quality_rung_highlighted(true, current, current));
        }
        // 手动模式：「自动」行不亮，只有当前那一档亮。
        assert!(!quality_auto_highlighted(false));
        assert!(quality_rung_highlighted(false, 2, 2));
        assert!(!quality_rung_highlighted(false, 2, 1));
        assert!(!quality_rung_highlighted(false, 2, 0));
        // 控件条文案与面板同一件事：手动时不声称自己在「自动」。
        assert_eq!(quality_bar_text(true), "自动");
        assert_eq!(quality_bar_text(false), "画质");
    }

    #[test]
    fn a_manual_pick_is_found_again_in_another_source() {
        // A 源：360p / 720p / 1080p，用户手选了 720p。
        let (labels, heights) = rungs_of(&[("360p", 360), ("720p", 720), ("1080p", 1080)]);
        let pick = quality_pick_at(&labels, &heights, 1);
        assert_eq!(pick, QualityPick { label: "720p".to_owned(), height: 720 });

        // B 源换了标签、也换了顺序，但档位大小一样：还是 720p 那一档。
        let (other_labels, other_heights) =
            rungs_of(&[("超清", 1080), ("标清", 360), ("高清", 720)]);
        assert_eq!(match_rung(&pick, &other_labels, &other_heights, 1), 2);

        // C 源标签全部一样但高度未知（主清单没写 RESOLUTION）：按标签找回。
        let (flat_labels, flat_heights) = rungs_of(&[("1080p", 0), ("720p", 0), ("360p", 0)]);
        assert_eq!(match_rung(&pick, &flat_labels, &flat_heights, 0), 1);
    }

    #[test]
    fn a_new_source_without_that_rung_takes_the_nearest_rung() {
        let pick = QualityPick { label: "720p".to_owned(), height: 720 };
        // 新源只有 360p / 1080p：720 到两边一样远，取更高的那一档（画质更好）。
        let (labels, heights) = rungs_of(&[("360p", 360), ("1080p", 1080)]);
        assert_eq!(match_rung(&pick, &labels, &heights, 0), 1);
        // 一边更近就取更近的，不看主清单顺序。
        let (labels, heights) = rungs_of(&[("1080p", 1080), ("480p", 480)]);
        assert_eq!(match_rung(&pick, &labels, &heights, 0), 1);
        let (labels, heights) = rungs_of(&[("1080p", 1080), ("2160p", 2160)]);
        assert_eq!(match_rung(&pick, &labels, &heights, 0), 0);
        // 手机偏好没记到高度（旧会话/主清单没写 RESOLUTION）、新源也没有高度：
        // 标签各不同，就用调用方给的兜底档，而不是随便取一个。
        let unknown = QualityPick { label: "高清".to_owned(), height: 0 };
        let (labels, heights) = rungs_of(&[("低", 0), ("中", 0)]);
        assert_eq!(match_rung(&unknown, &labels, &heights, 1), 1);
    }

    #[test]
    fn a_manual_pick_is_never_silently_switched_back_to_auto() {
        // 不管新源能不能对上，手选过就一直是手动，下标总在列表里。
        let pick = QualityPick { label: "720p".to_owned(), height: 720 };
        let lists = [
            rungs_of(&[("360p", 360), ("720p", 720)]),
            rungs_of(&[("1080p", 1080)]),
            rungs_of(&[("", 0)]),
            rungs_of(&[]),
        ];
        for (labels, heights) in lists {
            let (index, auto) = rung_after_listing(Some(&pick), &labels, &heights, 0);
            assert!(!auto, "手选过的固定档不得因为新源没同档就改成自动");
            assert!(labels.is_empty() || index < labels.len(), "下标必须落在新列表里");
        }
        // 没手选过才是自动，且用代理的默认档（新会话从低档起播）。
        let (labels, heights) = rungs_of(&[("1080p", 1080), ("360p", 360)]);
        assert_eq!(rung_after_listing(None, &labels, &heights, 1), (1, true));
        // 默认档超出列表（不应发生）时也要收在范围内。
        assert_eq!(rung_after_listing(None, &labels, &heights, 9), (1, true));
        // 首集刚打开、档位表还没到时仍是自动，下标 0。
        assert_eq!(rung_after_listing(None, &[], &[], 0), (0, true));
    }

    #[test]
    fn unknown_heights_never_become_the_nearest_rung() {
        // 手选有高度（720），而新源所有高度都未知（主清单没写 RESOLUTION）、标签
        // 也都不一样：未知高度的「距离」恒等于 720，不能把它当成最近档——那样一
        // 来手选的就变成了下标 0。必须落到调用方给的合法兜底档（代理默认档）。
        let pick = QualityPick { label: "720p".to_owned(), height: 720 };
        let (labels, heights) = rungs_of(&[("高清", 0), ("超清", 0), ("蓝光", 0)]);
        assert_eq!(match_rung(&pick, &labels, &heights, 2), 2, "全未知高度时用调用方兜底档，不是下标 0");
        assert_eq!(match_rung(&pick, &labels, &heights, 1), 1);
        assert_eq!(match_rung(&pick, &labels, &heights, 0), 0);
        // 兜底档越界（不应发生）时也收在列表里。
        assert_eq!(match_rung(&pick, &labels, &heights, 9), 2);
        // 已知/未知混在一起：未知档不参与「最近」。720 到未知的「距离」是 720
        // （假的），到 2160 是 1440（真的）——只该选 2160 那一档。
        let (labels, heights) = rungs_of(&[("未知", 0), ("2160p", 2160), ("未知二", 0)]);
        assert_eq!(match_rung(&pick, &labels, &heights, 0), 1);
        // 等距时取更高的那个已知档（360 与 1080 都差 360）。
        let (labels, heights) = rungs_of(&[("360p", 360), ("1080p", 1080), ("未知", 0)]);
        assert_eq!(match_rung(&pick, &labels, &heights, 2), 1);
    }

    #[test]
    fn a_single_rung_source_converges_to_the_only_rung_and_stays_fixed() {
        // 旧（多档）表：用户手选了下标 3。
        let (old_labels, old_heights) = rungs_of(
            &[("360p", 360), ("720p", 720), ("1080p", 1080), ("2160p", 2160)]);
        let pick = quality_pick_at(&old_labels, &old_heights, 3);
        // 新源只有一档：收到唯一下标 0，而且仍是手动（不是回自动）。
        let (labels, heights) = rungs_of(&[("1080p", 1080)]);
        assert_eq!(rung_after_listing(Some(&pick), &labels, &heights, 0), (0, false));
        // 单档源落地后档位表按既有行为不显示多档控件（清空），固定下标落在 0。
        assert_eq!(fixed_rung_index(3, 0), 0);
        assert_eq!(fixed_rung_index(3, 1), 0);
        // 没越界时原样。
        assert_eq!(fixed_rung_index(2, 4), 2);
        assert_eq!(fixed_rung_index(0, 0), 0);
        // 手选在单档源上仍是固定：URL 必须带固定的 q，不能落到自动（None）。
        let url = crate::proxy::playback_source(
            9, "https://cdn.example.com/m.m3u8", Some(fixed_rung_index(3, 0)));
        assert!(url.contains("&q=0"), "单档源也要带固定 q：{url}");
        assert!(!crate::proxy::playback_source(9, "https://cdn.example.com/m.m3u8", None).contains("q="));
    }

    #[test]
    fn the_cast_default_is_the_highest_rung_like_the_baseline() {
        // 基线（481bae5）`default_variant = max_by_key(height)`：最高可用档，
        // 同高度取主清单里靠后的一档。手机当前档位（自动模式的低档）不参与：
        // 投屏只读档位高度表，不读手机的下标。
        let (_, heights) = rungs_of(&[("360p", 360), ("1080p", 1080), ("720p", 720)]);
        assert_eq!(cast_rung_index(&heights), 1);
        let (_, heights) = rungs_of(&[("1080p 高码率", 1080), ("1080p", 1080)]);
        assert_eq!(highest_rung_index(&heights), 1, "同高度取靠后的一档，与基线一致");
        assert_eq!(cast_rung_index(&heights), 1);
        // 档位表没到（或单档源收敛后清空）时不 panic，用 0 档。
        assert_eq!(cast_rung_index(&[]), 0);
        // 投屏一律固定这一档（URL 带 q），单档源上也不会新建自动码率会话。
        let url = crate::proxy::playback_source(
            9, "https://cdn.example.com/m.m3u8", Some(cast_rung_index(&[])));
        assert!(url.contains("&q=0"), "投屏必须是固定档：{url}");
        let (_, heights) = rungs_of(&[("360p", 360), ("1080p", 1080)]);
        let url = crate::proxy::playback_source(
            9, "https://cdn.example.com/m.m3u8", Some(cast_rung_index(&heights)));
        assert!(url.contains("&q=1"), "投屏取最高可用档：{url}");
    }
}
