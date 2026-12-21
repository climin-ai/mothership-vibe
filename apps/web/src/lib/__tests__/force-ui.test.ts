import fs from 'node:fs';
import path from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  ApiClientError,
  api,
  type ForceBoardEntryDto,
  type ForceDiffsResult,
  type ForceMemberDto,
  type ForceRunDto,
} from '../api';
import { loadBootstrap, resetBootstrapForTests } from '../bootstrap';
import { SLASH_COMMANDS, filterSlashCommands } from '../composer-menus';
import { ForceStreamParser, parseForceStreamEvent } from '../force-stream';
import {
  FORCE_DEFAULT_MAX_TURNS,
  FORCE_DEFAULT_WALL_CLOCK_SECONDS,
  FORCE_DEFAULT_WORKERS,
  applyMemberEvent,
  applyTaskEvent,
  applyWorkerRows,
  boardEntryFromRow,
  clampMaxTurns,
  clampWorkerCount,
  filterBoardEntries,
  findWorkerDiff,
  forceBudgetPercent,
  forceBudgetWarning,
  forceElapsedSeconds,
  forceGoalFromInput,
  forceIndicatorLabel,
  forceLaunchDisabledReason,
  forceMemberDotClass,
  forceMemberRoleLabel,
  forceMemberStatusLabel,
  forceRunStatusLabel,
  forceVerdictLabel,
  forceStatusCounts,
  forceStatusLine,
  formatDuration,
  formatTimeUTC,
  formatTokens,
  mentionGraph,
  mentionSegments,
  parseApplyConflicts,
  upsertBoardEntry,
  workerDiffSummary,
} from '../force-ui';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

function member(overrides: Partial<ForceMemberDto> = {}): ForceMemberDto {
  return {
    id: 'fm_1',
    force_run_id: 'fr_1',
    session_id: 'sess_1',
    name: 'private-1',
    role: 'private',
    status: 'working',
    branch_name: 'vibe/force-fr_1/private-1',
    worktree_path: '/data/force/fr_1/worktrees/private-1',
    tokens_used: 120,
    cost_usd: 0,
    turns_used: 1,
    error_code: null,
    finished_at: null,
    created_at: '2026-12-19T12:00:00.000Z',
    updated_at: '2026-12-19T12:00:00.000Z',
    ...overrides,
  };
}

function run(overrides: Partial<ForceRunDto> = {}): ForceRunDto {
  return {
    id: 'fr_1',
    workspace_id: 'ws_1',
    coordinator_session_id: 'sess_c',
    title: 'Add retry logic',
    goal: 'Add retry logic to the client',
    status: 'running',
    worker_count: 2,
    max_turns_per_worker: 20,
    wall_clock_seconds: 1800,
    token_ceiling: 1_000_000,
    tokens_used: 250_000,
    cost_usd: 0,
    error_code: null,
    verdict: null,
    started_at: '2026-12-19T12:00:00.000Z',
    finished_at: null,
    created_at: '2026-12-19T12:00:00.000Z',
    updated_at: '2026-12-19T12:00:00.000Z',
    members: [
      member({
        id: 'fm_c',
        name: 'major',
        role: 'major',
        status: 'waiting',
        branch_name: null,
        worktree_path: null,
        tokens_used: 40,
      }),
      member({
        id: 'fm_cap',
        name: 'captain',
        role: 'captain',
        status: 'idle',
        branch_name: null,
        worktree_path: null,
        tokens_used: 0,
      }),
      member({ id: 'fm_w1', name: 'private-1', status: 'working', tokens_used: 120 }),
      member({
        id: 'fm_w2',
        name: 'private-2',
        status: 'done',
        tokens_used: 90,
        finished_at: '2026-12-19T12:01:00.000Z',
      }),
    ],
    tasks: [],
    ...overrides,
  };
}

function entry(overrides: Partial<ForceBoardEntryDto> = {}): ForceBoardEntryDto {
  return {
    id: 'fb_1',
    seq: 1,
    agent: 'private-1',
    channel: 'DEFAULT',
    mentions: ['major'],
    text: '@major wrote private-1.txt',
    created_at: '2026-12-19T12:00:30.000Z',
    ...overrides,
  };
}

