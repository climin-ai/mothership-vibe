/**
 * D1: a refused run arrives as the API error envelope serialised into the
 * transport's `Error.message` — `{"error":{"code":"CONFLICT","message":"…"}}`.
 * The operator should read the sentence, not the JSON.
 */
export function readableRunError(caught: unknown): string {
  const fallback = 'Check the API key and try again.';

  if (!(caught instanceof Error)) return fallback;

  try {
    const parsed = JSON.parse(caught.message) as { error?: { message?: unknown } };
    const message = parsed?.error?.message;

    if (typeof message === 'string' && message.trim().length > 0) return message;
  } catch {
    // Not JSON — the message is already human-readable.
  }

  return caught.message;
}
