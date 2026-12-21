import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { buildWorkspaceTree } from '../file-tree';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('G5 file tree', () => {
  it('builds a sorted nested tree with directories before files', () => {
    const tree = buildWorkspaceTree([
      { path: 'README.md', type: 'file', git_status: 'clean' },
      { path: 'src/app.ts', type: 'file', git_status: 'clean' },
      { path: 'src/lib/util.ts', type: 'file', git_status: 'clean' },
      { path: 'docs', type: 'dir', git_status: 'clean' },
    ]);

    expect(tree.map((node) => `${node.type}:${node.name}`)).toEqual([
      'dir:docs',
      'dir:src',
      'file:README.md',
    ]);
    const src = tree.find((node) => node.name === 'src');
    expect(src?.children.map((node) => node.name)).toEqual(['lib', 'app.ts']);
    expect(src?.children[0]?.children[0]?.path).toBe('src/lib/util.ts');
  });
});

describe('G5 status bar contract', () => {
  it('has no bottom status strip; the rail hosts search and settings instead', () => {
    expect(fs.existsSync(path.join(srcRoot, 'components/layout/StatusStrip.tsx'))).toBe(false);
    const page = source('pages/WorkspacePage.tsx');
    expect(page).not.toContain('StatusStrip');
    expect(page).not.toContain('showStatusBar');
    const rail = source('components/layout/RailPanel.tsx');
    expect(rail).toContain("openPalette('all')");
    expect(rail).toContain('aria-label="Settings"');
    expect(rail).toContain('openSettings(event.currentTarget)');
  });
});

describe('G5 repo removal contract', () => {
  it('wires removeWorkspace with next active workspace and refresh event', () => {
    const store = source('store/workspace-store.tsx');
    expect(store).toContain('removeWorkspace: (id: string, purgeFiles?: boolean) => Promise<void>');
    expect(store).toContain('api.workspaces.remove(id, purgeFiles)');
    expect(store).toContain("window.dispatchEvent(new Event('mothership:workspace-removed'))");
    expect(store).toContain('const nextActive = tabState.activeId;');
    expect(source('store/session-store.tsx')).toContain('mothership:workspace-removed');
    expect(source('store/inspector-store.tsx')).toContain(
      'void refreshDiff();\n    void refreshPlan();',
    );
  });

  it('confirms removal without touching files in Settings', () => {
    const dialog = source('components/modals/RemoveWorkspaceDialog.tsx');
    expect(dialog).toContain('Remove workspace?');
    expect(dialog.replace(/\s+/g, ' ')).toContain('the folder on disk is never touched');
    expect(dialog).toContain('removeWorkspace(workspace.id)');
    expect(dialog).toContain('role="alert"');
    expect(dialog).toContain('toast.error');

    // Workspace removal moved out of WorkspaceDetails into Settings only.
    const details = source('components/canvas/WorkspaceDetails.tsx');
    expect(details).not.toContain('Remove workspace');
    expect(details).not.toContain('RemoveWorkspaceDialog');
    const settings = [
      source('components/settings/SettingsDialog.tsx'),
      source('components/settings/ProjectsSection.tsx'),
    ].join('\n');
    expect(settings).toContain('RemoveWorkspaceDialog');
    expect(settings).toContain('<span>Remove</span>');
  });
});

describe('G5 VPS Files tree and preview contract', () => {
  it('loads a 5-level tree, previews files read-only and inserts @path mentions', () => {
    expect(source('store/inspector-store.tsx')).toContain('max_depth: 5');
    const drawer = source('components/inspector/FilesPanel.tsx');
    expect(drawer).toContain('buildWorkspaceTree');
    expect(drawer).toContain('data-file-tree');
    expect(drawer).toContain('api.workspaces.file(workspaceId, path)');
    expect(drawer).toContain('Copy file content');
    expect(drawer).toContain('Copied');
    expect(drawer).toContain('Insert @path in prompt');
    expect(drawer).toContain('setQueuedPrompt(`@${selectedPath} `)');
    expect(drawer).toContain('Preview cut off at 500 lines / 50 KB.');
    expect(source('components/canvas/AgentWorkspace.tsx')).toContain("prompt.startsWith('@')");
  });
});

