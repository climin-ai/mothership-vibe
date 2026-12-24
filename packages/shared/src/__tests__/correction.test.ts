import { describe, expect, it } from 'vitest';
import {
  CORRECTION_STATUSES,
  CORRECTION_STOP_REASONS,
  correctionEventSchema,
  dataCorrectionEventSchema,
} from '../correction.schema';

const event = {
  id: 'cor_1',
  run_id: 'run_1',
  attempt: 1,
  brief_version: 2,
  objective_hash: 'sha256:objective',
  criteria_digest: 'sha256:criteria',
  status: 'dispatched',
  correction_limit: 2,
  corrections_used: 1,
  corrections_remaining: 1,
  previous_candidate_digest: 'sha256:old',
  candidate_digest: 'sha256:old',
  evaluation_id: 'ev_1',
  evidence_id: 'vr_1',
  findings: [
    {
      criterion_id: 'c1',
      status: 'not_met',
      finding: 'Mobile layout is missing.',
      required: true,
      evidence_refs: ['vr_1#c1:unit:1'],
    },
  ],
  assignments: [
    {
      target: { kind: 'executor', role: 'executor', member_name: 'executor' },
      findings: [
        {
          criterion_id: 'c1',
          status: 'not_met',
          finding: 'Mobile layout is missing.',
          required: true,
          evidence_refs: ['vr_1#c1:unit:1'],
        },
      ],
    },
  ],
  started_at: '2026-12-24T10:00:00.000Z',
};

describe('Phase 9 MR-14 bounded correction progress contract', () => {
  it('enumerates statuses and stop reasons', () => {
    expect(CORRECTION_STATUSES).toEqual(['dispatched', 'verified', 'stopped']);
    expect(CORRECTION_STOP_REASONS).toEqual([
      'exhausted', 'no_progress', 'repeated_failure', 'cancelled', 'policy_denied',
      'missing_approval', 'unsafe_action', 'blocked', 'incomplete', 'interrupted',
      'in_progress', 'error',
    ]);
  });

  it('validates dispatched and stopped events with assignments and budget', () => {
    expect(correctionEventSchema.safeParse(event).success).toBe(true);
    expect(dataCorrectionEventSchema.safeParse(event).success).toBe(true);
    expect(
      correctionEventSchema.safeParse({
        ...event,
        status: 'stopped',
        reason: 'no_progress',
        candidate_digest: 'sha256:old',
        finished_at: '2026-12-24T10:00:01.000Z',
        duration_ms: 1000,
      }).success,
    ).toBe(true);
    expect(
      correctionEventSchema.safeParse({
        ...event,
        assignments: [
          {
            target: { kind: 'private', role: 'private', member_id: 'fm_1', member_name: 'private-1' },
            findings: event.findings,
          },
        ],
      }).success,
    ).toBe(true);
  });

  it('rejects invalid budget bounds, statuses and unknown fields', () => {
    expect(correctionEventSchema.safeParse({ ...event, correction_limit: 3 }).success).toBe(false);
    expect(correctionEventSchema.safeParse({ ...event, corrections_remaining: -1 }).success).toBe(false);
    expect(correctionEventSchema.safeParse({ ...event, status: 'maybe' }).success).toBe(false);
    expect(correctionEventSchema.safeParse({ ...event, reason: 'made_up' }).success).toBe(false);
    expect(correctionEventSchema.safeParse({ ...event, extra: 1 }).success).toBe(false);
    expect(
      correctionEventSchema.safeParse({
        ...event,
        assignments: [{ target: { kind: 'major' }, findings: event.findings }],
      }).success,
    ).toBe(false);
  });
});
