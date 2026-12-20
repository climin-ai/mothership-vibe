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

/** Column defaults of `force_runs` (docs/DATABASE.md §2.11). */
export const FORCE_DEFAULTS = {
  maxTurnsPerWorker: 20,
  wallClockSeconds: 1800,
  tokenCeiling: 2_000_000,
} as const;

/** Hard limits mirroring the API validation (docs/API.md §9.1, §9.5). */
export const FORCE_LIMITS = {
  goalMaxLength: 8000,
  maxTurnsPerWorker: 200,
  wallClockSeconds: 24 * 3600,
  messageMaxLength: 4000,
  memberNameMaxLength: 32,
} as const;

/** Board handle of the coordinator; workers are `worker-1` … `worker-8`. */
export const FORCE_COORDINATOR_NAME = 'coordinator';

export const FORCE_MEMBER_NAME_PATTERN = /^[a-z0-9][a-z0-9-]{0,31}$/;
export const forceMemberNameSchema = z
  .string()
  .regex(FORCE_MEMBER_NAME_PATTERN, 'member name must match ^[a-z0-9][a-z0-9-]{0,31}$');

/** Board handle for worker number `index` (1-based). */
export function forceWorkerName(index: number): string {
  return `worker-${index}`;
}

/** Worker branch: vibe/force-<run>/<worker> (PRD §5.1 D2). */
export function forceWorkerBranch(forceRunId: string, workerName: string): string {
  return `${FORCE_BRANCH_PREFIX}-${forceRunId}/${workerName}`;
}

/** Body for POST /api/v1/force (docs/API.md §9.1). */
export const forceLaunchSchema = z
  .object({
    workspace_id: z.string().min(1),
    goal: z.string().trim().min(1).max(FORCE_LIMITS.goalMaxLength),
    worker_count: z
      .number()
      .int()
      .min(FORCE_MIN_WORKERS)
      .max(FORCE_MAX_WORKERS)
      .default(FORCE_DEFAULT_WORKERS),
    max_turns_per_worker: z
      .number()
      .int()
      .positive()
      .max(FORCE_LIMITS.maxTurnsPerWorker)
      .optional(),
    wall_clock_seconds: z.number().int().positive().max(FORCE_LIMITS.wallClockSeconds).optional(),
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
    text: z.string().trim().min(1).max(FORCE_LIMITS.messageMaxLength),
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

const timestampSchema = z.string().min(1);
const nullableString = z.string().nullable();
const nonNegativeInt = z.number().int().min(0);
const nonNegativeNumber = z.number().min(0);

/** Row shape of `force_runs` (docs/DATABASE.md §2.11). */
export const forceRunRowSchema = z.object({
  id: z.string().min(1),
  workspace_id: z.string().min(1),
  coordinator_session_id: nullableString,
  title: z.string().min(1),
  goal: z.string().min(1).max(FORCE_LIMITS.goalMaxLength),
  status: forceRunStatusSchema,
  worker_count: z.number().int().min(FORCE_MIN_WORKERS).max(FORCE_MAX_WORKERS),
  max_turns_per_worker: z.number().int().positive().max(FORCE_LIMITS.maxTurnsPerWorker),
  wall_clock_seconds: z.number().int().positive().max(FORCE_LIMITS.wallClockSeconds),
  token_ceiling: z.number().int().positive(),
  tokens_used: nonNegativeInt,
  cost_usd: nonNegativeNumber,
  error_code: nullableString,
  started_at: nullableString,
  finished_at: nullableString,
  created_at: timestampSchema,
  updated_at: timestampSchema,
  deleted_at: nullableString,
});

/** Row shape of `force_members` (docs/DATABASE.md §2.12). */
export const forceMemberRowSchema = z
  .object({
    id: z.string().min(1),
    force_run_id: z.string().min(1),
    session_id: z.string().min(1),
    name: forceMemberNameSchema,
    role: forceMemberRoleSchema,
    status: forceMemberStatusSchema,
    branch_name: nullableString,
    worktree_path: nullableString,
    tokens_used: nonNegativeInt,
    cost_usd: nonNegativeNumber,
    turns_used: nonNegativeInt,
    error_code: nullableString,
    finished_at: nullableString,
    created_at: timestampSchema,
    updated_at: timestampSchema,
  })
  .superRefine((member, ctx) => {
    if (
      member.role === 'worker' &&
      (member.branch_name === null || member.worktree_path === null)
    ) {
      ctx.addIssue({
        code: 'custom',
        path: ['branch_name'],
        message: 'workers require branch_name and worktree_path (docs/DATABASE.md §2.12)',
      });
    }
  });

/** Row shape of `force_board` (docs/DATABASE.md §2.13). */
export const forceBoardEntryRowSchema = z.object({
  id: z.string().min(1),
  force_run_id: z.string().min(1),
  seq: z.number().int().positive(),
  agent: z.string().min(1),
  channel: forceChannelSchema,
  mentions_json: z.string().refine((value) => {
    try {
      const parsed: unknown = JSON.parse(value);
      return Array.isArray(parsed) && parsed.every((item) => typeof item === 'string');
    } catch {
      return false;
    }
  }, 'mentions_json must be a JSON array of member names'),
  text: z.string().min(1),
  created_at: timestampSchema,
  updated_at: timestampSchema,
});

/** Row shape of `force_tasks` (docs/DATABASE.md §2.14). */
export const forceTaskRowSchema = z.object({
  id: z.string().min(1),
  force_run_id: z.string().min(1),
  title: z.string().min(1),
  description: z.string(),
  status: forceTaskStatusSchema,
  claimed_by_member_id: nullableString,
  result_summary: nullableString,
  created_at: timestampSchema,
  updated_at: timestampSchema,
});
