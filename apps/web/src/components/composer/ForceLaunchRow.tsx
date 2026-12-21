import { Minus, Plus } from '@neaticons/react';
import { cn } from '@/lib/utils';
import {
  FORCE_MAX_TURNS,
  FORCE_MIN_WORKERS,
  clampMaxTurns,
  clampWorkerCount,
  formatDuration,
} from '@/lib/force-ui';

/**
 * P5.7 — inline Force configuration row (DESIGN.md §6.4): private count
 * stepper 1–8, max turns per private and the active budgets readout. Shown
 * inside the composer when the mode is `Force`.
 */
export interface ForceLaunchRowProps {
  workerCount: number;
  onWorkerCountChange: (value: number) => void;
  maxTurns: number;
  onMaxTurnsChange: (value: number) => void;
  wallClockSeconds: number;
  maxWorkers?: number;
  /** Why the launch is blocked (not a git repo, no provider, …), shown inline. */
  disabledReason?: string | null;
  launching?: boolean;
  disabled?: boolean;
}

const FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';

export function ForceLaunchRow({
  workerCount,
  onWorkerCountChange,
  maxTurns,
  onMaxTurnsChange,
  wallClockSeconds,
  maxWorkers = 8,
  disabledReason = null,
  launching = false,
  disabled = false,
}: ForceLaunchRowProps) {
  const upper = Math.min(8, Math.max(FORCE_MIN_WORKERS, maxWorkers));
  const controlsDisabled = disabled || launching;
  const step = (delta: number) => {
    onWorkerCountChange(clampWorkerCount(Math.min(upper, workerCount + delta)));
  };

  return (
    <div
      data-force-launch-row
      className="flex flex-col gap-1.5 border-b border-border px-3.5 py-2 @container/force-launch"
    >
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
        <div className="flex items-center gap-1.5">
          <span className="text-micro uppercase text-muted-foreground">Privates</span>
          <div className="flex items-center gap-0.5 rounded-md border border-border bg-card p-0.5">
            <button
              type="button"
              aria-label="Fewer privates"
              title="Fewer privates"
              disabled={controlsDisabled || workerCount <= FORCE_MIN_WORKERS}
              onClick={() => step(-1)}
              className={cn(
                'flex h-6 w-6 items-center justify-center rounded text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground disabled:cursor-not-allowed disabled:opacity-50',
                FOCUS_RING,
              )}
            >
              <Minus aria-hidden="true" className="h-3 w-3" />
            </button>
            <span
              aria-label={`Privates: ${workerCount}`}
              aria-live="polite"
              className="min-w-6 text-center font-mono text-code tabular-nums text-foreground"
            >
              {workerCount}
            </span>
            <button
              type="button"
              aria-label="More privates"
              title="More privates"
              disabled={controlsDisabled || workerCount >= upper}
              onClick={() => step(1)}
              className={cn(
                'flex h-6 w-6 items-center justify-center rounded text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground disabled:cursor-not-allowed disabled:opacity-50',
                FOCUS_RING,
              )}
            >
              <Plus aria-hidden="true" className="h-3 w-3" />
            </button>
          </div>
        </div>

        <label className="flex items-center gap-1.5 text-micro uppercase text-muted-foreground">
          <span>Max turns</span>
          <input
            type="number"
            min={1}
            max={FORCE_MAX_TURNS}
            step={1}
            value={maxTurns}
            disabled={controlsDisabled}
            aria-label="Max turns per private"
            onChange={(event) => {
              const next = Number.parseInt(event.target.value, 10);
              if (Number.isFinite(next)) onMaxTurnsChange(clampMaxTurns(next));
            }}
            onBlur={(event) => {
              const next = Number.parseInt(event.target.value, 10);
              onMaxTurnsChange(clampMaxTurns(Number.isFinite(next) ? next : maxTurns));
            }}
            className="h-7 w-14 rounded-md border border-border bg-card px-1.5 text-center font-mono text-code tabular-nums text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60"
          />
        </label>

        <span
          className="font-mono text-micro tabular-nums text-muted-foreground"
          title="Wall-clock timeout for the run. Tokens are not limited by the app — the provider's own limits stop the run, and you can continue it afterwards."
        >
          {formatDuration(wallClockSeconds)} wall clock · tokens unlimited
        </span>
      </div>

      {disabledReason ? (
        <p role="status" className="text-micro text-warning-text">
          {disabledReason}
        </p>
      ) : (
        <p className="text-micro text-muted-foreground">
          A major plans the goal into tasks; each private runs in its own git worktree and the
          captain verifies their branches.
        </p>
      )}
    </div>
  );
}
