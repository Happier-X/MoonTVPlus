use std::{
    collections::HashMap,
    io::{self, Read, Write},
    net::{IpAddr, TcpListener, TcpStream, UdpSocket},
    sync::{
        Arc, Mutex,
        atomic::{AtomicBool, AtomicUsize, Ordering},
    },
    thread,
    time::{Duration, Instant},
};
use url::Url;

fn invalid() -> io::Error {
    io::Error::other("invalid cast resource")
}

pub struct Relay {
    pub url: Url,
    cancelled: Arc<AtomicBool>,
}

impl Drop for Relay {
    fn drop(&mut self) {
        self.cancelled.store(true, Ordering::Release);
    }
}

struct Resources {
    urls: Vec<String>,
    ids: HashMap<String, usize>,
}

struct Session {
    resources: Mutex<Resources>,
    port: u16,
    site: Url,
    episode: Url,
    prefix: String,
    cancelled: Arc<AtomicBool>,
    last: Mutex<Instant>,
    workers: AtomicUsize,
}

impl Relay {
    pub fn start(
        peer: IpAddr,
        port: u16,
        root: String,
        site: &str,
        cancelled: Arc<AtomicBool>,
    ) -> io::Result<Self> {
        let site = Url::parse(site).map_err(|_| invalid())?;
        let episode = nested_target(&root)?;
        if !local_path(&root, port)? {
            return Err(invalid());
        }
        let route = UdpSocket::bind("0.0.0.0:0")?;
        route.connect((peer, 9))?;
        let listener = TcpListener::bind((route.local_addr()?.ip(), 0))?;
        listener.set_nonblocking(true)?;
        let address = listener.local_addr()?;
        let mut bytes = [0u8; 24];
        getrandom::getrandom(&mut bytes).map_err(|_| invalid())?;
        let token: String = bytes.iter().map(|v| format!("{v:02x}")).collect();
        let prefix = format!("/{token}/");
        let url = Url::parse(&format!("http://{address}{prefix}0.m3u8")).map_err(|_| invalid())?;
        let session = Arc::new(Session {
            port,
            site,
            episode,
            prefix,
            cancelled: cancelled.clone(),
            last: Mutex::new(Instant::now()),
            workers: AtomicUsize::new(0),
            resources: Mutex::new(Resources {
                urls: vec![root],
                ids: HashMap::new(),
            }),
        });
        thread::Builder::new()
            .name("cast-listener".into())
            .spawn(move || {
                while !session.cancelled.load(Ordering::Acquire) {
                    if session.last.lock().unwrap().elapsed() > Duration::from_secs(300) {
                        break;
                    }
                    match listener.accept() {
                        Ok((stream, addr))
                            if addr.ip() == peer && session.workers.load(Ordering::Relaxed) < 8 =>
                        {
                            let worker = session.clone();
                            session.workers.fetch_add(1, Ordering::Relaxed);
                            if thread::Builder::new()
                                .name("cast-media".into())
                                .spawn(move || {
                                    let _ = serve(stream, &worker);
                                    worker.workers.fetch_sub(1, Ordering::Relaxed);
                                })
                                .is_err()
                            {
                                session.workers.fetch_sub(1, Ordering::Relaxed);
                            }
                        }
                        Ok(_) => {}
                        Err(e) if e.kind() == io::ErrorKind::WouldBlock => {
                            thread::sleep(Duration::from_millis(15))
                        }
                        Err(_) => break,
                    }
                }
                session.cancelled.store(true, Ordering::Release);
            })?;
        Ok(Self { url, cancelled })
    }
}

fn local_path(raw: &str, port: u16) -> io::Result<bool> {
    let url = Url::parse(raw).map_err(|_| invalid())?;
    if url.origin().ascii_serialization() != format!("http://127.0.0.1:{port}")
        || !url.username().is_empty()
        || url.password().is_some()
        || url.fragment().is_some()
    {
        return Err(invalid());
    }
    match url.path() {
        "/a.m3u8" => Ok(true),
        "/b.ts" => Ok(false),
        _ => Err(invalid()),
    }
}

