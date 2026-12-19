import { useState } from 'react';
import { ChevronRight } from '@neaticons/react';
import type { UIMessage } from 'ai';
import type { AttachmentMetadata } from '@mothership/shared';
import { AttachmentCard } from '@/components/canvas/AttachmentCard';
import { ApprovalCard } from '@/components/canvas/ApprovalCard';
import { TurnDiffCard } from '@/components/canvas/TurnDiffCard';
import { indexAttachments, readAttachmentReference } from '@/lib/attachment-cards';
import { readApprovalRequest } from '@/lib/approval-cards';
import { runIdOfMessage, type TurnSnapshotInfo } from '@/lib/diff-review';
import type { RevertTurnResult } from '@/lib/api';
import { ToolCallCard, type ToolState } from '@/components/canvas/ToolCallCard';
import { MarkdownText } from '@/components/canvas/MarkdownText';
import { groupMessageParts, summarizeToolGroup, visibleFeedMessages } from '@/lib/feed-parts';
import { deriveAgentActivity } from '@/lib/agent-activity';
import { timelineWidthClass, usePreferences } from '@/lib/preferences';
import { AgentActivityIndicator } from '@/components/canvas/AgentActivityIndicator';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { Card, CardContent } from '@/components/ui/card';

/**
 * Zone 3 — the agent execution canvas (DESIGN.md §6.2).
 *
 * Centred at `max-w-4xl`, chronological, `aria-live="polite"` so streamed text is
 * announced without stealing focus. Tool parts render as cards; text parts render
 * as the agent narrative.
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

export function AgentFeed({
  messages,
  status,
  onQuickStart,
  disabled = false,
  attachments = [],
  shellAvailable = true,
  shellLabel,
  chatMode = false,
  onSendToDocument,
  turnSnapshots,
  workspaceId = null,
  onTurnReverted,
}: AgentFeedProps) {
  const attachmentIndex = indexAttachments(attachments);
  const visibleMessages = visibleFeedMessages(messages);
  // P3.3: a turn can span several assistant messages (tool steps + final
  // reply) that all share one run_id. The turn diff card belongs to the last
  // message of the run so it appears once, after the whole turn.
  const lastMessageIndexByRun = new Map<string, number>();
  visibleMessages.forEach((message, index) => {
    if (message.role === 'user') return;
    const runId = runIdOfMessage(message);
    if (runId) lastMessageIndexByRun.set(runId, index);
  });
  const preferences = usePreferences();
  const timelineMaxWidth = timelineWidthClass(preferences.timelineWidth);
  const activity = deriveAgentActivity(status, messages);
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
      <div className={cn('mx-auto w-full min-w-0 px-6 py-10 sm:px-8', timelineMaxWidth)}>
        <Card>
          <CardContent className="flex flex-col gap-2 p-6">
            <h1 className="text-display text-foreground">
              {chatMode ? 'Start a chat without a repository' : 'Start a conversation'}
            </h1>
            <p className="mt-2 max-w-md text-body text-muted-foreground">
              {chatMode
                ? 'Chat with the selected model without cloning a repository. Test speed and reasoning, or draft Markdown files.'
                : shellAvailable
                  ? 'Ask the agent to read, edit, or test this repository. Every tool call is logged.'
                  : 'Ask the agent to read or review this repository. Every tool call is logged.'}
            </p>

            {onQuickStart ? (
              <div className="mt-2 flex flex-wrap gap-2">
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
          </CardContent>
        </Card>
      </div>
    );
  }

  return (
    <div
      aria-live="polite"
      aria-label="Agent conversation"
      className={cn(
        'mx-auto flex w-full min-w-0 flex-col gap-4 px-6 py-6 sm:px-8',
        timelineMaxWidth,
      )}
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
          <article
            key={message.id}
            className={
              isUser
                ? 'min-w-0 self-end max-w-[85%] rounded-xl border border-border bg-muted px-3.5 py-2.5'
                : 'w-full min-w-0'
            }
          >
            {!isUser ? (
              <p className="label-micro mb-1.5">Mothership</p>
            ) : (
              <p className="label-micro mb-1 text-muted-foreground">You</p>
            )}

            <div className="flex flex-col gap-2">
              {groupMessageParts(message.parts).map((entry) => {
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

                if (isTextPart(part)) {
                  if (part.text.trim().length === 0) return null;

                  if (!isUser) {
                    return (
                      <AssistantMessageText
                        key={`${message.id}-text-${index}`}
                        text={part.text}
                        onSendToDocument={onSendToDocument}
                      />
                    );
                  }

                  return (
                    <p
                      key={`${message.id}-text-${index}`}
                      className="whitespace-pre-wrap break-words text-body text-foreground"
                    >
                      {part.text}
                    </p>
                  );
                }

                if (isToolPart(part)) {
                  const toolPart = part as unknown as {
                    type: string;
                    state: ToolState;
                    input?: unknown;
                    output?: unknown;
                  };

                  return (
                    <ToolCallCard
                      key={`${message.id}-tool-${index}`}
                      name={toolPart.type.replace(/^tool-/, '')}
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

                return null;
              })}
            </div>

            {!isUser && workspaceId && !chatMode && turnInfo ? (
              <div className="mt-2">
                <TurnDiffCard
                  workspaceId={workspaceId}
                  info={turnInfo}
                  onReverted={onTurnReverted}
                />
              </div>
            ) : null}
          </article>
        );
      })}

      {activity ? <AgentActivityIndicator activity={activity} /> : null}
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

function ReadOnlyToolGroup({ parts }: { parts: UIMessage['parts'] }) {
  const targets = parts.map(describeToolGroupTarget).filter((target) => target.length > 0);
  const preview =
    targets.length > 3
      ? `${targets.slice(0, 3).join(' · ')} +${targets.length - 3}`
      : targets.join(' · ');

  return (
    <details
      data-tool-group
      className="group overflow-hidden rounded-lg border border-border bg-card"
    >
      <summary className="flex cursor-pointer list-none items-center gap-2 px-3 py-2 text-start transition-colors duration-150 hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring">
        <ChevronRight
          aria-hidden="true"
          className="h-3 w-3 shrink-0 text-text-muted transition-transform duration-150 group-open:rotate-90"
        />
        <span className="shrink-0 text-ui text-muted-foreground">{summarizeToolGroup(parts)}</span>
        {preview.length > 0 ? (
          <span className="min-w-0 flex-1 truncate text-end font-mono text-code text-muted-foreground">
            {preview}
          </span>
        ) : (
          <span className="flex-1" />
        )}
      </summary>
      <div>
        {parts.map((part, index) => {
          const toolPart = part as unknown as {
            type: string;
            state: ToolState;
            input?: unknown;
            output?: unknown;
          };

          return (
            <div key={`${toolPart.type}-${index}`} className="border-t border-border px-3 py-1.5">
              <ToolCallCard
                name={toolPart.type.replace(/^tool-/, '')}
                state={toolPart.state}
                input={toolPart.input}
                output={toolPart.output}
              />
            </div>
          );
        })}
      </div>
    </details>
  );
}

const COLLAPSE_THRESHOLD = 1200;

function AssistantMessageText({
  text,
  onSendToDocument,
}: {
  text: string;
  onSendToDocument?: (markdown: string) => void;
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
        className="text-body text-foreground"
        onSendToDocument={onSendToDocument}
      />
      {onSendToDocument ? (
        <div className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            onClick={() => onSendToDocument(text)}
            className="w-fit rounded-md border border-border bg-card px-2 py-1 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            Send to Document
          </button>
        </div>
      ) : null}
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
