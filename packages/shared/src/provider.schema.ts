import { z } from 'zod';

export const PROVIDER_MODEL_INPUTS = ['text', 'image', 'audio', 'tools'] as const;
export const providerModelInputSchema = z.enum(PROVIDER_MODEL_INPUTS);
export type ProviderModelInput = z.infer<typeof providerModelInputSchema>;

/**
 * Verified preset defaults and explicit vision opt-ins for built-in providers.
 * Live model IDs fetched from any provider (built-in or custom) are accepted as
 * trimmed non-empty strings; the catalog is not an allowlist
 * (docs/API.md §3.4, docs/DATABASE.md §2.1).
 */
export interface ModelCatalogEntry {
  id: string;
  label: string;
  /** Context capacity in tokens, when known. Drives the Context Ring. */
  contextLimit?: number;
  /**
   * F4: whether this model accepts image input. Absent means **vision disabled**
   * — an unknown or custom model is never assumed to support images
   * (docs/API.md §3.5.1, ARCHITECTURE.md §3.2.1).
   */
  supportsVision?: boolean;
  /** Provider-advertised input capabilities for display metadata only. */
  supportedInputs?: ProviderModelInput[];
  /** Provider-advertised reasoning support for display metadata only. */
  supportsReasoning?: boolean;
  /** Provider-advertised reasoning effort levels, when explicitly published. */
  reasoningLevels?: ReasoningEffort[];
}

export const PROVIDER_SLUGS = ['climin', 'fireworks', 'custom'] as const;

/** Default provider shipped on first boot: Climin AI Gateway. */
export const DEFAULT_PROVIDER_SLUG = 'climin' as const;
/** Default routing profile on the Climin AI Gateway. */
export const DEFAULT_PROVIDER_MODEL = 'climin/code-fast';
export type ProviderSlug = (typeof PROVIDER_SLUGS)[number];

export const providerSlugSchema = z.enum(PROVIDER_SLUGS);

export const MODEL_CATALOGS: Record<ProviderSlug, ModelCatalogEntry[]> = {
  fireworks: [
    {
      // Fireworks' auto-routing model. Context capacity is not published, so the
      // Context Ring reports it as unavailable rather than guessing.
      // Live-verified on Fireworks Nexus: `auto` routed an image to
      // deepseek-v4p1-flash-1214-ultrafast while direct kimi-k3p1-pro returned
      // 403 FORBIDDEN. Only this explicit opt-in enables vision.
      id: 'auto',
      label: 'Nexus Auto',
      supportsVision: true,
      supportedInputs: ['text', 'image', 'tools'],
    },
  ],
  // Climin AI Gateway routing profiles (https://api.climin.ai/v1). Plan tiers
  // cap context (Lite/Dev 256K, Pro 512K, Max 1M on Balanced/Reasoning); the
  // catalog reports the profile's verified capacity, and /v1/models is the
  // live source of truth for what the caller's key is allowed to use.
  climin: [
    {
      id: 'climin/code-fast',
      label: 'Climin Code Fast',
      contextLimit: 262_144,
      supportedInputs: ['text', 'tools'],
    },
    {
      id: 'climin/code-balanced',
      label: 'Climin Code Balanced',
      contextLimit: 1_048_576,
      supportedInputs: ['text', 'tools'],
    },
    {
      id: 'climin/code-reasoning',
      label: 'Climin Code Reasoning',
      contextLimit: 262_144,
      supportedInputs: ['text', 'tools'],
    },
  ],
  // Custom endpoints are BYOK: the catalog is intentionally empty.
  custom: [],
};

/** Reasoning effort levels, ordered from least to most compute. */
export const REASONING_EFFORTS = ['default', 'minimal', 'low', 'medium', 'high', 'max'] as const;
export const reasoningEffortSchema = z.enum(REASONING_EFFORTS);
export type ReasoningEffort = z.infer<typeof reasoningEffortSchema>;

