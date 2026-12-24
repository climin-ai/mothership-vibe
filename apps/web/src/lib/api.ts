import {
  checkpointCreatedSchema,
  checkpointListSchema,
  checkpointRestoreSchema,
  previewStartResponseSchema,
  previewStatusResponseSchema,
  previewStopResponseSchema,
  shipAuditResponseSchema,
  shipReviewSchema,
  githubDevicePollSchema,
  githubDeviceStartSchema,
} from '@mothership/shared';
import { getBootstrap } from '@/lib/bootstrap';
import { ForceStreamParser, parseForceStreamEvent } from '@/lib/force-stream';
import type {
  ApiErrorBody,
  AttachmentMetadata,
  ListResponse,
  PermissionMode,
  ProviderDto,
  ProviderModelOption,
  SessionDto,
  SessionKind,
  PlanDto,
  PlanStepDto,
  UsageClearResponse,
  UsageRange,
  UsageSummary,
  WorkspaceDto,
  PreviewStartInput,
  PreviewStartResponse,
  PreviewStatusResponse,
  PreviewStopResponse,
  ShipAuditInput,
  ShipAuditResponse,
  ShipReview,
  GitHubDevicePoll,
  GitHubDeviceStart,
  ModelRoles,
  ModelRole,
  Brief,
  ReviewReport,
  ReviewSubmission,
  LessonProposalResponse,
} from '@mothership/shared';
export type { ReviewReport, ReviewSubmission, LessonProposal, LessonProposalResponse } from '@mothership/shared';

/**
 * Typed fetch wrapper for `/api/v1` (ARCHITECTURE.md §4.1).
 *
 * - `credentials: 'include'` so the HTTP-only session cookie travels with every call.
 * - Non-2xx responses are normalized into `ApiClientError` carrying the server's
 *   standardized `{ error: { code, message, details } }` envelope.
 */
export class ApiClientError extends Error {
  readonly code: string;
  readonly status: number;
  readonly details?: Record<string, unknown>;

  constructor(status: number, body: ApiErrorBody | null, fallback: string) {
    super(body?.error.message ?? fallback);
    this.name = 'ApiClientError';
    this.status = status;
    this.code = body?.error.code ?? 'INTERNAL_ERROR';
    this.details = body?.error.details;
  }

  get isUnauthorized(): boolean {
    return this.status === 401;
  }
}

const BASE_PATH = '/api/v1';

/**
 * Absolute URL for an API path using the desktop bootstrap base URL
 * (empty outside Tauri → same-origin relative path through the Vite proxy).
 */
export function apiUrl(path: string): string {
  const base = getBootstrap()?.apiBaseUrl ?? '';
  return `${base}${BASE_PATH}${path}`;
}

/** Authorization headers for the loopback API (empty outside Tauri). */
export function authHeaders(): Record<string, string> {
  const token = getBootstrap()?.token;
  return token ? { Authorization: `Bearer ${token}` } : {};
}

/**
 * Read every page of a cursor-paginated list endpoint (docs/API.md §2).
 *
 * The UI must never imply that the first page is the complete collection. The
 * loop follows `next_cursor` until `has_more` is false, a page is empty, or a
 * defensive page cap is reached.
 */
export async function collectPaginated<T>(
  loadPage: (cursor: string | undefined) => Promise<ListResponse<T>>,
): Promise<T[]> {
  const items: T[] = [];
  let cursor: string | undefined;

  for (let page = 0; page < 1000; page += 1) {
    const response = await loadPage(cursor);
    const rows = response.items ?? [];
    items.push(...rows);

    if (!response.has_more || !response.next_cursor || rows.length === 0) break;
    cursor = response.next_cursor;
  }

  return items;
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  if (init.body !== undefined && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }

  // Desktop bootstrap (P0.5): the Tauri shell provides the loopback API base
  // URL and the per-launch bearer token. Without it (plain browser dev) the
  // request is same-origin and relies on the Vite proxy.
  const boot = getBootstrap();
  const base = boot?.apiBaseUrl ?? '';
  if (boot?.token) {
    headers.set('Authorization', `Bearer ${boot.token}`);
  }

  let response: Response;
  try {
    response = await fetch(apiUrl(path), {
      ...init,
      headers,
      credentials: base ? 'omit' : 'include',
    });
  } catch {
    throw new ApiClientError(0, null, 'Could not reach the server.');
  }

  const raw = await response.text();
  let body: unknown = null;

  if (raw.length > 0) {
    try {
      body = JSON.parse(raw);
    } catch {
      body = null;
    }
  }

  if (!response.ok) {
    throw new ApiClientError(
      response.status,
      body as ApiErrorBody | null,
      `Request failed with status ${response.status}`,
    );
  }

  return body as T;
}

async function requestText(
  path: string,
): Promise<{ text: string; filename: string | null; contentType: string }> {
  const headers = new Headers();
  const boot = getBootstrap();
  const base = boot?.apiBaseUrl ?? '';
  if (boot?.token) {
    headers.set('Authorization', `Bearer ${boot.token}`);
  }

  let response: Response;
  try {
    response = await fetch(apiUrl(path), {
      headers,
      credentials: base ? 'omit' : 'include',
    });
  } catch {
    throw new ApiClientError(0, null, 'Could not reach the server.');
  }

  if (!response.ok) {
    let body: unknown = null;
    try {
      body = JSON.parse(await response.text());
    } catch {
      body = null;
    }
    throw new ApiClientError(
      response.status,
      body as ApiErrorBody | null,
      `Request failed with status ${response.status}`,
    );
  }

  const disposition = response.headers.get('Content-Disposition') ?? '';
  const match = /filename="([^"]+)"/.exec(disposition);
  return {
    text: await response.text(),
    filename: match ? match[1]! : null,
    contentType: response.headers.get('Content-Type') ?? '',
  };
}

async function requestBlob(
  path: string,
  init: RequestInit = {},
): Promise<{ blob: Blob; filename: string | null; contentType: string }> {
  const headers = new Headers(init.headers);
  const boot = getBootstrap();
  const base = boot?.apiBaseUrl ?? '';
  if (boot?.token) headers.set('Authorization', `Bearer ${boot.token}`);
  let response: Response;
  try {
    response = await fetch(apiUrl(path), {
      ...init,
      headers,
      credentials: base ? 'omit' : 'include',
    });
  } catch {
    throw new ApiClientError(0, null, 'Could not reach the server.');
  }
  if (!response.ok) {
    let body: unknown = null;
    try {
      body = JSON.parse(await response.text());
    } catch {
      body = null;
    }
    throw new ApiClientError(
      response.status,
      body as ApiErrorBody | null,
      `Request failed with status ${response.status}`,
    );
  }
  const disposition = response.headers.get('Content-Disposition') ?? '';
  const match = /filename="([^"]+)"/.exec(disposition);
  return {
    blob: await response.blob(),
    filename: match ? match[1]! : null,
    contentType: response.headers.get('Content-Type') ?? '',
  };
}

