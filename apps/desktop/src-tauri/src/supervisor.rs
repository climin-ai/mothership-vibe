//! Sidecar supervisor.
//!
//! Spawns the Go API sidecar (`vibe-server`) on a random loopback port with a
//! per-launch bearer token passed via environment **and** stdin, keeps the
//! stdin pipe open as a liveness signal, health-polls `GET /api/v1/health`,
//! restarts the sidecar after an unexpected exit (bounded: 3 restarts within
//! 60 seconds, 2 second cooldown) and kills it on app exit.

use std::fmt::Write as _;
use std::io::{Read, Write};
use std::net::{TcpListener, TcpStream};
use std::path::PathBuf;
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::atomic::{AtomicBool, AtomicU32, Ordering};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

use serde::Serialize;

use crate::keyring::MasterKey;

const MAX_RESTARTS_PER_WINDOW: usize = 3;
const RESTART_WINDOW: Duration = Duration::from_secs(60);
const RESTART_COOLDOWN: Duration = Duration::from_secs(2);
const HEALTH_TIMEOUT: Duration = Duration::from_secs(15);
const HEALTH_POLL_INTERVAL: Duration = Duration::from_millis(100);

/// Static configuration for the Go sidecar.
#[derive(Debug, Clone)]
pub struct SidecarConfig {
    pub binary: PathBuf,
    pub data_dir: PathBuf,
    pub config_dir: PathBuf,
    pub log_level: String,
    /// First-boot provider defaults. Climin AI Gateway is the default provider.
    pub default_provider_url: String,
    pub default_model: String,
    /// PATH captured from the user's login shell at startup, so tools such as
    /// `git` and `rg` resolve even when the app is launched from a desktop
    /// launcher (which does not inherit the interactive shell environment).
    pub login_path: Option<String>,
}

pub const DEFAULT_PROVIDER_URL: &str = "https://api.climin.ai/v1";
pub const DEFAULT_MODEL: &str = "climin/code-fast";

impl SidecarConfig {
    /// Resolve paths from the environment and XDG defaults.
    pub fn from_env(resource_dir: Option<PathBuf>) -> Self {
        let home = std::env::var("HOME").unwrap_or_else(|_| "/tmp".to_string());

        let data_dir = std::env::var("VIBE_DATA_DIR")
            .ok()
            .filter(|v| !v.trim().is_empty())
            .map(|v| expand_home(&v, &home))
            .unwrap_or_else(|| PathBuf::from(&home).join(".local/share/mothership-vibe"));

        let config_dir = std::env::var("VIBE_CONFIG_DIR")
            .ok()
            .filter(|v| !v.trim().is_empty())
            .map(|v| expand_home(&v, &home))
            .unwrap_or_else(|| PathBuf::from(&home).join(".config/mothership-vibe"));

        let log_level = std::env::var("VIBE_LOG_LEVEL")
            .ok()
            .filter(|v| !v.trim().is_empty())
            .unwrap_or_else(|| "info".to_string());

        let default_provider_url = std::env::var("VIBE_DEFAULT_PROVIDER_URL")
            .ok()
            .filter(|v| !v.trim().is_empty())
            .unwrap_or_else(|| DEFAULT_PROVIDER_URL.to_string());

        let default_model = std::env::var("VIBE_DEFAULT_MODEL")
            .ok()
            .filter(|v| !v.trim().is_empty())
            .unwrap_or_else(|| DEFAULT_MODEL.to_string());

        let login_path = capture_login_shell_path();

        Self {
            binary: resolve_binary(resource_dir),
            data_dir,
            config_dir,
            log_level,
            default_provider_url,
            default_model,
            login_path,
        }
    }
}

fn expand_home(path: &str, home: &str) -> PathBuf {
    if let Some(rest) = path.strip_prefix("~/") {
        PathBuf::from(home).join(rest)
    } else if path == "~" {
        PathBuf::from(home)
    } else {
        PathBuf::from(path)
    }
}

