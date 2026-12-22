import { describe, expect, it } from 'vitest';
import {
  ENV_TEMPLATE_NAMES,
  IGNORED_PATH_SEGMENTS,
  PROTECTED_PATH_SEGMENTS,
  TOOL_LIMITS,
  TOOL_NAMES,
  isProtectedPathSegment,
  toolArgsSchemas,
  toolNameSchema,
} from '../tools.schema';
import {
  ERROR_CODES,
  ERROR_STATUS,
  ApiError,
  LIST_DEFAULT_LIMIT,
  LIST_MAX_LIMIT,
  apiErrorBodySchema,
  errorCodeSchema,
  formatZodIssuePath,
  listQuerySchema,
  listResponseSchema,
} from '../errors.schema';
import {
  FORCE_CHANNELS,
  FORCE_DEFAULT_WORKERS,
  FORCE_MAX_WORKERS,
  FORCE_MEMBER_ROLES,
  FORCE_MEMBER_STATUSES,
  FORCE_MIN_WORKERS,
  FORCE_RUN_STATUSES,
  FORCE_TASK_STATUSES,
  FORCE_MAJOR_NAME,
  FORCE_CAPTAIN_NAME,
  FORCE_VERDICTS,
  FORCE_DEFAULTS,
  FORCE_LIMITS,
  forceApplySchema,
  forceBoardEntryRowSchema,
  forceChannelSchema,
  forceLaunchSchema,
  forceMemberNameSchema,
  forceMemberRoleSchema,
  forceMemberRowSchema,
  forceMessageSchema,
  forceRunRowSchema,
  forceRunStatusSchema,
  forceStopSchema,
  forceTaskRowSchema,
  forceTaskStatusSchema,
  forcePrivateBranch,
  forcePrivateName,
  forceVerdictSchema,
} from '../force.schema';
import {
  CODE_SESSION_MODES,
  PERMISSION_MODES,
  PERMISSION_MODE_LABELS,
  SESSION_KINDS,
  SESSION_MODES,
  VIBE_SESSION_MODES,
  sessionCreateSchema,
} from '../workspace.schema';
import { z } from 'zod';

