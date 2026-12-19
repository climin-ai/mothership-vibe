import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const repoRoot = path.resolve(srcRoot, '../../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('G9 dual-mode state and shell contracts', () => {
  it('persists appMode and closes incompatible drawers when switching modes', () => {
    const store = source('store/workspace-store.tsx');
    expect(store).toContain("export type AppMode = 'code' | 'chat';");
    expect(store).toContain("'context' | 'files' | 'document' | null");
    expect(store).toContain("'mothership.appMode'");
    expect(store).toContain("if (mode === 'chat' && current === 'files') return null;");
    expect(store).toContain("if (mode === 'code' && current === 'document') return null;");
  });

  it('derives code/chat sessions, creates repo-free chats and syncs selection with appMode', () => {
    const store = source('store/session-store.tsx');
    expect(store).toContain('codeSessions: SessionDto[]');
    expect(store).toContain('chatSessions: SessionDto[]');
    expect(store).toContain('createChatSession');
    expect(store).toContain("kind: 'chat'");
    expect(store).toContain('setAppMode(created.kind)');
    expect(store).toContain("if (target?.kind === 'chat')");
    expect(store).toContain("if (target?.kind === 'code')");
    expect(store).toContain("if (appMode === 'chat') return;");
  });

  it('adds the Code Mode / Chat Mode switcher below Automations and a flat chat list', () => {
    const sidebar = source('components/layout/LeftSidebar.tsx');
    expect(sidebar).toContain('Code Mode');
    expect(sidebar).toContain('Chat Mode');
    expect(sidebar).toContain("aria-pressed={appMode === 'code'}");
    expect(sidebar).toContain("aria-pressed={appMode === 'chat'}");
    expect(sidebar).toContain('New chat');
    expect(sidebar).toContain('Chat Sessions');
    expect(sidebar).toContain('No chat sessions yet.');
    expect(sidebar).toContain('No chats match that search.');
    expect(sidebar).toContain('createChatSession');
    expect(sidebar).toContain('Automations');
    expect(sidebar).toContain('/next');
    expect(sidebar).toContain('Projects');
  });

  it('renders the unlocked Chat Mode landing and Document Canvas alongside the drawers', () => {
    const page = source('pages/WorkspacePage.tsx');
    expect(page).toContain("appMode === 'chat'");
    expect(page).toContain("activeSession?.kind === 'chat'");
    expect(page).toContain('ChatModeWelcome');
    expect(page).toContain('DocumentDrawer');
    expect(page).toContain("open={drawer === 'document'}");
    expect(page).toContain('useDocumentDraft');

    const welcome = source('components/canvas/ChatModeWelcome.tsx');
    expect(welcome).toContain('Start New Chat');
    expect(welcome).toContain('Open Document Canvas');
    expect(welcome).toContain('Draft a PLAN.md');
    expect(welcome).toContain('Draft an AGENTS.md');
    expect(welcome).toContain('Compare reasoning');
    expect(welcome).toContain('createChatSession');
  });

  it('adds Export .md and Document Canvas controls to the sub-header', () => {
    const subheader = source('components/layout/WorkspaceSubHeader.tsx');
    expect(subheader).toContain('aria-label="Export chat as Markdown"');
    expect(subheader).toContain('Export .md');
    expect(subheader).toContain('downloadMarkdownFile');
    expect(subheader).toContain('formatSessionMarkdown');
    expect(subheader).toContain('aria-label="Toggle document canvas"');
    expect(subheader).toContain('aria-label="Toggle server files drawer"');
    expect(subheader).toContain('<ContextRing');
  });
});

