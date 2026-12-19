import { useCallback, useEffect, useRef, useState } from 'react';
import { CircleNotch } from '@phosphor-icons/react';
import { api } from '@/lib/api';
import { verifySession } from '@/lib/auth-state';
import { LoginPage } from '@/pages/LoginPage';
import { WorkspacePage } from '@/pages/WorkspacePage';

type AuthState =
  | { status: 'checking' }
  | { status: 'anonymous' }
  | { status: 'error'; message: string }
  | { status: 'authenticated'; domain: string };

/**
 * Auth gate (ARCHITECTURE.md §2, DESIGN.md §6).
 *
 * On boot the SPA asks `GET /api/v1/auth/me`. Only a genuine 401 establishes the
 * anonymous state; an offline/timeout/server failure shows a temporary
 * connectivity error with Retry and never reveals protected content.
 */
export function App() {
  const [auth, setAuth] = useState<AuthState>({ status: 'checking' });
  const requestSeqRef = useRef(0);

  const checkSession = useCallback(async (): Promise<void> => {
    const seq = requestSeqRef.current + 1;
    requestSeqRef.current = seq;
    setAuth({ status: 'checking' });

    const result = await verifySession(() => api.auth.me());
    if (requestSeqRef.current !== seq) return;
    setAuth(result);
  }, []);

  useEffect(() => {
    void checkSession();
    return () => {
      requestSeqRef.current += 1;
    };
  }, [checkSession]);

  if (auth.status === 'checking') {
    return (
      <main className="grid h-full place-items-center bg-canvas">
        <div className="flex items-center gap-2 text-ui text-ink-secondary">
          <CircleNotch aria-hidden="true" className="h-4 w-4 animate-spin" />
          <span role="status">Restoring session…</span>
        </div>
      </main>
    );
  }

  if (auth.status === 'error') {
    return (
      <main className="grid min-h-dvh place-items-center bg-canvas p-4">
        <div
          role="alert"
          className="flex w-full max-w-md flex-col gap-3 rounded-lg border border-crimson-border bg-crimson-bg p-4 text-ui text-crimson-text"
        >
          <p className="font-medium text-ink">Could not verify your session</p>
          <p className="break-words">{auth.message}</p>
          <div>
            <button
              type="button"
              onClick={() => void checkSession()}
              className="inline-flex min-h-9 items-center rounded-md border border-crimson-border bg-surface px-3 py-1.5 text-ui font-medium text-crimson-text transition-colors duration-150 hover:bg-elevated focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              Retry
            </button>
          </div>
        </div>
      </main>
    );
  }

  if (auth.status === 'anonymous') {
    return (
      <LoginPage
        onAuthenticated={() => {
          void checkSession();
        }}
      />
    );
  }

  return (
    <WorkspacePage domain={auth.domain} onSignedOut={() => setAuth({ status: 'anonymous' })} />
  );
}
