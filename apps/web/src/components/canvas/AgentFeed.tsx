import { useState, type ReactNode } from 'react';
import {
  AlertTriangle,
  Check,
  Copy,
  Edit,
  FileText,
  GitBranch,
  Globe,
  Layers,
  Play,
  Search,
  Terminal,
  ThumbsDown,
  ThumbsUp,
} from '@neaticons/react';
import type { UIMessage } from 'ai';
import type { AttachmentMetadata, PlanDto, PlanStepDto } from '@mothership/shared';
import { AttachmentCard } from '@/components/canvas/AttachmentCard';
import { ApprovalCard } from '@/components/canvas/ApprovalCard';
import { TurnDiffCard } from '@/components/canvas/TurnDiffCard';
import { indexAttachments, readAttachmentReference } from '@/lib/attachment-cards';
import { readApprovalRequest } from '@/lib/approval-cards';
import { readQuestionEvent } from '@/lib/question-cards';
import { QuestionSummary } from '@/components/composer/QuestionCard';
import {
  formatCompactNotice,
  readCitationPart,
  readCompactEvent,
  type CompactEvent,
} from '@/lib/compact-events';
import { CitationList, type CitationItem } from '@/components/agents/citations';
import { runIdOfMessage, type TurnSnapshotInfo } from '@/lib/diff-review';
import { stripVibeControlBlocks } from '@/lib/vibe-blocks';
import type { RevertTurnResult } from '@/lib/api';
import { MarkdownText } from '@/components/canvas/MarkdownText';
import { groupMessageParts, summarizeToolGroup, visibleFeedMessages } from '@/lib/feed-parts';
import { deriveAgentActivity } from '@/lib/agent-activity';
import { CANVAS_MAX_WIDTH, usePreferences } from '@/lib/preferences';
import { AgentActivityIndicator } from '@/components/canvas/AgentActivityIndicator';
import { AgentActivity, type AgentActivityItem } from '@/components/agents/agent-activity';
import { ReasoningText } from '@/components/agents/loading-states/reasoning-text';
import { SummaryCard } from '@/components/canvas/SummaryCard';
import { BriefCard } from '@/components/canvas/BriefCard';
import { FallbackNotice } from '@/components/canvas/FallbackNotice';
import { ChangeSummaryCard } from '@/components/canvas/ChangeSummaryCard';
import { ReportCard } from '@/components/canvas/ReportCard';
import {
  readBriefEvent,
  readChangeSummary,
  readFallbackEvent,
  readReviewEvent,
} from '@/lib/role-events';
import {
  formatBudgetNotice,
  formatBudgetUsage,
  readBudgetEvent,
  readContinueEvent,
  type BudgetNoticeData,
  type ContinueNoticeData,
} from '@/lib/loop-control';
import { PlanCard } from '@/components/canvas/PlanCard';
import { Message, MessageGroup } from '@/components/agents/message';
import { MessageBubble, MessageBubbleContent } from '@/components/agents/message-bubble';
import {
  ToolResult,
  ToolResultOutput,
  type ToolResultStatus,
} from '@/components/agents/tool-result';
import type { AgentCodeLanguage } from '@/components/agents/agent-code';
import { languageForPath } from '@/lib/code-language';
import { useCopy } from '@/lib/hooks/use-copy';
import { setMessageFeedback, useMessageFeedback } from '@/lib/message-feedback';
import { cn, formatRelativeTime } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { VibeGlyph } from '@/components/brand/VibeGlyph';

/**
 * Zone 3 — the agent execution canvas (DESIGN.md §6.2), built on the beUI
 * agent components: a `MessageGroup` of `Message` rows with a soft user
 * bubble and a ghost assistant column, beUI `AgentActivity` for grouped
 * read-only tool runs and beUI `ToolResult` cards for standalone tool calls.
 * The log semantics (`role="log"`, `aria-live`) live on the MessageScroller
 * viewport that wraps this feed.
 */
