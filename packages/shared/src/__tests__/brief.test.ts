import { describe, expect, it } from 'vitest';
import {
  MAX_BRIEF_BYTES,
  MAX_BRIEF_CONTEXT_FILES,
  MAX_BRIEF_CRITERIA,
  MAX_BRIEF_STEPS,
  briefEventSchema,
  briefSchema,
} from '../brief.schema';
import { chatRequestSchema } from '../chat.schema';

const validBrief = () => ({
  version: 1,
  goal: 'Add retry with backoff to the GitHub client',
  context: {
    files: [{ path: 'apps/server-go/internal/services/pr.go', why: 'owns the HTTP calls' }],
    notes: 'Keep Retry-After handling.',
  },
  steps: [
    {
      id: 's1',
      title: 'Extract retry helper',
      detail: 'Move retry into helper',
      files: ['apps/server-go/internal/services/pr.go'],
      done_when: 'helper has unit tests',
    },
  ],
  constraints: ['Do not change the public API'],
  acceptance: ['Honor Retry-After on 429'],
  criteria: [
    {
      id: 'c1',
      step_id: 's1',
      kind: 'unit',
      required: true,
      expected: 'The retry respects Retry-After',
      evidence: 'retry test result',
    },
  ],
  risks: [{ level: 'med', note: 'Idempotency-Key replay logic nearby' }],
  questions: [],
});

describe('Phase 9 MR-3 planning Brief contract', () => {
  it('accepts the HARDENING B.4 example and exposes the documented limits', () => {
    expect(briefSchema.safeParse(validBrief()).success).toBe(true);
    expect(MAX_BRIEF_BYTES).toBe(16 * 1024);
    expect(MAX_BRIEF_STEPS).toBe(20);
    expect(MAX_BRIEF_CONTEXT_FILES).toBe(30);
    expect(MAX_BRIEF_CRITERIA).toBe(40);
  });

  it('rejects unknown fields and any permission/tool/approval controls', () => {
    for (const extra of [
      { permissions: { mode: 'full_disk' } },
      { tools: ['run_command'] },
      { skip_approvals: true },
      { policy: 'allow all' },
    ]) {
      expect(briefSchema.safeParse({ ...validBrief(), ...extra }).success).toBe(false);
    }
    const nested = validBrief();
    (nested.steps[0] as Record<string, unknown>).run_command = 'rm -rf';
    expect(briefSchema.safeParse(nested).success).toBe(false);
  });

  it('enforces steps/criteria limits, unique IDs, known steps and expected results', () => {
    const tooManySteps = { ...validBrief(), steps: Array.from({ length: 21 }, (_, i) => ({ id: `s${i}`, title: 'x' })) };
    expect(briefSchema.safeParse(tooManySteps).success).toBe(false);
    const tooManyCriteria = {
      ...validBrief(),
      criteria: Array.from({ length: 41 }, (_, i) => ({
        id: `c${i}`, step_id: 's1', kind: 'unit', required: true, expected: 'ok', evidence: '',
      })),
    };
    expect(briefSchema.safeParse(tooManyCriteria).success).toBe(false);
    const duplicateSteps = { ...validBrief(), steps: [{ id: 's1', title: 'a' }, { id: 's1', title: 'b' }] };
    expect(briefSchema.safeParse(duplicateSteps).success).toBe(false);
    const unknownStep = validBrief();
    unknownStep.criteria[0].step_id = 's9';
    expect(briefSchema.safeParse(unknownStep).success).toBe(false);
    const missingExpected = validBrief();
    missingExpected.criteria[0].expected = '  ';
    expect(briefSchema.safeParse(missingExpected).success).toBe(false);
    const duplicateCriteria = validBrief();
    duplicateCriteria.criteria.push({ ...duplicateCriteria.criteria[0] });
    expect(briefSchema.safeParse(duplicateCriteria).success).toBe(false);
  });

  it('accepts questions and brief_review on chat turns', () => {
    const brief = { ...validBrief(), questions: ['Which file should be updated?'] };
    expect(briefSchema.safeParse(brief).success).toBe(true);
    expect(
      chatRequestSchema.safeParse({
        session_id: 'sess_1',
        brief_review: true,
        messages: [{ id: 'm1', role: 'user', parts: [{ type: 'text', text: 'hi' }] }],
      }).success,
    ).toBe(true);
  });

  it('validates data-brief events including raw-prompt fallback disclosure', () => {
    expect(
      briefEventSchema.safeParse({
        run_id: 'run_1', status: 'ready', brief: validBrief(), evaluation_available: true,
      }).success,
    ).toBe(true);
    expect(
      briefEventSchema.safeParse({
        run_id: 'run_1', status: 'questions', brief: { ...validBrief(), questions: ['Which one?'] },
        evaluation_available: false,
      }).success,
    ).toBe(true);
    expect(
      briefEventSchema.safeParse({
        run_id: 'run_1', status: 'raw_prompt', brief: null, evaluation_available: false,
        message: 'Continuing with the original request without a Brief; evaluation is unavailable.',
      }).success,
    ).toBe(true);
    expect(
      briefEventSchema.safeParse({
        run_id: 'run_1', status: 'ready', brief: validBrief(), evaluation_available: true, extra: 1,
      }).success,
    ).toBe(false);
    expect(
      briefEventSchema.safeParse({
        run_id: 'run_1', status: 'made_up', brief: null, evaluation_available: false,
      }).success,
    ).toBe(false);
  });
});
