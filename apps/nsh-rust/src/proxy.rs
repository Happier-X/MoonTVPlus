//! Local HTTP proxy for HLS playback: injects the site's Bearer token and UA,
//! passes Range through, and rewrites playlist URIs to 127.0.0.1.

use std::collections::HashMap;
use std::fs;
use std::io::{Read, Write};
use std::path::PathBuf;
use std::net::{TcpListener, TcpStream};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex, OnceLock};
use std::thread;
use std::time::{Duration, Instant};

use url::Url;
use urlencoding::{decode, encode};

#[derive(Clone)]
pub struct ProxyConfig {
    pub site: String,
    pub token: String,
    pub ua: String,
}

static IMAGE_MEMORY: Mutex<Option<HashMap<String, (String, Vec<u8>)>>> = Mutex::new(None);
static IMG_HITS: AtomicBool = AtomicBool::new(false);
static IMG_MISS: AtomicBool = AtomicBool::new(false);
static IMG_FAIL: AtomicBool = AtomicBool::new(false);
static IMG_COUNT: std::sync::atomic::AtomicU32 = std::sync::atomic::AtomicU32::new(0);
static STORE: Mutex<Option<Arc<Mutex<Option<String>>>>> = Mutex::new(None);

/// Counters for the image endpoint, for on-device checks.
pub fn image_stats() -> (u32, bool, bool, bool) {
    (
        IMG_COUNT.load(Ordering::Relaxed),
        IMG_HITS.load(Ordering::Relaxed),
        IMG_MISS.load(Ordering::Relaxed),
        IMG_FAIL.load(Ordering::Relaxed),
    )
}

pub fn reset_image_stats() {
    IMG_COUNT.store(0, Ordering::Relaxed);
    IMG_HITS.store(false, Ordering::Relaxed);
    IMG_MISS.store(false, Ordering::Relaxed);
    IMG_FAIL.store(false, Ordering::Relaxed);
}

fn cache_dir() -> PathBuf {
    std::env::temp_dir().join("moontv-rust-images")
}

fn disk_key(url: &str) -> String {
    // FNV-1a, stable across runs and cheap.
    let mut hash: u64 = 0xcbf29ce484222325;
    for byte in url.as_bytes() {
        hash ^= u64::from(*byte);
        hash = hash.wrapping_mul(0x100000001b3);
    }
    format!("{hash:016x}")
}

fn memory_get(url: &str) -> Option<(String, Vec<u8>)> {
    IMAGE_MEMORY
        .lock()
        .ok()
        .and_then(|guard| guard.as_ref().and_then(|map| map.get(url).cloned()))
}

fn memory_put(url: &str, content_type: String, body: Vec<u8>) {
    if let Ok(mut guard) = IMAGE_MEMORY.lock() {
        let map = guard.get_or_insert_with(HashMap::new);
        if map.len() > 200 {
            map.clear();
        }
        map.insert(url.to_owned(), (content_type, body));
    }
}

fn disk_get(url: &str) -> Option<(String, Vec<u8>)> {
    let dir = cache_dir();
    let type_path = dir.join(format!("{}.type", disk_key(url)));
    let body_path = dir.join(format!("{}.bin", disk_key(url)));
    let content_type = fs::read_to_string(type_path).ok()?;
    let body = fs::read(body_path).ok()?;
    Some((content_type, body))
}

fn disk_put(url: &str, content_type: &str, body: &[u8]) {
    let dir = cache_dir();
    let _ = fs::create_dir_all(&dir);
    let _ = fs::write(dir.join(format!("{}.type", disk_key(url))), content_type);
    let _ = fs::write(dir.join(format!("{}.bin", disk_key(url))), body);
}

struct Instance {
    site: String,
    token: String,
    port: u16,
    stop: Arc<AtomicBool>,
}

static INSTANCE: Mutex<Option<Instance>> = Mutex::new(None);

/// 本地播放源。`quality` 是码率下标；`None` = 「自动」，代理按这条会话的实测
/// 吞吐自己选档（起播用最低码率），`Some` = 用户手选的固定码率。
pub(super) fn playback_source(port: u16, url: &str, quality: Option<usize>) -> String {
    match quality {
        Some(quality) => format!("http://127.0.0.1:{port}/a.m3u8?u={}&q={quality}", encode(url)),
        None => format!("http://127.0.0.1:{port}/a.m3u8?u={}", encode(url)),
    }
}

pub(super) fn standalone_source(source: &str) -> bool {
    matches!(source, "directplay" | "live" | "web-live" | "offline-download")
}

pub(super) fn direct_file(source: &str, raw: &str) -> bool {
    standalone_source(source) && Url::parse(raw)
        .is_ok_and(|url| !url.path().to_ascii_lowercase().ends_with(".m3u8"))
}

/// One proxy per app process: the same site and token reuse the running port.
pub fn ensure(site: String, token: String) -> std::io::Result<u16> {
    let site = site.trim_end_matches('/').to_owned();
    {
        let guard = INSTANCE.lock().unwrap();
        if let Some(instance) = guard.as_ref() {
            if instance.site == site && instance.token == token {
                return Ok(instance.port);
            }
        }
    }
    stop();
    let listener = TcpListener::bind("127.0.0.1:0")?;
    let port = listener.local_addr()?.port();
    listener.set_nonblocking(true)?;
    let config = Arc::new(ProxyConfig {
        site: site.clone(),
        token: token.clone(),
        ua: "MoonTVPlus Rust/0.1 (Android)".to_owned(),
    });
    let stop = Arc::new(AtomicBool::new(false));
    let stop_thread = stop.clone();
    thread::spawn(move || {
        while !stop_thread.load(Ordering::Relaxed) {
            match listener.accept() {
                Ok((stream, _)) => {
                    let config = config.clone();
                    thread::spawn(move || {
                        let _ = handle(stream, config, port);
                    });
                }
                Err(error) if error.kind() == std::io::ErrorKind::WouldBlock => {
                    thread::sleep(Duration::from_millis(100));
                }
                Err(_) => break,
            }
        }
        // Dropping the listener here releases the port.
    });
    *INSTANCE.lock().unwrap() = Some(Instance {
        site,
        token,
        port,
        stop,
    });
    Ok(port)
}

pub fn stop() {
    reset_sessions();
    if let Some(instance) = INSTANCE.lock().unwrap().take() {
        instance.stop.store(true, Ordering::Relaxed);
    }
}

pub(super) struct Request {
    pub(super) method: String,
    pub(super) path: String,
    pub(super) range: Option<String>,
}

pub(super) fn read_request(stream: &mut TcpStream) -> std::io::Result<Request> {
    let mut buffer = Vec::new();
    let mut chunk = [0_u8; 1024];
    while !buffer.windows(4).any(|w| w == b"\r\n\r\n") {
        let read = stream.read(&mut chunk)?;
        if read == 0 {
            break;
        }
        buffer.extend_from_slice(&chunk[..read]);
        if buffer.len() > 64 * 1024 {
            break;
        }
    }
    let text = String::from_utf8_lossy(&buffer);
    let mut lines = text.split("\r\n");
    let first = lines.next().unwrap_or_default();
    let mut parts = first.split_whitespace();
    let method = parts.next().unwrap_or("GET").to_owned();
    let path = parts.next().unwrap_or("/").to_owned();
    let mut range = None;
    for line in lines {
        if let Some((name, value)) = line.split_once(':') {
            if name.eq_ignore_ascii_case("range") {
                range = Some(value.trim().to_owned());
            }
        }
    }
    Ok(Request { method, path, range })
}

fn query_value(path: &str, key: &str) -> Option<String> {
    let query = path.split_once('?')?.1;
    for pair in query.split('&') {
        let (name, value) = pair.split_once('=')?;
        if name == key {
            return decode(value).ok().map(|v| v.into_owned());
        }
    }
    None
}

