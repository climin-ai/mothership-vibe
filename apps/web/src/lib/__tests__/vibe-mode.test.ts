import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const webRoot = path.resolve(import.meta.dirname, '../..');
const repoRoot = path.resolve(webRoot, '../../..');
const source = (relative: string) =>
  fs.readFileSync(path.join(webRoot, relative), 'utf8');

describe('VB-0: Vibe mode — the third session kind', () => {
  it('adds vibe to the shared kinds and requires a workspace', () => {
    const schema = fs.readFileSync(
      path.join(repoRoot, 'packages/shared/src/workspace.schema.ts'),
      'utf8',
    );
    expect(schema).toContain("['code', 'chat', 'force', 'vibe']");
    expect(schema).toContain("message: 'Vibe sessions require a workspace_id'");
    expect(schema).toContain("VIBE_SESSION_MODES = ['plan', 'build', 'ask']");
  });

  it('the Cockpit Vibe card is live (no Coming soon) with the folder step', () => {
    const cockpit = source('pages/CockpitPage.tsx');
    expect(cockpit).toContain('onStart={startVibe}');
    expect(cockpit).not.toContain('badge="Coming soon"');
    expect(cockpit).toContain('createVibeSession');
    expect(cockpit).toContain('latestVibe');
    // Key 3 starts Vibe like the card.
    expect(cockpit).toContain("event.key === '3'");
  });

  it('the vibe shell renders the guided stepper with Show details and Open in Code mode', () => {
    const shell = source('components/canvas/VibeShell.tsx');
    for (const step of ['Idea', 'Plan', 'Build', 'Preview', 'Ship']) {
      expect(shell).toContain(`'${step}'`);
    }
    expect(shell).toContain('Show details');
    expect(shell).toContain('Open in Code mode');
    expect(shell).toContain('Approve plan &amp; build');
    expect(shell).toContain('data-vibe-shell');
  });

  it('AgentWorkspace wires the shell, welcome dialog and detail hiding', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain('<VibeShell');
    expect(workspace).toContain('currentVibeStep(');
    expect(workspace).toContain('hasSeenVibeWelcome');
    expect(workspace).toContain('<VibeWelcomeDialog');
    expect(workspace).toContain('convertVibeToCode');
    expect(workspace).toContain('vibeMode={isVibeMode}');
  });

  it('AgentFeed hides raw tool cards in vibe mode unless Show details', () => {
    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain('vibeMode = false');
    expect(feed).toContain('showToolDetails = false');
    expect(feed).toContain('if (vibeMode && !showToolDetails)');
  });

  it('the composer hides the permission picker, Force and the mode dropdown in vibe', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('vibeMode = false');
    expect(composer).toContain('!chatMode && !vibeMode ? (\n              <PermissionSelector');
    expect(composer).toContain('!chatMode && vibeMode ? (\n              <span');
    expect(composer).toContain("!chatMode && !vibeMode && mode === 'force'");
  });

  it('the api client exposes plan approval and convert', () => {
    const client = source('lib/api.ts');
    expect(client).toContain('plan/approve');
    expect(client).toContain('/convert');
    // C3: the consent offer's executor.
    expect(client).toContain('gitInit: (id: string)');
    expect(client).toContain('/git/init');
  });

  it('offers git init on a non-git vibe folder, only on consent (C3)', () => {
    const shell = source('components/canvas/VibeShell.tsx');
    // The offer renders as a status card with an explicit Initialize git
    // consent button and a Not now decline; nothing auto-runs.
    expect(shell).toContain('data-git-init-offer');
    expect(shell).toContain('Initialize git');
    expect(shell).toContain('Not now');
    expect(shell).toContain('gitOffer = null');
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    // The offer only exists for vibe sessions on a non-git workspace.
    expect(workspace).toContain('!isVibeMode || !activeWorkspace || activeWorkspace.is_git_repo');
    expect(workspace).toContain('.gitInit(activeWorkspace.id)');
  });

  it('the one-time welcome explains scope and undo, stored locally', () => {
    const dialog = source('components/modals/VibeWelcomeDialog.tsx');
    expect(dialog).toContain('mothership.vibe-welcome-seen');
    expect(dialog).toContain('everything can be undone');
    expect(dialog).toContain('Open in Code mode');
  });
});
