import { cn } from '@/lib/utils';

/**
 * Circular context usage ring (DESIGN.md §6.2, §6.3).
 *
 * Renders the latest completed run's `context_tokens / context_limit`. When the
 * model's capacity is unknown the ring stays empty and the label says so rather
 * than implying 0% usage.
 */
export function ContextRing({
  percent,
  onClick,
  expanded,
  labelClassName,
}: {
  percent: number | null;
  onClick: () => void;
  expanded: boolean;
  /** Optional responsive class for the percentage readout. */
  labelClassName?: string;
}) {
  const radius = 9;
  const circumference = 2 * Math.PI * radius;
  const clamped = percent === null ? 0 : Math.min(Math.max(percent, 0), 100);
  const dash = (clamped / 100) * circumference;

  const label =
    percent === null ? 'Context usage not available' : `Context usage ${percent.toFixed(1)}%`;

  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={label}
      aria-expanded={expanded}
      title={label}
      className={cn(
        'flex items-center gap-1.5 rounded-md border px-1.5 py-1 transition-colors duration-150',
        expanded
          ? 'border-ring bg-muted'
          : 'border-border bg-card hover:border-foreground hover:bg-muted',
      )}
    >
      <svg viewBox="0 0 24 24" className="h-5 w-5 -rotate-90" aria-hidden="true">
        <circle cx="12" cy="12" r={radius} className="fill-none stroke-border" strokeWidth="2.5" />
        <circle
          cx="12"
          cy="12"
          r={radius}
          strokeWidth="2.5"
          strokeLinecap="round"
          strokeDasharray={`${dash} ${circumference}`}
          className={cn(
            'fill-none',
            clamped >= 90
              ? 'stroke-error-text'
              : clamped >= 70
                ? 'stroke-warning-text'
                : 'stroke-primary-text',
          )}
        />
      </svg>
      <span className={cn('font-mono text-micro text-muted-foreground', labelClassName)}>
        {percent === null ? '—' : `${percent.toFixed(1)}%`}
      </span>
    </button>
  );
}
