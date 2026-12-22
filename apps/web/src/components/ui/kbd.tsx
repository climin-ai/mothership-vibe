import type * as React from 'react';
import { cn } from '@/lib/utils';

/** kbd chip (DESIGN.md §3/§5.7): mono text-micro on muted with a hairline. */
export const kbdClass =
  'rounded-sm border border-border bg-muted px-1.5 py-0.5 font-mono text-micro leading-none text-muted-foreground';

function Kbd({ className, ...props }: React.ComponentProps<'kbd'>) {
  return <kbd data-slot="kbd" className={cn(kbdClass, className)} {...props} />;
}

export { Kbd };
