import { z } from 'zod';
import { candidateIdentitySchema, evidenceCheckSchema, verificationReportSchema } from './evidence.schema';
import { evaluationFindingSchema, evaluationReportSchema, evaluationVerdictSchema, findingStatusSchema } from './evaluation.schema';
import { correctionEventSchema, correctionStopReasonSchema } from './correction.schema';
import { modelRoleSchema } from './model-roles.schema';

/**
 * Phase 9 MR-16 — the final report for human review (HARDENING.md §B.8).
 *
 * The report is built and validated in Go, bound to the exact candidate
 * identity/diff (and Force worker selection), persisted for restart reopening
 * and reviewed only through an explicit accept / request-changes action.
 * Acceptance never commits, pushes or applies changes; Force Apply remains a
 * separate explicit action. A changed candidate diff or selection marks the
 * report stale and invalidates its verdict.
 */
export const REPORT_STATUSES = ['passed', 'failed', 'blocked', 'incomplete', 'cancelled'] as const;
export const reportStatusSchema = z.enum(REPORT_STATUSES);
export type ReportStatus = z.infer<typeof reportStatusSchema>;

export const REVIEW_STATUSES = ['pending', 'accepted', 'changes_requested'] as const;
export const reviewStatusSchema = z.enum(REVIEW_STATUSES);
export type ReviewStatus = z.infer<typeof reviewStatusSchema>;

export const REVIEW_ACTIONS = ['accept', 'request_changes'] as const;
export const reviewActionSchema = z.enum(REVIEW_ACTIONS);
export type ReviewAction = z.infer<typeof reviewActionSchema>;

export const reviewSubmissionSchema = z
  .object({
    action: reviewActionSchema,
    note: z.string().trim().max(4000).optional(),
  })
  .strict();
export type ReviewSubmission = z.infer<typeof reviewSubmissionSchema>;

export const reportReviewSchema = z
  .object({
    status: reviewStatusSchema,
    note: z.string().optional(),
    reviewed_at: z.string().optional(),
  })
  .strict();
export type ReportReview = z.infer<typeof reportReviewSchema>;

export const reportEndpointSchema = z
  .object({
    provider_id: z.string(),
    model_id: z.string(),
  })
  .strict();
export type ReportEndpoint = z.infer<typeof reportEndpointSchema>;

export const reportFallbackCallSchema = z
  .object({
    call_id: z.string().optional(),
    role: modelRoleSchema,
    source: reportEndpointSchema.optional(),
    destination: reportEndpointSchema,
    reason: z.string().optional(),
    skipped: z.boolean(),
    message: z.string().optional(),
  })
  .strict();
export type ReportFallbackCall = z.infer<typeof reportFallbackCallSchema>;

export const reportUsageCallSchema = z
  .object({
    id: z.string().min(1),
    role: modelRoleSchema,
    attempt: z.number().int().min(1),
    provider_id: z.string().optional(),
    model_id: z.string().min(1),
    status: z.string().min(1),
    input_tokens: z.number().int().min(0),
    output_tokens: z.number().int().min(0),
    cache_read_tokens: z.number().int().min(0),
    cache_creation_tokens: z.number().int().min(0),
    cost_usd: z.number().nullable(),
    fallback_of_call_id: z.string().optional(),
  })
  .strict();
export type ReportUsageCall = z.infer<typeof reportUsageCallSchema>;

export const reportUsageSchema = z
  .object({
    calls: z.array(reportUsageCallSchema),
    input_tokens: z.number().int().min(0),
    output_tokens: z.number().int().min(0),
    cache_read_tokens: z.number().int().min(0),
    cache_creation_tokens: z.number().int().min(0),
    cost_usd: z.number().nullable(),
  })
  .strict();
export type ReportUsage = z.infer<typeof reportUsageSchema>;

export const reportCorrectionsSchema = z
  .object({
    limit: z.number().int().min(0).max(2),
    used: z.number().int().min(0),
    remaining: z.number().int().min(0),
    verdict: evaluationVerdictSchema.optional(),
    stop_reason: correctionStopReasonSchema.optional(),
    events: z.array(correctionEventSchema),
  })
  .strict();
export type ReportCorrections = z.infer<typeof reportCorrectionsSchema>;

export const reportCriterionSchema = z
  .object({
    id: z.string().min(1),
    step_id: z.string().optional(),
    category: z.string().optional(),
    required: z.boolean(),
    expected: z.string(),
    status: findingStatusSchema,
    finding: z.string(),
    evidence_refs: z.array(z.string()),
    checks: z.array(evidenceCheckSchema),
    missing: z.boolean(),
  })
  .strict();
export type ReportCriterion = z.infer<typeof reportCriterionSchema>;

export const reportMissingCheckSchema = z
  .object({
    criterion_id: z.string().min(1),
    step_id: z.string().optional(),
    check_type: z.string().min(1),
    status: z.enum(['failed', 'unavailable', 'denied', 'timed_out', 'cancelled', 'error', 'skipped']),
    required: z.boolean(),
    reason: z.string(),
  })
  .strict();
export type ReportMissingCheck = z.infer<typeof reportMissingCheckSchema>;

export const reportSelectionSchema = z
  .object({
    worker_ids: z.array(z.string()),
    digest: z.string().min(1),
  })
  .strict();
export type ReportSelection = z.infer<typeof reportSelectionSchema>;

/** Full persisted report payload and the `data-review` stream event data. */
export const reviewReportSchema = z
  .object({
    id: z.string().min(1),
    kind: z.enum(['code', 'force']),
    session_id: z.string().optional(),
    run_id: z.string().optional(),
    force_run_id: z.string().optional(),
    workspace_id: z.string().optional(),
    goal: z.string(),
    brief_version: z.number().int().optional(),
    objective_hash: z.string().optional(),
    criteria_digest: z.string().optional(),
    candidate: candidateIdentitySchema,
    candidate_diff: z.string(),
    changed_files: z.array(z.string()),
    diff_truncated: z.boolean(),
    status: reportStatusSchema,
    summary: z.string(),
    reason: z.string().optional(),
    captain_verdict: z.enum(['pass', 'fail']).optional(),
    criteria: z.array(reportCriterionSchema),
    evidence: verificationReportSchema.optional(),
    evaluation: evaluationReportSchema.optional(),
    missing_checks: z.array(reportMissingCheckSchema),
    corrections: reportCorrectionsSchema,
    fallback_calls: z.array(reportFallbackCallSchema),
    usage: reportUsageSchema,
    review: reportReviewSchema,
    stale: z.boolean(),
    stale_reason: z.string().optional(),
    verdict_valid: z.boolean(),
    selection: reportSelectionSchema.optional(),
    created_at: z.string().min(1),
    updated_at: z.string().min(1),
  })
  .strict();
export type ReviewReport = z.infer<typeof reviewReportSchema>;

export const dataReviewEventSchema = reviewReportSchema;
export type DataReviewEvent = z.infer<typeof dataReviewEventSchema>;

export const reviewReportListSchema = z
  .object({
    items: z.array(reviewReportSchema),
    next_cursor: z.string().nullable(),
    has_more: z.boolean(),
  })
  .strict();

export { evaluationFindingSchema };
