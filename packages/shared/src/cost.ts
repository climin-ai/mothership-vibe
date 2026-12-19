/**
 * D6: the cost-reporting contract.
 *
 * A cost is either **known** — `cost_usd` is a number, including a genuine `0`
 * for a model that is free — or **unavailable**, where `cost_usd` is `null`
 * because no price is known for that provider/model pair.
 *
 * The distinction matters. `sessions.total_cost_usd` and `runs.cost_usd` are
 * `NOT NULL DEFAULT 0.0`, so a deferred calculation leaves a stored `0` that
 * means "not calculated", not "free". Reporting that `0` as `$0.00` asserts a
 * fact the server cannot support, so the API reports `null` until a price exists.
 *
 * Full pricing calculations stay deferred: the specification defines no price
 * table, so no model is priced yet.
 */
export type CostStatus = 'known' | 'unavailable';

export interface CostReport {
  /** Cost in USD, or `null` when no price is known. */
  cost_usd: number | null;
  cost_status: CostStatus;
}

/**
 * Full model pricing is deferred, so nothing is priced.
 *
 * This is the single switch that flips when a price table is introduced: while
 * it is `true`, no response may claim a dollar figure.
 */
export const MODEL_PRICING_DEFERRED = true;

/**
 * Report a stored cost without inventing a price.
 *
 * `pricingAvailable` is explicit rather than inferred, so a caller cannot turn a
 * deferred `0` into a confident `$0.00` by accident.
 *
 * D6-R3: with pricing available, a value that is not a finite, non-negative
 * number is **unavailable**, not zero. Only a genuine `0` is a known zero — an
 * absent or corrupt figure is a gap, and rendering it as `$0.00` would claim a
 * free run.
 */
export function costReport(input: {
  storedCostUsd: number | null | undefined;
  pricingAvailable: boolean;
}): CostReport {
  if (!input.pricingAvailable) return { cost_usd: null, cost_status: 'unavailable' };

  const stored = input.storedCostUsd;

  if (typeof stored !== 'number' || !Number.isFinite(stored) || stored < 0) {
    return { cost_usd: null, cost_status: 'unavailable' };
  }

  // `-0` is a zero, and must not surface as a signed amount.
  return { cost_usd: stored === 0 ? 0 : stored, cost_status: 'known' };
}
