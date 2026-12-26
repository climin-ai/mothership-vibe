import { expect, it, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { POPULAR_PROVIDERS, providerTier, saveProviderTier } from '../provider-presets';
import { filterModels } from '../model-filters';

it('includes every reference provider and a blank custom route', () => {
  const names = readFileSync(new URL('../../../../../providers.md', import.meta.url), 'utf8')
    .split('\n')
    .filter((line) => line.startsWith('| ['))
    .map((line) => line.split(']')[0]?.slice(3));
  expect(names).toHaveLength(25);
  expect(POPULAR_PROVIDERS.map((p) => p.name)).toEqual([...names, 'Custom provider']);
  expect(POPULAR_PROVIDERS.find((p) => p.name === 'Anthropic')?.protocol).toBe('messages');
  expect(POPULAR_PROVIDERS.at(-1)?.baseUrl).toBe('');
  expect(POPULAR_PROVIDERS.find((p) => p.name === 'Replicate')?.baseUrl).toBe('');
});

it('keeps filters per provider and drops reclassified models on refresh', () => {
  const values = new Map<string, string>();
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => values.get(key),
    setItem: (key: string, value: string) => values.set(key, value),
    removeItem: (key: string) => values.delete(key),
  });
  try {
    const model = { id: 'm', label: 'Example', supports_vision: false };
    saveProviderTier('a', 'free');
    const pricingFilter = providerTier('a');
    expect(providerTier('b')).toBe('all');
    expect(filterModels([{ ...model, pricing_tier: 'free' }], { pricingFilter })).toHaveLength(1);
    expect(filterModels([{ ...model, pricing_tier: 'paid' }], { pricingFilter })).toEqual([]);
    saveProviderTier('a', 'all');
    expect(providerTier('a')).toBe('all');
  } finally {
    vi.unstubAllGlobals();
  }
});