fn fetch_playlist(original: &str, config: &ProxyConfig) -> std::io::Result<(u16, String, Vec<u8>)> {
    if is_site_url(original, &config.site)
        && url::Url::parse(original).is_ok_and(|url| matches!(url.path(),
            "/api/proxy-m3u8" | "/api/proxy/vod/m3u8" | "/api/web-live/proxy/proxy.m3u8")
            || (url.path().starts_with("/api/offline-download/local/") && url.path().ends_with("/playlist.m3u8")))
    {
        let (status, content_type, _, body) = fetch(original, config, None)?;
        return Ok((status, content_type, body));
    }
    let playlist_url = format!(
        "{}/api/proxy-m3u8?url={}&source=directplay",
        config.site,
        encode(original)
    );
    let (status, content_type, _range_hint, body) = fetch(&playlist_url, config, None)?;
    Ok((status, content_type, body))
}

#[derive(Clone)]
struct Variant {
    label: String,
    height: u32,
    /// `BANDWIDTH` in bit/s as the master playlist declares it; 0 when absent.
    bandwidth: u32,
    url: String,
}

/// Reads the variants of a master playlist, resolving relative URIs against it.
fn variants(text: &str, original: &str) -> Vec<Variant> {
    let base = Url::parse(original).ok();
    let mut out = Vec::new();
    let mut pending: Option<(String, u32, u32)> = None;
    for line in text.lines() {
        let line = line.trim();
        if let Some(info) = line.strip_prefix("#EXT-X-STREAM-INF:") {
            let height = info.split(',').find_map(|part| part.strip_prefix("RESOLUTION="))
                .and_then(|value| value.split('x').nth(1))
                .and_then(|value| value.parse::<u32>().ok())
                .unwrap_or(0);
            let bandwidth = info.split(',').find_map(|part| part.strip_prefix("BANDWIDTH="))
                .and_then(|value| value.parse::<u32>().ok())
                .unwrap_or(0);
            let label = if height > 0 { format!("{height}p") }
                else if bandwidth > 0 { format!("{}kbps", bandwidth / 1000) } else { "自动".to_owned() };
            pending = Some((label, height, bandwidth));
        } else if !line.is_empty() && !line.starts_with('#') {
            if let Some((label, height, bandwidth)) = pending.take() {
                let url = match &base {
                    Some(base) => absolute(line, base),
                    None => line.to_owned(),
                };
                out.push(Variant { label, height, bandwidth, url });
            }
        }
    }
    out
}

/// 主清单里一档码率的可比信息：「自动」选档只用这两点，不需要地址。
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) struct Rung {
    /// 主清单声明的 `BANDWIDTH`（bit/s）；缺省为 0，按分辨率估。
    pub bandwidth: u32,
    /// `RESOLUTION` 的高度；缺省为 0。
    pub height: u32,
}

/// 主清单没写 `BANDWIDTH` 时按分辨率估一档的码率（bit/s）：
/// 高度平方 × 30 帧 × 0.07 bit/像素（1080p 约 2.4 Mbit/s）。
fn estimated_bits(height: u32) -> u64 {
    let height = u64::from(height);
    height * height * 30 * 7 / 100
}

/// 一档的码率需求（bit/s）。
fn bits_of(rung: Rung) -> u64 {
    if rung.bandwidth > 0 {
        u64::from(rung.bandwidth)
    } else {
        estimated_bits(rung.height).max(1)
    }
}

/// 主清单各档的码率信息，顺序与主清单一致。
fn rungs(list: &[Variant]) -> Vec<Rung> {
    list.iter()
        .map(|variant| Rung { bandwidth: variant.bandwidth, height: variant.height })
        .collect()
}

/// 「自动」的起播档位：码率最低的一档（同码率取主清单里更靠前的一档）。
///
/// 为什么不取最高档：主清单的最高档是这条片源的峰值码率，弱网下拿它起播
/// 等于一开始就喂不动播放器；从最低档起步、有实测余量才升，才有自适应。
pub(super) fn lowest_rung(list: &[Rung]) -> usize {
    list.iter()
        .enumerate()
        .min_by_key(|(index, rung)| (bits_of(**rung), *index))
        .map(|(index, _)| index)
        .unwrap_or(0)
}

/// 码率最接近的更高一档；已经最高档就还是这一档。
/// 按实测码率比较而不是按主清单顺序：主清单的顺序不保证是升序。
fn next_higher(list: &[Rung], index: usize) -> usize {
    let Some(current) = list.get(index) else { return index };
    let need = bits_of(*current);
    list.iter()
        .enumerate()
        .filter(|(other, rung)| *other != index && bits_of(**rung) > need)
        .min_by_key(|(other, rung)| (bits_of(**rung), *other))
        .map(|(other, _)| other)
        .unwrap_or(index)
}

/// 码率最接近的更低一档；已经最低档就还是这一档。
fn next_lower(list: &[Rung], index: usize) -> usize {
    let Some(current) = list.get(index) else { return index };
    let need = bits_of(*current);
    list.iter()
        .enumerate()
        .filter(|(other, rung)| *other != index && bits_of(**rung) < need)
        .min_by_key(|(other, rung)| (std::cmp::Reverse(bits_of(**rung)), *other))
        .map(|(other, _)| other)
        .unwrap_or(index)
}

/// 一次分片下载的实测样本：「自动」据此升/降档。
#[derive(Clone, Copy, Debug, PartialEq)]
pub(super) struct SegmentSample {
    /// 这次下载实际跑出来的吞吐（bit/s）。
    pub bits_per_second: u64,
    /// 下载失败或超时：比吞吐不足更该降档。
    pub failed: bool,
}

/// 「自动」的档位状态：几个整数，不随会话增长。
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub(super) struct Ladder {
    /// 当前档位在主清单里的下标。
    pub index: usize,
    /// 连续多少次实测达标：一次快的分片不足以升档。
    ///
    /// 只有达标样本（`qualifies_for_upgrade`）才 +1，任何不达标样本归零，
    /// 所以它真的是「连续」的次数。
    pub streak: u32,
    /// 还要再等多少个样本才允许换档（滞回，防抖）。
    pub cooldown: u32,
}

impl Ladder {
    fn start(list: &[Rung]) -> Ladder {
        Ladder { index: lowest_rung(list), streak: 0, cooldown: 0 }
    }
}

/// 升一档要连续这么多次达标。
pub(super) const UP_STREAK: u32 = 3;
/// 升一档要求实测吞吐至少是当前档位码率的这个百分比（安全余量）。
///
/// 取 150%：一个档位要跑得稳，不能只是「刚好够」，还要留出分片突发、连接
/// 建立、播放器预读的余量；1.5 倍是流媒体的常用经验值。它不是单独的门槛——
/// 还要同时喂得动下一档（见 [`up_bounds`]），两者取更严的那个。
pub(super) const UP_HEADROOM_PERCENT: u64 = 150;
/// 换档之后的冷却样本数：连着换档是抖动，不是自适应。
pub(super) const SHIFT_COOLDOWN: u32 = 4;

/// 升一档的两条下界，都以「实测吞吐 × 100」的形式表达（调用方同样先乘 100
/// 再比较），这样阈值比较是整数精确的，不会先除后比引入取整误差：
///
/// * 当前档位码率 × `UP_HEADROOM_PERCENT`：相对当前档的余量；
/// * 下一档码率 × 100：必须真的喂得动下一档。
///
/// 返回 `None` 表示已经最高档，没有下一档可升。两条下界取更严者（调用方
/// 两条都要满足）：只够当前档的余量不代表喂得动下一档，升上去就饿死；只够
/// 下一档而没有余量，升上去又会立刻在边界振荡。这里不需要新的魔法数。
fn up_bounds(list: &[Rung], index: usize) -> Option<(u64, u64)> {
    let need = bits_of(*list.get(index)?);
    let higher = next_higher(list, index);
    if higher == index {
        return None;
    }
    Some((
        need.saturating_mul(UP_HEADROOM_PERCENT),
        bits_of(list[higher]).saturating_mul(100),
    ))
}

/// 纯函数：这个实测吞吐算不算一次「升档达标」样本。
///
/// 达标 = 同时满足 [`up_bounds`] 的两条下界（相对当前档的余量 + 喂得动下一
/// 档）；阈值恰好相等也算达标（`>=`，与注释一致）。冷却期由调用方判断，最高
/// 档永远不达标（没有下一档，也就没有可升的余量）。
fn qualifies_for_upgrade(list: &[Rung], index: usize, bits_per_second: u64) -> bool {
    let Some((headroom, next_need)) = up_bounds(list, index) else { return false };
    let scaled = bits_per_second.saturating_mul(100);
    scaled >= headroom && scaled >= next_need
}

