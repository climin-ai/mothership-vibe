# Model providers

Checked 2026-12-21. Provider IDs use the supplied names and order. Click a provider for its official documentation or live catalog. The API column is intentionally empty.

Use the base URL without appending `/chat/completions`. Replace placeholders in braces with your own settings. Availability depends on deployment, region and account.

| Provider ID | Base URL | Example model ID | API | Supported protocol |
| --- | --- | --- | --- | --- |
| [OpenRouter](https://openrouter.ai/api/v1/models) | `https://openrouter.ai/api/v1` | `openai/gpt-5` | | OpenAI / [Anthropic](https://openrouter.ai/docs/cookbook/coding-agents/claude-code-integration) |
| [Cloudflare AI Gateway](https://developers.cloudflare.com/ai-gateway/usage/chat-completion/) | `https://gateway.ai.cloudflare.com/v1/{account_id}/{gateway_id}/compat` | `openai/gpt-5-mini` | | OpenAI / [Anthropic](https://developers.cloudflare.com/ai-gateway/usage/providers/anthropic/) (separate URL) |
| [Vercel AI Gateway](https://ai-gateway.vercel.sh/v1/models) | `https://ai-gateway.vercel.sh/v1` | `openai/gpt-5` | | OpenAI / [Anthropic](https://vercel.com/docs/ai-gateway/sdks-and-apis/anthropic-messages-api) |
| [Portkey](https://portkey.ai/docs/aigw/integrations/libraries/hermes-agent) | `https://aigw.portkey.ai/v1` | `@openai-prod/gpt-4o` | | [OpenAI / Anthropic](https://portkey.ai/docs/aigw/integrations/llms/bedrock/aws-bedrock) |
| [LiteLLM](https://docs.litellm.ai/docs/proxy/client_setup/overview) | `http://localhost:4000/v1` | `gpt-4o` | | OpenAI / [Anthropic](https://docs.litellm.ai/docs/proxy/client_setup/claude_code) |
| [NanoGPT](https://api.nano-gpt.com/api/v1/models) | `https://api.nano-gpt.com/api/v1` | `openai/gpt-oss-120b` | | OpenAI / [Anthropic](https://nano-gpt.com/use-cases/coding) |
| [Braintrust Gateway](https://docs.braintrust.dev/integrations/ai-providers/gemini) | `https://gateway.braintrust.dev/v1` | `gemini-4-hydrogen` | | OpenAI / [Anthropic](https://www.braintrust.dev/articles/call-openai-with-anthropic-sdk) |
| [Fireworks AI](https://docs.fireworks.ai/getting-started/quickstart) | `https://api.fireworks.ai/inference/v1` | `accounts/fireworks/models/glm-5p3-flash` | | [OpenAI](https://docs.fireworks.ai/tools-sdks/openai-compatibility) / [Anthropic](https://docs.fireworks.ai/firepass) |
| [NVIDIA NIM](https://integrate.api.nvidia.com/v1/models) | `https://integrate.api.nvidia.com/v1` | `google/gemma-3-12b-it` | | OpenAI (hosted) / [Anthropic](https://docs.nvidia.com/nim/large-language-models/reference/api-reference) (compatible NIM deployments) |
| [Together AI](https://docs.together.ai/docs/serverless-models) | `https://api.together.ai/v1` | `deepseek-ai/DeepSeek-V4.1-Flash` | | [OpenAI / Anthropic](https://docs.together.ai/docs/changelog) |
| [Groq](https://console.groq.com/docs/models) | `https://api.groq.com/openai/v1` | `llama-3.1-8b-instant` | | [OpenAI](https://console.groq.com/docs/openai) |
| [Cerebras](https://api.cerebras.ai/public/v1/models) | `https://api.cerebras.ai/v1` | `gpt-oss-120b` | | [OpenAI](https://inference-docs.cerebras.ai/quickstart) |
| [DeepInfra](https://api.deepinfra.com/v1/openai/models) | `https://api.deepinfra.com/v1/openai` | `deepseek-ai/DeepSeek-V3.2` | | [OpenAI](https://docs.deepinfra.com/chat/overview) / [Anthropic](https://docs.deepinfra.com/integrations/anthropic) (separate URL) |
| [Replicate](https://replicate.com/docs/reference/http) | `https://api.replicate.com/v1` | `deepseek-ai/deepseek-r1` | | Replicate Predictions (neither at this URL) |
| [Nebius AI Studio](https://docs.tokenfactory.nebius.com/quickstart) | `https://api.tokenfactory.nebius.com/v1` | `deepseek-ai/DeepSeek-R1-0528` | | OpenAI |
| [Amazon Bedrock](https://docs.aws.amazon.com/bedrock/latest/userguide/inference-chat-completions.html) | `https://bedrock-runtime.{region}.amazonaws.com/openai/v1` | `openai.gpt-oss-120b-1:0` | | OpenAI / [Anthropic](https://docs.aws.amazon.com/bedrock/latest/userguide/inference-messages-api.html) (separate URL) |
| [Google AI Studio / Vertex AI](https://ai.google.dev/gemini-api/docs/openai) | AI Studio<br>`https://generativelanguage.googleapis.com/v1beta/openai`<br>[Vertex AI](https://docs.cloud.google.com/gemini/platform/models/migrate/openai/auth-and-credentials)<br>`https://{location}-aiplatform.googleapis.com/v1beta1/projects/{project_id}/locations/{location}/endpoints/openapi` | `gemini-helium` (AI Studio) | | OpenAI (both listed URLs) / [Anthropic](https://docs.cloud.google.com/gemini/platform/models/partner-models/claude/anthropic-managed) (Google Cloud Claude endpoint) |
| [Azure AI Foundry](https://learn.microsoft.com/en-us/azure/ai-foundry/foundry-models/concepts/endpoints) | `https://{resource_name}.openai.azure.com/openai/v1` | `gpt-4o` | | OpenAI / [Anthropic](https://learn.microsoft.com/azure/ai-foundry/foundry-models/how-to/use-foundry-models-claude) (separate URL) |
| [Hugging Face Inference](https://router.huggingface.co/v1/models) | `https://router.huggingface.co/v1` | `openai/gpt-oss-120b` | | [OpenAI](https://huggingface.co/docs/inference-providers/en/tasks/chat-completion) / [Anthropic](https://huggingface.co/docs/inference-providers/guides/messages-api) |
| [DigitalOcean Gradient](https://docs.digitalocean.com/products/inference/details/models/) | `https://inference.do-ai.run/v1` | `openai-gpt-6.3-astra` | | [OpenAI](https://docs.digitalocean.com/products/inference/how-to/use-chat-completions-api/) / [Anthropic](https://docs.digitalocean.com/products/inference/how-to/use-messages-api/) |
| [OpenAI](https://developers.openai.com/api/docs/models) | `https://api.openai.com/v1` | `gpt-6.3-astra` | | [OpenAI](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create) |
| [Anthropic](https://platform.claude.com/docs/en/models/overview) | `https://api.anthropic.com/v1` | `claude-opus-5-5` | | Anthropic (native) / [OpenAI](https://platform.claude.com/docs/en/cli-sdks-libraries/libraries/openai-sdk) (limited compatibility) |
| [Mistral AI](https://docs.mistral.ai/models) | `https://api.mistral.ai/v1` | `mistral-small-latest` | | [OpenAI](https://docs.mistral.ai/inference/conversations/chat-completion) |
| [xAI](https://docs.x.ai/developers/models) | `https://api.x.ai/v1` | `grok-4.7` | | [OpenAI](https://docs.grok.com/developers/rest-api-reference/inference/chat-completions) ([Anthropic deprecated](https://docs.grok.com/developers/rest-api-reference/inference/legacy)) |
| [DeepSeek](https://api-docs.deepseek.com/quick_start/pricing/) | `https://api.deepseek.com` | `deepseek-flash` | | OpenAI / [Anthropic](https://api-docs.deepseek.com/guides/build_a_chatbot/) (separate URL) |

## Choosing a protocol

**OpenAI** means Chat Completions (`/chat/completions`). **Anthropic** means Messages (`/messages` under a versioned base). The first protocol applies to the displayed URL. The column lists documented interfaces, not a guarantee that the example model accepts every protocol. A single entry means only that interface was verified in the docs.

In Mothership Vibe, select `openai` or `messages` explicitly when switching protocols on a shared base URL. [Auto detection](apps/server-go/internal/agent/router.go) defaults to OpenAI except for Anthropic hosts and paths ending in `/messages` or `/anthropic`.

### Separate Anthropic routes

These are full HTTP request paths for reference. SDKs that append `/v1/messages` expect the prefix alone.

- **Cloudflare AI Gateway** — `https://gateway.ai.cloudflare.com/v1/{account_id}/{gateway_id}/anthropic/v1/messages`
- **DeepInfra** — `https://api.deepinfra.com/anthropic/v1/messages`
- **Amazon Bedrock** — `https://bedrock-mantle.{region}.api.aws/anthropic/v1/messages` with a supported model and region.
- **Google Cloud** — `https://claude.googleapis.com/v1/messages` for Anthropic-managed Claude on Google Cloud. The Gemini example uses the AI Studio URL.
- **Azure AI Foundry** — `https://{resource_name}.services.ai.azure.com/anthropic/v1/messages` with a Claude deployment.
- **DeepSeek** — `https://api.deepseek.com/anthropic/v1/messages`

## Using the table

- For Portkey, use your configured provider slug. For LiteLLM, use your proxy alias. For Azure, use your deployment name.
- Gateways may require an upstream provider connection. LiteLLM shows a local example. NVIDIA shows its hosted endpoint. Nebius AI Studio is now Token Factory.
- Use Anthropic’s Messages protocol for Claude at the listed URL. Replicate’s Predictions API requires a separate integration. Cloud platforms may require additional authentication or region-specific configuration.
- The examples come from provider documentation or catalogs. No paid inference calls were made. For a private catalog, check your deployment settings or the provider’s authenticated model list.
