import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import {
  findFileMention,
  inferTextEdit,
  reconcileCompletedMentions,
  selectFileMention,
  type CompletedMention,
} from '../composer-menus';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

const APP = 'src/app.ts';
const NOTES = 'docs/My Design Notes.md';
const UNICODE = 'src/日本語ファイル.ts';

function select(value: string, caret: number, path: string, completed: CompletedMention[]) {
  const token = findFileMention(value, caret, completed);
  expect(token).not.toBeNull();
  return selectFileMention(value, token!, path, completed);
}

function assertRanges(value: string, completed: CompletedMention[]) {
  for (const range of completed) {
    expect(value.slice(range.start, range.end)).toBe(range.text);
  }
  const keys = completed.map((r) => `${r.start}:${r.end}:${r.text}`);
  expect(new Set(keys).size).toBe(keys.length);
  const sorted = [...completed].sort((a, b) => a.start - b.start || a.end - b.end);
  expect(completed).toEqual(sorted);
}

function assertSuppressed(value: string, completed: CompletedMention[]) {
  for (const range of completed) {
    for (let caret = range.start + 1; caret <= range.end; caret += 1) {
      expect(findFileMention(value, caret, completed)).toBeNull();
    }
  }
}

function typeAfter(value: string, text: string, completed: CompletedMention[]) {
  const next = `${value}${text}`;
  const edit = inferTextEdit(value, next, next.length, 'insertText', text);
  expect(edit).toEqual({ start: value.length, end: value.length });
  return reconcileCompletedMentions(value, next, completed, edit ?? undefined);
}

