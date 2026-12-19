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
  it('renders the 28px IDE bar with live states and quick settings trigger', () => {
    const bar = source('components/layout/StatusBar.tsx');
    expect(bar).toContain('h-7');
    expect(bar).toContain('aria-label="Status bar"');
    expect(bar).toContain("streaming ? 'session streaming' : 'ready'");
    expect(bar).toContain('@${activeWorkspace.default_branch}');
    expect(bar).toContain('changed');
    expect(bar).toContain('shellState(system, effectiveMode, effectivePermission)');
    expect(bar).toContain('Settings / About');
    expect(bar).toContain('openSettings');
    expect(bar).toContain('formatTokensPerSecond');
    expect(source('pages/WorkspacePage.tsx')).toContain(
      'preferences.showStatusBar ? <StatusBar />',
    );
  });
});

describe('G5 repo removal contract', () => {
  it('wires removeWorkspace with next active workspace and refresh event', () => {
    const store = source('store/workspace-store.tsx');
    expect(store).toContain('removeWorkspace: (id: string, purgeFiles?: boolean) => Promise<void>');
    expect(store).toContain('api.workspaces.remove(id, purgeFiles)');
    expect(store).toContain("window.dispatchEvent(new Event('mothership:workspace-removed'))");
    expect(store).toContain('next[0]?.id ?? null');
    expect(source('store/session-store.tsx')).toContain('mothership:workspace-removed');
    expect(source('store/inspector-store.tsx')).toContain(
      'void refreshDiff();\n    void refreshPlan();',
    );
  });

  it('confirms removal with the purge checkbox in both WorkspaceDetails and Settings', () => {
    const dialog = source('components/modals/RemoveWorkspaceDialog.tsx');
    expect(dialog).toContain('Remove repository?');
    expect(dialog).toContain('Also delete the repository files from the server');
    expect(dialog).toContain('Remove Repo');
    expect(dialog).toContain('removeWorkspace(workspace.id, purgeFiles)');
    expect(dialog).toContain('role="alert"');
    expect(dialog).toContain('toast.error');

    const details = source('components/canvas/WorkspaceDetails.tsx');
    expect(details).toContain('Remove Repo');
    expect(details).toContain('RemoveWorkspaceDialog');
    const settings = source('components/settings/SettingsDialog.tsx');
    expect(settings).toContain('Remove Project');
    expect(settings).toContain('RemoveWorkspaceDialog');
  });
});

describe('G5 VPS Files tree and preview contract', () => {
  it('loads a 5-level tree, previews files read-only and inserts @path mentions', () => {
    expect(source('store/inspector-store.tsx')).toContain('max_depth: 5');
    const drawer = source('components/drawers/VpsFilesDrawer.tsx');
    expect(drawer).toContain('buildWorkspaceTree');
    expect(drawer).toContain('data-file-tree');
    expect(drawer).toContain('api.workspaces.file(workspaceId, path)');
    expect(drawer).toContain('Copy file content');
    expect(drawer).toContain('Copied ✓');
    expect(drawer).toContain('Insert @path in prompt');
    expect(drawer).toContain('setQueuedPrompt(`@${selectedPath} `)');
    expect(drawer).toContain('Preview cut off at 500 lines / 50 KB.');
    expect(source('components/canvas/AgentWorkspace.tsx')).toContain("prompt.startsWith('@')");
  });
});

describe('G5 IDE code block and preferences wiring', () => {
  it('renders line-numbered syntax-tinted code blocks with wrap preference', () => {
    const markdown = source('components/canvas/MarkdownText.tsx');
    expect(markdown).toContain('tokenizeCode');
    expect(markdown).toContain('tokenClass');
    expect(markdown).toContain('line.number');
    expect(markdown).toContain('preferences.wrapCodeBlocks');
    expect(markdown).toContain('whitespace-pre-wrap break-words');
    expect(markdown).not.toContain('dangerouslySetInnerHTML');
  });

  it('wires timeline width, long-message collapse and diff preferences', () => {
    expect(source('components/canvas/AgentFeed.tsx')).toContain('timelineMaxWidth');
    expect(source('components/canvas/AgentFeed.tsx')).toContain('Show full message');
    expect(source('components/canvas/DiffViewerCard.tsx')).toContain('expandDiffViewer');
    expect(source('components/canvas/DiffViewerCard.tsx')).toContain('wrapCodeBlocks');
    expect(source('components/composer/FloatingComposer.tsx')).toContain('timelineMaxWidth');
    expect(source('store/session-store.tsx')).toContain('preferences.defaultComposerMode');
    expect(source('store/session-store.tsx')).toContain('preferences.defaultReasoningEffort');
  });
});

