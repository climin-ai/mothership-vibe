//! Sidecar supervisor.
//!
//! Supervises both loopback sidecars for the life of the app:
//!
//! * **Go API sidecar** (`vibe-server`): a random loopback port with a
//!   per-launch bearer token passed via environment **and** stdin, the stdin
//!   pipe kept open as a liveness signal, health-polled at `GET /api/v1/health`,
//!   restarted after an unexpected exit (bounded: 3 restarts within 60 s,
//!   2 s cooldown) and killed on app exit.
//! * **Python automation sidecar** (`vibe-automation`, P4.5): a fixed loopback
//!   port + token allocated once per launch (so the Go sidecar's
//!   `VIBE_AUTOMATION_URL`/`VIBE_AUTOMATION_TOKEN` stay valid across Python
//!   restarts), health-polled at `GET /health`, restarted with the same budget
//!   and killed (with its whole process group) on app exit.

use std::fmt::Write as _;
use std::io::{Read, Write};
use std::net::{TcpListener, TcpStream};
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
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
/// Grace period after closing the Go sidecar's stdin liveness pipe before
/// force-killing it, so it can stop Force runs and preview process groups.
const SIDECAR_SHUTDOWN_GRACE: Duration = Duration::from_millis(1500);

/// How to launch a sidecar: the executable (or interpreter), its arguments and
/// optional working directory.
#[derive(Debug, Clone)]
pub struct Program {
    pub program: PathBuf,
    pub args: Vec<String>,
    pub cwd: Option<PathBuf>,
}

/// Static configuration for both sidecars.
#[derive(Debug, Clone)]
pub struct SidecarConfig {
    /// Go API sidecar binary.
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
    /// P4.5: how to launch the Python automation sidecar (PyInstaller binary,
    /// bundled binary, or the dev venv running `-m vibe_automation`).
    pub automation: Program,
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

        let automation = resolve_automation_program(resource_dir.as_deref());

