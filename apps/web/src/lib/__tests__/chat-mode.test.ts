import fs from 'node:fs';
import path from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import type { UIMessage } from 'ai';
import { describe, expect, it } from 'vitest';
import { AgentFeed } from '@/components/canvas/AgentFeed';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('P3.4 Chat Mode — welcome surface', () => {
  const welcome = source('components/canvas/ChatModeWelcome.tsx');

  it('offers Start new chat, quick starts and the document canvas without a folder', () => {
    expect(welcome).toContain('What can I help with?');
    expect(welcome).toContain('Chat with your AI model — no folder needed.');
    expect(welcome).toContain("'Start new chat'");
    expect(welcome).toContain('Open document');
    expect(welcome).toContain("openInspector('document')");
    for (const label of ['Draft a PLAN.md', 'Draft an AGENTS.md', 'Compare reasoning']) {
      expect(welcome).toContain(label);
    }
    expect(welcome).toContain('createChatSession(prompt)');
    expect(welcome).toContain('onClick={() => void startChat()}');
    expect(welcome).toContain('disabled={creating || !selectedProvider}');
    expect(welcome).toContain(
      'Add an AI provider in Settings or Setup Provider before starting a chat.',
    );
  });

  it('is shown in Chat Mode until a chat session is active', () => {
    const page = source('pages/WorkspacePage.tsx');
    expect(page).toContain("import { ChatModeWelcome } from '@/components/canvas/ChatModeWelcome'");
    expect(page).toContain("appMode === 'chat'");
    expect(page).toContain('<ChatModeWelcome />');
  });
});

describe('P3.4 Chat Mode — composer contract', () => {
  const composer = source('components/composer/FloatingComposer.tsx');

  it('hides the mode dropdown and the permission selector in chatMode', () => {
    // Mode dropdown is guarded by !chatMode (VB-0: also !vibeMode — the vibe
    // flow picks the mode itself and shows a static chip instead).
    expect(composer).toContain('{!chatMode && !vibeMode ? (');
    expect(composer).toContain('aria-label={`Mode: ${SESSION_MODE_LABELS[mode]}`}');
    // Permission selector is only rendered outside Chat (and Vibe) Mode.
    const permissionIndex = composer.indexOf('<PermissionSelector');
    expect(permissionIndex).toBeGreaterThan(0);
    const guardIndex = composer.lastIndexOf('{!chatMode && !vibeMode ? (', permissionIndex);
    expect(guardIndex).toBeGreaterThan(permissionIndex - 400);
    expect(composer.slice(guardIndex, permissionIndex)).not.toContain(') : null}');
  });

  it('uses chat copy and the chat slash contract (no @ file mentions, no shell)', () => {
    // Chat copy is the chatMode branch of the placeholder; Code mode keeps
    // 'Ask anything, @ to mention files, / for commands' (and `Run /next` mode
    // explains itself).
    expect(composer).toContain("'Ask anything…'");
    expect(composer).toContain("'Ask anything, @ to mention files, / for commands'");
    expect(composer).toContain("chatMode\n              ? 'Ask anything…'");
    expect(composer).toContain("'Describe what you want the team to do…'");
    expect(composer).toContain("'Run the next task from PLAN.md'");
    expect(composer).toContain(
      'chatMode ? null : findFileMention(value, caret, completedMentions)',
    );
    expect(composer).toContain("command.command === '/compact' || command.command === '/clear'");
    expect(composer).toContain('const disabledMessage =');
    expect(composer).toContain('chatMode || forceMode ? null :');
    expect(composer).toContain('aria-label="Send prompt"');
    expect(composer).toContain('aria-label="Stop the run"');
    expect(composer).toContain('aria-label="Attach files"');
    expect(composer).toContain('onKeyDown={handleKeyDown}');
  });
});

describe('P3.4 Chat Mode — session + request contract', () => {
  it('createChatSession creates a chat session with no workspace and enters chat mode', () => {
    const store = source('store/session-store.tsx');
    const start = store.indexOf('const createChatSession = useCallback(');
    expect(start).toBeGreaterThan(0);
    const body = store.slice(start, start + 1400);
    expect(body).toContain("kind: 'chat'");
    expect(body).not.toContain('workspace_id');
    expect(body).toContain("setAppMode('chat')");
    expect(body).toContain('setActiveSessionId(created.id)');
    expect(body).toContain(
      'setQueuedPromptState({ prompt: initialPrompt, sessionId: created.id })',
    );
  });

  it('AgentWorkspace sends mode chat + read_only and no workspace_id; hides code-only surfaces', () => {
    const ws = source('components/canvas/AgentWorkspace.tsx');
    expect(ws).toContain("const isChatMode = activeSession?.kind === 'chat'");
    expect(ws).toContain("isChatMode ? 'chat' : (activeSession?.mode ?? 'build')");
    expect(ws).toContain("? 'read_only'");
    expect(ws).toContain("workspace_id: isChatMode ? undefined : (activeWorkspace?.id ?? '')");
    expect(ws).toContain("mode: isChatMode ? 'chat' : mode");
    expect(ws).toContain(
      "permission_mode: isChatMode ? 'read_only' : confirmedPermissionRef.current",
    );
    // No diff refresh, no Changed files card, no turn snapshot cards in chat.
    expect(ws).toContain('...(isChatMode ? [] : [refreshDiff(), refreshPlan()])');
    expect(ws).toContain('{!isChatMode ? (');
    expect(ws).toContain('chatMode={isChatMode}');
    expect(ws).toContain('onSendToDocument={isChatMode ? onSendToDocument : undefined}');
    expect(ws).toContain('workspaceId={isChatMode ? null : (activeWorkspace?.id ?? null)}');
    expect(ws).toContain('void (isChatMode ? createChatSession() : createSession())');
  });
});

describe('P3.4 Chat Mode — feed', () => {
  it('renders the chat empty state with chat quick starts', () => {
    const html = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages: [] as UIMessage[],
        chatMode: true,
        onQuickStart: () => {},
      }),
    );
    expect(html).toContain('What can I help with?');
    expect(html).toContain('Ask anything — no folder needed.');
    expect(html).toContain('Draft a PLAN.md');
    expect(html).toContain('Draft an AGENTS.md');
    expect(html).toContain('Compare reasoning');
    expect(html).not.toContain('Run the tests');
    expect(html).not.toContain('Review the diff');
  });

  it('never renders a turn diff card or revert button in chatMode', () => {
    const messages = [
      { id: 'u1', role: 'user', parts: [{ type: 'text', text: 'Hello' }] },
      {
        id: 'm1',
        role: 'assistant',
        parts: [{ type: 'text', text: 'Hi there.' }],
        metadata: { run_id: 'run_1' },
      },
    ] as UIMessage[];
    const html = renderToStaticMarkup(
      createElement(AgentFeed, {
        messages,
        chatMode: true,
        workspaceId: 'ws_1',
        turnSnapshots: { run_1: { runId: 'run_1', turnSnapshotId: 'ts_1', revertedAt: null } },
      }),
    );
    expect(html).toContain('Hi there.');
    expect(html).not.toContain('Changes in this turn');
    expect(html).not.toContain('>Revert</button>');
  });
});
