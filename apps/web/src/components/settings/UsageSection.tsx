import { useCallback, useEffect, useState } from 'react';
import {
  USAGE_RANGES,
  type UsageRange,
  type UsageSummary,
} from '@mothership/shared';
import { api } from '@/lib/api';
import { AnimatedNumber } from '@/components/motion/animated-number';
import { StatefulButton } from '@/components/motion/button';
import { Tabs, TabsList, TabsTrigger } from '@/components/motion/tabs';
import { SectionHeading } from '@/components/settings/SectionHeading';
import { SettingCard, SettingGroupLabel } from '@/components/settings/SettingsPrimitives';
import { toast } from '@/components/ui/toast';
import { formatCount, formatUsd } from '@/lib/utils';

const RANGE_LABELS: Record<UsageRange, string> = {
  '24h': '24h',
  '7d': '7 days',
  '30d': '30 days',
  all: 'All time',
};

const MODE_LABELS: Record<string, string> = {
  code: 'Code',
  chat: 'Chat',
  force: 'Force',
  vibe: 'Vibe',
};

const ROLE_LABELS: Record<string, string> = {
  orchestrator: 'Orchestrator',
  executor: 'Executor',
  verifier: 'Verifier',
  judge: 'Judge',
  memory: 'Memory',
  fallback: 'Fallback',
};

function dayTokens(day: UsageSummary['by_day'][number]): number {
  return day.input_tokens + day.output_tokens;
}