interface AgentFeedProps {
  messages: UIMessage[];
  /** G8: live `useChat()` status for the animated activity indicator. */
  status?: string;
  /** Shown when the session has no turns yet. */
  onQuickStart?: (prompt: string) => void;
  disabled?: boolean;
  /** F6: the active session's live attachments, for the persistent cards. */
  attachments?: AttachmentMetadata[];
  /** Whether shell execution is usable in the active deployment/session. */
  shellAvailable?: boolean;
  /** Effective shell label for honest unavailable copy. */
  shellLabel?: string;
  /** G9: repo-free Chat Mode presentation and quick starts. */
  chatMode?: boolean;
  /** G9: send assistant text or a Markdown code block to the Document Canvas. */
  onSendToDocument?: (markdown: string) => void;
  /** P2.10: turn snapshot info per run id (from GET /sessions/{id}/runs). */
  turnSnapshots?: Record<string, TurnSnapshotInfo>;
  /** P2.10: workspace for the turn diff card + revert (absent in Chat Mode). */
  workspaceId?: string | null;
  /** P2.10: called after a turn is reverted so runs/diff state can refresh. */
  onTurnReverted?: (result: RevertTurnResult) => void;
  /** Citations streamed live before the turn persists its final parts_json. */
  liveCitations?: CitationItem[];
  /** Auto-compaction marker emitted live during the current streaming turn. */
  liveAutoCompact?: CompactEvent | null;
  /** Fork the session from a message (docs/API.md §6.17). */
  onForkMessage?: (cut: { message_id?: string; message_index?: number }) => void;
  /** VB-0: Vibe shell hides raw tool cards unless Show details is on. */
  vibeMode?: boolean;
  showToolDetails?: boolean;
  /** VB-2: when set, renders this plan instead of the message's static part
   * (the workspace refreshes it after every approve/edit/progress action). */
  planOverride?: PlanDto | null;
  /** VB-2: PlanCard actions — approve | reject | edit | ask | progress. */
  onPlanAction?: (
    action: 'approve' | 'reject' | 'edit' | 'ask' | 'progress',
    planId: string,
    steps?: PlanStepDto[],
    question?: string,
    stepId?: string,
    done?: boolean,
  ) => void;
  /** VB-8: Continue after the per-run step limit (starts a fresh run with context). */
  onContinue?: () => void;
  /** VB-9: queue a read-only explanation prompt from a diff card. */
  onExplain?: (prompt: string) => void;
  /** Phase 9 MR-5: approve a paused Brief review turn and continue. */
  onApproveBrief?: () => void;
}

const QUICK_STARTS = [
  {
    label: 'Explain this repo',
    prompt: 'Explain the structure of this repository and what it does.',
  },
  { label: 'Run the tests', prompt: 'Run the project tests and report the result.' },
  {
    label: 'Review the diff',
    prompt: 'Review the current changes and summarize the risk.',
  },
];

const CHAT_QUICK_STARTS = [
  {
    label: 'Draft a PLAN.md',
    prompt: 'Draft a short PLAN.md with a checklist of clear tasks for a new project.',
  },
  {
    label: 'Draft an AGENTS.md',
    prompt: 'Draft a short AGENTS.md with project rules, limits, and how to check the work.',
  },
  {
    label: 'Compare reasoning',
    prompt: 'Compare how you would think through a tricky engineering trade-off step by step.',
  },
];

function isTextPart(part: { type: string }): part is { type: 'text'; text: string } {
  return part.type === 'text' && typeof (part as { text?: unknown }).text === 'string';
}

function isToolPart(part: { type: string }): boolean {
  return part.type.startsWith('tool-');
}

interface ToolPartView {
  name: string;
  type: string;
  state: ToolState;
  input?: unknown;
  output?: unknown;
}

export type ToolState = 'input-streaming' | 'input-available' | 'output-available' | 'output-error';

interface ToolResultShape {
  ok?: boolean;
  output?: string;
  truncated?: boolean;
  exitCode?: number;
  blocked?: string;
}

const TOOL_META: Record<string, { label: string; icon: typeof FileText }> = {
  list_files: { label: 'List files', icon: Layers },
  read_file: { label: 'Read file', icon: FileText },
  search_code: { label: 'Search code', icon: Search },
  git_diff: { label: 'Git diff', icon: GitBranch },
  write_file: { label: 'Edit file', icon: Edit },
  run_command: { label: 'Run command', icon: Terminal },
  web_fetch: { label: 'Web fetch', icon: Globe },
};

/** beUI activity verb for a tool: read / edit / run. */
const TOOL_ACTIONS: Record<string, string> = {
  read_file: 'read',
  list_files: 'read',
  search_code: 'read',
  git_diff: 'read',
  web_fetch: 'read',
  write_file: 'edit',
  run_command: 'run',
};

function isToolResult(value: unknown): value is ToolResultShape {
  return typeof value === 'object' && value !== null;
}

/** Short, safe summary of what the call targeted. */
function describeTarget(name: string, input: unknown): string {
  if (typeof input !== 'object' || input === null) return '';
  const record = input as Record<string, unknown>;

  if (name === 'run_command' && typeof record.command === 'string') return record.command;
  if (name === 'web_fetch' && typeof record.url === 'string') return record.url;
  if (typeof record.path === 'string') return record.path;
  if (typeof record.query === 'string') return `"${record.query}"`;
  if (typeof record.staged === 'boolean') return record.staged ? 'staged' : 'unstaged';
  return '';
}