function diffs(): ForceDiffsResult {
  return {
    workers: [
      {
        member_id: 'fm_w1',
        name: 'private-1',
        branch_name: 'vibe/force-fr_1/private-1',
        files_changed: 1,
        additions: 1,
        deletions: 0,
        diff: {
          snapshot_id: 'snap_a',
          files: [
            {
              path: 'private-1.txt',
              status: 'added',
              additions: 1,
              deletions: 0,
              collapsed: false,
            },
          ],
        },
      },
      {
        member_id: 'fm_w2',
        name: 'private-2',
        branch_name: 'vibe/force-fr_1/private-2',
        files_changed: 0,
        additions: 0,
        deletions: 0,
        diff: { snapshot_id: 'snap_b', files: [] },
      },
    ],
    merged: { files_changed: 1, additions: 1, deletions: 0, conflicts: [] },
  };
}

describe('force-ui helpers', () => {
  it('clamps worker count and max turns', () => {
    expect(clampWorkerCount(0)).toBe(1);
    expect(clampWorkerCount(9)).toBe(8);
    expect(clampWorkerCount(4)).toBe(4);
    expect(clampWorkerCount(Number.NaN)).toBe(FORCE_DEFAULT_WORKERS);
    expect(clampMaxTurns(0)).toBe(1);
    expect(clampMaxTurns(999)).toBe(200);
    expect(clampMaxTurns(Number.NaN)).toBe(FORCE_DEFAULT_MAX_TURNS);
  });

  it('explains why Force mode cannot launch', () => {
    expect(forceLaunchDisabledReason(null)).toBe('Open a folder to launch a Force run.');
    expect(forceLaunchDisabledReason({ is_git_repo: false })).toBe(
      'Force mode needs a git repository',
    );
    expect(forceLaunchDisabledReason({ is_git_repo: true })).toBeNull();
  });

  it('extracts the Force goal from Force mode or /force <goal>', () => {
    expect(forceGoalFromInput('force', '  Add retry logic  ')).toBe('Add retry logic');
    expect(forceGoalFromInput('build', '/force Add retry logic')).toBe('Add retry logic');
    expect(forceGoalFromInput('build', '/FORCE   fix   the build ')).toBe('fix   the build');
    expect(forceGoalFromInput('force', '   ')).toBe('');
    expect(forceGoalFromInput('build', '/force')).toBe('');
    expect(forceGoalFromInput('build', '/next')).toBeNull();
    expect(forceGoalFromInput('build', 'fix the build')).toBeNull();
  });

  it('derives role labels, verdict labels, status labels, dots and counts', () => {
    expect(forceMemberRoleLabel('major')).toBe('Major');
    expect(forceMemberRoleLabel('captain')).toBe('Captain');
    expect(forceMemberRoleLabel('private')).toBe('Private');
    expect(forceMemberRoleLabel('unknown')).toBe('unknown');
    expect(forceVerdictLabel('pass')).toBe('PASS');
    expect(forceVerdictLabel('fail')).toBe('FAIL');
    expect(forceVerdictLabel(null)).toBeNull();
    expect(forceVerdictLabel(undefined)).toBeNull();
    expect(forceMemberStatusLabel('working')).toBe('Working');
    expect(forceMemberStatusLabel('done')).toBe('Done');
    expect(forceRunStatusLabel('planning')).toBe('Planning');
    expect(forceRunStatusLabel('completed')).toBe('Completed');
    expect(forceMemberDotClass('working')).toBe('bg-primary');
    expect(forceMemberDotClass('failed')).toBe('bg-error-text');
    expect(forceMemberDotClass('done')).toBe('bg-success-text');
    expect(forceMemberDotClass('waiting')).toBe('bg-warning-text');
    expect(forceMemberDotClass('idle')).toBe('bg-muted-foreground');
    expect(forceStatusCounts(run().members)).toEqual({
      total: 4,
      idle: 1,
      working: 1,
      waiting: 1,
      done: 1,
      failed: 0,
      stopped: 0,
    });
    expect(forceStatusCounts(undefined).total).toBe(0);
  });

  it('labels the main-header indicator and status strip for active runs only', () => {
    expect(forceIndicatorLabel(run())).toBe('Force · 1 working');
    expect(forceIndicatorLabel(run({ status: 'planning' }))).toBe('Force · planning');
    expect(
      forceIndicatorLabel(
        run({
          members: [
            member({ status: 'done' }),
            member({ id: 'fm_2', name: 'private-2', status: 'done' }),
          ],
        }),
      ),
    ).toBe('Force · planning');
    expect(forceIndicatorLabel(run({ status: 'completed' }))).toBeNull();
    expect(forceIndicatorLabel(null)).toBeNull();

    expect(forceStatusLine(run())).toBe('Force: 1 working · 1 done');
    expect(forceStatusLine(run({ status: 'planning' }))).toBe('Force: planning');
    expect(forceStatusLine(run({ status: 'completed' }))).toBeNull();
    expect(forceStatusLine(null)).toBeNull();
  });

  it('computes the budget readout and 80% warning', () => {
    expect(forceBudgetPercent({ tokens_used: 500, token_ceiling: 1000 })).toBe(50);
    expect(forceBudgetPercent({ tokens_used: 1500, token_ceiling: 1000 })).toBe(100);
    expect(forceBudgetPercent({ tokens_used: 10, token_ceiling: 0 })).toBe(0);
    expect(forceBudgetWarning({ tokens_used: 799, token_ceiling: 1000 })).toBe(false);
    expect(forceBudgetWarning({ tokens_used: 800, token_ceiling: 1000 })).toBe(true);
    expect(forceBudgetWarning({ tokens_used: 0, token_ceiling: 0 })).toBe(false);
  });

  it('formats elapsed time, durations, tokens and UTC clock times', () => {
    const now = Date.parse('2026-12-19T12:01:20.000Z');
    expect(forceElapsedSeconds(run(), now)).toBe(80);
    expect(
      forceElapsedSeconds(run({ started_at: null, finished_at: '2026-12-19T12:00:45.000Z' }), now),
    ).toBe(45);
    expect(forceElapsedSeconds(run({ started_at: null, created_at: 'not-a-date' }), now)).toBe(0);
    expect(formatDuration(45)).toBe('45s');
    expect(formatDuration(80)).toBe('1m 20s');
    expect(formatDuration(3720)).toBe('1h 02m');
    expect(formatDuration(-5)).toBe('0s');
    expect(formatTokens(1234567)).toBe('1,234,567');
    expect(formatTokens(2_000_000)).toBe('2,000,000');
    expect(formatDuration(FORCE_DEFAULT_WALL_CLOCK_SECONDS)).toBe('30m 00s');
    expect(formatTimeUTC('2026-12-19T12:00:30.000Z')).toBe('12:00');
    expect(formatTimeUTC(null)).toBe('');
  });

  it('summarizes private diffs', () => {
    expect(workerDiffSummary(diffs().workers[0])).toBe('1 file +1 −0');
    expect(workerDiffSummary(undefined)).toBe('—');
    expect(findWorkerDiff(diffs(), 'fm_w1')?.name).toBe('private-1');
    expect(findWorkerDiff(null, 'fm_w1')).toBeUndefined();
  });

  it('splits board text into plain and mention segments', () => {
    expect(mentionSegments('@major wrote private-1.txt', ['major'])).toEqual([
      { text: '@major', mention: true },
      { text: ' wrote private-1.txt', mention: false },
    ]);
    expect(mentionSegments('ping @all: standup', ['private-1'])).toEqual([
      { text: 'ping ', mention: false },
      { text: '@all', mention: true },
      { text: ': standup', mention: false },
    ]);
    // Emails and unknown names stay plain text when a mention list is known.
    expect(mentionSegments('mail foo@major.com or @private-9', ['major'])).toEqual([
      { text: 'mail foo@major.com or @private-9', mention: false },
    ]);
    // With no mention list, every @token is chipped.
    expect(mentionSegments('hi @private-2', [])).toEqual([
      { text: 'hi ', mention: false },
      { text: '@private-2', mention: true },
    ]);
  });

  it('builds the mention graph line and filters the board by channel', () => {
    expect(mentionGraph([entry(), entry({ agent: 'major', mentions: ['all'] })])).toBe(
      '@private-1 → @major · @major → @all',
    );
    expect(mentionGraph([entry({ mentions: [] })])).toBe('');
    const entries = [
      entry({ id: 'fb_1', seq: 1, channel: 'DEFAULT' }),
      entry({ id: 'fb_2', seq: 2, channel: 'TOPIC' }),
      entry({ id: 'fb_3', seq: 3, channel: 'ALL' }),
    ];
    expect(filterBoardEntries(entries, 'ALL').map((e) => e.seq)).toEqual([1, 2, 3]);
    expect(filterBoardEntries(entries, 'DEFAULT').map((e) => e.seq)).toEqual([1]);
    expect(filterBoardEntries(entries, 'TOPIC').map((e) => e.seq)).toEqual([2]);
  });

  it('upserts board entries by seq and applies stream events to the run', () => {
    let board = [entry({ id: 'fb_1', seq: 1 })];
    board = upsertBoardEntry(board, entry({ id: 'fb_3', seq: 3 }));
    board = upsertBoardEntry(board, entry({ id: 'fb_2', seq: 2 }));
    expect(board.map((e) => e.seq)).toEqual([1, 2, 3]);
    // Same seq replaces instead of duplicating.
    board = upsertBoardEntry(board, entry({ id: 'fb_2b', seq: 2, text: 'updated' }));
    expect(board).toHaveLength(3);
    expect(board.find((e) => e.seq === 2)?.text).toBe('updated');

    const updatedMember = applyMemberEvent(run(), {
      id: 'fm_w1',
      name: 'private-1',
      role: 'private',
      status: 'done',
      tokens_used: 150,
      cost_usd: 0,
      turns_used: 1,
    });
    const w1 = updatedMember.members?.find((m) => m.id === 'fm_w1');
    expect(w1?.status).toBe('done');
    expect(w1?.tokens_used).toBe(150);
    expect(w1?.branch_name).toBe('vibe/force-fr_1/private-1');
    // A member event for an unknown id (e.g. the captain) is appended with the
    // role from the event and `private` as the fallback role.
    const withCaptain = applyMemberEvent(run(), {
      id: 'fm_cap',
      name: 'captain',
      role: 'captain',
      status: 'working',
    });
    expect(withCaptain.members?.find((m) => m.id === 'fm_cap')).toMatchObject({
      name: 'captain',
      role: 'captain',
      status: 'working',
      branch_name: null,
    });
    const appended = applyMemberEvent(run(), { id: 'fm_new', name: 'private-3', status: 'idle' });
    expect(appended.members?.find((m) => m.id === 'fm_new')?.role).toBe('private');

    const withTask = applyTaskEvent(run(), {
      id: 'ft_1',
      title: 'Add retry helper',
      status: 'claimed',
      claimed_by_member_id: 'fm_w1',
    });
    expect(withTask.tasks).toEqual([
      expect.objectContaining({
        id: 'ft_1',
        title: 'Add retry helper',
        status: 'claimed',
        claimed_by_member_id: 'fm_w1',
      }),
    ]);
    const doneTask = applyTaskEvent(withTask, {
      id: 'ft_1',
      title: 'Add retry helper',
      status: 'done',
    });
    expect(doneTask.tasks?.[0]?.status).toBe('done');
    expect(doneTask.tasks?.[0]?.claimed_by_member_id).toBe('fm_w1');
  });

  it('parses the 409 conflict report from apply errors', () => {
    const conflictError = new ApiClientError(
      409,
      {
        error: {
          code: 'CONFLICT',
          message: 'Selected privates conflict on 1 path(s); nothing was applied',
          details: { conflicts: [{ path: 'a.txt', members: ['fm_w1', 'fm_w2'] }] },
        },
      },
      'conflict',
    );
    expect(parseApplyConflicts(conflictError)).toEqual([
      { path: 'a.txt', members: ['fm_w1', 'fm_w2'] },
    ]);
    expect(
      parseApplyConflicts(
        new ApiClientError(409, { error: { code: 'CONFLICT', message: 'dirty' } }, 'x'),
      ),
    ).toBeNull();
    expect(
      parseApplyConflicts(
        new ApiClientError(422, { error: { code: 'UNPROCESSABLE', message: 'no commits' } }, 'x'),
      ),
    ).toBeNull();
    expect(parseApplyConflicts(new Error('boom'))).toBeNull();
  });

  it('converts GET /force/{id}/board rows to feed entries', () => {
    expect(
      boardEntryFromRow({
        id: 'fb_1',
        seq: 3,
        agent: 'private-1',
        channel: 'DEFAULT',
        mentions_json: '["major","all"]',
        text: '@major hi @all',
        created_at: '2026-12-19T12:00:30.000Z',
      }),
    ).toEqual({
      id: 'fb_1',
      seq: 3,
      agent: 'private-1',
      channel: 'DEFAULT',
      mentions: ['major', 'all'],
      text: '@major hi @all',
      created_at: '2026-12-19T12:00:30.000Z',
    });
    expect(
      boardEntryFromRow({
        id: 'fb_2',
        seq: 4,
        agent: 'user',
        channel: 'TOPIC',
        mentions_json: 'not json',
        text: 'hi',
        created_at: '2026-12-19T12:00:31.000Z',
      }).mentions,
    ).toEqual([]);
  });

  it('builds apply dialog rows with change flags (privates only)', () => {
    const rows = applyWorkerRows(run(), diffs());
    expect(rows).toHaveLength(2);
    expect(rows.map((row) => row.name)).toEqual(['private-1', 'private-2']);
    expect(rows[0]).toMatchObject({
      workerId: 'fm_w1',
      name: 'private-1',
      filesChanged: 1,
      additions: 1,
      hasChanges: true,
    });
    expect(rows[1]).toMatchObject({
      workerId: 'fm_w2',
      name: 'private-2',
      filesChanged: 0,
      hasChanges: false,
    });
    // The major and the captain have no branch and are never apply rows.
    expect(rows.some((row) => row.member.role !== 'private')).toBe(false);
    expect(applyWorkerRows(null, null)).toEqual([]);
  });
});

