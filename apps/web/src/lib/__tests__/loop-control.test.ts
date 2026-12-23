import fs from 'node:fs';
import path from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import type { UIMessage } from 'ai';
import { describe, expect, it } from 'vitest';
import { AgentFeed } from '@/components/canvas/AgentFeed';
import { ApprovalCard } from '@/components/canvas/ApprovalCard';
import {
  approvalDecisionInput,
  doomLoopDecisionInput,
  readApprovalRequest,
  type ApprovalRequestData,
} from '../approval-cards';
import {
  buildContinuePrompt,
  formatBudgetNotice,
  formatBudgetUsage,
  readBudgetEvent,
  readContinueEvent,
  type BudgetNoticeData,
} from '../loop-control';

const webRoot = path.resolve(import.meta.dirname, '../..');
const repoRoot = path.resolve(webRoot, '../../..');
const source = (relative: string) => fs.readFileSync(path.join(webRoot, relative), 'utf8');
const repoSource = (relative: string) => fs.readFileSync(path.join(repoRoot, relative), 'utf8');

function budget(overrides: Partial<BudgetNoticeData> = {}): BudgetNoticeData {
  return {
    event: 'warning',
    tokensUsed: 800,
    tokenBudget: 1000,
    costUsd: null,
    message: '',
    checkpointId: null,
    ...overrides,
  };
}

function feedMessage(parts: unknown[]): UIMessage {
  return { id: 'a1', role: 'assistant', parts } as UIMessage;
}

describe('VB-8 budget and Continue parsers', () => {
  it('parses warning and stopped budget chunks', () => {
    const warning = readBudgetEvent({
      type: 'data-budget',
      data: {
        event: 'warning',
        tokens_used: 800,
        token_budget: 1000,
        cost_usd: null,
        message: 'You have used 800 of 1000 tokens.',
      },
    });
    expect(warning).toMatchObject({
      event: 'warning',
      tokensUsed: 800,
      tokenBudget: 1000,
      costUsd: null,
      message: 'You have used 800 of 1000 tokens.',
    });
    expect(
      readBudgetEvent({
        type: 'data-budget',
        data: {
          event: 'stopped',
          tokens_used: 1100,
          token_budget: 1000,
          cost_usd: 0.42,
          message: 'Stopped.',
          checkpoint_id: 'ts_1',
        },
      }),
    ).toEqual({
      event: 'stopped',
      tokensUsed: 1100,
      tokenBudget: 1000,
      costUsd: 0.42,
      message: 'Stopped.',
      checkpointId: 'ts_1',
    });
    expect(readBudgetEvent({ type: 'data-budget', data: { event: 'warning' } })).toBeNull();
    expect(readBudgetEvent({ type: 'data-compact', data: {} })).toBeNull();
  });

  it('shows cost only when pricing is known, otherwise tokens', () => {
    expect(formatBudgetUsage(budget())).toBe('800 / 1,000 tokens');
    expect(formatBudgetUsage(budget({ costUsd: 0.42 }))).toBe('$0.42 · 800 / 1,000 tokens');
    expect(formatBudgetNotice(budget({ event: 'warning' }))).toContain('80%');
    expect(formatBudgetNotice(budget({ event: 'stopped' }))).toContain('token budget');
    expect(formatBudgetNotice(budget({ message: 'Plain stop.' }))).toBe('Plain stop.');
  });

  it('parses the step-limit Continue chunk and builds its prompt', () => {
    expect(
      readContinueEvent({
        type: 'data-continue',
        data: {
          reason: 'max_steps',
          steps: 20,
          message: 'Stopped after 20 steps.',
          checkpoint_id: 'ts_2',
        },
      }),
    ).toEqual({
      reason: 'max_steps',
      steps: 20,
      message: 'Stopped after 20 steps.',
      checkpointId: 'ts_2',
    });
    expect(readContinueEvent({ type: 'data-continue', data: { reason: 'budget', steps: 2 } })).toBeNull();
    expect(buildContinuePrompt()).toContain('Continue from where you stopped');
    expect(buildContinuePrompt()).toContain('without repeating completed steps');
  });
});

