import { isTauri } from './bootstrap';

/**
 * Thin wrappers around the Tauri shell commands (DESIGN.md §5.6, §6.1).
 *
 * - `pick_folder` opens the native folder chooser (returns the absolute path or
 *   null when cancelled).
 * - `window_minimize` / `window_toggle_maximize` / `window_close` back the
 *   in-app window controls for the frameless (`decorations: false`) window, and
 *   `window_start_dragging` lets the shell drag the window from empty surfaces.
 *
 * Outside Tauri (plain browser dev) every call is a safe no-op so the SPA still
 * renders; the folder picker returns null and the caller explains that the
 * picker needs the desktop app.
 */
interface TauriInternals {
  invoke?: (cmd: string, args?: Record<string, unknown>) => Promise<unknown>;
}

function invoke<T>(cmd: string, args?: Record<string, unknown>): Promise<T> {
  if (typeof window === 'undefined') {
    return Promise.reject(new Error('Desktop bridge unavailable.'));
  }
  const internals = (window as unknown as { __TAURI_INTERNALS__?: TauriInternals })
    .__TAURI_INTERNALS__;
  if (typeof internals?.invoke !== 'function') {
    return Promise.reject(new Error('Desktop bridge unavailable.'));
  }
  return internals.invoke(cmd, args) as Promise<T>;
}

/** Open the native folder picker; resolves to the chosen path or null. */
export async function pickFolder(): Promise<string | null> {
  if (!isTauri()) return null;
  const result = await invoke<string | null>('pick_folder');
  return typeof result === 'string' && result.length > 0 ? result : null;
}

export async function windowMinimize(): Promise<void> {
  if (!isTauri()) return;
  await invoke<void>('window_minimize');
}

/** Maximize a normal window or restore a maximized one; resolves to the new state. */
export async function windowToggleMaximize(): Promise<boolean> {
  if (!isTauri()) return false;
  const maximized = await invoke<boolean>('window_toggle_maximize');
  return maximized === true;
}

export async function windowClose(): Promise<void> {
  if (!isTauri()) return;
  await invoke<void>('window_close');
}

/** Starts dragging the frameless window from any non-interactive spot. */
export async function windowStartDrag(): Promise<void> {
  if (!isTauri()) return;
  await invoke<void>('window_start_dragging');
}

/**
 * Opens an external http(s) URL in the OS browser (VB-7 GitHub device login).
 * Inside Tauri this calls the Rust `open_external` command (validated http(s)
 * only, argv-safe); in plain browser dev it opens a new tab.
 */
export async function openExternal(url: string): Promise<void> {
  if (typeof window === 'undefined') return;
  if (isTauri()) {
    await invoke<void>('open_external', { url });
    return;
  }
  window.open(url, '_blank', 'noopener,noreferrer');
}

/**
 * Shows a native desktop notification through the Rust shell
 * (`vibe_notify`). No-op outside Tauri; rejects when the OS notification
 * service is unavailable so callers can ignore it.
 */
export async function notifyDesktop(title: string, body: string): Promise<void> {
  if (!isTauri()) return;
  await invoke<void>('vibe_notify', { title, body });
}
