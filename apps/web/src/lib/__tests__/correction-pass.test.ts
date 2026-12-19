import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { ApiClientError } from '../api';
import { classifyAuthFailure, verifySession } from '../auth-state';
import { shellState, shellStateFromCapability } from '../capabilities';
import {
  findFileMention,
  filterFileMentions,
  insertFileMention,
  shellSubmissionError,
} from '../composer-menus';
import {
  canShipReview,
  canStartDiscard,
  createDiscardBinding,
  discardInvalidationReason,
  isCurrentReview,
  type ReviewState,
} from '../diff-review';
import { LatestRequest } from '../latest-request';
import { closeWorkspaceTab, reconcileOpenTabs, removeWorkspaceTabs } from '../workspace-tabs';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');
const repoRoot = path.resolve(srcRoot, '../../..');

function diff(overrides: Partial<NonNullable<ReviewState['diff']>> = {}) {
  return {
    workspace_id: 'ws-a',
    branch: 'main',
    files_changed: 2,
    additions: 5,
    deletions: 1,
    files: [],
    snapshot_id: 'snap-a',
    truncated: false,
    diff: '',
    ...overrides,
  };
}

describe('R1/R2 review binding and stale guards', () => {
  const valid: ReviewState = {
    workspaceId: 'ws-a',
    diff: diff(),
    diffLoading: false,
    diffError: null,
  };

  it('opens discard bound to the exact workspace and snapshot', () => {
    const binding = createDiscardBinding(valid);
    expect(binding).toEqual({ workspaceId: 'ws-a', snapshotId: 'snap-a', filesChanged: 2 });
    expect(discardInvalidationReason(binding!, valid)).toBeNull();
  });

  it('invalidates when a refresh starts, fails, or produces snapshot B', () => {
    const binding = createDiscardBinding(valid)!;

    expect(discardInvalidationReason(binding, { ...valid, diffLoading: true })).toMatch(
      /still loading/i,
    );
    expect(
      discardInvalidationReason(binding, {
        ...valid,
        diff: null,
        diffError: 'Network request failed',
      }),
    ).toMatch(/could not refresh the changes/i);
    expect(
      discardInvalidationReason(binding, {
        ...valid,
        diff: diff({ snapshot_id: 'snap-b' }),
      }),
    ).toMatch(/files changed since this review opened/i);
    expect(
      discardInvalidationReason(binding, {
        ...valid,
        diff: diff({ workspace_id: 'ws-b' }),
      }),
    ).toMatch(/no longer available/i);
  });

  it('invalidates on workspace change and truncated reviews', () => {
    const binding = createDiscardBinding(valid)!;
    expect(discardInvalidationReason(binding, { ...valid, workspaceId: 'ws-b' })).toMatch(
      /workspace changed/i,
    );
    expect(
      discardInvalidationReason(binding, { ...valid, diff: diff({ truncated: true }) }),
    ).toMatch(/too large/i);
  });

  it('never allows shipping or discard without a current complete review', () => {
    expect(isCurrentReview(valid)).toBe(true);
    expect(canShipReview(valid, 'feat/x')).toBe(true);
    expect(canShipReview(valid, '')).toBe(false);
    expect(canShipReview({ ...valid, diffLoading: true }, 'feat/x')).toBe(false);
    expect(canShipReview({ ...valid, diffError: 'offline' }, 'feat/x')).toBe(false);
    expect(canShipReview({ ...valid, diff: diff({ truncated: true }) }, 'feat/x')).toBe(false);
    expect(canShipReview({ ...valid, workspaceId: 'ws-b' }, 'feat/x')).toBe(false);
    expect(canShipReview(valid, 'feat/x', true)).toBe(false);

    expect(canStartDiscard(valid)).toBe(true);
    expect(canStartDiscard({ ...valid, diffLoading: true })).toBe(false);
    expect(canStartDiscard({ ...valid, diff: diff({ truncated: true }) })).toBe(false);
  });

  it('the component submits the binding snapshot, never the newer diff snapshot', () => {
    const card = source('components/canvas/DiffViewerCard.tsx');
    expect(card).toContain('const startedFor = binding.workspaceId;');
    expect(card).toContain('const snapshotId = binding.snapshotId;');
    expect(card).toContain('api.workspaces.revert(startedFor, { snapshot_id: snapshotId })');
    expect(card).toContain('discardInvalidationReason(binding, reviewState)');
    expect(card).toContain(
      'disabled={reverting || Boolean(discardInvalidation) || !discardBinding}',
    );
    expect(card).toContain(
      'if (recovery || !diffLoaded || !canShipReview(reviewState, branch, false))',
    );
    expect(card).toContain(
      'else if (!recovery || !canRetryShipRecovery(recovery) || !lastPayload)',
    );
    expect(card).toContain('diffError && !recovery');
    expect(card).toContain('Your shipping recovery is still saved.');
  });
});