fn nested_target(raw: &str) -> io::Result<Url> {
    let url = Url::parse(raw).map_err(|_| invalid())?;
    let target = url
        .query_pairs()
        .find(|(key, _)| key == "u")
        .ok_or_else(invalid)?
        .1;
    let target = Url::parse(&target).map_err(|_| invalid())?;
    if !matches!(target.scheme(), "http" | "https")
        || !target.username().is_empty()
        || target.password().is_some()
    {
        return Err(invalid());
    }
    Ok(target)
}

impl Session {
    fn register(&self, raw: &str) -> io::Result<String> {
        let playlist = local_path(raw, self.port)?;
        let target = nested_target(raw)?;
        if target.origin() == self.site.origin() {
            let offline_dir = self.episode.path().strip_suffix("/playlist.m3u8");
            let offline = self.episode.origin() == self.site.origin()
                && offline_dir.is_some_and(|dir| {
                    dir.starts_with("/api/offline-download/local/")
                        && target.path().strip_prefix(dir).is_some_and(|suffix| {
                            suffix.starts_with('/') && !suffix[1..].contains('/')
                        })
                });
            if !offline
                && target.path() != "/api/proxy/vod/segment"
                && !target.path().starts_with("/api/web-live/proxy/")
            {
                return Err(invalid());
            }
        } else if target.origin() != self.episode.origin() {
            // Other origins need a site-issued media resource, not a new phone-side fetch.
            return Err(invalid());
        }
        let mut table = self.resources.lock().unwrap();
        let id = if let Some(id) = table.ids.get(raw) {
            *id
        } else {
            if table.urls.len() >= 32768 || raw.len() > 16384 {
                return Err(invalid());
            }
            let id = table.urls.len();
            table.urls.push(raw.into());
            table.ids.insert(raw.into(), id);
            id
        };
        Ok(format!(
            "{}{id}{}",
            self.prefix,
            if playlist { ".m3u8" } else { "" }
        ))
    }

    fn playlist(&self, text: &str) -> io::Result<String> {
        if text.lines().next() != Some("#EXTM3U") {
            return Err(invalid());
        }
        let mut output = String::new();
        for line in text.lines() {
            let line = line.trim();
            let rewritten = if line.is_empty() {
                continue;
            } else if !line.starts_with('#') {
                self.register(line)?
            } else if let Some(attrs) = line.strip_prefix("#EXTINF:") {
                format!("#EXTINF:{},", attrs.split(',').next().unwrap_or(""))
            } else if line.starts_with("#EXT-X-KEY:")
                || line.starts_with("#EXT-X-MAP:")
                || line.starts_with("#EXT-X-MEDIA:")
            {
                if line.matches("URI=").count() > 1 {
                    return Err(invalid());
                }
                if let Some((before, rest)) = line.split_once("URI=\"") {
                    let (uri, after) = rest.split_once('"').ok_or_else(invalid)?;
                    format!("{before}URI=\"{}\"{after}", self.register(uri)?)
                } else {
                    line.into()
                }
            } else if line.starts_with("#EXT") {
                let tag = line.split(':').next().unwrap_or(line);
                match tag {
                    "#EXTM3U"
                    | "#EXT-X-VERSION"
                    | "#EXT-X-TARGETDURATION"
                    | "#EXT-X-MEDIA-SEQUENCE"
                    | "#EXT-X-DISCONTINUITY-SEQUENCE"
                    | "#EXT-X-DISCONTINUITY"
                    | "#EXT-X-ENDLIST"
                    | "#EXT-X-PLAYLIST-TYPE"
                    | "#EXT-X-BYTERANGE"
                    | "#EXT-X-PROGRAM-DATE-TIME"
                    | "#EXT-X-START"
                    | "#EXT-X-STREAM-INF"
                    | "#EXT-X-INDEPENDENT-SEGMENTS"
                    | "#EXT-X-GAP"
                    | "#EXT-X-I-FRAMES-ONLY" => line.into(),
                    _ if line.contains("URI")
                        || line.contains("URL")
                        || tag == "#EXT-X-DEFINE"
                        || tag == "#EXT-X-CONTENT-STEERING" =>
                    {
                        return Err(invalid());
                    }
                    _ => continue,
                }
            } else {
                continue;
            };
            if rewritten.contains("://") || rewritten.contains('?') {
                return Err(invalid());
            }
            output.push_str(&rewritten);
            output.push('\n');
        }
        Ok(output)
    }
}

