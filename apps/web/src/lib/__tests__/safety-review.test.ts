import fs from 'node:fs';
import path from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { ShipChecklist } from '@/components/canvas/ShipChecklist';
import {
  addedDependencies,
  buildSafetyFixPrompt,
  groupSafetyFindings,
  isHighSeveritySecret,
  mergeSafetyFindings,
  overrideMatches,
} from '../safety-review';
import type { SafetyFinding, ShipReview } from '@mothership/shared';

const webRoot = path.resolve(import.meta.dirname, '../..');
const repoRoot = path.resolve(webRoot, '../../..');
const source = (relative: string) => fs.readFileSync(path.join(webRoot, relative), 'utf8');
const repoSource = (relative: string) => fs.readFileSync(path.join(repoRoot, relative), 'utf8');

const secretFinding: SafetyFinding = {
  severity: 'high',
  file: 'src/config.ts',
  line: 1,
  title: 'OpenAI-style API key',
  plain_explanation: 'A value that looks like an OpenAI API key was added in this change.',
  suggested_fix: 'Remove the real value from the code and rotate the key.',
  kind: 'secret',
};

const blockedReview: ShipReview = {
  workspace_id: 'ws_1',
  snapshot_id: 'snap_1',
  blocked: true,
  blocked_reason: 'High-severity secret detected in the changes.',
  findings: [
    secretFinding,
    {
      severity: 'low',
      file: 'package.json',
      line: 4,
      title: 'New dependency: express',
      plain_explanation: 'This change adds the package express. Confirm you expected to add it.',
      suggested_fix: 'Keep it only if you trust the package; otherwise remove it from package.json.',
      kind: 'dependency',
    },
  ],
  dependencies: [{ name: 'express', change: 'added' }],
};

describe('VB-5 safety review helpers', () => {
  it('groups findings by severity with high first', () => {
    const groups = groupSafetyFindings([
      { ...secretFinding, severity: 'low', title: 'Low thing' },
      secretFinding,
      { ...secretFinding, severity: 'medium', title: 'Medium thing', kind: 'audit' },
    ]);
    expect(groups.high.map((f) => f.title)).toEqual(['OpenAI-style API key']);
    expect(groups.medium.map((f) => f.title)).toEqual(['Medium thing']);
    expect(groups.low.map((f) => f.title)).toEqual(['Low thing']);
    expect(isHighSeveritySecret(secretFinding)).toBe(true);
    expect(isHighSeveritySecret({ ...secretFinding, severity: 'medium' })).toBe(false);
    expect(isHighSeveritySecret({ ...secretFinding, kind: 'audit', severity: 'high' })).toBe(false);
  });

  it('recognizes only the typed override phrase and merges audit findings', () => {
    expect(overrideMatches('ship anyway')).toBe(true);
    expect(overrideMatches('  SHIP ANYWAY  ')).toBe(true);
    expect(overrideMatches('yes')).toBe(false);
    expect(overrideMatches('')).toBe(false);

    const audit: SafetyFinding = {
      severity: 'medium',
      file: 'a.ts',
      line: 9,
      title: 'Unsafe eval',
      plain_explanation: 'Untrusted input reaches eval.',
      suggested_fix: 'Use JSON.parse.',
      kind: 'audit',
    };
    const merged = mergeSafetyFindings([secretFinding], [audit, audit]);
    expect(merged.map((f) => f.title)).toEqual(['OpenAI-style API key', 'Unsafe eval']);
  });

  it('builds a plain Fix it prompt without exposing a secret value', () => {
    const prompt = buildSafetyFixPrompt(secretFinding);
    expect(prompt).toContain('Please fix this security finding before shipping:');
    expect(prompt).toContain('Finding: OpenAI-style API key');
    expect(prompt).toContain('Where: src/config.ts:1');
    expect(prompt).toContain('Why it matters:');
    expect(prompt).toContain('Suggested fix:');
    expect(prompt).toContain('Do not add or reveal any real secrets.');
    expect(addedDependencies(blockedReview.dependencies).map((d) => d.name)).toEqual(['express']);
  });
});

