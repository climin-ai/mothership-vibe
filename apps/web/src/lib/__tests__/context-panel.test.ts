import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

/**
 * P3.8 — inspector Context panel wiring: metrics, raw message log, Export
 * JSON and Compact against the real session/telemetry endpoints.
 */
describe('ContextPanel (P3.8)', () => {
  const panel = source('components/inspector/ContextPanel.tsx');

  it('shows telemetry metrics derived from the session and its runs', () => {
    for (const label of [
      'Conversation',
      'Messages',
      'Runs',
      'Provider',
      'Model',
      'Context size',
      'Total tokens',
      'Context used',
      'Cached tokens',
      'Total cost',
    ]) {
      expect(panel).toContain(`label: '${label}'`);
    }
    expect(panel).toContain('formatCount(telemetry.runs.length)');
    expect(panel).toContain('session.cache_read_tokens');
    expect(panel).toContain('latestCompletedRun(telemetry?.runs)');
  });

  it('renders the raw message log with time, role and content', () => {
    expect(panel).toContain('Message history');
    expect(panel).toContain('formatLogTime(message.created_at)');
    expect(panel).toContain("message.role === 'assistant'");
    expect(panel).toContain("message.content || '(no text)'");
    expect(panel).toContain('telemetry.messages.slice(-50)');
  });

  it('exports JSON via the session export endpoint', () => {
    expect(panel).toContain('api.sessions.exportUrl(activeSession.id)');
    expect(panel).toContain('Export JSON');
  });

  it('compacts through the store and confirms the continuation', () => {
    expect(panel).toContain('await compactSession(activeSession.id)');
    expect(panel).toContain('toast.success(`Compacted — continuing in ${created.title}`)');
    expect(panel).toContain("'Summarizing…'");
    expect(panel).toContain("'Could not summarize this conversation.'");
  });

  it('derives cached tokens from the runs list so telemetry matches /runs', () => {
    const apiSource = source('lib/api.ts');
    expect(apiSource).toContain('const cacheReadTokens = runs.items.reduce(');
    expect(apiSource).toContain('const cacheCreationTokens = runs.items.reduce(');
    expect(apiSource).toContain('cache_read_tokens: cacheReadTokens');
    expect(apiSource).toContain('cache_creation_tokens: cacheCreationTokens');
  });

  it('switches to the continuation session returned by /compact', () => {
    const store = source('store/session-store.tsx');
    expect(store).toContain('api.sessions.compact(targetId)');
    expect(store).toContain('setActiveSessionId(created.id)');
    expect(store).toContain('addOpenTab(created.id)');
  });
});
