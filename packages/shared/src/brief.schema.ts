import { z } from 'zod';
import { isProtectedPathSegment } from './tools.schema';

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

/** Phase 9 MR-12 — criteria categories and declarative check types. */
export const CRITERION_CATEGORIES = [
  'correctness',
  'edge_case',
  'regression',
  'end_to_end',
] as const;
export const criterionCategorySchema = z.preprocess((value) => {
  if (typeof value !== 'string') return value;
  const key = value.trim().toLowerCase();
  if (key === 'edge_cases' || key === 'edge' || key === 'edge-case') return 'edge_case';
  if (key === 'regressions') return 'regression';
  if (key === 'end-to-end' || key === 'e2e') return 'end_to_end';
  return key;
}, z.enum(CRITERION_CATEGORIES));
export type CriterionCategory = z.infer<typeof criterionCategorySchema>;

export const CRITERION_CHECK_TYPES = [
  'unit',
  'integration',
  'lint',
  'type',
  'build',
  'e2e',
] as const;
export const criterionCheckTypeSchema = z.preprocess((value) => {
  if (typeof value !== 'string') return value;
  const key = value.trim().toLowerCase();
  if (key === 'typecheck' || key === 'type_check') return 'type';
  if (key === 'end_to_end' || key === 'end-to-end') return 'e2e';
  return key;
}, z.enum(CRITERION_CHECK_TYPES));
export type CriterionCheckType = z.infer<typeof criterionCheckTypeSchema>;

const CHECK_TARGET_PATTERN = /^[A-Za-z0-9][A-Za-z0-9_.:@#/+-]*$/;
const CATEGORY_ALIASES = new Set([
  'correctness', 'edge_case', 'edge_cases', 'edge', 'regression', 'regressions',
  'end_to_end', 'e2e',
]);
const CHECK_TYPE_ALIASES = new Set([
  'unit', 'integration', 'lint', 'type', 'typecheck', 'type_check', 'build',
  'e2e', 'end_to_end',
]);

export const criterionCheckSchema = z
  .object({
    type: criterionCheckTypeSchema,
    target: z
      .string()
      .trim()
      .max(200)
      .regex(
        CHECK_TARGET_PATTERN,
        'check target must be a safe test identifier or workspace-relative path (no commands or shell operators)',
      )
      .refine(
        (value) =>
          value === '' ||
          (!value.includes('..') &&
            !value.startsWith('/') &&
            !value.split('/').some((segment) => isProtectedPathSegment(segment))),
        'check target must not escape the workspace or refer to a protected path',
      )
      .optional()
      .default(''),
  })
  .strict();
export type CriterionCheck = z.infer<typeof criterionCheckSchema>;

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
    /** Legacy/back-compatible label; may be a check type or category. */
    kind: z.string().trim().min(1).max(40).optional(),
    category: criterionCategorySchema.optional(),
    required: z.boolean().default(false),
    expected: nonEmpty,
    check_type: criterionCheckTypeSchema.optional(),
    check_types: z.array(z.string().trim().min(1)).max(12).optional(),
    checks: z.array(criterionCheckSchema).max(12).optional(),
    evidence: z.string().trim().default(''),
    evidence_requirements: z.array(nonEmpty).max(8).default([]),
  })
  .strict()
  .superRefine((criterion, ctx) => {
    if (criterion.checks && criterion.checks.length === 0) {
      ctx.addIssue({
        code: 'custom',
        path: ['checks'],
        message: `criterion ${criterion.id} has an empty checks list`,
      });
    }
    const kind = (criterion.kind ?? '').toLowerCase();
    if (kind && !CATEGORY_ALIASES.has(kind) && !CHECK_TYPE_ALIASES.has(kind)) {
      ctx.addIssue({
        code: 'custom',
        path: ['kind'],
        message: `criterion ${criterion.id} has an unsupported kind (use a check type or category)`,
      });
    }
    for (const [index, rawType] of (criterion.check_types ?? []).entries()) {
      if (!CHECK_TYPE_ALIASES.has(rawType.toLowerCase())) {
        ctx.addIssue({
          code: 'custom',
          path: ['check_types', index],
          message: `criterion ${criterion.id} has an unsupported check type ${rawType}`,
        });
      }
    }
    const hasChecks = Boolean(
      criterion.checks?.length ||
        criterion.check_type ||
        criterion.check_types?.length ||
        CHECK_TYPE_ALIASES.has(kind),
    );
    // Legacy category-only criteria (e.g. kind: "regression") remain valid at
    // the schema layer; Go's verified-mode validation requires a check list.
    if (!hasChecks && !CATEGORY_ALIASES.has(kind) && !criterion.checks) {
      ctx.addIssue({
        code: 'custom',
        path: ['checks'],
        message: `criterion ${criterion.id} needs at least one declarative check type`,
      });
    }
    if (criterion.required && criterion.evidence.trim() === '' && criterion.evidence_requirements.length === 0) {
      ctx.addIssue({
        code: 'custom',
        path: ['evidence_requirements'],
        message: `required criterion ${criterion.id} needs an evidence requirement`,
      });
    }
  });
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
    /** Phase 9 MR-12 freeze metadata (set by Go before dispatch). */
    frozen: z.boolean().optional(),
    objective_hash: z.string().optional(),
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
    /** Phase 9 MR-12: ready/dispatched Briefs are frozen with an objective digest. */
    frozen: z.boolean().optional(),
    objective_hash: z.string().optional(),
  })
  .strict();
export type BriefEvent = z.infer<typeof briefEventSchema>;