describe('locked tool contract (PRD §5.1 C2)', () => {
  it('exposes the seven locked tools plus ask_user in order', () => {
    expect(TOOL_NAMES).toEqual([
      'list_files',
      'read_file',
      'write_file',
      'search_code',
      'run_command',
      'git_diff',
      'web_fetch',
      'ask_user',
    ]);
  });

  it('rejects unknown tool names and accepts every locked name', () => {
    for (const name of TOOL_NAMES) {
      expect(toolNameSchema.parse(name)).toBe(name);
    }
    expect(() => toolNameSchema.parse('delete_file')).toThrow();
    expect(() => toolNameSchema.parse('mcp__github__list_issues')).toThrow();
  });

  it('defines a strict argument schema for every locked tool', () => {
    for (const name of TOOL_NAMES) {
      expect(toolArgsSchemas[name]).toBeDefined();
    }
  });

  it('rejects extra (unknown) arguments on every tool', () => {
    expect(toolArgsSchemas.list_files.safeParse({ path: 'src', extra: 1 }).success).toBe(false);
    expect(toolArgsSchemas.read_file.safeParse({ path: 'a.ts', encoding: 'utf8' }).success).toBe(
      false,
    );
    expect(
      toolArgsSchemas.write_file.safeParse({ path: 'a.ts', content: '', mode: 644 }).success,
    ).toBe(false);
    expect(toolArgsSchemas.search_code.safeParse({ query: 'x', regex: true }).success).toBe(false);
    expect(toolArgsSchemas.run_command.safeParse({ command: 'ls', shell: true }).success).toBe(
      false,
    );
    expect(toolArgsSchemas.git_diff.safeParse({ staged: false, path: 'a' }).success).toBe(false);
    expect(
      toolArgsSchemas.web_fetch.safeParse({ url: 'https://a.test', method: 'POST' }).success,
    ).toBe(false);
    expect(
      toolArgsSchemas.ask_user.safeParse({
        questions: [
          {
            id: 'q1',
            header: 'DB',
            question: 'Which?',
            options: [
              { label: 'A', description: 'a' },
              { label: 'B', description: 'b' },
            ],
            multiSelect: false,
          },
        ],
        extra: true,
      }).success,
    ).toBe(false);
  });

  describe('list_files', () => {
    it('accepts empty args and a bounded depth', () => {
      expect(toolArgsSchemas.list_files.safeParse({}).success).toBe(true);
      expect(toolArgsSchemas.list_files.safeParse({ path: 'src', maxDepth: 1 }).success).toBe(true);
      expect(
        toolArgsSchemas.list_files.safeParse({ maxDepth: TOOL_LIMITS.LIST_FILES_MAX_DEPTH })
          .success,
      ).toBe(true);
    });

    it('rejects maxDepth below 1 or above the cap', () => {
      expect(toolArgsSchemas.list_files.safeParse({ maxDepth: 0 }).success).toBe(false);
      expect(
        toolArgsSchemas.list_files.safeParse({ maxDepth: TOOL_LIMITS.LIST_FILES_MAX_DEPTH + 1 })
          .success,
      ).toBe(false);
      expect(toolArgsSchemas.list_files.safeParse({ maxDepth: 1.5 }).success).toBe(false);
    });
  });

  describe('read_file', () => {
    it('requires a non-empty path and valid line bounds', () => {
      expect(toolArgsSchemas.read_file.safeParse({ path: 'src/app.ts' }).success).toBe(true);
      expect(toolArgsSchemas.read_file.safeParse({ path: '' }).success).toBe(false);
      expect(toolArgsSchemas.read_file.safeParse({}).success).toBe(false);
      expect(toolArgsSchemas.read_file.safeParse({ path: 'a', startLine: 0 }).success).toBe(false);
      expect(toolArgsSchemas.read_file.safeParse({ path: 'a', endLine: 0 }).success).toBe(false);
    });

    it('rejects endLine < startLine and accepts endLine >= startLine', () => {
      const bad = toolArgsSchemas.read_file.safeParse({ path: 'a', startLine: 10, endLine: 5 });
      expect(bad.success).toBe(false);
      expect(
        toolArgsSchemas.read_file.safeParse({ path: 'a', startLine: 5, endLine: 10 }).success,
      ).toBe(true);
      expect(
        toolArgsSchemas.read_file.safeParse({ path: 'a', startLine: 5, endLine: 5 }).success,
      ).toBe(true);
    });
  });

  describe('write_file / search_code / run_command', () => {
    it('write_file accepts empty content but requires path', () => {
      expect(toolArgsSchemas.write_file.safeParse({ path: 'x', content: '' }).success).toBe(true);
      expect(toolArgsSchemas.write_file.safeParse({ content: 'x' }).success).toBe(false);
    });

    it('search_code and run_command require non-empty query/command', () => {
      expect(toolArgsSchemas.search_code.safeParse({ query: '' }).success).toBe(false);
      expect(toolArgsSchemas.search_code.safeParse({ query: 'foo', path: 'src' }).success).toBe(
        true,
      );
      expect(toolArgsSchemas.run_command.safeParse({ command: '' }).success).toBe(false);
      expect(
        toolArgsSchemas.run_command.safeParse({ command: 'pnpm test', cwd: 'apps/web' }).success,
      ).toBe(true);
    });
  });

  describe('git_diff / web_fetch', () => {
    it('git_diff only accepts optional staged boolean', () => {
      expect(toolArgsSchemas.git_diff.safeParse({}).success).toBe(true);
      expect(toolArgsSchemas.git_diff.safeParse({ staged: true }).success).toBe(true);
      expect(toolArgsSchemas.git_diff.safeParse({ staged: 'yes' }).success).toBe(false);
    });

    it('web_fetch trims the url, requires 1..2048 chars', () => {
      expect(toolArgsSchemas.web_fetch.parse({ url: '  https://example.com  ' })).toEqual({
        url: 'https://example.com',
      });
      expect(toolArgsSchemas.web_fetch.safeParse({ url: '   ' }).success).toBe(false);
      expect(toolArgsSchemas.web_fetch.safeParse({ url: 'x'.repeat(2049) }).success).toBe(false);
      expect(toolArgsSchemas.web_fetch.safeParse({ url: 'x'.repeat(2048) }).success).toBe(true);
    });
  });

  describe('ask_user', () => {
    const valid = {
      questions: [
        {
          id: 'q1',
          header: 'Database',
          question: 'Which database should the app use?',
          options: [
            { label: 'SQLite (Recommended)', description: 'Simple, no setup' },
            { label: 'Postgres', description: 'Needs a server' },
          ],
          multiSelect: false,
        },
      ],
    };

    it('accepts a valid single question and trims fields', () => {
      expect(toolArgsSchemas.ask_user.safeParse(valid).success).toBe(true);
      const parsed = toolArgsSchemas.ask_user.parse({
        questions: [
          {
            ...valid.questions[0],
            header: '  DB  ',
            question: '  Pick one  ',
            options: [
              { label: ' A ', description: ' a ' },
              { label: ' B ', description: ' b ' },
            ],
          },
        ],
      });
      expect(parsed.questions[0].header).toBe('DB');
    });

    it('enforces 1–4 questions, 2–4 options, unique labels, header cap and non-empty text', () => {
      expect(toolArgsSchemas.ask_user.safeParse({ questions: [] }).success).toBe(false);
      expect(
        toolArgsSchemas.ask_user.safeParse({
          questions: Array.from({ length: 5 }, (_, i) => ({
            ...valid.questions[0],
            id: `q${i}`,
          })),
        }).success,
      ).toBe(false);
      expect(
        toolArgsSchemas.ask_user.safeParse({
          questions: [{ ...valid.questions[0], options: [valid.questions[0].options[0]] }],
        }).success,
      ).toBe(false);
      expect(
        toolArgsSchemas.ask_user.safeParse({
          questions: [
            {
              ...valid.questions[0],
              options: [
                ...valid.questions[0].options,
                { label: 'SQLite (Recommended)', description: 'dup' },
              ],
            },
          ],
        }).success,
      ).toBe(false);
      expect(
        toolArgsSchemas.ask_user.safeParse({
          questions: [{ ...valid.questions[0], header: 'x'.repeat(13) }],
        }).success,
      ).toBe(false);
      expect(
        toolArgsSchemas.ask_user.safeParse({
          questions: [{ ...valid.questions[0], question: '   ' }],
        }).success,
      ).toBe(false);
    });
  });

  it('pins the hard safety caps', () => {
    expect(TOOL_LIMITS.READ_FILE_MAX_LINES).toBe(500);
    expect(TOOL_LIMITS.READ_FILE_MAX_BYTES).toBe(50 * 1024);
    expect(TOOL_LIMITS.SEARCH_CODE_TIMEOUT_MS).toBe(5_000);
    expect(TOOL_LIMITS.SEARCH_CODE_MAX_MATCHES).toBe(50);
    expect(TOOL_LIMITS.RUN_COMMAND_TIMEOUT_MS).toBe(60_000);
    expect(TOOL_LIMITS.RUN_COMMAND_MAX_TIMEOUT_MS).toBe(600_000);
    expect(TOOL_LIMITS.RUN_COMMAND_MAX_OUTPUT_BYTES).toBe(20 * 1024);
    expect(TOOL_LIMITS.GIT_DIFF_MAX_BYTES).toBe(50 * 1024);
    expect(TOOL_LIMITS.WEB_FETCH_TIMEOUT_MS).toBe(10_000);
    expect(TOOL_LIMITS.WEB_FETCH_MAX_RAW_BYTES).toBe(2 * 1024 * 1024);
    expect(TOOL_LIMITS.WEB_FETCH_MAX_BYTES).toBe(50 * 1024);
    expect(TOOL_LIMITS.WEB_FETCH_MAX_REDIRECTS).toBe(5);
    expect(TOOL_LIMITS.ASK_USER_MAX_QUESTIONS).toBe(4);
    expect(TOOL_LIMITS.ASK_USER_MIN_OPTIONS).toBe(2);
    expect(TOOL_LIMITS.ASK_USER_MAX_OPTIONS).toBe(4);
    expect(TOOL_LIMITS.ASK_USER_HEADER_MAX_CHARS).toBe(12);
    expect(TOOL_LIMITS.ASK_USER_OTHER_MAX_CHARS).toBe(2_000);
    expect(TOOL_LIMITS.QUESTION_MAX_PER_RUN_DEFAULT).toBe(5);
    expect(TOOL_LIMITS.QUESTION_MAX_PER_RUN_LIMIT).toBe(20);
  });
});

