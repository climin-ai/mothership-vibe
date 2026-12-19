import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { splitSnippet } from '../search';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('splitSnippet (P3.9)', () => {
  it('splits a snippet into plain and highlighted segments', () => {
    expect(splitSnippet('Add a [retry] helper')).toEqual([
      { text: 'Add a ', match: false },
      { text: 'retry', match: true },
      { text: ' helper', match: false },
    ]);
  });

  it('handles multiple and adjacent highlights', () => {
    expect(splitSnippet('[retry] the [retry] helper')).toEqual([
      { text: 'retry', match: true },
      { text: ' the ', match: false },
      { text: 'retry', match: true },
      { text: ' helper', match: false },
    ]);
    expect(splitSnippet('[a][b]')).toEqual([
      { text: 'a', match: true },
      { text: 'b', match: true },
    ]);
  });

  it('keeps unmatched or empty brackets as plain text', () => {
    expect(splitSnippet('array[0] and [open')).toEqual([
      { text: 'array', match: false },
      { text: '0', match: true },
      { text: ' and [open', match: false },
    ]);
    expect(splitSnippet('empty [] stays')).toEqual([{ text: 'empty [] stays', match: false }]);
  });

  it('returns a single plain segment when nothing is highlighted', () => {
    expect(splitSnippet('plain text')).toEqual([{ text: 'plain text', match: false }]);
    expect(splitSnippet('')).toEqual([]);
  });

  it('starts with a highlight when the snippet begins with a match', () => {
    expect(splitSnippet('[retry] at the start')).toEqual([
      { text: 'retry', match: true },
      { text: ' at the start', match: false },
    ]);
  });
});

describe('rail message search wiring (P3.9)', () => {
  const rail = source('components/layout/RailPanel.tsx');
  const results = source('components/layout/MessageSearchResults.tsx');
  const hook = source('hooks/use-message-search.ts');
  const store = source('store/session-store.tsx');

  it('mounts message results in the rail only while searching', () => {
    expect(rail).toContain(
      "import { MessageSearchResults } from '@/components/layout/MessageSearchResults'",
    );
    expect(rail).toContain('needle.length > 0 ? (');
    expect(rail).toContain('<MessageSearchResults');
    expect(rail).toContain('onOpenSession={(sessionId) => void openSessionById(sessionId)}');
    expect(rail).toContain('placeholder="Search sessions…"');
  });

  it('renders snippets with highlighted marks and opens the hit session', () => {
    expect(results).toContain('aria-label="Message search results"');
    expect(results).toContain('splitSnippet(hit.snippet)');
    expect(results).toContain('<mark');
    expect(results).toContain('bg-primary-surface');
    expect(results).toContain('onOpenSession(hit.session_id)');
    expect(results).toContain('No messages match that search.');
    expect(results).toContain('onClick={retry}');
    expect(results).toContain('role="alert"');
  });

  it('debounces and sequence-guards the live search request', () => {
    expect(hook).toContain('api.search');
    expect(hook).toContain('.messages(trimmed, { limit })');
    expect(hook).toContain('window.setTimeout(');
    expect(hook).toContain('seqRef.current !== seq');
    expect(hook).toContain('window.clearTimeout(timer)');
  });

  it('opens a hit session by id, loading it when missing from the list', () => {
    expect(store).toContain('openSessionById: (sessionId: string) => Promise<void>');
    expect(store).toContain('const openSessionById = useCallback(');
    expect(store).toContain('await refreshSessions();');
    expect(store).toContain('const detail = await api.sessions.get(sessionId);');
    expect(store).toContain('addOpenTab(sessionId);');
  });
});