const get = <T>(path: string): Promise<T> => request<T>(path);
const post = <T>(path: string, body?: unknown): Promise<T> =>
  request<T>(path, { method: 'POST', body: body === undefined ? undefined : JSON.stringify(body) });
const patch = <T>(path: string, body?: unknown): Promise<T> =>
  request<T>(path, {
    method: 'PATCH',
    body: body === undefined ? undefined : JSON.stringify(body),
  });
const del = <T>(path: string): Promise<T> => request<T>(path, { method: 'DELETE' });

export interface CreateWorkspaceInput {
  local_path: string;
  name?: string;
}

export interface WorkspaceDetected {
  is_git_repo: boolean;
  default_branch: string;
  has_plan_md: boolean;
}

export interface WorkspaceCreateResponse extends WorkspaceDto {
  detected?: WorkspaceDetected;
}

export interface UpdateWorkspaceInput {
  name?: string;
  default_permission_mode?: PermissionMode;
  github_pat?: string | null;
  preview_enabled?: boolean;
}

export interface CreateSessionInput {
  workspace_id?: string | null;
  kind?: SessionKind;
  provider_id?: string;
  title?: string;
  model_id?: string;
  mode?: SessionDto['mode'];
  reasoning_effort?: string;
  permission_mode?: PermissionMode;
  /** Phase 9 MR-1: optional model role map (Code only; null/{} disables roles). */
  model_roles?: ModelRoles | null;
}

export interface ChatRequestBody {
  session_id: string;
  workspace_id?: string | null;
  provider_id?: string | null;
  model_id?: string | null;
  mode?: SessionDto['mode'];
  reasoning_effort?: string;
  permission_mode?: PermissionMode;
  model_roles?: ModelRoles | null;
  skip_planner?: boolean;
  brief_review?: boolean;
  messages: unknown[];
}

/** Shell policy + sandbox status from GET /api/v1/system (docs/API.md §3.2). */
export interface ShellStatusInfo {
  enabled: boolean;
  timeout_seconds: number;
  sandbox_mode: 'auto' | 'off' | 'bwrap';
  /** Kernel sandbox layers engaged for run_command on this host. */
  layers: string[];
  /** Sandbox capabilities detected at startup. */
  available: string[];
}

export interface SystemInfo {
  hostname: string;
  /** D2.1: false when the deployment has disabled agent shell execution. */
  run_command_enabled: boolean;
  shell?: ShellStatusInfo;
  ssd: { used_bytes: number; total_bytes: number };
  version?: string;
  data_dir?: string;
  config_dir?: string;
  keyring?: {
    available: boolean;
    master_key_created_at?: string;
    encrypted_secret_count: number;
  };
  /** P4.5: whether the Python automation sidecar answers its health probe. */
  automation?: { reachable: boolean };
  /** P6.1: the Settings → Providers default provider (mirrors app_settings). */
  default_provider_id?: string;
  default_provider_name?: string;
}

/** Raw GET /api/v1/system payload from the Go sidecar. */
interface GoSystemResponse {
  version?: string;
  data_dir?: string;
  config_dir?: string;
  hostname?: string;
  run_command_enabled?: boolean;
  shell?: ShellStatusInfo;
  ssd?: { used_bytes: number; total_bytes: number };
  keyring?: SystemInfo['keyring'];
  automation?: { reachable?: boolean };
  default_provider_id?: string;
  default_provider_name?: string;
}

import type {
  DecisionEntryDto,
  QuestionAnswerItem,
  QuestionDto,
} from '@/lib/question-cards';
export type { DecisionEntryDto, QuestionAnswerItem, QuestionDto } from '@/lib/question-cards';

/** App-level settings (GET/PATCH /api/v1/settings, docs/API.md §10). */
export interface AppSettings {
  shell_enabled: boolean;
  shell_timeout_seconds: number;
  sandbox_mode: 'auto' | 'off' | 'bwrap';
  force_max_workers: number;
  force_default_workers: number;
  force_wall_clock_seconds: number;
  default_provider_id: string;
  auto_compact_enabled: boolean;
  auto_compact_ratio: number;
  ask_level: 'ask_a_lot' | 'balanced' | 'autonomous';
  question_max_per_run: number;
  /** VB-8: per-session token budget; 0 disables app-side budgeting. */
  session_token_budget: number;
  /** Phase 9 MR-1: default role map for new Code sessions (null = roles off). */
  model_roles_default?: ModelRoles | null;
}

export type SettingsPatch = Partial<AppSettings>;

/** One remembered-for-session approval grant (docs/API.md §6.16). */
export interface ApprovalGrantDto {
  id: string;
  tool_name: string;
  resource_pattern: string;
  effect: 'allow';
  created_at: string;
}

/** Response of POST /api/v1/runs/{id}/approvals (docs/API.md §7.3). */
export interface ApprovalResponse {
  run_id: string;
  tool_call_id: string;
  decision: 'approve' | 'deny';
  approval_status: 'approved' | 'denied';
  grant_id?: string;
}

export interface ProviderModelsResponse {
  data: ProviderModelOption[];
  source: 'live' | 'catalog' | 'fallback';
  warning?: string;
}

export interface CreateProviderInput {
  name: string;
  slug: string;
  base_url: string;
  protocol?: 'auto' | 'openai' | 'messages';
  api_key?: string;
  default_model: string;
  is_default?: boolean;
}

export interface UpdateProviderInput {
  name?: string;
  base_url?: string;
  protocol?: 'auto' | 'openai' | 'messages';
  api_key?: string | null;
  default_model?: string;
  is_default?: boolean;
}

export interface SessionMessageRow {
  id: string;
  role: 'system' | 'user' | 'assistant';
  content: string;
  parts_json: string | null;
  /** P2.10: the run (turn) that produced an assistant message. */
  run_id?: string | null;
  created_at: string;
}

/** One row of GET /sessions/{id}/runs (docs/API.md §6.7). */
export type SessionRunRow = {
  id: string;
  model_id: string;
  status: string;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_creation_tokens?: number;
  context_tokens: number | null;
  context_limit: number | null;
  tokens_per_sec: number;
  cost_usd: number;
  duration_ms: number;
  error_code: string | null;
  /** P2.10: the pre-turn snapshot captured for this run (the Revert this turn target). */
  turn_snapshot_id?: string | null;
  /** P2.10: when that snapshot was reverted, or null. */
  turn_reverted_at?: string | null;
  created_at: string;
};

/** P3.5: a downloaded transcript from GET /sessions/{id}/export (docs/API.md §6.9). */
export interface SessionExportFile {
  filename: string;
  content: string;
  contentType: string;
}

export interface SessionDetail {
  session: SessionDto & { cache_read_tokens: number; cache_creation_tokens: number };
  messages: SessionMessageRow[];
  runs: SessionRunRow[];
  /** F6: the session's attachments (public DTO only). */
  attachments: AttachmentMetadata[];
}

