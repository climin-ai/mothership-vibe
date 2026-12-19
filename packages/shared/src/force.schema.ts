import { z } from 'zod';

/**
 * Multi-agent Force contracts (PRD §5.1 D, docs/DATABASE.md §2.11–2.14,
 * docs/API.md §9).
 */

export const FORCE_RUN_STATUSES = [
  'planning',
  'running',
  'completed',
  'stopped',
  'failed',
] as const;
export const forceRunStatusSchema = z.enum(FORCE_RUN_STATUSES);
export type ForceRunStatus = z.infer<typeof forceRunStatusSchema>;

export const FORCE_MEMBER_ROLES = ['coordinator', 'worker'] as const;
export const forceMemberRoleSchema = z.enum(FORCE_MEMBER_ROLES);
export type ForceMemberRole = z.infer<typeof forceMemberRoleSchema>;

export const FORCE_MEMBER_STATUSES = [
  'idle',
  'working',
  'waiting',
  'done',
  'failed',
  'stopped',
] as const;
export const forceMemberStatusSchema = z.enum(FORCE_MEMBER_STATUSES);
export type ForceMemberStatus = z.infer<typeof forceMemberStatusSchema>;

export const FORCE_CHANNELS = ['ALL', 'DEFAULT', 'TOPIC'] as const;
export const forceChannelSchema = z.enum(FORCE_CHANNELS);
export type ForceChannel = z.infer<typeof forceChannelSchema>;

export const FORCE_TASK_STATUSES = ['open', 'claimed', 'done', 'failed'] as const;
export const forceTaskStatusSchema = z.enum(FORCE_TASK_STATUSES);
export type ForceTaskStatus = z.infer<typeof forceTaskStatusSchema>;

export const FORCE_MIN_WORKERS = 1;
export const FORCE_MAX_WORKERS = 8;
export const FORCE_DEFAULT_WORKERS = 3;

/** Body for POST /api/v1/force (docs/API.md §9.1). */
export const forceLaunchSchema = z
  .object({
    workspace_id: z.string().min(1),
    goal: z.string().trim().min(1).max(8000),
    worker_count: z
      .number()
      .int()
      .min(FORCE_MIN_WORKERS)
      .max(FORCE_MAX_WORKERS)
      .default(FORCE_DEFAULT_WORKERS),
    max_turns_per_worker: z.number().int().positive().max(200).optional(),
    wall_clock_seconds: z
      .number()
      .int()
      .positive()
      .max(24 * 3600)
      .optional(),
    token_ceiling: z.number().int().positive().optional(),
    provider_id: z.string().min(1).optional(),
    model_id: z.string().trim().min(1).optional(),
  })
  .strict();

export type ForceLaunchInput = z.infer<typeof forceLaunchSchema>;

/** Body for POST /api/v1/force/:id/apply (docs/API.md §9.7). */
export const forceApplySchema = z
  .object({
    worker_ids: z.array(z.string().min(1)).min(1).max(FORCE_MAX_WORKERS),
  })
  .strict();

export type ForceApplyInput = z.infer<typeof forceApplySchema>;

/** Body for POST /api/v1/force/:id/message (docs/API.md §9.5). */
export const forceMessageSchema = z
  .object({
    to: z.string().trim().min(1).optional(),
    text: z.string().trim().min(1).max(4000),
  })
  .strict();

export type ForceMessageInput = z.infer<typeof forceMessageSchema>;

/** Body for POST /api/v1/force/:id/stop (docs/API.md §9.6). */
export const forceStopSchema = z
  .object({
    member_id: z.string().min(1).optional(),
  })
  .strict();

export interface ForceMemberDto {
  id: string;
  force_run_id: string;
  session_id: string;
  name: string;
  role: ForceMemberRole;
  status: ForceMemberStatus;
  branch_name: string | null;
  worktree_path: string | null;
  tokens_used: number;
  cost_usd: number;
  turns_used: number;
  error_code: string | null;
  finished_at: string | null;
  created_at: string;
  updated_at: string;
}

export interface ForceRunDto {
  id: string;
  workspace_id: string;
  coordinator_session_id: string | null;
  title: string;
  goal: string;
  status: ForceRunStatus;
  worker_count: number;
  max_turns_per_worker: number;
  wall_clock_seconds: number;
  token_ceiling: number;
  tokens_used: number;
  cost_usd: number;
  error_code: string | null;
  started_at: string | null;
  finished_at: string | null;
  created_at: string;
  updated_at: string;
  members?: ForceMemberDto[];
}

export interface ForceBoardEntryDto {
  id: string;
  force_run_id: string;
  seq: number;
  agent: string;
  channel: ForceChannel;
  mentions_json: string;
  text: string;
  created_at: string;
}

export interface ForceTaskDto {
  id: string;
  force_run_id: string;
  title: string;
  description: string;
  status: ForceTaskStatus;
  claimed_by_member_id: string | null;
  result_summary: string | null;
  created_at: string;
  updated_at: string;
}

/** Branch naming for Force workers: vibe/force-<run>/<worker>. */
export const FORCE_BRANCH_PREFIX = 'vibe/force';
