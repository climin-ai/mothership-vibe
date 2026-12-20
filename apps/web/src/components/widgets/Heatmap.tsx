import {
  buildHourlyHeatmap,
  HEATMAP_AXIS_HOURS,
  HEATMAP_HOURS,
  type HeatmapRun,
} from '@/lib/widget-data';
import { cn } from '@/lib/utils';

const HEAT_BG = ['bg-heat-0', 'bg-heat-1', 'bg-heat-2', 'bg-heat-3', 'bg-heat-4'] as const;

/**
 * Activity heatmap (DESIGN.md §5.14): 7 rows (days) × 24 columns (hours) of
 * 6px cells coloured by `--heat-0` … `--heat-4`, with hour axis labels, a UTC
 * marker and a Low → High legend. Every cell carries its exact value.
 */
export function Heatmap({
  runs,
  now,
  className,
}: {
  runs: HeatmapRun[];
  /** Injectable clock for deterministic tests. */
  now?: Date;
  className?: string;
}) {
  const model = buildHourlyHeatmap(runs, now);

  return (
    <div data-heatmap className={cn('flex flex-col gap-2', className)}>
      {!model.hasActivity ? (
        <p className="text-ui text-muted-foreground">No activity yet</p>
      ) : null}

      <div className="flex gap-2">
        <div className="grid shrink-0 grid-rows-7 gap-0.5">
          {model.rowDays.map((day, row) => (
            <span
              key={`${day}-${row}`}
              className="flex h-2.5 items-center font-mono text-micro leading-none text-muted-foreground"
            >
              {day}
            </span>
          ))}
        </div>

        <div className="flex flex-col gap-1">
          <div
            role="group"
            aria-label="Tokens per hour, last 7 days (UTC)"
            className="grid grid-flow-col grid-rows-7 gap-0.5"
          >
            {Array.from({ length: HEATMAP_HOURS }, (_, hour) =>
              Array.from({ length: 7 }, (_, row) => {
                const cell = model.cells[row * HEATMAP_HOURS + hour];
                if (!cell) return null;
                return (
                  <span
                    key={`${row}-${hour}`}
                    title={cell.label}
                    aria-label={cell.label}
                    data-heat-level={cell.level}
                    className={cn('h-2.5 w-2.5 rounded-sm', HEAT_BG[cell.level])}
                  />
                );
              }),
            )}
          </div>

          <div className="flex items-center gap-2 font-mono text-micro leading-none text-muted-foreground">
            <div
              aria-hidden="true"
              className="grid grid-cols-[repeat(24,10px)] gap-0.5"
            >
              {Array.from({ length: HEATMAP_HOURS }, (_, hour) =>
                (HEATMAP_AXIS_HOURS as readonly number[]).includes(hour) ? (
                  <span
                    key={hour}
                    className={cn(
                      'whitespace-nowrap',
                      hour === HEATMAP_HOURS - 1 && 'justify-self-end',
                    )}
                  >
                    {String(hour).padStart(2, '0')}
                  </span>
                ) : (
                  <span key={hour} />
                ),
              )}
            </div>
            <span>UTC</span>
          </div>
        </div>
      </div>

      <div
        className="flex items-center gap-1 font-mono text-micro text-muted-foreground"
        aria-label="Legend: low to high activity"
      >
        <span>Low</span>
        {HEAT_BG.slice(1).map((tone) => (
          <span key={tone} aria-hidden="true" className={cn('h-2 w-2 rounded-sm', tone)} />
        ))}
        <span>High</span>
      </div>
    </div>
  );
}
