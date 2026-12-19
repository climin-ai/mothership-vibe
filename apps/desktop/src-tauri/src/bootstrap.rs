//! `vibe_bootstrap` command: hands the SPA the loopback API base URL and the
//! per-launch bearer token. The token lives only in memory in the webview.

use std::sync::Arc;

use serde::Serialize;
use tauri::State;

use crate::supervisor::Supervisor;

#[derive(Debug, Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct BootstrapInfo {
    pub api_base_url: String,
    pub token: String,
    pub data_dir: String,
}

/// Implementation behind the `vibe_bootstrap` Tauri command in main.rs.
pub fn bootstrap_info(supervisor: State<'_, Arc<Supervisor>>) -> Result<BootstrapInfo, String> {
    let (api_base_url, token) = supervisor
        .endpoint()
        .ok_or_else(|| "Sidecar is not ready yet".to_string())?;
    Ok(BootstrapInfo {
        api_base_url,
        token,
        data_dir: supervisor.data_dir().to_string_lossy().into_owned(),
    })
}
