import { ApiClientError } from '@/lib/api';

/**
 * D5: a failed ship is not always a failed ship.
 *
 * When the push succeeded and only the pull request failed, the server returns
 * the branch and commit so the operator can finish the job without reviewing or
 * committing again. This turns that response into something the UI can render.
 */
export interface ShipRecovery {
  /** Real branch identity from the server, when supplied. Never fabricated. */
  branchName?: string;
  /** Real commit identity from the server, when supplied. Never fabricated. */
  commitSha?: string;
  /** False when retry is not safe or the remote requires a fresh review. */
  retryable: boolean;
  /** The shipping stage the server reported. */
  stage: string;
  /** Present when the pull request exists but the record could not be updated. */
  prUrl?: string;
  /** True when the server could not fully restore the checkout. */
  rollbackIncomplete?: boolean;
}

/** Only a complete pushed-branch recovery may expose a retry action. */
export function canRetryShipRecovery(recovery: ShipRecovery | null | undefined): boolean {
  return Boolean(
    recovery &&
    recovery.retryable &&
    !recovery.rollbackIncomplete &&
    recovery.branchName &&
    recovery.commitSha,
  );
}

export interface ShipFailure {
  message: string;
  recovery: ShipRecovery | null;
  /** True when the server reported a terminal shipping conflict (non-retryable). */
  terminalConflict?: boolean;
  /** Shipping stage reported by the server, when present. */
  stage?: string;
  /** Safe PR link supplied with a terminal conflict, when present. */
  prUrl?: string;
}

/**
 * Human summary of a recovery state. Incomplete rollback is called out
 * separately so it is never mistaken for an unknown push or a moved branch.
 */
export function recoveryTitle(recovery: ShipRecovery): string {
  if (recovery.rollbackIncomplete) return 'Restore incomplete';
  if (recovery.stage === 'push') {
    return recovery.retryable ? 'Push not confirmed' : 'Branch changed on GitHub';
  }
  if (recovery.stage === 'pull_request') {
    return recovery.retryable ? 'Branch pushed' : 'Pull request conflict';
  }
  if (recovery.stage === 'record') return 'Branch pushed';
  return recovery.retryable ? 'Branch pushed' : 'Review needed';
}

function stringDetail(details: Record<string, unknown> | undefined, key: string): string | null {
  const value = details?.[key];
  return typeof value === 'string' && value.length > 0 ? value : null;
}

/**
 * D5-R18: `api.ts` reports a transport failure as `ApiClientError(0)`, not as a
 * raw exception. A retry that cannot reach the server must keep the recovery the
 * server already confirmed.
 */
export function isNetworkFailure(caught: unknown): boolean {
  return caught instanceof ApiClientError && caught.status === 0;
}

export function shipFailureFrom(caught: unknown): ShipFailure {
  if (!(caught instanceof ApiClientError)) {
    return {
      message: 'Could not reach the server. Check that it is running and try again.',
      recovery: null,
    };
  }

  const details = caught.details;
  const branchName = stringDetail(details, 'branch_name');
  const commitSha = stringDetail(details, 'commit_sha');
  const stage = stringDetail(details, 'stage') ?? 'unknown';
  const retryable = details?.retryable === true;
  const prUrl = stringDetail(details, 'pr_url') ?? undefined;
  const rollbackIncomplete = details?.rollback === 'incomplete';

  const recoveryFor = (): ShipRecovery | null => {
    if (rollbackIncomplete) {
      // Checkout safety is a distinct state. It may have no shipment identity
      // at all, and retryable:true from the server never permits a replay.
      return {
        ...(branchName ? { branchName } : {}),
        ...(commitSha ? { commitSha } : {}),
        retryable: false,
        stage,
        ...(prUrl ? { prUrl } : {}),
        rollbackIncomplete: true,
      };
    }
    return branchName && commitSha
      ? {
          branchName,
          commitSha,
          retryable,
          stage,
          ...(prUrl ? { prUrl } : {}),
        }
      : null;
  };

  if (rollbackIncomplete) {
    return {
      message:
        'Shipping stopped and the workspace files could not be fully restored. Check the workspace before continuing, then review the current changes.',
      recovery: recoveryFor(),
      stage,
      ...(prUrl ? { prUrl } : {}),
    };
  }

  if (stage === 'pull_request' && branchName && commitSha) {
    return {
      message: retryable
        ? 'The branch was pushed, but the pull request could not be created. Retry to finish it. Nothing will be committed again.'
        : 'The branch was pushed, but a pull request for a different commit already exists. Review again before shipping.',
      recovery: recoveryFor(),
      ...(retryable ? {} : { terminalConflict: true }),
      stage,
      ...(prUrl ? { prUrl } : {}),
    };
  }

  if (stage === 'record' && branchName && commitSha) {
    return {
      message: prUrl
        ? 'The pull request exists, but the pull request record could not be updated. Retry to finish it.'
        : 'The branch was pushed, but the pull request record could not be saved. Retry to finish it.',
      recovery: recoveryFor(),
      stage,
      ...(prUrl ? { prUrl } : {}),
    };
  }

  if (stage === 'push') {
    // A terminal conflict can arrive after a confirmed recovery has already
    // established the commit identity (for example when the remote branch was
    // deleted). It must never be reinterpreted as an unknown push.
    if (!commitSha) {
      if (details?.retryable === false) {
        return {
          message:
            'The remote branch is no longer available. Review the current changes before shipping again.',
          recovery: null,
          terminalConflict: true,
          stage,
        };
      }
      return {
        message: 'The branch could not be pushed. Your changes are still in the workspace.',
        recovery: null,
        stage,
      };
    }

    return {
      message: retryable
        ? 'Could not confirm whether the branch was pushed. The branch and commit are still saved. Try again when GitHub is reachable.'
        : 'The remote branch points at a different commit. Review again before shipping.',
      recovery: recoveryFor(),
      ...(retryable ? {} : { terminalConflict: true }),
      stage,
    };
  }

  if (caught.status === 409) {
    return {
      message: 'The files changed since this review. Refreshing the changes. Review them again.',
      recovery: null,
    };
  }

  if (caught.status === 403) {
    return {
      message: 'This workspace has no GitHub access token. Add one before shipping.',
      recovery: null,
    };
  }

  return { message: caught.message, recovery: null };
}