export const REASONING_EFFORT_LABELS: Record<ReasoningEffort, string> = {
  default: 'Default',
  minimal: 'Minimal',
  low: 'Low',
  medium: 'Medium',
  high: 'High',
  max: 'Max',
};

/**
 * Any provider (built-in or custom) accepts a trimmed non-empty model ID,
 * including live-fetched IDs. The catalog is verified defaults, not an allowlist.
 */
export function isModelAllowedForProvider(_slug: string, modelId: string): boolean {
  return modelId.trim().length > 0;
}

/** G4: pricing tier reported by a provider's live `/models` endpoint. */
export const PROVIDER_MODEL_PRICING_TIERS = ['free', 'paid', 'unknown'] as const;
export const providerModelPricingTierSchema = z.enum(PROVIDER_MODEL_PRICING_TIERS);
export type ProviderModelPricingTier = z.infer<typeof providerModelPricingTierSchema>;

/** G4: normalized model option returned by `GET /api/v1/providers/:id/models`. */
export const providerModelOptionSchema = z
  .object({
    id: z.string().min(1),
    label: z.string().min(1),
    context_limit: z.number().int().positive().optional(),
    pricing_tier: providerModelPricingTierSchema,
    supports_vision: z.boolean(),
    supported_inputs: z.array(providerModelInputSchema).optional(),
    supports_reasoning: z.boolean().optional(),
    reasoning_levels: z.array(reasoningEffortSchema).optional(),
  })
  .strict();

export type ProviderModelOption = z.infer<typeof providerModelOptionSchema>;

/** Context capacity for a provider/model pair, when the catalog knows it. */
export function getContextLimit(slug: string, modelId: string): number | undefined {
  const catalog = MODEL_CATALOGS[slug as ProviderSlug];
  return catalog?.find((entry) => entry.id === modelId.trim())?.contextLimit;
}

/**
 * F4: whether a provider/model pair can accept image input.
 *
 * Only an explicit `supportsVision: true` in the static catalog enables vision.
 * An unknown model, a custom endpoint or an entry without the flag is disabled —
 * the pipeline must never send image bytes to a model that may not accept them.
 */
export function isVisionSupported(slug: string, modelId: string): boolean {
  const catalog = MODEL_CATALOGS[slug as ProviderSlug];
  return catalog?.find((entry) => entry.id === modelId.trim())?.supportsVision === true;
}

/**
 * F2/AUD-04: the server POSTs to this URL with the stored API key attached, so
 * the scheme must be one the HTTP client speaks and the destination must not be
 * a cloud metadata endpoint or an internal Mothership service. Loopback and
 * ordinary self-hosted gateway hostnames stay allowed.
 */
export interface ProviderUrlValidationOptions {
  /** Additional exact hostnames refused at runtime (e.g. a configured runner URL). */
  blockedHostnames?: readonly string[];
}

/** Minimal structural URL shape shared by browser and Node runtimes. */
export interface ParsedProviderUrl {
  protocol: string;
  hostname: string;
  username: string;
  password: string;
  toString(): string;
}

type ParsedUrlConstructor = new (input: string) => ParsedProviderUrl;

function parseProviderUrl(input: string): ParsedProviderUrl {
  const UrlConstructor = (globalThis as unknown as { URL?: ParsedUrlConstructor }).URL;
  if (!UrlConstructor) throw new TypeError('URL is unavailable');
  return new UrlConstructor(input);
}

export type ProviderUrlValidationResult =
  { ok: true; url: ParsedProviderUrl; canonicalUrl: string } | { ok: false; message: string };

const BLOCKED_INTERNAL_HOSTNAMES = new Set(['runner', 'caddy', 'app']);
const BLOCKED_METADATA_HOSTNAMES = [
  'metadata.google.internal',
  'metadata.goog',
  'metadata.azure.com',
  'metadata.azure.internal',
  'metadata.tencentyun.com',
  'metadata.aliyun.com',
  'instance-data',
  'instance-data.ec2.internal',
  'metadata',
];

