import { cn } from '@/lib/utils';

/**
 * The Vibe glyph (DESIGN.md §1 / §5.6): a primary rounded tile with a white
 * three-stroke waveform. Used in the rail brand row, the welcome tour and the
 * About panel. Decorative unless given a `title`.
 */
export function VibeGlyph({ className, title }: { className?: string; title?: string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      role={title ? 'img' : undefined}
      aria-label={title}
      aria-hidden={title ? undefined : 'true'}
      className={cn('h-6 w-6 shrink-0', className)}
    >
      <rect x="0" y="0" width="24" height="24" rx="6" className="fill-primary" />
      <g strokeWidth="2" strokeLinecap="round" className="stroke-primary-foreground" fill="none">
        <line x1="7" y1="10" x2="7" y2="14" />
        <line x1="12" y1="7" x2="12" y2="17" />
        <line x1="17" y1="10" x2="17" y2="14" />
      </g>
    </svg>
  );
}

/**
 * The streaming Vibe waveform (DESIGN.md §5.7): five 2px primary bars with
 * heights 6/10/14/10/6px animating a staggered scaleY loop while streaming.
 * Static under reduced motion (index.css). Decorative.
 */
export function VibeWaveform({ className }: { className?: string }) {
  const heights = [6, 10, 14, 10, 6];
  return (
    <span
      aria-hidden="true"
      data-vibe-waveform
      className={cn('inline-flex h-4 shrink-0 items-center gap-0.5', className)}
    >
      {heights.map((height, index) => (
        <span
          key={index}
          className="vibe-wave-bar w-0.5 rounded-full bg-primary-text"
          style={{ height: `${height}px`, animationDelay: `${index * 110}ms` }}
        />
      ))}
    </span>
  );
}
