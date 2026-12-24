import {
  briefSchema,
  type Brief,
  type ModelRole,
  type ModelRoleAssignment,
  type ModelRoles,
  type ProviderDto,
  type ProviderModelOption,
} from '@mothership/shared';
import { fallbackModelOptions } from './model-filters';

/**
 * Phase 9 MR-5 — model role presets, validation, warnings and disclosure copy.
 *
 * Kept pure and testable so the Settings default editor and the composer's
 * model-chip role editor share one contract. The server remains the authority:
 * role assignments never grant permissions or tools.
 */
export type RolePreset = 'single' | 'plan_execute' | 'verify_results';

export const ROLE_PRESET_LABELS: Record<RolePreset, string> = {
  single: 'Single model',
  plan_execute: 'Plan + Execute',
  verify_results: 'Verify results',
};

export const ROLE_PRESET_DESCRIPTIONS: Record<RolePreset, string> = {
  single: 'One model handles the turn. Roles stay off.',
  plan_execute: 'A read-only Orchestrator prepares a Brief before the Executor works.',
  verify_results: 'Orchestrator plans, then Verifier and Judge check the result independently.',
};

export const ROLE_PRESETS: readonly RolePreset[] = ['single', 'plan_execute', 'verify_results'];

export const ROLE_LABELS: Record<ModelRole, string> = {
  orchestrator: 'Orchestrator',
  executor: 'Executor',
  verifier: 'Verifier',
  judge: 'Judge',
  memory: 'Memory',
  fallback: 'Fallback',
};

export const ROLE_DESCRIPTIONS: Record<ModelRole, string> = {
  orchestrator: 'Read-only planner. Produces the validated Brief (max 6 turns).',
  executor: 'Runs the work with the existing tools, approvals and snapshots.',
  verifier: 'Requests approved checks against the candidate and records evidence.',
  judge: 'Independently compares evidence with the frozen Brief criteria.',
  memory: 'Optional: proposes reusable lessons after human review; never writes memory.',
  fallback: 'Optional: retries one failed model call; receives the full transcript on failover.',
};

export type OptionalRole = 'fallback' | 'memory';
export type EditableRole = Exclude<ModelRole, 'executor'>;

export interface RoleDraft {
  preset: RolePreset;
  assignments: Partial<Record<EditableRole, ModelRoleAssignment>>;
}

export interface RoleWarningItem {
  kind: string;
  tone: 'info' | 'warning';
  message: string;
}

export interface RoleModelMeta {
  providerId: string;
  providerName: string;
  modelId: string;
  modelLabel: string;
  contextLimit?: number;
  supportsVision?: boolean;
  pricingTier: 'free' | 'paid' | 'unknown';
}

export interface RolePricingEstimate {
  tone: 'success' | 'warning' | 'neutral';
  label: string;
  detail: string;
}

export interface ProviderDisclosure {
  text: string;
  consentText: string;
  usedRoles: Array<{ role: ModelRole; label: string; providerName: string; modelLabel: string }>;
  fallbackProviderName: string | null;
}

export const DEFAULT_CORRECTION_LIMIT = 2;
export const MIN_CORRECTION_LIMIT = 0;
export const MAX_CORRECTION_LIMIT = 2;
export const CORRECTION_LIMIT_OPTIONS = [0, 1, 2] as const;

export function clampCorrectionLimit(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return DEFAULT_CORRECTION_LIMIT;
  return Math.min(MAX_CORRECTION_LIMIT, Math.max(MIN_CORRECTION_LIMIT, Math.round(value)));
}

export function correctionLimitLabel(limit: number): string {
  const count = clampCorrectionLimit(limit);
  return `${count} correction${count === 1 ? '' : 's'}`;
}

function trimAssignment(value: ModelRoleAssignment | null | undefined): ModelRoleAssignment | null {
  if (!value) return null;
  const providerId = typeof value.provider_id === 'string' ? value.provider_id.trim() : '';
  const modelId = typeof value.model_id === 'string' ? value.model_id.trim() : '';
  if (!providerId || !modelId) return null;
  return { provider_id: providerId, model_id: modelId };
}

export function assignmentKey(value: ModelRoleAssignment | null | undefined): string {
  const clean = trimAssignment(value);
  return clean ? `${clean.provider_id}::${clean.model_id}` : '';
}

export function parseAssignmentKey(value: string): ModelRoleAssignment | null {
  const [providerId = '', ...rest] = value.split('::');
  const modelId = rest.join('::');
  return trimAssignment({ provider_id: providerId, model_id: modelId });
}

