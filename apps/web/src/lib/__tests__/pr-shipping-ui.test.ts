import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('PR shipping UI removed', () => {
  it('keeps the diff card to Changes, Refresh and Discard changes', () => {
    const diff = source('components/canvas/DiffViewerCard.tsx');
    expect(diff).toContain('aria-label="Changes"');
    expect(diff).toContain('Refresh changes');
    expect(diff).toContain('Discard changes');
    for (const removed of [
      'createPr',
      'Branch name',
      'Commit message',
      'Pull request title',
      'Commit and open PR',
      'Open PR',
      'notifyPRCreated',
    ]) {
      expect(diff, removed).not.toContain(removed);
    }
  });

  it('keeps WorkspaceDetails free of PR history and GitHub token UI', () => {
    const details = source('components/canvas/WorkspaceDetails.tsx');
    for (const removed of ['prs', 'github_pat', 'Pull Requests', 'GitHub access token']) {
      expect(details, removed).not.toContain(removed);
    }
  });

  it('keeps Settings free of per-project GitHub token forms', () => {
    const settings = source('components/settings/SettingsDialog.tsx');
    for (const removed of ['github_pat', 'GitHub access token', 'Token saved']) {
      expect(settings, removed).not.toContain(removed);
    }
  });
});