/// Locate the Go sidecar binary:
/// 1. `VIBE_API_BIN` override,
/// 2. dev build at `apps/server-go/bin/vibe-server`,
/// 3. bundled resource `vibe-server` next to the app resources.
fn resolve_binary(resource_dir: Option<PathBuf>) -> PathBuf {
    if let Ok(p) = std::env::var("VIBE_API_BIN") {
        if !p.trim().is_empty() {
            return PathBuf::from(p);
        }
    }
    let dev = PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../../server-go/bin/vibe-server");
    if dev.exists() {
        return dev;
    }
    if let Some(dir) = resource_dir {
        let bundled = dir.join("vibe-server");
        if bundled.exists() {
            return bundled;
        }
    }
    dev
}

#[derive(Debug, Clone, Serialize)]
pub struct SidecarInfo {
    pub running: bool,
    pub port: Option<u16>,
    pub restarts: u32,
    pub last_error: Option<String>,
}

struct Inner {
    child: Option<Child>,
    stdin: Option<ChildStdin>,
    port: Option<u16>,
    token: Option<String>,
    last_error: Option<String>,
}

pub struct Supervisor {
    cfg: SidecarConfig,
    inner: Mutex<Inner>,
    stopping: AtomicBool,
    restarts: AtomicU32,
    restart_times: Mutex<Vec<Instant>>,
    /// Master key from the OS keyring, loaded once when the monitor starts.
    master_key: Mutex<Option<MasterKey>>,
}

impl Supervisor {
    pub fn new(cfg: SidecarConfig) -> Arc<Self> {
        Arc::new(Self {
            cfg,
            inner: Mutex::new(Inner {
                child: None,
                stdin: None,
                port: None,
                token: None,
                last_error: None,
            }),
            stopping: AtomicBool::new(false),
            restarts: AtomicU32::new(0),
            restart_times: Mutex::new(Vec::new()),
            master_key: Mutex::new(None),
        })
    }

    /// Start the monitor thread that owns the sidecar lifecycle.
    pub fn start(self: &Arc<Self>) {
        let sup = Arc::clone(self);
        thread::Builder::new()
            .name("sidecar-supervisor".into())
            .spawn(move || sup.monitor_loop())
            .expect("spawn supervisor thread");
    }

    /// Current state, exposed to the SPA through a Tauri command.
    pub fn info(&self) -> SidecarInfo {
        let inner = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        let running = inner.child.is_some() && !self.stopping.load(Ordering::SeqCst);
        SidecarInfo {
            running,
            port: inner.port,
            restarts: self.restarts.load(Ordering::SeqCst),
            last_error: inner.last_error.clone(),
        }
    }

    /// Base URL and bearer token of the running sidecar, if it is up.
    pub fn endpoint(&self) -> Option<(String, String)> {
        let inner = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        match (&inner.port, &inner.token) {
            (Some(port), Some(token)) if inner.child.is_some() => {
                Some((format!("http://127.0.0.1:{port}"), token.clone()))
            }
            _ => None,
        }
    }

    /// The data directory handed to the sidecar.
    pub fn data_dir(&self) -> &std::path::Path {
        &self.cfg.data_dir
    }

    /// Stop the sidecar and prevent any further restarts. Idempotent.
    pub fn shutdown(&self) {
        self.stopping.store(true, Ordering::SeqCst);
        self.kill_current();
    }

