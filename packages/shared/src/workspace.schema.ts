import { z } from 'zod';
import {
  hasModelRoleAssignments,
  modelRolesOptionSchema,
  type ModelRole,
  type ModelRoles,
} from './model-roles.schema.js';

/**
 * A workspace slug is exactly one directory segment under WORKSPACES_DIR and is
 * the only value that determines a repository path (PRD.md §4, docs/DATABASE.md §2.2).
 */
export const WORKSPACE_SLUG_PATTERN = /^[a-z0-9_-]+$/;

export const workspaceSlugSchema = z
  .string()
  .min(1)
  .max(80)
  .regex(WORKSPACE_SLUG_PATTERN, 'slug must match ^[a-z0-9_-]+$');

/**
 * Filesystem permission modes, ordered from narrowest to widest (PRD §5.1 E1,
 * docs/DATABASE.md §2.3). `folder_jail` restricts every tool to the opened
 * workspace folder; `full_disk` requires approval for every call.
 */
export const PERMISSION_MODES = ['folder_jail', 'read_only', 'extended_path', 'full_disk'] as const;
export const permissionModeSchema = z.enum(PERMISSION_MODES);
export type PermissionMode = z.infer<typeof permissionModeSchema>;

export const PERMISSION_MODE_LABELS: Record<PermissionMode, string> = {
  folder_jail: 'Folder only',
  read_only: 'Read only',
  extended_path: 'Extra folder path',
  full_disk: 'Full disk access',
};

/** Modes that are provisioned and selectable in the composer by default. */
export const DEFAULT_AVAILABLE_PERMISSION_MODES: readonly PermissionMode[] = [
  'folder_jail',
  'read_only',
];

export const SESSION_KINDS = ['code', 'chat', 'force', 'vibe'] as const;
export const sessionKindSchema = z.enum(SESSION_KINDS);
export type SessionKind = z.infer<typeof sessionKindSchema>;

export const CODE_SESSION_MODES = ['build', 'plan', 'next', 'ask', 'force'] as const;

/** Vibe sessions: the guided flow picks plan/build/ask itself (vibe.md VB-0). */
export const VIBE_SESSION_MODES = ['plan', 'build', 'ask'] as const;

export const SESSION_MODES = ['build', 'plan', 'next', 'ask', 'chat', 'force'] as const;
export const sessionModeSchema = z.enum(SESSION_MODES);
export type SessionMode = z.infer<typeof sessionModeSchema>;

export const SESSION_MODE_LABELS: Record<SessionMode, string> = {
  build: 'Build',
  plan: 'Plan',
  next: 'Run /next',
  ask: 'Ask',
  chat: 'Chat',
  force: 'Force',
};

/** Git branch names are validated with Git's own rules (docs/AUTH_SECURITY.md §5). */
export const BRANCH_NAME_PATTERN = /^(?![-/])(?!.*\.\.)(?!.*\/$)[A-Za-z0-9._/-]{1,120}$/;

export const branchNameSchema = z
  .string()
  .min(1)
  .max(120)
  .regex(BRANCH_NAME_PATTERN, 'invalid git branch name');

/** Body for POST /api/v1/workspaces: register a local folder as a workspace. */
export const workspaceCreateSchema = z
  .object({
    local_path: z.string().trim().min(1),
    name: z.string().trim().min(1).max(120).optional(),
  })
  .strict();

export const workspaceUpdateSchema = z
  .object({
    name: z.string().trim().min(1).max(120).optional(),
    default_permission_mode: permissionModeSchema.optional(),
    github_pat: z.string().trim().min(1).nullable().optional(),
    preview_enabled: z.boolean().optional(),
  })
  .strict();

/** Body for POST /api/v1/workspaces/:id/revert (docs/API.md §3.3). */
export const workspaceRevertSchema = z
  .object({
    snapshot_id: z.string().min(1),
    paths: z.array(z.string().trim().min(1)).min(1).max(500).optional(),
  })
  .strict();

export type WorkspaceRevertInput = z.infer<typeof workspaceRevertSchema>;

/** Body for POST /api/v1/workspaces/:id/pr (docs/API.md §3.3). */
export const pullRequestCreateSchema = z
  .object({
    session_id: z.string().min(1).optional(),
    snapshot_id: z.string().min(1),
    branch_name: branchNameSchema,
    commit_message: z.string().trim().min(1).max(200),
    pr_title: z.string().trim().min(1).max(200),
    pr_body: z.string().max(5000).optional(),
  })
  .strict();

