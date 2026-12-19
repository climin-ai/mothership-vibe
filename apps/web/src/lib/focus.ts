/**
 * DOM focus helpers shared by overlays.
 *
 * Tab containment must use the real tab order: elements with `tabIndex < 0`
 * (including roving radio options and hidden menu items) are not tab stops,
 * and hidden/inert/disabled elements must be excluded even when they match a
 * CSS selector.
 */
export function isVisibleElement(element: Element | null | undefined): element is HTMLElement {
  if (!(element instanceof HTMLElement)) return false;
  if (element.closest('[inert]')) return false;
  if (element.getClientRects().length === 0) return false;
  const style = getComputedStyle(element);
  return style.display !== 'none' && style.visibility !== 'hidden';
}

export function isTabbableElement(element: HTMLElement): boolean {
  if (element.tabIndex < 0) return false;
  if (
    'disabled' in element &&
    typeof (element as HTMLButtonElement).disabled === 'boolean' &&
    (element as HTMLButtonElement).disabled
  ) {
    return false;
  }
  if (element.hasAttribute('disabled')) return false;
  return isVisibleElement(element);
}

export function getTabbableElements(root: HTMLElement): HTMLElement[] {
  const selector = 'a[href], button, input, select, textarea, summary, [tabindex]';
  return Array.from(root.querySelectorAll<HTMLElement>(selector)).filter(isTabbableElement);
}

/** A connected, visible, enabled, non-inert element that can safely receive focus. */
export function isUsableFocusTarget(element: Element | null | undefined): element is HTMLElement {
  return element instanceof HTMLElement && element.isConnected && isTabbableElement(element);
}

/** Pick the first usable candidate in priority order. */
export function pickUsableFocusTarget<T>(
  candidates: Array<T | null | undefined>,
  isUsable: (candidate: T) => boolean,
): T | null {
  for (const candidate of candidates) {
    if (candidate != null && isUsable(candidate)) return candidate;
  }
  return null;
}

/**
 * Resolve a surviving focus target for overlay restoration. Explicit candidates
 * are checked in priority order; when none are usable, the first tabbable
 * control in the fallback root (normally `<main>`) is used. Never returns body.
 */
export function findUsableFocusTarget(
  candidates: Array<Element | null | undefined>,
  fallbackRoot?: ParentNode | null,
): HTMLElement | null {
  const explicit = pickUsableFocusTarget(
    candidates.filter((candidate): candidate is HTMLElement => candidate instanceof HTMLElement),
    isUsableFocusTarget,
  );
  if (explicit) return explicit;

  const root = fallbackRoot instanceof HTMLElement ? fallbackRoot : document.querySelector('main');
  if (!(root instanceof HTMLElement)) return null;
  return pickUsableFocusTarget(getTabbableElements(root), isUsableFocusTarget);
}
