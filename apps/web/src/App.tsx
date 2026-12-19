import { useCallback, useEffect, useRef, useState } from 'react';
import { CircleNotch } from '@phosphor-icons/react';
import { api } from '@/lib/api';
import { loadBootstrap } from '@/lib/bootstrap';
import { WorkspacePage } from '@/pages/WorkspacePage';

type BootState =
  | { status: 'checking' }
  | { status: 'error'; message: string }
  | { status: 'ready'; dataDir: string };

/**
 * Desktop bootstrap gate (ARCHITECTURE.md §2, P0.5).
 *
 * On boot the SPA asks the Tauri shell for `{ apiBaseUrl, token, dataDir }`
 * via `vibe_bootstrap`, then probes `GET /api/v1/health` with that token. There
 * is no login screen — the OS user is the auth boundary. A failure shows a
 * retryable connectivity error and never reveals protected content.
 */
export function App() {
  const [boot, setBoot] = useState<BootState>({ status: 'checking' });
  const requestSeqRef = useRef(0);

  const connect = useCallback(async (): Promise<void> => {
    const seq = requestSeqRef.current + 1;
    requestSeqRef.current = seq;
    setBoot({ status: 'checking' });

    try {
      const info = await loadBootstrap();
      await api.system.health();
      if (requestSeqRef.current !== seq) return;
      setBoot({ status: 'ready', dataDir: info.dataDir });
    } catch (err) {
      if (requestSeqRef.current !== seq) return;
      const message = err instanceof Error ? err.message : 'Could not reach the sidecar.';
      setBoot({ status: 'error', message });
    }
  }, []);

  useEffect(() => {
    void connect();
    return () => {
      requestSeqRef.current += 1;
    };
  }, [connect]);

  if (boot.status === 'checking') {
    return (
      <main className="grid h-full place-items-center bg-canvas">
        <div className="flex items-center gap-2 text-ui text-ink-secondary">
          <CircleNotch aria-hidden="true" className="h-4 w-4 animate-spin" />
          <span role="status">Connecting to sidecar…</span>
        </div>
      </main>
    );
  }

  if (boot.status === 'error') {
    return (
      <main className="grid min-h-dvh place-items-center bg-canvas p-4">
        <div
          role="alert"
          className="flex w-full max-w-md flex-col gap-3 rounded-lg border border-crimson-border bg-crimson-bg p-4 text-ui text-crimson-text"
        >
          <p className="font-medium text-ink">Could not reach the Mothership Vibe sidecar</p>
          <p className="break-words">{boot.message}</p>
          <div>
            <button
              type="button"
              onClick={() => void connect()}
              className="inline-flex min-h-9 items-center rounded-md border border-crimson-border bg-surface px-3 py-1.5 text-ui font-medium text-crimson-text transition-colors duration-150 hover:bg-elevated focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              Retry
            </button>
          </div>
        </div>
      </main>
    );
  }

  const domain = typeof window !== 'undefined' ? window.location.host : 'localhost';
  return <WorkspacePage domain={domain} onSignedOut={() => undefined} />;
}