/**
 * Merge a new shipping failure with an already-confirmed recovery.
 *
 * Recovery identity (branch, commit, safe PR link) is never silently dropped
 * because of a transient failure. A terminal conflict converts an existing
 * recovery to non-retryable without losing the commit identity; a retryable
 * recovery stays usable until the operator intentionally leaves it or a fresh
 * verified review supersedes it.
 */
export function mergeShipRecovery(
  existing: ShipRecovery | null,
  failure: ShipFailure,
): ShipRecovery | null {
  if (failure.recovery) {
    const next = failure.recovery;
    if (!existing) return next;
    const sameBranch =
      !next.branchName || !existing.branchName || next.branchName === existing.branchName;
    if (!sameBranch) return next;
    const branchName = next.branchName ?? existing.branchName;
    const commitSha = next.commitSha ?? existing.commitSha;
    const prUrl = next.prUrl ?? existing.prUrl;
    const rollbackIncomplete = Boolean(next.rollbackIncomplete || existing.rollbackIncomplete);
    return {
      ...next,
      ...(branchName ? { branchName } : {}),
      ...(commitSha ? { commitSha } : {}),
      retryable: rollbackIncomplete ? false : next.retryable,
      ...(prUrl ? { prUrl } : {}),
      ...(rollbackIncomplete ? { rollbackIncomplete: true } : {}),
    };
  }

  if (!existing) return null;

  if (failure.terminalConflict) {
    const prUrl = failure.prUrl ?? existing.prUrl;
    const rollbackIncomplete = existing.rollbackIncomplete;
    return {
      ...existing,
      retryable: false,
      ...(failure.stage ? { stage: failure.stage } : {}),
      ...(prUrl ? { prUrl } : {}),
      ...(rollbackIncomplete ? { rollbackIncomplete: true } : {}),
    };
  }

  // A transient / non-terminal failure while recovery is already confirmed must
  // keep the existing recovery and its retry payload intact.
  return existing;
}

/** The reviewed request that produced a pushed branch, kept for a retry. */
export interface StoredShipPayload {
  snapshot_id: string;
  branch_name: string;
  commit_message: string;
  pr_title: string;
  pr_body?: string;
  session_id?: string;
}

export interface StoredShip {
  recovery: ShipRecovery;
  /** Present only for retryable pushed-branch recovery; never persisted for terminal conflicts. */
  payload?: StoredShipPayload;
  /** The failure explanation shown when the recovery was created. */
  message?: string;
}

