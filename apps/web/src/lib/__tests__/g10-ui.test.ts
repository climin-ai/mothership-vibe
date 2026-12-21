import fs from 'node:fs';
import path from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import type { UIMessage } from 'ai';
import type { SessionDto } from '@mothership/shared';
import { describe, expect, it } from 'vitest';
import { AgentToolResult } from '@/components/canvas/AgentFeed';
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
    expect(sidebar.match(/title="Delete"/g)?.length ?? 0).toBe(2);
    expect(sidebar).toContain('<Trash aria-hidden="true" className="h-3.5 w-3.5" />');
    expect(sidebar).toContain('opacity-0');
    expect(sidebar).toContain('group-hover/session:opacity-100');
    expect(sidebar).toContain('max-lg:opacity-100');
    expect(sidebar).toContain('min-w-0 flex-1');
  });

  it('removed the rail Automations nav entry', () => {
    const sidebar = source('components/layout/RailPanel.tsx');
    expect(sidebar).not.toContain('Automations');
    expect(sidebar).not.toContain('aria-pressed={inspectorOpen && inspectorTab === \'files\'}');
    expect(sidebar).not.toContain('refreshPlan');
    expect(sidebar).not.toContain("openInspector('files')");
  });

  it('wires a solid confirmation dialog with loading guard and plain removal copy', () => {
    const sidebar = source('components/layout/RailPanel.tsx');
    expect(sidebar).toContain('Delete conversation?');
    expect(sidebar.replace(/\s+/g, ' ')).toContain('will be removed from your list.');
    expect(sidebar).toContain('Spinner');
    expect(sidebar).toContain('deletingSession');
    expect(sidebar).toContain('if (!open && deletingSession) return;');
    expect(sidebar).toContain('await deleteSession(deleteTarget.id)');
    expect(sidebar).toContain("deletingSession ? 'Deleting…' : 'Delete'");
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
  it('renders web_fetch through the beUI ToolResult: quiet header when clean, collapsible Blocked output on failure', () => {
    const clean = renderToStaticMarkup(
      createElement(AgentToolResult, {
        type: 'tool-web_fetch',
        name: 'web_fetch',
        state: 'output-available',
        input: { url: 'https://example.com/docs' },
        output: { ok: true, output: 'Fetched' },
      }),
    );
    expect(clean).toContain('Web fetch');
    expect(clean).toContain('https://example.com/docs');
    // beUI ToolResult is a disclosure (button + region), never a raw <details>.
    expect(clean).not.toContain('<details');

    const blocked = renderToStaticMarkup(
      createElement(AgentToolResult, {
        type: 'tool-web_fetch',
        name: 'web_fetch',
        state: 'output-available',
        input: { url: 'http://169.254.169.254/latest/meta-data' },
        output: { ok: false, output: 'Blocked', blocked: 'sandbox_violation' },
      }),
    );
    expect(blocked).toContain('aria-expanded');
    expect(blocked).toContain('Blocked');
    expect(blocked).toContain('http://169.254.169.254/latest/meta-data');
  });

  it('registers web_fetch metadata and groups clean tool-web_fetch parts as read-only', () => {
    const feedSource = source('components/canvas/AgentFeed.tsx');
    expect(feedSource).toContain('Globe');
    expect(feedSource).toContain("web_fetch: { label: 'Web fetch', icon: Globe }");
    expect(feedSource).toContain("if (name === 'web_fetch' && typeof record.url === 'string') return record.url;");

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
