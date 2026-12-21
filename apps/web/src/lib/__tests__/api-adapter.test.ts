import { afterEach, describe, expect, it, vi } from 'vitest';
import { api, apiUrl, authHeaders } from '../api';
import { loadBootstrap, resetBootstrapForTests } from '../bootstrap';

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

function stubFetch(responses: Array<{ status?: number; body: unknown }>) {
  const calls: Array<{ url: string; headers: Headers; method: string; body: unknown }> = [];
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const headers = new Headers(init?.headers);
    const method = init?.method ?? 'GET';
    let body: unknown;
    if (typeof init?.body === 'string') {
      try {
        body = JSON.parse(init.body);
      } catch {
        body = init.body;
      }
    }
    calls.push({ url, headers, method, body });
    const next = responses.shift() ?? { body: {} };
    const status = next.status ?? 200;
    return new Response(JSON.stringify(next.body), {
      status,
      headers: { 'Content-Type': 'application/json' },
    });
  });
  vi.stubGlobal('fetch', fetchMock);
  return calls;
}

describe('api adapter (P1.9)', () => {
  it('builds absolute URLs and bearer headers from the bootstrap', async () => {
    await useTauriBootstrap();
    expect(apiUrl('/chat')).toBe('http://127.0.0.1:47613/api/v1/chat');
    expect(authHeaders()).toEqual({ Authorization: 'Bearer tok-123' });
  });

  it('falls back to same-origin paths outside Tauri', () => {
    resetBootstrapForTests();
    expect(apiUrl('/chat')).toBe('/api/v1/chat');
    expect(authHeaders()).toEqual({});
  });

  it('sessions.get composes the session row with messages and runs', async () => {
    await useTauriBootstrap();
    const calls = stubFetch([
      {
        body: {
          id: 'sess_1',
          workspace_id: 'ws_1',
          kind: 'code',
          provider_id: 'prov_climin',
          title: 'T',
          model_id: 'climin/code-fast',
          mode: 'build',
          reasoning_effort: 'max',
          permission_mode: 'folder_jail',
          total_tokens: 0,
          total_cost_usd: 0,
          last_activity_at: '2026-12-19T10:00:00.000Z',
          created_at: '2026-12-19T10:00:00.000Z',
          updated_at: '2026-12-19T10:00:00.000Z',
        },
      },
      {
        body: {
          items: [
            {
              id: 'm1',
              role: 'user',
              content: 'hi',
              parts_json: null,
              run_id: null,
              created_at: 'x',
            },
            {
              id: 'm2',
              role: 'assistant',
              content: 'done',
              parts_json: '[]',
              run_id: 'run_1',
              created_at: 'y',
            },
          ],
          next_cursor: null,
          has_more: false,
        },
      },
      {
        body: {
          items: [
            {
              id: 'run_1',
              model_id: 'climin/code-fast',
              status: 'completed',
              input_tokens: 30,
              output_tokens: 9,
              cache_read_tokens: 5,
              context_tokens: 67,
              context_limit: 262144,
              tokens_per_sec: 21,
              cost_usd: 0,
              duration_ms: 420,
              error_code: null,
              turn_snapshot_id: 'ts_1',
              turn_reverted_at: null,
              created_at: '2026-12-19T10:00:05.000Z',
            },
          ],
          next_cursor: null,
          has_more: false,
        },
      },
      {
        body: {
          items: [
            {
              id: 'att_1',
              session_id: 'sess_1',
              original_name: 'notes.md',
              media_type: 'text/markdown',
              size_bytes: 12,
              kind: 'text',
              status: 'ready',
              derived: { truncated: false, characters: 12, originalCharacters: 12 },
              created_at: '2026-12-19T10:00:06.000Z',
              updated_at: '2026-12-19T10:00:06.000Z',
            },
          ],
          next_cursor: null,
          has_more: false,
        },
      },
    ]);

    const detail = await api.sessions.get('sess_1');
    expect(calls.map((c) => c.url)).toEqual([
      'http://127.0.0.1:47613/api/v1/sessions/sess_1',
      'http://127.0.0.1:47613/api/v1/sessions/sess_1/messages?limit=200',
      'http://127.0.0.1:47613/api/v1/sessions/sess_1/runs?limit=50',
      'http://127.0.0.1:47613/api/v1/sessions/sess_1/attachments?limit=200',
    ]);
    expect(calls[0]!.headers.get('Authorization')).toBe('Bearer tok-123');
    expect(detail.session.id).toBe('sess_1');
    // Derived from the runs list so the Context panel matches /runs.
    expect(detail.session.cache_read_tokens).toBe(5);
    expect(detail.messages).toHaveLength(2);
    expect(detail.messages[0]!.run_id).toBeNull();
    expect(detail.messages[1]!.run_id).toBe('run_1');
    expect(detail.runs).toHaveLength(1);
    expect(detail.runs[0]!.tokens_per_sec).toBe(21);
    expect(detail.runs[0]!.context_limit).toBe(262144);
    expect(detail.runs[0]!.turn_snapshot_id).toBe('ts_1');
    expect(detail.runs[0]!.turn_reverted_at).toBeNull();
    expect(detail.attachments).toHaveLength(1);
    expect(detail.attachments[0]!.id).toBe('att_1');
    expect(detail.attachments[0]!.original_name).toBe('notes.md');
    expect(detail.attachments[0]!.derived?.characters).toBe(12);
  });

  it('sessions.compact posts to /compact and returns the continuation session', async () => {
    await useTauriBootstrap();
    const calls = stubFetch([
      {
        body: {
          session_id: 'sess_old',
          continuation_session_id: 'sess_new',
          summary_message_id: 'msg_sum',
          tokens_used: 1240,
          session: {
            id: 'sess_new',
            workspace_id: null,
            kind: 'chat',
            provider_id: 'prov_1',
            title: 'New chat (continued)',
            model_id: 'fake-model',
            mode: 'chat',
            reasoning_effort: 'max',
            permission_mode: 'folder_jail',
            total_tokens: 0,
            total_cost_usd: 0,
            last_activity_at: '2026-12-19T12:00:00.000Z',
            created_at: '2026-12-19T12:00:00.000Z',
            updated_at: '2026-12-19T12:00:00.000Z',
            parent_session_id: 'sess_old',
            compacted_at: null,
          },
        },
      },
    ]);

    const created = await api.sessions.compact('sess_old');
    expect(calls).toHaveLength(1);
    expect(calls[0]).toMatchObject({
      url: 'http://127.0.0.1:47613/api/v1/sessions/sess_old/compact',
      method: 'POST',
    });
    expect(calls[0]!.headers.get('Authorization')).toBe('Bearer tok-123');
    expect(created.id).toBe('sess_new');
    expect(created.title).toBe('New chat (continued)');
    expect(created.parent_session_id).toBe('sess_old');
  });

  it('search.messages and sessions.search query the FTS routes', async () => {
    await useTauriBootstrap();
    const hit = {
      message_id: 'm1',
      session_id: 'sess_1',
      snippet: 'Add a [retry] helper',
      created_at: '2026-12-19T10:00:00.000Z',
      session_title: 'Retry logic',
    };
    const calls = stubFetch([
      { body: { items: [hit], next_cursor: 'cur_2', has_more: true } },
      {
        body: { items: [{ ...hit, session_title: undefined }], next_cursor: null, has_more: false },
      },
    ]);

    const global = await api.search.messages('add retry', { limit: 10, workspace_id: 'ws 1' });
    expect(calls[0]!.url).toBe(
      'http://127.0.0.1:47613/api/v1/search/messages?q=add+retry&limit=10&workspace_id=ws+1',
    );
    expect(calls[0]!.headers.get('Authorization')).toBe('Bearer tok-123');
    expect(global.items).toHaveLength(1);
    expect(global.items[0]!.snippet).toBe('Add a [retry] helper');
    expect(global.items[0]!.session_title).toBe('Retry logic');
    expect(global.next_cursor).toBe('cur_2');
    expect(global.has_more).toBe(true);

    const scoped = await api.sessions.search('sess_1', 'retry', { cursor: 'c1', limit: 5 });
    expect(calls[1]!.url).toBe(
      'http://127.0.0.1:47613/api/v1/sessions/sess_1/search?q=retry&limit=5&cursor=c1',
    );
    expect(scoped.items).toHaveLength(1);
    expect(scoped.has_more).toBe(false);
  });

  it('automations.next and automations.complete post to the /next routes', async () => {
    await useTauriBootstrap();
    const calls = stubFetch([
      {
        body: {
          has_plan_md: true,
          slice: { line: 7, title: '1.2 Next', phase: 'Phase 1', verify_command: 'go test ./...' },
          prompt_context: 'You are executing the next unchecked slice of the repository PLAN.md.',
        },
      },
      {
        body: {
          workspace_id: 'ws_1',
          line: 7,
          checked: true,
          next: { line: 10, title: '1.3 Later' },
        },
      },
    ]);

    const next = await api.automations.next('ws_1');
    expect(calls[0]).toMatchObject({
      url: 'http://127.0.0.1:47613/api/v1/automations/next',
      method: 'POST',
      body: { workspace_id: 'ws_1' },
    });
    expect(calls[0]!.headers.get('Authorization')).toBe('Bearer tok-123');
    expect(next.slice?.line).toBe(7);
    expect(next.prompt_context).toContain('next unchecked slice');

    const done = await api.automations.complete('ws_1', 7, 'run_9');
    expect(calls[1]).toMatchObject({
      url: 'http://127.0.0.1:47613/api/v1/automations/next/complete',
      method: 'POST',
      body: { workspace_id: 'ws_1', line: 7, run_id: 'run_9' },
    });
    expect(done.checked).toBe(true);
    expect(done.next?.line).toBe(10);
  });

  it('attachments.raw fetches the raw bytes with the bearer token as a blob', async () => {
    await useTauriBootstrap();
    const calls: Array<{ url: string; headers: Headers }> = [];
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        calls.push({ url: String(input), headers: new Headers(init?.headers) });
        if (String(input).includes('att_missing')) {
          return new Response(
            JSON.stringify({ error: { code: 'NOT_FOUND', message: 'Attachment not found' } }),
            { status: 404, headers: { 'Content-Type': 'application/json' } },
          );
        }
        return new Response(new Uint8Array([1, 2, 3, 4]), {
          status: 200,
          headers: { 'Content-Type': 'image/png' },
        });
      }),
    );
    const blob = await api.attachments.raw('att_1');
    expect(calls[0]!.url).toBe('http://127.0.0.1:47613/api/v1/attachments/att_1/raw');
    expect(calls[0]!.headers.get('Authorization')).toBe('Bearer tok-123');
    expect(blob.size).toBe(4);
    await expect(api.attachments.raw('att_missing')).rejects.toThrow('Attachment not found');
  });

  it('sessions.export downloads the transcript with the Content-Disposition filename', async () => {
    await useTauriBootstrap();
    const calls: Array<{ url: string; headers: Headers }> = [];
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        calls.push({ url: String(input), headers: new Headers(init?.headers) });
        const url = String(input);
        if (url.includes('sess_err')) {
          return new Response(
            JSON.stringify({ error: { code: 'NOT_FOUND', message: 'Session not found' } }),
            {
              status: 404,
              headers: { 'Content-Type': 'application/json' },
            },
          );
        }
        if (url.includes('format=json')) {
          return new Response('{"format":"mothership-vibe.transcript.v1"}', {
            status: 200,
            headers: { 'Content-Type': 'application/json; charset=utf-8' },
          });
        }
        return new Response('# Transcript\n', {
          status: 200,
          headers: {
            'Content-Type': 'text/markdown; charset=utf-8',
            'Content-Disposition': 'attachment; filename="session-sess_1.md"',
          },
        });
      }),
    );

    const md = await api.sessions.export('sess_1');
    expect(calls[0]!.url).toBe('http://127.0.0.1:47613/api/v1/sessions/sess_1/export?format=md');
    expect(calls[0]!.headers.get('Authorization')).toBe('Bearer tok-123');
    expect(md).toEqual({
      filename: 'session-sess_1.md',
      content: '# Transcript\n',
      contentType: 'text/markdown; charset=utf-8',
    });

    // JSON format without a Content-Disposition header falls back to a safe name.
    const json = await api.sessions.export('sess_1', 'json');
    expect(calls[1]!.url).toBe('http://127.0.0.1:47613/api/v1/sessions/sess_1/export?format=json');
    expect(json.filename).toBe('session-sess_1.json');
    expect(json.contentType).toContain('application/json');

    // Non-2xx responses become ApiClientError with the server message.
    await expect(api.sessions.export('sess_err')).rejects.toThrow('Session not found');
  });

  it('workspaces.diff adapts the Go diff payload into the DiffPreview shape', async () => {
    await useTauriBootstrap();
    const calls = stubFetch([
      {
        body: {
          workspace_id: 'ws_1',
          snapshot_id: 'snap_abc',
          head: 'a1b2c3',
          branch: 'main',
          clean: false,
          truncated: false,
          bytes: 120,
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
            {
              path: 'pnpm-lock.yaml',
              status: 'modified',
              additions: 40,
              deletions: 12,
              collapsed: true,
            },
          ],
        },
      },
    ]);

    const preview = await api.workspaces.diff('ws_1');
    expect(calls[0]!.url).toBe('http://127.0.0.1:47613/api/v1/workspaces/ws_1/diff');
    expect(preview.files_changed).toBe(2);
    expect(preview.additions).toBe(41);
    expect(preview.deletions).toBe(13);
    expect(preview.files).toEqual([
      { path: 'a.txt', status: 'M', additions: 1, deletions: 1, collapsed: false, hash: '' },
      {
        path: 'pnpm-lock.yaml',
        status: 'M',
        additions: 40,
        deletions: 12,
        collapsed: true,
        hash: '',
      },
    ]);
    expect(preview.diff).toContain('diff --git a/a.txt b/a.txt');
    expect(preview.diff).toContain('@@ -1 +1 @@');
    expect(preview.diff).toContain('-alpha');
    expect(preview.diff).toContain('+agent');
    expect(preview.diff).not.toContain('pnpm-lock.yaml');
    expect(preview.snapshot_id).toBe('snap_abc');
    expect(preview.truncated).toBe(false);
  });

  it('workspaces.turnDiff and revertTurn target the P2.9 endpoints', async () => {
    await useTauriBootstrap();
    const calls = stubFetch([
      {
        body: {
          workspace_id: 'ws_1',
          snapshot_id: 'snap_abc',
          head: 'a1b2c3',
          branch: 'main',
          clean: false,
          truncated: false,
          bytes: 120,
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
                    { kind: 'add', text: 'agent' },
                    { kind: 'del', text: 'alpha' },
                  ],
                },
              ],
            },
          ],
          collapsed_files: [],
          turn_snapshot_id: 'ts_1',
        },
      },
      {
        body: {
          turn_snapshot_id: 'ts_1',
          reverted_at: '2026-12-19T11:25:00.000Z',
          head: 'a1b2c3',
          clean: true,
        },
      },
    ]);

    const diff = await api.workspaces.turnDiff('ws_1', 'ts_1');
    expect(calls[0]!.url).toBe(
      'http://127.0.0.1:47613/api/v1/workspaces/ws_1/diff?turn_snapshot_id=ts_1',
    );
    expect(calls[0]!.method).toBe('GET');
    expect(diff.clean).toBe(false);
    expect(diff.files[0]!.hunks![0]!.lines[0]).toEqual({ kind: 'add', text: 'agent' });
    expect(diff.turn_snapshot_id).toBe('ts_1');

    const reverted = await api.workspaces.revertTurn('ws_1', {
      turn_snapshot_id: 'ts_1',
      confirm: true,
    });
    expect(calls[1]!.url).toBe('http://127.0.0.1:47613/api/v1/workspaces/ws_1/revert');
    expect(calls[1]!.method).toBe('POST');
    expect(calls[1]!.body).toEqual({ turn_snapshot_id: 'ts_1', confirm: true });
    expect(reverted.reverted_at).toBe('2026-12-19T11:25:00.000Z');
    expect(reverted.clean).toBe(true);
  });

  it('providers.models maps the Go model list into ProviderModelOption', async () => {
    await useTauriBootstrap();
    stubFetch([
      {
        body: {
          provider_id: 'prov_climin',
          source: 'live',
          fetched_at: '2026-12-19T11:00:00.000Z',
          models: [
            {
              id: 'climin/code-fast',
              name: 'Code Fast',
              context_length: 262144,
              supports_vision: false,
            },
            { id: 'climin/code-balanced' },
          ],
        },
      },
    ]);
    const res = await api.providers.models('prov_climin');
    expect(res.source).toBe('live');
    expect(res.data).toEqual([
      {
        id: 'climin/code-fast',
        label: 'Code Fast',
        context_limit: 262144,
        pricing_tier: 'unknown',
        supports_vision: false,
      },
      {
        id: 'climin/code-balanced',
        label: 'climin/code-balanced',
        pricing_tier: 'unknown',
        supports_vision: false,
      },
    ]);
  });

  it('system.info fills safe defaults from the Go /system payload', async () => {
    await useTauriBootstrap();
    stubFetch([
      {
        body: {
          version: '0.1.0',
          data_dir: '/d',
          config_dir: '/c',
          keyring: { available: true, encrypted_secret_count: 2 },
        },
      },
    ]);
    const info = await api.system.info();
    expect(info.hostname).toBe('localhost');
    expect(info.run_command_enabled).toBe(false);
    expect(info.ssd).toEqual({ used_bytes: 0, total_bytes: 0 });
    expect(info.keyring?.available).toBe(true);
    expect(info.keyring?.encrypted_secret_count).toBe(2);
  });

  it('system.info maps the shell block and derives run_command_enabled from it', async () => {
    await useTauriBootstrap();
    stubFetch([
      {
        body: {
          version: '0.1.0',
          shell: {
            enabled: true,
            timeout_seconds: 120,
            sandbox_mode: 'bwrap',
            layers: ['bwrap', 'seccomp'],
            available: ['bwrap', 'landlock', 'seccomp'],
          },
        },
      },
      { body: { shell: { enabled: false, timeout_seconds: 60, sandbox_mode: 'auto' } } },
    ]);
    const info = await api.system.info();
    expect(info.run_command_enabled).toBe(true);
    expect(info.shell).toEqual({
      enabled: true,
      timeout_seconds: 120,
      sandbox_mode: 'bwrap',
      layers: ['bwrap', 'seccomp'],
      available: ['bwrap', 'landlock', 'seccomp'],
    });
    const second = await api.system.info();
    expect(second.run_command_enabled).toBe(false);
    expect(second.shell?.layers).toEqual([]);
    expect(second.shell?.available).toEqual([]);
  });

  it('system.info maps automation.reachable from the Go /system payload', async () => {
    await useTauriBootstrap();
    stubFetch([
      { body: { version: '0.1.0', automation: { reachable: true } } },
      { body: { version: '0.1.0', automation: { reachable: false } } },
      { body: { version: '0.1.0' } },
    ]);
    expect((await api.system.info()).automation).toEqual({ reachable: true });
    expect((await api.system.info()).automation).toEqual({ reachable: false });
    expect((await api.system.info()).automation).toBeUndefined();
  });

  it('system.info maps the default provider reported by /system (P6.1)', async () => {
    await useTauriBootstrap();
    stubFetch([
      {
        body: {
          version: '0.1.0',
          default_provider_id: 'prov_fireworks',
          default_provider_name: 'Fireworks Nexus',
        },
      },
      { body: { version: '0.1.0' } },
    ]);
    const info = await api.system.info();
    expect(info.default_provider_id).toBe('prov_fireworks');
    expect(info.default_provider_name).toBe('Fireworks Nexus');
    const bare = await api.system.info();
    expect(bare.default_provider_id).toBeUndefined();
    expect(bare.default_provider_name).toBeUndefined();
  });

  it('settings.get / settings.update hit /settings with GET and PATCH', async () => {
    await useTauriBootstrap();
    const calls = stubFetch([
      { body: { shell_enabled: false, shell_timeout_seconds: 60, sandbox_mode: 'auto' } },
      { body: { shell_enabled: true, shell_timeout_seconds: 120, sandbox_mode: 'off' } },
      { body: { default_provider_id: 'prov_fireworks' } },
    ]);
    const current = await api.settings.get();
    expect(current.shell_enabled).toBe(false);
    const next = await api.settings.update({
      shell_enabled: true,
      shell_timeout_seconds: 120,
      sandbox_mode: 'off',
    });
    expect(next.shell_enabled).toBe(true);
    const provider = await api.settings.update({ default_provider_id: 'prov_fireworks' });
    expect(provider.default_provider_id).toBe('prov_fireworks');
    expect(calls[0]).toMatchObject({
      url: 'http://127.0.0.1:47613/api/v1/settings',
      method: 'GET',
    });
    expect(calls[1]).toMatchObject({
      url: 'http://127.0.0.1:47613/api/v1/settings',
      method: 'PATCH',
      body: { shell_enabled: true, shell_timeout_seconds: 120, sandbox_mode: 'off' },
    });
    expect(calls[2]).toMatchObject({
      url: 'http://127.0.0.1:47613/api/v1/settings',
      method: 'PATCH',
      body: { default_provider_id: 'prov_fireworks' },
    });
  });

  it('runs.approve posts the decision to /runs/{id}/approvals', async () => {
    await useTauriBootstrap();
    const calls = stubFetch([
      {
        body: {
          run_id: 'run_1',
          tool_call_id: 'call_1',
          decision: 'approve',
          approval_status: 'approved',
          grant_id: 'gr_1',
        },
      },
    ]);
    const result = await api.runs.approve('run_1', {
      tool_call_id: 'call_1',
      decision: 'approve',
      remember: true,
    });
    expect(result.grant_id).toBe('gr_1');
    expect(calls[0]).toMatchObject({
      url: 'http://127.0.0.1:47613/api/v1/runs/run_1/approvals',
      method: 'POST',
      body: { tool_call_id: 'call_1', decision: 'approve', remember: true },
    });
  });

  it('sessions.grants lists and deletes remembered approvals', async () => {
    await useTauriBootstrap();
    const calls = stubFetch([
      {
        body: {
          items: [
            {
              id: 'gr_1',
              tool_name: 'run_command',
              resource_pattern: 'git *',
              effect: 'allow',
              created_at: '2026-12-19T10:00:00.000Z',
            },
          ],
          next_cursor: null,
          has_more: false,
        },
      },
      { body: { id: 'gr_1', deleted: true } },
    ]);
    const grants = await api.sessions.grants('sess_1');
    expect(grants.items[0]?.resource_pattern).toBe('git *');
    const deleted = await api.sessions.deleteGrant('sess_1', 'gr_1');
    expect(deleted.deleted).toBe(true);
    expect(calls[0]).toMatchObject({
      url: 'http://127.0.0.1:47613/api/v1/sessions/sess_1/grants',
      method: 'GET',
    });
    expect(calls[1]).toMatchObject({
      url: 'http://127.0.0.1:47613/api/v1/sessions/sess_1/grants/gr_1'.replace(
        '127.0.0.1',
        '127.0.0.1',
      ),
      method: 'DELETE',
    });
  });
});

it('bypasses model cache on refresh and preserves provider metadata', async () => {
  await useTauriBootstrap();
  const metadata = {
    pricing_tier: 'free',
    supported_inputs: ['text', 'image', 'audio'],
    reasoning_levels: ['low', 'high'],
    supports_reasoning: true,
    supports_vision: true,
  };
  const calls = stubFetch([
    {
      body: {
        source: 'live',
        models: [{ id: 'm', name: 'Example', context_length: 64000, ...metadata }],
      },
    },
  ]);
  const response = await api.providers.models('provider', true);
  expect(calls[0]?.url).toMatch(/providers\/provider\/models\?refresh=true$/);
  expect(response.data[0]).toEqual({
    id: 'm',
    label: 'Example',
    context_limit: 64000,
    ...metadata,
  });
});
