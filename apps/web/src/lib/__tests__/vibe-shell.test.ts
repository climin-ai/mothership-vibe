import fs from 'node:fs';
import path from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import type { WorkspaceDto } from '@mothership/shared';
import { describe, expect, it } from 'vitest';
import { VibeGlyph, VibeWaveform } from '@/components/brand/VibeGlyph';
import { Heatmap } from '@/components/widgets/Heatmap';
import { RingMeter } from '@/components/widgets/RingMeter';
import { Sparkline } from '@/components/widgets/Sparkline';
import {
  buildCommands,
  buildWorkspaceItems,
  filterCommands,
  groupCommands,
  matchesQuery,
  type CommandActions,
} from '../commands';
import { estimateLiveTokensPerSecond } from '../agent-activity';
import { matchShortcut, shortcutKeys, SHORTCUTS } from '../shortcuts';
import {
  buildHourlyHeatmap,
  clampPercent,
  formatCompactTokens,
  heatLevel,
  sparklinePoints,
} from '../widget-data';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

function key(overrides: Partial<Parameters<typeof matchShortcut>[0]>) {
  return { key: '', ctrlKey: true, metaKey: false, shiftKey: false, altKey: false, ...overrides };
}

function workspace(overrides: Partial<WorkspaceDto> = {}): WorkspaceDto {
  return {
    id: 'ws-1',
    name: 'my-app',
    slug: 'my-app',
    local_path: '/home/zvirox/Projects/my-app',
    default_branch: 'main',
    remote_url: null,
    is_git_repo: true,
    has_pat: false,
    default_permission_mode: 'folder_jail',
    has_plan_md: true,
    plan_completed_count: 0,
    plan_remaining_count: 0,
    plan_total_count: 0,
    preview_enabled: false,
    created_at: '2026-12-18T00:00:00.000Z',
    updated_at: '2026-12-18T00:00:00.000Z',
    ...overrides,
  };
}

const noopActions: CommandActions = {
  goToCockpit: () => undefined,
  newSession: () => undefined,
  newChat: () => undefined,
  openFolder: () => undefined,
  toggleRail: () => undefined,
  toggleInspector: () => undefined,
  switchTheme: () => undefined,
  runNext: () => undefined,
  launchForce: () => undefined,
  compact: () => undefined,
  exportMarkdown: () => undefined,
  openSettings: () => undefined,
};

describe('Vibe Shell keyboard map (DESIGN.md §6.7)', () => {
  it('defines every shortcut with display keys', () => {
    expect(SHORTCUTS.map((shortcut) => shortcut.id)).toEqual([
      'commandPalette',
      'quickOpen',
      'toggleRail',
      'toggleInspector',
      'newSession',
      'newChat',
      'switchWorkspace',
      'focusSearch',
      'openSettings',
    ]);
    expect(shortcutKeys('commandPalette')).toBe('Ctrl K');
    expect(shortcutKeys('toggleInspector')).toBe('Ctrl Shift I');
    expect(shortcutKeys('switchWorkspace')).toBe('Ctrl 1…9');
    expect(shortcutKeys('openSettings')).toBe('Ctrl ,');
  });

  it('matches Ctrl/Cmd shortcuts and rejects Alt or unmodified keys', () => {
    expect(matchShortcut(key({ key: 'k' }))).toEqual({ id: 'commandPalette' });
    expect(matchShortcut(key({ key: 'K', metaKey: true, ctrlKey: false }))).toEqual({
      id: 'commandPalette',
    });
    expect(matchShortcut(key({ key: 'p' }))).toEqual({ id: 'quickOpen' });
    expect(matchShortcut(key({ key: 'b' }))).toEqual({ id: 'toggleRail' });
    expect(matchShortcut(key({ key: 'I', shiftKey: true }))).toEqual({ id: 'toggleInspector' });
    expect(matchShortcut(key({ key: 'i' }))).toBeNull();
    expect(matchShortcut(key({ key: 'n' }))).toEqual({ id: 'newSession' });
    expect(matchShortcut(key({ key: 'N', shiftKey: true }))).toEqual({ id: 'newChat' });
    // The tab strip is gone, so Ctrl+W is no longer a shortcut.
    expect(matchShortcut(key({ key: 'w' }))).toBeNull();
    expect(matchShortcut(key({ key: 'f' }))).toEqual({ id: 'focusSearch' });
    expect(matchShortcut(key({ key: ',' }))).toEqual({ id: 'openSettings' });
    expect(matchShortcut(key({ key: '3' }))).toEqual({ id: 'switchWorkspace', digit: 3 });
    expect(matchShortcut(key({ key: '0' }))).toBeNull();
    expect(matchShortcut(key({ key: 'k', altKey: true }))).toBeNull();
    expect(matchShortcut(key({ key: 'k', ctrlKey: false }))).toBeNull();
    expect(matchShortcut(key({ key: 'b', shiftKey: true }))).toBeNull();
  });
});

