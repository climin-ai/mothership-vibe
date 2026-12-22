import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const webRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(webRoot, relative), 'utf8');

describe('VB-2: enforced plan mode with approval', () => {
  it('the api client exposes the plan routes', () => {
    const client = source('lib/api.ts');
    expect(client).toContain('plan: (id: string) => get<PlanDto | null>');
    expect(client).toContain('planApprove: (id: string, planId?: string)');
    expect(client).toContain('planReject: (id: string, planId?: string)');
    expect(client).toContain('planProgress: (id: string, planId: string, done: string[])');
    expect(client).toContain("patch<PlanDto>(`/sessions/${encodeURIComponent(id)}/plan`, input)");
  });

  it('the PlanCard has the four actions, steps, risks and an edit mode', () => {
    const card = source('components/canvas/PlanCard.tsx');
    expect(card).toContain('data-plan-card');
    expect(card).toContain('Approve and build');
    expect(card).toContain('Edit plan');
    expect(card).toContain('Ask a question');
    expect(card).toContain('Reject');
    expect(card).toContain('Save plan');
    expect(card).toContain('RISK_LABEL[step.risk]');
    // The checkboxes only render on an approved plan.
    expect(card).toContain("plan.status === 'approved' && onToggleStep");
  });

  it('the feed renders data-plan parts as PlanCards with Go-owned actions', () => {
    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain("part.type === 'data-plan'");
    expect(feed).toContain('onPlanAction');
  });

  it('the workspace handler calls the Go routes for every action', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain('.planApprove(sessionId, planId)');
    expect(workspace).toContain('.planReject(sessionId, planId)');
    expect(workspace).toContain('.planEdit(sessionId, { plan_id: planId, steps })');
    expect(workspace).toContain('.planProgress(sessionId, planId,');
  });
});
