import { describe, expect, it } from 'vitest';
import {
  dataLessonEventSchema,
  lessonProposalResponseSchema,
  lessonProposalSchema,
} from '../lesson.schema';

const proposal = {
  id: 'les_1',
  report_id: 'rep_1',
  session_id: 'sess_1',
  run_id: 'run_1',
  attempt: 2,
  brief_version: 1,
  candidate_digest: 'sha256:candidate',
  root_cause: 'Retry-After was ignored.',
  proven_fix: 'Respect Retry-After before retrying.',
  prevention_rule: 'Cover Retry-After in retry tests.',
  evidence_refs: ['vr_1#c1:unit:1'],
  created_at: '2026-12-24T10:00:00.000Z',
};

describe('Phase 9 MR-15 lesson proposal contract', () => {
  it('accepts a bounded proposal and the nullable response wrapper', () => {
    expect(lessonProposalSchema.safeParse(proposal).success).toBe(true);
    expect(dataLessonEventSchema.safeParse(proposal).success).toBe(true);
    expect(lessonProposalResponseSchema.safeParse({ proposal }).success).toBe(true);
    expect(lessonProposalResponseSchema.safeParse({ proposal: null }).success).toBe(true);
  });

  it('rejects empty fields, missing evidence, oversized values and unknown keys', () => {
    expect(lessonProposalSchema.safeParse({ ...proposal, root_cause: '' }).success).toBe(false);
    expect(lessonProposalSchema.safeParse({ ...proposal, evidence_refs: [] }).success).toBe(false);
    expect(
      lessonProposalSchema.safeParse({ ...proposal, evidence_refs: Array(21).fill('vr_1') })
        .success,
    ).toBe(false);
    expect(
      lessonProposalSchema.safeParse({ ...proposal, proven_fix: 'x'.repeat(1001) }).success,
    ).toBe(false);
    expect(lessonProposalSchema.safeParse({ ...proposal, attempt: 0 }).success).toBe(false);
    expect(lessonProposalSchema.safeParse({ ...proposal, extra: true }).success).toBe(false);
    expect(lessonProposalResponseSchema.safeParse({ proposal, extra: true }).success).toBe(false);
  });
});
