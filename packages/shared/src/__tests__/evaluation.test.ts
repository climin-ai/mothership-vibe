import { describe, expect, it } from 'vitest';
import {
  EVALUATION_SCORE_CATEGORIES,
  EVALUATION_VERDICTS,
  FINDING_STATUSES,
  dataEvaluationEventSchema,
  evaluationReportSchema,
  evaluationVerdictSchema,
  judgeAssessmentSchema,
} from '../evaluation.schema';

const candidate = {
  kind: 'workspace',
  workspace_id: 'ws_1',
  base_commit: 'abc123',
  candidate_digest: 'sha256:candidate',
  working_diff_digest: 'sha256:candidate',
  brief_version: 1,
  objective_hash: 'sha256:objective',
  criteria_digest: 'sha256:criteria',
};

const assessment = {
  summary: 'All required criteria are supported by evidence.',
  findings: [
    {
      criterion_id: 'c1',
      status: 'met',
      finding: 'Login success and invalid credentials are covered.',
      evidence_refs: ['vr_1#c1:unit:1'],
    },
  ],
  scores: { correctness: 90, edge_cases: 80, coverage: 90, code_quality: 85, regressions: 88 },
};

const report = {
  id: 'ev_1',
  run_id: 'run_1',
  attempt: 1,
  brief_version: 1,
  objective_hash: 'sha256:objective',
  criteria_digest: 'sha256:criteria',
  evidence_id: 'vr_1',
  candidate,
  verdict: 'verified',
  summary: assessment.summary,
  findings: [
    {
      criterion_id: 'c1',
      step_id: 's1',
      category: 'correctness',
      required: true,
      expected: 'Login works',
      status: 'met',
      finding: 'Covered.',
      evidence_refs: ['vr_1#c1:unit:1'],
    },
  ],
  scores: { correctness: 90, coverage: 90 },
  started_at: '2026-12-24T10:00:00.000Z',
  finished_at: '2026-12-24T10:00:01.000Z',
  duration_ms: 1000,
};

describe('Phase 9 MR-13 independent evaluation contract', () => {
  it('enumerates verdicts, finding statuses and advisory score categories', () => {
    expect(EVALUATION_VERDICTS).toEqual(['verified', 'failed', 'blocked', 'incomplete', 'cancelled']);
    expect(FINDING_STATUSES).toEqual(['met', 'not_met', 'unverified']);
    expect(EVALUATION_SCORE_CATEGORIES).toEqual([
      'correctness', 'edge_cases', 'coverage', 'code_quality', 'regressions',
    ]);
    expect(evaluationVerdictSchema.parse('failed')).toBe('failed');
  });

  it('validates the strict Judge assessment shape', () => {
    expect(judgeAssessmentSchema.safeParse(assessment).success).toBe(true);
    expect(judgeAssessmentSchema.safeParse({ ...assessment, verdict: 'verified' }).success).toBe(false);
    expect(
      judgeAssessmentSchema.safeParse({
        ...assessment,
        findings: [{ criterion_id: 'c1', status: 'met', finding: 'x', evidence_refs: [] }],
      }).success,
    ).toBe(false);
    expect(
      judgeAssessmentSchema.safeParse({ ...assessment, scores: { correctness: 101 } }).success,
    ).toBe(false);
    expect(
      judgeAssessmentSchema.safeParse({ ...assessment, scores: { made_up: 50 } }).success,
    ).toBe(false);
  });

  it('validates the Go-derived evaluation report and data-evaluation event', () => {
    expect(evaluationReportSchema.safeParse(report).success).toBe(true);
    expect(dataEvaluationEventSchema.safeParse(report).success).toBe(true);
    expect(
      evaluationReportSchema.safeParse({ ...report, verdict: 'maybe' }).success,
    ).toBe(false);
    expect(
      evaluationReportSchema.safeParse({ ...report, findings: [{ ...report.findings[0], extra: 1 }] }).success,
    ).toBe(false);
  });
});
