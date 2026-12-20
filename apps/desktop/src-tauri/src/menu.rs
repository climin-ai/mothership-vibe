//! Native menu actions for the system tray (no in-window menubar).
//!
//! The app has no GTK menubar — the Vibe Shell header is the only chrome. Tray
//! items emit a `vibe-native-menu` DOM event into the main webview; the SPA's
//! VibeShell listener runs the same action as its keyboard shortcut, so no
//! business logic lives in Rust (languages.md §6.5).

use std::sync::Mutex;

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

/// Zoom factor shared by the zoom actions (managed Tauri state).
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
/// Used by the tray (P6.2) so tray actions go through the same Vibe Shell
/// handler as keyboard shortcuts.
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