describe('G9 Document Canvas and Send to Document contracts', () => {
  it('builds the docked Document Canvas with presets, preview/edit, copy/export/clear', () => {
    const drawer = source('components/drawers/DocumentDrawer.tsx');
    expect(drawer).toContain('DOCUMENT_PRESETS');
    expect(drawer).toContain('Document Canvas');
    expect(drawer).toContain('Preview');
    expect(drawer).toContain('Edit');
    expect(drawer).toContain('MarkdownText');
    expect(drawer).toContain(
      'Click Send to Document on any reply or code block, or switch to Edit to write',
    );
    expect(drawer).toContain('Copied ✓');
    expect(drawer).toContain('Export .md');
    expect(drawer).toContain('Clear');
    expect(drawer).toContain('sanitizeMarkdownFilename');

    const shell = source('components/drawers/SlideOverDrawer.tsx');
    expect(shell).toContain("'files' | 'context' | 'document'");
    expect(shell).toContain('lg:w-[440px]');
  });

  it('wires Send to Document from assistant text and Markdown code blocks', () => {
    const markdown = source('components/canvas/MarkdownText.tsx');
    expect(markdown).toContain('onSendToDocument');
    expect(markdown).toContain('Send to Document');

    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain('chatMode');
    expect(feed).toContain('onSendToDocument');
    expect(feed).toContain('Start a chat without a repository');
    expect(feed).toContain('Draft a PLAN.md');
    expect(feed).toContain('Send to Document');
  });
});

describe('G9 Chat Mode composer and workspace contracts', () => {
  it('hides coding controls and repo triggers in Chat Mode while keeping attachments/provider/send', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('chatMode = false');
    expect(composer).toContain(
      "placeholder={chatMode ? 'Message the model…' : 'Prompt the agent'}",
    );
    expect(composer).toContain('commands · attach files or images');
    expect(composer).toContain('{!chatMode ? (');
    expect(composer).toContain('CODE_SESSION_MODES');
    expect(composer).toContain("command.command === '/compact' || command.command === '/clear'");
    expect(composer).toContain('Attach files');
    expect(composer).toContain('onOpenProviderModal');
  });

  it('keeps Chat Mode toolless, diff-free and still wired to telemetry and attachments', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain("activeSession?.kind === 'chat'");
    expect(workspace).toContain('chatMode={isChatMode}');
    expect(workspace).toContain('onSendToDocument={isChatMode ? onSendToDocument : undefined}');
    expect(workspace).toContain('!isChatMode ? (');
    expect(workspace).toContain('...(isChatMode ? [] : [refreshDiff()])');
    expect(workspace).toContain('refreshTelemetry()');
    expect(workspace).toContain('workspaceId={activeWorkspace?.id ?? null}');
    expect(workspace).toContain('setActiveMessages');
  });

  it('updates API types for nullable chat workspaces and session kinds', () => {
    const api = source('lib/api.ts');
    expect(api).toContain('workspace_id?: string | null');
    expect(api).toContain('kind?: SessionKind');
    expect(api).toContain('ChatRequestBody');
    expect(api).toContain("if (query.kind) params.set('kind', query.kind)");
  });
});

describe('G9 server contracts', () => {
  it('ships migration 013 and chat-mode prompts/routes', () => {
    const migrations = fs.readFileSync(
      path.join(repoRoot, 'apps/server/src/db/migrations.ts'),
      'utf8',
    );
    expect(migrations).toContain('013_dual_mode_chat_sessions');
    expect(migrations).toContain('idx_sessions_kind_activity');
    expect(migrations).toContain('foreign_keys = OFF');
    expect(migrations).toContain('foreign_key_check');

    const prompts = fs.readFileSync(
      path.join(repoRoot, 'apps/server/src/agent/prompts.ts'),
      'utf8',
    );
    expect(prompts).toContain('buildChatSystemPrompt');
    expect(prompts).toContain('No repository or workspace tools are attached in Chat Mode');

    const chatRoute = fs.readFileSync(
      path.join(repoRoot, 'apps/server/src/routes/chat.routes.ts'),
      'utf8',
    );
    expect(chatRoute).toContain('Chat sessions cannot target a workspace');
    expect(chatRoute).toContain(
      '/next and repository coding modes require Code Mode with a cloned repository.',
    );
  });
});
