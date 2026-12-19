import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import type { DiffPreview } from '../api';
import {
  findFileMention,
  reconcileCompletedMentions,
  selectFileMention,
  type CompletedMention,
} from '../composer-menus';
import {
  canStartDiscard,
  canShipReview,
  isCurrentReview,
  isDiffForWorkspace,
} from '../diff-review';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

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

function assertCompletedValid(value: string, completed: CompletedMention[]) {
  for (const range of completed) {
    expect(value.slice(range.start, range.end)).toBe(range.text);
  }
  const keys = completed.map((range) => `${range.start}:${range.end}:${range.text}`);
  expect(new Set(keys).size).toBe(keys.length);
}

describe('R38 wrong-workspace diff response boundary', () => {
  it('rejects mismatched, null and missing-workspace previews', () => {
    expect(isDiffForWorkspace(diff(), 'ws-a')).toBe(true);
    expect(isDiffForWorkspace(diff({ workspace_id: 'ws-b' }), 'ws-a')).toBe(false);
    expect(isDiffForWorkspace(diff(), 'ws-b')).toBe(false);
    expect(isDiffForWorkspace(diff(), null)).toBe(false);
    expect(isDiffForWorkspace(null, 'ws-a')).toBe(false);
  });

  it('treats a mismatched preview as neither current nor shippable/discardable', () => {
    const mismatched = {
      workspaceId: 'ws-a',
      diff: diff({ workspace_id: 'ws-b', snapshot_id: 'snap-b', files_changed: 99 }),
      diffLoading: false,
      diffError: null,
    };
    expect(isCurrentReview(mismatched)).toBe(false);
    expect(canShipReview(mismatched, 'feat/x')).toBe(false);
    expect(canStartDiscard(mismatched)).toBe(false);
  });

  it('validates workspace identity in the store before publishing preview state', () => {
    const store = source('store/inspector-store.tsx');
    expect(store).toContain('isDiffForWorkspace');
    expect(store).toContain('if (!isDiffForWorkspace(result, scopedWorkspaceId))');
    const guardIndex = store.indexOf('if (!isDiffForWorkspace(result, scopedWorkspaceId))');
    const setDiffIndex = store.indexOf('setDiff(result);', guardIndex);
    const setLoadedIndex = store.indexOf('setDiffLoaded(true);', guardIndex);
    expect(setDiffIndex).toBeGreaterThan(guardIndex);
    expect(setLoadedIndex).toBeGreaterThan(guardIndex);
    expect(store).toContain('setDiff(null);');
    expect(store).toContain('setDiffLoaded(false);');
    expect(store).toContain('The diff response did not match the active workspace.');
    // Latest-request/active-workspace stale guard runs before the mismatch branch.
    expect(store.indexOf('diffSeqRef.current !== seq')).toBeLessThan(guardIndex);
    expect(store).toContain(
      'return { diff: null, error: mismatch, requestId: seq, current: true };',
    );
  });

  it('keeps consumers gated on current workspace/loaded/error state', () => {
    const status = source('components/layout/StatusBar.tsx');
    expect(status).toContain('diff.workspace_id === activeWorkspace.id');
    expect(status).toContain('diffError');
    const drawer = source('components/drawers/VpsFilesDrawer.tsx');
    expect(drawer).toContain('const changedFiles = diffLoaded && diff ? diff.files : [];');
    expect(drawer).toContain('diffError');
    const card = source('components/canvas/DiffViewerCard.tsx');
    expect(card).toContain('if (diffError && !recovery)');
    expect(card).toContain('const canShip = !recovery');
    expect(card).toContain('const canDiscard = !recovery');
  });
});