/** P3.9: one message full-text hit (docs/API.md §6.10/§6.11). */
export interface MessageSearchHit {
  message_id: string;
  session_id: string;
  /** Matched terms wrapped in `[ ]` (FTS5 snippet). */
  snippet: string;
  created_at: string;
  /** Present on global search hits only. */
  session_title?: string;
}

export interface MessageSearchOptions {
  limit?: number;
  cursor?: string;
}

export interface WorkspaceFilePreview {
  workspace_id: string;
  path: string;
  content: string;
  total_lines: number;
  truncated: boolean;
}

export interface DiffFileEntry {
  path: string;
  status: string;
  additions: number;
  deletions: number;
  collapsed: boolean;
  hash: string;
}

export interface DiffPreview {
  workspace_id: string;
  branch: string;
  files_changed: number;
  additions: number;
  deletions: number;
  files: DiffFileEntry[];
  snapshot_id: string | null;
  truncated: boolean;
  diff: string;
}

/** One line of a unified-diff hunk (docs/API.md §5.8). */
export interface TurnDiffLine {
  kind: 'add' | 'del' | 'context';
  text: string;
}

export interface TurnDiffHunk {
  header: string;
  lines: TurnDiffLine[];
}

export interface TurnDiffFile {
  path: string;
  status: string;
  additions: number;
  deletions: number;
  collapsed: boolean;
  hunks?: TurnDiffHunk[];
}

/** P2.10: response of GET /workspaces/{id}/diff?turn_snapshot_id= (docs/API.md §5.8). */
export interface TurnDiffResult {
  workspace_id: string;
  snapshot_id: string;
  head: string;
  branch: string;
  clean: boolean;
  truncated: boolean;
  bytes: number;
  files: TurnDiffFile[];
  collapsed_files: TurnDiffFile[];
  turn_snapshot_id?: string;
}

/** P2.10: body of POST /workspaces/{id}/revert (docs/API.md §5.11). */
export interface RevertTurnInput {
  turn_snapshot_id: string;
  confirm: boolean;
}

/** P2.10: response of POST /workspaces/{id}/revert. */
export interface RevertTurnResult {
  turn_snapshot_id: string;
  reverted_at: string;
  head: string;
  clean: boolean;
}

/** Raw Go payload of GET /workspaces/{id}/diff (docs/API.md §5.8). */
export interface GoDiffResponse {
  workspace_id: string;
  snapshot_id: string;
  head: string;
  branch: string;
  clean: boolean;
  truncated: boolean;
  bytes: number;
  files: TurnDiffFile[];
  collapsed_files: TurnDiffFile[];
}

function diffStatusLetter(status: string): string {
  switch (status) {
    case 'added':
      return 'A';
    case 'deleted':
      return 'D';
    case 'modified':
      return 'M';
    case 'renamed':
      return 'R';
    default:
      return (status.trim()[0] ?? 'M').toUpperCase();
  }
}

/**
 * Adapt the Go §5.8 diff payload (files + hunks, collapsed lockfiles) to the
 * flat `DiffPreview` shape the existing Changed files card renders. The
 * unified diff string is rebuilt from the parsed hunks (collapsed lockfiles
 * stay counted without hunks).
 */
export function toDiffPreview(raw: GoDiffResponse): DiffPreview {
  const all = [...(raw.files ?? []), ...(raw.collapsed_files ?? [])];
  const files: DiffFileEntry[] = all.map((file) => ({
    path: file.path,
    status: diffStatusLetter(file.status),
    additions: file.additions,
    deletions: file.deletions,
    collapsed: file.collapsed,
    hash: '',
  }));
  let diff = '';
  for (const file of raw.files ?? []) {
    if (!file.hunks || file.hunks.length === 0) continue;
    diff += `diff --git a/${file.path} b/${file.path}\n`;
    for (const hunk of file.hunks) {
      diff += `${hunk.header}\n`;
      for (const line of hunk.lines) {
        diff += `${line.kind === 'add' ? '+' : line.kind === 'del' ? '-' : ' '}${line.text}\n`;
      }
    }
  }
  return {
    workspace_id: raw.workspace_id,
    branch: raw.branch,
    files_changed: files.length,
    additions: all.reduce((total, file) => total + file.additions, 0),
    deletions: all.reduce((total, file) => total + file.deletions, 0),
    files,
    snapshot_id: raw.clean ? null : raw.snapshot_id,
    truncated: raw.truncated,
    diff,
  };
}

/** One PLAN.md task in GET /workspaces/{id}/plan (docs/API.md §5.12). */
export interface PlanTaskDto {
  line: number;
  title: string;
  checked: boolean;
  phase?: string;
  verify_command?: string;
}

/** Response of GET /workspaces/{id}/plan (docs/API.md §5.12, P4.3/P4.4). */
export interface PlanSummaryDto {
  has_plan_md: boolean;
  /** File name relative to the workspace root (usually `PLAN.md`). */
  path?: string;
  /** Every top-level task in file order. */
  slices: PlanTaskDto[];
  /** The first unchecked slice, or null when every task is checked. */
  next: PlanTaskDto | null;
  /** VB-4: Go-counted totals matching the checkboxes above. */
  completed_count: number;
  total_count: number;
}

/** One slice returned by POST /automations/next (docs/API.md §8.1). */
export interface AutomationSliceDto {
  line: number;
  title: string;
  phase?: string;
  verify_command?: string;
}

/** Response of POST /automations/next (docs/API.md §8.1, P4.3). */
export interface AutomationNextResult {
  has_plan_md: boolean;
  slice: AutomationSliceDto | null;
  prompt_context: string | null;
}

/** Response of POST /automations/next/complete (docs/API.md §8.2, P4.3). */
export interface AutomationCompleteResult {
  workspace_id: string;
  line: number;
  checked: boolean;
  next: AutomationSliceDto | null;
  /** VB-4: named plan_step checkpoint saved after the slice (when run_id resolved). */
  checkpoint_id?: string | null;
}

export interface WorkspaceFileEntry {
  path: string;
  type: 'file' | 'dir';
  git_status: string;
}

export interface CreatePullRequestInput {
  session_id?: string;
  snapshot_id: string;
  branch_name?: string;
  commit_message?: string;
  pr_title?: string;
  pr_body?: string;
  title?: string;
  body?: string;
  /** VB-5: typed confirmation needed to override a high-severity secret block. */
  override_confirmation?: string;
}

/** VB-7: a downloaded workspace zip (/workspaces/{id}/export/zip). */
export interface WorkspaceExportFile {
  filename: string;
  blob: Blob;
  contentType: string;
}

export interface ShippedPullRequest {
  id: string;
  workspace_id: string;
  branch_name: string;
  commit_sha: string;
  pr_number: number;
  pr_url: string;
  status: string;
  created_at: string;
}

/**
 * G1: exact `GET /api/v1/workspaces/:id/prs` list row (docs/API.md §3.3).
 * `pr_number`/`pr_url` can be NULL while a pushed branch is still waiting for
 * its PR to be created (D5).
 */
