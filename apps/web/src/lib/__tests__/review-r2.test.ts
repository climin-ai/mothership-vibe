import fs from 'node:fs';
import path from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiClientError, type SystemInfo } from '../api';
import { shellState } from '../capabilities';
import {
  filterFileMentions,
  findFileMention,
  insertFileMention,
  type CompletedMention,
} from '../composer-menus';
import { applyLatestSettled, LatestRequest } from '../latest-request';
import {
  isNetworkFailure,
  loadShipRecovery,
  mergeShipRecovery,
  recoveryTitle,
  saveShipRecovery,
  shipFailureFrom,
  type ShipRecovery,
  type StorageLike,
} from '../ship-recovery';
import { closeWorkspaceTab, reconcileOpenTabs } from '../workspace-tabs';
import { pushEscapeHandler, resetEscapeStackForTests } from '../escape-stack';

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

const COMMIT_A = 'a'.repeat(40);
const COMMIT_B = 'b'.repeat(40);

describe('R26 terminal shipping recovery', () => {
  it('classifies a remote-moved terminal conflict as non-retryable, never unknown push', () => {
    const failure = shipFailureFrom(
      apiError(409, 'conflict', {
        stage: 'push',
        branch_name: 'feat/conflict',
        commit_sha: COMMIT_A,
        retryable: false,
      }),
    );
    expect(failure.terminalConflict).toBe(true);
    expect(failure.recovery).toMatchObject({
      branchName: 'feat/conflict',
      commitSha: COMMIT_A,
      retryable: false,
      stage: 'push',
    });
    expect(recoveryTitle(failure.recovery!)).toBe('Branch changed on GitHub');
    expect(failure.message).toMatch(/different commit/i);
    expect(failure.message).not.toMatch(/outcome could not be confirmed/i);
  });

  it('keeps retryable pushed-branch recovery and offline retries intact', () => {
    const pushed = shipFailureFrom(
      apiError(502, 'pr failed', {
        stage: 'pull_request',
        branch_name: 'feat/pushed',
        commit_sha: COMMIT_A,
        retryable: true,
      }),
    );
    expect(pushed.terminalConflict).toBeUndefined();
    expect(pushed.recovery).toMatchObject({ retryable: true, stage: 'pull_request' });
    expect(recoveryTitle(pushed.recovery!)).toBe('Branch pushed');

    expect(isNetworkFailure(apiError(0, 'Network request failed'))).toBe(true);
    const preserved = mergeShipRecovery(pushed.recovery, {
      message: 'Could not reach the server.',
      recovery: null,
    });
    expect(preserved).toEqual(pushed.recovery);
  });

  it('converts an existing confirmed recovery to terminal without losing branch, commit or PR link', () => {
    const existing: ShipRecovery = {
      branchName: 'feat/deleted',
      commitSha: COMMIT_A,
      retryable: true,
      stage: 'pull_request',
      prUrl: 'https://github.com/acme/repo/pull/9',
    };
    const deleted = shipFailureFrom(
      apiError(409, 'branch deleted', {
        stage: 'push',
        branch_name: 'feat/deleted',
        commit_sha: null,
        retryable: false,
      }),
    );
    expect(deleted.terminalConflict).toBe(true);
    expect(deleted.recovery).toBeNull();
    expect(deleted.message).toMatch(/no longer available/i);

    const merged = mergeShipRecovery(existing, deleted);
    expect(merged).toMatchObject({
      branchName: 'feat/deleted',
      commitSha: COMMIT_A,
      retryable: false,
      stage: 'push',
      prUrl: 'https://github.com/acme/repo/pull/9',
    });
  });

  it('preserves rollback-incomplete warning separately', () => {
    const incomplete = shipFailureFrom(
      apiError(502, 'push failed', {
        stage: 'push',
        branch_name: 'feat/rollback',
        commit_sha: COMMIT_A,
        retryable: false,
        rollback: 'incomplete',
      }),
    );
    expect(incomplete.recovery?.rollbackIncomplete).toBe(true);
    expect(recoveryTitle(incomplete.recovery!)).toBe('Restore incomplete');
    expect(incomplete.message).toMatch(/could not be fully restored/i);
  });

  it('persists terminal recovery with its explanation and strips any replayable payload', () => {
    const storage = memoryStorage();
    const terminal: ShipRecovery = {
      branchName: 'feat/conflict',
      commitSha: COMMIT_B,
      retryable: false,
      stage: 'push',
    };
    saveShipRecovery(storage, 'ws-1', {
      recovery: terminal,
      payload: {
        snapshot_id: 'snap-old',
        branch_name: 'feat/conflict',
        commit_message: 'm',
        pr_title: 't',
      },
      message: 'The remote branch points at a different commit. Review again before shipping.',
    });
    const loaded = loadShipRecovery(storage, 'ws-1');
    expect(loaded).toEqual({
      recovery: terminal,
      message: 'The remote branch points at a different commit. Review again before shipping.',
    });
    expect(loaded?.payload).toBeUndefined();

    // A tampered older entry carrying a terminal payload still drops it.
    storage.setItem(
      'mothership:ship-recovery:ws-1',
      JSON.stringify({
        recovery: terminal,
        payload: { snapshot_id: 'snap-old', branch_name: 'feat/conflict' },
        message: 'moved',
      }),
    );
    expect(loadShipRecovery(storage, 'ws-1')).toEqual({ recovery: terminal, message: 'moved' });
  });

  it('keeps retryable payload only for retryable recovery', () => {
    const storage = memoryStorage();
    saveShipRecovery(storage, 'ws-2', {
      recovery: {
        branchName: 'feat/pushed',
        commitSha: COMMIT_A,
        retryable: true,
        stage: 'pull_request',
      },
      payload: {
        snapshot_id: 'snap-1',
        branch_name: 'feat/pushed',
        commit_message: 'm',
        pr_title: 't',
      },
      message: 'retry',
    });
    expect(loadShipRecovery(storage, 'ws-2')?.payload?.snapshot_id).toBe('snap-1');
  });

  it('wires an explicit fresh review path and never replays terminal payloads', () => {
    const card = source('components/canvas/DiffViewerCard.tsx');
    expect(card).toContain('async function reviewCurrentChanges()');
    expect(card).toContain('Review current changes');
    expect(card).toContain(
      'if (recovery || !diffLoaded || !canShipReview(reviewState, branch, false))',
    );
    expect(card).toContain(
      'else if (!recovery || !canRetryShipRecovery(recovery) || !lastPayload)',
    );
    expect(card).toContain(
      'setLastPayload(nextRecovery && canRetryShipRecovery(nextRecovery) ? payload : null)',
    );
    expect(card).toContain('There are no current changes to review');
    expect(card).toContain("shownFreshReviewState === 'error'");
    expect(card).toContain('recoveryTitle(recovery)');
    expect(card).toContain('recovery.commitSha');
    expect(card).toContain('Restore incomplete');
    expect(card).toContain('recoveryRetryable ? (');
    expect(card).not.toMatch(/auto.*retry/i);
  });
});