describe('protected path rules', () => {
  it('lists ignored traversal segments and protected write segments', () => {
    expect(IGNORED_PATH_SEGMENTS).toEqual(['.git', 'node_modules']);
    expect(PROTECTED_PATH_SEGMENTS).toEqual(['.git', '.env']);
    expect(ENV_TEMPLATE_NAMES).toEqual(['.env.example', '.env.sample']);
  });

  it.each([
    ['.git', true],
    ['.gitignore', false],
    ['.gitmodules', false],
    ['.env', true],
    ['.env.local', true],
    ['.env.production', true],
    ['env', false],
    ['my.env', false],
    ['.env.example', false],
    ['.env.sample', false],
    ['src', false],
    ['README.md', false],
  ])('isProtectedPathSegment(%j) === %s', (segment, expected) => {
    expect(isProtectedPathSegment(segment)).toBe(expected);
  });
});

describe('standard error envelope (docs/API.md §1.3)', () => {
  it('lists the Vibe API codes and maps every code to its canonical status', () => {
    for (const code of ERROR_CODES) {
      expect(errorCodeSchema.parse(code)).toBe(code);
      expect(ERROR_STATUS[code]).toBeGreaterThanOrEqual(400);
      expect(ERROR_STATUS[code]).toBeLessThan(600);
    }
    expect(ERROR_STATUS.VALIDATION_ERROR).toBe(400);
    expect(ERROR_STATUS.UNAUTHORIZED).toBe(401);
    expect(ERROR_STATUS.SANDBOX_VIOLATION).toBe(403);
    expect(ERROR_STATUS.POLICY_BLOCKED).toBe(403);
    expect(ERROR_STATUS.NOT_FOUND).toBe(404);
    expect(ERROR_STATUS.METHOD_NOT_ALLOWED).toBe(405);
    expect(ERROR_STATUS.CONFLICT).toBe(409);
    expect(ERROR_STATUS.PAYLOAD_TOO_LARGE).toBe(413);
    expect(ERROR_STATUS.UNSUPPORTED_MEDIA_TYPE).toBe(415);
    expect(ERROR_STATUS.UNPROCESSABLE).toBe(422);
    expect(ERROR_STATUS.RATE_LIMITED).toBe(429);
    expect(ERROR_STATUS.INTERNAL_ERROR).toBe(500);
    expect(ERROR_STATUS.SERVICE_UNAVAILABLE).toBe(503);
    // Legacy Mothership Code code must be gone.
    expect(ERROR_CODES as readonly string[]).not.toContain('UPSTREAM_ERROR');
    expect(() => errorCodeSchema.parse('NOPE')).toThrow();
  });

  it('validates the envelope shape strictly', () => {
    expect(
      apiErrorBodySchema.safeParse({
        error: { code: 'SANDBOX_VIOLATION', message: 'Path escapes workspace' },
      }).success,
    ).toBe(true);
    expect(
      apiErrorBodySchema.safeParse({
        error: { code: 'SANDBOX_VIOLATION', message: 'x', details: { path: '../etc/passwd' } },
      }).success,
    ).toBe(true);
    // missing message
    expect(apiErrorBodySchema.safeParse({ error: { code: 'NOT_FOUND' } }).success).toBe(false);
    // unknown code
    expect(apiErrorBodySchema.safeParse({ error: { code: 'BOOM', message: 'x' } }).success).toBe(
      false,
    );
    // extra top-level key
    expect(
      apiErrorBodySchema.safeParse({ error: { code: 'NOT_FOUND', message: 'x' }, ok: true })
        .success,
    ).toBe(false);
  });

  it('ApiError carries code, status, details and serializes to the envelope', () => {
    const plain = new ApiError('NOT_FOUND', 'Session not found');
    expect(plain.status).toBe(404);
    expect(plain.name).toBe('ApiError');
    expect(plain.toBody()).toEqual({ error: { code: 'NOT_FOUND', message: 'Session not found' } });

    const detailed = new ApiError('CONFLICT', 'Stale snapshot', { snapshot_id: 'snap_1' });
    expect(detailed.status).toBe(409);
    expect(detailed.toBody()).toEqual({
      error: { code: 'CONFLICT', message: 'Stale snapshot', details: { snapshot_id: 'snap_1' } },
    });
    expect(apiErrorBodySchema.safeParse(detailed.toBody()).success).toBe(true);
  });

  it('formatZodIssuePath joins path segments and tolerates symbols', () => {
    expect(formatZodIssuePath(['error', 'code'])).toBe('error.code');
    expect(formatZodIssuePath([])).toBe('');
    expect(formatZodIssuePath([Symbol('key'), 0])).toBe('key.0');
  });
});

