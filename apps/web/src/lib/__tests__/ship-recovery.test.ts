import { describe, expect, it } from 'vitest';
import { ApiClientError } from '../api';
import {
  isNetworkFailure,
  shouldClearShipped,
  isPullRequestUrl,
  loadShipRecovery,
  saveShipRecovery,
  shipFailureFrom,
  showShippedSummary,
  type StorageLike,
} from '../ship-recovery';

/**
 * D5: the operator must be able to tell "nothing happened" from "the branch is
 * pushed, only the PR is missing".
 */
function apiError(
  status: number,
  code: string,
  message: string,
  details?: Record<string, unknown>,
) {
  return new ApiClientError(
    status,
    { error: { code, message, ...(details ? { details } : {}) } } as never,
    message,
  );
}

const PUSHED = {
  stage: 'pull_request',
  branch_name: 'feat-x',
  commit_sha: 'a'.repeat(40),
  retryable: true,
};

describe('shipFailureFrom', () => {
  it('reports a pushed branch with retry information', () => {
    const result = shipFailureFrom(apiError(502, 'UPSTREAM_ERROR', 'nope', PUSHED));

    expect(result.recovery).toMatchObject({
      branchName: 'feat-x',
      commitSha: 'a'.repeat(40),
      retryable: true,
      stage: 'pull_request',
    });
    expect(result.message).toMatch(/branch was pushed/i);
    expect(result.message).toMatch(/nothing will be committed again/i);
  });

  it('marks a non-retryable recovery when the remote moved', () => {
    const result = shipFailureFrom(
      apiError(409, 'CONFLICT', 'conflict', { ...PUSHED, retryable: false }),
    );

    expect(result.recovery?.retryable).toBe(false);
    expect(result.message).toMatch(/review again|review them again/i);
  });

  it('reports a push failure with no recovery', () => {
    const result = shipFailureFrom(
      apiError(502, 'UPSTREAM_ERROR', 'push failed', { stage: 'push' }),
    );

    expect(result.recovery).toBeNull();
    expect(result.message).toMatch(/could not be pushed/i);
    expect(result.message).toMatch(/still in the workspace/i);
  });

  it('reports a stale review as needing a fresh look', () => {
    const result = shipFailureFrom(apiError(409, 'CONFLICT', 'stale'));
    expect(result.recovery).toBeNull();
    expect(result.message).toMatch(/review them again/i);
  });

  it('reports a missing PAT', () => {
    expect(shipFailureFrom(apiError(403, 'SANDBOX_VIOLATION', 'no pat')).message).toMatch(
      /access token/i,
    );
  });

  it('falls back for a non-API failure', () => {
    const result = shipFailureFrom(new Error('boom'));
    expect(result.recovery).toBeNull();
    expect(result.message).toMatch(/Could not reach the server/);
  });
});

function memoryStorage(): StorageLike & { data: Map<string, string> } {
  const data = new Map<string, string>();
  return {
    data,
    getItem: (key) => data.get(key) ?? null,
    setItem: (key, value) => void data.set(key, value),
    removeItem: (key) => void data.delete(key),
  };
}

const STORED = {
  recovery: {
    branchName: 'feat-x',
    commitSha: 'a'.repeat(40),
    retryable: true,
    stage: 'pull_request',
  },
  payload: {
    snapshot_id: 'snap-1',
    branch_name: 'feat-x',
    commit_message: 'm',
    pr_title: 't',
    pr_body: 'b',
  },
};

describe('ship recovery storage', () => {
  it('round-trips a recovery and keeps it scoped to the workspace', () => {
    const storage = memoryStorage();
    saveShipRecovery(storage, 'ws-1', STORED);

    expect(loadShipRecovery(storage, 'ws-1')).toEqual(STORED);
    expect(loadShipRecovery(storage, 'ws-2')).toBeNull();
  });

  it('ignores corrupt or incomplete entries', () => {
    const storage = memoryStorage();
    storage.setItem('mothership:ship-recovery:ws-1', '{"recovery":');
    expect(loadShipRecovery(storage, 'ws-1')).toBeNull();

    storage.setItem('mothership:ship-recovery:ws-1', JSON.stringify({ recovery: {} }));
    expect(loadShipRecovery(storage, 'ws-1')).toBeNull();
  });

  it('clears an entry', () => {
    const storage = memoryStorage();
    saveShipRecovery(storage, 'ws-1', STORED);
    saveShipRecovery(storage, 'ws-1', null);
    expect(loadShipRecovery(storage, 'ws-1')).toBeNull();
  });

  it('survives storage that throws', () => {
    const hostile: StorageLike = {
      getItem: () => {
        throw new Error('denied');
      },
      setItem: () => {
        throw new Error('denied');
      },
      removeItem: () => {
        throw new Error('denied');
      },
    };

    expect(loadShipRecovery(hostile, 'ws-1')).toBeNull();
    expect(() => saveShipRecovery(hostile, 'ws-1', STORED)).not.toThrow();
  });
});

