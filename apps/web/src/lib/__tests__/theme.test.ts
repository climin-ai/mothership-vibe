import fs from 'node:fs';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  applyPreferredTheme,
  applyResolvedTheme,
  DEFAULT_THEME_PREFERENCE,
  getThemePreference,
  initializeThemeRuntime,
  isThemePreference,
  readStoredThemePreference,
  resolveTheme,
  setThemePreference,
  systemPrefersDark,
  THEME_PREFERENCES,
  THEME_STORAGE_KEY,
  writeStoredThemePreference,
  type MediaQueryLike,
  type ThemeStorage,
} from '../theme';
import { compileThemeBootstrap, THEME_BOOTSTRAP_URL, THEME_SOURCE_PATH } from '../theme-bootstrap';

/**
 * E2 — persistent appearance preferences.
 *
 * The module under test is dependency-free on purpose, so these tests hand it
 * fakes for `localStorage`, `matchMedia` and the document element. They pin the
 * contract in `DESIGN.md` §2.6: dark is the first-visit default whatever the OS
 * prefers, corrupt storage is not a preference, and an explicit Dark or Light
 * choice is deaf to operating-system changes.
 */

/** A `Storage` stand-in that records what was written. */
function fakeStorage(initial?: string | null): ThemeStorage & { value: string | null } {
  return {
    value: initial ?? null,
    getItem(key: string) {
      return key === THEME_STORAGE_KEY ? this.value : null;
    },
    setItem(key: string, value: string) {
      if (key === THEME_STORAGE_KEY) this.value = value;
    },
  };
}

/** A `Storage` stand-in that throws, like disabled storage in a sandbox. */
function throwingStorage(): ThemeStorage {
  return {
    getItem() {
      throw new Error('SecurityError: storage is disabled');
    },
    setItem() {
      throw new Error('SecurityError: storage is disabled');
    },
  };
}

/** A `MediaQueryList` stand-in that records listener wiring. */
function fakeMedia(matches: boolean) {
  const listeners = new Set<() => void>();

  const media: MediaQueryLike & {
    listeners: Set<() => void>;
    emit(next: boolean): void;
  } = {
    matches,
    listeners,
    addEventListener(_type, listener) {
      listeners.add(listener);
    },
    removeEventListener(_type, listener) {
      listeners.delete(listener);
    },
    emit(next) {
      media.matches = next;
      for (const listener of listeners) listener();
    },
  };

  return media;
}

/** A document element stand-in. */
function fakeRoot() {
  const classes = new Set<string>();

  return {
    classes,
    style: { colorScheme: '' },
    classList: {
      toggle(name: string, force: boolean) {
        if (force) classes.add(name);
        else classes.delete(name);
      },
    },
  };
}

/** Install the browser globals the module reads lazily. */
function installBrowser(options: {
  storage?: ThemeStorage | null;
  media?: ReturnType<typeof fakeMedia> | null;
  root?: ReturnType<typeof fakeRoot>;
}) {
  const root = options.root ?? fakeRoot();
  const media = options.media ?? null;

  vi.stubGlobal('document', { documentElement: root });
  vi.stubGlobal('window', {
    get localStorage() {
      if (options.storage === null) throw new Error('SecurityError: storage is disabled');
      return options.storage;
    },
    matchMedia: () => media,
  });

  return { root, media };
}

