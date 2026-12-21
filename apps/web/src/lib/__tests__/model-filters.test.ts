import { describe, expect, it } from 'vitest';
import type { ProviderModelOption } from '@mothership/shared';
import {
  countModelsByPricing,
  emptyModelsMessage,
  fallbackModelOptions,
  filterModels,
} from '../model-filters';

const models: ProviderModelOption[] = [
  {
    id: 'auto',
    label: 'Nexus Auto',
    pricing_tier: 'unknown',
    supports_vision: true,
  },
  {
    id: 'vendor/free-model:free',
    label: 'Free Model',
    context_limit: 8192,
    pricing_tier: 'free',
    supports_vision: false,
  },
  {
    id: 'vendor/paid-model',
    label: 'Paid Model',
    context_limit: 128000,
    pricing_tier: 'paid',
    supports_vision: false,
  },
  {
    id: 'vendor/other-free:free',
    label: 'Other Free',
    pricing_tier: 'free',
    supports_vision: false,
  },
];

describe('G4 model filters', () => {
  it('filters by All, Free and Paid', () => {
    expect(filterModels(models, { pricingFilter: 'all' })).toHaveLength(4);
    expect(filterModels(models, { pricingFilter: 'free' }).map((m) => m.id)).toEqual([
      'vendor/free-model:free',
      'vendor/other-free:free',
    ]);
    expect(filterModels(models, { pricingFilter: 'paid' }).map((m) => m.id)).toEqual([
      'vendor/paid-model',
    ]);
  });

  it('combines text search with the pricing filter across id and label', () => {
    expect(
      filterModels(models, { pricingFilter: 'free', query: 'free model' }).map((m) => m.id),
    ).toEqual(['vendor/free-model:free']);
    expect(filterModels(models, { pricingFilter: 'paid', query: 'free' })).toEqual([]);
    expect(filterModels(models, { query: 'NEXUS' }).map((m) => m.id)).toEqual(['auto']);
  });

  it('computes All/Free/Paid counts', () => {
    expect(countModelsByPricing(models)).toEqual({ all: 4, free: 2, paid: 1 });
    expect(countModelsByPricing([])).toEqual({ all: 0, free: 0, paid: 0 });
  });

  it('returns helpful empty-filter messages', () => {
    expect(emptyModelsMessage('free', '')).toBe(
      'No free models match. This provider may not list prices. Try All.',
    );
    expect(emptyModelsMessage('paid', '')).toBe(
      'No paid models match. This provider may not list prices. Try All.',
    );
    expect(emptyModelsMessage('all', 'zzz')).toBe('No models match that search.');
  });

  it('infers free tier for :free model IDs when API tier is unknown', () => {
    const unknownFree: ProviderModelOption[] = [
      {
        id: 'z-ai/glm-5.3:free',
        label: 'z-ai/glm-5.3:free',
        pricing_tier: 'unknown',
        supports_vision: false,
      },
    ];
    expect(countModelsByPricing(unknownFree)).toEqual({ all: 1, free: 1, paid: 0 });
    expect(filterModels(unknownFree, { pricingFilter: 'free' })).toHaveLength(1);
  });

  it('builds local fallback options from verified catalog + default model', () => {
    const options = fallbackModelOptions({
      slug: 'fireworks',
      default_model: 'custom-default',
    });
    expect(options.map((m) => m.id)).toEqual(['auto', 'custom-default']);
    expect(options[0]).toMatchObject({ label: 'Nexus Auto', supports_vision: true });
    expect(options[1]).toMatchObject({ supports_vision: false, pricing_tier: 'unknown' });
  });
});
