/**
 * G8 — pure scroll math for the sticky chat canvas auto-follow behaviour.
 *
 * Keeping the geometry in pure helpers makes the thresholds deterministic and
 * unit-testable without a browser.
 */
export const AUTO_SCROLL_THRESHOLD_PX = 80;

export interface ScrollMetrics {
  scrollHeight: number;
  scrollTop: number;
  clientHeight: number;
}

export function distanceFromBottom(metrics: ScrollMetrics): number {
  return Math.max(0, metrics.scrollHeight - metrics.scrollTop - metrics.clientHeight);
}

export function isNearBottom(
  metrics: ScrollMetrics,
  threshold = AUTO_SCROLL_THRESHOLD_PX,
): boolean {
  return distanceFromBottom(metrics) <= threshold;
}

export function hasScrollableOverflow(metrics: ScrollMetrics, minOverflowPx = 24): boolean {
  return metrics.scrollHeight - metrics.clientHeight > minOverflowPx;
}