describe('R41 identical completed mentions', () => {
  it('reproduces selecting @src/app.ts, typing @app, then selecting @src/app.ts again', () => {
    const first = select('@src/app', '@src/app'.length, APP, []);
    expect(first.value).toBe('@src/app.ts ');
    expect(first.completed).toHaveLength(1);

    const typed = `${first.value}@app`;
    const carried = reconcileCompletedMentions(first.value, typed, first.completed);
    expect(carried).toHaveLength(1);
    expect(carried[0]?.start).toBe(0);

    const token = findFileMention(typed, typed.length, carried)!;
    expect(token).toEqual({ start: '@src/app.ts '.length, end: typed.length, query: 'app' });
    const second = selectFileMention(typed, token, APP, carried);
    expect(second.value).toBe('@src/app.ts @src/app.ts ');
    expect(second.completed).toHaveLength(2);
    expect(second.completed.map((range) => range.start)).toEqual([0, '@src/app.ts '.length]);
    assertRanges(second.value, second.completed);
    assertSuppressed(second.value, second.completed);
  });

  it('A: selects identical @src/app.ts twice consecutively', () => {
    const first = select('@src/app', '@src/app'.length, APP, []);
    const carried = typeAfter(first.value, '@app', first.completed);
    expect(carried).toHaveLength(1);
    expect(carried[0]?.start).toBe(0);
    const second = select(`${first.value}@app`, `${first.value}@app`.length, APP, carried);
    expect(second.value).toBe('@src/app.ts @src/app.ts ');
    expect(second.completed).toHaveLength(2);
    expect(second.completed.map((r) => r.start)).toEqual([0, 12]);
    assertRanges(second.value, second.completed);
    assertSuppressed(second.value, second.completed);
  });

  it('B: selects the same spaced filename twice', () => {
    const first = select('@My', '@My'.length, NOTES, []);
    expect(first.value).toBe(`@${NOTES} `);
    const carried = typeAfter(first.value, '@My', first.completed);
    expect(carried).toHaveLength(1);
    const second = select(`${first.value}@My`, `${first.value}@My`.length, NOTES, carried);
    expect(second.value).toBe(`@${NOTES} @${NOTES} `);
    expect(second.completed).toHaveLength(2);
    expect(second.completed.map((r) => r.text)).toEqual([`@${NOTES} `, `@${NOTES} `]);
    assertRanges(second.value, second.completed);
    assertSuppressed(second.value, second.completed);
  });

  it('C: selects the same Unicode filename twice', () => {
    const first = select('@日本', '@日本'.length, UNICODE, []);
    expect(first.value).toBe(`@${UNICODE} `);
    const carried = typeAfter(first.value, '@日本', first.completed);
    const second = select(`${first.value}@日本`, `${first.value}@日本`.length, UNICODE, carried);
    expect(second.value).toBe(`@${UNICODE} @${UNICODE} `);
    expect(second.completed).toHaveLength(2);
    expect(second.completed.map((r) => r.text)).toEqual([`@${UNICODE} `, `@${UNICODE} `]);
    assertRanges(second.value, second.completed);
    assertSuppressed(second.value, second.completed);
  });

  it('D: inserts the same completed path before an existing occurrence', () => {
    const first = select('@src/app', '@src/app'.length, APP, []);
    const before = `@src/app${first.value}`;
    const shifted = reconcileCompletedMentions(first.value, before, first.completed, {
      start: 0,
      end: 0,
    });
    expect(shifted).toHaveLength(1);
    expect(shifted[0]?.start).toBe('@src/app'.length);
    const second = select(before, '@src/app'.length, APP, shifted);
    expect(second.value).toBe('@src/app.ts @src/app.ts ');
    expect(second.completed).toHaveLength(2);
    expect(second.completed.map((r) => r.start)).toEqual([0, 12]);
    assertRanges(second.value, second.completed);
    assertSuppressed(second.value, second.completed);
  });

  it('E: inserts the same completed path between two existing occurrences', () => {
    const first = select('@src/app', '@src/app'.length, APP, []);
    const carried = typeAfter(first.value, '@app', first.completed);
    const second = select(`${first.value}@app`, `${first.value}@app`.length, APP, carried);
    const middleAt = 12;
    const withQuery = `${second.value.slice(0, middleAt)}@app${second.value.slice(middleAt)}`;
    const rebased = reconcileCompletedMentions(second.value, withQuery, second.completed, {
      start: middleAt,
      end: middleAt,
    });
    expect(rebased.map((r) => r.start)).toEqual([0, 16]);
    const third = select(withQuery, middleAt + '@app'.length, APP, rebased);
    expect(third.value).toBe('@src/app.ts @src/app.ts @src/app.ts ');
    expect(third.completed).toHaveLength(3);
    expect(third.completed.map((r) => r.start)).toEqual([0, 12, 24]);
    assertRanges(third.value, third.completed);
    assertSuppressed(third.value, third.completed);
  });

  it('F: selects the same path three times, deletes the middle occurrence, and preserves both survivors', () => {
    let state = select('@src/app', '@src/app'.length, APP, []);
    state = select(
      `${state.value}@app`,
      `${state.value}@app`.length,
      APP,
      typeAfter(state.value, '@app', state.completed),
    );
    state = select(
      `${state.value}@app`,
      `${state.value}@app`.length,
      APP,
      typeAfter(state.value, '@app', state.completed),
    );
    expect(state.value).toBe('@src/app.ts @src/app.ts @src/app.ts ');
    expect(state.completed.map((r) => r.start)).toEqual([0, 12, 24]);

    const deleted = `${state.value.slice(0, 12)}${state.value.slice(24)}`;
    const afterDelete = reconcileCompletedMentions(state.value, deleted, state.completed, {
      start: 12,
      end: 24,
    });
    expect(deleted).toBe('@src/app.ts @src/app.ts ');
    expect(afterDelete).toHaveLength(2);
    expect(afterDelete.map((r) => r.start)).toEqual([0, 12]);
    assertRanges(deleted, afterDelete);
    assertSuppressed(deleted, afterDelete);
  });

  it('G: edits just one repeated mention and only that occurrence becomes eligible', () => {
    const first = select('@src/app', '@src/app'.length, APP, []);
    const second = select(
      `${first.value}@app`,
      `${first.value}@app`.length,
      APP,
      typeAfter(first.value, '@app', first.completed),
    );
    expect(second.completed.map((r) => r.start)).toEqual([0, 12]);
    const edited = `${second.value.slice(0, 10)}${second.value.slice(11)}`;
    expect(edited).toBe('@src/app.t @src/app.ts ');
    const reconciled = reconcileCompletedMentions(second.value, edited, second.completed, {
      start: 10,
      end: 11,
    });
    expect(reconciled).toHaveLength(1);
    expect(reconciled[0]?.start).toBe(11);
    expect(reconciled[0]?.text).toBe('@src/app.ts ');
    // Edited first occurrence is eligible again.
    expect(findFileMention(edited, '@src/app.t'.length, reconciled)).toEqual({
      start: 0,
      end: '@src/app.t'.length,
      query: 'src/app.t',
    });
    // Untouched second occurrence remains suppressed.
    assertSuppressed(edited, reconciled);
  });

  it('H: surrounding text edits preserve unchanged completed mentions', () => {
    const first = select('@src/app', '@src/app'.length, APP, []);
    const second = select(
      `${first.value}@app`,
      `${first.value}@app`.length,
      APP,
      typeAfter(first.value, '@app', first.completed),
    );
    const prefixed = `prefix ${second.value}`;
    const afterPrefix = reconcileCompletedMentions(second.value, prefixed, second.completed, {
      start: 0,
      end: 0,
    });
    expect(afterPrefix.map((r) => r.start)).toEqual([7, 19]);
    const suffixed = `${prefixed} suffix`;
    const afterSuffix = reconcileCompletedMentions(prefixed, suffixed, afterPrefix, {
      start: prefixed.length,
      end: prefixed.length,
    });
    expect(afterSuffix.map((r) => r.start)).toEqual([7, 19]);
    assertRanges(suffixed, afterSuffix);
    assertSuppressed(suffixed, afterSuffix);
  });

  it('I: preserves exact order/text for the final submitted draft', () => {
    const first = select('@src/app', '@src/app'.length, APP, []);
    const withText = `${first.value}compare with `;
    const carried = reconcileCompletedMentions(first.value, withText, first.completed, {
      start: first.value.length,
      end: first.value.length,
    });
    const second = select(`${withText}@My`, `${withText}@My`.length, NOTES, carried);
    const finalValue = `${second.value}please review`;
    expect(finalValue).toBe('@src/app.ts compare with @docs/My Design Notes.md please review');
    expect(second.completed.map((r) => r.text)).toEqual(['@src/app.ts ', `@${NOTES} `]);
    assertRanges(finalValue, second.completed);
    assertSuppressed(finalValue, second.completed);
  });

  it('inferTextEdit resolves ambiguous shared boundary characters by caret/input type', () => {
    const old = '@src/app.ts ';
    const insertedBefore = `@My${old}`;
    expect(inferTextEdit(old, insertedBefore, 3, 'insertText', '@My')).toEqual({
      start: 0,
      end: 0,
    });
    const typedIdentical = `${old}@src/app.ts `;
    expect(
      inferTextEdit(old, typedIdentical, typedIdentical.length, 'insertText', '@src/app.ts '),
    ).toEqual({
      start: old.length,
      end: old.length,
    });
    const deletion = '@src/app.t ';
    expect(inferTextEdit(old, deletion, 10, 'deleteContentBackward')).toEqual({
      start: 10,
      end: 11,
    });
  });
});

