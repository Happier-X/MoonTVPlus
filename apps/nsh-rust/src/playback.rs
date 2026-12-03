//! Batch 5 playback UI: native Video, seeking, site play records and HLS qualities.
use super::*;
use detail::Selection;

/// What the page offers besides playing. The detail page owns both: it holds
/// the favorite state of the source being played, and the list of sources this
/// title is available from.
#[derive(Clone)]
pub struct Actions {
    pub favorite: Signal<bool>,
    pub favorite_busy: Signal<bool>,
    pub toggle_favorite: std::rc::Rc<dyn Fn()>,
    /// Leaves the page for the source list, as the web player's「换源」does.
    pub switch_source: std::rc::Rc<dyn Fn()>,
    /// Plays the same episode from another source after one fails; returns the
    /// new source's key and label, or why there is nowhere to go.
    pub fallback: std::rc::Rc<dyn Fn(usize, f64, f64) -> Result<(String, String), String>>,
}

pub fn page(port: Signal<u16>, server: Signal<String>, token: Signal<String>, danmaku_default: Signal<bool>, selection: Signal<Selection>, back: impl Fn() + Clone + 'static, actions: Actions, room: watch_room::Controller, offline: offline::Controller) -> impl IntoElement {
    let Actions { favorite, favorite_busy, toggle_favorite, switch_source, fallback } = actions;
    // Two faces, two owners: the error panel and the column below the picture.
    let switch_for_error = switch_source.clone();
    let switch_for_page = switch_source;
    let paused = signal(false);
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
    let landscape = signal(false);
    // The root's own size: portrait keeps the picture in a screen's shape and
    // leaves the rest for what is playing.
    let page_size = signal((0.0_f32, 0.0_f32));
    let initial = selection.get();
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
            && record.total_time.is_finite() && record.total_time > 0.0
            && record.play_time.is_finite() && record.play_time >= 0.0
    });
    let initial_total = carried.map(|record| record.total_time).unwrap_or(0.0);
    let initial_position = carried.map(|record| record.play_time.clamp(0.0, record.total_time)).unwrap_or(0.0);
    let position = signal(initial_position);
    let cast_starting = std::rc::Rc::new(std::cell::Cell::new(false));
    let duration = signal(initial_total);
    let loaded = signal(false);
    if !standalone_mode {
        let notify = room.clone();
        nsh_core::element::reactive::cleanup(move || notify.owner_left_player());
        effect({
            let selection = selection.clone();
            let position = position.clone();
            let paused = paused.clone();
            let rate = rate.clone();
            let loaded = loaded.clone();
            let previous = std::cell::RefCell::new(
                None::<(std::time::Instant, (String, String, usize), bool, f32, f64)>
            );
            move || {
                if !room.owns_room() || !loaded.get() { return; }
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
    let qualities = signal(Vec::<String>::new());
    let quality = signal(0_usize);
    let bar_width = signal(0.0_f32);
    let controls_height = signal(72.0_f32);
    let drag_start = signal(0.0_f32);
    let seek_target = signal(if initial_position > 0.0 { Some(initial_position) } else { None::<f64> });
    // Target remains pending until native progress confirms the seek.
    let seek_issued = signal(false);
    let manual_seek = signal(false);
    let restore_pending = signal(!standalone_mode && initial.resume.is_none());
    let restore_failed = signal(false);
    let seek_generation = signal(0_u64);
    let restart_attempt = signal(0_u64);
    let record_retry = signal(0_u64);
    let record_failed = signal(false);
    // Each target change owns a deadline; obsolete deadlines cannot fail a newer seek.
    effect({
        let target = seek_target.clone(); let error = error.clone();
        let current_instance = current_instance.clone();
        move || {
            let pending = target.get();
            let _attempt = restart_attempt.get();
            let generation = seek_generation.get_untracked() + 1;
            seek_generation.set(generation);
            if pending.is_none() { return; }
            let target = target.clone(); let error = error.clone();
            let valid = current_instance.clone();
            let task = spawn(async move {
                timer(PAGE_TIMEOUT).await;
                if valid() && seek_generation.get() == generation && target.get().is_some() {
                    // Give the seek up instead of holding it forever: a target
                    // that never confirms freezes the clock and the save path.
                    target.set(None);
                    restore_failed.set(true);
                    error.set("恢复播放位置超时，已从当前位置继续".to_owned());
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
    let resume_target = seek_target.clone();
    let resume_loaded = loaded.clone();
    let resume_instance = current_instance.clone();
    effect(move || {
        let retry = record_retry.get();
        let selected = resume_selection.get();
        // A carried record initializes state before Video mounts: no late GET
        // may overwrite the user's subsequent seek or newly saved position.
        if standalone_mode || selected.resume.is_some() { return; }
        restore_pending.set(true);
        record_failed.set(false);
        let key = format!("{}+{}", selected.info.source, selected.info.id);
        if key.is_empty() { return; }
        let server = resume_server.get();
        let token = resume_token.get();
        let resume_duration = resume_duration.clone();
        let resume_position = resume_position.clone();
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
            if !current_instance() || record_retry.get() != retry { return; }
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
                        if !manual_seek.get() && saved_index == resume_index && watched.is_finite() && watched > 0.0
                            && total.is_finite() && total > watched + 15.0 {
                            // Retain the last known total while the native player prepares.
                            resume_duration.set(total);
                            resume_position.set(watched);
                            resume_target.set(Some(watched));
                            if resume_loaded.get() { active_handle.get().seek(watched); seek_issued.set(true); }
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
        let task = spawn(async move {
            if let Ok(response) = fetch(HttpRequest::get(url)).await {
                if !valid() || quality_revision.get() != revision
                    || restart_attempt.get() != media_generation
                    || quality_port.get() != quality_request_port { return; }
                if response.status() == 200 {
                    if let Ok(json) = serde_json::from_str::<serde_json::Value>(&response.text()) {
                        if let Some(items) = json["variants"].as_array() {
                            let labels = items.iter().map(|item| item["label"].as_str().unwrap_or("Auto").to_owned()).collect::<Vec<_>>();
                            let default = json["default"].as_u64().unwrap_or(0) as usize;
                            if labels.len() > 1 {
                                selected_quality.set(default.min(labels.len() - 1));
                                state.set(labels);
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
        });
        std::mem::forget(task);
    });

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
    let last_saved = std::sync::Arc::new(std::sync::Mutex::new(0.0_f64));
    let save_progress = {
        let current_instance = current_instance.clone();
        let last_saved = last_saved.clone();
        let notice = save_notice.clone();
        let snapshot = last_save.clone();
        move |force: bool| {
        if !current_instance() { return; }
        let selected = save_selection.get();
        if selected.url.is_empty() || standalone(&selected) { return; }
        // Reading the old record and writing a new one are separate jobs, but
        // the read must finish first: until it does, the clock still shows the
        // start of the episode and would overwrite a real record with it. A
        // read that failed never blocks writes — that used to lose the whole
        // episode after one bad answer.
        if restore_pending.get() || !save_loaded.get() { return; }
        // A seek that is not confirmed yet means the user asked for that spot:
        // save where they are going, not where the picture still is.
        let position = save_target.get().unwrap_or_else(|| save_position.get());
        if position <= 0.5 { return; }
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
            snapshot.set(Some((selected.clone(), position, duration)));
            save_play_record(&save_server.get(), &save_token.get(), &selected, position, duration, notice.clone());
            // Per-episode local progress, as the web keeps before a switch.
            if !store_episode_progress(&selected.info, selected.index, position, duration) {
                if notice.get().is_empty() { notice.set("本机进度保存失败，可重试".to_owned()); }
            } else if notice.get() == "本机进度保存失败，可重试" {
                notice.set(String::new());
            }
        }
    };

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
    let switch_target = seek_target.clone();
    let switch_issued = seek_issued.clone();
    let switch_loaded = loaded.clone();
    let switch_pending = restore_pending.clone();
    let switch_failed = restore_failed.clone();
    let switch_error = error.clone();
    let switch_manual = manual_seek.clone();
    let switch_restart = restart_attempt.clone();
    let switch_paused = paused.clone();
    let switch_intro_done = intro_skipped.clone();
    let switch_outro_done = outro_skipped.clone();
    let switch_episode = move |target_index: usize| -> bool {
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
        // Keep the outgoing episode's record and local position first. A
        // failed local write must not block the switch, but it is kept for retry.
        switch_save(true);
        let outgoing_position = switch_position.get();
        let outgoing_duration = switch_duration.get();
        switch_snapshot.set(Some((selected.clone(), outgoing_position, outgoing_duration)));
        if !store_episode_progress(&info, selected.index, outgoing_position, outgoing_duration) {
            switch_notice.set("上一集本机进度未保存，可重试".to_owned());
        } else if switch_notice.get().starts_with("上一集") {
            switch_notice.set(String::new());
        }
        let local = load_episode_progress(&info, target_index);
        switch_position.set(local.map(|(position, _)| position).unwrap_or(0.0));
        switch_duration.set(local.map(|(_, duration)| duration).unwrap_or(0.0));
        switch_target.set(local.map(|(position, _)| position));
        switch_issued.set(false);
        switch_loaded.set(false);
        switch_pending.set(true);
        switch_failed.set(false);
        switch_manual.set(false);
        switch_error.set(String::new());
        switch_paused.set(false);
        switch_intro_done.set(false);
        switch_outro_done.set(false);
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
        move || {
            controls.set(true);
            let current = generation.get() + 1;
            generation.set(current);
            let controls = controls.clone();
            let generation = generation.clone();
            let paused = paused.clone();
            let panel = panel.clone();
            let task = spawn(async move {
                timer(Duration::from_secs(3)).await;
                // A newer touch owns the next deadline; a paused player and an
                // open panel keep the controls where the user put them.
                if generation.get() == current && !paused.get() && panel.get().is_empty() {
                    controls.set(false);
                }
            });
            std::mem::forget(task);
        }
    };
    let toggle_controls = {
        let controls = controls_visible.clone();
        let poke = poke.clone();
        let panel = panel.clone();
        move || {
            if panel.get() == "danmaku" {
                panel.set("");
                poke();
            } else if controls.get() {
                controls.set(false);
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
            move || {
                if panel.get() == "danmaku" {
                    panel.set("");
                    poke();
                } else if controls.get() {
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
                // The stage: the picture and its controls. Full screen takes
                // all of it; the mobile web player uses a 300-point stage.
                .child(view().relative().w_full().overflow_hidden()
                    .h({
                        let page = page_size.clone();
                        let landscape = landscape.clone();
                        move || {
                            if landscape.get() {
                                relative(1.0)
                            } else {
                                let (_, height) = page.get();
                                if height > 1.0 {
                                    relative((300.0 / height).min(1.0))
                                } else {
                                    relative(0.3)
                                }
                            }
                        }
                    })
                    .child(each(move || vec![video_restart.get()], |attempt: &u64| *attempt, {
            let save_progress = save_progress.clone(); let current_instance = current_instance.clone();
            move |attempt: ReadSignal<u64>, _| {
            let generation = attempt.get();
            let valid = { let identity = current_instance.clone(); move || identity() && restart_attempt.get() == generation };
            let ref_handle = nsh_core::element::element_ref();
            active_handle.set(ref_handle);
            loaded.set(false);
            seek_issued.set(false);
            {
                let valid = valid.clone();
                let loaded = loaded.clone();
                let error = error.clone();
                bg(async move {
                    timer(Duration::from_secs(20)).await;
                    if valid() && !loaded.get_untracked() && error.get_untracked().is_empty() {
                        error.set("播放线路响应超时".into());
                    }
                });
            }
            video(move || {
            let selected = make_source_selection.get();
            let attempt = generation;
            if is_direct_file(&selected) {
                return selected.url;
            }
            format!("{}&r={attempt}", proxy::playback_source(make_source_port.get(), &selected.url, video_quality.get()))
        }).flex_1().controls(false).paused(paused.clone()).rate(rate.clone())
            .volume(volume.clone())
            .element_ref(&ref_handle)
            .on_load({ let valid = valid.clone(); let seek_issued = seek_issued.clone(); let duration = duration.clone(); let loaded = loaded.clone(); let target = seek_target.clone(); let handle = ref_handle.clone();
                move |info: &nsh_core::element::VideoInfo| {
                    if !valid() { return; }
                    let total = info.duration as f64;
                    if total.is_finite() && total > 0.0 { duration.set(total); }
                    if error.get_untracked() == "播放线路响应超时" {
                        error.set(String::new());
                    }
                    loaded.set(true);
                    if let Some(seconds) = target.get() { handle.seek(seconds); seek_issued.set(true); }
                }
            })
            .on_progress({ let valid = valid.clone(); let target = seek_target.clone(); let issued = seek_issued.clone(); let position = position.clone(); let duration = duration.clone(); let save = save_progress.clone();
                let rate = rate.clone(); let probe = rate_probe.clone(); let failures = rate_failures.clone();
                let notice = notice.clone(); let paused = paused.clone();
                let intro = skip_intro.clone(); let outro = skip_outro.clone();
                let intro_done = intro_skipped.clone(); let outro_done = outro_skipped.clone();
                let handle = ref_handle.clone(); let flash = flash.clone();
                let danmaku = danmaku_progress.clone();
                let next_episode = video_next_episode.clone(); let selection = selection.clone();
                move |info: &nsh_core::element::VideoProgress| {
                    if !valid() { return; }
                    let total = info.duration as f64;
                    let current = info.current_time as f64;
                    // Native preparation/seek events may report an unknown total (0).
                    if total.is_finite() && total > 0.0 { duration.set(total); }
                    if let Some(expected) = target.get() {
                        if !issued.get() || !current.is_finite() || (current - expected).abs() > 2.0 { return; }
                        target.set(None);
                        issued.set(false);
                        restore_failed.set(false);
                        error.set(String::new());
                    }
                    if current.is_finite() && current >= 0.0 { position.set(current); }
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
                move || {
                    if !valid() { return; }
                    let ended_at = position.get();
                    let total = duration.get();
                    position.set(total);
                    save(true);
                    // As the web does, an "end" far from the real end is a
                    // broken timeline, not a reason to jump episodes; an
                    // unknown duration (0) is never trusted either.
                    if !(total.is_finite() && total > 0.0 && ended_at >= total - 1.5) { return; }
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
                let selection = selection.clone(); let position = position.clone();
                let duration = duration.clone(); let fallback = fallback.clone();
                move |message: &str| {
                    if !valid() { return; }
                    let text = if message.is_empty() { "播放失败".to_owned() } else { message.to_owned() };
                    // The web tries another source before telling anyone the
                    // picture will not play; so does this.
                    let selected = selection.get();
                    if standalone(&selected) {
                        error.set(text);
                        return;
                    }
                    match fallback(selected.index, position.get(), duration.get()) {
                        Ok((_, label)) => {
                            error.set(String::new());
                            notice.set(format!("{text}，正在改播「{label}」"));
                        }
                        Err(reason) => {
                            error.set(if reason.is_empty() { text } else { format!("{text}（{reason}）") });
                        }
                    }
                } })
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
            let save_top = save_progress.clone();
            let back_top = back.clone();
            let toggle_top = toggle_controls.clone();
            move || {
            // Each conditional below owns its captures (this closure is called
            // again on every build); the faces keep their own handles.
            let error_a = error.clone();
            let keep_a = keep_position.clone();
            let target_a = seek_target.clone();
            let paused_a = paused.clone();
            let restart_a = restart_attempt.clone();
            let record_failed_a = record_failed.clone();
            let switch_a = switch_for_error.clone();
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
            let switch_episode_d = switch_episode.clone();
            let panel_d = panel.clone();
            let hint_d = hint.clone();
            let dragging_d = dragging.clone();
            let qualities_e = qualities.clone();
            let quality_e = quality.clone();
            let keep_e = keep_position.clone();
            let target_e = seek_target.clone();
            let restart_e = video_restart.clone();
            let position_e = position.clone();
            let duration_e = duration.clone();
            let rate_e = rate.clone();
            let rate_probe_e = rate_probe.clone();
            let rate_failures_e = rate_failures.clone();
            let notice_e = notice.clone();
            let bar_poke = poke.clone();
            let pause_poke = poke.clone();
            let speed_poke = poke.clone();
            let settings_poke = poke.clone();
            let danmaku_settings = danmaku_toggle.clone();
            view().absolute().inset_0().flex_col().p_safe_area()
                .child(view().relative().flex_1().flex_col()
                // The top bar carries the way out and what is playing.
                .child(view().flex_row().items_center().gap_3().px_3().py_2()
                    .bg_linear(deg(180.0))
                    .gradient_from(rgba(0x000000E6))
                    .gradient_to(rgba(0x00000000))
                    .child(view().w(px(40.0)).h(px(40.0)).items_center().justify_center()
                        .on_press({
                            let save = save_top.clone();
                            let back = back_top.clone();
                            move || { save(true); back(); }
                        })
                        .child(image(super::ICON_BACK).w(px(24.0)).h(px(24.0)).tint_color(rgba(0xFFFFFFFF))))
                    .child(view().flex_1().flex_col()
                        .child(text({ let selection = selection.clone(); move || selection.get().info.title })
                            .text_size(px(15.0)).text_color(rgba(0xFFFFFFFF)))
                        .child(text({ let selection = selection.clone(); move || {
                            format!("第 {} 集", selection.get().index + 1)
                        }}).text_size(px(12.0)).text_color(rgba(0xFFFFFFA6))))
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
                // The picture itself: a tap shows and hides, and whatever a
                // gesture just changed is said here, centred, for a moment.
                .child(view().flex_1().flex_col().items_center().justify_center().gap_3()
                    .on_press({ let toggle = toggle_top.clone(); move || toggle() })
                    .child(when({ let hint = hint_d.clone(); move || !hint.get().is_empty() }, move || {
                        let hint = hint_d.clone();
                        view().px_4().py_2().rounded(px(20.0)).bg(rgba(0x000000B3))
                            .child(text({ let hint = hint.clone(); move || hint.get() }).text_color(rgba(0xFFFFFFFF)))
                    }))
                    .child(when({ let error = error_a.clone(); move || !error.get().is_empty() }, {
                      let back_top = back_top.clone();
                      move || {
                        let position = keep_a.clone(); let target = target_a.clone(); let paused = paused_a.clone();
                        view().flex_col().items_center().gap_2()
                            .child(text({ let error = error_a.clone(); move || error.get() }).text_color(rgba(0xFFFFFFCC)))
                            .child(view().flex_row().items_center().gap_2()
                              .child(view().px_4().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26))
                                .on_press({ let error = error_a.clone(); let restart = restart_a.clone();
                                    let position = position.clone(); let target = target.clone();
                                    let paused = paused.clone();
                                    move || {
                                        error.set(String::new());
                                        if record_failed_a.get() {
                                            record_retry_a.set(record_retry_a.get() + 1);
                                            return;
                                        }
                                        let now = target.get().unwrap_or(position.get());
                                        paused.set(false);
                                        restore_failed_a.set(false);
                                        loaded_a.set(false);
                                        issued_a.set(false);
                                        target.set(Some(now));
                                        restart.set(restart.get() + 1);
                                    }
                                }).child(text(move || if record_failed_a.get() { "重试读取" } else { "重试播放" }).text_color(rgba(0xFFFFFFFF))))
                                .child(view().px_4().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF1A))
                                    .on_press({
                                        let switch = switch_a.clone();
                                        let back = back_top.clone();
                                        move || if standalone_mode { back() } else { switch() }
                                    })
                                    .child(text(if standalone_mode { "返回" } else { "换源" }).text_color(rgba(0xFFFFFFFF)))))
                      }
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
                // The bar under the picture: how far along it is, then the
                // controls that change how it plays.
                .child(view().flex_col().gap_2().px_3().pb_2().pt_2()
                    .on_layout(move |bounds: &nsh_core::Bounds<nsh_core::Points>| {
                        let height = bounds.size.height.0;
                        if (controls_height.get_untracked() - height).abs() > 0.5 { controls_height.set(height); }
                    })
                    .bg_linear(deg(0.0))
                    .gradient_from(rgba(0x00000000))
                    .gradient_to(rgba(0x000000E6))
                    .child(when({ let dragging = dragging_d.clone(); move || dragging.get() }, move || {
                        let position = position_e.clone();
                        let duration = duration_e.clone();
                        text({ let position = position.clone(); let duration = duration.clone();
                            move || format!("{} / {}", time(position.get()), time(duration.get())) })
                            .text_color(rgba(0xFFFFFFFF))
                    }))
                    // 24 dp stays the touch area; the line itself is thin, as a
                    // player's is, and only the knob is visible.
                    .child(view().relative().h(px(24.0))
                        .child(view().absolute().inset_0().items_center()
                            .child(view().relative().w_full().h(px(4.0)).rounded(px(2.0)).bg(rgba(0xFFFFFF3D))
                                .on_layout(move |bounds: &nsh_core::Bounds<nsh_core::Points>| bar_width.set(bounds.size.width.0))
                                .child(view().absolute().left_0().top_0().h(px(4.0)).rounded(px(2.0)).bg(BRAND)
                                    .w(move || px(bar_width.get() * ratio(position.get(), duration.get()))))
                                .child(view().absolute().top(px(-4.0)).h(px(12.0)).w(px(12.0)).rounded(px(6.0)).bg(rgba(0xFFFFFFFF))
                                    .left(move || px((bar_width.get() * ratio(position.get(), duration.get()) - 6.0).max(0.0))))))
                        .on_press_down({ let drag_start = drag_start.clone(); let dragging = dragging_d.clone();
                            move |event: &nsh_core::PressEvent| {
                                drag_start.set(event.position.x.0);
                                dragging.set(true);
                            } })
                        .on_press({ let width = bar_width.clone(); let duration = duration.clone(); let position = position.clone(); let save = save_progress.clone();
                            let poke = bar_poke.clone(); let dragging = dragging_d.clone();
                            move |event: &nsh_core::PressEvent| {
                                dragging.set(false);
                                if !duration.get().is_finite() || duration.get() <= 0.0 { return; }
                                let seconds = (event.position.x.0 / width.get().max(1.0)).clamp(0.0, 1.0) as f64 * duration.get();
                                manual_seek.set(true); seek_target.set(Some(seconds)); seek_issued.set(true);
                                active_handle.get().seek(seconds); position.set(seconds); save(true);
                                poke();
                            }
                        })
                        .on_pan_end({ let width = bar_width.clone(); let duration = duration.clone(); let start = drag_start.clone(); let position = position.clone(); let save = save_progress.clone();
                            let dragging = dragging_d.clone();
                            move |event: &nsh_core::element::PanEvent| {
                                dragging.set(false);
                                if event.cancelled || !duration.get().is_finite() || duration.get() <= 0.0 { return; }
                                let x = start.get() + event.translation.x.0;
                                let seconds = (x / width.get().max(1.0)).clamp(0.0, 1.0) as f64 * duration.get();
                                manual_seek.set(true); seek_target.set(Some(seconds)); seek_issued.set(true);
                                active_handle.get().seek(seconds); position.set(seconds); save(true);
                            }
                        }))
                    .child(view().flex_row().items_center().gap_1()
                        .child(view().w(px(44.0)).h(px(44.0)).flex_shrink_0().items_center().justify_center()
                            .on_press({ let switch = switch_episode.clone(); let selection = selection.clone(); let poke = bar_poke.clone(); move || {
                                let selected = selection.get();
                                if selected.index > 0 { switch(selected.index - 1); }
                                poke();
                            }})
                            .child(image(super::ICON_PREV).w(px(24.0)).h(px(24.0)).tint_color(rgba(0xFFFFFFFF))))
                        .child(view().w(px(44.0)).h(px(44.0)).flex_shrink_0().items_center().justify_center()
                            .on_press({ let paused = paused.clone(); let save = save_progress.clone(); let poke = pause_poke.clone(); move || {
                                let next = !paused.get();
                                if next { save(true); }
                                paused.set(next);
                                poke();
                            }})
                            .child(when({ let paused = paused.clone(); move || paused.get() },
                                || image(super::ICON_PLAY).w(px(26.0)).h(px(26.0)).tint_color(rgba(0xFFFFFFFF))))
                            .child(when({ let paused = paused.clone(); move || !paused.get() },
                                || image(super::ICON_PAUSE).w(px(26.0)).h(px(26.0)).tint_color(rgba(0xFFFFFFFF)))))
                        .child(view().w(px(44.0)).h(px(44.0)).flex_shrink_0().items_center().justify_center()
                            .on_press({ let switch = switch_episode.clone(); let selection = selection.clone(); let poke = bar_poke.clone(); move || {
                                let selected = selection.get();
                                let next = selected.index + 1;
                                if next < selected.info.episodes.len() { switch(next); }
                                poke();
                            }})
                            .child(image(super::ICON_NEXT).w(px(24.0)).h(px(24.0)).tint_color(rgba(0xFFFFFFFF))))
                        .child(text({ let position = position.clone(); let duration = duration.clone();
                            move || format!("{} / {}", time(position.get()), time(duration.get())) })
                            .flex_1().min_w(px(0.0)).truncate().text_size(px(12.0)).text_color(rgba(0xFFFFFFB3)))
                        .child(view().w(px(44.0)).h(px(44.0)).flex_shrink_0().items_center().justify_center()
                            .on_press({ let landscape = landscape.clone(); let poke = bar_poke.clone(); move || {
                                landscape.set(!landscape.get());
                                poke();
                            }})
                            .child(when({ let landscape = landscape.clone(); move || landscape.get() },
                                || image(super::ICON_FULLSCREEN_EXIT).w(px(24.0)).h(px(24.0)).tint_color(rgba(0xFFFFFFFF))))
                            .child(when({ let landscape = landscape.clone(); move || !landscape.get() },
                                || image(super::ICON_FULLSCREEN).w(px(24.0)).h(px(24.0)).tint_color(rgba(0xFFFFFFFF))))))
                    .child(view().flex_row().items_center().justify_end().gap_1()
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
                            view().px_2().py_2()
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
                                    flash("快进 90 秒".to_owned());
                                    poke();
                                })
                                .child(text("+90s").text_size(px(12.0)).text_color(rgba(0xFFFFFFFF)))
                            }
                        }))
                        .child(view().px_2().py_2()
                            .on_press({ let panel = panel_d.clone(); let poke = speed_poke.clone(); move || {
                                let open = panel.get() == "speed";
                                panel.set(if open { "" } else { "speed" });
                                poke();
                            }})
                            .child(text({ let rates = rate_e.clone(); move || format!("{}x", rates.get()) })
                                .text_size(px(14.0)).text_color(rgba(0xFFFFFFFF))))
                        .child(view().px_2().py_2()
                            .on_press({ let panel = panel_d.clone(); let poke = bar_poke.clone(); move || {
                                let open = panel.get() == "quality";
                                panel.set(if open { "" } else { "quality" });
                                poke();
                            }})
                            .child(text({ let qualities = qualities_e.clone(); let current = quality_e.clone(); move || {
                                if qualities.get().get(current.get()).is_some() { "画质" } else { "自动" }
                            }}).text_size(px(14.0)).text_color(rgba(0xFFFFFFFF))))
                        .child(view().px_2().py_2()
                            .on_press({ let panel = panel_d.clone(); let poke = bar_poke.clone(); move || {
                                let open = panel.get() == "episodes";
                                panel.set(if open { "" } else { "episodes" });
                                poke();
                            }})
                            .child(text("选集").text_size(px(14.0)).text_color(rgba(0xFFFFFFFF))))))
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
                    scroll().absolute().top(px(48.0)).right(px(12.0)).bottom(move || px(controls_height.get()))
                        .child(view()
                        .flex_col().gap(px(2.0)).p_2().rounded(px(12.0)).bg(rgba(0x000000E6))
                        .child(each(
                            move || labels.get().into_iter().enumerate().collect::<Vec<_>>(),
                            |item: &(usize, String)| item.0,
                            move |item: ReadSignal<(usize, String)>, _| {
                                let current = current.clone(); let target = target.clone(); let restart = restart.clone();
                                let position = position.clone(); let panel = panel.clone();
                                let index = item.get().0;
                                view().px_4().py_2().rounded(px(8.0))
                                    .bg(move || if current.get() == index { BRAND } else { AdaptiveColor::from(rgba(0x00000000)) })
                                    .on_press(move || {
                                        panel.set("");
                                        if current.get() == index { return; }
                                        let now = position.get();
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
                    move || {
                    let selection = selection_d.clone();
                    let switch = switch_episode_d.clone();
                    let panel = panel_d.clone();
                    scroll().absolute().left(px(12.0)).right(px(12.0)).top(px(48.0)).bottom(move || px(controls_height.get()))
                        .child(view().w_full().flex_col()
                        .p_2().rounded(px(12.0)).bg(rgba(0x000000E6))
                        .child(view().w_full().grid().grid_cols(4u16).gap_2().child(each(
                            move || {
                                let info = selection.get().info;
                                (0..info.episodes.len()).map(|index| (index,
                                    info.episode_titles.get(index).filter(|title| !title.is_empty()).cloned()
                                        .unwrap_or_else(|| format!("第 {} 集", index + 1)))).collect::<Vec<_>>()
                            },
                            |item: &(usize, String)| item.0,
                            move |item: ReadSignal<(usize, String)>, _| {
                                let switch = switch.clone();
                                let selection = selection.clone();
                                let panel = panel.clone();
                                let index = item.get().0;
                                view().min_w(px(0.0)).min_h(px(44.0)).items_center().justify_center().rounded(px(8.0))
                                    .bg(move || if selection.get().index == index { BRAND } else { AdaptiveColor::from(rgba(0xFFFFFF26)) })
                                    .on_press(move || {
                                        panel.set("");
                                        if selection.get().index == index { return; }
                                        switch(index);
                                    })
                                    .child(text(move || item.get().1).text_color(rgba(0xFFFFFFFF)))
                            }
                        )))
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
                    let switch_out = switch_for_page.clone();
                    let offline = offline.clone();
                    let paused = paused.clone();
                    let position = position.clone();
                    let cast_starting = cast_starting.clone();
                    move || {
                        // A fresh one per build: each episode button takes it.
                        let switch = std::rc::Rc::new(switch_below.clone());
                        let shown = signal(false);
                        let info = selection.get().info;
                        let meta = [info.source_name.clone(), info.year.clone(), info.remarks.clone()]
                            .into_iter()
                            .filter(|part| !part.is_empty())
                            .collect::<Vec<_>>()
                            .join(" · ");
                        let title = if info.rating.is_empty() {
                            info.title.clone()
                        } else {
                            format!("{}  {}", info.title, info.rating)
                        };
                        scroll().w_full().flex_1().child(
                            view().w_full().flex_col().gap_2().px_4().pt_4().pb_safe_area_plus(px(16.0))
                                .child(text({ let selection = selection.clone(); move || format!("{}  ·  第 {} 集", title, selection.get().index + 1) }).text_size(px(18.0)).text_color(rgba(0xFFFFFFFF)))
                                .child(when({ let meta = meta.clone(); move || !meta.is_empty() }, move || {
                                    text(meta.clone()).text_size(px(12.0)).text_color(rgba(0xFFFFFF99))
                                }))
                                .child(view().flex_row().flex_wrap().items_center().gap_2()
                                    .child(view().px_3().py_2().rounded(px(8.0))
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
                                            move || if saved.get() { "已收藏" } else { "收藏" }.to_owned()
                                        }).text_size(px(13.0)).text_color(rgba(0xFFFFFFFF))))
                                    .child(view().px_3().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF1F))
                                        .on_press({ let switch = switch_out.clone(); move || switch() })
                                        .child(text("换源").text_size(px(13.0)).text_color(rgba(0xFFFFFFFF))))
                                    .child(view().px_3().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF1F)).on_press(move || shown.set(!shown.get_untracked())).child(text("投屏").text_size(px(13.0)).text_color(rgba(0xFFFFFFFF)))))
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
                                    when(move || shown.get(), move || {
                                        cast::panel(
                                            selection.clone(),
                                            position.clone(),
                                            paused.clone(),
                                            port.clone(),
                                            quality.clone(),
                                            server.clone(),
                                            cast_starting.clone(),
                                        )
                                    })
                                })
                                .child(text("选集").text_size(px(15.0)).text_color(rgba(0xFFFFFFE6)))
                                .child(view().grid().grid_cols(4u16).gap_2().child(each(
                                    {
                                        let selection = selection.clone();
                                        move || {
                                            let info = selection.get().info;
                                            (0..info.episodes.len())
                                                .map(|index| {
                                                    (index, info.episode_titles.get(index)
                                                        .filter(|title| !title.is_empty())
                                                        .cloned()
                                                        .unwrap_or_else(|| format!("第 {} 集", index + 1)))
                                                })
                                                .collect::<Vec<_>>()
                                        }
                                    },
                                    |item: &(usize, String)| item.0,
                                    move |item: ReadSignal<(usize, String)>, _| {
                                        let switch = switch.clone();
                                        let selection = selection.clone();
                                        let index = item.get().0;
                                        view().min_w(px(0.0)).min_h(px(44.0)).items_center().justify_center().rounded(px(8.0))
                                            .bg(move || if selection.get().index == index {
                                                BRAND
                                            } else {
                                                AdaptiveColor::from(rgba(0xFFFFFF1F))
                                            })
                                            .on_press(move || {
                                                if selection.get().index != index { switch(index); }
                                            })
                                            .child(text(move || item.get().1).text_size(px(13.0))
                                                .text_color(rgba(0xFFFFFFFF)))
                                    }
                                )))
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
    if !position.is_finite() || !duration.is_finite()
        || position <= 1.0 || duration <= 0.0 || position >= duration { return true; }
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
pub(crate) fn episode_progress(source: &str, id: &str, index: usize) -> Option<(f64, f64)> {
    if source.is_empty() || id.is_empty() { return None; }
    load_episode_progress(&detail::Info { source: source.to_owned(), id: id.to_owned(),
        ..Default::default() }, index)
}

fn load_episode_progress(info: &detail::Info, index: usize) -> Option<(f64, f64)> {
    if info.source.is_empty() || info.id.is_empty() { return None; }
    let text = Storage::get_item(&progress_key(info, index))?;
    let mut parts = text.split('|');
    let position = parts.next()?.parse::<f64>().ok()?;
    let duration = parts.next()?.parse::<f64>().ok()?;
    if !position.is_finite() || !duration.is_finite()
        || position <= 1.0 || duration <= 0.0 || position >= duration { return None; }
    Some((position, duration))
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

pub(super) fn is_direct_file(selected: &Selection) -> bool {
    proxy::direct_file(&selected.info.source, &selected.url)
}

fn standalone(selected: &Selection) -> bool {
    proxy::standalone_source(&selected.info.source)
}