/** Normalize a stored role map to editable assignments (executor is the session model). */
export function normalizeEditableRoles(
  roles: ModelRoles | null | undefined,
): Partial<Record<EditableRole, ModelRoleAssignment>> {
  const out: Partial<Record<EditableRole, ModelRoleAssignment>> = {};
  if (!roles) return out;
  for (const role of ['orchestrator', 'verifier', 'judge', 'fallback', 'memory'] as const) {
    const clean = trimAssignment(roles[role] ?? null);
    if (clean) out[role] = clean;
  }
  return out;
}

export function inferRolePreset(roles: ModelRoles | null | undefined): RolePreset {
  const editable = normalizeEditableRoles(roles);
  if (editable.orchestrator && editable.verifier && editable.judge) return 'verify_results';
  if (editable.orchestrator) return 'plan_execute';
  return 'single';
}

export function defaultAssignment(
  providers: ProviderDto[],
  modelsByProvider: Record<string, ProviderModelOption[]> = {},
): ModelRoleAssignment | null {
  const provider = providers.find((entry) => entry.has_api_key) ?? providers[0];
  if (!provider) return null;
  const models = modelOptionsForProvider(provider, modelsByProvider);
  const modelId =
    trimAssignment({ provider_id: provider.id, model_id: provider.default_model })?.model_id ??
    models[0]?.id ??
    '';
  if (!modelId) return null;
  return { provider_id: provider.id, model_id: modelId };
}

export function draftFromRoles(
  roles: ModelRoles | null | undefined,
  defaults?: ModelRoleAssignment | null,
): RoleDraft {
  const assignments = normalizeEditableRoles(roles);
  const preset = inferRolePreset(roles);
  if (preset === 'plan_execute' && !assignments.orchestrator && defaults) {
    assignments.orchestrator = { ...defaults };
  }
  if (preset === 'verify_results') {
    if (!assignments.orchestrator && defaults) assignments.orchestrator = { ...defaults };
    if (!assignments.verifier && defaults) assignments.verifier = { ...defaults };
    if (!assignments.judge && defaults) assignments.judge = { ...defaults };
  }
  return { preset, assignments };
}

/** Switch preset while preserving fallback/memory and filling required roles with a default. */
export function applyRolePreset(
  draft: RoleDraft,
  preset: RolePreset,
  defaults?: ModelRoleAssignment | null,
): RoleDraft {
  const assignments: Partial<Record<EditableRole, ModelRoleAssignment>> = {
    ...(draft.assignments.fallback ? { fallback: { ...draft.assignments.fallback } } : {}),
    ...(draft.assignments.memory ? { memory: { ...draft.assignments.memory } } : {}),
  };
  const seed = (role: EditableRole) => {
    if (assignments[role]) return;
    const existing = draft.assignments[role];
    if (existing) assignments[role] = { ...existing };
    else if (defaults) assignments[role] = { ...defaults };
  };
  if (preset === 'plan_execute') {
    seed('orchestrator');
  } else if (preset === 'verify_results') {
    seed('orchestrator');
    seed('verifier');
    seed('judge');
  }
  return { preset, assignments };
}

export function toggleOptionalRole(
  draft: RoleDraft,
  role: OptionalRole,
  enabled: boolean,
  defaults?: ModelRoleAssignment | null,
): RoleDraft {
  const assignments = { ...draft.assignments };
  if (enabled) {
    if (!assignments[role] && defaults) assignments[role] = { ...defaults };
  } else {
    delete assignments[role];
  }
  return { preset: draft.preset, assignments };
}

/** Build the wire model_roles map (null/{} disables roles; executor is implicit). */
export function buildModelRoles(draft: RoleDraft): ModelRoles | null {
  const out: ModelRoles = {};
  const required: EditableRole[] =
    draft.preset === 'verify_results'
      ? ['orchestrator', 'verifier', 'judge']
      : draft.preset === 'plan_execute'
        ? ['orchestrator']
        : [];
  for (const role of required) {
    const assignment = trimAssignment(draft.assignments[role] ?? null);
    if (assignment) out[role] = assignment;
  }
  for (const role of ['fallback', 'memory'] as const) {
    const assignment = trimAssignment(draft.assignments[role] ?? null);
    if (assignment) out[role] = assignment;
  }
  return Object.keys(out).length > 0 ? out : null;
}

