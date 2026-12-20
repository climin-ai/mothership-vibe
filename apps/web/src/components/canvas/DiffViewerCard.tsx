import { useMemo, useState } from 'react';
import { ChevronRight, Refresh } from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import { ApiClientError, api } from '@/lib/api';
import {
  canStartDiscard,
  createDiscardBinding,
  discardInvalidationReason,
  type DiscardBinding,
  type ReviewState,
} from '@/lib/diff-review';
import { cn, diffCount } from '@/lib/utils';
import { usePreferences } from '@/lib/preferences';
import { useInspectorStore } from '@/store/inspector-store';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { toast } from '@/components/ui/toast';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * Working-tree changes (DESIGN.md §5.3, §6.2): a collapsible card with the
 * changed files, the unified diff preview and a guarded Discard changes action.
 * Committing, pushing and opening pull requests belong to the agent's shell.
 */
type DiffLineKind = 'add' | 'del' | 'hunk' | 'meta';

function classify(line: string): DiffLineKind {
  if (line.startsWith('@@')) return 'hunk';
  if (line.startsWith('+++') || line.startsWith('---') || line.startsWith('diff --git'))
    return 'meta';
  if (line.startsWith('+')) return 'add';
  if (line.startsWith('-')) return 'del';
  return 'meta';
}

const LINE_CLASS: Record<DiffLineKind, string> = {
  add: 'bg-success-bg text-success-text',
  del: 'bg-primary-surface text-primary-text',
  hunk: 'bg-primary-surface text-primary-text',
  meta: 'text-muted-foreground',
};

