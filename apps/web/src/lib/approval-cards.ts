/**
 * P2.7 — resolving a `data-approval` UI part (docs/API.md §7.1) into what the
 * ApprovalCard shows and sends back to POST /runs/{id}/approvals.
 */
export interface ApprovalRequestData {
  run_id: string;
  tool_call_id: string;
  tool_name: string;
  args: unknown;
  reason: string;
  /** Pattern offered for "Remember for session" (e.g. `git *`). */
  resource_pattern?: string;
  /** VB-1: the plain risk label (low | medium | high) — Vibe mode surfaces it. */
  risk?: 'low' | 'medium' | 'high';
  /** VB-1: the plain sentence for the decision (Code mode keeps `reason`). */
  plain_reason?: string;
  /** VB-8: the repeated-failure guard renders a plain message with three choices. */
  kind?: 'doom_loop';
  message?: string;
  attempts?: number;
  options?: string[];
}

/** Pull the approval request out of a `data-approval` UI part, or `null`. */
export function readApprovalRequest(
  part: { type?: unknown; data?: unknown } | null | undefined,
): ApprovalRequestData | null {
  if (!part || part.type !== 'data-approval') return null;
  const data = part.data;
  if (typeof data !== 'object' || data === null) return null;
  const record = data as Record<string, unknown>;
  if (typeof record.run_id !== 'string' || record.run_id.length === 0) return null;
  if (typeof record.tool_call_id !== 'string' || record.tool_call_id.length === 0) return null;
  if (typeof record.tool_name !== 'string' || record.tool_name.length === 0) return null;
  return {
    run_id: record.run_id,
    tool_call_id: record.tool_call_id,
    tool_name: record.tool_name,
    args: record.args,
    reason: typeof record.reason === 'string' ? record.reason : '',
    ...((record.risk === 'low' || record.risk === 'medium' || record.risk === 'high'
      ? { risk: record.risk }
      : {}) as Pick<ApprovalRequestData, 'risk'>),
    ...(typeof record.plain_reason === 'string' && record.plain_reason.length > 0
      ? { plain_reason: record.plain_reason }
      : {}),
    ...(typeof record.resource_pattern === 'string' && record.resource_pattern.length > 0
      ? { resource_pattern: record.resource_pattern }
      : {}),
    ...(record.kind === 'doom_loop' ? { kind: 'doom_loop' as const } : {}),
    ...(typeof record.message === 'string' && record.message.length > 0
      ? { message: record.message }
      : {}),
    ...(typeof record.attempts === 'number' && Number.isFinite(record.attempts) && record.attempts >= 1
      ? { attempts: Math.floor(record.attempts) }
      : {}),
    ...(Array.isArray(record.options) && record.options.every((item) => typeof item === 'string')
      ? { options: record.options as string[] }
      : {}),
  };
}

/** Short, safe summary of the exact operation the approval covers. */
export function describeApprovalTarget(data: ApprovalRequestData): string {
  const args = data.args;
  if (typeof args !== 'object' || args === null) return '';
  const record = args as Record<string, unknown>;
  if (data.tool_name === 'run_command' && typeof record.command === 'string') {
    return record.command;
  }
  if (data.tool_name === 'web_fetch' && typeof record.url === 'string') return record.url;
  if (typeof record.path === 'string') return record.path;
  return '';
}

/** Human verb for the tool awaiting approval. */
export function approvalToolLabel(toolName: string): string {
  switch (toolName) {
    case 'run_command':
      return 'Run command';
    case 'write_file':
      return 'Edit file';
    case 'read_file':
      return 'Read file';
    case 'list_files':
      return 'List files';
    case 'search_code':
      return 'Search code';
    case 'git_diff':
      return 'Git diff';
    case 'web_fetch':
      return 'Web fetch';
    case 'hooks':
      return 'Run workspace hooks';
    default:
      return toolName;
  }
}

/** Request body for POST /runs/{id}/approvals (remember only applies to approve). */
export function approvalDecisionInput(
  approval: ApprovalRequestData,
  decision: 'approve' | 'deny',
  remember: boolean,
): { tool_call_id: string; decision: 'approve' | 'deny'; remember?: boolean } {
  return {
    tool_call_id: approval.tool_call_id,
    decision,
    ...(decision === 'approve' && remember ? { remember: true } : {}),
  };
}

export type DoomLoopAction = 'try_another' | 'hint' | 'stop';

/** VB-8 request body for a doom-loop choice; all three are a deny + guidance. */
export function doomLoopDecisionInput(
  approval: ApprovalRequestData,
  action: DoomLoopAction,
  hint?: string,
): { tool_call_id: string; decision: 'deny'; guidance: DoomLoopAction; hint?: string } {
  const trimmed = hint?.trim() ?? '';
  return {
    tool_call_id: approval.tool_call_id,
    decision: 'deny',
    guidance: action,
    ...(action === 'hint' && trimmed.length > 0 ? { hint: trimmed } : {}),
  };
}
