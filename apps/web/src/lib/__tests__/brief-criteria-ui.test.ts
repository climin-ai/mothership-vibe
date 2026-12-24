import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { UIMessage } from 'ai';
import { AgentFeed } from '@/components/canvas/AgentFeed';
import { readBriefEvent } from '@/lib/role-events';

const briefPayload = {
  run_id: 'run_login',
  status: 'ready',
  evaluation_available: true,
  frozen: true,
  objective_hash: 'sha256:login',
  brief: {
    version: 2,
    goal: 'Add login validation',
    context: { files: [], notes: '' },
    steps: [{ id: 's1', title: 'Validate login', detail: '', files: [], done_when: 'tests pass' }],
    constraints: [],
    acceptance: ['Covers success, invalid credentials, empty inputs and regressions'],
    criteria: [
      {
        id: 'c-success', step_id: 's1', kind: 'unit', category: 'correctness', required: true,
        expected: 'Valid credentials sign in',
        checks: [{ type: 'unit', target: 'tests/login.test.ts' }],
        evidence_requirements: ['login success test output'],
      },
      {
        id: 'c-regression', step_id: 's1', kind: 'e2e', category: 'regression', required: false,
        expected: 'Existing flows still work',
        checks: [{ type: 'e2e', target: 'e2e/login.spec.ts' }],
        evidence_requirements: ['regression e2e output'],
      },
    ],
    risks: [],
    questions: [],
  },
};

const message = (parts: unknown[]): UIMessage =>
  ({ id: 'm1', role: 'assistant', parts }) as UIMessage;

describe('Phase 9 MR-12 Brief criteria UI', () => {
  it('parses categories, check types, targets, evidence requirements and frozen metadata', () => {
    const parsed = readBriefEvent({ type: 'data-brief', data: briefPayload });
    expect(parsed).not.toBeNull();
    expect(parsed?.frozen).toBe(true);
    expect(parsed?.objectiveHash).toBe('sha256:login');
    expect(parsed?.brief?.criteria[0]).toMatchObject({
      id: 'c-success',
      category: 'correctness',
      checkType: 'unit',
      checkTypes: ['unit'],
      checks: [{ type: 'unit', target: 'tests/login.test.ts' }],
      evidenceRequirements: ['login success test output'],
    });
    expect(parsed?.brief?.criteria[1]).toMatchObject({
      category: 'regression',
      required: false,
      checkTypes: ['e2e'],
    });
  });

  it('renders frozen status, categories, check types and evidence requirements', () => {
    const html = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [message([{ type: 'data-brief', data: briefPayload }])],
      }),
    );
    for (const snippet of [
      'data-brief-frozen="true"',
      'Frozen',
      'Correctness',
      'Regression',
      'data-criterion-check-type="unit"',
      'data-criterion-check-type="e2e"',
      'Checks: unit (tests/login.test.ts)',
      'Evidence: login success test output',
      'required',
      'optional',
      'v2',
    ]) {
      expect(html).toContain(snippet);
    }
  });
});
