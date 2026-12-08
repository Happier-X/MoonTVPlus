use super::*;
use std::{
    io::Read,
    net::{IpAddr, UdpSocket},
    time::Instant,
};

const DISCOVERY: &str = "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: urn:schemas-upnp-org:device:MediaRenderer:1\r\n\r\n";

#[derive(Clone, PartialEq)]
struct Device {
    name: String,
    endpoint: String,
    service: String,
}

fn local_endpoint(raw: &str, peer: IpAddr) -> Option<url::Url> {
    let url = url::Url::parse(raw).ok()?;
    if url.scheme() != "http"
        || !url.username().is_empty()
        || url.password().is_some()
        || url.fragment().is_some()
    {
        return None;
    }
    let host = match url.host()? {
        url::Host::Ipv4(ip) => IpAddr::V4(ip),
        url::Host::Ipv6(ip) => IpAddr::V6(ip),
        _ => return None,
    };
    (host == peer).then_some(url)
}

fn xml_field<'a>(xml: &'a str, tag: &str) -> Option<&'a str> {
    let pattern = format!(r"(?is)<(?:[\w.-]+:)?{tag}\b[^>]*>(.*?)</(?:[\w.-]+:)?{tag}>");
    Some(
        regex::Regex::new(&pattern)
            .ok()?
            .captures(xml)?
            .get(1)?
            .as_str()
            .trim(),
    )
}

fn xml_escape(value: &str) -> String {
    value
        .replace('&', "&amp;")
        .replace('<', "&lt;")
        .replace('>', "&gt;")
        .replace('"', "&quot;")
        .replace('\'', "&apos;")
}

fn discover() -> Result<Vec<Device>, String> {
    let socket = UdpSocket::bind("0.0.0.0:0").map_err(|error| error.to_string())?;
    socket
        .set_read_timeout(Some(Duration::from_millis(150)))
        .map_err(|error| error.to_string())?;
    socket
        .send_to(DISCOVERY.as_bytes(), "239.255.255.250:1900")
        .map_err(|error| error.to_string())?;
    let until = Instant::now() + Duration::from_millis(1400);
    let mut locations = Vec::new();
    let mut buffer = [0; 4096];
    while Instant::now() < until && locations.len() < 8 {
        let Ok((len, peer)) = socket.recv_from(&mut buffer) else {
            continue;
        };
        let IpAddr::V4(ip) = peer.ip() else {
            continue;
        };
        if !ip.is_private() && !ip.is_link_local() {
            continue;
        }
        let Ok(response) = std::str::from_utf8(&buffer[..len]) else {
            continue;
        };
        let Some(raw) = response
            .lines()
            .filter_map(|line| line.split_once(':'))
            .find_map(|(key, value)| key.eq_ignore_ascii_case("location").then_some(value.trim()))
        else {
            continue;
        };
        let Some(url) = local_endpoint(raw, peer.ip()) else {
            continue;
        };
        if !locations.iter().any(|(known, _)| known == &url) {
            locations.push((url, peer.ip()));
        }
    }
    let agent = ureq::AgentBuilder::new()
        .redirects(0)
        .timeout(Duration::from_millis(750))
        .build();
    let service_blocks =
        regex::Regex::new(r"(?is)<(?:[\w.-]+:)?service\b[^>]*>.*?</(?:[\w.-]+:)?service>").unwrap();
    Ok(locations
        .into_iter()
        .filter_map(|(location, peer)| {
            let response = agent.get(location.as_str()).call().ok()?;
            let mut xml = String::new();
            response
                .into_reader()
                .take(128 * 1024)
                .read_to_string(&mut xml)
                .ok()?;
            let name = xml_field(&xml, "friendlyName").unwrap_or("DLNA 设备");
            let base = match xml_field(&xml, "URLBase") {
                Some(raw) => local_endpoint(raw, peer)?,
                None => location,
            };
            for service in service_blocks.find_iter(&xml) {
                let description = service.as_str();
                let Some(kind) = xml_field(description, "serviceType") else {
                    continue;
                };
                if !matches!(
                    kind,
                    "urn:schemas-upnp-org:service:AVTransport:1"
                        | "urn:schemas-upnp-org:service:AVTransport:2"
                ) {
                    continue;
                }
                let Some(endpoint) = xml_field(description, "controlURL")
                    .and_then(|raw| base.join(&raw.replace("&amp;", "&")).ok())
                    .and_then(|url| local_endpoint(url.as_str(), peer))
                else {
                    continue;
                };
                return Some(Device {
                    name: name.to_owned(),
                    endpoint: endpoint.to_string(),
                    service: kind.to_owned(),
                });
            }
            None
        })
        .collect())
}

