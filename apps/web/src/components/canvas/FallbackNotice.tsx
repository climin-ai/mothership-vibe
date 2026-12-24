import { cn } from '@/lib/utils';
import {
  formatFallbackReason,
  formatFallbackRole,
  type FallbackEventData,
} from '@/lib/role-events';

function endpointLabel(endpoint: { providerId: string; modelId: string }): string {
  return endpoint.modelId || endpoint.providerId || 'unknown model';
}

/** Phase 9 MR-2/MR-5 — a visible fallback switch or skipped attempt. */
export function FallbackNotice({ event }: { event: FallbackEventData }) {
  const roleLabel = formatFallbackRole(event.role);
  const title = event.skipped ? 'Fallback skipped' : 'Fallback used';
  return (
    <div
      data-fallback-notice={event.skipped ? 'skipped' : 'used'}
      role="status"
      className={cn(
        'rounded-lg border px-3 py-2 text-ui',
        event.skipped
          ? 'border-warning-border bg-warning-bg text-warning-text'
          : 'border-border bg-card text-muted-foreground',
      )}
    >
      <div className="flex flex-wrap items-center gap-2">
        <span className="label-micro">{title}</span>
        <span className="rounded-full border border-border bg-muted px-2 py-0.5 text-micro text-muted-foreground">
          {roleLabel}
        </span>
        <span className="text-micro">{formatFallbackReason(event.reason)}</span>
      </div>
      <p className="mt-1 font-mono text-code text-foreground [overflow-wrap:anywhere]">
        {endpointLabel(event.source)} → {endpointLabel(event.destination)}
      </p>
      {event.message ? <p className="mt-1 text-micro">{event.message}</p> : null}
    </div>
  );
}
