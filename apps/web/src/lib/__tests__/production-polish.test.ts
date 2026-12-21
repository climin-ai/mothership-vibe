import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { collectPaginated } from '../api';
import { shellAvailableForSession, shellCapability, shellPolicyLabel } from '../capabilities';
import { pickUsableFocusTarget } from '../focus';
import {
  closeWorkspaceTab,
  openWorkspaceTab,
  reconcileOpenTabs,
  removeWorkspaceTabs,
} from '../workspace-tabs';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('workspace tab transitions', () => {
  it('initial load opens every workspace and selects the first tab', () => {
    expect(
      reconcileOpenTabs({
        openIds: [],
        knownIds: [],
        activeId: null,
        workspaceIds: ['a', 'b', 'c'],
        initial: true,
      }),
    ).toEqual({ openIds: ['a', 'b', 'c'], knownIds: ['a', 'b', 'c'], activeId: 'a' });
  });

  it('a closed known repository stays closed across ordinary refreshes', () => {
    const afterClose = closeWorkspaceTab(['a', 'b', 'c'], 'b', 'b');
    const refreshed = reconcileOpenTabs({
      openIds: afterClose.openIds,
      knownIds: ['a', 'b', 'c'],
      activeId: afterClose.activeId,
      workspaceIds: ['a', 'b', 'c'],
      initial: false,
    });
    expect(refreshed.openIds).toEqual(['a', 'c']);
    expect(refreshed.activeId).toBe('c');
  });

  it('closing all tabs stays closed on refresh', () => {
    expect(
      reconcileOpenTabs({
        openIds: [],
        knownIds: ['a', 'b'],
        activeId: null,
        workspaceIds: ['a', 'b'],
        initial: false,
      }),
    ).toEqual({ openIds: [], knownIds: ['a', 'b'], activeId: null });
  });

  it('discovers a genuinely new repository while preserving closed tabs', () => {
    expect(
      reconcileOpenTabs({
        openIds: ['a', 'c'],
        knownIds: ['a', 'b', 'c'],
        activeId: 'a',
        workspaceIds: ['a', 'b', 'c', 'd'],
        initial: false,
      }),
    ).toEqual({ openIds: ['a', 'c', 'd'], knownIds: ['a', 'b', 'c', 'd'], activeId: 'a' });
  });

  it('reopening a closed repository adds it once', () => {
    expect(openWorkspaceTab(['a', 'c'], 'b')).toEqual(['a', 'c', 'b']);
    expect(openWorkspaceTab(['a', 'c', 'b'], 'b')).toEqual(['a', 'c', 'b']);
  });

  it('removing the active repository picks another open tab, never a closed one', () => {
    expect(removeWorkspaceTabs(['a', 'b'], 'b', ['b'])).toEqual({
      openIds: ['a'],
      activeId: 'a',
    });
    expect(removeWorkspaceTabs(['a'], 'a', ['a'])).toEqual({ openIds: [], activeId: null });
    expect(removeWorkspaceTabs(['a', 'b'], 'b', ['a'])).toEqual({
      openIds: ['b'],
      activeId: 'b',
    });
  });
});

describe('cursor-paginated API collection', () => {
  it('follows next_cursor until has_more is false', async () => {
    const pages = [
      { items: [{ id: 1 }, { id: 2 }], next_cursor: 'c2', has_more: true },
      { items: [{ id: 3 }, { id: 4 }], next_cursor: 'c3', has_more: true },
      { items: [{ id: 5 }], next_cursor: null, has_more: false },
    ];
    const cursors: Array<string | undefined> = [];
    const result = await collectPaginated(async (cursor) => {
      cursors.push(cursor);
      return pages[cursors.length - 1]!;
    });

    expect(cursors).toEqual([undefined, 'c2', 'c3']);
    expect(result.map((entry) => entry.id)).toEqual([1, 2, 3, 4, 5]);
  });

  it('stops on an empty page even if the server reports more', async () => {
    let calls = 0;
    const result = await collectPaginated(async () => {
      calls += 1;
      return { items: [], next_cursor: 'c2', has_more: true };
    });
    expect(result).toEqual([]);
    expect(calls).toBe(1);
  });

  it('stops when has_more is true but next_cursor is missing', async () => {
    let calls = 0;
    const result = await collectPaginated(async () => {
      calls += 1;
      return { items: [{ id: 1 }], next_cursor: null, has_more: true };
    });
    expect(result).toEqual([{ id: 1 }]);
    expect(calls).toBe(1);
  });
});

