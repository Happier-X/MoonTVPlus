//! Batch 5 playback UI: native Video, seeking, site play records and HLS qualities.
use super::*;
use detail::Selection;

pub fn page(port: Signal<u16>, server: Signal<String>, token: Signal<String>, selection: Signal<Selection>, back: impl Fn() + Clone + 'static) -> impl IntoElement {
    let paused = signal(false);
    let initial = selection.get();
    let alive = std::sync::Arc::new(std::sync::atomic::AtomicBool::new(true));
    nsh_core::element::reactive::cleanup({
        let alive = alive.clone();
        move || alive.store(false, std::sync::atomic::Ordering::Release)
    });
    // The page identity is the source+id pair, not the episode: switching
    // episodes inside this page must not invalidate its own async work.
    let identity_key = format!("{}+{}", initial.info.source, initial.info.id);
    let current_instance = {
        let alive = alive.clone(); let selection = selection.clone();
        let server = server.clone(); let token = token.clone();
        let identity = identity_key.clone(); let site = server.get(); let session = token.get();
        move || alive.load(std::sync::atomic::Ordering::Acquire)
            && server.get() == site && token.get() == session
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
    let duration = signal(initial_total);
    let loaded = signal(false);
    let error = signal(String::new());
    let qualities = signal(Vec::<String>::new());
    let quality = signal(0_usize);
    let bar_width = signal(0.0_f32);
    let drag_start = signal(0.0_f32);
    let seek_target = signal(if initial_position > 0.0 { Some(initial_position) } else { None::<f64> });
    // Target remains pending until native progress confirms the seek.
    let seek_issued = signal(false);
    let manual_seek = signal(false);
    let restore_pending = signal(initial.resume.is_none());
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
                    restore_failed.set(true);
                    error.set("恢复播放位置超时，原记录已保留，请重试".to_owned());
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
        if selected.resume.is_some() { return; }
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
                    resume_error.set("读取续播记录失败或超时，原记录已保留；请返回后重试".to_owned());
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
        if selected.url.is_empty() { return; }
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
        if selected.url.is_empty() { return; }
        if restore_failed.get() || restore_pending.get() || save_target.get().is_some() || !save_loaded.get() || save_position.get() <= 0.5 { return; }
        let now = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH)
                .map(|value| value.as_secs_f64()).unwrap_or(0.0);
            let mut last = last_saved.lock().unwrap_or_else(|error| error.into_inner());
            if !force && now - *last < 5.0 { return; }
            *last = now;
            let position = save_position.get();
            let duration = save_duration.get();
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

    let rate = signal(1.0_f32);
    let rate_probe = signal(None::<(f64, f64, f32)>);
    let rate_failures = signal(0_u32);
    let show_episodes = signal(false);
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
        switch_selection.set(Selection { info, index: target_index, url, resume: None });
        // A new media generation invalidates the previous episode's callbacks.
        switch_restart.set(switch_restart.get() + 1);
        true
    };

    let keep_position = position.clone();
    let video_restart = restart_attempt.clone();
    let video_quality = quality.clone();
    let video_next_episode = switch_episode.clone();
    let make_source_port = port.clone();
    let make_source_selection = selection.clone();
    // The player is its own native window (full screen), not a region inside
    // the page: no top bar, no bottom navigation and no page padding can take
    // room from the picture.
    let controls_visible = signal(true);
    let hide_generation = signal(0_u64);
    let poke = {
        let controls = controls_visible.clone();
        let generation = hide_generation.clone();
        let paused = paused.clone();
        let episodes = show_episodes.clone();
        move || {
            controls.set(true);
            let current = generation.get() + 1;
            generation.set(current);
            let controls = controls.clone();
            let generation = generation.clone();
            let paused = paused.clone();
            let episodes = episodes.clone();
            let task = spawn(async move {
                timer(Duration::from_secs(3)).await;
                // A newer touch owns the next deadline; a paused player and an
                // open episode list keep the controls where the user put them.
                if generation.get() == current && !paused.get() && !episodes.get() {
                    controls.set(false);
                }
            });
            std::mem::forget(task);
        }
    };
    let toggle_controls = {
        let controls = controls_visible.clone();
        let poke = poke.clone();
        move || {
            if controls.get() { controls.set(false); } else { poke(); }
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
            move || {
                if controls.get() { controls.set(false); } else { save(true); back(); }
            }
        })
        .child(
            // The modal node is the window (the root of its own layout): the
            // picture fills all of it, and nothing here pads it.
            view().size_full().relative().bg(rgba(0x000000FF))
                .child(each(move || vec![video_restart.get()], |attempt: &u64| *attempt, {
            let save_progress = save_progress.clone(); let current_instance = current_instance.clone();
            move |attempt: ReadSignal<u64>, _| {
            let generation = attempt.get();
            let valid = { let identity = current_instance.clone(); move || identity() && restart_attempt.get() == generation };
            let ref_handle = nsh_core::element::element_ref();
            active_handle.set(ref_handle);
            loaded.set(false);
            seek_issued.set(false);
            video(move || {
            let selected = make_source_selection.get();
            let attempt = generation;
            format!("http://127.0.0.1:{}/a.m3u8?u={}&q={}&r={attempt}", make_source_port.get(), urlencoding::encode(&selected.url), video_quality.get())
        }).flex_1().controls(false).paused(paused.clone()).rate(rate.clone())
            .element_ref(&ref_handle)
            .on_load({ let valid = valid.clone(); let seek_issued = seek_issued.clone(); let duration = duration.clone(); let loaded = loaded.clone(); let target = seek_target.clone(); let handle = ref_handle.clone();
                move |info: &nsh_core::element::VideoInfo| {
                    if !valid() { return; }
                    let total = info.duration as f64;
                    if total.is_finite() && total > 0.0 { duration.set(total); }
                    loaded.set(true);
                    if let Some(seconds) = target.get() { handle.seek(seconds); seek_issued.set(true); }
                }
            })
            .on_progress({ let valid = valid.clone(); let target = seek_target.clone(); let issued = seek_issued.clone(); let position = position.clone(); let duration = duration.clone(); let save = save_progress.clone();
                let rate = rate.clone(); let probe = rate_probe.clone(); let failures = rate_failures.clone();
                let notice = notice.clone(); let paused = paused.clone();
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
            .on_error({ let valid = valid.clone(); let error = error.clone(); move |message: &str| { if valid() { error.set(if message.is_empty() { "播放失败".to_owned() } else { message.to_owned() }); } } })
            }
        }))
        // A tap on the picture shows the controls; a second tap puts them away.
        .child(view().absolute().inset_0().on_press({
            let toggle = toggle_controls.clone();
            move || toggle()
        }))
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
            let open_d = show_episodes.clone();
            let qualities_e = qualities.clone();
            let quality_e = quality.clone();
            let keep_e = keep_position.clone();
            let target_e = seek_target.clone();
            let restart_e = video_restart.clone();
            view().absolute().inset_0().flex_col().p_safe_area()
                .child(view().flex_row().items_center().gap_2().p_3()
                    .child(view().px_3().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26))
                        .on_press({
                            let save = save_top.clone();
                            let back = back_top.clone();
                            move || { save(true); back(); }
                        })
                        .child(text("返回").text_color(rgba(0xFFFFFFFF))))
                    .child(text({ let selection = selection.clone(); move || {
                        let item = selection.get();
                        format!("{} · {} · 第 {} 集", item.info.title, item.info.source_name, item.index + 1)
                    }}).flex_1().text_color(rgba(0xFFFFFFE6))))
                .child(view().flex_1().on_press({ let toggle = toggle_top.clone(); move || toggle() }))
                .child(
                    // A tall panel (an open episode list, both notices) scrolls
                    // instead of pushing its controls off a short landscape screen.
                    scroll().max_h(relative(0.75)).child(
                    view().flex_col().gap_3().m_3().p_3().rounded(px(14.0)).bg(rgba(0x000000B3))
        .child(view().relative().h(px(28.0))
            .child(view().absolute().inset_0().h(px(28.0)).rounded(px(4.0)).bg(rgba(0xFFFFFF3D))
                .on_layout(move |bounds: &nsh_core::Bounds<nsh_core::Points>| bar_width.set(bounds.size.width.0)))
            .child(view().absolute().left_0().top_0().h(px(28.0)).rounded(px(4.0)).bg(BRAND)
                .w(move || px(bar_width.get() * ratio(position.get(), duration.get()))))
            .child(view().absolute().top_0().h(px(28.0)).w(px(14.0)).rounded(px(4.0)).bg(rgba(0xFFFFFFFF))
                .left(move || px((bar_width.get() * ratio(position.get(), duration.get()) - 7.0).max(0.0))))
            .on_press_down({ let drag_start = drag_start.clone(); move |event: &nsh_core::PressEvent| drag_start.set(event.position.x.0) })
            .on_press({ let width = bar_width.clone(); let duration = duration.clone(); let position = position.clone(); let save = save_progress.clone();
                let poke = poke.clone();
                move |event: &nsh_core::PressEvent| {
                    if !duration.get().is_finite() || duration.get() <= 0.0 { return; }
                    let seconds = (event.position.x.0 / width.get().max(1.0)).clamp(0.0, 1.0) as f64 * duration.get();
                    manual_seek.set(true); seek_target.set(Some(seconds)); seek_issued.set(true);
                    active_handle.get().seek(seconds); position.set(seconds); save(true);
                    poke();
                }
            })
            .on_pan_end({ let width = bar_width.clone(); let duration = duration.clone(); let start = drag_start.clone(); let position = position.clone(); let save = save_progress.clone();
                move |event: &nsh_core::element::PanEvent| {
                    if event.cancelled || !duration.get().is_finite() || duration.get() <= 0.0 { return; }
                    let x = start.get() + event.translation.x.0;
                    let seconds = (x / width.get().max(1.0)).clamp(0.0, 1.0) as f64 * duration.get();
                    manual_seek.set(true); seek_target.set(Some(seconds)); seek_issued.set(true);
                    active_handle.get().seek(seconds); position.set(seconds); save(true);
                }
            }))
        .child(view().flex_row().flex_wrap().items_center().gap_3()
            .child(view().px_4().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26))
                .on_press({ let paused = paused.clone(); let save = save_progress.clone(); let poke = poke.clone(); move || {
                    let next = !paused.get();
                    if next { save(true); }
                    paused.set(next);
                    poke();
                }}).child(text(move || if paused.get() { "播放" } else { "暂停" }).text_color(rgba(0xFFFFFFFF))))
            .child(text({ let position = position.clone(); let duration = duration.clone(); move || format!("{} / {}", time(position.get()), time(duration.get())) })
                .text_color(rgba(0xFFFFFFCC)))
            .child(view().px_3().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26))
                .on_press({ let rates = rate.clone(); let probe = rate_probe.clone(); let failures = rate_failures.clone(); let notice = notice.clone(); let poke = poke.clone(); move || {
                    // Same cycle order as the web rate control.
                    const STEPS: [f32; 5] = [0.75, 1.0, 1.25, 1.5, 2.0];
                    let current = rates.get();
                    let next = STEPS.iter().position(|step| (step - current).abs() < 0.001)
                        .map(|index| STEPS[(index + 1) % STEPS.len()]).unwrap_or(1.0);
                    rates.set(next);
                    probe.set(None);
                    failures.set(0);
                    notice.set(String::new());
                    poke();
                }}).child(text({ let rates = rate.clone(); move || format!("{}x", rates.get()) }).text_color(rgba(0xFFFFFFFF)))))
        .child(view().flex_row().flex_wrap().items_center().gap_2()
            .child(view().px_3().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26))
                .on_press({ let switch = switch_episode.clone(); let selection = selection.clone(); let poke = poke.clone(); move || {
                    let index = selection.get().index;
                    if index > 0 { switch(index - 1); }
                    poke();
                }}).child(text("上一集").text_color(rgba(0xFFFFFFFF))))
            .child(text({ let selection = selection.clone(); move || {
                let selected = selection.get();
                format!("{} / {}", selected.index + 1, selected.info.episodes.len())
            }}).text_color(rgba(0xFFFFFFCC)))
            .child(view().px_3().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26))
                .on_press({ let switch = switch_episode.clone(); let selection = selection.clone(); let poke = poke.clone(); move || {
                    let selected = selection.get();
                    let next = selected.index + 1;
                    if next < selected.info.episodes.len() { switch(next); }
                    poke();
                }}).child(text("下一集").text_color(rgba(0xFFFFFFFF))))
            .child(view().px_3().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26))
                .on_press({ let open = show_episodes.clone(); move || open.set(!open.get()) })
                .child(text({ let open = show_episodes.clone(); move || if open.get() { "收起选集".to_owned() } else { "选集".to_owned() } }).text_color(rgba(0xFFFFFFFF)))))
        .child(when({ let error = error_a.clone(); move || !error.get().is_empty() }, move || {
            let position = keep_a.clone(); let target = target_a.clone(); let paused = paused_a.clone();
            view().gap_2().child(text({ let error = error_a.clone(); move || error.get() }).text_color(rgba(0xFFFFFFCC)))
                .child(view().px_3().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26))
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
                    }).child(text("重试").text_color(rgba(0xFFFFFFFF))))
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
            view().flex_row().flex_wrap().items_center().gap_2()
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
        }))
        .child(when({ let open = open_d.clone(); move || open.get() }, move || {
            let selection = selection_d.clone();
            let switch = switch_episode_d.clone();
            view().child(scroll().h(px(160.0)).child(view().flex_row().flex_wrap().gap_2().child(each(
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
                    let index = item.get().0;
                    view().px_3().py_2().rounded(px(8.0))
                        .bg(move || if selection.get().index == index { BRAND } else { AdaptiveColor::from(rgba(0xFFFFFF26)) })
                        .on_press(move || { switch(index); })
                        .child(text(move || item.get().1).text_color(rgba(0xFFFFFFFF)))
                }
            ))))
        }))
        .child(when({ let qualities = qualities_e.clone(); move || qualities.get().len() > 1 }, move || {
            let labels = qualities_e.clone(); let current = quality_e.clone(); let position = keep_e.clone();
            let target = target_e.clone(); let restart = restart_e.clone();
            view().flex_row().flex_wrap().gap_2().items_center()
                .child(text("清晰度").text_color(rgba(0xFFFFFFCC)))
                .child(each(
                    move || labels.get().into_iter().enumerate().collect::<Vec<_>>(),
                    |item: &(usize, String)| item.0,
                    move |item: ReadSignal<(usize, String)>, _| {
                        let current = current.clone(); let target = target.clone(); let restart = restart.clone();
                        let position = position.clone();
                        let index = item.get().0;
                        view().px_3().py_2().rounded(px(8.0)).bg(move || if current.get() == index { BRAND } else { AdaptiveColor::from(rgba(0xFFFFFF26)) })
                            .on_press(move || {
                                if current.get() == index { return; }
                                let now = position.get();
                                current.set(index);
                                target.set(Some(now));
                                restart.set(restart.get() + 1);
                            }).child(text(move || item.get().1).text_color(rgba(0xFFFFFFFF)))
                    })
                )
        }))
                    )
                )
            }
        }))
        )
}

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
