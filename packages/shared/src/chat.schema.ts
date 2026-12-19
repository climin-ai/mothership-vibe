import { z } from 'zod';
import { permissionModeSchema, sessionModeSchema } from './workspace.schema.js';
import { reasoningEffortSchema } from './provider.schema.js';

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
