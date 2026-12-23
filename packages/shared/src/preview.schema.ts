import { z } from 'zod';

/** Vibe mode VB-3: app preview contracts (docs/API.md §5.14). */
export const PREVIEW_STATUSES = ['starting', 'running', 'stopped', 'failed'] as const;
export const previewStatusSchema = z.enum(PREVIEW_STATUSES);
export type PreviewStatus = z.infer<typeof previewStatusSchema>;

export const PREVIEW_RISKS = ['low', 'medium', 'high'] as const;
export const previewRiskSchema = z.enum(PREVIEW_RISKS);
export type PreviewRisk = z.infer<typeof previewRiskSchema>;

export const PREVIEW_KINDS = ['node', 'python', 'static', 'custom'] as const;
export const previewKindSchema = z.enum(PREVIEW_KINDS);
export type PreviewKind = z.infer<typeof previewKindSchema>;

export const previewStartSchema = z
  .object({
    command: z.string().trim().min(1).max(2000).optional(),
    session_id: z.string().min(1).optional(),
  })
  .strict();
export type PreviewStartInput = z.infer<typeof previewStartSchema>;

export const previewStartResponseSchema = z.object({
  preview_id: z.string().min(1),
  url: z.string().min(1),
  status: previewStatusSchema,
  risk: previewRiskSchema,
  risk_reason: z.string(),
  command: z.string().optional(),
  kind: previewKindSchema.optional(),
  sandbox_layer: z.string().optional(),
});
export type PreviewStartResponse = z.infer<typeof previewStartResponseSchema>;

export const previewStatusResponseSchema = z.object({
  preview_id: z.string().optional(),
  status: previewStatusSchema,
  url: z.string().nullable(),
  logs: z.array(z.string()),
  risk: previewRiskSchema,
  risk_reason: z.string(),
  command: z.string().optional(),
  kind: previewKindSchema.optional(),
  sandbox_layer: z.string().optional(),
});
export type PreviewStatusResponse = z.infer<typeof previewStatusResponseSchema>;

export const previewStopResponseSchema = z.object({
  stopped: z.boolean(),
});
export type PreviewStopResponse = z.infer<typeof previewStopResponseSchema>;