describe('Vibe Shell commands (DESIGN.md §5.3)', () => {
  it('builds the documented command list with disabled reasons', () => {
    const commands = buildCommands({
      actions: noopActions,
      activeWorkspace: workspace(),
      hasProvider: true,
      hasActiveSession: true,
      hasNextSlice: true,
      planLoaded: true,
      isGitRepo: true,
    });
    expect(commands.map((item) => item.label)).toEqual([
      'Go to Cockpit',
      'New session',
      'New chat',
      'Open folder',
      'Toggle sidebar',
      'Toggle inspector',
      'Switch theme',
      'Run /next',
      'Launch Force',
      'Compact session',
      'Export .md',
      'Open settings',
    ]);
    expect(commands.every((item) => !item.disabled)).toBe(true);
    expect(commands.find((item) => item.id === 'toggle-inspector')?.shortcut).toBe('Ctrl Shift I');
    expect(commands.find((item) => item.id === 'open-settings')?.shortcut).toBe('Ctrl ,');
  });

  it('explains disabled preconditions instead of hiding commands', () => {
    const commands = buildCommands({
      actions: noopActions,
      activeWorkspace: workspace({ is_git_repo: false }),
      hasProvider: false,
      hasActiveSession: false,
      hasNextSlice: false,
      planLoaded: true,
      isGitRepo: false,
    });
    const byId = (id: string) => commands.find((item) => item.id === id)!;
    expect(byId('new-session').disabled).toBe(true);
    expect(byId('new-session').description).toBe('Connect a provider first');
    expect(byId('new-chat').description).toBe('Connect a provider first');
    expect(byId('run-next').description).toBe('No PLAN.md task to run');
    expect(byId('launch-force').description).toBe('Force mode needs a git repository');
    expect(byId('compact-session').description).toBe('No active session');
    expect(byId('export-md').description).toBe('No active session');
    // Commands with no precondition stay enabled.
    expect(byId('open-folder').disabled).toBeUndefined();
    expect(byId('toggle-sidebar').disabled).toBeUndefined();
  });

  it('filters and groups palette items', () => {
    const commands = buildCommands({
      actions: noopActions,
      activeWorkspace: workspace(),
      hasProvider: true,
      hasActiveSession: true,
      hasNextSlice: true,
      planLoaded: true,
      isGitRepo: true,
    });
    expect(filterCommands(commands, 'open').map((item) => item.id)).toEqual([
      'open-folder',
      'open-settings',
    ]);
    expect(filterCommands(commands, '  ')).toHaveLength(commands.length);
    expect(matchesQuery('SETTINGS', 'Open settings')).toBe(true);
    expect(matchesQuery('x', undefined, 'nothing')).toBe(false);

    const items = [...commands, ...buildWorkspaceItems([workspace()], () => undefined)];
    const grouped = groupCommands(items);
    expect(grouped.map((section) => section.group)).toEqual(['Commands', 'Workspaces']);
    expect(grouped[1]?.items[0]?.label).toBe('my-app');
  });
});