describe('cursor pagination contracts (docs/API.md §2)', () => {
  it('validates the list response envelope', () => {
    const item = z.object({ id: z.string() });
    const schema = listResponseSchema(item);
    expect(
      schema.safeParse({ items: [{ id: 'a' }], next_cursor: 'abc', has_more: true }).success,
    ).toBe(true);
    expect(schema.safeParse({ items: [], next_cursor: null, has_more: false }).success).toBe(true);
    expect(schema.safeParse({ items: [], has_more: false }).success).toBe(false);
    expect(schema.safeParse({ data: [], pagination: {} }).success).toBe(false);
  });

  it('coerces list query defaults and enforces bounds', () => {
    expect(LIST_DEFAULT_LIMIT).toBe(50);
    expect(LIST_MAX_LIMIT).toBe(200);
    expect(listQuerySchema.parse({})).toEqual({
      limit: 50,
      cursor: undefined,
      q: undefined,
      sort: undefined,
    });
    expect(
      listQuerySchema.parse({ limit: '20', cursor: ' c1 ', sort: '-created_at', q: '  hi  ' }),
    ).toEqual({ limit: 20, cursor: 'c1', q: 'hi', sort: '-created_at' });
    expect(listQuerySchema.safeParse({ limit: '201' }).success).toBe(false);
    expect(listQuerySchema.safeParse({ limit: '0' }).success).toBe(false);
    expect(listQuerySchema.safeParse({ cursor: '' }).success).toBe(false);
  });
});

