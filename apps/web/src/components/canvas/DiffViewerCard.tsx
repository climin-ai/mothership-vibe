import { useEffect, useMemo, useRef, useState } from 'react';
import { ChevronRight, Check, GitBranch } from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import { ApiClientError, api } from '@/lib/api';
import {
  canShipReview,
  canStartDiscard,
  classifyFreshReview,
  createDiscardBinding,
  discardInvalidationReason,
  isCurrentReview,
  type DiscardBinding,
  type FreshReviewOutcome,
  type ReviewState,
} from '@/lib/diff-review';
import {
  canRetryShipRecovery,
  isNetworkFailure,
  isPullRequestUrl,
  mergeShipRecovery,
  recoveryTitle,
  shouldClearShipped,
  loadShipRecovery,
  saveShipRecovery,
  shipFailureFrom,
  showShippedSummary,
  type ShipRecovery,
} from '@/lib/ship-recovery';
import { cn, diffCount } from '@/lib/utils';
import { usePreferences } from '@/lib/preferences';
import { notifyPRCreated } from '@/lib/notifications';
import { useInspectorStore } from '@/store/inspector-store';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { toast } from '@/components/ui/toast';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * Inline diff review and one-click PR shipping (DESIGN.md §5.3, §6.2;
 * docs/FEATURES.md Feature 5).
 *
 * The preview is bound to a `snapshot_id`; the server refuses to commit if the
 * working tree changed since the diff was fetched, so what the operator reviewed
 * is exactly what ships. The client mirrors that contract: shipping and discard
 * are disabled during a refresh/error, and the discard confirmation stays bound
 * to the exact workspace + snapshot that opened it.
 */
type DiffLineKind = 'add' | 'del' | 'hunk' | 'meta';

