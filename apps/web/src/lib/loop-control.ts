/**
 * VB-8: parsing and formatting for the `data-budget` and `data-continue`
 * stream chunks / persisted marker parts (docs/API.md §7.1).
 */
import { formatCount, formatUsd } from './utils';

export type BudgetEventKind = 'warning' | 'stopped';

export interface BudgetNoticeData {
  event: BudgetEventKind;
  tokensUsed: number;
  tokenBudget: number;
  /** Present only when model pricing is known; null means show tokens instead. */
  costUsd: number | null;
  message: string;
  checkpointId: string | null;
}

export interface ContinueNoticeData {
  reason: 'max_steps';
  steps: number;
  message: string;
  checkpointId: string | null;
}

function nonNegativeInt(value: unknown): number | null {
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) return null;
  return Math.floor(value);
}

function optionalCost(value: unknown): number | null {
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) return null;
  return value;
}

function optionalId(value: unknown): string | null {
  return typeof value === 'string' && value.trim().length > 0 ? value.trim() : null;
}

/** Parse a `data-budget` part/chunk, or null when malformed. */
export function readBudgetEvent(
  part: { type?: unknown; data?: unknown } | null | undefined,
): BudgetNoticeData | null {
  if (!part || part.type !== 'data-budget') return null;
  if (typeof part.data !== 'object' || part.data === null || Array.isArray(part.data)) {
    return null;
  }
  const record = part.data as Record<string, unknown>;
  if (record.event !== 'warning' && record.event !== 'stopped') return null;
  const tokensUsed = nonNegativeInt(record.tokens_used);
  const tokenBudget = nonNegativeInt(record.token_budget);
  if (tokensUsed === null || tokenBudget === null || tokenBudget <= 0) return null;
  return {
    event: record.event,
    tokensUsed,
    tokenBudget,
    costUsd: optionalCost(record.cost_usd),
    message: typeof record.message === 'string' ? record.message.trim() : '',
    checkpointId: optionalId(record.checkpoint_id),
  };
}

/** Parse a `data-continue` part/chunk, or null when malformed. */
export function readContinueEvent(
  part: { type?: unknown; data?: unknown } | null | undefined,
): ContinueNoticeData | null {
  if (!part || part.type !== 'data-continue') return null;
  if (typeof part.data !== 'object' || part.data === null || Array.isArray(part.data)) {
    return null;
  }
  const record = part.data as Record<string, unknown>;
  if (record.reason !== 'max_steps') return null;
  const steps = nonNegativeInt(record.steps);
  if (steps === null) return null;
  return {
    reason: 'max_steps',
    steps,
    message: typeof record.message === 'string' ? record.message.trim() : '',
    checkpointId: optionalId(record.checkpoint_id),
  };
}

/** The usage readout: cost only when pricing is known, otherwise tokens. */
export function formatBudgetUsage(notice: BudgetNoticeData): string {
  const tokens = `${formatCount(notice.tokensUsed)} / ${formatCount(notice.tokenBudget)} tokens`;
  if (typeof notice.costUsd === 'number' && Number.isFinite(notice.costUsd)) {
    return `${formatUsd(notice.costUsd)} · ${tokens}`;
  }
  return tokens;
}

/** The plain warning/stop sentence shown with the usage readout. */
export function formatBudgetNotice(notice: BudgetNoticeData): string {
  if (notice.message.length > 0) return notice.message;
  const percent =
    notice.tokenBudget > 0
      ? Math.round((notice.tokensUsed / notice.tokenBudget) * 100)
      : 100;
  if (notice.event === 'warning') {
    return `You have used ${percent}% of this session's token budget.`;
  }
  return "This session reached its token budget, so the run stopped. Raise the session token budget in Settings to continue.";
}

/** Prompt sent when Sam presses Continue after the per-run step limit. */
export function buildContinuePrompt(): string {
  return 'Continue from where you stopped. Review the work already done and keep going without repeating completed steps.';
}
