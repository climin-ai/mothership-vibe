import fs from 'node:fs';
import path from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { UIMessage } from 'ai';
import type { ReviewReport } from '@mothership/shared';
import { ReportCard } from '@/components/canvas/ReportCard';
import { AgentFeed } from '@/components/canvas/AgentFeed';
import { readLessonEvent, readReviewEvent } from '@/lib/role-events';
import {
  formatReportCost,
  reportCheckStatusLabel,
  reportCorrectionReasonLabel,
  reportOutcomeExplanation,
  reportReviewLabel,
  reportStatusLabel,
  reportStatusTone,
  reportUnresolvedCount,
} from '@/lib/report-ui';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

function report(overrides: Partial<ReviewReport> = {}): ReviewReport {
  return {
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
    },
    candidate_diff:
      'diff --git a/login.ts b/login.ts\n--- a/login.ts\n+++ b/login.ts\n@@ -1 +1 @@\n-old\n+new',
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
            status: 'passed',
            exit_code: 0,
            duration_ms: 120,
            sandbox_layer: 'bwrap',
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
      },
      status: 'passed',
      checks: [],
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
      },
      verdict: 'verified',
      summary: 'All criteria verified.',
      findings: [
        {
          criterion_id: 'c1',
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
    corrections: {
      limit: 2,
      used: 1,
      remaining: 1,
      stop_reason: 'no_progress',
      events: [],
    },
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
          cost_usd: 0.25,
          fallback_of_call_id: 'mc_primary',
        },
      ],
      input_tokens: 20,
      output_tokens: 5,
      cache_read_tokens: 0,
      cache_creation_tokens: 0,
      cost_usd: 0.25,
    },
    review: { status: 'pending' },
    stale: false,
    verdict_valid: true,
    created_at: '2026-12-24T10:00:04.000Z',
    updated_at: '2026-12-24T10:00:04.000Z',
    ...overrides,
  };
}

describe('Phase 9 MR-16 report UI helpers and parser', () => {
  it('labels statuses, reviews, checks, corrections and unresolved counts', () => {
    expect(reportStatusLabel('passed')).toBe('Passed');
    expect(reportStatusLabel('failed')).toBe('Failed');
    expect(reportStatusLabel('incomplete')).toBe('Incomplete');
    expect(reportStatusTone('passed')).toBe('success');
    expect(reportStatusTone('failed')).toBe('danger');
    expect(reportStatusTone('incomplete')).toBe('warning');
    expect(reportReviewLabel('pending')).toBe('Needs review');
    expect(reportReviewLabel('accepted')).toBe('Accepted');
    expect(reportCheckStatusLabel('timed_out')).toBe('Timed out');
    expect(reportCorrectionReasonLabel('no_progress')).toBe('No progress from the correction');
    expect(formatReportCost(null)).toBe('—');
    expect(formatReportCost(0.25)).toBe('$0.25');
    expect(reportUnresolvedCount(report())).toBe(0);
    expect(
      reportUnresolvedCount(
        report({
          missing_checks: [
            {
              criterion_id: 'c2',
              check_type: 'unit',
              status: 'failed',
              required: true,
              reason: 'failed check',
            },
          ],
        }),
      ),
    ).toBe(1);
    expect(
      reportOutcomeExplanation(report({ status: 'incomplete', reason: 'evidence is missing.' })),
    ).toContain('Incomplete');
    expect(
      reportOutcomeExplanation(report({ status: 'incomplete', reason: 'evidence is missing.' })),
    ).toContain('Review the unresolved checks');
    expect(
      reportOutcomeExplanation(
        report({ stale: true, verdict_valid: false, stale_reason: 'diff_changed' }),
      ),
    ).toContain('Stale');
  });

  it('parses valid data-review events and rejects malformed or unrelated parts', () => {
    expect(readReviewEvent({ type: 'data-review', data: report() })?.id).toBe('rep_1');
    expect(
      readReviewEvent({ type: 'data-review', data: { ...report(), status: 'bogus' } }),
    ).toBeNull();
    expect(readReviewEvent({ type: 'data-report', data: report() })).toBeNull();
    expect(readReviewEvent(null)).toBeNull();
  });

  it('parses valid data-lesson proposals and rejects malformed or unrelated parts', () => {
    const proposal = {
      id: 'les_1',
      report_id: 'rep_1',
      run_id: 'run_1',
      attempt: 1,
      candidate_digest: 'sha256:candidate',
      root_cause: 'Retry-After was ignored.',
      proven_fix: 'Respect Retry-After before retrying.',
      prevention_rule: 'Cover Retry-After in retry tests.',
      evidence_refs: ['vr_1#c1:unit:1'],
      created_at: '2026-12-24T10:00:00.000Z',
    };
    expect(readLessonEvent({ type: 'data-lesson', data: proposal })?.id).toBe('les_1');
    expect(
      readLessonEvent({ type: 'data-lesson', data: { ...proposal, evidence_refs: [] } }),
    ).toBeNull();
    expect(readLessonEvent({ type: 'data-review', data: proposal })).toBeNull();
    expect(readLessonEvent(null)).toBeNull();
  });
});

