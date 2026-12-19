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
  const calls: Array<{ url: string; headers: Headers }> = [];
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const headers = new Headers(init?.headers);
    calls.push({ url, headers });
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
          items: [{ id: 'm1', role: 'user', content: 'hi', parts_json: null, created_at: 'x' }],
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
              cache_read_tokens: 0,
              context_tokens: 67,
              context_limit: 262144,
              tokens_per_sec: 21,
              cost_usd: 0,
              duration_ms: 420,
              error_code: null,
              created_at: '2026-12-19T10:00:05.000Z',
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
    ]);
    expect(calls[0]!.headers.get('Authorization')).toBe('Bearer tok-123');
    expect(detail.session.id).toBe('sess_1');
    expect(detail.session.cache_read_tokens).toBe(0);
    expect(detail.messages).toHaveLength(1);
    expect(detail.runs).toHaveLength(1);
    expect(detail.runs[0]!.tokens_per_sec).toBe(21);
    expect(detail.runs[0]!.context_limit).toBe(262144);
    expect(detail.attachments).toEqual([]);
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
});
