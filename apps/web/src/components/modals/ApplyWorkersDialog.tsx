import { useEffect, useMemo, useState } from 'react';
import { Spinner } from '@/components/ui/spinner';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import type { ForceApplyConflict } from '@/lib/api';
import {
  applyWorkerRows,
  forceErrorMessage,
  memberNameById,
  parseApplyConflicts,
  workerDiffSummary,
} from '@/lib/force-ui';
import { useForceStore } from '@/store/force-store';

/**
 * P5.7 — **Apply selected privates** (DESIGN.md §5.12, §6.4): private rows
 * with a checkbox, branch name (mono) and files count; `Cancel` + primary
 * `Apply selected` (disabled when nothing is selected or while applying). A
 * 409 conflict shows the server's conflict report and `Back to review`;
 * nothing merges automatically.
 */
export function ApplyWorkersDialog() {
  const {
    run,
    diffs,
    diffsLoading,
    diffsError,
    applyDialogOpen,
    closeApplyDialog,
    applyWorkers,
    loadDiffs,
  } = useForceStore();
  const [selected, setSelected] = useState<string[]>([]);
  const [applying, setApplying] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [conflicts, setConflicts] = useState<ForceApplyConflict[] | null>(null);

  const runId = run?.id ?? null;
  const runStatus = run?.status ?? null;

  useEffect(() => {
    if (!applyDialogOpen) return;
    setSelected([]);
    setApplying(false);
    setError(null);
    setConflicts(null);
    if (runId && runStatus === 'completed' && !diffs) void loadDiffs(runId);
  }, [applyDialogOpen, runId, runStatus, diffs, loadDiffs]);

  const rows = useMemo(() => applyWorkerRows(run, diffs), [run, diffs]);
  const selectedRows = rows.filter((row) => selected.includes(row.workerId));
  const canApply =
    selectedRows.length > 0 &&
    selectedRows.every((row) => row.hasChanges) &&
    !applying &&
    !diffsLoading;

  function toggle(workerId: string): void {
    if (applying) return;
    setSelected((current) =>
      current.includes(workerId) ? current.filter((id) => id !== workerId) : [...current, workerId],
    );
  }

  async function confirm(): Promise<void> {
    if (!runId || !canApply) return;
    setApplying(true);
    setError(null);
    setConflicts(null);
    try {
      await applyWorkers(
        runId,
        selectedRows.map((row) => row.workerId),
      );
      closeApplyDialog();
    } catch (caught) {
      const parsed = parseApplyConflicts(caught);
      if (parsed) {
        setConflicts(parsed);
        setError(forceErrorMessage(caught, 'Selected privates conflict; nothing was applied.'));
      } else {
        setError(forceErrorMessage(caught, 'Could not apply the selected privates.'));
      }
    } finally {
      setApplying(false);
    }
  }

  const mergedConflicts = diffs?.merged?.conflicts ?? [];

  return (
    <Dialog
      open={applyDialogOpen && run !== null}
      onOpenChange={(next) => {
        if (applying) return;
        if (!next) closeApplyDialog();
      }}
    >
      <DialogContent className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-lg flex-col gap-0 overflow-hidden rounded-2xl border border-border bg-popover p-0 shadow-dialog shadow-highlight sm:max-w-lg">
        <DialogHeader className="border-b border-border px-4 py-3">
          <DialogTitle className="text-title">Apply selected privates</DialogTitle>
        </DialogHeader>

        <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
          <p className="text-body text-muted-foreground">
            Applies the selected private branches into the main working tree as one snapshot.
            Nothing merges automatically — review the diff and open a PR afterwards.
          </p>

          {diffsLoading ? (
            <p role="status" className="mt-3 flex items-center gap-2 text-ui text-muted-foreground">
              <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
              <span>diff loading…</span>
            </p>
          ) : null}

          {diffsError ? (
            <div
              role="alert"
              className="mt-3 flex items-center justify-between gap-2 rounded-md border border-error-border bg-error-bg px-2.5 py-2 text-ui text-error-text"
            >
              <span className="break-words">{diffsError}</span>
              {runId ? (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  onClick={() => void loadDiffs(runId)}
                >
                  Retry
                </Button>
              ) : null}
            </div>
          ) : null}

          <ul aria-label="Privates" className="mt-3 space-y-1.5">
            {rows.map((row) => {
              const checked = selected.includes(row.workerId);
              return (
                <li
                  key={row.workerId}
                  className="flex items-start gap-2.5 rounded-lg border border-border bg-card px-2.5 py-2 shadow-highlight"
                >
                  <input
                    type="checkbox"
                    id={`apply-worker-${row.workerId}`}
                    aria-label={`Apply ${row.name}`}
                    checked={checked}
                    disabled={!row.hasChanges || applying}
                    onChange={() => toggle(row.workerId)}
                    className="mt-0.5 h-4 w-4 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                  />
                  <label htmlFor={`apply-worker-${row.workerId}`} className="min-w-0 flex-1">
                    <span className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-ui font-medium text-foreground">{row.name}</span>
                      <span className="font-mono text-micro tabular-nums text-muted-foreground">
                        {row.hasChanges
                          ? workerDiffSummary(
                              diffs?.workers.find((w) => w.member_id === row.workerId),
                            )
                          : 'No commits to apply'}
                      </span>
                    </span>
                    <span className="mt-0.5 block truncate font-mono text-code text-muted-foreground">
                      {row.branchName ?? '—'}
                    </span>
                  </label>
                </li>
              );
            })}
          </ul>

          {mergedConflicts.length > 0 && !conflicts ? (
            <div className="mt-3 rounded-md border border-warning-border bg-warning-bg px-2.5 py-2 text-ui text-warning-text">
              <p className="font-medium">These privates change the same paths:</p>
              <ul className="mt-1 space-y-0.5 font-mono text-code">
                {mergedConflicts.map((conflict) => (
                  <li key={conflict.path} className="break-all">
                    {conflict.path} —{' '}
                    {conflict.members.map((id) => memberNameById(run, id)).join(', ')}
                  </li>
                ))}
              </ul>
              <p className="mt-1 text-micro">
                Applying them together will be refused; apply one at a time.
              </p>
            </div>
          ) : null}

          {conflicts ? (
            <div
              role="alert"
              className="mt-3 rounded-md border border-error-border bg-error-bg px-2.5 py-2 text-ui text-error-text"
            >
              <p className="font-medium">Conflicts detected — nothing was applied.</p>
              <ul className="mt-1 space-y-0.5 font-mono text-code">
                {conflicts.map((conflict) => (
                  <li key={conflict.path} className="break-all">
                    {conflict.path} —{' '}
                    {conflict.members.map((id) => memberNameById(run, id)).join(', ')}
                  </li>
                ))}
              </ul>
              <div className="mt-2">
                <Button type="button" size="xs" variant="outline" onClick={closeApplyDialog}>
                  Back to review
                </Button>
              </div>
            </div>
          ) : error ? (
            <p
              role="alert"
              className="mt-3 break-words rounded-md border border-error-border bg-error-bg px-2.5 py-2 text-ui text-error-text"
            >
              {error}
            </p>
          ) : null}
        </div>

        <div className="flex justify-end gap-2 border-t border-border bg-sidebar px-4 py-3">
          <Button type="button" variant="outline" disabled={applying} onClick={closeApplyDialog}>
            <span>Cancel</span>
          </Button>
          <Button
            type="button"
            disabled={!canApply}
            aria-busy={applying || undefined}
            onClick={() => void confirm()}
          >
            {applying ? <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" /> : null}
            <span>{applying ? 'Applying…' : 'Apply selected'}</span>
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
