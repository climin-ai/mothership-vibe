import fs from 'node:fs';
import path from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import type { UIMessage } from 'ai';
import type { ModelRoles, ProviderDto, ProviderModelOption } from '@mothership/shared';
import { describe, expect, it } from 'vitest';
import { AgentFeed } from '@/components/canvas/AgentFeed';
import { ModelRolesConfig } from '@/components/roles/ModelRolesConfig';
import {
  DEFAULT_CORRECTION_LIMIT,
  ROLE_LABELS,
  applyRolePreset,
  buildModelRoles,
  clampCorrectionLimit,
  correctionLimitLabel,
  draftFromRoles,
  inferRolePreset,
  parseDirectCommand,
  pricingEstimate,
  providerDisclosure,
  roleSummaryLabel,
  roleWarnings,
  rolesEqual,
  validateRoleDraft,
} from '../model-roles-ui';
import {
  formatFallbackReason,
  formatRoleStatus,
  readBriefEvent,
  readChangeSummary,
  readFallbackEvent,
} from '../role-events';
import { DEFAULT_PREFERENCES, parsePreferences } from '../preferences';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

const provider = (overrides: Partial<ProviderDto> = {}): ProviderDto => ({
  id: 'prov_a',
  name: 'Provider A',
  slug: 'custom',
  base_url: 'https://a.example/v1',
  default_model: 'model-a',
  has_api_key: true,
  is_default: true,
  created_at: '2026-12-20T00:00:00.000Z',
  updated_at: '2026-12-20T00:00:00.000Z',
  ...overrides,
});

const model = (id: string, overrides: Partial<ProviderModelOption> = {}): ProviderModelOption => ({
  id,
  label: id.toUpperCase(),
  pricing_tier: 'free',
  supports_vision: false,
  ...overrides,
});

const assignment = (providerId: string, modelId: string) => ({
  provider_id: providerId,
  model_id: modelId,
});