/** Normalize a URL hostname for comparisons (brackets, zone IDs, trailing dot, case). */
export function normalizeProviderHostname(hostname: string): string {
  let normalized = hostname.trim().toLowerCase();
  if (normalized.startsWith('[') && normalized.endsWith(']')) {
    normalized = normalized.slice(1, -1);
  }
  const zoneIndex = normalized.indexOf('%');
  if (zoneIndex !== -1) normalized = normalized.slice(0, zoneIndex);
  while (normalized.endsWith('.')) normalized = normalized.slice(0, -1);
  return normalized;
}

function parseProviderIPv4(value: string): [number, number, number, number] | null {
  const parts = value.split('.');
  if (parts.length !== 4) return null;
  const octets = parts.map((part) => (/^\d{1,3}$/.test(part) ? Number(part) : NaN));
  if (octets.some((octet) => !Number.isInteger(octet) || octet < 0 || octet > 255)) {
    return null;
  }
  return octets as [number, number, number, number];
}

function parseProviderIPv6(value: string): number[] | null {
  let address = value.toLowerCase();
  if (address.includes('.')) {
    const lastColon = address.lastIndexOf(':');
    if (lastColon === -1) return null;
    const embedded = parseProviderIPv4(address.slice(lastColon + 1));
    if (!embedded) return null;
    const high = ((embedded[0] << 8) | embedded[1]).toString(16);
    const low = ((embedded[2] << 8) | embedded[3]).toString(16);
    address = `${address.slice(0, lastColon + 1)}${high}:${low}`;
  }

  const doubleColon = address.indexOf('::');
  let groups: string[];
  if (doubleColon !== -1) {
    if (address.indexOf('::', doubleColon + 2) !== -1) return null;
    const left = address.slice(0, doubleColon);
    const right = address.slice(doubleColon + 2);
    const leftGroups = left.length > 0 ? left.split(':') : [];
    const rightGroups = right.length > 0 ? right.split(':') : [];
    const missing = 8 - leftGroups.length - rightGroups.length;
    if (missing < 0) return null;
    groups = [...leftGroups, ...Array<string>(missing).fill('0'), ...rightGroups];
  } else {
    groups = address.split(':');
  }

  if (groups.length !== 8) return null;
  const parsed = groups.map((group) =>
    /^[0-9a-f]{1,4}$/.test(group) ? Number.parseInt(group, 16) : NaN,
  );
  return parsed.every((group) => Number.isFinite(group)) ? parsed : null;
}

function isBlockedIPv4Octets(a: number, b: number): boolean {
  return a === 169 && b === 254;
}

/** True when an IP literal is link-local, AWS IPv6 IMDS or a mapped link-local address. */
export function isBlockedProviderAddress(address: string): boolean {
  const host = normalizeProviderHostname(address);
  if (host.length === 0) return false;

  const ipv4 = parseProviderIPv4(host);
  if (ipv4) return isBlockedIPv4Octets(ipv4[0], ipv4[1]);

  const ipv6 = parseProviderIPv6(host);
  if (!ipv6) return false;

  // fe80::/10 link-local IPv6.
  if (((ipv6[0] ?? 0) & 0xffc0) === 0xfe80) return true;
  // AWS IPv6 IMDS: fd00:ec2::254.
  const awsImds = [0xfd00, 0x0ec2, 0, 0, 0, 0, 0, 0x0254];
  if (awsImds.every((group, index) => ipv6[index] === group)) return true;

  // IPv4-mapped (::ffff:a.b.c.d) and IPv4-compatible (::a.b.c.d) forms.
  const mapped =
    ipv6[0] === 0 &&
    ipv6[1] === 0 &&
    ipv6[2] === 0 &&
    ipv6[3] === 0 &&
    ipv6[4] === 0 &&
    ipv6[5] === 0xffff;
  const compatible =
    ipv6[0] === 0 &&
    ipv6[1] === 0 &&
    ipv6[2] === 0 &&
    ipv6[3] === 0 &&
    ipv6[4] === 0 &&
    ipv6[5] === 0;
  if (mapped || compatible) {
    const high = ipv6[6] ?? 0;
    const first = (high >> 8) & 0xff;
    const second = high & 0xff;
    return isBlockedIPv4Octets(first, second);
  }

  return false;
}