describe('VB-8 feed notices', () => {
  it('renders a warning or stop notice with tokens (and cost only when known)', () => {
    const warningHtml = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [
          feedMessage([
            {
              type: 'data-budget',
              data: {
                event: 'warning',
                tokens_used: 800,
                token_budget: 1000,
                cost_usd: null,
                message: 'You have used 800 of 1000 tokens.',
              },
            },
          ]),
        ],
      }),
    );
    expect(warningHtml).toContain('data-budget-notice="warning"');
    expect(warningHtml).toContain('You have used 800 of 1000 tokens.');
    expect(warningHtml).toContain('800 / 1,000 tokens');
    expect(warningHtml).not.toContain('$');

    const pricedHtml = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [
          feedMessage([
            {
              type: 'data-budget',
              data: {
                event: 'stopped',
                tokens_used: 1000,
                token_budget: 1000,
                cost_usd: 0.42,
                message: 'Session budget reached.',
                checkpoint_id: 'ts_1',
              },
            },
          ]),
        ],
      }),
    );
    expect(pricedHtml).toContain('data-budget-notice="stopped"');
    expect(pricedHtml).toContain('Session budget reached.');
    expect(pricedHtml).toContain('$0.42 · 1,000 / 1,000 tokens');
    expect(pricedHtml).toContain('Restore this point from Timeline');
  });

  it('renders Continue only on the latest message and keeps the notice on reload', () => {
    const continuePart = {
      type: 'data-continue',
      data: {
        reason: 'max_steps',
        steps: 20,
        message: 'Stopped after 20 steps — that is the per-run limit.',
        checkpoint_id: 'ts_2',
      },
    };
    const latestHtml = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [feedMessage([continuePart])],
        onContinue: () => {},
      }),
    );
    expect(latestHtml).toContain('data-continue-notice');
    expect(latestHtml).toContain('Stopped after 20 steps');
    expect(latestHtml).toContain('data-continue-button');
    expect(latestHtml).toContain('<span>Continue</span>');

    const olderHtml = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [feedMessage([continuePart]), feedMessage([{ type: 'text', text: 'Later reply.' }])],
        onContinue: () => {},
      }),
    );
    expect(olderHtml).toContain('data-continue-notice');
    expect(olderHtml).not.toContain('data-continue-button');
  });

  it('wires Continue and streaming notices through AgentWorkspace and feed parts', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain('buildContinuePrompt');
    expect(workspace).toContain('onContinue={() => submit(buildContinuePrompt())}');
    const feed = source('components/canvas/AgentFeed.tsx');
    for (const snippet of [
      "part.type === 'data-budget'",
      "part.type === 'data-continue'",
      'BudgetNotice',
      'ContinueNotice',
      'formatBudgetUsage',
      'onContinue?: () => void',
    ]) {
      expect(feed).toContain(snippet);
    }
    const parts = source('lib/feed-parts.ts');
    expect(parts).toContain("type === 'data-budget'");
    expect(parts).toContain("type === 'data-continue'");
  });
});