/** Plain-language tool status: Running / Done / Blocked / Failed (exit N). */
function toolStatus(
  state: ToolState,
  result: ToolResultShape | null,
): { status: ToolResultStatus; text: string; tone: 'ok' | 'error' } {
  const running = state === 'input-streaming' || state === 'input-available';
  const failed = state === 'output-error';
  const blocked = Boolean(result?.blocked);
  const exitCode = typeof result?.exitCode === 'number' ? result.exitCode : null;
  const truncated = Boolean(result?.truncated);

  if (running) return { status: 'running', text: 'Running', tone: 'ok' };
  if (blocked) return { status: 'cancelled', text: 'Blocked', tone: 'error' };
  if (failed || (exitCode !== null && exitCode !== 0)) {
    return {
      status: 'error',
      text: exitCode !== null ? `Failed (exit ${exitCode})` : 'Failed',
      tone: 'error',
    };
  }
  return { status: 'success', text: truncated ? 'Done · Truncated' : 'Done', tone: 'ok' };
}

/** Highlighter language for a tool's output: command, patch, or file-shaped. */
function toolOutputLanguage(name: string, input: unknown): AgentCodeLanguage {
  const path =
    typeof input === 'object' && input !== null && typeof (input as Record<string, unknown>).path === 'string'
      ? (input as Record<string, unknown>).path as string
      : '';
  switch (name) {
    case 'run_command':
      return 'bash';
    case 'git_diff':
      return 'diff';
    case 'list_files':
    case 'search_code':
      return 'json';
    case 'read_file':
    case 'write_file':
      return languageForPath(path);
    default:
      return 'text';
  }
}

/** beUI ToolResult card for one standalone tool call. */
export function AgentToolResult({ name, state, input, output }: ToolPartView) {
  const meta = TOOL_META[name] ?? { label: name, icon: Terminal };
  const Icon = meta.icon;
  const result = isToolResult(output) ? output : null;
  const { status, text, tone } = toolStatus(state, result);
  const body = typeof result?.output === 'string' ? result.output : '';
  const truncated = Boolean(result?.truncated);
  const target = describeTarget(name, input);
  const outputText =
    body.length > 0
      ? truncated
        ? `${body}\n[truncated]`
        : body
      : '(no output)';

  return (
    <ToolResult
      tool={target || name}
      title={meta.label}
      kind={name === 'run_command' ? 'terminal' : name === 'write_file' ? 'request' : 'custom'}
      icon={<Icon aria-hidden="true" className="size-4" />}
      status={status}
      meta={<span className={cn(tone === 'error' && 'text-error-text')}>{text}</span>}
      labels={{ success: 'Done', cancelled: 'Blocked' }}
      copyText={body.length > 0 ? body : undefined}
      defaultOpen={false}
      className="text-body"
    >
      <ToolResultOutput language={toolOutputLanguage(name, input)}>{outputText}</ToolResultOutput>
    </ToolResult>
  );
}

/** beUI AgentActivity disclosure for a batch of read-only tool calls. */
function ReadOnlyToolGroup({ parts }: { parts: UIMessage['parts'] }) {
  const items: AgentActivityItem[] = parts.map((part, index) => {
    const toolPart = part as unknown as Omit<ToolPartView, 'name'>;
    const name = toolPart.type.replace(/^tool-/, '');
    return {
      id: `${name}-${index}`,
      type: 'tool',
      action: TOOL_ACTIONS[name] ?? 'run',
      target: describeToolGroupTarget(part) || name,
    };
  });
  const running = parts.some((part) => {
    const state = (part as { state?: string }).state;
    return state === 'input-streaming' || state === 'input-available';
  });

  return (
    <div data-tool-group className="min-w-0">
      <AgentActivity
        items={items}
        contentType="tool"
        status={running ? 'working' : 'complete'}
        summary={summarizeToolGroup(parts)}
        defaultOpen={false}
        contentClassName="max-h-64 overflow-y-auto scrollbar-hide"
      />
    </div>
  );
}

function describeToolGroupTarget(part: UIMessage['parts'][number]): string {
  if (typeof part !== 'object' || part === null) return '';
  const input = (part as { input?: unknown }).input;
  if (typeof input !== 'object' || input === null) return '';
  const record = input as Record<string, unknown>;
  if (typeof record.path === 'string') return record.path;
  if (typeof record.query === 'string') return `"${record.query}"`;
  return '';
}

const COLLAPSE_THRESHOLD = 1200;

/** One quiet icon button of the assistant action row. */
function ActionButton({
  label,
  pressed,
  onClick,
  children,
}: {
  label: string;
  pressed?: boolean;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      aria-pressed={pressed}
      onClick={onClick}
      className={cn(
        'inline-flex h-7 w-7 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
        pressed && 'bg-muted text-foreground',
      )}
    >
      {children}
    </button>
  );
}

/**
 * The response action row (ChatGPT-style): copy, fork the conversation from
 * this reply, a thumbs rating and the reply's time. Ratings are stored locally
 * per message (lib/message-feedback.ts); Fork copies the session up to this
 * message through POST /sessions/{id}/fork.
 */
