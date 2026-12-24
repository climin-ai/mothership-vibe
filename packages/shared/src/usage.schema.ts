import { z } from 'zod';

/**
 * Usage-summary contracts (docs/API.md §6.18). The Go sidecar aggregates the
 * runs table; the schemas here mirror its JSON exactly so the web reads one
 * source of truth. Cost is null until a run carries a priced cost_usd — an
 * unpriced deployment never reports 0.
 */

export const USAGE_RANGES = ['24h', '7d', '30d', 'all'] as const;
export type UsageRange = (typeof USAGE_RANGES)[number];

export function isUsageRange(value: unknown): value is UsageRange {
  return typeof value === 'string' && (USAGE_RANGES as readonly string[]).includes(value);
}

export const usageTotalsSchema = z.object({
  runs: z.number().int().nonnegative(),
  input_tokens: z.number().int().nonnegative(),
  output_tokens: z.number().int().nonnegative(),
  cache_read_tokens: z.number().int().nonnegative(),
  cost: z.number().nonnegative().nullable(),
});
export type UsageTotals = z.infer<typeof usageTotalsSchema>;

export const usageDaySchema = z.object({
  /** UTC calendar day, `YYYY-MM-DD`. */
  day: z.string().min(1),
  runs: z.number().int().nonnegative(),
  input_tokens: z.number().int().nonnegative(),
  output_tokens: z.number().int().nonnegative(),
  cost: z.number().nonnegative().nullable(),
});
export type UsageDay = z.infer<typeof usageDaySchema>;

export const usageSliceSchema = z.object({
  key: z.string(),
  label: z.string(),
  runs: z.number().int().nonnegative(),
  input_tokens: z.number().int().nonnegative(),
  output_tokens: z.number().int().nonnegative(),
  cost: z.number().nonnegative().nullable(),
});
export type UsageSlice = z.infer<typeof usageSliceSchema>;

export const usageSummarySchema = z.object({
  range: z.enum(USAGE_RANGES),
  /** Inclusive start of the window (RFC3339); the cleared marker can sharpen it. */
  from: z.string(),
  /** Exclusive-ish end of the window (the summary's own now, RFC3339). */
  to: z.string(),
  totals: usageTotalsSchema,
  by_day: z.array(usageDaySchema),
  by_provider: z.array(usageSliceSchema),
  by_model: z.array(usageSliceSchema),
  by_mode: z.array(usageSliceSchema),
  /** Phase 9 MR-6: usage by logical model role (fallback keeps its role). */
  by_role: z.array(usageSliceSchema),
});
export type UsageSummary = z.infer<typeof usageSummarySchema>;

export const usageClearResponseSchema = z.object({
  cleared: z.literal(true),
  cleared_at: z.string().min(1),
});
export type UsageClearResponse = z.infer<typeof usageClearResponseSchema>;
