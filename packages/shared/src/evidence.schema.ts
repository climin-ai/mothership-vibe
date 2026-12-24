import { z } from 'zod';

/**
 * Phase 9 MR-11 — independent candidate verification evidence
 * (HARDENING.md §B.10).
 *
 * Evidence binds each check result to the exact candidate identity, Brief
 * revision/objective/criteria digest, check identity, exit status, duration
 * and bounded redacted output. It never contains transcripts or credentials.
 */
export const VERIFICATION_STATUSES = [
  'passed',
  'failed',
  'blocked',
  'incomplete',
  'cancelled',
  'conflict',
] as const;
export const verificationStatusSchema = z.enum(VERIFICATION_STATUSES);
export type VerificationStatus = z.infer<typeof verificationStatusSchema>;

export const EVIDENCE_CHECK_STATUSES = [
  'passed',
  'failed',
  'unavailable',
  'denied',
  'timed_out',
  'cancelled',
  'error',
  'skipped',
] as const;
export const evidenceCheckStatusSchema = z.enum(EVIDENCE_CHECK_STATUSES);
export type EvidenceCheckStatus = z.infer<typeof evidenceCheckStatusSchema>;

export const EVIDENCE_CHECK_TYPES = [
  'unit',
  'integration',
  'lint',
  'type',
  'build',
  'e2e',
  'browser',
] as const;
export const evidenceCheckTypeSchema = z.enum(EVIDENCE_CHECK_TYPES);
export type EvidenceCheckType = z.infer<typeof evidenceCheckTypeSchema>;

export const candidateBranchSchema = z
  .object({
    member_id: z.string().min(1),
    name: z.string().min(1),
    branch: z.string().min(1),
    tip_commit: z.string().min(1),
  })
  .strict();
export type CandidateBranch = z.infer<typeof candidateBranchSchema>;

export const candidateIdentitySchema = z
  .object({
    kind: z.enum(['workspace', 'force']).default('workspace'),
    workspace_id: z.string().optional(),
    base_commit: z.string().default(''),
    candidate_digest: z.string().min(1),
    working_diff_digest: z.string().optional(),
    branches: z.array(candidateBranchSchema).optional(),
    brief_version: z.number().int().min(1).optional(),
    objective_hash: z.string().optional(),
    criteria_digest: z.string().optional(),
  })
  .strict();
export type CandidateIdentity = z.infer<typeof candidateIdentitySchema>;

export const evidenceCheckSchema = z
  .object({
    id: z.string().min(1),
    criterion_id: z.string().min(1),
    step_id: z.string().optional(),
    attempt: z.number().int().min(1),
    category: z.string().optional(),
    required: z.boolean(),
    check_type: z.string().min(1),
    runner: z.string().optional(),
    target: z.string().optional(),
    command: z.array(z.string()).optional(),
    status: evidenceCheckStatusSchema,
    exit_code: z.number().int().nullable().optional(),
    duration_ms: z.number().int().min(0),
    output: z.string().optional(),
    truncated: z.boolean().optional(),
    sandbox_layer: z.string().optional(),
    evidence_ref: z.string().min(1),
    reason: z.string().optional(),
    candidate_digest: z.string().min(1),
  })
  .strict();
export type EvidenceCheck = z.infer<typeof evidenceCheckSchema>;

export const verificationReportSchema = z
  .object({
    id: z.string().min(1),
    run_id: z.string().optional(),
    attempt: z.number().int().min(1),
    brief_version: z.number().int().min(1).optional(),
    candidate: candidateIdentitySchema,
    status: verificationStatusSchema,
    checks: z.array(evidenceCheckSchema),
    started_at: z.string().min(1),
    finished_at: z.string().min(1),
    duration_ms: z.number().int().min(0),
    reason: z.string().optional(),
  })
  .strict();
export type VerificationReport = z.infer<typeof verificationReportSchema>;

/** `data-verification` stream payload (docs/API.md §7.1). */
export const verificationEventSchema = verificationReportSchema;
export const dataVerificationEventSchema = verificationEventSchema;
export type VerificationEvent = z.infer<typeof verificationEventSchema>;

/** Browser checks are explicitly unavailable until BR-4. */
export const BROWSER_CHECKS_UNAVAILABLE_REASON =
  'Browser checks are unavailable until BR-4.';
