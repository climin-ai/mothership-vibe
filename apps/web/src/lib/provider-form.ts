import { providerBaseUrlSchema, providerCreateSchema } from '@mothership/shared';
import type { CreateProviderInput } from '@/lib/api';

/**
 * G2 — `+ Add Provider` form validation and slug derivation.
 *
 * The server remains the authority (`providerCreateSchema` / `POST /providers`);
 * this mirrors the same rules client-side so obvious mistakes never leave the
 * modal and a valid `^[a-z0-9-]+$` slug is derived from the display name.
 */
export interface AddProviderValues {
  name: string;
  baseUrl: string;
  protocol?: 'auto' | 'openai' | 'messages';
  defaultModel: string;
  apiKey: string;
  isDefault: boolean;
}

export function deriveProviderSlug(name: string): string {
  return name
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 60)
    .replace(/-+$/g, '');
}

export function buildProviderCreateInput(values: AddProviderValues): {
  input: CreateProviderInput | null;
  error: string | null;
} {
  const name = values.name.trim();
  const baseUrl = values.baseUrl.trim();
  const defaultModel = values.defaultModel.trim();
  const apiKey = values.apiKey.trim();

  if (name.length === 0) return { input: null, error: 'Enter a provider name.' };
  if (baseUrl.length === 0) return { input: null, error: 'Enter an API URL.' };

  const parsedUrl = providerBaseUrlSchema.safeParse(baseUrl);
  if (!parsedUrl.success) {
    return { input: null, error: 'Enter a valid API URL that starts with http:// or https://.' };
  }

  if (defaultModel.length === 0) {
    return { input: null, error: 'Enter a default model.' };
  }

  const slug = deriveProviderSlug(name);
  if (slug.length === 0) {
    return { input: null, error: 'Use letters or numbers in the provider name.' };
  }

  const input: CreateProviderInput = {
    name,
    slug,
    base_url: parsedUrl.data,
    default_model: defaultModel,
    ...(values.protocol && values.protocol !== 'auto' ? { protocol: values.protocol } : {}),
    ...(apiKey.length > 0 ? { api_key: apiKey } : {}),
    ...(values.isDefault ? { is_default: true } : {}),
  };

  const parsed = providerCreateSchema.safeParse(input);
  if (!parsed.success) {
    return { input: null, error: parsed.error.issues[0]?.message ?? 'Check the provider details.' };
  }

  return { input, error: null };
}