export function rolesEqual(
  left: ModelRoles | null | undefined,
  right: ModelRoles | null | undefined,
): boolean {
  return JSON.stringify(buildModelRoles(draftFromRoles(left))) === JSON.stringify(buildModelRoles(draftFromRoles(right)));
}

export function modelOptionsForProvider(
  provider: ProviderDto | undefined,
  modelsByProvider: Record<string, ProviderModelOption[]>,
): ProviderModelOption[] {
  if (!provider) return [];
  const models = modelsByProvider[provider.id];
  if (models && models.length > 0) return models;
  return fallbackModelOptions(provider);
}

export function modelMetaFor(
  assignment: ModelRoleAssignment | null | undefined,
  providers: ProviderDto[],
  modelsByProvider: Record<string, ProviderModelOption[]> = {},
): RoleModelMeta | null {
  const clean = trimAssignment(assignment);
  if (!clean) return null;
  const provider = providers.find((entry) => entry.id === clean.provider_id);
  if (!provider) return null;
  const models = modelOptionsForProvider(provider, modelsByProvider);
  const model = models.find((entry) => entry.id === clean.model_id);
  const fallback = fallbackModelOptions(provider).find((entry) => entry.id === clean.model_id);
  const option = model ?? fallback;
  return {
    providerId: provider.id,
    providerName: provider.name,
    modelId: clean.model_id,
    modelLabel: option?.label ?? clean.model_id,
    ...(option?.context_limit ? { contextLimit: option.context_limit } : {}),
    ...(option ? { supportsVision: option.supports_vision } : {}),
    pricingTier: option?.pricing_tier ?? 'unknown',
  };
}

export function formatContextWindow(tokens: number): string {
  if (tokens >= 1_000_000) {
    return `${Number((tokens / 1_000_000).toFixed(1)).toLocaleString('en-US')}M`;
  }
  return `${Math.round(tokens / 1000).toLocaleString('en-US')}k`;
}

export function validateRoleDraft(
  draft: RoleDraft,
  executor: ModelRoleAssignment | null | undefined,
  providers: ProviderDto[],
  requireExecutor = true,
): string[] {
  const issues: string[] = [];
  const connected = new Set(providers.filter((provider) => provider.has_api_key).map((provider) => provider.id));
  const required: EditableRole[] =
    draft.preset === 'verify_results'
      ? ['orchestrator', 'verifier', 'judge']
      : draft.preset === 'plan_execute'
        ? ['orchestrator']
        : [];
  const activeRoles = new Set<EditableRole>([...required, ...(Object.keys(draft.assignments) as EditableRole[])]);
  if (requireExecutor && required.length > 0 && (!executor?.provider_id || !executor?.model_id)) {
    issues.push('Select the Executor model first.');
  }
  for (const role of required) {
    const assignment = trimAssignment(draft.assignments[role] ?? null);
    if (!assignment) {
      issues.push(`${ROLE_LABELS[role]} needs a provider and model.`);
    }
  }
  for (const role of activeRoles) {
    const assignment = trimAssignment(draft.assignments[role] ?? null);
    if (!assignment) continue;
    if (!connected.has(assignment.provider_id)) {
      issues.push(`${ROLE_LABELS[role]} uses a provider without an API key.`);
    }
  }
  return issues;
}