    fn monitor_loop(self: Arc<Self>) {
        // Load (or create on first boot) the master key from the OS keyring.
        // On failure the app fails closed: the sidecar starts without a key
        // and `GET /api/v1/system` reports keyring.available = false.
        match crate::keyring::get_or_create_master_key() {
            Ok(key) => {
                eprintln!("[supervisor] master key loaded from keyring");
                *self.master_key.lock().unwrap_or_else(|e| e.into_inner()) = Some(key);
            }
            Err(err) => {
                eprintln!("[supervisor] keyring unavailable — encrypted secrets disabled: {err}");
            }
        }

        while !self.stopping.load(Ordering::SeqCst) {
            match self.spawn_once() {
                Ok(port) => {
                    if self.wait_healthy(port) {
                        self.wait_for_exit();
                    } else if !self.stopping.load(Ordering::SeqCst) {
                        self.set_error(format!("sidecar did not become healthy on port {port}"));
                        self.kill_current();
                    }
                }
                Err(err) => {
                    self.set_error(format!("spawn failed: {err}"));
                }
            }

            if self.stopping.load(Ordering::SeqCst) {
                break;
            }
            if !self.allow_restart() {
                self.set_error("sidecar crashed too often (restart limit reached)".into());
                break;
            }
            // Cooldown before restarting, but stay responsive to shutdown.
            let cooldown_end = Instant::now() + RESTART_COOLDOWN;
            while Instant::now() < cooldown_end && !self.stopping.load(Ordering::SeqCst) {
                thread::sleep(Duration::from_millis(50));
            }
        }
    }

    fn spawn_once(&self) -> std::io::Result<u16> {
        let port = pick_free_port()?;
        let token = generate_token();

        let mut cmd = Command::new(&self.cfg.binary);
        if let Some(path) = &self.cfg.login_path {
            cmd.env("PATH", path);
        }
        cmd.env("VIBE_API_HOST", "127.0.0.1")
            .env("VIBE_API_PORT", port.to_string())
            .env("VIBE_API_TOKEN", &token)
            .env("VIBE_DATA_DIR", &self.cfg.data_dir)
            .env("VIBE_CONFIG_DIR", &self.cfg.config_dir)
            .env("VIBE_LOG_LEVEL", &self.cfg.log_level)
            .env("VIBE_DEFAULT_PROVIDER_URL", &self.cfg.default_provider_url)
            .env("VIBE_DEFAULT_MODEL", &self.cfg.default_model)
            .env("VIBE_STDIN_LIVENESS", "1")
            .stdin(Stdio::piped())
            .stdout(Stdio::null())
            .stderr(Stdio::inherit());

        let mut child = cmd.spawn()?;

        // Hand the token over stdin as well (P0.5 reads it from here), then
        // keep the pipe open as the liveness signal: when this process exits
        // the write end closes and the sidecar sees EOF on stdin.
        let (mk_hex, mk_created_at) = {
            let guard = self.master_key.lock().unwrap_or_else(|e| e.into_inner());
            match guard.as_ref() {
                Some(mk) => (mk.hex.clone(), mk.created_at.clone()),
                None => (String::new(), String::new()),
            }
        };
        let bootstrap = serde_json::json!({
            "token": token,
            "master_key": mk_hex,
            "master_key_created_at": mk_created_at,
        })
        .to_string();
        let stdin = child.stdin.take().map(|mut stdin| {
            let _ = writeln!(stdin, "{bootstrap}");
            let _ = stdin.flush();
            stdin
        });

        {
            let mut inner = self.inner.lock().unwrap_or_else(|e| e.into_inner());
            inner.child = Some(child);
            inner.stdin = stdin;
            inner.port = Some(port);
            inner.token = Some(token);
            inner.last_error = None;
        }

        eprintln!(
            "[supervisor] spawned {} on 127.0.0.1:{port}",
            self.cfg.binary.display()
        );
        Ok(port)
    }

    fn wait_healthy(&self, port: u16) -> bool {
        let deadline = Instant::now() + HEALTH_TIMEOUT;
        while Instant::now() < deadline {
            if self.stopping.load(Ordering::SeqCst) {
                return false;
            }
            if http_health_ok(port) {
                eprintln!("[supervisor] sidecar healthy on 127.0.0.1:{port}");
                return true;
            }
            thread::sleep(HEALTH_POLL_INTERVAL);
        }
        false
    }

