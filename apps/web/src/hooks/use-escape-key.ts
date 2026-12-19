import { useEffect, useRef } from 'react';
import { pushEscapeHandler } from '@/lib/escape-stack';

/**
 * Register the active overlay's Escape handler in the shared stack.
 *
 * Returning `false` from the handler lets a native/UI-SDK dialog handle Escape
 * itself; any other return value consumes the event so lower overlays stay open.
 */
export function useEscapeKey(
  active: boolean,
  handler: (event: KeyboardEvent) => boolean | void,
  priority = 0,
): void {
  const handlerRef = useRef(handler);
  handlerRef.current = handler;

  useEffect(() => {
    if (!active) return;
    return pushEscapeHandler((event) => handlerRef.current(event), priority);
  }, [active, priority]);
}
