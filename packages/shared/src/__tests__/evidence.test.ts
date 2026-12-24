import { describe, expect, it } from 'vitest';
import {
  BROWSER_CHECKS_UNAVAILABLE_REASON,
  EVIDENCE_CHECK_STATUSES,
  EVIDENCE_CHECK_TYPES,
  VERIFICATION_STATUSES,
  candidateIdentitySchema,
  evidenceCheckSchema,
  verificationEventSchema,
  verificationReportSchema,
} from '../evidence.schema';

const candidate = {
  kind: 'force',
  workspace_id: 'ws_1',
  base_commit: 'abc123',
  candidate_digest: 'sha256:candidate',
  working_diff_digest: 'sha256:candidate',
  branches: [
    { member_id: 'fm_1', name: 'private-1', branch: 'vibe/force-fr_1/private-1', tip_commit: 'def456' },
    { member_id: 'fm_2', name: 'private-2', branch: 'vibe/force-fr_1/private-2', tip_commit: 'ghi789' },
  ],
  brief_version: 2,
  objective_hash: 'sha256:objective',
  criteria_digest: 'sha256:criteria',
};

const check = {
  id: 'c1:unit:1',
  criterion_id: 'c1',
  step_id: 's1',
  attempt: 1,
  category: 'correctness',
  required: true,
  check_type: 'unit',
  runner: 'go-test',
  target: 'tests/login',
  command: ['go', 'test', 'tests/login'],
  status: 'passed',
  exit_code: 0,
  duration_ms: 42,
  output: 'ok',
  truncated: false,
  sandbox_layer: 'bwrap+landlock+seccomp',
  evidence_ref: 'vr_1#c1:unit:1',
  candidate_digest: 'sha256:candidate',
};

const report = {
  id: 'vr_1',
  run_id: 'run_1',
  attempt: 1,
  brief_version: 2,
  candidate,
  status: 'passed',
  checks: [check],
  started_at: '2026-12-24T10:00:00.000Z',
  finished_at: '2026-12-24T10:00:01.000Z',
  duration_ms: 1000,
};

describe('Phase 9 MR-11 verification evidence contract', () => {
  it('enumerates verification and check statuses and check types', () => {
    expect(VERIFICATION_STATUSES).toEqual([
      'passed', 'failed', 'blocked', 'incomplete', 'cancelled', 'conflict',
    ]);
    expect(EVIDENCE_CHECK_STATUSES).toEqual([
      'passed', 'failed', 'unavailable', 'denied', 'timed_out', 'cancelled', 'error', 'skipped',
    ]);
    expect(EVIDENCE_CHECK_TYPES).toEqual([
      'unit', 'integration', 'lint', 'type', 'build', 'e2e', 'browser',
    ]);
    expect(BROWSER_CHECKS_UNAVAILABLE_REASON).toContain('BR-4');
  });

  it('validates candidate identity, bounded redacted check evidence and the report', () => {
    expect(candidateIdentitySchema.safeParse(candidate).success).toBe(true);
    expect(evidenceCheckSchema.safeParse(check).success).toBe(true);
    expect(verificationReportSchema.safeParse(report).success).toBe(true);
    expect(verificationEventSchema.safeParse(report).success).toBe(true);
    expect(
      verificationReportSchema.safeParse({
        ...report,
        checks: [{ ...check, status: 'timed_out', exit_code: null, output: '', truncated: true }],
        status: 'failed',
      }).success,
    ).toBe(true);
  });

  it('rejects unknown fields, missing candidate identity and malformed statuses', () => {
    expect(verificationReportSchema.safeParse({ ...report, extra: true }).success).toBe(false);
    expect(
      verificationReportSchema.safeParse({ ...report, candidate: { ...candidate, candidate_digest: '' } }).success,
    ).toBe(false);
    expect(
      verificationReportSchema.safeParse({ ...report, checks: [{ ...check, extra: 1 }] }).success,
    ).toBe(false);
    expect(
      verificationReportSchema.safeParse({ ...report, checks: [{ ...check, status: 'maybe' }] }).success,
    ).toBe(false);
    expect(
      candidateIdentitySchema.safeParse({ ...candidate, kind: 'other' }).success,
    ).toBe(false);
  });
});
