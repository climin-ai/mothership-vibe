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
import {
  api,
  type ForceApplyResult,
  type ForceBoardEntryDto,
  type ForceBudgetEvent,
  type ForceDiffsResult,
  type ForceLaunchInput,
  type ForceMemberDto,
  type ForceMessageResult,
  type ForceRunDto,
  type ForceStopResult,
  type ForceStreamEvent,
  type ReviewReport,
} from '@/lib/api';
import { toast } from '@/components/ui/toast';
import {
  FORCE_DEFAULT_MAX_TURNS,
  FORCE_DEFAULT_WALL_CLOCK_SECONDS,
  FORCE_DEFAULT_WORKERS,
  FORCE_MAX_WORKERS,
  applyMemberEvent,
  applyTaskEvent,
  boardEntryFromRow,
  clampWorkerCount,
  forceErrorMessage,
  isActiveForceStatus,
  isTerminalForceStatus,
  upsertBoardEntry,
} from '@/lib/force-ui';
import { notifyForceFinished } from '@/lib/notifications';
import { useInspectorStore } from '@/store/inspector-store';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * P5.7 — Force store: run history for the active workspace, the selected run
 * (roster + tasks), the live board feed, budgets and diffs, fed by the SSE
 * stream (`GET /force/{id}/stream`, docs/API.md §9.4) and the Force actions
 * (launch, message, stop, apply, delete). Components read it via
 * `useForceStore()`; nothing in the UI merges or deletes without an explicit
 * user action.
 */
export interface ForceDefaults {
  defaultWorkers: number;
  maxWorkers: number;
  wallClockSeconds: number;
}

const FALLBACK_DEFAULTS: ForceDefaults = {
  defaultWorkers: FORCE_DEFAULT_WORKERS,
  maxWorkers: FORCE_MAX_WORKERS,
  wallClockSeconds: FORCE_DEFAULT_WALL_CLOCK_SECONDS,
};

export type ForceStreamState = 'idle' | 'live' | 'closed' | 'error';

export interface ForceStoreValue {
  /** Force runs of the active workspace, newest first. */
  runs: ForceRunDto[];
  /** The selected run (roster + tasks), or null. */
  run: ForceRunDto | null;
  /** The selected run while it is planning or running. */
  activeRun: ForceRunDto | null;
  selectedRunId: string | null;
  board: ForceBoardEntryDto[];
  diffs: ForceDiffsResult | null;
  diffsLoading: boolean;
  diffsError: string | null;
  /** Phase 9 MR-16: final report for the selected finished Force run. */
  report: ReviewReport | null;
  reportLoading: boolean;
  reportError: string | null;
  streamState: ForceStreamState;
  loading: boolean;
  error: string | null;
  launching: boolean;
  launchError: string | null;
  defaults: ForceDefaults;
  budget: ForceBudgetEvent | null;
  stopDialogOpen: boolean;
  applyDialogOpen: boolean;
  /** Bumped by "Launch Force" (palette command) to switch the composer to Force mode. */
  forceModeRequest: number;
  refreshRuns: () => Promise<void>;
  selectRun: (runId: string | null) => Promise<void>;
  launch: (input: ForceLaunchInput) => Promise<ForceRunDto>;
  /** Resume a stopped/failed run (e.g. PROVIDER_LIMIT) with the same roster, branches and tasks. */
  continueRun: (runId: string) => Promise<ForceRunDto>;
  clearLaunchError: () => void;
  sendMessage: (runId: string, to: string | null, text: string) => Promise<ForceMessageResult>;
  stopRun: (runId: string) => Promise<ForceStopResult>;
  stopMember: (runId: string, memberId: string) => Promise<ForceStopResult>;
  loadDiffs: (runId: string) => Promise<ForceDiffsResult | null>;
  loadReport: (runId: string) => Promise<ReviewReport | null>;
  applyWorkers: (runId: string, workerIds: string[]) => Promise<ForceApplyResult>;
  deleteRun: (runId: string) => Promise<void>;
  openStopDialog: () => void;
  closeStopDialog: () => void;
  openApplyDialog: () => void;
  closeApplyDialog: () => void;
  requestForceMode: () => void;
}

const ForceStoreContext = createContext<ForceStoreValue | null>(null);

