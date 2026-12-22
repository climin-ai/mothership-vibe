import { cn } from '@/lib/utils';

/**
 * DESIGN.md §5.1 — inline loading spinner: a CSS ring in `currentColor`, not an
 * icon (Neat Icons' free edition has no spinner glyph).
 */
function Spinner({ className, ...props }: React.ComponentProps<'span'>) {
  return (
    <span
      data-slot="spinner"
      role="status"
      aria-label="Loading"
      className={cn(
        'inline-block size-4 shrink-0 animate-spin rounded-full border-2 border-current border-e-transparent',
        className,
      )}
      {...props}
    />
  );
}

export { Spinner };
