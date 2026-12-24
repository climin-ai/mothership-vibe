import { ApiClientError } from '@/lib/api';
import type {
  ForceApplyConflict,
  ForceBoardEntryDto,
  ForceBoardRowDto,
  ForceChannel,
  ForceDiffsResult,
  ForceMemberDto,
  ForceMemberRole,
  ForceMemberStatus,
  ForceRunDto,
  ForceRunStatus,
  ForceTaskStatus,
  ForceVerdict,
  ForceWorkerDiffDto,
} from '@/lib/api';
import { forceRankModelRole, type SessionMode } from '@mothership/shared';

/**
 * P5.7 — pure helpers for the Force UI (launch row, roster, board feed,
 * budgets, apply dialog). Kept out of the components so the formatting and
 * state derivations are testable without a DOM (DESIGN.md §5.5, §5.12, §6.4).
 */

export const FORCE_MIN_WORKERS = 1;
export const FORCE_MAX_WORKERS = 8;
export const FORCE_DEFAULT_WORKERS = 3;
export const FORCE_DEFAULT_MAX_TURNS = 20;
export const FORCE_MAX_TURNS = 200;
export const FORCE_DEFAULT_WALL_CLOCK_SECONDS = 1800;
export const FORCE_BUDGET_WARNING_RATIO = 0.8;
export const FORCE_MESSAGE_MAX_CHARS = 4000;

export function clampWorkerCount(value: number): number {
  if (!Number.isFinite(value)) return FORCE_DEFAULT_WORKERS;
  return Math.min(FORCE_MAX_WORKERS, Math.max(FORCE_MIN_WORKERS, Math.round(value)));
}

export function clampMaxTurns(value: number): number {
  if (!Number.isFinite(value)) return FORCE_DEFAULT_MAX_TURNS;
  return Math.min(FORCE_MAX_TURNS, Math.max(1, Math.round(value)));
}

/** Why Force mode cannot launch in this workspace, or null when it can. */
export function forceLaunchDisabledReason(
  workspace: { is_git_repo?: boolean | null } | null | undefined,
): string | null {
  if (!workspace) return 'Open a folder to launch a Force run.';
  if (!workspace.is_git_repo) return 'Force mode needs a git repository';
  return null;
}

/**
 * The goal to launch with, or null when this submission is not a Force launch.
 * Force mode sends the composer text as the goal; `/force <goal>` works from
 * any Code Mode composer (DESIGN.md §6.4).
 */
export function forceGoalFromInput(mode: SessionMode, text: string): string | null {
  const trimmed = text.trim();
  if (mode === 'force') return trimmed;
  const match = /^\/force(?:\s+([\s\S]*))?$/i.exec(trimmed);
  if (!match) return null;
  return (match[1] ?? '').trim();
}

export function isActiveForceStatus(status: ForceRunStatus | string): boolean {
  return status === 'planning' || status === 'running';
}

export function isTerminalForceStatus(status: ForceRunStatus | string): boolean {
  return status === 'completed' || status === 'stopped' || status === 'failed';
}

export function isTerminalMemberStatus(status: ForceMemberStatus | string): boolean {
  return status === 'done' || status === 'failed' || status === 'stopped';
}

export const FORCE_MEMBER_STATUS_LABELS: Record<ForceMemberStatus, string> = {
  idle: 'Idle',
  working: 'Working',
  waiting: 'Waiting',
  done: 'Done',
  failed: 'Failed',
  stopped: 'Stopped',
};

/** Role badge labels for the Force roster (major, captain, private). */
export const FORCE_MEMBER_ROLE_LABELS: Record<ForceMemberRole, string> = {
  major: 'Major',
  captain: 'Captain',
  private: 'Private',
};

export function forceMemberRoleLabel(role: ForceMemberRole | string): string {
  return FORCE_MEMBER_ROLE_LABELS[role as ForceMemberRole] ?? String(role);
}