fn transport_mime(url: &url::Url) -> &'static str {
    let path = url.path().to_ascii_lowercase();
    match path.rsplit('.').next().unwrap_or("") {
        "m3u8" => "application/vnd.apple.mpegurl",
        "mpd" => "application/dash+xml",
        "webm" => "video/webm",
        "mkv" => "video/x-matroska",
        "mov" => "video/quicktime",
        "flv" => "video/x-flv",
        "mp4" => "video/mp4",
        _ => "*",
    }
}

fn transport_arguments(url: &url::Url, title: &str, mime: &str) -> String {
    let uri = xml_escape(url.as_str());
    let title = xml_escape(title);
    let didl = format!(
        r#"<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"><item id="0" parentID="-1" restricted="1"><dc:title>{title}</dc:title><upnp:class>object.item.videoItem</upnp:class><res protocolInfo="http-get:*:{mime}:*">{uri}</res></item></DIDL-Lite>"#
    );
    format!(
        "<CurrentURI>{uri}</CurrentURI><CurrentURIMetaData>{}</CurrentURIMetaData>",
        xml_escape(&didl)
    )
}

fn fault_message(action: &str, status: u16, response: ureq::Response) -> String {
    let mut message = format!("{action} 失败，设备返回 HTTP {status}");
    let mut body = Vec::new();
    if response
        .into_reader()
        .take(16384)
        .read_to_end(&mut body)
        .is_err()
    {
        return message;
    }
    let body = String::from_utf8_lossy(&body);
    if let Some(fault) = xml_field(&body, "UPnPError") {
        if let Some(code) = xml_field(fault, "errorCode")
            .filter(|s| !s.is_empty() && s.len() <= 5 && s.bytes().all(|b| b.is_ascii_digit()))
        {
            message.push_str(&format!("，UPnP {code}"));
        }
        // Vendor text can echo the entire signed media URI or credentials.
        if let Some(description) = xml_field(fault, "errorDescription") {
            let known = [
                "Invalid Action",
                "Invalid Args",
                "Action Failed",
                "Transition not available",
                "No contents",
                "Read error",
                "Format not supported for playback",
                "Transport is locked",
                "Illegal MIME-Type",
                "Content busy",
                "Resource not found",
                "Play speed not supported",
                "Invalid InstanceID",
                "Illegal Seek Target",
                "Seek Mode Not Supported",
            ];
            if let Some(safe) = known
                .iter()
                .find(|safe| safe.eq_ignore_ascii_case(description))
            {
                message.push_str(&format!("（{safe}）"));
            } else {
                message.push_str("（设备自定义描述已隐藏）");
            }
        }
    }
    message
}

fn soap_response(device: &Device, action: &str, arguments: &str) -> Result<ureq::Response, String> {
    let service = &device.service;
    let xml = format!(
        r#"<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:{action} xmlns:u="{service}"><InstanceID>0</InstanceID>{arguments}</u:{action}></s:Body></s:Envelope>"#
    );
    ureq::AgentBuilder::new()
        .redirects(0)
        .timeout(Duration::from_secs(3))
        .build()
        .post(&device.endpoint)
        .set("Content-Type", "text/xml; charset=utf-8")
        .set("SOAPACTION", &format!("\"{service}#{action}\""))
        .send_string(&xml)
        .map_err(|error| match error {
            ureq::Error::Status(code, response) => fault_message(action, code, response),
            _ => format!("{action} 失败，无法连接投屏设备"),
        })
        .and_then(|response| {
            if (200..300).contains(&response.status()) {
                Ok(response)
            } else {
                Err(format!("{action} 失败，设备返回 HTTP {}", response.status()))
            }
        })
}

