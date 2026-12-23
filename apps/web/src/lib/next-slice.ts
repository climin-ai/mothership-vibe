import { CODE_SESSION_MODES, type SessionMode } from '@mothership/shared';
import type { AutomationNextResult, PlanSummaryDto } from './api';

/**
 * P4.4 — `Run /next` helpers.
 *
 * A `/next` run asks Go for the next unchecked PLAN.md slice, sends its prompt
 * context as the turn's prompt, and marks the slice checked after the turn
 * succeeds. These helpers keep the pure decisions out of the components.
 */

/** True when the text is exactly `/next` (case-insensitive, trimmed). */
export function isNextCommand(text: string): boolean {
  return /^\/next$/i.test(text.trim());
}

/**
 * A submission is a `/next` run when the composer is in `Run /next` mode or
 * the message is the `/next` command. Chat Mode has no PLAN.md.
 */
export function shouldRunNext(mode: SessionMode, text: string, chatMode = false): boolean {
  return !chatMode && (mode === 'next' || isNextCommand(text));
}

/**
 * The prompt sent for a `/next` run: the sidecar's bounded slice context, or
 * a short fallback built from the slice title when the context is missing.
 */
export function nextRunPrompt(result: AutomationNextResult): string | null {
  const context = result.prompt_context?.trim() ?? '';
  if (context.length > 0) return context;
  if (!result.slice) return null;
  return `Execute the next unchecked PLAN.md slice: ${result.slice.title}`;
}

export interface PlanCounts {
  total: number;
  completed: number;
  remaining: number;
  /** Upcoming (unchecked) slices in file order, starting at the next slice. */
  upcoming: PlanSummaryDto['slices'];
}

/** Derive queue counts and the upcoming slice list from the plan response. */
export function planCounts(plan: PlanSummaryDto | null): PlanCounts | null {
  if (!plan) return null;
  const slices = plan.slices ?? [];
  // VB-4: Go counts the checkboxes; fall back to slices only for an older payload.
  const total = typeof plan.total_count === 'number' ? plan.total_count : slices.length;
  const completed =
    typeof plan.completed_count === 'number'
      ? plan.completed_count
      : slices.filter((slice) => slice.checked).length;
  const upcoming = slices.filter((slice) => !slice.checked);
  return { total, completed, remaining: Math.max(0, total - completed), upcoming };
}

/**
 * Code-mode composer modes that are currently available: `Run /next` only
 * appears when the workspace has a runnable PLAN.md.
 */
export function visibleCodeModes(hasPlanMd: boolean): readonly SessionMode[] {
  return hasPlanMd ? CODE_SESSION_MODES : CODE_SESSION_MODES.filter((mode) => mode !== 'next');
}
