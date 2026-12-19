import { getBootstrap } from '@/lib/bootstrap';
import type {
  ApiErrorBody,
  AttachmentMetadata,
  AuthMeResponse,
  Paginated,
  PermissionMode,
  ProviderDto,
  ProviderModelOption,
  SessionDto,
  SessionKind,
  WorkspaceDto,
} from '@mothership/shared';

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
 * Read every page of a paginated list endpoint (docs/API.md §1.4).
 *
 * The UI must never imply that the first page is the complete collection. The
 * loop advances by the number of received rows and stops on `has_more: false`,
 * an empty page, or a defensive page cap.
 */
export async function collectPaginated<T>(
  loadPage: (offset: number) => Promise<Paginated<T>>,
  limit = 100,
): Promise<T[]> {
  const items: T[] = [];
  let offset = 0;

  for (let page = 0; page < 1000; page += 1) {
    const response = await loadPage(offset);
    const rows = response.data ?? [];
    items.push(...rows);

    if (!response.pagination?.has_more || rows.length === 0) break;
    const nextOffset = response.pagination.offset + rows.length;
    offset = nextOffset > offset ? nextOffset : offset + limit;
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
    response = await fetch(`${base}${BASE_PATH}${path}`, {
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
  repo_url: string;
  github_pat?: string;
  default_permission_mode?: PermissionMode;
}

export interface UpdateWorkspaceInput {
  github_pat?: string | null;
  default_permission_mode?: PermissionMode;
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
}

export interface ChatRequestBody {
  session_id: string;
  workspace_id?: string | null;
  provider_id?: string | null;
  model_id?: string | null;
  mode?: SessionDto['mode'];
  reasoning_effort?: string;
  permission_mode?: PermissionMode;
  messages: unknown[];
}

export interface SystemInfo {
  hostname: string;
  /** D2.1: false when the deployment has disabled agent shell execution. */
  run_command_enabled: boolean;
  ssd: { used_bytes: number; total_bytes: number };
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
  api_key?: string;
  default_model: string;
  is_default?: boolean;
}

export interface UpdateProviderInput {
  name?: string;
  base_url?: string;
  api_key?: string | null;
  default_model?: string;
  is_default?: boolean;
}

export interface SessionDetail {
  session: SessionDto & { cache_read_tokens: number };
  messages: Array<{
    id: string;
    role: 'system' | 'user' | 'assistant';
    content: string;
    parts_json: string | null;
    created_at: string;
  }>;
  runs: Array<Record<string, unknown>>;
  /** F6: the session's attachments (public DTO only). */
  attachments: AttachmentMetadata[];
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

export interface PlanSummaryDto {
  has_plan_md: boolean;
  next_slice: { phase: string; title: string; verify_command?: string } | null;
  completed_count: number;
  total_count: number;
}

export interface WorkspaceFileEntry {
  path: string;
  type: 'file' | 'dir';
  git_status: string;
}

export interface CreatePullRequestInput {
  session_id?: string;
  snapshot_id: string;
  branch_name: string;
  commit_message: string;
  pr_title: string;
  pr_body?: string;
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
  created_at: string;
}

export const api = {
  auth: {
    me: () => get<AuthMeResponse>('/auth/me'),
    login: (password: string) =>
      post<{ authenticated: true; role: 'admin' }>('/auth/login', { password }),
    logout: () => post<{ authenticated: false }>('/auth/logout'),
  },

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
  },

  system: {
    health: () => get<{ status: 'ok' }>('/health'),
    info: () => get<SystemInfo>('/system'),
  },

  workspaces: {
    list: (query: { q?: string; limit?: number; offset?: number } = {}) => {
      const params = new URLSearchParams();
      if (query.q) params.set('q', query.q);
      if (query.limit !== undefined) params.set('limit', String(query.limit));
      if (query.offset !== undefined) params.set('offset', String(query.offset));
      const suffix = params.size > 0 ? `?${params.toString()}` : '';
      return get<Paginated<WorkspaceDto>>(`/workspaces${suffix}`);
    },
    create: (input: CreateWorkspaceInput) => post<WorkspaceDto>('/workspaces', input),
    update: (id: string, input: UpdateWorkspaceInput) =>
      patch<WorkspaceDto>(`/workspaces/${encodeURIComponent(id)}`, input),
    remove: (id: string, purgeFiles = false) =>
      del<{ deleted: true; id: string; files_purged: boolean }>(
        `/workspaces/${encodeURIComponent(id)}${purgeFiles ? '?purge_files=true' : ''}`,
      ),
    diff: (id: string) => get<DiffPreview>(`/workspaces/${encodeURIComponent(id)}/diff`),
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
    createPr: (id: string, input: CreatePullRequestInput) =>
      post<ShippedPullRequest>(`/workspaces/${encodeURIComponent(id)}/pr`, input),
    revert: (id: string, payload: { snapshot_id: string; paths?: string[] }) =>
      post<{
        reverted: boolean;
        workspace_id: string;
        snapshot_id: string;
        reverted_paths: string[];
      }>(`/workspaces/${encodeURIComponent(id)}/revert`, payload),
    prs: (id: string, query: { limit?: number; offset?: number } = {}) => {
      const params = new URLSearchParams();
      if (query.limit !== undefined) params.set('limit', String(query.limit));
      if (query.offset !== undefined) params.set('offset', String(query.offset));
      const suffix = params.size > 0 ? `?${params.toString()}` : '';
      return get<Paginated<WorkspacePullRequest>>(
        `/workspaces/${encodeURIComponent(id)}/prs${suffix}`,
      );
    },
  },

  providers: {
    list: (query: { limit?: number; offset?: number } = {}) => {
      const params = new URLSearchParams();
      params.set('limit', String(query.limit ?? 100));
      if (query.offset !== undefined) params.set('offset', String(query.offset));
      return get<Paginated<ProviderDto>>(`/providers?${params.toString()}`);
    },
    models: (id: string) =>
      get<ProviderModelsResponse>(`/providers/${encodeURIComponent(id)}/models`),
    create: (input: CreateProviderInput) => post<ProviderDto>('/providers', input),
    update: (id: string, input: UpdateProviderInput) =>
      patch<ProviderDto>(`/providers/${encodeURIComponent(id)}`, input),
    remove: (id: string) =>
      del<{ deleted: true; id: string }>(`/providers/${encodeURIComponent(id)}`),
  },

  sessions: {
    list: (
      query: {
        workspace_id?: string;
        kind?: SessionKind;
        q?: string;
        limit?: number;
        offset?: number;
      } = {},
    ) => {
      const params = new URLSearchParams();
      if (query.workspace_id) params.set('workspace_id', query.workspace_id);
      if (query.kind) params.set('kind', query.kind);
      if (query.q) params.set('q', query.q);
      if (query.limit !== undefined) params.set('limit', String(query.limit));
      if (query.offset !== undefined) params.set('offset', String(query.offset));
      const suffix = params.size > 0 ? `?${params.toString()}` : '';
      return get<Paginated<SessionDto>>(`/sessions${suffix}`);
    },
    create: (input: CreateSessionInput) => post<SessionDto>('/sessions', input),
    compact: async (id: string) =>
      (await post<{ session: SessionDto }>(`/sessions/${encodeURIComponent(id)}/compact`)).session,
    get: (id: string) => get<SessionDetail>(`/sessions/${encodeURIComponent(id)}`),
    update: (
      id: string,
      input: {
        title?: string;
        provider_id?: string;
        model_id?: string;
        mode?: SessionDto['mode'];
        reasoning_effort?: string;
        permission_mode?: PermissionMode;
      },
    ) => patch<SessionDto>(`/sessions/${encodeURIComponent(id)}`, input),
    remove: (id: string) =>
      del<{ deleted: true; id: string }>(`/sessions/${encodeURIComponent(id)}`),
    /** Export is a browser download, so the SPA only needs the URL. */
    exportUrl: (id: string) => `${BASE_PATH}/sessions/${encodeURIComponent(id)}/export`,
  },
};
