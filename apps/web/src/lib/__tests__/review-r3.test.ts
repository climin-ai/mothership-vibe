import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { ApiClientError, type DiffPreview } from '../api';
import { findFileMention, insertFileMention, reconcileCompletedMentions } from '../composer-menus';
import { canStartDiscard, canShipReview, classifyFreshReview } from '../diff-review';
import {
  canRetryShipRecovery,
  loadShipRecovery,
  mergeShipRecovery,
  recoveryTitle,
  saveShipRecovery,
  shipFailureFrom,
  type ShipRecovery,
  type StorageLike,
} from '../ship-recovery';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

function apiError(status: number, message: string, details?: Record<string, unknown>) {
  return new ApiClientError(
    status,
    { error: { code: 'TEST', message, ...(details ? { details } : {}) } } as never,
    message,
  );
}
function memoryStorage(): StorageLike & { data: Map<string, string> } {
  const data = new Map<string, string>();
  return {
    data,
    getItem: (key) => data.get(key) ?? null,
    setItem: (key, value) => void data.set(key, value),
    removeItem: (key) => void data.delete(key),
  };
}
function diff(overrides: Partial<DiffPreview> = {}): DiffPreview {
  return {
    workspace_id: 'ws-a',
    branch: 'main',
    files_changed: 2,
    additions: 5,
    deletions: 1,
    files: [],
    snapshot_id: 'snap-a',
    truncated: false,
    diff: '+x',
    ...overrides,
  };
}
const COMMIT = 'a'.repeat(40);

