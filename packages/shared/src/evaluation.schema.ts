import { z } from 'zod';
import { candidateIdentitySchema } from './evidence.schema';

/**
 * Phase 9 MR-13 — independent Judge assessment and Go-derived evaluation
 * verdict (HARDENING.md §B.10).
 *
 * The Judge returns per-criterion findings referencing real evidence from the
 * exact candidate. Go validates references/candidate identity and derives the
 * final verdict; optional category scores are advisory only and can never
 * override a required failure, blocked check or policy violation.
 */
export const EVALUATION_VERDICTS = [
  'verified',
  'failed',
  'blocked',
  'incomplete',
  'cancelled',
] as const;
export const evaluationVerdictSchema = z.enum(EVALUATION_VERDICTS);
export type EvaluationVerdict = z.infer<typeof evaluationVerdictSchema>;

export const FINDING_STATUSES = ['met', 'not_met', 'unverified'] as const;
export const findingStatusSchema = z.enum(FINDING_STATUSES);
export type FindingStatus = z.infer<typeof findingStatusSchema>;

export const EVALUATION_SCORE_CATEGORIES = [
  'correctness',
  'edge_cases',
  'coverage',
  'code_quality',
  'regressions',
] as const;
export const evaluationScoreCategorySchema = z.enum(EVALUATION_SCORE_CATEGORIES);
export type EvaluationScoreCategory = z.infer<typeof evaluationScoreCategorySchema>;

const scoreValueSchema = z.number().finite().min(0).max(100);

export const evaluationScoresSchema = z
  .object({
    correctness: scoreValueSchema.optional(),
    edge_cases: scoreValueSchema.optional(),
    coverage: scoreValueSchema.optional(),
    code_quality: scoreValueSchema.optional(),
    regressions: scoreValueSchema.optional(),
  })
  .strict();
export type EvaluationScores = z.infer<typeof evaluationScoresSchema>;

/** Strict JSON shape requested from the read-only Judge model. */
export const judgeFindingSchema = z
  .object({
    criterion_id: z.string().trim().min(1).max(80),
    status: findingStatusSchema,
    finding: z.string().trim().min(1).max(2000),
    evidence_refs: z.array(z.string().trim().min(1).max(300)).min(1).max(20),
  })
  .strict();
export type JudgeFinding = z.infer<typeof judgeFindingSchema>;

export const judgeAssessmentSchema = z
  .object({
    summary: z.string().trim().min(1).max(4000),
    findings: z.array(judgeFindingSchema).min(1).max(40),
    scores: evaluationScoresSchema.optional(),
  })
  .strict();
export type JudgeAssessment = z.infer<typeof judgeAssessmentSchema>;

/** Per-criterion finding in the Go-derived evaluation report. */
export const evaluationFindingSchema = z
  .object({
    criterion_id: z.string().min(1),
    step_id: z.string().optional(),
    category: z.string().optional(),
    required: z.boolean(),
    expected: z.string(),
    status: findingStatusSchema,
    finding: z.string(),
    evidence_refs: z.array(z.string()),
  })
  .strict();
export type EvaluationFinding = z.infer<typeof evaluationFindingSchema>;

/** `data-evaluation` stream payload / persisted evaluation report. */
export const evaluationReportSchema = z
  .object({
    id: z.string().min(1),
    run_id: z.string().optional(),
    attempt: z.number().int().min(1),
    brief_version: z.number().int().min(1),
    objective_hash: z.string().min(1),
    criteria_digest: z.string().min(1),
    evidence_id: z.string().min(1),
    candidate: candidateIdentitySchema,
    verdict: evaluationVerdictSchema,
    summary: z.string(),
    findings: z.array(evaluationFindingSchema),
    scores: evaluationScoresSchema.optional(),
    missing_criteria: z.array(z.string()).optional(),
    reason: z.string().optional(),
    started_at: z.string().min(1),
    finished_at: z.string().min(1),
    duration_ms: z.number().int().min(0),
  })
  .strict();
export type EvaluationReport = z.infer<typeof evaluationReportSchema>;

export const dataEvaluationEventSchema = evaluationReportSchema;
export type DataEvaluationEvent = z.infer<typeof dataEvaluationEventSchema>;