export interface StorageLike {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

function storageKey(workspaceId: string): string {
  return `mothership:ship-recovery:${workspaceId}`;
}

const KNOWN_STAGES = new Set(['validate', 'commit', 'push', 'pull_request', 'record', 'unknown']);

function isRecovery(value: unknown): value is ShipRecovery {
  const candidate = value as Partial<ShipRecovery> | null;
  if (!candidate || typeof candidate !== 'object') return false;
  const branchValid =
    candidate.branchName === undefined ||
    (typeof candidate.branchName === 'string' && candidate.branchName.length > 0);
  const commitValid =
    candidate.commitSha === undefined ||
    (typeof candidate.commitSha === 'string' && candidate.commitSha.length > 0);
  const rollbackIncomplete = candidate.rollbackIncomplete === true;
  const hasFullIdentity = Boolean(candidate.branchName && candidate.commitSha);
  if (!branchValid || !commitValid) return false;
  if (!rollbackIncomplete && !hasFullIdentity) return false;
  return (
    typeof candidate.retryable === 'boolean' &&
    typeof candidate.stage === 'string' &&
    KNOWN_STAGES.has(candidate.stage) &&
    (candidate.rollbackIncomplete === undefined ||
      typeof candidate.rollbackIncomplete === 'boolean') &&
    (candidate.prUrl === undefined ||
      (typeof candidate.prUrl === 'string' && isPullRequestUrl(candidate.prUrl)))
  );
}

/** Only a GitHub pull request URL is rendered as a link. */
export function isPullRequestUrl(value: string): boolean {
  return /^https:\/\/github\.com\/[^/]+\/[^/]+\/pull\/\d+$/.test(value);
}

function isPayload(value: unknown): value is StoredShipPayload {
  const candidate = value as Partial<StoredShipPayload> | null;
  return (
    !!candidate &&
    typeof candidate.snapshot_id === 'string' &&
    candidate.snapshot_id.length > 0 &&
    typeof candidate.branch_name === 'string' &&
    candidate.branch_name.length > 0
  );
}

/**
 * D5-R5: recovery survives a diff refresh and a reload, scoped to the workspace
 * that produced it. Storage is untrusted input: anything malformed is ignored,
 * and the server still validates the snapshot before doing anything.
 */
export function loadShipRecovery(storage: StorageLike, workspaceId: string): StoredShip | null {
  try {
    const raw = storage.getItem(storageKey(workspaceId));
    if (!raw) return null;

    const parsed = JSON.parse(raw) as Partial<StoredShip>;
    if (!isRecovery(parsed.recovery)) return null;

    const message =
      typeof parsed.message === 'string' && parsed.message.trim().length > 0
        ? parsed.message
        : undefined;

    // Terminal conflicts and incomplete rollback never carry a replayable
    // payload. Even if an older or tampered entry contains one, drop it so it
    // can never be replayed.
    const recovery = parsed.recovery.rollbackIncomplete
      ? { ...parsed.recovery, retryable: false }
      : parsed.recovery;
    if (!canRetryShipRecovery(recovery)) {
      return { recovery, ...(message ? { message } : {}) };
    }

    if (!isPayload(parsed.payload)) return null;

    // The recovery must describe the same branch as the payload it retries.
    if (recovery.branchName !== parsed.payload.branch_name) return null;

    return { recovery, payload: parsed.payload, ...(message ? { message } : {}) };
  } catch {
    return null;
  }
}

export function saveShipRecovery(
  storage: StorageLike,
  workspaceId: string,
  value: StoredShip | null,
): void {
  try {
    if (!value) {
      storage.removeItem(storageKey(workspaceId));
      return;
    }

    // A terminal conflict or incomplete rollback must never persist a
    // replayable payload, even if the server sent retryable:true.
    const recovery = value.recovery.rollbackIncomplete
      ? { ...value.recovery, retryable: false }
      : value.recovery;
    const safeValue: StoredShip = canRetryShipRecovery(recovery)
      ? { ...value, recovery }
      : {
          recovery,
          ...(value.message ? { message: value.message } : {}),
        };
    storage.setItem(storageKey(workspaceId), JSON.stringify(safeValue));
  } catch {
    // Storage can be unavailable (private mode, quota); recovery is best effort.
  }
}

/**
 * D5-R28: a successful shipment is bound to the snapshot that was submitted.
 *
 * During recovery the working tree is clean, so `diff.snapshot_id` is null — using
 * it would leave the success link in place and block the next PR. A new review
 * (a different snapshot) clears the stale success.
 */
export function shouldClearShipped(
  shippedSnapshot: string | null,
  nextSnapshot: string | null,
): boolean {
  return Boolean(shippedSnapshot && nextSnapshot && shippedSnapshot !== nextSnapshot);
}

/**
 * R2: once a successful ship has left the tree clean, the card collapses to a
 * compact shipped summary instead of showing stale editable branch/PR inputs
 * above the success badge. A new review still clears `shipped` via
 * `shouldClearShipped` and restores the full diff card.
 */
export function showShippedSummary(
  shipped: { number: number; url: string | null } | null,
  filesChanged: number,
): boolean {
  return Boolean(shipped && filesChanged === 0);
}