        Self {
            binary: resolve_binary(resource_dir),
            data_dir,
            config_dir,
            log_level,
            default_provider_url,
            default_model,
            login_path,
            automation,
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

/// Resolve the directory that holds packaged sidecar resources.
///
/// Tauri resolves `${exe_dir}/../lib/${productName}` (so `/usr/lib/Mothership
/// Vibe` for this app), but the nfpm packages install resources under
/// `/usr/lib/mothership-vibe` (the package name). Prefer a directory that
/// actually contains the Go sidecar: Tauri's resource dir first, then
/// `${exe_dir}/../lib/mothership-vibe`, then `/usr/lib/mothership-vibe`, and
/// finally Tauri's original answer so spawn errors still name a real path.
pub fn resolve_resource_dir(tauri_resource_dir: Option<PathBuf>) -> Option<PathBuf> {
    let exe_dir = std::env::current_exe()
        .ok()
        .and_then(|p| p.parent().map(|d| d.to_path_buf()));
    pick_resource_dir(tauri_resource_dir, exe_dir.as_deref(), Path::new(SYSTEM_RESOURCE_DIR))
}

/// The nfpm packages' absolute resource directory.
const SYSTEM_RESOURCE_DIR: &str = "/usr/lib/mothership-vibe";

/// Pure precedence rule for [`resolve_resource_dir`] (unit-tested with temp
/// paths instead of the real install layout; `system_dir` is injected so the
/// test stays hermetic when this machine actually has the package installed).
fn pick_resource_dir(
    tauri_resource_dir: Option<PathBuf>,
    exe_dir: Option<&Path>,
    system_dir: &Path,
) -> Option<PathBuf> {
    if let Some(dir) = &tauri_resource_dir {
        if dir.join("vibe-server").exists() {
            return Some(dir.clone());
        }
    }
    if let Some(exe_dir) = exe_dir {
        let packaged = exe_dir.join("../lib/mothership-vibe");
        if packaged.join("vibe-server").exists() {
            return Some(packaged.canonicalize().unwrap_or(packaged));
        }
    }
    if system_dir.join("vibe-server").exists() {
        return Some(system_dir.to_path_buf());
    }
    tauri_resource_dir
}

/// Locate the Go sidecar binary:
/// 1. `VIBE_API_BIN` override,
/// 2. (debug builds only) dev build at `apps/server-go/bin/vibe-server`,
/// 3. bundled resource `vibe-server` next to the app resources.
fn resolve_binary(resource_dir: Option<PathBuf>) -> PathBuf {
    if let Ok(p) = std::env::var("VIBE_API_BIN") {
        if !p.trim().is_empty() {
            return PathBuf::from(p);
        }
    }
    // Compile-time dev paths are only trusted in debug builds; a release build
    // must resolve the bundled sidecar from the installed resource directory.
    #[cfg(debug_assertions)]
    {
        let dev = PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../../server-go/bin/vibe-server");
        if dev.exists() {
            return dev;
        }
    }
    if let Some(dir) = resource_dir {
        let bundled = dir.join("vibe-server");
        if bundled.exists() {
            return bundled;
        }
        return bundled;
    }
    #[cfg(debug_assertions)]
    {
        return PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../../server-go/bin/vibe-server");
    }
    #[cfg(not(debug_assertions))]
    {
        PathBuf::from("vibe-server")
    }
}

/// Locate how to run the Python automation sidecar (P4.5):
/// 1. `VIBE_AUTOMATION_BIN` override (a standalone binary),
/// 2. (debug builds only) dev PyInstaller build at
///    `apps/automation-py/dist/vibe-automation`,
/// 3. the Tauri `externalBin` copy next to the app executable
///    (`vibe-automation`),
/// 4. `vibe-automation` in the app's resource directory,
/// 5. (debug builds only) dev fallback: `apps/automation-py/.venv/bin/python
///    -m vibe_automation`, then the system interpreter.
/// Applies the dev-origin CORS opt-in to a sidecar command. Debug builds set
/// `VIBE_DEV_ORIGINS=1`; release builds explicitly remove any inherited value
/// so a shell export cannot unlock the Vite origins (HD-5).
fn configure_dev_origin_env(cmd: &mut Command, debug_build: bool) {
    if debug_build {
        cmd.env("VIBE_DEV_ORIGINS", "1");
    } else {
        cmd.env_remove("VIBE_DEV_ORIGINS");
    }
}

fn resolve_automation_program(resource_dir: Option<&Path>) -> Program {
    let exe_dir = std::env::current_exe()
        .ok()
        .and_then(|p| p.parent().map(|d| d.to_path_buf()));
    let override_bin = std::env::var("VIBE_AUTOMATION_BIN")
        .ok()
        .filter(|v| !v.trim().is_empty());
    // Compile-time dev paths are only trusted in debug builds; release builds
    // resolve only bundled binaries next to the executable or in resources.
    #[cfg(debug_assertions)]
    let (dev_dist, venv_python, module_dir) = {
        let automation_dir = PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../../automation-py");
        (
            automation_dir.join("dist/vibe-automation"),
            automation_dir.join(".venv/bin/python"),
            automation_dir,
        )
    };
    #[cfg(not(debug_assertions))]
    let (dev_dist, venv_python, module_dir) = (PathBuf::new(), PathBuf::new(), PathBuf::new());
    pick_automation_program(
        override_bin.as_deref(),
        &dev_dist,
        exe_dir.as_deref(),
        resource_dir,
        &venv_python,
        &module_dir,
    )
}

/// Pure precedence rule for [`resolve_automation_program`] (unit-tested with
/// temp paths instead of the real build tree).
fn pick_automation_program(
    override_bin: Option<&str>,
    dev_dist: &Path,
    exe_dir: Option<&Path>,
    resource_dir: Option<&Path>,
    venv_python: &Path,
    module_dir: &Path,
) -> Program {
    let binary = |path: &Path| Program {
        program: path.to_path_buf(),
        args: Vec::new(),
        cwd: None,
    };
    if let Some(bin) = override_bin.map(str::trim).filter(|b| !b.is_empty()) {
        return binary(Path::new(bin));
    }
    if !dev_dist.as_os_str().is_empty() && dev_dist.exists() {
        return binary(dev_dist);
    }
    if let Some(dir) = exe_dir {
        let next_to_exe = dir.join("vibe-automation");
        if next_to_exe.exists() {
            return binary(&next_to_exe);
        }
    }
    if let Some(dir) = resource_dir {
        let bundled = dir.join("vibe-automation");
        if bundled.exists() {
            return binary(&bundled);
        }
    }
    if !module_dir.as_os_str().is_empty() {
        if venv_python.exists() {
            return Program {
                program: venv_python.to_path_buf(),
                args: vec!["-m".into(), "vibe_automation".into()],
                cwd: Some(module_dir.to_path_buf()),
            };
        }
        // Last resort (dev builds): the system interpreter. The monitor logs the
        // spawn/health failure if the package or its dependencies are missing.
        return Program {
            program: PathBuf::from("python3"),
            args: vec!["-m".into(), "vibe_automation".into()],
            cwd: Some(module_dir.to_path_buf()),
        };
    }
    // Release build with no bundled binary: let the spawn fail with a clear
    // path instead of falling back to compile-time dev paths.
    if let Some(dir) = exe_dir {
        return binary(&dir.join("vibe-automation"));
    }
    if let Some(dir) = resource_dir {
        return binary(&dir.join("vibe-automation"));
    }
    binary(Path::new("vibe-automation"))
}

/// Map the Go sidecar's log level to the Python sidecar's vocabulary.
fn automation_log_level(go_level: &str) -> &'static str {
    match go_level {
        "debug" => "debug",
        "warn" => "warning",
        "error" => "error",
        _ => "info",
    }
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

struct AutomationInner {
    child: Option<Child>,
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
    /// P4.5: fixed loopback endpoint of the Python automation sidecar. The
    /// port and token are allocated once per launch and reused on every
    /// restart, so the Go sidecar's configured URL/token stay valid.
    automation_port: u16,
    automation_token: String,
    automation: Mutex<AutomationInner>,
    automation_restarts: AtomicU32,
    automation_restart_times: Mutex<Vec<Instant>>,
}

impl Supervisor {
    pub fn new(cfg: SidecarConfig) -> Arc<Self> {
        let automation_port = pick_free_port().unwrap_or(0);
        let automation_token = generate_token();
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
            automation_port,
            automation_token,
            automation: Mutex::new(AutomationInner {
                child: None,
                last_error: None,
            }),
            automation_restarts: AtomicU32::new(0),
            automation_restart_times: Mutex::new(Vec::new()),
        })
    }

