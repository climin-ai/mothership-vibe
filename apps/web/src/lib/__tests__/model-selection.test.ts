import { describe, expect, it } from 'vitest';
import type { ProviderDto, SessionDto } from '@mothership/shared';
import {
  canUseModelSelection,
  defaultDraftModelForProvider,
  isProviderKeyMissing,
  persistModelSelection,
  type ModelSelectionApi,
} from '../model-selection';

function provider(overrides: Partial<ProviderDto> = {}): ProviderDto {
  return {
    id: 'prov_fireworks',
    name: 'Fireworks Nexus',
    slug: 'fireworks',
    base_url: 'https://api.fireworks.ai/inference/v1',
    has_api_key: true,
    default_model: 'auto',
    is_default: true,
    created_at: '2026-12-16T00:00:00.000Z',
    updated_at: '2026-12-16T00:00:00.000Z',
    ...overrides,
  };
}

function session(overrides: Partial<SessionDto> = {}): SessionDto {
  return {
    id: 'sess-1',
    workspace_id: 'ws-1',
    kind: 'code',
    provider_id: 'prov_fireworks',
    title: 'Test',
    model_id: 'auto',
    mode: 'build',
    reasoning_effort: 'max',
    permission_mode: 'workspace_jail',
    total_tokens: 0,
    total_cost_usd: null,
    last_activity_at: '2026-12-16T00:00:00.000Z',
    created_at: '2026-12-16T00:00:00.000Z',
    updated_at: '2026-12-16T00:00:00.000Z',
    ...overrides,
  };
}

describe('key-gated model selection', () => {
  it('treats a missing key as locked and requires a configured provider + model', () => {
    expect(isProviderKeyMissing(provider({ has_api_key: false }))).toBe(true);
    expect(isProviderKeyMissing(provider({ has_api_key: true }))).toBe(false);
    expect(isProviderKeyMissing(null)).toBe(true);

    expect(canUseModelSelection(provider({ has_api_key: false }), 'auto')).toBe(false);
    expect(canUseModelSelection(provider({ has_api_key: true }), null)).toBe(false);
    expect(canUseModelSelection(provider({ has_api_key: true }), 'auto')).toBe(true);
  });

  it('keeps a valid fetched model when switching, otherwise starts at the provider default', () => {
    const fireworks = provider();
    const climin = provider({
      id: 'prov_climin',
      slug: 'climin',
      name: 'Climin AI Gateway',
      default_model: 'climin/code-fast',
    });

    // The catalog now only has verified `auto`; a fetched model is valid only
    // when present in the live list passed by the modal.
    expect(defaultDraftModelForProvider(fireworks, 'accounts/fireworks/models/live-model')).toBe(
      'auto',
    );
    expect(
      defaultDraftModelForProvider(fireworks, 'accounts/fireworks/models/live-model', [
        'auto',
        'accounts/fireworks/models/live-model',
      ]),
    ).toBe('accounts/fireworks/models/live-model');
    expect(defaultDraftModelForProvider(climin, 'auto')).toBe('climin/code-fast');
    expect(defaultDraftModelForProvider(climin, 'climin/code-balanced')).toBe(
      'climin/code-balanced',
    );
    expect(
      defaultDraftModelForProvider(
        provider({ id: 'prov_custom', slug: 'custom', default_model: 'local-model' }),
        'auto',
      ),
    ).toBe('local-model');
  });
});

describe('persistModelSelection', () => {
  it('updates the provider default first and then the active session', async () => {
    const calls: Array<{ target: string; id: string; input: unknown }> = [];
    const client: ModelSelectionApi = {
      providers: {
        update: async (id, input) => {
          calls.push({ target: 'provider', id, input });
          return provider({ ...input });
        },
      },
      sessions: {
        update: async (id, input) => {
          calls.push({ target: 'session', id, input });
          return session({ ...input });
        },
      },
    };

    const result = await persistModelSelection(client, {
      providerId: 'prov_fireworks',
      modelId: 'auto',
      reasoningEffort: 'low',
      activeSessionId: 'sess-1',
    });

    expect(calls).toEqual([
      {
        target: 'provider',
        id: 'prov_fireworks',
        input: { default_model: 'auto', is_default: true },
      },
      {
        target: 'session',
        id: 'sess-1',
        input: { provider_id: 'prov_fireworks', model_id: 'auto', reasoning_effort: 'low' },
      },
    ]);
    expect(result.provider.default_model).toBe('auto');
    expect(result.session?.reasoning_effort).toBe('low');
  });

  it('persists the provider default even without an active session', async () => {
    const calls: string[] = [];
    const client: ModelSelectionApi = {
      providers: {
        update: async (id, input) => {
          calls.push(`provider:${id}:${input.default_model}`);
          return provider({ ...input });
        },
      },
      sessions: {
        update: async () => {
          calls.push('session');
          return session();
        },
      },
    };

    const result = await persistModelSelection(client, {
      providerId: 'prov_fireworks',
      modelId: 'auto',
      reasoningEffort: 'max',
      activeSessionId: null,
    });

    expect(calls).toEqual(['provider:prov_fireworks:auto']);
    expect(result.session).toBeNull();
  });

  it('propagates a session failure instead of swallowing it', async () => {
    let providerCalled = false;
    const client: ModelSelectionApi = {
      providers: {
        update: async (_id, input) => {
          providerCalled = true;
          return provider({ ...input });
        },
      },
      sessions: {
        update: async () => {
          throw new Error('session save failed');
        },
      },
    };

    await expect(
      persistModelSelection(client, {
        providerId: 'prov_fireworks',
        modelId: 'auto',
        reasoningEffort: 'max',
        activeSessionId: 'sess-1',
      }),
    ).rejects.toThrow('session save failed');
    expect(providerCalled).toBe(true);
  });
});
