import fs from 'node:fs';
import path from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import type { UIMessage } from 'ai';
import { describe, expect, it } from 'vitest';
import { AgentFeed } from '@/components/canvas/AgentFeed';
import { TurnDiffCard } from '@/components/canvas/TurnDiffCard';
import { RevertTurnDialogBody } from '@/components/modals/RevertTurnDialog';
import { ApiClientError, type SessionRunRow, type TurnDiffResult } from '../api';
import {
  canRevertTurn,
  revertErrorMessage,
  revertTurnPayload,
  runIdOfMessage,
  summarizeTurnDiff,
  turnDiffStatusBadge,
  turnSnapshotMap,
  type TurnSnapshotInfo,
} from '../diff-review';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

const info: TurnSnapshotInfo = { runId: 'run_1', turnSnapshotId: 'ts_1', revertedAt: null };

const turnDiff: TurnDiffResult = {
  workspace_id: 'ws_1',
  snapshot_id: 'snap_abc',
  head: 'a1b2c3d',
  branch: 'main',
  clean: false,
  truncated: false,
  bytes: 420,
  files: [
    {
      path: 'a.txt',
      status: 'modified',
      additions: 1,
      deletions: 1,
      collapsed: false,
      hunks: [
        {
          header: '@@ -1 +1 @@',
          lines: [
            { kind: 'del', text: 'alpha' },
            { kind: 'add', text: 'agent' },
          ],
        },
      ],
    },
  ],
  collapsed_files: [
    { path: 'pnpm-lock.yaml', status: 'modified', additions: 40, deletions: 12, collapsed: true },
  ],
  turn_snapshot_id: 'ts_1',
};

function runRow(overrides: Partial<SessionRunRow> = {}): SessionRunRow {
  return {
    id: 'run_1',
    model_id: 'fake-model',
    status: 'completed',
    input_tokens: 20,
    output_tokens: 5,
    cache_read_tokens: 0,
    context_tokens: 25,
    context_limit: 128000,
    tokens_per_sec: 10,
    cost_usd: 0,
    duration_ms: 500,
    error_code: null,
    created_at: '2026-12-19T10:00:00.000Z',
    ...overrides,
  };
}

function assistantMessage(parts: UIMessage['parts'], metadata?: unknown): UIMessage {
  return {
    id: 'm_1',
    role: 'assistant',
    parts,
    ...(metadata !== undefined ? { metadata } : {}),
  } as UIMessage;
}