/// 纯函数：一个实测样本过后这条会话的档位。
///
/// 升：一个样本要「达标」才让 `streak` +1；达标 = 不在冷却期、相对当前档有
/// `UP_HEADROOM_PERCENT` 的余量、并且喂得动下一档。连续 `UP_STREAK` 条达标
/// 才升一档，升档后清 `streak` 并进冷却期。
///
/// 任何不达标样本（包括「只够当前档」这种）都把 `streak` 归零——否则
/// 「连续 N 条达标」就只是个累加计数，前几条只够当前档、最后一条才达标也会
/// 升档，等于把余量判据降级成「一条达标即可」。
///
/// 降：下载失败/超时立刻降一档并进冷却期；实测吞吐连当前档位的码率都不到，
/// 也在冷却期外降一档。最低档不再降；最高档没有下一档，不升档、`streak` 也
/// 不会无意义增长。
pub(super) fn adaptive_step(list: &[Rung], state: Ladder, sample: Option<SegmentSample>) -> Ladder {
    if list.is_empty() {
        return Ladder::default();
    }
    let index = state.index.min(list.len() - 1);
    let gated = state.cooldown > 0;
    let cooldown = state.cooldown.saturating_sub(1);
    let Some(sample) = sample else {
        return Ladder { index, streak: 0, cooldown };
    };
    if sample.failed {
        return Ladder { index: next_lower(list, index), streak: 0, cooldown: SHIFT_COOLDOWN };
    }
    let need = bits_of(list[index]);
    if sample.bits_per_second < need {
        // 喂不动当前档位：降一档并重新冷却；冷却期内只重新计数，不连降。
        if gated {
            return Ladder { index, streak: 0, cooldown };
        }
        return Ladder { index: next_lower(list, index), streak: 0, cooldown: SHIFT_COOLDOWN };
    }
    if gated {
        // 冷却期只观察，不攒升档证据。
        return Ladder { index, streak: 0, cooldown };
    }
    if !qualifies_for_upgrade(list, index, sample.bits_per_second) {
        // 只够当前档（或已经最高档）：不达标就归零，重新数「连续」。
        return Ladder { index, streak: 0, cooldown };
    }
    let streak = state.streak.saturating_add(1);
    if streak < UP_STREAK {
        return Ladder { index, streak, cooldown };
    }
    Ladder { index: next_higher(list, index), streak: 0, cooldown: SHIFT_COOLDOWN }
}

/// 「自动」画质的一条会话。身份就是这次播放选中的主清单地址：切集、换源都会
/// 换地址，于是新会话自然从最低档起播。`generation` 是播放器现有的媒体代次
/// （`playback_source` 给出的 `r`），用来区分「播放器自己重启了」和「我们刚
/// 推荐了换档」。
struct Session {
    key: String,
    rungs: Vec<Rung>,
    ladder: Ladder,
    /// 上次实际服务的档位；与 `ladder.index` 不同 = 这次重载是推荐的换档。
    served: Option<usize>,
    generation: Option<u64>,
    /// 最后一次清单/分片活动，闲置太久就整条丢掉。
    touched: Instant,
}

impl Session {
    fn new(key: &str, rungs: Vec<Rung>) -> Session {
        Session {
            key: key.to_owned(),
            ladder: Ladder::start(&rungs),
            rungs,
            served: None,
            generation: None,
            touched: Instant::now(),
        }
    }

    /// 播放器开了新的一条媒体（代次 `r` 变了）。如果上次服务的档位就是当前
    /// 档位，说明这次重载不是推荐的换档，而是重试/定位/手动换画质这类外部
    /// 重启：档位回到最低档重新起播，弱网下这是更稳的起点。
    fn restart(&mut self, generation: Option<u64>) {
        let Some(generation) = generation else { return };
        let external = self.generation.is_some_and(|previous| previous != generation)
            && self.served == Some(self.ladder.index);
        if external {
            self.ladder = Ladder::start(&self.rungs);
        }
        self.generation = Some(generation);
    }

    /// 记下这次服务的档位（下标夹在码率列表里）。
    fn serve(&mut self, index: usize) -> usize {
        let index = index.min(self.rungs.len().saturating_sub(1));
        self.served = Some(index);
        index
    }
}

/// 同时保留的会话数：手机上只有一条在播，留几条给换集的空档就够。
const SESSION_LIMIT: usize = 8;
/// 闲置这么久的会话视为已经结束，下次进来重新从最低档起播。
const SESSION_IDLE: Duration = Duration::from_secs(300);

static SESSIONS: Mutex<Option<Vec<Session>>> = Mutex::new(None);

/// 会话表操作：按 `key` 找会话（找不到就按 `create` 建一条），把这次访问到的
/// 会话移到最前，超出 `SESSION_LIMIT` 的旧会话丢掉——状态量因此有界。
fn with_session<T>(key: &str, create: impl FnOnce() -> Session, body: impl FnOnce(&mut Session) -> T) -> T {
    let mut guard = SESSIONS.lock().unwrap_or_else(|error| error.into_inner());
    let sessions = guard.get_or_insert_with(Vec::new);
    sessions.retain(|session| session.touched.elapsed() < SESSION_IDLE);
    let position = match sessions.iter().position(|session| session.key == key) {
        Some(position) => position,
        None => {
            sessions.insert(0, create());
            0
        }
    };
    let mut session = sessions.remove(position);
    session.touched = Instant::now();
    let value = body(&mut session);
    sessions.insert(0, session);
    sessions.truncate(SESSION_LIMIT);
    value
}

/// 只作用于已经存在的会话：分片请求先于清单请求到达时不会凭空造状态。
fn with_live_session<T>(key: &str, body: impl FnOnce(&mut Session) -> T) -> Option<T> {
    let mut guard = SESSIONS.lock().unwrap_or_else(|error| error.into_inner());
    let sessions = guard.as_mut()?;
    let position = sessions.iter().position(|session| session.key == key)?;
    let mut session = sessions.remove(position);
    session.touched = Instant::now();
    let value = body(&mut session);
    sessions.insert(0, session);
    Some(value)
}

/// 记一次分片下载的实测吞吐：「自动」据此升/降档。没有会话（固定码率）时不算。
///
/// 太小的传输不算样本：密钥（EXT-X-KEY）和初始化段只有几十字节，它们的耗时
/// 被连接开销主导，算出来的吞吐低得没有意义，会把档位白白拉下来。
fn record_segment(key: Option<&str>, bytes: u64, elapsed: Duration, failed: bool) {
    let Some(key) = key else { return };
    const MIN_SAMPLE_BYTES: u64 = 16 * 1024;
    if !failed && bytes < MIN_SAMPLE_BYTES {
        return;
    }
    let millis = u64::try_from(elapsed.as_millis()).unwrap_or(u64::MAX).max(1);
    let bits_per_second = bytes.saturating_mul(8).saturating_mul(1000) / millis;
    let sample = SegmentSample { bits_per_second, failed };
    with_live_session(key, |session| {
        session.ladder = adaptive_step(&session.rungs, session.ladder, Some(sample));
    });
}

/// 清掉所有「自动」会话（换站点/换令牌/停代理时）。
fn reset_sessions() {
    *SESSIONS.lock().unwrap_or_else(|error| error.into_inner()) = None;
}