describe('shell capability truth table', () => {
  it('reports unknown instead of assuming enabled', () => {
    expect(shellCapability(null)).toBe('unknown');
    expect(shellCapability(undefined)).toBe('unknown');
    expect(shellCapability({})).toBe('unknown');
    expect(shellPolicyLabel(null)).toBe('Commands unavailable');
  });

  it('respects deployment policy, mode and read-only permission', () => {
    const enabled = { run_command_enabled: true };
    const disabled = { run_command_enabled: false };

    expect(shellAvailableForSession(enabled, 'build', 'folder_jail')).toBe(true);
    expect(shellAvailableForSession(enabled, 'plan', 'folder_jail')).toBe(false);
    expect(shellAvailableForSession(enabled, 'ask', 'folder_jail')).toBe(false);
    expect(shellAvailableForSession(enabled, 'build', 'read_only')).toBe(false);
    expect(shellAvailableForSession(disabled, 'build', 'folder_jail')).toBe(false);
    expect(shellAvailableForSession(null, 'build', 'folder_jail')).toBe(false);
  });
});

describe('workspace and health correctness contracts', () => {
  it('uses the health endpoint and keeps closed tabs recoverable', () => {
    const store = source('store/workspace-store.tsx');
    expect(store).toContain('api.system.health()');
    expect(store).toContain('openWorkspaceIds');
    expect(store).toContain('reconcileOpenTabs');
    expect(store).toContain('closeWorkspaceTab');
    expect(store).toContain('refreshHealth');
    expect(store).toContain("result.status === 'ok'");

    // SessionTabs was removed in the minimal shell cleanup.
    expect(fs.existsSync(path.join(srcRoot, 'components/layout/SessionTabs.tsx'))).toBe(false);

    const details = source('components/canvas/WorkspaceDetails.tsx');
    expect(details).toContain('No folder open');
    expect(details).toContain('Open a folder to start working with the agent.');
    expect(details).toContain('Add an AI provider in Settings to start a session.');
  });

  it('wires Ctrl+F focusSearch into the command palette instead of an inline rail search', () => {
    const rail = source('components/layout/RailPanel.tsx');
    expect(rail).not.toContain('vibe:focus-session-search');
    expect(rail).not.toContain('aria-label="Search sessions"');
    expect(rail).toContain("onClick={() => openPalette('all')}");

    const shortcuts = source('lib/shortcuts.ts');
    expect(shortcuts).toContain("id: 'focusSearch'");
    const page = source('pages/WorkspacePage.tsx');
    expect(page).toContain("case 'focusSearch':");
    const focusBlock = page.slice(
      page.indexOf("case 'focusSearch':"),
      page.indexOf('break;', page.indexOf("case 'focusSearch':")),
    );
    expect(focusBlock).toContain("openPalette('all')");
  });

  it('scopes history failures, queued prompts and quick starts to the active context', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain('historyReload');
    expect(workspace).toContain('Could not load conversation history.');
    expect(workspace).toContain('queuedPromptSessionId !== (activeSession?.id ?? null)');
    expect(workspace).toContain('shellState(system, mode, permissionMode)');
    expect(workspace).toContain('shellAvailable={shell.available}');

    const store = source('store/session-store.tsx');
    expect(store).toContain('queuedPromptSessionId');
    expect(store).toContain('activeSessionIdRef.current');

    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain('Review the tests');
    expect(feed).toContain('shellAvailable = true');
  });

  it('removes the StatusStrip and keeps health/shell states in their remaining surfaces', () => {
    expect(fs.existsSync(path.join(srcRoot, 'components/layout/StatusStrip.tsx'))).toBe(false);
    const page = source('pages/WorkspacePage.tsx');
    expect(page).not.toContain('<StatusStrip');
    expect(page).not.toContain('<SessionTabs');
    // Shell capability still drives the composer's honest submission errors.
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('shellStateFromCapability');
    expect(composer).toContain('shellSubmissionError');
  });
});

