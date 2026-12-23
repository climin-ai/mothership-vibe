import { Check, Play } from '@neaticons/react';
import type { PlanSummaryDto } from '@/lib/api';
import { planCounts } from '@/lib/next-slice';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';

export interface PlanProgressProps {
  plan: PlanSummaryDto | null;
  streaming?: boolean;
  busy?: boolean;
  /** Explains why Build next step is unavailable (for example no git yet). */
  disabledReason?: string | null;
  onBuildNext: () => void;
  className?: string;
}

/**
 * VB-4: PLAN.md checklist + progress bar counted in Go, with the one-click
 * "Build next step" action that runs the next unchecked /next slice. Every
 * finished slice is checkpointed by Go so Sam can restore it from Timeline.
 */
export function PlanProgress({
  plan,
  streaming = false,
  busy = false,
  disabledReason = null,
  onBuildNext,
  className,
}: PlanProgressProps) {
  if (!plan || !plan.has_plan_md) return null;
  const counts = planCounts(plan);
  if (!counts) return null;
  const { completed, total, remaining } = counts;
  const percent = total > 0 ? Math.min(100, Math.max(0, Math.round((completed / total) * 100))) : 0;
  const allDone = total > 0 && remaining === 0;
  const canBuild = !allDone && counts.upcoming.length > 0 && !streaming && !busy && !disabledReason;

  return (
    <section
      data-plan-progress
      aria-label="PLAN.md progress"
      className={cn('flex flex-col gap-2', className)}
    >
      <div className="flex items-center justify-between gap-2">
        <p className="label-micro">PLAN.md checklist</p>
        <span className="font-mono text-micro tabular-nums text-muted-foreground">
          {completed} / {total}
        </span>
      </div>

      <div
        role="progressbar"
        aria-label="PLAN.md progress"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
        aria-valuetext={`${completed} of ${total} steps done`}
        className="h-1.5 w-full overflow-hidden rounded-full bg-muted"
      >
        <div
          data-plan-progress-bar
          className={cn(
            'h-full w-full origin-left rounded-full',
            allDone ? 'bg-success-text' : 'bg-primary',
          )}
          style={{ transform: `scaleX(${percent / 100})` }}
        />
      </div>

      {total === 0 ? (
        <p className="text-micro text-muted-foreground">
          PLAN.md has no checkbox slices yet. Ask the agent to add them in the /next format.
        </p>
      ) : (
        <ol aria-label="PLAN.md checklist" className="flex max-h-52 flex-col gap-1 overflow-y-auto pe-1">
          {plan.slices.map((slice) => (
            <li
              key={`${slice.line}-${slice.title}`}
              data-slice-line={slice.line}
              data-slice-checked={slice.checked ? 'true' : 'false'}
              className="flex items-start gap-1.5 text-ui"
            >
              <span
                aria-hidden="true"
                className={cn(
                  'mt-0.5 grid size-3.5 shrink-0 place-items-center rounded border',
                  slice.checked
                    ? 'border-success-border bg-success-bg text-success-text'
                    : 'border-border bg-background text-transparent',
                )}
              >
                <Check className="size-2.5" />
              </span>
              <span
                className={cn(
                  'min-w-0 flex-1 break-words',
                  slice.checked
                    ? 'text-muted-foreground line-through decoration-muted-foreground'
                    : 'text-foreground',
                )}
              >
                {slice.title}
              </span>
            </li>
          ))}
        </ol>
      )}

      {allDone ? (
        <p
          data-plan-complete
          className="rounded-md border border-success-border bg-success-bg px-2 py-1.5 text-micro text-success-text"
        >
          All PLAN.md steps are complete ({completed} / {total}).
        </p>
      ) : (
        <Button
          type="button"
          size="sm"
          data-build-next-step
          disabled={!canBuild}
          onClick={onBuildNext}
          title={disabledReason ?? undefined}
        >
          {busy || streaming ? (
            <Spinner aria-hidden="true" className="size-3.5" />
          ) : (
            <Play aria-hidden="true" className="size-3.5" />
          )}
          <span>{busy || streaming ? 'Building next step…' : 'Build next step'}</span>
        </Button>
      )}

      {disabledReason && !allDone ? (
        <p className="text-micro text-warning-text">{disabledReason}</p>
      ) : null}
    </section>
  );
}
