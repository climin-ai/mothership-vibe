import fs from 'node:fs';
import path from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { PlanSummaryDto } from '../api';
import { buildIdeaInterviewPrompt, buildPlanMdPrompt } from '../idea-start';
import { planCounts } from '../next-slice';
import { IdeaStart } from '@/components/canvas/IdeaStart';
import { PlanProgress } from '@/components/canvas/PlanProgress';

const webRoot = path.resolve(import.meta.dirname, '../..');
const repoRoot = path.resolve(webRoot, '../../..');
const source = (relative: string) => fs.readFileSync(path.join(webRoot, relative), 'utf8');
const repoSource = (relative: string) => fs.readFileSync(path.join(repoRoot, relative), 'utf8');

function plan(overrides: Partial<PlanSummaryDto> = {}): PlanSummaryDto {
  return {
    has_plan_md: true,
    path: 'PLAN.md',
    slices: [
      { line: 5, title: '1.1 — Scaffold', checked: true, phase: 'Phase 1' },
      { line: 8, title: '1.2 — Habit form', checked: false, phase: 'Phase 1' },
      { line: 11, title: '1.3 — Dashboard', checked: false, phase: 'Phase 1' },
      { line: 14, title: '1.4 — Polish', checked: true, phase: 'Phase 2' },
    ],
    next: {
      line: 8,
      title: '1.2 — Habit form',
      checked: false,
      phase: 'Phase 1',
    },
    completed_count: 2,
    total_count: 4,
    ...overrides,
  };
}

describe('VB-4 idea-to-plan helpers', () => {
  it('builds the interview prompt with up to five ask_user questions and no early writes', () => {
    const prompt = buildIdeaInterviewPrompt('  A habit tracker for our running club  ');
    expect(prompt).toContain('I have a new idea: A habit tracker for our running club');
    expect(prompt).toContain('ask_user');
    expect(prompt).toContain('up to five short multiple-choice questions');
    expect(prompt).toContain('who it is for');
    expect(prompt).toContain('what it must do');
    expect(prompt).toContain('look or style');
    expect(prompt).toContain('Do not change any files yet');
    expect(prompt).toContain('PLAN.md');
  });

  it('builds the post-approval build turn prompt in the exact PLAN.md format', () => {
    const prompt = buildPlanMdPrompt();
    for (const want of [
      'The plan is approved',
      'PLAN.md',
      '/next format',
      '- [ ] **<short slice title>** · Deps:',
      '- Build:',
      '- Files:',
      '- Verify:',
      'Do not start building any slice yet',
    ]) {
      expect(prompt).toContain(want);
    }
  });

  it('uses the Go-counted progress instead of recomputing from slices', () => {
    const counts = planCounts(plan({ completed_count: 2, total_count: 4 }));
    expect(counts).toMatchObject({ completed: 2, total: 4, remaining: 2 });
  });
});

describe('VB-4 New idea start screen', () => {
  it('renders the one-sentence idea form and quick reply hints', () => {
    const html = renderToStaticMarkup(
      createElement(IdeaStart, { workspaceName: 'habit-app', onSubmit: () => {} }),
    );
    expect(html).toContain('data-idea-start');
    expect(html).toContain('New idea');
    expect(html).toContain('Describe what you want to build in one sentence');
    expect(html).toContain('habit-app');
    expect(html).toContain('Start interview');
    expect(html).toContain('Who it is for');
    expect(html).toContain('What it must do');
    expect(html).toContain('Any look in mind');
    expect(html).toContain('PLAN.md');
    // Empty input disables the button until Sam types an idea.
    expect(html).toContain('disabled');
  });

  it('is wired into an empty Vibe session with the prompt builder', () => {
    const component = source('components/canvas/IdeaStart.tsx');
    expect(component).toContain('buildIdeaInterviewPrompt(idea)');
    expect(component).toContain('Up to five quick questions');
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain('isVibeMode && messages.length === 0');
    expect(workspace).toContain('<IdeaStart');
    expect(workspace).toContain('onSubmit={submit}');
  });
});

