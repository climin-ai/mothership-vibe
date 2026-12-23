import { z } from 'zod';

/**
 * Vibe mode VB-5: safety review contracts (docs/API.md §5.15–5.16).
 * Secrets are never part of the contract — findings carry file, line and type
 * only. Go decides whether shipping is blocked.
 */
export const SAFETY_OVERRIDE_PHRASE = 'ship anyway';
export const SAFETY_SEVERITIES = ['high', 'medium', 'low'] as const;
export const safetySeveritySchema = z.enum(SAFETY_SEVERITIES);
export type SafetySeverity = z.infer<typeof safetySeveritySchema>;

export const SAFETY_KINDS = ['secret', 'dependency', 'audit'] as const;
export const safetyKindSchema = z.enum(SAFETY_KINDS);
export type SafetyKind = z.infer<typeof safetyKindSchema>;

export const safetyFindingSchema = z.object({
  severity: safetySeveritySchema,
  file: z.string(),
  line: z.number().int().nonnegative(),
  title: z.string().min(1),
  plain_explanation: z.string(),
  suggested_fix: z.string(),
  kind: safetyKindSchema,
});
export type SafetyFinding = z.infer<typeof safetyFindingSchema>;

export const dependencyChangeSchema = z.object({
  name: z.string().min(1),
  change: z.enum(['added', 'removed', 'updated']),
});
export type DependencyChange = z.infer<typeof dependencyChangeSchema>;

export const shipReviewSchema = z.object({
  workspace_id: z.string().optional(),
  snapshot_id: z.string().optional(),
  blocked: z.boolean(),
  blocked_reason: z.string().optional(),
  findings: z.array(safetyFindingSchema),
  dependencies: z.array(dependencyChangeSchema),
  dependencies_truncated: z.boolean().optional(),
});
export type ShipReview = z.infer<typeof shipReviewSchema>;

export const shipAuditInputSchema = z
  .object({
    provider_id: z.string().min(1).optional(),
    model_id: z.string().min(1).optional(),
  })
  .strict();
export type ShipAuditInput = z.infer<typeof shipAuditInputSchema>;

export const shipAuditResponseSchema = z.object({
  workspace_id: z.string().optional(),
  findings: z.array(safetyFindingSchema),
});
export type ShipAuditResponse = z.infer<typeof shipAuditResponseSchema>;
