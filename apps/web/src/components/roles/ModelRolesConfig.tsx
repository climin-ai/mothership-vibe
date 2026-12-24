import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import type { ModelRoleAssignment, ModelRoles, ProviderDto, ProviderModelOption } from '@mothership/shared';
import { AnimatedBadge } from '@/components/motion/animated-badge';
import { Checkbox } from '@/components/motion/checkbox';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/motion/select';
import { Switch } from '@/components/motion/switch';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';
import {
  CORRECTION_LIMIT_OPTIONS,
  ROLE_DESCRIPTIONS,
  ROLE_LABELS,
  ROLE_PRESETS,
  ROLE_PRESET_DESCRIPTIONS,
  ROLE_PRESET_LABELS,
  applyRolePreset,
  buildModelRoles,
  clampCorrectionLimit,
  correctionLimitLabel,
  defaultAssignment,
  draftFromRoles,
  formatContextWindow,
  modelMetaFor,
  modelOptionsForProvider,
  pricingEstimate,
  providerDisclosure,
  roleWarnings,
  rolesEqual,
  toggleOptionalRole,
  validateRoleDraft,
  type EditableRole,
  type OptionalRole,
  type RoleDraft,
  type RolePreset,
} from '@/lib/model-roles-ui';
import { setPreferences, usePreferences } from '@/lib/preferences';

/**
 * Phase 9 MR-5 — shared model-role configuration editor.
 *
 * Used by Settings (default roles for new Code sessions) and by the provider
 * & model dialog on Code sessions. The single model chip stays the default;
 * role controls are opt-in, keyboard accessible and never grant permissions.
 */
export interface ModelRolesConfigProps {
  providers: ProviderDto[];
  modelsByProvider?: Record<string, ProviderModelOption[]>;
  roles: ModelRoles | null;
  /** The Executor is the session's selected provider/model. */
  executor?: ModelRoleAssignment | null;
  mode: 'settings' | 'session';
  onSave: (roles: ModelRoles | null) => Promise<void> | void;
  /** Hide the save button when a parent embeds the editor differently. */
  showSaveButton?: boolean;
}

function RadioPills<T extends string | number>({
  label,
  options,
  value,
  onChange,
  disabled = false,
  dataAttribute,
}: {
  label: string;
  options: ReadonlyArray<{ value: T; label: string; description?: string }>;
  value: T;
  onChange: (value: T) => void;
  disabled?: boolean;
  dataAttribute?: string;
}) {
  const refs = useRef<Array<HTMLButtonElement | null>>([]);
  const selectedIndex = Math.max(0, options.findIndex((option) => option.value === value));
  function onKeyDown(event: KeyboardEvent<HTMLDivElement>): void {
    let next = selectedIndex;
    if (event.key === 'ArrowRight' || event.key === 'ArrowDown') next = (selectedIndex + 1) % options.length;
    else if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') next = (selectedIndex - 1 + options.length) % options.length;
    else if (event.key === 'Home') next = 0;
    else if (event.key === 'End') next = options.length - 1;
    else return;
    event.preventDefault();
    const option = options[next];
    if (!option) return;
    onChange(option.value);
    refs.current[next]?.focus();
  }
  return (
    <div role="radiogroup" aria-label={label} className="flex flex-wrap gap-1.5" onKeyDown={onKeyDown}>
      {options.map((option, index) => {
        const selected = option.value === value;
        return (
          <button
            key={String(option.value)}
            ref={(element) => {
              refs.current[index] = element;
            }}
            type="button"
            role="radio"
            aria-checked={selected}
            tabIndex={selected ? 0 : -1}
            disabled={disabled}
            data-role-radio={dataAttribute}
            onClick={() => {
              if (!selected) onChange(option.value);
            }}
            className={cn(
              'min-h-8 rounded-md border px-2.5 py-1 text-ui transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60',
              selected
                ? 'border-primary-border bg-primary-surface font-medium text-primary-text'
                : 'border-border bg-background text-muted-foreground hover:bg-muted hover:text-foreground',
            )}
          >
            {option.label}
          </button>
        );
      })}
    </div>
  );
}

