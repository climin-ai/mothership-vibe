/**
 * VB-1/VB-2: the Vibe prompt asks the model to end a turn with a fixed
 * `--- summary ---` or `--- plan ---` block. Go lifts those blocks into
 * `data-summary` / `data-plan` chunks and strips them from the persisted
 * message, but the live stream still carries the raw text deltas. Hide the
 * trailing block in the feed so raw JSON/summary syntax never flashes while
 * streaming; the dedicated cards render the parsed data instead.
 */
const VIBE_CONTROL_BLOCK_RE = /(?:^|\r?\n)[ \t]*--- (?:plan|summary) ---(?=\s|$)/;

export function stripVibeControlBlocks(text: string): string {
  if (!text) return text;
  const match = VIBE_CONTROL_BLOCK_RE.exec(text);
  if (!match) return text;
  return text.slice(0, match.index).replace(/[ \t\r\n]+$/, '');
}
