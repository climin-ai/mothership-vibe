import { Component, type ErrorInfo, type ReactNode } from 'react';
import { Button } from '@/components/ui/button';

/**
 * Failure containment for the render tree.
 *
 * React unmounts the whole root when a component throws during render and no
 * boundary catches it — the user gets a blank page, no message, and no way back
 * short of a reload. That is exactly what happened when the permission menu
 * rendered a group label outside its group: the app disappeared.
 *
 * A boundary turns that into a local failure: the rest of the interface keeps
 * working, the error is logged, and the user can retry.
 */
interface Props {
  children: ReactNode;
  /** Named in the log line and the fallback, so the failing surface is obvious. */
  scope: string;
  /** Replaces the default panel; receives the error and a reset callback. */
  fallback?: (error: Error, reset: () => void) => ReactNode;
}

interface State {
  error: Error | null;
}

export class ErrorBoundary extends Component<Props, State> {
  override state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  override componentDidCatch(error: Error, info: ErrorInfo): void {
    // The one place a render failure is reported. Keep the component stack:
    // it is what makes the next one of these diagnosable.
    console.error(`[ui] ${this.props.scope} crashed`, error, info.componentStack);
  }

  private reset = (): void => {
    this.setState({ error: null });
  };

  override render(): ReactNode {
    const { error } = this.state;

    if (!error) return this.props.children;

    if (this.props.fallback) return this.props.fallback(error, this.reset);

    return (
      <div role="alert" className="flex min-h-0 flex-1 items-center justify-center p-6">
        <div className="w-full max-w-md rounded-lg border border-crimson-border bg-surface p-5">
          <h2 className="text-section-title text-ink">This view could not load</h2>
          <p className="mt-2 text-body text-ink-secondary">
            {this.props.scope} hit an error. The rest of the app still works. Try again, or reload
            if it keeps happening.
          </p>
          <p className="mt-3 break-words rounded-md border border-border bg-canvas px-2.5 py-2 font-mono text-mono text-crimson-text">
            {error.message}
          </p>
          <div className="mt-4 flex gap-2">
            <Button type="button" size="sm" onClick={this.reset}>
              Try again
            </Button>
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => window.location.reload()}
            >
              Reload
            </Button>
          </div>
        </div>
      </div>
    );
  }
}
