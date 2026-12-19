import { afterEach, describe, expect, it, vi } from 'vitest';
import { exportFilename, formatSessionMarkdown } from '../chat-export';
import {
  DEFAULT_DOCUMENT_DRAFT,
  DOCUMENT_PRESETS,
  loadDocumentDraft,
  sanitizeMarkdownFilename,
  saveDocumentDraft,
} from '../document-draft';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('G9 Markdown chat transcript export', () => {
  it('formats metadata, turns, reasoning details, attachments and tool notes safely', () => {
    const markdown = formatSessionMarkdown({
      session: {
        id: 'sess-chat-1',
        title: 'Draft a PLAN.md',
        kind: 'chat',
        model_id: 'auto',
        reasoning_effort: 'max',
        workspace_id: null,
      },
      providerName: 'Fireworks Nexus',
      exportedAt: '2026-12-17T00:00:00.000Z',
      attachments: [{ id: 'att-1', original_name: 'notes.md' }],
      messages: [
        {
          id: 'u1',
          role: 'user',
          parts: [
            { type: 'text', text: 'Draft a PLAN.md' },
            { type: 'data-attachment', data: { id: 'att-1' } },
          ],
        },
        {
          id: 'a1',
          role: 'assistant',
          parts: [
            { type: 'reasoning', text: 'Think </details> carefully' },
            { type: 'text', text: 'Here is the plan.' },
            { type: 'tool-read_file', state: 'success', input: { path: 'PLAN.md' } },
          ],
        },
      ],
    });

    expect(markdown).toContain('# Draft a PLAN.md');
    expect(markdown).toContain('Mode: Chat Mode');
    expect(markdown).toContain('Provider / Model / Reasoning level: Fireworks Nexus / auto / Max');
    expect(markdown).toContain('Exported: 2026-12-17T00:00:00.000Z');
    expect(markdown).toContain('## You');
    expect(markdown).toContain('Draft a PLAN.md');
    expect(markdown).toContain('Attachments: `notes.md`');
    expect(markdown).toContain('## Mothership');
    expect(markdown).toContain('<details>');
    expect(markdown).toContain('<summary>Reasoning</summary>');
    expect(markdown).toContain('Think &lt;/details&gt; carefully');
    expect(markdown).toContain('Here is the plan.');
    expect(markdown).toContain('_Tool activity: read_file (PLAN.md) — success_');
    expect(markdown).not.toContain('storage_key');
  });

  it('formats Code Mode workspace metadata and persisted message rows', () => {
    const markdown = formatSessionMarkdown({
      session: {
        id: 'sess-code-1',
        title: 'Fix tests',
        kind: 'code',
        model_id: 'auto',
        reasoning_effort: 'low',
        workspace_id: 'ws-1',
      },
      providerName: 'Fireworks Nexus',
      workspaceName: 'demo-repo',
      exportedAt: '2026-12-17T00:00:00.000Z',
      messages: [
        {
          id: 'u1',
          role: 'user',
          content: 'Run the tests',
          parts_json: JSON.stringify([{ type: 'text', text: 'Run the tests' }]),
        },
      ],
    });

    expect(markdown).toContain('Mode: Code Mode');
    expect(markdown).toContain('Workspace: demo-repo');
    expect(markdown).toContain('## You');
    expect(markdown).toContain('Run the tests');
  });

  it('builds safe Markdown download filenames from session titles', () => {
    expect(exportFilename({ id: 'abcdef123456', title: 'My: Chat?', kind: 'chat' })).toBe(
      'My- Chat-.md',
    );
    expect(exportFilename({ id: 'abcdef123456', title: '../../PLAN.md', kind: 'code' })).toBe(
      'PLAN.md',
    );
    expect(exportFilename({ id: 'abcdef123456', title: '', kind: 'chat' })).toBe(
      'chat-abcdef12.md',
    );
  });
});

describe('G9 Document Canvas draft helpers', () => {
  it('exposes the preset filenames and sanitizes custom Markdown filenames', () => {
    expect(DOCUMENT_PRESETS).toEqual(['PLAN.md', 'AGENTS.md', 'README.md', 'NOTES.md']);
    expect(DEFAULT_DOCUMENT_DRAFT).toMatchObject({
      filename: 'PLAN.md',
      content: '',
      view: 'preview',
    });
    expect(sanitizeMarkdownFilename('../../notes')).toBe('notes.md');
    expect(sanitizeMarkdownFilename('PLAN')).toBe('PLAN.md');
    expect(sanitizeMarkdownFilename('a/b/c.md')).toBe('c.md');
    expect(sanitizeMarkdownFilename('')).toBe('document.md');
  });

  it('persists per-session drafts safely and falls back when storage is unavailable', () => {
    const storage = new Map<string, string>();
    vi.stubGlobal('window', {
      localStorage: {
        getItem: (key: string) => storage.get(key) ?? null,
        setItem: (key: string, value: string) => {
          storage.set(key, value);
        },
      },
    });

    saveDocumentDraft('sess-1', { filename: 'notes', content: '# Hello', view: 'edit' });
    expect(loadDocumentDraft('sess-1')).toEqual({
      filename: 'notes.md',
      content: '# Hello',
      view: 'edit',
    });

    storage.set('mothership.documentDraft.sess-1', '{broken');
    expect(loadDocumentDraft('sess-1')).toEqual(DEFAULT_DOCUMENT_DRAFT);
  });
});