/**
 * Settings → Usage (C2/MR-6): aggregated local token usage from per-call
 * records and legacy runs (docs/API.md §6.18). Range selector drives GET /usage/summary; the per-day
 * chart has the table right below it as its text alternative.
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
    <div className="flex flex-col gap-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <SectionHeading
          title="Usage"
          description="Local token usage across sessions and providers. No prompt or response text is stored."
        />
        <Tabs value={range} onValueChange={(value) => setRange(value as UsageRange)}>
          <TabsList aria-label="Usage range">
            {USAGE_RANGES.map((value) => (
              <TabsTrigger key={value} value={value} aria-pressed={range === value}>
                {RANGE_LABELS[value]}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
      </div>

      {loading ? (
        <SettingCard className="p-5">
          <p className="font-mono text-title tabular-nums text-foreground">—</p>
          <p className="mt-1 text-ui text-muted-foreground">Counting…</p>
        </SettingCard>
      ) : !hasData || !summary ? (
        <SettingCard className="p-5">
          <p className="font-mono text-title tabular-nums text-foreground">—</p>
          <p className="mt-1 text-ui text-muted-foreground">
            No usage yet. Start a session to see it here.
          </p>
        </SettingCard>
      ) : (
        <>
          <div className="grid grid-cols-[repeat(auto-fit,minmax(min(8rem,100%),1fr))] gap-3">
            {[
              { label: 'Runs', numeric: summary.totals.runs, format: formatCount },
              { label: 'Input tokens', numeric: summary.totals.input_tokens, format: formatCount },
              { label: 'Output tokens', numeric: summary.totals.output_tokens, format: formatCount },
              { label: 'Cache reads', numeric: summary.totals.cache_read_tokens, format: formatCount },
            ].map((stat) => (
              <SettingCard key={stat.label} className="p-4">
                <p className="label-micro">{stat.label}</p>
                <p className="mt-2 font-mono text-body font-semibold tabular-nums text-foreground">
                  <AnimatedNumber value={stat.numeric} format={stat.format} />
                </p>
              </SettingCard>
            ))}
            <SettingCard className="p-4">
              <p className="label-micro">Cost</p>
              <p
                className="mt-2 font-mono text-body font-semibold tabular-nums text-foreground"
                title={
                  summary.totals.cost === null
                    ? 'Pricing is unavailable for these runs; token counts are still tracked.'
                    : undefined
                }
              >
                {formatUsd(summary.totals.cost)}
              </p>
              {summary.totals.cost === null ? (
                <p className="mt-0.5 text-micro text-muted-foreground">Pricing unavailable</p>
              ) : null}
            </SettingCard>
          </div>

          {/* Per-day chart with gridlines + scale ticks; table below is its text alternative. */}
          <SettingCard className="p-4">
            <div className="flex items-center justify-between gap-2">
              <p className="label-micro">Tokens by day</p>
              <span className="font-mono text-micro text-muted-foreground tabular-nums">
                Peak: {formatCount(maxDay)}
              </span>
            </div>
            <div aria-hidden="true" className="relative mt-4 flex h-28 items-end gap-3 px-1">
              <div className="pointer-events-none absolute inset-x-0 top-0 border-t border-dashed border-border" />
              <div className="pointer-events-none absolute inset-x-0 top-1/2 border-t border-dashed border-border" />
              <div className="pointer-events-none absolute inset-x-0 bottom-5 border-t border-border" />
              {summary.by_day.length === 0 ? (
                <p className="text-ui text-muted-foreground">No runs in this range.</p>
              ) : (
                summary.by_day.map((day) => {
                  const total = dayTokens(day);
                  const heightPx = Math.max(4, Math.round((total / maxDay) * 80));
                  return (
                    <div
                      key={day.day}
                      className="relative z-10 flex min-w-0 flex-1 flex-col items-center gap-1"
                      title={`${day.day}: ${formatCount(total)} tokens (${formatCount(day.runs)} runs)`}
                    >
                      <span className="font-mono text-micro text-muted-foreground tabular-nums">
                        {formatCount(total)}
                      </span>
                      <div
                        className="w-full max-w-12 rounded-t-sm bg-primary transition-colors hover:bg-primary-hover"
                        style={{ height: `${heightPx}px` }}
                      />
                      <span className="font-mono text-micro text-muted-foreground tabular-nums">
                        {day.day.slice(5)}
                      </span>
                    </div>
                  );
                })
              )}
            </div>
            <div className="mt-4 overflow-x-auto">
              <table className="w-full text-xs">
                <caption className="sr-only">Tokens by day</caption>
                <thead>
                  <tr className="text-muted-foreground">
                    <th scope="col" className="py-1.5 text-start font-medium">Day</th>
                    <th scope="col" className="py-1.5 text-end font-medium">Runs</th>
                    <th scope="col" className="py-1.5 text-end font-medium">Input</th>
                    <th scope="col" className="py-1.5 text-end font-medium">Output</th>
                    <th scope="col" className="py-1.5 text-end font-medium">Cost</th>
                  </tr>
                </thead>
                <tbody className="tabular-nums">
                  {summary.by_day.map((day) => (
                    <tr key={day.day} className="border-t border-border">
                      <th scope="row" className="py-1.5 text-start font-mono font-normal">
                        {day.day}
                      </th>
                      <td className="py-1.5 text-end">{formatCount(day.runs)}</td>
                      <td className="py-1.5 text-end">{formatCount(day.input_tokens)}</td>
                      <td className="py-1.5 text-end">{formatCount(day.output_tokens)}</td>
                      <td className="py-1.5 text-end text-muted-foreground">
                        {formatUsd(day.cost)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </SettingCard>

          <div className="flex flex-col gap-2">
            <SettingGroupLabel>Breakdowns</SettingGroupLabel>
            <div className="grid gap-3 @lg/settings:grid-cols-2">
              {[
                { title: 'By provider', rows: summary.by_provider },
                { title: 'By model', rows: summary.by_model },
                {
                  title: 'By role',
                  rows: summary.by_role.map((slice) => ({
                    ...slice,
                    label: ROLE_LABELS[slice.key] ?? slice.label,
                  })),
                },
                {
                  title: 'By mode',
                  rows: summary.by_mode.map((slice) => ({
                    ...slice,
                    label: MODE_LABELS[slice.key] ?? slice.label,
                  })),
                },
              ].map((group) => (
                <SettingCard key={group.title} className="p-4">
                  <p className="label-micro">{group.title}</p>
                  <ul className="mt-2.5 space-y-1.5 text-xs">
                    {group.rows.length === 0 ? (
                      <li className="text-muted-foreground">—</li>
                    ) : (
                      group.rows.map((row) => (
                        <li key={`${row.key}-${row.label}`} className="flex items-baseline gap-2">
                          <span title={row.label} className="min-w-0 flex-1 truncate text-foreground">
                            {row.label}
                          </span>
                          <span className="shrink-0 font-mono text-micro text-muted-foreground tabular-nums">
                            {formatCount(row.input_tokens + row.output_tokens)}
                          </span>
                        </li>
                      ))
                    )}
                  </ul>
                </SettingCard>
              ))}
            </div>
          </div>
        </>
      )}

      <SettingCard className="flex flex-wrap items-center justify-between gap-4 p-4">
        <div className="min-w-0 flex-1 basis-44">
          <p className="label-micro">Retention</p>
          <p className="mt-1 text-ui text-muted-foreground">
            Clearing usage history resets every total, chart and breakdown to empty. Sessions,
            messages and run history are untouched.
          </p>
        </div>
        <StatefulButton
          variant="destructive"
          size="sm"
          state={clearing ? 'loading' : 'idle'}
          disabled={clearing || loading}
          loadingText="Clearing…"
          onClick={() => void clear()}
        >
          Clear usage history
        </StatefulButton>
      </SettingCard>
    </div>
  );
}
