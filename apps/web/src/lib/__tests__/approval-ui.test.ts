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
  approvalToolLabel,
  describeApprovalTarget,
  readApprovalRequest,
  type ApprovalRequestData,
} from '../approval-cards';
import { groupMessageParts, isRenderableFeedPart } from '../feed-parts';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

const request: ApprovalRequestData = {
  run_id: 'run_1',
  tool_call_id: 'call_1',
  tool_name: 'run_command',
  args: { command: 'echo x > prod.env' },
  reason: 'run_command would modify an .env file — approval required',
  resource_pattern: 'echo *',
};

function approvalPart(data: unknown = request): UIMessage['parts'][number] {
  return { type: 'data-approval', data } as UIMessage['parts'][number];
}

describe('P2.7 approval part parsing', () => {
  it('reads a valid data-approval part and rejects malformed ones', () => {
    expect(readApprovalRequest(approvalPart())).toEqual(request);
    const withoutPattern: Partial<ApprovalRequestData> = { ...request };
    delete withoutPattern.resource_pattern;
    expect(
      readApprovalRequest({ type: 'data-approval', data: { ...request, resource_pattern: '' } }),
    ).toEqual(withoutPattern);
    expect(readApprovalRequest(null)).toBeNull();
    expect(readApprovalRequest({ type: 'data-attachment', data: request })).toBeNull();
    expect(readApprovalRequest({ type: 'data-approval', data: null })).toBeNull();
    expect(readApprovalRequest({ type: 'data-approval', data: { run_id: 'run_1' } })).toBeNull();
    expect(
      readApprovalRequest({ type: 'data-approval', data: { ...request, tool_call_id: '' } }),
    ).toBeNull();
    const minimal = readApprovalRequest({
      type: 'data-approval',
      data: { run_id: 'r', tool_call_id: 'c', tool_name: 'write_file', args: { path: 'a.ts' } },
    });
    expect(minimal).toEqual({
      run_id: 'r',
      tool_call_id: 'c',
      tool_name: 'write_file',
      args: { path: 'a.ts' },
      reason: '',
    });
    expect(minimal?.resource_pattern).toBeUndefined();
  });

  it('describes the target and tool verb for the card', () => {
    expect(describeApprovalTarget(request)).toBe('echo x > prod.env');
    expect(
      describeApprovalTarget({
        ...request,
        tool_name: 'web_fetch',
        args: { url: 'https://x.test/' },
      }),
    ).toBe('https://x.test/');
    expect(
      describeApprovalTarget({ ...request, tool_name: 'write_file', args: { path: 'src/a.ts' } }),
    ).toBe('src/a.ts');
    expect(describeApprovalTarget({ ...request, args: null })).toBe('');
    expect(approvalToolLabel('run_command')).toBe('Run command');
    expect(approvalToolLabel('write_file')).toBe('Edit file');
    expect(approvalToolLabel('hooks')).toBe('Run workspace hooks');
    expect(approvalToolLabel('mystery_tool')).toBe('mystery_tool');
  });

  it('builds the decision body: remember only applies to approve', () => {
    expect(approvalDecisionInput(request, 'approve', true)).toEqual({
      tool_call_id: 'call_1',
      decision: 'approve',
      remember: true,
    });
    expect(approvalDecisionInput(request, 'approve', false)).toEqual({
      tool_call_id: 'call_1',
      decision: 'approve',
    });
    expect(approvalDecisionInput(request, 'deny', true)).toEqual({
      tool_call_id: 'call_1',
      decision: 'deny',
    });
  });
});

