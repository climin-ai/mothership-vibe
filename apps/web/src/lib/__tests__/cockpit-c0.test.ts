import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import {
  SETTINGS_SECTIONS,
  SETTINGS_SECTION_GROUPS,
  isSettingsSection,
} from '@/lib/settings-sections';
import { buildCommands } from '@/lib/commands';

function source(relPath: string): string {
  return readFileSync(resolve(__dirname, '../..', relPath), 'utf8');
}

describe('Cockpit C0', () => {
  it('defines one shared SETTINGS_SECTIONS source of truth', () => {
    const ids = SETTINGS_SECTIONS.map((s) => s.id);
    expect(new Set(ids).size).toBe(ids.length);
    for (const required of ['preferences', 'appearance', 'providers', 'usage'] as const) {
      expect(isSettingsSection(required)).toBe(true);
    }
    expect(isSettingsSection('nonexistent')).toBe(false);
    // Every grouped section id exists in SETTINGS_SECTIONS.
    for (const group of SETTINGS_SECTION_GROUPS) {
      for (const id of group) {
        expect(ids).toContain(id);
      }
    }
  });

  it('includes Go to Cockpit in the command palette', () => {
    let called = false;
    const cmds = buildCommands({
      actions: {
        goToCockpit: () => {
          called = true;
        },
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
      },
      activeWorkspace: null,
      hasProvider: false,
      hasActiveSession: false,
      hasNextSlice: false,
      planLoaded: false,
      isGitRepo: false,
    });
    const entry = cmds.find((c) => c.id === 'go-to-cockpit');
    expect(entry).toBeDefined();
    expect(entry?.label).toBe('Go to Cockpit');
    expect(entry?.disabled).toBeUndefined();
    entry?.run();
    expect(called).toBe(true);
  });

  it('keeps the three mode cards live and the Usage card on real data (C2, VB-0)', () => {
    const page = source('pages/CockpitPage.tsx');
    expect(page).toContain('id="vibe"');
    // VB-0: the Vibe card is live now — its Coming soon badge is gone and
    // the folder step starts a vibe session.
    expect(page).not.toContain('badge="Coming soon"');
    expect(page).toContain('onStart={startVibe}');
    // C2: the Usage card still defaults to the em dash when the 7-day summary
    // has no runs, but now renders live tokens + meter on top of real data.
    expect(page).toContain('const usageValue = usageHasData ? formatCount(usageTotals) : ');
    expect(page).toContain("openSettings(trigger, 'providers')");
    expect(page).toContain("openSettings(trigger, 'appearance')");
    expect(page).toContain("openSettings(trigger, 'usage')");
    expect(page).toContain("event.key === '1'");
    expect(page).toContain("event.key === '2'");
  });

  it('wires view store and settings section into shell, rail, and SettingsDialog', () => {
    const workspaceStore = source('store/workspace-store.tsx');
    expect(workspaceStore).toContain('section?: SettingsSection');
    expect(workspaceStore).toContain('clearSettingsSection');

    const settingsDialog = source('components/settings/SettingsDialog.tsx');
    expect(settingsDialog).toContain('SETTINGS_SECTIONS');
    expect(settingsDialog).toContain('SETTINGS_SECTION_GROUPS');
    expect(settingsDialog).toContain("activeSection === 'usage'");

    const rail = source('components/layout/RailPanel.tsx');
    expect(rail).toContain('goToCockpit');
    expect(rail).toContain('Cockpit');

    const workspacePage = source('pages/WorkspacePage.tsx');
    expect(workspacePage).toContain('AppViewProvider');
    expect(workspacePage).toContain("view === 'cockpit'");
    expect(workspacePage).toContain('<CockpitPage />');
  });
});