fn handle(mut stream: TcpStream, config: Arc<ProxyConfig>, port: u16) -> std::io::Result<()> {
    let request = read_request(&mut stream)?;
    if request.method != "GET" {
        return respond(&mut stream, 405, "text/plain", &[], b"method not allowed");
    }

    if request.path.starts_with("/img") {
        let Some(target) = query_value(&request.path, "u") else {
            return respond(&mut stream, 400, "text/plain", &[], b"missing url");
        };
        IMG_COUNT.fetch_add(1, Ordering::Relaxed);
        if let Some((content_type, body)) = memory_get(&target) {
            IMG_HITS.store(true, Ordering::Relaxed);
            eprintln!("img hit memory {} {}", body.len(), target);
            return respond(&mut stream, 200, &content_type, &[("X-Cache", "memory".to_owned())], &body);
        }
        if let Some((content_type, body)) = disk_get(&target) {
            IMG_HITS.store(true, Ordering::Relaxed);
            eprintln!("img hit disk {} {}", body.len(), target);
            memory_put(&target, content_type.clone(), body.clone());
            return respond(&mut stream, 200, &content_type, &[("X-Cache", "disk".to_owned())], &body);
        }
        return match fetch_image(&target, &config) {
            Some((content_type, body)) => {
                IMG_MISS.store(true, Ordering::Relaxed);
                eprintln!("img miss {} {}", body.len(), target);
                memory_put(&target, content_type.clone(), body.clone());
                disk_put(&target, &content_type, &body);
                respond(&mut stream, 200, &content_type, &[("X-Cache", "miss".to_owned())], &body)
            }
            None => {
                IMG_FAIL.store(true, Ordering::Relaxed);
                eprintln!("img fail {target}");
                respond(&mut stream, 502, "text/plain", &[], b"image fetch failed")
            }
        };
    }

    if request.path.starts_with("/qualities") {
        let Some(original) = query_value(&request.path, "u").or_else(|| query_value(&request.path, "url")) else {
            return respond(&mut stream, 400, "text/plain", &[], b"missing url");
        };
        let (status, _content_type, body) = fetch_playlist(&original, &config)?;
        if status != 200 {
            return respond(&mut stream, status, "text/plain", &[], &body);
        }
        let text = String::from_utf8_lossy(&body);
        let list = variants(&text, &original);
        // 「自动」从最低码率起步：这个下标既是起播档位，也是画质面板里的默认高亮。
        let default = lowest_rung(&rungs(&list));
        let json = serde_json::json!({
            "default": default,
            "variants": list.iter().map(|variant| serde_json::json!({
                "label": variant.label,
                "height": variant.height,
            })).collect::<Vec<_>>(),
        });
        return respond(&mut stream, 200, "application/json", &[], json.to_string().as_bytes());
    }

    if request.path.starts_with("/auto") {
        // 「自动」档位的查询：播放侧每几秒问一次要不要换档。
        let Some(original) = query_value(&request.path, "u").or_else(|| query_value(&request.path, "url")) else {
            return respond(&mut stream, 400, "text/plain", &[], b"missing url");
        };
        // 播放侧卡顿（`BufferStall` 认为这一轮在等数据）也算一次吞吐不足的
        // 样本：该降一档就降一档，冷却期内只重新计数。
        let waiting = query_value(&request.path, "stall").is_some_and(|value| value == "1");
        let state = with_live_session(&original, |entry| {
            if waiting {
                let sample = SegmentSample { bits_per_second: 0, failed: false };
                entry.ladder = adaptive_step(&entry.rungs, entry.ladder, Some(sample));
            }
            (entry.ladder.index, entry.rungs.len())
        });
        let (index, count) = state.unwrap_or((0, 0));
        let json = serde_json::json!({ "index": index, "count": count });
        return respond(&mut stream, 200, "application/json", &[], json.to_string().as_bytes());
    }

    if request.path.starts_with("/a.m3u8") {
        let Some(original) = query_value(&request.path, "u").or_else(|| query_value(&request.path, "url")) else {
            return respond(&mut stream, 400, "text/plain", &[], b"missing url");
        };
        let (status, content_type, body) = fetch_playlist(&original, &config)?;
        if status != 200 {
            eprintln!("HLS playlist request failed: HTTP {status}");
            return respond(&mut stream, status, &content_type, &[], &body);
        }
        let mut text = String::from_utf8_lossy(&body).into_owned();
        let mut base = original.clone();
        let list = variants(&text, &original);
        // 会话只有「自动」分支会建（下面 `None` 那条臂）；固定档走 `Some` 分支，
        // 不建会话、分片 URL 也就不带 `s`。单档源在没有 `q` 时同样进 `None` 臂，
        // 是 4ac2698 起的既有语义（只有一档，升降档不可能发生），本次不动。
        // 声明必须和末尾的 `rewrite_playlist(…, session.as_deref())` 同一作用域，
        // 所以提到 `if` 块外。
        let mut session = None;
        if !list.is_empty() {
            let asked = query_value(&request.path, "q")
                .and_then(|value| value.parse::<usize>().ok())
                .filter(|index| *index < list.len());
            // 没有 `q` = 「自动」：档位由这条会话的分片实测吞吐决定，起播是最低档。
            // 有会话时，`s` 会跟着分片 URL 走，代理才能把每次下载的吞吐记在它身上。
            let picked = match asked {
                Some(index) => index,
                None => {
                    let generation = query_value(&request.path, "r")
                        .and_then(|value| value.parse::<u64>().ok());
                    let plan = rungs(&list);
                    session = Some(original.clone());
                    with_session(&original, || Session::new(&original, plan.clone()), |entry| {
                        entry.restart(generation);
                        entry.serve(entry.ladder.index)
                    })
                }
            };
            base = list[picked].url.clone();
            let (status, content_type, body) = fetch_playlist(&base, &config)?;
            if status != 200 {
                eprintln!("HLS variant {picked} request failed: HTTP {status}");
                return respond(&mut stream, status, &content_type, &[], &body);
            }
            text = String::from_utf8_lossy(&body).into_owned();
        }
        let rewritten = rewrite_playlist(&text, &base, &config.site, port, session.as_deref());
        return respond(
            &mut stream,
            200,
            "application/vnd.apple.mpegurl",
            &[],
            rewritten.as_bytes(),
        );
    }

    if request.path.starts_with("/b.ts") {
        let Some(target) = query_value(&request.path, "u").or_else(|| query_value(&request.path, "url")) else {
            return respond(&mut stream, 400, "text/plain", &[], b"missing url");
        };
        // `s` 是这条分片所属的「自动」会话（主清单地址），用来记实测吞吐。
        let session = query_value(&request.path, "s");
        let started = Instant::now();
        if is_site_url(&target, &config.site)
            && Url::parse(&target).is_ok_and(|url| url.path() == "/api/proxy/vod/segment")
        {
            if let Some(result) = relay_site_segment(
                &mut stream,
                &target,
                &config,
                request.range.as_deref(),
                session.as_deref(),
                started,
            ) {
                return result;
            }
        }
        let (mut status, content_type, mut content_range, mut body) =
            fetch(&target, &config, request.range.as_deref())?;
        // Some sources wrap every segment in a JPEG header ("image masking"):
        // the payload is `FFD8 … FFD9` and then plain MPEG-TS packets, which a
        // strict platform parser rejects. Strip the wrapper before answering.
        if is_image_masked(&body) {
            let (whole_status, _, _, whole) = fetch(&target, &config, None)?;
            let stripped = strip_image_prefix(whole);
            let asked = request
                .range
                .as_deref()
                .or(if status == 206 { content_range.as_deref() } else { None });
            let (part, range_header) = slice_range(stripped, asked);
            body = part;
            content_range = range_header;
            status = if status == 206 || content_range.is_some() { 206 } else { whole_status };
        }
        let segment_type = if content_type.contains("mp4") { "video/mp4" } else { "video/mp2t" };
        let mut extra: Vec<(&str, String)> = vec![("Accept-Ranges", "bytes".to_owned())];
        if let Some(value) = content_range {
            extra.push(("Content-Range", value));
        }
        let written = respond(&mut stream, status, segment_type, &extra, &body);
        let failed = !matches!(status, 200 | 206);
        if written.is_ok() || failed {
            record_segment(session.as_deref(), body.len() as u64, started.elapsed(), failed);
        }
        return written;
    }

    respond(&mut stream, 404, "text/plain", &[], b"not found")
}

/// The VOD endpoint streams bytes. Preserve that property through loopback.
/// Use the bounded prefix path for JPEG-wrapped MPEG-TS.
fn relay_site_segment(
    stream: &mut TcpStream,
    target: &str,
    config: &ProxyConfig,
    range: Option<&str>,
    session: Option<&str>,
    started: Instant,
) -> Option<std::io::Result<()>> {
    relay_site_segment_range(stream, target, config, range, range, session, started)
}

