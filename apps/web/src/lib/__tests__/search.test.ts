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

describe('rail search wiring', () => {
  const rail = source('components/layout/RailPanel.tsx');
  const store = source('store/session-store.tsx');

  it('opens the command palette from the rail Search row instead of mounting results inline', () => {
    expect(rail).not.toContain('MessageSearchResults');
    expect(rail).not.toContain('placeholder="Search sessions…"');
    expect(rail).toContain("onClick={() => openPalette('all')}");
    expect(rail).toContain('<span className="min-w-0 flex-1 truncate text-start">Search</span>');
    expect(rail).toContain('aria-label="Search"');
  });

  it('opens a hit session by id, loading it when missing from the list', () => {
    expect(store).toContain('openSessionById: (sessionId: string) => Promise<void>');
    expect(store).toContain('const openSessionById = useCallback(');
    expect(store).toContain('await refreshSessions();');
    expect(store).toContain('const detail = await api.sessions.get(sessionId);');
    expect(store).toContain('addOpenTab(sessionId);');
  });
});