    /// Start the monitor threads that own both sidecars' lifecycles.
    pub fn start(self: &Arc<Self>) {
        self.start_api_monitor();
        self.start_automation_monitor();
    }

    fn start_api_monitor(self: &Arc<Self>) {
        let sup = Arc::clone(self);
        thread::Builder::new()
            .name("sidecar-supervisor".into())
            .spawn(move || sup.monitor_loop())
            .expect("spawn supervisor thread");
    }

    /// Start the Python automation sidecar monitor thread (P4.5).
    fn start_automation_monitor(self: &Arc<Self>) {
        let sup = Arc::clone(self);
        thread::Builder::new()
            .name("automation-supervisor".into())
            .spawn(move || sup.automation_monitor_loop())
            .expect("spawn automation supervisor thread");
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

    /// Current state of the Python automation sidecar (P4.5).
    pub fn automation_info(&self) -> SidecarInfo {
        let inner = self.automation.lock().unwrap_or_else(|e| e.into_inner());
        let running = inner.child.is_some() && !self.stopping.load(Ordering::SeqCst);
        SidecarInfo {
            running,
            port: if running {
                Some(self.automation_port)
            } else {
                None
            },
            restarts: self.automation_restarts.load(Ordering::SeqCst),
            last_error: inner.last_error.clone(),
        }
    }

    /// Fixed base URL + bearer token of the Python automation sidecar, once it
    /// has been spawned at least once (the values are stable across restarts).
    pub fn automation_endpoint(&self) -> Option<(String, String)> {
        let inner = self.automation.lock().unwrap_or_else(|e| e.into_inner());
        if inner.child.is_some() && self.automation_port != 0 {
            Some((
                format!("http://127.0.0.1:{}", self.automation_port),
                self.automation_token.clone(),
            ))
        } else {
            None
        }
    }

    /// PID of the current automation sidecar process (used by tests to
    /// simulate a crash).
    #[cfg(test)]
    fn automation_child_pid(&self) -> Option<u32> {
        let inner = self.automation.lock().unwrap_or_else(|e| e.into_inner());
        inner.child.as_ref().map(|child| child.id())
    }

    /// Stop both sidecars and prevent any further restarts. Idempotent.
    pub fn shutdown(&self) {
        self.stopping.store(true, Ordering::SeqCst);
        self.kill_current();
        self.kill_automation();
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
        cmd.env_remove("VIBE_API_TOKEN")
            .env_remove("VIBE_AUTOMATION_TOKEN")
            .env("VIBE_API_HOST", "127.0.0.1")
            .env("VIBE_API_PORT", port.to_string())
            .env("VIBE_DATA_DIR", &self.cfg.data_dir)
            .env("VIBE_CONFIG_DIR", &self.cfg.config_dir)
            .env("VIBE_LOG_LEVEL", &self.cfg.log_level)
            .env("VIBE_DEFAULT_PROVIDER_URL", &self.cfg.default_provider_url)
            .env("VIBE_DEFAULT_MODEL", &self.cfg.default_model)
            // P4.5: the Go sidecar calls the Python automation sidecar through
            // this fixed loopback URL. The per-launch bearer tokens for both
            // sidecars are delivered over stdin (the bootstrap line below),
            // never through the process environment.
            .env(
                "VIBE_AUTOMATION_URL",
                format!("http://127.0.0.1:{}", self.automation_port),
            )
            .env("VIBE_STDIN_LIVENESS", "1")
            .stdin(Stdio::piped())
            .stdout(Stdio::null())
            .stderr(Stdio::inherit());
        // Development builds accept the Vite dev-server origins; release builds
        // allow only the Tauri custom protocol origins. Strip any inherited
        // VIBE_DEV_ORIGINS in release builds so a shell export cannot open the
        // CORS gate (HD-5).
        configure_dev_origin_env(&mut cmd, cfg!(debug_assertions));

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
            "automation_token": self.automation_token,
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
        if self.wait_healthy_path(port, "/api/v1/health", &|| self.go_child_exited()) {
            eprintln!("[supervisor] sidecar healthy on 127.0.0.1:{port}");
            return true;
        }
        false
    }

    /// Poll `GET path` on the loopback port until it answers 200, the child
    /// exits, shutdown starts or `HEALTH_TIMEOUT` elapses. Checking the child
    /// avoids waiting out the whole timeout for a process that already died.
    fn wait_healthy_path(&self, port: u16, path: &str, exited: &dyn Fn() -> bool) -> bool {
        let deadline = Instant::now() + HEALTH_TIMEOUT;
        while Instant::now() < deadline {
            if self.stopping.load(Ordering::SeqCst) || exited() {
                return false;
            }
            if http_health_ok_path(port, path) {
                return true;
            }
            thread::sleep(HEALTH_POLL_INTERVAL);
        }
        false
    }

    /// True when the Go sidecar has already exited (or was never spawned).
    fn go_child_exited(&self) -> bool {
        let mut inner = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        match inner.child.as_mut() {
            Some(child) => !matches!(child.try_wait(), Ok(None)),
            None => true,
        }
    }

    /// True when the Python automation sidecar has already exited (or was
    /// never spawned).
    fn automation_child_exited(&self) -> bool {
        let mut inner = self.automation.lock().unwrap_or_else(|e| e.into_inner());
        match inner.child.as_mut() {
            Some(child) => !matches!(child.try_wait(), Ok(None)),
            None => true,
        }
    }

    // --------------------------------------------------------- automation --
    // P4.5: the Python automation sidecar runs beside the Go sidecar with its
    // own fixed loopback port + token, is health-polled at `GET /health` and
    // restarted with the same budget. It is a separate monitor thread so a
    // crash on either side never takes the other down.

    fn automation_monitor_loop(self: Arc<Self>) {
        while !self.stopping.load(Ordering::SeqCst) {
            match self.spawn_automation_once() {
                Ok(port) => {
                    if self.wait_healthy_path(port, "/health", &|| self.automation_child_exited()) {
                        eprintln!("[supervisor] automation sidecar healthy on 127.0.0.1:{port}");
                        self.wait_for_automation_exit();
                    } else if !self.stopping.load(Ordering::SeqCst) {
                        self.set_automation_error(format!(
                            "automation sidecar did not become healthy on port {port}"
                        ));
                        self.kill_automation();
                    }
                }
                Err(err) => {
                    self.set_automation_error(format!("automation spawn failed: {err}"));
                }
            }

            if self.stopping.load(Ordering::SeqCst) {
                break;
            }
            if !allow_restart_in(&self.automation_restart_times, &self.automation_restarts) {
                self.set_automation_error(
                    "automation sidecar crashed too often (restart limit reached)".into(),
                );
                break;
            }
            let cooldown_end = Instant::now() + RESTART_COOLDOWN;
            while Instant::now() < cooldown_end && !self.stopping.load(Ordering::SeqCst) {
                thread::sleep(Duration::from_millis(50));
            }
        }
    }

    fn spawn_automation_once(&self) -> std::io::Result<u16> {
        let port = self.automation_port;
        if port == 0 {
            return Err(std::io::Error::new(
                std::io::ErrorKind::AddrNotAvailable,
                "no free loopback port for the automation sidecar",
            ));
        }
        let program = &self.cfg.automation;
        let mut cmd = Command::new(&program.program);
        cmd.args(&program.args);
        if let Some(cwd) = &program.cwd {
            cmd.current_dir(cwd);
        }
        if let Some(path) = &self.cfg.login_path {
            cmd.env("PATH", path);
        }
        cmd.env_remove("VIBE_API_TOKEN")
            .env_remove("VIBE_AUTOMATION_TOKEN")
            .env("VIBE_AUTOMATION_HOST", "127.0.0.1")
            .env("VIBE_AUTOMATION_PORT", port.to_string())
            .env(
                "VIBE_AUTOMATION_LOG_LEVEL",
                automation_log_level(&self.cfg.log_level),
            )
            .stdin(Stdio::piped())
            .stdout(Stdio::null())
            .stderr(Stdio::inherit())
            // Own process group: a PyInstaller one-file binary is a bootloader
            // plus the Python worker it spawns; signalling -pid reaches both.
            .process_group(0);
        // Die with the app: if the supervisor process disappears (even by
        // SIGKILL, where no shutdown hook runs), the kernel sends SIGTERM to
        // the bootloader and it forwards it to its Python worker.
        // SAFETY: pre_exec runs between fork and exec; prctl is
        // async-signal-safe and takes only integer constants.
        unsafe {
            cmd.pre_exec(|| {
                libc::prctl(libc::PR_SET_PDEATHSIG, libc::SIGTERM);
                Ok(())
            });
        }

        let mut child = cmd.spawn()?;
        let pid = child.id();
        // Deliver the per-launch bearer token over stdin (one JSON line), then
        // close the pipe: the token never appears in the process environment.
        if let Some(mut stdin) = child.stdin.take() {
            let bootstrap = serde_json::json!({ "token": self.automation_token }).to_string();
            let _ = writeln!(stdin, "{bootstrap}");
            let _ = stdin.flush();
        }
        {
            let mut inner = self.automation.lock().unwrap_or_else(|e| e.into_inner());
            inner.child = Some(child);
            inner.last_error = None;
        }
        eprintln!(
            "[supervisor] automation spawned {} on 127.0.0.1:{port} (pid {pid})",
            program.program.display()
        );
        Ok(port)
    }

    /// Block until the automation sidecar exits or shutdown is requested.
    fn wait_for_automation_exit(&self) {
        loop {
            if self.stopping.load(Ordering::SeqCst) {
                self.kill_automation();
                return;
            }
            let exited = {
                let mut inner = self.automation.lock().unwrap_or_else(|e| e.into_inner());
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
                    eprintln!("[supervisor] automation sidecar exited unexpectedly: {status}");
                    self.set_automation_error(format!(
                        "automation sidecar exited unexpectedly: {status}"
                    ));
                    let mut inner = self.automation.lock().unwrap_or_else(|e| e.into_inner());
                    inner.child = None;
                    return;
                }
            }
        }
    }