fn relay_site_segment_range(
    stream: &mut TcpStream,
    target: &str,
    config: &ProxyConfig,
    upstream_range: Option<&str>,
    requested_range: Option<&str>,
    session: Option<&str>,
    started: Instant,
) -> Option<std::io::Result<()>> {
    static MEDIA_AGENT: OnceLock<ureq::Agent> = OnceLock::new();
    let agent = MEDIA_AGENT.get_or_init(|| ureq::AgentBuilder::new()
        .redirects(0)
        .timeout_connect(Duration::from_secs(8))
        .timeout_read(Duration::from_secs(10))
        .build());
    let mut request = agent.get(target)
        .set("Authorization", &format!("Bearer {}", config.token))
        .set("User-Agent", &config.ua)
        .set("Accept", "*/*")
        .set("Accept-Encoding", "identity");
    if let Some(range) = upstream_range {
        request = request.set("Range", range);
    }
    let response = match request.call() {
        Ok(response) | Err(ureq::Error::Status(_, response)) => response,
        Err(_) => {
            record_segment(session, 0, started.elapsed(), true);
            return Some(respond(stream, 502, "text/plain", &[
                ("X-MoonTV-Stage", "site-headers".into()),
            ], b"Site media request failed"));
        }
    };
    let status = response.status();
    let upstream = ("X-MoonTV-Upstream-Status", status.to_string());
    if !matches!(status, 200 | 206) {
        record_segment(session, 0, started.elapsed(), true);
        let stage = if (300..400).contains(&status) { "site-redirect" } else { "site-status" };
        let code = if (400..600).contains(&status) { status } else { 502 };
        return Some(respond(stream, code, "text/plain", &[
            upstream, ("X-MoonTV-Stage", stage.into()),
        ], b"Site media response failed"));
    }
    let segment_type = if response.header("Content-Type").is_some_and(|value| value.contains("mp4")) {
        "video/mp4"
    } else {
        "video/mp2t"
    };
    let length = response.header("Content-Length").and_then(|value| value.parse().ok());
    let mut headers = vec![upstream, ("Accept-Ranges", "bytes".into())];
    if let Some(value) = response.header("Content-Range") {
        headers.push(("Content-Range", value.to_owned()));
    }
    let mut reader = response.into_reader();
    let mut prefix = Vec::with_capacity(2);
    if let Err(error) = reader.by_ref().take(2).read_to_end(&mut prefix) {
        let code = match error.kind() {
            std::io::ErrorKind::TimedOut | std::io::ErrorKind::WouldBlock => 504,
            _ => 502,
        };
        record_segment(session, 0, started.elapsed(), true);
        headers.truncate(1);
        headers.push(("X-MoonTV-Stage", "site-first-bytes".into()));
        return Some(respond(stream, code, "text/plain", &headers, b"Site media body unavailable"));
    }
    if prefix.starts_with(&[0xFF, 0xD8]) {
        if status == 206 && upstream_range.is_some() {
            // The upstream range is measured in the wrapped file, not the TS.
            drop(reader);
            return relay_site_segment_range(stream, target, config, None, requested_range, session, started);
        }
        if status != 200 { return None; }
        let range_end = match requested_range {
            None | Some("bytes=0-") => None,
            Some(range) => match range.strip_prefix("bytes=0-").and_then(|end| end.parse::<u64>().ok()) {
                Some(end) => Some(end),
                None => return None,
            },
        };
        headers.truncate(1);
        return Some(relay_masked_site_segment(
            stream,
            reader,
            prefix,
            length,
            requested_range,
            range_end,
            headers,
            session,
            started,
        ));
    }
    headers.push(("X-MoonTV-Stage", "stream".into()));
    if let Err(error) = respond_head(stream, status, segment_type, &headers, length) {
        return Some(Err(error));
    }
    if let Err(error) = stream.write_all(&prefix) {
        return Some(Err(error));
    }
    match std::io::copy(&mut reader, stream) {
        Ok(copied) => {
            if let Err(error) = stream.flush() {
                return Some(Err(error));
            }
            record_segment(session, prefix.len() as u64 + copied, started.elapsed(), false);
            Some(Ok(()))
        }
        // 播放器自己断开不算链路问题：不记样本。
        Err(error) => Some(Err(error)),
    }
}

fn relay_masked_site_segment(
    stream: &mut TcpStream,
    mut reader: impl Read,
    mut prefix: Vec<u8>,
    wrapped_length: Option<u64>,
    requested_range: Option<&str>,
    range_end: Option<u64>,
    mut headers: Vec<(&str, String)>,
    session: Option<&str>,
    started: Instant,
) -> std::io::Result<()> {
    const PREFIX_LIMIT: usize = 4096 + 2 * 188;
    // Stop reading as soon as three TS sync bytes establish the packet start.
    let mut chunk = [0; 512];
    let offset = loop {
        if let Some(offset) = mpeg_ts_offset(&prefix) { break Some(offset); }
        let room = (PREFIX_LIMIT - prefix.len()).min(chunk.len());
        if room == 0 { break None; }
        match reader.read(&mut chunk[..room]) {
            Ok(0) => break None,
            Ok(read) => prefix.extend_from_slice(&chunk[..read]),
            Err(error) => {
                let code = match error.kind() {
                    std::io::ErrorKind::TimedOut | std::io::ErrorKind::WouldBlock => 504,
                    _ => 502,
                };
                headers.push(("X-MoonTV-Stage", "site-masked-prefix".into()));
                record_segment(session, 0, started.elapsed(), true);
                return respond(stream, code, "text/plain", &headers, b"Site media prefix unavailable");
            }
        }
    };
    let Some(offset) = offset else {
        headers.push(("X-MoonTV-Stage", "site-masked-prefix".into()));
        record_segment(session, 0, started.elapsed(), true);
        return respond(stream, 502, "text/plain", &headers, b"Masked media did not contain an MPEG-TS prefix");
    };
    let length = wrapped_length.and_then(|length| length.checked_sub(offset as u64));
    let mut status = 200;
    let mut send_length = length;
    if let Some(total) = length.filter(|total| *total > 0 && requested_range.is_some()) {
        let end = range_end.map_or(total - 1, |end| end.min(total - 1));
        status = 206;
        send_length = Some(end + 1);
        headers.push(("Content-Range", format!("bytes 0-{end}/{total}")));
    }
    headers.push(("Accept-Ranges", "bytes".into()));
    headers.push(("X-MoonTV-Stage", "stream-unmasked".into()));
    respond_head(stream, status, "video/mp2t", &headers, send_length)?;
    let mut data = (&prefix[offset..]).chain(reader);
    let copied = if let Some(length) = send_length {
        std::io::copy(&mut data.take(length), stream)?
    } else {
        std::io::copy(&mut data, stream)?
    };
    stream.flush()?;
    record_segment(session, copied, started.elapsed(), false);
    Ok(())
}

fn fetch(
    target: &str,
    config: &ProxyConfig,
    range: Option<&str>,
) -> std::io::Result<(u16, String, Option<String>, Vec<u8>)> {
    let mut request = ureq::get(target)
        .timeout(Duration::from_secs(10))
        .set("User-Agent", &config.ua)
        .set("Accept", "*/*");
    if is_site_url(target, &config.site) {
        request = request.set("Authorization", &format!("Bearer {}", config.token));
    }
    if let Some(value) = range {
        request = request.set("Range", value);
    }
    let response = match request.call() {
        Ok(response) => response,
        Err(ureq::Error::Status(_, response)) => response,
        Err(_) => {
            return Ok((502, "text/plain".to_owned(), None, b"Upstream media request failed".to_vec()));
        }
    };
    let status = response.status();
    let content_type = response
        .header("content-type")
        .unwrap_or("application/octet-stream")
        .to_owned();
    let content_range = response.header("content-range").map(|value| value.to_owned());
    let mut body = Vec::new();
    if let Err(error) = response.into_reader().read_to_end(&mut body) {
        let status = match error.kind() {
            std::io::ErrorKind::TimedOut | std::io::ErrorKind::WouldBlock => 504,
            _ => 502,
        };
        return Ok((status, "text/plain".to_owned(), None, b"Upstream media read failed".to_vec()));
    }
    Ok((status, content_type, content_range, body))
}