describe('Vibe workspace/session enums (PRD §5.1 E1/G3)', () => {
  it('uses folder_jail / read_only / extended_path / full_disk', () => {
    expect(PERMISSION_MODES).toEqual(['folder_jail', 'read_only', 'extended_path', 'full_disk']);
    expect(PERMISSION_MODE_LABELS.folder_jail).toBe('Folder only');
    expect(PERMISSION_MODE_LABELS.full_disk).toBe('Full disk access');
  });

  it('includes the force and vibe kinds and their modes (VB-0)', () => {
    expect(SESSION_KINDS).toEqual(['code', 'chat', 'force', 'vibe']);
    expect(SESSION_MODES).toContain('force');
    expect(CODE_SESSION_MODES).toContain('force');
    // The vibe flow picks plan/build/ask itself.
    expect(VIBE_SESSION_MODES).toEqual(['plan', 'build', 'ask']);
  });

  it('validates sessionCreateSchema per kind', () => {
    expect(sessionCreateSchema.safeParse({ kind: 'code', workspace_id: 'ws_1' }).success).toBe(
      true,
    );
    expect(sessionCreateSchema.safeParse({ kind: 'code' }).success).toBe(false);
    expect(sessionCreateSchema.safeParse({ kind: 'chat', workspace_id: null }).success).toBe(true);
    expect(sessionCreateSchema.safeParse({ kind: 'chat', workspace_id: 'ws_1' }).success).toBe(
      false,
    );
    expect(sessionCreateSchema.safeParse({ kind: 'force', workspace_id: 'ws_1' }).success).toBe(
      true,
    );
    expect(sessionCreateSchema.safeParse({ kind: 'force' }).success).toBe(false);
    expect(
      sessionCreateSchema.safeParse({
        kind: 'code',
        workspace_id: 'ws_1',
        permission_mode: 'full_disk',
      }).success,
    ).toBe(true);
    expect(
      sessionCreateSchema.safeParse({
        kind: 'code',
        workspace_id: 'ws_1',
        permission_mode: 'workspace_jail',
      }).success,
    ).toBe(false);
  });
});

