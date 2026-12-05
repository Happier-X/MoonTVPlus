//! Batch 10: in-app download of a new release, verified, handed to the
//! system installer.
//!
//! `latest.json` pins the APK by size and SHA-256, both taken from the
//! release asset our build workflow signed and checked, so a file that
//! matches them is byte for byte that artifact. The download streams into
//! the app's data directory (`<filesDir>/nsh/<app>` on Android, served by
//! the runtime's `FilesProvider`), which is what lets `open_path` hand it to
//! the installer as a `content:` URI.
use super::*;
use sha2::{Digest, Sha256};
use std::io::{BufWriter, Read, Write};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

/// How often the engine thread copies the worker's state into the signal.
const TICK: Duration = Duration::from_millis(150);

#[derive(Clone, PartialEq)]
pub enum State {
    Idle,
    Running { done: u64, total: u64 },
    Verifying,
    /// The downloaded file, ready for the installer.
    Ready(String),
    Failed(String),
    Cancelled,
}

#[derive(Clone)]
pub struct Download {
    state: Signal<State>,
    /// What the download thread writes: it runs off the engine thread, where
    /// writing a signal panics. The engine thread copies it into `state`.
    shared: Arc<Mutex<State>>,
    cancel: Arc<AtomicBool>,
}

impl Download {
    pub fn new() -> Self {
        Self {
            state: signal(State::Idle),
            shared: Arc::new(Mutex::new(State::Idle)),
            cancel: Arc::new(AtomicBool::new(false)),
        }
    }

    pub fn state(&self) -> Signal<State> {
        self.state.clone()
    }

    fn is_busy(&self) -> bool {
        matches!(self.state.get_untracked(), State::Running { .. } | State::Verifying)
    }

    pub fn reset(&self) -> bool {
        if self.is_busy() {
            return false;
        }
        self.cancel.store(false, Ordering::Relaxed);
        *self.shared.lock().unwrap() = State::Idle;
        self.state.set(State::Idle);
        true
    }

    fn fail(&self, message: String) {
        *self.shared.lock().unwrap() = State::Failed(message.clone());
        self.state.set(State::Failed(message));
    }

    pub fn cancel(&self) {
        self.cancel.store(true, Ordering::Relaxed);
    }

    pub fn start(
        &self,
        version: String,
        url: String,
        size: Option<u64>,
        sha256: String,
        version_code: Option<i64>,
    ) {
        if self.is_busy() {
            return;
        }
        if url.is_empty() {
            self.fail("这个版本没有下载地址".to_owned());
            return;
        }
        if let Some(code) = version_code {
            if code <= update::local_build() {
                self.fail(format!("版本号未递增（{code}），已中止"));
                return;
            }
        }
        // Read here, on the engine thread: the app's data directory is
        // reactive state, and the download runs off this thread.
        let Some(dir) = data_dir().map(|root| root.join("updates")) else {
            self.fail("这个平台没有可写的应用目录".to_owned());
            return;
        };
        self.cancel.store(false, Ordering::Relaxed);
        *self.shared.lock().unwrap() = State::Running {
            done: 0,
            total: size.unwrap_or(0),
        };
        self.state.set(State::Running {
            done: 0,
            total: size.unwrap_or(0),
        });
        let shared = self.shared.clone();
        let cancel = self.cancel.clone();
        thread::spawn(move || fetch(dir, version, url, size, sha256, shared, cancel));
        let shared = self.shared.clone();
        let state = self.state;
        bg(async move {
            // A copy is made only when it says something new: the dialog is
            // rebuilt by the change, not by the tick.
            let mut shown = State::Running { done: 0, total: size.unwrap_or(0) };
            loop {
                timer(TICK).await;
                let snapshot = shared.lock().unwrap().clone();
                let finished = matches!(
                    snapshot,
                    State::Ready(_) | State::Failed(_) | State::Cancelled
                );
                if snapshot != shown {
                    shown = snapshot.clone();
                    state.set(snapshot);
                }
                if finished {
                    break;
                }
            }
        });
    }

    /// Hands the checked file to the system installer; reports a refusal.
    pub fn install(&self, path: String) {
        let this = self.clone();
        bg(async move {
            if open_path(path).await.is_err() {
                this.fail("系统没有接住安装请求，请到下载页手动安装".to_owned());
            }
        });
    }
}

/// The GitHub Release asset through a public mirror: the same bytes the site
/// serves, for when the site's own path to Cloudflare stalls. The tag and the
/// asset name follow the release workflow, so the version alone builds the URL.
fn mirrored(version: &str) -> String {
    format!(
        "https://gh-proxy.com/https://github.com/Happier-X/MoonTVPlus/releases/download/client-v{version}/moontvplus-phone-{version}-release-signed.apk"
    )
}