fn is_site_url(target: &str, site: &str) -> bool {
    let (Ok(target), Ok(site)) = (url::Url::parse(target), url::Url::parse(site)) else {
        return false;
    };
    target.origin() == site.origin()
}

fn fetch_image(target: &str, config: &ProxyConfig) -> Option<(String, Vec<u8>)> {
    let mut request = ureq::get(target)
        .set("User-Agent", &config.ua)
        .set("Accept", "image/avif,image/webp,image/*,*/*;q=0.8");
    if is_site_url(target, &config.site) {
        request = request.set("Authorization", &format!("Bearer {}", config.token));
    }
    let referer = referer_for_image(target);
    if !referer.is_empty() {
        request = request.set("Referer", &referer);
    }

    let response = match request.call() {
        Ok(response) => response,
        Err(ureq::Error::Status(_, response)) => response,
        Err(_) => return None,
    };
    if response.status() != 200 {
        return None;
    }
    let content_type = response
        .header("content-type")
        .unwrap_or("image/jpeg")
        .to_owned();
    let mut body = Vec::new();
    response.into_reader().read_to_end(&mut body).ok()?;
    if body.is_empty() {
        return None;
    }
    Some((content_type, body))
}

/// A segment that starts with a JPEG SOI marker is image-masked.
fn is_image_masked(body: &[u8]) -> bool {
    body.len() > 4 && body[0] == 0xFF && body[1] == 0xD8
}

/// Drops the JPEG wrapper and returns the MPEG-TS payload that follows it.
fn strip_image_prefix(body: Vec<u8>) -> Vec<u8> {
    if !is_image_masked(&body) {
        return body;
    }
    match mpeg_ts_offset(&body) {
        Some(offset) => body[offset..].to_vec(),
        None => body,
    }
}

fn mpeg_ts_offset(body: &[u8]) -> Option<usize> {
    const PACKET: usize = 188;
    let limit = body.len().saturating_sub(PACKET * 2).min(4096);
    (0..limit).find(|&index| {
        body[index] == 0x47 && body[index + PACKET] == 0x47 && body[index + PACKET * 2] == 0x47
    })
}

/// Applies a `bytes=start-end` range to an already stripped segment.
fn slice_range(body: Vec<u8>, range: Option<&str>) -> (Vec<u8>, Option<String>) {
    let Some(header) = range.and_then(|value| value.trim().strip_prefix("bytes=")) else {
        return (body, None);
    };
    let Some((start, end)) = header.split_once('-') else {
        return (body, None);
    };
    let Ok(start) = start.trim().parse::<usize>() else {
        return (body, None);
    };
    let end = end
        .trim()
        .parse::<usize>()
        .map(|value| value.min(body.len().saturating_sub(1)))
        .unwrap_or_else(|_| body.len().saturating_sub(1));
    if start >= body.len() || start > end {
        return (body, None);
    }
    let total = body.len();
    let part = body[start..=end].to_vec();
    (part, Some(format!("bytes {start}-{end}/{total}")))
}

fn respond(
    stream: &mut TcpStream,
    status: u16,
    content_type: &str,
    extra: &[(&str, String)],
    body: &[u8],
) -> std::io::Result<()> {
    respond_head(stream, status, content_type, extra, Some(body.len() as u64))?;
    stream.write_all(body)?;
    stream.flush()
}

pub(super) fn respond_head(
    stream: &mut TcpStream,
    status: u16,
    content_type: &str,
    extra: &[(&str, String)],
    length: Option<u64>,
) -> std::io::Result<()> {
    let reason = match status {
        200 => "OK",
        206 => "Partial Content",
        400 => "Bad Request",
        401 => "Unauthorized",
        403 => "Forbidden",
        404 => "Not Found",
        405 => "Method Not Allowed",
        _ => "Error",
    };
    let mut head = format!(
        "HTTP/1.1 {status} {reason}\r\nContent-Type: {content_type}\r\nConnection: close\r\n",
    );
    if let Some(length) = length {
        head.push_str(&format!("Content-Length: {length}\r\n"));
    }
    for (name, value) in extra {
        head.push_str(&format!("{name}: {value}\r\n"));
    }
    head.push_str("\r\n");
    stream.write_all(head.as_bytes())
}

fn absolute(uri: &str, base: &Url) -> String {
    if uri.starts_with("http://") || uri.starts_with("https://") {
        return uri.to_owned();
    }
    base.join(uri)
        .map(|url| url.to_string())
        .unwrap_or_else(|_| uri.to_owned())
}

/// Rewrites every URI in a site-rewritten playlist to the local proxy.
/// Handles plain URIs, EXT-X-MEDIA/KEY/MAP URI attributes and byte ranges
/// (the player turns EXT-X-BYTERANGE into a Range request, which we pass on).
///
/// In an 「自动」 session every segment URI carries that session (`s`): the segment
/// request is the only place the proxy can measure what this session really gets.
fn rewrite_playlist(text: &str, original: &str, _site: &str, port: u16, session: Option<&str>) -> String {
    let base = Url::parse(original).ok();
    let local = |target: &str, playlist: bool| {
        let path = if playlist { "a.m3u8" } else { "b.ts" };
        match session.filter(|_| !playlist) {
            Some(session) => format!(
                "http://127.0.0.1:{}/{}?u={}&s={}",
                port,
                path,
                encode(target),
                encode(session)
            ),
            None => format!(
                "http://127.0.0.1:{}/{}?u={}",
                port,
                path,
                encode(target)
            ),
        }
    };
    let mut output = Vec::new();
    let mut variant = false;
    for line in text.split('\n') {
        let trimmed = line.trim_end_matches('\r');
        if trimmed.starts_with("#EXT-X-MEDIA:")
            || trimmed.starts_with("#EXT-X-KEY:")
            || trimmed.starts_with("#EXT-X-MAP:")
        {
            if let Some(start) = trimmed.find("URI=\"") {
                let rest = &trimmed[start + 5..];
                if let Some(end) = rest.find('"') {
                    let uri = &rest[..end];
                    let target = match &base {
                        Some(base) => absolute(uri, base),
                        None => uri.to_owned(),
                    };
                    let replaced = format!(
                        "{}{}\"{}",
                        &trimmed[..start + 5],
                        local(&target, trimmed.starts_with("#EXT-X-MEDIA:")),
                        &rest[end + 1..]
                    );
                    output.push(replaced);
                    continue;
                }
            }
            output.push(trimmed.to_owned());
            continue;
        }
        if trimmed.starts_with('#') || trimmed.trim().is_empty() {
            if trimmed.starts_with("#EXT-X-STREAM-INF:") { variant = true; }
            output.push(trimmed.to_owned());
            continue;
        }
        let target = match &base {
            Some(base) => absolute(trimmed.trim(), base),
            None => trimmed.trim().to_owned(),
        };
        output.push(local(&target, variant));
        variant = false;
    }
    output.join("\n")
}

/// Picks the Referer an image host expects: Douban CDNs want
/// movie.douban.com, Bangumi wants bgm.tv, everything else its own origin.
fn referer_for_image(target: &str) -> String {
    let url = match Url::parse(target) {
        Ok(url) => url,
        Err(_) => return String::new(),
    };
    let host = url.host_str().unwrap_or("");
    if host.contains("douban") {
        return "https://movie.douban.com/".to_owned();
    }
    if host.contains("bgm.tv") || host.contains("bangumi") {
        return "https://bgm.tv/".to_owned();
    }
    let origin = url.origin().ascii_serialization();
    if origin == "null" {
        String::new()
    } else {
        format!("{}/", origin)
    }
}

#[cfg(test)]
mod tests {
    use super::{
        adaptive_step, lowest_rung, qualifies_for_upgrade, referer_for_image, rewrite_playlist, rungs,
        variants, Ladder, Rung, SegmentSample, Session, SHIFT_COOLDOWN, UP_STREAK,
    };

