import { z } from 'zod';

/**
 * Phase 9 MR-1 — model role assignments (PRD V2.15, HARDENING.md §B.1/B.7).
 *
 * Roles are opt-in for Code only. A role assignment changes which model a
 * stage uses and grants no capabilities. Only provider/model IDs are stored;
 * two slots may reuse the same model with separate contexts.
 */
export const MODEL_ROLE_SLOTS = [
  'orchestrator',
  'executor',
  'verifier',
  'judge',
  'memory',
  'fallback',
] as const;
export type ModelRole = (typeof MODEL_ROLE_SLOTS)[number];

export const modelRoleSchema = z.enum(MODEL_ROLE_SLOTS);

export const modelRoleAssignmentSchema = z
  .object({
    provider_id: z.string().trim().min(1).max(128),
    model_id: z.string().trim().min(1).max(256),
  })
  .strict();
export type ModelRoleAssignment = z.infer<typeof modelRoleAssignmentSchema>;

export const modelRolesSchema = z
  .object({
    orchestrator: modelRoleAssignmentSchema.optional(),
    executor: modelRoleAssignmentSchema.optional(),
    verifier: modelRoleAssignmentSchema.optional(),
    judge: modelRoleAssignmentSchema.optional(),
    memory: modelRoleAssignmentSchema.optional(),
    fallback: modelRoleAssignmentSchema.optional(),
  })
  .strict()
  .superRefine((roles, ctx) => {
    const hasVerifier = roles.verifier !== undefined;
    const hasJudge = roles.judge !== undefined;
    if (hasVerifier !== hasJudge) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: [hasVerifier ? 'judge' : 'verifier'],
        message: 'Verifier and Judge must be assigned together',
      });
    }
    if (hasVerifier && hasJudge && !roles.orchestrator) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['orchestrator'],
        message: 'Verified runs require an Orchestrator assignment',
      });
    }
  });
export type ModelRoles = z.infer<typeof modelRolesSchema>;

/** Request field: omitted = unchanged, null/{} = roles off, object = assignment. */
export const modelRolesOptionSchema = modelRolesSchema.nullable().optional();

/** True when a model_roles value carries at least one slot. */
export function hasModelRoleAssignments(
  roles: ModelRoles | null | undefined,
): roles is ModelRoles {
  return Boolean(roles && Object.keys(roles).length > 0);
}

/**
 * Phase 9 MR-2 — `data-fallback` stream event (HARDENING.md §B.6/B.7).
 *
 * Emitted when a failed model call switches to the explicitly selected
 * Fallback provider/model, when a provider breaker skips the primary, or when
 * the fallback is skipped as incompatible (with a visible message). It carries
 * only provider/model IDs, never credentials or transcript content.
 */
export const FALLBACK_EVENT_REASONS = [
  'connection_error',
  'timeout',
  'rate_limited',
  'upstream_error',
  'provider_limit',
  'context_length',
  'breaker_open',
  'incompatible_input',
  'incompatible_context',
] as const;
export type FallbackEventReason = (typeof FALLBACK_EVENT_REASONS)[number];

export const fallbackEventReasonSchema = z.enum(FALLBACK_EVENT_REASONS);

export const fallbackEventSchema = z
  .object({
    run_id: z.string().min(1),
    step: z.number().int().min(1),
    role: modelRoleSchema,
    source: modelRoleAssignmentSchema,
    destination: modelRoleAssignmentSchema,
    reason: fallbackEventReasonSchema,
    skipped: z.boolean(),
    message: z.string().optional(),
  })
  .strict();
export type FallbackEvent = z.infer<typeof fallbackEventSchema>;
