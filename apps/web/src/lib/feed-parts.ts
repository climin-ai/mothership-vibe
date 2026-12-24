import type { UIMessage } from 'ai';
import { readAttachmentReference } from '@/lib/attachment-cards';
import { readCitationPart, readCompactEvent } from '@/lib/compact-events';

/**
 * R2: whether a message part renders anything visible in the feed.
 *
 * A failed run can leave an assistant message with an empty text part and no
 * tool call; skipping it prevents an orphan "Mothership" label row.
 */
export function isRenderableFeedPart(part: UIMessage['parts'][number]): boolean {
  const type = (part as { type?: unknown }).type;

  if (type === 'text') {
    const text = (part as { text?: unknown }).text;
    return typeof text === 'string' && text.trim().length > 0;
  }

  if (type === 'data-attachment') {
    return readAttachmentReference(part as { type?: string; data?: unknown }) !== null;
  }

  if (type === 'data-compact') {
    const compact = readCompactEvent(part as { type?: unknown; data?: unknown });
    return compact !== null && compact.event === 'auto_compacted';
  }

  if (type === 'data-citation') {
    return readCitationPart(part as { type?: unknown; data?: unknown }, 'cit-check') !== null;
  }

  if (
    type === 'data-approval' ||
    type === 'data-approval-request' ||
    type === 'data-question' ||
    type === 'data-budget' ||
    type === 'data-continue' ||
    type === 'data-brief' ||
    type === 'data-fallback' ||
    type === 'data-report' ||
    type === 'data-review' ||
    type === 'data-lesson'
  ) {
    return true;
  }
  return typeof type === 'string' && type.startsWith('tool-');
}

export function hasRenderableParts(parts: UIMessage['parts']): boolean {
  return parts.some(isRenderableFeedPart);
}

/** Drop assistant placeholders that have nothing to render; keep user turns. */
export function visibleFeedMessages(messages: UIMessage[], liveMessageId?: string): UIMessage[] {
  return messages.filter(
    (message) =>
      message.role !== 'assistant' ||
      hasRenderableParts(message.parts) ||
      (message.id === liveMessageId && message.parts.some((part) => part.type === 'reasoning')),
  );
}

type FeedPart = UIMessage['parts'][number];

interface ToolLikePart {
  type: string;
  state?: unknown;
  input?: unknown;
  output?: unknown;
}

export interface FeedPartEntry {
  kind: 'part';
  part: FeedPart;
  index: number;
}

export interface FeedToolGroupEntry {
  kind: 'tool-group';
  parts: FeedPart[];
  startIndex: number;
}

export type FeedGroupEntry = FeedPartEntry | FeedToolGroupEntry;

const READ_ONLY_TOOL_TYPES = new Set([
  'tool-read_file',
  'tool-list_files',
  'tool-search_code',
  'tool-web_fetch',
]);

function asToolLikePart(part: FeedPart): ToolLikePart | null {
  if (typeof part !== 'object' || part === null) return null;
  const type = (part as { type?: unknown }).type;
  if (typeof type !== 'string' || !type.startsWith('tool-')) return null;
  return part as unknown as ToolLikePart;
}

/**
 * G6: only completed, clean read-only tool calls can join a collapsed batch.
 * Running, failed, blocked, truncated, mutating and non-tool parts always stay
 * as individual entries in their original order.
 */
export function isGroupableReadOnlyToolPart(part: FeedPart): boolean {
  const tool = asToolLikePart(part);
  if (!tool || !READ_ONLY_TOOL_TYPES.has(tool.type)) return false;
  if (tool.state !== 'output-available') return false;

  const output = tool.output;
  if (typeof output !== 'object' || output === null || Array.isArray(output)) return false;
  const record = output as Record<string, unknown>;
  return !record.blocked && !record.truncated && record.ok !== false;
}

/**
 * G6: group consecutive clean read-only tool calls (>= 2) so exploration reads
 * as one quiet, expandable batch instead of a wall of trace rows.
 */
export function groupMessageParts(parts: UIMessage['parts']): FeedGroupEntry[] {
  const groups: FeedGroupEntry[] = [];
  let index = 0;

  while (index < parts.length) {
    const part = parts[index] as FeedPart;

    if (!isGroupableReadOnlyToolPart(part)) {
      groups.push({ kind: 'part', part, index });
      index += 1;
      continue;
    }

    let end = index + 1;
    while (end < parts.length && isGroupableReadOnlyToolPart(parts[end] as FeedPart)) {
      end += 1;
    }

    const run = parts.slice(index, end) as FeedPart[];
    if (run.length >= 2) {
      groups.push({ kind: 'tool-group', parts: run, startIndex: index });
    } else {
      groups.push({ kind: 'part', part, index });
    }
    index = end;
  }

  return groups;
}

/** G6: human summary for a collapsed read-only batch. */
export function summarizeToolGroup(parts: ReadonlyArray<FeedPart>): string {
  const readCount = parts.filter((part) => asToolLikePart(part)?.type === 'tool-read_file').length;
  const exploreCount = parts.length - readCount;

  if (exploreCount === 0) {
    return `Read ${readCount} ${readCount === 1 ? 'file' : 'files'}`;
  }
  if (readCount === 0) {
    return `Explored ${exploreCount} ${exploreCount === 1 ? 'file & search' : 'files & searches'}`;
  }
  return `Explored ${parts.length} ${parts.length === 1 ? 'file & search' : 'files & searches'}`;
}
