//! Native desktop notifications (PRD §5.1 A5).
//!
//! The web layer calls `vibe_notify` when a run completes or a PR is created;
//! delivery is delegated to the OS notification daemon through
//! `tauri-plugin-notification`. This is OS plumbing only — no business logic
//! (languages.md §6.5).

use tauri::AppHandle;
use tauri_plugin_notification::NotificationExt;

/// Longest title kept in a desktop notification.
pub const MAX_TITLE_CHARS: usize = 80;
/// Longest body kept in a desktop notification.
pub const MAX_BODY_CHARS: usize = 240;
/// Fallback title when the caller sends an empty one.
pub const DEFAULT_TITLE: &str = "Mothership Vibe";

/// Trims a notification string to at most `max` Unicode scalar values,
/// collapsing surrounding whitespace and ending with `…` when cut.
pub fn clip(value: &str, max: usize) -> String {
    let trimmed = value.trim();
    if max == 0 {
        return String::new();
    }
    if trimmed.chars().count() <= max {
        return trimmed.to_string();
    }
    let mut out: String = trimmed.chars().take(max.saturating_sub(1)).collect();
    out.push('…');
    out
}

/// Normalises a notification's title and body: trimmed, clipped to the title
/// and body limits, with [`DEFAULT_TITLE`] when the title is empty.
pub fn normalize(title: &str, body: &str) -> (String, String) {
    let title = clip(title, MAX_TITLE_CHARS);
    let title = if title.is_empty() {
        DEFAULT_TITLE.to_string()
    } else {
        title
    };
    (title, clip(body, MAX_BODY_CHARS))
}

/// Shows a native desktop notification. Returns an error string when the OS
/// notification service is unavailable; the web layer treats that as a no-op.
#[tauri::command]
pub fn vibe_notify(app: AppHandle, title: String, body: String) -> Result<(), String> {
    let (title, body) = normalize(&title, &body);
    app.notification()
        .builder()
        .title(title)
        .body(body)
        .show()
        .map_err(|error| error.to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn clip_keeps_short_values_and_trims_whitespace() {
        assert_eq!(clip("  Run complete  ", 40), "Run complete");
        assert_eq!(clip("", 40), "");
    }

    #[test]
    fn clip_truncates_with_ellipsis_within_limit() {
        let long = "é".repeat(100);
        let out = clip(&long, 80);
        assert_eq!(out.chars().count(), 80);
        assert!(out.ends_with('…'));
        assert_eq!(clip("abc", 0), "");
    }

    #[test]
    fn clip_handles_exact_limit() {
        let exact = "x".repeat(MAX_BODY_CHARS);
        assert_eq!(clip(&exact, MAX_BODY_CHARS), exact);
    }

    #[test]
    fn normalize_falls_back_to_the_app_name_and_clips_both_fields() {
        assert_eq!(
            normalize("  ", "  body  "),
            (DEFAULT_TITLE.to_string(), "body".to_string())
        );
        let (title, body) = normalize(&"t".repeat(200), &"b".repeat(400));
        assert_eq!(title.chars().count(), MAX_TITLE_CHARS);
        assert!(title.ends_with('…'));
        assert_eq!(body.chars().count(), MAX_BODY_CHARS);
        assert!(body.ends_with('…'));
        // The canonical copy passes through unchanged.
        assert_eq!(
            normalize("Run complete", "Fix retry — the agent finished this turn."),
            (
                "Run complete".to_string(),
                "Fix retry — the agent finished this turn.".to_string()
            )
        );
    }
}
