import type { DiffPreview } from './api';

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