function AssignmentRow({
  role,
  assignment,
  providers,
  modelsByProvider,
  disabled,
  onChange,
}: {
  role: EditableRole;
  assignment?: ModelRoleAssignment;
  providers: ProviderDto[];
  modelsByProvider: Record<string, ProviderModelOption[]>;
  disabled: boolean;
  onChange: (next: ModelRoleAssignment | undefined) => void;
}) {
  const provider = providers.find((entry) => entry.id === assignment?.provider_id);
  const models = useMemo(() => {
    const list = modelOptionsForProvider(provider, modelsByProvider);
    if (assignment?.model_id && !list.some((model) => model.id === assignment.model_id)) {
      return [
        ...list,
        {
          id: assignment.model_id,
          label: assignment.model_id,
          pricing_tier: 'unknown' as const,
          supports_vision: false,
        },
      ];
    }
    return list;
  }, [assignment?.model_id, modelsByProvider, provider]);
  const meta = modelMetaFor(assignment, providers, modelsByProvider);
  const label = ROLE_LABELS[role];
  return (
    <div data-role-assignment={role} className="flex flex-col gap-2 px-4 py-3">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <div>
          <p className="text-ui font-medium text-foreground">{label}</p>
          <p className="mt-0.5 text-micro text-muted-foreground">{ROLE_DESCRIPTIONS[role]}</p>
        </div>
        {meta ? (
          <span className="font-mono text-micro text-muted-foreground" title={`${meta.providerName} · ${meta.modelId}`}>
            {meta.providerName} · {meta.modelLabel}
            {meta.contextLimit ? ` · ${formatContextWindow(meta.contextLimit)}` : ''}
          </span>
        ) : null}
      </div>
      <div className="grid gap-2 sm:grid-cols-2">
        <Select
          value={assignment?.provider_id ?? ''}
          disabled={disabled || providers.length === 0}
          onValueChange={(providerId) => {
            const nextProvider = providers.find((entry) => entry.id === providerId);
            if (!nextProvider) return;
            const options = modelOptionsForProvider(nextProvider, modelsByProvider);
            const modelId =
              options.find((model) => model.id === nextProvider.default_model)?.id ??
              options[0]?.id ??
              '';
            onChange(modelId ? { provider_id: providerId, model_id: modelId } : undefined);
          }}
        >
          <SelectTrigger aria-label={`${label} provider`} className="h-8 min-w-0 rounded-md bg-background text-ui">
            <SelectValue placeholder="Choose provider" />
          </SelectTrigger>
          <SelectContent>
            {providers.map((entry) => (
              <SelectItem key={entry.id} value={entry.id}>
                {entry.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select
          value={assignment?.model_id ?? ''}
          disabled={disabled || !assignment?.provider_id}
          onValueChange={(modelId) => {
            if (!assignment?.provider_id) return;
            onChange({ provider_id: assignment.provider_id, model_id: modelId });
          }}
        >
          <SelectTrigger aria-label={`${label} model`} className="h-8 min-w-0 rounded-md bg-background font-mono text-code">
            <SelectValue placeholder="Choose model" />
          </SelectTrigger>
          <SelectContent>
            {models.map((model) => (
              <SelectItem key={model.id} value={model.id}>
                {model.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
    </div>
  );
}

export function ModelRolesConfig({
  providers,
  modelsByProvider = {},
  roles,
  executor = null,
  mode,
  onSave,
  showSaveButton = true,
}: ModelRolesConfigProps) {
  const preferences = usePreferences();
  const availableProviders = useMemo(
    () => providers.filter((provider) => provider.has_api_key),
    [providers],
  );
  const defaults = useMemo(
    () => defaultAssignment(availableProviders, modelsByProvider),
    [availableProviders, modelsByProvider],
  );
  const [draft, setDraft] = useState<RoleDraft>(() => draftFromRoles(roles, defaults));
  const [consent, setConsent] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const rolesKey = JSON.stringify(roles ?? null);
  const consentId = useId();

  // Re-seed only when the saved assignment actually changes.
  useEffect(() => {
    setDraft(draftFromRoles(roles, defaults));
    setConsent(false);
    setError(null);
    setNotice(null);
  }, [rolesKey]);

  if (availableProviders.length === 0) {
    return (
      <div data-model-roles-unavailable className="rounded-lg border border-border bg-card px-4 py-3 text-ui text-muted-foreground">
        Connect an AI provider with an API key to configure model roles.
      </div>
    );
  }

  const builtRoles = buildModelRoles(draft);
  const issues = validateRoleDraft(draft, executor, availableProviders, mode === 'session');
  const warnings = roleWarnings(builtRoles, executor, availableProviders, modelsByProvider);
  const disclosure = providerDisclosure(builtRoles, executor, availableProviders, modelsByProvider);
  const pricing = pricingEstimate(builtRoles, executor, availableProviders, modelsByProvider);
  const requiresConsent = builtRoles !== null;
  const dirty = !rolesEqual(builtRoles, roles);
  const canSave =
    issues.length === 0 && (!requiresConsent || consent) && !saving && dirty;

  function updateDraft(next: RoleDraft): void {
    setDraft(next);
    setConsent(false);
    setError(null);
    setNotice(null);
  }

  function setAssignment(role: EditableRole, assignment: ModelRoleAssignment | undefined): void {
    const assignments = { ...draft.assignments };
    if (assignment) assignments[role] = assignment;
    else delete assignments[role];
    updateDraft({ preset: draft.preset, assignments });
  }

  function choosePreset(preset: RolePreset): void {
    updateDraft(applyRolePreset(draft, preset, defaults));
  }

  function toggleOptional(role: OptionalRole, enabled: boolean): void {
    updateDraft(toggleOptionalRole(draft, role, enabled, defaults));
  }

  async function handleSave(): Promise<void> {
    if (!canSave) return;
    setSaving(true);
    setError(null);
    setNotice(null);
    try {
      await onSave(builtRoles);
      setNotice(mode === 'settings' ? 'Default model roles saved.' : 'Model roles saved.');
      setConsent(false);
    } catch (caught) {
      setError(caught instanceof Error ? caught.message : 'Could not save model roles.');
    } finally {
      setSaving(false);
    }
  }

  const requiredRoles: EditableRole[] =
    draft.preset === 'verify_results'
      ? ['orchestrator', 'verifier', 'judge']
      : draft.preset === 'plan_execute'
        ? ['orchestrator']
        : [];
  const executorMeta = modelMetaFor(executor, availableProviders, modelsByProvider);

  return (
    <div data-model-roles-editor={mode} className="flex flex-col gap-4">
      <div className="flex flex-col gap-2">
        <p className="label-micro">Role preset</p>
        <RadioPills
          label="Model role preset"
          options={ROLE_PRESETS.map((preset) => ({
            value: preset,
            label: ROLE_PRESET_LABELS[preset],
          }))}
          value={draft.preset}
          onChange={choosePreset}
          dataAttribute="preset"
        />
        <p data-role-preset-description className="text-micro text-muted-foreground">
          {ROLE_PRESET_DESCRIPTIONS[draft.preset]}
        </p>
      </div>

      {mode === 'session' ? (
        <div data-role-assignment="executor" className="rounded-lg border border-border bg-card px-4 py-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <p className="text-ui font-medium text-foreground">Executor</p>
              <p className="mt-0.5 text-micro text-muted-foreground">{ROLE_DESCRIPTIONS.executor}</p>
            </div>
            <span className="font-mono text-code text-foreground">
              {executorMeta ? `${executorMeta.providerName} · ${executorMeta.modelLabel}` : 'Select a model first'}
            </span>
          </div>
        </div>
      ) : (
        <p className="text-micro text-muted-foreground">
          New Code sessions use their selected model as Executor. These defaults assign the other roles.
        </p>
      )}

      {requiredRoles.length > 0 || draft.assignments.memory || draft.assignments.fallback ? (
        <div className="overflow-hidden rounded-lg border border-border bg-card">
          <div className="divide-y divide-border">
            {requiredRoles.map((role) => (
              <AssignmentRow
                key={role}
                role={role}
                assignment={draft.assignments[role]}
                providers={availableProviders}
                modelsByProvider={modelsByProvider}
                disabled={saving}
                onChange={(assignment) => setAssignment(role, assignment)}
              />
            ))}
          </div>
        </div>
      ) : null}

      <div className="flex flex-col gap-2 rounded-lg border border-border bg-card px-4 py-3">
        <Checkbox
          checked={Boolean(draft.assignments.fallback)}
          disabled={saving}
          onCheckedChange={(checked) => toggleOptional('fallback', checked)}
          label={`Fallback model (optional) — ${ROLE_DESCRIPTIONS.fallback}`}
          className="text-ui text-foreground"
        />
        {draft.assignments.fallback ? (
          <div className="overflow-hidden rounded-lg border border-border bg-background">
            <AssignmentRow
              role="fallback"
              assignment={draft.assignments.fallback}
              providers={availableProviders}
              modelsByProvider={modelsByProvider}
              disabled={saving}
              onChange={(assignment) => setAssignment('fallback', assignment)}
            />
          </div>
        ) : null}
        <Checkbox
          checked={Boolean(draft.assignments.memory)}
          disabled={saving}
          onCheckedChange={(checked) => toggleOptional('memory', checked)}
          label={`Memory role (optional) — ${ROLE_DESCRIPTIONS.memory}`}
          className="text-ui text-foreground"
        />
        {draft.assignments.memory ? (
          <div className="overflow-hidden rounded-lg border border-border bg-background">
            <AssignmentRow
              role="memory"
              assignment={draft.assignments.memory}
              providers={availableProviders}
              modelsByProvider={modelsByProvider}
              disabled={saving}
              onChange={(assignment) => setAssignment('memory', assignment)}
            />
          </div>
        ) : null}
      </div>

      <div className="flex flex-col gap-2 rounded-lg border border-border bg-card px-4 py-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="min-w-0 flex-1 basis-48">
            <p className="text-ui font-medium text-foreground">Review Brief before running</p>
            <p className="mt-0.5 text-micro text-muted-foreground">
              Pause after planning so you can approve or change the Brief before execution.
            </p>
          </div>
          <Switch
            checked={preferences.briefReview}
            ariaLabel="Review Brief before running"
            onCheckedChange={(checked) => setPreferences({ briefReview: checked })}
          />
        </div>
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-3">
          <div className="min-w-0 flex-1 basis-48">
            <p className="text-ui font-medium text-foreground">Correction limit</p>
            <p className="mt-0.5 text-micro text-muted-foreground">
              Automatic correction rounds after verification ({correctionLimitLabel(preferences.correctionLimit)}, configurable 0–2). Corrections never weaken criteria.
            </p>
          </div>
          <RadioPills
            label="Correction limit"
            options={CORRECTION_LIMIT_OPTIONS.map((value) => ({
              value,
              label: String(value),
            }))}
            value={clampCorrectionLimit(preferences.correctionLimit)}
            onChange={(value) => setPreferences({ correctionLimit: clampCorrectionLimit(value) })}
            dataAttribute="correction-limit"
          />
        </div>
      </div>

      <div data-role-disclosure className="flex flex-col gap-2 rounded-lg border border-primary-border bg-primary-surface px-4 py-3">
        <div className="flex flex-wrap items-center gap-2">
          <p className="text-ui font-medium text-foreground">Provider data sharing</p>
          <AnimatedBadge status="info" size="sm" showIcon={false}>
            {pricing.label}
          </AnimatedBadge>
        </div>
        <p className="text-micro text-foreground">{disclosure.text}</p>
        {disclosure.usedRoles.length > 0 ? (
          <ul className="flex flex-col gap-1 text-micro text-muted-foreground">
            {disclosure.usedRoles.map((entry) => (
              <li key={entry.role} className="flex flex-wrap items-baseline gap-1.5">
                <span className="font-medium text-foreground">{entry.label}</span>
                <span aria-hidden="true">·</span>
                <span>{entry.providerName}</span>
                <span aria-hidden="true">·</span>
                <span className="font-mono text-code text-foreground">{entry.modelLabel}</span>
              </li>
            ))}
          </ul>
        ) : null}
        <p data-role-cost className="text-micro text-muted-foreground">
          Cost estimate: {pricing.label} — {pricing.detail}
        </p>
        {requiresConsent ? (
          <Checkbox
            id={consentId}
            checked={consent}
            disabled={saving}
            onCheckedChange={setConsent}
            label={disclosure.consentText}
            className="mt-1 text-micro text-foreground"
          />
        ) : null}
      </div>

      {warnings.length > 0 ? (
        <div className="flex flex-col gap-1.5" role="status" aria-live="polite">
          {warnings.map((warning) => (
            <p
              key={warning.kind}
              data-role-warning={warning.kind}
              className={cn(
                'rounded-md border px-3 py-2 text-micro',
                warning.tone === 'warning'
                  ? 'border-warning-border bg-warning-bg text-warning-text'
                  : 'border-border bg-muted text-muted-foreground',
              )}
            >
              {warning.message}
            </p>
          ))}
        </div>
      ) : null}

      {issues.length > 0 ? (
        <div role="alert" className="rounded-md border border-error-border bg-error-bg px-3 py-2 text-micro text-error-text">
          {issues.map((issue) => (
            <p key={issue}>{issue}</p>
          ))}
        </div>
      ) : null}
      {error ? (
        <p role="alert" className="rounded-md border border-error-border bg-error-bg px-3 py-2 text-micro text-error-text">
          {error}
        </p>
      ) : null}
      {notice ? (
        <p role="status" className="rounded-md border border-success-border bg-success-bg px-3 py-2 text-micro text-success-text">
          {notice}
        </p>
      ) : null}

      {showSaveButton ? (
        <div className="flex items-center justify-end gap-2">
          <Button
            type="button"
            size="sm"
            data-save-model-roles
            disabled={!canSave}
            aria-busy={saving || undefined}
            onClick={() => void handleSave()}
          >
            {saving ? 'Saving…' : mode === 'settings' ? 'Save defaults' : 'Save roles'}
          </Button>
        </div>
      ) : null}
    </div>
  );
}
