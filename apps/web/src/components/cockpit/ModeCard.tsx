import type { ReactNode } from 'react';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

const FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';

export interface ModeCardProps {
  id: 'chat' | 'code' | 'vibe';
  title: string;
  promise: string;
  bestFor: string;
  shortcutKey: '1' | '2' | '3';
  icon: ReactNode;
  busy?: boolean;
  onStart: () => void;
  /** C1: the mode's most recent session title, for the `Continue: <name>` link. */
  continueLabel?: string | null;
  /** Resumes that session. Absent (or continueLabel null) hides the link. */
  onContinue?: () => void;
}

/**
 * Large Cockpit mode card (DESIGN.md §5.15, cockpit.md §4).
 *
 * Uses one clear primary button with an explicit accessible name (`Start Chat
 * mode`, etc.). All three modes are live; the button shows a busy state while
 * the mode start is in flight.
 */
export function ModeCard({
  id,
  title,
  promise,
  bestFor,
  shortcutKey,
  icon,
  busy = false,
  onStart,
  continueLabel = null,
  onContinue,
}: ModeCardProps) {
  return (
    <div
      data-mode-card={id}
      className={cn(
        'flex min-w-0 flex-col justify-between gap-4 rounded-xl border border-border bg-card p-5 shadow-highlight transition-colors duration-150 hover:bg-muted',
      )}
    >
      <div className="flex flex-col gap-3">
        <div className="flex items-start justify-between gap-2">
          <span
            aria-hidden="true"
            className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-border bg-primary-surface text-primary-text"
          >
            {icon}
          </span>
          <div className="flex items-center gap-1.5">
            <kbd
              aria-hidden="true"
              className="rounded border border-border bg-background px-1.5 py-0.5 font-mono text-micro text-muted-foreground"
            >
              {shortcutKey}
            </kbd>
          </div>
        </div>

        <div className="min-w-0">
          <h2 className="text-title font-semibold text-foreground">{title}</h2>
          <p className="mt-1 text-body text-muted-foreground">{promise}</p>
          <p className="mt-2 text-micro text-muted-foreground">Best for: {bestFor}</p>
        </div>
      </div>

      <div className="flex flex-col gap-1.5">
        <Button
          type="button"
          variant="default"
          size="sm"
          disabled={busy}
          aria-label={`Start ${title} mode`}
          onClick={onStart}
          className="w-full justify-center focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          {busy ? 'Starting…' : 'Start'}
        </Button>
        <div className="flex min-h-5 items-center justify-center">
          {continueLabel && onContinue ? (
            <button
              type="button"
              data-mode-card-continue={id}
              onClick={onContinue}
              className={cn(
                'mx-auto rounded px-1 text-micro text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground',
                FOCUS_RING,
              )}
            >
              Continue: {continueLabel}
            </button>
          ) : null}
        </div>
      </div>
    </div>
  );
}
