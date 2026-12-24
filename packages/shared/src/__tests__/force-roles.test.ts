import { describe, expect, it } from 'vitest';
import { forceLaunchSchema, forceRankModelRole } from '../force.schema';

const assignment = (provider_id: string, model_id: string) => ({ provider_id, model_id });

describe('Phase 9 MR-7 Force model assignments and Brief contract', () => {
  it('maps Force ranks to logical model roles', () => {
    expect(forceRankModelRole('major')).toBe('orchestrator');
    expect(forceRankModelRole('private')).toBe('executor');
    expect(forceRankModelRole('captain')).toBe('verifier');
  });

  it('accepts an eligible Code model_roles snapshot and a validated Brief on launch', () => {
    const parsed = forceLaunchSchema.parse({
      workspace_id: 'ws_1',
      goal: 'Map ranks',
      provider_id: 'prov_exec',
      model_id: 'exec-model',
      model_roles: {
        orchestrator: assignment('prov_plan', 'plan-model'),
        executor: assignment('prov_exec', 'exec-model'),
        verifier: assignment('prov_verify', 'verify-model'),
        judge: assignment('prov_verify', 'verify-model'),
      },
      brief: {
        version: 1,
        goal: 'Map ranks',
        context: { files: [], notes: '' },
        steps: [{ id: 's1', title: 'Add helper', detail: '', files: [], done_when: '' }],
        constraints: [],
        acceptance: [],
        criteria: [
          { id: 'c1', step_id: 's1', kind: 'unit', required: true, expected: 'works', evidence: 'test' },
        ],
        risks: [],
        questions: [],
      },
    });
    expect(parsed.model_roles?.verifier?.provider_id).toBe('prov_verify');
    expect(parsed.brief?.goal).toBe('Map ranks');
    expect(forceLaunchSchema.parse({ workspace_id: 'ws_1', goal: 'No roles', model_roles: null }).model_roles).toBeNull();
  });

  it('rejects malformed roles, paired-role violations and unknown fields', () => {
    expect(
      forceLaunchSchema.safeParse({
        workspace_id: 'ws_1', goal: 'x',
        model_roles: { verifier: assignment('p', 'm') },
      }).success,
    ).toBe(false);
    expect(
      forceLaunchSchema.safeParse({
        workspace_id: 'ws_1', goal: 'x',
        model_roles: { planner: assignment('p', 'm') },
      }).success,
    ).toBe(false);
    expect(
      forceLaunchSchema.safeParse({ workspace_id: 'ws_1', goal: 'x', unknown: true }).success,
    ).toBe(false);
  });
});