    /// Block until the sidecar exits or shutdown is requested.
    fn wait_for_exit(&self) {
        loop {
            if self.stopping.load(Ordering::SeqCst) {
                self.kill_current();
                return;
            }
            let exited = {
                let mut inner = self.inner.lock().unwrap_or_else(|e| e.into_inner());
                match inner.child.as_mut() {
                    Some(child) => match child.try_wait() {
                        Ok(Some(status)) => Some(Some(status.to_string())),
                        Ok(None) => Some(None),
                        Err(err) => Some(Some(err.to_string())),
                    },
                    None => None,
                }
            };
            match exited {
                None => return,
                Some(None) => thread::sleep(Duration::from_millis(100)),
                Some(Some(status)) => {
                    eprintln!("[supervisor] sidecar exited unexpectedly: {status}");
                    self.set_error(format!("sidecar exited unexpectedly: {status}"));
                    self.clear_child();
                    return;
                }
            }
        }
    }

    fn kill_current(&self) {
        let mut inner = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        // Dropping stdin closes the liveness pipe first; the sidecar exits on
        // EOF, then we make sure the process is gone.
        inner.stdin.take();
        if let Some(mut child) = inner.child.take() {
            let _ = child.kill();
            let _ = child.wait();
        }
        inner.port = None;
        inner.token = None;
    }

    fn clear_child(&self) {
        let mut inner = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        inner.child = None;
        inner.stdin.take();
        inner.port = None;
    }

    fn allow_restart(&self) -> bool {
        let mut times = self.restart_times.lock().unwrap_or_else(|e| e.into_inner());
        let now = Instant::now();
        times.retain(|t| now.duration_since(*t) < RESTART_WINDOW);
        if times.len() >= MAX_RESTARTS_PER_WINDOW {
            return false;
        }
        times.push(now);
        self.restarts.fetch_add(1, Ordering::SeqCst);
        true
    }

    fn set_error(&self, msg: String) {
        let mut inner = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        inner.last_error = Some(msg);
    }
}

/// Capture PATH from the user's login shell (`$SHELL -ilc`), so tools such as
/// `git` and `rg` resolve when the app is launched from a desktop launcher
/// that did not inherit the interactive shell environment. Returns None on
/// timeout or when the shell prints no usable PATH; the supervisor then keeps
/// the inherited PATH.
fn capture_login_shell_path() -> Option<String> {
    let shell = std::env::var("SHELL")
        .ok()
        .filter(|s| !s.trim().is_empty())
        .unwrap_or_else(|| "/bin/sh".to_string());
    let marker = "__VIBE_LOGIN_PATH__";
    let script = format!("printf '%s%s%s' '{marker}' \"$PATH\" '{marker}'");

    let mut child = Command::new(&shell)
        .args(["-ilc", &script])
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .ok()?;
    let stdout = child.stdout.take()?;

    let (tx, rx) = std::sync::mpsc::channel();
    std::thread::spawn(move || {
        let mut buf = String::new();
        let mut reader = std::io::BufReader::new(stdout);
        let _ = reader.read_to_string(&mut buf);
        let _ = tx.send(buf);
    });

    match rx.recv_timeout(Duration::from_secs(2)) {
        Ok(output) => {
            let _ = child.wait();
            parse_login_path(&output, marker)
        }
        Err(_) => {
            let _ = child.kill();
            let _ = child.wait();
            None
        }
    }
}

/// Extract the PATH between the last pair of markers in the shell output.
fn parse_login_path(output: &str, marker: &str) -> Option<String> {
    let indices: Vec<usize> = output.match_indices(marker).map(|(i, _)| i).collect();
    if indices.len() < 2 {
        return None;
    }
    let start = indices[indices.len() - 2] + marker.len();
    let end = indices[indices.len() - 1];
    let path = output.get(start..end)?.trim();
    if path.is_empty() {
        None
    } else {
        Some(path.to_string())
    }
}

/// Ask the OS for a free loopback port.
fn pick_free_port() -> std::io::Result<u16> {
    let listener = TcpListener::bind("127.0.0.1:0")?;
    let port = listener.local_addr()?.port();
    drop(listener);
    Ok(port)
}

/// 32 random bytes as 64 lowercase hex characters.
fn generate_token() -> String {
    let mut bytes = [0u8; 32];
    getrandom::fill(&mut bytes).expect("OS randomness unavailable");
    let mut out = String::with_capacity(64);
    for b in bytes {
        let _ = write!(out, "{b:02x}");
    }
    out
}

