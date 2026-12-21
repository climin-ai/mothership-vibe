/**
 * Parsing and formatting for `data-compact` SSE chunks emitted by POST /chat
 * (docs/API.md §7.1):
 * - `compact_recommended`: pre-flight estimate crossed the compaction threshold
 * - `auto_compacted`: orchestrator summarized history mid-run
 */

export type CompactEventKind = 'compact_recommended' | 'auto_compacted';

export interface CompactEvent {
  event: CompactEventKind;
  contextTokens: number;
  contextLimit: number;
  summary?: string;
}

function asNonNegativeInt(value: unknown): number | null {
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) {
    return null;
  }
  return Math.floor(value);
}

/**
 * Parse an AI SDK `data-compact` chunk (from `useChat`'s `onData` callback or a
 * message part). Returns `null` for any other chunk type or malformed payload.
 */
export function readCompactEvent(part: { type?: unknown; data?: unknown }): CompactEvent | null {
  if (part.type !== 'data-compact') return null;
  if (typeof part.data !== 'object' || part.data === null || Array.isArray(part.data)) {
    return null;
  }
  const record = part.data as Record<string, unknown>;
  const event = record.event;
  if (event !== 'compact_recommended' && event !== 'auto_compacted') {
    return null;
  }
  const contextTokens = asNonNegativeInt(record.context_tokens);
  const contextLimit = asNonNegativeInt(record.context_limit);
  if (contextTokens === null || contextLimit === null) {
    return null;
  }
  const summary =
    typeof record.summary === 'string' && record.summary.trim().length > 0
      ? record.summary.trim()
      : undefined;
  return {
    event,
    contextTokens,
    contextLimit,
    ...(summary ? { summary } : {}),
  };
}

function formatTokenCount(count: number): string {
  if (count >= 1000) {
    const k = count / 1000;
    return `${k >= 10 ? Math.round(k) : Number(k.toFixed(1))}k`;
  }
  return String(count);
}

/** Format a concise, user-facing sentence for a `data-compact` event. */
export function formatCompactNotice(info: CompactEvent): string {
  const usage =
    info.contextLimit > 0
      ? `${formatTokenCount(info.contextTokens)} / ${formatTokenCount(info.contextLimit)} tokens`
      : `${formatTokenCount(info.contextTokens)} tokens`;
  if (info.event === 'auto_compacted') {
    return `Conversation auto-compacted at ${usage}.`;
  }
  return `Context is nearing the limit (${usage}). Summarize to continue cleanly.`;
}

export interface CitationData {
  id: string;
  url: string;
  title: string;
  snippet?: string;
}

/**
 * Parse a `data-citation` chunk emitted from native `/v1/messages` streams or
 * persisted in `parts_json`. Returns `null` when malformed or lacking a valid
 * http(s) URL (or cited text fallback).
 */
export function readCitationPart(
  part: { type?: unknown; data?: unknown },
  fallbackId: string,
): CitationData | null {
  if (part.type !== 'data-citation') return null;
  if (typeof part.data !== 'object' || part.data === null || Array.isArray(part.data)) {
    return null;
  }
  const record = part.data as Record<string, unknown>;
  const rawUrl = typeof record.url === 'string' ? record.url.trim() : '';
  const citedText = typeof record.cited_text === 'string' ? record.cited_text.trim() : '';
  const rawTitle =
    (typeof record.title === 'string' && record.title.trim()) ||
    (typeof record.document_title === 'string' && record.document_title.trim()) ||
    rawUrl ||
    'Source';
  if (!rawUrl && !citedText) return null;
  let safeUrl = '';
  if (rawUrl) {
    try {
      const parsed = new URL(rawUrl);
      if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
        safeUrl = parsed.toString();
      }
    } catch {
      safeUrl = '';
    }
  }
  if (!safeUrl) return null;
  return {
    id: fallbackId,
    url: safeUrl,
    title: rawTitle,
    ...(citedText ? { snippet: citedText } : {}),
  };
}
