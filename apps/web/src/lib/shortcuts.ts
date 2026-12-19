/**
 * Keyboard-first contract (DESIGN.md §6.7).
 *
 * One table drives the global shortcut handler, the command palette hints and
 * the Settings → Shortcuts / `?` shortcut map, so the displayed keys and the
 * handled keys can never drift apart.
 */
export type ShortcutId =
  | 'commandPalette'
  | 'quickOpen'
  | 'toggleRail'
  | 'toggleInspector'
  | 'newSession'
  | 'newChat'
  | 'closeTab'
  | 'switchWorkspace'
  | 'focusSearch'
  | 'openSettings';

export interface ShortcutKeyEvent {
  key: string;
  ctrlKey: boolean;
  metaKey: boolean;
  shiftKey: boolean;
  altKey: boolean;
}

export interface ShortcutDefinition {
  id: ShortcutId;
  /** Display keys, e.g. `Ctrl K`. */
  keys: string;
  label: string;
  /** Matched key (lowercase), or `1-9` for the workspace digits. */
  key: string;
  shift?: boolean;
  digit?: boolean;
}

export const SHORTCUTS: readonly ShortcutDefinition[] = [
  { id: 'commandPalette', keys: 'Ctrl K', label: 'Command palette', key: 'k' },
  { id: 'quickOpen', keys: 'Ctrl P', label: 'Quick open files', key: 'p' },
  { id: 'toggleRail', keys: 'Ctrl B', label: 'Toggle rail panel', key: 'b' },
  { id: 'toggleInspector', keys: 'Ctrl Shift I', label: 'Toggle inspector', key: 'i', shift: true },
  { id: 'newSession', keys: 'Ctrl N', label: 'New Code session', key: 'n' },
  { id: 'newChat', keys: 'Ctrl Shift N', label: 'New chat', key: 'n', shift: true },
  { id: 'closeTab', keys: 'Ctrl W', label: 'Close active session tab', key: 'w' },
  {
    id: 'switchWorkspace',
    keys: 'Ctrl 1…9',
    label: 'Switch workspace',
    key: '1-9',
    digit: true,
  },
  { id: 'focusSearch', keys: 'Ctrl F', label: 'Focus session search', key: 'f' },
  { id: 'openSettings', keys: 'Ctrl ,', label: 'Open Settings', key: ',' },
];

/** Extra rows for the shortcut map that are handled by the composer/palette. */
export const SHORTCUT_MAP_EXTRAS: ReadonlyArray<{ keys: string; label: string }> = [
  { keys: 'Enter / Shift Enter', label: 'Send / newline in the composer' },
  { keys: 'Escape', label: 'Stop streaming (composer focused) or close the top overlay' },
  { keys: '?', label: 'Show this shortcut map (in the palette)' },
];

export interface MatchedShortcut {
  id: ShortcutId;
  /** 1-based workspace index for `switchWorkspace`. */
  digit?: number;
}

/**
 * Resolve a keyboard event to a shortcut. Primary modifier is Ctrl or Cmd;
 * Alt combinations are never shortcuts. Matching is case-insensitive so
 * Shift+I still resolves `i` with `shift: true`.
 */
export function matchShortcut(event: ShortcutKeyEvent): MatchedShortcut | null {
  if (!(event.ctrlKey || event.metaKey) || event.altKey) return null;
  const key = event.key.toLowerCase();

  for (const shortcut of SHORTCUTS) {
    if (shortcut.digit) {
      if (/^[1-9]$/.test(key) && !event.shiftKey) {
        return { id: shortcut.id, digit: Number(key) };
      }
      continue;
    }
    if (key !== shortcut.key) continue;
    if (Boolean(shortcut.shift) !== event.shiftKey) continue;
    return { id: shortcut.id };
  }

  return null;
}

/** Display keys for one shortcut id (for `kbd` hints). */
export function shortcutKeys(id: ShortcutId): string {
  return SHORTCUTS.find((shortcut) => shortcut.id === id)?.keys ?? '';
}