fn serve(mut stream: TcpStream, session: &Session) -> io::Result<()> {
    stream.set_read_timeout(Some(Duration::from_secs(3)))?;
    stream.set_write_timeout(Some(Duration::from_secs(3)))?;
    let request = super::proxy::read_request(&mut stream)?;
    let error =
        |s: &mut TcpStream, code| super::proxy::respond_head(s, code, "text/plain", &[], Some(0));
    let head = request.method == "HEAD";
    if !head && request.method != "GET" {
        return error(&mut stream, 405);
    }
    let Some(id) = request.path.strip_prefix(&session.prefix) else {
        return error(&mut stream, 404);
    };
    let number = id.strip_suffix(".m3u8").unwrap_or(id);
    let Some(raw) = number
        .parse::<usize>()
        .ok()
        .and_then(|i| session.resources.lock().unwrap().urls.get(i).cloned())
    else {
        return error(&mut stream, 404);
    };
    let playlist = local_path(&raw, session.port)?;
    if id.ends_with(".m3u8") != playlist || session.cancelled.load(Ordering::Acquire) {
        return error(&mut stream, 404);
    }
    *session.last.lock().unwrap() = Instant::now();
    let agent = ureq::AgentBuilder::new()
        .redirects(0)
        .timeout(Duration::from_secs(20))
        .build();
    // Range offsets refer to the bytes *after* the phone proxy has removed any image wrapper.
    // A range fetched directly from a wrapped upstream can start inside the wrapper.
    let response = match agent.get(&raw).call() {
        Ok(r) if r.status() == 200 => r,
        Err(ureq::Error::Status(416, _)) => return error(&mut stream, 416),
        _ => return error(&mut stream, 502),
    };
    if session.cancelled.load(Ordering::Acquire) {
        return error(&mut stream, 410);
    }
    if playlist {
        let mut body = String::new();
        response
            .into_reader()
            .take(4 * 1024 * 1024 + 1)
            .read_to_string(&mut body)?;
        if body.len() > 4 * 1024 * 1024 {
            return error(&mut stream, 502);
        }
        let Ok(body) = session.playlist(&body) else {
            return error(&mut stream, 502);
        };
        let length = body.len() as u64;
        return send_media(
            &mut stream,
            session,
            head,
            request.range.as_deref(),
            "application/vnd.apple.mpegurl",
            Some(length),
            body.as_bytes(),
        );
    }
    let length = response
        .header("Content-Length")
        .and_then(|s| s.parse().ok());
    let mime = match response.header("Content-Type") {
        Some("video/mp4") => "video/mp4",
        Some("video/mp2t") => "video/mp2t",
        _ => "application/octet-stream",
    };
    send_media(
        &mut stream,
        session,
        head,
        request.range.as_deref(),
        mime,
        length,
        response.into_reader(),
    )
}

fn byte_range(header: &str, total: u64) -> Option<(u64, u64)> {
    let (first, last) = header.strip_prefix("bytes=")?.split_once('-')?;
    let number = |s: &str| {
        s.bytes()
            .all(|b| b.is_ascii_digit())
            .then(|| s.parse::<u64>().ok())
            .flatten()
    };
    let maximum = total.checked_sub(1)?;
    if first.is_empty() {
        let suffix = number(last)?;
        return (suffix > 0).then_some((total.saturating_sub(suffix), maximum));
    }
    let start = number(first)?;
    let end = if last.is_empty() {
        maximum
    } else {
        number(last)?.min(maximum)
    };
    (start <= end).then_some((start, end))
}

