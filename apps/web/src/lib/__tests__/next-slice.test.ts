import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import type { AutomationNextResult, PlanSummaryDto } from '../api';
import { filterSlashCommands } from '../composer-menus';
import {
  isNextCommand,
  nextRunPrompt,
  planCounts,
  shouldRunNext,
  visibleCodeModes,
} from '../next-slice';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

function plan(overrides: Partial<PlanSummaryDto> = {}): PlanSummaryDto {
  return {
    has_plan_md: true,
    path: 'PLAN.md',
    slices: [
      { line: 5, title: '1.1 Done', checked: true, phase: 'Phase 1' },
      {
        line: 7,
        title: '1.2 Next',
        checked: false,
        phase: 'Phase 1',
        verify_command: 'go test ./...',
      },
      { line: 10, title: '1.3 Later', checked: false, phase: 'Phase 1' },
    ],
    completed_count: 1,
    total_count: 3,
    next: {
      line: 7,
      title: '1.2 Next',
      checked: false,
      phase: 'Phase 1',
      verify_command: 'go test ./...',
    },
    ...overrides,
  };
}

function nextResult(overrides: Partial<AutomationNextResult> = {}): AutomationNextResult {
  return {
    has_plan_md: true,
    slice: { line: 7, title: '1.2 Next', phase: 'Phase 1', verify_command: 'go test ./...' },
    prompt_context:
      'You are executing the next unchecked slice of the repository PLAN.md.\nTask: 1.2 Next',
    ...overrides,
  };
}

describe('Run /next helpers (P4.4)', () => {
  it('recognises the /next command only as the whole message', () => {
    expect(isNextCommand('/next')).toBe(true);
    expect(isNextCommand('  /NEXT  ')).toBe(true);
    expect(isNextCommand('/next please')).toBe(false);
    expect(isNextCommand('please run /next')).toBe(false);
    expect(isNextCommand('')).toBe(false);
  });

  it('treats Run /next mode or the /next command as a next run, never in chat', () => {
    expect(shouldRunNext('next', '')).toBe(true);
    expect(shouldRunNext('next', 'anything typed')).toBe(true);
    expect(shouldRunNext('build', '/next')).toBe(true);
    expect(shouldRunNext('ask', '/next')).toBe(true);
    expect(shouldRunNext('build', 'build the app')).toBe(false);
    expect(shouldRunNext('next', '', true)).toBe(false);
    expect(shouldRunNext('build', '/next', true)).toBe(false);
  });

  it('uses the sidecar prompt context, falling back to the slice title', () => {
    expect(nextRunPrompt(nextResult())).toContain('You are executing the next unchecked slice');
    expect(nextRunPrompt(nextResult({ prompt_context: '   ' }))).toBe(
      'Execute the next unchecked PLAN.md slice: 1.2 Next',
    );
    expect(nextRunPrompt(nextResult({ prompt_context: null }))).toBe(
      'Execute the next unchecked PLAN.md slice: 1.2 Next',
    );
    expect(nextResult({ prompt_context: null, slice: null }).slice).toBeNull();
    expect(nextRunPrompt(nextResult({ prompt_context: null, slice: null }))).toBeNull();
  });

  it('derives queue counts and the upcoming slice list in file order', () => {
    expect(planCounts(null)).toBeNull();
    const counts = planCounts(plan());
    expect(counts).not.toBeNull();
    expect(counts!.total).toBe(3);
    expect(counts!.completed).toBe(1);
    expect(counts!.remaining).toBe(2);
    expect(counts!.upcoming.map((slice) => slice.line)).toEqual([7, 10]);
    // An empty plan has zero counts and no upcoming slices.
    expect(
      planCounts(plan({ slices: [], next: null, completed_count: 0, total_count: 0 })),
    ).toEqual({
      total: 0,
      completed: 0,
      remaining: 0,
      upcoming: [],
    });
  });

  it('offers Run /next only when the workspace has a PLAN.md', () => {
    expect(visibleCodeModes(true)).toEqual(['build', 'plan', 'next', 'ask', 'force']);
    expect(visibleCodeModes(false)).toEqual(['build', 'plan', 'ask', 'force']);
  });

  it('hides the /next slash command without a PLAN.md', () => {
    expect(filterSlashCommands('').map((entry) => entry.command)).toContain('/next');
    expect(filterSlashCommands('', false).map((entry) => entry.command)).not.toContain('/next');
    expect(filterSlashCommands('ne', false)).toEqual([]);
    // The other commands are untouched.
    expect(filterSlashCommands('co', false).map((entry) => entry.command)).toEqual(['/compact']);
  });
});