describe('P2.7 ApprovalCard', () => {
  it('renders the approval card with Approve, Deny, Remember and the reason', () => {
    const html = renderToStaticMarkup(createElement(ApprovalCard, { approval: request }));
    expect(html).toContain('NEEDS APPROVAL');
    expect(html).toContain('Run command');
    expect(html).toContain('echo x &gt; prod.env');
    expect(html).toContain('run_command would modify an .env file');
    expect(html).toContain('Remember pattern: echo *');
    expect(html).toContain('<span>Approve</span>');
    expect(html).toContain('<span>Deny</span>');
    expect(html).toContain('Remember for session');
    expect(html).toContain('role="checkbox"');
    expect(html).toContain('aria-label="Approval needed: Run command"');
    expect(html).not.toContain('role="alert"');
  });

  it('implements the DESIGN.md §5.5 states in source', () => {
    const card = source('components/canvas/ApprovalCard.tsx');
    expect(card).toContain("import { ApiClientError, api } from '@/lib/api'");
    expect(card).toContain('api.runs.approve(approval.run_id, approvalDecisionInput(');
    expect(card).toContain(
      "type Phase = 'pending' | 'approving' | 'denying' | 'approved' | 'denied'",
    );
    expect(card).toContain('disabled={submitting}');
    expect(card).toContain('<Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />');
    expect(card).toContain('role="alert"');
    expect(card).toContain('border-warning-border bg-card shadow-highlight');
    expect(card).toContain('NEEDS APPROVAL');
    expect(card).toContain('Remember for session');
    expect(card).toContain("approved ? 'Approved' : 'Denied'");
    expect(card).toContain("setPhase('pending')"); // error returns to pending for retry
  });

  it('AgentFeed renders ApprovalCard for data-approval parts', () => {
    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain("import { ApprovalCard } from '@/components/canvas/ApprovalCard'");
    expect(feed).toContain("if (part.type === 'data-approval')");
    expect(feed).toContain('readApprovalRequest(');
    expect(feed).toContain('<ApprovalCard');

    const html = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [
          {
            id: 'a1',
            role: 'assistant',
            parts: [
              approvalPart(),
              {
                type: 'tool-run_command',
                toolCallId: 'call_1',
                state: 'output-available',
                input: { command: 'echo x > prod.env' },
                output: {
                  ok: false,
                  output: 'Approval denied by the user',
                  blocked: 'approval_required',
                },
              } as unknown as UIMessage['parts'][number],
            ],
          },
        ],
      }),
    );
    expect(html).toContain('NEEDS APPROVAL');
    expect(html).toContain('Blocked');
  });

  it('data-approval parts are renderable and never grouped with tools', () => {
    expect(isRenderableFeedPart(approvalPart())).toBe(true);
    const parts = [
      approvalPart(),
      { type: 'tool-read_file', state: 'output-available', input: {}, output: { ok: true } },
      { type: 'tool-read_file', state: 'output-available', input: {}, output: { ok: true } },
    ] as UIMessage['parts'];
    const entries = groupMessageParts(parts);
    expect(entries[0]?.kind).toBe('part');
    expect(entries[1]?.kind).toBe('tool-group');
  });
});

describe('P2.7 PermissionSelector + Settings wiring', () => {
  it('keeps the composer permission pill wired to the session permission mode', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain(
      "import { PermissionSelector } from '@/components/composer/PermissionSelector'",
    );
    expect(composer).toContain('<PermissionSelector');
    expect(composer).toContain('value={permissionMode}');
    const selector = source('components/composer/PermissionSelector.tsx');
    expect(selector).toContain('PERMISSION_MODES.map');
    expect(selector).toContain('aria-label={`File access: ${PERMISSION_MODE_LABELS[value]}`}');
  });

  it('Settings → Shell & Sandbox loads and persists shell_enabled, timeout and sandbox_mode', () => {
    const settingsDir = path.join(srcRoot, 'components/settings');
    const settings = [
      ...fs
        .readdirSync(settingsDir)
        .filter((name) => name.endsWith('.tsx'))
        .map((name) => source(`components/settings/${name}`)),
      source('components/motion/switch.tsx'),
    ].join('\n');
    expect(settings).toContain('api.settings.get()');
    expect(settings).toContain('api.settings.update(patch)');
    expect(settings).toContain('shell_enabled: !appSettings.shell_enabled');
    expect(settings).toContain('shell_timeout_seconds: parsed');
    expect(settings).toContain("onApplyPatch({ sandbox_mode: mode }, 'mode')");
    expect(settings).toContain('role="switch"');
    expect(settings).toContain('ariaLabel="Allow shell commands"');
    expect(settings).toContain('Shell timeout (seconds)');
    expect(settings).toContain("(['auto', 'off', 'bwrap'] as const)");
    expect(settings).toContain('Engaged layers:');
    expect(settings).toContain('system?.shell?.layers');
    expect(settings).toContain('system?.shell?.available');
    expect(settings).toContain('void refreshSystem()');
  });

  it('workspace store exposes refreshSystem for live /system refresh', () => {
    const store = source('store/workspace-store.tsx');
    expect(store).toContain('refreshSystem: () => Promise<void>');
    expect(store).toContain('const refreshSystem = useCallback');
    expect(store).toContain('refreshSystem,\n      selectWorkspace,');
  });

  it('api client exposes settings, approvals and grants endpoints', () => {
    const api = source('lib/api.ts');
    expect(api).toContain("get: () => get<AppSettings>('/settings')");
    expect(api).toContain(
      "update: (input: SettingsPatch) => patch<AppSettings>('/settings', input)",
    );
    expect(api).toContain('/runs/${encodeURIComponent(runId)}/approvals');
    expect(api).toContain('/sessions/${encodeURIComponent(id)}/grants');
  });
});
