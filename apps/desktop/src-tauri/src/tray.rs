//! System tray icon (PRD §5.1 A5).
//!
//! The tray mirrors the window controls: left-click (or "Show") raises the
//! main window, "Hide" hides it (the sidecars keep running), and "Quit" exits
//! the app so the supervisor can shut the sidecars down. OS plumbing only.

use tauri::menu::{Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Manager, Runtime};

pub const TRAY_ID: &str = "main-tray";
pub const ID_TRAY_SHOW: &str = "tray-show";
pub const ID_TRAY_HIDE: &str = "tray-hide";
pub const ID_TRAY_QUIT: &str = "tray-quit";

/// Raises, unminimizes and focuses the main window.
pub fn show_main_window<R: Runtime>(app: &AppHandle<R>) {
    if let Some(window) = app.get_webview_window("main") {
        let _ = window.show();
        let _ = window.unminimize();
        let _ = window.set_focus();
    }
}

/// Hides the main window to the tray (sidecars stay alive).
pub fn hide_main_window<R: Runtime>(app: &AppHandle<R>) {
    if let Some(window) = app.get_webview_window("main") {
        let _ = window.hide();
    }
}

/// Builds and registers the tray icon with its Show / Hide / Quit menu.
pub fn build_tray<R: Runtime>(app: &AppHandle<R>) -> tauri::Result<()> {
    let show = MenuItem::with_id(app, ID_TRAY_SHOW, "Show Mothership Vibe", true, None::<&str>)?;
    let hide = MenuItem::with_id(app, ID_TRAY_HIDE, "Hide", true, None::<&str>)?;
    let quit = MenuItem::with_id(app, ID_TRAY_QUIT, "Quit", true, None::<&str>)?;
    let menu = Menu::with_items(
        app,
        &[&show, &hide, &PredefinedMenuItem::separator(app)?, &quit],
    )?;

    let mut builder = TrayIconBuilder::with_id(TRAY_ID)
        .tooltip("Mothership Vibe")
        .menu(&menu)
        .show_menu_on_left_click(false)
        .on_menu_event(|app, event| match event.id().as_ref() {
            ID_TRAY_SHOW => show_main_window(app),
            ID_TRAY_HIDE => hide_main_window(app),
            ID_TRAY_QUIT => app.exit(0),
            _ => {}
        })
        .on_tray_icon_event(|tray, event| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                ..
            } = event
            {
                show_main_window(tray.app_handle());
            }
        });
    if let Some(icon) = app.default_window_icon() {
        builder = builder.icon(icon.clone());
    }
    builder.build(app)?;
    Ok(())
}