describe('inspector and diff integrity contracts', () => {
  it('ignores stale responses and resets data on workspace/session changes', () => {
    const store = source('store/inspector-store.tsx');
    expect(store).toContain('diffSeqRef');
    expect(store).toContain('planSeqRef');
    expect(store).toContain('filesSeqRef');
    expect(store).toContain('telemetrySeqRef');
    expect(store).toContain('currentWorkspaceIdRef.current !== scopedWorkspaceId');
    expect(store).toContain('currentSessionIdRef.current !== scopedSessionId');
    expect(store).toContain('setDiff(null)');
    expect(store).toContain('diffError');
  });

  it('renders loading, error, unavailable, clean and truncated diff states', () => {
    const diff = source('components/canvas/DiffViewerCard.tsx');
    expect(diff).toContain('Loading changes…');
    expect(diff).toContain('Could not load changes.');
    expect(diff).toContain('Changes unavailable.');
    expect(diff).toContain('if (diffLoaded && filesChanged === 0)');
    expect(diff).toContain('This diff is too large to preview. Review it in the terminal or editor.');
    expect(diff.indexOf('Changes unavailable.')).toBeLessThan(
      diff.indexOf('if (diffLoaded && filesChanged === 0)'),
    );
    expect(diff).toContain('onClick={() => void refreshDiff()}');
  });

  it('shows telemetry, file and plan errors with retry instead of pretending empty', () => {
    const context = source('components/inspector/ContextPanel.tsx');
    expect(context).toContain('telemetryError');
    expect(context).toContain('refreshTelemetry()');

    const files = source('components/inspector/FilesPanel.tsx');
    expect(files).toContain('filesError');
    expect(files).toContain('planError');
    expect(files).toContain('Copy failed');
  });

  it('surfaces clipboard failures in Markdown code blocks', () => {
    // C2 cleanup: the copy control lives in the beUI CodeBlock now; it flips
    // to "Copy failed" (tooltip, aria-label and a polite live region) when
    // the clipboard write does not land.
    const codeBlock = source('components/agents/code-block.tsx');
    expect(codeBlock).toContain('copyFailed');
    expect(codeBlock).toContain('copyFailed: "Copy failed"');
    expect(codeBlock).toContain('aria-live="polite"');
  });
});

describe('settings correctness contracts', () => {
  it('filters the mobile section picker and hides nested confirm from Escape', () => {
    const settings = [
      source('components/settings/SettingsDialog.tsx'),
      source('components/settings/CommandsSection.tsx'),
    ].join('\n');
    const mobile = settings.slice(
      settings.indexOf('aria-label="Settings section"'),
      settings.indexOf('</SelectContent>', settings.indexOf('aria-label="Settings section"')),
    );
    expect(mobile).toContain('filteredSections.map');
    expect(mobile).not.toContain('SECTIONS.map');
    expect(settings).toContain('if (removeOpen) return false;');
    expect(settings).toContain('connectOpen');
    expect(settings).toContain('clearSensitiveDrafts');
    expect(settings).toContain("setConnectApiKey('')");
    expect(settings).not.toContain('setProjectPats');
    expect(settings).toContain('providerActionId');
    expect(settings).toContain('providerActionKind');
    expect(settings).toContain('modelActionId');
    expect(settings).not.toContain('D2.1');
  });

  it('shows checking/unknown server states instead of claiming healthy', () => {
    const settings = source('components/settings/CommandsSection.tsx');
    expect(settings).toContain("healthLoading ? 'checking…' : healthy ? 'healthy' : 'unavailable'");
    expect(settings).toContain('shellPolicyLabel(system)');
  });

  it('renders deployment shell policy helper copy without unconditional refusal or availability claims', () => {
    const settings = source('components/settings/CommandsSection.tsx');
    const tour = source('components/modals/WelcomeTourDialog.tsx');
    expect(settings).toContain('shellPolicyHelper(system)');
    expect(settings).not.toContain('refused before process spawn in production');
    expect(settings).not.toContain('always available');
    expect(settings).not.toContain('unrestricted shell');
    expect(tour).not.toContain('always available');
    expect(tour).not.toContain('unrestricted shell');
    expect(tour).not.toContain('host-level execution');
  });
});