/** True when a hostname/IP literal is a blocked metadata or internal-service target. */
export function isBlockedProviderHostname(
  hostname: string,
  options: ProviderUrlValidationOptions = {},
): boolean {
  const host = normalizeProviderHostname(hostname);
  if (host.length === 0) return false;
  if (isBlockedProviderAddress(host)) return true;
  if (BLOCKED_INTERNAL_HOSTNAMES.has(host)) return true;
  if (
    BLOCKED_METADATA_HOSTNAMES.some((blocked) => host === blocked || host.endsWith(`.${blocked}`))
  ) {
    return true;
  }

  for (const blocked of options.blockedHostnames ?? []) {
    const normalized = normalizeProviderHostname(blocked);
    if (normalized.length > 0 && host === normalized) return true;
  }
  return false;
}

export function validateProviderBaseUrl(
  value: string,
  options: ProviderUrlValidationOptions = {},
): ProviderUrlValidationResult {
  let url: ParsedProviderUrl;
  try {
    url = parseProviderUrl(value.trim());
  } catch {
    return { ok: false, message: 'base_url must be an http(s) URL' };
  }

  if (url.protocol !== 'http:' && url.protocol !== 'https:') {
    return { ok: false, message: 'base_url must be an http(s) URL' };
  }
  if (url.username.length > 0 || url.password.length > 0) {
    return { ok: false, message: 'base_url must not include credentials' };
  }
  if (isBlockedProviderHostname(url.hostname, options)) {
    return {
      ok: false,
      message: 'base_url must not target a cloud metadata or internal service endpoint',
    };
  }

  return { ok: true, url, canonicalUrl: url.toString() };
}

export const providerBaseUrlSchema = z
  .string()
  .trim()
  .superRefine((value, ctx) => {
    const result = validateProviderBaseUrl(value);
    if (!result.ok) {
      ctx.addIssue({ code: z.ZodIssueCode.custom, message: result.message });
    }
  })
  .transform((value) => {
    const result = validateProviderBaseUrl(value);
    return result.ok ? result.canonicalUrl : value;
  });

export const providerProtocolSchema = z.enum(['auto', 'openai', 'messages']);
export type ProviderProtocol = z.infer<typeof providerProtocolSchema>;

export const providerCreateSchema = z
  .object({
    name: z.string().trim().min(1).max(80),
    slug: z
      .string()
      .trim()
      .min(1)
      .max(60)
      .regex(/^[a-z0-9-]+$/, 'slug must match ^[a-z0-9-]+$'),
    base_url: providerBaseUrlSchema,
    protocol: providerProtocolSchema.optional(),
    api_key: z.string().trim().min(1).optional(),
    default_model: z.string().trim().min(1),
    is_default: z.boolean().optional(),
  })
  .strict();

export const providerUpdateSchema = z
  .object({
    name: z.string().trim().min(1).max(80).optional(),
    base_url: providerBaseUrlSchema.optional(),
    protocol: providerProtocolSchema.optional(),
    api_key: z.string().trim().min(1).nullable().optional(),
    default_model: z.string().trim().min(1).optional(),
    is_default: z.boolean().optional(),
  })
  .strict();

/** Public provider shape. Secrets are only ever exposed as booleans. */
export interface ProviderDto {
  id: string;
  name: string;
  slug: string;
  base_url: string;
  protocol?: ProviderProtocol;
  effective_protocol?: 'openai' | 'messages';
  has_api_key: boolean;
  default_model: string;
  is_default: boolean;
  created_at: string;
  updated_at: string;
}
