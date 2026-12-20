/**
 * E2 — persistent appearance preference.
 *
 * This module is the **single source of truth** for the appearance contract in
 * `DESIGN.md` §2.6: the storage key, the accepted values, the default, the
 * validation, the resolution and the DOM application. The pre-paint bootstrap is
 * compiled from this same file by `theme-bootstrap.ts`, so there is exactly one
 * definition of each rule and no second copy to drift.
 *
 * It deliberately imports nothing. The compiled bootstrap must be a **classic**
 * script — a module would be deferred and paint the wrong theme first — so any
 * `import` here would leak into the generated asset and break it.
 *
 * Storage is `localStorage` by design and holds nothing sensitive: the JWT is an
 * `HttpOnly` cookie (`docs/AUTH_SECURITY.md` §2). Appearance is the only thing
 * this key can change.
 *
 * Nothing here runs at import time, so a non-browser test environment can import
 * the module freely and hand in fakes.
 */

export type ThemePreference = 'dark' | 'light' | 'system';
export type ResolvedTheme = 'dark' | 'light';

/** The single `localStorage` key the preference lives under. */
export const THEME_STORAGE_KEY = 'mothership.appearance';

/** The complete set of accepted preference values. */
export const THEME_PREFERENCES = ['dark', 'light', 'system'] as const;

/**
 * `DESIGN.md` §2.6 — dark is the first-visit default, whatever the operating
 * system prefers. A missing, unavailable or corrupt entry is dark.
 */
export const DEFAULT_THEME_PREFERENCE: ThemePreference = 'dark';

export const DARK_SCHEME_QUERY = '(prefers-color-scheme: dark)';

/** The slice of `Storage` the theme needs, so tests can hand in a fake. */
export interface ThemeStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}

/** The slice of `MediaQueryList` the listener needs. */
export interface MediaQueryLike {
  matches: boolean;
  addEventListener(type: 'change', listener: () => void): void;
  removeEventListener(type: 'change', listener: () => void): void;
}

/**
 * Whether the value is one of the accepted preferences.
 *
 * Anything else — `''`, `'auto'`, `'true'`, JSON junk, whitespace, a non-string —
 * is corrupt storage, not a preference.
 */
export function isThemePreference(value: unknown): value is ThemePreference {
  return typeof value === 'string' && (THEME_PREFERENCES as readonly string[]).includes(value);
}

/** The browser's storage, or `null` when it is unavailable. */
function browserStorage(): ThemeStorage | null {
  try {
    // Reading `window.localStorage` itself throws a SecurityError when storage
    // is disabled, so the access is inside the guard too.
    if (typeof window === 'undefined') return null;
    return window.localStorage;
  } catch {
    return null;
  }
}

/** The `(prefers-color-scheme: dark)` media query, or `null` outside a browser. */
function systemMediaQuery(): MediaQueryLike | null {
  try {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return null;
    return window.matchMedia(DARK_SCHEME_QUERY);
  } catch {
    return null;
  }
}

/** The document element the theme class and colour scheme are applied to. */
function documentRoot(): HTMLElement | null {
  if (typeof document === 'undefined') return null;
  return document.documentElement;
}

/**
 * Read the stored preference, falling back cleanly.
 *
 * Unavailable storage and unreadable entries are the same thing as "no
 * preference", and so is a value that is not one of the three accepted strings.
 */
export function readStoredThemePreference(
  storage: ThemeStorage | null = browserStorage(),
): ThemePreference {
  if (!storage) return DEFAULT_THEME_PREFERENCE;

  try {
    const stored = storage.getItem(THEME_STORAGE_KEY);
    return isThemePreference(stored) ? stored : DEFAULT_THEME_PREFERENCE;
  } catch {
    return DEFAULT_THEME_PREFERENCE;
  }
}

/**
 * Persist a preference. Storage being unavailable must not fail the theme — the
 * appearance still applies for the session.
 */
export function writeStoredThemePreference(
  preference: ThemePreference,
  storage: ThemeStorage | null = browserStorage(),
): boolean {
  if (!storage) return false;

  try {
    storage.setItem(THEME_STORAGE_KEY, preference);
    return true;
  } catch {
    return false;
  }
}