export interface WorkspacePullRequest {
  id: string;
  workspace_id: string;
  pr_number: number | null;
  title: string;
  pr_url: string | null;
  status: string;
  /** P3.2/P3.3: branch, commit and originating session, when the server sends them. */
  branch_name?: string;
  commit_sha?: string;
  session_id?: string | null;
  created_at: string;
}

// ---------------------------------------------------------------------------
// P5.7 — Force (multi-agent) DTOs (docs/API.md §9)
// ---------------------------------------------------------------------------

export type ForceRunStatus = 'planning' | 'running' | 'completed' | 'stopped' | 'failed';
/** Force ranks: the major plans, privates execute, the captain verifies. */
export type ForceMemberRole = 'major' | 'captain' | 'private';
/** Captain verdict recorded by verify_report (pass | fail). */
export type ForceVerdict = 'pass' | 'fail';
export type ForceMemberStatus = 'idle' | 'working' | 'waiting' | 'done' | 'failed' | 'stopped';
export type ForceChannel = 'ALL' | 'DEFAULT' | 'TOPIC';
export type ForceTaskStatus = 'open' | 'claimed' | 'done' | 'failed';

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
  /** Phase 9 MR-7 rank model assignment (IDs only; omitted on legacy rows). */
  model_role?: ModelRole | null;
  provider_id?: string | null;
  model_id?: string | null;
  created_at: string;
  updated_at: string;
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
  /** Always 0 (unlimited): the app does not token-limit Force runs. */
  token_ceiling: number;
  tokens_used: number;
  cost_usd: number;
  error_code: string | null;
  /** Captain verdict from verify_report; null until the captain reports. */
  verdict: ForceVerdict | null;
  started_at: string | null;
  finished_at: string | null;
  created_at: string;
  updated_at: string;
  members?: ForceMemberDto[];
  tasks?: ForceTaskDto[];
}

export interface ForceLaunchInput {
  workspace_id: string;
  goal: string;
  worker_count?: number;
  max_turns_per_worker?: number;
  wall_clock_seconds?: number;
  provider_id?: string;
  model_id?: string;
  /** Phase 9 MR-7: eligible Code model-role launch snapshot. */
  model_roles?: ModelRoles | null;
  /** Phase 9 MR-7: validated planning Brief passed to the Major. */
  brief?: Brief | null;
  /** Phase 9 MR-7: source Code session for the role/Brief snapshot. */
  session_id?: string;
}

export interface ForceBoardEntryDto {
  id: string;
  seq: number;
  agent: string;
  channel: ForceChannel;
  mentions: string[];
  text: string;
  created_at: string;
}

/** One row of GET /force/{id}/board (docs/API.md §9.9). */
export interface ForceBoardRowDto {
  id: string;
  seq: number;
  agent: string;
  channel: ForceChannel;
  mentions_json: string;
  text: string;
  created_at: string;
}

export interface ForceDiffLine {
  kind: 'add' | 'del' | 'context';
  text: string;
}

export interface ForceDiffHunk {
  header: string;
  lines: ForceDiffLine[];
}

export interface ForceDiffFile {
  path: string;
  status: string;
  additions: number;
  deletions: number;
  collapsed: boolean;
  hunks?: ForceDiffHunk[];
}

export interface ForceWorkerDiffDto {
  member_id: string;
  name: string;
  branch_name: string;
  files_changed: number;
  additions: number;
  deletions: number;
  diff: {
    snapshot_id: string;
    files: ForceDiffFile[];
    collapsed_files?: ForceDiffFile[];
    truncated?: boolean;
    bytes?: number;
  };
}

export interface ForceApplyConflict {
  path: string;
  members: string[];
}

export interface ForceDiffsResult {
  workers: ForceWorkerDiffDto[];
  merged?: {
    files_changed: number;
    additions: number;
    deletions: number;
    conflicts: ForceApplyConflict[];
  };
}

export interface ForceApplyResult {
  force_run_id: string;
  applied_members: string[];
  snapshot_id: string;
  turn_snapshot_id: string;
  files_changed: number;
  conflicts: ForceApplyConflict[];
}

export interface ForceMessageResult {
  id: string;
  seq: number;
  agent: string;
  channel: ForceChannel;
  mentions: string[];
  text: string;
  created_at: string;
}

export interface ForceStopResult {
  id: string;
  status: ForceRunStatus;
  stopped_members: string[];
  finished_at: string | null;
}

export interface ForceDeleteResult {
  id: string;
  deleted_at: string;
  worktrees_removed: number;
}

export interface ForceRunStatusEvent {
  id: string;
  status: ForceRunStatus;
  started_at?: string | null;
  finished_at?: string | null;
  error_code?: string | null;
  verdict?: ForceVerdict | null;
}

export interface ForceMemberEvent {
  id: string;
  name: string;
  role: ForceMemberRole;
  status: ForceMemberStatus;
  tokens_used: number;
  cost_usd: number;
  turns_used: number;
  error_code?: string | null;
}

export interface ForceTaskEvent {
  id: string;
  title: string;
  status: ForceTaskStatus;
  claimed_by_member_id?: string | null;
}

export interface ForceBudgetEvent {
  member?: string;
  tokens_used: number;
  token_ceiling: number;
  cost_usd: number;
  warning: boolean;
  exceeded?: boolean;
}

export type ForceStreamEvent =
  | { type: 'run'; data: ForceRunStatusEvent }
  | { type: 'member'; data: ForceMemberEvent }
  | { type: 'board'; data: ForceBoardEntryDto }
  | { type: 'task'; data: ForceTaskEvent }
  | { type: 'budget'; data: ForceBudgetEvent };