function AssistantActions({
  messageId,
  text,
  createdAt,
  canFork,
  onFork,
  onSendToDocument,
}: {
  messageId: string;
  text: string;
  createdAt: string | null;
  canFork: boolean;
  onFork: () => void;
  onSendToDocument?: (markdown: string) => void;
}) {
  const { copied, copy } = useCopy({ text });
  const feedback = useMessageFeedback(messageId);

  return (
    <div className="mt-1.5 flex flex-wrap items-center gap-0.5" data-message-actions>
      <ActionButton label={copied ? 'Copied' : 'Copy reply'} onClick={() => void copy()}>
        {copied ? (
          <Check aria-hidden="true" className="h-3.5 w-3.5" />
        ) : (
          <Copy aria-hidden="true" className="h-3.5 w-3.5" />
        )}
      </ActionButton>
      {canFork ? (
        <ActionButton label="Fork from this reply" onClick={onFork}>
          <GitBranch aria-hidden="true" className="h-3.5 w-3.5" />
        </ActionButton>
      ) : null}
      <ActionButton
        label={feedback === 'up' ? 'Remove helpful rating' : 'Helpful'}
        pressed={feedback === 'up'}
        onClick={() => setMessageFeedback(messageId, feedback === 'up' ? null : 'up')}
      >
        <ThumbsUp aria-hidden="true" className="h-3.5 w-3.5" />
      </ActionButton>
      <ActionButton
        label={feedback === 'down' ? 'Remove unhelpful rating' : 'Not helpful'}
        pressed={feedback === 'down'}
        onClick={() => setMessageFeedback(messageId, feedback === 'down' ? null : 'down')}
      >
        <ThumbsDown aria-hidden="true" className="h-3.5 w-3.5" />
      </ActionButton>
      {onSendToDocument ? (
        <ActionButton label="Send to document" onClick={() => onSendToDocument(text)}>
          <FileText aria-hidden="true" className="h-3.5 w-3.5" />
        </ActionButton>
      ) : null}
      {createdAt ? (
        <span className="ms-1 font-mono text-micro text-text-muted" title={createdAt}>
          {formatRelativeTime(createdAt)}
        </span>
      ) : null}
    </div>
  );
}

/**
 * The cut a Fork sends for one message: the server message id when the row is
 * persisted (`msg_…`), otherwise the 0-based index of the last persisted
 * message before it (a reply that is still live has no server row yet). Null
 * when nothing has been persisted at all — the Fork action is hidden then.
 */
/** The reply's stored creation time, when the row carries it in metadata. */
function createdAtOf(message: UIMessage): string | null {
  const metadata = message.metadata as { created_at?: unknown } | undefined;
  const createdAt = metadata?.created_at;
  return typeof createdAt === 'string' && createdAt.length > 0 ? createdAt : null;
}

function forkCutFor(
  target: UIMessage,
  all: UIMessage[],
): { message_id?: string; message_index?: number } | null {
  // The client's messages array mirrors the server's created_at order (history
  // seed + live appends), so the array index is the cut point even when the
  // reply has not been persisted yet (fresh replies carry client-side ids).
  const index = all.indexOf(target);
  return index >= 0 ? { message_index: index } : null;
}

function AssistantMessageText({
  text,
  streaming = false,
  onSendToDocument,
  glossary = false,
}: {
  text: string;
  /** Live while this message is the streaming reply. */
  streaming?: boolean;
  /** Code blocks keep their own Send to document action. */
  onSendToDocument?: (markdown: string) => void;
  /** VB-9: Vibe mode explains jargon with the shared glossary tooltips. */
  glossary?: boolean;
}) {
  const preferences = usePreferences();
  const [expanded, setExpanded] = useState(false);
  const isLong = text.length > COLLAPSE_THRESHOLD;
  const collapsed = preferences.collapseLongMessages && isLong && !expanded;
  const shown = collapsed ? `${text.slice(0, COLLAPSE_THRESHOLD)}…` : text;

  return (
    <>
      <MarkdownText
        text={shown}
        streaming={streaming}
        className="text-body text-foreground"
        onSendToDocument={onSendToDocument}
        glossary={glossary}
      />
      {preferences.collapseLongMessages && isLong ? (
        <button
          type="button"
          onClick={() => setExpanded((current) => !current)}
          className="w-fit rounded-md border border-border bg-card px-2 py-1 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          {expanded ? 'Show less' : 'Show full message'}
        </button>
      ) : null}
    </>
  );
}