describe('Vibe Shell data widgets (DESIGN.md §5.14)', () => {
  const now = new Date('2026-12-19T12:00:00.000Z');

  it('buckets runs into a 7×24 UTC token heatmap', () => {
    const model = buildHourlyHeatmap(
      [
        { created_at: '2026-12-19T14:00:00.000Z', input_tokens: 4000, output_tokens: 1000 },
        { created_at: '2026-12-19T14:30:00.000Z', input_tokens: 7000, output_tokens: 400 },
        { created_at: '2026-12-13T01:00:00.000Z', input_tokens: 1000 }, // 6 days ago, row 0
        { created_at: '2026-12-12T23:00:00.000Z', input_tokens: 9999 }, // older than 7 days
        { created_at: '2026-12-20T00:00:00.000Z', input_tokens: 9999 }, // future
      ],
      now,
    );

    expect(model.cells).toHaveLength(168);
    expect(model.hasActivity).toBe(true);
    expect(model.total).toBe(12_400 + 1_000);
    expect(model.max).toBe(12_400);
    // Today is row 6 (bottom), 14:00 UTC.
    const today14 = model.cells[6 * 24 + 14]!;
    expect(today14.tokens).toBe(12_400);
    expect(today14.level).toBe(4);
    expect(today14.label).toBe('Sat 14:00 · 12.4k tokens');
    // Six days ago is row 0 (top).
    expect(model.cells[1]!.tokens).toBe(1_000);
    expect(model.rowDays).toHaveLength(7);
    expect(model.rowDays[6]).toBe('Sat');
  });

  it('reports an empty heatmap with no activity', () => {
    const model = buildHourlyHeatmap([], now);
    expect(model.hasActivity).toBe(false);
    expect(model.total).toBe(0);
    expect(model.cells.every((cell) => cell.level === 0)).toBe(true);
  });

  it('maps intensity levels and compact token counts', () => {
    expect(heatLevel(0, 100)).toBe(0);
    expect(heatLevel(10, 100)).toBe(1);
    expect(heatLevel(40, 100)).toBe(2);
    expect(heatLevel(70, 100)).toBe(3);
    expect(heatLevel(100, 100)).toBe(4);
    expect(heatLevel(5, 0)).toBe(0);
    expect(formatCompactTokens(940)).toBe('940');
    expect(formatCompactTokens(12_400)).toBe('12.4k');
    expect(formatCompactTokens(1_200_000)).toBe('1.2M');
    expect(formatCompactTokens(0)).toBe('0');
  });

  it('draws sparkline points and a hairline baseline for flat or empty series', () => {
    const flat = sparklinePoints([]);
    expect(flat).toBe('0,15.25 56,15.25');
    expect(sparklinePoints([5, 5, 5])).toBe('0,15.25 56,15.25');
    const rising = sparklinePoints([0, 10]).split(' ');
    expect(rising).toHaveLength(2);
    expect(rising[0]).toBe('0.00,15.00');
    expect(rising[1]).toBe('56.00,1.00');
    expect(sparklinePoints([1, 2, 3]).split(' ')).toHaveLength(3);
  });

  it('clamps ring percentages and keeps null as null', () => {
    expect(clampPercent(null)).toBeNull();
    expect(clampPercent(Number.NaN)).toBeNull();
    expect(clampPercent(-5)).toBe(0);
    expect(clampPercent(150)).toBe(100);
    expect(clampPercent(42.5)).toBe(42.5);
  });

  it('estimates live tok/s from streamed text and elapsed time', () => {
    const messages = [
      { id: 'm1', role: 'user', parts: [{ type: 'text', text: 'hi' }] },
      {
        id: 'm2',
        role: 'assistant',
        parts: [
          { type: 'reasoning', text: 'a'.repeat(400) },
          { type: 'text', text: 'b'.repeat(400) },
        ],
      },
    ] as never;
    // 800 chars / 4 = 200 tokens over 4 seconds = 50 tok/s.
    expect(estimateLiveTokensPerSecond(messages, 0, 4000)).toBe(50);
    expect(estimateLiveTokensPerSecond(messages, null, 4000)).toBe(0);
    expect(estimateLiveTokensPerSecond(messages, 5000, 4000)).toBe(0);
    expect(estimateLiveTokensPerSecond([messages[0]!] as never, 0, 4000)).toBe(0);
  });

  it('renders the widgets with accessible values', () => {
    const ring = renderToStaticMarkup(createElement(RingMeter, { percent: 50, size: 16 }));
    expect(ring).toContain('data-ring-meter');
    expect(ring).toContain('stroke-border');
    expect(ring).toContain('ring-meter-arc stroke-primary');
    expect(ring).toContain('stroke-dasharray');

    const heat = renderToStaticMarkup(
      createElement(Heatmap, {
        runs: [{ created_at: '2026-12-19T14:00:00.000Z', input_tokens: 12_400 }],
        now,
      }),
    );
    expect(heat).toContain('data-heatmap');
    expect(heat).toContain('Sat 14:00 · 12.4k tokens');
    expect(heat).toContain('UTC');
    expect(heat).toContain('Low');
    expect(heat).toContain('High');
    expect(heat).not.toContain('No activity yet');

    const emptyHeat = renderToStaticMarkup(createElement(Heatmap, { runs: [], now }));
    expect(emptyHeat).toContain('No activity yet');

    const spark = renderToStaticMarkup(
      createElement(Sparkline, { values: [1, 4, 2], label: 'tok/s trend', value: '74.8%' }),
    );
    expect(spark).toContain('data-sparkline');
    expect(spark).toContain('polyline');
    expect(spark).toContain('vector-effect="non-scaling-stroke"');
    expect(spark).toContain('74.8%');

    const glyph = renderToStaticMarkup(createElement(VibeGlyph));
    expect(glyph).toContain('aria-hidden="true"');
    expect(glyph).toContain('src="/mothership-logo.png"');
    expect(glyph).toContain('alt=""');
    expect(glyph).not.toContain('<line');
    const titled = renderToStaticMarkup(createElement(VibeGlyph, { title: 'Mothership Vibe' }));
    expect(titled).toContain('role="img"');
    expect(titled).toContain('aria-label="Mothership Vibe"');
    expect(titled).toContain('alt="Mothership Vibe"');
    const wave = renderToStaticMarkup(createElement(VibeWaveform));
    expect(wave).toContain('data-vibe-waveform');
    expect(wave.match(/vibe-wave-bar/g)?.length).toBe(5);
  });
});

