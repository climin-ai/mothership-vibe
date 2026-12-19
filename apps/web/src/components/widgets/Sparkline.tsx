import { sparklinePoints } from '@/lib/widget-data';
import { cn } from '@/lib/utils';

const STROKE_TONE = {
  primary: 'stroke-primary-text',
  success: 'stroke-success-text',
  warning: 'stroke-warning-text',
  error: 'stroke-error-text',
} as const;

/**
 * Sparkline (DESIGN.md §5.14): inline SVG polyline 56×16, 1.5px stroke, no
 * fill, `vector-effect="non-scaling-stroke"`, paired with a label and a mono
 * value. A flat or empty series draws a hairline baseline.
 */
export function Sparkline({
  values,
  label,
  value,
  tone = 'primary',
  className,
}: {
  values: number[];
  label: string;
  value: string;
  tone?: keyof typeof STROKE_TONE;
  className?: string;
}) {
  const points = sparklinePoints(values);
  const flat = !values.some((entry) => Number.isFinite(entry)) || Math.max(...values) - Math.min(...values) < Number.EPSILON;

  return (
    <div data-sparkline className={cn('flex items-center justify-between gap-2', className)}>
      <span className="min-w-0 truncate text-ui text-muted-foreground">{label}</span>
      <span className="flex shrink-0 items-center gap-2">
        <svg
          viewBox="0 0 56 16"
          width="56"
          height="16"
          aria-hidden="true"
          className="shrink-0 overflow-visible"
        >
          <polyline
            points={points}
            fill="none"
            strokeWidth={flat ? 1 : 1.5}
            vectorEffect="non-scaling-stroke"
            className={flat ? 'stroke-border' : STROKE_TONE[tone]}
          />
        </svg>
        <span className="font-mono text-code tabular-nums text-foreground">{value}</span>
      </span>
    </div>
  );
}
