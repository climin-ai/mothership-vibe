import type { ProviderProtocol } from '@mothership/shared';
import type { PricingFilter } from './model-filters';

export interface PopularProviderPreset {
  name: string;
  baseUrl: string;
  defaultModel: string;
  protocol: ProviderProtocol;
  vertexUrl?: string;
  note?: string;
  id?: string;
}

// Routes match the first protocol listed for each endpoint in providors.md.
export const POPULAR_PROVIDERS: PopularProviderPreset[] = [
  {
    name: 'OpenRouter',
    baseUrl: 'https://openrouter.ai/api/v1',
    defaultModel: 'openai/gpt-5',
    protocol: 'openai',
  },
  {
    name: 'Cloudflare AI Gateway',
    baseUrl: 'https://gateway.ai.cloudflare.com/v1/{account_id}/{gateway_id}/compat',
    defaultModel: 'openai/gpt-5-mini',
    protocol: 'openai',
  },
  {
    name: 'Vercel AI Gateway',
    baseUrl: 'https://ai-gateway.vercel.sh/v1',
    defaultModel: 'openai/gpt-5',
    protocol: 'openai',
  },
  {
    name: 'Portkey',
    baseUrl: 'https://aigw.portkey.ai/v1',
    defaultModel: '@openai-prod/gpt-4o',
    protocol: 'openai',
  },
  {
    name: 'LiteLLM',
    baseUrl: 'http://localhost:4000/v1',
    defaultModel: 'gpt-4o',
    protocol: 'openai',
  },
  {
    name: 'NanoGPT',
    baseUrl: 'https://api.nano-gpt.com/api/v1',
    defaultModel: 'openai/gpt-oss-120b',
    protocol: 'openai',
  },
  {
    name: 'Braintrust Gateway',
    baseUrl: 'https://gateway.braintrust.dev/v1',
    defaultModel: 'gemini-4-hydrogen',
    protocol: 'openai',
  },
  {
    name: 'Fireworks AI',
    baseUrl: 'https://api.fireworks.ai/inference/v1',
    defaultModel: 'accounts/fireworks/models/glm-5p3-flash',
    protocol: 'openai',
  },
  {
    name: 'NVIDIA NIM',
    baseUrl: 'https://integrate.api.nvidia.com/v1',
    defaultModel: 'google/gemma-3-12b-it',
    protocol: 'openai',
  },
  {
    name: 'Together AI',
    baseUrl: 'https://api.together.ai/v1',
    defaultModel: 'deepseek-ai/DeepSeek-V4.1-Flash',
    protocol: 'openai',
  },
  {
    name: 'Groq',
    baseUrl: 'https://api.groq.com/openai/v1',
    defaultModel: 'llama-3.1-8b-instant',
    protocol: 'openai',
  },
  {
    name: 'Cerebras',
    baseUrl: 'https://api.cerebras.ai/v1',
    defaultModel: 'gpt-oss-120b',
    protocol: 'openai',
  },
  {
    name: 'DeepInfra',
    baseUrl: 'https://api.deepinfra.com/v1/openai',
    defaultModel: 'deepseek-ai/DeepSeek-V3.2',
    protocol: 'openai',
  },
  {
    name: 'Replicate',
    baseUrl: '',
    defaultModel: '',
    protocol: 'openai',
    note: 'Replicate uses Predictions. Enter a compatible gateway URL, its model ID and its gateway key.',
  },
  {
    name: 'Nebius AI Studio',
    baseUrl: 'https://api.tokenfactory.nebius.com/v1',
    defaultModel: 'deepseek-ai/DeepSeek-R1-0528',
    protocol: 'openai',
  },
  {
    name: 'Amazon Bedrock',
    baseUrl: 'https://bedrock-runtime.{region}.amazonaws.com/openai/v1',
    defaultModel: 'openai.gpt-oss-120b-1:0',
    protocol: 'openai',
    note: 'Enter your AWS region. Model discovery depends on your runtime endpoint.',
  },
  {
    name: 'Google AI Studio / Vertex AI',
    baseUrl: 'https://generativelanguage.googleapis.com/v1beta/openai',
    defaultModel: 'gemini-helium',
    protocol: 'openai',
    vertexUrl:
      'https://{location}-aiplatform.googleapis.com/v1beta1/projects/{project_id}/locations/{location}/endpoints/openapi',
  },
  {
    name: 'Azure AI Foundry',
    baseUrl: 'https://{resource_name}.openai.azure.com/openai/v1',
    defaultModel: '',
    protocol: 'openai',
    note: 'Enter your Azure deployment name as the default model.',
  },
  {
    name: 'Hugging Face Inference',
    baseUrl: 'https://router.huggingface.co/v1',
    defaultModel: 'openai/gpt-oss-120b',
    protocol: 'openai',
  },
  {
    name: 'DigitalOcean Gradient',
    baseUrl: 'https://inference.do-ai.run/v1',
    defaultModel: 'openai-gpt-6.3-astra',
    protocol: 'openai',
  },
  {
    name: 'OpenAI',
    baseUrl: 'https://api.openai.com/v1',
    defaultModel: 'gpt-6.3-astra',
    protocol: 'openai',
  },
  {
    name: 'Anthropic',
    baseUrl: 'https://api.anthropic.com/v1',
    defaultModel: 'claude-opus-5-5',
    protocol: 'messages',
  },
  {
    name: 'Mistral AI',
    baseUrl: 'https://api.mistral.ai/v1',
    defaultModel: 'mistral-small-latest',
    protocol: 'openai',
  },
  {
    name: 'xAI',
    baseUrl: 'https://api.x.ai/v1',
    defaultModel: 'grok-4.7',
    protocol: 'openai',
  },
  {
    name: 'DeepSeek',
    baseUrl: 'https://api.deepseek.com',
    defaultModel: 'deepseek-flash',
    protocol: 'openai',
  },
  {
    name: 'Custom provider',
    baseUrl: '',
    defaultModel: '',
    protocol: 'openai',
  },
];

const key = (id: string) => 'vibe.provider.tier.' + id;
export function providerTier(id: string): PricingFilter {
  try {
    const value = localStorage.getItem(key(id));
    return value === 'free' || value === 'paid' ? value : 'all';
  } catch {
    return 'all';
  }
}

export function saveProviderTier(id: string, value: PricingFilter): void {
  if (value === 'all') localStorage.removeItem(key(id));
  else localStorage.setItem(key(id), value);
}