describe('MR-5 model role presets and configuration helpers', () => {
  const providers = [
    provider({ id: 'prov_a', name: 'Provider A', default_model: 'model-a' }),
    provider({ id: 'prov_b', name: 'Provider B', slug: 'fireworks', default_model: 'auto', is_default: false }),
  ];
  const modelsByProvider: Record<string, ProviderModelOption[]> = {
    prov_a: [
      model('model-a', { context_limit: 128000, pricing_tier: 'free', supports_vision: true }),
      model('model-small', { context_limit: 32000, pricing_tier: 'paid' }),
    ],
    prov_b: [
      model('auto', { context_limit: 64000, pricing_tier: 'unknown', supports_vision: true }),
    ],
  };

  it('offers Single model, Plan + Execute and Verify results presets with defaults', () => {
    const defaults = assignment('prov_a', 'model-a');
    let draft = draftFromRoles(null, defaults);
    expect(draft.preset).toBe('single');
    expect(buildModelRoles(draft)).toBeNull();
    expect(roleSummaryLabel(null)).toBeNull();

    draft = applyRolePreset(draft, 'plan_execute', defaults);
    expect(buildModelRoles(draft)).toEqual({ orchestrator: defaults });
    expect(inferRolePreset(buildModelRoles(draft))).toBe('plan_execute');

    draft = applyRolePreset(draft, 'verify_results', defaults);
    const verified = buildModelRoles(draft);
    expect(verified).toMatchObject({ orchestrator: defaults, verifier: defaults, judge: defaults });
    expect(inferRolePreset(verified)).toBe('verify_results');
    expect(rolesEqual(verified, buildModelRoles(draftFromRoles(verified)))).toBe(true);
    expect(roleSummaryLabel(verified)).toBe('Verify results');
  });

  it('keeps fallback and memory controls independent of the preset', () => {
    const defaults = assignment('prov_a', 'model-a');
    const draft = draftFromRoles(
      { fallback: assignment('prov_b', 'auto'), memory: assignment('prov_a', 'model-a') },
      defaults,
    );
    expect(draft.preset).toBe('single');
    expect(buildModelRoles(draft)).toEqual({
      fallback: assignment('prov_b', 'auto'),
      memory: assignment('prov_a', 'model-a'),
    });
    expect(roleSummaryLabel(buildModelRoles(draft))).toBe('Fallback');
  });

  it('validates provider/model assignments and executor requirements', () => {
    const missing = { preset: 'plan_execute' as const, assignments: {} };
    const issues = validateRoleDraft(missing, assignment('prov_a', 'model-a'), providers);
    expect(issues.join(' ')).toContain('Orchestrator');

    const valid = applyRolePreset(draftFromRoles(null), 'plan_execute', assignment('prov_a', 'model-a'));
    expect(validateRoleDraft(valid, assignment('prov_a', 'model-a'), providers)).toEqual([]);
    expect(validateRoleDraft(valid, null, providers, true).join(' ')).toContain('Executor');
    expect(validateRoleDraft(valid, null, providers, false)).toEqual([]);

    const keyless = provider({ id: 'prov_no_key', has_api_key: false });
    const noKeyDraft = {
      preset: 'plan_execute' as const,
      assignments: { orchestrator: assignment('prov_no_key', 'm') },
    };
    expect(validateRoleDraft(noKeyDraft, assignment('prov_a', 'model-a'), [...providers, keyless]).join(' ')).toContain('API key');
  });

  it('accepts one shared model and warns on distinct providers, fallback and window mismatches', () => {
    const shared = roleWarnings(
      { orchestrator: assignment('prov_a', 'model-a'), verifier: assignment('prov_a', 'model-a'), judge: assignment('prov_a', 'model-a') },
      assignment('prov_a', 'model-a'),
      providers,
      modelsByProvider,
    );
    expect(shared.some((warning) => warning.kind === 'shared_model')).toBe(true);
    expect(shared.some((warning) => warning.kind === 'distinct_providers')).toBe(false);
    expect(shared.find((warning) => warning.kind === 'shared_model')?.tone).toBe('info');

    const distinct = roleWarnings(
      { orchestrator: assignment('prov_b', 'auto'), fallback: assignment('prov_a', 'model-small') },
      assignment('prov_a', 'model-a'),
      providers,
      modelsByProvider,
    );
    expect(distinct.find((warning) => warning.kind === 'distinct_providers')?.message).toContain('Provider A');
    expect(distinct.find((warning) => warning.kind === 'distinct_providers')?.message).toContain('Provider B');
    expect(distinct.find((warning) => warning.kind === 'orchestrator_context_smaller')?.message).toContain('64k');
    expect(distinct.find((warning) => warning.kind === 'fallback_context')?.message).toContain('32k');
    expect(distinct.find((warning) => warning.kind === 'fallback_context')?.message).toContain('128k');
    expect(distinct.find((warning) => warning.kind === 'fallback_vision')?.message).toContain('images');

    const sameProviderFallback = roleWarnings(
      { fallback: assignment('prov_a', 'model-a') },
      assignment('prov_a', 'model-a'),
      providers,
      modelsByProvider,
    );
    expect(sameProviderFallback.some((warning) => warning.kind === 'identical_fallback_provider')).toBe(true);
    expect(sameProviderFallback.find((warning) => warning.kind === 'identical_fallback_provider')?.message).toContain('same provider and model');
  });

  it('discloses provider data sharing and requires explicit consent for roles/fallback', () => {
    const roles: ModelRoles = {
      orchestrator: assignment('prov_b', 'auto'),
      fallback: assignment('prov_a', 'model-a'),
    };
    const disclosure = providerDisclosure(roles, assignment('prov_a', 'model-a'), providers, modelsByProvider);
    expect(disclosure.text).toContain('Fallback provider (Provider A) receives the full transcript');
    expect(disclosure.text).toContain('roles never add tools or widen permissions');
    expect(disclosure.consentText).toContain('I understand');
    expect(disclosure.consentText).toContain('fallback provider (Provider A)');
    expect(disclosure.usedRoles.map((entry) => entry.label)).toEqual([
      'Executor',
      'Orchestrator',
      'Fallback',
    ]);
    expect(disclosure.fallbackProviderName).toBe('Provider A');
  });

  it('estimates cost when known and omits a guess otherwise', () => {
    expect(pricingEstimate(null, assignment('prov_a', 'model-a'), providers, modelsByProvider).label).toBe('Free models');
    expect(
      pricingEstimate({ orchestrator: assignment('prov_a', 'model-small') }, assignment('prov_a', 'model-a'), providers, modelsByProvider).label,
    ).toBe('Paid models');
    expect(
      pricingEstimate({ orchestrator: assignment('prov_b', 'auto') }, assignment('prov_a', 'model-a'), providers, modelsByProvider),
    ).toMatchObject({ tone: 'neutral', label: 'Cost estimate unavailable' });
  });

  it('renders one shared model, distinct-provider warnings and explicit consent', () => {
    const shared = renderToStaticMarkup(
      createElement(ModelRolesConfig, {
        mode: 'settings',
        providers,
        modelsByProvider,
        roles: {
          orchestrator: assignment('prov_a', 'model-a'),
          verifier: assignment('prov_a', 'model-a'),
          judge: assignment('prov_a', 'model-a'),
        },
        onSave: () => undefined,
      }),
    );
    expect(shared).toContain('data-model-roles-editor="settings"');
    expect(shared).toContain('role="radiogroup"');
    expect(shared).toContain('role="radio"');
    expect(shared).toContain('One shared model');
    expect(shared).toContain('I understand');
    expect(shared).toContain('data-role-disclosure');
    expect(shared).toContain('Save defaults');

    const distinct = renderToStaticMarkup(
      createElement(ModelRolesConfig, {
        mode: 'session',
        providers,
        modelsByProvider,
        executor: assignment('prov_a', 'model-a'),
        roles: {
          orchestrator: assignment('prov_b', 'auto'),
          fallback: assignment('prov_a', 'model-small'),
        },
        onSave: () => undefined,
      }),
    );
    expect(distinct).toContain('Distinct providers');
    expect(distinct).toContain('Provider A');
    expect(distinct).toContain('Provider B');
    expect(distinct).toContain('Fallback uses the same provider');
    expect(distinct).toContain('Fallback context window');
    expect(distinct).toContain('data-role-warning="distinct_providers"');
    expect(distinct).toContain('data-role-assignment="executor"');
    expect(distinct).toContain('Review Brief before running');
    expect(distinct).toContain('Correction limit');
    expect(distinct).toContain('Cost estimate:');
  });

  it('configures correction limits 0–2 and parses /direct', () => {
    expect(DEFAULT_CORRECTION_LIMIT).toBe(2);
    expect(clampCorrectionLimit(-4)).toBe(0);
    expect(clampCorrectionLimit(9)).toBe(2);
    expect(clampCorrectionLimit(1.4)).toBe(1);
    expect(clampCorrectionLimit('2')).toBe(2);
    expect(correctionLimitLabel(1)).toBe('1 correction');
    expect(correctionLimitLabel(2)).toBe('2 corrections');

    expect(parseDirectCommand('/direct fix the test')).toEqual({ target: 'fix the test' });
    expect(parseDirectCommand('/direct')).toEqual({ target: '' });
    expect(parseDirectCommand('/directed')).toBeNull();
    expect(parseDirectCommand('please /direct')).toBeNull();
  });

  it('parses preferences for Brief review and correction limit safely', () => {
    expect(DEFAULT_PREFERENCES.briefReview).toBe(false);
    expect(DEFAULT_PREFERENCES.correctionLimit).toBe(2);
    expect(parsePreferences({ briefReview: true, correctionLimit: 1 })).toMatchObject({
      briefReview: true,
      correctionLimit: 1,
    });
    expect(parsePreferences({ correctionLimit: 99 }).correctionLimit).toBe(2);
    expect(parsePreferences({ correctionLimit: 'two' }).correctionLimit).toBe(2);
    expect(parsePreferences({ briefReview: 'yes' }).briefReview).toBe(false);
  });
});

