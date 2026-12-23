/**
 * VB-9 Explain mode helpers: the `/explain` composer command and the
 * beginner-friendly prompts sent for files, errors, diffs and pasted text.
 * Every explain turn is sent with `explain: true`, which makes Go enforce
 * read-only permissions and adds the plain-language system guidance.
 */
export const EXPLAIN_COMMAND = '/explain';
const EXPLAIN_LOG_LINE_LIMIT = 60;
const EXPLAIN_TEXT_LIMIT = 20000;

export interface ExplainCommand {
  target: string;
}

/** Parse `/explain <target>` (case-insensitive; empty target allowed). */
export function parseExplainCommand(value: string): ExplainCommand | null {
  const trimmed = value.trim();
  const match = /^\/explain(?:\s+([\s\S]*))?$/i.exec(trimmed);
  if (!match) return null;
  return { target: (match[1] ?? '').trim() };
}

/** True for a likely workspace file path (`src/app.ts`, `@README.md`). */
export function isPathLikeExplainTarget(target: string): boolean {
  const value = target.trim().replace(/^@/, '');
  if (!value || /\s/.test(value)) return false;
  if (!/[./]/.test(value)) return false;
  return /^[A-Za-z0-9._@/-]+$/.test(value) && !value.startsWith('/') && !value.includes('..');
}

function plainStyleLines(): string[] {
  return [
    'Keep it short and use plain words. Avoid jargon; if a technical term is unavoidable, explain it in a few words.',
    'Give one short everyday analogy for how it works.',
    'At the end, offer a deeper explanation if I want one.',
    'Do not change any files or run commands.',
  ];
}

export function buildExplainFilePrompt(path: string): string {
  const clean = path.trim().replace(/^@/, '');
  return [
    `Explain the file \`${clean}\` for a beginner.`,
    '',
    `Use read_file to inspect \`${clean}\` first. Say in one or two plain sentences what it does and why it matters in this project.`,
    ...plainStyleLines(),
  ].join('\n');
}

export function buildExplainErrorPrompt(logsOrText: string[] | string): string {
  const lines = Array.isArray(logsOrText)
    ? logsOrText.slice(-EXPLAIN_LOG_LINE_LIMIT)
    : logsOrText.split('\n').slice(-EXPLAIN_LOG_LINE_LIMIT);
  const body = lines.map((line) => line.replace(/```/g, "'''")).join('\n').trim();
  return [
    'Explain this error for a beginner:',
    '',
    '```',
    body || '(no error text was captured)',
    '```',
    '',
    'Say in plain words what the error means, why it probably happened, and what to check next.',
    ...plainStyleLines(),
  ].join('\n');
}

export interface ExplainDiffFile {
  path: string;
  additions?: number;
  deletions?: number;
  status?: string;
}

export function buildExplainDiffPrompt(files: ExplainDiffFile[]): string {
  const lines = files.slice(0, 40).map((file) => {
    const counts =
      file.additions !== undefined || file.deletions !== undefined
        ? ` (${file.additions ?? 0} added, ${file.deletions ?? 0} removed)`
        : '';
    const status = file.status ? ` [${file.status}]` : '';
    return `- ${file.path}${status}${counts}`;
  });
  return [
    'Explain this diff for a beginner.',
    '',
    files.length > 0 ? 'Files changed:' : 'Files changed: (the current working-tree changes)',
    ...(lines.length > 0 ? lines : []),
    '',
    'Explain in plain words what changed and why it matters. Use git_diff if you need the details.',
    ...plainStyleLines(),
  ].join('\n');
}

export function buildExplainTextPrompt(text: string): string {
  const trimmed = text.trim();
  const clipped =
    trimmed.length > EXPLAIN_TEXT_LIMIT
      ? `${trimmed.slice(0, EXPLAIN_TEXT_LIMIT)}\n[truncated]`
      : trimmed;
  const safe = clipped.replace(/```/g, "'''");
  return [
    'Explain this for a beginner:',
    '',
    '```',
    safe || '(nothing was provided)',
    '```',
    '',
    ...plainStyleLines(),
  ].join('\n');
}

/** Turn the argument of `/explain` into a beginner explanation prompt. */
export function buildExplainCommandPrompt(
  target: string,
  sessionKind?: string | null,
): string {
  const value = target.trim();
  if (!value) return '';
  if (isPathLikeExplainTarget(value) && sessionKind !== 'chat') {
    return buildExplainFilePrompt(value);
  }
  return buildExplainTextPrompt(value);
}
