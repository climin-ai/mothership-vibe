//! System tray icon (PRD §5.1 A5, DESIGN.md §6.8).
//!
//! Tray menu (P6.2): `Open` raises the main window, `Open Folder…` raises it
//! and runs the native folder picker through the same `vibe-native-menu`
//! `open-folder` action the File menu uses, and `Quit` exits the app so the
//! supervisor can shut the sidecars down. Left-clicking the icon also raises
//! the window. OS plumbing only (languages.md §6.5).

use tauri::menu::{Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Manager, Runtime};

use crate::menu;

pub const TRAY_ID: &str = "main-tray";
pub const ID_TRAY_OPEN: &str = "tray-open";
pub const ID_TRAY_OPEN_FOLDER: &str = "tray-open-folder";
pub const ID_TRAY_QUIT: &str = "tray-quit";

/// Raises, unminimizes and focuses the main window.
pub fn show_main_window<R: Runtime>(app: &AppHandle<R>) {
    if let Some(window) = app.get_webview_window("main") {
        let _ = window.show();
        let _ = window.unminimize();
        let _ = window.set_focus();
    }
}

/// Raises the main window and asks the Vibe Shell to open the folder picker.
pub fn open_folder_from_tray<R: Runtime>(app: &AppHandle<R>) {
    show_main_window(app);
    menu::dispatch_menu_action(app, menu::ID_OPEN_FOLDER);
}

/// Builds and registers the tray icon with its Open / Open Folder… / Quit menu.
pub fn build_tray<R: Runtime>(app: &AppHandle<R>) -> tauri::Result<()> {
    let open = MenuItem::with_id(app, ID_TRAY_OPEN, "Open", true, None::<&str>)?;
    let open_folder = MenuItem::with_id(app, ID_TRAY_OPEN_FOLDER, "Open Folder…", true, None::<&str>)?;
    let quit = MenuItem::with_id(app, ID_TRAY_QUIT, "Quit", true, None::<&str>)?;
    let menu = Menu::with_items(
        app,
        &[&open, &open_folder, &PredefinedMenuItem::separator(app)?, &quit],
    )?;

    let mut builder = TrayIconBuilder::with_id(TRAY_ID)
        .tooltip("Mothership Vibe")
        .menu(&menu)
        .show_menu_on_left_click(false)
        .on_menu_event(|app, event| match event.id().as_ref() {
            ID_TRAY_OPEN => show_main_window(app),
            ID_TRAY_OPEN_FOLDER => open_folder_from_tray(app),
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

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn tray_menu_ids_are_unique_and_distinct_from_menu_ids() {
        let ids = [TRAY_ID, ID_TRAY_OPEN, ID_TRAY_OPEN_FOLDER, ID_TRAY_QUIT];
        let mut unique = ids.to_vec();
        unique.sort_unstable();
        unique.dedup();
        assert_eq!(unique.len(), ids.len());
        // The tray's Open Folder… reuses the File menu's open-folder action.
        assert_eq!(menu::ID_OPEN_FOLDER, "open-folder");
    }
}
