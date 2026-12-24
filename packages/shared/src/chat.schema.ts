import { z } from 'zod';
import { permissionModeSchema, sessionModeSchema } from './workspace.schema.js';
import { reasoningEffortSchema } from './provider.schema.js';
import { modelRolesOptionSchema } from './model-roles.schema.js';

/**
 * Streaming chat contract (docs/API.md §3.5).
 *
 * Messages arrive as the `UIMessage[]` that `@ai-sdk/react` holds. Each entry has
 * a string `id`, a `role` and typed `parts`. `.strict()` is deliberate: a legacy
 * `{ role, content }` message must be rejected with 400 rather than silently
 * coerced.
 */
/**
 * F4: the only way a client may reference an attachment in a chat turn.
 *
 * The id is the server-generated attachment id; the rest is display metadata.
 * The schema is `.strict()`, so a client cannot smuggle a `url`, `storage_key`
 * or a filesystem path into the reference — anything unknown is a 400.
 */
export const attachmentReferenceSchema = z
  .object({
    id: z
      .string()
      .min(1)
      .max(128)
      .regex(/^[A-Za-z0-9_-]+$/, 'Attachment reference must be a server-issued id'),
    kind: z.enum(['text', 'image']).optional(),
    media_type: z.string().max(128).optional(),
    original_name: z.string().max(256).optional(),
  })
  .strict();

export type AttachmentReference = z.infer<typeof attachmentReferenceSchema>;

/** A `data-attachment` UI part. */
export const attachmentPartSchema = z
  .object({
    type: z.literal('data-attachment'),
    data: attachmentReferenceSchema,
  })
  .strict();

/**
 * Values that look like a URL or a filesystem path. A reference id may never
 * carry one: attachments are resolved by id only, never fetched or read from a
 * path supplied by the client.
 */
const URL_OR_PATH = /^(https?:|file:|data:|\/|[A-Za-z]:\\|\.\.)/i;

export const uiMessagePartSchema = z.union([
  z.object({ type: z.literal('text'), text: z.string() }).passthrough(),
  z.object({ type: z.string() }).passthrough(),
]);

export const uiMessageSchema = z
  .object({
    id: z.string().min(1),
    role: z.enum(['system', 'user', 'assistant']),
    parts: z.array(uiMessagePartSchema),
  })
  .strict()
  .superRefine((message, ctx) => {
    for (const [index, part] of message.parts.entries()) {
      const type = (part as { type?: unknown }).type;

      /**
       * F4: a client may not supply binary content. `file` and `image` parts are
       * produced by the server from an authorised attachment; accepting them
       * here would let a request inject arbitrary bytes or a URL.
       */
      if (type === 'file' || type === 'image') {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ['parts', index, 'type'],
          message: 'Binary parts are not accepted from the client; reference an attachment by id',
        });
        continue;
      }

      if (type !== 'data-attachment') continue;

      const parsed = attachmentPartSchema.safeParse(part);
      if (!parsed.success) {
        for (const issue of parsed.error.issues) {
          ctx.addIssue({
            code: z.ZodIssueCode.custom,
            path: ['parts', index, 'data', ...issue.path],
            message: issue.message,
          });
        }
        continue;
      }

      const data = parsed.data.data;

      for (const [field, value] of Object.entries(data)) {
        if (typeof value === 'string' && URL_OR_PATH.test(value)) {
          ctx.addIssue({
            code: z.ZodIssueCode.custom,
            path: ['parts', index, 'data', field],
            message: 'Attachment references cannot be URLs or paths',
          });
        }
      }
    }
  });

export type ValidatedUIMessage = z.infer<typeof uiMessageSchema>;

export const chatRequestSchema = z
  .object({
    session_id: z.string().min(1),
    workspace_id: z.string().min(1).optional().nullable(),
    provider_id: z.string().min(1).optional(),
    model_id: z.string().trim().min(1).optional(),
    mode: sessionModeSchema.optional(),
    reasoning_effort: reasoningEffortSchema.optional(),
    permission_mode: permissionModeSchema.optional(),
    context_chips: z.array(z.string()).optional(),
    // Phase 9 MR-1: validated per-turn role override and direct-executor flag.
    model_roles: modelRolesOptionSchema,
    skip_planner: z.boolean().optional(),
    // Phase 9 MR-3: pause after a validated Brief for optional user review.
    brief_review: z.boolean().optional(),
    messages: z.array(uiMessageSchema).min(1),
  })
  .strict();

export type ChatRequest = z.infer<typeof chatRequestSchema>;

export const approvalRequestSchema = z
  .object({
    approval_id: z.string().min(1),
    decision: z.enum(['approve', 'reject']),
  })
  .strict();

export type ApprovalRequest = z.infer<typeof approvalRequestSchema>;

/** One answer to an `ask_user` question (vibe.md VB-11). */
export const questionAnswerSchema = z
  .object({
    id: z.string().min(1),
    selected: z.array(z.string().min(1)).default([]),
    other: z.string().max(2_000).nullable().optional(),
    delegated: z.boolean().default(false),
  })
  .strict();

export type QuestionAnswer = z.infer<typeof questionAnswerSchema>;

/** POST /api/v1/questions/{id}/answer body. */
export const questionAnswerRequestSchema = z
  .object({
    answers: z.array(questionAnswerSchema).min(1).optional(),
    skipped: z.boolean().optional(),
  })
  .strict()
  .superRefine((value, ctx) => {
    if (value.skipped === true && value.answers && value.answers.length > 0) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['skipped'],
        message: 'Provide answers or skipped, not both',
      });
    }
    if (value.skipped !== true && (!value.answers || value.answers.length === 0)) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['answers'],
        message: 'answers are required unless skipped is true',
      });
    }
  });

export type QuestionAnswerRequest = z.infer<typeof questionAnswerRequestSchema>;

/** The `ask_user` tool result returned to the model. */
export const askUserResultSchema = z
  .object({
    answers: z.array(questionAnswerSchema).default([]),
    skipped: z.boolean().default(false),
  })
  .strict();

export type AskUserResult = z.infer<typeof askUserResultSchema>;

/** One question as emitted in the `data-question` stream chunk and stored payload. */
export const questionPayloadSchema = z
  .object({
    id: z.string().min(1),
    header: z.string().min(1),
    question: z.string().min(1),
    options: z.array(
      z.object({
        label: z.string().min(1),
        description: z.string().min(1),
      }),
    ),
    multi_select: z.boolean(),
  })
  .strict();

export type QuestionPayload = z.infer<typeof questionPayloadSchema>;

/** `data-question` chunk data. */
export const questionEventSchema = z
  .object({
    question_id: z.string().min(1),
    session_id: z.string().optional(),
    run_id: z.string().optional(),
    questions: z.array(questionPayloadSchema).min(1).max(4),
  })
  .strict();

export type QuestionEvent = z.infer<typeof questionEventSchema>;
