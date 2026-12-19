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
  apiErrorBodySchema,
  errorCodeSchema,
  formatZodIssuePath,
  listQuerySchema,
  paginationSchema,
} from '../errors.schema';

describe('locked tool contract (PRD §5.1 C2)', () => {
  it('exposes exactly the seven locked tools in order', () => {
    expect(TOOL_NAMES).toEqual([
      'list_files',
      'read_file',
      'write_file',
      'search_code',
      'run_command',
      'git_diff',
      'web_fetch',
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
  it('lists codes and maps every code to a canonical status', () => {
    expect(ERROR_CODES).toContain('VALIDATION_ERROR');
    expect(ERROR_CODES).toContain('UNAUTHORIZED');
    expect(ERROR_CODES).toContain('SANDBOX_VIOLATION');
    expect(ERROR_CODES).toContain('CONFLICT');
    expect(ERROR_CODES).toContain('RATE_LIMITED');
    for (const code of ERROR_CODES) {
      expect(errorCodeSchema.parse(code)).toBe(code);
      expect(ERROR_STATUS[code]).toBeGreaterThanOrEqual(400);
      expect(ERROR_STATUS[code]).toBeLessThan(600);
    }
    expect(ERROR_STATUS.VALIDATION_ERROR).toBe(400);
    expect(ERROR_STATUS.UNAUTHORIZED).toBe(401);
    expect(ERROR_STATUS.SANDBOX_VIOLATION).toBe(403);
    expect(ERROR_STATUS.NOT_FOUND).toBe(404);
    expect(ERROR_STATUS.CONFLICT).toBe(409);
    expect(ERROR_STATUS.PAYLOAD_TOO_LARGE).toBe(413);
    expect(ERROR_STATUS.RATE_LIMITED).toBe(429);
    expect(ERROR_STATUS.INTERNAL_ERROR).toBe(500);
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

describe('pagination and list query contracts', () => {
  it('validates the pagination block', () => {
    expect(
      paginationSchema.safeParse({ total: 0, limit: 20, offset: 0, has_more: false }).success,
    ).toBe(true);
    expect(
      paginationSchema.safeParse({ total: -1, limit: 20, offset: 0, has_more: false }).success,
    ).toBe(false);
    expect(
      paginationSchema.safeParse({ total: 1, limit: 0, offset: 0, has_more: false }).success,
    ).toBe(false);
  });

  it('coerces list query defaults and enforces bounds', () => {
    expect(listQuerySchema.parse({})).toEqual({
      limit: 20,
      offset: 0,
      q: undefined,
      sort: undefined,
      order: 'desc',
    });
    expect(listQuerySchema.parse({ limit: '50', offset: '10', order: 'asc', q: '  hi  ' })).toEqual(
      {
        limit: 50,
        offset: 10,
        q: 'hi',
        sort: undefined,
        order: 'asc',
      },
    );
    expect(listQuerySchema.safeParse({ limit: '101' }).success).toBe(false);
    expect(listQuerySchema.safeParse({ limit: '0' }).success).toBe(false);
    expect(listQuerySchema.safeParse({ offset: '-1' }).success).toBe(false);
    expect(listQuerySchema.safeParse({ order: 'sideways' }).success).toBe(false);
  });
});
