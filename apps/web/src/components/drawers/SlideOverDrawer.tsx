import { useEffect, useRef, type ReactNode } from 'react';
import { Close } from '@neaticons/react';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';
import { useEscapeKey } from '@/hooks/use-escape-key';

/**
 * Right drawer shell (DESIGN.md §6.3).
 *
 * G8: below `lg` it stays an anchored overlay drawer with a shadow; from `lg`
 * up it docks in-flow inside the workspace flex row (340px VPS Files / 360px
 * Context) so the canvas remains symmetrically centred between open panels.
 * Escape closes it and focus returns to whatever opened it (DESIGN.md §7). It
 * is not modal: the canvas stays readable.
 */
export function SlideOverDrawer({
  open,
  onClose,
  title,
  width,
  children,
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  width: 'files' | 'context' | 'document';
  children: ReactNode;
}) {
  const closeRef = useRef<HTMLButtonElement>(null);
  const restoreRef = useRef<HTMLElement | null>(null);
  const wasOpen = useRef(false);

  useEffect(() => {
    if (open && !wasOpen.current) {
      restoreRef.current =
        document.activeElement instanceof HTMLElement ? document.activeElement : null;
      closeRef.current?.focus();
    }

    if (!open && wasOpen.current) {
      restoreRef.current?.focus();
    }

    wasOpen.current = open;
  }, [open]);

  useEscapeKey(
    open,
    () => {
      onClose();
      return true;
    },
    10,
  );

  if (!open) return null;

  const drawerWidthClass = width === 'files' ? 'lg:w-[340px]' : 'lg:w-[360px]';

  return (
    <aside
      aria-label={title}
      className={cn(
        'flex flex-col border-s border-border bg-sidebar',
        // Below `lg`: anchored overlay drawer with a shadow.
        'max-lg:absolute max-lg:bottom-0 max-lg:end-0 max-lg:top-[44px] max-lg:z-30 max-lg:shadow-drawer',
        'max-lg:pb-[env(safe-area-inset-bottom)] max-lg:ps-[env(safe-area-inset-left)]',
        // E3: below `lg` the drawer takes the viewport width instead of overflowing it.
        'max-lg:w-[calc(100vw-1rem)] max-lg:max-w-[420px]',
        // G8: docked in-flow on desktop; the flex row keeps the canvas centred.
        'lg:static lg:inset-auto lg:shrink-0 lg:shadow-none',
        width === 'document' ? 'lg:w-[440px]' : drawerWidthClass,
      )}
    >
      <div className="flex shrink-0 items-center justify-between border-b border-border px-3 py-2">
        <h2 className="text-title text-foreground">{title}</h2>
        <Button
          ref={closeRef}
          variant="ghost"
          size="icon-xs"
          onClick={onClose}
          aria-label={`Close ${title}`}
        >
          <Close aria-hidden="true" />
        </Button>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-3 py-3">{children}</div>
    </aside>
  );
}