export function ForceProvider({ children }: { children: ReactNode }) {
  const { activeWorkspace, openInspector } = useWorkspaceStore();
  const { refreshSessions } = useSessionStore();
  const { refreshDiff } = useInspectorStore();
  const workspaceId = activeWorkspace?.id ?? null;

  const [runs, setRuns] = useState<ForceRunDto[]>([]);
  const [run, setRun] = useState<ForceRunDto | null>(null);
  const [selectedRunId, setSelectedRunId] = useState<string | null>(null);
  const [board, setBoard] = useState<ForceBoardEntryDto[]>([]);
  const [diffs, setDiffs] = useState<ForceDiffsResult | null>(null);
  const [diffsLoading, setDiffsLoading] = useState(false);
  const [diffsError, setDiffsError] = useState<string | null>(null);
  const [report, setReport] = useState<ReviewReport | null>(null);
  const [reportLoading, setReportLoading] = useState(false);
  const [reportError, setReportError] = useState<string | null>(null);
  const [streamState, setStreamState] = useState<ForceStreamState>('idle');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [launching, setLaunching] = useState(false);
  const [launchError, setLaunchError] = useState<string | null>(null);
  const [defaults, setDefaults] = useState<ForceDefaults>(FALLBACK_DEFAULTS);
  const [budget, setBudget] = useState<ForceBudgetEvent | null>(null);
  const [stopDialogOpen, setStopDialogOpen] = useState(false);
  const [applyDialogOpen, setApplyDialogOpen] = useState(false);
  const [forceModeRequest, setForceModeRequest] = useState(0);

  const workspaceIdRef = useRef<string | null>(workspaceId);
  const selectedRunIdRef = useRef<string | null>(null);
  const launchingRef = useRef(false);
  const streamAbortRef = useRef<AbortController | null>(null);
  /** Incremented whenever the selection or workspace changes; stale async work is dropped. */
  const streamTokenRef = useRef(0);

  workspaceIdRef.current = workspaceId;
  selectedRunIdRef.current = selectedRunId;

  // Force defaults (private count, wall clock) come from Settings. There is no
  // token ceiling: the provider's own account limits govern.
  useEffect(() => {
    let cancelled = false;
    void api.settings
      .get()
      .then((settings) => {
        if (cancelled) return;
        setDefaults({
          defaultWorkers: clampWorkerCount(settings.force_default_workers ?? FORCE_DEFAULT_WORKERS),
          maxWorkers: Math.min(
            FORCE_MAX_WORKERS,
            Math.max(1, settings.force_max_workers ?? FORCE_MAX_WORKERS),
          ),
          wallClockSeconds: settings.force_wall_clock_seconds ?? FORCE_DEFAULT_WALL_CLOCK_SECONDS,
        });
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, []);

  const fetchRuns = useCallback(async (wsId: string): Promise<ForceRunDto[]> => {
    const result = await api.force.list({ workspace_id: wsId, limit: 50 });
    if (workspaceIdRef.current !== wsId) return [];
    setRuns(result.items);
    return result.items;
  }, []);

  const handleStreamEvent = useCallback(
    (runId: string, event: ForceStreamEvent, markTerminal: () => void) => {
      switch (event.type) {
        case 'run': {
          const status = event.data;
          if (isTerminalForceStatus(status.status)) markTerminal();
          setRun((current) =>
            current && current.id === runId
              ? {
                  ...current,
                  status: status.status,
                  started_at: status.started_at ?? current.started_at,
                  finished_at: status.finished_at ?? current.finished_at,
                  error_code: status.error_code ?? current.error_code,
                  verdict: status.verdict ?? current.verdict,
                }
              : current,
          );
          setRuns((current) =>
            current.map((item) =>
              item.id === runId
                ? {
                    ...item,
                    status: status.status,
                    finished_at: status.finished_at ?? item.finished_at,
                    error_code: status.error_code ?? item.error_code,
                    verdict: status.verdict ?? item.verdict,
                  }
                : item,
            ),
          );
          break;
        }
        case 'member': {
          const member = event.data as Partial<ForceMemberDto> & {
            id: string;
            name: string;
            status: ForceMemberDto['status'];
          };
          setRun((current) =>
            current && current.id === runId ? applyMemberEvent(current, member) : current,
          );
          break;
        }
        case 'task': {
          const task = event.data;
          setRun((current) =>
            current && current.id === runId ? applyTaskEvent(current, task) : current,
          );
          break;
        }
        case 'board': {
          const entry = event.data;
          setBoard((current) => upsertBoardEntry(current, entry));
          break;
        }
        case 'budget': {
          const budgetEvent = event.data;
          setBudget(budgetEvent);
          setRun((current) =>
            current && current.id === runId
              ? {
                  ...current,
                  tokens_used: Math.max(current.tokens_used, budgetEvent.tokens_used),
                  token_ceiling: budgetEvent.token_ceiling,
                }
              : current,
          );
          break;
        }
      }
    },
    [setBoard],
  );

  const loadDiffs = useCallback(async (runId: string): Promise<ForceDiffsResult | null> => {
    setDiffsLoading(true);
    setDiffsError(null);
    try {
      const result = await api.force.diffs(runId);
      if (selectedRunIdRef.current === runId) setDiffs(result);
      return result;
    } catch (caught) {
      if (selectedRunIdRef.current === runId) {
        setDiffsError(forceErrorMessage(caught, 'Could not load the private diffs.'));
      }
      return null;
    } finally {
      setDiffsLoading(false);
    }
  }, []);

  const loadReport = useCallback(async (runId: string): Promise<ReviewReport | null> => {
    setReportLoading(true);
    setReportError(null);
    try {
      const result = await api.force.report(runId, {});
      if (selectedRunIdRef.current === runId) setReport(result);
      return result;
    } catch (caught) {
      if (selectedRunIdRef.current === runId) {
        setReportError(forceErrorMessage(caught, 'Could not load the final report.'));
      }
      return null;
    } finally {
      if (selectedRunIdRef.current === runId) setReportLoading(false);
    }
  }, []);

  const openStream = useCallback(
    async (runId: string, token: number, wasActive: boolean) => {
      const controller = new AbortController();
      streamAbortRef.current = controller;
      setStreamState('live');
      let sawTerminal = false;
      try {
        await api.force.stream(runId, {
          signal: controller.signal,
          onEvent: (event) => {
            if (token !== streamTokenRef.current) return;
            handleStreamEvent(runId, event, () => {
              sawTerminal = true;
            });
          },
        });
      } catch (caught) {
        if (token !== streamTokenRef.current || controller.signal.aborted) return;
        setStreamState('error');
        setError(forceErrorMessage(caught, 'The Force stream was interrupted.'));
        return;
      }
      if (token !== streamTokenRef.current || controller.signal.aborted) return;
      setStreamState('closed');
      // The stream closed: re-read the server's final truth for the run.
      try {
        const detail = await api.force.get(runId);
        if (token !== streamTokenRef.current) return;
        setRun(detail);
        if (isTerminalForceStatus(detail.status)) {
          // Re-read the board from the server (GET /force/{id}/board) so the
          // finished run's history view is the authoritative feed.
          try {
            const page = await api.force.board(runId, { limit: 500 });
            if (token === streamTokenRef.current) {
              setBoard(page.items.map(boardEntryFromRow));
            }
          } catch {
            // Keep the streamed board when the final read fails.
          }
          if (detail.status === 'completed') {
            void loadDiffs(runId);
            void loadReport(runId);
          }
          void refreshSessions().catch(() => undefined);
          const wsId = workspaceIdRef.current;
          if (wsId) void fetchRuns(wsId).catch(() => undefined);
          if (wasActive || sawTerminal) {
            void notifyForceFinished(detail.title, detail.status === 'failed');
            if (detail.status === 'completed') toast.success(`Force complete: ${detail.title}`);
            else if (detail.status === 'stopped') toast.info(`Force stopped: ${detail.title}`);
            else toast.error(`Force failed: ${detail.title}`);
          }
        }
      } catch {
        // Keep the streamed state when the final read fails.
      }
    },
    [fetchRuns, handleStreamEvent, loadDiffs, loadReport, refreshSessions],
  );

  const selectRun = useCallback(
    async (runId: string | null) => {
      streamAbortRef.current?.abort();
      streamAbortRef.current = null;
      streamTokenRef.current += 1;
      const token = streamTokenRef.current;
      selectedRunIdRef.current = runId;
      setSelectedRunId(runId);
      setBoard([]);
      setDiffs(null);
      setDiffsError(null);
      setReport(null);
      setReportError(null);
      setReportLoading(false);
      setBudget(null);
      setError(null);
      setStreamState('idle');
      setStopDialogOpen(false);
      setApplyDialogOpen(false);
      if (!runId) {
        setRun(null);
        setLoading(false);
        return;
      }
      setLoading(true);
      let detail: ForceRunDto;
      try {
        detail = await api.force.get(runId);
      } catch (caught) {
        if (token === streamTokenRef.current) {
          setLoading(false);
          setError(forceErrorMessage(caught, 'Could not load the Force run.'));
        }
        return;
      }
      if (token !== streamTokenRef.current) return;
      setLoading(false);
      setRun(detail);
      if (isActiveForceStatus(detail.status)) {
        // Active run: the stream opens with a snapshot (run, members, tasks,
        // board entries) and then streams live events.
        void openStream(runId, token, true);
        return;
      }
      // P5.8: a finished run re-opens read-only — load its board from the API
      // (GET /force/{id}/board) and its private diffs, with no live stream.
      setStreamState('closed');
      void (async () => {
        try {
          const page = await api.force.board(runId, { limit: 500 });
          if (token === streamTokenRef.current) setBoard(page.items.map(boardEntryFromRow));
        } catch (caught) {
          if (token === streamTokenRef.current) {
            setError(forceErrorMessage(caught, 'Could not load the board.'));
          }
        }
        if (token === streamTokenRef.current && detail.status === 'completed') {
          void loadDiffs(runId);
          void loadReport(runId);
        }
      })();
    },
    [loadDiffs, loadReport, openStream, setBoard],
  );

  const refreshRuns = useCallback(async () => {
    const wsId = workspaceIdRef.current;
    if (!wsId) {
      setRuns([]);
      return;
    }
    try {
      const items = await fetchRuns(wsId);
      const current = selectedRunIdRef.current;
      if (!current || !items.some((item) => item.id === current)) {
        await selectRun(items[0]?.id ?? null);
      }
    } catch (caught) {
      setError(forceErrorMessage(caught, 'Could not load Force runs.'));
    }
  }, [fetchRuns, selectRun]);

  // Switching workspaces resets the Force state and loads that workspace's runs.
  useEffect(() => {
    streamAbortRef.current?.abort();
    streamAbortRef.current = null;
    streamTokenRef.current += 1;
    selectedRunIdRef.current = null;
    setRuns([]);
    setRun(null);
    setSelectedRunId(null);
    setBoard([]);
    setDiffs(null);
    setDiffsError(null);
    setReport(null);
    setReportError(null);
    setReportLoading(false);
    setBudget(null);
    setError(null);
    setLaunchError(null);
    setStreamState('idle');
    setStopDialogOpen(false);
    setApplyDialogOpen(false);
    if (!workspaceId) return;
    let cancelled = false;
    void (async () => {
      try {
        const items = await api.force.list({ workspace_id: workspaceId, limit: 50 });
        if (cancelled || workspaceIdRef.current !== workspaceId) return;
        setRuns(items.items);
        if (items.items[0]) void selectRun(items.items[0].id);
      } catch (caught) {
        if (!cancelled) setError(forceErrorMessage(caught, 'Could not load Force runs.'));
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [workspaceId, selectRun, setBoard]);

  // Stop the stream when the provider unmounts.
  useEffect(
    () => () => {
      streamAbortRef.current?.abort();
      streamAbortRef.current = null;
      streamTokenRef.current += 1;
    },
    [],
  );

  const launch = useCallback(
    async (input: ForceLaunchInput): Promise<ForceRunDto> => {
      if (launchingRef.current) {
        throw new Error('A Force run is already launching.');
      }
      const wsId = input.workspace_id || workspaceIdRef.current;
      if (!wsId) {
        const message = 'Open a folder to launch a Force run.';
        setLaunchError(message);
        throw new Error(message);
      }
      launchingRef.current = true;
      setLaunching(true);
      setLaunchError(null);
      try {
        const dto = await api.force.launch({
          max_turns_per_worker: FORCE_DEFAULT_MAX_TURNS,
          ...input,
          workspace_id: wsId,
        });
        toast.success(`Force run started: ${dto.title}`);
        void refreshSessions().catch(() => undefined);
        setRuns((current) => [dto, ...current.filter((item) => item.id !== dto.id)]);
        await selectRun(dto.id);
        openInspector('force');
        return dto;
      } catch (caught) {
        const message = forceErrorMessage(caught, 'Could not launch the Force run.');
        setLaunchError(message);
        toast.error(message);
        throw caught instanceof Error ? caught : new Error(message);
      } finally {
        launchingRef.current = false;
        setLaunching(false);
      }
    },
    [openInspector, refreshSessions, selectRun],
  );

  const clearLaunchError = useCallback(() => setLaunchError(null), []);

  const continueRun = useCallback(
    async (runId: string): Promise<ForceRunDto> => {
      try {
        const dto = await api.force.continue(runId);
        toast.info(`Force run resumed: ${dto.title}`);
        void refreshSessions().catch(() => undefined);
        setRuns((current) => [dto, ...current.filter((item) => item.id !== dto.id)]);
        await selectRun(dto.id);
        openInspector('force');
        return dto;
      } catch (caught) {
        const message = forceErrorMessage(caught, 'Could not continue the Force run.');
        toast.error(message);
        throw caught instanceof Error ? caught : new Error(message);
      }
    },
    [openInspector, refreshSessions, selectRun],
  );

  const sendMessage = useCallback(
    async (runId: string, to: string | null, text: string): Promise<ForceMessageResult> => {
      const result = await api.force.message(runId, { ...(to ? { to } : {}), text });
      // The live stream also delivers the board event; upsert dedupes by seq.
      setBoard((current) => upsertBoardEntry(current, result));
      return result;
    },
    [setBoard],
  );

  const stopRun = useCallback(
    async (runId: string): Promise<ForceStopResult> => {
      const result = await api.force.stop(runId);
      setRun((current) =>
        current && current.id === runId
          ? {
              ...current,
              status: result.status,
              finished_at: result.finished_at ?? current.finished_at,
            }
          : current,
      );
      setRuns((current) =>
        current.map((item) =>
          item.id === runId
            ? {
                ...item,
                status: result.status,
                finished_at: result.finished_at ?? item.finished_at,
              }
            : item,
        ),
      );
      void refreshSessions().catch(() => undefined);
      toast.info('Force run stopped.');
      return result;
    },
    [refreshSessions],
  );

  const stopMember = useCallback(
    async (runId: string, memberId: string): Promise<ForceStopResult> => {
      const result = await api.force.stop(runId, memberId);
      toast.info('Member stopped.');
      return result;
    },
    [],
  );

  const applyWorkers = useCallback(
    async (runId: string, workerIds: string[]): Promise<ForceApplyResult> => {
      const result = await api.force.apply(runId, workerIds);
      await refreshDiff().catch(() => undefined);
      void refreshSessions().catch(() => undefined);
      toast.success(
        `Applied ${result.applied_members.length} ${result.applied_members.length === 1 ? 'private' : 'privates'} — ${result.files_changed} ${result.files_changed === 1 ? 'file' : 'files'}. Review the diff and open a PR when ready.`,
      );
      return result;
    },
    [refreshDiff, refreshSessions],
  );

  const deleteRun = useCallback(
    async (runId: string): Promise<void> => {
      await api.force.remove(runId);
      setRuns((current) => current.filter((item) => item.id !== runId));
      if (selectedRunIdRef.current === runId) await selectRun(null);
      toast.info('Force run deleted.');
    },
    [selectRun],
  );

  const openStopDialog = useCallback(() => setStopDialogOpen(true), []);
  const closeStopDialog = useCallback(() => setStopDialogOpen(false), []);
  const openApplyDialog = useCallback(() => setApplyDialogOpen(true), []);
  const closeApplyDialog = useCallback(() => setApplyDialogOpen(false), []);
  const requestForceMode = useCallback(() => setForceModeRequest((count) => count + 1), []);

  const activeRun = useMemo(() => (run && isActiveForceStatus(run.status) ? run : null), [run]);

  const value = useMemo<ForceStoreValue>(
    () => ({
      runs,
      run,
      activeRun,
      selectedRunId,
      board,
      diffs,
      diffsLoading,
      diffsError,
      report,
      reportLoading,
      reportError,
      streamState,
      loading,
      error,
      launching,
      launchError,
      defaults,
      budget,
      stopDialogOpen,
      applyDialogOpen,
      forceModeRequest,
      refreshRuns,
      selectRun,
      launch,
      continueRun,
      clearLaunchError,
      sendMessage,
      stopRun,
      stopMember,
      loadDiffs,
      loadReport,
      applyWorkers,
      deleteRun,
      openStopDialog,
      closeStopDialog,
      openApplyDialog,
      closeApplyDialog,
      requestForceMode,
    }),
    [
      runs,
      run,
      activeRun,
      selectedRunId,
      board,
      diffs,
      diffsLoading,
      diffsError,
      report,
      reportLoading,
      reportError,
      streamState,
      loading,
      error,
      launching,
      launchError,
      defaults,
      budget,
      stopDialogOpen,
      applyDialogOpen,
      forceModeRequest,
      refreshRuns,
      selectRun,
      launch,
      continueRun,
      clearLaunchError,
      sendMessage,
      stopRun,
      stopMember,
      loadDiffs,
      loadReport,
      applyWorkers,
      deleteRun,
      openStopDialog,
      closeStopDialog,
      openApplyDialog,
      closeApplyDialog,
      requestForceMode,
    ],
  );

  return <ForceStoreContext.Provider value={value}>{children}</ForceStoreContext.Provider>;
}

export function useForceStore(): ForceStoreValue {
  const value = useContext(ForceStoreContext);
  if (!value) {
    throw new Error('useForceStore must be used inside <ForceProvider>');
  }
  return value;
}