describe('Force contracts (PRD §5.1 D)', () => {
  it('enumerates run, member, channel and task states', () => {
    expect(FORCE_RUN_STATUSES).toEqual(['planning', 'running', 'completed', 'stopped', 'failed']);
    expect(FORCE_MEMBER_ROLES).toEqual(['major', 'captain', 'private']);
    expect(FORCE_VERDICTS).toEqual(['pass', 'fail']);
    expect(FORCE_MEMBER_STATUSES).toEqual([
      'idle',
      'working',
      'waiting',
      'done',
      'failed',
      'stopped',
    ]);
    expect(FORCE_CHANNELS).toEqual(['ALL', 'DEFAULT', 'TOPIC']);
    expect(FORCE_TASK_STATUSES).toEqual(['open', 'claimed', 'done', 'failed']);
    expect(forceRunStatusSchema.parse('running')).toBe('running');
    expect(forceMemberRoleSchema.parse('major')).toBe('major');
    expect(forceMemberRoleSchema.parse('captain')).toBe('captain');
    expect(forceMemberRoleSchema.parse('private')).toBe('private');
    expect(forceVerdictSchema.parse('pass')).toBe('pass');
    expect(() => forceMemberRoleSchema.parse('worker')).toThrow();
    expect(() => forceVerdictSchema.parse('maybe')).toThrow();
    expect(forceChannelSchema.parse('DEFAULT')).toBe('DEFAULT');
    expect(forceTaskStatusSchema.parse('claimed')).toBe('claimed');
    expect(() => forceChannelSchema.parse('RANDOM')).toThrow();
  });

  it('forceLaunchSchema bounds the worker count and defaults it to 3', () => {
    expect(FORCE_MIN_WORKERS).toBe(1);
    expect(FORCE_MAX_WORKERS).toBe(8);
    expect(FORCE_DEFAULT_WORKERS).toBe(3);
    const parsed = forceLaunchSchema.parse({ workspace_id: 'ws_1', goal: 'Refactor the client' });
    expect(parsed.worker_count).toBe(3);
    expect(
      forceLaunchSchema.safeParse({ workspace_id: 'ws_1', goal: 'x', worker_count: 0 }).success,
    ).toBe(false);
    expect(
      forceLaunchSchema.safeParse({ workspace_id: 'ws_1', goal: 'x', worker_count: 9 }).success,
    ).toBe(false);
    expect(
      forceLaunchSchema.safeParse({ workspace_id: 'ws_1', goal: 'x', worker_count: 8 }).success,
    ).toBe(true);
    expect(forceLaunchSchema.safeParse({ workspace_id: 'ws_1', goal: '' }).success).toBe(false);
  });

  it('apply / message / stop bodies are strict', () => {
    expect(forceApplySchema.safeParse({ worker_ids: ['fm_1'] }).success).toBe(true);
    expect(forceApplySchema.safeParse({ worker_ids: [] }).success).toBe(false);
    expect(forceApplySchema.safeParse({ worker_ids: ['fm_1'], extra: true }).success).toBe(false);
    expect(forceMessageSchema.safeParse({ to: 'worker-1', text: 'Focus on retries' }).success).toBe(
      true,
    );
    expect(forceMessageSchema.safeParse({ text: '' }).success).toBe(false);
    expect(forceStopSchema.safeParse({}).success).toBe(true);
    expect(forceStopSchema.safeParse({ member_id: 'fm_1' }).success).toBe(true);
  });

  it('force member names and private branches follow the DB schema', () => {
    expect(FORCE_MAJOR_NAME).toBe('major');
    expect(FORCE_CAPTAIN_NAME).toBe('captain');
    expect(forcePrivateName(1)).toBe('private-1');
    expect(forcePrivateName(8)).toBe('private-8');
    expect(forcePrivateBranch('fr_01J', 'private-2')).toBe('vibe/force-fr_01J/private-2');
    expect(forceMemberNameSchema.safeParse('major').success).toBe(true);
    expect(forceMemberNameSchema.safeParse('captain').success).toBe(true);
    expect(forceMemberNameSchema.safeParse('private-3').success).toBe(true);
    expect(forceMemberNameSchema.safeParse('Worker 3').success).toBe(false);
    expect(forceMemberNameSchema.safeParse('').success).toBe(false);
    expect(forceMemberNameSchema.safeParse('a'.repeat(33)).success).toBe(false);
    expect(FORCE_DEFAULTS).toEqual({
      maxTurnsPerWorker: 20,
      wallClockSeconds: 1800,
      tokenCeiling: 2_000_000,
    });
    expect(FORCE_LIMITS.maxTurnsPerWorker).toBe(200);
    expect(FORCE_LIMITS.wallClockSeconds).toBe(24 * 3600);
  });

  it('force row schemas mirror the DB constraints', () => {
    const run = {
      id: 'fr_1',
      workspace_id: 'ws_1',
      coordinator_session_id: 'sess_c',
      title: 'Docs polish',
      goal: 'Tighten README',
      status: 'planning',
      worker_count: 3,
      max_turns_per_worker: 20,
      wall_clock_seconds: 1800,
      token_ceiling: 2_000_000,
      tokens_used: 0,
      cost_usd: 0,
      error_code: null,
      verdict: null,
      started_at: null,
      finished_at: null,
      created_at: '2026-12-19T12:00:00.000Z',
      updated_at: '2026-12-19T12:00:00.000Z',
      deleted_at: null,
    };
    expect(forceRunRowSchema.safeParse(run).success).toBe(true);
    expect(forceRunRowSchema.safeParse({ ...run, worker_count: 0 }).success).toBe(false);
    expect(forceRunRowSchema.safeParse({ ...run, worker_count: 9 }).success).toBe(false);
    expect(forceRunRowSchema.safeParse({ ...run, status: 'paused' }).success).toBe(false);
    expect(forceRunRowSchema.safeParse({ ...run, tokens_used: -1 }).success).toBe(false);
    // 0 = unlimited is the only shape a run carries now.
    expect(forceRunRowSchema.safeParse({ ...run, token_ceiling: 0 }).success).toBe(true);
    expect(forceRunRowSchema.safeParse({ ...run, token_ceiling: -1 }).success).toBe(false);
    expect(forceRunRowSchema.safeParse({ ...run, verdict: 'pass' }).success).toBe(true);
    expect(forceRunRowSchema.safeParse({ ...run, verdict: 'maybe' }).success).toBe(false);

    const member = {
      id: 'fm_1',
      force_run_id: 'fr_1',
      session_id: 'sess_c',
      name: 'major',
      role: 'major',
      status: 'idle',
      branch_name: null,
      worktree_path: null,
      tokens_used: 0,
      cost_usd: 0,
      turns_used: 0,
      error_code: null,
      finished_at: null,
      created_at: '2026-12-19T12:00:00.000Z',
      updated_at: '2026-12-19T12:00:00.000Z',
    };
    expect(forceMemberRowSchema.safeParse(member).success).toBe(true);
    expect(forceMemberRowSchema.safeParse({ ...member, role: 'lead' }).success).toBe(false);
    expect(
      forceMemberRowSchema.safeParse({ ...member, name: 'captain', role: 'captain' }).success,
    ).toBe(true);
    expect(
      forceMemberRowSchema.safeParse({ ...member, name: 'private-1', role: 'private' }).success,
    ).toBe(false);
    expect(
      forceMemberRowSchema.safeParse({
        ...member,
        name: 'private-1',
        role: 'private',
        branch_name: 'vibe/force-fr_1/private-1',
        worktree_path: '/data/force/fr_1/worktrees/private-1',
      }).success,
    ).toBe(true);

    const entry = {
      id: 'fb_1',
      force_run_id: 'fr_1',
      seq: 1,
      agent: 'user',
      channel: 'DEFAULT',
      mentions_json: '["private-1"]',
      text: 'Focus on retries',
      created_at: '2026-12-19T12:00:00.000Z',
      updated_at: '2026-12-19T12:00:00.000Z',
    };
    expect(forceBoardEntryRowSchema.safeParse(entry).success).toBe(true);
    expect(forceBoardEntryRowSchema.safeParse({ ...entry, seq: 0 }).success).toBe(false);
    expect(forceBoardEntryRowSchema.safeParse({ ...entry, channel: 'RANDOM' }).success).toBe(false);
    expect(forceBoardEntryRowSchema.safeParse({ ...entry, mentions_json: 'nope' }).success).toBe(
      false,
    );
    expect(forceBoardEntryRowSchema.safeParse({ ...entry, mentions_json: '{"a":1}' }).success).toBe(
      false,
    );

    const task = {
      id: 'ft_1',
      force_run_id: 'fr_1',
      title: 'Extract retry client',
      description: '',
      status: 'open',
      claimed_by_member_id: null,
      result_summary: null,
      created_at: '2026-12-19T12:00:00.000Z',
      updated_at: '2026-12-19T12:00:00.000Z',
    };
    expect(forceTaskRowSchema.safeParse(task).success).toBe(true);
    expect(forceTaskRowSchema.safeParse({ ...task, status: 'blocked' }).success).toBe(false);
  });
});