describe('R39 mention selection reconciles existing ranges', () => {
  const APP = 'src/app.ts';
  const NOTES = 'docs/My Design Notes.md';
  const UNICODE = 'src/日本語ファイル.ts';

  function select(value: string, caret: number, path: string, completed: CompletedMention[]) {
    const token = findFileMention(value, caret, completed);
    expect(token).not.toBeNull();
    return selectFileMention(value, token!, path, completed);
  }

  it('A: selects @src/app.ts, moves before it, then selects spaced @docs/My Design Notes.md', () => {
    const first = select('@src/app', '@src/app'.length, APP, []);
    expect(first.value).toBe('@src/app.ts ');
    assertCompletedValid(first.value, first.completed);

    const moved = `@My${first.value}`;
    const carried = reconcileCompletedMentions(first.value, moved, first.completed);
    expect(carried).toHaveLength(1);
    expect(carried[0]?.text).toBe('@src/app.ts ');

    const second = select(moved, '@My'.length, NOTES, carried);
    expect(second.value).toBe(`@${NOTES} @src/app.ts `);
    expect(second.completed).toHaveLength(2);
    assertCompletedValid(second.value, second.completed);
    const [notes, app] = second.completed;
    expect(notes?.text).toBe(`@${NOTES} `);
    expect(app?.text).toBe('@src/app.ts ');
    expect(app?.start).toBe(`@${NOTES} `.length);
    expect(findFileMention(second.value, notes!.start + 3, second.completed)).toBeNull();
    expect(findFileMention(second.value, app!.start + 3, second.completed)).toBeNull();
  });

  it('B: selects two mentions and inserts a third between them', () => {
    const first = select('@src/app', '@src/app'.length, APP, []);
    const withSeparator = `${first.value}and `;
    const carried = reconcileCompletedMentions(first.value, withSeparator, first.completed);
    const second = select(`${withSeparator}@My`, `${withSeparator}@My`.length, NOTES, carried);
    expect(second.completed).toHaveLength(2);
    assertCompletedValid(second.value, second.completed);

    // Insert the active third query between the first and second mentions.
    const insertAt = second.completed[0]!.end;
    const typed = `${second.value.slice(0, insertAt)}@日本${second.value.slice(insertAt)}`;
    const rebased = reconcileCompletedMentions(second.value, typed, second.completed);
    expect(rebased).toHaveLength(2);
    const third = select(typed, insertAt + '@日本'.length, UNICODE, rebased);
    expect(third.completed).toHaveLength(3);
    assertCompletedValid(third.value, third.completed);
    expect(third.completed.map((r) => r.text)).toEqual([
      '@src/app.ts ',
      `@${UNICODE} `,
      `@${NOTES} `,
    ]);
    for (const range of third.completed) {
      expect(findFileMention(third.value, range.start + 2, third.completed)).toBeNull();
    }
  });

  it('C/D: replaces the first mention with longer Unicode and shorter paths while retaining later mention', () => {
    const first = select('@src/app', '@src/app'.length, APP, []);
    const separator = `${first.value}and `;
    const carried = reconcileCompletedMentions(first.value, separator, first.completed);
    const second = select(`${separator}@My`, `${separator}@My`.length, NOTES, carried);
    const later = second.completed[1]!;

    // Longer Unicode replacement of the first mention.
    const longerQuery = `@日本${second.value.slice(first.completed[0]!.end)}`;
    const longerCarried = reconcileCompletedMentions(second.value, longerQuery, second.completed);
    expect(longerCarried).toHaveLength(1);
    expect(longerCarried[0]?.text).toBe(later.text);
    const longer = select(longerQuery, '@日本'.length, UNICODE, longerCarried);
    expect(longer.completed).toHaveLength(2);
    assertCompletedValid(longer.value, longer.completed);
    expect(longer.completed.map((r) => r.text)).toEqual([`@${UNICODE} `, `@${NOTES} `]);

    // Shorter replacement of the first mention retains the later mention.
    const shorterQuery = `@src/app${longer.value.slice(`@${UNICODE} `.length)}`;
    const shorterCarried = reconcileCompletedMentions(longer.value, shorterQuery, longer.completed);
    expect(shorterCarried).toHaveLength(1);
    expect(shorterCarried[0]?.text).toBe(`@${NOTES} `);
    const shorter = select(shorterQuery, '@src/app'.length, APP, shorterCarried);
    expect(shorter.completed).toHaveLength(2);
    assertCompletedValid(shorter.value, shorter.completed);
    expect(shorter.completed.map((r) => r.text)).toEqual(['@src/app.ts ', `@${NOTES} `]);
    expect(shorter.completed[1]?.start).toBe(`@src/app.ts `.length + 'and '.length);
  });

  it('E: every completed selection stays suppressed at any caret position inside it', () => {
    const first = select('@src/app', '@src/app'.length, APP, []);
    const second = select(
      `${first.value}@My`,
      `${first.value}@My`.length,
      NOTES,
      reconcileCompletedMentions(first.value, `${first.value}@My`, first.completed),
    );
    assertCompletedValid(second.value, second.completed);
    for (const range of second.completed) {
      for (let caret = range.start; caret <= range.end; caret += 1) {
        expect(findFileMention(second.value, caret, second.completed)).toBeNull();
      }
    }
  });

  it('F: genuinely edited or new mentions still open suggestions', () => {
    const first = select('@src/app', '@src/app'.length, APP, []);
    const edited = first.value.replace('@src/app.ts', '@src/apXp.ts');
    const reconciled = reconcileCompletedMentions(first.value, edited, first.completed);
    expect(reconciled).toEqual([]);
    expect(findFileMention(edited, edited.indexOf('@src/apXp') + 7, reconciled)).not.toBeNull();

    const newValue = `${first.value}@My`;
    const kept = reconcileCompletedMentions(first.value, newValue, first.completed);
    expect(findFileMention(newValue, newValue.length, kept)).toEqual({
      start: first.value.length,
      end: newValue.length,
      query: 'My',
    });
  });

  it('avoids duplicate ranges and keeps ordering/surrounding text intact', () => {
    const first = select('@src/app', '@src/app'.length, APP, []);
    const duplicated = selectFileMention(
      first.value,
      findFileMention(first.value, first.value.length, [])!,
      APP,
      [...first.completed, ...first.completed],
    );
    // Active mention at the completed position is suppressed; construct a new
    // selection in the middle of surrounding text and ensure no overlap/dupes.
    const middleValue = `before ${first.value}after`;
    const middleCarried = reconcileCompletedMentions(first.value, middleValue, first.completed);
    const active = `${middleValue} @My`;
    const token = findFileMention(active, active.length, middleCarried)!;
    const next = selectFileMention(active, token, NOTES, middleCarried);
    expect(next.value).toBe(`before ${first.value}after @${NOTES} `);
    expect(next.completed).toHaveLength(2);
    assertCompletedValid(next.value, next.completed);
    expect(duplicated.completed).toHaveLength(1);
  });

  it('G: preserves exact text/order for submission and wires the production helper', () => {
    const first = select('@src/app', '@src/app'.length, APP, []);
    const second = select(
      `${first.value}please review @My`,
      `${first.value}please review @My`.length,
      NOTES,
      reconcileCompletedMentions(first.value, `${first.value}please review @My`, first.completed),
    );
    const expected = `@src/app.ts please review @${NOTES} `;
    expect(second.value).toBe(expected);
    expect(second.completed.map((r) => r.text)).toEqual(['@src/app.ts ', `@${NOTES} `]);

    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('selectFileMention(value, mention, path, completedMentions)');
    expect(composer).toContain('setCompletedMentions(selected.completed)');
    expect(composer).toContain('previousValueRef.current = selected.value');
  });
});