fn soap(device: &Device, action: &str, arguments: &str) -> Result<(), String> {
    soap_response(device, action, arguments).map(|_| ())
}

fn response_body(device: &Device, action: &str) -> Result<String, String> {
    let mut body = String::new();
    soap_response(device, action, "")?.into_reader().take(16384)
        .read_to_string(&mut body)
        .map_err(|_| format!("无法读取 {action} 响应"))?;
    Ok(body)
}

fn transport_state(device: &Device) -> Option<String> {
    let body = response_body(device, "GetTransportInfo").ok()?;
    let info = xml_field(&body, "GetTransportInfoResponse")?;
    if xml_field(info, "CurrentTransportStatus") == Some("ERROR_OCCURRED") {
        return Some("ERROR_OCCURRED".into());
    }
    xml_field(info, "CurrentTransportState").map(str::to_owned)
}

fn playback_feedback(device: &Device) -> (bool, &'static str) {
    match transport_state(device).as_deref() {
        Some("PLAYING") => (true, "电视报告正在播放"),
        Some("TRANSITIONING") => (false, "电视正在切换片源，尚未确认播放"),
        Some("STOPPED") => (false, "电视当前已停止，尚未确认播放"),
        Some("NO_MEDIA_PRESENT") => (false, "电视报告没有可播放的媒体"),
        Some("PAUSED_PLAYBACK") => (false, "电视当前已暂停"),
        Some("ERROR_OCCURRED") => (false, "电视报告播放出错"),
        _ => (false, "播放指令已接受，未能确认电视正在播放"),
    }
}

fn relative_seconds(value: &str) -> Option<f64> {
    let (hours, rest) = value.trim().split_once(':')?;
    let (minutes, seconds) = rest.split_once(':')?;
    let hours = hours.parse::<u64>().ok()?;
    let minutes = minutes.parse::<u64>().ok()?;
    let seconds = seconds.parse::<f64>().ok()?;
    (minutes < 60 && (0.0..60.0).contains(&seconds))
        .then_some(hours as f64 * 3600.0 + minutes as f64 * 60.0 + seconds)
}

fn resume_on_tv(
    device: &Device,
    seconds: u64,
    cancel: &std::sync::atomic::AtomicBool,
) -> (bool, String) {
    use std::sync::atomic::Ordering;

    if cancel.load(Ordering::Acquire) {
        return (false, "投屏已取消".into());
    }
    let mut playback = playback_feedback(device);
    if seconds == 0 {
        return (playback.0, playback.1.into());
    }
    // Play can return while the renderer is still opening the stream.
    for _ in 0..4 {
        if playback.0 || cancel.load(Ordering::Acquire) {
            break;
        }
        std::thread::sleep(Duration::from_millis(700));
        if cancel.load(Ordering::Acquire) {
            break;
        }
        playback = playback_feedback(device);
    }
    if cancel.load(Ordering::Acquire) {
        return (false, "投屏已取消".into());
    }
    if !playback.0 {
        return (false, format!("{}，未能续播到手机进度", playback.1));
    }

    let target = format!("{:02}:{:02}:{:02}", seconds / 3600, seconds / 60 % 60, seconds % 60);
    let arguments = format!("<Unit>REL_TIME</Unit><Target>{target}</Target>");
    if cancel.load(Ordering::Acquire) {
        return (true, "投屏已取消".into());
    }
    if let Err(error) = soap(device, "Seek", &arguments) {
        return (false, format!("电视正在播放，未能续播到 {target}。{error}"));
    }
    if cancel.load(Ordering::Acquire) {
        return (false, "投屏已取消".into());
    }

    let position = response_body(device, "GetPositionInfo").ok().and_then(|body| {
        let info = xml_field(&body, "GetPositionInfoResponse")?;
        relative_seconds(xml_field(info, "RelTime")?)
    });
    match position {
        Some(actual) if actual > 0.0 && (actual - seconds as f64).abs() <= 3.0 =>
            (true, format!("电视回报已续播到 {target} 附近")),
        Some(actual) => (false, format!("电视接受了跳转到 {target} 的指令，当前回报位置为 {actual:.0} 秒，续播尚未确认")),
        None => (false, format!("电视接受了跳转到 {target} 的指令，未能读取电视位置来确认续播")),
    }
}