describe('R42 request-bound fresh review outcomes', () => {
  it('binds fresh-review outcomes to the shared preview request identity', () => {
    const store = source('store/inspector-store.tsx');
    const card = source('components/canvas/DiffViewerCard.tsx');
    expect(store).toContain('diffRequestId');
    expect(store).toContain('onRequestStart');
    expect(store).toContain('current: false');
    expect(store).toContain('current: true');
    expect(card).toContain('freshReviewRequestId');
    expect(card).toContain('diffRequestId');
    expect(card).toContain('shownFreshReviewState');
  });

  it('clears only transient outcome state on a newer shared preview request', () => {
    const card = source('components/canvas/DiffViewerCard.tsx');
    const effectStart = card.indexOf('// R42: transient fresh-review outcomes');
    const effectEnd = card.indexOf('const freshReviewCurrent', effectStart);
    const effect = card.slice(effectStart, effectEnd);
    expect(effect).toContain(
      'if (freshReviewRequestId === null || diffRequestId === freshReviewRequestId) return;',
    );
    expect(effect).toContain("setFreshReviewState('idle')");
    expect(effect).toContain('setFreshReviewDetail(null)');
    expect(effect).toContain('setFreshReviewRequestId(null)');
    expect(effect).not.toContain('setRecovery');
    expect(effect).not.toContain('setRecoveryMessage');
    expect(effect).not.toContain('setLastPayload');
    expect(card).toContain('if (!refreshResult.current || startedRequestId === null)');
    expect(card).toContain('onRequestStart: (requestId)');
  });

  it('uses the request-bound state for all recovery messages and preserves single-owner suppression', () => {
    const card = source('components/canvas/DiffViewerCard.tsx');
    expect(card).toContain("shownFreshReviewState !== 'error'");
    expect(card).toContain("!(recovery && shownFreshReviewState === 'truncated')");
    expect(card).toContain("shownFreshReviewState === 'error'");
    expect(card).toContain("shownFreshReviewState === 'truncated'");
    expect(card).toContain("shownFreshReviewState === 'incomplete'");
    expect(card).toContain("shownFreshReviewState === 'clean'");
    expect(card).toContain("shownFreshReviewState === 'loading'");
    expect(card).not.toContain('if (!recovery || !canRetryShipRecovery(recovery))');
  });
});