describe('R32 actual incomplete-rollback response shapes', () => {
  it('handles 502 push with branch, no SHA, retryable true, rollback incomplete', () => {
    const failure = shipFailureFrom(
      apiError(502, 'push failed', {
        stage: 'push',
        branch_name: 'feat/rollback-push',
        retryable: true,
        rollback: 'incomplete',
        steps: ['head', 'branch-now'],
      }),
    );
    expect(failure.recovery).toMatchObject({
      branchName: 'feat/rollback-push',
      retryable: false,
      stage: 'push',
      rollbackIncomplete: true,
    });
    expect(failure.recovery?.commitSha).toBeUndefined();
    expect(canRetryShipRecovery(failure.recovery)).toBe(false);
    expect(recoveryTitle(failure.recovery!)).toBe('Restore incomplete');
    expect(failure.message).toMatch(/workspace files could not be fully restored/i);
    expect(failure.message).toMatch(/check the workspace/i);
  });

  it('handles 502 commit with no SHA, retryable true, rollback incomplete', () => {
    const failure = shipFailureFrom(
      apiError(502, 'commit failed', {
        stage: 'commit',
        branch_name: 'feat/rollback-commit',
        retryable: true,
        rollback: 'incomplete',
      }),
    );
    expect(failure.recovery).toEqual({
      branchName: 'feat/rollback-commit',
      retryable: false,
      stage: 'commit',
      rollbackIncomplete: true,
    });
    expect(canRetryShipRecovery(failure.recovery)).toBe(false);
  });

  it('handles 502 commit with SHA and rollback incomplete without exposing retry', () => {
    const failure = shipFailureFrom(
      apiError(502, 'commit failed', {
        stage: 'commit',
        branch_name: 'feat/rollback-commit-sha',
        commit_sha: COMMIT,
        retryable: true,
        rollback: 'incomplete',
      }),
    );
    expect(failure.recovery).toMatchObject({
      branchName: 'feat/rollback-commit-sha',
      commitSha: COMMIT,
      retryable: false,
      stage: 'commit',
      rollbackIncomplete: true,
    });
    expect(canRetryShipRecovery(failure.recovery)).toBe(false);
  });

  it('handles 409 validation conflict with rollback incomplete and no shipment identity', () => {
    const failure = shipFailureFrom(
      apiError(409, 'review out of date', {
        stage: 'validate',
        rollback: 'incomplete',
        steps: ['head'],
      }),
    );
    expect(failure.recovery).toEqual({
      retryable: false,
      stage: 'validate',
      rollbackIncomplete: true,
    });
    expect(failure.recovery?.branchName).toBeUndefined();
    expect(failure.recovery?.commitSha).toBeUndefined();
    expect(recoveryTitle(failure.recovery!)).toBe('Restore incomplete');
    expect(canRetryShipRecovery(failure.recovery)).toBe(false);
    expect(failure.message).toMatch(/check the workspace/i);
  });

  it('preserves full identity terminal conflicts and legitimate retryable pushed recovery', () => {
    const terminal = shipFailureFrom(
      apiError(409, 'remote moved', {
        stage: 'push',
        branch_name: 'feat/conflict',
        commit_sha: COMMIT,
        retryable: false,
      }),
    );
    expect(terminal.terminalConflict).toBe(true);
    expect(terminal.recovery).toMatchObject({
      branchName: 'feat/conflict',
      commitSha: COMMIT,
      retryable: false,
    });

    const pushed = shipFailureFrom(
      apiError(502, 'PR failed', {
        stage: 'pull_request',
        branch_name: 'feat/pushed',
        commit_sha: COMMIT,
        retryable: true,
      }),
    );
    expect(canRetryShipRecovery(pushed.recovery)).toBe(true);
    expect(pushed.recovery).toMatchObject({ retryable: true, stage: 'pull_request' });
  });

  it('preserves complete-rollback behavior when rollback is not marked incomplete', () => {
    const complete = shipFailureFrom(
      apiError(502, 'push failed', {
        stage: 'push',
        branch_name: 'feat/complete-rollback',
        retryable: true,
      }),
    );
    expect(complete.recovery).toBeNull();
    expect(complete.message).toMatch(/could not be pushed/i);
    expect(complete.message).toMatch(/still in the workspace/i);
  });

  it('persists incomplete rollback without identity or replay payload, scoped by workspace', () => {
    const storage = memoryStorage();
    const incomplete = shipFailureFrom(
      apiError(502, 'commit failed', {
        stage: 'commit',
        branch_name: 'feat/rollback',
        retryable: true,
        rollback: 'incomplete',
      }),
    );
    saveShipRecovery(storage, 'ws-a', {
      recovery: { ...incomplete.recovery!, retryable: true },
      payload: {
        snapshot_id: 'snap-old',
        branch_name: 'feat/rollback',
        commit_message: 'm',
        pr_title: 't',
      },
      message: incomplete.message,
    });
    const loaded = loadShipRecovery(storage, 'ws-a');
    expect(loaded).toEqual({
      recovery: incomplete.recovery,
      message: incomplete.message,
    });
    expect(loaded?.payload).toBeUndefined();
    expect(loadShipRecovery(storage, 'ws-b')).toBeNull();
  });

  it('preserves identity and PR link when merging an existing recovery with incomplete rollback', () => {
    const existing: ShipRecovery = {
      branchName: 'feat/existing',
      commitSha: COMMIT,
      retryable: true,
      stage: 'pull_request',
      prUrl: 'https://github.com/acme/repo/pull/4',
    };
    const failure = shipFailureFrom(
      apiError(502, 'commit failed', {
        stage: 'commit',
        retryable: true,
        rollback: 'incomplete',
      }),
    );
    expect(failure.recovery).toMatchObject({
      retryable: false,
      stage: 'commit',
      rollbackIncomplete: true,
    });
    const merged = mergeShipRecovery(existing, failure);
    expect(merged).toMatchObject({
      branchName: 'feat/existing',
      commitSha: COMMIT,
      prUrl: 'https://github.com/acme/repo/pull/4',
      retryable: false,
      rollbackIncomplete: true,
    });
    expect(canRetryShipRecovery(merged)).toBe(false);
  });

  it('keeps the recovery UI honest about missing identity and blocks stale actions', () => {
    const card = source('components/canvas/DiffViewerCard.tsx');
    expect(card).toContain('canRetryShipRecovery(recovery)');
    expect(card).toContain('recovery.branchName ? (');
    expect(card).toContain('recovery.commitSha ? (');
    expect(card).toContain('Check the workspace before continuing');
    expect(card).toContain('Restore incomplete');
    expect(card).toContain('Review current changes');
    expect(card).toContain('const canShip = !recovery');
    expect(card).toContain('const canDiscard = !recovery');
  });
});

