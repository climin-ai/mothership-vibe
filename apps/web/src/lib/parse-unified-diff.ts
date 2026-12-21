import type { FileDiffLine } from '@/components/agents/file-diff';

/**
 * Turn a unified diff into per-file beUI `FileDiff` line arrays (C2 wiring:
 * DiffViewerCard / TurnDiffCard render beUI FileDiff). Only counts and code
 * lines are read — the diff text itself is all that ever appears.
 */
export interface ParsedDiffFile {
  /** The `b/` side path from `diff --git a/X b/Y` (or the raw path). */
  path: string;
  lines: FileDiffLine[];
}

const HUNK_HEADER = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/;

/** Parse one hunk header plus its lines into FileDiff lines with numbers. */
export function hunkLinesToDiffLines(
  header: string,
  lines: Array<{ kind: 'add' | 'del' | 'context' | string; text: string }>,
): FileDiffLine[] {
  const match = HUNK_HEADER.exec(header.trim());
  let oldLine = match ? Number(match[1]) : undefined;
  let newLine = match ? Number(match[2]) : undefined;
  return lines.map((line, index) => {
    const parsed: FileDiffLine = {
      id: `l${index}-${line.kind}-${line.text.length}`,
      content: line.text,
      type: line.kind === 'add' ? 'added' : line.kind === 'del' ? 'removed' : 'context',
    };
    if (line.kind !== 'add' && oldLine !== undefined) parsed.oldLine = oldLine;
    if (line.kind !== 'del' && newLine !== undefined) parsed.newLine = newLine;
    if (line.kind !== 'add' && oldLine !== undefined) oldLine += 1;
    if (line.kind !== 'del' && newLine !== undefined) newLine += 1;
    return parsed;
  });
}

/** Parse a raw `git diff` unified string into per-file FileDiff lines. */
export function parseUnifiedDiff(diff: string): ParsedDiffFile[] {
  const files: ParsedDiffFile[] = [];
  let current: ParsedDiffFile | null = null;
  let oldLine: number | undefined;
  let newLine: number | undefined;
  let sequence = 0;

  for (const raw of diff.split('\n')) {
    if (raw.startsWith('diff --git')) {
      current = { path: diffGitPath(raw), lines: [] };
      files.push(current);
      oldLine = undefined;
      newLine = undefined;
      continue;
    }
    if (!current) continue;
    const hunk = HUNK_HEADER.exec(raw);
    if (hunk) {
      oldLine = Number(hunk[1]);
      newLine = Number(hunk[2]);
      continue;
    }
    if (oldLine === undefined || newLine === undefined) continue; // file header lines
    if (raw.startsWith('@@')) continue;
    if (raw.startsWith('+')) {
      current.lines.push({
        id: `p${sequence++}`,
        type: 'added',
        newLine: newLine++,
        content: raw.slice(1),
      });
    } else if (raw.startsWith('-')) {
      current.lines.push({
        id: `p${sequence++}`,
        type: 'removed',
        oldLine: oldLine++,
        content: raw.slice(1),
      });
    } else if (raw.startsWith('\\')) {
      // "\ No newline at end of file" — not a code line.
    } else {
      current.lines.push({
        id: `p${sequence++}`,
        type: 'context',
        oldLine: oldLine++,
        newLine: newLine++,
        content: raw.startsWith(' ') ? raw.slice(1) : raw,
      });
    }
  }
  return files.filter((file) => file.lines.length > 0);
}

/** `diff --git a/src/x.ts b/src/x.ts` → `src/x.ts`. */
function diffGitPath(line: string): string {
  const match = / b\/(.+)$/.exec(line.trim());
  return match ? match[1]! : line;
}
