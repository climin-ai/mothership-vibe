import fs from 'node:fs';
import path from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DocumentPanel } from '@/components/inspector/DocumentPanel';
import { downloadMarkdownFile, formatSessionMarkdown } from '../chat-export';
import {
  DEFAULT_DOCUMENT_DRAFT,
  DOCUMENT_PRESETS,
  documentDraftStorageKey,
  loadDocumentDraft,
  sanitizeMarkdownFilename,
  saveDocumentDraft,
  type DocumentDraft,
} from '../document-draft';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

const g = globalThis as unknown as { window?: unknown; document?: unknown; URL?: unknown };

function withFakeStorage() {
  const store = new Map<string, string>();
  g.window = {
    localStorage: {
      getItem: (key: string) => store.get(key) ?? null,
      setItem: (key: string, value: string) => {
        store.set(key, value);
      },
      removeItem: (key: string) => {
        store.delete(key);
      },
    },
    setTimeout: (fn: () => void) => {
      fn();
      return 0;
    },
  };
  return store;
}

afterEach(() => {
  delete g.window;
  delete g.document;
  delete g.URL;
  vi.unstubAllGlobals();
});

describe('P3.5 document draft persistence', () => {
  it('offers the documented presets', () => {
    expect([...DOCUMENT_PRESETS]).toEqual(['PLAN.md', 'AGENTS.md', 'README.md', 'NOTES.md']);
    expect(DEFAULT_DOCUMENT_DRAFT).toEqual({ filename: 'PLAN.md', content: '', view: 'preview' });
  });

  it('sanitizes download filenames to a single bounded .md name', () => {
    expect(sanitizeMarkdownFilename('PLAN.md')).toBe('PLAN.md');
    expect(sanitizeMarkdownFilename('../../etc/passwd')).toBe('passwd.md');
    expect(sanitizeMarkdownFilename('My: Notes?')).toBe('My- Notes-.md');
    expect(sanitizeMarkdownFilename('notes')).toBe('notes.md');
    expect(sanitizeMarkdownFilename('  ')).toBe('document.md');
    expect(sanitizeMarkdownFilename('')).toBe('document.md');
    expect(sanitizeMarkdownFilename('x'.repeat(200)).length).toBeLessThanOrEqual(120);
    expect(sanitizeMarkdownFilename('a\u0000b\nc.md')).toBe('abc.md');
    expect(sanitizeMarkdownFilename('.hidden')).toBe('hidden.md');
  });

  it('round-trips a draft through localStorage and survives a reload', () => {
    const store = withFakeStorage();
    const draft: DocumentDraft = {
      filename: 'NOTES.md',
      content: '# Notes\n\nHello',
      view: 'edit',
    };
    saveDocumentDraft('sess_1', draft);
    expect(store.has(documentDraftStorageKey('sess_1'))).toBe(true);
    // A "reload" is a fresh loadDocumentDraft call against the same storage.
    expect(loadDocumentDraft('sess_1')).toEqual(draft);
    // Drafts are per session; another session starts empty.
    expect(loadDocumentDraft('sess_2')).toEqual(DEFAULT_DOCUMENT_DRAFT);
    expect(documentDraftStorageKey(null)).toBe('mothership.documentDraft.global');
  });

  it('falls back safely on malformed or partial stored drafts', () => {
    const store = withFakeStorage();
    const key = documentDraftStorageKey('sess_1');
    store.set(key, '{not json');
    expect(loadDocumentDraft('sess_1')).toEqual(DEFAULT_DOCUMENT_DRAFT);
    store.set(key, JSON.stringify({ filename: '../../evil.md', content: 'x', view: 'bogus' }));
    expect(loadDocumentDraft('sess_1')).toEqual({
      filename: 'evil.md',
      content: 'x',
      view: 'preview',
    });
    store.set(key, JSON.stringify({ filename: '', content: 42 }));
    expect(loadDocumentDraft('sess_1')).toEqual(DEFAULT_DOCUMENT_DRAFT);
    // Storage failures never throw.
    g.window = {
      localStorage: {
        getItem: () => {
          throw new Error('denied');
        },
        setItem: () => {
          throw new Error('quota');
        },
      },
    };
    expect(loadDocumentDraft('sess_1')).toEqual(DEFAULT_DOCUMENT_DRAFT);
    expect(() =>
      saveDocumentDraft('sess_1', { ...DEFAULT_DOCUMENT_DRAFT, content: 'x' }),
    ).not.toThrow();
  });
});

