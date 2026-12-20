//! Native application menu (PRD §5.1 A5): File / Edit / View / Window / Help.
//!
//! Items with app behavior emit a `vibe-native-menu` DOM event into the main
//! webview; the SPA's VibeShell listener runs the same action as its keyboard
//! shortcut. Edit items use the platform predefined roles and zoom is applied
//! directly to the webview, so no business logic lives in Rust (languages.md
//! §6.5).

use std::sync::Mutex;

use tauri::menu::{Menu, MenuItem, PredefinedMenuItem, Submenu};
use tauri::{AppHandle, Manager, Runtime, WebviewWindow};

/// DOM event name the webview listens on (`window.addEventListener`).
pub const MENU_EVENT: &str = "vibe-native-menu";

pub const ID_NEW_SESSION: &str = "new-session";
pub const ID_NEW_CHAT: &str = "new-chat";
pub const ID_OPEN_FOLDER: &str = "open-folder";
pub const ID_SETTINGS: &str = "settings";
pub const ID_COMMAND_PALETTE: &str = "command-palette";
pub const ID_TOGGLE_RAIL: &str = "toggle-rail";
pub const ID_TOGGLE_INSPECTOR: &str = "toggle-inspector";
pub const ID_WELCOME_TOUR: &str = "welcome-tour";
pub const ID_ABOUT: &str = "about";
pub const ID_ZOOM_IN: &str = "zoom-in";
pub const ID_ZOOM_OUT: &str = "zoom-out";
pub const ID_ZOOM_RESET: &str = "zoom-reset";

/// Zoom bounds and step for the View → Zoom items.
pub const MIN_ZOOM: f64 = 0.5;
pub const MAX_ZOOM: f64 = 2.0;
pub const ZOOM_STEP: f64 = 0.1;

/// Zoom factor shared by the menu items (managed Tauri state).
#[derive(Debug)]
pub struct ZoomState(pub Mutex<f64>);

impl Default for ZoomState {
    fn default() -> Self {
        Self(Mutex::new(1.0))
    }
}

/// Zoom direction for the View menu.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ZoomDirection {
    In,
    Out,
}

/// Next zoom factor, clamped to [`MIN_ZOOM`, `MAX_ZOOM`] and rounded to one
/// decimal so repeated steps never drift (0.7 + 0.1 = 0.8, not 0.7999…).
pub fn next_zoom(current: f64, direction: ZoomDirection) -> f64 {
    let delta = match direction {
        ZoomDirection::In => ZOOM_STEP,
        ZoomDirection::Out => -ZOOM_STEP,
    };
    let next = (current + delta).clamp(MIN_ZOOM, MAX_ZOOM);
    (next * 10.0).round() / 10.0
}

fn emit_menu_event<R: Runtime>(app: &AppHandle<R>, id: &str) {
    if let Some(window) = app.get_webview_window("main") {
        let payload = serde_json::to_string(id).unwrap_or_else(|_| "\"\"".to_string());
        let script = format!(
            "window.dispatchEvent(new CustomEvent('{MENU_EVENT}', {{ detail: {payload} }}));"
        );
        let _ = window.eval(&script);
    }
}

/// Dispatches one app-action id to the webview as a `vibe-native-menu` event.
/// Shared by the native menu and the tray (P6.2) so both go through the same
/// Vibe Shell handler.
pub fn dispatch_menu_action<R: Runtime>(app: &AppHandle<R>, id: &str) {
    emit_menu_event(app, id);
}

fn apply_zoom<R: Runtime>(app: &AppHandle<R>, window: &WebviewWindow<R>, zoom: f64) {
    let _ = window.set_zoom(zoom);
    if let Some(state) = app.try_state::<ZoomState>() {
        if let Ok(mut current) = state.0.lock() {
            *current = zoom;
        }
    }
}

