import { describe, expect, it } from 'vitest';
import {
  CRITERION_CATEGORIES,
  CRITERION_CHECK_TYPES,
  briefEventSchema,
  briefSchema,
} from '../brief.schema';

const loginBrief = () => ({
  version: 1,
  goal: 'Add login validation',
  context: { files: [], notes: '' },
  steps: [{ id: 's1', title: 'Validate login', detail: '', files: [], done_when: 'tests pass' }],
  constraints: [],
  acceptance: ['Covers success, invalid credentials, empty inputs and regressions'],
  criteria: [
    {
      id: 'c-success', step_id: 's1', kind: 'unit', category: 'correctness', required: true,
      expected: 'Valid credentials sign in',
      checks: [{ type: 'unit', target: 'tests/login.test.ts' }],
      evidence: '', evidence_requirements: ['login success test output'],
    },
    {
      id: 'c-invalid', step_id: 's1', kind: 'integration', category: 'edge_case', required: true,
      expected: 'Invalid credentials rejected',
      checks: [{ type: 'integration', target: 'tests/login-invalid.test.ts' }],
      evidence_requirements: ['invalid credentials integration output'],
    },
    {
      id: 'c-empty', step_id: 's1', kind: 'unit', category: 'edge_case', required: true,
      expected: 'Empty inputs rejected',
      check_type: 'unit',
      evidence_requirements: ['empty input validation output'],
    },
    {
      id: 'c-regression', step_id: 's1', kind: 'e2e', category: 'regression', required: true,
      expected: 'Existing auth flows still work',
      checks: [{ type: 'e2e', target: 'e2e/login.spec.ts' }],
      evidence_requirements: ['regression e2e output'],
    },
  ],
  risks: [],
  questions: [],
});

describe('Phase 9 MR-12 evaluation criteria contract', () => {
  it('exposes the documented criterion categories and check types', () => {
    expect(CRITERION_CATEGORIES).toEqual(['correctness', 'edge_case', 'regression', 'end_to_end']);
    expect(CRITERION_CHECK_TYPES).toEqual(['unit', 'integration', 'lint', 'type', 'build', 'e2e']);
  });

  it('accepts the login fixture with stable IDs, categories, checks and evidence requirements', () => {
    const parsed = briefSchema.parse(loginBrief());
    expect(parsed.criteria.map((c) => c.id)).toEqual(['c-success', 'c-invalid', 'c-empty', 'c-regression']);
    expect(parsed.criteria.map((c) => c.category)).toEqual(['correctness', 'edge_case', 'edge_case', 'regression']);
    expect(parsed.criteria[0]?.checks?.[0]).toEqual({ type: 'unit', target: 'tests/login.test.ts' });
    expect(parsed.criteria[0]?.evidence_requirements).toEqual(['login success test output']);
  });

  it('rejects arbitrary commands, shell operators, unknown fields and duplicate IDs', () => {
    const command = loginBrief();
    (command.criteria[0] as Record<string, unknown>).command = 'rm -rf /';
    expect(briefSchema.safeParse(command).success).toBe(false);

    const checkCommand = loginBrief();
    (checkCommand.criteria[0]!.checks![0] as Record<string, unknown>).command = 'curl http://evil';
    expect(briefSchema.safeParse(checkCommand).success).toBe(false);

    const shellType = loginBrief();
    (shellType.criteria[0]!.checks![0] as Record<string, unknown>).type = 'shell';
    expect(briefSchema.safeParse(shellType).success).toBe(false);

    const shellTarget = loginBrief();
    shellTarget.criteria[0]!.checks![0]!.target = 'tests/login.test.ts; rm -rf /';
    expect(briefSchema.safeParse(shellTarget).success).toBe(false);

    const escape = loginBrief();
    escape.criteria[0]!.checks![0]!.target = '../escape.test.ts';
    expect(briefSchema.safeParse(escape).success).toBe(false);

    const duplicate = loginBrief();
    duplicate.criteria.push({ ...duplicate.criteria[0]! });
    expect(briefSchema.safeParse(duplicate).success).toBe(false);

    const emptyChecks = loginBrief();
    (emptyChecks.criteria[0] as Record<string, unknown>).checks = [];
    expect(briefSchema.safeParse(emptyChecks).success).toBe(false);

    const missingEvidence = loginBrief();
    missingEvidence.criteria[0]!.evidence_requirements = [];
    expect(briefSchema.safeParse(missingEvidence).success).toBe(false);
  });

  it('accepts frozen data-brief events with objective hash and keeps strict shape', () => {
    expect(
      briefEventSchema.safeParse({
        run_id: 'run_1', status: 'ready', brief: loginBrief(), evaluation_available: true,
        frozen: true, objective_hash: 'sha256:abc',
      }).success,
    ).toBe(true);
    expect(
      briefEventSchema.safeParse({
        run_id: 'run_1', status: 'ready', brief: loginBrief(), evaluation_available: true, extra: 1,
      }).success,
    ).toBe(false);
  });

  it('still accepts legacy criteria with kind and evidence fields', () => {
    const legacy = {
      version: 1, goal: 'Legacy', context: { files: [], notes: '' },
      steps: [{ id: 's1', title: 'step' }],
      constraints: [], acceptance: [],
      criteria: [{ id: 'c1', step_id: 's1', kind: 'unit', required: true, expected: 'works', evidence: 'test' }],
      risks: [], questions: [],
    };
    expect(briefSchema.safeParse(legacy).success).toBe(true);
    expect(
      briefSchema.safeParse({
        ...legacy,
        criteria: [{ ...legacy.criteria[0], kind: 'regression' }],
      }).success,
    ).toBe(true);
  });
});
