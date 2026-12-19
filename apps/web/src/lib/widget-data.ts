/**
 * Pure data helpers behind the §5.14 data widgets (heatmap, sparkline, ring).
 * Kept out of the components so the bucketing and scaling math is unit-tested.
 */

export const HEATMAP_DAYS = 7;
export const HEATMAP_HOURS = 24;
export const HEATMAP_CELLS = HEATMAP_DAYS * HEATMAP_HOURS;

export const HEATMAP_AXIS_HOURS = [0, 6, 12, 18, 23] as const;
export const DAY_ABBREVIATIONS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'] as const;

export interface HeatmapRun {
  created_at: string;
  input_tokens?: number;
  output_tokens?: number;
}

export interface HeatmapCell {
  /** Row 0 is the oldest day (6 days ago), row 6 is today. */
  row: number;
  hour: number;
  tokens: number;
  level: 0 | 1 | 2 | 3 | 4;
  /** e.g. `Tue 14:00 · 12.4k tokens` */
  label: string;
}

export interface HeatmapModel {
  cells: HeatmapCell[];
  total: number;
  max: number;
  hasActivity: boolean;
  /** Weekday abbreviations for the 7 rows, oldest first. */
  rowDays: string[];
}

/** Compact token count: `940`, `12.4k`, `1.2M`. */
export function formatCompactTokens(tokens: number): string {
  if (!Number.isFinite(tokens) || tokens <= 0) return '0';
  if (tokens < 1000) return String(Math.round(tokens));
  if (tokens < 1_000_000) return `${(tokens / 1000).toFixed(1)}k`;
  return `${(tokens / 1_000_000).toFixed(1)}M`;
}

/** Intensity bucket for the `--heat-0` … `--heat-4` cells. */
export function heatLevel(value: number, max: number): 0 | 1 | 2 | 3 | 4 {
  if (!Number.isFinite(value) || value <= 0 || !Number.isFinite(max) || max <= 0) return 0;
  const ratio = value / max;
  if (ratio <= 0.25) return 1;
  if (ratio <= 0.5) return 2;
  if (ratio <= 0.75) return 3;
  return 4;
}

function utcDayNumber(date: Date): number {
  return Math.floor(
    Date.UTC(date.getUTCFullYear(), date.getUTCMonth(), date.getUTCDate()) / 86_400_000,
  );
}

/**
 * Bucket runs into a 7-day × 24-hour (UTC) grid of input + output tokens.
 * Row 0 is six days ago and row 6 is today, so the newest data sits at the
 * bottom of the grid next to the hour axis.
 */
export function buildHourlyHeatmap(runs: HeatmapRun[], now: Date = new Date()): HeatmapModel {
  const today = utcDayNumber(now);
  const totals = new Array<number>(HEATMAP_CELLS).fill(0);

  for (const run of runs) {
    const created = new Date(run.created_at);
    if (Number.isNaN(created.getTime())) continue;
    const dayOffset = today - utcDayNumber(created);
    if (dayOffset < 0 || dayOffset >= HEATMAP_DAYS) continue;
    const row = HEATMAP_DAYS - 1 - dayOffset;
    const hour = created.getUTCHours();
    const tokens = (run.input_tokens ?? 0) + (run.output_tokens ?? 0);
    if (tokens > 0) totals[row * HEATMAP_HOURS + hour] += tokens;
  }

  const max = totals.reduce((highest, value) => (value > highest ? value : highest), 0);
  const rowDays = Array.from({ length: HEATMAP_DAYS }, (_, row) => {
    const dayOffset = HEATMAP_DAYS - 1 - row;
    const date = new Date((today - dayOffset) * 86_400_000);
    return DAY_ABBREVIATIONS[date.getUTCDay()] ?? '';
  });

  const cells: HeatmapCell[] = [];
  for (let row = 0; row < HEATMAP_DAYS; row += 1) {
    for (let hour = 0; hour < HEATMAP_HOURS; hour += 1) {
      const tokens = totals[row * HEATMAP_HOURS + hour] ?? 0;
      const hourText = `${String(hour).padStart(2, '0')}:00`;
      cells.push({
        row,
        hour,
        tokens,
        level: heatLevel(tokens, max),
        label: `${rowDays[row]} ${hourText} · ${formatCompactTokens(tokens)} tokens`,
      });
    }
  }

  const total = totals.reduce((sum, value) => sum + value, 0);
  return { cells, total, max, hasActivity: total > 0, rowDays };
}

/**
 * SVG polyline points for a `width × height` sparkline (default 56×16).
 * A flat or empty series returns a hairline baseline at the bottom.
 */
export function sparklinePoints(
  values: number[],
  width = 56,
  height = 16,
  baselineY = height - 0.75,
): string {
  const finite = values.filter((value) => Number.isFinite(value));
  if (finite.length === 0) {
    return `0,${baselineY} ${width},${baselineY}`;
  }

  const min = Math.min(...finite);
  const max = Math.max(...finite);
  if (max - min < Number.EPSILON) {
    return `0,${baselineY} ${width},${baselineY}`;
  }

  const top = 1;
  const bottom = height - 1;
  const step = finite.length > 1 ? width / (finite.length - 1) : width;
  return finite
    .map((value, index) => {
      const x = finite.length > 1 ? index * step : width;
      const y = bottom - ((value - min) / (max - min)) * (bottom - top);
      return `${x.toFixed(2)},${y.toFixed(2)}`;
    })
    .join(' ');
}

/** Clamp a percentage for the ring meter; null stays null ("—", never 0%). */
export function clampPercent(percent: number | null | undefined): number | null {
  if (percent === null || percent === undefined || !Number.isFinite(percent)) return null;
  return Math.min(100, Math.max(0, percent));
}
