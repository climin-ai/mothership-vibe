import type { SessionMode } from '@mothership/shared';

/**
 * G2 — pure helpers for the composer `@file` mention and `/` command menus.
 *
 * Keeping the token detection, filtering and insertion here makes the keyboard
 * behavior deterministic and testable without a DOM.
 */
export interface MentionToken {
  start: number;
  end: number;
  query: string;
}

/** A mention the operator already selected; it must not reopen a suggestion menu. */
export interface CompletedMention {
  start: number;
  end: number;
  text: string;
}

/**
 * Find the active `@file` mention at the caret.
 *
 * Scanning backward from the caret finds the nearest boundary-valid `@` on the
 * current line, so multiple mentions on one line resolve independently and
 * Unicode / spaced filenames remain intact. A completed selection is ignored
 * until the operator starts a genuinely new mention with another `@`.
 */
export function findFileMention(
  value: string,
  caret: number,
  completed: CompletedMention[] = [],
): MentionToken | null {
  const end = Math.min(Math.max(caret, 0), value.length);
  const lineStart = value.lastIndexOf('\n', end - 1) + 1;

  let at = -1;
  for (let index = end - 1; index >= lineStart; index -= 1) {
    if (value[index] !== '@') continue;
    if (index === lineStart) {
      at = index;
      break;
    }
    const previous = value[index - 1] ?? '';
    if (/\s/.test(previous)) {
      at = index;
      break;
    }
  }

  if (at === -1) return null;

  // A completed mention never reopens merely because insertion added a space
  // or the operator kept typing ordinary text after it.
  if (
    completed.some(
      (entry) => entry.start === at && value.slice(entry.start, entry.end) === entry.text,
    )
  ) {
    return null;
  }

  return { start: at, end, query: value.slice(at + 1, end) };
}

export function filterFileMentions(files: string[], query: string, limit = 12): string[] {
  // Do not trim: a trailing space is meaningful while typing a filename that
  // contains spaces, and completed selections are suppressed explicitly.
  const needle = query.toLowerCase();
  const matching = files.filter((file) => file.toLowerCase().includes(needle));
  const ranked =
    needle.length === 0
      ? matching
      : [...matching].sort((a, b) => {
          const aLower = a.toLowerCase();
          const bLower = b.toLowerCase();
          const aPrefix = aLower.startsWith(needle) ? 0 : 1;
          const bPrefix = bLower.startsWith(needle) ? 0 : 1;
          if (aPrefix !== bPrefix) return aPrefix - bPrefix;
          const aIndex = aLower.indexOf(needle);
          const bIndex = bLower.indexOf(needle);
          if (aIndex !== bIndex) return aIndex - bIndex;
          // Prefer the closest/shortest matching path for common prefixes
          // (src/app.ts before src/app.test.ts) and break ties deterministically.
          if (a.length !== b.length) return a.length - b.length;
          return a.localeCompare(b);
        });

  return ranked.slice(0, limit);
}

export function insertFileMention(
  value: string,
  token: MentionToken,
  path: string,
): { value: string; caret: number; completed: CompletedMention } {
  const after = value.slice(token.end);
  const needsSpace = after.length === 0 || !/^\s/.test(after);
  const insertion = `@${path}${needsSpace ? ' ' : ''}`;
  const next = value.slice(0, token.start) + insertion + after;
  const caret = token.start + insertion.length;
  return {
    value: next,
    caret,
    completed: { start: token.start, end: caret, text: insertion },
  };
}

export interface TextEditRange {
  /** Inclusive start offset in the previous value. */
  start: number;
  /** Exclusive end offset in the previous value. */
  end: number;
}

export interface FileMentionSelection {
  value: string;
  caret: number;
  completed: CompletedMention[];
}

/**
 * Complete a file mention selection using the same reconciliation production
 * runs: rebase/invalidate existing completed ranges against the old → inserted
 * value first, then append the new range without overlap or duplicate records.
 */
export function selectFileMention(
  value: string,
  token: MentionToken,
  path: string,
  completed: CompletedMention[],
): FileMentionSelection {
  const inserted = insertFileMention(value, token, path);
  const carried = reconcileCompletedMentions(value, inserted.value, completed, {
    start: token.start,
    end: token.end,
  });
  const next = inserted.completed;
  const kept = carried.filter((range) => {
    const overlaps = range.start < next.end && next.start < range.end;
    const duplicate =
      range.start === next.start && range.end === next.end && range.text === next.text;
    return !overlaps && !duplicate;
  });
  const seen = new Set<string>();
  const completedNext = [...kept, next]
    .filter((range) => {
      const key = `${range.start}:${range.end}:${range.text}`;
      if (seen.has(key)) return false;
      seen.add(key);
      return true;
    })
    .sort((a, b) => a.start - b.start || a.end - b.end);
  return { value: inserted.value, caret: inserted.caret, completed: completedNext };
}

