import { z } from 'zod';

/**
 * Phase 9 MR-3 — validated planning Brief (HARDENING.md §B.4).
 *
 * Defined once here and mirrored as Go structs in `internal/agent/brief.go`.
 * A Brief is declarative planning data only: it has no field that can grant
 * permissions, name tools or skip approvals. Unknown fields are rejected and
 * Go validation drops invalid/protected paths before execution.
 */
export const MAX_BRIEF_BYTES = 16 * 1024;
export const MAX_BRIEF_STEPS = 20;
export const MAX_BRIEF_CONTEXT_FILES = 30;
export const MAX_BRIEF_CRITERIA = 40;

const nonEmpty = z.string().trim().min(1);

export const briefContextFileSchema = z
  .object({
    path: nonEmpty,
    why: z.string().trim().default(''),
  })
  .strict();
export type BriefContextFile = z.infer<typeof briefContextFileSchema>;

export const briefContextSchema = z
  .object({
    files: z.array(briefContextFileSchema).max(MAX_BRIEF_CONTEXT_FILES).default([]),
    notes: z.string().trim().default(''),
  })
  .strict();
export type BriefContext = z.infer<typeof briefContextSchema>;

export const briefStepSchema = z
  .object({
    id: nonEmpty,
    title: nonEmpty,
    detail: z.string().trim().default(''),
    files: z.array(z.string()).default([]),
    done_when: z.string().trim().default(''),
  })
  .strict();
export type BriefStep = z.infer<typeof briefStepSchema>;


export const briefCriterionSchema = z
  .object({
    id: nonEmpty,
    step_id: nonEmpty,
    kind: nonEmpty,
    required: z.boolean().default(false),
    expected: nonEmpty,
    evidence: z.string().trim().default(''),
  })
  .strict();
export type BriefCriterion = z.infer<typeof briefCriterionSchema>;

export const briefRiskSchema = z
  .object({
    level: z.enum(['low', 'med', 'high']),
    note: nonEmpty,
  })
  .strict();
export type BriefRisk = z.infer<typeof briefRiskSchema>;

export const briefSchema = z
  .object({
    version: z.number().int().min(1),
    goal: nonEmpty,
    context: briefContextSchema.default({ files: [], notes: '' }),
    steps: z.array(briefStepSchema).max(MAX_BRIEF_STEPS).default([]),
    constraints: z.array(nonEmpty).default([]),
    acceptance: z.array(nonEmpty).default([]),
    criteria: z.array(briefCriterionSchema).max(MAX_BRIEF_CRITERIA).default([]),
    risks: z.array(briefRiskSchema).default([]),
    questions: z.array(nonEmpty).default([]),
  })
  .strict()
  .superRefine((brief, ctx) => {
    const stepIds = new Set<string>();
    for (const [index, step] of brief.steps.entries()) {
      if (stepIds.has(step.id)) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ['steps', index, 'id'],
          message: `duplicate step id ${step.id}`,
        });
      }
      stepIds.add(step.id);
    }
    const criterionIds = new Set<string>();
    for (const [index, criterion] of brief.criteria.entries()) {
      if (criterionIds.has(criterion.id)) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ['criteria', index, 'id'],
          message: `duplicate criterion id ${criterion.id}`,
        });
      }
      criterionIds.add(criterion.id);
      if (!stepIds.has(criterion.step_id)) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ['criteria', index, 'step_id'],
          message: `criterion ${criterion.id} refers to unknown step ${criterion.step_id}`,
        });
      }
    }
  });
export type Brief = z.infer<typeof briefSchema>;

/** `data-brief` stream event payload (docs/API.md §7.1). */
export const BRIEF_EVENT_STATUSES = ['ready', 'questions', 'review', 'raw_prompt'] as const;
export const briefEventStatusSchema = z.enum(BRIEF_EVENT_STATUSES);
export type BriefEventStatus = z.infer<typeof briefEventStatusSchema>;

export const briefEventSchema = z
  .object({
    run_id: z.string().min(1),
    status: briefEventStatusSchema,
    brief: briefSchema.nullable(),
    evaluation_available: z.boolean(),
    message: z.string().optional(),
  })
  .strict();
export type BriefEvent = z.infer<typeof briefEventSchema>;
