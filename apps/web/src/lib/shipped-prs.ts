import { isPullRequestUrl } from '@/lib/ship-recovery';

/**
 * G1 — safe display helpers for `GET /api/v1/workspaces/:id/prs` rows.
 *
 * The API returns only the documented list fields (`id`, `workspace_id`,
 * `pr_number`, `title`, `pr_url`, `status`, `created_at`). Only a strict GitHub
 * pull request URL is ever rendered as a link; pending rows with NULL values
 * stay readable without a link.
 */
export function safePullRequestUrl(url: string | null | undefined): string | null {
  return typeof url === 'string' && isPullRequestUrl(url) ? url : null;
}

export function formatShippedPrDate(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;

  return new Intl.DateTimeFormat('en-US', {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    timeZone: 'UTC',
    timeZoneName: 'short',
  }).format(date);
}