/**
 * Reconcile completed mention ranges after an edit.
 *
 * Unchanged ranges before/after an edit are rebased, ranges intersected by an
 * edit or deletion are invalidated, and stale metadata is dropped. Inserting at
 * a range boundary before the mention shifts it; typing at its end leaves it
 * unchanged so ordinary text after a completed mention cannot reopen it.
 */
export function reconcileCompletedMentions(
  previousValue: string,
  nextValue: string,
  completed: CompletedMention[],
  edit?: TextEditRange,
): CompletedMention[] {
  if (completed.length === 0) return completed;
  if (nextValue.length === 0) return [];
  if (previousValue === nextValue) return completed;

  const delta = nextValue.length - previousValue.length;
  const usedStarts = new Set<number>();
  const next: CompletedMention[] = [];
  let changed = false;

  const hasEdit =
    edit &&
    Number.isInteger(edit.start) &&
    Number.isInteger(edit.end) &&
    edit.start >= 0 &&
    edit.end >= edit.start &&
    edit.end <= previousValue.length;

  for (const range of completed) {
    const length = range.end - range.start;
    if (
      range.start < 0 ||
      range.end > previousValue.length ||
      length <= 0 ||
      previousValue.slice(range.start, range.end) !== range.text
    ) {
      changed = true;
      continue;
    }

    if (hasEdit && edit) {
      let mapped: number | null = null;
      if (edit.start === edit.end) {
        if (edit.start <= range.start) mapped = range.start + delta;
        else if (edit.start < range.end) mapped = null;
        else mapped = range.start;
      } else if (edit.end <= range.start) {
        mapped = range.start + delta;
      } else if (edit.start >= range.end) {
        mapped = range.start;
      }

      if (
        mapped === null ||
        mapped < 0 ||
        mapped + length > nextValue.length ||
        usedStarts.has(mapped) ||
        nextValue.slice(mapped, mapped + length) !== range.text
      ) {
        changed = true;
        continue;
      }
      usedStarts.add(mapped);
      if (mapped !== range.start) changed = true;
      next.push({ ...range, start: mapped, end: mapped + length });
      continue;
    }

    const expected = range.start + delta;
    let best = -1;
    let bestDistance = Number.POSITIVE_INFINITY;
    for (
      let occurrence = nextValue.indexOf(range.text);
      occurrence !== -1;
      occurrence = nextValue.indexOf(range.text, occurrence + 1)
    ) {
      if (usedStarts.has(occurrence)) continue;
      const distance = Math.abs(occurrence - expected);
      if (distance < bestDistance) {
        best = occurrence;
        bestDistance = distance;
      }
    }

    if (best === -1) {
      changed = true;
      continue;
    }
    usedStarts.add(best);
    if (best !== range.start) changed = true;
    next.push({ ...range, start: best, end: best + length });
  }

  const sorted = next.sort((a, b) => a.start - b.start || a.end - b.end);
  return !changed && sorted.length === completed.length ? completed : sorted;
}

/**
 * Infer the previous-value edit range from a textarea change using the browser
 * input type/data and resulting caret, falling back to common prefix/suffix.
 * Used to bind mention reconciliation to the actual edit boundaries.
 */
