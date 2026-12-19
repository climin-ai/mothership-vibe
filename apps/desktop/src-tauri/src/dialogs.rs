//! Native desktop dialogs exposed to the SPA as Tauri commands.
//!
//! `pick_folder` opens the OS folder chooser (xdg-desktop-portal / GTK file
//! dialog) and returns the absolute path the user picked, or null when the
//! dialog is cancelled. The SPA then calls `POST /api/v1/workspaces` with that
//! path to register it.

use tauri::AppHandle;
use tauri_plugin_dialog::DialogExt;

/// Open the native folder picker and return the chosen absolute path.
#[tauri::command]
pub async fn pick_folder(app: AppHandle) -> Option<String> {
    let handle = app.clone();
    // The dialog is blocking; run it off the async runtime's worker thread.
    tauri::async_runtime::spawn_blocking(move || {
        handle
            .dialog()
            .file()
            .blocking_pick_folder()
            .and_then(|file_path| file_path.into_path().ok())
            .map(|path| path.to_string_lossy().into_owned())
    })
    .await
    .ok()
    .flatten()
}