export function DiffViewerCard() {
  const { activeWorkspace } = useWorkspaceStore();
  const { diff, diffLoading, diffLoaded, diffError, refreshDiff, refreshFiles, refreshPlan } =
    useInspectorStore();
  const preferences = usePreferences();

  const [expanded, setExpanded] = useState(() => preferences.expandDiffViewer);
  const [discardOpen, setDiscardOpen] = useState(false);
  const [discardBinding, setDiscardBinding] = useState<DiscardBinding | null>(null);
  const [discardInvalidation, setDiscardInvalidation] = useState<string | null>(null);
  const [reverting, setReverting] = useState(false);
  const [discardError, setDiscardError] = useState<string | null>(null);

  const reviewState: ReviewState = useMemo(
    () => ({
      workspaceId: activeWorkspace?.id ?? null,
      diff,
      diffLoading,
      diffError,
    }),
    [activeWorkspace?.id, diff, diffLoading, diffError],
  );

  const lines = useMemo(() => (diff?.diff ? diff.diff.split('\n') : []), [diff?.diff]);
  const filesChanged = diff?.files_changed ?? 0;
  const summaryCounts = useMemo(() => {
    let added = 0;
    let removed = 0;
    for (const file of diff?.files ?? []) {
      added += file.additions;
      removed += file.deletions;
    }
    return { added, removed };
  }, [diff]);

  const canDiscard = canStartDiscard(reviewState, reverting);

  function openDiscardDialog(): void {
    if (!activeWorkspace || !canDiscard) return;
    const binding = createDiscardBinding(reviewState);
    if (!binding) return;
    setDiscardBinding(binding);
    setDiscardInvalidation(null);
    setDiscardError(null);
    setDiscardOpen(true);
  }

  async function discardChanges(): Promise<void> {
    const binding = discardBinding;
    if (!activeWorkspace || !binding || reverting || discardInvalidation) return;
    if (!diffLoaded) {
      setDiscardInvalidation(
        'The changes are still loading. Close this dialog and try again.',
      );
      return;
    }
    const reason = discardInvalidationReason(binding, reviewState);
    if (reason) {
      setDiscardInvalidation(reason);
      return;
    }

    const startedFor = binding.workspaceId;
    const snapshotId = binding.snapshotId;
    setReverting(true);
    setDiscardError(null);

    try {
      await api.workspaces.revert(startedFor, { snapshot_id: snapshotId });
      setDiscardOpen(false);
      setDiscardBinding(null);
      setDiscardInvalidation(null);
      await Promise.all([refreshDiff(), refreshFiles(), refreshPlan()]);
    } catch (caught) {
      const message =
        caught instanceof ApiClientError
          ? caught.message
          : 'Could not discard changes. Refresh and try again.';
      setDiscardError(message);
      toast.error(message);
    } finally {
      setReverting(false);
    }
  }

  if (diffLoading && !diff) {
    return (
      <p
        role="status"
        className="flex items-center gap-2 rounded-lg border border-border bg-card px-3 py-2 text-start text-ui text-muted-foreground"
      >
        <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
        <span>Loading changes…</span>
      </p>
    );
  }

  if (!diff) {
    return (
      <div
        role="status"
        className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card px-3 py-2 text-start text-ui text-muted-foreground"
      >
        <span>{diffError ? 'Could not load changes.' : 'Changes unavailable.'}</span>
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() => void refreshDiff()}
          className="shrink-0"
        >
          Retry
        </Button>
      </div>
    );
  }

  // A clean working tree shows nothing — the canvas stays quiet until there is
  // something to review.
  if (diffLoaded && filesChanged === 0) {
    return null;
  }

  return (
    <section
      aria-label="Changes"
      className="@container/diff relative overflow-hidden rounded-lg border border-border bg-card"
    >
      <button
        type="button"
        onClick={() => setExpanded((current) => !current)}
        aria-expanded={expanded}
        className="flex w-full items-center gap-2 px-3 py-2 pe-11 text-start transition-colors duration-150 hover:bg-muted"
      >
        <ChevronRight
          aria-hidden="true"
          className={cn(
            'h-3 w-3 shrink-0 text-text-muted transition-transform duration-150',
            expanded && 'rotate-90',
          )}
        />
        <span className="text-ui font-medium text-foreground">Changes</span>
        <span className="font-mono text-code text-muted-foreground">
          {diffLoaded ? filesChanged : '—'}
        </span>
        {diffLoaded && summaryCounts.added ? (
          <span className="font-mono text-code text-success-text">+{summaryCounts.added}</span>
        ) : null}
        {diffLoaded && summaryCounts.removed ? (
          <span className="font-mono text-code text-primary-text">−{summaryCounts.removed}</span>
        ) : null}
        <span className="flex-1" />
        {diffLoading ? (
          <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin text-muted-foreground" />
        ) : null}
      </button>
      <button
        type="button"
        onClick={() => void refreshDiff()}
        aria-label="Refresh changes"
        title="Refresh changes"
        className="absolute end-2 top-1.5 flex h-7 w-7 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
      >
        <Refresh aria-hidden="true" className="h-3.5 w-3.5" />
      </button>

      {expanded ? (
        <div className="border-t border-border">
          <ul className="divide-y divide-border">
            {(diff.files ?? []).map((file) => {
              const counts = diffCount(file.additions, file.deletions);
              return (
                <li key={file.path} className="flex items-center gap-2 px-3 py-1.5">
                  <span
                    className={cn(
                      'w-4 shrink-0 text-center font-mono text-micro',
                      file.status === 'A'
                        ? 'text-success-text'
                        : file.status === 'D'
                          ? 'text-primary-text'
                          : 'text-warning-text',
                    )}
                  >
                    {file.status}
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
                  {counts.added ? (
                    <span className="shrink-0 font-mono text-code text-success-text">
                      {counts.added}
                    </span>
                  ) : null}
                  {counts.removed ? (
                    <span className="shrink-0 font-mono text-code text-primary-text">
                      {counts.removed}
                    </span>
                  ) : null}
                </li>
              );
            })}
          </ul>

          {diff.truncated ? (
            <p className="border-t border-primary-border bg-error-bg px-3 py-2 text-ui text-error-text">
              This diff is too large to preview. Review it in the terminal or editor.
            </p>
          ) : null}

          {lines.length > 0 && diff.diff ? (
            <pre
              className={cn(
                'max-h-72 overflow-auto border-t border-border bg-background py-1 font-mono text-code',
                preferences.wrapCodeBlocks && 'whitespace-pre-wrap break-all',
              )}
            >
              {lines.map((line, index) => (
                <div
                  key={index}
                  className={cn(
                    'px-3',
                    LINE_CLASS[classify(line)],
                    preferences.wrapCodeBlocks && 'whitespace-pre-wrap break-all',
                  )}
                >
                  {line.length > 0 ? line : '\u00A0'}
                </div>
              ))}
            </pre>
          ) : null}

          <div className="flex items-center justify-end gap-2 border-t border-border bg-sidebar px-3 py-2">
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={!canDiscard}
              onClick={openDiscardDialog}
            >
              Discard changes
            </Button>
          </div>
        </div>
      ) : null}

      <Dialog
        open={discardOpen}
        onOpenChange={(next) => {
          if (reverting) return;
          setDiscardOpen(next);
          if (!next) {
            setDiscardBinding(null);
            setDiscardInvalidation(null);
            setDiscardError(null);
          }
        }}
      >
        <DialogContent className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-md flex-col gap-4 overflow-y-auto p-4 sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="text-title">Discard changes?</DialogTitle>
          </DialogHeader>

          <p className="text-body text-muted-foreground">
            This reverts{' '}
            <span className="font-medium text-foreground">
              {discardBinding?.filesChanged ?? filesChanged}{' '}
              {(discardBinding?.filesChanged ?? filesChanged) === 1 ? 'file' : 'files'}
            </span>{' '}
            back to the last commit and removes new files. This cannot be undone.
          </p>

          {discardInvalidation ? (
            <p role="alert" className="text-micro text-error-text">
              {discardInvalidation}
            </p>
          ) : null}

          {discardError ? (
            <p role="alert" className="text-micro text-error-text">
              {discardError}
            </p>
          ) : null}

          <div className="flex justify-end gap-2">
            <Button
              type="button"
              variant="outline"
              disabled={reverting}
              onClick={() => {
                setDiscardOpen(false);
                setDiscardBinding(null);
                setDiscardInvalidation(null);
              }}
            >
              Cancel
            </Button>
            <Button
              type="button"
              disabled={reverting || Boolean(discardInvalidation) || !discardBinding}
              onClick={() => void discardChanges()}
              className="border-error-border bg-error-bg text-error-text hover:bg-error-border hover:text-error-text"
            >
              {reverting ? (
                <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
              ) : null}
              <span>{reverting ? 'Discarding…' : 'Discard changes'}</span>
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </section>
  );
}
