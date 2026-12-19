import { useState } from 'react';
import { Download } from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import { api } from '@/lib/api';
import { cn, formatCost, formatCount, latestCompletedRun } from '@/lib/utils';
import { useInspectorStore } from '@/store/inspector-store';
import { useSessionStore } from '@/store/session-store';
import { SlideOverDrawer } from '@/components/drawers/SlideOverDrawer';
import { Skeleton } from '@/components/ui/skeleton';
import { toast } from '@/components/ui/toast';

/**
 * Context & Telemetry Inspector (DESIGN.md §6.3, docs/FEATURES.md Feature 7).
 *
 * The ring and the usage percentage come from the latest completed run's
 * `context_tokens / context_limit`; cumulative session totals are shown
 * separately and never mixed into that ratio.
 */
export function ContextDrawer({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { telemetry, telemetryLoading, telemetryLoaded, telemetryError, refreshTelemetry } =
    useInspectorStore();
  const { activeSession, selectedProvider, compactSession } = useSessionStore();
  const [compacting, setCompacting] = useState(false);

  const session = telemetry?.session ?? null;
  const latestRun = latestCompletedRun(telemetry?.runs);

  const contextTokens = latestRun?.context_tokens ?? null;
  const contextLimit = latestRun?.context_limit ?? null;
  const usagePercent =
    contextTokens !== null && contextLimit !== null && contextLimit > 0
      ? (contextTokens / contextLimit) * 100
      : null;

  async function handleCompact(): Promise<void> {
    if (!activeSession || compacting) return;
    setCompacting(true);
    try {
      await compactSession(activeSession.id);
    } catch (caught) {
      toast.error(
        caught instanceof Error ? caught.message : 'Could not summarize this conversation.',
      );
    } finally {
      setCompacting(false);
    }
  }

  const metrics: Array<{ label: string; value: string }> = [
    { label: 'Conversation', value: session?.title ?? '—' },
    { label: 'Messages', value: formatCount(telemetry?.messages.length ?? 0) },
    { label: 'Provider', value: selectedProvider?.name ?? '—' },
    {
      label: 'Model',
      value: (latestRun?.model_id ?? session?.model_id ?? '—').split('/').pop() ?? '—',
    },
    {
      label: 'Context size',
      value: contextLimit !== null ? formatCount(contextLimit) : 'Not available',
    },
    { label: 'Total tokens', value: formatCount(session?.total_tokens ?? 0) },
    {
      label: 'Context used',
      value: usagePercent !== null ? `${usagePercent.toFixed(1)}%` : 'Not available',
    },
    { label: 'Cached tokens', value: formatCount(session?.cache_read_tokens ?? 0) },
    // D6: `null` means no price is known, which is not the same as a free run.
    { label: 'Total cost', value: formatCost(session?.total_cost_usd) },
  ];

  return (
    <SlideOverDrawer open={open} onClose={onClose} title="Usage & History" width="context">
      {telemetryError ? (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-error-border bg-error-bg px-2.5 py-2 text-ui text-error-text"
        >
          <span className="min-w-0 break-words">{telemetryError}</span>
          <button
            type="button"
            onClick={() => void refreshTelemetry()}
            className="shrink-0 rounded-md border border-error-border px-2 py-1 text-micro text-error-text hover:bg-card focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            Retry
          </button>
        </div>
      ) : !activeSession ? (
        <p className="text-ui text-muted-foreground">No conversation selected.</p>
      ) : telemetryLoading && !telemetryLoaded ? (
        <div className="grid grid-cols-2 gap-2" aria-hidden="true">
          {Array.from({ length: 6 }, (_, index) => (
            <Skeleton key={index} className="h-12" />
          ))}
        </div>
      ) : !telemetryLoaded ? (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-card px-2.5 py-2 text-ui text-muted-foreground">
          <span>Usage data unavailable.</span>
          <button
            type="button"
            onClick={() => void refreshTelemetry()}
            className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-border px-2.5 py-1 text-micro text-muted-foreground hover:bg-card hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            Retry
          </button>
        </div>
      ) : (
        <>
          <div className="grid grid-cols-2 gap-2">
            {metrics.map((metric) => (
              <div key={metric.label} className="rounded-md border border-border bg-card p-2">
                <p className="label-micro">{metric.label}</p>
                <p className="mt-0.5 truncate font-mono text-code text-foreground" title={metric.value}>
                  {metric.value}
                </p>
              </div>
            ))}
          </div>

          <div className="mt-3 flex items-center justify-between gap-2">
            <p className="label-micro">Message history</p>
            {activeSession ? (
              <div className="flex flex-wrap items-center gap-1.5">
                <button
                  type="button"
                  onClick={() => void handleCompact()}
                  disabled={compacting}
                  className="flex items-center gap-1.5 rounded-md border border-muted-foreground bg-muted px-2 py-1 text-ui text-foreground transition-colors duration-150 hover:border-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:border-border disabled:text-muted-foreground"
                >
                  {compacting ? (
                    <Spinner aria-hidden="true" className="h-3 w-3 animate-spin" />
                  ) : null}
                  <span>{compacting ? 'Summarizing…' : 'Summarize'}</span>
                </button>
                <a
                  href={api.sessions.exportUrl(activeSession.id)}
                  className="flex items-center gap-1.5 rounded-md border border-muted-foreground bg-muted px-2 py-1 text-ui text-foreground transition-colors duration-150 hover:border-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                >
                  <Download aria-hidden="true" className="h-3 w-3" />
                  <span>Export JSON</span>
                </a>
              </div>
            ) : null}
          </div>

          {(telemetry?.messages.length ?? 0) === 0 ? (
            <p className="mt-2 text-ui text-muted-foreground">No messages in this conversation yet.</p>
          ) : (
            <table className="mt-2 w-full border border-border bg-card text-start">
              <thead>
                <tr className="border-b border-border bg-sidebar">
                  <th scope="col" className="px-2 py-1 label-micro">
                    Role
                  </th>
                  <th scope="col" className="px-2 py-1 label-micro">
                    Content
                  </th>
                </tr>
              </thead>
              <tbody>
                {(telemetry?.messages ?? []).slice(-50).map((message) => (
                  <tr
                    key={message.id}
                    className="border-b border-border last:border-0 hover:bg-muted"
                  >
                    <td
                      className={cn(
                        'whitespace-nowrap px-2 py-1 font-mono text-micro',
                        message.role === 'assistant'
                          ? 'font-medium text-foreground'
                          : 'text-muted-foreground',
                      )}
                    >
                      {message.role}
                    </td>
                    <td className="px-2 py-1 font-mono text-code text-foreground">
                      <span className="line-clamp-2 break-all">
                        {message.content || '(no text)'}
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}

          {telemetryLoading && telemetryLoaded ? (
            <p className="mt-2 flex items-center gap-1.5 text-code text-muted-foreground">
              <Spinner aria-hidden="true" className="h-3 w-3 animate-spin" />
              Refreshing usage…
            </p>
          ) : null}
        </>
      )}
    </SlideOverDrawer>
  );
}
