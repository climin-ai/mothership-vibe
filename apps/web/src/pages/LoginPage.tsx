import { useId, useState, type FormEvent } from 'react';
import { CircleNotch } from '@phosphor-icons/react';
import { ApiClientError, api } from '@/lib/api';
import { cn } from '@/lib/utils';
import { MothershipMark } from '@/components/brand/MothershipMark';
import { Button } from '@/components/ui/button';
import { Globe } from '@/components/ui/globe';
import { Input } from '@/components/ui/input';

interface LoginPageProps {
  /** Called once the server has accepted the password and set the session cookie. */
  onAuthenticated: () => void;
  /** Domain shown in the subtitle; defaults to the host the SPA was served from. */
  domain?: string;
}

type Status = 'idle' | 'submitting' | 'error';

const SHOWCASE_FEATURES = [
  'Scoped file access',
  'Image input',
  'Diffs & pull requests',
  'Sandboxed commands',
  'File mentions & summaries',
];

const CODE_WORDMARK_CLASS =
  'login-code-wordmark pointer-events-none select-none animate-fade-in text-center text-5xl font-semibold text-[#F2F4F7] max-sm:text-4xl sm:text-6xl lg:text-7xl';

/**
 * Single-admin login screen (DESIGN.md §6.1, G8 Option A).
 *
 * A responsive two-column split: the left showcase card is the documented
 * login-only obsidian-to-cherry studio backdrop; the right column keeps the
 * real single-admin password form only. All six component states are
 * implemented (default, hover, focus, disabled, loading, error).
 */
