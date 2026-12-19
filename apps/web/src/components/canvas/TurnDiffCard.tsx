import { useEffect, useState } from 'react';
import { ChevronRight } from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import { Button } from '@/components/ui/button';
import { RevertTurnDialog } from '@/components/modals/RevertTurnDialog';
import {
  ApiClientError,
  api,
  type RevertTurnResult,
  type TurnDiffFile,
  type TurnDiffResult,
} from '@/lib/api';
import {
  canRevertTurn,
  summarizeTurnDiff,
  turnDiffStatusBadge,
  type TurnSnapshotInfo,
} from '@/lib/diff-review';
import { cn } from '@/lib/utils';

/**
 * P2.10 — the turn diff card shown under each agent turn that captured a
 * pre-turn snapshot.
 *
 * It fetches `GET /workspaces/{id}/diff?turn_snapshot_id=…` (the changes since
 * the snapshot, i.e. exactly what the turn did) and offers the quiet
 * **Revert this turn** action, which opens `RevertTurnDialog`. After a
 * successful revert the card refetches and shows the reverted state.
 */
export interface TurnDiffCardProps {
  workspaceId: string;
  info: TurnSnapshotInfo;
  /** Called after a successful revert (so runs/diff state can refresh). */
  onReverted?: (result: RevertTurnResult) => void;
}

const LINE_CLASS: Record<string, string> = {
  add: 'bg-success-bg text-success-text',
  del: 'bg-primary-surface text-primary-text',
  context: 'text-muted-foreground',
};

function turnDiffErrorMessage(caught: unknown): string {
  if (caught instanceof ApiClientError) return caught.message;
  return 'Could not load the turn changes.';
}

function TurnDiffFileRow({ file }: { file: TurnDiffFile }) {
  return (
    <li className="flex items-center gap-2 px-3 py-1.5">
      <span
        className={cn(
          'w-4 shrink-0 text-center font-mono text-micro',
          file.status === 'added'
            ? 'text-success-text'
            : file.status === 'deleted'
              ? 'text-primary-text'
              : 'text-warning-text',
        )}
      >
        {turnDiffStatusBadge(file.status)}
      </span>
      <span
        className="min-w-0 flex-1 truncate font-mono text-code text-foreground"
        title={file.path}
      >
        {file.path}
      </span>
      {file.collapsed ? (
        <span className="shrink-0 rounded border border-border bg-background px-1.5 py-0.5 font-mono text-micro text-muted-foreground">
          lockfile collapsed
        </span>
      ) : null}
      {file.additions > 0 ? (
        <span className="shrink-0 font-mono text-code text-success-text">+{file.additions}</span>
      ) : null}
      {file.deletions > 0 ? (
        <span className="shrink-0 font-mono text-code text-primary-text">−{file.deletions}</span>
      ) : null}
    </li>
  );
}