/**
 * Resolve the effective theme deterministically.
 *
 * `system` follows the operating system; `dark` and `light` ignore it
 * completely, so an OS change can never leak into an explicit choice.
 */
export function resolveTheme(preference: ThemePreference, prefersDark: boolean): ResolvedTheme {
  if (preference === 'system') return prefersDark ? 'dark' : 'light';
  return preference;
}

/**
 * Apply a resolved theme to the document.
 *
 * The `dark` class selects the token set, and `color-scheme` is set to match so
 * native scrollbars and form controls follow even before the stylesheet lands.
 */
export function applyResolvedTheme(
  theme: ResolvedTheme,
  root: HTMLElement | null = documentRoot(),
): void {
  if (!root) return;

  root.classList.toggle('dark', theme === 'dark');
  root.style.colorScheme = theme;
  // Keep the browser/desktop chrome colour in step with the resolved palette.
  const meta = root.ownerDocument?.querySelector?.('meta[name="theme-color"]');
  if (meta) meta.setAttribute('content', theme === 'dark' ? '#121314' : '#f8f7f4');
}

/**
 * Read the stored preference and apply it right now.
 *
 * This is the pre-paint entry point the generated asset calls, and the same
 * function the runtime uses after a preference change.
 */
export function applyPreferredTheme(): ResolvedTheme {
  const theme = resolveTheme(readStoredThemePreference(), systemPrefersDark());
  applyResolvedTheme(theme);
  return theme;
}

/**
 * The system preference, when a media query is available.
 *
 * A missing or unobservable media query reports "no dark preference", which
 * resolves `system` to light rather than guessing.
 */
export function systemPrefersDark(media: MediaQueryLike | null = systemMediaQuery()): boolean {
  return media?.matches === true;
}

/* ── Runtime ────────────────────────────────────────────────────────────────── */

let activePreference: ThemePreference = DEFAULT_THEME_PREFERENCE;
let activeMedia: MediaQueryLike | null = null;
let detachSystemListener: (() => void) | null = null;

/** Re-apply the theme when the operating system changes, but only in System mode. */
function onSystemSchemeChange(): void {
  if (activePreference !== 'system') return;
  applyResolvedTheme(resolveTheme('system', systemPrefersDark(activeMedia)));
}

/**
 * Attach the OS listener exactly while the preference is `system`.
 *
 * An explicit Dark or Light choice must be completely deaf to the operating
 * system, so the listener is removed rather than left running behind a flag.
 */
function syncSystemListener(): void {
  const shouldListen = activePreference === 'system';

  if (shouldListen && !detachSystemListener) {
    const media = systemMediaQuery();

    if (media) {
      const listener = (): void => onSystemSchemeChange();
      media.addEventListener('change', listener);
      activeMedia = media;
      detachSystemListener = (): void => media.removeEventListener('change', listener);
    }

    return;
  }

  if (!shouldListen && detachSystemListener) {
    detachSystemListener();
    detachSystemListener = null;
    activeMedia = null;
  }
}

/** The preference the runtime is currently honouring. */
export function getThemePreference(): ThemePreference {
  return activePreference;
}

/**
 * Change the preference: persist it (best effort), apply the theme now, and
 * move the OS listener to match.
 */
export function setThemePreference(preference: ThemePreference): ResolvedTheme {
  if (!isThemePreference(preference)) {
    throw new Error(`Unknown appearance preference: ${String(preference)}`);
  }

  activePreference = preference;
  writeStoredThemePreference(preference);

  const theme = resolveTheme(preference, systemPrefersDark());
  applyResolvedTheme(theme);
  syncSystemListener();

  return theme;
}

/**
 * Initialise the runtime: honour the stored preference and start listening.
 *
 * Returns a cleanup that removes the OS listener, for a host that unmounts.
 */
export function initializeThemeRuntime(): () => void {
  activePreference = readStoredThemePreference();
  applyResolvedTheme(resolveTheme(activePreference, systemPrefersDark()));
  syncSystemListener();

  return (): void => {
    if (detachSystemListener) detachSystemListener();
    detachSystemListener = null;
    activeMedia = null;
  };
}