describe('VB-4 PLAN.md progress checklist', () => {
  it('renders a checklist, a progress bar and Build next step', () => {
    const html = renderToStaticMarkup(
      createElement(PlanProgress, { plan: plan(), onBuildNext: () => {} }),
    );
    expect(html).toContain('data-plan-progress');
    expect(html).toContain('PLAN.md checklist');
    expect(html).toContain('2 / 4');
    expect(html).toContain('role="progressbar"');
    expect(html).toContain('aria-valuenow="50"');
    expect(html).toContain('aria-valuetext="2 of 4 steps done"');
    expect(html).toContain('data-slice-line="5"');
    expect(html).toContain('data-slice-checked="true"');
    expect(html).toContain('data-slice-checked="false"');
    expect(html).toContain('1.2 — Habit form');
    expect(html).toContain('Build next step');
    expect(html).toContain('data-build-next-step');
  });

  it('shows completion and disables Build next step when all slices are done', () => {
    const done = plan({
      slices: [
        { line: 5, title: '1.1 — Done', checked: true },
        { line: 8, title: '1.2 — Done', checked: true },
      ],
      completed_count: 2,
      total_count: 2,
      next: null,
    });
    const html = renderToStaticMarkup(
      createElement(PlanProgress, { plan: done, onBuildNext: () => {} }),
    );
    expect(html).toContain('data-plan-complete');
    expect(html).toContain('All PLAN.md steps are complete (2 / 2)');
    expect(html).not.toContain('data-build-next-step');
  });

  it('explains a disabled Build next step and renders nothing without a PLAN.md', () => {
    const html = renderToStaticMarkup(
      createElement(PlanProgress, {
        plan: plan(),
        disabledReason: 'Approve the plan before building the next step.',
        onBuildNext: () => {},
      }),
    );
    expect(html).toContain('Approve the plan before building the next step.');
    expect(html).toMatch(/data-build-next-step[^>]*disabled/);
    expect(
      renderToStaticMarkup(
        createElement(PlanProgress, {
          plan: plan({ has_plan_md: false, slices: [], completed_count: 0, total_count: 0, next: null }),
          onBuildNext: () => {},
        }),
      ),
    ).toBe('');
  });

  it('wires the checklist into the Vibe shell and Build next step to /next', () => {
    const shell = source('components/canvas/VibeShell.tsx');
    expect(shell).toContain('children?: ReactNode');
    expect(shell).toContain('{children ?');
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain('<PlanProgress');
    expect(workspace).toContain('onBuildNext={() => void runNextSlice()}');
    expect(workspace).toContain('busy={nextRunBusy}');
    expect(workspace).toContain('void refreshPlan()');
    expect(workspace).toContain('api.automations.complete(');
  });

  it('starts a build turn to write PLAN.md after approving in Vibe mode', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain('buildPlanMdPrompt');
    expect(workspace).toContain('const startPlanMdTurn = useCallback');
    expect(workspace).toContain("contextRef.current = { ...contextRef.current, mode: 'build' }");
    expect(workspace).toContain('startPlanMdTurn();');
    expect(workspace).toContain("if (activeSession?.kind === 'vibe') startPlanMdTurn();");
  });

  it('carries Go-counted progress in the workspace and plan contracts', () => {
    const schema = repoSource('packages/shared/src/workspace.schema.ts');
    expect(schema).toContain('plan_completed_count: number');
    expect(schema).toContain('plan_remaining_count: number');
    expect(schema).toContain('plan_total_count: number');
    const api = source('lib/api.ts');
    expect(api).toContain('completed_count: number');
    expect(api).toContain('total_count: number');
    expect(api).toContain('checkpoint_id?: string | null');
    const goWorkspace = repoSource('apps/server-go/internal/services/workspaces.go');
    expect(goWorkspace).toContain('func CountPlanCheckboxes');
    expect(goWorkspace).toContain('PlanCompletedCount');
    expect(goWorkspace).toContain('PlanTotalCount');
    const goRoute = repoSource('apps/server-go/internal/httpapi/workspaces.routes.go');
    expect(goRoute).toContain('CompletedCount: completedCount');
    const automationRoute = repoSource('apps/server-go/internal/httpapi/automations.routes.go');
    expect(automationRoute).toContain('SavePlanStepCheckpoint');
    expect(automationRoute).toContain('CheckpointID');
    const prompts = repoSource('apps/server-go/internal/agent/prompts.go');
    expect(prompts).toContain('New idea interview');
    expect(prompts).toContain('PLAN.md format');
  });
});