describe('Force SSE parser', () => {
  it('parses events split across chunks, heartbeats and CRLF', () => {
    const parser = new ForceStreamParser();
    expect(parser.push('event: run\ndata: {"id":"fr_1","sta')).toEqual([]);
    const events = parser.push(
      'tus":"planning"}\r\n\r\n: ping\n\nevent: member\ndata: {"id":"fm_1","name":"private-1","status":"working"}\n\n',
    );
    expect(events).toEqual([
      { event: 'run', data: '{"id":"fr_1","status":"planning"}' },
      { event: 'member', data: '{"id":"fm_1","name":"private-1","status":"working"}' },
    ]);
    expect(parseForceStreamEvent(events[0]!)).toEqual({
      type: 'run',
      data: { id: 'fr_1', status: 'planning' },
    });
    expect(parseForceStreamEvent(events[1]!)?.type).toBe('member');
  });

  it('joins multi-line data, flushes a trailing event and rejects bad payloads', () => {
    const parser = new ForceStreamParser();
    const events = parser.push('event: board\ndata: {"seq":1,\ndata: "text":"hi"}\n\n');
    expect(events).toEqual([{ event: 'board', data: '{"seq":1,\n"text":"hi"}' }]);
    expect(parseForceStreamEvent(events[0]!)).toEqual({
      type: 'board',
      data: { seq: 1, text: 'hi' },
    });

    const tail = new ForceStreamParser();
    expect(tail.push('event: budget\ndata: {"tokens_used":900}')).toEqual([]);
    expect(tail.flush()).toEqual([{ event: 'budget', data: '{"tokens_used":900}' }]);

    expect(parseForceStreamEvent({ event: 'unknown', data: '{}' })).toBeNull();
    expect(parseForceStreamEvent({ event: 'run', data: 'not json' })).toBeNull();
    expect(parseForceStreamEvent({ event: 'run', data: 'null' })).toBeNull();
    expect(parseForceStreamEvent({ event: 'run', data: '[]' })).toBeNull();
    expect(parseForceStreamEvent({ event: 'run', data: '' })).toBeNull();
  });
});