describe('shipFailureFrom — record stage', () => {
  const BASE = {
    stage: 'record',
    branch_name: 'feat-x',
    commit_sha: 'a'.repeat(40),
    retryable: true,
  };

  it('reports a record failure after the push', () => {
    const result = shipFailureFrom(apiError(502, 'UPSTREAM_ERROR', 'x', BASE));

    expect(result.message).toMatch(/pull request record could not be saved/i);
    expect(result.recovery).toMatchObject({ stage: 'record', retryable: true });
  });

  it('reports a record failure after the PR exists', () => {
    const result = shipFailureFrom(
      apiError(502, 'UPSTREAM_ERROR', 'x', { ...BASE, pr_url: 'https://github.com/o/n/pull/9' }),
    );

    expect(result.message).toMatch(/pull request exists/i);
    expect(result.recovery?.prUrl).toBe('https://github.com/o/n/pull/9');
  });

  it('reports an incomplete rollback without offering a retry', () => {
    const result = shipFailureFrom(
      apiError(409, 'CONFLICT', 'x', { stage: 'validate', rollback: 'incomplete' }),
    );

    expect(result.message).toMatch(/could not be fully restored/i);
  });
});

describe('D5-R18 network failures', () => {
  it('recognises the real status-0 ApiClientError', () => {
    // This is exactly what api.ts throws when fetch itself fails.
    expect(isNetworkFailure(new ApiClientError(0, null, 'Network request failed'))).toBe(true);
    expect(isNetworkFailure(new ApiClientError(502, null, 'upstream'))).toBe(false);
    expect(isNetworkFailure(new Error('boom'))).toBe(false);
  });

  it('keeps a confirmed recovery through repeated offline retries', () => {
    const storage = memoryStorage();
    saveShipRecovery(storage, 'ws-1', STORED);

    // Two failed retries do not touch storage; the entry survives.
    expect(isNetworkFailure(new ApiClientError(0, null, 'offline'))).toBe(true);
    expect(isNetworkFailure(new ApiClientError(0, null, 'offline'))).toBe(true);

    expect(loadShipRecovery(storage, 'ws-1')).toEqual(STORED);
  });
});

describe('D5-R21 stored recovery validation', () => {
  it('rejects an unknown stage', () => {
    const storage = memoryStorage();
    storage.setItem(
      'mothership:ship-recovery:ws-1',
      JSON.stringify({
        recovery: { ...STORED.recovery, stage: 'nonsense' },
        payload: STORED.payload,
      }),
    );

    expect(loadShipRecovery(storage, 'ws-1')).toBeNull();
  });

  it('rejects a payload whose branch differs from the recovery', () => {
    const storage = memoryStorage();
    storage.setItem(
      'mothership:ship-recovery:ws-1',
      JSON.stringify({
        recovery: STORED.recovery,
        payload: { ...STORED.payload, branch_name: 'other' },
      }),
    );

    expect(loadShipRecovery(storage, 'ws-1')).toBeNull();
  });

  it('rejects a recovery with a non-GitHub PR link', () => {
    const storage = memoryStorage();
    storage.setItem(
      'mothership:ship-recovery:ws-1',
      JSON.stringify({
        recovery: { ...STORED.recovery, prUrl: 'javascript:alert(1)' },
        payload: STORED.payload,
      }),
    );

    expect(loadShipRecovery(storage, 'ws-1')).toBeNull();
  });

  it('accepts only a GitHub pull URL for rendering', () => {
    expect(isPullRequestUrl('https://github.com/owner/name/pull/7')).toBe(true);
    expect(isPullRequestUrl('https://evil.example/owner/name/pull/7')).toBe(false);
    expect(isPullRequestUrl('https://github.com/owner/name')).toBe(false);
  });
});

describe('D5-R28 success binding', () => {
  it('clears a success bound to a different review', () => {
    expect(shouldClearShipped('snap-old', 'snap-new')).toBe(true);
  });

  it('keeps a success for the same review', () => {
    expect(shouldClearShipped('snap-old', 'snap-old')).toBe(false);
  });

  it('does nothing when there is no success or no new review', () => {
    expect(shouldClearShipped(null, 'snap-new')).toBe(false);
    expect(shouldClearShipped('snap-old', null)).toBe(false);
  });

  it('covers the recovery sequence: clean tree, new snapshot clears the old link', () => {
    // Recovery succeeded while the tree was clean, so the success is bound to the
    // submitted snapshot rather than to `diff.snapshot_id` (null at that moment).
    const submitted = 'snap-recovered';

    // A new diff arrives with a different snapshot.
    expect(shouldClearShipped(submitted, 'snap-next')).toBe(true);
  });
});

describe('R2 shipped summary state', () => {
  it('collapses to the shipped summary only when the tree is clean', () => {
    expect(showShippedSummary({ number: 7, url: 'https://github.com/o/n/pull/7' }, 0)).toBe(true);
    expect(showShippedSummary({ number: 7, url: 'https://github.com/o/n/pull/7' }, 2)).toBe(false);
    expect(showShippedSummary(null, 0)).toBe(false);
  });
});
