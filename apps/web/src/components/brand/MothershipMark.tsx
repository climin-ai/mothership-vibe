import { cn } from '@/lib/utils';

/**
 * The Mothership Code brand mark: the supplied rocket logo, served from the
 * application origin so the production CSP stays `default-src 'self'`.
 *
 * G8: theme-aware assets. Light mode renders the dark navy tile so the mark is
 * visible on light surfaces; Dark mode renders the pale pink-white tile so it
 * stays visible on charcoal. Both assets are 512×512 PNGs in `apps/web/public`.
 */
export function MothershipMark({ className }: { className?: string }) {
  return (
    <>
      <img
        src="/mothership-logo.png"
        alt="Mothership Code"
        className={cn('h-8 w-8 shrink-0 object-contain dark:hidden', className)}
      />
      <img
        src="/mothership-logo-dark.png"
        alt="Mothership Code"
        className={cn('hidden h-8 w-8 shrink-0 object-contain dark:block', className)}
      />
    </>
  );
}
