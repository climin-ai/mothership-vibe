import { describe, expect, it } from 'vitest';
import { diffCount, formatCost, formatLogTime } from '../utils';

/**
 * Regression for the stray "-0" in diff counts.
 *
 * The rule was duplicated in the summary bar and in every per-file row, so a fix
 * applied to one and missed the other. Both now call this function, and the
 * zero side is hidden in either direction, not just for deletions.
 */
describe('diffCount', () => {
  it('shows additions only when there are no deletions', () => {
    expect(diffCount(3, 0)).toEqual({ added: '+3', removed: null });
  });

  it('shows deletions only when there are no additions', () => {
    expect(diffCount(0, 2)).toEqual({ added: null, removed: '−2' });
  });

  it('shows both sides when both changed', () => {
    expect(diffCount(4, 1)).toEqual({ added: '+4', removed: '−1' });
  });

  it('never renders a zero count as a signed number', () => {
    const { added, removed } = diffCount(0, 0);

    expect(added).toBe('+0');
    expect(removed).toBeNull();
  });

  it('uses a true minus sign, not a hyphen', () => {
    const { removed } = diffCount(1, 7);

    expect(removed).toBe('−7');
    expect(removed).not.toContain('-');
  });
});

/**
 * D6: an unavailable price is not a zero price. The API reports `null` while no
 * price table exists, and the drawer must not render that as `$0.00`.
 */
describe('formatCost', () => {
  it('says unavailable when no price is known', () => {
    expect(formatCost(null)).toBe('unavailable');
    expect(formatCost(undefined)).toBe('unavailable');
  });

  it('renders a genuine zero as a real amount', () => {
    expect(formatCost(0)).toBe('$0.00');
  });

  it('renders a known cost', () => {
    expect(formatCost(0.042)).toBe('$0.04');
    expect(formatCost(0.0042)).toBe('$0.0042');
  });
});

describe('formatLogTime', () => {
  it('extracts the UTC clock from an ISO timestamp', () => {
    expect(formatLogTime('2026-12-19T11:05:30.000Z')).toBe('11:05:30');
  });

  it('falls back to a dash for unparseable values', () => {
    expect(formatLogTime('')).toBe('—');
    expect(formatLogTime('not-a-timestamp')).toBe('—');
  });
});