export const api = {
  attachments: {
    /**
     * F6: live metadata for one attachment, or `null` when it is gone (deleted,
     * another session, soft-deleted owner). A 404 is an expected answer here,
     * not an error, so the card can fall back to "Attachment unavailable".
     */
    metadata: async (id: string): Promise<AttachmentMetadata | null> => {
      try {
        return await get<AttachmentMetadata>(`/attachments/${encodeURIComponent(id)}`);
      } catch (caught) {
        if (caught instanceof ApiClientError && caught.status === 404) return null;
        throw caught;
      }
    },
    /**
     * P3.7: fetch the raw bytes of an attachment with the bearer token (image
     * previews and downloads need auth, so they go through fetch + blob URLs
     * instead of a bare <img src>). 404 → ApiClientError(404).
     */
    raw: async (id: string): Promise<Blob> => {
      const headers = new Headers();
      const boot = getBootstrap();
      const base = boot?.apiBaseUrl ?? '';
      if (boot?.token) headers.set('Authorization', `Bearer ${boot.token}`);
      let response: Response;
      try {
        response = await fetch(apiUrl(`/attachments/${encodeURIComponent(id)}/raw`), {
          headers,
          credentials: base ? 'omit' : 'include',
        });
      } catch {
        throw new ApiClientError(0, null, 'Could not reach the server.');
      }
      if (!response.ok) {
        let body: unknown = null;
        try {
          body = JSON.parse(await response.text());
        } catch {
          body = null;
        }
        throw new ApiClientError(
          response.status,
          body as ApiErrorBody | null,
          `Request failed with status ${response.status}`,
        );
      }
      return response.blob();
    },
  },

  system: {
    health: () => get<{ status: 'ok' }>('/health'),
    info: async (): Promise<SystemInfo> => {
      const raw = await get<GoSystemResponse>('/system');
      const shell = raw.shell
        ? {
            enabled: Boolean(raw.shell.enabled),
            timeout_seconds:
              typeof raw.shell.timeout_seconds === 'number' ? raw.shell.timeout_seconds : 60,
            sandbox_mode: raw.shell.sandbox_mode ?? 'auto',
            layers: Array.isArray(raw.shell.layers) ? raw.shell.layers : [],
            available: Array.isArray(raw.shell.available) ? raw.shell.available : [],
          }
        : undefined;
      return {
        hostname: raw.hostname ?? 'localhost',
        run_command_enabled: raw.run_command_enabled ?? shell?.enabled ?? false,
        ...(shell ? { shell } : {}),
        ssd: raw.ssd ?? { used_bytes: 0, total_bytes: 0 },
        version: raw.version,
        data_dir: raw.data_dir,
        config_dir: raw.config_dir,
        keyring: raw.keyring,
        ...(raw.automation ? { automation: { reachable: Boolean(raw.automation.reachable) } } : {}),
        ...(raw.default_provider_id ? { default_provider_id: raw.default_provider_id } : {}),
        ...(raw.default_provider_name ? { default_provider_name: raw.default_provider_name } : {}),
      };
    },
  },

  settings: {
    get: () => get<AppSettings>('/settings'),
    update: (input: SettingsPatch) => patch<AppSettings>('/settings', input),
  },

  usage: {
    /** Aggregated token usage over the runs table (docs/API.md §6.18). */
    summary: (range: UsageRange = '7d') =>
      get<UsageSummary>(`/usage/summary?range=${encodeURIComponent(range)}`),
    /** "Clear usage history": aggregates ignore runs older than the marker. */
    clear: () => del<UsageClearResponse>('/usage'),
  },

  runs: {
    /** Answer a pending data-approval request; approve resumes the stream. */
    approve: (
      runId: string,
      input: { tool_call_id: string; decision: 'approve' | 'deny'; remember?: boolean },
    ) => post<ApprovalResponse>(`/runs/${encodeURIComponent(runId)}/approvals`, input),
  },

  questions: {
    /** VB-11: answer or skip a pending ask_user question. */
    answer: (
      questionId: string,
      input: { answers?: QuestionAnswerItem[]; skipped?: boolean },
    ) =>
      post<{ question: QuestionDto; resumed: boolean; continuation_prompt: string }>(
        `/questions/${encodeURIComponent(questionId)}/answer`,
        input,
      ),
    /** VB-11: list persisted questions, pending question, and decisions log for a session. */
    listForSession: (sessionId: string) =>
      get<{ items: QuestionDto[]; pending: QuestionDto | null; decisions: DecisionEntryDto[] }>(
        `/sessions/${encodeURIComponent(sessionId)}/questions`,
      ),
  },

  workspaces: {
    list: (query: { q?: string; limit?: number; cursor?: string } = {}) => {
      const params = new URLSearchParams();
      if (query.q) params.set('q', query.q);
      if (query.limit !== undefined) params.set('limit', String(query.limit));
      if (query.cursor) params.set('cursor', query.cursor);
      const suffix = params.size > 0 ? `?${params.toString()}` : '';
      return get<ListResponse<WorkspaceDto>>(`/workspaces${suffix}`);
    },
    create: (input: CreateWorkspaceInput) => post<WorkspaceCreateResponse>('/workspaces', input),
    /** C3: run `git init` in the workspace folder (Vibe consent offer). */
    gitInit: (id: string) =>
      post<WorkspaceDto>(`/workspaces/${encodeURIComponent(id)}/git/init`, {}),
    update: (id: string, input: UpdateWorkspaceInput) =>
      patch<WorkspaceDto>(`/workspaces/${encodeURIComponent(id)}`, input),
    remove: (id: string, purgeFiles = false) =>
      del<{ deleted: true; id: string; files_purged: boolean }>(
        `/workspaces/${encodeURIComponent(id)}${purgeFiles ? '?purge_files=true' : ''}`,
      ),
    diff: async (id: string): Promise<DiffPreview> =>
      toDiffPreview(await get<GoDiffResponse>(`/workspaces/${encodeURIComponent(id)}/diff`)),
    file: (id: string, path: string) =>
      get<WorkspaceFilePreview>(
        `/workspaces/${encodeURIComponent(id)}/file?path=${encodeURIComponent(path)}`,
      ),
    files: (id: string, query: { path?: string; max_depth?: number } = {}) => {
      const params = new URLSearchParams();
      if (query.path) params.set('path', query.path);
      if (query.max_depth !== undefined) params.set('max_depth', String(query.max_depth));
      const suffix = params.size > 0 ? `?${params.toString()}` : '';
      return get<{ workspace_id: string; files: WorkspaceFileEntry[] }>(
        `/workspaces/${encodeURIComponent(id)}/files${suffix}`,
      );
    },
    plan: (id: string) => get<PlanSummaryDto>(`/workspaces/${encodeURIComponent(id)}/plan`),
    /** VB-3: live preview status + last log lines (docs/API.md §5.14). */
    preview: async (id: string): Promise<PreviewStatusResponse> =>
      previewStatusResponseSchema.parse(
        await get(`/workspaces/${encodeURIComponent(id)}/preview`),
      ),
    /** VB-3: detect (or run the given command) and start one preview. */
    previewStart: async (
      id: string,
      input: PreviewStartInput = {},
    ): Promise<PreviewStartResponse> =>
      previewStartResponseSchema.parse(
        await post(`/workspaces/${encodeURIComponent(id)}/preview/start`, input),
      ),
    /** VB-3: stop the preview process group. */
    previewStop: async (id: string): Promise<PreviewStopResponse> =>
      previewStopResponseSchema.parse(
        await post(`/workspaces/${encodeURIComponent(id)}/preview/stop`, {}),
      ),
    createPr: (id: string, input: CreatePullRequestInput) =>
      post<ShippedPullRequest>(`/workspaces/${encodeURIComponent(id)}/pr`, input),
    /** VB-5: deterministic secret scan + new-dependency listing (docs/API.md §5.15). */
    shipReview: async (id: string): Promise<ShipReview> =>
      shipReviewSchema.parse(await get(`/workspaces/${encodeURIComponent(id)}/ship-review`)),
    /** VB-5: read-only security-audit review turn (docs/API.md §5.16). */
    shipAudit: async (id: string, input: ShipAuditInput = {}): Promise<ShipAuditResponse> =>
      shipAuditResponseSchema.parse(
        await post(`/workspaces/${encodeURIComponent(id)}/ship-review/audit`, input),
      ),
    /** VB-7: start GitHub's OAuth device flow (docs/API.md §5.17). */
    githubDeviceStart: async (id: string): Promise<GitHubDeviceStart> =>
      githubDeviceStartSchema.parse(
        await post(`/workspaces/${encodeURIComponent(id)}/github/device`, {}),
      ),
    /** VB-7: poll the device flow; the token is stored on the workspace, never returned. */
    githubDevicePoll: async (id: string): Promise<GitHubDevicePoll> =>
      githubDevicePollSchema.parse(
        await post(`/workspaces/${encodeURIComponent(id)}/github/device/poll`, {}),
      ),
    /** VB-7: download an archive of tracked files (no .git, .env* or ignored files). */
    exportZip: async (id: string): Promise<WorkspaceExportFile> => {
      const result = await requestBlob(`/workspaces/${encodeURIComponent(id)}/export/zip`, {
        method: 'POST',
      });
      return {
        filename: result.filename ?? `workspace-${id}.zip`,
        blob: result.blob,
        contentType: result.contentType || 'application/zip',
      };
    },
    /**
     * P2.10: the diff since a turn's pre-turn snapshot — what the turn changed
     * (docs/API.md §5.8, `turn_snapshot_id`). Lockfiles come back collapsed and
     * the preview is capped at 250 KB.
     */
    turnDiff: (id: string, turnSnapshotId: string) =>
      get<TurnDiffResult>(
        `/workspaces/${encodeURIComponent(id)}/diff?turn_snapshot_id=${encodeURIComponent(turnSnapshotId)}`,
      ),
    /**
     * P2.10: revert a turn — restore the workspace's working tree and index to
     * the pre-turn snapshot (docs/API.md §5.11). The server refuses (409) when
     * HEAD moved, a newer turn exists, or the snapshot was already reverted.
     */
    revertTurn: (id: string, input: RevertTurnInput) =>
      post<RevertTurnResult>(`/workspaces/${encodeURIComponent(id)}/revert`, input),
    /**
     * Review-bound discard form of POST /workspaces/{id}/revert: restores the
     * working tree + index to HEAD for the reviewed snapshot (409 when files
     * changed since the review). The turn revert is `revertTurn` above.
     */
    revert: (id: string, payload: { snapshot_id: string; paths?: string[] }) =>
      post<{
        reverted: boolean;
        workspace_id: string;
        snapshot_id: string;
        reverted_paths: string[];
      }>(`/workspaces/${encodeURIComponent(id)}/revert`, payload),
    prs: (id: string, query: { limit?: number; cursor?: string } = {}) => {
      const params = new URLSearchParams();
      if (query.limit !== undefined) params.set('limit', String(query.limit));
      if (query.cursor) params.set('cursor', query.cursor);
      const suffix = params.size > 0 ? `?${params.toString()}` : '';
      return get<ListResponse<WorkspacePullRequest>>(
        `/workspaces/${encodeURIComponent(id)}/prs${suffix}`,
      );
    },
  },

  providers: {
    list: (query: { limit?: number; cursor?: string } = {}) => {
      const params = new URLSearchParams();
      params.set('limit', String(query.limit ?? 100));
      if (query.cursor) params.set('cursor', query.cursor);
      return get<ListResponse<ProviderDto>>(`/providers?${params.toString()}`);
    },
    models: async (id: string, refresh = false): Promise<ProviderModelsResponse> => {
      const raw = await get<{
        provider_id: string;
        source: string;
        fetched_at: string;
        warning?: string;
        models?: Array<Partial<ProviderModelOption> & {
          id: string;
          name?: string;
          context_length?: number;
        }>;
      }>(`/providers/${encodeURIComponent(id)}/models${refresh ? '?refresh=true' : ''}`);
      const data = (raw.models ?? []).map((m): ProviderModelOption => ({
        id: m.id,
        label: m.name?.trim() || m.id,
        ...(m.context_length ? { context_limit: m.context_length } : {}),
        pricing_tier: m.pricing_tier ?? 'unknown',
        supports_vision: m.supports_vision ?? false,
        ...(m.supported_inputs ? { supported_inputs: m.supported_inputs } : {}),
        ...(m.reasoning_levels ? { reasoning_levels: m.reasoning_levels } : {}),
        ...(m.supports_reasoning !== undefined ? { supports_reasoning: m.supports_reasoning } : {}),
      }));
      if (typeof window !== 'undefined') {
        window.dispatchEvent?.(new CustomEvent('vibe:catalog', { detail: { id, data } }));
      }
      return {
        data,
        source: raw.source === 'live' ? 'live' : 'fallback',
        warning: raw.warning,
      };
    },
    create: (input: CreateProviderInput) => post<ProviderDto>('/providers', input),
    update: (id: string, input: UpdateProviderInput) =>
      patch<ProviderDto>(`/providers/${encodeURIComponent(id)}`, input),
    remove: (id: string) =>
      del<{ deleted: true; id: string }>(`/providers/${encodeURIComponent(id)}`),
  },

  sessions: {
    checkpoints: async (id: string) =>
      checkpointListSchema.parse(await get(`/sessions/${encodeURIComponent(id)}/checkpoints`)),
    saveCheckpoint: async (id: string, label: string) =>
      checkpointCreatedSchema.parse(await post(`/sessions/${encodeURIComponent(id)}/checkpoints`, { label })),
    restoreCheckpoint: async (id: string, checkpointId: string) =>
      checkpointRestoreSchema.parse(await post(
        `/sessions/${encodeURIComponent(id)}/checkpoints/${encodeURIComponent(checkpointId)}/restore`,
        { confirm: true },
      )),
    /** VB-2: the session's newest plan, or null (docs/API.md §6.20). */
    plan: (id: string) => get<PlanDto | null>(`/sessions/${encodeURIComponent(id)}/plan`),
    /** VB-0/VB-2: approve the plan (default: the newest proposed one). */
    planApprove: (id: string, planId?: string) =>
      post<{ plan: PlanDto; session: SessionDto }>(
        `/sessions/${encodeURIComponent(id)}/plan/approve`,
        planId ? { plan_id: planId } : {},
      ),
    /** VB-2: Reject — closes the proposal, nothing on disk changed. */
    planReject: (id: string, planId?: string) =>
      post<PlanDto>(`/sessions/${encodeURIComponent(id)}/plan/reject`, planId ? { plan_id: planId } : {}),
    /** VB-2: step checkboxes on an approved plan. */
    planProgress: (id: string, planId: string, done: string[]) =>
      post<PlanDto>(`/sessions/${encodeURIComponent(id)}/plan/progress`, { plan_id: planId, done }),
    /** VB-2: "Edit plan" — saves the edited steps as a new plan version. */
    planEdit: (id: string, input: { plan_id: string; steps: PlanStepDto[]; assumptions?: string[]; questions?: string[] }) =>
      patch<PlanDto>(`/sessions/${encodeURIComponent(id)}/plan`, input),
    /** VB-0: "Open in Code mode" — vibe → code, history and checkpoints kept. */
    convert: (id: string) =>
      post<SessionDto>(`/sessions/${encodeURIComponent(id)}/convert`, {}),
    list: (
      query: {
        workspace_id?: string;
        kind?: SessionKind;
        q?: string;
        limit?: number;
        cursor?: string;
      } = {},
    ) => {
      const params = new URLSearchParams();
      if (query.workspace_id) params.set('workspace_id', query.workspace_id);
      if (query.kind) params.set('kind', query.kind);
      if (query.q) params.set('q', query.q);
      if (query.limit !== undefined) params.set('limit', String(query.limit));
      if (query.cursor) params.set('cursor', query.cursor);
      const suffix = params.size > 0 ? `?${params.toString()}` : '';
      return get<ListResponse<SessionDto>>(`/sessions${suffix}`);
    },
    create: (input: CreateSessionInput) => post<SessionDto>('/sessions', input),
    /**
     * Fork a session from a message (POST /sessions/{id}/fork, docs/API.md
     * §6.17): copies the conversation up to and including that message into a
     * new session whose parent_session_id is the source. Pass the server
     * message id, or its 0-based index when the message is not persisted yet.
     */
    fork: (id: string, cut: { message_id?: string; message_index?: number }) =>
      post<SessionDto>(`/sessions/${encodeURIComponent(id)}/fork`, cut),
    compact: async (id: string) =>
      (await post<{ session: SessionDto }>(`/sessions/${encodeURIComponent(id)}/compact`)).session,
    /**
     * Composite session detail: the session row, every stored message
     * (cursor-paginated), the newest runs and the session's attachments for
     * the Context Ring, telemetry drawer and feed cards.
     *
     * `cache_read_tokens` is derived from the runs list so the Context panel
     * metric always matches GET /sessions/{id}/runs.
     */
    get: async (id: string): Promise<SessionDetail> => {
      const encoded = encodeURIComponent(id);
      const session = await get<SessionDto>(`/sessions/${encoded}`);
      const [messages, runs, attachments] = await Promise.all([
        collectPaginated((cursor) => {
          const params = new URLSearchParams();
          params.set('limit', '200');
          if (cursor) params.set('cursor', cursor);
          return get<ListResponse<SessionMessageRow>>(
            `/sessions/${encoded}/messages?${params.toString()}`,
          );
        }),
        get<ListResponse<SessionRunRow>>(`/sessions/${encoded}/runs?limit=50`),
        collectPaginated((cursor) => {
          const params = new URLSearchParams();
          params.set('limit', '200');
          if (cursor) params.set('cursor', cursor);
          return get<ListResponse<AttachmentMetadata>>(
            `/sessions/${encoded}/attachments?${params.toString()}`,
          );
        }),
      ]);
      const cacheReadTokens = runs.items.reduce(
        (sum, run) => sum + (Number.isFinite(run.cache_read_tokens) ? run.cache_read_tokens : 0),
        0,
      );
      const cacheCreationTokens = runs.items.reduce(
        (sum, run) =>
          sum +
          (typeof run.cache_creation_tokens === 'number' &&
          Number.isFinite(run.cache_creation_tokens)
            ? run.cache_creation_tokens
            : 0),
        0,
      );
      return {
        session: {
          ...session,
          cache_read_tokens: cacheReadTokens,
          cache_creation_tokens: cacheCreationTokens,
        },
        messages,
        runs: runs.items,
        attachments,
      };
    },
    update: (
      id: string,
      input: {
        title?: string;
        provider_id?: string;
        model_id?: string;
        mode?: SessionDto['mode'];
        reasoning_effort?: string;
        permission_mode?: PermissionMode;
        model_roles?: ModelRoles | null;
      },
    ) => patch<SessionDto>(`/sessions/${encodeURIComponent(id)}`, input),
    remove: (id: string) =>
      del<{ deleted: true; id: string }>(`/sessions/${encodeURIComponent(id)}`),
    /**
     * P3.5: download the session transcript (GET /sessions/{id}/export):
     * `md` (default) returns Markdown, `json` the structured transcript. The
     * filename comes from the Content-Disposition header.
     */
    export: async (id: string, format: 'md' | 'json' = 'md'): Promise<SessionExportFile> => {
      const result = await requestText(
        `/sessions/${encodeURIComponent(id)}/export?format=${encodeURIComponent(format)}`,
      );
      return {
        filename: result.filename ?? `session-${id}.${format === 'json' ? 'json' : 'md'}`,
        content: result.text,
        contentType: result.contentType,
      };
    },
    /** Remembered "allow for this session" approval grants (docs/API.md §6.16). */
    grants: (id: string) =>
      get<ListResponse<ApprovalGrantDto>>(`/sessions/${encodeURIComponent(id)}/grants`),
    deleteGrant: (id: string, grantId: string) =>
      del<{ id: string; deleted: true }>(
        `/sessions/${encodeURIComponent(id)}/grants/${encodeURIComponent(grantId)}`,
      ),
    /**
     * P3.9: full-text search inside one session's messages
     * (GET /sessions/{id}/search, docs/API.md §6.10).
     */
    search: (id: string, q: string, opts: MessageSearchOptions = {}) => {
      const params = new URLSearchParams({ q });
      if (opts.limit !== undefined) params.set('limit', String(opts.limit));
      if (opts.cursor) params.set('cursor', opts.cursor);
      return get<ListResponse<MessageSearchHit>>(
        `/sessions/${encodeURIComponent(id)}/search?${params.toString()}`,
      );
    },
    /** Export is a browser download, so the SPA only needs the URL. */
    exportUrl: (id: string) => apiUrl(`/sessions/${encodeURIComponent(id)}/export`),
  },

  automations: {
    /**
     * P4.4: ask Go for the next unchecked PLAN.md slice and its prompt
     * context (POST /automations/next, docs/API.md §8.1).
     */
    next: (workspaceId: string) =>
      post<AutomationNextResult>('/automations/next', { workspace_id: workspaceId }),
    /**
     * P4.4: mark a slice checked after its agent turn succeeded
     * (POST /automations/next/complete, docs/API.md §8.2).
     */
    complete: (workspaceId: string, line: number, runId?: string | null) =>
      post<AutomationCompleteResult>('/automations/next/complete', {
        workspace_id: workspaceId,
        line,
        ...(runId ? { run_id: runId } : {}),
      }),
  },

  search: {
    /**
     * P3.9: full-text search across every active session's messages
     * (GET /search/messages, docs/API.md §6.11). Hits carry `session_title`
     * and a snippet with matched terms wrapped in `[ ]`.
     */
    messages: (q: string, opts: MessageSearchOptions & { workspace_id?: string } = {}) => {
      const params = new URLSearchParams({ q });
      if (opts.limit !== undefined) params.set('limit', String(opts.limit));
      if (opts.cursor) params.set('cursor', opts.cursor);
      if (opts.workspace_id) params.set('workspace_id', opts.workspace_id);
      return get<ListResponse<MessageSearchHit>>(`/search/messages?${params.toString()}`);
    },
  },

  reports: {
    /** Phase 9 MR-16: reopen a persisted final report. */
    get: (id: string) => get<ReviewReport>(`/reports/${encodeURIComponent(id)}`),
    /** Reports persisted for a session, newest first. */
    listForSession: (sessionId: string) =>
      get<ListResponse<ReviewReport>>(`/sessions/${encodeURIComponent(sessionId)}/reports`),
    /** Record accept or request_changes; never commits, pushes or applies. */
    review: (id: string, input: ReviewSubmission) =>
      post<ReviewReport>(`/reports/${encodeURIComponent(id)}/review`, input),
    /** Phase 9 MR-15: optional Memory lesson proposal; never writes files or memory. */
    lesson: (id: string) =>
      post<LessonProposalResponse>(`/reports/${encodeURIComponent(id)}/lesson`),
  },

  force: {
    /** P5.7: launch a Force run (POST /force, docs/API.md §9.1). */
    launch: (input: ForceLaunchInput) => post<ForceRunDto>('/force', input),
    /** Force run history for a workspace (GET /force, docs/API.md §9.2). */
    list: (
      query: {
        workspace_id?: string;
        status?: ForceRunStatus;
        limit?: number;
        cursor?: string;
      } = {},
    ) => {
      const params = new URLSearchParams();
      if (query.workspace_id) params.set('workspace_id', query.workspace_id);
      if (query.status) params.set('status', query.status);
      if (query.limit !== undefined) params.set('limit', String(query.limit));
      if (query.cursor) params.set('cursor', query.cursor);
      const suffix = params.size > 0 ? `?${params.toString()}` : '';
      return get<ListResponse<ForceRunDto>>(`/force${suffix}`);
    },
    get: (id: string) => get<ForceRunDto>(`/force/${encodeURIComponent(id)}`),
    /** Send a user message to a member (or the major) on the board (docs/API.md §9.5). */
    message: (id: string, input: { to?: string; text: string }) =>
      post<ForceMessageResult>(`/force/${encodeURIComponent(id)}/message`, input),
    /** Stop the whole run, or one member when memberId is given (docs/API.md §9.6). */
    stop: (id: string, memberId?: string) =>
      post<ForceStopResult>(
        `/force/${encodeURIComponent(id)}/stop`,
        memberId ? { member_id: memberId } : {},
      ),
    /** Resume a stopped/failed run with the same roster, branches and tasks (docs/API.md §9.14). */
    continue: (id: string) =>
      post<ForceRunDto>(`/force/${encodeURIComponent(id)}/continue`),
    /** Soft-delete a finished run and clean its worktrees (docs/API.md §9.8). */
    remove: (id: string) => del<ForceDeleteResult>(`/force/${encodeURIComponent(id)}`),
    /** Board feed with filters + cursor paging (GET /force/{id}/board, docs/API.md §9.9). */
    board: (
      id: string,
      query: {
        channel?: ForceChannel;
        agent?: string;
        since_seq?: number;
        limit?: number;
        cursor?: string;
      } = {},
    ) => {
      const params = new URLSearchParams();
      if (query.channel) params.set('channel', query.channel);
      if (query.agent) params.set('agent', query.agent);
      if (query.since_seq !== undefined) params.set('since_seq', String(query.since_seq));
      if (query.limit !== undefined) params.set('limit', String(query.limit));
      if (query.cursor) params.set('cursor', query.cursor);
      const suffix = params.size > 0 ? `?${params.toString()}` : '';
      return get<ListResponse<ForceBoardRowDto>>(`/force/${encodeURIComponent(id)}/board${suffix}`);
    },
    /** The run's task list (GET /force/{id}/tasks, docs/API.md §9.10). */
    tasks: (id: string) =>
      get<ListResponse<ForceTaskDto>>(`/force/${encodeURIComponent(id)}/tasks`),
    /** Per-private diffs + merged-candidate summary (docs/API.md §9.11). */
    diffs: (id: string) => get<ForceDiffsResult>(`/force/${encodeURIComponent(id)}/diffs`),
    /** Phase 9 MR-16: build or reopen the final report for a completed run. */
    report: (id: string, input: { worker_ids?: string[] } = {}) =>
      post<ReviewReport>(`/force/${encodeURIComponent(id)}/report`, input),
    /** Apply selected private branches into the main tree as one snapshot (docs/API.md §9.7). */
    apply: (id: string, workerIds: string[]) =>
      post<ForceApplyResult>(`/force/${encodeURIComponent(id)}/apply`, {
        worker_ids: workerIds,
      }),
    /**
     * Open the SSE stream (GET /force/{id}/stream) and call `onEvent` for every
     * parsed run/member/board/task/budget event. Resolves when the server
     * closes the stream (terminal run event, or after the snapshot of a
     * finished run); rejects with ApiClientError on a non-2xx answer.
     */
    stream: async (
      id: string,
      options: { onEvent: (event: ForceStreamEvent) => void; signal?: AbortSignal },
    ): Promise<void> => {
      const headers = new Headers(authHeaders());
      headers.set('Accept', 'text/event-stream');
      const boot = getBootstrap();
      const base = boot?.apiBaseUrl ?? '';
      let response: Response;
      try {
        response = await fetch(apiUrl(`/force/${encodeURIComponent(id)}/stream`), {
          headers,
          credentials: base ? 'omit' : 'include',
          signal: options.signal,
        });
      } catch (caught) {
        if (options.signal?.aborted) return;
        if (caught instanceof DOMException && caught.name === 'AbortError') return;
        throw new ApiClientError(0, null, 'Could not reach the server.');
      }
      if (!response.ok) {
        let body: unknown = null;
        try {
          body = JSON.parse(await response.text());
        } catch {
          body = null;
        }
        throw new ApiClientError(
          response.status,
          body as ApiErrorBody | null,
          `Request failed with status ${response.status}`,
        );
      }
      if (!response.body) {
        throw new ApiClientError(0, null, 'Streaming is not supported in this environment.');
      }
      const reader = response.body.getReader();
      const decoder = new TextDecoder();
      const parser = new ForceStreamParser();
      const emit = (raw: { event: string; data: string }): void => {
        const parsed = parseForceStreamEvent(raw);
        if (parsed) options.onEvent(parsed as ForceStreamEvent);
      };
      try {
        for (;;) {
          const { done, value } = await reader.read();
          if (done) break;
          const chunk = decoder.decode(value, { stream: true });
          for (const raw of parser.push(chunk)) emit(raw);
        }
        const tail = decoder.decode();
        if (tail.length > 0) for (const raw of parser.push(tail)) emit(raw);
        for (const raw of parser.flush()) emit(raw);
      } catch (caught) {
        if (options.signal?.aborted) return;
        throw caught instanceof ApiClientError
          ? caught
          : new ApiClientError(0, null, 'The Force stream was interrupted.');
      } finally {
        try {
          reader.releaseLock();
        } catch {
          // Already released.
        }
      }
    },
  },
};