export function inferTextEdit(
  previousValue: string,
  nextValue: string,
  selectionStart: number,
  inputType?: string,
  data?: string | null,
): TextEditRange | null {
  if (previousValue === nextValue) return null;
  const nextCaret = Math.min(Math.max(selectionStart, 0), nextValue.length);
  const delta = nextValue.length - previousValue.length;
  const type = inputType ?? '';

  if (type.startsWith('insert')) {
    const insertedLength = typeof data === 'string' ? data.length : delta >= 0 ? delta : null;
    if (insertedLength !== null && insertedLength >= 0) {
      const oldStart = nextCaret - insertedLength;
      const oldSelected = previousValue.length - nextValue.length + insertedLength;
      const oldEnd = oldStart + oldSelected;
      if (oldStart >= 0 && oldSelected >= 0 && oldEnd <= previousValue.length) {
        const insertedText = nextValue.slice(oldStart, oldStart + insertedLength);
        if (
          previousValue.slice(0, oldStart) + insertedText + previousValue.slice(oldEnd) ===
          nextValue
        ) {
          return { start: oldStart, end: oldEnd };
        }
      }
    }
  }

  if (type.startsWith('delete')) {
    const deletedLength = previousValue.length - nextValue.length;
    if (deletedLength > 0) {
      const oldStart = nextCaret;
      const oldEnd = oldStart + deletedLength;
      if (
        oldEnd <= previousValue.length &&
        previousValue.slice(0, oldStart) + previousValue.slice(oldEnd) === nextValue
      ) {
        return { start: oldStart, end: oldEnd };
      }
    }
  }

  let prefix = 0;
  while (
    prefix < previousValue.length &&
    prefix < nextValue.length &&
    previousValue[prefix] === nextValue[prefix]
  ) {
    prefix += 1;
  }
  let suffix = 0;
  while (
    suffix < previousValue.length - prefix &&
    suffix < nextValue.length - prefix &&
    previousValue[previousValue.length - 1 - suffix] === nextValue[nextValue.length - 1 - suffix]
  ) {
    suffix += 1;
  }
  return { start: prefix, end: previousValue.length - suffix };
}

export type SlashAction = 'next' | 'compact' | 'diff' | 'clear' | 'mode' | 'explain' | 'direct';

export interface SlashCommand {
  command: string;
  description: string;
  action: SlashAction;
  mode?: SessionMode;
}

export const SLASH_COMMANDS: SlashCommand[] = [
  {
    command: '/next',
    description: 'Run the next unchecked task in PLAN.md',
    action: 'next',
  },
  {
    command: '/compact',
    description: 'Summarize this chat into a new conversation',
    action: 'compact',
  },
  {
    command: '/explain',
    description: 'Explain a file, error or change in plain words (read-only)',
    action: 'explain',
  },
  {
    command: '/direct',
    description: 'Run once with the Executor directly, skipping planning',
    action: 'direct',
  },
  {
    command: '/diff',
    description: 'Open server files and the PLAN.md task list',
    action: 'diff',
  },
  {
    command: '/clear',
    description: 'Start a new session in this workspace',
    action: 'clear',
  },
  {
    command: '/build',
    description: 'Switch the message mode to Build',
    action: 'mode',
    mode: 'build',
  },
  {
    command: '/plan',
    description: 'Switch the message mode to Plan',
    action: 'mode',
    mode: 'plan',
  },
  {
    command: '/ask',
    description: 'Switch the message mode to Ask',
    action: 'mode',
    mode: 'ask',
  },
  {
    command: '/force',
    description: 'Switch the message mode to Force (multi-agent run)',
    action: 'mode',
    mode: 'force',
  },
];

export function findSlashQuery(value: string, caret: number): MentionToken | null {
  const end = Math.min(Math.max(caret, 0), value.length);
  const before = value.slice(0, end);
  if (!before.startsWith('/') || /\s/.test(before)) return null;
  return { start: 0, end, query: before.slice(1) };
}

export function filterSlashCommands(query: string, hasPlan = true): SlashCommand[] {
  const needle = query.trim().toLowerCase();
  return SLASH_COMMANDS.filter(
    (entry) => (hasPlan || entry.action !== 'next') && entry.command.slice(1).startsWith(needle),
  );
}

export const SHELL_DISABLED_MESSAGE =
  'Commands are turned off for this server. Remove the ! command and use the file tools instead.';

export function shellDisabledSubmissionError(
  value: string,
  runCommandEnabled: boolean,
): string | null {
  if (runCommandEnabled) return null;
  return value.trimStart().startsWith('!') ? SHELL_DISABLED_MESSAGE : null;
}

/** Honest submission guard for the effective shell state (deployment + mode/permission). */
export function shellSubmissionError(
  value: string,
  shell: { available: boolean; reason: string | null; label: string },
): string | null {
  if (!value.trimStart().startsWith('!') || shell.available) return null;
  if (shell.reason === 'deployment') return SHELL_DISABLED_MESSAGE;
  if (shell.reason === 'unknown') {
    return 'Could not check whether commands are allowed. Try again when the server is reachable, or remove the ! command.';
  }
  if (shell.reason === 'permission') {
    return 'Commands are blocked in read-only mode. Switch to a writable permission to use ! commands.';
  }
  return `Commands are blocked in this mode (${shell.label}). Switch to Build to use ! commands.`;
}
