import fs from 'node:fs';
import path from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import type { UIMessage } from 'ai';
import type { SessionDto } from '@mothership/shared';
import { describe, expect, it } from 'vitest';
import { ToolCallCard } from '@/components/canvas/ToolCallCard';
import { groupMessageParts, isGroupableReadOnlyToolPart } from '@/lib/feed-parts';
import { pickNextActiveSessionAfterDelete } from '@/store/session-store';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

function session(overrides: Partial<SessionDto>): SessionDto {
  return {
    id: 'sess-1',
    workspace_id: 'ws-1',
    provider_id: 'prov-1',
    title: 'Session',
    model_id: 'auto',
    kind: 'code',
    mode: 'build',
    reasoning_effort: 'max',
    permission_mode: 'folder_jail',
    total_tokens: 0,
    total_cost_usd: null,
    last_activity_at: '2026-12-18T00:00:00.000Z',
    created_at: '2026-12-18T00:00:00.000Z',
    updated_at: '2026-12-18T00:00:00.000Z',
    ...overrides,
  } as SessionDto;
}

describe('G10 RailPanel per-row session delete', () => {
  it('renders sibling Trash delete buttons on every Code and Chat session row', () => {
    const sidebar = source('components/layout/RailPanel.tsx');
    expect(sidebar.match(/className="group\/session flex items-center gap-1"/g)?.length ?? 0).toBe(
      2,
    );
    expect(sidebar.match(/aria-label=\{`Delete \$\{session\.title\}`\}/g)?.length ?? 0).toBe(2);
    expect(sidebar.match(/title="Delete session"/g)?.length ?? 0).toBe(2);
    expect(sidebar).toContain('<Trash aria-hidden="true" className="h-3.5 w-3.5" />');
    expect(sidebar).toContain('opacity-0');
    expect(sidebar).toContain('group-hover/session:opacity-100');
    expect(sidebar).toContain('max-lg:opacity-100');
    expect(sidebar).toContain('min-w-0 flex-1');
  });

  it('switches Automations /next to Code Mode before opening the inspector Files tab', () => {
    const sidebar = source('components/layout/RailPanel.tsx');
    const start = sidebar.indexOf("aria-pressed={inspectorOpen && inspectorTab === 'files'}");
    const end = sidebar.indexOf('Automations', start);
    expect(start).toBeGreaterThan(-1);
    expect(end).toBeGreaterThan(start);
    const block = sidebar.slice(start, end);
    const setMode = block.indexOf("setAppMode('code')");
    const refresh = block.indexOf('void refreshPlan();');
    const drawer = block.indexOf("openInspector('files')");
    expect(setMode).toBeGreaterThan(-1);
    expect(refresh).toBeGreaterThan(setMode);
    expect(drawer).toBeGreaterThan(refresh);
  });

  it('wires a solid confirmation dialog with loading guard and attachment-purge copy', () => {
    const sidebar = source('components/layout/RailPanel.tsx');
    expect(sidebar).toContain('Delete session?');
    expect(sidebar.replace(/\s+/g, ' ')).toContain('attachments are purged');
    expect(sidebar).toContain('Spinner');
    expect(sidebar).toContain('deletingSession');
    expect(sidebar).toContain('if (!open && deletingSession) return;');
    expect(sidebar).toContain('await deleteSession(deleteTarget.id)');
    expect(sidebar).toContain('Delete session');
    expect(sidebar).toContain('role="alert"');
  });

  it('keeps deleteSession selection within the same kind/workspace', () => {
    const store = source('store/session-store.tsx');
    expect(store).toContain('pickNextActiveSessionAfterDelete');
    expect(store).toContain("if (deleted.kind === 'chat')");
    expect(store).toContain(
      "session.kind === 'code' && session.workspace_id === deleted.workspace_id",
    );

    const chatA = session({ id: 'chat-a', kind: 'chat', workspace_id: null, mode: 'chat' });
    const chatB = session({ id: 'chat-b', kind: 'chat', workspace_id: null, mode: 'chat' });
    const codeOther = session({ id: 'code-other', kind: 'code', workspace_id: 'ws-2' });
    const codeSame = session({ id: 'code-same', kind: 'code', workspace_id: 'ws-1' });
    expect(pickNextActiveSessionAfterDelete(chatA, [codeOther, chatB])).toBe('chat-b');
    expect(pickNextActiveSessionAfterDelete(chatA, [codeOther])).toBeNull();
    expect(pickNextActiveSessionAfterDelete(codeSame, [chatA, codeOther])).toBeNull();
    expect(
      pickNextActiveSessionAfterDelete(codeSame, [
        chatA,
        codeOther,
        session({ id: 'code-same-2' }),
      ]),
    ).toBe('code-same-2');
  });
});

describe('G10 web_fetch UI support', () => {
  it('renders a quiet Web Fetch row for clean calls and an expandable BLOCKED row for failures', () => {
    const clean = renderToStaticMarkup(
      createElement(ToolCallCard, {
        name: 'web_fetch',
        state: 'output-available',
        input: { url: 'https://example.com/docs' },
        output: { ok: true, output: 'Fetched' },
      }),
    );
    expect(clean).toContain('Web Fetch');
    expect(clean).toContain('https://example.com/docs');
    expect(clean).not.toContain('<details');

    const blocked = renderToStaticMarkup(
      createElement(ToolCallCard, {
        name: 'web_fetch',
        state: 'output-available',
        input: { url: 'http://169.254.169.254/latest/meta-data' },
        output: { ok: false, output: 'Blocked', blocked: 'sandbox_violation' },
      }),
    );
    expect(blocked).toContain('<details');
    expect(blocked).toContain('BLOCKED');
    expect(blocked).toContain('http://169.254.169.254/latest/meta-data');
  });

  it('registers web_fetch metadata and groups clean tool-web_fetch parts as read-only', () => {
    const card = source('components/canvas/ToolCallCard.tsx');
    expect(card).toContain('Globe');
    expect(card).toContain("web_fetch: { label: 'Web Fetch', icon: Globe, tone: 'royal' }");
    expect(card).toContain("name === 'web_fetch' && typeof record.url === 'string'");
    expect(card).toContain("name === 'web_fetch'");

    const feed = source('lib/feed-parts.ts');
    expect(feed).toContain("'tool-web_fetch'");

    const part = (value: unknown) => value as UIMessage['parts'][number];
    const clean = part({
      type: 'tool-web_fetch',
      state: 'output-available',
      input: { url: 'https://example.com' },
      output: { ok: true, output: 'ok' },
    });
    const blocked = part({
      type: 'tool-web_fetch',
      state: 'output-available',
      input: { url: 'http://127.0.0.1' },
      output: { ok: false, output: 'blocked', blocked: 'sandbox_violation' },
    });
    expect(isGroupableReadOnlyToolPart(clean)).toBe(true);
    expect(isGroupableReadOnlyToolPart(blocked)).toBe(false);
    const grouped = groupMessageParts([
      part({
        type: 'tool-read_file',
        state: 'output-available',
        input: { path: 'README.md' },
        output: { ok: true, output: 'x' },
      }),
      clean,
    ]);
    expect(grouped).toHaveLength(1);
    expect(grouped[0]?.kind).toBe('tool-group');
  });
});