beforeEach(() => {
  // Every test starts from "no preference, no browser".
  vi.unstubAllGlobals();
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('E2 preference model', () => {
  it('accepts exactly dark, light and system', () => {
    expect(THEME_PREFERENCES).toEqual(['dark', 'light', 'system']);

    for (const value of THEME_PREFERENCES) expect(isThemePreference(value)).toBe(true);

    for (const value of ['', 'auto', 'true', 'dark ', 'DARK', '{}', 'null', 0, null, undefined]) {
      expect(isThemePreference(value), String(value)).toBe(false);
    }
  });

  it('defaults to dark when nothing is stored', () => {
    expect(DEFAULT_THEME_PREFERENCE).toBe('dark');
    expect(readStoredThemePreference(fakeStorage(null))).toBe('dark');
  });

  it('reads each accepted preference back', () => {
    for (const preference of THEME_PREFERENCES) {
      expect(readStoredThemePreference(fakeStorage(preference))).toBe(preference);
    }
  });

  it('persists the preference under one documented key', () => {
    const storage = fakeStorage(null);

    expect(writeStoredThemePreference('light', storage)).toBe(true);
    expect(storage.value).toBe('light');
    expect(THEME_STORAGE_KEY).toBe('mothership.appearance');
  });
});

describe('E2 corrupted and unavailable storage', () => {
  it('falls back to dark for every corrupt value without throwing', () => {
    for (const corrupt of [
      '',
      'auto',
      'true',
      '{"theme":"light"}',
      '   ',
      'light\n',
      'undefined',
    ]) {
      const storage = fakeStorage(corrupt);
      expect(() => readStoredThemePreference(storage)).not.toThrow();
      expect(readStoredThemePreference(storage), JSON.stringify(corrupt)).toBe('dark');
    }
  });

  it('falls back to dark when getItem throws', () => {
    expect(() => readStoredThemePreference(throwingStorage())).not.toThrow();
    expect(readStoredThemePreference(throwingStorage())).toBe('dark');
  });

  it('falls back to dark when storage itself is unavailable', () => {
    expect(readStoredThemePreference(null)).toBe('dark');
  });

  it('reports a failed write instead of throwing', () => {
    expect(() => writeStoredThemePreference('light', throwingStorage())).not.toThrow();
    expect(writeStoredThemePreference('light', throwingStorage())).toBe(false);
    expect(writeStoredThemePreference('light', null)).toBe(false);
  });

  it('applies dark when the whole browser surface throws', () => {
    const root = fakeRoot();
    vi.stubGlobal('document', { documentElement: root });
    vi.stubGlobal('window', {
      get localStorage(): Storage {
        throw new Error('SecurityError');
      },
      matchMedia: () => {
        throw new Error('SecurityError');
      },
    });

    expect(() => applyPreferredTheme()).not.toThrow();
    expect(root.classes.has('dark')).toBe(true);
  });
});

describe('E2 effective theme resolution', () => {
  it('resolves system from the OS preference', () => {
    expect(resolveTheme('system', true)).toBe('dark');
    expect(resolveTheme('system', false)).toBe('light');
  });

  it('ignores the OS in explicit dark and light', () => {
    expect(resolveTheme('dark', false)).toBe('dark');
    expect(resolveTheme('dark', true)).toBe('dark');
    expect(resolveTheme('light', true)).toBe('light');
    expect(resolveTheme('light', false)).toBe('light');
  });

  it('treats a missing media query as no dark preference', () => {
    expect(systemPrefersDark(null)).toBe(false);
    expect(systemPrefersDark(undefined)).toBe(false);
    expect(systemPrefersDark(fakeMedia(true))).toBe(true);
  });

  it('toggles the dark class and the colour scheme together', () => {
    const root = fakeRoot();

    applyResolvedTheme('light', root as unknown as HTMLElement);
    expect(root.classes.has('dark')).toBe(false);
    expect(root.style.colorScheme).toBe('light');

    applyResolvedTheme('dark', root as unknown as HTMLElement);
    expect(root.classes.has('dark')).toBe(true);
    expect(root.style.colorScheme).toBe('dark');
  });

  it('is a no-op without a document element', () => {
    expect(() => applyResolvedTheme('dark', null)).not.toThrow();
  });
});

describe('E2 first visit', () => {
  it('renders dark even when the operating system prefers light', () => {
    const { root } = installBrowser({ storage: fakeStorage(null), media: fakeMedia(false) });

    expect(applyPreferredTheme()).toBe('dark');
    expect(root.classes.has('dark')).toBe(true);
    expect(root.style.colorScheme).toBe('dark');
  });

  it('renders dark when the operating system prefers dark too', () => {
    const { root } = installBrowser({ storage: fakeStorage(null), media: fakeMedia(true) });

    expect(applyPreferredTheme()).toBe('dark');
    expect(root.classes.has('dark')).toBe(true);
  });
});

describe('E2 runtime and the operating-system listener', () => {
  it('registers no listener for an explicit dark preference', () => {
    const media = fakeMedia(false);
    installBrowser({ storage: fakeStorage('dark'), media });

    initializeThemeRuntime();

    expect(media.listeners.size).toBe(0);
  });

  it('registers no listener for an explicit light preference', () => {
    const media = fakeMedia(true);
    const { root } = installBrowser({ storage: fakeStorage('light'), media });

    initializeThemeRuntime();

    expect(media.listeners.size).toBe(0);
    expect(root.classes.has('dark')).toBe(false);
  });

  it('registers exactly one listener in system mode and follows OS changes', () => {
    const media = fakeMedia(false);
    const { root } = installBrowser({ storage: fakeStorage('system'), media });

    initializeThemeRuntime();

    expect(media.listeners.size).toBe(1);
    expect(root.classes.has('dark')).toBe(false);

    media.emit(true);
    expect(root.classes.has('dark')).toBe(true);
    expect(root.style.colorScheme).toBe('dark');

    media.emit(false);
    expect(root.classes.has('dark')).toBe(false);
  });

  it('attaches on switching to system and detaches on switching away', () => {
    const media = fakeMedia(true);
    const { root } = installBrowser({ storage: fakeStorage('dark'), media });

    initializeThemeRuntime();
    expect(media.listeners.size).toBe(0);

    expect(setThemePreference('system')).toBe('dark');
    expect(media.listeners.size).toBe(1);

    // An OS change now matters.
    media.emit(false);
    expect(root.classes.has('dark')).toBe(false);

    expect(setThemePreference('light')).toBe('light');
    expect(media.listeners.size).toBe(0);

    // …and after leaving System mode it must not.
    media.emit(true);
    expect(root.classes.has('dark')).toBe(false);
  });

  it('persists a preference change', () => {
    const storage = fakeStorage('dark');
    installBrowser({ storage, media: fakeMedia(false) });

    initializeThemeRuntime();
    setThemePreference('system');

    expect(storage.value).toBe('system');
    expect(getThemePreference()).toBe('system');
  });

  it('rejects an unknown preference instead of silently accepting it', () => {
    installBrowser({ storage: fakeStorage('dark'), media: fakeMedia(false) });
    initializeThemeRuntime();

    expect(() => setThemePreference('auto' as never)).toThrow(/Unknown appearance preference/);
  });

  it('removes the listener on cleanup', () => {
    const media = fakeMedia(true);
    installBrowser({ storage: fakeStorage('system'), media });

    const cleanup = initializeThemeRuntime();
    expect(media.listeners.size).toBe(1);

    cleanup();
    expect(media.listeners.size).toBe(0);
  });

  it('starts in dark when storage is corrupt', () => {
    const media = fakeMedia(false);
    const { root } = installBrowser({ storage: fakeStorage('auto'), media });

    initializeThemeRuntime();

    expect(getThemePreference()).toBe('dark');
    expect(root.classes.has('dark')).toBe(true);
    expect(media.listeners.size).toBe(0);
  });
});

describe('E2 pre-paint asset contract', () => {
  const webRoot = path.resolve(import.meta.dirname, '../../..');
  const html = fs.readFileSync(path.join(webRoot, 'index.html'), 'utf8');

  it('loads a same-origin classic script from the document head', () => {
    expect(THEME_BOOTSTRAP_URL).toBe('/theme.js');

    const head = html.slice(0, html.indexOf('</head>'));
    expect(head).toContain(`<script src="${THEME_BOOTSTRAP_URL}"></script>`);
    // A module is deferred, which would paint the wrong theme first.
    expect(head).not.toMatch(new RegExp(`<script[^>]*type="module"[^>]*${THEME_BOOTSTRAP_URL}`));
  });

  it('keeps the dark markup default and the strict CSP shape', () => {
    expect(html).toMatch(/<html[^>]*class="[^"]*\bdark\b[^"]*"/);
    // No inline script anywhere: the CSP allows same-origin sources only.
    expect(html).not.toMatch(/<script(?![^>]*\bsrc=)[^>]*>[\s\S]*?<\/script>/);
    expect(html).not.toContain('prefers-color-scheme');
  });

  it('compiles theme.ts into an executable classic script', async () => {
    const code = await compileThemeBootstrap(webRoot);

    // A classic script cannot contain module syntax.
    expect(code).not.toMatch(/^\s*(import|export)\b/m);
    // The single source of truth is inlined, not duplicated.
    expect(code).toContain('mothership.appearance');
    expect(code).toContain('prefers-color-scheme: dark');
    // The entry call runs inside the IIFE scope.
    expect(code).toContain('applyPreferredTheme()');
    expect(code.trimEnd().endsWith('})();')).toBe(true);
    // It is the same file the runtime imports.
    expect(THEME_SOURCE_PATH).toBe('src/lib/theme.ts');
  });
});
