import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('G7.5 snapshot-bound discard changes contract', () => {
  const api = source('lib/api.ts');
  const diff = source('components/canvas/DiffViewerCard.tsx');

  it('wires api.workspaces.revert to POST /workspaces/:id/revert', () => {
    expect(api).toContain(
      'revert: (id: string, payload: { snapshot_id: string; paths?: string[] })',
    );
    expect(api).toContain('/workspaces/${encodeURIComponent(id)}/revert');
    expect(api).toContain('reverted_paths: string[]');
  });

  it('adds a quiet secondary Discard changes button and solid confirmation dialog', () => {
    expect(diff).toContain('refreshFiles');
    expect(diff).toContain('refreshPlan');
    expect(diff).toContain('Discard changes');
    expect(diff).toContain('Discard changes?');
    expect(diff).toContain('Discard changes');
    expect(diff).toContain('Discarding…');
    expect(diff).toContain('Cancel');
    expect(diff).toContain('variant="outline"');
    expect(diff).toContain('max-h-[90dvh]');
    expect(diff).toContain('w-[calc(100%-2rem)]');
    expect(diff).toContain('max-w-md');
    expect(diff).toContain('disabled={reverting}');
    expect(diff).toContain('setDiscardOpen(next)');
    expect(diff).toContain('role="alert"');
    expect(diff).toContain('toast.error(message)');
    expect(diff).toContain('CircleNotch');
    expect(diff).toContain('border-crimson-border bg-crimson-bg text-crimson-text');
    expect(diff).toContain('api.workspaces.revert(startedFor, { snapshot_id: snapshotId })');
    expect(diff).toContain('Promise.all([refreshDiff(), refreshFiles(), refreshPlan()])');
    expect(diff).toContain("setBranch('')");
    expect(diff).toContain("setCommitMessage('')");
    expect(diff).toContain("setPrTitle('')");

    const dialog = diff.slice(diff.indexOf('<Dialog'), diff.lastIndexOf('</Dialog>') + 9);
    expect(dialog).not.toMatch(/backdrop-blur|gradient|shadow-|bg-cherry|bg-royal/);
    expect(dialog).toContain('text-body text-ink-secondary');
    expect(dialog).toContain('font-medium text-ink');
    expect(dialog).toContain('text-crimson-text');
  });
});
