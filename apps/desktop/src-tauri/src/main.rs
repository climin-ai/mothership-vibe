// Prevents an extra console window on Windows in release builds.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod bootstrap;
mod dialogs;
mod keyring;
mod menu;
mod notifications;
mod supervisor;
mod tray;

use std::process::Stdio;
use std::sync::Arc;

use bootstrap::BootstrapInfo;
use supervisor::{SidecarConfig, SidecarInfo, Supervisor};
use tauri::Manager;

/// Returns the Go sidecar's state (running, port, restart count, last error).
/// Used by the SPA's status indicator and by verification scripts.
#[tauri::command]
fn vibe_sidecar_info(supervisor: tauri::State<'_, Arc<Supervisor>>) -> SidecarInfo {
    supervisor.info()
}

/// Reports OS keyring availability and the master key creation date. Never
/// returns key material.
#[tauri::command]
fn keyring_status() -> keyring::KeyringStatus {
    keyring::status()
}

/// Hands the SPA its loopback API base URL + per-launch bearer token.
#[tauri::command]
fn vibe_bootstrap(supervisor: tauri::State<'_, Arc<Supervisor>>) -> Result<BootstrapInfo, String> {
    bootstrap::bootstrap_info(supervisor)
}

/// DESIGN.md §5.6 — window controls for the in-app Main header (`decorations: false`).
#[tauri::command]
fn window_minimize(window: tauri::WebviewWindow) -> Result<(), String> {
    window.minimize().map_err(|error| error.to_string())
}

/// Maximizes a normal window and restores a maximized one; returns the new state.
#[tauri::command]
fn window_toggle_maximize(window: tauri::WebviewWindow) -> Result<bool, String> {
    let maximized = window.is_maximized().map_err(|error| error.to_string())?;
    if maximized {
        window.unmaximize().map_err(|error| error.to_string())?;
    } else {
        window.maximize().map_err(|error| error.to_string())?;
    }
    Ok(!maximized)
}

#[tauri::command]
fn window_close(window: tauri::WebviewWindow) -> Result<(), String> {
    window.close().map_err(|error| error.to_string())
}

/// Starts an OS window drag from any non-interactive spot in the shell.
#[tauri::command]
fn window_start_dragging(window: tauri::WebviewWindow) -> Result<(), String> {
    window.start_dragging().map_err(|error| error.to_string())
}

/// Validates a URL the SPA asks the OS to open (VB-7 GitHub login): only
/// http(s) URLs without whitespace or control characters are accepted.
fn validate_external_url(url: &str) -> Result<String, String> {
    let trimmed = url.trim();
    if trimmed.is_empty() || trimmed.len() > 2048 {
        return Err("URL is empty or too long".into());
    }
    if trimmed.chars().any(|c| c.is_whitespace() || c.is_control()) {
        return Err("URL contains invalid characters".into());
    }
    let lower = trimmed.to_ascii_lowercase();
    if !(lower.starts_with("https://") || lower.starts_with("http://")) {
        return Err("Only http(s) URLs can be opened".into());
    }
    Ok(trimmed.to_string())
}

/// Opens an external http(s) URL in the user's default browser (GitHub device
/// login verification page). The URL is passed as an argv argument, never
/// through a shell.
#[tauri::command]
fn open_external(url: String) -> Result<(), String> {
    let target = validate_external_url(&url)?;
    let mut command = if cfg!(target_os = "macos") {
        let mut c = std::process::Command::new("open");
        c.arg(&target);
        c
    } else if cfg!(target_os = "windows") {
        let mut c = std::process::Command::new("cmd");
        c.args(["/C", "start", "", &target]);
        c
    } else {
        let mut c = std::process::Command::new("xdg-open");
        c.arg(&target);
        c
    };
    command.stdout(Stdio::null()).stderr(Stdio::null());
    let status = command
        .status()
        .map_err(|error| format!("Could not open the browser: {error}"))?;
    if !status.success() {
        return Err("Could not open the browser.".into());
    }
    Ok(())
}

fn main() {
    // `--version` / `-V` prints the package version and exits headless (used by
    // the release-workflows container smoke tests and packagers).
    if std::env::args().skip(1).any(|arg| arg == "--version" || arg == "-V") {
        println!("mothership-vibe {}", env!("CARGO_PKG_VERSION"));
        return;
    }
    tauri::Builder::default()
        // Native folder picker (xdg-desktop-portal / GTK dialog).
        .plugin(tauri_plugin_dialog::init())
        // Desktop notifications on run completion / PR created (PRD §5.1 A5).
        .plugin(tauri_plugin_notification::init())
        // Single-instance lock: a second launch focuses the existing window.
        .plugin(tauri_plugin_single_instance::init(|app, _argv, _cwd| {
            if let Some(window) = app.get_webview_window("main") {
                let _ = window.set_focus();
            }
        }))
        .setup(|app| {
            // Tauri resolves /usr/lib/<productName>; the nfpm packages use
            // /usr/lib/mothership-vibe, so resolve the directory that actually
            // holds the bundled sidecars.
            let resource_dir = supervisor::resolve_resource_dir(app.path().resource_dir().ok());
            let cfg = SidecarConfig::from_env(resource_dir);
            let supervisor = Supervisor::new(cfg);
            supervisor.start();
            app.manage(supervisor);
            // No native menubar: the app header is the only chrome, so the
            // window has no top title bar. The system tray keeps quick actions.
            app.manage(menu::ZoomState::default());
            if let Err(error) = tray::build_tray(app.handle()) {
                eprintln!("[tray] unavailable: {error}");
            }
            Ok(())
        })
        .on_menu_event(|app, event| {
            menu::handle_menu_event(app, event.id().as_ref());
        })
        .invoke_handler(tauri::generate_handler![
            vibe_sidecar_info,
            vibe_bootstrap,
            keyring_status,
            window_minimize,
            window_toggle_maximize,
            window_close,
            window_start_dragging,
            open_external,
            dialogs::pick_folder,
            notifications::vibe_notify,
        ])
        .build(tauri::generate_context!())
        .expect("error while building Mothership Vibe")
        .run(|app_handle, event| {
            if let tauri::RunEvent::Exit = event {
                if let Some(supervisor) = app_handle.try_state::<Arc<Supervisor>>() {
                    supervisor.shutdown();
                }
            }
        });
}

#[cfg(test)]
mod tests {
    use super::validate_external_url;

    #[test]
    fn validate_external_url_allows_http_and_https() {
        assert_eq!(
            validate_external_url("https://github.com/login/device").unwrap(),
            "https://github.com/login/device"
        );
        assert_eq!(
            validate_external_url("http://127.0.0.1:47613/verify").unwrap(),
            "http://127.0.0.1:47613/verify"
        );
    }

    #[test]
    fn validate_external_url_rejects_other_schemes_and_control_chars() {
        for bad in [
            "",
            "file:///etc/passwd",
            "javascript:alert(1)",
            "https://github.com/a b",
            "https://github.com/a\nhttps://evil.test",
            "--argument",
        ] {
            if validate_external_url(bad).is_ok() {
                panic!("expected invalid URL: {bad:?}");
            }
        }
    }
}