describe('R3/R4 workspace reconciliation and active invariants', () => {
  it('keeps a closed B closed across refresh and opens only newly discovered D', () => {
    const closed = closeWorkspaceTab(['a', 'b', 'c'], 'b', 'b');
    const refreshed = reconcileOpenTabs({
      openIds: closed.openIds,
      knownIds: ['a', 'b', 'c'],
      activeId: closed.activeId,
      workspaceIds: ['a', 'b', 'c'],
      initial: false,
    });
    expect(refreshed.openIds).toEqual(['a', 'c']);

    const discovered = reconcileOpenTabs({
      openIds: refreshed.openIds,
      knownIds: refreshed.knownIds,
      activeId: refreshed.activeId,
      workspaceIds: ['a', 'b', 'c', 'd'],
      initial: false,
    });
    expect(discovered.openIds).toEqual(['a', 'c', 'd']);
    expect(discovered.activeId).toBe('c');
  });

  it('closing all tabs stays closed on refresh and removal never picks a closed repo', () => {
    expect(
      reconcileOpenTabs({
        openIds: [],
        knownIds: ['a', 'b'],
        activeId: null,
        workspaceIds: ['a', 'b'],
        initial: false,
      }),
    ).toEqual({ openIds: [], knownIds: ['a', 'b'], activeId: null });

    expect(removeWorkspaceTabs(['a'], 'a', ['a'])).toEqual({ openIds: [], activeId: null });
    expect(removeWorkspaceTabs([], null, ['b'])).toEqual({ openIds: [], activeId: null });
  });

  it('removing the active workspace picks another open tab; active stays inside openIds', () => {
    expect(removeWorkspaceTabs(['a', 'b'], 'b', ['b'])).toEqual({ openIds: ['a'], activeId: 'a' });
    expect(
      reconcileOpenTabs({
        openIds: ['a', 'b'],
        knownIds: ['a', 'b', 'c'],
        activeId: 'b',
        workspaceIds: ['a', 'c'],
        initial: false,
      }),
    ).toEqual({ openIds: ['a'], knownIds: ['a', 'c'], activeId: 'a' });
  });

  it('the store never falls back to a closed repository on removal and reads refs outside updaters', () => {
    const store = source('store/workspace-store.tsx');
    expect(store).toContain('knownWorkspaceIdsRef');
    expect(store).toContain('const nextActive = tabState.activeId;');
    expect(store).not.toContain('setActiveWorkspaceId((current) =>');
    expect(store).toContain('openWorkspaceIds.includes(workspace.id)');
  });
});

describe('R6 auth restoration', () => {
  it('only a genuine 401 becomes anonymous; offline and server errors stay errors', () => {
    expect(classifyAuthFailure(new ApiClientError(401, null, 'Unauthorized'))).toEqual({
      status: 'anonymous',
    });
    expect(
      classifyAuthFailure(new ApiClientError(0, null, 'Network request failed')),
    ).toMatchObject({
      status: 'error',
      message: expect.stringMatching(/Could not reach the server/),
    });
    expect(classifyAuthFailure(new ApiClientError(500, null, 'Server failed'))).toMatchObject({
      status: 'error',
      message: expect.stringMatching(/could not verify/i),
    });
    expect(classifyAuthFailure(new Error('timeout'))).toMatchObject({ status: 'error' });
  });

  it('verifies successful sessions and preserves errors on post-login checks', async () => {
    await expect(verifySession(async () => ({ domain: 'example.test' }))).resolves.toEqual({
      status: 'authenticated',
      domain: 'example.test',
    });
    await expect(
      verifySession(async () => {
        throw new ApiClientError(0, null, 'Network request failed');
      }),
    ).resolves.toMatchObject({ status: 'error' });

    const app = source('App.tsx');
    expect(app).toContain('verifySession(() => api.auth.me())');
    expect(app).toContain("if (auth.status === 'error')");
    expect(app).toContain('Retry');
    expect(app).not.toContain("catch {\n      setAuth({ status: 'anonymous' });");
  });
});

