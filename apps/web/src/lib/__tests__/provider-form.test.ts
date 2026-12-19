import { describe, expect, it } from 'vitest';
import { buildProviderCreateInput, deriveProviderSlug } from '../provider-form';

describe('G2 provider form', () => {
  it('derives a valid slug from the provider name', () => {
    expect(deriveProviderSlug('Local vLLM')).toBe('local-vllm');
    expect(deriveProviderSlug('  My  API -- Gateway! ')).toBe('my-api-gateway');
    expect(deriveProviderSlug('---')).toBe('');
  });

  it('builds a valid create payload with optional key and default flag', () => {
    const result = buildProviderCreateInput({
      name: 'Local vLLM',
      baseUrl: 'http://127.0.0.1:8000/v1',
      defaultModel: 'qwen3-coder',
      apiKey: 'secret-key',
      isDefault: true,
    });

    expect(result.error).toBeNull();
    expect(result.input).toEqual({
      name: 'Local vLLM',
      slug: 'local-vllm',
      base_url: 'http://127.0.0.1:8000/v1',
      default_model: 'qwen3-coder',
      api_key: 'secret-key',
      is_default: true,
    });
  });

  it('omits an empty key and rejects invalid fields', () => {
    const noKey = buildProviderCreateInput({
      name: 'Local',
      baseUrl: 'https://api.example.com/v1',
      defaultModel: 'model',
      apiKey: '   ',
      isDefault: false,
    });
    expect(noKey.input).not.toHaveProperty('api_key');
    expect(noKey.input).not.toHaveProperty('is_default');

    expect(
      buildProviderCreateInput({
        name: '',
        baseUrl: 'https://api.example.com/v1',
        defaultModel: 'model',
        apiKey: '',
        isDefault: false,
      }).error,
    ).toMatch(/name/i);

    expect(
      buildProviderCreateInput({
        name: 'Local',
        baseUrl: 'file:///etc/passwd',
        defaultModel: 'model',
        apiKey: '',
        isDefault: false,
      }).error,
    ).toMatch(/http/i);

    expect(
      buildProviderCreateInput({
        name: 'Local',
        baseUrl: 'https://api.example.com/v1',
        defaultModel: '   ',
        apiKey: '',
        isDefault: false,
      }).error,
    ).toMatch(/model/i);
  });
});
