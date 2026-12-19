/**
 * Zero-dependency Markdown parser for assistant messages.
 *
 * It produces a small typed AST and never interprets raw HTML; the renderer
 * emits React text nodes, so `<script>` and other markup stay escaped text.
 */

export type MarkdownAlign = 'start' | 'center' | 'end';

export type MarkdownInline =
  | { type: 'text'; text: string }
  | { type: 'bold'; children: MarkdownInline[] }
  | { type: 'italic'; children: MarkdownInline[] }
  | { type: 'code'; text: string };

export type MarkdownBlock =
  | { type: 'heading'; level: 1 | 2 | 3; children: MarkdownInline[] }
  | { type: 'paragraph'; children: MarkdownInline[] }
  | { type: 'code'; language: string | null; code: string }
  | { type: 'list'; ordered: boolean; items: MarkdownInline[][] }
  | { type: 'hr' }
  | {
      type: 'table';
      align: MarkdownAlign[];
      headers: MarkdownInline[][];
      rows: MarkdownInline[][][];
    };

function flushText(nodes: MarkdownInline[], text: string): void {
  if (text.length > 0) nodes.push({ type: 'text', text });
}

/** Parse inline formatting: `code`, **bold**, *italic*. Raw HTML stays text. */
export function parseMarkdownInline(input: string): MarkdownInline[] {
  const nodes: MarkdownInline[] = [];
  let buffer = '';
  let index = 0;

  while (index < input.length) {
    const char = input[index];

    if (char === '`') {
      const end = input.indexOf('`', index + 1);
      if (end !== -1) {
        flushText(nodes, buffer);
        buffer = '';
        nodes.push({ type: 'code', text: input.slice(index + 1, end) });
        index = end + 1;
        continue;
      }
    }

    if (input.startsWith('**', index)) {
      const end = input.indexOf('**', index + 2);
      if (end > index + 2) {
        flushText(nodes, buffer);
        buffer = '';
        nodes.push({ type: 'bold', children: parseMarkdownInline(input.slice(index + 2, end)) });
        index = end + 2;
        continue;
      }
    }

    if (char === '*') {
      let end = input.indexOf('*', index + 1);
      while (end !== -1 && (input[end + 1] === '*' || input[end - 1] === '*')) {
        end = input.indexOf('*', end + 1);
      }
      if (end > index + 1) {
        flushText(nodes, buffer);
        buffer = '';
        nodes.push({ type: 'italic', children: parseMarkdownInline(input.slice(index + 1, end)) });
        index = end + 1;
        continue;
      }
    }

    buffer += char;
    index += 1;
  }

  flushText(nodes, buffer);
  return nodes;
}

function splitTableRow(line: string): string[] {
  let trimmed = line.trim();
  if (trimmed.startsWith('|')) trimmed = trimmed.slice(1);
  if (trimmed.endsWith('|')) trimmed = trimmed.slice(0, -1);
  return trimmed.split('|').map((cell) => cell.trim());
}

function isTableSeparator(line: string): boolean {
  if (!line.includes('-')) return false;
  const cells = splitTableRow(line);
  return cells.length > 0 && cells.every((cell) => /^:?-{3,}:?$/.test(cell));
}

function isTableStart(lines: string[], index: number): boolean {
  const header = lines[index] ?? '';
  const separator = lines[index + 1] ?? '';
  return header.includes('|') && isTableSeparator(separator);
}

function parseAlign(cell: string): MarkdownAlign {
  const trimmed = cell.trim();
  if (trimmed.startsWith(':') && trimmed.endsWith(':')) return 'center';
  if (trimmed.endsWith(':')) return 'end';
  return 'start';
}

interface OpeningFence {
  char: '`' | '~';
  length: number;
  language: string | null;
}