describe('R33 distinct fresh-review outcomes', () => {
  it('classifies all five outcomes and rejects wrong workspace identity', () => {
    expect(classifyFreshReview(null, 'ws-a')).toBe('error');
    expect(classifyFreshReview(diff(), 'ws-b')).toBe('error');
    expect(
      classifyFreshReview(diff({ truncated: true, files_changed: 3, snapshot_id: null }), 'ws-a'),
    ).toBe('truncated');
    expect(classifyFreshReview(diff({ files_changed: 0, snapshot_id: null }), 'ws-a')).toBe(
      'clean',
    );
    expect(classifyFreshReview(diff({ files_changed: 2, snapshot_id: null }), 'ws-a')).toBe(
      'incomplete',
    );
    expect(classifyFreshReview(diff({ files_changed: 2, snapshot_id: 'snap-fresh' }), 'ws-a')).toBe(
      'complete',
    );
    expect(
      classifyFreshReview(diff({ truncated: true, files_changed: 0, snapshot_id: null }), 'ws-a'),
    ).toBe('truncated');
  });

  it('keeps shipping and discard disabled for truncated or incomplete previews', () => {
    const truncated = {
      workspaceId: 'ws-a',
      diff: diff({ truncated: true, snapshot_id: null }),
      diffLoading: false,
      diffError: null,
    };
    const incomplete = {
      workspaceId: 'ws-a',
      diff: diff({ snapshot_id: null }),
      diffLoading: false,
      diffError: null,
    };
    expect(canShipReview(truncated, 'feat/x')).toBe(false);
    expect(canStartDiscard(truncated)).toBe(false);
    expect(canShipReview(incomplete, 'feat/x')).toBe(false);
    expect(canStartDiscard(incomplete)).toBe(false);
  });

  it('wires distinct messages and verifies current review before clearing recovery', () => {
    const card = source('components/canvas/DiffViewerCard.tsx');
    expect(card).toContain('classifyFreshReview(fresh, startedFor)');
    expect(card).toContain("outcome === 'truncated'");
    expect(card).toContain("outcome === 'clean'");
    expect(card).toContain("outcome === 'incomplete'");
    expect(card).toContain('Remove some changes');
    expect(card).toContain('There are no current changes to review');
    expect(card).toContain('no usable review version');
    expect(card).toContain('isCurrentReview({');
    expect(card).toContain('workspaceId: startedFor');
    expect(card).not.toContain('if (!fresh.snapshot_id || fresh.files_changed === 0)');
  });
});

describe('R34 Shift+Enter with active palettes', () => {
  it('lets Shift+Enter fall through before palette Enter handling and keeps palette keys', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    const shiftIndex = composer.indexOf("if (event.key === 'Enter' && event.shiftKey) return;");
    const menuIndex = composer.indexOf('if (menuKind && menuCount > 0)');
    expect(shiftIndex).toBeGreaterThan(-1);
    expect(menuIndex).toBeGreaterThan(-1);
    expect(shiftIndex).toBeLessThan(menuIndex);
    expect(composer).toContain("event.key === 'ArrowDown'");
    expect(composer).toContain("event.key === 'ArrowUp'");
    expect(composer).toContain("event.key === 'Enter' || event.key === 'Tab'");
    expect(composer).toContain("event.key === 'Escape'");
    expect(composer).toContain('composingRef.current');
  });
});

describe('R35 slash command completion lifecycle', () => {
  it('suppresses the completed /next palette until edited or cleared', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('slashCompleted');
    expect(composer).toContain('slashCompleted !== null && value === slashCompleted');
    expect(composer).toContain("const completed = '/next'");
    expect(composer).toContain('setSlashCompleted(completed)');
    expect(composer).toContain('value !== current ? null : current');
    const executeStart = composer.indexOf('function executeSlash(');
    const executeEnd = composer.indexOf('function selectMenuItem(', executeStart);
    const executeBody = composer.slice(executeStart, executeEnd);
    expect(executeBody).not.toContain('onSubmit');
    expect(executeBody).toContain("command.action === 'compact'");
    expect(executeBody).toContain("command.action === 'diff'");
    expect(executeBody).toContain("command.action === 'clear'");
    expect(executeBody).toContain("command.action === 'mode'");
  });
});

