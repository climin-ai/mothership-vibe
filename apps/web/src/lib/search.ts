/**
 * P3.9: helpers for message full-text search results.
 *
 * The Go side returns FTS5 snippets with matched terms wrapped in square
 * brackets (`Add a [retry] helper`, docs/API.md §6.10). The rail renders those
 * spans as highlighted <mark> elements.
 */
export interface SnippetSegment {
  text: string;
  /** True when this segment is a matched term. */
  match: boolean;
}

const HIGHLIGHT = /\[([^[\]]+)\]/g;

/**
 * Splits a snippet into plain and highlighted segments. Brackets without a
 * matching partner (or empty `[]`) stay part of the plain text.
 */
export function splitSnippet(snippet: string): SnippetSegment[] {
  const segments: SnippetSegment[] = [];
  let last = 0;
  for (const found of snippet.matchAll(HIGHLIGHT)) {
    const start = found.index ?? 0;
    if (start > last) segments.push({ text: snippet.slice(last, start), match: false });
    segments.push({ text: found[1]!, match: true });
    last = start + found[0].length;
  }
  if (last < snippet.length) segments.push({ text: snippet.slice(last), match: false });
  return segments;
}