    #[test]
    fn referer_matches_source_host() {
        assert_eq!(
            referer_for_image("https://img9.doubanio.com/view/photo/s_ratio_poster/public/p1.jpg"),
            "https://movie.douban.com/"
        );
        assert_eq!(
            referer_for_image("https://lain.bgm.tv/pic/cover/l/1.jpg"),
            "https://bgm.tv/"
        );
        assert_eq!(
            referer_for_image("https://cdn.example.com/poster/x.jpg"),
            "https://cdn.example.com/"
        );
    }

    #[test]
    fn cast_and_phone_choose_the_same_media_path() {
        let file = "https://example.invalid/movie.mp4?sig=fixture";
        for source in ["directplay", "live", "web-live", "offline-download"] {
            assert!(super::direct_file(source, file));
            assert!(!super::direct_file(source, "https://example.invalid/media.M3U8?x=1"));
        }
        assert!(!super::direct_file("catalogue", file));
        let root = super::playback_source(3210, file, Some(2));
        assert_eq!(super::query_value(&root, "u").as_deref(), Some(file));
        assert_eq!(super::query_value(&root, "q").as_deref(), Some("2"));
        // 「自动」不带 `q`：档位由代理按这条会话的实测吞吐选。
        let auto = super::playback_source(3210, file, None);
        assert_eq!(super::query_value(&auto, "u").as_deref(), Some(file));
        assert_eq!(super::query_value(&auto, "q"), None);
    }

    #[test]
    fn rewrites_plain_and_tag_uris() {
        let text = "#EXTM3U\n#EXT-X-MEDIA:TYPE=AUDIO,URI=\"audio/a.m3u8\"\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXT-X-BYTERANGE:1000@0\nseg-1.ts\nhttps://cdn.example.com/seg-2.ts\n";
        let out = rewrite_playlist(
            text,
            "https://cdn.example.com/play/index.m3u8",
            "https://tv.example.com",
            4567,
            None,
        );
        assert!(out.contains("URI=\"http://127.0.0.1:4567/a.m3u8?u=https%3A%2F%2Fcdn.example.com%2Fplay%2Faudio%2Fa.m3u8\""));
        assert!(out.contains("URI=\"http://127.0.0.1:4567/b.ts?u=https%3A%2F%2Fcdn.example.com%2Fplay%2Finit.mp4\""));
        assert!(out.contains("#EXT-X-BYTERANGE:1000@0"));
        assert!(out.contains("http://127.0.0.1:4567/b.ts?u=https%3A%2F%2Fcdn.example.com%2Fplay%2Fseg-1.ts"));
        assert!(out.contains("http://127.0.0.1:4567/b.ts?u=https%3A%2F%2Fcdn.example.com%2Fseg-2.ts"));
        // 固定码率的会话不记实测吞吐，分片 URL 不带 `s`。
        assert!(!out.contains("&s="));
    }

    #[test]
    fn auto_segments_carry_their_session() {
        let text = "#EXTM3U\n#EXT-X-MAP:URI=\"init.mp4\"\nseg-1.ts\n";
        let session = "https://tv.example.com/api/proxy-m3u8?url=abc";
        let out = rewrite_playlist(
            text,
            "https://cdn.example.com/play/720p/index.m3u8",
            "https://tv.example.com",
            4567,
            Some(session),
        );
        let encoded = "https%3A%2F%2Ftv.example.com%2Fapi%2Fproxy-m3u8%3Furl%3Dabc";
        assert!(out.contains(&format!("b.ts?u=https%3A%2F%2Fcdn.example.com%2Fplay%2F720p%2Fseg-1.ts&s={encoded}")));
        assert!(out.contains(&format!("b.ts?u=https%3A%2F%2Fcdn.example.com%2Fplay%2F720p%2Finit.mp4&s={encoded}")));
    }

    fn ladder(bandwidths: &[u32]) -> Vec<Rung> {
        bandwidths.iter().map(|bandwidth| Rung { bandwidth: *bandwidth, height: 0 }).collect()
    }

    fn sample(bits_per_second: u64) -> SegmentSample {
        SegmentSample { bits_per_second, failed: false }
    }

    #[test]
    fn the_master_playlist_keeps_each_bandwidth() {
        let text = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360\nlow/index.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=5000000,RESOLUTION=1920x1080\nhigh/index.m3u8\n";
        let list = variants(text, "https://cdn.example.com/play/master.m3u8");
        assert_eq!(list.len(), 2);
        assert_eq!(list[0].label, "360p");
        assert_eq!(list[0].bandwidth, 800_000);
        assert_eq!(list[1].bandwidth, 5_000_000);
        assert_eq!(list[1].url, "https://cdn.example.com/play/high/index.m3u8");
        assert_eq!(lowest_rung(&rungs(&list)), 0);
    }

    #[test]
    fn auto_starts_at_the_lowest_bitrate() {
        assert_eq!(lowest_rung(&ladder(&[800_000, 2_500_000, 5_000_000])), 0);
        // 选档不依赖主清单的顺序：降序的主清单最低档在最后。
        assert_eq!(lowest_rung(&ladder(&[5_000_000, 2_500_000, 800_000])), 2);
        assert_eq!(lowest_rung(&ladder(&[])), 0);
        // 缺 BANDWIDTH 时按分辨率估：480p 比 720p 低。
        let estimated = [
            Rung { bandwidth: 0, height: 720 },
            Rung { bandwidth: 0, height: 1080 },
            Rung { bandwidth: 0, height: 480 },
        ];
        assert_eq!(lowest_rung(&estimated), 2);
    }

    #[test]
    fn one_fast_segment_does_not_upgrade() {
        let list = ladder(&[800_000, 2_500_000, 5_000_000]);
        let state = adaptive_step(&list, Ladder::default(), Some(sample(9_000_000)));
        assert_eq!(state.index, 0, "一次快的分片不够，要连续达标");
        assert_eq!(state.streak, 1);
    }

    #[test]
    fn sustained_headroom_upgrades_one_rung_at_a_time() {
        let list = ladder(&[800_000, 2_500_000, 5_000_000]);
        let mut state = Ladder::default();
        for _ in 0..UP_STREAK {
            state = adaptive_step(&list, state, Some(sample(9_000_000)));
        }
        assert_eq!(state.index, 1, "连续达标升一档");
        assert_eq!(state.cooldown, SHIFT_COOLDOWN, "升档后要冷却");
        // 冷却期内继续达标也不连升。
        state = adaptive_step(&list, state, Some(sample(9_000_000)));
        assert_eq!(state.index, 1);
    }

    /// 升档判据本身的边界：两条下界取更严者，阈值恰好相等算达标。
    #[test]
    fn the_qualifying_sample_needs_both_headroom_and_the_next_rung() {
        let list = ladder(&[800_000, 2_500_000, 5_000_000]);
        // 下一档 2.5Mbps 比当前档的 150%（1.2Mbps）更严：门槛就是 2.5Mbps。
        assert!(qualifies_for_upgrade(&list, 0, 2_500_000), "恰好等于下一档码率算达标（>=）");
        assert!(!qualifies_for_upgrade(&list, 0, 2_499_999), "差 1 bit/s 就不算达标");
        assert!(!qualifies_for_upgrade(&list, 0, 1_500_000), "过了 150% 当前档，但喂不动下一档");
        assert!(qualifies_for_upgrade(&list, 1, 5_000_000), "中间档：下一档 5Mbps");
        assert!(!qualifies_for_upgrade(&list, 2, 900_000_000), "最高档没有下一档，永远不达标");
        // 「当前档 × 余量」更严时同样生效：下一档只高一点点。
        let tight = ladder(&[800_000, 1_000_000]);
        assert!(!qualifies_for_upgrade(&tight, 0, 1_000_000), "够下一档但不足当前档的 150%");
        assert!(qualifies_for_upgrade(&tight, 0, 1_200_000), "恰好 150% 当前档算达标");
    }