export function TurnDiffCard({ workspaceId, info, onReverted }: TurnDiffCardProps) {
  const [diff, setDiff] = useState<TurnDiffResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [expanded, setExpanded] = useState(false);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [reloadKey, setReloadKey] = useState(0);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    void (async () => {
      try {
        const result = await api.workspaces.turnDiff(workspaceId, info.turnSnapshotId);
        if (cancelled) return;
        setDiff(result);
      } catch (caught) {
        if (cancelled) return;
        setDiff(null);
        setError(turnDiffErrorMessage(caught));
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [workspaceId, info.turnSnapshotId, reloadKey]);

  const summary = summarizeTurnDiff(diff);
  const reverted = Boolean(info.revertedAt);
  const revertable = canRevertTurn(info);
  const changedFiles = [...(diff?.files ?? []), ...(diff?.collapsed_files ?? [])];
  const filesWithHunks = (diff?.files ?? []).filter((file) => (file.hunks?.length ?? 0) > 0);

  return (
    <section
      aria-label="Turn changes"
      className="overflow-hidden rounded-lg border border-border bg-card"
    >
      <div className="flex flex-wrap items-center gap-2 px-3 py-2">
        <button
          type="button"
          onClick={() => setExpanded((current) => !current)}
          aria-expanded={expanded}
          className="flex min-w-0 items-center gap-1.5 rounded-md text-start transition-colors duration-150 hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          <ChevronRight
            aria-hidden="true"
            className={cn(
              'h-3 w-3 shrink-0 text-text-muted transition-transform duration-150',
              expanded && 'rotate-90',
            )}
          />
          <span className="text-ui font-medium text-foreground">Turn changes</span>
        </button>

        {loading ? (
          <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin text-muted-foreground" />
        ) : null}
        {diff && !diff.clean ? (
          <>
            <span className="font-mono text-code text-muted-foreground">
              {summary.files} {summary.files === 1 ? 'file' : 'files'}
            </span>
            {summary.additions > 0 ? (
              <span className="font-mono text-code text-success-text">+{summary.additions}</span>
            ) : null}
            {summary.deletions > 0 ? (
              <span className="font-mono text-code text-primary-text">−{summary.deletions}</span>
            ) : null}
          </>
        ) : null}
        {reverted ? (
          <span className="rounded border border-border bg-muted px-1.5 py-0.5 text-micro text-muted-foreground">
            Reverted
          </span>
        ) : null}

        <span className="flex-1" />

        {revertable ? (
          <button
            type="button"
            onClick={() => setDialogOpen(true)}
            className="shrink-0 rounded-md px-2 py-1 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            Revert this turn
          </button>
        ) : null}
      </div>

      {expanded ? (
        <div className="border-t border-border">
          {error ? (
            <div
              role="alert"
              className="flex flex-wrap items-center justify-between gap-2 border-b border-error-border bg-error-bg px-3 py-2 text-ui text-error-text"
            >
              <span className="min-w-0 break-words">{error}</span>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => setReloadKey((current) => current + 1)}
                className="shrink-0"
              >
                Retry
              </Button>
            </div>
          ) : loading && !diff ? (
            <p
              role="status"
              className="flex items-center gap-2 px-3 py-2 text-ui text-muted-foreground"
            >
              <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
              <span>Loading turn changes…</span>
            </p>
          ) : diff?.clean ? (
            <p role="status" className="px-3 py-2 text-ui text-muted-foreground">
              {reverted
                ? 'This turn was reverted — the working tree matches the snapshot again.'
                : 'No file changes in this turn.'}
            </p>
          ) : changedFiles.length > 0 ? (
            <>
              <ul className="divide-y divide-border">
                {changedFiles.map((file) => (
                  <TurnDiffFileRow key={`${file.path}-${file.status}`} file={file} />
                ))}
              </ul>
              {diff?.truncated ? (
                <p
                  role="status"
                  className="border-t border-primary-border bg-error-bg px-3 py-2 text-ui text-error-text"
                >
                  Turn diff truncated at 250 KB — review the full change in Changed files.
                </p>
              ) : null}
              {filesWithHunks.map((file) => (
                <div key={file.path} className="border-t border-border">
                  <p className="bg-sidebar px-3 py-1 font-mono text-code text-muted-foreground">
                    {file.path}
                  </p>
                  <pre className="max-h-72 overflow-auto bg-background py-1 font-mono text-code">
                    {(file.hunks ?? []).map((hunk, hunkIndex) => (
                      <div key={hunkIndex}>
                        <div className="bg-primary-surface px-3 text-primary-text">
                          {hunk.header}
                        </div>
                        {hunk.lines.map((line, lineIndex) => (
                          <div
                            key={lineIndex}
                            className={cn('px-3', LINE_CLASS[line.kind] ?? 'text-muted-foreground')}
                          >
                            {line.text.length > 0 ? line.text : '\u00A0'}
                          </div>
                        ))}
                      </div>
                    ))}
                  </pre>
                </div>
              ))}
            </>
          ) : null}
        </div>
      ) : null}

      <RevertTurnDialog
        open={dialogOpen}
        onOpenChange={setDialogOpen}
        workspaceId={workspaceId}
        info={info}
        filesChanged={summary.files}
        additions={summary.additions}
        deletions={summary.deletions}
        onReverted={(result) => {
          setDialogOpen(false);
          setReloadKey((current) => current + 1);
          onReverted?.(result);
        }}
      />
    </section>
  );
}
