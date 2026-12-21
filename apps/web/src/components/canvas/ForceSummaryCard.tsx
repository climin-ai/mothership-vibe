import { useEffect } from 'react';
import { UserGroup } from '@neaticons/react';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';
import {
  applyWorkerRows,
  forceBudgetWarning,
  forceMemberDotClass,
  forceMemberStatusLabel,
  forceRunDotClass,
  forceRunStatusLabel,
  forceStatusCounts,
  forceVerdictLabel,
  formatDuration,
  formatTokens,
  workerDiffSummary,
} from '@/lib/force-ui';
import { useForceStore } from '@/store/force-store';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * P5.7 — canvas Force summary card (DESIGN.md §5.5, §6.4): while a run is
 * active it shows the live counts and budget with a shortcut to the Force
 * panel; once the major consolidates it becomes the `Force complete` card with
 * the captain's verdict, per-private diff summaries and the primary
 * `Review & apply` action.
 */
export function ForceSummaryCard() {
  const { run, activeRun, diffs, diffsLoading, diffsError, loadDiffs, openApplyDialog } =
    useForceStore();
  const { activeWorkspace, openInspector } = useWorkspaceStore();

  const runId = run?.id ?? null;
  const runStatus = run?.status ?? null;
  const visible = Boolean(run && activeWorkspace && run.workspace_id === activeWorkspace.id);

  useEffect(() => {
    if (!runId || runStatus !== 'completed' || diffs || diffsLoading) return;
    void loadDiffs(runId);
  }, [runId, runStatus, diffs, diffsLoading, loadDiffs]);

  if (!visible || !run) return null;

  const counts = forceStatusCounts(run.members);
  const warning = forceBudgetWarning(run);

  if (activeRun) {
    return (
      <section
        aria-label="Force run status"
        data-force-summary="running"
        className="rounded-lg border border-border bg-card p-3 shadow-highlight"
      >
        <div className="flex flex-wrap items-center gap-2">
          <span
            aria-hidden="true"
            className={cn('h-1.5 w-1.5 shrink-0 rounded-full', forceRunDotClass(run.status))}
          />
          <UserGroup aria-hidden="true" className="h-3.5 w-3.5 shrink-0 text-primary-text" />
          <h3 className="min-w-0 flex-1 truncate text-ui font-medium text-foreground">
            Force running · {run.title}
          </h3>
          <Badge variant="secondary" className="font-mono text-micro">
            {forceRunStatusLabel(run.status)}
          </Badge>
          <Button type="button" size="xs" variant="outline" onClick={() => openInspector('force')}>
            Open Force panel
          </Button>
        </div>
        <p className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-micro tabular-nums text-muted-foreground">
          <span>
            {counts.working} working · {counts.waiting} waiting · {counts.done} done
          </span>
          <span>
            {run.token_ceiling > 0
              ? `${formatTokens(run.tokens_used)} / ${formatTokens(run.token_ceiling)} tokens`
              : `${formatTokens(run.tokens_used)} tokens · unlimited`}
          </span>
          <span>{formatDuration(run.wall_clock_seconds)} wall clock</span>
          {warning ? (
            <span className="text-warning-text" role="status">
              80% budget used
            </span>
          ) : null}
        </p>
        <ul className="mt-2 flex flex-wrap gap-x-3 gap-y-1" aria-label="Roster">
          {(run.members ?? []).map((member) => (
            <li key={member.id} className="inline-flex items-center gap-1.5 text-micro text-muted-foreground">
              <span
                aria-hidden="true"
                className={cn('h-1.5 w-1.5 rounded-full', forceMemberDotClass(member.status))}
              />
              <span className="font-medium text-foreground">{member.name}</span>
              <span className="font-mono">{forceMemberStatusLabel(member.status)}</span>
            </li>
          ))}
        </ul>
      </section>
    );
  }

  if (run.status === 'completed') {
    const rows = applyWorkerRows(run, diffs);
    return (
      <section
        aria-label="Force complete"
        data-force-summary="complete"
        className="rounded-lg border border-border bg-card p-3 shadow-highlight"
      >
        <div className="flex flex-wrap items-center gap-2">
          <span aria-hidden="true" className="h-1.5 w-1.5 shrink-0 rounded-full bg-success-text" />
          <h3 className="min-w-0 flex-1 truncate text-ui font-medium text-foreground">
            Force complete · {run.title}
          </h3>
          {run.verdict ? (
            <Badge
              variant={run.verdict === 'pass' ? 'default' : 'destructive'}
              className="font-mono text-micro"
              data-force-verdict={run.verdict}
            >
              Captain: {forceVerdictLabel(run.verdict)}
            </Badge>
          ) : null}
          <Button type="button" size="xs" variant="ghost" onClick={() => openInspector('force')}>
            Open Force panel
          </Button>
          <Button
            type="button"
            size="sm"
            onClick={() => {
              if (!diffs) void loadDiffs(run.id);
              openApplyDialog();
            }}
          >
            Review &amp; apply
          </Button>
        </div>
        <ul aria-label="Private diffs" className="mt-2 divide-y divide-border">
          {rows.map((row) => (
            <li key={row.workerId} className="flex flex-wrap items-center gap-x-3 gap-y-0.5 py-1.5">
              <span className="text-ui font-medium text-foreground">{row.name}</span>
              <span className="min-w-0 flex-1 truncate font-mono text-code text-muted-foreground">
                {row.branchName ?? '—'}
              </span>
              {diffsLoading && !diffs ? (
                <span className="font-mono text-micro text-muted-foreground">diff loading…</span>
              ) : diffsError && !diffs ? (
                <button
                  type="button"
                  onClick={() => void loadDiffs(run.id)}
                  className="text-micro text-error-text underline-offset-2 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                >
                  diffs unavailable · Retry
                </button>
              ) : (
                <span className="font-mono text-micro tabular-nums text-muted-foreground">
                  {row.hasChanges ? (
                    <>
                      {workerDiffSummary(diffs?.workers.find((w) => w.member_id === row.workerId))}
                    </>
                  ) : (
                    'No commits'
                  )}
                </span>
              )}
            </li>
          ))}
        </ul>
        {diffs?.merged?.conflicts?.length ? (
          <p className="mt-1.5 text-micro text-warning-text">
            {diffs.merged.conflicts.length} conflicting{' '}
            {diffs.merged.conflicts.length === 1 ? 'path' : 'paths'} — apply privates one at a time.
          </p>
        ) : null}
        <p className="mt-1.5 text-micro text-muted-foreground">
          Nothing merges automatically. Applying writes the selected branches into the main tree as
          one snapshot.
        </p>
      </section>
    );
  }

  const failed = run.status === 'failed';
  return (
    <section
      aria-label="Force run status"
      data-force-summary={run.status}
      className={cn(
        'rounded-lg border bg-card p-3 shadow-highlight',
        failed ? 'border-error-border' : 'border-border',
      )}
    >
      <div className="flex flex-wrap items-center gap-2">
        <span
          aria-hidden="true"
          className={cn('h-1.5 w-1.5 shrink-0 rounded-full', forceRunDotClass(run.status))}
        />
        <h3 className="min-w-0 flex-1 truncate text-ui font-medium text-foreground">
          Force {forceRunStatusLabel(run.status).toLowerCase()} · {run.title}
        </h3>
        {run.error_code ? (
          <Badge variant="destructive" className="font-mono text-micro">
            {run.error_code}
          </Badge>
        ) : null}
        <Button type="button" size="xs" variant="outline" onClick={() => openInspector('force')}>
          Open Force panel
        </Button>
      </div>
      <p className="mt-1.5 text-micro text-muted-foreground">
        Partial results are kept on the private branches. Open the Force panel to review the roster
        and board.
      </p>
    </section>
  );
}