export function AgentFeed({
  messages,
  status,
  onQuickStart,
  disabled = false,
  attachments = [],
  shellAvailable = true,
  shellLabel,
  chatMode = false,
  vibeMode = false,
  showToolDetails = false,
  planOverride,
  onPlanAction,
  onContinue,
  onExplain,
  onApproveBrief,
  onSendToDocument,
  turnSnapshots,
  workspaceId = null,
  onTurnReverted,
  onForkMessage,
  liveCitations = [],
  liveAutoCompact = null,
}: AgentFeedProps) {
  const attachmentIndex = indexAttachments(attachments);
  const liveMessageId = status === 'streaming' ? messages.at(-1)?.id : undefined;
  const visibleMessages = visibleFeedMessages(messages, liveMessageId);
  // P3.3: a turn can span several assistant messages (tool steps + final
  // reply) that all share one run_id. The turn diff card belongs to the last
  // message of the run so it appears once, after the whole turn.
  const lastMessageIndexByRun = new Map<string, number>();
  visibleMessages.forEach((message, index) => {
    if (message.role === 'user') return;
    const runId = runIdOfMessage(message);
    if (runId) lastMessageIndexByRun.set(runId, index);
  });
  const activity = deriveAgentActivity(status, messages);
  // While the live reply streams reasoning with no visible text yet, the
  // beUI ReasoningText row inside the message already carries the
  // role="status" live announcement; the activity indicator below would
  // double-announce the same state, so it stays suppressed there. It still
  // renders for every other phase (prompt sent, tools running).
  const liveThinking = (() => {
    if (activity?.phase !== 'thinking' || liveMessageId === undefined) return false;
    const last = messages[messages.length - 1];
    if (!last || last.role !== 'assistant' || last.id !== liveMessageId) return false;
    const types = last.parts.map((part) => part.type);
    const reasoningIndex = types.lastIndexOf('reasoning');
    if (reasoningIndex === -1) return false;
    return !last.parts
      .slice(reasoningIndex + 1)
      .some((later) => isTextPart(later) && later.text.trim().length > 0);
  })();
  const quickStarts = chatMode
    ? CHAT_QUICK_STARTS
    : shellAvailable
      ? QUICK_STARTS
      : QUICK_STARTS.map((item) =>
          item.label === 'Run the tests'
            ? {
                label: 'Review the tests',
                prompt: `Review the project tests and report what to run locally. Commands are unavailable in this session${shellLabel ? ` (${shellLabel})` : ''}.`,
              }
            : item,
        );
  if (visibleMessages.length === 0) {
    return (
      <div className={cn('mx-auto w-full min-w-0 px-6 py-10 sm:px-8', CANVAS_MAX_WIDTH)}>
        <section className="flex flex-col items-center gap-2 py-6 text-center @lg/canvas:pt-16">
            <VibeGlyph className="mb-2 size-10 rounded-lg" />
            <h1 className="text-display text-foreground">What can I help with?</h1>
            <p className="max-w-md text-body text-muted-foreground">
              {chatMode
                ? 'Ask anything — no folder needed.'
                : shellAvailable
                  ? 'Ask the agent to read, edit or test this folder.'
                  : 'Ask the agent to read or review this folder.'}
            </p>

            {onQuickStart ? (
              <div className="mt-3 flex flex-wrap justify-center gap-2">
                {quickStarts.map((item) => (
                  <Button
                    key={item.label}
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={disabled}
                    onClick={() => onQuickStart(item.prompt)}
                  >
                    {item.label}
                  </Button>
                ))}
              </div>
            ) : null}
        </section>
      </div>
    );
  }

  return (
    <MessageGroup
      spacing="default"
      data-no-drag
      aria-label="Agent conversation"
      className={cn('mx-auto w-full px-6 py-6 sm:px-8', CANVAS_MAX_WIDTH)}
    >
      {visibleMessages.map((message, messageIndex) => {
        const isUser = message.role === 'user';
        // P2.10: the turn's pre-turn snapshot (if any) drives the turn diff card
        // and the Revert this turn button. Chat Mode has no repository.
        const turnRunId = !isUser && !chatMode && workspaceId ? runIdOfMessage(message) : null;
        const isLastOfRun =
          turnRunId !== null && lastMessageIndexByRun.get(turnRunId) === messageIndex;
        const turnInfo = turnRunId && isLastOfRun ? turnSnapshots?.[turnRunId] : undefined;

        return (
          <Message
            key={message.id}
            from={isUser ? 'user' : 'assistant'}
            className={cn('min-w-0', isUser ? 'justify-start' : 'w-full flex-col')}
          >
            <MessageBubble variant={isUser ? 'soft' : 'ghost'} className={isUser ? 'min-w-0 max-w-[85%] [overflow-wrap:anywhere]' : 'w-full min-w-0'}>
              <MessageBubbleContent className={isUser ? 'whitespace-pre-wrap text-body' : 'w-full min-w-0 [overflow-wrap:anywhere]'}>
                <div className="flex flex-col gap-2">
                  {groupMessageParts(message.parts).map((entry) => {
                    // VB-0: Vibe mode hides raw tool cards behind "Show
                    // details" — the summaries stay in the plain-language
                    // layer, the cards are for the curious.
                    if (vibeMode && !showToolDetails) {
                      if (entry.kind === 'tool-group') return null;
                      if (isToolPart(entry.part)) return null;
                    }
                    if (entry.kind === 'tool-group') {
                      return (
                        <ReadOnlyToolGroup
                          key={`${message.id}-tool-group-${entry.startIndex}`}
                          parts={entry.parts}
                        />
                      );
                    }

                    const part = entry.part;
                    const index = entry.index;

                    if (part.type === 'reasoning') {
                      // Live thinking: the reply is streaming and no visible
                      // text has followed this reasoning yet — beUI
                      // ReasoningText marks the state. Settled reasoning
                      // stays folded into the activity summaries.
                      if (message.id !== liveMessageId) return null;
                      const remaining = message.parts.slice(index + 1);
                      // Later reasoning or text means this is not the live
                      // thinking edge; only the trailing reasoning renders,
                      // and just one ReasoningText mounts at a time.
                      if (remaining.some((later) => later.type === 'reasoning')) return null;
                      if (remaining.some((later) => isTextPart(later) && later.text.trim().length > 0)) {
                        return null;
                      }
                      return (
                        <ReasoningText
                          key={`${message.id}-reasoning-${index}`}
                          className="text-body"
                        />
                      );
                    }

                    if (isTextPart(part)) {
                      const displayText =
                        !isUser && vibeMode ? stripVibeControlBlocks(part.text) : part.text;
                      if (displayText.trim().length === 0) return null;

                      if (!isUser) {
                        return (
                          <AssistantMessageText
                            key={`${message.id}-text-${index}`}
                            text={displayText}
                            streaming={message.id === liveMessageId}
                            onSendToDocument={chatMode ? onSendToDocument : undefined}
                            glossary={vibeMode}
                          />
                        );
                      }

                      return (
                        <p
                          key={`${message.id}-text-${index}`}
                          className="break-words text-body text-foreground"
                        >
                          {part.text}
                        </p>
                      );
                    }

                    if (isToolPart(part)) {
                      const toolPart = part as unknown as ToolPartView;

                      return (
                        <AgentToolResult
                          key={`${message.id}-tool-${index}`}
                          name={toolPart.type.replace(/^tool-/, '')}
                          type={toolPart.type}
                          state={toolPart.state}
                          input={toolPart.input}
                          output={toolPart.output}
                        />
                      );
                    }

                    if (part.type === 'data-attachment') {
                      const reference = readAttachmentReference(
                        part as { type?: string; data?: unknown },
                      );
                      if (!reference) return null;

                      return (
                        <AttachmentCard
                          key={`${message.id}-attachment-${index}`}
                          id={reference.id}
                          fallbackName={reference.name}
                          fallbackKind={reference.kind}
                          metadata={attachmentIndex.get(reference.id)}
                        />
                      );
                    }

                    if (part.type === 'data-question') {
                      const qEvent = readQuestionEvent(part as { type?: unknown; data?: unknown });
                      if (!qEvent) return null;
                      return (
                        <QuestionSummary
                          key={`${message.id}-question-${qEvent.question_id}`}
                          question={qEvent}
                        />
                      );
                    }

                    if (part.type === 'data-approval') {
                      const approval = readApprovalRequest(part as { type?: string; data?: unknown });
                      if (!approval) return null;
                      return (
                        <ApprovalCard key={`${message.id}-approval-${index}`} approval={approval} />
                      );
                    }

                    if (part.type === 'data-approval-request') {
                      return (
                        <div
                          key={`${message.id}-approval-${index}`}
                          className="rounded-lg border border-warning-border bg-warning-bg px-3 py-2"
                        >
                          <p className="text-ui text-warning-text">
                            The agent is waiting for your approval in the message box.
                          </p>
                        </div>
                      );
                    }

                    if (part.type === 'data-budget') {
                      const notice = readBudgetEvent(part as { type?: unknown; data?: unknown });
                      if (!notice) return null;
                      return (
                        <BudgetNotice
                          key={`${message.id}-budget-${index}`}
                          notice={notice}
                        />
                      );
                    }

                    if (part.type === 'data-continue') {
                      const notice = readContinueEvent(part as { type?: unknown; data?: unknown });
                      if (!notice) return null;
                      const canContinue =
                        Boolean(onContinue) && messageIndex === visibleMessages.length - 1;
                      return (
                        <ContinueNotice
                          key={`${message.id}-continue-${index}`}
                          notice={notice}
                          onContinue={onContinue}
                          canContinue={canContinue}
                          disabled={disabled}
                        />
                      );
                    }

                    if (part.type === 'data-compact') {
                      const compact = readCompactEvent(part as { type?: unknown; data?: unknown });
                      if (!compact || compact.event !== 'auto_compacted') return null;
                      return (
                        <CompactSummaryMarker
                          key={`${message.id}-compact-${index}`}
                          info={compact}
                        />
                      );
                    }

                    if (part.type === 'data-plan' && !planOverride) {
                      // VB-2: the structured plan proposal — the PlanCard's
                      // actions drive the Go approval/reject routes. When the
                      // workspace holds a fresher plan (planOverride), that
                      // one wins.
                      const raw = (part as { data?: unknown }).data;
                      if (typeof raw !== 'object' || raw === null) return null;
                      const parsed = raw as {
                        id?: unknown;
                        goal?: unknown;
                        steps?: unknown;
                        done_steps?: unknown;
                      };
                      if (typeof parsed.id !== 'string' || typeof parsed.goal !== 'string') return null;
                      const plan = parsed as unknown as PlanDto;
                      return (
                        <PlanCard
                          key={`${message.id}-plan-${plan.id}`}
                          plan={plan}
                          streaming={message.id === liveMessageId}
                          busy={false}
                          onApprove={() => onPlanAction?.('approve', plan.id)}
                          onReject={() => onPlanAction?.('reject', plan.id)}
                          onSaveEdit={(steps) => onPlanAction?.('edit', plan.id, steps)}
                          onAsk={(question) => onPlanAction?.('ask', plan.id, undefined, question)}
                          onToggleStep={
                            plan.status === 'approved'
                              ? (stepId, done) => onPlanAction?.('progress', plan.id, undefined, undefined, stepId, done)
                              : undefined
                          }
                        />
                      );
                    }

                    if (part.type === 'data-brief') {
                      const briefEvent = readBriefEvent(part as { type?: unknown; data?: unknown });
                      if (!briefEvent) return null;
                      return (
                        <BriefCard
                          key={`${message.id}-brief-${index}`}
                          event={briefEvent}
                          canApprove={messageIndex === visibleMessages.length - 1}
                          onApprove={onApproveBrief}
                          disabled={disabled}
                        />
                      );
                    }

                    if (part.type === 'data-fallback') {
                      const fallbackEvent = readFallbackEvent(part as { type?: unknown; data?: unknown });
                      if (!fallbackEvent) return null;
                      return (
                        <FallbackNotice
                          key={`${message.id}-fallback-${index}`}
                          event={fallbackEvent}
                        />
                      );
                    }

                    if (part.type === 'data-report') {
                      const summary = readChangeSummary(part as { type?: unknown; data?: unknown });
                      if (!summary) return null;
                      return (
                        <ChangeSummaryCard
                          key={`${message.id}-report-${index}`}
                          summary={summary}
                        />
                      );
                    }

                    if (part.type === 'data-review') {
                      const report = readReviewEvent(part as { type?: unknown; data?: unknown });
                      if (!report) return null;
                      return (
                        <ReportCard
                          key={`${message.id}-review-${report.id}-${index}`}
                          report={report}
                        />
                      );
                    }

                    if (part.type === 'data-summary') {
                      // VB-1: the plain "What I did" card — the live chunk and
                      // the persisted part share the shape.
                      const data = (part as { data?: unknown }).data ?? part;
                      const summary =
                        typeof data === 'object' && data !== null
                          ? (data as { changed?: unknown; why?: unknown; check?: unknown })
                          : null;
                      if (!summary) return null;
                      const text = (v: unknown) => (typeof v === 'string' ? v : '');
                      return (
                        <SummaryCard
                          key={`${message.id}-summary-${index}`}
                          summary={{
                            changed: text(summary.changed),
                            why: text(summary.why),
                            check: text(summary.check),
                          }}
                        />
                      );
                    }

                    if (part.type === 'data-citation') {
                      // Group consecutive data-citation parts onto the first index.
                      const prev = index > 0 ? message.parts[index - 1] : null;
                      if (prev && (prev as { type?: unknown }).type === 'data-citation') {
                        return null;
                      }
                      const citations: CitationItem[] = [];
                      for (let i = index; i < message.parts.length; i += 1) {
                        const candidate = message.parts[i] as { type?: unknown; data?: unknown };
                        if (candidate.type !== 'data-citation') break;
                        const parsed = readCitationPart(candidate, `${message.id}-cit-${i}`);
                        if (parsed) {
                          let domain: string | undefined;
                          try {
                            domain = new URL(parsed.url).hostname;
                          } catch {
                            domain = undefined;
                          }
                          citations.push({
                            id: parsed.id,
                            title: parsed.title,
                            url: parsed.url,
                            ...(domain ? { domain } : {}),
                          });
                        }
                      }
                      if (citations.length === 0) return null;
                      return (
                        <CitationList
                          key={`${message.id}-citations-${index}`}
                          citations={citations}
                          idPrefix={`${message.id}-cite`}
                        />
                      );
                    }

                    return null;
                  })}
                </div>
              </MessageBubbleContent>
            </MessageBubble>

            {!isUser && workspaceId && !chatMode && turnInfo ? (
              <div className="mt-2 w-full">
                <TurnDiffCard
                  workspaceId={workspaceId}
                  info={turnInfo}
                  onReverted={onTurnReverted}
                  vibeMode={vibeMode}
                  onExplain={onExplain}
                />
              </div>
            ) : null}

            {!isUser && message.id !== liveMessageId
              ? (() => {
                  const forkCut = forkCutFor(message, messages);
                  return (
                    <AssistantActions
                      messageId={message.id}
                      text={message.parts
                        .filter((part): part is { type: 'text'; text: string } => part.type === 'text')
                        .map((part) => part.text)
                        .join('\n\n')}
                      createdAt={createdAtOf(message)}
                      canFork={Boolean(onForkMessage) && forkCut !== null}
                      onFork={() => forkCut && onForkMessage?.(forkCut)}
                      onSendToDocument={chatMode ? onSendToDocument : undefined}
                    />
                  );
                })()
              : null}
          </Message>
        );
      })}

      {liveAutoCompact ? <CompactSummaryMarker info={liveAutoCompact} /> : null}
      {liveCitations.length > 0 ? (
        <CitationList citations={liveCitations} idPrefix="live-cite" />
      ) : null}
      {activity && !liveThinking ? <AgentActivityIndicator activity={activity} /> : null}
    </MessageGroup>
  );
}

