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

fn transport_arguments(url: &url::Url, title: &str) -> String {
    let path = url.path().to_ascii_lowercase();
    let mime = match path.rsplit('.').next().unwrap_or("") {
        "m3u8" => "application/vnd.apple.mpegurl",
        "mpd" => "application/dash+xml",
        "webm" => "video/webm",
        "mkv" => "video/x-matroska",
        "mov" => "video/quicktime",
        "flv" => "video/x-flv",
        "mp4" => "video/mp4",
        _ => "*",
    };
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

fn soap(device: &Device, action: &str, arguments: &str) -> Result<(), String> {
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
        .map(|_| ())
        .map_err(|error| match error {
            ureq::Error::Status(code, response) => fault_message(action, code, response),
            _ => format!("{action} 失败，无法连接投屏设备"),
        })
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
            .is_some_and(|host| host.eq_ignore_ascii_case("localhost"))
    {
        return None;
    }
    match url.host()? {
        url::Host::Ipv4(ip) if ip.is_loopback() || ip.is_unspecified() => None,
        url::Host::Ipv6(ip) if ip.is_loopback() || ip.is_unspecified() => None,
        _ => Some(url),
    }
}

pub fn panel(selection: Signal<detail::Selection>, paused: Signal<bool>) -> impl IntoElement {
    let devices = signal(Vec::<Device>::new());
    let current = signal(None::<Device>);
    let active = std::rc::Rc::new(std::cell::Cell::new(true));
    nsh_core::element::reactive::cleanup({
        let active = active.clone();
        move || {
            active.set(false);
            if let Some(device) = current.get_untracked() {
                work(move || soap(&device, "Stop", ""), |_| {});
            }
        }
    });
    let busy = signal(false);
    let status = signal(String::new());
    let scan = {
        let active = active.clone();
        move || {
            if busy.get_untracked() {
                return;
            }
            busy.set(true);
            status.set("正在查找同一局域网里的 DLNA 设备…".into());
            let active = active.clone();
            work(discover, move |result| {
                if !active.get() {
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
        let active = active.clone();
        move |device: Device| {
            if busy.get_untracked() || current.get_untracked().is_some() {
                return;
            }
            let selected = selection.get_untracked();
            let Some(url) = shareable(&selected.url) else {
                status.set("当前片源需要站点鉴权或手机代理，无法直接投屏".into());
                return;
            };
            busy.set(true);
            status.set("正在连接投屏设备…".into());
            let target = device.clone();
            let active = active.clone();
            work(
                move || {
                    let arguments = transport_arguments(&url, &selected.info.title);
                    soap(&target, "SetAVTransportURI", &arguments)?;
                    soap(&target, "Play", "<Speed>1</Speed>")
                },
                move |result| {
                    if !active.get() {
                        if result.is_ok() {
                            work(move || soap(&device, "Stop", ""), |_| {});
                        }
                        return;
                    }
                    busy.set(false);
                    match result {
                        Ok(()) => {
                            paused.set(true);
                            status.set(format!("已将影片交给 {}", device.name));
                            current.set(Some(device));
                        }
                        Err(error) => status.set(error),
                    }
                },
            );
        }
    };
    let remote = move |action: &'static str, arguments: &'static str| {
        if busy.get_untracked() {
            return;
        }
        let Some(device) = current.get_untracked() else {
            return;
        };
        busy.set(true);
        let active = active.clone();
        work(
            move || soap(&device, action, arguments),
            move |result| {
                if !active.get() {
                    return;
                }
                busy.set(false);
                match result {
                    Ok(()) if action == "Stop" => {
                        current.set(None);
                        status.set("已停止投屏".into());
                    }
                    Ok(()) => status.set("已发送播放控制".into()),
                    Err(error) => status.set(error),
                }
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
        .child(when(move || !status.get().is_empty(), move ||
            text(move || status.get()).text_size(px(13.0)).text_color(rgba(0xFFFFFFCC))))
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