describe('R27 mention lifecycle', () => {
  const files = [
    'src/app.ts',
    'src/app.test.ts',
    'docs/My Design Notes.md',
    'src/日本語ファイル.ts',
    'src/features/nested/file with spaces.ts',
  ];

  it('resolves the active mention at the caret for multiple mentions on one line', () => {
    const line = '@src/app.ts @docs/My Design Notes.md and more';
    const caret = line.indexOf('@docs') + '@docs/My'.length;
    expect(findFileMention(line, caret)).toEqual({
      start: line.indexOf('@docs'),
      end: caret,
      query: 'docs/My',
    });
    const firstCaret = line.indexOf('@src/app.ts') + '@src/app'.length;
    expect(findFileMention(line, firstCaret)).toEqual({
      start: 0,
      end: firstCaret,
      query: 'src/app',
    });
  });

  it('preserves Unicode and spaced filenames while filtering without trimming', () => {
    expect(filterFileMentions(files, '日本')).toEqual(['src/日本語ファイル.ts']);
    expect(filterFileMentions(files, 'my design')).toEqual(['docs/My Design Notes.md']);
    expect(filterFileMentions(files, 'src/app')).toEqual(['src/app.ts', 'src/app.test.ts']);
    // No trimming: a trailing space is significant and does not match `.md`.
    expect(filterFileMentions(files, 'my design notes ')).toEqual([]);
  });

  it('closes the menu after selection, keeps ordinary text ordinary, and starts a new query on a new @', () => {
    const firstValue = '@src/app';
    const firstToken = findFileMention(firstValue, firstValue.length)!;
    const first = insertFileMention(firstValue, firstToken, 'src/app.ts');
    expect(first.value).toBe('@src/app.ts ');
    expect(findFileMention(first.value, first.caret, [first.completed])).toBeNull();

    const withText = `${first.value}explain this`;
    expect(findFileMention(withText, withText.length, [first.completed])).toBeNull();

    const secondText = `${withText} @docs/My`;
    const secondCaret = secondText.length;
    expect(findFileMention(secondText, secondCaret, [first.completed])).toEqual({
      start: withText.length + 1,
      end: secondCaret,
      query: 'docs/My',
    });
    const second = insertFileMention(
      secondText,
      findFileMention(secondText, secondCaret, [first.completed])!,
      'docs/My Design Notes.md',
    );
    const completed: CompletedMention[] = [first.completed, second.completed];
    expect(second.value).toBe('@src/app.ts explain this @docs/My Design Notes.md ');
    expect(findFileMention(second.value, second.caret, completed)).toBeNull();
  });

  it('preserves text before and after a middle-of-prompt selection', () => {
    const value = 'Please compare @src/ap with @src/app.test.ts now';
    const caret = value.indexOf('@src/ap') + '@src/ap'.length;
    const token = findFileMention(value, caret)!;
    const inserted = insertFileMention(value, token, 'src/app.ts');
    expect(inserted.value).toBe('Please compare @src/app.ts with @src/app.test.ts now');
    expect(inserted.caret).toBe('Please compare @src/app.ts'.length);
    expect(findFileMention(inserted.value, inserted.caret, [inserted.completed])).toBeNull();
  });

  it('wires Escape, IME composition and submission guards in the composer', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toMatch(/useEscapeKey\(\s*menuOpen/);
    expect(composer).toContain('completedMentions');
    expect(composer).toContain('onCompositionStart');
    expect(composer).toContain('onCompositionEnd');
    expect(composer).toContain('composingRef.current');
    expect(composer).toContain('event.nativeEvent.isComposing');
    expect(composer).toContain('event.keyCode === 229');
    expect(composer).toContain("event.key === 'Enter' && !event.shiftKey");
    expect(composer).toContain('if (!canSubmit) return;');
    expect(composer).toContain('shellSubmissionError');
  });
});