describe('MR-5 role event parsers and feed cards', () => {
  const briefPayload = {
    run_id: 'run_1',
    status: 'ready',
    evaluation_available: true,
    brief: {
      version: 1,
      goal: 'Add retry helper',
      context: { files: [{ path: 'a.txt', why: 'main' }], notes: 'keep it small' },
      steps: [{ id: 's1', title: 'Extract helper', detail: 'move retry', files: ['a.txt'], done_when: 'tests pass' }],
      constraints: ['No new deps'],
      acceptance: ['Honor Retry-After'],
      criteria: [{ id: 'c1', step_id: 's1', kind: 'unit', required: true, expected: 'retries', evidence: 'test' }],
      risks: [{ level: 'med', note: 'idempotency' }],
      questions: [],
    },
  };

  it('parses brief, fallback and change-summary parts defensively', () => {
    expect(readBriefEvent({ type: 'data-brief', data: briefPayload })).toMatchObject({
      runId: 'run_1',
      status: 'ready',
      evaluationAvailable: true,
      brief: { version: 1, goal: 'Add retry helper', questions: [] },
    });
    expect(readBriefEvent({ type: 'data-brief', data: { ...briefPayload, status: 'bogus' } })).toBeNull();
    expect(readBriefEvent({ type: 'data-brief', data: 'nope' })).toBeNull();

    expect(
      readFallbackEvent({
        type: 'data-fallback',
        data: {
          run_id: 'run_1', step: 1, role: 'executor', reason: 'rate_limited', skipped: false,
          source: { provider_id: 'p1', model_id: 'm1' },
          destination: { provider_id: 'p2', model_id: 'm2' },
        },
      }),
    ).toMatchObject({ role: 'executor', reason: 'rate_limited', skipped: false });
    expect(readFallbackEvent({ type: 'data-fallback', data: { run_id: 'run_1' } })).toBeNull();

    expect(
      readChangeSummary({
        type: 'data-report',
        data: {
          run_id: 'run_1', brief_version: 1, status: 'completed',
          summary: 'Updated a.txt.', changed_files: ['a.txt'],
        },
      }),
    ).toMatchObject({ runId: 'run_1', briefVersion: 1, changedFiles: ['a.txt'] });
    expect(readChangeSummary({ type: 'data-report', data: {} })).toBeNull();
    expect(formatFallbackReason('breaker_open')).toBe('provider breaker open');
    expect(formatRoleStatus('budget_exceeded')).toBe('Stopped at token budget');
    expect(ROLE_LABELS.orchestrator).toBe('Orchestrator');
  });

  const message = (parts: unknown[]): UIMessage =>
    ({ id: 'm1', role: 'assistant', parts }) as UIMessage;

  it('renders Brief statuses, open questions and review approval', () => {
    const ready = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [message([{ type: 'data-brief', data: briefPayload }])],
      }),
    );
    expect(ready).toContain('data-brief-card="ready"');
    expect(ready).toContain('Planning Brief');
    expect(ready).toContain('Orchestrator');
    expect(ready).toContain('Add retry helper');
    expect(ready).toContain('Extract helper');
    expect(ready).toContain('idempotency');

    const questions = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [message([{
          type: 'data-brief',
          data: {
            ...briefPayload,
            status: 'questions',
            brief: { ...briefPayload.brief, questions: ['Which file should change?'] },
          },
        }])],
      }),
    );
    expect(questions).toContain('Open questions');
    expect(questions).toContain('Which file should change?');

    const review = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [message([{ type: 'data-brief', data: { ...briefPayload, status: 'review', message: 'Review first.' } }])],
        onApproveBrief: () => undefined,
      }),
    );
    expect(review).toContain('Awaiting review');
    expect(review).toContain('Approve Brief and continue');

    const raw = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [message([{
          type: 'data-brief',
          data: {
            run_id: 'run_1', status: 'raw_prompt', brief: null, evaluation_available: false,
            message: 'Continuing with the original request; evaluation is unavailable.',
          },
        }])],
      }),
    );
    expect(raw).toContain('Raw prompt fallback');
    expect(raw).toContain('Evaluation unavailable');
    expect(raw).toContain('original request');
  });

  it('renders fallback notices and persisted Executor change summaries', () => {
    const fallback = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [message([{
          type: 'data-fallback',
          data: {
            run_id: 'run_1', step: 1, role: 'executor', reason: 'incompatible_input', skipped: true,
            message: 'Fallback skipped: image attachments need vision.',
            source: { provider_id: 'p1', model_id: 'primary' },
            destination: { provider_id: 'p2', model_id: 'fallback' },
          },
        }])],
      }),
    );
    expect(fallback).toContain('data-fallback-notice="skipped"');
    expect(fallback).toContain('Fallback skipped');
    expect(fallback).toContain('Executor');
    expect(fallback).toContain('primary → fallback');
    expect(fallback).toContain('image attachments need vision');

    const report = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [message([{
          type: 'data-report',
          data: {
            run_id: 'run_1', brief_version: 1, status: 'completed',
            summary: 'Updated a.txt and ran tests.', changed_files: ['a.txt'],
          },
        }])],
      }),
    );
    expect(report).toContain('data-report-card="completed"');
    expect(report).toContain('Change summary');
    expect(report).toContain('Executor');
    expect(report).toContain('Updated a.txt and ran tests.');
    expect(report).toContain('a.txt');
  });

  it('keeps ordinary and single-model views free of role elements', () => {
    const html = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [message([{ type: 'text', text: 'Plain assistant reply.' }])],
      }),
    );
    expect(html).toContain('Plain assistant reply.');
    expect(html).not.toContain('data-brief-card');
    expect(html).not.toContain('data-fallback-notice');
    expect(html).not.toContain('data-report-card');
  });
});

