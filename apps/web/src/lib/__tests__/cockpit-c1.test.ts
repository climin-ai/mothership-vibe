import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

function source(relPath: string): string {
  return readFileSync(resolve(__dirname, '../..', relPath), 'utf8');
}

describe('Cockpit C1 — folder step, Continue link, launch preference', () => {
  const page = source('pages/CockpitPage.tsx');
  const picker = source('components/cockpit/FolderPicker.tsx');
  const card = source('components/cockpit/ModeCard.tsx');
  const shell = source('pages/WorkspacePage.tsx');
  const preferences = source('lib/preferences.ts');

  it('the Code card opens the FolderPicker panel, not the raw picker', () => {
    expect(page).toContain("<FolderPicker");
    expect(page).toContain('setFolderPickerOpen(true)');
    expect(page).toContain("onCancel={() => setFolderPickerOpen(false)}");
    // A workspace already open goes straight back to it.
    expect(page).toContain('if (activeWorkspace)');
  });

  it('the FolderPicker lists recent workspaces and offers the native Open folder flow', () => {
    expect(picker).toContain('aria-label="Recent workspaces"');
    expect(picker).toContain('Open folder…');
    expect(picker).toContain('No recent workspaces yet.');
    expect(picker).toContain('Cancel');
    // Cancel creates nothing: it only closes the panel.
    expect(picker).not.toContain('createSession');
    expect(picker).not.toContain('api.');
  });

  it('picking a recent workspace selects it and starts a code session when needed', () => {
    expect(page).toContain('pickExistingWorkspace');
    expect(page).toContain("session.kind === 'code' && session.workspace_id === workspaceId");
    expect(page).toContain('await createSession(workspaceId)');
  });

  it('continues the chosen mode after provider setup and opens Code, not Vibe', () => {
    expect(page).toContain('pendingMode');
    expect(page).toContain("setPendingMode('chat')");
    expect(page).toContain("setPendingMode('code')");
    expect(page).toContain("setPendingMode('vibe')");
    expect(page).toContain('selectSession(existingCode.id)');
    // The pending intent only fires after Settings closes with a key present.
    expect(page).toContain('if (!pendingMode || settingsOpen) return;');
  });

  it('shows the header Continue link for the most recent session across modes', () => {
    expect(page).toContain('data-cockpit-continue');
    expect(page).toContain('Continue: {latestSession.title}');
    // Hidden when there is none.
    expect(page).toContain('latestSession ? (');
  });

  it('mode cards carry their own Continue: <name> link', () => {
    expect(card).toContain('data-mode-card-continue={id}');
    expect(card).toContain('Continue: {continueLabel}');
    expect(page).toContain('continueLabel={latestChat?.title ?? null}');
    expect(page).toContain('continueLabel={latestCode?.title ?? null}');
  });

  it('openCockpitOnLaunch defaults on and seeds the initial view', () => {
    expect(preferences).toContain('openCockpitOnLaunch: true');
    expect(shell).toContain("preferences.openCockpitOnLaunch ? 'cockpit' : 'workspace'");

    const settings = source('components/settings/GeneralSection.tsx');
    expect(settings).toContain('label="Open Cockpit on launch"');
  });
});
