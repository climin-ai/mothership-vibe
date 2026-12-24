import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import type { UIMessage } from 'ai';
import type {
  ModelRoles,
  PermissionMode,
  ProviderDto,
  ReasoningEffort,
  SessionDto,
  SessionMode,
} from '@mothership/shared';
import { ApiClientError, api, collectPaginated } from '@/lib/api';
import type { DecisionEntryDto, QuestionEventData } from '@/lib/question-cards';
import { persistModelSelection } from '@/lib/model-selection';
import { getPreferences } from '@/lib/preferences';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * Providers, sessions and the active model selection (docs/API.md §3.4).
 *
 * Kept separate from `workspace-store` so the shell state stays about layout and
 * this stays about server data. Sessions are scoped to the active workspace tab.
 */
interface SessionStoreValue {
  providers: ProviderDto[];
  sessions: SessionDto[];
  codeSessions: SessionDto[];
  chatSessions: SessionDto[];
  activeSession: SessionDto | null;
  activeMessages: UIMessage[];
  setActiveMessages: (messages: UIMessage[]) => void;
  sessionsLoading: boolean;
  providersLoading: boolean;
  error: string | null;
  sessionQuery: string;
  selectedProvider: ProviderDto | null;
  selectedModelId: string | null;
  reasoningEffort: ReasoningEffort;
  providerModalOpen: boolean;
  /** Element that opened the provider modal, so focus can return on close. */
  providerModalTrigger: HTMLElement | null;
  /** Live throughput from the latest completed run, read back from SQLite. */
  tokensPerSecond: number;
  /** Effective composer mode/permission for the mounted canvas, so the shell status stays in sync. */
  liveMode: SessionMode | null;
  livePermissionMode: PermissionMode | null;
  setLiveMode: (mode: SessionMode | null) => void;
  setLivePermissionMode: (mode: PermissionMode | null) => void;
  /** VB-11: pending ask_user question and session decisions log. */
  pendingQuestion: QuestionEventData | null;
  setPendingQuestion: (question: QuestionEventData | null) => void;
  sessionDecisions: DecisionEntryDto[];
  refreshSessionQuestions: (sessionId?: string | null) => Promise<void>;
  /** G5: live streaming state for the bottom IDE status bar. */
  streaming: boolean;
  setStreaming: (value: boolean) => void;
  /** Prompt handed over by a drawer (the /next button) for the composer to send. */
  queuedPrompt: string | null;
  /** Session that created the queued prompt, so it cannot run in another session. */
  queuedPromptSessionId: string | null;
  setQueuedPrompt: (prompt: string | null) => void;
  /** VB-9: "Explain this" prompt queued from a file, error or diff action. */
  queuedExplainPrompt: string | null;
  queuedExplainSessionId: string | null;
  setQueuedExplainPrompt: (prompt: string | null) => void;
  /** VB-10: the attached design screenshot for the before/after preview comparison. */
  designAttachmentId: string | null;
  setDesignAttachmentId: (id: string | null) => void;
  setSessionQuery: (query: string) => void;
  setProviderModalOpen: (open: boolean) => void;
  openProviderModal: (trigger?: HTMLElement | null) => void;
  setReasoningEffort: (effort: ReasoningEffort) => void;
  setTokensPerSecond: (value: number) => void;
  selectModel: (providerId: string, modelId: string) => void;
  /** Make a provider active using its default model (e.g. after "Set default"). */
  selectProvider: (providerId: string) => void;
  /** R2: persist provider default + active-session selection across reloads. */
  persistSelection: (providerId: string, modelId: string, effort: ReasoningEffort) => Promise<void>;
  selectSession: (sessionId: string | null) => void;
  /**
   * P3.9: open a session by id from a message-search hit; loads the session
   * when it is not in the sidebar list yet.
   */
  openSessionById: (sessionId: string) => Promise<void>;
  refreshSessions: () => Promise<void>;
  refreshProviders: () => Promise<void>;
  /** Open session tabs (DESIGN.md §5.6); closing a tab is non-destructive. */
  openTabIds: string[];
  closeSessionTab: (sessionId: string) => void;
  createSession: (workspaceIdOverride?: string) => Promise<SessionDto | null>;
  createVibeSession: (workspaceIdOverride?: string) => Promise<SessionDto | null>;
  convertVibeToCode: (sessionId: string) => Promise<SessionDto | null>;
  createChatSession: (initialPrompt?: string) => Promise<SessionDto | null>;
  compactSession: (sessionId?: string | null) => Promise<SessionDto>;
  renameSession: (sessionId: string, title: string) => Promise<void>;
  /** Phase 9 MR-5: persist per-session model role assignments (null = roles off). */
  updateSessionRoles: (sessionId: string, roles: ModelRoles | null) => Promise<SessionDto>;
  deleteSession: (sessionId: string) => Promise<void>;
}