    /// 两条只够当前档 + 一条达到当前档 150%：不升档，streak 不得被前两条累加。
    #[test]
    fn two_samples_that_only_fit_the_current_rung_do_not_accumulate() {
        let list = ladder(&[800_000, 2_500_000, 5_000_000]);
        let mut state = Ladder::default();
        state = adaptive_step(&list, state, Some(sample(900_000)));
        assert_eq!(state, Ladder { index: 0, streak: 0, cooldown: 0 }, "只够当前档不算达标");
        state = adaptive_step(&list, state, Some(sample(900_000)));
        assert_eq!(state.streak, 0, "不达标样本不累加 streak");
        // 第三条达到当前档的 150%（1.2Mbps），但依旧喂不动下一档 2.5Mbps。
        state = adaptive_step(&list, state, Some(sample(1_400_000)));
        assert_eq!(state.index, 0, "前两条不算数，第三条单独也不够连续达标");
        assert_eq!(state.streak, 0);
        assert_eq!(state.cooldown, 0, "没换过档就不进冷却期");
    }

    /// 连续 3 条都达标（按新判据：能喂动下一档并有余量）。
    #[test]
    fn three_qualifying_samples_in_a_row_upgrade_one_rung() {
        let list = ladder(&[800_000, 2_500_000, 5_000_000]);
        let mut state = Ladder::default();
        for counted in 1..UP_STREAK {
            state = adaptive_step(&list, state, Some(sample(3_000_000)));
            assert_eq!(state.index, 0);
            assert_eq!(state.streak, counted);
        }
        state = adaptive_step(&list, state, Some(sample(3_000_000)));
        assert_eq!(
            state,
            Ladder { index: 1, streak: 0, cooldown: SHIFT_COOLDOWN },
            "连续达标只升一档，并清 streak、进冷却"
        );
    }

    /// 达标 2 条 + 夹 1 条不达标 + 再达标 1 条：不升档，streak 归零后重新计数。
    #[test]
    fn a_sample_below_the_bar_resets_the_streak_to_zero() {
        let list = ladder(&[800_000, 2_500_000, 5_000_000]);
        let mut state = Ladder::default();
        state = adaptive_step(&list, state, Some(sample(3_000_000)));
        state = adaptive_step(&list, state, Some(sample(3_000_000)));
        assert_eq!(state.streak, 2);
        state = adaptive_step(&list, state, Some(sample(1_000_000)));
        assert_eq!(state, Ladder { index: 0, streak: 0, cooldown: 0 }, "只够当前档：不达标就归零");
        state = adaptive_step(&list, state, Some(sample(3_000_000)));
        assert_eq!(state.index, 0, "归零后只有一条达标，不升档");
        assert_eq!(state.streak, 1, "从零重新数");
    }

    /// 缺陷 2 的回归：当前档有余量（≥150% 当前档）但低于下一档码率 → 不升档。
    #[test]
    fn headroom_over_the_current_rung_alone_does_not_upgrade() {
        // 800kbps 的档跑出 2.0Mbps：是当前档的 250%，但下一档要 2.5Mbps。
        let list = ladder(&[800_000, 2_500_000, 5_000_000]);
        let mut state = Ladder::default();
        for _ in 0..(UP_STREAK * 3) {
            state = adaptive_step(&list, state, Some(sample(2_000_000)));
        }
        assert_eq!(state.index, 0, "喂不动下一档就不升，否则升上去就饿死");
        assert_eq!(state.streak, 0, "不达标样本不累计");
    }

    /// 最高档 + 达标样本：停在最高档、无 panic、streak 不无意义增长。
    #[test]
    fn the_top_rung_does_not_upgrade_and_does_not_count() {
        let list = ladder(&[800_000, 2_500_000]);
        let mut state = Ladder { index: 1, streak: 0, cooldown: 0 };
        for _ in 0..10 {
            state = adaptive_step(&list, state, Some(sample(90_000_000)));
            assert_eq!(state.index, 1, "最高档不升档");
            assert_eq!(state.streak, 0, "没有下一档就不累计 streak");
        }
        assert_eq!(state.cooldown, 0);
    }

    /// 冷却期内的达标样本：不累计、不升档。
    #[test]
    fn qualifying_samples_during_cooldown_do_not_accumulate() {
        let list = ladder(&[800_000, 2_500_000, 5_000_000]);
        let mut state = Ladder { index: 0, streak: 0, cooldown: SHIFT_COOLDOWN };
        for remaining in (0..SHIFT_COOLDOWN).rev() {
            state = adaptive_step(&list, state, Some(sample(9_000_000)));
            assert_eq!(state.index, 0, "冷却期内不升档");
            assert_eq!(state.streak, 0, "冷却期内不攒升档证据");
            assert_eq!(state.cooldown, remaining);
        }
        state = adaptive_step(&list, state, Some(sample(9_000_000)));
        assert_eq!(state.streak, 1, "冷却期过后重新开始计数");
    }

    #[test]
    fn a_rung_that_barely_fits_is_not_abandoned_for_a_higher_one() {
        // 2.5 Mbps 的档跑出 2.6 Mbps：够播，但没有 1.5 倍余量，不该升。
        let list = ladder(&[800_000, 2_500_000, 5_000_000]);
        let mut state = Ladder { index: 1, streak: 0, cooldown: 0 };
        for _ in 0..10 {
            state = adaptive_step(&list, state, Some(sample(2_600_000)));
        }
        assert_eq!(state.index, 1);
    }

    #[test]
    fn a_timeout_drops_one_rung_at_once() {
        let list = ladder(&[800_000, 2_500_000, 5_000_000]);
        let state = Ladder { index: 2, streak: 3, cooldown: 0 };
        let failed = SegmentSample { bits_per_second: 0, failed: true };
        let state = adaptive_step(&list, state, Some(failed));
        assert_eq!(state, Ladder { index: 1, streak: 0, cooldown: SHIFT_COOLDOWN }, "超时立刻降一档、清 streak、进冷却");
    }

    #[test]
    fn low_throughput_drops_a_rung_but_not_during_cooldown() {
        let list = ladder(&[800_000, 2_500_000, 5_000_000]);
        let state = Ladder { index: 2, streak: 0, cooldown: 0 };
        let state = adaptive_step(&list, state, Some(sample(500_000)));
        assert_eq!(state.index, 1, "喂不动当前档位就降一档");
        let cooled = adaptive_step(&list, state, Some(sample(500_000)));
        assert_eq!(cooled.index, 1, "冷却期内不连降，避免抖动");
        assert_eq!(cooled.cooldown, SHIFT_COOLDOWN - 1);
    }

    #[test]
    fn the_ladder_stays_inside_the_list() {
        let list = ladder(&[800_000, 2_500_000]);
        assert_eq!(adaptive_step(&list, Ladder::default(), Some(sample(0))).index, 0, "最低档不再降");
        let clamped = adaptive_step(&list, Ladder { index: 9, ..Ladder::default() }, Some(sample(9_000_000)));
        assert_eq!(clamped.index, 1, "越界下标夹回最高档");
        let mut top = Ladder { index: 1, streak: 0, cooldown: 0 };
        for _ in 0..10 {
            top = adaptive_step(&list, top, Some(sample(90_000_000)));
        }
        assert_eq!(top.index, 1, "最高档不再升");
        assert_eq!(adaptive_step(&[], Ladder::default(), Some(sample(1))), Ladder::default());
    }

    #[test]
    fn an_external_restart_returns_to_the_lowest_rung() {
        let plan = ladder(&[800_000, 2_500_000, 5_000_000]);
        let mut session = Session::new("https://tv.example.com/api/proxy-m3u8?url=x", plan);
        // 第一次播放：起播最低档，服务第 0 档。
        assert_eq!(session.serve(session.ladder.index), 0);
        session.restart(Some(1));
        // 推荐的换档：上次服务第 0 档，现在档位已经升到第 2 档，代次变了也不重置。
        session.ladder = Ladder { index: 2, streak: 0, cooldown: SHIFT_COOLDOWN };
        session.restart(Some(2));
        assert_eq!(session.ladder.index, 2, "推荐换档后的重载不重置");
        assert_eq!(session.serve(session.ladder.index), 2);
        // 档位没变而代次变了：重试/定位这类外部重启，回到最低档。
        session.restart(Some(3));
        assert_eq!(session.ladder.index, 0);
    }
}