describe('G5 full-pane Settings contract', () => {
  const settings = source('components/settings/SettingsDialog.tsx');

  it('is a full-pane workspace with back button, search, mobile picker and Escape', () => {
    expect(settings).toContain('fixed inset-0');
    expect(settings).toContain('h-dvh');
    expect(settings).toContain('← Back to app');
    expect(settings).toContain('Search settings…');
    expect(settings).toContain('Search settings');
    expect(settings).toContain('Settings section');
    expect(settings).toContain("event.key === 'Escape'");
    expect(settings).toContain('settingsTrigger?.focus()');
  });

  it('has all eight sections and real preference controls', () => {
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
    for (const control of [
      'Message width',
      'Wrap code blocks',
      'Collapse long replies',
      'Expand changed files automatically',
      'Show bottom status bar',
      'Show welcome tour on startup',
      'Default message mode',
      'Default reasoning level',
    ]) {
      expect(settings).toContain(control);
    }
    expect(source('lib/preferences.ts')).toContain(
      "PREFERENCES_STORAGE_KEY = 'mothership.preferences'",
    );
  });

  it('includes providers connect/delete, models browser, projects and server/about content', () => {
    expect(settings).toContain('Popular providers');
    expect(settings).toContain('OpenRouter');
    expect(settings).toContain('https://openrouter.ai/api/v1');
    expect(settings).toContain('+ Connect');
    expect(settings).toContain('api.providers.create(built.input)');
    expect(settings).toContain('api.providers.remove(providerId)');
    expect(settings).toContain('api.providers.update(providerId, { api_key: value })');
    expect(settings).toContain('Set default');
    expect(settings).toContain('Refresh');
    expect(settings).toContain('api.providers.models(providerId)');
    expect(settings).toContain('Add or replace GitHub access token');
    expect(settings).toContain('+ Clone Repo');
    expect(settings).toContain('Remove Project');
    expect(settings).toContain('shellPolicyLabel(system)');
    expect(settings).toContain('Keys and tokens are encrypted');
    expect(settings).toContain('Protected session cookie');
    expect(settings).toContain('Sign out');
    expect(settings).toContain('MothershipMark');
    expect(settings).toContain('Version 1.0.0');
    expect(settings).toContain(
      'TypeScript · React 19 · Hono · Tailwind CSS · SQLite WAL · Vercel AI SDK',
    );
    expect(settings).toContain('Built for the Fireworks Ultra-fast Buildathon');
    expect(settings).toContain('Open Welcome Tour');
  });
});

describe('R3.3 visual UI, model metadata and attribution polish', () => {
  const settings = source('components/settings/SettingsDialog.tsx');

  it('places close controls inside bordered dialog headers', () => {
    for (const relative of [
      'components/modals/ModelProviderModal.tsx',
      'components/modals/WelcomeTourDialog.tsx',
      'components/modals/CloneRepoModal.tsx',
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

  it('uses the compact Setup Provider trigger in the workspace sub-header', () => {
    const subheader = source('components/layout/WorkspaceSubHeader.tsx');
    expect(subheader).toContain('title="Setup provider"');
    expect(subheader).toContain('aria-label="Setup provider"');
    expect(subheader).toContain('Setup Provider');
    expect(subheader).toContain('<Sparkles aria-hidden="true" className="shrink-0" />');
    expect(subheader).toContain('openProviderModal(event.currentTarget)');
    expect(subheader).not.toContain('Choose provider, model and reasoning effort');
    expect(subheader).not.toContain('selectedProvider?.name');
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
      'The AI gateway built for Mothership Code. It handles model access, billing, and model checks for developers.',
    );
    expect(settings).toContain('href="https://github.com/climin-ai"');
    expect(settings).toContain('bg-[#FFFFFF]');
    expect(settingsText).toContain(
      'Nexus Auto is a trademark of Fireworks AI, Inc. Used for API integration attribution; Mothership Code is an independent project. © 2026 Mothership Code.',
    );
  });
});