/** The exact body `POST /workspaces/:id/pr` accepts. */
type ShipPayload = Parameters<typeof api.workspaces.createPr>[1];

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
  const { activeSession } = useSessionStore();
  const {
    diff,
    diffLoading,
    diffLoaded,
    diffError,
    diffRequestId,
    refreshDiff,
    refreshFiles,
    refreshPlan,
    bumpPrsVersion,
  } = useInspectorStore();
  const preferences = usePreferences();

  const [expanded, setExpanded] = useState(() => preferences.expandDiffViewer);
  const [branch, setBranch] = useState('');
  const [commitMessage, setCommitMessage] = useState('');
  const [prTitle, setPrTitle] = useState('');
  const [shipping, setShipping] = useState(false);
  const [discardOpen, setDiscardOpen] = useState(false);
  const [discardBinding, setDiscardBinding] = useState<DiscardBinding | null>(null);
  const [discardInvalidation, setDiscardInvalidation] = useState<string | null>(null);
  const [reverting, setReverting] = useState(false);
  const [discardError, setDiscardError] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [shipped, setShipped] = useState<{ number: number; url: string | null } | null>(null);
  /**
   * D5: a push that succeeded with a failed PR. The payload is kept so "Retry"
   * finishes the pull request without reviewing or committing again.
   */
  const [recovery, setRecovery] = useState<ShipRecovery | null>(null);
  const [lastPayload, setLastPayload] = useState<ShipPayload | null>(null);
  /** Persisted explanation shown with a recovery, including terminal conflicts. */
  const [recoveryMessage, setRecoveryMessage] = useState<string | null>(null);
  /** Explicit fresh-preview state for leaving a non-retryable recovery safely. */
  const [freshReviewState, setFreshReviewState] = useState<'idle' | 'loading' | FreshReviewOutcome>(
    'idle',
  );
  const [freshReviewDetail, setFreshReviewDetail] = useState<string | null>(null);
  const [freshReviewRequestId, setFreshReviewRequestId] = useState<number | null>(null);
  const freshReviewSeqRef = useRef(0);
  /** The snapshot the current form is bound to; late responses are ignored once it changes. */
  const currentSnapshotRef = useRef<string | null>(null);
  currentSnapshotRef.current = diff?.snapshot_id ?? null;

  /**
   * D5-R5: recovery is scoped to the workspace that produced it and survives a
   * diff refresh or a reload. It is display state only — the server re-validates
   * the snapshot and the remote before doing anything.
   */
  const workspaceId = activeWorkspace?.id ?? null;
  /** Which workspace the in-memory recovery belongs to, so a switch cannot
   * write one workspace's recovery into another. */
  const recoveryWorkspaceRef = useRef<string | null>(null);
  /** D5-R26: persistence waits for hydration, so the initial empty state cannot
   * delete a stored recovery. */
  const [hydratedFor, setHydratedFor] = useState<string | null>(null);
  /** The snapshot that produced the visible success, to clear it on a new review. */
  const shippedSnapshotRef = useRef<string | null>(null);

  useEffect(() => {
    if (!workspaceId) return;

    const stored = loadShipRecovery(window.sessionStorage, workspaceId);
    recoveryWorkspaceRef.current = workspaceId;
    setRecovery(stored?.recovery ?? null);
    setLastPayload((stored?.payload as ShipPayload | undefined) ?? null);
    setRecoveryMessage(stored?.message ?? null);
    setHydratedFor(workspaceId);
  }, [workspaceId]);

  useEffect(() => {
    // Never save or clear before this workspace's recovery has been loaded.
    if (!workspaceId || hydratedFor !== workspaceId) return;

    saveShipRecovery(
      window.sessionStorage,
      workspaceId,
      recovery
        ? {
            recovery,
            ...(canRetryShipRecovery(recovery) && lastPayload ? { payload: lastPayload } : {}),
            ...(recoveryMessage ? { message: recoveryMessage } : {}),
          }
        : null,
    );
  }, [recovery, lastPayload, recoveryMessage, workspaceId, hydratedFor]);

  // A new review replaces the previous success state, so a second PR can be
  // started from the same mounted card.
  useEffect(() => {
    if (!shouldClearShipped(shippedSnapshotRef.current, diff?.snapshot_id ?? null)) return;

    shippedSnapshotRef.current = null;
    setShipped(null);
  }, [diff?.snapshot_id]);

  useEffect(() => {
    setExpanded(preferences.expandDiffViewer);
  }, [preferences.expandDiffViewer]);

  useEffect(() => {
    setDiscardOpen(false);
    setDiscardBinding(null);
    setDiscardInvalidation(null);
    setReverting(false);
    setDiscardError(null);
    setBranch('');
    setCommitMessage('');
    setPrTitle('');
    setError(null);
    setShipped(null);
    shippedSnapshotRef.current = null;
    freshReviewSeqRef.current += 1;
    setFreshReviewState('idle');
    setFreshReviewDetail(null);
    setFreshReviewRequestId(null);
  }, [workspaceId]);

  // R42: transient fresh-review outcomes are bound to the shared preview
  // request that produced them. A newer independent refresh supersedes them
  // immediately without touching recovery identity/warnings or enabling actions.
  useEffect(() => {
    if (freshReviewRequestId === null || diffRequestId === freshReviewRequestId) return;
    setFreshReviewState('idle');
    setFreshReviewDetail(null);
    setFreshReviewRequestId(null);
  }, [diffRequestId, freshReviewRequestId]);

  const freshReviewCurrent =
    freshReviewRequestId !== null && freshReviewRequestId === diffRequestId;
  const shownFreshReviewState: 'idle' | 'loading' | FreshReviewOutcome =
    freshReviewState === 'idle'
      ? 'idle'
      : freshReviewState === 'loading' && freshReviewRequestId === null
        ? 'loading'
        : freshReviewCurrent
          ? freshReviewState
          : 'idle';

  const reviewState: ReviewState = { workspaceId, diff, diffLoading, diffError };
  const reviewReady = diffLoaded && isCurrentReview(reviewState);
  const busy = shipping || reverting;

  const lines = useMemo(() => (diff?.diff ?? '').split('\n'), [diff?.diff]);

  const filesChanged = diff?.files_changed ?? 0;
  const summaryCounts = diffCount(diff?.additions ?? 0, diff?.deletions ?? 0);
  const recoveryRetryable = canRetryShipRecovery(recovery);
  const canShip = !recovery && diffLoaded && canShipReview(reviewState, branch, busy);
  const canDiscard = !recovery && diffLoaded && canStartDiscard(reviewState, busy);
  const canEditReview = reviewReady && !recovery && !busy;

  // Any refresh, error, snapshot change or workspace change permanently
  // invalidates an open discard confirmation until the operator reopens it.
  // Keep the latest invalidation reason visible (e.g. refreshing -> failed).
  useEffect(() => {
    if (!discardOpen || !discardBinding) return;
    if (!diffLoaded && !diffLoading && !diffError) {
      setDiscardInvalidation(
        'This review is no longer available. Close this dialog and review again.',
      );
      return;
    }
    const reason = discardInvalidationReason(discardBinding, reviewState);
    if (reason && reason !== discardInvalidation) setDiscardInvalidation(reason);
  }, [
    discardOpen,
    discardBinding,
    discardInvalidation,
    diffLoaded,
    diffLoading,
    diffError,
    diff,
    workspaceId,
    reviewState,
  ]);

  if (!activeWorkspace) return null;

  if (showShippedSummary(shipped, filesChanged) && shipped) {
    return (
      <section
        aria-label="Pull request shipped"
        className="overflow-hidden rounded-lg border border-border bg-card"
      >
        <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5">
          <p className="text-ui font-medium text-foreground">Pull request opened</p>
          {shipped.url && isPullRequestUrl(shipped.url) ? (
            <a
              href={shipped.url}
              target="_blank"
              rel="noreferrer"
              className="flex items-center gap-1.5 rounded-md border border-success-border bg-success-bg px-3 py-1.5 text-ui font-semibold text-success-text hover:underline"
            >
              <Check aria-hidden="true" className="h-3.5 w-3.5" />
              PR #{shipped.number} Opened ✓
            </a>
          ) : (
            <span
              role="status"
              className="flex items-center gap-1.5 rounded-md border border-success-border bg-success-bg px-3 py-1.5 text-ui font-semibold text-success-text"
            >
              <Check aria-hidden="true" className="h-3.5 w-3.5" />
              PR #{shipped.number} Opened ✓
            </span>
          )}
        </div>
      </section>
    );
  }

  if (diffError && !recovery) {
    return (
      <div
        role="alert"
        className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-error-border bg-error-bg px-3 py-2 text-ui text-error-text"
      >
        <span className="min-w-0 break-words">{diffError}</span>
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

  if (diffLoading && !diff && !recovery) {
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

  if (!diff && !shipped && !recovery) {
    return (
      <div
        role="status"
        className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card px-3 py-2 text-start text-ui text-muted-foreground"
      >
        <span>Changes unavailable.</span>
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

  if (diffLoaded && filesChanged === 0 && !shipped && !recovery) {
    return (
      <p
        dir="auto"
        className="rounded-lg border border-border bg-card px-3 py-2 text-start text-ui text-muted-foreground"
      >
        No changes to review.
      </p>
    );
  }

  async function ship(retryPayload?: ShipPayload): Promise<void> {
    if (!activeWorkspace || busy) return;

    // D5-R21: a delayed response must never update another workspace's card.
    const startedFor = activeWorkspace.id;
    const isRetry = Boolean(retryPayload);

    if (!isRetry) {
      // Ordinary shipping requires a successful, current, complete review and
      // no unresolved recovery (terminal conflicts are never replayed).
      if (recovery || !diffLoaded || !canShipReview(reviewState, branch, false)) return;
      if (!diff?.snapshot_id) return;
    } else if (!recovery || !canRetryShipRecovery(recovery) || !lastPayload) {
      return;
    }

    // A retry re-sends the reviewed snapshot; a first attempt builds it now.
    const payload: ShipPayload | null =
      retryPayload ??
      (diff?.snapshot_id
        ? {
            ...(activeSession ? { session_id: activeSession.id } : {}),
            snapshot_id: diff.snapshot_id,
            branch_name: branch.trim(),
            commit_message: commitMessage.trim() || prTitle.trim() || 'chore: apply agent changes',
            pr_title: prTitle.trim() || commitMessage.trim() || 'Mothership Code changes',
            pr_body: 'Automated PR shipped via Mothership Code.',
          }
        : null);

    if (!payload) return;

    setShipping(true);
    setError(null);

    try {
      const result = await api.workspaces.createPr(activeWorkspace.id, payload);

      if (recoveryWorkspaceRef.current !== startedFor) return;
      if (!isRetry && currentSnapshotRef.current !== payload.snapshot_id) {
        // The review moved on while the request was in flight; do not claim the
        // new snapshot was the one shipped. Refresh to show the server truth.
        await refreshDiff();
        return;
      }

      setShipped({
        number: result.pr_number,
        url: isPullRequestUrl(result.pr_url) ? result.pr_url : null,
      });
      // Bind to the snapshot that was actually submitted: during a recovery the
      // tree is clean, so `diff.snapshot_id` is null and would block the next PR.
      shippedSnapshotRef.current = payload.snapshot_id;
      setRecovery(null);
      setLastPayload(null);
      setRecoveryMessage(null);
      setFreshReviewState('idle');
      setFreshReviewDetail(null);
      setFreshReviewRequestId(null);
      setError(null);
      // P3.3: the new PR should appear in the workspace overview's history.
      bumpPrsVersion();
      // P3.10 (PRD §5.1 A5): native notification when a PR is opened.
      void notifyPRCreated(result.pr_number, prTitle.trim() || commitMessage.trim());
      await refreshDiff();
    } catch (caught) {
      if (recoveryWorkspaceRef.current !== startedFor) return;

      const failure = shipFailureFrom(caught);

      /**
       * D5-R12: a temporary network failure while retrying must not discard a
       * recovery the server has already confirmed. Only an API answer changes it.
       */
      if ((isNetworkFailure(caught) || !(caught instanceof ApiClientError)) && recovery) {
        // The toast is the single live announcement; the recovery panel keeps
        // its persistent identity and Retry action without repeating the error.
        setError(null);
        toast.error('Could not reach the server. The branch is still pushed. Try again.');
        return;
      }

      const nextRecovery = mergeShipRecovery(recovery, failure);
      // Keep the replayable payload only when the branch is already pushed and
      // the recovery remains retryable. Terminal conflicts never retain it.
      setLastPayload(nextRecovery && canRetryShipRecovery(nextRecovery) ? payload : null);
      setRecovery(nextRecovery);
      if (nextRecovery) {
        // Recovery panel owns the persistent explanation; the toast is the
        // single live announcement and does not repeat the same sentence.
        setRecoveryMessage(failure.message);
        setError(null);
        toast.error(`${recoveryTitle(nextRecovery)}. Open Changed files for recovery details.`);
      } else {
        setRecoveryMessage(null);
        setError(failure.message);
        toast.error(failure.message);
      }
      setFreshReviewState('idle');
      setFreshReviewDetail(null);

      if (
        caught instanceof ApiClientError &&
        caught.status === 409 &&
        !nextRecovery &&
        !failure.terminalConflict
      ) {
        await refreshDiff();
      }
    } finally {
      setShipping(false);
    }
  }

  /**
   * Explicit safe exit from a non-retryable recovery. A fresh preview must be
   * fetched and verified before ordinary editing/shipping/discarding returns;
   * a failed or empty preview keeps the recovery explanation and identity.
   */
  async function reviewCurrentChanges(): Promise<void> {
    if (!activeWorkspace || !recovery || canRetryShipRecovery(recovery)) return;
    if (shownFreshReviewState === 'loading' || shipping || reverting) return;

    const startedFor = activeWorkspace.id;
    const sequence = freshReviewSeqRef.current + 1;
    freshReviewSeqRef.current = sequence;
    setFreshReviewState('loading');
    setFreshReviewDetail(null);
    setFreshReviewRequestId(null);
    setError(null);

    let startedRequestId: number | null = null;
    const refreshResult = await refreshDiff({
      onRequestStart: (requestId) => {
        startedRequestId = requestId;
        setFreshReviewRequestId(requestId);
      },
    });
    const fresh = refreshResult.diff;
    if (recoveryWorkspaceRef.current !== startedFor || freshReviewSeqRef.current !== sequence) {
      return;
    }
    if (!refreshResult.current || startedRequestId === null) {
      setFreshReviewState('idle');
      setFreshReviewDetail(null);
      setFreshReviewRequestId(null);
      return;
    }

    const outcome = classifyFreshReview(fresh, startedFor);
    if (outcome === 'error') {
      setFreshReviewState('error');
      setFreshReviewDetail(refreshResult.error ?? 'Could not load the current changes.');
      setError(null);
      return;
    }
    if (outcome === 'truncated') {
      setFreshReviewState('truncated');
      setFreshReviewDetail(null);
      return;
    }
    if (outcome === 'clean') {
      setFreshReviewState('clean');
      setFreshReviewDetail(null);
      return;
    }
    if (outcome === 'incomplete') {
      setFreshReviewState('incomplete');
      setFreshReviewDetail(null);
      return;
    }

    // A complete, non-truncated current preview with a usable snapshot for this
    // exact workspace supersedes the recovery and restores ordinary controls.
    if (
      !fresh ||
      !isCurrentReview({
        workspaceId: startedFor,
        diff: fresh,
        diffLoading: false,
        diffError: null,
      })
    ) {
      setFreshReviewState('error');
      setFreshReviewDetail('Could not check the current changes.');
      setError(null);
      return;
    }

    setRecovery(null);
    setLastPayload(null);
    setRecoveryMessage(null);
    setFreshReviewState('idle');
    setFreshReviewDetail(null);
    setFreshReviewRequestId(null);
    setError(null);
  }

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
        'This review is no longer available. Close this dialog and review again.',
      );
      return;
    }
    const reason = discardInvalidationReason(binding, reviewState);
    if (reason) {
      setDiscardInvalidation(reason);
      return;
    }

    // The confirmation is bound to the exact review that opened it; never read
    // a newer diff snapshot at confirmation time.
    const startedFor = binding.workspaceId;
    const snapshotId = binding.snapshotId;

    setReverting(true);
    setDiscardError(null);

    try {
      await api.workspaces.revert(startedFor, { snapshot_id: snapshotId });

      if (recoveryWorkspaceRef.current !== startedFor) return;

      setDiscardOpen(false);
      setDiscardBinding(null);
      setDiscardInvalidation(null);
      setBranch('');
      setCommitMessage('');
      setPrTitle('');
      setError(null);
      await Promise.all([refreshDiff(), refreshFiles(), refreshPlan()]);
    } catch (caught) {
      if (recoveryWorkspaceRef.current !== startedFor) return;

      const message =
        caught instanceof ApiClientError
          ? caught.message
          : 'Could not discard changes. Refresh the changes and try again.';
      setDiscardError(message);
      toast.error(message);
    } finally {
      setReverting(false);
    }
  }

  return (
    <section
      aria-label="Changed files"
      className="@container/diff relative overflow-hidden rounded-lg border border-border bg-card"
    >
      <button
        type="button"
        onClick={() => setExpanded((current) => !current)}
        aria-expanded={expanded}
        className="flex w-full items-center gap-2 px-3 py-2 pe-20 text-start transition-colors duration-150 hover:bg-muted"
      >
        <ChevronRight
          aria-hidden="true"
          className={cn(
            'h-3 w-3 shrink-0 text-text-muted transition-transform duration-150',
            expanded && 'rotate-90',
          )}
        />
        <span className="text-ui font-medium text-foreground">Changed files</span>
        <span className="font-mono text-code text-muted-foreground">
          {diffLoaded ? filesChanged : '—'}
        </span>
        {diffLoaded && summaryCounts.added ? (
          <span className="font-mono text-code text-success-text">{summaryCounts.added}</span>
        ) : null}
        {diffLoaded && summaryCounts.removed ? (
          <span className="font-mono text-code text-primary-text">{summaryCounts.removed}</span>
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
        className="absolute end-2 top-1.5 rounded-md px-2 py-1 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
      >
        Refresh
      </button>

      {expanded ? (
        <div className="border-t border-border">
          {diffError && recovery && shownFreshReviewState !== 'error' ? (
            <div
              role="alert"
              className="flex flex-wrap items-center justify-between gap-2 border-b border-error-border bg-error-bg px-3 py-2 text-ui text-error-text"
            >
              <span className="min-w-0 break-words">
                Could not refresh the preview: {diffError}. Your shipping recovery is still saved.
              </span>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => void refreshDiff()}
                className="shrink-0"
              >
                Retry preview
              </Button>
            </div>
          ) : null}

          <ul className="divide-y divide-border">
            {(diff?.files ?? []).map((file) => {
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

          {diff?.truncated && !(recovery && shownFreshReviewState === 'truncated') ? (
            <p className="border-t border-primary-border bg-error-bg px-3 py-2 text-ui text-error-text">
              This review is too large to ship. Remove some changes and refresh.
            </p>
          ) : null}

          {lines.length > 0 && diff?.diff ? (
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

          <div className="flex flex-col gap-2 border-t border-border bg-sidebar px-3 py-2.5">
            <div className="grid grid-cols-1 gap-2 @md/diff:grid-cols-3">
              <input
                value={branch}
                disabled={!canEditReview}
                onChange={(event) => setBranch(event.target.value)}
                placeholder="feat/branch-name"
                aria-label="Branch name"
                className="min-w-0 rounded-md border border-border-strong bg-background px-2 py-1 font-mono text-code text-foreground placeholder:text-muted-foreground transition-colors duration-150 hover:border-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:bg-sidebar disabled:text-muted-foreground"
              />
              <input
                value={commitMessage}
                disabled={!canEditReview}
                onChange={(event) => setCommitMessage(event.target.value)}
                placeholder="Commit message"
                aria-label="Commit message"
                className="min-w-0 rounded-md border border-border-strong bg-background px-2 py-1 font-mono text-code text-foreground placeholder:text-muted-foreground transition-colors duration-150 hover:border-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:bg-sidebar disabled:text-muted-foreground"
              />
              <input
                value={prTitle}
                disabled={!canEditReview}
                onChange={(event) => setPrTitle(event.target.value)}
                placeholder="Pull request title"
                aria-label="Pull request title"
                className="min-w-0 rounded-md border border-border-strong bg-background px-2 py-1 font-mono text-code text-foreground placeholder:text-muted-foreground transition-colors duration-150 hover:border-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:bg-sidebar disabled:text-muted-foreground"
              />
            </div>

            {error && (!recovery || error !== recoveryMessage) ? (
              <p className="text-micro text-error-text">{error}</p>
            ) : null}

            {recovery ? (
              <div
                data-ship-recovery
                className="rounded-md border border-warning-border bg-warning-bg px-2.5 py-2 text-ui text-warning-text"
              >
                <p className="break-words font-medium">
                  {recoveryTitle(recovery)}
                  {recovery.branchName ? (
                    <>
                      {' '}
                      · <span className="font-mono break-all">{recovery.branchName}</span>
                    </>
                  ) : null}
                  {recovery.commitSha ? (
                    <>
                      {' '}
                      @ <span className="font-mono break-all">{recovery.commitSha}</span>
                    </>
                  ) : null}
                </p>
                {recovery.rollbackIncomplete ? (
                  <p className="mt-1.5 rounded border border-error-border bg-error-bg px-2 py-1 text-ui text-error-text">
                    {recoveryMessage ??
                      'Restore incomplete: the workspace files could not be fully restored. Check the workspace before continuing.'}
                  </p>
                ) : recoveryMessage ? (
                  <p className="mt-1 break-words text-ui">{recoveryMessage}</p>
                ) : null}
                {recovery.prUrl && isPullRequestUrl(recovery.prUrl) ? (
                  <a
                    href={recovery.prUrl}
                    target="_blank"
                    rel="noreferrer"
                    className="mt-1 inline-block text-ui font-semibold underline"
                  >
                    Open pull request
                  </a>
                ) : null}
                {recoveryRetryable ? (
                  <button
                    type="button"
                    onClick={() => void ship(lastPayload ?? undefined)}
                    disabled={shipping || !lastPayload || reverting}
                    className="mt-1.5 rounded-md border border-warning-border px-2.5 py-1 text-ui font-semibold text-warning-text transition-colors duration-150 hover:bg-card focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:text-muted-foreground"
                  >
                    {shipping
                      ? 'Retrying…'
                      : recovery.stage === 'push'
                        ? 'Retry verification'
                        : recovery.stage === 'record'
                          ? 'Save pull request record'
                          : 'Retry pull request'}
                  </button>
                ) : (
                  <div className="mt-1.5 flex flex-col gap-1.5">
                    <button
                      type="button"
                      onClick={() => void reviewCurrentChanges()}
                      disabled={shownFreshReviewState === 'loading' || shipping || reverting}
                      className="w-fit rounded-md border border-warning-border px-2.5 py-1 text-ui font-semibold text-warning-text transition-colors duration-150 hover:bg-card focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:text-muted-foreground"
                    >
                      {shownFreshReviewState === 'loading'
                        ? 'Checking current changes…'
                        : 'Review current changes'}
                    </button>
                    {shownFreshReviewState === 'clean' ? (
                      <p role="status" className="break-words text-ui">
                        There are no current changes to review. Recovery details are still saved.
                      </p>
                    ) : null}
                    {shownFreshReviewState === 'truncated' ? (
                      <p role="status" className="break-words text-ui">
                        The current preview is too large to review completely. Remove some changes
                        and refresh before reviewing or shipping.
                      </p>
                    ) : null}
                    {shownFreshReviewState === 'incomplete' ? (
                      <p role="status" className="break-words text-ui">
                        The current preview has changes but no usable review version. Refresh and
                        review the current changes again.
                      </p>
                    ) : null}
                    {shownFreshReviewState === 'error' ? (
                      <p role="alert" className="break-words text-ui">
                        {freshReviewDetail ?? 'Could not load the current changes.'} Recovery
                        details are preserved.
                      </p>
                    ) : null}
                  </div>
                )}
              </div>
            ) : null}

            <div className="flex flex-col gap-2 @sm/diff:flex-row @sm/diff:items-center @sm/diff:justify-between">
              <span className="min-w-0 break-words font-mono text-code text-muted-foreground">
                {diff?.branch ? (
                  <>
                    on&nbsp;<span className="break-all">{diff.branch}</span>
                  </>
                ) : null}
              </span>

              <div className="flex flex-wrap items-center gap-2 @sm/diff:justify-end">
                {diff?.snapshot_id && !recovery ? (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={!canDiscard || reverting || shipping}
                    onClick={openDiscardDialog}
                  >
                    Discard changes
                  </Button>
                ) : null}

                {shipped ? (
                  shipped.url && isPullRequestUrl(shipped.url) ? (
                    <a
                      href={shipped.url}
                      target="_blank"
                      rel="noreferrer"
                      className="flex items-center gap-1.5 rounded-md border border-success-border bg-success-bg px-3 py-1.5 text-ui font-semibold text-success-text hover:underline"
                    >
                      <Check aria-hidden="true" className="h-3.5 w-3.5" />
                      PR #{shipped.number} Opened ✓
                    </a>
                  ) : (
                    <span
                      role="status"
                      className="flex items-center gap-1.5 rounded-md border border-success-border bg-success-bg px-3 py-1.5 text-ui font-semibold text-success-text"
                    >
                      <Check aria-hidden="true" className="h-3.5 w-3.5" />
                      PR #{shipped.number} Opened ✓
                    </span>
                  )
                ) : (
                  <button
                    type="button"
                    onClick={() => void ship()}
                    disabled={!canShip || shipping || reverting}
                    className="flex items-center gap-2 rounded-md border border-muted-foreground bg-primary px-3.5 py-1.5 text-ui font-semibold text-primary-foreground transition-colors duration-150 hover:border-foreground hover:bg-primary-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:border-border disabled:bg-border disabled:text-muted-foreground"
                  >
                    {shipping ? (
                      <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <GitBranch aria-hidden="true" className="h-3.5 w-3.5" />
                    )}
                    <span>{shipping ? 'Shipping…' : 'Commit & Open PR'}</span>
                  </button>
                )}
              </div>
            </div>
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
            back to the last commit and removes new files you reviewed. This cannot be undone.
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