/// The download itself, off the engine thread: it writes `shared` only. The
/// site is tried first, then the mirror; both are checked the same way.
fn fetch(
    dir: std::path::PathBuf,
    version: String,
    url: String,
    size: Option<u64>,
    sha256: String,
    shared: Arc<Mutex<State>>,
    cancel: Arc<AtomicBool>,
) {
    let failed = |message: String| *shared.lock().unwrap() = State::Failed(message);
    if let Err(error) = std::fs::create_dir_all(&dir) {
        return failed(format!("无法创建下载目录：{error}"));
    }
    let path = dir.join(format!("moontvplus-{version}.apk"));
    let sha256 = sha256.trim();
    if !sha256.is_empty() {
        if let Ok(mut file) = std::fs::File::open(&path) {
            *shared.lock().unwrap() = State::Verifying;
            let mut hasher = Sha256::new();
            let cached = std::io::copy(&mut file, &mut hasher);
            if cancel.load(Ordering::Relaxed) {
                *shared.lock().unwrap() = State::Cancelled;
                return;
            }
            if cached.is_ok_and(|bytes| size.filter(|size| *size > 0).is_none_or(|size| size == bytes))
                && format!("{:x}", hasher.finalize()).eq_ignore_ascii_case(sha256)
            {
                *shared.lock().unwrap() = State::Ready(path.to_string_lossy().into_owned());
                return;
            }
            *shared.lock().unwrap() = State::Running { done: 0, total: size.unwrap_or(0) };
        }
    }
    let mut last = String::new();
    for target in [url, mirrored(&version)] {
        let digest = match retrieve(&target, &path, size, &shared, &cancel) {
            Ok(digest) => digest,
            Err(message) => {
                if matches!(*shared.lock().unwrap(), State::Cancelled) {
                    return;
                }
                last = message;
                continue;
            }
        };
        *shared.lock().unwrap() = State::Verifying;
        if !sha256.is_empty() && !digest.eq_ignore_ascii_case(sha256) {
            let _ = std::fs::remove_file(&path);
            last = "校验失败（SHA-256 不一致）".to_owned();
            continue;
        }
        *shared.lock().unwrap() = State::Ready(path.to_string_lossy().into_owned());
        return;
    }
    failed(last);
}

/// Streams `target` into `path`, returning its SHA-256; cancelled through
/// `cancel`, and rejected when the body is not `size` bytes.
fn retrieve(
    target: &str,
    path: &std::path::Path,
    size: Option<u64>,
    shared: &Arc<Mutex<State>>,
    cancel: &Arc<AtomicBool>,
) -> Result<String, String> {
    // Bounded, because a stalled connection otherwise never ends the
    // attempt and the mirror below is never tried.
    let agent = ureq::AgentBuilder::new()
        .timeout_connect(Duration::from_secs(10))
        .timeout_read(Duration::from_secs(30))
        .build();
    let response = match agent.get(target).call() {
        Ok(response) => response,
        Err(ureq::Error::Status(code, _)) => return Err(format!("下载失败（HTTP {code}）")),
        Err(error) => return Err(format!("下载失败：{error}")),
    };
    let total = size.unwrap_or_else(|| {
        response
            .header("Content-Length")
            .and_then(|value| value.parse().ok())
            .unwrap_or(0)
    });
    *shared.lock().unwrap() = State::Running { done: 0, total };
    let mut writer = BufWriter::with_capacity(
        64 * 1024,
        std::fs::File::create(path).map_err(|error| format!("无法写入下载文件：{error}"))?,
    );
    let mut reader = response.into_reader();
    let mut hasher = Sha256::new();
    let mut buffer = vec![0u8; 64 * 1024];
    let mut done = 0u64;
    let mut tick = Instant::now();
    loop {
        if cancel.load(Ordering::Relaxed) {
            drop(writer);
            let _ = std::fs::remove_file(path);
            *shared.lock().unwrap() = State::Cancelled;
            return Err("已取消".to_owned());
        }
        let read = reader
            .read(&mut buffer)
            .map_err(|error| format!("下载中断：{error}"))?;
        if read == 0 {
            break;
        }
        writer
            .write_all(&buffer[..read])
            .map_err(|error| format!("写入失败：{error}"))?;
        hasher.update(&buffer[..read]);
        done += read as u64;
        if tick.elapsed() >= TICK {
            *shared.lock().unwrap() = State::Running { done, total };
            tick = Instant::now();
        }
    }
    writer
        .flush()
        .map_err(|error| format!("写入失败：{error}"))?;
    drop(writer);
    if let Some(size) = size.filter(|size| *size > 0) {
        if done != size {
            let _ = std::fs::remove_file(path);
            return Err(format!("大小不符（{done} / {size} 字节）"));
        }
    }
    Ok(hasher
        .finalize()
        .iter()
        .map(|byte| format!("{byte:02x}"))
        .collect())
}

/// `12.3 MB`, for the progress line.
pub fn human(bytes: u64) -> String {
    format!("{:.1} MB", bytes as f64 / (1024.0 * 1024.0))
}