describe('Vibe Shell component contracts', () => {
  it('wires the shell panels into WorkspacePage', () => {
    const page = source('pages/WorkspacePage.tsx');
    for (const snippet of [
      '<RailPanel />',
      '<MainHeader />',
      '<Inspector draft={documentDraft} onDraftChange={setDocumentDraft} />',
      '<CommandPalette />',
      '<QuickOpen />',
      '<SettingsDialog onOpenTour={openTourFromSettings} />',
      '<ModelProviderModal />',
      'matchShortcut(event)',
    ]) {
      expect(page).toContain(snippet);
    }
    // SessionTabs and StatusStrip were removed in the minimal shell cleanup.
    expect(page).not.toContain('<SessionTabs');
    expect(page).not.toContain('<StatusStrip');
    expect(page).toContain('overflow-hidden rounded-lg bg-background');
    // Flat canvas: the gradient spotlight was removed.
    expect(page).not.toContain('data-canvas-spotlight');
  });

  it('uses full-bleed columns separated by hairlines instead of floating panels', () => {
    const rail = source('components/layout/RailPanel.tsx');
    expect(rail).toContain('border-e border-border bg-sidebar');
    expect(rail).not.toContain('rounded-xl border border-border bg-sidebar shadow-highlight');
    expect(rail).toContain('data-rail="expanded"');
    expect(rail).toContain('data-rail="collapsed"');

    const header = source('components/layout/MainHeader.tsx');
    expect(header).toContain('border-b border-border bg-background');

    const page = source('pages/WorkspacePage.tsx');
    expect(page).toContain('flex min-w-0 flex-1 flex-col overflow-hidden bg-background');
    expect(page).not.toContain('rounded-xl border border-border bg-background shadow-highlight');
  });

  it('builds the minimal rail per §5.6', () => {
    const rail = source('components/layout/RailPanel.tsx');
    for (const snippet of [
      'VibeGlyph',
      "openPalette('all')",
      'New session',
      'New chat',
      'Search',
      'Projects',
      'Chats',
      'Force runs',
      'No folders yet.',
      'No sessions yet.',
      'No chats yet.',
      'Delete conversation?',
      'Delete',
      'Settings',
      'IdentityTile',
      'formatRelativeTime',
      'Trash',
      'aria-label="Resize sidebar"',
      'onDoubleClick={() => updatePreferences({ sidebarWidth: DEFAULT_SIDEBAR_WIDTH })}',
      'role="separator"',
    ]) {
      expect(rail).toContain(snippet);
    }
    for (const removed of [
      'Switch workspace',
      'Search or run a command…',
      'Forces',
      'Automations',
      '/next',
      'Workspaces',
      'Search sessions…',
      'UsageCard',
      'Context · session',
      'Keyring',
      'Provider and model:',
      'MessageSearchResults',
    ]) {
      expect(rail).not.toContain(removed);
    }
  });

  it('builds the minimal main header and removes the tab strip and status strip', () => {
    const header = source('components/layout/MainHeader.tsx');
    for (const snippet of [
      'data-tauri-drag-region',
      'Conversation actions',
      'Export as Markdown',
      'Toggle inspector',
      'windowMinimize',
      'windowToggleMaximize',
      'windowClose',
      'Rename',
      'Delete conversation?',
      "activeWorkspace?.name ?? 'No folder'",
      'forceIndicatorLabel',
    ]) {
      expect(header).toContain(snippet);
    }
    for (const removed of [
      'Session actions',
      'API OK',
      'API checking…',
      'API DOWN',
      'VibeWaveform',
      'Delete session?',
    ]) {
      expect(header).not.toContain(removed);
    }
    expect(header).not.toContain('Export .md<');

    expect(fs.existsSync(path.join(srcRoot, 'components/layout/SessionTabs.tsx'))).toBe(false);
    expect(fs.existsSync(path.join(srcRoot, 'components/layout/StatusStrip.tsx'))).toBe(false);
    expect(fs.existsSync(path.join(srcRoot, 'components/widgets/UsageCard.tsx'))).toBe(false);
  });

  it('builds the command palette and quick open per §5.3', () => {
    const palette = source('components/command/CommandPalette.tsx');
    for (const snippet of [
      'bg-backdrop',
      'pt-22',
      'max-w-160',
      'bg-overlay-surface',
      'backdrop-blur-xl',
      'rounded-xl',
      'shadow-palette',
      'All',
      'Commands',
      'Sessions',
      'Files',
      'max-h-[380px]',
      'aria-selected={selected}',
      '↑↓ navigate · ↵ select · esc close',
      'No commands match',
      'Clear search',
      'Loading…',
      'Retry',
      'data-shortcut-map',
      'Open a folder to search files',
      'useEscapeKey(',
      'aria-modal="true"',
    ]) {
      expect(palette).toContain(snippet);
    }
    expect(palette).toContain('bg-primary-surface text-primary-text');
    expect(palette).toContain('w-0.5 rounded-full bg-primary');

    const quick = source('components/command/QuickOpen.tsx');
    expect(quick).toContain("mode !== 'files'");
    expect(quick).toContain('PaletteOverlay mode="files"');
  });

  it('wires the inspector tabs and panels per §5.6', () => {
    const inspector = source('components/inspector/Inspector.tsx');
    for (const snippet of [
      "id: 'context'",
      "id: 'files'",
      "id: 'document'",
      "id: 'force'",
      'ContextPanel',
      'FilesPanel',
      'DocumentPanel',
      'ForcePanel',
      'aria-label="Close inspector"',
      'role="separator"',
    ]) {
      expect(inspector).toContain(snippet);
    }

    const context = source('components/inspector/ContextPanel.tsx');
    expect(context).toContain('<Heatmap');
    expect(context).toContain('<Sparkline');
    expect(context).toContain('Export JSON');
    expect(context).toContain('Compact');
    expect(context).toContain('Summarizing…');

    const files = source('components/inspector/FilesPanel.tsx');
    expect(files).toContain('requestedFilePath');
    expect(files).toContain('openFile(path)');
    expect(files).toContain('No changes');
    expect(files).toContain('Changed files');

    const document = source('components/inspector/DocumentPanel.tsx');
    expect(document).toContain('DOCUMENT_PRESETS');
    expect(document).toContain(
      'Click Send to Document on any reply or code block, or switch to Edit to write',
    );

    const force = source('components/inspector/ForcePanel.tsx');
    expect(force).toContain('No Force run yet');
  });

  it('wires Open Folder → pick_folder → POST /workspaces → rail workspace + session tab', () => {
    const store = source('store/workspace-store.tsx');
    expect(store).toContain("import { pickFolder } from '@/lib/desktop'");
    expect(store).toContain('const path = await pickFolder();');
    expect(store).toContain('api.workspaces.create({ local_path: path })');
    expect(store).toContain('addWorkspace(created)');
    expect(store).toContain('openFolderBusy');

    const hook = source('hooks/use-open-folder.ts');
    expect(hook).toContain('const created = await openFolder();');
    expect(hook).toContain('await createSession(created.id);');
    expect(hook).toContain('is_git_repo');
    expect(hook).toContain('not a git repository');

    const api = source('lib/api.ts');
    expect(api).toContain('export interface CreateWorkspaceInput');
    expect(api).toContain('local_path: string;');
    expect(api).not.toContain('repo_url: string;');

    const desktop = source('lib/desktop.ts');
    for (const constName of [
      'pick_folder',
      'window_minimize',
      'window_toggle_maximize',
      'window_close',
    ]) {
      expect(desktop).toContain(constName);
    }

    const rail = source('components/layout/RailPanel.tsx');
    expect(rail).toContain('useOpenFolder()');
    expect(rail).toContain('void openFolderFlow()');
  });

  it('keeps open session tabs non-destructive in the session store', () => {
    const store = source('store/session-store.tsx');
    expect(store).toContain('openTabIds');
    expect(store).toContain('closeSessionTab');
    expect(store).toContain('const addOpenTab = useCallback');
    expect(store).toContain('workspaceIdOverride?: string');
    expect(store).toContain('const targetWorkspaceId = workspaceIdOverride ?? workspaceId;');
  });

  it('keeps the command store and inspector file-preview channel wired', () => {
    const commandStore = source('store/command-store.tsx');
    expect(commandStore).toContain("export type PaletteMode = 'all' | 'files'");
    expect(commandStore).toContain('openPalette');
    expect(commandStore).toContain('closePalette');

    const inspectorStore = source('store/inspector-store.tsx');
    expect(inspectorStore).toContain('requestedFilePath');
    expect(inspectorStore).toContain('requestFilePreview');
  });

  it('removes the copied VPS/domain shell bits', () => {
    expect(fs.existsSync(path.join(srcRoot, 'components/layout/LeftSidebar.tsx'))).toBe(false);
    expect(fs.existsSync(path.join(srcRoot, 'components/layout/TopWorkspaceBar.tsx'))).toBe(false);
    expect(fs.existsSync(path.join(srcRoot, 'components/layout/WorkspaceSubHeader.tsx'))).toBe(
      false,
    );
    expect(fs.existsSync(path.join(srcRoot, 'components/layout/StatusBar.tsx'))).toBe(false);
    expect(fs.existsSync(path.join(srcRoot, 'components/modals/CloneRepoModal.tsx'))).toBe(false);
    expect(fs.existsSync(path.join(srcRoot, 'components/drawers'))).toBe(false);
    expect(fs.existsSync(path.join(srcRoot, 'components/ui/globe.tsx'))).toBe(false);

    const settings = [
      source('components/settings/SettingsDialog.tsx'),
      source('components/settings/ProjectsSection.tsx'),
      source('components/settings/AboutSection.tsx'),
    ].join('\n');
    expect(settings).not.toContain('Sign out');
    expect(settings).not.toContain('Protected session cookie');
    expect(settings).not.toContain('Mothership Code');
    expect(settings).not.toContain('Clone Repo');
    expect(settings).toContain('Open Folder');
    expect(settings).toContain('Mothership Vibe');
    expect(settings).toContain('Tauri 2 · Rust · Go · Python');
  });
});
