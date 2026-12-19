//! OS keyring integration: the 32-byte AES-256-GCM master key.
//!
//! On first boot a random 32-byte key is created and stored in the system
//! keyring (Secret Service on Linux: GNOME Keyring / KWallet) under the service
//! name `VIBE_KEYRING_SERVICE` (default `ai.climin.mothership-vibe`). The key is
//! handed to the Go sidecar over stdin at spawn — never env, argv or disk.
//! When the keyring is unavailable the app fails closed: secrets cannot be
//! saved or read and `GET /api/v1/system` reports `keyring.available: false`.

use std::fmt::Write as _;
use std::time::{SystemTime, UNIX_EPOCH};

use serde::Serialize;

const MASTER_KEY_USER: &str = "master-key";
const CREATED_AT_USER: &str = "master-key-created-at";
const DEFAULT_SERVICE: &str = "ai.climin.mothership-vibe";
const KEY_BYTES: usize = 32;

/// The master key and when it was created (ISO-8601 UTC).
#[derive(Debug, Clone)]
pub struct MasterKey {
    pub hex: String,
    pub created_at: String,
}

/// Read-only keyring status for the `keyring_status` Tauri command.
#[derive(Debug, Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct KeyringStatus {
    pub available: bool,
    pub master_key_created_at: Option<String>,
}

/// Service name from `VIBE_KEYRING_SERVICE` or the default.
pub fn service_name() -> String {
    std::env::var("VIBE_KEYRING_SERVICE")
        .ok()
        .filter(|s| !s.trim().is_empty())
        .unwrap_or_else(|| DEFAULT_SERVICE.to_string())
}

/// Load the master key from the keyring, creating it on first boot.
/// Returns an error when the keyring is unavailable (fail closed).
pub fn get_or_create_master_key() -> Result<MasterKey, String> {
    let service = service_name();
    let entry = keyring::Entry::new(&service, MASTER_KEY_USER).map_err(|e| e.to_string())?;

    match entry.get_password() {
        Ok(hex) => {
            validate_hex_key(&hex)?;
            let created_at = keyring::Entry::new(&service, CREATED_AT_USER)
                .ok()
                .and_then(|e| e.get_password().ok())
                .unwrap_or_default();
            Ok(MasterKey { hex, created_at })
        }
        Err(keyring::Error::NoEntry) => {
            let hex = generate_hex_key()?;
            entry.set_password(&hex).map_err(|e| e.to_string())?;
            let created_at = now_iso8601();
            if let Ok(e) = keyring::Entry::new(&service, CREATED_AT_USER) {
                let _ = e.set_password(&created_at);
            }
            Ok(MasterKey { hex, created_at })
        }
        Err(err) => Err(err.to_string()),
    }
}

/// Status for the UI: tries to load (or create) the key and reports the result.
pub fn status() -> KeyringStatus {
    match get_or_create_master_key() {
        Ok(key) => KeyringStatus {
            available: true,
            master_key_created_at: if key.created_at.is_empty() {
                None
            } else {
                Some(key.created_at)
            },
        },
        Err(_) => KeyringStatus {
            available: false,
            master_key_created_at: None,
        },
    }
}

/// 32 random bytes as 64 lowercase hex characters.
pub fn generate_hex_key() -> Result<String, String> {
    let mut bytes = [0u8; KEY_BYTES];
    getrandom::fill(&mut bytes).map_err(|e| format!("OS randomness unavailable: {e}"))?;
    let mut out = String::with_capacity(KEY_BYTES * 2);
    for b in bytes {
        let _ = write!(out, "{b:02x}");
    }
    Ok(out)
}

/// A master key must be exactly 64 hex characters (32 bytes).
pub fn validate_hex_key(hex: &str) -> Result<(), String> {
    let trimmed = hex.trim();
    if trimmed.len() != KEY_BYTES * 2 {
        return Err(format!(
            "master key must be {} hex characters, got {}",
            KEY_BYTES * 2,
            trimmed.len()
        ));
    }
    if !trimmed
        .chars()
        .all(|c| c.is_ascii_hexdigit() && !c.is_ascii_uppercase())
    {
        return Err("master key must be lowercase hex".to_string());
    }
    Ok(())
}

/// Current UTC time as `YYYY-MM-DDTHH:MM:SS.000Z` without external crates.
fn now_iso8601() -> String {
    let secs = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0);
    let days = secs.div_euclid(86_400);
    let rem = secs.rem_euclid(86_400);
    let (year, month, day) = civil_from_days(days);
    let (h, m, s) = (rem / 3600, (rem % 3600) / 60, rem % 60);
    format!("{year:04}-{month:02}-{day:02}T{h:02}:{m:02}:{s:02}.000Z")
}

/// Days since 1970-01-01 -> (year, month, day). Howard Hinnant's algorithm.
fn civil_from_days(days: i64) -> (i64, i64, i64) {
    let z = days + 719_468;
    let era = if z >= 0 { z } else { z - 146_096 } / 146_097;
    let doe = z - era * 146_097;
    let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365;
    let y = yoe + era * 400;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let d = doy - (153 * mp + 2) / 5 + 1;
    let m = if mp < 10 { mp + 3 } else { mp - 9 };
    (if m <= 2 { y + 1 } else { y }, m, d)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn generated_key_is_64_lowercase_hex_and_random() {
        let a = generate_hex_key().expect("key");
        let b = generate_hex_key().expect("key");
        assert_eq!(a.len(), 64);
        assert!(a.chars().all(|c| c.is_ascii_hexdigit() && !c.is_ascii_uppercase()));
        assert_ne!(a, b);
        validate_hex_key(&a).expect("valid");
    }

    #[test]
    fn validate_hex_key_rejects_bad_input() {
        assert!(validate_hex_key("").is_err());
        assert!(validate_hex_key("abcd").is_err());
        assert!(validate_hex_key(&"A".repeat(64)).is_err());
        assert!(validate_hex_key(&"g".repeat(64)).is_err());
        assert!(validate_hex_key(&"a".repeat(63)).is_err());
        assert!(validate_hex_key(&"a".repeat(65)).is_err());
        assert!(validate_hex_key(&"a".repeat(64)).is_ok());
    }

    #[test]
    fn iso8601_formats_known_timestamps() {
        // 2026-12-19T09:50:00Z = 1797673800 seconds since epoch.
        assert_eq!(now_iso8601().len(), 24);
        assert!(now_iso8601().ends_with('Z'));
        let (y, m, d) = civil_from_days(0);
        assert_eq!((y, m, d), (1970, 1, 1));
        let (y, m, d) = civil_from_days(20_806); // 2026-12-19
        assert_eq!((y, m, d), (2026, 12, 19));
    }
}
