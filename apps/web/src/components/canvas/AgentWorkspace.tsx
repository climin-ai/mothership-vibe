import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useChat } from '@ai-sdk/react';
import { DefaultChatTransport, type UIMessage } from 'ai';
import { MessageScroller } from '@/components/agents/message-scroller';
import type {
  PlanDto,
  PlanStepDto,
  AttachmentMetadata,
  PermissionMode,
  ReasoningEffort,
  SessionMode,
} from '@mothership/shared';
import { ApiClientError, api, apiUrl, authHeaders, type RevertTurnResult } from '@/lib/api';
import { nextRunPrompt, shouldRunNext } from '@/lib/next-slice';
import { turnSnapshotMap, type TurnSnapshotInfo } from '@/lib/diff-review';
import { cn } from '@/lib/utils';
import { readableRunError } from '@/lib/run-error';
import { initialPermissionMode, persistPermission } from '@/lib/session-defaults';
import { runSubmission } from '@/lib/submission';
import { isProviderKeyMissing } from '@/lib/model-selection';
import { shellState } from '@/lib/capabilities';
import { CANVAS_MAX_WIDTH, usePreferences } from '@/lib/preferences';
import { latestBriefFromMessages, parseDirectCommand, roleSummaryLabel } from '@/lib/model-roles-ui';
import { notifyRunComplete } from '@/lib/notifications';
import { notifyDesktop } from '@/lib/desktop';
import {
  readQuestionEvent,
  type QuestionAnswerItem,
} from '@/lib/question-cards';
import { QuestionCard } from '@/components/composer/QuestionCard';
import { deleteAttachment, uploadAttachment } from '@/lib/attachments';
import { shellSubmissionError } from '@/lib/composer-menus';
import {
  attachmentsBlockReason,
  readyAttachmentParts,
  uploadErrorMessage,
  validateDraftFile,
  validateMatchDesignFile,
  type DraftAttachment,
} from '@/lib/attachment-drafts';
import { useInspectorStore } from '@/store/inspector-store';
import { useForceStore } from '@/store/force-store';
import { AlertTriangle, Close } from '@neaticons/react';
import { Skeleton } from '@/components/ui/skeleton';
import { Button } from '@/components/ui/button';
import { toast } from '@/components/ui/toast';
import {
  formatCompactNotice,
  readCitationPart,
  readCompactEvent,
  type CompactEvent,
} from '@/lib/compact-events';
import type { CitationItem } from '@/components/agents/citations';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';
import { AgentFeed } from '@/components/canvas/AgentFeed';
import { VibeShell, currentVibeStep } from '@/components/canvas/VibeShell';
import { IdeaStart } from '@/components/canvas/IdeaStart';
import { PlanProgress } from '@/components/canvas/PlanProgress';
import { ShipChecklist } from '@/components/canvas/ShipChecklist';
import { buildPlanMdPrompt } from '@/lib/idea-start';
import { buildContinuePrompt } from '@/lib/loop-control';
import { buildExplainCommandPrompt, parseExplainCommand } from '@/lib/explain';
import { PlanCard } from '@/components/canvas/PlanCard';
import { hasSeenVibeWelcome, VibeWelcomeDialog } from '@/components/modals/VibeWelcomeDialog';
import { ForceSummaryCard } from '@/components/canvas/ForceSummaryCard';
import { FloatingComposer } from '@/components/composer/FloatingComposer';
import {
  FORCE_DEFAULT_MAX_TURNS,
  clampMaxTurns,
  clampWorkerCount,
  forceErrorMessage,
  forceGoalFromInput,
  forceLaunchDisabledReason,
} from '@/lib/force-ui';

/**
 * The streaming agent surface: `useChat()` owns message state, tool-call status
 * and `stop()` (ARCHITECTURE.md §4.1). Everything else here is presentation.
 *
 * A7: history is fetched *before* the canvas mounts and handed to `useChat` as
 * its initial messages. `setMessages` cannot be used for this — in AI SDK v5 it
 * assigns the store without notifying, and the canvas is driven by
 * `useSyncExternalStore`, so the thread stayed empty until the next chat event.
 */
/** A stored row as a UIMessage. Rows without parts predate A7 and are text-only. */
function toUIMessage(row: {
  id: string;
  role: 'system' | 'user' | 'assistant';
  content: string;
  parts_json: string | null;
  /** P2.10: the run (turn) that produced this message, so the feed can attach
   * the turn's diff card and Revert this turn action. */
  run_id?: string | null;
  created_at?: string | null;
}): UIMessage {
  const metadata: Record<string, unknown> = {};
  if (row.run_id) metadata.run_id = row.run_id;
  if (row.created_at) metadata.created_at = row.created_at;
  const hasMetadata = Object.keys(metadata).length > 0;
  if (row.parts_json) {
    try {
      const parts = JSON.parse(row.parts_json) as UIMessage['parts'];
      if (Array.isArray(parts) && parts.length > 0) {
        return {
          id: row.id,
          role: row.role,
          parts,
          ...(hasMetadata ? { metadata } : {}),
        } as UIMessage;
      }
    } catch {
      // Fall through to the text-only shape.
    }
  }

  return {
    id: row.id,
    role: row.role,
    parts: [{ type: 'text', text: row.content }],
    ...(hasMetadata ? { metadata } : {}),
  } as UIMessage;
}

