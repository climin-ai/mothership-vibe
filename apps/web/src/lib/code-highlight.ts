/**
 * G5 — tiny zero-dependency syntax tokenizer for fenced code blocks.
 *
 * Returns React-friendly tokens (never HTML strings); the renderer maps token
 * kinds onto approved DESIGN.md colour tokens only.
 */
export type CodeTokenKind = 'plain' | 'keyword' | 'string' | 'number' | 'comment';

export interface CodeToken {
  kind: CodeTokenKind;
  text: string;
}

export interface CodeLine {
  number: number;
  tokens: CodeToken[];
}

const KEYWORDS = new Set([
  'as',
  'async',
  'await',
  'break',
  'case',
  'catch',
  'class',
  'const',
  'continue',
  'def',
  'default',
  'delete',
  'do',
  'else',
  'enum',
  'export',
  'extends',
  'false',
  'finally',
  'for',
  'from',
  'function',
  'if',
  'implements',
  'import',
  'in',
  'instanceof',
  'interface',
  'let',
  'new',
  'null',
  'of',
  'package',
  'pass',
  'private',
  'protected',
  'public',
  'raise',
  'return',
  'static',
  'super',
  'switch',
  'this',
  'throw',
  'true',
  'try',
  'type',
  'typeof',
  'undefined',
  'var',
  'void',
  'while',
  'with',
  'yield',
  'fn',
  'func',
  'struct',
  'impl',
  'match',
  'mut',
  'pub',
  'use',
  'mod',
  'package',
  'go',
  'defer',
  'select',
  'chan',
  'map',
  'range',
]);

export function tokenClass(kind: CodeTokenKind): string {
  switch (kind) {
    case 'keyword':
      return 'text-primary-text';
    case 'string':
      return 'text-success-text';
    case 'number':
      return 'text-warning-text';
    case 'comment':
      return 'text-muted-foreground';
    default:
      return 'text-foreground';
  }
}

function isIdentStart(char: string): boolean {
  return /[A-Za-z_$]/.test(char);
}

function isIdentPart(char: string): boolean {
  return /[A-Za-z0-9_$]/.test(char);
}

function tokenizeLine(
  line: string,
  language: string | null,
  state: { inBlockComment: boolean },
): CodeToken[] {
  const tokens: CodeToken[] = [];
  const push = (kind: CodeTokenKind, text: string): void => {
    if (text.length === 0) return;
    const last = tokens[tokens.length - 1];
    if (last && last.kind === kind) last.text += text;
    else tokens.push({ kind, text });
  };

  const hashComment =
    language === 'py' || language === 'python' || language === 'sh' || language === 'bash';
  let index = 0;

  while (index < line.length) {
    if (state.inBlockComment) {
      const end = line.indexOf('*/', index);
      if (end === -1) {
        push('comment', line.slice(index));
        return tokens;
      }
      push('comment', line.slice(index, end + 2));
      index = end + 2;
      state.inBlockComment = false;
      continue;
    }

    const char = line[index] ?? '';
    const rest = line.slice(index);

    if (rest.startsWith('//') || (hashComment && char === '#')) {
      push('comment', rest);
      break;
    }

    if (rest.startsWith('/*')) {
      const end = rest.indexOf('*/');
      if (end === -1) {
        push('comment', rest);
        state.inBlockComment = true;
        break;
      }
      push('comment', rest.slice(0, end + 2));
      index += end + 2;
      continue;
    }

    if (char === '"' || char === "'" || char === '`') {
      let end = index + 1;
      let escaped = false;
      while (end < line.length) {
        const next = line[end] ?? '';
        if (escaped) {
          escaped = false;
        } else if (next === '\\') {
          escaped = true;
        } else if (next === char) {
          end += 1;
          break;
        }
        end += 1;
      }
      push('string', line.slice(index, end));
      index = end;
      continue;
    }

    if (/[0-9]/.test(char)) {
      let end = index + 1;
      while (end < line.length && /[0-9._xXa-fA-F]/.test(line[end] ?? '')) end += 1;
      push('number', line.slice(index, end));
      index = end;
      continue;
    }

    if (isIdentStart(char)) {
      let end = index + 1;
      while (end < line.length && isIdentPart(line[end] ?? '')) end += 1;
      const word = line.slice(index, end);
      push(KEYWORDS.has(word) ? 'keyword' : 'plain', word);
      index = end;
      continue;
    }

    push('plain', char);
    index += 1;
  }

  return tokens;
}

export function tokenizeCode(code: string, language: string | null = null): CodeLine[] {
  const normalizedLanguage = language?.trim().toLowerCase() ?? null;
  const state = { inBlockComment: false };
  const lines = code.replace(/\r\n?/g, '\n').split('\n');
  return lines.map((line, index) => ({
    number: index + 1,
    tokens: tokenizeLine(line, normalizedLanguage, state),
  }));
}
