import {
  ApiClientError,
  type DiffPreview,
  type SessionRunRow,
  type TurnDiffResult,
  type WorkspacePullRequest,
} from './api';

/**
 * Pure review-state rules for the diff card.
 *
 * Shipping and discarding are destructive operations bound to one reviewed
 * snapshot. Keeping the binding and invalidation logic here makes the stale
 * review cases testable without a DOM or a network.
 */
export interface DiscardBinding {
  workspaceId: string;
  snapshotId: string;
  filesChanged: number;
}

export interface ReviewState {
  workspaceId: string | null;
  diff: DiffPreview | null;
  diffLoading: boolean;
  diffError: string | null;
}

/** True only when a diff payload belongs to the requested workspace. */
export function isDiffForWorkspace(
  diff: DiffPreview | null | undefined,
  workspaceId: string | null | undefined,
): boolean {
  return Boolean(diff && workspaceId && diff.workspace_id === workspaceId);
}

/** True only for a successful preview that belongs to the active workspace. */
export function isCurrentReview(state: ReviewState): boolean {
  return Boolean(
    isDiffForWorkspace(state.diff, state.workspaceId) && !state.diffLoading && !state.diffError,
  );
}

/** A fresh review can be shipped when it is current, complete and has a branch. */
export function canShipReview(state: ReviewState, branch: string, busy = false): boolean {
  if (busy || !isCurrentReview(state)) return false;
  const diff = state.diff;
  return Boolean(diff?.snapshot_id && !diff.truncated && branch.trim().length > 0);
}

/** A fresh review can open the discard confirmation only when complete. */
export function canStartDiscard(state: ReviewState, busy = false): boolean {
  if (busy || !isCurrentReview(state)) return false;
  const diff = state.diff;
  return Boolean(diff?.snapshot_id && !diff.truncated);
}

/** Capture the exact workspace + snapshot that opened the discard dialog. */
export function createDiscardBinding(state: ReviewState): DiscardBinding | null {
  if (!canStartDiscard(state) || !state.workspaceId || !state.diff?.snapshot_id) return null;
  return {
    workspaceId: state.workspaceId,
    snapshotId: state.diff.snapshot_id,
    filesChanged: state.diff.files_changed,
  };
}

/**
 * Why an open discard confirmation is no longer usable, or null when it is
 * still bound to the exact current review. Once this returns a reason the
 * dialog must not submit anything.
 */
export function discardInvalidationReason(
  binding: DiscardBinding,
  state: ReviewState,
): string | null {
  if (binding.workspaceId !== state.workspaceId) {
    return 'The active workspace changed. Close this dialog and review the current workspace.';
  }
  if (state.diffLoading) {
    return 'The changes are still loading. Close this dialog and review the latest changes before discarding.';
  }
  if (state.diffError) {
    return 'Could not refresh the changes. Close this dialog and review again.';
  }
  if (!state.diff || state.diff.workspace_id !== binding.workspaceId) {
    return 'This review is no longer available. Close this dialog and review again.';
  }
  if (!state.diff.snapshot_id || state.diff.snapshot_id !== binding.snapshotId) {
    return 'Files changed since this review opened. Close this dialog and review the latest changes.';
  }
  if (state.diff.truncated) {
    return 'This review is too large to discard safely. Remove some changes and review again.';
  }
  return null;
}

export type FreshReviewOutcome = 'error' | 'clean' | 'truncated' | 'incomplete' | 'complete';

/**
 * Classify the result of an explicit fresh-preview fetch. Truncated previews
 * intentionally have no snapshot_id, so truncation must be reported distinctly
 * from a clean tree and from a changed-but-incomplete preview without a
 * snapshot.
 */
export function classifyFreshReview(
  diff: DiffPreview | null | undefined,
  workspaceId: string | null | undefined,
): FreshReviewOutcome {
  if (!diff || !workspaceId || diff.workspace_id !== workspaceId) return 'error';
  if (diff.truncated) return 'truncated';
  if (diff.files_changed === 0) return 'clean';
  if (!diff.snapshot_id) return 'incomplete';
  return 'complete';
}

// ---------------------------------------------------------------------------
// P2.10 — per-turn snapshot + revert (turn diff card, RevertTurnDialog)
// ---------------------------------------------------------------------------

/** The pre-turn snapshot captured for one run (a turn). */
export interface TurnSnapshotInfo {
  runId: string;
  turnSnapshotId: string;
  revertedAt: string | null;
}

/**
 * Build runId → turn snapshot info from `GET /sessions/{id}/runs`. Runs without
 * a snapshot (chat sessions, non-git workspaces, failed captures) are omitted,
 * so the feed shows no turn card or revert button for them.
 */
export function turnSnapshotMap(
  runs: ReadonlyArray<SessionRunRow> | null | undefined,
): Record<string, TurnSnapshotInfo> {
  const map: Record<string, TurnSnapshotInfo> = {};
  for (const run of runs ?? []) {
    if (!run || typeof run.id !== 'string' || !run.turn_snapshot_id) continue;
    map[run.id] = {
      runId: run.id,
      turnSnapshotId: run.turn_snapshot_id,
      revertedAt: run.turn_reverted_at ?? null,
    };
  }
  return map;
}

/**
 * The run id of a feed message: hydrated assistant messages carry it in
 * `metadata.run_id` (from GET /sessions/{id}/messages); live streamed messages
 * carry the `data-run` SSE part emitted at the start of the run.
 */
