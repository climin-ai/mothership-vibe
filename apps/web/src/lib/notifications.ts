import { isTauri } from './bootstrap';
import { notifyDesktop } from './desktop';
import { getPreferences } from './preferences';

/**
 * PRD §5.1 A5 — desktop notifications on run completion and PR creation.
 *
 * The OS notification itself is delivered by the Rust shell (`vibe_notify`,
 * apps/desktop/src-tauri/src/notifications.rs); this module only decides when
 * to fire and formats the copy. It is a no-op in a plain browser session, when
 * the user turned notifications off in Settings → Preferences, or when the
 * notification service is unavailable.
 */
export function notificationsEnabled(): boolean {
  return isTauri() && getPreferences().notifications;
}

async function send(title: string, body: string): Promise<void> {
  if (!notificationsEnabled()) return;
  try {
    await notifyDesktop(title, body);
  } catch {
    // Notification service unavailable — notifications are advisory.
  }
}

/** Fires when an agent turn settles (`ready` = finished, `error` = failed). */
export async function notifyRunComplete(
  sessionTitle: string | null | undefined,
  failed = false,
): Promise<void> {
  const name = sessionTitle?.trim() || 'Session';
  if (failed) {
    await send('Run failed', `${name} — the run did not finish.`);
    return;
  }
  await send('Run complete', `${name} — the agent finished this turn.`);
}

/** Fires once a pull request has been opened for a reviewed snapshot (`PR created`). */
export async function notifyPRCreated(prNumber: number, title?: string | null): Promise<void> {
  const label = title?.trim() || 'Pull request';
  await send('PR created', `PR #${prNumber} — ${label}`);
}

/** P5.7: fires when a Force run reaches a terminal status (`Force finished`). */
export async function notifyForceFinished(
  title: string | null | undefined,
  failed = false,
): Promise<void> {
  const name = title?.trim() || 'Force run';
  if (failed) {
    await send('Force failed', `${name} — the Force run did not finish.`);
    return;
  }
  await send('Force finished', `${name} — review the private diffs and apply what you want.`);
}
