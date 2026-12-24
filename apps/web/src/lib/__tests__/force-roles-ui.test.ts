import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { latestBriefFromMessages } from '@/lib/model-roles-ui';
import { forceMemberModelLabel, forceMemberRoleLabel } from '@/lib/force-ui';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

function sourceWithForceHelpers(relative: string): string {
  return source(relative);
}

describe('Phase 9 MR-7 Force rank model assignments UI', () => {
  it('extracts the latest ready/review Brief from Code messages', () => {
    const brief = {
      version: 1,
      goal: 'Add retry helper',
      context: { files: [], notes: '' },
      steps: [{ id: 's1', title: 'Helper', detail: '', files: [], done_when: '' }],
      constraints: [],
      acceptance: [],
      criteria: [],
      risks: [],
      questions: [],
    };
    const messages = [
      {
        parts: [{ type: 'data-brief', data: { run_id: 'r1', status: 'questions', brief: { ...brief, questions: ['which?'] }, evaluation_available: false } }],
      },
      {
        parts: [{ type: 'data-brief', data: { run_id: 'r2', status: 'ready', brief, evaluation_available: true } }],
      },
      {
        parts: [{ type: 'data-brief', data: { run_id: 'r3', status: 'raw_prompt', brief: null, evaluation_available: false } }],
      },
    ];
    expect(latestBriefFromMessages(messages)?.goal).toBe('Add retry helper');
    expect(latestBriefFromMessages(null)).toBeNull();
    expect(latestBriefFromMessages([{ parts: [{ type: 'data-brief', data: { status: 'ready', brief: { goal: '' } } }] }])).toBeNull();
  });

  it('formats rank model assignments for the Force roster', () => {
    expect(
      forceMemberModelLabel({ role: 'major', model_role: 'orchestrator', model_id: 'plan-model', provider_id: 'prov_plan' }),
    ).toBe('Orchestrator · plan-model');
    expect(
      forceMemberModelLabel({ role: 'captain', model_role: 'verifier', model_id: 'verify-model' }),
    ).toBe('Verifier · verify-model');
    expect(
      forceMemberModelLabel({ role: 'private', model_role: 'executor', model_id: 'exec-model' }),
    ).toBe('Executor · exec-model');
    expect(forceMemberModelLabel({ role: 'private', model_id: null })).toBeNull();
    expect(forceMemberRoleLabel('major')).toBe('Major');
  });

  it('launches Force with the active Code role snapshot and Brief', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    for (const snippet of [
      'latestBriefFromMessages',
      'codeSession?.model_roles',
      'model_roles: codeSession.model_roles',
      '...(brief ? { brief } : {})',
      'provider_id: selectedProvider.id',
      'model_id: selectedModelId',
    ]) {
      expect(workspace).toContain(snippet);
    }
  });

  it('shows the model role assignment in the Force panel', () => {
    const panel = sourceWithForceHelpers('components/inspector/ForcePanel.tsx');
    for (const snippet of [
      'forceMemberModelLabel',
      'data-force-member-model={member.model_id}',
      'Provider: ${member.provider_id}',
    ]) {
      expect(panel).toContain(snippet);
    }
    const ui = source('lib/force-ui.ts');
    expect(ui).toContain('forceMemberModelLabel');
    expect(ui).toContain('forceRankModelRole');
  });
});