describe('R28 narrow desktop canvas', () => {
  it('uses container queries for the subheader, composer and jump control', () => {
    const page = source('pages/WorkspacePage.tsx');
    expect(page).toContain('@container/canvas');
    const subheader = source('components/layout/WorkspaceSubHeader.tsx');
    expect(subheader).toContain('@2xl/canvas:inline');
    expect(subheader).toContain('@xl/canvas:inline');
    expect(subheader).toContain('h-11');
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('@container/composer');
    expect(composer).toContain('@lg/composer:order-none');
    expect(composer).toContain('@2xl/composer:inline');
    expect(composer).toContain('Provider and model:');
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain('shrink-0 justify-center px-6 pb-1 sm:px-8');
    expect(workspace).not.toContain('absolute bottom-3 start-1/2');
  });
});

describe('R29 newly discovered repository state', () => {
  it('keeps all tabs closed across an ordinary refresh', () => {
    expect(
      reconcileOpenTabs({
        openIds: [],
        knownIds: ['a', 'b', 'c'],
        activeId: null,
        workspaceIds: ['a', 'b', 'c'],
        initial: false,
      }),
    ).toEqual({ openIds: [], knownIds: ['a', 'b', 'c'], activeId: null });
  });

  it('activates a genuinely new repository when all known tabs were closed', () => {
    expect(
      reconcileOpenTabs({
        openIds: [],
        knownIds: ['a', 'b', 'c'],
        activeId: null,
        workspaceIds: ['a', 'b', 'c', 'd'],
        initial: false,
      }),
    ).toEqual({ openIds: ['d'], knownIds: ['a', 'b', 'c', 'd'], activeId: 'd' });
  });

  it('chooses deterministically when two new repositories appear', () => {
    const result = reconcileOpenTabs({
      openIds: [],
      knownIds: ['a', 'b', 'c'],
      activeId: null,
      workspaceIds: ['d', 'a', 'e', 'b', 'c'],
      initial: false,
    });
    expect(result.openIds).toEqual(['d', 'e']);
    expect(result.activeId).toBe('d');
  });

  it('keeps an existing active workspace stable when another repo is discovered', () => {
    expect(
      reconcileOpenTabs({
        openIds: ['a', 'b', 'c'],
        knownIds: ['a', 'b', 'c'],
        activeId: 'b',
        workspaceIds: ['a', 'b', 'c', 'd'],
        initial: false,
      }),
    ).toEqual({ openIds: ['a', 'b', 'c', 'd'], knownIds: ['a', 'b', 'c', 'd'], activeId: 'b' });
  });

  it('removing the last open repo with closed known repos leaves no open workspace', () => {
    const closed = closeWorkspaceTab(['a', 'b', 'c'], 'c', 'c');
    const result = reconcileOpenTabs({
      openIds: closed.openIds,
      knownIds: ['a', 'b', 'c'],
      activeId: closed.activeId,
      workspaceIds: ['a', 'b', 'c'],
      initial: false,
    });
    expect(result.openIds).toEqual(['a', 'b']);
    expect(result.activeId).toBe('b');

    const last = closeWorkspaceTab(['a'], 'a', 'a');
    expect(
      reconcileOpenTabs({
        openIds: last.openIds,
        knownIds: ['a', 'b', 'c'],
        activeId: last.activeId,
        workspaceIds: ['a', 'b', 'c'],
        initial: false,
      }),
    ).toEqual({ openIds: [], knownIds: ['a', 'b', 'c'], activeId: null });
  });

  it('never claims all tabs are closed while open tabs exist and removes duplicate status wording', () => {
    const details = source('components/canvas/WorkspaceDetails.tsx');
    expect(details).toContain('openWorkspaces.length > 0');
    expect(details).toContain('Select an open repository');
    expect(details.indexOf('openWorkspaces.length > 0')).toBeLessThan(
      details.indexOf('All repository tabs are closed'),
    );
    const status = source('components/layout/StatusBar.tsx');
    expect(status).toContain(": 'No open workspace'");
    expect(status).toContain("? '—'");
    expect(status).not.toContain("'no workspace'");
  });
});

