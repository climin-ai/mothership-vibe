import { describe, expect, it } from 'vitest';
import { usageSummarySchema } from '../usage.schema';

const slice = (key: string, label: string) => ({
  key,
  label,
  runs: 1,
  input_tokens: 10,
  output_tokens: 5,
  cost: null,
});

describe('Phase 9 MR-6 usage by_role contract', () => {
  const summary = {
    range: '7d',
    from: '2026-12-14T10:00:00.000Z',
    to: '2026-12-21T10:00:00.000Z',
    totals: { runs: 2, input_tokens: 20, output_tokens: 10, cache_read_tokens: 0, cost: null },
    by_day: [{ day: '2026-12-21', runs: 2, input_tokens: 20, output_tokens: 10, cost: null }],
    by_provider: [slice('prov_a', 'Provider A')],
    by_model: [slice('m', 'm')],
    by_mode: [slice('code', 'code')],
    by_role: [slice('orchestrator', 'Orchestrator'), slice('executor', 'Executor')],
  };

  it('accepts by_role slices with nullable cost', () => {
    const parsed = usageSummarySchema.parse(summary);
    expect(parsed.by_role.map((row) => row.key)).toEqual(['orchestrator', 'executor']);
    expect(parsed.by_role[0]!.cost).toBeNull();
    expect(
      usageSummarySchema.parse({
        ...summary,
        by_role: [{ ...slice('executor', 'Executor'), cost: 0.25 }],
      }).by_role[0]!.cost,
    ).toBe(0.25);
  });

  it('requires by_role and rejects negative or malformed values', () => {
    const { by_role: _removed, ...withoutRole } = summary;
    expect(usageSummarySchema.safeParse(withoutRole).success).toBe(false);
    expect(
      usageSummarySchema.safeParse({
        ...summary,
        by_role: [{ ...slice('executor', 'Executor'), input_tokens: -1 }],
      }).success,
    ).toBe(false);
  });
});
