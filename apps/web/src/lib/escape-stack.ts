import { isVisibleElement } from '@/lib/focus';

/**
 * Overlay Escape stack.
 *
 * Components register here with a visual layer priority; only the topmost
 * active handler runs. Native/UI-SDK dialogs and menus own Escape themselves
 * (they listen on the document), so the shared capture handler yields while one
 * of those layers is visibly open. A handler returning `false` also yields.
 */
type EscapeHandler = (event: KeyboardEvent) => boolean | void;

interface Entry {
  id: symbol;
  priority: number;
  handler: EscapeHandler;
}

const stack: Entry[] = [];
let listening = false;

function hasOpenUiSdkLayer(): boolean {
  if (typeof document === 'undefined') return false;
  return Array.from(
    document.querySelectorAll<HTMLElement>('[data-ui-sdk-dialog], [data-ui-sdk-menu]'),
  ).some(
    (element) =>
      !element.hasAttribute('data-closed') &&
      !element.closest('[data-closed]') &&
      isVisibleElement(element),
  );
}

function hasOpenListboxLayer(): boolean {
  if (typeof document === 'undefined') return false;
  return Array.from(document.querySelectorAll<HTMLElement>('[role="listbox"]')).some(
    (element) =>
      element.getAttribute('aria-hidden') !== 'true' &&
      !element.hasAttribute('inert') &&
      isVisibleElement(element),
  );
}

function topEntry(): Entry | null {
  let top: Entry | null = null;
  for (const entry of stack) {
    if (!top || entry.priority >= top.priority) top = entry;
  }
  return top;
}

function onKeyDown(event: KeyboardEvent): void {
  if (event.key !== 'Escape' || event.isComposing || stack.length === 0) return;
  // Preserve native / UI-SDK dialog and menu behavior (including their own
  // keyboard navigation and focus restoration), and let open listboxes
  // (e.g. beUI Select) handle Escape before closing an outer dialog.
  if (hasOpenUiSdkLayer() || hasOpenListboxLayer()) return;

  const top = topEntry();
  if (!top) return;
  const result = top.handler(event);
  if (result === false) return;
  event.preventDefault();
  event.stopPropagation();
  event.stopImmediatePropagation();
}

export function pushEscapeHandler(handler: EscapeHandler, priority = 0): () => void {
  const entry: Entry = { id: Symbol('escape'), priority, handler };
  stack.push(entry);

  if (!listening && typeof window !== 'undefined') {
    window.addEventListener('keydown', onKeyDown, true);
    listening = true;
  }

  return () => {
    const index = stack.findIndex((candidate) => candidate.id === entry.id);
    if (index !== -1) stack.splice(index, 1);
    if (stack.length === 0 && listening && typeof window !== 'undefined') {
      window.removeEventListener('keydown', onKeyDown, true);
      listening = false;
    }
  };
}

/** Test/diagnostic helper: number of currently registered overlays. */
export function escapeStackSize(): number {
  return stack.length;
}

/** Test-only reset for isolated unit tests. */
export function resetEscapeStackForTests(): void {
  stack.length = 0;
  if (listening && typeof window !== 'undefined') {
    window.removeEventListener('keydown', onKeyDown, true);
    listening = false;
  }
}