export function runIdOfMessage(message: {
  metadata?: unknown;
  parts?: ReadonlyArray<{ type?: unknown; data?: unknown }>;
}): string | null {
  const metadata = message.metadata as { run_id?: unknown } | null | undefined;
  if (metadata && typeof metadata.run_id === 'string' && metadata.run_id.length > 0) {
    return metadata.run_id;
  }
  let found: string | null = null;
  for (const part of message.parts ?? []) {
    if (!part || part.type !== 'data-run') continue;
    const data = part.data as { run_id?: unknown } | null | undefined;
    if (data && typeof data.run_id === 'string' && data.run_id.length > 0) {
      found = data.run_id;
    }
  }
  return found;
}

/** A turn can be reverted when it has a snapshot that has not been reverted yet. */
export function canRevertTurn(info: TurnSnapshotInfo | null | undefined): boolean {
  return Boolean(info && info.turnSnapshotId.length > 0 && !info.revertedAt);
}

/** The exact body `POST /workspaces/{id}/revert` expects (docs/API.md §5.11). */
export function revertTurnPayload(turnSnapshotId: string): {
  turn_snapshot_id: string;
  confirm: true;
} {
  return { turn_snapshot_id: turnSnapshotId, confirm: true };
}

export interface TurnDiffSummary {
  files: number;
  additions: number;
  deletions: number;
  collapsed: number;
  truncated: boolean;
}

/** Header counts for the turn diff card; collapsed lockfiles still count. */
export function summarizeTurnDiff(diff: TurnDiffResult | null | undefined): TurnDiffSummary {
  const files = diff?.files ?? [];
  const collapsed = diff?.collapsed_files ?? [];
  let additions = 0;
  let deletions = 0;
  for (const file of [...files, ...collapsed]) {
    additions += file.additions;
    deletions += file.deletions;
  }
  return {
    files: files.length + collapsed.length,
    additions,
    deletions,
    collapsed: collapsed.length,
    truncated: Boolean(diff?.truncated),
  };
}

/** Compact A/M/D badge for a turn-diff file status. */
export function turnDiffStatusBadge(status: string): string {
  switch (status) {
    case 'added':
      return 'A';
    case 'deleted':
      return 'D';
    case 'modified':
      return 'M';
    case 'renamed':
      return 'R';
    default:
      return status.trim().slice(0, 1).toUpperCase() || '?';
  }
}

/**
 * Why a revert failed, in words the dialog can show inline (DESIGN.md §5.4
 * error state): the server's 409/404/400 message passes through; a network or
 * unknown failure gets a retry hint.
 */
export function revertErrorMessage(caught: unknown): string {
  if (caught instanceof ApiClientError) return caught.message;
  if (caught instanceof Error && caught.message.trim().length > 0) {
    return `Could not revert this turn: ${caught.message.trim()}`;
  }
  return 'Could not revert this turn. Check the connection and try again.';
}

// ---------------------------------------------------------------------------
// P3.3 — diff review card + PR history helpers
// ---------------------------------------------------------------------------

export interface ReviewSummary {
  filesChanged: number;
  additions: number;
  deletions: number;
  truncated: boolean;
  clean: boolean;
}

/** Header counts for the Changed files card (clean = no changes to review). */
export function summarizeReviewDiff(diff: DiffPreview | null | undefined): ReviewSummary {
  const filesChanged = diff?.files_changed ?? 0;
  return {
    filesChanged,
    additions: diff?.additions ?? 0,
    deletions: diff?.deletions ?? 0,
    truncated: Boolean(diff?.truncated),
    clean: filesChanged === 0,
  };
}

/** A PR history row is pending while it has no PR number or no safe PR URL. */
export function isPendingPullRequest(
  pr: Pick<WorkspacePullRequest, 'pr_number' | 'pr_url'> | null | undefined,
): boolean {
  return Boolean(pr && (pr.pr_number === null || !pr.pr_url));
}

export interface PullRequestHistorySummary {
  total: number;
  pending: number;
  open: number;
  merged: number;
  closed: number;
}

/** Counts for the Pull Requests history header. */
export function summarizePullRequestHistory(
  prs:
    ReadonlyArray<Pick<WorkspacePullRequest, 'pr_number' | 'pr_url' | 'status'>> | null | undefined,
): PullRequestHistorySummary {
  const summary: PullRequestHistorySummary = {
    total: 0,
    pending: 0,
    open: 0,
    merged: 0,
    closed: 0,
  };
  for (const pr of prs ?? []) {
    if (!pr) continue;
    summary.total += 1;
    if (isPendingPullRequest(pr)) {
      summary.pending += 1;
      continue;
    }
    switch (pr.status) {
      case 'merged':
        summary.merged += 1;
        break;
      case 'closed':
        summary.closed += 1;
        break;
      default:
        summary.open += 1;
    }
  }
  return summary;
}

/** Compact header label: "3 PRs · 1 pending", "1 PR · open", or "" when empty. */
export function pullRequestHistoryLabel(
  prs:
    ReadonlyArray<Pick<WorkspacePullRequest, 'pr_number' | 'pr_url' | 'status'>> | null | undefined,
): string {
  const summary = summarizePullRequestHistory(prs);
  if (summary.total === 0) return '';
  const parts = [`${summary.total} ${summary.total === 1 ? 'PR' : 'PRs'}`];
  if (summary.pending > 0) parts.push(`${summary.pending} pending`);
  if (summary.open > 0) parts.push(`${summary.open} open`);
  if (summary.merged > 0) parts.push(`${summary.merged} merged`);
  if (summary.closed > 0) parts.push(`${summary.closed} closed`);
  return parts.join(' · ');
}
