import { useCallback, useEffect, useState } from 'react';
import {
  USAGE_RANGES,
  type UsageRange,
  type UsageSummary,
} from '@mothership/shared';
import { api } from '@/lib/api';
import { SectionHeading } from '@/components/settings/SectionHeading';
import { toast } from '@/components/ui/toast';
import { Button } from '@/components/ui/button';
import { cn, formatCount, formatUsd } from '@/lib/utils';

const RANGE_LABELS: Record<UsageRange, string> = {
  '24h': 'Last 24 hours',
  '7d': 'Last 7 days',
  '30d': 'Last 30 days',
  all: 'All time',
};

const MODE_LABELS: Record<string, string> = {
  code: 'Code',
  chat: 'Chat',
  force: 'Force',
};

function dayTokens(day: UsageSummary['by_day'][number]): number {
  return day.input_tokens + day.output_tokens;
}

/**
 * Settings → Usage (C2): aggregated local token usage from the runs table
 * (docs/API.md §6.18). A range selector drives GET /usage/summary; the
 * per-day chart has the day list right below it as its text alternative, and
 * "Clear usage history" resets the aggregates without touching run history.
 * No prompt or response text is ever stored or shown — only counts.
 */
export function UsageSection() {
  const [range, setRange] = useState<UsageRange>('7d');
  const [summary, setSummary] = useState<UsageSummary | null>(null);
  const [loading, setLoading] = useState(true);
  const [clearing, setClearing] = useState(false);

  const refresh = useCallback(async (which: UsageRange): Promise<void> => {
    try {
      setSummary(await api.usage.summary(which));
    } catch {
      toast.error('Could not load usage. Is the sidecar running?');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    setLoading(true);
    void refresh(range);
  }, [range, refresh]);

  const hasData = Boolean(summary && summary.totals.runs > 0);

  const clear = useCallback(async (): Promise<void> => {
    setClearing(true);
    try {
      await api.usage.clear();
      toast.success('Usage history cleared.');
      await refresh(range);
    } catch {
      toast.error('Could not clear usage history.');
    } finally {
      setClearing(false);
    }
  }, [range, refresh]);

  const maxDay = summary ? Math.max(...summary.by_day.map(dayTokens), 1) : 1;

  return (
    <>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <SectionHeading
          title="Usage"
          description="Local token usage across sessions and providers. No prompt or response text is stored."
        />
        <div
          role="group"
          aria-label="Usage range"
          className="flex shrink-0 gap-0.5 rounded-full border border-border bg-card p-0.5"
        >
          {USAGE_RANGES.map((value) => (
            <button
              key={value}
              type="button"
              aria-pressed={range === value}
              onClick={() => setRange(value)}
              className={cn(
                'rounded-full px-2.5 py-1 text-micro transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                range === value
                  ? 'bg-primary text-primary-foreground'
                  : 'text-muted-foreground hover:text-foreground',
              )}
            >
              {RANGE_LABELS[value]}
            </button>
          ))}
        </div>
      </div>

      {loading ? (
        <div className="rounded-lg border border-border bg-card p-4">
          <p className="font-mono text-title tabular-nums text-foreground">—</p>
          <p className="mt-1 text-ui text-muted-foreground">Counting…</p>
        </div>
      ) : !hasData || !summary ? (
        <div className="rounded-lg border border-border bg-card p-4">
          <p className="font-mono text-title tabular-nums text-foreground">—</p>
          <p className="mt-1 text-ui text-muted-foreground">
            No usage yet. Start a session to see it here.
          </p>
        </div>
      ) : (
        <>
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-5">
            {[
              { label: 'Runs', value: formatCount(summary.totals.runs) },
              { label: 'Input tokens', value: formatCount(summary.totals.input_tokens) },
              { label: 'Output tokens', value: formatCount(summary.totals.output_tokens) },
              { label: 'Cache reads', value: formatCount(summary.totals.cache_read_tokens) },
              { label: 'Cost', value: formatUsd(summary.totals.cost) },
            ].map((stat) => (
              <div key={stat.label} className="rounded-md border border-border bg-card p-3">
                <p className="label-micro">{stat.label}</p>
                <p className="mt-1 font-mono text-body tabular-nums text-foreground">{stat.value}</p>
              </div>
            ))}
          </div>

          {/* Per-day chart; the list under it is its text alternative. */}
          <div className="rounded-lg border border-border bg-card p-4">
            <p className="label-micro">Tokens by day</p>
            <div aria-hidden="true" className="mt-3 flex h-20 items-end gap-2">
              {summary.by_day.length === 0 ? (
                <p className="text-ui text-muted-foreground">No runs in this range.</p>
              ) : (
                summary.by_day.map((day) => (
                  <div key={day.day} className="flex min-w-0 flex-1 flex-col items-center gap-1">
                    <div
                      className="w-full max-w-10 rounded-t-[3px] bg-primary"
                      style={{ height: `${Math.max(4, Math.round((dayTokens(day) / maxDay) * 68))}px` }}
                    />
                    <span className="font-mono text-[10px] text-muted-foreground">
                      {day.day.slice(5)}
                    </span>
                  </div>
                ))
              )}
            </div>
            <table className="mt-3 w-full text-xs">
              <caption className="sr-only">Tokens by day</caption>
              <thead>
                <tr className="text-muted-foreground">
                  <th scope="col" className="py-1 text-start font-medium">Day</th>
                  <th scope="col" className="py-1 text-end font-medium">Runs</th>
                  <th scope="col" className="py-1 text-end font-medium">Input</th>
                  <th scope="col" className="py-1 text-end font-medium">Output</th>
                  <th scope="col" className="py-1 text-end font-medium">Cost</th>
                </tr>
              </thead>
              <tbody className="tabular-nums">
                {summary.by_day.map((day) => (
                  <tr key={day.day} className="border-t border-border">
                    <th scope="row" className="py-1 text-start font-normal">{day.day}</th>
                    <td className="py-1 text-end">{formatCount(day.runs)}</td>
                    <td className="py-1 text-end">{formatCount(day.input_tokens)}</td>
                    <td className="py-1 text-end">{formatCount(day.output_tokens)}</td>
                    <td className="py-1 text-end">{formatUsd(day.cost)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          <div className="grid gap-3 sm:grid-cols-3">
            {[
              { title: 'By provider', rows: summary.by_provider },
              { title: 'By model', rows: summary.by_model },
              {
                title: 'By mode',
                rows: summary.by_mode.map((slice) => ({
                  ...slice,
                  label: MODE_LABELS[slice.key] ?? slice.label,
                })),
              },
            ].map((group) => (
              <div key={group.title} className="rounded-lg border border-border bg-card p-4">
                <p className="label-micro">{group.title}</p>
                <ul className="mt-2 space-y-1.5 text-xs">
                  {group.rows.length === 0 ? (
                    <li className="text-muted-foreground">—</li>
                  ) : (
                    group.rows.map((row) => (
                      <li key={`${row.key}-${row.label}`} className="flex items-baseline gap-2">
                        <span className="min-w-0 flex-1 truncate">{row.label}</span>
                        <span className="shrink-0 text-muted-foreground tabular-nums">
                          {formatCount(row.input_tokens + row.output_tokens)} tokens
                        </span>
                      </li>
                    ))
                  )}
                </ul>
              </div>
            ))}
          </div>
        </>
      )}

      <div className="rounded-lg border border-border bg-card p-4">
        <p className="label-micro">Retention</p>
        <p className="mt-1 text-ui text-muted-foreground">
          Clearing usage history resets every total, chart and breakdown to empty. Sessions,
          messages and run history are untouched.
        </p>
        <Button
          variant="destructive"
          disabled={clearing || loading}
          onClick={() => void clear()}
          className="mt-3"
        >
          {clearing ? 'Clearing…' : 'Clear usage history'}
        </Button>
      </div>
    </>
  );
}

