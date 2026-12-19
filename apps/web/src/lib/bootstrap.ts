/**
 * Desktop bootstrap (P0.5).
 *
 * Inside the Tauri window the Rust shell exposes `vibe_bootstrap`, which
 * returns the loopback API base URL and the per-launch bearer token. Both are
 * held in memory only — never written to localStorage.
 *
 * In a plain browser dev session (`pnpm dev:web` without Tauri) there is no
 * bridge; the SPA falls back to same-origin requests (Vite proxy) with no token.
 */
export interface BootstrapInfo {
  apiBaseUrl: string;
  token: string;
  dataDir: string;
}

interface TauriInternals {
  invoke?: (cmd: string, args?: Record<string, unknown>) => Promise<unknown>;
}

let cached: BootstrapInfo | null = null;

/** True when running inside the Tauri webview. */
export function isTauri(): boolean {
  if (typeof window === 'undefined') return false;
  return (
    typeof (window as unknown as { __TAURI_INTERNALS__?: TauriInternals }).__TAURI_INTERNALS__
      ?.invoke === 'function'
  );
}

/** Load (once) and cache the bootstrap info from the Tauri shell. */
export async function loadBootstrap(): Promise<BootstrapInfo> {
  if (cached) return cached;

  if (isTauri()) {
    const internals = (window as unknown as { __TAURI_INTERNALS__: TauriInternals })
      .__TAURI_INTERNALS__;
    const info = (await internals.invoke!('vibe_bootstrap')) as Partial<BootstrapInfo> | null;
    if (!info || typeof info.apiBaseUrl !== 'string' || typeof info.token !== 'string') {
      throw new Error('Invalid bootstrap response from the desktop shell.');
    }
    cached = {
      apiBaseUrl: info.apiBaseUrl,
      token: info.token,
      dataDir: typeof info.dataDir === 'string' ? info.dataDir : '',
    };
    return cached;
  }

  cached = { apiBaseUrl: '', token: '', dataDir: '' };
  return cached;
}

/** The cached bootstrap info, or null before `loadBootstrap()` resolved. */
export function getBootstrap(): BootstrapInfo | null {
  return cached;
}

/** Test helper: clear the cached bootstrap info. */
export function resetBootstrapForTests(): void {
  cached = null;
}