    fn kill_automation(&self) {
        let mut child = {
            let mut inner = self.automation.lock().unwrap_or_else(|e| e.into_inner());
            inner.child.take()
        };
        if let Some(child) = child.as_mut() {
            terminate_process_group(child);
        }
    }

    fn set_automation_error(&self, msg: String) {
        let mut inner = self.automation.lock().unwrap_or_else(|e| e.into_inner());
        inner.last_error = Some(msg);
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
        // EOF and stops its Force runs and preview process groups. Give it a
        // short grace period before force-killing so app exit leaves no orphan
        // dev server behind.
        inner.stdin.take();
        if let Some(mut child) = inner.child.take() {
            wait_or_kill(&mut child, SIDECAR_SHUTDOWN_GRACE);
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
        allow_restart_in(&self.restart_times, &self.restarts)
    }

    fn set_error(&self, msg: String) {
        let mut inner = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        inner.last_error = Some(msg);
    }
}

/// Wait up to `grace` for a child to exit after its stdin was closed, then
/// kill and reap it.
fn wait_or_kill(child: &mut Child, grace: Duration) {
    let deadline = Instant::now() + grace;
    loop {
        match child.try_wait() {
            Ok(Some(_)) => return,
            Ok(None) if Instant::now() < deadline => thread::sleep(Duration::from_millis(20)),
            _ => {
                let _ = child.kill();
                let _ = child.wait();
                return;
            }
        }
    }
}

/// Bounded restart budget: at most [`MAX_RESTARTS_PER_WINDOW`] restarts within
/// [`RESTART_WINDOW`]. Shared by both sidecars.
fn allow_restart_in(times: &Mutex<Vec<Instant>>, restarts: &AtomicU32) -> bool {
    let mut times = times.lock().unwrap_or_else(|e| e.into_inner());
    let now = Instant::now();
    times.retain(|t| now.duration_since(*t) < RESTART_WINDOW);
    if times.len() >= MAX_RESTARTS_PER_WINDOW {
        return false;
    }
    times.push(now);
    restarts.fetch_add(1, Ordering::SeqCst);
    true
}

/// Terminate a child that leads its own process group (`process_group(0)`):
/// SIGTERM to the group first (the PyInstaller bootloader forwards it to its
/// Python worker and uvicorn shuts down cleanly), then SIGKILL to the group
/// after a short grace period, then reap the direct child.
fn terminate_process_group(child: &mut Child) {
    let pid = child.id() as i32;
    if pid <= 0 {
        return;
    }
    // SAFETY: plain syscall with a negative pid (process group id); errors are
    // ignored because the group may already be gone.
    unsafe {
        libc::kill(-pid, libc::SIGTERM);
    }
    let deadline = Instant::now() + Duration::from_secs(2);
    while Instant::now() < deadline {
        match child.try_wait() {
            Ok(Some(_)) => break,
            _ => thread::sleep(Duration::from_millis(50)),
        }
    }
    unsafe {
        libc::kill(-pid, libc::SIGKILL);
    }
    let _ = child.kill();
    let _ = child.wait();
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

/// Minimal HTTP/1.1 GET /api/v1/health probe over loopback (Go sidecar).
fn http_health_ok(port: u16) -> bool {
    http_health_ok_path(port, "/api/v1/health")
}

/// Minimal HTTP/1.1 GET probe over loopback; true on a 200 response. Used for
/// the Go sidecar (`/api/v1/health`) and the Python sidecar (`/health`).
fn http_health_ok_path(port: u16, path: &str) -> bool {
    let addr = std::net::SocketAddr::from(([127, 0, 0, 1], port));
    let Ok(mut stream) = TcpStream::connect_timeout(&addr, Duration::from_millis(300)) else {
        return false;
    };
    let _ = stream.set_read_timeout(Some(Duration::from_millis(500)));
    let _ = stream.set_write_timeout(Some(Duration::from_millis(500)));
    let req = format!(
        "GET {path} HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nConnection: close\r\n\r\n"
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
    fn dev_origin_env_is_opt_in_for_debug_and_removed_for_release() {
        let mut debug_cmd = Command::new("/nonexistent");
        configure_dev_origin_env(&mut debug_cmd, true);
        let debug_env = debug_cmd
            .get_envs()
            .find(|(key, _)| *key == "VIBE_DEV_ORIGINS");
        assert_eq!(
            debug_env,
            Some((std::ffi::OsStr::new("VIBE_DEV_ORIGINS"), Some(std::ffi::OsStr::new("1"))))
        );

        let mut release_cmd = Command::new("/nonexistent");
        // Simulate an inherited shell export before the release policy runs.
        release_cmd.env("VIBE_DEV_ORIGINS", "1");
        configure_dev_origin_env(&mut release_cmd, false);
        let release_env = release_cmd
            .get_envs()
            .find(|(key, _)| *key == "VIBE_DEV_ORIGINS");
        assert_eq!(
            release_env,
            Some((std::ffi::OsStr::new("VIBE_DEV_ORIGINS"), None)),
            "release builds must explicitly remove inherited VIBE_DEV_ORIGINS"
        );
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

    fn test_config() -> SidecarConfig {
        SidecarConfig {
            binary: PathBuf::from("/nonexistent"),
            data_dir: PathBuf::from("/tmp"),
            config_dir: PathBuf::from("/tmp"),
            log_level: "info".into(),
            default_provider_url: DEFAULT_PROVIDER_URL.into(),
            default_model: DEFAULT_MODEL.into(),
            login_path: None,
            automation: Program {
                program: PathBuf::from("/nonexistent-automation"),
                args: Vec::new(),
                cwd: None,
            },
        }
    }

    #[test]
    fn restart_budget_allows_three_per_window() {
        let sup = Supervisor::new(test_config());
        assert!(sup.allow_restart());
        assert!(sup.allow_restart());
        assert!(sup.allow_restart());
        assert!(!sup.allow_restart());
        assert_eq!(sup.restarts.load(Ordering::SeqCst), 3);
    }

    #[test]
    fn automation_restart_budget_is_independent_of_the_go_sidecar() {
        let sup = Supervisor::new(test_config());
        for _ in 0..MAX_RESTARTS_PER_WINDOW {
            assert!(allow_restart_in(
                &sup.automation_restart_times,
                &sup.automation_restarts
            ));
        }
        assert!(!allow_restart_in(
            &sup.automation_restart_times,
            &sup.automation_restarts
        ));
        // The Go sidecar's budget is untouched.
        assert!(sup.allow_restart());
        assert_eq!(sup.automation_restarts.load(Ordering::SeqCst), 3);
    }

    #[test]
    fn supervisor_allocates_a_fixed_automation_endpoint() {
        let sup = Supervisor::new(test_config());
        assert!(sup.automation_port > 0);
        assert_eq!(sup.automation_token.len(), 64);
        // Not running yet: no endpoint, info reports stopped.
        assert!(sup.automation_endpoint().is_none());
        let info = sup.automation_info();
        assert!(!info.running);
        assert!(info.port.is_none());
        assert_eq!(info.restarts, 0);
    }

    #[test]
    fn automation_log_level_maps_go_levels() {
        assert_eq!(automation_log_level("debug"), "debug");
        assert_eq!(automation_log_level("info"), "info");
        assert_eq!(automation_log_level("warn"), "warning");
        assert_eq!(automation_log_level("error"), "error");
        assert_eq!(automation_log_level("anything-else"), "info");
    }

    fn touch(path: &Path) {
        std::fs::create_dir_all(path.parent().unwrap()).unwrap();
        std::fs::write(path, b"#!/bin/sh\n").unwrap();
    }

    #[test]
    fn pick_automation_program_precedence() {
        let root = std::env::temp_dir().join(format!("mv-sup-{}", generate_token()));
        let dev_dist = root.join("dev-dist/vibe-automation");
        let exe_dir = root.join("exe");
        let resource_dir = root.join("resources");
        let venv_python = root.join("venv/bin/python");
        let module_dir = root.join("automation-py");

        // Nothing exists → system python running the module.
        let program = pick_automation_program(None, &dev_dist, Some(&exe_dir), Some(&resource_dir), &venv_python, &module_dir);
        assert_eq!(program.program, PathBuf::from("python3"));
        assert_eq!(program.args, vec!["-m".to_string(), "vibe_automation".to_string()]);
        assert_eq!(program.cwd.as_deref(), Some(module_dir.as_path()));

        // Venv python wins over the system interpreter.
        touch(&venv_python);
        let program = pick_automation_program(None, &dev_dist, Some(&exe_dir), Some(&resource_dir), &venv_python, &module_dir);
        assert_eq!(program.program, venv_python);
        assert_eq!(program.cwd.as_deref(), Some(module_dir.as_path()));

        // A bundled binary next to the app executable wins over the venv.
        touch(&exe_dir.join("vibe-automation"));
        let program = pick_automation_program(None, &dev_dist, Some(&exe_dir), Some(&resource_dir), &venv_python, &module_dir);
        assert_eq!(program.program, exe_dir.join("vibe-automation"));
        assert!(program.args.is_empty());
        assert!(program.cwd.is_none());

        // The resource-dir binary is the next fallback (no exe-dir binary).
        touch(&resource_dir.join("vibe-automation"));
        let program = pick_automation_program(None, &dev_dist, Some(&root.join("empty-exe")), Some(&resource_dir), &venv_python, &module_dir);
        assert_eq!(program.program, resource_dir.join("vibe-automation"));

        // The dev PyInstaller build wins over everything except the override.
        touch(&dev_dist);
        let program = pick_automation_program(None, &dev_dist, Some(&exe_dir), Some(&resource_dir), &venv_python, &module_dir);
        assert_eq!(program.program, dev_dist);

        // VIBE_AUTOMATION_BIN overrides everything.
        let program = pick_automation_program(Some("/custom/vibe-automation"), &dev_dist, Some(&exe_dir), Some(&resource_dir), &venv_python, &module_dir);
        assert_eq!(program.program, PathBuf::from("/custom/vibe-automation"));
        let blank = pick_automation_program(Some("   "), &dev_dist, Some(&exe_dir), Some(&resource_dir), &venv_python, &module_dir);
        assert_eq!(blank.program, dev_dist);

        let _ = std::fs::remove_dir_all(&root);
    }

    #[test]
    fn pick_resource_dir_prefers_the_directory_with_the_go_sidecar() {
        let root = std::env::temp_dir().join(format!("mv-sup-res-{}", generate_token()));
        let exe_dir = root.join("usr/bin");
        let package_lib = root.join("usr/lib/mothership-vibe");
        let tauri_lib = root.join("usr/lib/Mothership Vibe");
        std::fs::create_dir_all(&exe_dir).unwrap();
        std::fs::create_dir_all(&package_lib).unwrap();
        std::fs::create_dir_all(&tauri_lib).unwrap();

        // Neither directory has the sidecar: Tauri's answer is returned as-is.
        // A fresh temp system dir keeps the test hermetic even when this
        // machine really has the package installed under /usr/lib.
        let system_dir = root.join("opt/mothership-system");
        let picked = pick_resource_dir(Some(tauri_lib.clone()), Some(&exe_dir), &system_dir);
        assert_eq!(picked, Some(tauri_lib.clone()));

        // The nfpm layout (/usr/lib/mothership-vibe) wins over Tauri's
        // productName directory when it holds the Go sidecar.
        touch(&package_lib.join("vibe-server"));
        let picked = pick_resource_dir(Some(tauri_lib.clone()), Some(&exe_dir), &system_dir).unwrap();
        assert_eq!(picked.canonicalize().unwrap(), package_lib.canonicalize().unwrap());

        // The absolute system directory wins when nothing closer has the
        // sidecar (here: the injected temp system dir).
        touch(&system_dir.join("vibe-server"));
        let package_lib_removed = package_lib.join("vibe-server");
        std::fs::remove_file(&package_lib_removed).unwrap();
        let picked = pick_resource_dir(Some(tauri_lib.clone()), Some(&exe_dir), &system_dir).unwrap();
        assert_eq!(picked, system_dir);

        // Tauri's own resource dir still wins when it contains the sidecar.
        touch(&tauri_lib.join("vibe-server"));
        let picked = pick_resource_dir(Some(tauri_lib.clone()), Some(&exe_dir), &system_dir).unwrap();
        assert_eq!(picked, tauri_lib);

        let _ = std::fs::remove_dir_all(&root);
    }

    #[test]
    fn pick_automation_program_release_has_no_dev_fallback() {
        let root = std::env::temp_dir().join(format!("mv-sup-rel-{}", generate_token()));
        let exe_dir = root.join("exe");
        let resource_dir = root.join("resources");
        std::fs::create_dir_all(&exe_dir).unwrap();
        let empty = Path::new("");
        // Release builds pass empty dev paths: with nothing bundled the pick
        // resolves under the executable directory (a clear spawn failure), never
        // a compile-time dev path or the system interpreter.
        let program = pick_automation_program(None, empty, Some(&exe_dir), Some(&resource_dir), empty, empty);
        assert_eq!(program.program, exe_dir.join("vibe-automation"));
        assert!(program.args.is_empty());
        // A bundled binary in the resource directory wins over the exe-dir path.
        touch(&resource_dir.join("vibe-automation"));
        let program = pick_automation_program(None, empty, Some(&exe_dir), Some(&resource_dir), empty, empty);
        assert_eq!(program.program, resource_dir.join("vibe-automation"));
        let _ = std::fs::remove_dir_all(&root);
    }

    #[test]
    fn http_health_ok_path_checks_the_requested_path() {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let port = listener.local_addr().unwrap().port();
        let server = thread::spawn(move || {
            for _ in 0..2 {
                let Ok((mut stream, _)) = listener.accept() else {
                    return;
                };
                let mut buf = [0u8; 256];
                let n = stream.read(&mut buf).unwrap_or(0);
                let head = String::from_utf8_lossy(&buf[..n]);
                let ok = head.starts_with("GET /health ");
                let status = if ok { "200 OK" } else { "404 Not Found" };
                let _ = stream.write_all(format!("HTTP/1.1 {status}\r\nContent-Length: 0\r\n\r\n").as_bytes());
            }
        });
        assert!(http_health_ok_path(port, "/health"));
        assert!(!http_health_ok_path(port, "/api/v1/health"));
        server.join().unwrap();
        // After the server thread exits, the probe fails closed.
        assert!(!http_health_ok_path(port, "/health"));
    }

    #[test]
    fn terminate_process_group_kills_the_whole_tree() {
        let mut child = Command::new("sh")
            .args(["-c", "sleep 30 & wait"])
            .process_group(0)
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn()
            .expect("spawn sh");
        let pgid = child.id() as i32;
        thread::sleep(Duration::from_millis(150));
        terminate_process_group(&mut child);
        // Both the shell and its background `sleep` share the process group;
        // after termination nothing in the group is left.
        let mut alive = true;
        for _ in 0..20 {
            // SAFETY: signal 0 only checks for existence of the process group.
            let rc = unsafe { libc::kill(-pgid, 0) };
            if rc == -1 && std::io::Error::last_os_error().raw_os_error() == Some(libc::ESRCH) {
                alive = false;
                break;
            }
            thread::sleep(Duration::from_millis(50));
        }
        assert!(!alive, "process group {pgid} survived terminate_process_group");
    }

    /// Ensures a supervisor's sidecar children are killed even when a test
    /// assertion panics (otherwise a stray child keeps the test harness alive).
    struct ShutdownGuard(Arc<Supervisor>);

    impl Drop for ShutdownGuard {
        fn drop(&mut self) {
            self.0.shutdown();
        }
    }

    #[test]
    fn automation_sidecar_is_spawned_health_checked_and_restarted() {
        // A tiny HTTP server standing in for the Python sidecar: answers 200 on
        // /health and binds the port the supervisor hands it.
        let script = r#"
import os
from http.server import BaseHTTPRequestHandler, HTTPServer

class H(BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200 if self.path == "/health" else 404)
        self.end_headers()
        self.wfile.write(b"{}")
    def log_message(self, *args):
        pass

HTTPServer(("127.0.0.1", int(os.environ["VIBE_AUTOMATION_PORT"])), H).serve_forever()
"#;
        let mut cfg = test_config();
        cfg.automation = Program {
            program: PathBuf::from("python3"),
            args: vec!["-c".into(), script.into()],
            cwd: None,
        };
        let sup = Supervisor::new(cfg);
        let _guard = ShutdownGuard(Arc::clone(&sup));
        sup.start_automation_monitor();

        // Becomes healthy on its fixed port + token.
        let deadline = Instant::now() + Duration::from_secs(10);
        while Instant::now() < deadline && !http_health_ok_path(sup.automation_port, "/health") {
            thread::sleep(Duration::from_millis(50));
        }
        assert!(
            http_health_ok_path(sup.automation_port, "/health"),
            "automation sidecar did not become healthy"
        );
        let info = sup.automation_info();
        assert!(info.running, "automation sidecar not running: {info:?}");
        assert_eq!(info.port, Some(sup.automation_port));
        assert_eq!(info.restarts, 0);
        let (url, token) = sup.automation_endpoint().expect("endpoint");
        assert_eq!(url, format!("http://127.0.0.1:{}", sup.automation_port));
        assert_eq!(token, sup.automation_token);

        // Kill it (simulating a crash): the monitor restarts it on the same
        // port with the same token and the restart counter bumps.
        let first_pid = sup.automation_child_pid().expect("child pid");
        // SAFETY: SIGKILL to the test child we just spawned.
        unsafe {
            libc::kill(first_pid as i32, libc::SIGKILL);
        }
        let deadline = Instant::now() + Duration::from_secs(15);
        while Instant::now() < deadline {
            let info = sup.automation_info();
            let new_pid = sup.automation_child_pid();
            if info.running
                && info.restarts >= 1
                && new_pid != Some(first_pid)
                && http_health_ok_path(sup.automation_port, "/health")
            {
                break;
            }
            thread::sleep(Duration::from_millis(100));
        }
        let info = sup.automation_info();
        assert!(info.running, "automation sidecar was not restarted: {info:?}");
        assert_eq!(info.restarts, 1);
        assert_eq!(info.port, Some(sup.automation_port));
        let second_pid = sup.automation_child_pid().expect("child pid");
        assert_ne!(first_pid, second_pid, "restart must be a new process");
        let (url2, token2) = sup.automation_endpoint().expect("endpoint after restart");
        assert_eq!(url2, url);
        assert_eq!(token2, token);

        // Shutdown stops it and blocks further restarts.
        sup.shutdown();
        assert!(!sup.automation_info().running);
        assert!(sup.automation_endpoint().is_none());
    }

    #[test]
    fn wait_or_kill_gives_stdin_eof_a_graceful_exit() {
        let mut child = Command::new("sh")
            .args(["-c", "cat >/dev/null; exit 0"])
            .stdin(Stdio::piped())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn()
            .expect("spawn sh");
        drop(child.stdin.take());
        let started = Instant::now();
        wait_or_kill(&mut child, Duration::from_secs(2));
        assert!(
            started.elapsed() < Duration::from_secs(1),
            "child that exits on stdin EOF should not wait for the grace deadline"
        );
        assert!(child.try_wait().expect("try_wait").is_some());
    }

    #[test]
    fn wait_or_kill_kills_a_child_that_ignores_stdin_eof() {
        let mut child = Command::new("sleep")
            .arg("30")
            .stdin(Stdio::piped())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn()
            .expect("spawn sleep");
        drop(child.stdin.take());
        let started = Instant::now();
        wait_or_kill(&mut child, Duration::from_millis(200));
        assert!(started.elapsed() >= Duration::from_millis(150));
        assert!(started.elapsed() < Duration::from_secs(2));
        assert!(child.try_wait().expect("try_wait").is_some());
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