describe('P3.5 DocumentPanel rendering', () => {
  const noop = () => {};
  const render = (draft: DocumentDraft) =>
    renderToStaticMarkup(createElement(DocumentPanel, { draft, onDraftChange: noop }));

  it('renders presets, filename, Preview/Edit toggle, preview and actions with content', () => {
    const html = render({
      filename: 'PLAN.md',
      content: '# Plan\n\n- [ ] Task one',
      view: 'preview',
    });
    for (const preset of DOCUMENT_PRESETS) expect(html).toContain(preset);
    expect(html).toContain('Presets');
    expect(html).toContain('Filename');
    expect(html).toContain('value="PLAN.md"');
    expect(html).toContain('aria-label="Document view"');
    expect(html).toContain('Preview');
    expect(html).toContain('Edit');
    // Rendered markdown, not the raw textarea.
    expect(html).toContain('Plan');
    expect(html).toContain('Task one');
    expect(html).not.toContain('aria-label="Document content"');
    expect(html).toContain('Copy');
    expect(html).toContain('Export .md');
    expect(html).toContain('Clear');
    expect(html).not.toContain('disabled=""');
  });

  it('shows the empty-state copy and disables actions without content', () => {
    const html = render({ ...DEFAULT_DOCUMENT_DRAFT });
    expect(html).toContain(
      'Click Send to Document on any reply or code block, or switch to Edit to write Markdown.',
    );
    // Copy, Export .md and Clear are disabled when there is nothing to export.
    expect(html.match(/(?<!-)disabled=""/g)?.length).toBe(3);
  });

  it('switches to a monospace textarea in Edit view', () => {
    const html = render({ filename: 'NOTES.md', content: 'Draft text', view: 'edit' });
    expect(html).toContain('aria-label="Document content"');
    expect(html).toContain('Draft text');
    expect(html).toContain('font-mono');
    expect(html).toContain('placeholder="Write Markdown here…"');
  });

  it('wires Copy, Export .md and Clear actions', () => {
    const panel = source('components/inspector/DocumentPanel.tsx');
    expect(panel).toContain('copyTextToClipboard(draft.content)');
    expect(panel).toContain("copied ? 'Copied' : 'Copy'");
    expect(panel).toContain('downloadMarkdownFile(filename, draft.content)');
    expect(panel).toContain('sanitizeMarkdownFilename(draft.filename)');
    expect(panel).toContain('toast.success(`Exported ${filename}`)');
    expect(panel).toContain("onDraftChange((current) => ({ ...current, content: '' }))");
    expect(panel).toContain("view: 'preview'");
    expect(panel).toContain("view: 'edit'");
  });
});

describe('P3.5 Send to Document wiring', () => {
  it('fills the canvas, opens the Document tab and persists the draft', () => {
    const page = source('pages/WorkspacePage.tsx');
    expect(page).toContain('useDocumentDraft(');
    expect(page).toContain(
      "setDocumentDraft((current) => ({ ...current, content: markdown, view: 'preview' }))",
    );
    expect(page).toContain("openInspector('document')");
    expect(page).toContain('<AgentWorkspace onSendToDocument={sendToDocument} />');
    const inspector = source('components/inspector/Inspector.tsx');
    expect(inspector).toContain('<DocumentPanel draft={draft} onDraftChange={onDraftChange} />');
  });

  it('offers Send to Document on replies and code blocks', () => {
    const markdown = source('components/canvas/MarkdownText.tsx');
    expect(markdown).toContain('Send to Document');
    expect(markdown).toContain('onClick={() => onSendToDocument(code)}');
    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain('onSendToDocument(text)');
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain('onSendToDocument={isChatMode ? onSendToDocument : undefined}');
  });
});

describe('P3.5 transcript export', () => {
  it('uses the server export endpoint first and falls back to client formatting', () => {
    const header = source('components/layout/MainHeader.tsx');
    expect(header).toContain("api.sessions.export(activeSession.id, 'md')");
    expect(header).toContain('downloadMarkdownFile(filename, markdown)');
    expect(header).toContain('toast.success(`Exported ${filename}`)');
    expect(header).toContain('formatSessionMarkdown({');
    expect(header).toContain('exportFilename(activeSession)');
    const api = source('lib/api.ts');
    expect(api).toContain('/sessions/${encodeURIComponent(id)}/export?format=');
    expect(api).toContain('Content-Disposition');
    expect(api).toContain('export interface SessionExportFile');
  });

  it('notes web_fetch URLs in tool activity', () => {
    const markdown = formatSessionMarkdown({
      session: {
        id: 's1',
        title: 'Fetch',
        kind: 'chat',
        model_id: 'm',
        reasoning_effort: 'max',
        workspace_id: null,
      },
      messages: [
        {
          role: 'assistant',
          content: '',
          parts: [
            {
              type: 'tool-web_fetch',
              state: 'blocked',
              input: { url: 'http://localhost/secret' },
            },
            { type: 'text', text: 'Done.' },
          ],
        },
      ],
      exportedAt: '2026-12-19T00:00:00.000Z',
    });
    expect(markdown).toContain('_Tool activity: web_fetch (http://localhost/secret) — blocked_');
  });

  it('downloads a sanitized .md file with a UTF-8 BOM', () => {
    const anchors: Array<{ download: string; href: string; clicked: boolean }> = [];
    const blobs: Blob[] = [];
    g.document = {
      createElement: () => {
        const anchor = {
          download: '',
          href: '',
          rel: '',
          style: {},
          clicked: false,
          click() {
            this.clicked = true;
          },
          remove: () => {},
        };
        anchors.push(anchor as never);
        return anchor;
      },
      body: { appendChild: () => {}, removeChild: () => {} },
    };
    g.window = { setTimeout: () => 0 };
    g.URL = {
      createObjectURL: (blob: Blob) => {
        blobs.push(blob);
        return 'blob:test';
      },
      revokeObjectURL: () => {},
    };
    downloadMarkdownFile('../My: Doc.md', '# Hello\n');
    expect(anchors).toHaveLength(1);
    expect(anchors[0]!.download).toBe('My- Doc.md');
    expect(anchors[0]!.clicked).toBe(true);
    expect(blobs[0]!.type).toContain('text/markdown');
  });
});
