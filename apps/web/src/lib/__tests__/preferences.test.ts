import { describe, expect, it } from 'vitest';
import {
  clampSidebarWidth,
  DEFAULT_PREFERENCES,
  DEFAULT_SIDEBAR_WIDTH,
  MAX_SIDEBAR_WIDTH,
  MIN_SIDEBAR_WIDTH,
  parsePreferences,
  PREFERENCES_STORAGE_KEY,
  readPreferences,
  timelineWidthClass,
  writePreferences,
  type PreferencesStorage,
} from '../preferences';

function memoryStorage(
  initial: string | null = null,
): PreferencesStorage & { value: string | null } {
  return {
    value: initial,
    getItem(key) {
      return key === PREFERENCES_STORAGE_KEY ? this.value : null;
    },
    setItem(key, value) {
      if (key === PREFERENCES_STORAGE_KEY) this.value = value;
    },
  };
}

describe('G5 preferences', () => {
  it('returns defaults for missing, corrupt or unavailable storage', () => {
    expect(readPreferences(null)).toEqual(DEFAULT_PREFERENCES);
    expect(readPreferences(memoryStorage())).toEqual(DEFAULT_PREFERENCES);
    expect(readPreferences(memoryStorage('{not json'))).toEqual(DEFAULT_PREFERENCES);
    expect(parsePreferences({ timelineWidth: 'giant', defaultComposerMode: 'next' })).toEqual(
      DEFAULT_PREFERENCES,
    );
  });

  it('round-trips valid preferences and persists under the dedicated key', () => {
    const storage = memoryStorage();
    const next = {
      ...DEFAULT_PREFERENCES,
      timelineWidth: 'wide' as const,
      sidebarWidth: 300,
      wrapCodeBlocks: true,
      collapseLongMessages: false,
      expandDiffViewer: false,
      showStatusBar: false,
      showWelcomeTour: false,
      defaultComposerMode: 'plan' as const,
      defaultReasoningEffort: 'low' as const,
    };

    expect(writePreferences(next, storage)).toBe(true);
    expect(storage.value).toContain('"timelineWidth":"wide"');
    expect(storage.value).toContain('"sidebarWidth":300');
    expect(readPreferences(storage)).toEqual(next);
  });

  it('fails safe when storage throws', () => {
    const hostile: PreferencesStorage = {
      getItem() {
        throw new Error('denied');
      },
      setItem() {
        throw new Error('denied');
      },
    };
    expect(readPreferences(hostile)).toEqual(DEFAULT_PREFERENCES);
    expect(writePreferences(DEFAULT_PREFERENCES, hostile)).toBe(false);
  });
});

describe('G8 sidebar width and timeline width', () => {
  it('exports the documented sidebar bounds and default', () => {
    expect(MIN_SIDEBAR_WIDTH).toBe(180);
    expect(MAX_SIDEBAR_WIDTH).toBe(380);
    expect(DEFAULT_SIDEBAR_WIDTH).toBe(240);
    expect(DEFAULT_PREFERENCES.sidebarWidth).toBe(240);
  });

  it('clamps finite widths, rounds to an integer and falls back to 240', () => {
    expect(clampSidebarWidth(120)).toBe(180);
    expect(clampSidebarWidth(500)).toBe(380);
    expect(clampSidebarWidth(280.6)).toBe(281);
    expect(clampSidebarWidth(180)).toBe(180);
    expect(clampSidebarWidth(380)).toBe(380);
    expect(clampSidebarWidth(Number.NaN)).toBe(240);
    expect(clampSidebarWidth(Number.POSITIVE_INFINITY)).toBe(240);
    expect(clampSidebarWidth('300')).toBe(240);
    expect(clampSidebarWidth(null)).toBe(240);
    expect(clampSidebarWidth(undefined)).toBe(240);
  });

  it('parses sidebarWidth through the clamp with a safe fallback', () => {
    expect(parsePreferences({ sidebarWidth: 90 }).sidebarWidth).toBe(180);
    expect(parsePreferences({ sidebarWidth: 999 }).sidebarWidth).toBe(380);
    expect(parsePreferences({ sidebarWidth: 300.4 }).sidebarWidth).toBe(300);
    expect(parsePreferences({ sidebarWidth: 'wide' }).sidebarWidth).toBe(240);
    expect(parsePreferences({}).sidebarWidth).toBe(240);
  });

  it('maps timeline widths to the wider centred canvas classes', () => {
    expect(timelineWidthClass('comfortable')).toBe('max-w-[960px]');
    expect(timelineWidthClass('wide')).toBe('max-w-[1200px]');
  });
});