describe('P2.10 turn snapshot helpers', () => {
  it('maps runs with a snapshot to runId → TurnSnapshotInfo', () => {
    const map = turnSnapshotMap([
      runRow({
        id: 'run_2',
        turn_snapshot_id: 'ts_2',
        turn_reverted_at: '2026-12-19T11:00:00.000Z',
      }),
      runRow({ id: 'run_1', turn_snapshot_id: 'ts_1' }),
      runRow({ id: 'run_chat', turn_snapshot_id: null }),
      runRow({ id: 'run_old' }),
    ]);
    expect(map).toEqual({
      run_2: { runId: 'run_2', turnSnapshotId: 'ts_2', revertedAt: '2026-12-19T11:00:00.000Z' },
      run_1: { runId: 'run_1', turnSnapshotId: 'ts_1', revertedAt: null },
    });
    expect(turnSnapshotMap(null)).toEqual({});
    expect(turnSnapshotMap(undefined)).toEqual({});
  });

  it('resolves the run id from hydrated metadata or the live data-run part', () => {
    expect(
      runIdOfMessage(assistantMessage([{ type: 'text', text: 'hi' }], { run_id: 'run_meta' })),
    ).toBe('run_meta');
    expect(
      runIdOfMessage(
        assistantMessage([
          { type: 'text', text: 'hi' },
          { type: 'data-run', data: { run_id: 'run_live', status: 'running' } },
        ] as UIMessage['parts']),
      ),
    ).toBe('run_live');
    // The last data-run part wins (final status chunk carries the same id).
    expect(
      runIdOfMessage(
        assistantMessage([
          { type: 'data-run', data: { run_id: 'run_a', status: 'running' } },
          { type: 'data-run', data: { run_id: 'run_b', status: 'completed' } },
        ] as UIMessage['parts']),
      ),
    ).toBe('run_b');
    // Hydrated metadata wins over parts.
    expect(
      runIdOfMessage(
        assistantMessage(
          [{ type: 'data-run', data: { run_id: 'run_part' } }] as UIMessage['parts'],
          {
            run_id: 'run_meta',
          },
        ),
      ),
    ).toBe('run_meta');
    expect(runIdOfMessage(assistantMessage([{ type: 'text', text: 'hi' }]))).toBeNull();
    expect(
      runIdOfMessage(assistantMessage([{ type: 'data-run', data: {} }] as UIMessage['parts'])),
    ).toBeNull();
  });

  it('decides when a turn can be reverted and builds the revert body', () => {
    expect(canRevertTurn(info)).toBe(true);
    expect(canRevertTurn({ ...info, revertedAt: '2026-12-19T11:00:00.000Z' })).toBe(false);
    expect(canRevertTurn(null)).toBe(false);
    expect(canRevertTurn(undefined)).toBe(false);
    expect(canRevertTurn({ ...info, turnSnapshotId: '' })).toBe(false);
    expect(revertTurnPayload('ts_1')).toEqual({ turn_snapshot_id: 'ts_1', confirm: true });
  });

  it('summarizes a turn diff including collapsed lockfiles', () => {
    expect(summarizeTurnDiff(turnDiff)).toEqual({
      files: 2,
      additions: 41,
      deletions: 13,
      collapsed: 1,
      truncated: false,
    });
    expect(
      summarizeTurnDiff({ ...turnDiff, files: [], collapsed_files: [], truncated: true }),
    ).toEqual({
      files: 0,
      additions: 0,
      deletions: 0,
      collapsed: 0,
      truncated: true,
    });
    expect(summarizeTurnDiff(null)).toEqual({
      files: 0,
      additions: 0,
      deletions: 0,
      collapsed: 0,
      truncated: false,
    });
  });

  it('maps file statuses to A/M/D badges', () => {
    expect(turnDiffStatusBadge('added')).toBe('A');
    expect(turnDiffStatusBadge('modified')).toBe('M');
    expect(turnDiffStatusBadge('deleted')).toBe('D');
    expect(turnDiffStatusBadge('renamed')).toBe('R');
    expect(turnDiffStatusBadge('weird')).toBe('W');
    expect(turnDiffStatusBadge('')).toBe('?');
  });

  it('turns revert failures into dialog messages', () => {
    expect(
      revertErrorMessage(
        new ApiClientError(
          409,
          { error: { code: 'CONFLICT', message: 'A later turn has run since this snapshot' } },
          'conflict',
        ),
      ),
    ).toBe('A later turn has run since this snapshot');
    expect(revertErrorMessage(new Error('Failed to fetch'))).toBe(
      'Could not revert this turn: Failed to fetch',
    );
    expect(revertErrorMessage('nope')).toBe(
      'Could not revert this turn. Check the connection and try again.',
    );
  });
});

describe('P2.10 RevertTurnDialog states (DESIGN.md §5.4)', () => {
  const body = (overrides: Partial<Parameters<typeof RevertTurnDialogBody>[0]> = {}) =>
    renderToStaticMarkup(
      createElement(RevertTurnDialogBody, {
        reverting: false,
        error: null,
        info,
        filesChanged: 2,
        additions: 41,
        deletions: 13,
        onCancel: () => {},
        onConfirm: () => {},
        ...overrides,
      }),
    );

  it('renders the default confirmation with header, body copy and footer buttons', () => {
    const html = body();
    expect(html).toContain('Revert this turn?');
    expect(html).toContain('restores the working tree and index to the state before this turn');
    expect(html).toContain('2 files');
    expect(html).toContain('+41');
    expect(html).toContain('−13');
    expect(html).toContain('This cannot be undone.');
    expect(html).toContain('<span>Cancel</span>');
    // The confirm button is the beUI StatefulButton: the label rides its
    // sr-only + letter-cascade slots.
    expect(html).toContain('Revert turn');
    expect(html).not.toContain('role="alert"');
    // Bordered header, scrollable body and sidebar footer per DESIGN.md §5.4.
    expect(html).toContain('border-b border-border px-4 py-3');
    expect(html).toContain('border-t border-border bg-sidebar px-4 py-3');
    // Neither button is disabled in the default state.
    expect(html).not.toContain('disabled=""');
  });

  it('renders the loading state: spinner, disabled buttons and repeat submits blocked', () => {
    const html = body({ reverting: true });
    expect(html).toContain('Reverting…');
    expect(html).toContain('animate-spin');
    expect(html).toContain('aria-busy="true"');
    expect(html).toContain('disabled=""');
    expect(html).not.toContain('<span>Revert turn</span>');
  });

  it('renders the error state inline with role="alert" and keeps the dialog open', () => {
    const html = body({ error: 'HEAD has moved since this snapshot was taken' });
    expect(html).toContain('role="alert"');
    expect(html).toContain('HEAD has moved since this snapshot was taken');
    expect(html).toContain('border-error-border bg-error-bg');
    // Still actionable: Cancel and Revert turn remain rendered.
    expect(html).toContain('<span>Cancel</span>');
    expect(html).toContain('Revert turn');
  });

  it('marks an already reverted turn and disables the confirm button', () => {
    const html = body({ info: { ...info, revertedAt: '2026-12-19T11:00:00.000Z' } });
    expect(html).toContain('This turn was already reverted.');
    expect(html).toContain('disabled=""');
  });

  it('disables confirm when there is no snapshot', () => {
    const html = body({
      info: null,
      filesChanged: undefined,
      additions: undefined,
      deletions: undefined,
    });
    expect(html).toContain('disabled=""');
    expect(html).not.toContain('files');
    expect(html).not.toContain('+41');
  });
});