const FORCE_MODEL_ROLE_LABELS: Record<string, string> = {
  orchestrator: 'Orchestrator',
  executor: 'Executor',
  verifier: 'Verifier',
  judge: 'Judge',
  memory: 'Memory',
  fallback: 'Fallback',
};

/** Phase 9 MR-7: "Orchestrator · model" style assignment label, or null. */
export function forceMemberModelLabel(
  member: Pick<ForceMemberDto, 'role' | 'model_role' | 'model_id' | 'provider_id'>,
): string | null {
  const model = member.model_id?.trim();
  if (!model) return null;
  const role = member.model_role || forceRankModelRole(member.role);
  const roleLabel = FORCE_MODEL_ROLE_LABELS[role] ?? role;
  return `${roleLabel} · ${model}`;
}

export const FORCE_VERDICT_LABELS: Record<ForceVerdict, string> = {
  pass: 'PASS',
  fail: 'FAIL',
};

/** Captain verdict badge text ("PASS" / "FAIL"), or null when not reported yet. */
export function forceVerdictLabel(verdict: ForceVerdict | string | null | undefined): string | null {
  if (!verdict) return null;
  return FORCE_VERDICT_LABELS[verdict as ForceVerdict] ?? String(verdict).toUpperCase();
}

export const FORCE_RUN_STATUS_LABELS: Record<ForceRunStatus, string> = {
  planning: 'Planning',
  running: 'Running',
  completed: 'Completed',
  stopped: 'Stopped',
  failed: 'Failed',
};

/** Status dot colour classes per DESIGN.md §2.4 (always paired with a label). */
export const FORCE_MEMBER_DOT_CLASS: Record<ForceMemberStatus, string> = {
  idle: 'bg-muted-foreground',
  working: 'bg-primary',
  waiting: 'bg-warning-text',
  done: 'bg-success-text',
  failed: 'bg-error-text',
  stopped: 'bg-muted-foreground',
};

export const FORCE_RUN_DOT_CLASS: Record<ForceRunStatus, string> = {
  planning: 'bg-warning-text',
  running: 'bg-primary',
  completed: 'bg-success-text',
  stopped: 'bg-muted-foreground',
  failed: 'bg-error-text',
};

export function forceMemberDotClass(status: ForceMemberStatus | string): string {
  return FORCE_MEMBER_DOT_CLASS[status as ForceMemberStatus] ?? 'bg-muted-foreground';
}

export function forceMemberStatusLabel(status: ForceMemberStatus | string): string {
  return FORCE_MEMBER_STATUS_LABELS[status as ForceMemberStatus] ?? String(status);
}

export function forceRunStatusLabel(status: ForceRunStatus | string): string {
  return FORCE_RUN_STATUS_LABELS[status as ForceRunStatus] ?? String(status);
}

export function forceRunDotClass(status: ForceRunStatus | string): string {
  return FORCE_RUN_DOT_CLASS[status as ForceRunStatus] ?? 'bg-muted-foreground';
}

export interface ForceStatusCounts {
  total: number;
  idle: number;
  working: number;
  waiting: number;
  done: number;
  failed: number;
  stopped: number;
}

export function forceStatusCounts(members: ForceMemberDto[] | undefined): ForceStatusCounts {
  const counts: ForceStatusCounts = {
    total: 0,
    idle: 0,
    working: 0,
    waiting: 0,
    done: 0,
    failed: 0,
    stopped: 0,
  };
  for (const member of members ?? []) {
    counts.total += 1;
    switch (member.status) {
      case 'idle':
        counts.idle += 1;
        break;
      case 'working':
        counts.working += 1;
        break;
      case 'waiting':
        counts.waiting += 1;
        break;
      case 'done':
        counts.done += 1;
        break;
      case 'failed':
        counts.failed += 1;
        break;
      case 'stopped':
        counts.stopped += 1;
        break;
    }
  }
  return counts;
}

