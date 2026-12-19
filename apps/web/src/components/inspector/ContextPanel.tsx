import { useState } from 'react';
import { Download } from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import { Skeleton } from '@/components/ui/skeleton';
import { Heatmap } from '@/components/widgets/Heatmap';
import { Sparkline } from '@/components/widgets/Sparkline';
import { toast } from '@/components/ui/toast';
import { api } from '@/lib/api';
import {
  cn,
  formatCost,
  formatCount,
  formatLogTime,
  formatTokensPerSecond,
  latestCompletedRun,
} from '@/lib/utils';
import { useInspectorStore } from '@/store/inspector-store';
import { useSessionStore } from '@/store/session-store';

const ACTION_BUTTON =
  'flex min-h-7 items-center gap-1.5 rounded-md border border-border bg-card px-2.5 py-1 text-ui text-foreground transition-colors duration-150 hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:text-muted-foreground';

/**
 * Inspector Context tab (DESIGN.md §5.5 / §5.6 / §5.14): telemetry cards, the
 * 7-day activity heatmap, sparkline rows, the raw message log, `Export JSON`
 * and `Compact`.
 */
export function ContextPanel() {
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

  const runs = telemetry?.runs ?? [];
  const chronological = [...runs].reverse();
  const rateSeries = chronological.map((run) => run.tokens_per_sec);
  const tokenSeries = chronological.map((run) => run.input_tokens + run.output_tokens);
  const latestRate = rateSeries.length > 0 ? rateSeries[rateSeries.length - 1] : null;
  const latestTokens = tokenSeries.length > 0 ? tokenSeries[tokenSeries.length - 1] : null;

  async function handleCompact(): Promise<void> {
    if (!activeSession || compacting) return;
    setCompacting(true);
    try {
      const created = await compactSession(activeSession.id);
      toast.success(`Compacted — continuing in ${created.title}`);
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
    { label: 'Messages', value: telemetry ? formatCount(telemetry.messages.length) : '—' },
    { label: 'Runs', value: telemetry ? formatCount(telemetry.runs.length) : '—' },
    { label: 'Provider', value: selectedProvider?.name ?? '—' },
    {
      label: 'Model',
      value: (latestRun?.model_id ?? session?.model_id ?? '—').split('/').pop() ?? '—',
    },
    { label: 'Context size', value: contextLimit !== null ? formatCount(contextLimit) : '—' },
    { label: 'Total tokens', value: session ? formatCount(session.total_tokens) : '—' },
    {
      label: 'Context used',
      value: usagePercent !== null ? `${usagePercent.toFixed(1)}%` : '—',
    },
    { label: 'Cached tokens', value: session ? formatCount(session.cache_read_tokens) : '—' },
    // D6: `null` means no price is known, which is not the same as a free run.
    { label: 'Total cost', value: formatCost(session?.total_cost_usd) },
  ];

  if (telemetryError) {
    return (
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
    );
  }

  if (!activeSession) {
    return <p className="text-ui text-muted-foreground">No conversation selected.</p>;
  }

  if (telemetryLoading && !telemetryLoaded) {
    return (
      <div className="grid grid-cols-2 gap-2" aria-hidden="true">
        {Array.from({ length: 6 }, (_, index) => (
          <Skeleton key={index} className="h-12" />
        ))}
      </div>
    );
  }

  if (!telemetryLoaded || !telemetry) {
    return (
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-card px-2.5 py-2 text-ui text-muted-foreground">
        <span>Usage data unavailable.</span>
        <button type="button" onClick={() => void refreshTelemetry()} className={ACTION_BUTTON}>
          Retry
        </button>
      </div>
    );
  }

  return (
    <div data-context-panel className="flex flex-col gap-4">
      <div className="grid grid-cols-2 gap-2">
        {metrics.map((metric) => (
          <div
            key={metric.label}
            className="rounded-lg border border-border bg-card p-3 shadow-highlight"
          >
            <p className="text-micro uppercase text-muted-foreground">{metric.label}</p>
            <p
              className="mt-0.5 truncate font-mono text-body tabular-nums text-foreground"
              title={metric.value}
            >
              {metric.value}
            </p>
          </div>
        ))}
      </div>

      <section aria-label="Activity heatmap" className="flex flex-col gap-2">
        <p className="label-micro">Activity · tokens per hour</p>
        <div className="rounded-lg border border-border bg-card p-3 shadow-highlight">
          <Heatmap runs={runs} />
        </div>
      </section>

      <section aria-label="Trends" className="flex flex-col gap-2">
        <p className="label-micro">Trends</p>
        <div className="flex flex-col gap-2 rounded-lg border border-border bg-card p-3 shadow-highlight">
          <Sparkline
            label="tok/s trend"
            values={rateSeries}
            value={latestRate === null ? '—' : formatTokensPerSecond(latestRate)}
          />
          <Sparkline
            label="Tokens per run"
            values={tokenSeries}
            value={latestTokens === null ? '—' : formatCount(latestTokens)}
          />
        </div>
      </section>

      <section aria-label="Message history" className="flex flex-col gap-2">
        <div className="flex items-center justify-between gap-2">
          <p className="label-micro">Message history</p>
          <div className="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              onClick={() => void handleCompact()}
              disabled={compacting}
              className={ACTION_BUTTON}
            >
              {compacting ? (
                <Spinner aria-hidden="true" className="h-3 w-3 animate-spin" />
              ) : null}
              <span>{compacting ? 'Summarizing…' : 'Compact'}</span>
            </button>
            <a href={api.sessions.exportUrl(activeSession.id)} className={ACTION_BUTTON}>
              <Download aria-hidden="true" className="h-3 w-3" />
              <span>Export JSON</span>
            </a>
          </div>
        </div>

        {telemetry.messages.length === 0 ? (
          <p className="text-ui text-muted-foreground">No messages in this conversation yet.</p>
        ) : (
          <div className="overflow-x-auto rounded-lg border border-border bg-card">
            <table className="w-full text-start">
              <thead>
                <tr className="border-b border-border bg-sidebar">
                  <th scope="col" className="px-3 py-2 text-start text-micro uppercase text-muted-foreground">
                    Time
                  </th>
                  <th scope="col" className="px-3 py-2 text-start text-micro uppercase text-muted-foreground">
                    Role
                  </th>
                  <th scope="col" className="px-3 py-2 text-start text-micro uppercase text-muted-foreground">
                    Content
                  </th>
                </tr>
              </thead>
              <tbody>
                {telemetry.messages.slice(-50).map((message) => (
                  <tr key={message.id} className="border-t border-border hover:bg-muted">
                    <td className="whitespace-nowrap px-3 py-2 font-mono text-micro tabular-nums text-muted-foreground">
                      {formatLogTime(message.created_at)}
                    </td>
                    <td
                      className={cn(
                        'whitespace-nowrap px-3 py-2 font-mono text-micro',
                        message.role === 'assistant'
                          ? 'font-medium text-foreground'
                          : 'text-muted-foreground',
                      )}
                    >
                      {message.role}
                    </td>
                    <td className="px-3 py-2 font-mono text-code text-foreground">
                      <span className="line-clamp-2 break-all">
                        {message.content || '(no text)'}
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}

        {telemetryLoading && telemetryLoaded ? (
          <p className="flex items-center gap-1.5 text-code text-muted-foreground">
            <Spinner aria-hidden="true" className="h-3 w-3 animate-spin" />
            Refreshing usage…
          </p>
        ) : null}
      </section>
    </div>
  );
}
