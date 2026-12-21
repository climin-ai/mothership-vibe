import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import type { UIMessage } from 'ai';
import { describe, expect, it } from 'vitest';
import { AgentFeed } from '@/components/canvas/AgentFeed';
import {
  groupMessageParts,
  hasRenderableParts,
  isGroupableReadOnlyToolPart,
  isRenderableFeedPart,
  summarizeToolGroup,
  visibleFeedMessages,
} from '../feed-parts';

function part(value: unknown): UIMessage['parts'][number] {
  return value as UIMessage['parts'][number];
}

function message(id: string, role: UIMessage['role'], parts: unknown[]): UIMessage {
  return { id, role, parts: parts as UIMessage['parts'] };
}

describe('feed part renderability', () => {
  it('shows one live reasoning status without exposing reasoning or leaving a blank row', () => {
    const messages = [message('a', 'assistant', [{ type: 'reasoning', text: 'private trace' }])];
    const render = () => renderToStaticMarkup(createElement(AgentFeed, { messages, status: 'streaming' }));
    const html = render();
    expect(html).toContain('data-from="assistant"');
    expect(html.match(/role="status" aria-live="polite"/g)).toHaveLength(1);
    expect(html).not.toContain('private trace');
    expect(visibleFeedMessages(messages)).toEqual([]);
    messages[0].parts.push({ type: 'text', text: 'Final reply' });
    expect(render()).toContain('Final reply');
    expect(render()).not.toContain('private trace');
  });

  it('skips empty and whitespace-only text parts', () => {
    expect(isRenderableFeedPart(part({ type: 'text', text: '' }))).toBe(false);
    expect(isRenderableFeedPart(part({ type: 'text', text: '   \n ' }))).toBe(false);
    expect(isRenderableFeedPart(part({ type: 'text', text: 'hello' }))).toBe(true);
  });

  it('keeps tool, approval and valid attachment parts', () => {
    expect(isRenderableFeedPart(part({ type: 'tool-list_files', state: 'success' }))).toBe(true);
    expect(isRenderableFeedPart(part({ type: 'data-approval-request' }))).toBe(true);
    expect(
      isRenderableFeedPart(part({ type: 'data-attachment', data: { id: 'att-1', kind: 'text' } })),
    ).toBe(true);
    expect(
      isRenderableFeedPart(part({ type: 'data-attachment', data: { id: 'https://evil' } })),
    ).toBe(false);
  });

  it('drops empty assistant placeholders while keeping user turns', () => {
    const messages = [
      message('u1', 'user', [{ type: 'text', text: 'Hello' }]),
      message('a-empty', 'assistant', [{ type: 'text', text: '' }]),
      message('a-tool', 'assistant', [{ type: 'tool-list_files', state: 'success' }]),
    ];

    expect(hasRenderableParts(messages[1]!.parts)).toBe(false);
    expect(visibleFeedMessages(messages).map((entry) => entry.id)).toEqual(['u1', 'a-tool']);
  });
});

describe('AgentFeed empty assistant suppression', () => {
  it('does not render an orphan assistant row for an empty failed assistant message', () => {
    const html = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [
          message('u1', 'user', [{ type: 'text', text: 'Run this' }]),
          message('a-empty', 'assistant', [{ type: 'text', text: '   ' }]),
        ],
      }),
    );

    expect(html).toContain('Run this');
    // Only the user message is rendered — no empty assistant article.
    expect(html.match(/<article/g)).toHaveLength(1);
    expect(html).not.toContain('Mothership');
  });

  it('falls back to the empty state when only an empty assistant message exists', () => {
    const html = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [message('a-empty', 'assistant', [{ type: 'text', text: '' }])],
      }),
    );

    expect(html).toContain('What can I help with?');
    expect(html).not.toContain('Mothership');
  });
});

function toolPart(
  type: string,
  state = 'output-available',
  output: unknown = { ok: true, output: 'ok' },
  input: unknown = {},
): UIMessage['parts'][number] {
  return part({ type: `tool-${type}`, state, output, input });
}