export function roleWarnings(
  roles: ModelRoles | null,
  executor: ModelRoleAssignment | null | undefined,
  providers: ProviderDto[],
  modelsByProvider: Record<string, ProviderModelOption[]> = {},
): RoleWarningItem[] {
  const warnings: RoleWarningItem[] = [];
  const editable = normalizeEditableRoles(roles);
  const executorMeta = modelMetaFor(executor, providers, modelsByProvider);
  const assignments: Array<[EditableRole | 'executor', ModelRoleAssignment]> = [];
  if (executorMeta && trimAssignment(executor)) assignments.push(['executor', trimAssignment(executor)!]);
  for (const role of ['orchestrator', 'verifier', 'judge', 'fallback', 'memory'] as const) {
    const assignment = editable[role];
    if (assignment) assignments.push([role, assignment]);
  }
  if (assignments.length === 0) return warnings;

  const meta = new Map<string, RoleModelMeta>();
  for (const [role, assignment] of assignments) {
    const info = modelMetaFor(assignment, providers, modelsByProvider);
    if (info) meta.set(role, info);
  }

  // One shared model across all selected stages is valid.
  const roleOnly = assignments.filter(([role]) => role !== 'executor');
  const sharedCandidates = roleOnly.length > 0 ? roleOnly : assignments;
  if (sharedCandidates.length > 1) {
    const keys = new Set(sharedCandidates.map(([, assignment]) => assignmentKey(assignment)));
    if (keys.size === 1) {
      const label = meta.get(sharedCandidates[0]![0])?.modelLabel ?? sharedCandidates[0]![1].model_id;
      warnings.push({
        kind: 'shared_model',
        tone: 'info',
        message: `One shared model (${label}) is selected for these roles; each role still runs with its own context.`,
      });
    }
  }

  // Cross-provider data sharing disclosure.
  const providerIds = new Set(assignments.map(([, assignment]) => assignment.provider_id));
  if (providerIds.size > 1) {
    const names = Array.from(
      new Set(assignments.map(([role, assignment]) => meta.get(role)?.providerName ?? assignment.provider_id)),
    );
    warnings.push({
      kind: 'distinct_providers',
      tone: 'warning',
      message: `Distinct providers (${names.join(', ')}): each selected model receives the Brief and the project context it needs.`,
    });
  }

  // Fallback compatibility matching HARDENING.md §B.6/B.8.
  const fallback = editable.fallback;
  const primary =
    trimAssignment(executor) ??
    editable.orchestrator ??
    editable.verifier ??
    editable.judge ??
    null;
  if (fallback && primary) {
    const fallbackMeta = modelMetaFor(fallback, providers, modelsByProvider);
    const primaryMeta = modelMetaFor(primary, providers, modelsByProvider);
    const sameProvider = fallback.provider_id === primary.provider_id;
    const sameModel = assignmentKey(fallback) === assignmentKey(primary);
    if (sameProvider) {
      warnings.push({
        kind: 'identical_fallback_provider',
        tone: 'warning',
        message: sameModel
          ? 'Fallback uses the same provider and model as the primary model; it cannot recover that provider or model failing.'
          : 'Fallback uses the same provider as the primary model; a provider outage may affect both.',
      });
    }
    if (
      fallbackMeta?.contextLimit &&
      primaryMeta?.contextLimit &&
      fallbackMeta.contextLimit <= primaryMeta.contextLimit
    ) {
      warnings.push({
        kind: 'fallback_context',
        tone: 'warning',
        message: `Fallback context window (${formatContextWindow(fallbackMeta.contextLimit)}) is not larger than the primary model (${formatContextWindow(primaryMeta.contextLimit)}); context-limit failures will skip the fallback.`,
      });
    }
    if (primaryMeta?.supportsVision === true && fallbackMeta && fallbackMeta.supportsVision === false) {
      warnings.push({
        kind: 'fallback_vision',
        tone: 'warning',
        message: 'Fallback does not support images; turns with image attachments will skip the fallback.',
      });
    }
  }

  // Context-window mismatches between the Executor and stage models.
  if (executorMeta?.contextLimit) {
    for (const role of ['orchestrator', 'verifier', 'judge'] as const) {
      const assignment = editable[role];
      if (!assignment) continue;
      const info = modelMetaFor(assignment, providers, modelsByProvider);
      if (info?.contextLimit && info.contextLimit < executorMeta.contextLimit) {
        warnings.push({
          kind: `${role}_context_smaller`,
          tone: 'warning',
          message: `${ROLE_LABELS[role]} context window (${formatContextWindow(info.contextLimit)}) is smaller than the Executor (${formatContextWindow(executorMeta.contextLimit)}).`,
        });
      }
    }
  }
  return warnings;
}