describe('Run /next composer + queue wiring (P4.4)', () => {
  const composer = source('components/composer/FloatingComposer.tsx');
  const workspace = source('components/canvas/AgentWorkspace.tsx');
  const filesPanel = source('components/inspector/FilesPanel.tsx');

  it('shows Run /next in the composer only when hasPlanMd', () => {
    expect(composer).toContain('hasPlanMd?: boolean;');
    expect(composer).toContain('hasPlanMd = true,');
    expect(composer).toContain('visibleCodeModes(hasPlanMd).map((option) => (');
    expect(composer).not.toContain('CODE_SESSION_MODES.map(');
    expect(composer).toContain('filterSlashCommands(slash.query, hasPlanMd)');
    expect(composer).toContain("const nextMode = !chatMode && mode === 'next' && hasPlanMd;");
    expect(composer).toContain('(value.trim().length > 0 || canSendAttachments || nextMode)');
    expect(composer).toContain('SESSION_MODE_LABELS[option]');
  });

  it('runs the slice prompt on submit and checks the box after a successful turn', () => {
    expect(workspace).toContain("import { nextRunPrompt, shouldRunNext } from '@/lib/next-slice';");
    expect(workspace).toContain(
      'const hasPlanMd = plan ? plan.has_plan_md : Boolean(activeWorkspace?.has_plan_md);',
    );
    expect(workspace).toContain("if (mode === 'next' && !hasPlanMd) setMode('build');");
    expect(workspace).toContain('const wantsNext = shouldRunNext(mode, text, isChatMode);');
    expect(workspace).toContain('const result = await api.automations.next(activeWorkspace.id);');
    expect(workspace).toContain('const prompt = nextRunPrompt(result);');
    expect(workspace).toContain('pendingNextRef.current = {');
    expect(workspace).toContain("sendPrompt(prompt, [{ type: 'text', text: prompt }]);");
    expect(workspace).toContain('...(isChatMode ? [] : [refreshDiff(), refreshPlan()]),');
    expect(workspace).toContain('api.automations.complete(');
    expect(workspace).toContain('detail.runs[0]?.id ?? null');
    expect(workspace).toContain('toast.success(`Checked off: ${pending.title}`)');
    expect(workspace).toContain("if (status === 'ready') {");
    expect(workspace).toContain('hasPlanMd={hasPlanMd}');
    // No slice → nothing is sent; every failure path clears the pending marker.
    expect(workspace).toContain('if (!result.has_plan_md) {');
    expect(workspace).toContain('if (!result.slice) {');
    expect(workspace).toContain('pendingNextRef.current = null;');
  });

  it('renders the PLAN.md queue card from the new plan shape', () => {
    expect(filesPanel).toContain("import { planCounts } from '@/lib/next-slice';");
    expect(filesPanel).toContain('const counts = planCounts(plan);');
    expect(filesPanel).toContain('PLAN.md · /next queue');
    expect(filesPanel).toContain('plan.next === null || !counts');
    expect(filesPanel).toContain("plan.next.phase ?? 'Unphased'");
    expect(filesPanel).toContain('plan.next.title');
    expect(filesPanel).toContain('plan.next.verify_command');
    expect(filesPanel).toContain('aria-label="PLAN.md queue"');
    expect(filesPanel).toContain("index === 0 ? '▸' : '·'");
    expect(filesPanel).toContain("aria-current={index === 0 ? 'step' : undefined}");
    expect(filesPanel).toContain('L{slice.line}');
    expect(filesPanel).toContain('more task(s) in the queue');
    expect(filesPanel).toContain('Run next task');
    expect(filesPanel).toContain('if (!plan?.next) return;');
    expect(filesPanel).not.toContain('next_slice');
    // The simplified rail no longer renders the PLAN.md queue card; it lives in FilesPanel.
    expect(source('components/layout/RailPanel.tsx')).not.toContain('planCounts');
    expect(source('components/command/CommandPalette.tsx')).toContain(
      'hasNextSlice: Boolean(plan?.next)',
    );
  });
});