function CompactSummaryMarker({ info }: { info: CompactEvent }) {
  const [open, setOpen] = useState(false);

  return (
    <div
      data-compact-marker
      className="rounded-lg border border-border bg-sidebar px-3 py-2 text-ui text-muted-foreground"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span>{formatCompactNotice(info)}</span>
        {info.summary ? (
          <button
            type="button"
            onClick={() => setOpen((current) => !current)}
            className="rounded-md border border-border bg-card px-2 py-0.5 text-micro text-foreground transition-colors duration-150 hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            {open ? 'Hide summary' : 'View summary'}
          </button>
        ) : null}
      </div>
      {open && info.summary ? (
        <div className="mt-2 max-h-72 overflow-y-auto border-t border-border pt-2">
          <MarkdownText text={info.summary} className="text-code text-foreground" />
        </div>
      ) : null}
    </div>
  );
}

/** VB-8: budget warning (80%) or hard-stop (100%) notice; cost only when known. */
function BudgetNotice({ notice }: { notice: BudgetNoticeData }) {
  const warning = notice.event === 'warning';
  return (
    <div
      data-budget-notice={notice.event}
      role={warning ? 'status' : 'alert'}
      className={cn(
        'rounded-lg border px-3 py-2 text-ui',
        warning
          ? 'border-warning-border bg-warning-bg text-warning-text'
          : 'border-error-border bg-error-bg text-error-text',
      )}
    >
      <p className="flex items-start gap-2">
        <AlertTriangle aria-hidden="true" className="mt-0.5 size-3.5 shrink-0" />
        <span className="min-w-0 flex-1">{formatBudgetNotice(notice)}</span>
      </p>
      <p data-budget-usage className="mt-1 font-mono text-micro tabular-nums opacity-90">
        {formatBudgetUsage(notice)}
      </p>
      {notice.checkpointId && !warning ? (
        <p className="mt-1 text-micro opacity-90">
          Restore this point from Timeline if you want to redo the step.
        </p>
      ) : null}
    </div>
  );
}

/** VB-8: the 20-step Continue offer; continuing keeps the conversation. */
function ContinueNotice({
  notice,
  onContinue,
  canContinue,
  disabled,
}: {
  notice: ContinueNoticeData;
  onContinue?: () => void;
  canContinue: boolean;
  disabled: boolean;
}) {
  return (
    <div
      data-continue-notice
      role="status"
      className="rounded-lg border border-warning-border bg-warning-bg px-3 py-2 text-ui text-warning-text"
    >
      <p className="flex items-start gap-2">
        <AlertTriangle aria-hidden="true" className="mt-0.5 size-3.5 shrink-0" />
        <span className="min-w-0 flex-1">
          {notice.message || `Stopped after ${notice.steps} steps. Continue from here to keep going.`}
        </span>
      </p>
      {canContinue && onContinue ? (
        <Button
          type="button"
          size="sm"
          className="mt-2"
          data-continue-button
          disabled={disabled}
          onClick={onContinue}
        >
          <Play aria-hidden="true" className="size-3.5" />
          <span>Continue</span>
        </Button>
      ) : null}
    </div>
  );
}
