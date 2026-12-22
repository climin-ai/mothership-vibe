import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { expect, test, vi } from 'vitest';
import { checkpointListSchema, checkpointRestoreSchema } from '@mothership/shared';
import { TimelinePanel } from '@/components/inspector/TimelinePanel';

vi.mock('@/store/inspector-store', () => ({ useInspectorStore: () => ({}) }));

test('timeline offers a named save and no restore before loading', () => {
  const html = renderToStaticMarkup(createElement(TimelinePanel, { sessionId: 's1' }));
  expect(html).toContain('Checkpoint name');
  expect(html).toContain('Loading checkpoints');
  expect(html).not.toContain('Restore now');
});

test('checkpoint list accepts each kind and rejects a restore without a recovery ID', () => {
  const items = ['manual', 'auto', 'plan_step'].map((kind) => ({
    kind,
    id: kind,
    label: 'Login',
    created_at: '2026-12-01T00:00:00Z',
    reverted_at: null,
  }));
  expect(checkpointListSchema.parse({ items }).items).toEqual(items);
  expect(checkpointRestoreSchema.safeParse({ restored: true, snapshot_id: 'a' }).success).toBe(
    false,
  );
});