describe('api.force adapter (P5.7)', () => {
  const g = globalThis as unknown as { window?: Record<string, unknown>; fetch?: unknown };

  afterEach(() => {
    resetBootstrapForTests();
    delete g.window;
    vi.unstubAllGlobals();
  });

  async function useTauriBootstrap(): Promise<void> {
    g.window = {
      __TAURI_INTERNALS__: {
        invoke: vi.fn().mockResolvedValue({
          apiBaseUrl: 'http://127.0.0.1:47613',
          token: 'tok-123',
          dataDir: '/home/u/.local/share/mothership-vibe',
        }),
      },
    };
    await loadBootstrap();
  }

  it('posts launch/message/stop/apply with the bearer token and reads list/get/diffs/delete', async () => {
    await useTauriBootstrap();
    const calls: Array<{ url: string; method: string; body: unknown; auth: string | null }> = [];
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const headers = new Headers(init?.headers);
        let body: unknown;
        if (typeof init?.body === 'string') body = JSON.parse(init.body);
        calls.push({
          url: String(input),
          method: init?.method ?? 'GET',
          body,
          auth: headers.get('authorization'),
        });
        return new Response(JSON.stringify({ items: [], id: 'fr_1' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }),
    );

    await api.force.launch({ workspace_id: 'ws_1', goal: 'Ship it', worker_count: 2 });
    await api.force.list({ workspace_id: 'ws_1', status: 'running', limit: 10 });
    await api.force.get('fr_1');
    await api.force.message('fr_1', { to: 'private-1', text: 'Focus' });
    await api.force.stop('fr_1');
    await api.force.stop('fr_1', 'fm_w1');
    await api.force.diffs('fr_1');
    await api.force.apply('fr_1', ['fm_w1', 'fm_w2']);
    await api.force.board('fr_1', {
      channel: 'DEFAULT',
      agent: 'private-1',
      since_seq: 2,
      limit: 10,
      cursor: 'c1',
    });
    await api.force.tasks('fr_1');
    await api.force.remove('fr_1');

    expect(calls.map((c) => `${c.method} ${c.url.replace('http://127.0.0.1:47613', '')}`)).toEqual([
      'POST /api/v1/force',
      'GET /api/v1/force?workspace_id=ws_1&status=running&limit=10',
      'GET /api/v1/force/fr_1',
      'POST /api/v1/force/fr_1/message',
      'POST /api/v1/force/fr_1/stop',
      'POST /api/v1/force/fr_1/stop',
      'GET /api/v1/force/fr_1/diffs',
      'POST /api/v1/force/fr_1/apply',
      'GET /api/v1/force/fr_1/board?channel=DEFAULT&agent=private-1&since_seq=2&limit=10&cursor=c1',
      'GET /api/v1/force/fr_1/tasks',
      'DELETE /api/v1/force/fr_1',
    ]);
    expect(calls.every((c) => c.auth === 'Bearer tok-123')).toBe(true);
    expect(calls[0]?.body).toEqual({ workspace_id: 'ws_1', goal: 'Ship it', worker_count: 2 });
    expect(calls[3]?.body).toEqual({ to: 'private-1', text: 'Focus' });
    expect(calls[4]?.body).toEqual({});
    expect(calls[5]?.body).toEqual({ member_id: 'fm_w1' });
    expect(calls[7]?.body).toEqual({ worker_ids: ['fm_w1', 'fm_w2'] });
  });

  it('streams SSE events from the fetch body and resolves when the stream closes', async () => {
    await useTauriBootstrap();
    const encoder = new TextEncoder();
    const chunks = [
      'event: run\ndata: {"id":"fr_1","status":"running"}\n\n',
      'event: member\ndata: {"id":"fm_w1","name":"private-1","status":"working"}\n\nevent: board\ndata: {"id":"fb_1","seq":1,"agent":"private-1","channel":"DEFAULT","mentions":[],"text":"hi","created_at":"2026-12-19T12:00:00.000Z"}\n\n',
      ': ping\n\nevent: run\ndata: {"id":"fr_1","status":"completed","finished_at":"2026-12-19T12:01:00.000Z"}\n\n',
    ];
    let capturedUrl = '';
    let acceptHeader: string | null = null;
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        capturedUrl = String(input);
        acceptHeader = new Headers(init?.headers).get('accept');
        const stream = new ReadableStream<Uint8Array>({
          start(controller) {
            for (const chunk of chunks) controller.enqueue(encoder.encode(chunk));
            controller.close();
          },
        });
        return new Response(stream, {
          status: 200,
          headers: { 'Content-Type': 'text/event-stream' },
        });
      }),
    );
    const events: Array<{ type: string; data: unknown }> = [];
    await api.force.stream('fr_1', { onEvent: (event) => events.push(event) });
    expect(capturedUrl).toBe('http://127.0.0.1:47613/api/v1/force/fr_1/stream');
    expect(acceptHeader).toBe('text/event-stream');
    expect(events.map((e) => e.type)).toEqual(['run', 'member', 'board', 'run']);
    expect(events[3]?.data).toEqual({
      id: 'fr_1',
      status: 'completed',
      finished_at: '2026-12-19T12:01:00.000Z',
    });
  });

  it('rejects a non-2xx stream with ApiClientError and ignores aborts', async () => {
    await useTauriBootstrap();
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({ error: { code: 'NOT_FOUND', message: 'Force run not found' } }),
            {
              status: 404,
              headers: { 'Content-Type': 'application/json' },
            },
          ),
      ),
    );
    await expect(
      api.force.stream('fr_missing', { onEvent: () => undefined }),
    ).rejects.toMatchObject({
      status: 404,
      code: 'NOT_FOUND',
      message: 'Force run not found',
    });

    const controller = new AbortController();
    controller.abort();
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => {
        throw new DOMException('Aborted', 'AbortError');
      }),
    );
    await expect(
      api.force.stream('fr_1', { onEvent: () => undefined, signal: controller.signal }),
    ).resolves.toBeUndefined();
  });
});