export function providerDisclosure(
  roles: ModelRoles | null,
  executor: ModelRoleAssignment | null | undefined,
  providers: ProviderDto[],
  modelsByProvider: Record<string, ProviderModelOption[]> = {},
): ProviderDisclosure {
  const editable = normalizeEditableRoles(roles);
  const usedRoles: ProviderDisclosure['usedRoles'] = [];
  const executorMeta = modelMetaFor(executor, providers, modelsByProvider);
  if (executorMeta) {
    usedRoles.push({
      role: 'executor',
      label: ROLE_LABELS.executor,
      providerName: executorMeta.providerName,
      modelLabel: executorMeta.modelLabel,
    });
  }
  for (const role of ['orchestrator', 'verifier', 'judge', 'memory', 'fallback'] as const) {
    const info = modelMetaFor(editable[role], providers, modelsByProvider);
    if (info) {
      usedRoles.push({
        role,
        label: ROLE_LABELS[role],
        providerName: info.providerName,
        modelLabel: info.modelLabel,
      });
    }
  }
  const fallbackMeta = modelMetaFor(editable.fallback, providers, modelsByProvider);
  const fallbackProviderName = fallbackMeta?.providerName ?? null;
  let text =
    'The Executor receives the conversation and runs tools under your existing approvals. Selected role models receive the Brief and the read-only context they need; roles never add tools or widen permissions.';
  if (fallbackProviderName) {
    text += ` The Fallback provider (${fallbackProviderName}) receives the full transcript, including file contents, only when a call fails.`;
  }
  const consentText = fallbackProviderName
    ? `I understand the selected role models will receive this project's Brief and context, and the fallback provider (${fallbackProviderName}) receives the full transcript when a call fails.`
    : "I understand the selected role models will receive this project's Brief and the context they need.";
  return { text, consentText, usedRoles, fallbackProviderName };
}

export function pricingEstimate(
  roles: ModelRoles | null,
  executor: ModelRoleAssignment | null | undefined,
  providers: ProviderDto[],
  modelsByProvider: Record<string, ProviderModelOption[]> = {},
): RolePricingEstimate {
  const editable = normalizeEditableRoles(roles);
  const assignments: ModelRoleAssignment[] = [];
  if (trimAssignment(executor)) assignments.push(trimAssignment(executor)!);
  for (const role of ['orchestrator', 'verifier', 'judge', 'memory', 'fallback'] as const) {
    if (editable[role]) assignments.push(editable[role]!);
  }
  if (assignments.length === 0) {
    return { tone: 'neutral', label: 'Cost unavailable', detail: 'Select a model to see its pricing tier.' };
  }
  const tiers = assignments
    .map((assignment) => modelMetaFor(assignment, providers, modelsByProvider)?.pricingTier)
    .filter((tier): tier is 'free' | 'paid' | 'unknown' => Boolean(tier));
  if (tiers.length < assignments.length || tiers.includes('unknown')) {
    return {
      tone: 'neutral',
      label: 'Cost estimate unavailable',
      detail: 'The provider has not reported pricing for every selected model.',
    };
  }
  if (tiers.every((tier) => tier === 'free')) {
    return { tone: 'success', label: 'Free models', detail: 'Every selected model is reported free.' };
  }
  return {
    tone: 'warning',
    label: 'Paid models',
    detail: 'One or more selected models are paid; provider pricing applies.',
  };
}

/** Parse the composer `/direct <request>` one-turn bypass command. */
export function parseDirectCommand(text: string): { target: string } | null {
  const match = /^\/direct(?:\s+([\s\S]*))?$/i.exec(text.trim());
  if (!match) return null;
  return { target: (match[1] ?? '').trim() };
}


/** Compact label for the composer model chip; null keeps the default single-model view. */
export function roleSummaryLabel(roles: ModelRoles | null | undefined): string | null {
  const editable = normalizeEditableRoles(roles);
  const preset = inferRolePreset(roles);
  if (roles && preset === 'verify_results') return ROLE_PRESET_LABELS.verify_results;
  if (roles && preset === 'plan_execute') return ROLE_PRESET_LABELS.plan_execute;
  if (editable.fallback) return 'Fallback';
  if (editable.memory) return 'Memory';
  if (roles && Object.keys(editable).length > 0) return 'Roles';
  return null;
}


/**
 * Phase 9 MR-7: find the newest accepted Code planning Brief in session
 * messages so an explicit Force launch can pass it to the Major. Questions /
 * raw-prompt fallbacks are not dispatched.
 */
export function latestBriefFromMessages(
  messages:
    | ReadonlyArray<{ parts?: ReadonlyArray<{ type?: unknown; data?: unknown }> }>
    | null
    | undefined,
): Brief | null {
  if (!messages) return null;
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const parts = messages[i]?.parts ?? [];
    for (let j = parts.length - 1; j >= 0; j -= 1) {
      const part = parts[j];
      if (!part || part.type !== 'data-brief') continue;
      const data = part.data;
      if (!data || typeof data !== 'object' || Array.isArray(data)) continue;
      const record = data as { status?: unknown; brief?: unknown };
      if (record.status !== 'ready' && record.status !== 'review') continue;
      const parsed = briefSchema.safeParse(record.brief);
      if (parsed.success && parsed.data.questions.length === 0) return parsed.data;
    }
  }
  return null;
}