/**
 * Public workspace shape (docs/API.md §5.1). A workspace is a local folder the
 * operator opened; the PAT is only ever exposed as a boolean.
 */
export interface WorkspaceDto {
  id: string;
  name: string;
  slug: string;
  local_path: string;
  default_branch: string;
  remote_url: string | null;
  is_git_repo: boolean;
  has_pat: boolean;
  default_permission_mode: PermissionMode;
  has_plan_md: boolean;
  /** VB-4: checked, unchecked and total top-level PLAN.md slices, counted in Go. */
  plan_completed_count: number;
  plan_remaining_count: number;
  plan_total_count: number;
  /** VB-3: one-time per-workspace opt-in for app previews. */
  preview_enabled: boolean;
  created_at: string;
  updated_at: string;
}

export const sessionCreateSchema = z
  .object({
    workspace_id: z.string().min(1).optional().nullable(),
    kind: sessionKindSchema.default('code'),
    provider_id: z.string().min(1).optional(),
    title: z.string().trim().min(1).max(120).optional(),
    model_id: z.string().trim().min(1).optional(),
    mode: sessionModeSchema.optional(),
    reasoning_effort: z.enum(['default', 'minimal', 'low', 'medium', 'high', 'max']).optional(),
    permission_mode: permissionModeSchema.optional(),
    model_roles: modelRolesOptionSchema,
  })
  .strict()
  .superRefine((value, ctx) => {
    if (value.kind === 'code' && !value.workspace_id) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['workspace_id'],
        message: 'Code sessions require a workspace_id',
      });
    }
    if (value.kind === 'chat' && value.workspace_id !== undefined && value.workspace_id !== null) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['workspace_id'],
        message: 'Chat sessions cannot target a workspace',
      });
    }
    if (value.kind === 'force' && !value.workspace_id) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['workspace_id'],
        message: 'Force sessions require a workspace_id',
      });
    }
    if (value.kind === 'vibe' && !value.workspace_id) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['workspace_id'],
        message: 'Vibe sessions require a workspace_id',
      });
    }
    if (value.kind !== 'code' && hasModelRoleAssignments(value.model_roles)) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['model_roles'],
        message: 'Model roles are only supported for Code sessions',
      });
    }
  });

export const sessionUpdateSchema = z
  .object({
    title: z.string().trim().min(1).max(120).optional(),
    provider_id: z.string().min(1).optional(),
    model_id: z.string().trim().min(1).optional(),
    mode: sessionModeSchema.optional(),
    reasoning_effort: z.enum(['default', 'minimal', 'low', 'medium', 'high', 'max']).optional(),
    permission_mode: permissionModeSchema.optional(),
    model_roles: modelRolesOptionSchema,
  })
  .strict();

export interface SessionDto {
  id: string;
  workspace_id: string | null;
  kind: SessionKind;
  provider_id: string | null;
  title: string;
  model_id: string;
  mode: SessionMode;
  reasoning_effort: string;
  permission_mode: PermissionMode;
  total_tokens: number;
  /** `null` while model pricing is unavailable; a number, including a genuine 0, once priced. */
  total_cost_usd: number | null;
  last_activity_at: string;
  created_at: string;
  updated_at: string;
  /** P3.8: the session this /compact continuation was summarized from (null otherwise). */
  parent_session_id?: string | null;
  /** P3.8: when this session was compacted into a continuation (null until then). */
  compacted_at?: string | null;
  /** Vibe plan approval stamp (docs/API.md §6.19); null until approved. */
  plan_approved_at?: string | null;
  /** Phase 9 MR-1: role slots this session kind accepts (Code only; [] for Chat/Vibe/Force). */
  allowed_roles?: ModelRole[];
  /** Phase 9 MR-1: per-session model role assignments; null when roles are off. */
  model_roles?: ModelRoles | null;
  /** Force membership (present on Force sessions; null/undefined otherwise). */
  force_run_id?: string | null;
  force_role?: 'coordinator' | 'worker' | null;
  branch_name?: string | null;
  worktree_path?: string | null;
}

/** One unchecked `- [ ]` task parsed out of a repository's PLAN.md. */
export interface PlanSlice {
  phase: string;
  title: string;
  verify_command?: string;
}

export interface PlanSummary {
  has_plan_md: boolean;
  next_slice: PlanSlice | null;
  completed_count: number;
  total_count: number;
}