fn work<T: Send + 'static>(
    job: impl FnOnce() -> Result<T, String> + Send + 'static,
    finish: impl FnOnce(Result<T, String>) + 'static,
) {
    let (send, receive) = std::sync::mpsc::sync_channel(1);
    let worker = std::thread::Builder::new()
        .name("dlna".into())
        .spawn(move || {
            let _ = send.send(job());
        });
    if worker.is_err() {
        finish(Err("无法启动投屏请求".into()));
        return;
    }
    bg(async move {
        loop {
            match receive.try_recv() {
                Ok(result) => {
                    finish(result);
                    break;
                }
                Err(std::sync::mpsc::TryRecvError::Empty) => {
                    timer(Duration::from_millis(100)).await
                }
                Err(std::sync::mpsc::TryRecvError::Disconnected) => {
                    finish(Err("投屏请求已断开".into()));
                    break;
                }
            }
        }
    });
}

fn shareable(raw: &str) -> Option<url::Url> {
    let url = url::Url::parse(raw).ok()?;
    if !matches!(url.scheme(), "http" | "https")
        || !url.has_host()
        || !url.username().is_empty()
        || url.password().is_some()
        || url.path().starts_with("/api/")
        || url
            .host_str()
            .is_some_and(|host| {
                let host = host.trim_end_matches('.');
                host == "localhost" || host.ends_with(".localhost")
            })
    {
        return None;
    }
    match url.host()? {
        url::Host::Ipv4(ip) if ip.is_loopback() || ip.is_unspecified() => None,
        url::Host::Ipv6(ip) if ip.is_loopback() || ip.is_unspecified()
            || ip.to_ipv4_mapped().is_some_and(|ip| ip.is_loopback() || ip.is_unspecified()) => None,
        _ => Some(url),
    }
}

