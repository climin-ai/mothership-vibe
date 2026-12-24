import { useSyncExternalStore } from 'react';
import { REASONING_EFFORTS, type ReasoningEffort, type SessionMode } from '@mothership/shared';
import { dismissWelcomeTour, resetWelcomeTour } from './welcome-tour';

/**
 * G5 — live application preferences persisted under `mothership.preferences`.
 *
 * Every toggle is wired to real UI behavior; storage is guarded like `theme.ts`
 * and corrupt/missing values fall back to safe defaults.
 */
export const PREFERENCES_STORAGE_KEY = 'mothership.preferences';

/** Rail panel resize bounds in CSS pixels (DESIGN.md §5.6: 200–360, default 256). */
export const MIN_SIDEBAR_WIDTH = 200;
export const MAX_SIDEBAR_WIDTH = 360;
export const DEFAULT_SIDEBAR_WIDTH = 256;

export type DefaultComposerMode = Extract<SessionMode, 'build' | 'plan' | 'ask'>;

export interface Preferences {
  sidebarWidth: number;
  wrapCodeBlocks: boolean;
  collapseLongMessages: boolean;
  expandDiffViewer: boolean;
  showWelcomeTour: boolean;
  /** C1: show the Cockpit landing dashboard at startup (off reopens the last session). */
  openCockpitOnLaunch: boolean;
  /** P3.10: native desktop notifications on run completion / PR created. */
  notifications: boolean;
  defaultComposerMode: DefaultComposerMode;
  defaultReasoningEffort: ReasoningEffort;
  /** Phase 9 MR-5: pause after a validated Code Brief so it can be reviewed. */
  briefReview: boolean;
  /** Phase 9 MR-5: automatic correction rounds after verification (0–2). */
  correctionLimit: number;
}

export const DEFAULT_PREFERENCES: Preferences = {
  sidebarWidth: DEFAULT_SIDEBAR_WIDTH,
  wrapCodeBlocks: false,
  collapseLongMessages: true,
  expandDiffViewer: true,
  showWelcomeTour: true,
  openCockpitOnLaunch: true,
  notifications: true,
  defaultComposerMode: 'build',
  defaultReasoningEffort: 'default',
  briefReview: false,
  correctionLimit: 2,
};

/** G8: clamp any persisted or dragged sidebar width to the documented bounds. */
export function clampSidebarWidth(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return DEFAULT_SIDEBAR_WIDTH;
  return Math.min(MAX_SIDEBAR_WIDTH, Math.max(MIN_SIDEBAR_WIDTH, Math.round(value)));
}

/**
 * The canvas column width (DESIGN.md §6.2): ONE width for the transcript and
 * the composer dock, so both are centred on the same axis with the same side
 * padding. There is no per-user compact/wide choice any more.
 */
export const CANVAS_MAX_WIDTH = 'max-w-[1080px]';

export interface PreferencesStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}

function browserStorage(): PreferencesStorage | null {
  try {
    if (typeof window === 'undefined') return null;
    return window.localStorage;
  } catch {
    return null;
  }
}

function booleanOr(value: unknown, fallback: boolean): boolean {
  return typeof value === 'boolean' ? value : fallback;
}

export function parsePreferences(raw: unknown): Preferences {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return DEFAULT_PREFERENCES;
  const record = raw as Record<string, unknown>;

  const defaultComposerMode =
    record.defaultComposerMode === 'build' ||
    record.defaultComposerMode === 'plan' ||
    record.defaultComposerMode === 'ask'
      ? record.defaultComposerMode
      : DEFAULT_PREFERENCES.defaultComposerMode;
  const defaultReasoningEffort =
    typeof record.defaultReasoningEffort === 'string' &&
    (REASONING_EFFORTS as readonly string[]).includes(record.defaultReasoningEffort)
      ? (record.defaultReasoningEffort as ReasoningEffort)
      : DEFAULT_PREFERENCES.defaultReasoningEffort;
  const correctionLimit =
    typeof record.correctionLimit === 'number' && Number.isFinite(record.correctionLimit)
      ? Math.min(2, Math.max(0, Math.round(record.correctionLimit)))
      : DEFAULT_PREFERENCES.correctionLimit;

  return {
    sidebarWidth: clampSidebarWidth(record.sidebarWidth),
    wrapCodeBlocks: booleanOr(record.wrapCodeBlocks, DEFAULT_PREFERENCES.wrapCodeBlocks),
    collapseLongMessages: booleanOr(
      record.collapseLongMessages,
      DEFAULT_PREFERENCES.collapseLongMessages,
    ),
    expandDiffViewer: booleanOr(record.expandDiffViewer, DEFAULT_PREFERENCES.expandDiffViewer),
    showWelcomeTour: booleanOr(record.showWelcomeTour, DEFAULT_PREFERENCES.showWelcomeTour),
    openCockpitOnLaunch: booleanOr(record.openCockpitOnLaunch, DEFAULT_PREFERENCES.openCockpitOnLaunch),
    notifications: booleanOr(record.notifications, DEFAULT_PREFERENCES.notifications),
    defaultComposerMode,
    defaultReasoningEffort,
    briefReview: booleanOr(record.briefReview, DEFAULT_PREFERENCES.briefReview),
    correctionLimit,
  };
}

export function readPreferences(
  storage: PreferencesStorage | null = browserStorage(),
): Preferences {
  if (!storage) return DEFAULT_PREFERENCES;

  try {
    const raw = storage.getItem(PREFERENCES_STORAGE_KEY);
    if (!raw) return DEFAULT_PREFERENCES;
    return parsePreferences(JSON.parse(raw));
  } catch {
    return DEFAULT_PREFERENCES;
  }
}

export function writePreferences(
  preferences: Preferences,
  storage: PreferencesStorage | null = browserStorage(),
): boolean {
  if (!storage) return false;
  try {
    storage.setItem(PREFERENCES_STORAGE_KEY, JSON.stringify(preferences));
    return true;
  } catch {
    return false;
  }
}

let currentPreferences: Preferences | null = null;
const listeners = new Set<() => void>();

export function getPreferences(): Preferences {
  if (!currentPreferences) currentPreferences = readPreferences();
  return currentPreferences;
}

export function setPreferences(patch: Partial<Preferences>): Preferences {
  const previous = getPreferences();
  const next = parsePreferences({ ...previous, ...patch });

  if (previous.showWelcomeTour !== next.showWelcomeTour) {
    if (next.showWelcomeTour) resetWelcomeTour();
    else dismissWelcomeTour();
  }

  currentPreferences = next;
  writePreferences(next);
  for (const listener of listeners) listener();
  return next;
}

/** G8: readable alias used by live layout interactions (sidebar resize). */
export function updatePreferences(patch: Partial<Preferences>): Preferences {
  return setPreferences(patch);
}

export function subscribePreferences(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function usePreferences(): Preferences {
  return useSyncExternalStore(subscribePreferences, getPreferences, () => DEFAULT_PREFERENCES);
}
