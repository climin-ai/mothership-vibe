import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('C2: usage summary endpoint + Usage card + Settings → Usage', () => {
  it('the api client exposes summary and clear over /usage', () => {
    const client = source('lib/api.ts');
    expect(client).toContain("get<UsageSummary>(`/usage/summary?range=${encodeURIComponent(range)}`)");
    expect(client).toContain("del<UsageClearResponse>('/usage')");
    expect(client).toContain("summary: (range: UsageRange = '7d')");
  });

  it('the cockpit Usage card shows 7-day tokens with a meter, — when empty', () => {
    const page = source('pages/CockpitPage.tsx');
    expect(page).toContain("api.usage.summary('7d')");
    expect(page).toContain("const usageValue = usageHasData ? formatCount(usageTotals) : '—';");
    expect(page).toContain("const usageStatus = usageHasData");
    expect(page).toContain("'No usage yet'");
    expect(page).toContain('meter={usageMeter}');
  });

  it('ShortcutCard renders the optional micro meter', () => {
    const card = source('components/cockpit/ShortcutCard.tsx');
    expect(card).toContain('meter?: number[] | null');
    expect(card).toContain('meter.map((fill, index)');
  });

  it('Settings mounts the Usage section on the usage panel', () => {
    const dialog = source('components/settings/SettingsDialog.tsx');
    expect(dialog).toContain("activeSection === 'usage' ? <UsageSection /> : null");
    expect(dialog).toContain("from '@/components/settings/UsageSection'");
  });

  it('the Usage section has ranges, totals, chart + text alternative, empty state and clear', () => {
    const section = source('components/settings/UsageSection.tsx');
    expect(section).toContain('USAGE_RANGES.map');
    expect(section).toContain('aria-pressed={range === value}');
    expect(section).toContain("label: 'Input tokens'");
    expect(section).toContain('value={stat.numeric}');
    expect(section).toContain('Cost');
    expect(section).toContain('formatUsd(summary.totals.cost)');
    // Chart and its table alternative share the by_day data.
    expect(section).toContain('aria-hidden="true"');
    expect(section).toContain('<table');
    expect(section).toContain('<caption className="sr-only">Tokens by day</caption>');
    // Exact empty state copy and the clear action.
    expect(section).toContain('No usage yet. Start a session to see it here.');
    expect(section).toContain('Clear usage history');
    expect(section).toContain('api.usage.clear()');
    // Usage aggregates never carry prompt or response text — assert the
    // component never renders raw message content fields.
    expect(section).not.toMatch(/\.content\b/);
  });
});