fn send_media(
    stream: &mut TcpStream,
    session: &Session,
    head: bool,
    range: Option<&str>,
    mime: &str,
    length: Option<u64>,
    mut reader: impl Read,
) -> io::Result<()> {
    let mut headers = Vec::new();
    if length.is_some() {
        headers.push(("Accept-Ranges", "bytes".into()));
    }
    let mut skip = 0;
    let mut send = length;
    let mut status = 200;
    if let (Some(range), Some(total)) = (range, length) {
        let Some((start, end)) = byte_range(range, total) else {
            return super::proxy::respond_head(
                stream,
                416,
                mime,
                &[("Content-Range", format!("bytes */{total}"))],
                Some(0),
            );
        };
        skip = start;
        send = Some(end - start + 1);
        status = 206;
        headers.push(("Content-Range", format!("bytes {start}-{end}/{total}")));
    }
    if session.cancelled.load(Ordering::Acquire) {
        return Ok(());
    }
    super::proxy::respond_head(stream, status, mime, &headers, send)?;
    if head {
        return Ok(());
    }
    let mut remaining = send.unwrap_or(u64::MAX);
    let mut buf = [0; 32768];
    while remaining > 0 && !session.cancelled.load(Ordering::Acquire) {
        let wanted = if skip > 0 { skip } else { remaining };
        let limit = wanted.min(buf.len() as u64) as usize;
        let n = reader.read(&mut buf[..limit])?;
        if n == 0 || session.cancelled.load(Ordering::Acquire) {
            break;
        }
        if skip > 0 {
            skip -= n as u64;
        } else {
            stream.write_all(&buf[..n])?;
            remaining -= n as u64;
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn scoped_receiver_reads_current_episode_and_revokes_old_urls() {
        let fixture = TcpListener::bind("127.0.0.1:0").unwrap();
        fixture.set_nonblocking(true).unwrap();
        let addr = fixture.local_addr().unwrap();
        let site = format!("http://{addr}");
        let done = Arc::new(AtomicBool::new(false));
        let finish = done.clone();
        let fixture_thread = thread::spawn(move || {
            while !finish.load(Ordering::Acquire) {
                let Ok((mut stream, _)) = fixture.accept() else {
                    thread::sleep(Duration::from_millis(5));
                    continue;
                };
                stream
                    .set_read_timeout(Some(Duration::from_secs(2)))
                    .unwrap();
                let req = super::super::proxy::read_request(&mut stream).unwrap();
                let (status, mime, body, headers) = if req.path.starts_with("/api/proxy-m3u8?") {
                    let media = format!("http://{addr}/api/proxy/vod/segment?part=");
                    let body = format!(
                        "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXT-X-KEY:METHOD=AES-128,URI=\"{media}key\"\n#EXT-X-MAP:URI=\"{media}init\"\n#EXTINF:4,\n{media}video\n#EXT-X-ENDLIST\n"
                    );
                    (200, "application/vnd.apple.mpegurl", body, vec![])
                } else if req.path.ends_with("key") {
                    (
                        200,
                        "application/octet-stream",
                        "0123456789abcdef".into(),
                        vec![],
                    )
                } else if req.path.ends_with("init") {
                    (200, "video/mp4", "init".into(), vec![])
                } else if req.path.ends_with("video") && req.range.as_deref() == Some("bytes=2-4") {
                    (
                        206,
                        "video/mp4",
                        "234".into(),
                        vec![("Content-Range", "bytes 2-4/8".into())],
                    )
                } else if req.path.ends_with("video") {
                    (200, "video/mp4", "01234567".into(), vec![])
                } else {
                    (404, "text/plain", String::new(), vec![])
                };
                super::super::proxy::respond_head(
                    &mut stream,
                    status,
                    mime,
                    &headers,
                    Some(body.len() as u64),
                )
                .unwrap();
                let _ = stream.write_all(body.as_bytes());
            }
        });
        let port = super::super::proxy::ensure(site.clone(), "fixture-only".into()).unwrap();
        let root =
            format!("http://127.0.0.1:{port}/a.m3u8?u=https%3A%2F%2Fexample.invalid%2Fep1&q=0");
        let start = |peer: &str, root: String, cancel| {
            Relay::start(peer.parse().unwrap(), port, root, &site, cancel).unwrap()
        };
        let cancelled = Arc::new(AtomicBool::new(false));
        let relay = start("127.0.0.1", root.clone(), cancelled.clone());
        let read = |url: &Url| {
            ureq::get(url.as_str())
                .call()
                .unwrap()
                .into_string()
                .unwrap()
        };
        let playlist = read(&relay.url);
        assert!(
            !playlist.contains("part=")
                && !playlist.contains("fixture-only")
                && !playlist.contains("127.0.0.1")
        );
        let children: Vec<_> = playlist
            .lines()
            .filter_map(|l| l.split_once("URI=\"").map(|(_, v)| v.trim_end_matches('"')))
            .collect();
        assert_eq!(
            read(&relay.url.join(children[0]).unwrap()),
            "0123456789abcdef"
        );
        assert_eq!(read(&relay.url.join(children[1]).unwrap()), "init");
        let seg = relay
            .url
            .join(playlist.lines().find(|l| l.starts_with('/')).unwrap())
            .unwrap();
        assert_eq!(read(&seg), "01234567");
        let part = ureq::get(seg.as_str())
            .set("Range", "bytes=2-4")
            .call()
            .unwrap();
        assert_eq!(part.status(), 206);
        assert_eq!(part.header("Content-Range"), Some("bytes 2-4/8"));
        assert_eq!(part.into_string().unwrap(), "234");
        for (range, body) in [("bytes=5-", "567"), ("bytes=-2", "67")] {
            assert_eq!(
                ureq::get(seg.as_str())
                    .set("Range", range)
                    .call()
                    .unwrap()
                    .into_string()
                    .unwrap(),
                body
            );
        }
        assert!(matches!(
            ureq::get(seg.as_str()).set("Range", "bytes=99-").call(),
            Err(ureq::Error::Status(416, _))
        ));
        assert_eq!(
            ureq::head(seg.as_str())
                .call()
                .unwrap()
                .header("Content-Length"),
            Some("8")
        );
        for path in [
            "/unknown/0.m3u8",
            "999",
            "0.m3u8?u=http://example.invalid",
            "/b.ts?u=anything",
        ] {
            assert!(matches!(
                ureq::get(relay.url.join(path).unwrap().as_str()).call(),
                Err(ureq::Error::Status(404, _))
            ));
        }
        assert!(matches!(
            ureq::post(seg.as_str()).call(),
            Err(ureq::Error::Status(405, _))
        ));
        let other = start("127.0.0.2", root.clone(), Arc::new(AtomicBool::new(false)));
        assert!(
            ureq::get(other.url.as_str())
                .timeout(Duration::from_secs(2))
                .call()
                .is_err()
        );
        drop(other);
        cancelled.store(true, Ordering::Release);
        let next = start(
            "127.0.0.1",
            root.replace("ep1", "ep2"),
            Arc::new(AtomicBool::new(false)),
        );
        assert!(ureq::get(seg.as_str()).call().is_err());
        assert!(
            ureq::get(next.url.join(seg.path()).unwrap().as_str())
                .call()
                .is_err()
        );
        assert!(read(&next.url).starts_with("#EXTM3U"));
        let stopped = next.url.clone();
        drop(next);
        drop(relay);
        thread::sleep(Duration::from_millis(80));
        assert!(TcpStream::connect(("127.0.0.1", stopped.port().unwrap())).is_err());
        super::super::proxy::stop();
        done.store(true, Ordering::Release);
        fixture_thread.join().unwrap();
    }
}