/** Main-header Force indicator label for an active run, or null when inactive. */
export function forceIndicatorLabel(run: ForceRunDto | null | undefined): string | null {
  if (!run || !isActiveForceStatus(run.status)) return null;
  const counts = forceStatusCounts(run.members);
  if (run.status === 'planning' || counts.working === 0) return 'Force · planning';
  return `Force · ${counts.working} working`;
}

/** Status-strip Force readout for a run, or null when it has no active members. */
export function forceStatusLine(run: ForceRunDto | null | undefined): string | null {
  if (!run) return null;
  const counts = forceStatusCounts(run.members);
  if (run.status === 'planning') return 'Force: planning';
  if (run.status === 'running') return `Force: ${counts.working} working · ${counts.done} done`;
  return null;
}

/** Token budget used, 0–100 (capped at 100). */
export function forceBudgetPercent(
  run: Pick<ForceRunDto, 'tokens_used' | 'token_ceiling'>,
): number {
  if (!Number.isFinite(run.token_ceiling) || run.token_ceiling <= 0) return 0;
  return Math.min(100, Math.max(0, (run.tokens_used / run.token_ceiling) * 100));
}

/** True once the run has used at least 80% of its token ceiling. */
export function forceBudgetWarning(
  run: Pick<ForceRunDto, 'tokens_used' | 'token_ceiling'>,
): boolean {
  if (!Number.isFinite(run.token_ceiling) || run.token_ceiling <= 0) return false;
  return run.tokens_used >= FORCE_BUDGET_WARNING_RATIO * run.token_ceiling;
}

/** Elapsed seconds from the run's start (or creation) to its finish (or now). */
export function forceElapsedSeconds(
  run: Pick<ForceRunDto, 'started_at' | 'finished_at' | 'created_at'>,
  nowMs: number,
): number {
  const startIso = run.started_at ?? run.created_at;
  const start = Date.parse(startIso);
  if (!Number.isFinite(start)) return 0;
  const end = run.finished_at ? Date.parse(run.finished_at) : nowMs;
  if (!Number.isFinite(end)) return 0;
  return Math.max(0, Math.round((end - start) / 1000));
}