describe('P2.10 TurnDiffCard rendering', () => {
  it('renders the header, loading state and quiet Revert button', () => {
    const html = renderToStaticMarkup(createElement(TurnDiffCard, { workspaceId: 'ws_1', info }));
    expect(html).toContain('aria-label="Changes in this turn"');
    expect(html).toContain('Changes in this turn');
    expect(html).toContain('>Revert</button>');
    expect(html).toContain('aria-expanded="false"');
  });

  it('hides the revert button and shows the Reverted badge once reverted', () => {
    const html = renderToStaticMarkup(
      createElement(TurnDiffCard, {
        workspaceId: 'ws_1',
        info: { ...info, revertedAt: '2026-12-19T11:00:00.000Z' },
      }),
    );
    expect(html).toContain('Reverted');
    expect(html).not.toContain('>Revert</button>');
  });

  it('wires the dialog, turn diff fetch and retry/refresh behaviour', () => {
    const card = source('components/canvas/TurnDiffCard.tsx');
    expect(card).toContain('api.workspaces.turnDiff(workspaceId, info.turnSnapshotId)');
    expect(card).toMatch(/onClick=\{\(\) => setDialogOpen\(true\)\}[\s\S]*?>\s*Revert\s*<\/button>/);
    expect(card).toContain('aria-label="Changes in this turn"');
    expect(card).toContain('Changes in this turn');
    expect(card).toContain('Loading changes…');
    expect(card).toContain('role="alert"');
    expect(card).toContain('Retry');
    expect(card).toContain('No changes in this turn.');
    expect(card).toContain('This turn was reverted.');
    expect(card).toContain('lockfile collapsed');
    expect(card).toContain('This diff is too large to preview here.');
    expect(card).toContain('onReverted?.(result)');
    expect(card).toContain('<RevertTurnDialog');
    expect(card).toContain('setReloadKey((current) => current + 1)');
  });
});

describe('P2.10 RevertTurnDialog wiring', () => {
  it('calls revertTurn, keeps the dialog open on error and guards loading', () => {
    const dialog = source('components/modals/RevertTurnDialog.tsx');
    expect(dialog).toContain('api.workspaces.revertTurn(');
    expect(dialog).toContain('revertTurnPayload(info.turnSnapshotId)');
    expect(dialog).toContain('if (reverting) return;');
    expect(dialog).toContain('if (!workspaceId || !info || reverting) return;');
    expect(dialog).toContain('setError(message)');
    expect(dialog).toContain('onOpenChange(false)');
    expect(dialog).toContain('toast.success(');
    expect(dialog).toContain('toast.error(message)');
    expect(dialog).toContain('role="alert"');
    expect(dialog).toContain('rounded-2xl');
    expect(source('components/ui/dialog.tsx')).toContain('shadow-dialog shadow-highlight');
    // The confirm button is the beUI StatefulButton (loading rolls the label
    // and spins the icon; aria-busy comes from the component).
    expect(dialog).toContain('state={reverting ? \'loading\' : \'idle\'}');
    expect(dialog).toContain('loadingText="Reverting…"');
  });
});