describe('R40 consolidated recovery errors and announcements', () => {
  it('uses one live owner and suppresses duplicate recovery surfaces', () => {
    const card = source('components/canvas/DiffViewerCard.tsx');
    expect(card).toContain('freshReviewDetail');
    expect(card).toContain('refreshResult.error');
    expect(card).toContain("shownFreshReviewState !== 'error'");
    expect(card).toContain("!(recovery && shownFreshReviewState === 'truncated')");
    expect(card).toContain("{shownFreshReviewState === 'error' ? (");
    expect(card).toContain('Recovery details are still saved.');
    expect(card).toContain('recovery.rollbackIncomplete ? (');
    expect(card).not.toContain('Rollback incomplete —');
    expect(card).toContain('Restore incomplete: the workspace files could not be fully restored.');
    // Generic error text is visual only; toast/fresh-outcome owns live alerts.
    expect(card).toMatch(
      /\{error && \(!recovery \|\| error !== recoveryMessage\) \? \(\s*<p className="text-micro text-crimson-text">/,
    );
    // Network retry leaves the toast as the single live announcement.
    expect(card).toContain("setError(null);\n        toast.error('Could not reach the server.");
    const drawer = source('components/drawers/VpsFilesDrawer.tsx');
    const diffErrorBlock = drawer.slice(
      drawer.indexOf('{diffError ? ('),
      drawer.indexOf(') : diffLoading && !diffLoaded ? (', drawer.indexOf('{diffError ? (')),
    );
    expect(diffErrorBlock).toContain('{diffError}');
    expect(diffErrorBlock).not.toContain('role="alert"');
  });

  it('keeps toast as the ship-failure announcement contract', () => {
    const card = source('components/canvas/DiffViewerCard.tsx');
    expect(card).toContain(
      'toast.error(`${recoveryTitle(nextRecovery)}. Open Changed files for recovery details.`)',
    );
    expect(card).toContain('setFreshReviewDetail(refreshResult.error');
    expect(card).toContain('Could not check the current changes.');
  });
});
