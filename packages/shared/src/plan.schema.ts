import { z } from 'zod';

/**
 * Vibe plan contracts (vibe.md VB-2, docs/API.md §6.20). A plan-mode turn
 * proposes the validated block; the user approves it before any code is
 * written.
 */

export const PLAN_RISKS = ['low', 'medium', 'high'] as const;
export type PlanRisk = (typeof PLAN_RISKS)[number];

export const planStepSchema = z.object({
  id: z.string().min(1),
  title: z.string().min(1),
  detail: z.string().optional(),
  files: z.array(z.string()).optional(),
  risk: z.enum(PLAN_RISKS).optional(),
});
export type PlanStepDto = z.infer<typeof planStepSchema>;

export const PLAN_STATUSES = ['proposed', 'approved', 'rejected'] as const;

export const planSchema = z.object({
  id: z.string().min(1),
  session_id: z.string().min(1),
  version: z.number().int().positive(),
  status: z.enum(PLAN_STATUSES),
  goal: z.string(),
  steps: z.array(planStepSchema),
  assumptions: z.array(z.string()).optional(),
  questions: z.array(z.string()).optional(),
  done_steps: z.array(z.string()),
  created_at: z.string().min(1),
  updated_at: z.string().min(1),
});
export type PlanDto = z.infer<typeof planSchema>;

export const planApproveResponseSchema = z.object({
  plan: planSchema,
  session: z.object({ mode: z.string(), plan_approved_at: z.string().nullable() }).passthrough(),
});
export type PlanApproveResponse = z.infer<typeof planApproveResponseSchema>;