/// Builds the application menu. App-action items carry no GTK accelerator so
/// the webview's own keyboard map (Ctrl+N, Ctrl+K, …) stays the single handler;
/// only the native zoom items are bound (Ctrl+= / Ctrl+- / Ctrl+0).
pub fn build_menu<R: Runtime>(app: &AppHandle<R>) -> tauri::Result<Menu<R>> {
    let file = Submenu::with_items(
        app,
        "File",
        true,
        &[
            &MenuItem::with_id(app, ID_NEW_SESSION, "New Session", true, None::<&str>)?,
            &MenuItem::with_id(app, ID_NEW_CHAT, "New Chat", true, None::<&str>)?,
            &MenuItem::with_id(app, ID_OPEN_FOLDER, "Open Folder…", true, None::<&str>)?,
            &PredefinedMenuItem::separator(app)?,
            &MenuItem::with_id(app, ID_SETTINGS, "Settings…", true, None::<&str>)?,
            &PredefinedMenuItem::separator(app)?,
            &PredefinedMenuItem::quit(app, Some("Quit"))?,
        ],
    )?;

    let edit = Submenu::with_items(
        app,
        "Edit",
        true,
        &[
            &PredefinedMenuItem::undo(app, Some("Undo"))?,
            &PredefinedMenuItem::redo(app, Some("Redo"))?,
            &PredefinedMenuItem::separator(app)?,
            &PredefinedMenuItem::cut(app, Some("Cut"))?,
            &PredefinedMenuItem::copy(app, Some("Copy"))?,
            &PredefinedMenuItem::paste(app, Some("Paste"))?,
            &PredefinedMenuItem::select_all(app, Some("Select All"))?,
        ],
    )?;

    let view = Submenu::with_items(
        app,
        "View",
        true,
        &[
            &MenuItem::with_id(app, ID_COMMAND_PALETTE, "Command Palette", true, None::<&str>)?,
            &MenuItem::with_id(app, ID_TOGGLE_RAIL, "Toggle Rail Panel", true, None::<&str>)?,
            &MenuItem::with_id(app, ID_TOGGLE_INSPECTOR, "Toggle Inspector", true, None::<&str>)?,
            &PredefinedMenuItem::separator(app)?,
            &MenuItem::with_id(app, ID_ZOOM_IN, "Zoom In", true, Some("CmdOrCtrl+="))?,
            &MenuItem::with_id(app, ID_ZOOM_OUT, "Zoom Out", true, Some("CmdOrCtrl+-"))?,
            &MenuItem::with_id(app, ID_ZOOM_RESET, "Reset Zoom", true, Some("CmdOrCtrl+0"))?,
        ],
    )?;

    let window = Submenu::with_items(
        app,
        "Window",
        true,
        &[
            &PredefinedMenuItem::minimize(app, Some("Minimize"))?,
            &PredefinedMenuItem::maximize(app, Some("Maximize"))?,
            &PredefinedMenuItem::close_window(app, Some("Close Window"))?,
        ],
    )?;

    let help = Submenu::with_items(
        app,
        "Help",
        true,
        &[
            &MenuItem::with_id(app, ID_WELCOME_TOUR, "Welcome Tour", true, None::<&str>)?,
            &MenuItem::with_id(app, ID_ABOUT, "About Mothership Vibe", true, None::<&str>)?,
        ],
    )?;

    Menu::with_items(app, &[&file, &edit, &view, &window, &help])
}

/// Handles one native menu selection. Returns `true` when the event was
/// consumed (app or zoom items), `false` for platform predefined items.
pub fn handle_menu_event<R: Runtime>(app: &AppHandle<R>, id: &str) -> bool {
    match id {
        ID_ZOOM_IN | ID_ZOOM_OUT | ID_ZOOM_RESET => {
            let Some(window) = app.get_webview_window("main") else {
                return true;
            };
            let current = app
                .try_state::<ZoomState>()
                .and_then(|state| state.0.lock().ok().map(|zoom| *zoom))
                .unwrap_or(1.0);
            let zoom = match id {
                ID_ZOOM_IN => next_zoom(current, ZoomDirection::In),
                ID_ZOOM_OUT => next_zoom(current, ZoomDirection::Out),
                _ => 1.0,
            };
            apply_zoom(app, &window, zoom);
            true
        }
        ID_NEW_SESSION | ID_NEW_CHAT | ID_OPEN_FOLDER | ID_SETTINGS | ID_COMMAND_PALETTE
        | ID_TOGGLE_RAIL | ID_TOGGLE_INSPECTOR | ID_WELCOME_TOUR | ID_ABOUT => {
            dispatch_menu_action(app, id);
            true
        }
        _ => false,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn zoom_steps_are_clamped_and_rounded() {
        assert_eq!(next_zoom(1.0, ZoomDirection::In), 1.1);
        assert_eq!(next_zoom(1.0, ZoomDirection::Out), 0.9);
        assert_eq!(next_zoom(0.7, ZoomDirection::In), 0.8);
        assert_eq!(next_zoom(MAX_ZOOM, ZoomDirection::In), MAX_ZOOM);
        assert_eq!(next_zoom(MIN_ZOOM, ZoomDirection::Out), MIN_ZOOM);
        assert_eq!(next_zoom(1.95, ZoomDirection::In), MAX_ZOOM);
    }

    #[test]
    fn app_menu_ids_are_unique() {
        let ids = [
            ID_NEW_SESSION,
            ID_NEW_CHAT,
            ID_OPEN_FOLDER,
            ID_SETTINGS,
            ID_COMMAND_PALETTE,
            ID_TOGGLE_RAIL,
            ID_TOGGLE_INSPECTOR,
            ID_WELCOME_TOUR,
            ID_ABOUT,
            ID_ZOOM_IN,
            ID_ZOOM_OUT,
            ID_ZOOM_RESET,
        ];
        let mut unique = ids.to_vec();
        unique.sort_unstable();
        unique.dedup();
        assert_eq!(unique.len(), ids.len());
    }
}