function parseOpeningFence(line: string): OpeningFence | null {
  const match = /^\s*(`{3,}|~{3,})(.*)$/.exec(line);
  if (!match?.[1]) return null;
  const marker = match[1];
  const language = match[2]?.trim().split(/\s+/)[0] || null;
  return { char: marker[0] as '`' | '~', length: marker.length, language };
}

function isFence(line: string): boolean {
  return parseOpeningFence(line) !== null;
}

/** Length of a bare closing fence line for the given marker character. */
function bareFenceLength(line: string, char: '`' | '~'): number | null {
  const pattern = char === '`' ? /^\s*(`{3,})\s*$/ : /^\s*(~{3,})\s*$/;
  const match = pattern.exec(line);
  return match?.[1]?.length ?? null;
}

function isClosingFence(line: string, char: '`' | '~', minLength: number): boolean {
  const length = bareFenceLength(line, char);
  return length !== null && length >= minLength;
}

function isHeading(line: string): boolean {
  return /^#{1,3}\s+/.test(line);
}

function isHr(line: string): boolean {
  return /^\s*(?:---+|\*\*\*+|___+)\s*$/.test(line);
}

function isBullet(line: string): boolean {
  return /^\s*[-*+]\s+/.test(line);
}

function isOrdered(line: string): boolean {
  return /^\s*\d+[.)]\s+/.test(line);
}

function startsBlock(lines: string[], index: number): boolean {
  const line = lines[index] ?? '';
  return (
    isFence(line) ||
    isHeading(line) ||
    isHr(line) ||
    isBullet(line) ||
    isOrdered(line) ||
    isTableStart(lines, index)
  );
}

export function parseMarkdown(markdown: string): MarkdownBlock[] {
  const lines = markdown.replace(/\r\n?/g, '\n').split('\n');
  const blocks: MarkdownBlock[] = [];
  let index = 0;

  while (index < lines.length) {
    const line = lines[index] ?? '';

    if (line.trim().length === 0) {
      index += 1;
      continue;
    }

    const fence = parseOpeningFence(line);
    if (fence) {
      index += 1;
      const codeLines: string[] = [];
      let nestedDepth = 0;
      const nestedTripleBackticks = fence.char === '`' && fence.length === 3;

      while (index < lines.length) {
        const current = lines[index] ?? '';

        if (nestedTripleBackticks) {
          // Assistant Markdown often wraps an inner fenced example inside a
          // triple-backtick block. Treat an interior opening fence with an info
          // string as nested content until its matching bare closing fence, so
          // the outer block stays intact.
          const nestedOpening = parseOpeningFence(current);
          if (
            nestedOpening &&
            nestedOpening.char === '`' &&
            nestedOpening.length >= 3 &&
            nestedOpening.language !== null
          ) {
            nestedDepth += 1;
            codeLines.push(current);
            index += 1;
            continue;
          }

          const bareLength = bareFenceLength(current, '`');
          if (bareLength !== null) {
            if (nestedDepth > 0) {
              nestedDepth -= 1;
              codeLines.push(current);
              index += 1;
              continue;
            }
            if (bareLength >= fence.length) {
              index += 1;
              break;
            }
          }

          codeLines.push(current);
          index += 1;
          continue;
        }

        if (isClosingFence(current, fence.char, fence.length)) {
          index += 1;
          break;
        }

        codeLines.push(current);
        index += 1;
      }

      blocks.push({ type: 'code', language: fence.language, code: codeLines.join('\n') });
      continue;
    }

    const heading = /^(#{1,3})\s+(.+?)\s*#*\s*$/.exec(line);
    if (heading?.[1] && heading[2]) {
      const level = Math.min(heading[1].length, 3) as 1 | 2 | 3;
      blocks.push({
        type: 'heading',
        level,
        children: parseMarkdownInline(heading[2].trim()),
      });
      index += 1;
      continue;
    }

    if (isHr(line)) {
      blocks.push({ type: 'hr' });
      index += 1;
      continue;
    }

    if (isTableStart(lines, index)) {
      const headerCells = splitTableRow(line);
      const separatorCells = splitTableRow(lines[index + 1] ?? '');
      const align = headerCells.map((_, cellIndex) =>
        parseAlign(separatorCells[cellIndex] ?? '---'),
      );
      index += 2;

      const rows: MarkdownInline[][][] = [];
      while (index < lines.length) {
        const rowLine = lines[index] ?? '';
        if (rowLine.trim().length === 0 || !rowLine.includes('|')) break;
        const cells = splitTableRow(rowLine);
        const normalized = headerCells.map((_, cellIndex) => cells[cellIndex] ?? '');
        rows.push(normalized.map((cell) => parseMarkdownInline(cell)));
        index += 1;
      }

      blocks.push({
        type: 'table',
        align,
        headers: headerCells.map((cell) => parseMarkdownInline(cell)),
        rows,
      });
      continue;
    }

    const bullet = /^\s*[-*+]\s+(.+)$/.exec(line);
    const ordered = /^\s*\d+[.)]\s+(.+)$/.exec(line);
    if (bullet || ordered) {
      const isOrderedList = Boolean(ordered);
      const items: MarkdownInline[][] = [];
      const matcher = isOrderedList ? /^\s*\d+[.)]\s+(.+)$/ : /^\s*[-*+]\s+(.+)$/;

      while (index < lines.length) {
        const item = matcher.exec(lines[index] ?? '');
        if (!item?.[1]) break;
        items.push(parseMarkdownInline(item[1].trim()));
        index += 1;
      }

      blocks.push({ type: 'list', ordered: isOrderedList, items });
      continue;
    }

    const paragraphLines: string[] = [];
    while (index < lines.length) {
      const current = lines[index] ?? '';
      if (current.trim().length === 0) break;
      if (paragraphLines.length > 0 && startsBlock(lines, index)) break;
      paragraphLines.push(current.trim());
      index += 1;
    }
    blocks.push({
      type: 'paragraph',
      children: parseMarkdownInline(paragraphLines.join('\n')),
    });
  }

  return blocks;
}