/** "45s" / "1m 20s" / "1h 02m" — deterministic, no locale dependence. */
export function formatDuration(totalSeconds: number): string {
  const seconds = Math.max(0, Math.round(totalSeconds));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${String(seconds % 60).padStart(2, '0')}s`;
  const hours = Math.floor(minutes / 60);
  return `${hours}h ${String(minutes % 60).padStart(2, '0')}m`;
}

/** "1234567" → "1,234,567" (stable grouping, no locale dependence). */
export function formatTokens(value: number): string {
  if (!Number.isFinite(value)) return '0';
  const rounded = Math.round(value);
  return String(rounded).replace(/\B(?=(\d{3})+(?!\d))/g, ',');
}

/** "HH:MM" UTC from an ISO timestamp, or "" when unparseable. */
export function formatTimeUTC(iso: string | null | undefined): string {
  if (!iso) return '';
  const match = /T(\d{2}:\d{2})/.exec(iso);
  return match ? match[1]! : '';
}

/** "2 files +12 −3" style summary from a worker diff. */
export function workerDiffSummary(worker: ForceWorkerDiffDto | null | undefined): string {
  if (!worker) return '—';
  const files = worker.files_changed;
  return `${files} ${files === 1 ? 'file' : 'files'} +${worker.additions} −${worker.deletions}`;
}

export function findWorkerDiff(
  diffs: ForceDiffsResult | null | undefined,
  memberId: string,
): ForceWorkerDiffDto | undefined {
  return diffs?.workers.find((worker) => worker.member_id === memberId);
}

export interface MentionSegment {
  text: string;
  mention: boolean;
}

/**
 * Split board text into plain and `@mention` segments so the feed can render
 * mentions as inline chips (DESIGN.md §5.12). Known member names plus `all`
 * are recognised case-insensitively; `@` inside a word (emails) is plain text.
 */
export function mentionSegments(text: string, mentions: string[] = []): MentionSegment[] {
  const known = new Set(mentions.map((name) => name.toLowerCase()));
  const segments: MentionSegment[] = [];
  const pattern = /(^|[^A-Za-z0-9_.-])@([A-Za-z0-9][A-Za-z0-9-]{0,31})/g;
  let last = 0;
  let match: RegExpExecArray | null;
  while ((match = pattern.exec(text)) !== null) {
    const prefix = match[1] ?? '';
    const name = match[2] ?? '';
    const lower = name.toLowerCase();
    const at = match.index + prefix.length;
    // With a mention list, chip only known names (+ all); without one, chip
    // every @token (the server already filtered unknown names out).
    if (lower !== 'all' && known.size > 0 && !known.has(lower)) continue;
    if (at > last) segments.push({ text: text.slice(last, at), mention: false });
    segments.push({ text: `@${name}`, mention: true });
    last = at + 1 + name.length;
  }
  if (last < text.length) segments.push({ text: text.slice(last), mention: false });
  if (segments.length === 0) segments.push({ text, mention: false });
  return segments;
}

/**
 * Compact mention graph line (DESIGN.md §5.12): `@alice → @bob, @all` for
 * every author that mentioned someone, joined with ` · `; "" when none.
 */
export function mentionGraph(entries: Pick<ForceBoardEntryDto, 'agent' | 'mentions'>[]): string {
  const byAgent = new Map<string, string[]>();
  for (const entry of entries) {
    if (!entry.mentions || entry.mentions.length === 0) continue;
    const list = byAgent.get(entry.agent) ?? [];
    for (const mention of entry.mentions) {
      const label = `@${mention}`;
      if (!list.includes(label)) list.push(label);
    }
    byAgent.set(entry.agent, list);
  }
  const lines: string[] = [];
  for (const [agent, mentions] of byAgent) {
    lines.push(`@${agent} → ${mentions.join(', ')}`);
  }
  return lines.join(' · ');
}

/** Filter board entries by channel: `ALL` shows every channel. */
export function filterBoardEntries(
  entries: ForceBoardEntryDto[],
  channel: ForceChannel,
): ForceBoardEntryDto[] {
  if (channel === 'ALL') return entries;
  return entries.filter((entry) => entry.channel === channel);
}

/** Convert a GET /force/{id}/board row (`mentions_json` string) to a feed entry. */
export function boardEntryFromRow(row: ForceBoardRowDto): ForceBoardEntryDto {
  let mentions: string[] = [];
  try {
    const parsed: unknown = JSON.parse(row.mentions_json || '[]');
    if (Array.isArray(parsed)) {
      mentions = parsed.filter((item): item is string => typeof item === 'string');
    }
  } catch {
    mentions = [];
  }
  return {
    id: row.id,
    seq: row.seq,
    agent: row.agent,
    channel: row.channel,
    mentions,
    text: row.text,
    created_at: row.created_at,
  };
}

/** Insert or replace one board entry, keeping the feed ordered by seq. */
export function upsertBoardEntry(
  entries: ForceBoardEntryDto[],
  entry: ForceBoardEntryDto,
): ForceBoardEntryDto[] {
  const existing = entries.findIndex((item) => item.seq === entry.seq || item.id === entry.id);
  if (existing >= 0) {
    const next = [...entries];
    next[existing] = entry;
    return next;
  }
  return [...entries, entry].sort((a, b) => a.seq - b.seq);
}

/** Apply one `member` stream event to a run's roster. */
export function applyMemberEvent(
  run: ForceRunDto,
  event: Partial<ForceMemberDto> & { id: string; name: string; status: ForceMemberStatus },
): ForceRunDto {
  const members = run.members ?? [];
  const index = members.findIndex((member) => member.id === event.id);
  if (index < 0) {
    const base: ForceMemberDto = {
      id: event.id,
      force_run_id: run.id,
      session_id: event.session_id ?? '',
      name: event.name,
      role: event.role ?? 'private',
      status: event.status,
      branch_name: event.branch_name ?? null,
      worktree_path: event.worktree_path ?? null,
      tokens_used: event.tokens_used ?? 0,
      cost_usd: event.cost_usd ?? 0,
      turns_used: event.turns_used ?? 0,
      error_code: event.error_code ?? null,
      finished_at: event.finished_at ?? null,
      created_at: event.created_at ?? run.created_at,
      updated_at: event.updated_at ?? run.updated_at,
    };
    return { ...run, members: [...members, base] };
  }
  const next = [...members];
  next[index] = { ...next[index]!, ...event };
  return { ...run, members: next };
}

/** Apply one `task` stream event to a run's task list. */
export function applyTaskEvent(
  run: ForceRunDto,
  event: {
    id: string;
    title: string;
    status: ForceTaskStatus;
    claimed_by_member_id?: string | null;
  },
): ForceRunDto {
  const tasks = run.tasks ?? [];
  const index = tasks.findIndex((task) => task.id === event.id);
  if (index < 0) {
    return {
      ...run,
      tasks: [
        ...tasks,
        {
          id: event.id,
          force_run_id: run.id,
          title: event.title,
          description: '',
          status: event.status,
          claimed_by_member_id: event.claimed_by_member_id ?? null,
          result_summary: null,
          created_at: run.updated_at,
          updated_at: run.updated_at,
        },
      ],
    };
  }
  const next = [...tasks];
  next[index] = {
    ...next[index]!,
    status: event.status,
    claimed_by_member_id: event.claimed_by_member_id ?? next[index]!.claimed_by_member_id,
  };
  return { ...run, tasks: next };
}

/**
 * Parse the 409 conflict report from `POST /force/{id}/apply`
 * (`error.details.conflicts`); null for any other failure.
 */
export function parseApplyConflicts(error: unknown): ForceApplyConflict[] | null {
  if (!(error instanceof ApiClientError) || error.status !== 409) return null;
  const raw = error.details?.conflicts;
  if (!Array.isArray(raw)) return null;
  const conflicts: ForceApplyConflict[] = [];
  for (const item of raw) {
    if (!item || typeof item !== 'object') continue;
    const path = (item as { path?: unknown }).path;
    const members = (item as { members?: unknown }).members;
    if (typeof path !== 'string' || !Array.isArray(members)) continue;
    conflicts.push({
      path,
      members: members.filter((member): member is string => typeof member === 'string'),
    });
  }
  return conflicts.length > 0 ? conflicts : null;
}

/** Human-readable error message from any thrown value. */
export function forceErrorMessage(error: unknown, fallback: string): string {
  if (error instanceof Error && error.message.trim().length > 0) return error.message;
  return fallback;
}

/** Private rows eligible for the apply dialog, with whether they have changes. */
export interface ApplyWorkerRow {
  member: ForceMemberDto;
  workerId: string;
  name: string;
  branchName: string | null;
  filesChanged: number;
  additions: number;
  deletions: number;
  hasChanges: boolean;
}

export function applyWorkerRows(
  run: ForceRunDto | null | undefined,
  diffs: ForceDiffsResult | null | undefined,
): ApplyWorkerRow[] {
  if (!run) return [];
  const rows: ApplyWorkerRow[] = [];
  for (const member of run.members ?? []) {
    if (member.role !== 'private') continue;
    const diff = findWorkerDiff(diffs, member.id);
    const filesChanged = diff?.files_changed ?? 0;
    rows.push({
      member,
      workerId: member.id,
      name: member.name,
      branchName: member.branch_name ?? diff?.branch_name ?? null,
      filesChanged,
      additions: diff?.additions ?? 0,
      deletions: diff?.deletions ?? 0,
      hasChanges: filesChanged > 0,
    });
  }
  return rows;
}

/** Name lookup for conflict member ids → display names. */
export function memberNameById(run: ForceRunDto | null | undefined, memberId: string): string {
  const member = run?.members?.find((item) => item.id === memberId);
  return member?.name ?? memberId;
}
