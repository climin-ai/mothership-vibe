import { z } from 'zod';

/**
 * Phase 9 MR-15 — optional Memory lesson proposal (HARDENING.md §B.11).
 *
 * Go derives a proposal from a human-accepted, passing report using bounded,
 * redacted evidence. The proposal is returned to the user and handed to an
 * in-memory receiver only until MA-2/MA-3 own durable memory; it never writes
 * files or memory by itself.
 */
export const lessonProposalSchema = z
  .object({
    id: z.string().min(1),
    report_id: z.string().min(1),
    session_id: z.string().optional(),
    run_id: z.string().optional(),
    force_run_id: z.string().optional(),
    attempt: z.number().int().min(1),
    brief_version: z.number().int().min(1).optional(),
    candidate_digest: z.string().min(1),
    root_cause: z.string().min(1).max(1000),
    proven_fix: z.string().min(1).max(1000),
    prevention_rule: z.string().min(1).max(1000),
    evidence_refs: z.array(z.string().min(1).max(300)).min(1).max(20),
    created_at: z.string().min(1),
  })
  .strict();
export type LessonProposal = z.infer<typeof lessonProposalSchema>;

/** REST response of POST /reports/{id}/lesson; null means abstained. */
export const lessonProposalResponseSchema = z
  .object({
    proposal: lessonProposalSchema.nullable(),
  })
  .strict();
export type LessonProposalResponse = z.infer<typeof lessonProposalResponseSchema>;

/** `data-lesson` payload carries a proposal only (docs/API.md §7.1). */
export const dataLessonEventSchema = lessonProposalSchema;
export type DataLessonEvent = z.infer<typeof dataLessonEventSchema>;