pub fn panel(
    selection: Signal<detail::Selection>,
    position: Signal<f64>,
    save_phone: impl Fn() + Clone + 'static,
    pause_phone: impl Fn() + Clone + 'static,
    port: Signal<u16>,
    // 投屏自己的固定档位偏好（`None` = 按基线默认取最高可用档），与手机播放
    // 页的手选/自动互不影响；手机自动模式下的瞬时低档不会传过来。
    cast_quality: Signal<Option<playback::QualityPick>>,
    // 当前片源的档位标签与分辨率高度（与手机画质面板同一张表）。
    labels: Signal<Vec<String>>,
    heights: Signal<Vec<u32>>,
    site: Signal<String>,
    starting: std::rc::Rc<std::cell::Cell<bool>>,
) -> impl IntoElement {
    use std::sync::{Arc, atomic::{AtomicBool, Ordering}};
    let relay = std::rc::Rc::new(std::cell::RefCell::new(None::<cast_relay::Relay>));
    let devices = signal(Vec::<Device>::new());
    let current = signal(None::<Device>);
    let active = std::rc::Rc::new(std::cell::Cell::new(true));
    let busy = signal(false);
    let can_cancel = signal(false);
    let status = signal(String::new());
    let generation = signal(0u64);
    let pending = std::rc::Rc::new(std::cell::RefCell::new(None::<Arc<AtomicBool>>));
    let end_session = {
        let pending = pending.clone();
        let relay = relay.clone();
        let starting = starting.clone();
        move || {
            if let Some(cancel) = pending.borrow_mut().take() { cancel.store(true, Ordering::Release); }
            let stream = relay.borrow_mut().take();
            let device = current.get_untracked();
            current.set(None);
            // A command already in flight handles Stop in its stale completion.
            if let Some(device) = device.filter(|_| !starting.get()) {
                starting.set(true);
                let starting = starting.clone();
                work(move || {
                    let result = soap(&device, "Stop", "");
                    drop(stream);
                    result
                }, move |_| starting.set(false));
            }
        }
    };
    effect({
        let end_session = end_session.clone();
        move || {
            let _ = (selection.get(), port.get(), cast_quality.get(), labels.get(), heights.get(), site.get());
            generation.set(generation.get_untracked().wrapping_add(1));
            end_session();
            can_cancel.set(false);
            status.set(String::new());
            busy.set(false);
        }
    });
    nsh_core::element::reactive::cleanup({
        let active = active.clone();
        move || {
            active.set(false);
            end_session();
        }
    });
    let scan = {
        let active = active.clone();
        move || {
            if busy.get_untracked() {
                return;
            }
            busy.set(true);
            status.set("正在查找同一局域网里的 DLNA 设备…".into());
            let active = active.clone();
            let ticket = generation.get_untracked();
            work(discover, move |result| {
                if !active.get() || generation.get_untracked() != ticket {
                    return;
                }
                busy.set(false);
                match result {
                    Ok(list) => {
                        status.set(if list.is_empty() {
                            "未找到可用的 DLNA 设备".into()
                        } else {
                            String::new()
                        });
                        devices.set(list);
                    }
                    Err(error) => status.set(error),
                }
            });
        }
    };
    let cast = {
        let starting = starting.clone();
        let pending = pending.clone();
        let relay = relay.clone();
        let active = active.clone();
        move |device: Device| {
            if busy.get_untracked() || current.get_untracked().is_some() {
                return;
            }
            if starting.get() {
                status.set("正在结束上一次投屏，请稍后重试".into());
                return;
            }
            let selected = selection.get_untracked();
            let direct = playback::is_direct_file(&selected);
            let original = shareable(&selected.url);
            if direct && original.is_none() {
                status.set("当前片源地址不支持直接投屏，请选择电视可独立访问的 HTTP(S) 片源".into());
                return;
            };
            let seconds = position.get_untracked();
            save_phone();
            let pause_phone = pause_phone.clone();
            let seconds = if seconds.is_finite() { seconds as u64 } else { 0 };
            starting.set(true);
            busy.set(true);
            can_cancel.set(true);
            status.set("正在连接投屏设备…".into());
            let ticket = generation.get_untracked();
            let cancel = Arc::new(AtomicBool::new(false));
            pending.replace(Some(cancel.clone()));
            let completion_pending = pending.clone();
            let starting = starting.clone();
            let relay = relay.clone();
            let local_port = port.get_untracked();
            let site_url = site.get_untracked();
            let selected_pick = cast_quality.get_untracked();
            let selected_quality = playback::cast_rung_index(
                selected_pick.as_ref(), &labels.get_untracked(), &heights.get_untracked());
            let root = proxy::playback_source(local_port, &selected.url, Some(selected_quality));
            let requested_selection = selected.clone();
            let requested_site = site_url.clone();
            let mime = if direct { transport_mime(original.as_ref().unwrap()) } else { "application/vnd.apple.mpegurl" };
            let media_type = if mime == "*" { "未知" } else { mime };
            let path = if direct { "电视直连原地址" } else { "电视通过手机中继取流" };
            let target = device.clone();
            let active = active.clone();
            work(
                move || {
                    let stream = if direct { None } else {
                        let peer = url::Url::parse(&target.endpoint).ok().and_then(|url| url.host_str()?.parse().ok())
                            .ok_or_else(|| "无法确定接收端地址".to_owned())?;
                        Some(cast_relay::Relay::start(peer, local_port, root, &site_url, cancel.clone())
                            .map_err(|_| "无法开启本次投屏中继".to_owned())?)
                    };
                    let url = stream.as_ref().map(|r| &r.url).or(original.as_ref()).unwrap();
                    let arguments = transport_arguments(url, &selected.info.title, mime);
                    if cancel.load(Ordering::Acquire) { return Err("投屏已取消".into()); }
                    soap(&target, "SetAVTransportURI", &arguments)?;
                    let feedback = if cancel.load(Ordering::Acquire) {
                        (false, "投屏已取消".into())
                    } else {
                        match soap(&target, "Play", "<Speed>1</Speed>") {
                            Ok(()) => resume_on_tv(&target, seconds, &cancel),
                            Err(error) => (false, error),
                        }
                    };
                    Ok((feedback, stream))
                },
                move |result| {
                    let current_pick = cast_quality.get_untracked();
                    let current_rung = playback::cast_rung_index(
                        current_pick.as_ref(), &labels.get_untracked(), &heights.get_untracked());
                    let stale = !active.get() || generation.get_untracked() != ticket
                        || selection.get_untracked() != requested_selection
                        || port.get_untracked() != local_port
                        || current_rung != selected_quality
                        || site.get_untracked() != requested_site;
                    if stale || !can_cancel.get_untracked() {
                        // Keep new starts blocked until the old session's Stop completes.
                        let finish = move |stop: Result<bool, String>| {
                            starting.set(false);
                            if !stale && active.get() && generation.get_untracked() == ticket {
                                completion_pending.borrow_mut().take();
                                busy.set(false);
                                can_cancel.set(false);
                                status.set(match stop {
                                    Ok(true) => "已取消投屏".into(),
                                    Ok(false) => "已取消续播，电视接受了停止指令，尚未确认已停止".into(),
                                    Err(error) => format!("已取消续播，未能确认电视已停止。{error}"),
                                });
                            }
                        };
                        if let Ok((_, stream)) = result {
                            work(move || {
                                soap(&device, "Stop", "")?;
                                drop(stream);
                                Ok(matches!(transport_state(&device).as_deref(), Some("STOPPED" | "NO_MEDIA_PRESENT")))
                            }, finish);
                        } else {
                            finish(Ok(true));
                        }
                        return;
                    }
                    starting.set(false);
                    completion_pending.borrow_mut().take();
                    can_cancel.set(false);
                    busy.set(false);
                    match result {
                        Ok(((playing, feedback), stream)) => {
                            relay.replace(stream);
                            let phone = if playing {
                                pause_phone();
                                "手机已暂停"
                            } else {
                                "手机保留播放位置"
                            };
                            status.set(format!("{}：{feedback}。{phone}。{path}，声明类型：{media_type}", device.name));
                            current.set(Some(device));
                        }
                        Err(error) => status.set(error),
                    }
                },
            );
        }
    };
    let cancel_start = move || {
        if let Some(cancel) = pending.borrow().as_ref() {
            cancel.store(true, Ordering::Release);
            can_cancel.set(false);
            status.set("正在取消投屏…".into());
        }
    };
    let remote = move |action: &'static str, arguments: &'static str| {
        if busy.get_untracked() {
            return;
        }
        let Some(device) = current.get_untracked() else {
            return;
        };
        if starting.get() { return; }
        let ticket = generation.get_untracked();
        starting.set(true);
        busy.set(true);
        let active = active.clone();
        let starting = starting.clone();
        let relay = relay.clone();
        let target = device.clone();
        work(
            move || {
                soap(&target, action, arguments)?;
                Ok(transport_state(&target))
            },
            move |result| {
                let state = result.as_ref().ok().and_then(|state| state.as_deref());
                let stopped = matches!(state, Some("STOPPED" | "NO_MEDIA_PRESENT"));
                if !active.get() || generation.get_untracked() != ticket {
                    if action == "Stop" && stopped {
                        starting.set(false);
                    } else {
                        work(move || soap(&device, "Stop", ""), move |_| starting.set(false));
                    }
                    return;
                }
                starting.set(false);
                busy.set(false);
                let feedback = match result {
                    Err(error) => error,
                    Ok(_) if action == "Stop" && stopped => {
                        relay.borrow_mut().take();
                        current.set(None);
                        "电视报告已停止投屏".into()
                    }
                    Ok(_) if action == "Pause" && state == Some("PAUSED_PLAYBACK") =>
                        "电视报告已暂停".into(),
                    Ok(_) if action == "Play" && state == Some("PLAYING") =>
                        "电视报告正在播放".into(),
                    Ok(_) if state == Some("ERROR_OCCURRED") =>
                        format!("电视接受了 {action} 指令，随后报告播放出错"),
                    Ok(_) => format!("电视接受了 {action} 指令，{}",
                        state.map_or_else(|| "未能读取播放状态".into(), |state| format!("当前回报状态为 {state}"))),
                };
                status.set(feedback);
            },
        );
    };
    view()
        .gap_2()
        .p_2()
        .rounded(px(12.0)).bg(rgba(0xFFFFFF14))
        .child(view().flex_row().items_center().gap_2()
            .child(text("选择投屏设备").flex_1().text_color(rgba(0xFFFFFFFF)))
            .child(view().px_3().py_2().rounded(px(8.0)).bg(rgba(0xFFFFFF26)).on_press(scan)
                .child(text("查找设备").text_color(rgba(0xFFFFFFFF)))))
        // 投屏自己的画质：默认基线最高可用档，也可以固定一档；它与手机播放
        // 页的档位分开记，手机自动模式当前用什么档不影响这里。
        .child(when(move || !labels.get().is_empty(), move || {
            let chips = labels;
            let rungs = heights;
            let pick = cast_quality;
            view().flex_col().gap(px(2.0))
                .child(text("投屏画质（默认最高可用档）")
                    .text_size(px(12.0)).text_color(rgba(0xFFFFFFA6)))
                .child(view().flex_row().flex_wrap().gap_2()
                    .child({
                        let pick = pick.clone();
                        view().px_3().py_2().rounded(px(8.0))
                            .bg(move || if playback::cast_default_highlighted(pick.get().as_ref()) {
                                BRAND
                            } else { AdaptiveColor::from(rgba(0x00000000)) })
                            .on_press(move || pick.set(None))
                            .child(text("最高").text_color(rgba(0xFFFFFFFF)))
                    })
                    .child(each(
                        move || chips.get().into_iter().enumerate().collect::<Vec<_>>(),
                        |item: &(usize, String)| item.0,
                        move |item: ReadSignal<(usize, String)>, _| {
                            let chips = chips.clone();
                            let rungs = rungs.clone();
                            let pick = pick.clone();
                            let index = item.get().0;
                            view().px_3().py_2().rounded(px(8.0))
                                .bg(move || {
                                    let preference = pick.get();
                                    let selected = playback::cast_rung_index(
                                        preference.as_ref(), &chips.get(), &rungs.get());
                                    if playback::cast_rung_highlighted(preference.as_ref(), selected, index) {
                                        BRAND
                                    } else { AdaptiveColor::from(rgba(0x00000000)) }
                                })
                                .on_press(move || {
                                    pick.set(Some(playback::quality_pick_at(
                                        &chips.get(), &rungs.get(), index)));
                                })
                                .child(text(move || item.get().1).text_color(rgba(0xFFFFFFFF)))
                        }
                    )))
        }))
        .child(when(move || !status.get().is_empty(), move ||
            text(move || status.get()).text_size(px(13.0)).text_color(rgba(0xFFFFFFCC))))
        .child(when(move || can_cancel.get(), move || plain_button("取消投屏", 1.0, cancel_start.clone())))
        .child(when(move || !devices.get().is_empty(), move || {
            let cast = cast.clone();
            scroll().max_h(px(102.0)).child(view().child(each(
            move || devices.get(),
            |device: &Device| device.endpoint.clone(),
            move |device: ReadSignal<Device>, _| {
                let cast = cast.clone();
                view()
                    .p_2()
                    .on_press(move || cast(device.get_untracked()))
                    .child(text(move || device.get().name).text_color(rgba(0xFFFFFFFF)))
            },
        )))
        }))
        .child(when(
            move || current.get().is_some(),
            move || {
                let play = remote.clone();
                let pause = remote.clone();
                let stop = remote.clone();
                view()
                    .flex_row()
                    .gap_2()
                    .child(plain_button("继续", 1.0, move || {
                        play("Play", "<Speed>1</Speed>")
                    }))
                    .child(plain_button("暂停", 1.0, move || pause("Pause", "")))
                    .child(plain_button("停止", 1.0, move || stop("Stop", "")))
            },
        ))
}
