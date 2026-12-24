import { describe, expect, it } from 'vitest';
import {
  REPORT_STATUSES,
  REVIEW_ACTIONS,
  REVIEW_STATUSES,
  dataReviewEventSchema,
  reportCriterionSchema,
  reviewReportSchema,
  reviewSubmissionSchema,
} from '../report.schema';

const report = {
  id: 'rep_1',
  kind: 'code',
  session_id: 'sess_1',
  run_id: 'run_1',
  workspace_id: 'ws_1',
  goal: 'Fix login',
  brief_version: 1,
  objective_hash: 'sha256:objective',
  criteria_digest: 'sha256:criteria',
  candidate: {
    kind: 'workspace',
    workspace_id: 'ws_1',
    base_commit: 'abc123',
    candidate_digest: 'sha256:candidate',
    working_diff_digest: 'sha256:candidate',
    brief_version: 1,
    objective_hash: 'sha256:objective',
    criteria_digest: 'sha256:criteria',
  },
  candidate_diff: 'diff --git a/login.ts b/login.ts\n+fix',
  changed_files: ['login.ts'],
  diff_truncated: false,
  status: 'passed',
  summary: 'All criteria verified.',
  criteria: [
    {
      id: 'c1',
      step_id: 's1',
      category: 'correctness',
      required: true,
      expected: 'Valid login works',
      status: 'met',
      finding: 'Verified with evidence.',
      evidence_refs: ['vr_1#c1:unit:1'],
      checks: [
        {
          id: 'c1:unit:1',
          criterion_id: 'c1',
          step_id: 's1',
          attempt: 1,
          category: 'correctness',
          required: true,
          check_type: 'unit',
          runner: 'npm test',
          target: 'tests/login.test.ts',
          command: ['npm', 'test'],
          status: 'passed',
          exit_code: 0,
          duration_ms: 120,
          evidence_ref: 'vr_1#c1:unit:1',
          candidate_digest: 'sha256:candidate',
        },
      ],
      missing: false,
    },
  ],
  evidence: {
    id: 'vr_1',
    run_id: 'run_1',
    attempt: 1,
    brief_version: 1,
    candidate: {
      kind: 'workspace',
      workspace_id: 'ws_1',
      base_commit: 'abc123',
      candidate_digest: 'sha256:candidate',
      working_diff_digest: 'sha256:candidate',
      brief_version: 1,
      objective_hash: 'sha256:objective',
      criteria_digest: 'sha256:criteria',
    },
    status: 'passed',
    checks: [
      {
        id: 'c1:unit:1',
        criterion_id: 'c1',
        step_id: 's1',
        attempt: 1,
        category: 'correctness',
        required: true,
        check_type: 'unit',
        runner: 'npm test',
        target: 'tests/login.test.ts',
        command: ['npm', 'test'],
        status: 'passed',
        exit_code: 0,
        duration_ms: 120,
        evidence_ref: 'vr_1#c1:unit:1',
        candidate_digest: 'sha256:candidate',
      },
    ],
    started_at: '2026-12-24T10:00:00.000Z',
    finished_at: '2026-12-24T10:00:01.000Z',
    duration_ms: 1000,
  },
  evaluation: {
    id: 'ev_1',
    run_id: 'run_1',
    attempt: 1,
    brief_version: 1,
    objective_hash: 'sha256:objective',
    criteria_digest: 'sha256:criteria',
    evidence_id: 'vr_1',
    candidate: {
      kind: 'workspace',
      workspace_id: 'ws_1',
      base_commit: 'abc123',
      candidate_digest: 'sha256:candidate',
      working_diff_digest: 'sha256:candidate',
      brief_version: 1,
      objective_hash: 'sha256:objective',
      criteria_digest: 'sha256:criteria',
    },
    verdict: 'verified',
    summary: 'All criteria verified.',
    findings: [
      {
        criterion_id: 'c1',
        step_id: 's1',
        category: 'correctness',
        required: true,
        expected: 'Valid login works',
        status: 'met',
        finding: 'Verified with evidence.',
        evidence_refs: ['vr_1#c1:unit:1'],
      },
    ],
    scores: { correctness: 95 },
    started_at: '2026-12-24T10:00:02.000Z',
    finished_at: '2026-12-24T10:00:03.000Z',
    duration_ms: 1000,
  },
  missing_checks: [],
  corrections: { limit: 2, used: 0, remaining: 2, events: [] },
  fallback_calls: [
    {
      call_id: 'mc_fallback',
      role: 'executor',
      source: { provider_id: 'prov_a', model_id: 'primary' },
      destination: { provider_id: 'prov_b', model_id: 'fallback' },
      reason: 'connection_error',
      skipped: false,
    },
  ],
  usage: {
    calls: [
      {
        id: 'mc_fallback',
        role: 'executor',
        attempt: 1,
        provider_id: 'prov_b',
        model_id: 'fallback',
        status: 'completed',
        input_tokens: 20,
        output_tokens: 5,
        cache_read_tokens: 0,
        cache_creation_tokens: 0,
        cost_usd: null,
        fallback_of_call_id: 'mc_primary',
      },
    ],
    input_tokens: 20,
    output_tokens: 5,
    cache_read_tokens: 0,
    cache_creation_tokens: 0,
    cost_usd: null,
  },
  review: { status: 'pending' },
  stale: false,
  verdict_valid: true,
  created_at: '2026-12-24T10:00:04.000Z',
  updated_at: '2026-12-24T10:00:04.000Z',
};