describe('Phase 9 MR-16 ReportCard rendering and keyboard review', () => {
  it('renders one collapsible report with outcome, criteria, evidence, findings, corrections, fallback calls, usage and diff', () => {
    const html = renderToStaticMarkup(
      createElement(ReportCard, { report: report(), defaultOpen: true }),
    );
    for (const snippet of [
      'aria-label="Final report"',
      'aria-expanded="true"',
      'data-report-status="passed"',
      'data-report-stale="false"',
      'Passed — every required criterion and check was verified.',
      'No unresolved checks',
      'Brief v1',
      'Criteria and evidence',
      'data-report-criterion="c1"',
      'data-report-criterion-status="met"',
      'data-evidence-check="c1:unit:1"',
      'data-evidence-status="passed"',
      'Verified with evidence.',
      'exit 0',
      'bwrap',
      'Judge findings',
      'Advisory scores: correctness 95',
      'Corrections',
      '1 used · 1 remaining · limit 2 · No progress from the correction',
      'Fallback calls',
      'primary → fallback',
      'connection_error',
      'Usage',
      '25 tokens',
      '$0.25',
      'fallback',
      'Candidate diff',
      'Show candidate diff',
      'diff --git a/login.ts b/login.ts',
      'Human review',
      'Needs review',
      'Review note',
      'Request changes',
      'Accept report',
      'never commits, pushes or applies changes',
    ]) {
      expect(html).toContain(snippet);
    }
  });

  it('renders failed and incomplete states with unresolved checks and stale review disabled', () => {
    const failed = renderToStaticMarkup(
      createElement(ReportCard, {
        report: report({
          status: 'failed',
          reason: 'criterion c2 is not_met',
          criteria: [
            {
              ...report().criteria[0],
              status: 'not_met',
              finding: 'Mobile layout missing despite green tests.',
            },
          ],
          missing_checks: [
            {
              criterion_id: 'c1',
              step_id: 's1',
              check_type: 'unit',
              status: 'failed',
              required: true,
              reason: 'Mobile layout check failed.',
            },
          ],
        }),
        defaultOpen: true,
      }),
    );
    expect(failed).toContain('data-report-status="failed"');
    expect(failed).toContain('1 unresolved check');
    expect(failed).toContain('Mobile layout missing despite green tests.');
    expect(failed).toContain('Missing checks');

    const incomplete = renderToStaticMarkup(
      createElement(ReportCard, {
        report: report({
          status: 'incomplete',
          reason:
            'Verification evidence and independent judgment are unavailable for the frozen criteria.',
          evaluation: undefined,
          missing_checks: [
            {
              criterion_id: 'c1',
              check_type: 'unit',
              status: 'unavailable',
              required: true,
              reason: 'No verification check was recorded.',
            },
          ],
        }),
        defaultOpen: true,
      }),
    );
    expect(incomplete).toContain('Incomplete — Verification evidence');
    expect(incomplete).toContain('No independent Judge assessment was recorded for this report.');
    expect(incomplete).toContain('No verification check was recorded.');

    const stale = renderToStaticMarkup(
      createElement(ReportCard, {
        report: report({
          stale: true,
          verdict_valid: false,
          stale_reason: 'diff_changed',
          review: {
            status: 'accepted',
            note: 'Earlier review',
            reviewed_at: '2026-12-24T10:01:00.000Z',
          },
        }),
        defaultOpen: true,
      }),
    );
    expect(stale).toContain('data-report-stale="true"');
    expect(stale).toContain('Stale —');
    expect(stale).toContain('This verdict is stale.');
    expect(stale).toContain('disabled=""');
  });

  it('renders the report from the canvas feed and keeps review controls keyboard reachable', () => {
    const message = {
      id: 'm1',
      role: 'assistant',
      parts: [
        { type: 'data-review', data: report({ status: 'incomplete', reason: 'missing evidence' }) },
      ],
    } as unknown as UIMessage;
    const html = renderToStaticMarkup(createElement(AgentFeed, { messages: [message] }));
    expect(html).toContain('data-review-report="rep_1"');
    expect(html).toContain('Incomplete — missing evidence');
    expect(html).toContain('aria-expanded="false"');
    const card = source('components/canvas/ReportCard.tsx');
    for (const snippet of [
      '<button',
      'type="button"',
      'aria-expanded={expanded}',
      'aria-controls={`report-body-${report.id}`}',
      'onClick={() => setExpanded((value) => !value)}',
      'aria-label="Review note"',
      'api.reports.review(',
      'disabled={!canReview}',
      'Propose lesson',
      'api.reports.lesson(',
      'aria-label="Lesson proposal"',
      'never writes files or memory',
    ]) {
      expect(card).toContain(snippet);
    }
  });

  it('enables the lesson action only for an accepted passing non-stale report', () => {
    const pending = renderToStaticMarkup(
      createElement(ReportCard, { report: report(), defaultOpen: true }),
    );
    expect(pending).toContain('Propose lesson');
    const accepted = renderToStaticMarkup(
      createElement(ReportCard, {
        report: report({
          review: { status: 'accepted', note: 'LGTM', reviewed_at: '2026-12-24T10:01:00.000Z' },
        }),
        defaultOpen: true,
      }),
    );
    expect(accepted).toContain('Propose lesson');
    expect(accepted).toContain('The optional Memory model proposes a reusable lesson');
    const stale = renderToStaticMarkup(
      createElement(ReportCard, {
        report: report({
          stale: true,
          verdict_valid: false,
          review: { status: 'accepted' },
        }),
        defaultOpen: true,
      }),
    );
    expect(stale).toContain('Propose lesson');
  });

  it('wires the Force panel to the persisted final report and keeps Apply separate', () => {
    const panel = source('components/inspector/ForcePanel.tsx');
    for (const snippet of [
      "import { ReportCard } from '@/components/canvas/ReportCard'",
      'aria-label="Final report"',
      '<ReportCard report={report} />',
      'loadReport(runId)',
      'report loading…',
    ]) {
      expect(panel).toContain(snippet);
    }
    const store = source('store/force-store.tsx');
    for (const snippet of [
      'report: ReviewReport | null',
      'loadReport: (runId: string) => Promise<ReviewReport | null>',
      'api.force.report(runId, {})',
      'reportLoading',
      'reportError',
      'Could not load the final report.',
    ]) {
      expect(store).toContain(snippet);
    }
    const api = source('lib/api.ts');
    for (const snippet of [
      'reports: {',
      'get: (id: string) => get<ReviewReport>',
      'review: (id: string, input: ReviewSubmission)',
      'report: (id: string, input: { worker_ids?: string[] } = {})',
    ]) {
      expect(api).toContain(snippet);
    }
    // Force Apply remains the existing separate dialog/action.
    const apply = source('components/modals/ApplyWorkersDialog.tsx');
    expect(apply).toContain('Apply selected privates');
    expect(apply).toContain('Conflicts detected — nothing was applied.');
    expect(panel).not.toContain('openApplyDialog');
    expect(panel).not.toContain('Review &amp; apply');
  });
});
