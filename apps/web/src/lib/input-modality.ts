/**
 * Input-modality tracking for focus rings (DESIGN.md §7).
 *
 * Focus rings should appear for keyboard navigation, not for pointer clicks.
 * Browsers' `:focus-visible` alone still rings the composer on a click (text
 * inputs always match it) and rings a dialog trigger when a mouse-closed
 * dialog restores focus to it. So we track the last input modality on the
 * document root (`data-input-modality="pointer" | "keyboard"`):
 *
 * - any `pointerdown` → `pointer` (rings hidden; clicking stays clean);
 * - `Tab`, or navigation keys / shortcuts outside text fields → `keyboard`
 *   (rings show again). Typing, caret arrows and modifier shortcuts inside
 *   the composer do not flip back, so clicking in and typing stays clean.
 *
 * The initial value is `pointer`: nothing is ringed until the keyboard is
 * used, and the first `Tab` keydown lands before focus moves.
 */
const NAVIGATION_KEYS = new Set([
  'Tab',
  'ArrowUp',
  'ArrowDown',
  'ArrowLeft',
  'ArrowRight',
  'Home',
  'End',
  'PageUp',
  'PageDown',
  'Enter',
  ' ',
]);

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  if (target.isContentEditable) return true;
  const tag = target.tagName;
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT';
}

export function initializeInputModality(): void {
  if (typeof window === 'undefined') return;
  const root = document.documentElement;
  if (root.dataset.inputModalityReady === 'true') return;
  root.dataset.inputModalityReady = 'true';
  root.dataset.inputModality = 'pointer';

  const onPointerDown = () => {
    root.dataset.inputModality = 'pointer';
  };

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'Tab') {
      root.dataset.inputModality = 'keyboard';
      return;
    }
    if (isEditableTarget(event.target)) return;
    if (event.ctrlKey || event.metaKey || event.altKey || NAVIGATION_KEYS.has(event.key)) {
      root.dataset.inputModality = 'keyboard';
    }
  };

  window.addEventListener('pointerdown', onPointerDown, true);
  window.addEventListener('keydown', onKeyDown, true);
}