describe('G5 IDE code block and preferences wiring', () => {
  it('renders line-numbered syntax-tinted code blocks with wrap preference', () => {
    // C2 cleanup: the hand-rolled fence renderer was replaced by the beUI
    // CodeBlock (Shiki tokens, line gutter); MarkdownText keeps the wrap
    // preference and defers highlighting for large streaming blocks.
    const markdown = source('components/canvas/MarkdownText.tsx');
    expect(markdown).toContain('<BeuiCodeBlock');
    expect(markdown).toContain('wrap={preferences.wrapCodeBlocks}');
    expect(markdown).toContain('STREAM_HIGHLIGHT_LINE_LIMIT');
    expect(markdown).toContain('deferHighlight');
    expect(markdown).not.toContain('dangerouslySetInnerHTML');
    const codeBlock = source('components/agents/code-block.tsx');
    expect(codeBlock).toContain('showLineNumbers');
    expect(codeBlock).toContain('whitespace-pre-wrap break-words');
  });

  it('wires long-message collapse, the one canvas width and diff preferences', () => {
    expect(source('components/canvas/AgentFeed.tsx')).toContain('Show full message');
    expect(source('components/canvas/DiffViewerCard.tsx')).toContain('expandDiffViewer');
    expect(source('components/canvas/DiffViewerCard.tsx')).toContain('wrapCodeBlocks');
    // One width for transcript and composer; no compact/wide choice.
    expect(source('components/canvas/AgentFeed.tsx')).toContain('CANVAS_MAX_WIDTH');
    expect(source('components/composer/FloatingComposer.tsx')).toContain('CANVAS_MAX_WIDTH');
    expect(source('lib/preferences.ts')).toContain('CANVAS_MAX_WIDTH');
    expect(source('lib/preferences.ts')).not.toContain('timelineWidthClass');
    expect(source('store/session-store.tsx')).toContain('preferences.defaultComposerMode');
    expect(source('store/session-store.tsx')).toContain('preferences.defaultReasoningEffort');
  });
});

describe('G5 full-pane Settings contract', () => {
  const settingsDir = path.join(srcRoot, 'components/settings');
  const settings = [
    ...fs
      .readdirSync(settingsDir)
      .filter((name) => name.endsWith('.tsx'))
      .map((name) => source(`components/settings/${name}`)),
    source('lib/settings-sections.ts'),
    source('lib/provider-presets.ts'),
    source('lib/escape-stack.ts'),
  ].join('\n');

  it('is a full-pane workspace with back button, search, mobile picker and Escape', () => {
    expect(settings).toContain('fixed inset-0');
    expect(settings).toContain('h-dvh');
    // Floating panel: centered card over a backdrop with a close button.
    expect(settings).toContain('items-center justify-center bg-backdrop');
    expect(settings).toContain('aria-label="Close settings"');
    expect(settings).not.toContain('← Back to app');
    expect(settings).toContain('Search settings…');
    expect(settings).toContain('Search settings');
    expect(settings).toContain('Settings section');
    expect(settings).toContain("event.key !== 'Escape'");
    expect(settings).toContain('settingsTrigger?.focus()');
  });

  it('has all nine sections and real preference controls', () => {
    for (const label of [
      'General',
      'Appearance',
      'Shortcuts',
      'AI providers',
      'Models',
      'Projects',
      'Commands',
      'Security',
      'About',
    ]) {
      expect(settings).toContain(label);
    }
    for (const control of [
      'Sidebar width',
      'Wrap code blocks',
      'Collapse long replies',
      'Expand changed files automatically',
      'Show welcome tour on startup',
      'Desktop notifications',
      'Default message mode',
      'Default reasoning level',
    ]) {
      expect(settings).toContain(control);
    }
    expect(settings).not.toContain('Show bottom status bar');
    expect(source('lib/preferences.ts')).toContain(
      "PREFERENCES_STORAGE_KEY = 'mothership.preferences'",
    );
  });

  it('includes providers connect/delete, models browser, projects and server/about content', () => {
    expect(settings).toContain('Add a provider');
    expect(settings).toContain('OpenRouter');
    expect(settings).toContain('https://openrouter.ai/api/v1');
    expect(settings).toContain('<span>Connect</span>');
    expect(settings).toContain('api.providers.create(built.input)');
    expect(settings).toContain('api.providers.remove(providerId)');
    expect(settings).toContain("api.providers.update(id, { api_key: '' })");
    expect(settings).toContain('Set default');
    expect(settings).toContain('Refresh');
    expect(settings).toContain('api.providers.models(providerId, force)');
    // Per-project GitHub PAT inputs were removed in the UI cleanup.
    expect(settings).not.toContain('Add or replace GitHub access token');
    expect(settings).not.toContain('github_token');
    expect(settings).toContain('<span>Open Folder</span>');
    expect(settings).toContain('RemoveWorkspaceDialog');
    expect(settings).toContain('shellPolicyLabel(system)');
    expect(settings).toContain('Keyring');
    expect(settings).toContain('Master key');
    expect(settings).toContain('VibeGlyph');
    expect(settings).toContain('Version {__APP_VERSION__}');
    expect(settings).toContain(
      'Tauri 2 · Rust · Go · Python · React 19 · Tailwind CSS · SQLite WAL',
    );
    expect(settings).toContain('Open Welcome tour');
  });

  it('makes a provider active as soon as Settings marks it default (P1.12)', () => {
    // Adding/selecting a default provider must move the rail + composer selection
    // with it; otherwise the next prompt still targets the old provider.
    expect(settings).toContain(
      'const { providers, refreshProviders, selectProvider } = useSessionStore();',
    );
    expect(settings).toContain('if (built.input.is_default) selectProvider(created.id)');
    // Three sites select the provider after a default change: the per-provider
    // Set default action, the model-level Set default action and (P6.1) the
    // Default provider select that PATCHes /settings.
    expect(
      settings.match(/await refreshProviders\(\);\n {6}selectProvider\(providerId\);/g)?.length,
    ).toBe(3);
    const store = source('store/session-store.tsx');
    expect(store).toContain('const selectProvider = useCallback((providerId: string) => {');
    expect(store).toContain('setSelectedProviderId(providerId);\n    setExplicitModelId(null);');
  });
});

