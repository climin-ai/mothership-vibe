import { clsx, type ClassValue } from 'clsx';
import { extendTailwindMerge } from 'tailwind-merge';

// The project type scale shares Tailwind's text-* prefix with foreground colors.
const twMerge = extendTailwindMerge({
  extend: {
    classGroups: {
      'font-size': [{ text: ['display', 'title', 'body', 'ui', 'micro', 'code'] }],
    },
  },
});

/** Merge conditional class names with Tailwind conflict resolution. */
export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs));
}

const integerFormatter = new Intl.NumberFormat('en-US');

/** `578785` → `578,785`. Used by the Usage & History drawer. */
export function formatCount(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—';
  return integerFormatter.format(Math.round(value));
}

/** `1284.5` → `1,284 tokens/s`. */
export function formatTokensPerSecond(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value) || value <= 0) {
    return '— tokens/s';
  }
  return `${integerFormatter.format(Math.round(value))} tokens/s`;
}

/** `0.042` → `$0.0420`. Sub-cent costs stay legible. */
export function formatUsd(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—';
  if (value > 0 && value < 0.01) return `$${value.toFixed(4)}`;
  return `$${value.toFixed(2)}`;
}

/**
 * D6: a reported cost, or the word for its absence.
 *
 * `null` means no price is known for this model — which is not the same fact as
 * a free run. A genuine zero still renders as `$0.00`.
 */
export function formatCost(value: number | null | undefined): string {
  return value === null || value === undefined ? 'unavailable' : formatUsd(value);
}

/** `12400000000` → `12.4 GB`. Disk counts arrive as integer bytes. */
export function formatBytes(bytes: number | null | undefined): string {
  if (bytes === null || bytes === undefined || !Number.isFinite(bytes) || bytes < 0) return '—';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let value = bytes;
  let unitIndex = 0;
  while (value >= 1024 && unitIndex < units.length - 1) {
    value /= 1024;
    unitIndex += 1;
  }
  const decimals = value >= 100 || unitIndex === 0 ? 0 : 1;
  return `${value.toFixed(decimals)} ${units[unitIndex]}`;
}

/** `9.8123` → `9.8%`. Used by the circular context ring. */
export function formatPercent(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—';
  return `${value.toFixed(1)}%`;
}

/** Derive a filesystem-safe slug from a repository name. */
export function slugifyRepoName(name: string): string {
  return name
    .toLowerCase()
    .replace(/\.git$/, '')
    .replace(/[^a-z0-9_-]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 80);
}

/** Parse `owner/name` and `name` out of a GitHub HTTPS URL. */
export function parseGithubRepoUrl(url: string): { owner: string; name: string } | null {
  const match = /^https:\/\/github\.com\/([^/]+)\/([^/]+?)(?:\.git)?\/?$/i.exec(url.trim());
  if (!match) return null;
  const [, owner, name] = match;
  if (!owner || !name) return null;
  return { owner, name };
}

/** `2026-12-14T11:30:00.000Z` → `2h ago`. */
export function formatRelativeTime(iso: string): string {
  const timestamp = Date.parse(iso);
  if (Number.isNaN(timestamp)) return '—';

  const deltaSeconds = Math.round((Date.now() - timestamp) / 1000);
  if (deltaSeconds < 60) return 'just now';

  const minutes = Math.round(deltaSeconds / 60);
  if (minutes < 60) return `${minutes}m ago`;

  const hours = Math.round(minutes / 60);
  if (hours < 24) return `${hours}h ago`;

  const days = Math.round(hours / 24);
  if (days < 30) return `${days}d ago`;

  return new Date(timestamp).toLocaleDateString('en-US', {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
  });
}

/** `2026-12-14T11:30:00.000Z` → `11:30:00` (UTC clock for the raw message log). */
export function formatLogTime(iso: string): string {
  const match = /T(\d{2}:\d{2}:\d{2})/.exec(iso);
  return match ? match[1]! : '—';
}

/** A run row as the telemetry surfaces need it. */
export interface RunTelemetry {
  provider_id?: string;
  status?: string;
  model_id?: string;
  context_tokens?: number | null;
  context_limit?: number | null;
  tokens_per_sec?: number;
}

/**
 * The latest run that actually finished. A failed or aborted run has no
 * meaningful context usage, so it must not drive the ring.
 */
export function latestCompletedRun(runs: unknown): RunTelemetry | null {
  if (!Array.isArray(runs)) return null;
  for (const run of runs) {
    if (run && typeof run === 'object' && (run as RunTelemetry).status === 'completed') {
      return run as RunTelemetry;
    }
  }
  return null;
}

/**
 * The latest completed run's context usage, or null when capacity is
 * unpublished — the beUI ContextMeter's input.
 */
export function latestRunContext(
  telemetry: { runs: Array<Record<string, unknown>> } | null,
): { tokens: number; limit: number } | null {
  const latest = latestCompletedRun(telemetry?.runs);
  if (!latest || latest.context_tokens == null || latest.context_limit == null) return null;
  if (latest.context_limit <= 0) return null;
  return { tokens: latest.context_tokens, limit: latest.context_limit };
}

/**
 * Diff counts as rendered: additions and deletions, each hidden when zero.
 *
 * This lives in one place because the same rule is needed in the summary bar and
 * in every per-file row. When it was duplicated inline, a fix applied to one and
 * silently missed the other, which is how a stray "-0" survived a review.
 */
export function diffCount(
  additions: number,
  deletions: number,
): { added: string | null; removed: string | null } {
  const added = additions > 0 ? `+${additions}` : null;
  const removed = deletions > 0 ? `−${deletions}` : null;

  // A changed file always has one side; keep something readable if both are 0.
  if (added === null && removed === null) return { added: '+0', removed: null };

  return { added, removed };
}