describe('MR-5 wiring contracts', () => {
  it('adds a Settings Model roles section with default roles saved via settings PATCH', () => {
    const sections = source('lib/settings-sections.ts');
    expect(sections).toContain("{ id: 'roles', label: 'Model roles' }");
    const dialog = source('components/settings/SettingsDialog.tsx');
    expect(dialog).toContain("import { ModelRolesSection } from '@/components/settings/ModelRolesSection'");
    expect(dialog).toContain("activeSection === 'roles'");
    expect(dialog).toContain('<ModelRolesSection');
    const section = source('components/settings/ModelRolesSection.tsx');
    expect(section).toContain("api.settings.update({ model_roles_default: roles })");
    expect(section).toContain('notifySettingsChanged(next)');
    expect(section).toContain('<ModelRolesConfig');
  });

  it('configures per-session role presets from the existing Code model chip dialog', () => {
    const modal = source('components/modals/ModelProviderModal.tsx');
    expect(modal).toContain("import { ModelRolesConfig } from '@/components/roles/ModelRolesConfig'");
    expect(modal).toContain("activeSession?.kind === 'code'");
    expect(modal).toContain('<ModelRolesConfig');
    expect(modal).toContain('updateSessionRoles(activeSession.id, roles)');
    expect(modal).toContain('<Collapsible defaultOpen={Boolean(activeSession.model_roles)}>');
    // Chat, Vibe and single-model (roles off) keep the unchanged chip view.
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('rolePresetLabel = null');
    expect(composer).toContain('{rolePresetLabel ? (');
    expect(composer).not.toContain('ModelRolesConfig');
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain(
      "rolePresetLabel={activeSession?.kind === 'code' ? roleSummaryLabel(activeSession.model_roles) : null}",
    );
    const store = source('store/session-store.tsx');
    expect(store).toContain('updateSessionRoles: (sessionId: string, roles: ModelRoles | null) => Promise<SessionDto>');
    expect(store).toContain("api.sessions.update(sessionId, { model_roles: roles })");
  });

  it('offers keyboard-accessible role selectors, consent, warnings and disclosures', () => {
    const config = source('components/roles/ModelRolesConfig.tsx');
    for (const snippet of [
      'role="radiogroup"',
      'role="radio"',
      'aria-checked={selected}',
      'tabIndex={selected ? 0 : -1}',
      "event.key === 'ArrowRight'",
      "event.key === 'ArrowLeft'",
      "event.key === 'Home'",
      "event.key === 'End'",
      `aria-label={\`\${label} provider\`}`,
      `aria-label={\`\${label} model\`}`,
      'disclosure.consentText',
      'Provider data sharing',
      'Cost estimate:',
      'Correction limit',
      'Review Brief before running',
      'data-role-warning',
      'data-model-roles-unavailable',
      'Connect an AI provider with an API key to configure model roles.',
      '(!requiresConsent || consent)',
    ]) {
      expect(config).toContain(snippet);
    }
  });

  it('wires optional Brief review, /direct bypass and report/brief/fallback cards', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    for (const snippet of [
      'parseDirectCommand',
      'skipPlannerNextRef.current = true',
      "...(skipPlanner ? { skip_planner: true } : {})",
      "...(brief_review ? { brief_review: true } : {})",
      "activeSession?.kind === 'code' && preferences.briefReview",
      "onApproveBrief={() => submit('Approved — continue with this reviewed Brief.')}",
    ]) {
      expect(workspace).toContain(snippet);
    }
    const menus = source('lib/composer-menus.ts');
    expect(menus).toContain("command: '/direct'");
    expect(menus).toContain("action: 'direct'");
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain("const next = '/direct '");
    expect(composer).not.toContain('role="combobox"');
    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain('<BriefCard');
    expect(feed).toContain('<FallbackNotice');
    expect(feed).toContain('<ChangeSummaryCard');
    const parts = source('lib/feed-parts.ts');
    expect(parts).toContain("type === 'data-brief'");
    expect(parts).toContain("type === 'data-fallback'");
    expect(parts).toContain("type === 'data-report'");
  });

  it('documents model roles in DESIGN.md without weakening the visual rules', () => {
    const design = fs.readFileSync(path.resolve(srcRoot, '../../../DESIGN.md'), 'utf8');
    expect(design).toContain('MR-5 keeps the single-model chip by default');
    expect(design).toContain('Offer role presets and an expandable list of assignments');
    expect(design).toContain('disclose cross-provider data sharing');
  });
});