describe('R30 escape ownership', () => {
  afterEach(() => {
    resetEscapeStackForTests();
    vi.unstubAllGlobals();
  });

  it('runs only the highest-priority handler and lets UI-SDK layers own Escape', () => {
    const listeners = new Map<string, EventListener>();
    const query = vi.fn(() => [] as unknown as NodeListOf<HTMLElement>);
    vi.stubGlobal('window', {
      addEventListener: (type: string, fn: EventListener) => listeners.set(type, fn),
      removeEventListener: (type: string) => listeners.delete(type),
    });
    vi.stubGlobal('document', { querySelectorAll: query });

    const calls: string[] = [];
    const offLow = pushEscapeHandler(() => {
      calls.push('drawer');
      return true;
    }, 10);
    const offHigh = pushEscapeHandler(() => {
      calls.push('palette');
      return true;
    }, 20);

    const event = {
      key: 'Escape',
      isComposing: false,
      preventDefault: vi.fn(),
      stopPropagation: vi.fn(),
      stopImmediatePropagation: vi.fn(),
    } as unknown as KeyboardEvent;

    listeners.get('keydown')!(event);
    expect(calls).toEqual(['palette']);
    expect(event.preventDefault).toHaveBeenCalled();

    // A visible native/UI-SDK menu or dialog owns Escape; our stack yields.
    calls.length = 0;
    class FakeHTMLElement {}
    vi.stubGlobal('HTMLElement', FakeHTMLElement);
    const fakeLayer = {
      hasAttribute: () => false,
      closest: () => null,
      getClientRects: () => [{}],
      getBoundingClientRect: () => ({ width: 10, height: 10 }),
    } as unknown as HTMLElement;
    Object.setPrototypeOf(fakeLayer, FakeHTMLElement.prototype);
    query.mockReturnValue([fakeLayer] as unknown as NodeListOf<HTMLElement>);
    vi.stubGlobal('getComputedStyle', () => ({ display: 'block', visibility: 'visible' }));
    listeners.get('keydown')!(event);
    expect(calls).toEqual([]);
    expect(event.preventDefault).toHaveBeenCalledTimes(1);

    offHigh();
    offLow();
  });

  it('registers priority layers and marks UI-SDK dialogs/menus for yielding', () => {
    const drawer = source('components/drawers/SlideOverDrawer.tsx');
    const sidebar = source('components/layout/LeftSidebar.tsx');
    const composer = source('components/composer/FloatingComposer.tsx');
    const settings = source('components/settings/SettingsDialog.tsx');
    const stack = source('lib/escape-stack.ts');
    expect(drawer).toMatch(/useEscapeKey\(\s*open[\s\S]*?\},\s*10,?\s*\)/);
    expect(sidebar).toMatch(/useEscapeKey\(\s*mobileSidebarOpen[\s\S]*?\},\s*15,?\s*\)/);
    expect(composer).toMatch(/useEscapeKey\(\s*menuOpen[\s\S]*?\},\s*20,?\s*\)/);
    expect(settings).toMatch(/useEscapeKey\(\s*settingsOpen[\s\S]*?\},\s*30,?\s*\)/);
    expect(stack).toContain('data-ui-sdk-dialog');
    expect(stack).toContain('data-ui-sdk-menu');
    expect(stack).toContain('hasOpenUiSdkLayer');
    expect(source('components/ui/dialog.tsx')).toContain('data-ui-sdk-dialog=""');
    expect(source('components/ui/dropdown-menu.tsx')).toContain('data-ui-sdk-menu=""');
    // Mobile sidebar stays beneath Settings so Escape closes Settings first.
    expect(sidebar).not.toContain('closeMobileSidebar();\n              openSettings');
  });
});