describe('R3.3 visual UI, model metadata and attribution polish', () => {
  const settings = source('components/settings/AboutSection.tsx');

  it('places close controls inside bordered dialog headers', () => {
    for (const relative of [
      'components/modals/ModelProviderModal.tsx',
      'components/modals/WelcomeTourDialog.tsx',
    ]) {
      const dialog = source(relative);
      expect(dialog).toContain('showCloseButton={false}');
      expect(dialog).toContain(
        'flex flex-row items-center justify-between gap-2 border-b border-border px-4 py-3',
      );
      expect(dialog).toContain(
        'DialogClose render={<Button variant="ghost" size="icon-sm" aria-label="Close" />}',
      );
      expect(dialog).toContain('<Close aria-hidden="true" />');
    }
  });

  it('keeps the provider trigger in the composer instead of a rail provider card', () => {
    const rail = source('components/layout/RailPanel.tsx');
    expect(rail).not.toContain('openProviderModal');
    expect(rail).not.toContain('Provider and model:');
    expect(rail).not.toContain('Choose provider, model and reasoning effort');

    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('onOpenProviderModal(event.currentTarget)');
    expect(composer).toContain('aria-label={`Provider and model:');
    expect(composer).toContain('Choose provider, model and reasoning effort');
  });

  it('shows model metadata in the provider rail and enriched About attribution cards', () => {
    const modal = source('components/modals/ModelProviderModal.tsx');
    expect(modal).toContain('Accepts');
    expect(modal).toContain('formatReasoningSummary');
    expect(modal).toContain('formatSupportedInputs');
    expect(modal).toContain('Provider-managed');
    expect(modal).toContain('M tokens');
    expect(modal).toContain('k tokens');
    expect(modal).toContain('supported_inputs');
    expect(modal).toContain('reasoning_levels');

    const settingsText = settings.replace(/\s+/g, ' ');
    expect(settings).toContain('/zvirox-logo.png');
    expect(settings).toContain('alt="Zvirox"');
    expect(settings).toContain('Prakashpuri Gauswami (@zvirox)');
    expect(settingsText).toContain(
      'Cybersecurity Analyst &amp; SOC Practitioner · AI Builder · Gujarat, India',
    );
    expect(settingsText).toContain(
      'Builds privacy-first Linux, web, and Android tools with AI coding agents under the Zvirox open-source project.',
    );
    expect(settings).toContain('href="https://zvirox.in"');
    expect(settings).toContain('href="https://github.com/zvirox"');
    expect(settings).toContain('href="mailto:info@zvirox.in"');
    expect(settings).toContain('href="mailto:zvirox@proton.me"');
    expect(settings).toContain('/climin-logo.png');
    expect(settings).toContain('alt="Climin AI"');
    expect(settings).toContain('Climin AI Gateway');
    expect(settings).toContain('climin-ai-gateway');
    expect(settingsText).toContain(
      'The AI gateway built for Mothership Vibe. It handles model access, billing, and model checks for developers.',
    );
    expect(settings).toContain('href="https://github.com/climin-ai"');
    expect(settings).toContain('bg-muted');
    expect(settingsText).toContain(
      'Nexus Auto is a trademark of Fireworks AI, Inc. Used for API integration attribution; Mothership Vibe is an independent project. © 2026 Mothership Vibe.',
    );
  });
});