describe('G6 grouped read-only tool calls', () => {
  it('groups two or more consecutive clean completed read-only calls', () => {
    const parts = [
      toolPart('read_file', 'output-available', { ok: true, output: 'a' }, { path: 'README.md' }),
      toolPart('list_files', 'output-available', { ok: true, output: 'b' }, { path: 'src' }),
      toolPart('search_code', 'output-available', { ok: true, output: 'c' }, { query: 'token' }),
    ];

    const groups = groupMessageParts(parts);
    expect(groups).toHaveLength(1);
    expect(groups[0]?.kind).toBe('tool-group');
    if (groups[0]?.kind === 'tool-group') {
      expect(groups[0].parts).toHaveLength(3);
      expect(groups[0].startIndex).toBe(0);
    }
    expect(summarizeToolGroup(parts)).toBe('Explored 3 files & searches');
  });

  it('summarizes read-only batches by tool kind', () => {
    const reads = [toolPart('read_file'), toolPart('read_file'), toolPart('read_file')];
    const explores = [
      toolPart('list_files'),
      toolPart('search_code'),
      toolPart('read_file'),
      toolPart('search_code'),
    ];

    expect(summarizeToolGroup(reads)).toBe('Read 3 files');
    expect(summarizeToolGroup(explores)).toBe('Explored 4 files & searches');
  });

  it('keeps a single read-only call ungrouped', () => {
    const groups = groupMessageParts([toolPart('read_file', 'output-available', { ok: true })]);

    expect(groups).toEqual([expect.objectContaining({ kind: 'part', index: 0 })]);
  });

  it('isolates running, failed, blocked, truncated, mutating and non-tool parts in order', () => {
    const parts = [
      part({ type: 'text', text: 'Looking around' }),
      toolPart('read_file'),
      toolPart('list_files'),
      toolPart('read_file', 'input-available'),
      toolPart('read_file'),
      toolPart('write_file'),
      toolPart('read_file'),
      toolPart('search_code'),
      toolPart('git_diff'),
      toolPart('run_command'),
      toolPart('read_file', 'output-error'),
      toolPart('read_file', 'output-available', { ok: true, blocked: 'nope' }),
      toolPart('read_file', 'output-available', { ok: true, truncated: true }),
      toolPart('read_file', 'output-available', { ok: false }),
      part({ type: 'data-attachment', data: { id: 'att-1', kind: 'text' } }),
      part({ type: 'data-approval-request' }),
    ];

    expect(isGroupableReadOnlyToolPart(toolPart('read_file'))).toBe(true);
    expect(isGroupableReadOnlyToolPart(toolPart('read_file', 'input-streaming'))).toBe(false);
    expect(isGroupableReadOnlyToolPart(toolPart('write_file'))).toBe(false);
    expect(
      isGroupableReadOnlyToolPart(toolPart('read_file', 'output-available', { ok: false })),
    ).toBe(false);

    const groups = groupMessageParts(parts);
    expect(
      groups.map((entry) =>
        entry.kind === 'tool-group'
          ? `group:${entry.parts.length}`
          : `part:${(entry.part as { type: string }).type}`,
      ),
    ).toEqual([
      'part:text',
      'group:2',
      'part:tool-read_file',
      'part:tool-read_file',
      'part:tool-write_file',
      'group:2',
      'part:tool-git_diff',
      'part:tool-run_command',
      'part:tool-read_file',
      'part:tool-read_file',
      'part:tool-read_file',
      'part:tool-read_file',
      'part:data-attachment',
      'part:data-approval-request',
    ]);
  });

  it('renders grouped batches as a collapsed details summary and keeps singles inline', () => {
    const grouped = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [
          message('a-group', 'assistant', [
            toolPart('read_file', 'output-available', { ok: true }, { path: 'README.md' }),
            toolPart('list_files', 'output-available', { ok: true }, { path: 'src' }),
            part({ type: 'text', text: 'Done exploring' }),
          ]),
        ],
      }),
    );

    expect(grouped).toContain('data-tool-group');
    // beUI AgentActivity disclosure: collapsed until opened.
    expect(grouped).toContain('data-state="closed"');
    expect(grouped).toContain('aria-expanded="false"');
    expect(grouped).toContain('Explored 2 files');
    expect(grouped).toContain('README.md');
    expect(grouped).toContain('src');
    expect(grouped).not.toContain('data-state="open"');

    const single = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [
          message('a-single', 'assistant', [
            toolPart('read_file', 'output-available', { ok: true }, { path: 'README.md' }),
          ]),
        ],
      }),
    );

    expect(single).not.toContain('data-tool-group');
    expect(single).toContain('Read file');
    expect(single).toContain('README.md');
  });
});
