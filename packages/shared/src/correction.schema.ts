import { z } from 'zod';
import { findingStatusSchema } from './evaluation.schema';

/**
 * Phase 9 MR-14 — bounded correction budget and progress events
 * (HARDENING.md §B.10).
 *
 * One shared counter covers the whole parent turn across workers. Findings are
 * routed only to the original Executor or the owning Private; Go reserves a
 * round atomically before dispatch and never refills the budget on restart.
 */
export const CORRECTION_STATUSES = ['dispatched', 'verified', 'stopped'] as const;
export const correctionStatusSchema = z.enum(CORRECTION_STATUSES);
export type CorrectionStatus = z.infer<typeof correctionStatusSchema>;

export const CORRECTION_STOP_REASONS = [
  'exhausted',
  'no_progress',
  'repeated_failure',
  'cancelled',
  'policy_denied',
  'missing_approval',
  'unsafe_action',
  'blocked',
  'incomplete',
  'interrupted',
  'in_progress',
  'error',
] as const;
export const correctionStopReasonSchema = z.enum(CORRECTION_STOP_REASONS);
export type CorrectionStopReason = z.infer<typeof correctionStopReasonSchema>;

export const correctionTargetSchema = z
  .object({
    kind: z.enum(['executor', 'private']),
    role: z.string().optional(),
    member_id: z.string().optional(),
    member_name: z.string().optional(),
  })
  .strict();
export type CorrectionTarget = z.infer<typeof correctionTargetSchema>;

export const correctionFindingSchema = z
  .object({
    criterion_id: z.string().min(1),
    status: findingStatusSchema,
    finding: z.string().min(1),
    required: z.boolean(),
    evidence_refs: z.array(z.string()).default([]),
  })
  .strict();
export type CorrectionFinding = z.infer<typeof correctionFindingSchema>;

export const correctionAssignmentSchema = z
  .object({
    target: correctionTargetSchema,
    findings: z.array(correctionFindingSchema).min(1),
  })
  .strict();
export type CorrectionAssignment = z.infer<typeof correctionAssignmentSchema>;

/** `data-correction` stream payload. */
export const correctionEventSchema = z
  .object({
    id: z.string().min(1),
    run_id: z.string().min(1),
    attempt: z.number().int().min(1),
    brief_version: z.number().int().min(1),
    objective_hash: z.string().optional(),
    criteria_digest: z.string().optional(),
    status: correctionStatusSchema,
    reason: correctionStopReasonSchema.optional().or(z.literal('')),
    correction_limit: z.number().int().min(0).max(2),
    corrections_used: z.number().int().min(0),
    corrections_remaining: z.number().int().min(0),
    previous_candidate_digest: z.string().optional(),
    candidate_digest: z.string().optional(),
    evaluation_id: z.string().optional(),
    evidence_id: z.string().optional(),
    findings: z.array(correctionFindingSchema).default([]),
    assignments: z.array(correctionAssignmentSchema).default([]),
    started_at: z.string().min(1),
    finished_at: z.string().optional(),
    duration_ms: z.number().int().min(0).optional(),
  })
  .strict();
export type CorrectionEvent = z.infer<typeof correctionEventSchema>;

export const dataCorrectionEventSchema = correctionEventSchema;
export type DataCorrectionEvent = z.infer<typeof dataCorrectionEventSchema>;