describe('focus target selection for overlay restoration', () => {
  it('picks the first usable candidate and skips hidden, removed, disabled or inert targets', () => {
    const candidates = [
      { id: 'hidden', usable: false },
      { id: 'removed', usable: false },
      { id: 'disabled', usable: false },
      { id: 'inert', usable: false },
      { id: 'settings-trigger', usable: true },
      { id: 'fallback', usable: true },
    ];
    expect(pickUsableFocusTarget(candidates, (candidate) => candidate.usable)?.id).toBe(
      'settings-trigger',
    );
  });

  it('returns null rather than accepting body when no usable target exists', () => {
    expect(
      pickUsableFocusTarget([{ id: 'body', usable: false }], (candidate) => candidate.usable),
    ).toBeNull();
  });
});

describe('composer and attachment correctness contracts', () => {
  it('guards IME composition and exposes accessible active-option semantics', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('event.nativeEvent.isComposing');
    expect(composer).toContain('event.keyCode === 229');
    expect(composer).toContain('aria-activedescendant');
    expect(composer).toContain('aria-autocomplete="list"');
    expect(composer).not.toContain('role="combobox"');
    expect(composer).toContain('optionRefs');
    expect(composer).toContain("scrollIntoView?.({ block: 'nearest' })");
    expect(composer).toContain('shellStateFromCapability');
    // Composer rests on the subtle hairline like the reference composers; the
    // keyboard ring, not a bright border, marks focus.
    expect(composer).toContain('border-border focus-within:border-ring');
    expect(composer).not.toContain('border-border-strong focus-within:border-ring');
    expect(composer).toContain('shellSubmissionError');
  });

  it('announces failures honestly and keeps long errors readable', () => {
    const bar = source('components/composer/AttachmentBar.tsx');
    expect(bar).toContain('failedCount');
    expect(bar).toContain('failed to upload');
    expect(bar).toContain('break-words');
    expect(bar).not.toContain("busy ? 'Attachment upload in progress' : 'Attachments ready'");
  });

  it('keeps a focus fallback for engines without :has()', () => {
    const css = source('index.css');
    expect(css).toContain('@supports not selector(:has(*))');
    expect(css).toContain('.composer-surface:focus-within');
  });
});

describe('shared primitive polish contracts', () => {
  it('uses approved card radius, hairline and compact spacing', () => {
    const card = source('components/ui/card.tsx');
    expect(card).not.toContain('rounded-4xl');
    expect(card).not.toContain('shadow-md');
    expect(card).toContain('rounded-lg border border-border bg-card');
    expect(card).toContain('[--card-spacing:--spacing(4)]');
  });

  it('uses approved popover radius, shadow and single hairline', () => {
    const dropdown = source('components/ui/dropdown-menu.tsx');
    expect(dropdown).not.toContain('rounded-3xl');
    expect(dropdown).not.toContain('rounded-2xl');
    expect(dropdown).not.toContain('ring-1 ring-border');
    expect(dropdown).toContain('rounded-lg border border-border bg-popover');
    expect(dropdown).toContain('shadow-popover');
    expect(dropdown).toContain('closeOnSelect = true');

    const badge = source('components/ui/badge.tsx');
    expect(badge).toContain('rounded-full');

    const dialog = source('components/ui/dialog.tsx');
    expect(dialog).not.toContain('ring-1 ring-border');
    expect(dialog).not.toContain('shadow-xl');
    expect(dialog).toContain('rounded-xl border border-border bg-popover');
    expect(dialog).toContain('shadow-dialog shadow-highlight');

    const toast = source('components/ui/toast.tsx');
    expect(toast).toContain('rounded-lg');
    expect(toast).toContain('shadow-popover');
  });

  it('aligns alert, button, input and textarea states to approved tokens', () => {
    const alert = source('components/ui/alert.tsx');
    expect(alert).toContain('rounded-lg border');
    expect(alert).toContain('border-error-border bg-error-bg text-error-text');

    const button = source('components/ui/button.tsx');
    expect(button).toContain('disabled:bg-muted disabled:text-muted-foreground');
    expect(button).not.toContain('disabled:opacity-50');

    const input = source('components/ui/input.tsx');
    expect(input).toContain('disabled:bg-sidebar disabled:text-muted-foreground');
    expect(input).toContain('hover:border-foreground');

    const textarea = source('components/ui/textarea.tsx');
    expect(textarea).toContain('disabled:bg-sidebar disabled:text-muted-foreground');
    expect(textarea).toContain('hover:border-foreground');
  });
});