describe('R7/R8/R9 shell state, unknown capability and changed counts', () => {
  it('keeps unknown fail-closed and distinct from disabled', () => {
    const unknown = shellState(null, 'build', 'workspace_jail');
    expect(unknown).toMatchObject({
      capability: 'unknown',
      available: false,
      reason: 'unknown',
      label: 'Commands unavailable',
    });
    expect(unknown.hint).toBe('commands (unavailable)');

    const disabled = shellState({ run_command_enabled: false }, 'build', 'workspace_jail');
    expect(disabled).toMatchObject({ label: 'Commands off', reason: 'deployment' });
    expect(disabled.hint).toBe('commands (off)');
  });

  it('reflects mode and read-only permission immediately', () => {
    const enabled = { run_command_enabled: true };
    expect(shellState(enabled, 'build', 'workspace_jail')).toMatchObject({
      available: true,
      label: 'Commands on',
    });
    expect(shellState(enabled, 'plan', 'workspace_jail')).toMatchObject({
      available: false,
      label: 'Commands off in Plan',
      hint: 'commands (blocked in Plan)',
    });
    expect(shellState(enabled, 'ask', 'workspace_jail')).toMatchObject({
      available: false,
      label: 'Commands off in Ask',
      hint: 'commands (blocked in Ask)',
    });
    expect(shellState(enabled, 'build', 'read_only')).toMatchObject({
      available: false,
      label: 'Commands read-only',
      hint: 'commands (read-only)',
    });
  });

  it('blocks ! submissions honestly in every unavailable state', () => {
    expect(
      shellSubmissionError('hello', shellStateFromCapability('unknown', 'build', 'workspace_jail')),
    ).toBeNull();
    expect(
      shellSubmissionError('!ls', shellStateFromCapability('disabled', 'build', 'workspace_jail')),
    ).toMatch(/turned off for this server/);
    expect(
      shellSubmissionError('!ls', shellStateFromCapability('unknown', 'build', 'workspace_jail')),
    ).toMatch(/could not check whether commands are allowed/i);
    expect(
      shellSubmissionError('!ls', shellStateFromCapability('enabled', 'plan', 'workspace_jail')),
    ).toMatch(/blocked in this mode/);
    expect(
      shellSubmissionError('!ls', shellStateFromCapability('enabled', 'build', 'read_only')),
    ).toMatch(/read-only mode/);
    expect(
      shellSubmissionError('!ls', shellStateFromCapability('enabled', 'build', 'workspace_jail')),
    ).toBeNull();
  });

  it('syncs the live composer mode/permission to StatusBar and TopWorkspaceBar', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain('setLiveMode(mode)');
    expect(workspace).toContain('setLivePermissionMode(permissionMode)');
    expect(workspace).toContain('shellState(system, mode, permissionMode)');

    const status = source('components/layout/StatusBar.tsx');
    expect(status).toContain('liveMode ?? activeSession?.mode ?? null');
    expect(status).toContain('livePermissionMode ?? activeSession?.permission_mode ?? null');
    expect(status).toContain('diffReady');
    expect(status).toContain("'loading changes…'");

    const top = source('components/layout/TopWorkspaceBar.tsx');
    expect(top).toContain('const shell = effectiveShell.available ? null : effectiveShell;');
    expect(top).toContain('const throughputActive = streaming && tokensPerSecond > 0;');
    expect(source('pages/WorkspacePage.tsx')).toContain(
      '<TopWorkspaceBar tokensPerSecond={tokensPerSecond} streaming={streaming} />',
    );
  });
});