describe('P2.10 AgentFeed + AgentWorkspace wiring', () => {
  const turnSnapshots = { run_1: info };

  it('renders the TurnDiffCard for an assistant message whose run has a snapshot', () => {
    const messages = [
      { id: 'u1', role: 'user', parts: [{ type: 'text', text: 'Edit a.txt' }] },
      assistantMessage([{ type: 'text', text: 'Edited a.txt.' }], { run_id: 'run_1' }),
    ] as UIMessage[];
    const html = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages,
        workspaceId: 'ws_1',
        turnSnapshots,
      }),
    );
    expect(html).toContain('aria-label="Agent conversation"');
    expect(html).toContain('aria-label="Changes in this turn"');
    expect(html).toContain('>Revert</button>');
    // Exactly one card: the user message never gets one.
    expect(html.match(/aria-label="Changes in this turn"/g)).toHaveLength(1);
  });

  it('also renders the card for a live streamed message identified by its data-run part', () => {
    const messages = [
      {
        id: 'u1',
        role: 'user',
        parts: [{ type: 'text', text: 'Edit a.txt' }],
      },
      assistantMessage([
        { type: 'text', text: 'Edited a.txt.' },
        { type: 'data-run', data: { run_id: 'run_1', status: 'completed' } },
      ] as UIMessage['parts']),
    ] as UIMessage[];
    const html = renderToStaticMarkup(
      createElement(AgentFeed, { messages, workspaceId: 'ws_1', turnSnapshots }),
    );
    expect(html).toContain('aria-label="Changes in this turn"');
  });

  it('renders one card per run even when a turn spans several assistant messages', () => {
    const messages = [
      { id: 'u1', role: 'user', parts: [{ type: 'text', text: 'Edit a.txt' }] },
      assistantMessage(
        [
          {
            type: 'tool-write_file',
            toolCallId: 'c1',
            state: 'output-available',
            input: { path: 'a.txt' },
            output: { ok: true, output: 'ok' },
          },
        ] as UIMessage['parts'],
        { run_id: 'run_1' },
      ),
      assistantMessage([{ type: 'text', text: 'Edited a.txt.' }], { run_id: 'run_1' }),
    ] as UIMessage[];
    const html = renderToStaticMarkup(
      createElement(AgentFeed, { messages, workspaceId: 'ws_1', turnSnapshots }),
    );
    expect(html.match(/aria-label="Changes in this turn"/g)).toHaveLength(1);
  });

  it('shows no turn card without a snapshot, in Chat Mode, or without a workspace', () => {
    const messages = [
      { id: 'u1', role: 'user', parts: [{ type: 'text', text: 'hi' }] },
      assistantMessage([{ type: 'text', text: 'Hello.' }], { run_id: 'run_1' }),
    ] as UIMessage[];
    expect(
      renderToStaticMarkup(
        createElement(AgentFeed, { messages, workspaceId: 'ws_1', turnSnapshots: {} }),
      ),
    ).not.toContain('Changes in this turn');
    expect(
      renderToStaticMarkup(
        createElement(AgentFeed, { messages, workspaceId: 'ws_1', turnSnapshots, chatMode: true }),
      ),
    ).not.toContain('Changes in this turn');
    expect(
      renderToStaticMarkup(
        createElement(AgentFeed, { messages, workspaceId: null, turnSnapshots }),
      ),
    ).not.toContain('Changes in this turn');
    expect(renderToStaticMarkup(createElement(AgentFeed, { messages }))).not.toContain(
      'Changes in this turn',
    );
  });

  it('AgentFeed reads the run id and renders TurnDiffCard with the revert callback', () => {
    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain("import { TurnDiffCard } from '@/components/canvas/TurnDiffCard'");
    expect(feed).toContain('runIdOfMessage(message)');
    expect(feed).toContain('turnSnapshots?.[turnRunId]');
    expect(feed).toContain('<TurnDiffCard');
    expect(feed).toContain('onReverted={onTurnReverted}');
    expect(feed).toContain('!isUser && workspaceId && !chatMode && turnInfo');
  });

  it('AgentWorkspace carries run_id into messages, maps turn snapshots and refreshes after revert', () => {
    const ws = source('components/canvas/AgentWorkspace.tsx');
    expect(ws).toContain('run_id?: string | null;');
    // run_id (and the reply's created_at for the action row) ride in metadata.
    expect(ws).toContain('if (row.run_id) metadata.run_id = row.run_id;');
    expect(ws).toContain('if (row.created_at) metadata.created_at = row.created_at;');
    expect(ws).toContain('turnSnapshots: turnSnapshotMap(detail.runs),');
    expect(ws).toContain('setTurnSnapshots(turnSnapshotMap(detail.runs));');
    expect(ws).toContain('handleTurnReverted');
    expect(ws).toContain('info.turnSnapshotId === result.turn_snapshot_id');
    expect(ws).toContain('revertedAt: result.reverted_at');
    expect(ws).toContain('turnSnapshots={turnSnapshots}');
    expect(ws).toContain('onTurnReverted={handleTurnReverted}');
    expect(ws).toContain('workspaceId={isChatMode ? null : (activeWorkspace?.id ?? null)}');
  });

  it('the API client exposes the P2.9 endpoints with the documented shapes', () => {
    const apiSrc = source('lib/api.ts');
    expect(apiSrc).toContain('turn_snapshot_id?: string | null;');
    expect(apiSrc).toContain('turn_reverted_at?: string | null;');
    expect(apiSrc).toContain('run_id?: string | null;');
    expect(apiSrc).toContain('/workspaces/${encodeURIComponent(id)}/diff?turn_snapshot_id=');
    expect(apiSrc).toContain('/workspaces/${encodeURIComponent(id)}/revert`, input)');
    expect(apiSrc).toContain('export interface TurnDiffResult');
    expect(apiSrc).toContain('export interface RevertTurnResult');
  });
});
