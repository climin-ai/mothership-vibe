import { RingMeter } from '@/components/widgets/RingMeter';
import { cn } from '@/lib/utils';

/**
 * Rail footer usage card (DESIGN.md §5.14 / §5.6): ring meter + label + mono
 * percentage. Hover `bg-muted`; click opens the inspector Context tab. Missing
 * values render `—`, never `0`.
 */
export function UsageCard({
  percent,
  label,
  onClick,
  className,
}: {
  percent: number | null;
  label: string;
  onClick: () => void;
  className?: string;
}) {
  const percentText = percent === null ? '—' : `${percent.toFixed(1)}%`;

  return (
    <button
      type="button"
      data-usage-card
      onClick={onClick}
      aria-label={`${label}: ${percent === null ? 'not available' : percentText}. Open Context panel`}
      title="Open Context panel"
      className={cn(
        'flex w-full items-center gap-2 rounded-lg border border-border bg-card p-2.5 text-start shadow-highlight transition-colors duration-150 hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
        className,
      )}
    >
      <RingMeter percent={percent} size={16} />
      <span className="min-w-0 flex-1 truncate text-ui text-foreground">{label}</span>
      <span className="shrink-0 font-mono text-micro tabular-nums text-muted-foreground">
        {percentText}
      </span>
    </button>
  );
}
