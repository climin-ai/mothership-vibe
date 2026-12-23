/**
 * VB-3 preview helpers: plain-text error detection and the one-click
 * "Fix this error" prompt sent to the agent.
 */
const PREVIEW_FIX_LINE_LIMIT = 60;

const ERROR_LINE_PATTERN =
  /\b(error|err!|exception|traceback|fatal|failed|failure|cannot find module|eaddrinuse|syntaxerror|typeerror|referenceerror|modulenotfounderror|importerror)\b/i;

/** True when a log line looks like an error worth highlighting. */
export function isPreviewErrorLine(line: string): boolean {
  return ERROR_LINE_PATTERN.test(line);
}

/**
 * Build the short instruction + last log lines that "Fix this error" queues
 * to the active session. Code fences inside logs are neutralized so they do
 * not break the prompt block.
 */
export function buildPreviewFixPrompt(logs: string[]): string {
  const tail = logs.slice(-PREVIEW_FIX_LINE_LIMIT).map((line) => line.replace(/```/g, "'''"));
  return [
    'The app preview failed. Fix this error:',
    '',
    '```',
    ...tail,
    '```',
    '',
    'Update the code so the app starts and runs cleanly.',
  ].join('\n');
}
