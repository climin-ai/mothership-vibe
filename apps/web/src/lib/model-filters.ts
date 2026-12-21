import {
  isVisionSupported,
  MODEL_CATALOGS,
  type ProviderDto,
  type ProviderModelOption,
  type ProviderSlug,
} from '@mothership/shared';

/**
 * G4 — pure filtering/counting helpers for the provider model picker.
 */
export type PricingFilter = 'all' | 'free' | 'paid';

export interface ModelFilterOptions {
  query?: string;
  pricingFilter?: PricingFilter;
}

/** Effective pricing tier: trusts explicit API values and infers `:free` suffixes. */
export function effectivePricingTier(model: Pick<ProviderModelOption, 'id' | 'pricing_tier'>): 'free' | 'paid' | 'unknown' {
  if (model.pricing_tier === 'free' || model.pricing_tier === 'paid') return model.pricing_tier;
  if (/:free$/i.test(model.id.trim())) return 'free';
  return 'unknown';
}

export function filterModels(
  models: ProviderModelOption[],
  options: ModelFilterOptions = {},
): ProviderModelOption[] {
  const needle = (options.query ?? '').trim().toLowerCase();
  const filter = options.pricingFilter ?? 'all';

  return models.filter((model) => {
    const tier = effectivePricingTier(model);
    if (filter === 'free' && tier !== 'free') return false;
    if (filter === 'paid' && tier !== 'paid') return false;
    if (needle.length === 0) return true;
    return model.id.toLowerCase().includes(needle) || model.label.toLowerCase().includes(needle);
  });
}

export function countModelsByPricing(models: ProviderModelOption[]): Record<PricingFilter, number> {
  return {
    all: models.length,
    free: models.filter((model) => effectivePricingTier(model) === 'free').length,
    paid: models.filter((model) => effectivePricingTier(model) === 'paid').length,
  };
}

export function emptyModelsMessage(filter: PricingFilter, query: string): string {
  if (filter === 'free') {
    return 'No free models match. This provider may not list prices. Try All.';
  }
  if (filter === 'paid') {
    return 'No paid models match. This provider may not list prices. Try All.';
  }
  return query.trim().length > 0 ? 'No models match that search.' : 'No models available yet.';
}

/** Local fallback used before/if live discovery fails: verified catalog + default. */
export function fallbackModelOptions(
  provider: Pick<ProviderDto, 'slug' | 'default_model'>,
): ProviderModelOption[] {
  const options: ProviderModelOption[] = [];
  const seen = new Set<string>();
  const catalog = MODEL_CATALOGS[provider.slug as ProviderSlug] ?? [];

  for (const entry of catalog) {
    if (seen.has(entry.id)) continue;
    seen.add(entry.id);
    options.push({
      id: entry.id,
      label: entry.label,
      ...(entry.contextLimit !== undefined ? { context_limit: entry.contextLimit } : {}),
      pricing_tier: 'unknown',
      supports_vision: isVisionSupported(provider.slug, entry.id),
      ...(entry.supportedInputs !== undefined ? { supported_inputs: entry.supportedInputs } : {}),
      ...(entry.supportsReasoning !== undefined
        ? { supports_reasoning: entry.supportsReasoning }
        : {}),
      ...(entry.reasoningLevels !== undefined ? { reasoning_levels: entry.reasoningLevels } : {}),
    });
  }

  const defaultModel = provider.default_model.trim();
  if (defaultModel.length > 0 && !seen.has(defaultModel)) {
    options.push({
      id: defaultModel,
      label: defaultModel,
      pricing_tier: 'unknown',
      supports_vision: isVisionSupported(provider.slug, defaultModel),
    });
  }

  return options;
}