describe('VB-5 ShipChecklist rendering', () => {
  it('shows the blocked state, findings, Fix it, dependencies and typed override', () => {
    const html = renderToStaticMarkup(
      createElement(ShipChecklist, {
        workspaceId: 'ws_1',
        initialReview: blockedReview,
        onFixIt: () => {},
        onCommit: () => {},
      }),
    );
    expect(html).toContain('data-ship-checklist');
    expect(html).toContain('Ready to ship?');
    expect(html).toContain('data-ship-blocked');
    expect(html).toContain('ship anyway');
    expect(html).toContain('data-ship-finding');
    expect(html).toContain('data-severity="high"');
    expect(html).toContain('data-finding-kind="secret"');
    expect(html).toContain('OpenAI-style API key');
    expect(html).toContain('src/config.ts:1');
    expect(html).toContain('A value that looks like an OpenAI API key was added in this change.');
    expect(html).toContain('Fix it');
    expect(html).toContain('data-ship-dependencies');
    expect(html).toContain('express');
    expect(html).toContain('data-confirm-dependencies');
    expect(html).toContain('Run security audit');
    expect(html).toContain('data-ship-override-input');
    expect(html).toContain('data-ship-commit');
    const commitTag = html.match(/<button[^>]*data-ship-commit[^>]*>/)?.[0] ?? '';
    expect(commitTag).toMatch(/\sdisabled(?:="")?[\s>]/);
  });

  it('shows a clear state and enables Commit when Go reports nothing blocking', () => {
    const clean: ShipReview = {
      workspace_id: 'ws_1',
      snapshot_id: 'snap_1',
      blocked: false,
      findings: [],
      dependencies: [],
    };
    const html = renderToStaticMarkup(
      createElement(ShipChecklist, {
        workspaceId: 'ws_1',
        initialReview: clean,
        onCommit: () => {},
      }),
    );
    expect(html).toContain('data-ship-clear');
    expect(html).toContain('No problems found. Ready to ship.');
    expect(html).not.toContain('data-ship-blocked');
    expect(html).not.toContain('data-ship-override-input');
    const commitTag = html.match(/<button[^>]*data-ship-commit[^>]*>/)?.[0] ?? '';
    expect(commitTag).not.toMatch(/\sdisabled(?:="")?[\s>]/);
  });
});

describe('VB-5 wiring contracts', () => {
  it('wires ShipChecklist into Vibe, the API client and the shared schema', () => {
    const component = source('components/canvas/ShipChecklist.tsx');
    for (const snippet of [
      'api.workspaces.shipReview',
      'api.workspaces.shipAudit',
      'buildSafetyFixPrompt',
      'data-ship-blocked',
      'data-ship-override-input',
      'data-ship-commit',
      'data-confirm-dependencies',
      'data-fix-finding',
      'data-run-security-audit',
      'No problems found. Ready to ship.',
    ]) {
      expect(component).toContain(snippet);
    }
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    for (const snippet of [
      '<ShipChecklist',
      'onFixIt={(prompt) =>',
      'setQueuedPrompt(prompt)',
      'onCommit={commitShip}',
      'override_confirmation',
      "refreshKey={diff?.snapshot_id ?? 'clean'}",
      'api.workspaces.createPr',
    ]) {
      expect(workspace).toContain(snippet);
    }
    const shell = source('components/canvas/VibeShell.tsx');
    expect(shell).toContain("label: 'Ship'");
    expect(shell).not.toContain("state: 'later'");
    expect(shell).not.toContain('Coming soon');

    const api = source('lib/api.ts');
    expect(api).toContain('shipReview: async');
    expect(api).toContain('shipAudit: async');
    expect(api).toContain('/ship-review/audit');
    expect(api).toContain('shipReviewSchema');
    expect(api).toContain('override_confirmation?: string');

    const shared = repoSource('packages/shared/src/safety.schema.ts');
    expect(shared).toContain("SAFETY_OVERRIDE_PHRASE = 'ship anyway'");
    expect(shared).toContain('shipReviewSchema');
    expect(shared).toContain('shipAuditResponseSchema');
    expect(repoSource('packages/shared/src/index.ts')).toContain("safety.schema.js");
  });

  it('keeps the Go decision point: Go sets blocked, the UI only reads it', () => {
    const safety = repoSource('apps/server-go/internal/services/safety.go');
    for (const snippet of [
      'SafetyOverridePhrase = "ship anyway"',
      'SafetyKindSecret',
      'SafetyKindDependency',
      'SafetyKindAudit',
      'func (s *SafetyService) Review',
      'func (s *SafetyService) RunAudit',
      'func (s *SafetyService) checkForShip',
      'scanDiffForSecrets',
      'shannonEntropy',
      'parsePackageJSONDeps',
      'parseRequirementsTxt',
      'parseLockfileDeps',
      'ParseAuditFindings',
      'RedactSensitiveText',
      'ErrPolicyBlocked',
    ]) {
      expect(safety).toContain(snippet);
    }
    const pr = repoSource('apps/server-go/internal/services/pr.go');
    expect(pr).toContain('s.Safety.checkForShip');
    expect(pr).toContain('OverrideConfirmation');
    const routes = repoSource('apps/server-go/internal/httpapi/safety.routes.go');
    for (const snippet of [
      'shipReviewHandler',
      'shipReviewAuditHandler',
      'RunSecurityAudit',
      'policy.ModeReadOnly',
      'policy.IsMutatingTool',
      'readOnlyTools := []string{"list_files", "read_file", "search_code", "git_diff"}',
    ]) {
      expect(routes).toContain(snippet);
    }
    const router = repoSource('apps/server-go/internal/httpapi/router.go');
    expect(router).toContain('api.Get("/workspaces/{id}/ship-review"');
    expect(router).toContain('api.Post("/workspaces/{id}/ship-review/audit"');
    const component = source('components/canvas/ShipChecklist.tsx');
    expect(component).not.toContain('isHighSeveritySecret(');
  });
});