describe('P5.7 Force UI source contracts', () => {
  it('ships the Force store with SSE streaming and every Force action', () => {
    const store = source('store/force-store.tsx');
    for (const snippet of [
      'export function ForceProvider',
      'export function useForceStore',
      'api.force.stream(',
      'api.force.launch(',
      'api.force.get(',
      'api.force.list(',
      'api.force.message(',
      'api.force.stop(',
      'api.force.diffs(',
      'api.force.apply(',
      'api.force.remove(',
      "case 'run':",
      "case 'member':",
      "case 'board':",
      "case 'task':",
      "case 'budget':",
      "openInspector('force')",
      'notifyForceFinished(',
      'refreshDiff()',
      'forceModeRequest',
      'requestForceMode',
    ]) {
      expect(store).toContain(snippet);
    }
    const notifications = source('lib/notifications.ts');
    expect(notifications).toContain('notifyForceFinished');
    expect(notifications).toContain("'Force finished'");
  });

  it('wires the composer Force mode, launch row and /force command', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    for (const snippet of [
      'ForceLaunchRow',
      'ComposerForceConfig',
      "mode === 'force'",
      'aria-label="Launch force"',
      "'Launching…' : 'Launch force'",
      "'Describe what you want the team to do…'",
    ]) {
      expect(composer).toContain(snippet);
    }
    const row = source('components/composer/ForceLaunchRow.tsx');
    for (const snippet of [
      'data-force-launch-row',
      'aria-label="Fewer privates"',
      'aria-label="More privates"',
      'aria-label="Max turns per private"',
      'Privates: ${workerCount}',
      'captain verifies',
      'wall clock',
      'tokens',
      'disabledReason',
    ]) {
      expect(row).toContain(snippet);
    }
    expect(SLASH_COMMANDS.map((entry) => entry.command)).toContain('/force');
    expect(filterSlashCommands('for', true).map((entry) => entry.command)).toContain('/force');
    expect(filterSlashCommands('for', false).map((entry) => entry.command)).toContain('/force');
  });

  it('wires AgentWorkspace launch, the canvas summary card and the palette action', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    for (const snippet of [
      'ForceSummaryCard',
      'forceGoalFromInput',
      'forceLaunchDisabledReason',
      'force.launch(',
      'worker_count: clampWorkerCount(forceWorkerCount)',
      'max_turns_per_worker: clampMaxTurns(forceMaxTurns)',
      'launching: force.launching',
      'forceModeRequest',
      "setMode('force')",
    ]) {
      expect(workspace).toContain(snippet);
    }
    const summary = source('components/canvas/ForceSummaryCard.tsx');
    for (const snippet of [
      'data-force-summary="running"',
      'data-force-summary="complete"',
      'Force complete ·',
      'Force running ·',
      'Review &amp; apply',
      'Open Force panel',
      'applyWorkerRows',
      'data-force-verdict={run.verdict}',
      'Captain: {forceVerdictLabel(run.verdict)}',
      'aria-label="Private diffs"',
    ]) {
      expect(summary).toContain(snippet);
    }
    const page = source('pages/WorkspacePage.tsx');
    for (const snippet of [
      'ForceProvider',
      'StopForceDialog',
      'ApplyWorkersDialog',
      'requestForceMode()',
      "addEventListener('vibe:launch-force'",
      "setAppMode('code')",
    ]) {
      expect(page).toContain(snippet);
    }
  });

  it('renders the Force panel: roster, board, channels, mention graph, budgets and actions', () => {
    const panel = source('components/inspector/ForcePanel.tsx');
    for (const snippet of [
      'data-force-panel',
      'Force · {run.title}',
      'Stop force',
      'openStopDialog',
      'Read-only · finished',
      'aria-label="Budgets"',
      'tokens',
      '80% budget used',
      'Budget reached',
      'aria-label="Roster"',
      'aria-live="polite"',
      'data-force-member={member.name}',
      'forceMemberRoleLabel(member.role)',
      'data-force-verdict={run.verdict}',
      'Captain: {forceVerdictLabel(run.verdict)}',
      'aria-label="Private diffs"',
      'Message',
      'Stop',
      'Message ${member.name}',
      'Enter sends · Shift+Enter newline',
      'aria-label="Channel filter"',
      'aria-label="Mention graph"',
      'aria-label="Board feed"',
      'No board messages yet.',
      'Delete run',
      'diff loading…',
      '<table',
      'Agent',
      'Tokens',
      // Continuous work: a stopped/failed run offers Continue (resume with the
      // same roster, branches and tasks), and the readout says unlimited.
      'data-force-continue',
      'Provider limit reached — continue when it resets',
      'tokens · unlimited',
    ]) {
      expect(panel).toContain(snippet);
    }
    // P5.8: the panel is read-only for finished runs — run-control actions are
    // gated behind `!readOnly`, and apply lives on the canvas summary card.
    expect(panel).toContain('const readOnly = !active;');
    expect(panel).toContain('{!readOnly ? (');
    expect(panel).toContain('data-force-readonly');
    expect(panel).toContain('Read-only · finished');
    expect(panel).toContain('formatRelativeTime(run.finished_at ?? run.updated_at)');
    expect(panel).not.toContain('Review &amp; apply');
    expect(panel).not.toContain('openApplyDialog');
    expect(panel).toContain('Delete Force run?');
    expect(panel).toContain("deleting ? 'Deleting…' : 'Delete run'");
    expect(panel).toContain('deleteRun(runId)');
  });

  it('lists Force runs in the rail and re-opens them read-only (P5.8)', () => {
    const rail = source('components/layout/RailPanel.tsx');
    for (const snippet of [
      'useForceStore',
      'runs: forceRuns',
      'selectRun: selectForceRun',
      'forceRunDotClass(forceRun.status)',
      'forceRunStatusLabel(forceRun.status)',
      'data-force-run={forceRun.id}',
      'aria-label="Force runs"',
      'selectForceRun(forceRun.id)',
      "openInspector('force')",
      'formatRelativeTime(finishedAt)',
    ]) {
      expect(rail).toContain(snippet);
    }
    expect(rail).not.toContain('forceSessions');
    const store = source('store/force-store.tsx');
    expect(store).toContain('api.force.board(runId, { limit: 500 })');
    expect(store).toContain('boardEntryFromRow');
    expect(store).toContain('// P5.8: a finished run re-opens read-only');
  });

  it('ships the Stop force and Apply selected workers dialogs', () => {
    const stop = source('components/modals/StopForceDialog.tsx');
    for (const snippet of [
      'Stop force?',
      'aria-label="Active members"',
      'cancels every running private and the captain',
      'Stop force',
      'Stopping…',
      'Cancel',
      'variant="destructive"',
      "forceErrorMessage(caught, 'Could not stop the Force run.')",
    ]) {
      expect(stop).toContain(snippet);
    }
    const apply = source('components/modals/ApplyWorkersDialog.tsx');
    for (const snippet of [
      'Apply selected privates',
      'aria-label="Privates"',
      'aria-label={`Apply ${row.name}`}',
      'type="checkbox"',
      'Apply selected',
      'Applying…',
      'parseApplyConflicts',
      'Conflicts detected — nothing was applied.',
      'Back to review',
      'No commits to apply',
      'Nothing',
      'merges automatically',
    ]) {
      expect(apply).toContain(snippet);
    }
  });

  it('shows the Force indicator in the main header and has no status strip', () => {
    const header = source('components/layout/MainHeader.tsx');
    for (const snippet of [
      'useForceStore',
      'forceIndicatorLabel(forceRun)',
      "openInspector('force')",
      "aria-pressed={inspectorOpen && inspectorTab === 'force'}",
    ]) {
      expect(header).toContain(snippet);
    }
    // The bottom status strip was removed in the minimal UI cleanup.
    expect(fs.existsSync(path.join(srcRoot, 'components/layout/StatusStrip.tsx'))).toBe(false);
    expect(source('pages/WorkspacePage.tsx')).not.toContain('StatusStrip');
    const inspector = source('components/inspector/Inspector.tsx');
    expect(inspector).toContain('forceRun !== null');
    expect(inspector).toContain('ForcePanel');
  });
});
