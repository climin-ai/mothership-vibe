import type { UIMessage } from 'ai';
import type { OrbState } from 'thinking-orbs';

/**
 * G8 — derive the live model activity phase from `useChat()` status and the
 * trailing assistant message parts. Pure and deterministic so it can be unit
 * tested without a browser.
 */
export type AgentActivityPhase = 'thinking' | 'working' | 'writing';

export interface AgentActivity {
  phase: AgentActivityPhase;
  label: string;
  detail: string;
}

const TOOL_DETAILS: Record<string, string> = {
  read_file: 'Reading file',
  list_files: 'Listing files',
  search_code: 'Searching code',
  write_file: 'Writing file',
  run_command: 'Running command',
  git_diff: 'Checking changes',
};

interface PartLike {
  type?: unknown;
  text?: unknown;
  state?: unknown;
}

function isRunningToolPart(part: PartLike): boolean {
  if (typeof part.type !== 'string' || !part.type.startsWith('tool-')) return false;
  return part.state === 'input-streaming' || part.state === 'input-available';
}

function isNonEmptyTextPart(part: PartLike): boolean {
  return part.type === 'text' && typeof part.text === 'string' && part.text.trim().length > 0;
}

export function deriveAgentActivity(
  status: string | undefined,
  messages: ReadonlyArray<UIMessage>,
): AgentActivity | null {
  if (status !== 'submitted' && status !== 'streaming') return null;

  // Only the trailing message matters: if the latest turn is still the user's
  // prompt, no assistant part has arrived yet, so the phase is thinking.
  const lastMessage = messages[messages.length - 1];
  const trailingAssistant = lastMessage?.role === 'assistant' ? lastMessage : undefined;
  const parts = (trailingAssistant?.parts ?? []) as PartLike[];

  const runningTool = parts.find(isRunningToolPart);
  if (runningTool && typeof runningTool.type === 'string') {
    const name = runningTool.type.replace(/^tool-/, '');
    return {
      phase: 'working',
      label: 'Working…',
      detail: TOOL_DETAILS[name] ?? 'Running tool',
    };
  }

  const hasText = parts.some(isNonEmptyTextPart);
  let lastReasoningIndex = -1;
  for (let index = parts.length - 1; index >= 0; index -= 1) {
    if (parts[index]?.type === 'reasoning') {
      lastReasoningIndex = index;
      break;
    }
  }
  const textAfterReasoning =
    lastReasoningIndex >= 0 && parts.slice(lastReasoningIndex + 1).some(isNonEmptyTextPart);

  if (status === 'submitted' || (lastReasoningIndex >= 0 && !textAfterReasoning) || !hasText) {
    return {
      phase: 'thinking',
      label: 'Thinking…',
      detail: 'Thinking through the next step',
    };
  }

  return {
    phase: 'writing',
    label: 'Writing…',
    detail: 'Writing reply',
  };
}

const DETAIL_ORB_STATE: Record<string, OrbState> = {
  'Searching code': 'searching',
  'Running command': 'solving',
  'Writing file': 'composing',
  'Reading file': 'working',
  'Listing files': 'working',
  'Checking changes': 'working',
};

/**
 * Thinking-orbs state for the live activity row (Libraries.dev): names what
 * the agent is doing so the orb's animation matches the label beside it.
 */
export function orbStateForActivity(activity: AgentActivity): OrbState {
  const byDetail = DETAIL_ORB_STATE[activity.detail];
  if (byDetail) return byDetail;
  if (activity.phase === 'thinking') return 'breathing';
  if (activity.phase === 'writing') return 'composing';
  return 'working';
}

/**
 * Live throughput estimate while a run streams: assistant text + reasoning
 * characters of the trailing message (≈ 4 chars per token) divided by the
 * elapsed seconds since submission. Returns 0 before any text arrives.
 */
export function estimateLiveTokensPerSecond(
  messages: ReadonlyArray<UIMessage>,
  startedAtMs: number | null,
  nowMs: number = Date.now(),
): number {
  if (startedAtMs === null) return 0;
  const elapsedSeconds = (nowMs - startedAtMs) / 1000;
  if (!Number.isFinite(elapsedSeconds) || elapsedSeconds <= 0) return 0;

  const last = messages[messages.length - 1];
  if (!last || last.role !== 'assistant') return 0;

  let chars = 0;
  for (const part of (last.parts ?? []) as PartLike[]) {
    if ((part.type === 'text' || part.type === 'reasoning') && typeof part.text === 'string') {
      chars += part.text.length;
    }
  }
  if (chars === 0) return 0;

  return chars / 4 / elapsedSeconds;
}