/// Minimal HTTP/1.1 GET /api/v1/health probe over loopback.
fn http_health_ok(port: u16) -> bool {
    let addr = std::net::SocketAddr::from(([127, 0, 0, 1], port));
    let Ok(mut stream) = TcpStream::connect_timeout(&addr, Duration::from_millis(300)) else {
        return false;
    };
    let _ = stream.set_read_timeout(Some(Duration::from_millis(500)));
    let _ = stream.set_write_timeout(Some(Duration::from_millis(500)));
    let req = format!(
        "GET /api/v1/health HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nConnection: close\r\n\r\n"
    );
    if stream.write_all(req.as_bytes()).is_err() {
        return false;
    }
    let mut buf = [0u8; 128];
    let Ok(n) = stream.read(&mut buf) else {
        return false;
    };
    let head = String::from_utf8_lossy(&buf[..n]);
    head.starts_with("HTTP/1.1 200") || head.starts_with("HTTP/1.0 200")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn expand_home_replaces_tilde() {
        assert_eq!(expand_home("~/data", "/home/u"), PathBuf::from("/home/u/data"));
        assert_eq!(expand_home("~", "/home/u"), PathBuf::from("/home/u"));
        assert_eq!(expand_home("/abs/path", "/home/u"), PathBuf::from("/abs/path"));
    }

    #[test]
    fn generate_token_is_64_hex_chars_and_random() {
        let a = generate_token();
        let b = generate_token();
        assert_eq!(a.len(), 64);
        assert!(a.chars().all(|c| c.is_ascii_hexdigit() && !c.is_ascii_uppercase()));
        assert_ne!(a, b);
    }

    #[test]
    fn pick_free_port_returns_a_bindable_port() {
        let port = pick_free_port().expect("free port");
        assert!(port > 0);
        let listener = TcpListener::bind(("127.0.0.1", port));
        assert!(listener.is_ok());
    }

    #[test]
    fn http_health_ok_is_false_for_closed_port() {
        let port = pick_free_port().expect("free port");
        // Nothing is listening on the freshly released port.
        assert!(!http_health_ok(port));
    }

    #[test]
    fn restart_budget_allows_three_per_window() {
        let sup = Supervisor::new(SidecarConfig {
            binary: PathBuf::from("/nonexistent"),
            data_dir: PathBuf::from("/tmp"),
            config_dir: PathBuf::from("/tmp"),
            log_level: "info".into(),
            default_provider_url: DEFAULT_PROVIDER_URL.into(),
            default_model: DEFAULT_MODEL.into(),
            login_path: None,
        });
        assert!(sup.allow_restart());
        assert!(sup.allow_restart());
        assert!(sup.allow_restart());
        assert!(!sup.allow_restart());
        assert_eq!(sup.restarts.load(Ordering::SeqCst), 3);
    }

    #[test]
    fn parse_login_path_extracts_last_marker_pair() {
        let marker = "__M__";
        assert_eq!(
            parse_login_path("noise__M__/usr/bin:/bin__M__trailing", marker).as_deref(),
            Some("/usr/bin:/bin")
        );
        // rc-file output before the real answer is ignored (last pair wins).
        assert_eq!(
            parse_login_path("__M__bogus__M__more__M__/home/u/.local/bin:/usr/bin__M__", marker).as_deref(),
            Some("/home/u/.local/bin:/usr/bin")
        );
        assert_eq!(parse_login_path("__M____M__", marker), None);
        assert_eq!(parse_login_path("__M__   __M__", marker), None);
        assert_eq!(parse_login_path("no markers at all", marker), None);
        assert_eq!(parse_login_path("__M__/only-one", marker), None);
    }

    #[test]
    fn capture_login_shell_path_returns_path_when_available() {
        // On a normal desktop login shell this returns the user's PATH.
        if let Some(path) = capture_login_shell_path() {
            assert!(path.contains('/'), "PATH should contain directories: {path}");
        }
    }
}
