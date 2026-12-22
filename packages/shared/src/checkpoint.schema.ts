import { z } from 'zod';

export const checkpointSchema = z.object({
  id: z.string().min(1),
  label: z.string().min(1),
  kind: z.enum(['auto', 'manual', 'plan_step']),
  created_at: z.string(),
  reverted_at: z.string().nullable(),
});
export type Checkpoint = z.infer<typeof checkpointSchema>;
export const checkpointListSchema = z.object({ items: z.array(checkpointSchema) });
export const checkpointCreatedSchema = checkpointSchema.pick({ id: true });
export const checkpointRestoreSchema = z.object({
  restored: z.literal(true),
  snapshot_id: z.string().min(1),
  undo_checkpoint_id: z.string().min(1),
});