export function AgentWorkspace({
  onSendToDocument,
}: {
  onSendToDocument?: (markdown: string) => void;
} = {}) {
  const { activeSession } = useSessionStore();
  const sessionId = activeSession?.id ?? null;

  const [history, setHistory] = useState<{
    sessionId: string;
    messages: UIMessage[];
    /** P2.10: runId → pre-turn snapshot (turn diff card + Revert this turn). */
    turnSnapshots: Record<string, TurnSnapshotInfo>;
    error: string | null;
  } | null>(null);
  const [historyReload, setHistoryReload] = useState(0);
  /** F6: live metadata for the persistent attachment cards in the feed. */
  const [sessionAttachments, setSessionAttachments] = useState<AttachmentMetadata[]>([]);

  useEffect(() => {
    if (!sessionId) return;

    let cancelled = false;
    setHistory(null);

    void (async () => {
      try {
        const detail = await api.sessions.get(sessionId);
        if (!cancelled) {
          setHistory({
            sessionId,
            messages: detail.messages.map(toUIMessage),
            turnSnapshots: turnSnapshotMap(detail.runs),
            error: null,
          });
          setSessionAttachments(detail.attachments ?? []);
        }
      } catch (caught) {
        if (!cancelled) {
          setHistory({
            sessionId,
            messages: [],
            turnSnapshots: {},
            error: caught instanceof Error ? caught.message : 'Could not load this conversation.',
          });
          setSessionAttachments([]);
        }
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [sessionId, historyReload]);

  // Wait for this session's history so the thread never flashes an empty state.
  if (sessionId && history?.sessionId !== sessionId) {
    return (
      <div
        className="flex flex-1 flex-col gap-3 p-6"
        aria-busy="true"
        aria-label="Loading conversation"
      >
        <Skeleton className="h-4 w-2/3" />
        <Skeleton className="h-4 w-1/2" />
        <Skeleton className="h-4 w-3/5" />
      </div>
    );
  }

  if (sessionId && history?.error) {
    return (
      <div className="flex flex-1 flex-col gap-3 p-6">
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-error-border bg-error-bg px-3.5 py-2.5 text-ui text-error-text"
        >
          <span className="min-w-0 break-words">
            Could not load conversation history. {history.error}
          </span>
          <button
            type="button"
            onClick={() => setHistoryReload((current) => current + 1)}
            className="shrink-0 rounded-md border border-error-border px-2.5 py-1 text-ui text-error-text hover:bg-card focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            Retry
          </button>
        </div>
      </div>
    );
  }

  return (
    <AgentCanvas
      key={sessionId ?? 'no-session'}
      initialMessages={history?.messages ?? []}
      initialTurnSnapshots={history?.turnSnapshots ?? EMPTY_TURN_SNAPSHOTS}
      attachments={sessionAttachments}
      onAttachmentsChange={setSessionAttachments}
      onSendToDocument={onSendToDocument}
    />
  );
}

const EMPTY_TURN_SNAPSHOTS: Record<string, TurnSnapshotInfo> = {};

function AgentCanvas({
  initialMessages,
  initialTurnSnapshots,
  attachments: sessionAttachments,
  onAttachmentsChange: setSessionAttachments,
  onSendToDocument,
}: {
  initialMessages: UIMessage[];
  initialTurnSnapshots: Record<string, TurnSnapshotInfo>;
  attachments: AttachmentMetadata[];
  onAttachmentsChange: (next: React.SetStateAction<AttachmentMetadata[]>) => void;
  onSendToDocument?: (markdown: string) => void;
}) {
  // P2.10: turn snapshots per run id, refreshed after each settled run and
  // updated in place when a turn is reverted.
  const [turnSnapshots, setTurnSnapshots] = useState(initialTurnSnapshots);
  const {
    activeWorkspace,
    system,
    openInspector,
    inspectorOpen,
    inspectorTab,
    refresh: refreshWorkspaces,
  } = useWorkspaceStore();
  const {
    activeSession,
    selectedProvider,
    selectedModelId,
    reasoningEffort,
    openProviderModal,
    setTokensPerSecond,
    setActiveMessages,
    refreshSessions,
    createSession,
    convertVibeToCode,
    createChatSession,
    selectSession,
    compactSession,
    queuedPrompt,
    queuedPromptSessionId,
    setQueuedPrompt,
    queuedExplainPrompt,
    queuedExplainSessionId,
    setQueuedExplainPrompt,
    designAttachmentId,
    setDesignAttachmentId,
    setStreaming,
    setLiveMode,
    setLivePermissionMode,
    pendingQuestion,
    setPendingQuestion,
    refreshSessionQuestions,
  } = useSessionStore();
  const { diff, refreshDiff, refreshTelemetry, refreshPlan, plan } = useInspectorStore();
  const preferences = usePreferences();
  const force = useForceStore();
  /** Phase 9 MR-3/MR-5: set for the next request only when `/direct` is used. */
  const skipPlannerNextRef = useRef(false);

  // P5.7: Force launch configuration (worker stepper + budgets). The worker
  // count starts from Settings until the operator changes it.
  const [forceWorkerCount, setForceWorkerCount] = useState(() =>
    clampWorkerCount(force.defaults.defaultWorkers),
  );
  const [forceMaxTurns, setForceMaxTurns] = useState(FORCE_DEFAULT_MAX_TURNS);
  const forceWorkerTouchedRef = useRef(false);
  useEffect(() => {
    if (!forceWorkerTouchedRef.current) {
      setForceWorkerCount(clampWorkerCount(force.defaults.defaultWorkers));
    }
  }, [force.defaults.defaultWorkers]);

  const [input, setInput] = useState('');
  const isChatMode = activeSession?.kind === 'chat';
  // VB-0: Vibe mode — guided stepper, folder jail, plan approval gate.
  const isVibeMode = activeSession?.kind === 'vibe';
  const [stepsOpen, setStepsOpen] = useState(false);
  const [showToolDetails, setShowToolDetails] = useState(false);
  const [questionBusy, setQuestionBusy] = useState(false);
  const [questionError, setQuestionError] = useState<string | null>(null);
  const [vibeWelcomeOpen, setVibeWelcomeOpen] = useState(false);
  useEffect(() => {
    // One-time Vibe welcome: the first time a Vibe session opens.
    if (!isVibeMode) return;
    if (!hasSeenVibeWelcome()) setVibeWelcomeOpen(true);
  }, [isVibeMode]);
  // "Launch Force" (command palette) asks the composer to switch to Force mode.
  const forceModeRequestRef = useRef(force.forceModeRequest);
  useEffect(() => {
    if (force.forceModeRequest === forceModeRequestRef.current) return;
    forceModeRequestRef.current = force.forceModeRequest;
    if (isChatMode) return;
    setMode('force');
    window.requestAnimationFrame(() => {
      document.getElementById('composer-input')?.focus();
    });
  }, [force.forceModeRequest, isChatMode]);
  const [mode, setMode] = useState<SessionMode>(
    isChatMode ? 'chat' : (activeSession?.mode ?? 'build'),
  );
  /**
   * D1-R2: start from the session's stored permission, not the workspace default,
   * so reopening a read-only session cannot silently widen it.
   */
  const initialPermission = isChatMode
    ? 'read_only'
    : initialPermissionMode(activeSession, activeWorkspace);
  const [permissionMode, setPermissionMode] = useState<PermissionMode>(initialPermission);
  const [permissionPending, setPermissionPending] = useState(false);

  /**
   * The last value the server confirmed. Requests use this, never the optimistic
   * display value, so a message sent mid-update cannot run with an unconfirmed
   * (and possibly wider) permission.
   */
  const confirmedPermissionRef = useRef<PermissionMode>(initialPermission);

  // Publish the effective composer mode/permission so StatusBar/TopWorkspaceBar
  // show the same shell capability that the composer and submission guard use.
  useEffect(() => {
    setLiveMode(mode);
    setLivePermissionMode(permissionMode);
  }, [mode, permissionMode, setLiveMode, setLivePermissionMode]);

  useEffect(
    () => () => {
      setLiveMode(null);
      setLivePermissionMode(null);
    },
    [setLiveMode, setLivePermissionMode],
  );

  // P4.4: `Run /next` is offered only when the workspace has a runnable
  // PLAN.md (the live plan read wins; the workspace flag is the pre-load
  // fallback). If PLAN.md disappears, fall back to Build instead of leaving
  // the composer on a mode the menu no longer offers.
  const hasPlanMd = plan ? plan.has_plan_md : Boolean(activeWorkspace?.has_plan_md);
  useEffect(() => {
    if (isChatMode) return;
    if (mode === 'next' && !hasPlanMd) setMode('build');
  }, [isChatMode, mode, hasPlanMd]);

  const shell = useMemo(
    () => shellState(system, mode, permissionMode),
    [system, mode, permissionMode],
  );

  /**
   * An intentional operator change is persisted, and a failed save reverts to the
   * confirmed value instead of leaving the UI on an unconfirmed selection.
   */
  const changePermissionMode = useCallback(
    (next: PermissionMode) => {
      const previous = confirmedPermissionRef.current;
      if (next === previous) return;

      setPermissionMode(next);
      setPermissionPending(true);

      const persist = (): Promise<PermissionMode> => {
        if (!activeSession) return Promise.resolve(next);

        return api.sessions
          .update(activeSession.id, { permission_mode: next })
          .then((updated) => updated.permission_mode);
      };

      void persistPermission(previous, persist).then(({ mode, saved }) => {
        confirmedPermissionRef.current = mode;
        setPermissionMode(mode);
        setPermissionPending(false);

        if (!saved) {
          toast.error('Could not save the permission change. Restored the last saved setting.');
          return;
        }

        void refreshSessions();
      });
    },
    [activeSession, refreshSessions],
  );

  const [error, setError] = useState<string | null>(null);
  const [runFailed, setRunFailed] = useState(false);
  const [compacting, setCompacting] = useState(false);
  const [compactNotice, setCompactNotice] = useState<CompactEvent | null>(null);
  const [liveAutoCompact, setLiveAutoCompact] = useState<CompactEvent | null>(null);
  const [liveCitations, setLiveCitations] = useState<CitationItem[]>([]);
  const compactNotifiedRunRef = useRef(false);

  /** Kept so a failed run can hand the prompt back instead of swallowing it. */
  const lastSubmittedRef = useRef('');
  /**
   * P4.4: the PLAN.md slice a live `/next` turn is executing. When that turn
   * settles as `ready`, the slice's checkbox is checked and the queue
   * refreshes; a failed turn leaves the box unchecked.
   */
  const pendingNextRef = useRef<{
    sessionId: string;
    workspaceId: string;
    line: number;
    title: string;
  } | null>(null);
  /** Guards against a double-click asking the sidecar for the slice twice. */
  const nextRunBusyRef = useRef(false);
  const [nextRunBusy, setNextRunBusy] = useState(false);

  /**
   * F5: draft attachments belong to the active session. A ref mirrors the state
   * so async upload callbacks can tell whether their session is still active.
   */
  const [drafts, setDrafts] = useState<DraftAttachment[]>([]);
  const draftsRef = useRef<DraftAttachment[]>([]);
  draftsRef.current = drafts;
  const activeSessionIdRef = useRef<string | null>(activeSession?.id ?? null);
  activeSessionIdRef.current = activeSession?.id ?? null;
  const draftCounter = useRef(0);

  /** F5: abort every in-flight upload and drop the drafts. */
  const clearDrafts = useCallback(() => {
    for (const draft of draftsRef.current) {
      if (draft.status === 'uploading') draft.abort?.();
    }
    setDrafts([]);
  }, []);

  // F5: switching sessions must never carry Session A's attachments into B.
  useEffect(() => {
    clearDrafts();
    setCompactNotice(null);
    setLiveAutoCompact(null);
    setLiveCitations([]);
    compactNotifiedRunRef.current = false;
  }, [activeSession?.id, clearDrafts]);

  const updateDraft = useCallback((localId: string, patch: Partial<DraftAttachment>) => {
    setDrafts((current) =>
      current.map((draft) => (draft.localId === localId ? { ...draft, ...patch } : draft)),
    );
  }, []);

  const startUpload = useCallback(
    (draft: DraftAttachment) => {
      const sessionId = activeSessionIdRef.current;
      if (!sessionId) return;

      const handle = uploadAttachment({
        sessionId,
        file: draft.file,
        onProgress: (progress) => {
          if (activeSessionIdRef.current !== sessionId) return;
          updateDraft(draft.localId, {
            progress,
            status: progress >= 100 ? 'processing' : 'uploading',
          });
        },
      });

      updateDraft(draft.localId, { abort: handle.abort });

      handle.promise
        .then((metadata) => {
          // A session switch in flight discards the late result.
          if (activeSessionIdRef.current !== sessionId) return;
          updateDraft(draft.localId, {
            status: 'ready',
            id: metadata.id,
            mediaType: metadata.media_type,
            metadata,
            progress: 100,
            abort: undefined,
          });
          // F6: make the metadata available to the feed card immediately, so a
          // just-sent attachment does not flash "unavailable" before the next
          // session refresh.
          setSessionAttachments((current) => [
            ...current.filter((entry) => entry.id !== metadata.id),
            metadata,
          ]);
          // VB-10: remember the design screenshot for the before/after preview.
          if (draft.purpose === 'design' && metadata.kind === 'image') {
            setDesignAttachmentId(metadata.id);
          }
        })
        .catch((caught: unknown) => {
          if (activeSessionIdRef.current !== sessionId) return;
          updateDraft(draft.localId, {
            status: 'error',
            error: uploadErrorMessage(caught),
            abort: undefined,
          });
        });
    },
    [setDesignAttachmentId, updateDraft],
  );

  const addFiles = useCallback(
    (files: File[], options?: { purpose?: 'design' }) => {
      if (!activeSessionIdRef.current || files.length === 0) return;

      const next: DraftAttachment[] = [];

      for (const file of files) {
        const existing = [...draftsRef.current, ...next];
        // VB-10: "Match this design" accepts images only; other attachments
        // keep the normal text/image validation.
        const validation =
          options?.purpose === 'design'
            ? validateMatchDesignFile(file, existing)
            : validateDraftFile(file, existing);

        draftCounter.current += 1;
        const localId = `draft-${draftCounter.current}`;

        if (validation.error) {
          next.push({
            localId,
            file,
            name: validation.name,
            size: file.size,
            kind: validation.kind,
            status: 'error',
            progress: 0,
            error: validation.error,
          });
          continue;
        }

        next.push({
          localId,
          file,
          name: validation.name,
          size: file.size,
          kind: validation.kind,
          status: 'uploading',
          progress: 0,
          ...(options?.purpose === 'design' && validation.kind === 'image'
            ? { purpose: 'design' as const }
            : {}),
        });
      }

      setDrafts((current) => [...current, ...next]);

      for (const draft of next) {
        if (draft.status === 'uploading') startUpload(draft);
      }
    },
    [startUpload],
  );

  const removeAttachment = useCallback(
    (localId: string) => {
      const target = draftsRef.current.find((draft) => draft.localId === localId);
      if (!target) return;

      if (target.status === 'uploading') target.abort?.();
      if (target.id) void deleteAttachment(target.id);
      if (target.id && target.id === designAttachmentId) setDesignAttachmentId(null);

      setDrafts((current) => current.filter((draft) => draft.localId !== localId));
    },
    [designAttachmentId, setDesignAttachmentId],
  );

  const retryAttachment = useCallback(
    (localId: string) => {
      const target = draftsRef.current.find((draft) => draft.localId === localId);
      if (!target) return;

      const validation =
        target.purpose === 'design'
          ? validateMatchDesignFile(
              target.file,
              draftsRef.current.filter((draft) => draft.localId !== localId),
            )
          : validateDraftFile(
              target.file,
              draftsRef.current.filter((draft) => draft.localId !== localId),
            );

      if (validation.error) {
        updateDraft(localId, { status: 'error', error: validation.error });
        return;
      }

      updateDraft(localId, { status: 'uploading', progress: 0, error: undefined, id: undefined });
      startUpload({ ...target, status: 'uploading', progress: 0, error: undefined, id: undefined });
    },
    [startUpload, updateDraft],
  );

  /**
   * The transport is built once, so per-request context is read from a ref that
   * always holds the latest selection.
   */
  /** VB-9: set for the next request only; Go forces read-only for explain turns. */
  const explainNextRef = useRef(false);
  const contextRef = useRef<{
    session_id: string;
    workspace_id: string | undefined;
    provider_id: string | null;
    model_id: string | null;
    mode: SessionMode;
    permission_mode: PermissionMode;
    reasoning_effort: ReasoningEffort;
    brief_review: boolean;
  }>({
    session_id: activeSession?.id ?? '',
    workspace_id: isChatMode ? undefined : (activeWorkspace?.id ?? ''),
    provider_id: selectedProvider?.id ?? null,
    model_id: selectedModelId,
    mode: isChatMode ? 'chat' : mode,
    permission_mode: isChatMode ? 'read_only' : confirmedPermissionRef.current,
    reasoning_effort: reasoningEffort,
    brief_review: activeSession?.kind === 'code' && preferences.briefReview,
  });

  contextRef.current = {
    session_id: activeSession?.id ?? '',
    workspace_id: isChatMode ? undefined : (activeWorkspace?.id ?? ''),
    provider_id: selectedProvider?.id ?? null,
    model_id: selectedModelId,
    mode: isChatMode ? 'chat' : mode,
    permission_mode: isChatMode ? 'read_only' : confirmedPermissionRef.current,
    reasoning_effort: reasoningEffort,
    brief_review: activeSession?.kind === 'code' && preferences.briefReview,
  };

  const transport = useMemo(
    () =>
      new DefaultChatTransport({
        // Desktop bootstrap (P0.5): absolute loopback URL + bearer token.
        api: apiUrl('/chat'),
        headers: authHeaders(),
        prepareSendMessagesRequest: ({ messages }) => {
          const explain = explainNextRef.current;
          explainNextRef.current = false;
          const skipPlanner = skipPlannerNextRef.current;
          skipPlannerNextRef.current = false;
          const { brief_review, ...base } = contextRef.current;
          return {
            body: {
              ...base,
              ...(explain ? { explain: true } : {}),
              ...(skipPlanner ? { skip_planner: true } : {}),
              ...(brief_review ? { brief_review: true } : {}),
              ...(contextRef.current.provider_id
                ? { provider_id: contextRef.current.provider_id }
                : {}),
              ...(contextRef.current.model_id ? { model_id: contextRef.current.model_id } : {}),
              messages,
            },
          };
        },
      }),
    [],
  );

  const { messages, sendMessage, status, stop } = useChat({
    transport,
    messages: initialMessages,
    onData: (part) => {
      const qEvent = readQuestionEvent(part as { type?: unknown; data?: unknown });
      if (qEvent) {
        setQuestionError(null);
        setPendingQuestion(qEvent);
        if (typeof document !== 'undefined' && !document.hasFocus()) {
          void notifyDesktop(
            'Question waiting',
            qEvent.questions[0]?.question ?? 'Mothership Vibe is waiting for your answer.',
          ).catch(() => {});
        }
        return;
      }
      const citation = readCitationPart(
        part as { type?: unknown; data?: unknown },
        `live-cit-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`,
      );
      if (citation) {
        let domain: string | undefined;
        try {
          domain = new URL(citation.url).hostname;
        } catch {
          domain = undefined;
        }
        setLiveCitations((current) => {
          if (current.some((item) => item.url === citation.url)) return current;
          return [
            ...current,
            {
              id: citation.id,
              title: citation.title,
              url: citation.url,
              ...(domain ? { domain } : {}),
            },
          ];
        });
        return;
      }
      const compact = readCompactEvent(part as { type?: unknown; data?: unknown });
      if (!compact) return;
      if (compact.event === 'auto_compacted') {
        setCompactNotice(null);
        setLiveAutoCompact(compact);
        compactNotifiedRunRef.current = true;
        toast.info(formatCompactNotice(compact));
        return;
      }
      setCompactNotice(compact);
      if (!compactNotifiedRunRef.current) {
        compactNotifiedRunRef.current = true;
        toast.info(formatCompactNotice(compact));
      }
    },
    onError: (caught) => {
      // A refused run (for example `/next` in Ask mode) carries the API error
      // envelope; show the sentence, not the JSON.
      const message = `Could not finish: ${readableRunError(caught)}`;

      // The toast is the single announcement; a second role="alert" with the
      // same text would double-announce to a screen reader.
      setError(null);
      setRunFailed(true);
      toast.error(message);

      // Never lose the user's prompt: restore it unless they already retyped.
      setInput((current) => (current.trim().length > 0 ? current : lastSubmittedRef.current));
    },
  });

  const streaming = status === 'streaming' || status === 'submitted';

  useEffect(() => {
    setActiveMessages(messages as UIMessage[]);
  }, [messages, setActiveMessages]);

  /**
   * G8 — sticky auto-scroll for the chat canvas, now carried by the beUI
   * `MessageScroller`: it pins the viewport to the live edge while the reader
   * is near the bottom, disengages on scroll-away and renders the jump-back
   * pill itself. We keep only a jump to the bottom when a prompt is submitted
   * (scrolling the viewport back into its follow zone re-engages the scroller).
   */
  const scrollContainerRef = useRef<HTMLDivElement>(null);

  const scrollToBottom = useCallback((behavior: ScrollBehavior = 'auto') => {
    const el = scrollContainerRef.current;
    if (!el) return;
    if (typeof el.scrollTo === 'function') {
      el.scrollTo({ top: el.scrollHeight, behavior });
    } else {
      el.scrollTop = el.scrollHeight;
    }
  }, []);

  // G8: prompt submission always re-engages follow and jumps to the live response.
  useEffect(() => {
    if (status !== 'submitted') return;
    scrollToBottom('auto');
  }, [status, scrollToBottom]);

  // P3.10 (PRD §5.1 A5): native desktop notification when a run settles, so
  // the user can work elsewhere while the agent runs. No-op outside Tauri.
  const notificationStatusRef = useRef(status);
  useEffect(() => {
    const previous = notificationStatusRef.current;
    notificationStatusRef.current = status;
    const wasActive = previous === 'streaming' || previous === 'submitted';
    const settled = status === 'ready' || status === 'error';
    if (!wasActive || !settled) return;
    void notifyRunComplete(activeSession?.title, status === 'error');
  }, [status, activeSession?.title]);

  // G8: height growth from streaming text, tool cards and the diff card is
  // followed by the MessageScroller's own ResizeObserver while pinned.

  useEffect(() => {
    setStreaming(streaming);
  }, [streaming, setStreaming]);

  useEffect(() => {
    return () => setStreaming(false);
  }, [setStreaming]);

  // Real throughput comes from SQLite once the run is recorded, not from a guess.
  useEffect(() => {
    if (status !== 'ready' && status !== 'error') return;
    if (!activeSession?.id) return;

    let cancelled = false;

    void (async () => {
      try {
        const detail = await api.sessions.get(activeSession.id);
        if (cancelled) return;
        // F6: a finished turn may have uploaded attachments; refresh the cards.
        setSessionAttachments(detail.attachments ?? []);
        // P2.10: the finished turn's pre-turn snapshot (turn diff card + Revert
        // this turn) is now recorded on its run row.
        setTurnSnapshots(turnSnapshotMap(detail.runs));
        const latest = detail.runs[0] as { tokens_per_sec?: number } | undefined;
        if (typeof latest?.tokens_per_sec === 'number') {
          setTokensPerSecond(latest.tokens_per_sec);
        }

        // A finished run may have edited files, spent tokens, and named the
        // session from its first prompt, so the sidebar, review card, PLAN.md
        // queue and telemetry drawer all need fresh data. Chat Mode has no
        // repository diff.
        await Promise.all([
          ...(isChatMode ? [] : [refreshDiff(), refreshPlan()]),
          refreshTelemetry(),
          refreshSessions(),
          refreshSessionQuestions(activeSession.id),
        ]);
        if (cancelled) return;

        // P4.4: a `/next` turn that finished successfully checks its slice's
        // box (POST /automations/next/complete) and refreshes the queue so the
        // inspector shows the following slice. A failed turn leaves it open.
        const pending = pendingNextRef.current;
        if (pending && pending.sessionId === activeSession.id) {
          pendingNextRef.current = null;
          if (status === 'ready') {
            try {
              await api.automations.complete(
                pending.workspaceId,
                pending.line,
                detail.runs[0]?.id ?? null,
              );
              if (!cancelled) toast.success(`Checked off: ${pending.title}`);
            } catch (caught) {
              // A 409 means the box was already checked — the goal is met.
              const alreadyChecked = caught instanceof ApiClientError && caught.status === 409;
              if (!alreadyChecked && !cancelled) {
                toast.error(
                  caught instanceof Error && caught.message.trim().length > 0
                    ? `The turn finished, but the PLAN.md box could not be checked: ${caught.message}`
                    : 'The turn finished, but the PLAN.md box could not be checked.',
                );
              }
            }
            if (!cancelled) await refreshPlan();
          }
        }
      } catch {
        // Telemetry is advisory; a failed refresh must not disturb the thread.
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [
    status,
    activeSession?.id,
    isChatMode,
    setTokensPerSecond,
    refreshDiff,
    refreshTelemetry,
    refreshPlan,
    refreshSessions,
  ]);

  // P2.10: after a turn is reverted, mark its snapshot reverted in place and
  // refresh the workspace diff so Changed files reflects the restored tree.
  const handleTurnReverted = useCallback(
    (result: RevertTurnResult): void => {
      setTurnSnapshots((current) => {
        let changed = false;
        const next: Record<string, TurnSnapshotInfo> = { ...current };
        for (const [runId, info] of Object.entries(next)) {
          if (info.turnSnapshotId === result.turn_snapshot_id) {
            next[runId] = { ...info, revertedAt: result.reverted_at };
            changed = true;
          }
        }
        return changed ? next : current;
      });
      if (!isChatMode) void refreshDiff();
    },
    [isChatMode, refreshDiff],
  );

  const handleCompact = useCallback(async (): Promise<void> => {
    if (compacting || !activeSession) return;
    setCompacting(true);
    try {
      const created = await compactSession(activeSession.id);
      setCompactNotice(null);
      compactNotifiedRunRef.current = false;
      toast.success(`Compacted — continuing in ${created.title}`);
    } catch (caught) {
      toast.error(
        caught instanceof Error ? caught.message : 'Could not summarize this conversation.',
      );
    } finally {
      setCompacting(false);
    }
  }, [activeSession, compacting, compactSession]);

  /** Send one prompt through `useChat` (shared by normal turns and `/next`). */
  const sendPrompt = useCallback(
    (prompt: string, parts: UIMessage['parts']) => {
      setError(null);
      setRunFailed(false);
      setLiveAutoCompact(null);
      setLiveCitations([]);
      compactNotifiedRunRef.current = false;
      lastSubmittedRef.current = prompt;
      setInput('');
      // G8: sending a prompt always jumps to the live response; the Message
      // Scroller re-engages follow as the viewport lands at the bottom.
      scrollToBottom('auto');
      void sendMessage({ parts } as never);
    },
    [sendMessage, scrollToBottom],
  );

  /**
   * VB-9: send one explanation turn with `explain: true`. Go forces the turn
   * to read-only permissions and adds the beginner explanation guidance.
   */
  const sendExplainPrompt = useCallback(
    (prompt: string) => {
      explainNextRef.current = true;
      setDrafts([]);
      sendPrompt(prompt, [{ type: 'text', text: prompt }]);
    },
    [sendPrompt],
  );

  /**
   * P4.4 — `Run /next`: ask Go for the next unchecked PLAN.md slice
   * (POST /automations/next), send its bounded prompt context as the turn's
   * prompt, and remember the slice so the completion effect can check its box
   * after the turn succeeds. Errors are shown inline and as a toast; nothing is
   * sent when there is no runnable slice.
   */
  const runNextSlice = useCallback(async () => {
    if (!activeSession || !activeWorkspace || nextRunBusyRef.current) return;
    nextRunBusyRef.current = true;
    setNextRunBusy(true);
    try {
      const result = await api.automations.next(activeWorkspace.id);
      if (!result.has_plan_md) {
        const message = 'No PLAN.md found in the project root, so there is no next task to run.';
        setError(message);
        toast.info(message);
        void refreshPlan();
        return;
      }
      if (!result.slice) {
        const message = 'Every PLAN.md task is already complete — nothing to run.';
        setError(message);
        toast.info(message);
        void refreshPlan();
        return;
      }
      const prompt = nextRunPrompt(result);
      if (!prompt) {
        setError('Could not build the /next prompt from PLAN.md.');
        return;
      }
      pendingNextRef.current = {
        sessionId: activeSession.id,
        workspaceId: activeWorkspace.id,
        line: result.slice.line,
        title: result.slice.title,
      };
      // The draft list is cleared once submitted; the server owns the ids.
      setDrafts([]);
      sendPrompt(prompt, [{ type: 'text', text: prompt }]);
    } catch (caught) {
      pendingNextRef.current = null;
      const message =
        caught instanceof Error && caught.message.trim().length > 0
          ? caught.message
          : 'Could not load the next PLAN.md slice.';
      setError(message);
      toast.error(message);
    } finally {
      nextRunBusyRef.current = false;
      setNextRunBusy(false);
    }
  }, [activeSession, activeWorkspace, refreshPlan, sendPrompt]);

  /**
   * P5.7 — launch a Force run from the composer (Force mode or `/force <goal>`).
   * The launch error is shown inline in the composer (and as a toast by the
   * store); the goal stays in the composer until the run is accepted.
   */
  const launchForce = useCallback(
    async (goal: string): Promise<void> => {
      if (!activeWorkspace) {
        setError('Open a folder to launch a Force run.');
        return;
      }
      const reason = forceLaunchDisabledReason(activeWorkspace);
      if (reason) {
        setError(reason);
        return;
      }
      if (!selectedProvider || !selectedModelId) {
        setError('Add a provider to launch a Force run.');
        return;
      }
      setError(null);
      setRunFailed(false);
      const codeSession = activeSession?.kind === 'code' ? activeSession : null;
      const brief = codeSession ? latestBriefFromMessages(messages) : null;
      try {
        await force.launch({
          workspace_id: activeWorkspace.id,
          goal,
          worker_count: clampWorkerCount(forceWorkerCount),
          max_turns_per_worker: clampMaxTurns(forceMaxTurns),
          wall_clock_seconds: force.defaults.wallClockSeconds,
          provider_id: selectedProvider.id,
          model_id: selectedModelId,
          ...(codeSession ? { session_id: codeSession.id } : {}),
          ...(codeSession?.model_roles ? { model_roles: codeSession.model_roles } : {}),
          ...(brief ? { brief } : {}),
        });
        setInput('');
        setDrafts([]);
      } catch (caught) {
        setError(forceErrorMessage(caught, 'Could not launch the Force run.'));
      }
    },
    [activeSession, activeWorkspace, force, forceMaxTurns, forceWorkerCount, messages, selectedModelId, selectedProvider],
  );

  const submit = useCallback(
    (text: string) => {
      /**
       * D1: the guard lives here so the composer, the Files drawer's Execute,
       * a queued prompt and a quick-start action are all covered. A blocked
       * submission is reported and dropped — never replayed once the pending
       * update settles.
       */
      const attachmentPending = attachmentsBlockReason(draftsRef.current);
      const attachmentParts = readyAttachmentParts(draftsRef.current);
      // VB-9: `/explain <file|error|text>` sends a read-only explanation turn.
      const explainCommand = parseExplainCommand(text);
      if (explainCommand) {
        if (!explainCommand.target) {
          setInput('/explain ');
          window.requestAnimationFrame(() => {
            document.getElementById('composer-input')?.focus();
          });
          return;
        }
        const explainPrompt = buildExplainCommandPrompt(explainCommand.target, activeSession?.kind);
        if (explainPrompt) sendExplainPrompt(explainPrompt);
        return;
      }
      // Phase 9 MR-3/MR-5: `/direct <request>` bypasses the planner for this turn.
      const directCommand =
        !isChatMode && activeSession?.kind === 'code' && mode !== 'force'
          ? parseDirectCommand(text)
          : null;
      if (directCommand) {
        if (!directCommand.target) {
          setInput('/direct ');
          window.requestAnimationFrame(() => {
            document.getElementById('composer-input')?.focus();
          });
          return;
        }
        const directShellError = shellSubmissionError(directCommand.target, shell);
        if (directShellError) {
          setError(directShellError);
          return;
        }
        const directAttempt = runSubmission(
          directCommand.target,
          {
            hasSession: Boolean(activeSession),
            hasProvider: Boolean(selectedProvider && selectedModelId),
            permissionPending,
            attachmentPending,
          },
          (prompt) => {
            skipPlannerNextRef.current = true;
            const textPart = prompt.length > 0 ? [{ type: 'text' as const, text: prompt }] : [];
            const parts = [...textPart, ...attachmentParts];
            setDrafts([]);
            sendPrompt(prompt, parts);
          },
        );
        if (!directAttempt.sent) {
          setError(directAttempt.reason);
          return;
        }
        return;
      }
      // P5.7: Force mode (or `/force <goal>`) launches a multi-agent run.
      const forceGoal = isChatMode ? null : forceGoalFromInput(mode, text);
      if (forceGoal !== null) {
        if (forceGoal.length === 0) {
          setError('Describe the goal for the Force run.');
          return;
        }
        void launchForce(forceGoal);
        return;
      }
      // P4.4: `Run /next` mode or the `/next` command starts the next slice.
      const wantsNext = shouldRunNext(mode, text, isChatMode);
      const hasContent = text.trim().length > 0 || attachmentParts.length > 0;

      if (!wantsNext && !hasContent) return;

      const shellError = isChatMode ? null : shellSubmissionError(text, shell);
      if (shellError) {
        setError(shellError);
        return;
      }

      const attempt = runSubmission(
        text,
        {
          hasSession: Boolean(activeSession),
          hasProvider: Boolean(selectedProvider && selectedModelId),
          permissionPending,
          attachmentPending,
        },
        (prompt) => {
          if (wantsNext) {
            void runNextSlice();
            return;
          }
          const textPart = prompt.length > 0 ? [{ type: 'text' as const, text: prompt }] : [];
          const parts = [...textPart, ...attachmentParts];
          // The draft list is cleared once submitted; the server owns the ids.
          setDrafts([]);
          sendPrompt(prompt, parts);
        },
      );

      if (!attempt.sent) {
        setError(attempt.reason);
        return;
      }
    },
    [
      activeSession,
      selectedProvider,
      selectedModelId,
      permissionPending,
      isChatMode,
      mode,
      sendPrompt,
      sendExplainPrompt,
      runNextSlice,
      launchForce,
      shell,
    ],
  );

  /**
   * A6: the inspector Files panel's Execute button submits the run. It used
   * to fill the composer and wait for a second click.
   */
  useEffect(() => {
    if (!queuedPrompt) return;
    const prompt = queuedPrompt;
    // A queued action belongs to the session that created it; never execute it
    // in another session after a switch.
    if (queuedPromptSessionId !== (activeSession?.id ?? null)) {
      setQueuedPrompt(null);
      return;
    }
    setQueuedPrompt(null);
    if (prompt.startsWith('@')) {
      setInput((current) => {
        if (current.trim().length === 0) return prompt;
        return current.endsWith(' ') ? `${current}${prompt}` : `${current} ${prompt}`;
      });
      return;
    }
    submit(prompt);
  }, [queuedPrompt, queuedPromptSessionId, activeSession?.id, setQueuedPrompt, submit]);

  /** VB-9: "Explain this" queued from a file, error or diff action. */
  useEffect(() => {
    if (!queuedExplainPrompt) return;
    const prompt = queuedExplainPrompt;
    if (queuedExplainSessionId !== (activeSession?.id ?? null)) {
      setQueuedExplainPrompt(null);
      return;
    }
    setQueuedExplainPrompt(null);
    sendExplainPrompt(prompt);
  }, [
    queuedExplainPrompt,
    queuedExplainSessionId,
    activeSession?.id,
    setQueuedExplainPrompt,
    sendExplainPrompt,
  ]);

  /**
   * Fork the conversation from a reply (docs/API.md §6.17): the server copies
   * everything up to that message into a new session; we then open it.
   */
  const forkFromMessage = useCallback(
    async (cut: { message_id?: string; message_index?: number }): Promise<void> => {
      const sourceId = activeSession?.id;
      if (!sourceId) return;
      try {
        const forked = await api.sessions.fork(sourceId, cut);
        toast.success(`Forked into “${forked.title}”`);
        await refreshSessions();
        selectSession(forked.id);
      } catch (caught) {
        toast.error(caught instanceof Error ? caught.message : 'Could not fork this conversation.');
      }
    },
    [activeSession?.id, refreshSessions, selectSession],
  );

  const disabled = !activeSession || !selectedProvider || !selectedModelId || permissionPending;

  // VB-2: the session's current plan — refetched after every card action so
  // the override card shows approved/rejected/new-version state live.
  const [currentPlan, setCurrentPlan] = useState<PlanDto | null>(null);
  const refreshCurrentPlan = useCallback(() => {
    const sessionId = activeSession?.id;
    if (!sessionId) return;
    void api.sessions
      .plan(sessionId)
      .then((plan) => setCurrentPlan(plan ?? null))
      .catch(() => setCurrentPlan(null));
  }, [activeSession?.id]);
  /**
   * VB-4: after a Vibe plan is approved, start a build turn that writes
   * PLAN.md in the /next format. The mode ref is updated immediately so the
   * very next streamed request is a build turn, not the plan-mode read-only turn.
   */
  const startPlanMdTurn = useCallback(() => {
    setMode('build');
    contextRef.current = { ...contextRef.current, mode: 'build' };
    const prompt = buildPlanMdPrompt();
    setDrafts([]);
    sendPrompt(prompt, [{ type: 'text', text: prompt }]);
  }, [sendPrompt]);

  /** VB-0: approve the plan and move the guided flow to Build. */
  const approveVibePlan = useCallback(async (): Promise<void> => {
    if (!activeSession || activeSession.kind !== 'vibe') return;
    if (!activeSession.plan_approved_at && currentPlan?.status !== 'proposed') return;
    try {
      const approved = await api.sessions.planApprove(activeSession.id);
      await refreshSessions();
      refreshCurrentPlan();
      setMode('build');
      toast.success('Plan approved — building now.');
      startPlanMdTurn();
      void approved;
    } catch (caught) {
      toast.error(caught instanceof Error ? caught.message : 'Could not approve the plan.');
    }
  }, [activeSession, currentPlan?.status, refreshSessions, refreshCurrentPlan, startPlanMdTurn]);

  useEffect(() => {
    setCurrentPlan(null);
    refreshCurrentPlan();
  }, [activeSession?.id, refreshCurrentPlan]);

  // VB-4: load PLAN.md progress whenever a Vibe session opens.
  useEffect(() => {
    if (!activeWorkspace?.id || isChatMode || !isVibeMode) return;
    void refreshPlan();
  }, [activeWorkspace?.id, isChatMode, isVibeMode, activeSession?.id, refreshPlan]);

  /** VB-2: PlanCard actions — Go owns every decision (docs/API.md §6.20). */
  const handlePlanAction = useCallback(
    (
      action: 'approve' | 'reject' | 'edit' | 'ask' | 'progress',
      planId: string,
      steps?: PlanStepDto[],
      question?: string,
      stepId?: string,
      done?: boolean,
    ): void => {
      const sessionId = activeSession?.id;
      if (!sessionId) return;
      if (action === 'approve') {
        void api.sessions
          .planApprove(sessionId, planId)
          .then(async () => {
            toast.success('Plan approved — building now.');
            refreshCurrentPlan();
            await refreshSessions();
            // VB-4: after approval in Vibe mode, let the agent write PLAN.md.
            if (activeSession?.kind === 'vibe') startPlanMdTurn();
          })
          .catch((caught) => {
            toast.error(caught instanceof Error ? caught.message : 'Could not approve the plan.');
          });
        return;
      }
      if (action === 'reject') {
        void api.sessions
          .planReject(sessionId, planId)
          .then(() => {
            toast.success('Plan rejected — nothing was changed.');
            refreshCurrentPlan();
          })
          .catch((caught) => {
            toast.error(caught instanceof Error ? caught.message : 'Could not reject the plan.');
          });
        return;
      }
      if (action === 'edit' && steps) {
        void api.sessions
          .planEdit(sessionId, { plan_id: planId, steps })
          .then(() => {
            toast.success('Plan updated — a new version is ready to approve.');
            refreshCurrentPlan();
          })
          .catch((caught) => {
            toast.error(caught instanceof Error ? caught.message : 'Could not save the plan edit.');
          });
        return;
      }
      if (action === 'ask' && question) {
        // A question becomes the next prompt — the guided flow continues.
        setInput(question);
        window.requestAnimationFrame(() => {
          document.getElementById('composer-input')?.focus();
        });
        return;
      }
      if (action === 'progress' && stepId !== undefined) {
        void api.sessions
          .plan(sessionId)
          .then((plan) => {
            if (!plan) return;
            const current = new Set(plan.done_steps);
            const nextDone = new Set(current);
            if (done) nextDone.add(stepId);
            else nextDone.delete(stepId);
            refreshCurrentPlan();
            return api.sessions.planProgress(sessionId, planId, [...nextDone]);
          })
          .catch((caught) => {
            toast.error(caught instanceof Error ? caught.message : 'Could not save the step.');
          });
      }
    },
    [activeSession?.id, activeSession?.kind, refreshSessions, startPlanMdTurn],
  );

  /** VB-0: "Open in Code mode" — vibe → code in place, history kept. */
  const openInCodeMode = useCallback(async (): Promise<void> => {
    if (!activeSession || activeSession.kind !== 'vibe') return;
    const converted = await convertVibeToCode(activeSession.id);
    if (converted) toast.success('Opened in Code mode — history and checkpoints kept.');
  }, [activeSession, convertVibeToCode]);

  /**
   * VB-5: Ship checklist Commit — creates the reviewed commit through the PR
   * route; Go blocks high-severity secrets unless ShipChecklist passes the
   * typed confirmation phrase.
   */
  const commitShip = useCallback(
    async (overrideConfirmation?: string): Promise<void> => {
      if (!activeWorkspace || !activeSession) return;
      const result = await refreshDiff();
      const snapshotId = result.diff?.snapshot_id ?? diff?.snapshot_id ?? null;
      if (!snapshotId) {
        throw new Error('There are no changes to commit.');
      }
      try {
        // VB-7 Save and share: Go derives the plain title/body/commit message
        // from the latest VB-1 summary; the VB-5 safety gate still applies.
        await api.workspaces.createPr(activeWorkspace.id, {
          snapshot_id: snapshotId,
          session_id: activeSession.id,
          ...(overrideConfirmation ? { override_confirmation: overrideConfirmation } : {}),
        });
        toast.success('Saved and shared — pull request opened.');
        await refreshDiff();
      } catch (caught) {
        throw new Error(
          caught instanceof ApiClientError ? caught.message : 'Could not save and share.',
        );
      }
    },
    [activeWorkspace, activeSession, refreshDiff, diff?.snapshot_id],
  );

  // C3: a non-git Vibe folder is offered `git init` — once per session visit,
  // only on the offer button's consent (Go runs it, never the UI).
  const [gitOfferDismissed, setGitOfferDismissed] = useState(false);
  const [gitInitBusy, setGitInitBusy] = useState(false);
  useEffect(() => {
    setGitOfferDismissed(false);
  }, [activeWorkspace?.id]);
  const gitOffer = useMemo(() => {
    if (!isVibeMode || !activeWorkspace || activeWorkspace.is_git_repo) return null;
    if (gitOfferDismissed) return null;
    return {
      workspaceName: activeWorkspace.name,
      busy: gitInitBusy,
      onInit: () => {
        if (gitInitBusy) return;
        setGitInitBusy(true);
        api.workspaces
          .gitInit(activeWorkspace.id)
          .then(() => {
            toast.success('Git repository initialized — snapshots and checkpoints are on.');
            void refreshWorkspaces();
          })
          .catch((caught) => {
            toast.error(caught instanceof Error ? caught.message : 'Could not initialize git.');
            // A stale row (the folder is already a repo) clears the offer.
            void refreshWorkspaces();
          })
          .finally(() => setGitInitBusy(false));
      },
      onDismiss: () => setGitOfferDismissed(true),
    };
  }, [isVibeMode, activeWorkspace, gitOfferDismissed, gitInitBusy, refreshWorkspaces]);

  return (
    <>
      <div className="flex min-h-0 min-w-0 flex-1 overflow-hidden @max-2xl/canvas:flex-col">
        {isVibeMode ? (
          <div className="flex min-h-0 shrink-0 flex-col @max-2xl/canvas:max-h-[55%]">
            <button
              type="button"
              className="shrink-0 border-b border-border px-4 py-2 text-start text-ui text-primary-text @2xl/canvas:hidden"
              aria-expanded={stepsOpen}
              aria-controls="vibe-steps"
              onClick={() => setStepsOpen((open) => !open)}
            >
              {stepsOpen ? 'Hide project steps' : 'Show project steps'}
            </button>
            <div id="vibe-steps" className={cn('min-h-0 overflow-y-auto overscroll-contain', !stepsOpen && '@max-2xl/canvas:hidden')}>
              <VibeShell
                step={currentVibeStep({
                  hasMessages: messages.length > 0,
                  mode: activeSession?.mode ?? 'plan',
                  planApproved: Boolean(activeSession?.plan_approved_at),
                })}
                planApproved={Boolean(activeSession?.plan_approved_at)}
                canApprovePlan={currentPlan?.status === 'proposed'}
                streaming={streaming}
                onApprovePlan={() => void approveVibePlan()}
                onOpenInCode={() => void openInCodeMode()}
                previewActive={inspectorOpen && inspectorTab === 'preview'}
                onOpenPreview={() => openInspector('preview')}
                showDetails={showToolDetails}
                onShowDetailsChange={setShowToolDetails}
                gitOffer={gitOffer}
                className="w-60 shrink-0 border-e border-border p-3 @max-2xl/canvas:w-full @max-2xl/canvas:border-e-0 @max-2xl/canvas:border-b"
              >
                {plan?.has_plan_md ? (
                  <PlanProgress
                    plan={plan}
                    streaming={streaming}
                    busy={nextRunBusy}
                    disabledReason={
                      !activeSession?.plan_approved_at
                        ? 'Approve the plan before building the next step.'
                        : activeWorkspace && !activeWorkspace.is_git_repo
                          ? 'Set up git first so every finished step gets a checkpoint.'
                          : null
                    }
                    onBuildNext={() => void runNextSlice()}
                  />
                ) : null}
                {activeWorkspace && activeWorkspace.is_git_repo ? (
                  <div className="mt-3 border-t border-border pt-3">
                    <ShipChecklist
                      workspaceId={activeWorkspace.id}
                      refreshKey={diff?.snapshot_id ?? 'clean'}
                      disabled={disabled || streaming}
                      workspaceName={activeWorkspace.name}
                      hasGitHubToken={activeWorkspace.has_pat}
                      onFixIt={(prompt) => {
                        setQueuedPrompt(prompt);
                        toast.success('Fix requested — sent to the agent.');
                      }}
                      onGitHubConnected={() => {
                        void refreshWorkspaces();
                        toast.success('GitHub connected — ready to save and share.');
                      }}
                      onCommit={commitShip}
                    />
                  </div>
                ) : null}
              </VibeShell>
            </div>
          </div>
        ) : null}
        <MessageScroller
          viewportRef={scrollContainerRef}
          followOutput
          busy={streaming}
          label="Agent conversation"
          jumpButton
          navigation="rail"
          navigationLabel="Message navigation"
          className="min-h-0 min-w-0 flex-1"
          viewportClassName="min-h-0 min-w-0 w-full flex-1"
        >
          {isVibeMode && messages.length === 0 ? (
            <IdeaStart
              workspaceName={activeWorkspace?.name}
              disabled={disabled}
              streaming={streaming}
              onSubmit={submit}
            />
          ) : (
            <AgentFeed
              messages={messages as UIMessage[]}
              status={status}
              onQuickStart={disabled ? undefined : submit}
              disabled={disabled || streaming}
              attachments={sessionAttachments}
              shellAvailable={shell.available}
              shellLabel={shell.label}
              chatMode={isChatMode}
              onSendToDocument={isChatMode ? onSendToDocument : undefined}
              workspaceId={isChatMode ? null : (activeWorkspace?.id ?? null)}
              turnSnapshots={turnSnapshots}
              onTurnReverted={handleTurnReverted}
              liveCitations={streaming ? liveCitations : []}
              liveAutoCompact={streaming ? liveAutoCompact : null}
              onForkMessage={(cut) => void forkFromMessage(cut)}
              onPlanAction={handlePlanAction}
              onContinue={() => submit(buildContinuePrompt())}
              onExplain={setQueuedExplainPrompt}
              onApproveBrief={() => submit('Approved — continue with this reviewed Brief.')}
              planOverride={currentPlan}
              vibeMode={isVibeMode}
              showToolDetails={showToolDetails}
            />
          )}

          {!isChatMode ? (
            <div
              className={cn(
                'mx-auto flex w-full flex-col gap-4 px-6 pb-4 sm:px-8',
                CANVAS_MAX_WIDTH,
              )}
            >
              <ForceSummaryCard />
            </div>
          ) : null}
        </MessageScroller>
      </div>

      <div className="max-h-[65dvh] shrink-0 overflow-y-auto overscroll-contain">
        {isVibeMode && currentPlan ? (
          <div className={cn('mx-auto max-h-[28dvh] w-full overflow-y-auto overscroll-contain px-6 pb-2 sm:px-8', CANVAS_MAX_WIDTH)}>
            <PlanCard
              plan={currentPlan}
              streaming={streaming}
              onApprove={() => handlePlanAction('approve', currentPlan.id)}
              onReject={() => handlePlanAction('reject', currentPlan.id)}
              onSaveEdit={(steps) => handlePlanAction('edit', currentPlan.id, steps)}
              onAsk={(question) => handlePlanAction('ask', currentPlan.id, undefined, question)}
              onToggleStep={(stepId, stepDone) =>
                handlePlanAction('progress', currentPlan.id, undefined, undefined, stepId, stepDone)
              }
            />
          </div>
        ) : null}

        {compactNotice?.event === 'compact_recommended' ? (
          <div
            role="status"
            className={cn(
              'mx-auto mb-2 flex w-full items-center gap-3 px-6 sm:px-8',
              CANVAS_MAX_WIDTH,
            )}
          >
            <div className="flex w-full items-center justify-between gap-3 rounded-lg border border-warning-border bg-warning-bg px-3 py-2">
              <div className="flex min-w-0 items-center gap-2 text-ui text-warning-text">
                <AlertTriangle className="size-4 shrink-0" aria-hidden="true" />
                <span className="truncate" title={formatCompactNotice(compactNotice)}>
                  {formatCompactNotice(compactNotice)}
                </span>
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={compacting || streaming}
                  onClick={() => void handleCompact()}
                >
                  {compacting ? 'Summarizing…' : 'Compact'}
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label="Dismiss context warning"
                  onClick={() => setCompactNotice(null)}
                >
                  <Close className="size-4" aria-hidden="true" />
                </Button>
              </div>
            </div>
          </div>
        ) : null}

        {pendingQuestion ? (
          <div className={cn('mx-auto mb-2 w-full px-6 sm:px-8', CANVAS_MAX_WIDTH)}>
            <QuestionCard
              question={pendingQuestion}
              busy={questionBusy}
              error={questionError}
              onSubmit={(answers: QuestionAnswerItem[]) => {
                if (questionBusy) return;
                setQuestionBusy(true);
                setQuestionError(null);
                void api.questions
                  .answer(pendingQuestion.question_id, { answers })
                  .then((res) => {
                    setPendingQuestion(null);
                    void refreshSessionQuestions(activeSession?.id);
                    if (!res.resumed && res.continuation_prompt) {
                      submit(res.continuation_prompt);
                    }
                  })
                  .catch((caught: unknown) => {
                    setQuestionError(
                      caught instanceof ApiClientError
                        ? caught.message
                        : 'Could not send your answer. Please try again.',
                    );
                  })
                  .finally(() => setQuestionBusy(false));
              }}
              onSkip={() => {
                if (questionBusy) return;
                setQuestionBusy(true);
                setQuestionError(null);
                void api.questions
                  .answer(pendingQuestion.question_id, { skipped: true })
                  .then((res) => {
                    setPendingQuestion(null);
                    void refreshSessionQuestions(activeSession?.id);
                    if (!res.resumed && res.continuation_prompt) {
                      submit(res.continuation_prompt);
                    }
                  })
                  .catch((caught: unknown) => {
                    setQuestionError(
                      caught instanceof ApiClientError
                        ? caught.message
                        : 'Could not skip this question. Please try again.',
                    );
                  })
                  .finally(() => setQuestionBusy(false));
              }}
            />
          </div>
        ) : null}

        <FloatingComposer
          value={input}
          onChange={setInput}
          onSubmit={(text) => {
            if (pendingQuestion) setPendingQuestion(null);
            submit(text);
          }}
          onStop={() => {
            setPendingQuestion(null);
            stop();
          }}
          streaming={streaming}
          disabled={disabled}
          mode={mode}
          onModeChange={setMode}
          chatMode={isChatMode}
          vibeMode={isVibeMode}
          hasPlanMd={hasPlanMd}
          permissionMode={permissionMode}
          onPermissionChange={changePermissionMode}
          permissionDisabled={permissionPending}
          reasoningEffort={reasoningEffort}
          providerLabel={selectedProvider?.name ?? 'No AI provider'}
          providerNeedsKey={selectedProvider ? isProviderKeyMissing(selectedProvider) : false}
          modelLabel={selectedModelId?.split('/').pop() ?? '—'}
          rolePresetLabel={activeSession?.kind === 'code' ? roleSummaryLabel(activeSession.model_roles) : null}
          onOpenProviderModal={(trigger) => openProviderModal(trigger)}
          workspaceId={activeWorkspace?.id ?? null}
          runCommandEnabled={system ? system.run_command_enabled : null}
          onOpenFilesDrawer={() => openInspector('files')}
          onNewSession={() => {
            void (isChatMode ? createChatSession() : createSession());
          }}
          onCompact={() => void handleCompact()}
          compacting={compacting}
          error={error}
          failed={runFailed}
          drafts={drafts}
          onAddFiles={addFiles}
          onRemoveAttachment={removeAttachment}
          onRetryAttachment={retryAttachment}
          force={{
            workerCount: forceWorkerCount,
            onWorkerCountChange: (value) => {
              forceWorkerTouchedRef.current = true;
              setForceWorkerCount(clampWorkerCount(value));
            },
            maxTurns: forceMaxTurns,
            onMaxTurnsChange: (value) => setForceMaxTurns(clampMaxTurns(value)),
            wallClockSeconds: force.defaults.wallClockSeconds,
            maxWorkers: force.defaults.maxWorkers,
            disabledReason: isChatMode
              ? null
              : (forceLaunchDisabledReason(activeWorkspace) ??
                (!selectedProvider || !selectedModelId
                  ? 'Add a provider to launch a Force run.'
                  : null)),
            launching: force.launching,
          }}
        />
      </div>

      <VibeWelcomeDialog open={vibeWelcomeOpen} onOpenChange={setVibeWelcomeOpen} />
    </>
  );
}
