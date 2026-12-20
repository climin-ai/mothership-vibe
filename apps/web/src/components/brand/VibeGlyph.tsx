import { cn } from '@/lib/utils';

/**
 * The official Mothership Vibe logo (DESIGN.md §1 / §5.6): the magenta rocket
 * on a teal → amber gradient tile (`/mothership-logo.png`). Used in the rail
 * brand row, the welcome tour and the About panel. Decorative unless given a
 * `title`.
 */
export function VibeGlyph({ className, title }: { className?: string; title?: string }) {
  return (
    <img
      src="/mothership-logo.png"
      alt={title ?? ''}
      role={title ? 'img' : undefined}
      aria-label={title}
      aria-hidden={title ? undefined : 'true'}
      draggable={false}
      className={cn('h-6 w-6 shrink-0 rounded-[22%] object-cover', className)}
    />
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
