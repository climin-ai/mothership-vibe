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

export type TimelineWidth = 'comfortable' | 'wide';
export type DefaultComposerMode = Extract<SessionMode, 'build' | 'plan' | 'ask'>;

export interface Preferences {
  timelineWidth: TimelineWidth;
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
}

export const DEFAULT_PREFERENCES: Preferences = {
  timelineWidth: 'comfortable',
  sidebarWidth: DEFAULT_SIDEBAR_WIDTH,
  wrapCodeBlocks: false,
  collapseLongMessages: true,
  expandDiffViewer: true,
  showWelcomeTour: true,
  openCockpitOnLaunch: true,
  notifications: true,
  defaultComposerMode: 'build',
  defaultReasoningEffort: 'max',
};

/** G8: clamp any persisted or dragged sidebar width to the documented bounds. */
export function clampSidebarWidth(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return DEFAULT_SIDEBAR_WIDTH;
  return Math.min(MAX_SIDEBAR_WIDTH, Math.max(MIN_SIDEBAR_WIDTH, Math.round(value)));
}

/** Map the timeline width preference to its centred canvas class (DESIGN.md §6.2). */
export function timelineWidthClass(timelineWidth: TimelineWidth): string {
  return timelineWidth === 'wide' ? 'max-w-[1080px]' : 'max-w-[860px]';
}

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

  const timelineWidth =
    record.timelineWidth === 'wide' || record.timelineWidth === 'comfortable'
      ? record.timelineWidth
      : DEFAULT_PREFERENCES.timelineWidth;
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

  return {
    timelineWidth,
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