export function LoginPage({ onAuthenticated, domain }: LoginPageProps) {
  const [password, setPassword] = useState('');
  const [status, setStatus] = useState<Status>('idle');
  const [error, setError] = useState<string | null>(null);

  const passwordId = useId();
  const errorId = useId();

  const isSubmitting = status === 'submitting';
  const hasError = status === 'error';

  const displayDomain =
    domain ?? (typeof window === 'undefined' ? 'localhost' : window.location.hostname);

  async function handleSubmit(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault();

    if (isSubmitting) return;

    if (password.length === 0) {
      setStatus('error');
      setError('Enter the admin password to continue.');
      return;
    }

    setStatus('submitting');
    setError(null);

    try {
      await api.auth.login(password);
      setPassword('');
      setStatus('idle');
      onAuthenticated();
    } catch (caught) {
      setStatus('error');

      if (caught instanceof ApiClientError && caught.status === 401) {
        setError('Incorrect password. Try again.');
      } else if (caught instanceof ApiClientError && caught.status === 429) {
        setError('Too many attempts. Wait a few minutes and try again.');
      } else {
        setError('Could not reach the server. Check that it is running and try again.');
      }
    }
  }

  return (
    <main className="grid min-h-dvh bg-canvas p-4 sm:p-6 lg:grid-cols-2 lg:p-8 max-sm:gap-3 max-sm:p-3">
      <section
        aria-label="Mothership Code showcase"
        className="login-showcase-mesh relative flex min-h-[240px] flex-col overflow-hidden rounded-2xl border border-cherry-border p-5 sm:p-8 lg:min-h-0 lg:px-10 lg:py-8 max-sm:min-h-0 max-sm:p-4"
      >
        {/* Decorative horizontal ruler ticks along both edges. */}
        <div
          aria-hidden="true"
          className="login-ruler-ticks pointer-events-none absolute inset-y-8 start-0 hidden w-3 sm:block"
        />
        <div
          aria-hidden="true"
          className="login-ruler-ticks pointer-events-none absolute inset-y-8 end-0 hidden w-3 sm:block"
        />

        <div className="relative z-10 flex items-center gap-2.5">
          <MothershipMark className="h-8 w-8" />
          <span className="text-ui font-semibold text-primary-foreground">Mothership Code</span>
        </div>

        <div className="relative z-10 my-2 flex flex-col items-center justify-center lg:my-auto max-sm:my-1">
          <div aria-hidden="true" className="-mb-6 max-sm:-mb-2 sm:-mb-8">
            <span className={CODE_WORDMARK_CLASS}>Code</span>
          </div>
          <div className="relative mx-auto flex shrink-0 items-center justify-center max-sm:h-[128px] max-sm:w-[128px] h-[280px] w-[280px] max-w-full sm:h-[360px] sm:w-[360px] lg:h-[400px] lg:w-[400px]">
            <Globe className="h-full w-full" />
          </div>
        </div>

        <div className="relative z-10 mt-5 max-w-xl lg:mt-auto max-sm:mt-3">
          <h1 className="text-page-title font-semibold leading-tight text-primary-foreground sm:text-3xl">
            Ship code from any browser
          </h1>
          <p className="mt-3 max-w-lg text-body text-[#F2F4F7] max-sm:hidden">
            A self-hosted AI coding workspace on your server. File tools stay inside the project,
            and you can open GitHub pull requests in one click.
          </p>

          <p className="mt-5 max-w-xl border-b border-line pb-3 font-mono text-micro text-[#F2F4F7] max-sm:hidden">
            {SHOWCASE_FEATURES.join(' · ')}
          </p>
          <p className="mt-2 max-w-xl text-micro text-[#A3AAB4]">
            Nexus Auto is a trademark of Fireworks AI, Inc. Used for API integration attribution;
            Mothership Code is an independent project.
          </p>
        </div>
      </section>

      <section className="flex items-center justify-center px-0 py-8 lg:px-8 lg:py-0 max-sm:py-4">
        <div className="w-full max-w-[380px]">
          <div className="text-center">
            <h2 className="text-page-title text-ink">Welcome to Mothership Code!</h2>
            <p className="mt-1 text-body text-ink-secondary">"Find your vibe. Ship your code."</p>
            <p className="mt-3 text-ui font-medium text-ink">Super User Sign in!</p>
            <p className="mt-0.5 break-all font-mono text-code text-ink-secondary">
              {displayDomain}
            </p>
          </div>

          <form
            noValidate
            onSubmit={handleSubmit}
            className="mt-6 rounded-xl border border-line bg-surface p-6 max-sm:mt-4 max-sm:p-4"
          >
            <div>
              <label htmlFor={passwordId} className="mb-1.5 block text-ui text-ink-secondary">
                Super Password
              </label>

              <Input
                id={passwordId}
                name="password"
                type="password"
                autoComplete="current-password"
                autoFocus
                required
                value={password}
                disabled={isSubmitting}
                aria-invalid={hasError}
                aria-describedby={hasError ? errorId : undefined}
                onChange={(event) => {
                  setPassword(event.target.value);
                  if (hasError) {
                    setStatus('idle');
                    setError(null);
                  }
                }}
                className={cn('text-base sm:text-ui', hasError && 'border-destructive')}
              />

              {hasError && error ? (
                <p id={errorId} role="alert" className="mt-1.5 text-micro text-crimson-text">
                  {error}
                </p>
              ) : null}
            </div>

            <Button
              type="submit"
              disabled={isSubmitting}
              aria-busy={isSubmitting}
              className={cn(
                'mt-4 w-full',
                hasError &&
                  'border-crimson-border bg-crimson-bg text-crimson-text hover:border-crimson-text hover:bg-surface hover:text-crimson-text',
              )}
            >
              {isSubmitting ? (
                <>
                  <CircleNotch
                    aria-hidden="true"
                    className="animate-spin"
                    data-icon="inline-start"
                  />
                  <span>Signing in…</span>
                </>
              ) : (
                <span>Sign In</span>
              )}
            </Button>

            <p className="mt-5 text-center text-micro text-ink-secondary max-sm:mt-3">
              Self-hosted · Secure sign-in session
            </p>
          </form>
        </div>
      </section>
    </main>
  );
}