describe('R36 completed mention metadata reconciliation', () => {
  it('rebases a mention when text is inserted before it and keeps suppression', () => {
    const firstValue = '@src/app';
    const token = findFileMention(firstValue, firstValue.length)!;
    const first = insertFileMention(firstValue, token, 'src/app.ts');
    const nextValue = `Explain ${first.value}`;
    const reconciled = reconcileCompletedMentions(first.value, nextValue, [first.completed]);
    expect(reconciled).toEqual([
      {
        start: first.completed.start + 'Explain '.length,
        end: first.completed.end + 'Explain '.length,
        text: first.completed.text,
      },
    ]);
    expect(findFileMention(nextValue, nextValue.length, reconciled)).toBeNull();
    expect(findFileMention(`${nextValue}more`, `${nextValue}more`.length, reconciled)).toBeNull();
  });

  it('invalidates an edited first mention and rebases the second mention', () => {
    const firstValue = '@src/app';
    const first = insertFileMention(
      firstValue,
      findFileMention(firstValue, firstValue.length)!,
      'src/app.ts',
    );
    const secondValue = `${first.value}@My`;
    const second = insertFileMention(
      secondValue,
      findFileMention(secondValue, secondValue.length, [first.completed])!,
      'docs/My Design Notes.md',
    );
    const carried = reconcileCompletedMentions(secondValue, second.value, [first.completed]);
    const both = [...carried, second.completed];
    expect(both).toHaveLength(2);

    // Replace the first mention text: first record intersects the edit and is
    // invalidated; second remains valid at its shifted range.
    const edited = second.value.replace('@src/app.ts', '@src/other.ts');
    const reconciled = reconcileCompletedMentions(second.value, edited, both);
    expect(reconciled).toHaveLength(1);
    expect(reconciled[0]?.text).toBe(second.completed.text);
    expect(edited.slice(reconciled[0]!.start, reconciled[0]!.end)).toBe(second.completed.text);
    expect(findFileMention(edited, reconciled[0]!.end, reconciled)).toBeNull();
  });

  it('clears metadata when a mention is deleted and allows a new mention at the same offset', () => {
    const firstValue = '@src/app';
    const first = insertFileMention(
      firstValue,
      findFileMention(firstValue, firstValue.length)!,
      'src/app.ts',
    );
    const deleted = reconcileCompletedMentions(first.value, '', [first.completed]);
    expect(deleted).toEqual([]);

    const reused = '@src/app';
    expect(findFileMention(reused, reused.length, deleted)).toEqual({
      start: 0,
      end: reused.length,
      query: 'src/app',
    });
    const replaced = reconcileCompletedMentions(
      `${first.value}tail`,
      `${first.value.replace('@src/app.ts', '@docs/My')}tail`,
      [first.completed],
    );
    expect(replaced).toEqual([]);
  });

  it('keeps metadata through middle edits with trailing text and clears on submit/clear', () => {
    const value = 'Please compare @src/ap with tests';
    const caret = value.indexOf('@src/ap') + '@src/ap'.length;
    const inserted = insertFileMention(value, findFileMention(value, caret)!, 'src/app.ts');
    const withText = `${inserted.value} now`;
    const reconciled = reconcileCompletedMentions(inserted.value, withText, [inserted.completed]);
    expect(reconciled).toHaveLength(1);
    expect(withText.slice(reconciled[0]!.start, reconciled[0]!.end)).toBe(inserted.completed.text);
    expect(findFileMention(withText, withText.length, reconciled)).toBeNull();

    expect(reconcileCompletedMentions(withText, '', reconciled)).toEqual([]);
  });

  it('does not accumulate stale ranges across repeated select/delete cycles', () => {
    let value = '';
    let completed: ReturnType<typeof reconcileCompletedMentions> = [];
    for (let i = 0; i < 4; i += 1) {
      value = '@src/app';
      const token = findFileMention(value, value.length, completed)!;
      const inserted = insertFileMention(value, token, 'src/app.ts');
      completed = [...completed, inserted.completed];
      expect(completed).toHaveLength(1);
      value = inserted.value;
      expect(findFileMention(value, inserted.caret, completed)).toBeNull();
      value = value.replace('@src/app.ts ', '');
      completed = reconcileCompletedMentions(inserted.value, value, completed);
      expect(completed).toEqual([]);
    }
    // New mention at the same offset is not suppressed by an old range.
    expect(findFileMention('@src/app', 8, completed)).toEqual({
      start: 0,
      end: 8,
      query: 'src/app',
    });
  });

  it('preserves Unicode/spaced paths and scopes metadata to workspace/session', () => {
    const spaced = '@My';
    const inserted = insertFileMention(
      spaced,
      findFileMention(spaced, spaced.length)!,
      'docs/My Design Notes.md',
    );
    const edited = `before ${inserted.value}`;
    const reconciled = reconcileCompletedMentions(inserted.value, edited, [inserted.completed]);
    expect(reconciled).toHaveLength(1);
    expect(edited.slice(reconciled[0]!.start, reconciled[0]!.end)).toBe(
      '@docs/My Design Notes.md ',
    );
    const unicode = '@日本';
    const unicodeInserted = insertFileMention(
      unicode,
      findFileMention(unicode, unicode.length)!,
      'src/日本語ファイル.ts',
    );
    expect(
      reconcileCompletedMentions(unicodeInserted.value, unicodeInserted.value, [
        unicodeInserted.completed,
      ]),
    ).toHaveLength(1);

    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('reconcileCompletedMentions');
    expect(composer).toContain('}, [workspaceId]);');
    expect(source('components/canvas/AgentWorkspace.tsx')).toContain(
      "key={sessionId ?? 'no-session'}",
    );
  });

  it('inserts inside a completed mention invalidates it; insertion at its end preserves it', () => {
    const first = insertFileMention('@src/app', findFileMention('@src/app', 8)!, 'src/app.ts');
    const inside = first.value.replace('@src/app.ts', '@src/aXpp.ts');
    expect(reconcileCompletedMentions(first.value, inside, [first.completed])).toEqual([]);
    const after = `${first.value}more`;
    const kept = reconcileCompletedMentions(first.value, after, [first.completed]);
    expect(kept).toEqual([first.completed]);
    expect(findFileMention(after, after.length, kept)).toBeNull();
  });
});
