import { clampPercent } from '@/lib/widget-data';
import { cn } from '@/lib/utils';

/**
 * Ring meter (DESIGN.md §5.14): SVG circle, 2px stroke, `--border` track,
 * `--primary` arc starting at 12 o'clock, easing over 200ms. The value is
 * always also written as mono `tabular-nums` text beside it by the caller.
 */
export function RingMeter({
  percent,
  size = 20,
  className,
}: {
  percent: number | null;
  /** Outer diameter in px (16 in the rail usage card, 20 in the header). */
  size?: 16 | 20;
  className?: string;
}) {
  const clamped = clampPercent(percent);
  const stroke = 2;
  const radius = (size - stroke) / 2;
  const circumference = 2 * Math.PI * radius;
  const dash = clamped === null ? 0 : (clamped / 100) * circumference;

  return (
    <svg
      viewBox={`0 0 ${size} ${size}`}
      width={size}
      height={size}
      aria-hidden="true"
      data-ring-meter
      className={cn('shrink-0 -rotate-90', className)}
    >
      <circle
        cx={size / 2}
        cy={size / 2}
        r={radius}
        fill="none"
        strokeWidth={stroke}
        className="stroke-border"
      />
      <circle
        cx={size / 2}
        cy={size / 2}
        r={radius}
        fill="none"
        strokeWidth={stroke}
        strokeDasharray={`${dash} ${circumference}`}
        className="ring-meter-arc stroke-primary"
      />
    </svg>
  );
}