describe('R31 system information request ordering', () => {
  function deferred<T>() {
    let resolve!: (value: T) => void;
    let reject!: (reason?: unknown) => void;
    const promise = new Promise<T>((res, rej) => {
      resolve = res;
      reject = rej;
    });
    return { promise, resolve, reject };
  }

  const enabled: SystemInfo = {
    hostname: 'vps',
    run_command_enabled: true,
    ssd: { used_bytes: 1, total_bytes: 2 },
  };
  const disabled: SystemInfo = {
    hostname: 'vps',
    run_command_enabled: false,
    ssd: { used_bytes: 1, total_bytes: 2 },
  };

  async function runPair(
    first: PromiseSettledResult<SystemInfo>,
    second: PromiseSettledResult<SystemInfo>,
    order: 'first-last' | 'last-first',
  ) {
    const tracker = new LatestRequest();
    const token1 = tracker.start();
    const token2 = tracker.start();
    const d1 = deferred<PromiseSettledResult<SystemInfo>>();
    const d2 = deferred<PromiseSettledResult<SystemInfo>>();
    const writes: Array<SystemInfo | null> = [];

    const p1 = d1.promise.then((result) => {
      const update = applyLatestSettled(tracker, token1, result);
      if (update.apply) writes.push(update.value);
    });
    const p2 = d2.promise.then((result) => {
      const update = applyLatestSettled(tracker, token2, result);
      if (update.apply) writes.push(update.value);
    });

    if (order === 'first-last') {
      d1.resolve(first);
      await p1;
      d2.resolve(second);
      await p2;
    } else {
      d2.resolve(second);
      await p2;
      d1.resolve(first);
      await p1;
    }
    return writes;
  }

  it('stale enabled success never overwrites newer disabled result (both orders)', async () => {
    const staleSuccess: PromiseSettledResult<SystemInfo> = {
      status: 'fulfilled',
      value: enabled,
    };
    const newer: PromiseSettledResult<SystemInfo> = { status: 'fulfilled', value: disabled };
    expect(await runPair(staleSuccess, newer, 'first-last')).toEqual([disabled]);
    expect(await runPair(staleSuccess, newer, 'last-first')).toEqual([disabled]);
  });

  it('stale failed response never erases a newer success (both orders)', async () => {
    const staleFailure: PromiseSettledResult<SystemInfo> = {
      status: 'rejected',
      reason: new Error('offline'),
    };
    const newer: PromiseSettledResult<SystemInfo> = { status: 'fulfilled', value: enabled };
    expect(await runPair(staleFailure, newer, 'first-last')).toEqual([enabled]);
    expect(await runPair(staleFailure, newer, 'last-first')).toEqual([enabled]);
  });

  it('newer failure sets unknown (fail closed) and ignores an older success', async () => {
    const olderSuccess: PromiseSettledResult<SystemInfo> = {
      status: 'fulfilled',
      value: enabled,
    };
    const newerFailure: PromiseSettledResult<SystemInfo> = {
      status: 'rejected',
      reason: new Error('server down'),
    };
    expect(await runPair(olderSuccess, newerFailure, 'first-last')).toEqual([null]);
    expect(await runPair(olderSuccess, newerFailure, 'last-first')).toEqual([null]);
    expect(shellState(null, 'build', 'workspace_jail')).toMatchObject({
      capability: 'unknown',
      available: false,
    });
  });

  it('invalidated requests cannot write after offline/reconnect', async () => {
    const tracker = new LatestRequest();
    const token = tracker.start();
    tracker.invalidate();
    expect(applyLatestSettled(tracker, token, { status: 'fulfilled', value: enabled })).toEqual({
      apply: false,
      value: null,
    });
    expect(tracker.isCurrent(tracker.start())).toBe(true);
  });

  it('wires the system request token into the workspace store and reconnect/offline', () => {
    const store = source('store/workspace-store.tsx');
    expect(store).toContain('const systemRequestRef = useRef(new LatestRequest());');
    expect(store).toContain('const systemToken = systemRequestRef.current.start();');
    expect(store).toContain(
      'applyLatestSettled(systemRequestRef.current, systemToken, infoResult)',
    );
    expect(store).toContain('if (systemUpdate.apply) setSystem(systemUpdate.value);');
    expect(store).toContain('void refreshSystem();');
    expect(store).toContain('systemRequestRef.current.invalidate();');
    expect(store).toContain('setSystem(null);');
  });
});
