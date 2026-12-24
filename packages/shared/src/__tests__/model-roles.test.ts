import { describe, expect, it } from 'vitest';
import {
  FALLBACK_EVENT_REASONS,
  MODEL_ROLE_SLOTS,
  fallbackEventSchema,
  modelRoleAssignmentSchema,
  modelRolesSchema,
} from '../model-roles.schema';
import { sessionCreateSchema, sessionUpdateSchema } from '../workspace.schema';
import { chatRequestSchema } from '../chat.schema';

const assignment = (provider_id: string, model_id: string) => ({ provider_id, model_id });

describe('Phase 9 MR-1 model role contracts', () => {
  it('defines the six ordered slots', () => {
    expect(MODEL_ROLE_SLOTS).toEqual([
      'orchestrator',
      'executor',
      'verifier',
      'judge',
      'memory',
      'fallback',
    ]);
  });

  it('allows shared model IDs across independent slots and strict assignments', () => {
    const roles = {
      orchestrator: assignment('prov_climin', 'climin/code-fast'),
      verifier: assignment('prov_climin', 'climin/code-fast'),
      judge: assignment('prov_climin', 'climin/code-fast'),
      memory: assignment('prov_climin', 'climin/code-fast'),
      fallback: assignment('prov_climin', 'climin/code-fast'),
    };
    expect(modelRolesSchema.safeParse(roles).success).toBe(true);
    // Unknown fields and incomplete assignments are rejected.
    expect(modelRolesSchema.safeParse({ ...roles, planner: assignment('p', 'm') }).success).toBe(
      false,
    );
    expect(modelRoleAssignmentSchema.safeParse({ provider_id: 'p' }).success).toBe(false);
    expect(
      modelRolesSchema.safeParse({ orchestrator: { provider_id: 'p', model_id: '  ' } }).success,
    ).toBe(false);
  });

  it('requires verifier + judge together and orchestrator for verified runs', () => {
    expect(
      modelRolesSchema.safeParse({
        orchestrator: assignment('p', 'm'),
        verifier: assignment('p', 'm'),
      }).success,
    ).toBe(false);
    expect(
      modelRolesSchema.safeParse({
        verifier: assignment('p', 'm'),
        judge: assignment('p', 'm'),
      }).success,
    ).toBe(false);
    expect(
      modelRolesSchema.safeParse({
        orchestrator: assignment('p', 'm'),
        verifier: assignment('p', 'm'),
        judge: assignment('p', 'm'),
      }).success,
    ).toBe(true);
  });

  it('accepts model_roles on Code session create/update and rejects Chat/Vibe', () => {
    const roles = { executor: assignment('prov_climin', 'climin/code-fast') };
    expect(
      sessionCreateSchema.safeParse({
        kind: 'code',
        workspace_id: 'ws_1',
        model_roles: roles,
      }).success,
    ).toBe(true);
    expect(
      sessionCreateSchema.safeParse({ kind: 'chat', model_roles: roles }).success,
    ).toBe(false);
    expect(
      sessionCreateSchema.safeParse({
        kind: 'vibe',
        workspace_id: 'ws_1',
        model_roles: roles,
      }).success,
    ).toBe(false);
    expect(sessionUpdateSchema.safeParse({ model_roles: roles }).success).toBe(true);
    expect(sessionUpdateSchema.safeParse({ model_roles: null }).success).toBe(true);
  });

  it('accepts validated per-turn model_roles and skip_planner in chat', () => {
    const base = {
      session_id: 'sess_1',
      messages: [{ id: 'm1', role: 'user', parts: [{ type: 'text', text: 'hi' }] }],
    };
    expect(
      chatRequestSchema.safeParse({
        ...base,
        skip_planner: true,
        model_roles: { orchestrator: assignment('p', 'm') },
      }).success,
    ).toBe(true);
    expect(
      chatRequestSchema.safeParse({
        ...base,
        model_roles: { verifier: assignment('p', 'm') },
      }).success,
    ).toBe(false);
  });
});

describe('Phase 9 MR-2 fallback event contract', () => {
  const base = {
    run_id: 'run_1',
    step: 1,
    role: 'executor',
    source: assignment('prov_primary', 'primary-model'),
    destination: assignment('prov_fallback', 'fallback-model'),
    reason: 'rate_limited',
    skipped: false,
  };

  it('accepts every documented fallback reason with source, destination and role', () => {
    expect(FALLBACK_EVENT_REASONS).toContain('breaker_open');
    for (const reason of FALLBACK_EVENT_REASONS) {
      expect(fallbackEventSchema.safeParse({ ...base, reason }).success).toBe(true);
    }
  });

  it('accepts a skipped event with a visible message and rejects unknown/unsafe shapes', () => {
    expect(
      fallbackEventSchema.safeParse({
        ...base,
        reason: 'incompatible_input',
        skipped: true,
        message: 'Fallback skipped: the fallback model does not support vision.',
      }).success,
    ).toBe(true);
    expect(fallbackEventSchema.safeParse({ ...base, reason: 'made_up' }).success).toBe(false);
    expect(fallbackEventSchema.safeParse({ ...base, extra: true }).success).toBe(false);
    expect(
      fallbackEventSchema.safeParse({
        ...base,
        source: { provider_id: 'p', model_id: 'm', api_key: 'secret' },
      }).success,
    ).toBe(false);
    expect(fallbackEventSchema.safeParse({ ...base, step: 0 }).success).toBe(false);
  });
});