/**
 * G10: deleting the active session must stay within the same session family.
 * A Chat deletion never jumps to a Code session, and a Code deletion prefers a
 * remaining session in the same workspace before returning null.
 */
export function pickNextActiveSessionAfterDelete(
  deleted: SessionDto | undefined,
  remaining: SessionDto[],
): string | null {
  if (!deleted) return null;
  if (deleted.kind === 'chat') {
    return remaining.find((session) => session.kind === 'chat')?.id ?? null;
  }
  if (deleted.kind === 'code') {
    return (
      remaining.find(
        (session) => session.kind === 'code' && session.workspace_id === deleted.workspace_id,
      )?.id ?? null
    );
  }
  return null;
}

const SessionStoreContext = createContext<SessionStoreValue | null>(null);

export function SessionProvider({
  children,
  onUnauthorized,
}: {
  children: ReactNode;
  onUnauthorized: () => void;
}) {
  const { activeWorkspace, appMode, setAppMode, selectWorkspace } = useWorkspaceStore();

  const [providers, setProviders] = useState<ProviderDto[]>([]);
  const [sessions, setSessions] = useState<SessionDto[]>([]);
  const [activeSessionId, setActiveSessionId] = useState<string | null>(null);
  const [openTabIds, setOpenTabIds] = useState<string[]>([]);
  const [activeMessages, setActiveMessages] = useState<UIMessage[]>([]);
  /**
   * G1: Home/overview mode. While true, background refreshes must not snap back
   * to an auto-selected session; a session click or workspace switch clears it.
   */
  const overviewModeRef = useRef(false);
  const lastWorkspaceIdRef = useRef<string | null>(null);
  const [sessionsLoading, setSessionsLoading] = useState(false);
  const [providersLoading, setProvidersLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [sessionQuery, setSessionQuery] = useState('');
  const [selectedProviderId, setSelectedProviderId] = useState<string | null>(null);
  /**
   * Explicitly chosen model, or null to mean "use the provider default".
   * `selectedModelId` is derived from it so a cleared choice can never leave a
   * stale value behind.
   */
  const [explicitModelId, setExplicitModelId] = useState<string | null>(null);
  const [reasoningEffort, setReasoningEffort] = useState<ReasoningEffort>('default');
  const [providerModalOpen, setProviderModalOpen] = useState(false);
  const [providerModalTrigger, setProviderModalTrigger] = useState<HTMLElement | null>(null);

  const openProviderModal = useCallback((trigger?: HTMLElement | null) => {
    setProviderModalTrigger(trigger ?? null);
    setProviderModalOpen(true);
  }, []);
  const [tokensPerSecond, setTokensPerSecond] = useState(0);
  const [liveMode, setLiveMode] = useState<SessionMode | null>(null);
  const [livePermissionMode, setLivePermissionMode] = useState<PermissionMode | null>(null);
  const [streaming, setStreaming] = useState(false);
  const [pendingQuestion, setPendingQuestion] = useState<QuestionEventData | null>(null);
  const [sessionDecisions, setSessionDecisions] = useState<DecisionEntryDto[]>([]);

  const refreshSessionQuestions = useCallback(
    async (sessionIdOverride?: string | null): Promise<void> => {
      const targetId = sessionIdOverride ?? activeSessionId;
      if (!targetId) {
        setPendingQuestion(null);
        setSessionDecisions([]);
        return;
      }
      try {
        const res = await api.questions.listForSession(targetId);
        if (res.pending) {
          setPendingQuestion({
            question_id: res.pending.id,
            session_id: res.pending.session_id,
            ...(res.pending.run_id ? { run_id: res.pending.run_id } : {}),
            questions: res.pending.questions,
          });
        } else {
          setPendingQuestion(null);
        }
        setSessionDecisions(res.decisions ?? []);
      } catch {
        // Advisory on reload; ignore transient failure.
      }
    },
    [activeSessionId],
  );

  useEffect(() => {
    void refreshSessionQuestions(activeSessionId);
  }, [activeSessionId, refreshSessionQuestions]);
  const [queuedPromptState, setQueuedPromptState] = useState<{
    prompt: string;
    sessionId: string | null;
  } | null>(null);
  const [queuedExplainState, setQueuedExplainState] = useState<{
    prompt: string;
    sessionId: string | null;
  } | null>(null);
  const [designAttachmentId, setDesignAttachmentId] = useState<string | null>(null);
  const activeSessionIdRef = useRef<string | null>(null);
  activeSessionIdRef.current = activeSessionId;
  const openTabIdsRef = useRef<string[]>([]);
  openTabIdsRef.current = openTabIds;

  const addOpenTab = useCallback((sessionId: string) => {
    setOpenTabIds((current) => {
      if (current.includes(sessionId)) return current;
      const next = [...current, sessionId];
      openTabIdsRef.current = next;
      return next;
    });
  }, []);

  /** Close a tab without deleting the session; the workspace stays in the rail. */
  const closeSessionTab = useCallback((sessionId: string) => {
    setOpenTabIds((current) => {
      const index = current.indexOf(sessionId);
      if (index === -1) return current;
      const next = current.filter((id) => id !== sessionId);
      openTabIdsRef.current = next;
      setActiveSessionId((active) => {
        if (active !== sessionId) return active;
        // Prefer the neighbour to the left, then the right; never delete.
        const replacement = next[Math.min(index, next.length - 1)] ?? null;
        // Closing the last tab lands on the workspace overview (PR history,
        // PAT, workspace facts) and must not be snapped back to a session by
        // the next background refresh.
        if (replacement === null) overviewModeRef.current = true;
        return replacement;
      });
      return next;
    });
  }, []);
  const appModeRef = useRef(appMode);
  appModeRef.current = appMode;
  const workspaceIdRef = useRef<string | null>(null);

  const queuedPrompt = queuedPromptState?.prompt ?? null;
  const queuedPromptSessionId = queuedPromptState?.sessionId ?? null;
  const queuedExplainPrompt = queuedExplainState?.prompt ?? null;
  const queuedExplainSessionId = queuedExplainState?.sessionId ?? null;

  const setQueuedPrompt = useCallback((prompt: string | null) => {
    setQueuedPromptState(prompt ? { prompt, sessionId: activeSessionIdRef.current } : null);
  }, []);

  const setQueuedExplainPrompt = useCallback((prompt: string | null) => {
    setQueuedExplainState(prompt ? { prompt, sessionId: activeSessionIdRef.current } : null);
  }, []);

  // A queued action must never survive a session switch and fire in another thread.
  // A prompt explicitly queued for a newly-created session is retained.
  useEffect(() => {
    setQueuedPromptState((current) =>
      current && current.sessionId === activeSessionId ? current : null,
    );
    setQueuedExplainState((current) =>
      current && current.sessionId === activeSessionId ? current : null,
    );
    setDesignAttachmentId(null);
  }, [activeSessionId]);

  const handleFailure = useCallback(
    (caught: unknown): void => {
      if (caught instanceof ApiClientError && caught.isUnauthorized) {
        onUnauthorized();
        return;
      }
      setError(
        caught instanceof Error
          ? caught.message
          : 'Could not reach the server. Check that it is running and try again.',
      );
    },
    [onUnauthorized],
  );

  const refreshProviders = useCallback(async (): Promise<void> => {
    setProvidersLoading(true);
    try {
      const list = await collectPaginated((cursor) => api.providers.list({ limit: 100, cursor }));
      setProviders(list);

      setSelectedProviderId((current) => {
        if (current && list.some((provider) => provider.id === current)) return current;
        return (list.find((provider) => provider.is_default) ?? list[0])?.id ?? null;
      });
    } catch (caught) {
      handleFailure(caught);
    } finally {
      setProvidersLoading(false);
    }
  }, [handleFailure]);

  const workspaceId = activeWorkspace?.id ?? null;
  workspaceIdRef.current = workspaceId;

  const refreshSessions = useCallback(async (): Promise<void> => {
    setSessionsLoading(true);
    try {
      // Fetched unscoped so the sidebar can nest sessions under every project,
      // not only the active tab.
      const list = await collectPaginated((cursor) => api.sessions.list({ limit: 100, cursor }));
      setSessions(list);
      const validIds = new Set(list.map((session) => session.id));
      setOpenTabIds((current) => {
        const next = current.filter((id) => validIds.has(id));
        openTabIdsRef.current = next;
        return next.length === current.length ? current : next;
      });
      setActiveSessionId((current) => {
        if (overviewModeRef.current) return null;
        if (current && list.some((session) => session.id === current)) return current;
        if (appModeRef.current === 'chat') {
          return list.find((session) => session.kind === 'chat')?.id ?? null;
        }
        const currentWorkspaceId = workspaceIdRef.current;
        if (!currentWorkspaceId) return null;
        return (
          list.find(
            (session) => session.kind === 'code' && session.workspace_id === currentWorkspaceId,
          )?.id ?? null
        );
      });
    } catch (caught) {
      handleFailure(caught);
    } finally {
      setSessionsLoading(false);
    }
  }, [handleFailure]);

  useEffect(() => {
    void refreshProviders();
  }, [refreshProviders]);

  useEffect(() => {
    void refreshSessions();
  }, [refreshSessions]);

  useEffect(() => {
    const onWorkspaceRemoved = (): void => {
      void refreshSessions();
    };
    window.addEventListener('mothership:workspace-removed', onWorkspaceRemoved);
    return () => window.removeEventListener('mothership:workspace-removed', onWorkspaceRemoved);
  }, [refreshSessions]);

  // Switching workspace tabs should land on a Code session that belongs to it.
  // Chat Mode selections are never overwritten by workspace/session refreshes.
  useEffect(() => {
    if (appMode === 'chat') return;
    if (!workspaceId) {
      lastWorkspaceIdRef.current = null;
      setActiveSessionId(null);
      return;
    }

    if (lastWorkspaceIdRef.current !== workspaceId) {
      lastWorkspaceIdRef.current = workspaceId;
      overviewModeRef.current = false;
    }

    if (overviewModeRef.current) return;

    setActiveSessionId((current) => {
      const currentSession = sessions.find((session) => session.id === current);
      // A workspace-bound session of any kind (code OR vibe) stays selected;
      // only a foreign session is replaced by the workspace's first one.
      if (
        currentSession &&
        currentSession.kind !== 'chat' &&
        currentSession.workspace_id === workspaceId
      ) {
        return current;
      }

      return (
        sessions.find(
          (session) =>
            (session.kind === 'code' || session.kind === 'vibe') &&
            session.workspace_id === workspaceId,
        )?.id ?? null
      );
    });
  }, [workspaceId, sessions, appMode]);

  // The active session always has a tab (e.g. after a restart restores it).
  useEffect(() => {
    if (activeSessionId) addOpenTab(activeSessionId);
  }, [activeSessionId, addOpenTab]);

  // Keep the model selection in sync with the active session's own choice.
  const activeSession = useMemo(
    () => sessions.find((session) => session.id === activeSessionId) ?? null,
    [sessions, activeSessionId],
  );
  const codeSessions = useMemo(
    // VB-0: the project tree lists Code and Vibe sessions (a Vibe session
    // lives in the workspace like a Code one).
    () => sessions.filter((session) => session.kind === 'code' || session.kind === 'vibe'),
    [sessions],
  );
  const chatSessions = useMemo(
    () => sessions.filter((session) => session.kind === 'chat'),
    [sessions],
  );

  useEffect(() => {
    // The workspace overview (no active session) must not be snapped back to a
    // session by this sync — only an explicit session selection leaves it.
    if (overviewModeRef.current) return;
    if (appMode === 'chat') {
      if (activeSession?.kind === 'chat') return;
      overviewModeRef.current = false;
      setActiveSessionId(chatSessions[0]?.id ?? null);
      return;
    }

    const current = sessions.find((session) => session.id === activeSessionId);
    // A workspace-bound session of any kind (code OR vibe) stays selected —
    // VB-0: a vibe selection must not snap back to the code session.
    if (current && current.kind !== 'chat' && (!workspaceId || current.workspace_id === workspaceId)) {
      return;
    }
    const latestCode = workspaceId
      ? codeSessions.find((session) => session.workspace_id === workspaceId)
      : undefined;
    setActiveSessionId(latestCode?.id ?? null);
  }, [
    appMode,
    activeSession?.kind,
    activeSessionId,
    chatSessions,
    codeSessions,
    sessions,
    workspaceId,
  ]);

  useEffect(() => {
    if (!activeSession) return;

    setReasoningEffort(activeSession.reasoning_effort as ReasoningEffort);

    if (activeSession.provider_id) {
      setSelectedProviderId(activeSession.provider_id);
      setExplicitModelId(activeSession.model_id);
      return;
    }

    // The session's provider was soft-deleted, so its stored model no longer
    // belongs to any selectable provider. Clear the explicit choice and let the
    // derived `selectedModelId` fall back to the active provider's default.
    setExplicitModelId(null);
  }, [activeSession]);

  // Switching sessions must not carry the previous thread's throughput pill or
  // effective mode/permission; the mounted canvas republishes its live values.
  useEffect(() => {
    setTokensPerSecond(0);
    setLiveMode(null);
    setLivePermissionMode(null);
    setActiveMessages([]);
  }, [activeSessionId]);

  const selectedProvider = useMemo(
    () => providers.find((provider) => provider.id === selectedProviderId) ?? null,
    [providers, selectedProviderId],
  );

  // Derived: an unset explicit choice always resolves to the provider default.
  const selectedModelId = explicitModelId ?? selectedProvider?.default_model ?? null;

  const selectModel = useCallback((providerId: string, modelId: string) => {
    setReasoningEffort('default');
    setSelectedProviderId(providerId);
    setExplicitModelId(modelId);
  }, []);

  const selectProvider = useCallback((providerId: string) => {
    setReasoningEffort('default');
    setSelectedProviderId(providerId);
    setExplicitModelId(null);
  }, []);

  const selectSession = useCallback(
    (sessionId: string | null) => {
      if (sessionId === null) {
        overviewModeRef.current = true;
        setActiveSessionId(null);
        return;
      }

      const target = sessions.find((session) => session.id === sessionId);
      overviewModeRef.current = false;
      addOpenTab(sessionId);
      // The app mode follows the kind (VB-0): code and vibe sessions share the
      // workspace canvas — each kind's own sync effect then keeps it selected.
      if (target?.kind === 'chat') {
        setAppMode('chat');
        setActiveSessionId(sessionId);
        return;
      }
      if (target?.kind === 'code' || target?.kind === 'vibe') {
        setAppMode('code');
        if (target.workspace_id) selectWorkspace(target.workspace_id);
      }
      setActiveSessionId(sessionId);
    },
    [sessions, setAppMode, selectWorkspace, addOpenTab],
  );

  const openSessionById = useCallback(
    async (sessionId: string) => {
      let target = sessions.find((session) => session.id === sessionId);
      if (!target) {
        await refreshSessions();
        try {
          const detail = await api.sessions.get(sessionId);
          target = detail.session;
          setSessions((current) =>
            current.some((session) => session.id === sessionId)
              ? current
              : [detail.session, ...current],
          );
        } catch {
          // Fall through: select by id so the tab still opens.
        }
      }
      overviewModeRef.current = false;
      addOpenTab(sessionId);
      if (target?.kind === 'chat') {
        setAppMode('chat');
        setActiveSessionId(sessionId);
        return;
      }
      if (target?.kind === 'code') {
        setAppMode('code');
        if (target.workspace_id) selectWorkspace(target.workspace_id);
      }
      setActiveSessionId(sessionId);
    },
    [sessions, refreshSessions, setAppMode, selectWorkspace, addOpenTab],
  );

  const persistSelection = useCallback(
    async (providerId: string, modelId: string, effort: ReasoningEffort): Promise<void> => {
      try {
        const { provider, session } = await persistModelSelection(api, {
          providerId,
          modelId,
          reasoningEffort: effort,
          activeSessionId,
        });

        setProviders((current) =>
          current.map((entry) => {
            if (entry.id === provider.id) return provider;
            if (provider.is_default && entry.is_default) return { ...entry, is_default: false };
            return entry;
          }),
        );
        if (session) {
          setSessions((current) =>
            current.map((entry) => (entry.id === session.id ? session : entry)),
          );
        }
        setSelectedProviderId(providerId);
        setExplicitModelId(modelId);
        setReasoningEffort(effort);
        await Promise.all([refreshProviders(), refreshSessions()]);
      } catch (caught) {
        // The provider PATCH may have landed before a session PATCH failed; keep
        // the provider list truthful, then surface the error to the caller.
        await refreshProviders();
        throw caught;
      }
    },
    [activeSessionId, refreshProviders, refreshSessions],
  );

  const createSession = useCallback(
    async (workspaceIdOverride?: string): Promise<SessionDto | null> => {
      const targetWorkspaceId = workspaceIdOverride ?? workspaceId;
      if (!targetWorkspaceId || !selectedProviderId) return null;

      try {
        const preferences = getPreferences();
        const created = await api.sessions.create({
          workspace_id: targetWorkspaceId,
          kind: 'code',
          provider_id: selectedProviderId,
          ...(selectedModelId ? { model_id: selectedModelId } : {}),
          mode: preferences.defaultComposerMode,
          reasoning_effort: preferences.defaultReasoningEffort,
        });

        setSessions((current) => [created, ...current]);
        overviewModeRef.current = false;
        setAppMode('code');
        setActiveSessionId(created.id);
        addOpenTab(created.id);
        return created;
      } catch (caught) {
        handleFailure(caught);
        return null;
      }
    },
    [
      workspaceId,
      selectedProviderId,
      selectedModelId,
      reasoningEffort,
      handleFailure,
      setAppMode,
      addOpenTab,
    ],
  );

  /** VB-0: a Vibe session — like Code (workspace required) but plan-first. */
  const createVibeSession = useCallback(
    async (workspaceIdOverride?: string): Promise<SessionDto | null> => {
      const targetWorkspaceId = workspaceIdOverride ?? workspaceId;
      if (!targetWorkspaceId || !selectedProviderId) return null;

      try {
        const created = await api.sessions.create({
          workspace_id: targetWorkspaceId,
          kind: 'vibe',
          provider_id: selectedProviderId,
          ...(selectedModelId ? { model_id: selectedModelId } : {}),
          mode: 'plan',
          reasoning_effort: reasoningEffort,
          // The server forces folder_jail regardless; send nothing.
        });

        setSessions((current) => [created, ...current]);
        overviewModeRef.current = false;
        setAppMode('code');
        setActiveSessionId(created.id);
        addOpenTab(created.id);
        return created;
      } catch (caught) {
        handleFailure(caught);
        return null;
      }
    },
    [
      workspaceId,
      selectedProviderId,
      selectedModelId,
      reasoningEffort,
      handleFailure,
      setAppMode,
      addOpenTab,
    ],
  );

  /** VB-0: "Open in Code mode" — vibe → code in place, history kept. */
  const convertVibeToCode = useCallback(
    async (sessionId: string): Promise<SessionDto | null> => {
      try {
        const converted = await api.sessions.convert(sessionId);
        setSessions((current) =>
          current.map((session) => (session.id === converted.id ? converted : session)),
        );
        setAppMode('code');
        return converted;
      } catch (caught) {
        handleFailure(caught);
        return null;
      }
    },
    [handleFailure, setAppMode],
  );

  const createChatSession = useCallback(
    async (initialPrompt?: string): Promise<SessionDto | null> => {
      if (!selectedProviderId) return null;

      try {
        const created = await api.sessions.create({
          kind: 'chat',
          provider_id: selectedProviderId,
          ...(selectedModelId ? { model_id: selectedModelId } : {}),
          reasoning_effort: reasoningEffort,
        });

        setSessions((current) => [created, ...current]);
        overviewModeRef.current = false;
        setAppMode('chat');
        setActiveSessionId(created.id);
        addOpenTab(created.id);
        if (initialPrompt && initialPrompt.trim().length > 0) {
          setQueuedPromptState({ prompt: initialPrompt, sessionId: created.id });
        }
        return created;
      } catch (caught) {
        handleFailure(caught);
        return null;
      }
    },
    [selectedProviderId, selectedModelId, reasoningEffort, handleFailure, setAppMode, addOpenTab],
  );

  const compactSession = useCallback(
    async (sessionId?: string | null): Promise<SessionDto> => {
      const targetId = sessionId ?? activeSessionId;
      if (!targetId) throw new Error('No active session to compact.');

      const created = await api.sessions.compact(targetId);
      overviewModeRef.current = false;
      setSessions((current) => [
        created,
        ...current.filter((session) => session.id !== created.id),
      ]);
      setAppMode(created.kind === 'chat' ? 'chat' : 'code');
      setActiveSessionId(created.id);
      addOpenTab(created.id);
      await refreshSessions();
      return created;
    },
    [activeSessionId, refreshSessions, setAppMode, addOpenTab],
  );

  const renameSession = useCallback(
    async (sessionId: string, title: string): Promise<void> => {
      const trimmed = title.trim();
      if (trimmed.length === 0) return;

      try {
        const updated = await api.sessions.update(sessionId, { title: trimmed });
        setSessions((current) =>
          current.map((session) => (session.id === sessionId ? updated : session)),
        );
      } catch (caught) {
        handleFailure(caught);
      }
    },
    [handleFailure],
  );

  const updateSessionRoles = useCallback(
    async (sessionId: string, roles: ModelRoles | null): Promise<SessionDto> => {
      try {
        const updated = await api.sessions.update(sessionId, { model_roles: roles });
        setSessions((current) =>
          current.map((entry) => (entry.id === updated.id ? updated : entry)),
        );
        return updated;
      } catch (caught) {
        handleFailure(caught);
        throw caught instanceof Error ? caught : new Error('Could not save model roles.');
      }
    },
    [handleFailure],
  );

  const deleteSession = useCallback(
    async (sessionId: string): Promise<void> => {
      try {
        await api.sessions.remove(sessionId);
        setOpenTabIds((current) => {
          const next = current.filter((id) => id !== sessionId);
          openTabIdsRef.current = next;
          return next;
        });
        setSessions((current) => {
          const target = current.find((session) => session.id === sessionId);
          const next = current.filter((session) => session.id !== sessionId);
          setActiveSessionId((active) => {
            if (active !== sessionId) return active;
            overviewModeRef.current = false;
            return pickNextActiveSessionAfterDelete(target, next);
          });
          return next;
        });
      } catch (caught) {
        handleFailure(caught);
        throw caught instanceof Error ? caught : new Error('Could not delete session.');
      }
    },
    [handleFailure],
  );

  const value = useMemo<SessionStoreValue>(
    () => ({
      providers,
      sessions,
      codeSessions,
      chatSessions,
      activeSession,
      activeMessages,
      setActiveMessages,
      sessionsLoading,
      providersLoading,
      error,
      sessionQuery,
      selectedProvider,
      selectedModelId,
      reasoningEffort,
      providerModalOpen,
      providerModalTrigger,
      openProviderModal,
      tokensPerSecond,
      liveMode,
      livePermissionMode,
      setLiveMode,
      setLivePermissionMode,
      streaming,
      setStreaming,
      pendingQuestion,
      setPendingQuestion,
      sessionDecisions,
      refreshSessionQuestions,
      queuedPrompt,
      queuedPromptSessionId,
      setQueuedPrompt,
      queuedExplainPrompt,
      queuedExplainSessionId,
      setQueuedExplainPrompt,
      designAttachmentId,
      setDesignAttachmentId,
      setSessionQuery,
      setProviderModalOpen,
      setReasoningEffort,
      setTokensPerSecond,
      selectModel,
      selectProvider,
      persistSelection,
      selectSession,
      openSessionById,
      refreshSessions,
      refreshProviders,
      openTabIds,
      closeSessionTab,
      createSession,
      createVibeSession,
      convertVibeToCode,
      createChatSession,
      compactSession,
      renameSession,
      updateSessionRoles,
      deleteSession,
    }),
    [
      providers,
      sessions,
      codeSessions,
      chatSessions,
      activeSession,
      activeMessages,
      sessionsLoading,
      providersLoading,
      error,
      sessionQuery,
      selectedProvider,
      selectedModelId,
      reasoningEffort,
      providerModalOpen,
      providerModalTrigger,
      openProviderModal,
      tokensPerSecond,
      liveMode,
      livePermissionMode,
      setLiveMode,
      setLivePermissionMode,
      streaming,
      setStreaming,
      pendingQuestion,
      sessionDecisions,
      refreshSessionQuestions,
      queuedPrompt,
      queuedPromptSessionId,
      setQueuedPrompt,
      queuedExplainPrompt,
      queuedExplainSessionId,
      setQueuedExplainPrompt,
      designAttachmentId,
      setDesignAttachmentId,
      selectModel,
      selectProvider,
      persistSelection,
      selectSession,
      openSessionById,
      refreshSessions,
      refreshProviders,
      openTabIds,
      closeSessionTab,
      createSession,
      createVibeSession,
      convertVibeToCode,
      createChatSession,
      compactSession,
      renameSession,
      updateSessionRoles,
      deleteSession,
    ],
  );

  return <SessionStoreContext.Provider value={value}>{children}</SessionStoreContext.Provider>;
}

export function useSessionStore(): SessionStoreValue {
  const value = useContext(SessionStoreContext);

  if (!value) {
    throw new Error('useSessionStore must be used inside <SessionProvider>');
  }

  return value;
}