describe('R5/R10 false-empty states and health races', () => {
  it('uses latest-request tokens so older health/list responses never win', () => {
    const tracker = new LatestRequest();
    const first = tracker.start();
    const second = tracker.start();
    expect(tracker.isCurrent(first)).toBe(false);
    expect(tracker.isCurrent(second)).toBe(true);
    tracker.invalidate();
    expect(tracker.isCurrent(second)).toBe(false);

    const store = source('store/workspace-store.tsx');
    expect(store).toContain('healthRequestRef.current.isCurrent(token)');
    expect(store).toContain('listRequestRef.current.start()');
    expect(store).toContain("window.addEventListener('offline', onOffline)");
  });

  it('tracks loaded flags so unavailable data is never rendered as empty success', () => {
    const inspector = source('store/inspector-store.tsx');
    expect(inspector).toContain('diffLoaded');
    expect(inspector).toContain('filesLoaded');
    expect(inspector).toContain('telemetryLoaded');
    expect(inspector).toContain('planLoaded');

    const drawer = source('components/drawers/VpsFilesDrawer.tsx');
    expect(drawer).toContain('Workspace files unavailable.');
    expect(drawer).toContain('Changed files unavailable.');
    expect(drawer).toContain('Attachments unavailable.');
    expect(drawer).toContain('PLAN.md unavailable.');
    expect(drawer).toContain('diff.files_changed === 0');
    expect(drawer).toContain('changedFiles = diffLoaded && diff ? diff.files : []');

    const context = source('components/drawers/ContextDrawer.tsx');
    expect(context).toContain('Usage data unavailable.');
    expect(context).toContain('!telemetryLoaded');
  });
});

describe('R14/R15/R16 provider refresh, preview actions and realistic filenames', () => {
  it('guards overlapping model refreshes and distinguishes provider actions', () => {
    const settings = source('components/settings/SettingsDialog.tsx');
    expect(settings).toContain('modelsRefreshing');
    expect(settings).toContain('modelInFlightRef.current.has(providerId)');
    expect(settings).toContain('settingsModelsLoadedRef');
    expect(settings).toContain('await Promise.allSettled(');
    expect(settings).toContain("providerActionKind === 'default'");
    expect(settings).toContain("providerActionKind === 'remove'");
    expect(settings).toContain('Showing saved models for');
    expect(settings).toContain('modelsRefreshing ||');
  });

  it('gates copy and mention insertion on a current successful preview and stale copy results', () => {
    const drawer = source('components/drawers/VpsFilesDrawer.tsx');
    expect(drawer).toContain('const previewReady = Boolean(');
    expect(drawer).toContain(
      'const canInsertMention = Boolean(previewReady && selectedPath && activeSession);',
    );
    expect(drawer).toContain('disabled={!previewReady}');
    expect(drawer).toContain('disabled={!canInsertMention}');
    expect(drawer).toContain('if (previewSeqRef.current !== sequence) return;');
    expect(drawer).toContain(
      'if (previewSeqRef.current !== sequence || workspaceIdRef.current !== workspaceId) return;',
    );
  });

  it('supports Unicode, spaces, nested paths and common prefixes in mentions', () => {
    const unicode = 'src/日本語ファイル.ts';
    const spaced = 'docs/My Design Notes.md';
    expect(findFileMention(`check @${unicode}`, `check @${unicode}`.length)).toEqual({
      start: 6,
      end: 6 + unicode.length + 1,
      query: unicode,
    });
    expect(findFileMention(`@${spaced}`, spaced.length + 1)).toEqual({
      start: 0,
      end: spaced.length + 1,
      query: spaced,
    });
    expect(findFileMention('mail@example.com', 16)).toBeNull();

    expect(
      filterFileMentions([unicode, spaced, 'src/app.ts', 'src/app.test.ts'], 'src/app'),
    ).toEqual(['src/app.ts', 'src/app.test.ts']);
    const token = findFileMention('@My', 3)!;
    expect(insertFileMention('@My', token, spaced)).toMatchObject({
      value: `@${spaced} `,
      caret: spaced.length + 2,
      completed: { start: 0, end: spaced.length + 2, text: `@${spaced} ` },
    });
  });
});

