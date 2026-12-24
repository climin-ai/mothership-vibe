import { z } from 'zod';
import { modelRoleSchema } from './model-roles.schema.js';

/**
 * Phase 9 MR-4 — role-start / role-end stream events and the executor change
 * summary report persisted for follow-ups (HARDENING.md §B.5/B.7).
 *
 * Events carry only provider-agnostic role metadata (run, role, attempt,
 * Brief revision, status, change summary); never credentials or transcript
 * content beyond the bounded model change summary.
 */
export const ROLE_EVENT_STATUSES = [
  'completed',
  'failed',
  'aborted',
  'max_steps',
  'budget_exceeded',
  'stopped',
] as const;
export const roleEventStatusSchema = z.enum(ROLE_EVENT_STATUSES);
export type RoleEventStatus = z.infer<typeof roleEventStatusSchema>;

export const roleStartEventSchema = z
  .object({
    run_id: z.string().min(1),
    role: modelRoleSchema,
    attempt: z.number().int().min(1),
    brief_version: z.number().int().min(1).optional(),
  })
  .strict();
export type RoleStartEvent = z.infer<typeof roleStartEventSchema>;

export const roleEndEventSchema = z
  .object({
    run_id: z.string().min(1),
    role: modelRoleSchema,
    attempt: z.number().int().min(1),
    status: roleEventStatusSchema,
    finish_reason: z.string().optional(),
    brief_version: z.number().int().min(1).optional(),
    /** Executor change summary (what changed, files touched, what was verified). */
    summary: z.string().optional(),
    changed_files: z.array(z.string()).optional(),
  })
  .strict();
export type RoleEndEvent = z.infer<typeof roleEndEventSchema>;

/** Persisted `data-report` marker payload for follow-up planning context. */
export const changeSummarySchema = z
  .object({
    run_id: z.string().min(1),
    brief_version: z.number().int().min(1).nullable(),
    status: roleEventStatusSchema,
    summary: z.string(),
    changed_files: z.array(z.string()),
  })
  .strict();
export type ChangeSummary = z.infer<typeof changeSummarySchema>;