describe('VB-8 doom-loop card', () => {
  const request: ApprovalRequestData = {
    run_id: 'run_1',
    tool_call_id: 'call_1',
    tool_name: 'read_file',
    args: { path: 'missing.txt' },
    reason: 'This exact call has already failed 3 times — continue?',
    kind: 'doom_loop',
    message: 'The agent seems stuck. Try a different approach?',
    attempts: 3,
    options: ['try_another', 'hint', 'stop'],
  };

  it('parses the doom-loop fields and builds the three guidance bodies', () => {
    const parsed = readApprovalRequest({ type: 'data-approval', data: request });
    expect(parsed).toMatchObject({
      kind: 'doom_loop',
      message: 'The agent seems stuck. Try a different approach?',
      attempts: 3,
      options: ['try_another', 'hint', 'stop'],
    });
    expect(doomLoopDecisionInput(request, 'try_another')).toEqual({
      tool_call_id: 'call_1',
      decision: 'deny',
      guidance: 'try_another',
    });
    expect(doomLoopDecisionInput(request, 'hint', '  try a.txt  ')).toEqual({
      tool_call_id: 'call_1',
      decision: 'deny',
      guidance: 'hint',
      hint: 'try a.txt',
    });
    expect(doomLoopDecisionInput(request, 'hint', '   ')).toEqual({
      tool_call_id: 'call_1',
      decision: 'deny',
      guidance: 'hint',
    });
    expect(doomLoopDecisionInput(request, 'stop')).toEqual({
      tool_call_id: 'call_1',
      decision: 'deny',
      guidance: 'stop',
    });
    // Normal approvals still use the strict approve/deny body.
    expect(approvalDecisionInput(request, 'deny', false)).toEqual({
      tool_call_id: 'call_1',
      decision: 'deny',
    });
  });

  it('renders the plain message with try another approach, give a hint and stop', () => {
    const html = renderToStaticMarkup(createElement(ApprovalCard, { approval: request }));
    expect(html).toContain('data-doom-loop-card');
    expect(html).toContain('Agent seems stuck');
    expect(html).toContain('The agent seems stuck. Try a different approach?');
    expect(html).toContain('failed 3 times');
    expect(html).toContain('Try another approach');
    expect(html).toContain('Give a hint');
    expect(html).toContain('Stop');
    expect(html).not.toContain('Remember for session');
    const card = source('components/canvas/ApprovalCard.tsx');
    expect(card).toContain('decideDoom');
    expect(card).toContain('data-doom-try-another');
    expect(card).toContain('data-doom-give-hint');
    expect(card).toContain('data-doom-send-hint');
    expect(card).toContain('data-doom-stop');
    expect(card).toContain('Hint for the agent');
    expect(card).toContain('data-doom-loop-resolved');
  });
});

describe('VB-8 server and settings contracts', () => {
  it('enforces the session budget, checkpoints stops, and offers Continue with context', () => {
    const orchestrator = repoSource('apps/server-go/internal/agent/orchestrator.go');
    for (const snippet of [
      'FinishReasonBudgetExceeded',
      'BudgetWarningRatio = 0.8',
      'TokenBudget int',
      'BudgetUsed  int',
      'checkBudget',
      'FinishReasonMaxSteps',
      'FinishReasonStopped',
      'StopRun bool',
    ]) {
      expect(orchestrator).toContain(snippet);
    }
    const chat = repoSource('apps/server-go/internal/httpapi/chat.routes.go');
    for (const snippet of [
      'sessionTokenBudget',
      'TokenBudget:      sessionTokenBudget',
      'BudgetUsed:       session.TotalTokens',
      'emitter.DataBudget',
      'emitter.DataContinue',
      'Stopped at token budget',
      'Stopped after %d steps',
      'SaveCheckpoint(ctx, session.ID, label, "auto")',
      'insertNotice("data-continue", continueNotice)',
      'insertNotice("data-budget", budgetNotice)',
      'policy.DoomLoopPlainMessage',
      'policy.DoomLoopTryAnother',
      'policy.DoomLoopHint',
      'policy.DoomLoopStop',
      'setApprovalGuidance',
      'result.StopRun = true',
    ]) {
      expect(chat).toContain(snippet);
    }
    const stream = repoSource('apps/server-go/internal/agent/stream.go');
    expect(stream).toContain('func (e *Emitter) DataBudget');
    expect(stream).toContain('func (e *Emitter) DataContinue');
    const rules = repoSource('apps/server-go/internal/policy/ruleset.go');
    expect(rules).toContain('DoomLoopPlainMessage');
    expect(rules).toContain('ValidDoomLoopGuidance');
  });

  it('exposes session_token_budget in settings and the Commands UI', () => {
    const settings = repoSource('apps/server-go/internal/services/settings.go');
    expect(settings).toContain('SessionTokenBudget');
    expect(settings).toContain('"session_token_budget"');
    const api = source('lib/api.ts');
    expect(api).toContain('session_token_budget: number');
    const commands = source('components/settings/CommandsSection.tsx');
    expect(commands).toContain('Session token budget');
    expect(commands).toContain('data-session-budget-option');
    expect(commands).toContain("'budget'");
    const dialog = source('components/settings/SettingsDialog.tsx');
    expect(dialog).toContain("'budget'");
  });
});