describe('R12/R13/R17/R19/R21/R22/R23/R24/R25 component contracts', () => {
  it('registers Settings/drawer Escape handlers on the overlay stack and restores visible focus', () => {
    const settings = source('components/settings/SettingsDialog.tsx');
    expect(settings).toMatch(/useEscapeKey\(\s*settingsOpen/);
    expect(settings).toContain('if (confirmRemoveProviderId)');
    expect(settings).toContain('getTabbableElements(panelRef.current)');
    expect(settings).toContain('pendingRestoreRef');
    expect(settings).toContain('mobile-sidebar-trigger');
    expect(settings).toContain('isVisibleElement(settingsTrigger)');
    expect(settings).toContain("setSectionQuery('')");

    const drawer = source('components/drawers/SlideOverDrawer.tsx');
    expect(drawer).toMatch(/useEscapeKey\(\s*open/);
    const sidebar = source('components/layout/LeftSidebar.tsx');
    expect(sidebar).toContain('searchFocusRequestedRef');
    expect(sidebar).toContain("element.id !== 'mobile-sidebar'");
    expect(sidebar).toContain('getTabbableElements(aside)');
  });

  it('makes the diff review width-responsive with container queries and safe branch wrapping', () => {
    const diff = source('components/canvas/DiffViewerCard.tsx');
    expect(diff).toContain('@container/diff');
    expect(diff).toContain('@md/diff:grid-cols-3');
    expect(diff).toContain('@sm/diff:flex-row');
    expect(diff).toContain('on&nbsp;');
    expect(diff).toContain('break-all">{diff.branch}');
  });

  it('keeps composer boundary quiet, native textarea semantics and accessible hints', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('border-input-border focus-within:border-focusring');
    expect(composer).not.toContain('role="combobox"');
    expect(composer).toContain('aria-autocomplete="list"');
    expect(composer).toContain('aria-activedescendant');
    expect(composer).toContain('aria-describedby={value.length === 0 ? hintId : undefined}');
    expect(composer).toContain('shellSubmissionError');
  });

  it('finishes login mobile reachability, error hover and long hostname handling', () => {
    const login = source('pages/LoginPage.tsx');
    expect(login).toContain('max-sm:gap-3 max-sm:p-3');
    expect(login).toContain('max-sm:min-h-0 max-sm:p-4');
    expect(login).toContain('text-base sm:text-ui');
    expect(login).toContain('hover:border-crimson-text hover:bg-surface hover:text-crimson-text');
    expect(login).toContain('break-all font-mono text-code text-ink-secondary');
  });

  it('groups Settings sections, shows search fallback and keeps all eight sections', () => {
    const settings = source('components/settings/SettingsDialog.tsx');
    expect(settings).toContain('showSearchFallback');
    expect(settings).toContain('divide-y divide-line rounded-lg border border-line bg-card');
    expect(settings).toContain('Settings search');
    for (const label of [
      'Preferences',
      'Appearance',
      'Shortcuts',
      'Providers',
      'Models',
      'Projects',
      'Server & Security',
      'About',
    ]) {
      expect(settings).toContain(label);
    }
  });

  it('enlarges small icon targets and keeps modal bodies reachable', () => {
    const attachment = source('components/composer/AttachmentBar.tsx');
    expect(attachment).toContain('h-7 w-7');
    expect(attachment).toContain('sm:h-6 sm:w-6');
    const subheader = source('components/layout/WorkspaceSubHeader.tsx');
    expect(subheader).toContain('h-6 w-6');
    const sidebar = source('components/layout/LeftSidebar.tsx');
    expect(sidebar).toContain('inline-flex h-6 w-6');
    const drawer = source('components/drawers/VpsFilesDrawer.tsx');
    expect(drawer).toContain('min-h-6');

    const modal = source('components/modals/ModelProviderModal.tsx');
    expect(modal).toContain('min-h-0 flex-1 overflow-y-auto overscroll-contain');
    expect(modal).toContain('title={model.id}');
    expect(modal).toContain('title={model.label}');
    expect(modal).toContain('max-h-[90dvh]');
    expect(modal).toContain('wasOpenRef');
    expect(source('components/modals/CloneRepoModal.tsx')).toContain('cloneModalTrigger?.focus()');
  });

  it('documents the real /api/v1/system and /api/v1/health endpoints', () => {
    const architecture = fs.readFileSync(path.join(repoRoot, 'ARCHITECTURE.md'), 'utf8');
    const verification = fs.readFileSync(path.join(repoRoot, 'VERIFICATION.md'), 'utf8');
    expect(architecture).not.toContain('/system/info');
    expect(architecture).toContain('GET /api/v1/system');
    expect(architecture).toContain('GET /api/v1/health');
    expect(verification).not.toContain('/system/info');
    expect(verification).toContain('GET /api/v1/system');
  });
});