describe('Phase 9 MR-16 final report contract', () => {
  it('enumerates report statuses, review states and review actions', () => {
    expect(REPORT_STATUSES).toEqual(['passed', 'failed', 'blocked', 'incomplete', 'cancelled']);
    expect(REVIEW_STATUSES).toEqual(['pending', 'accepted', 'changes_requested']);
    expect(REVIEW_ACTIONS).toEqual(['accept', 'request_changes']);
  });

  it('validates a complete pass report with evidence, Judge findings, corrections, fallback calls and usage', () => {
    expect(reviewReportSchema.safeParse(report).success).toBe(true);
    expect(dataReviewEventSchema.safeParse(report).success).toBe(true);
    expect(reportCriterionSchema.safeParse(report.criteria[0]).success).toBe(true);
    expect(
      reviewReportSchema.safeParse({
        ...report,
        status: 'failed',
        criteria: [
          {
            ...report.criteria[0],
            status: 'not_met',
            finding: 'Mobile layout missing.',
          },
        ],
        missing_checks: [
          {
            criterion_id: 'c1',
            step_id: 's1',
            check_type: 'unit',
            status: 'failed',
            required: true,
            reason: 'layout check failed',
          },
        ],
        review: { status: 'changes_requested', note: 'Fix mobile layout', reviewed_at: '2026-12-24T10:01:00.000Z' },
      }).success,
    ).toBe(true);
  });

  it('validates Force report selection and stale/incomplete fields', () => {
    expect(
      reviewReportSchema.safeParse({
        ...report,
        kind: 'force',
        force_run_id: 'fr_1',
        status: 'incomplete',
        reason: 'Verification evidence and independent judgment are unavailable for the frozen criteria.',
        captain_verdict: 'pass',
        evidence: undefined,
        evaluation: undefined,
        selection: { worker_ids: ['fm_1', 'fm_2'], digest: 'sha256:selection' },
        stale: true,
        stale_reason: 'diff_changed',
        verdict_valid: false,
      }).success,
    ).toBe(true);
  });

  it('rejects unknown fields, bad statuses and invalid review submissions', () => {
    expect(reviewReportSchema.safeParse({ ...report, extra: true }).success).toBe(false);
    expect(reviewReportSchema.safeParse({ ...report, status: 'ok' }).success).toBe(false);
    expect(reviewReportSchema.safeParse({ ...report, corrections: { limit: 3, used: 0, remaining: 3, events: [] } }).success).toBe(false);
    expect(reviewSubmissionSchema.safeParse({ action: 'accept', note: 'Looks good' }).success).toBe(true);
    expect(reviewSubmissionSchema.safeParse({ action: 'accept' }).success).toBe(true);
    expect(reviewSubmissionSchema.safeParse({ action: 'ship' }).success).toBe(false);
    expect(reviewSubmissionSchema.safeParse({ action: 'accept', extra: 1 }).success).toBe(false);
    expect(reviewSubmissionSchema.safeParse({ action: 'request_changes', note: 'x'.repeat(4001) }).success).toBe(false);
  });
});
