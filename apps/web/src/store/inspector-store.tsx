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
  ApiClientError,
  api,
  type DiffPreview,
  type PlanSummaryDto,
  type SessionDetail,
  type WorkspaceFileEntry,
} from '@/lib/api';
import { isDiffForWorkspace } from '@/lib/diff-review';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * Data for the inspection surfaces: the inline diff card, the VPS files drawer
 * and the context/telemetry drawer (docs/FEATURES.md Features 5–7).
 *
 * Kept out of the layout and session stores so each concern stays small, and
 * refreshed on demand rather than on a timer. Every request carries a sequence
 * number and its workspace/session scope so a late response can never overwrite
 * a newer selection. `*Loaded` flags distinguish a successful empty result from
 * "not loaded yet" or "failed".
 */
export interface DiffRefreshOptions {
  onRequestStart?: (requestId: number) => void;
}

export interface DiffRefreshResult {
  diff: DiffPreview | null;
  error: string | null;
  requestId: number;
  /** False when a newer request/workspace superseded this result. */
  current: boolean;
}

interface InspectorStoreValue {
  diff: DiffPreview | null;
  diffLoading: boolean;
  diffLoaded: boolean;
  diffError: string | null;
  /** Monotonic identity of the latest shared diff preview request. */
  diffRequestId: number;
  plan: PlanSummaryDto | null;
  planLoading: boolean;
  planLoaded: boolean;
  planError: string | null;
  files: WorkspaceFileEntry[];
  filesError: string | null;
  filesLoading: boolean;
  filesLoaded: boolean;
  telemetry: SessionDetail | null;
  telemetryError: string | null;
  telemetryLoading: boolean;
  telemetryLoaded: boolean;
  /** Quick open (Ctrl+P) hands a file path to the inspector Files panel. */
  requestedFilePath: string | null;
  requestFilePreview: (path: string | null) => void;
  /**
   * P3.3: bumped after a PR ships so the workspace overview's PR history
   * reloads without polling.
   */
  prsVersion: number;
  bumpPrsVersion: () => void;
  refreshDiff: (options?: DiffRefreshOptions) => Promise<DiffRefreshResult>;
  refreshPlan: () => Promise<void>;
  refreshFiles: () => Promise<void>;
  refreshTelemetry: () => Promise<void>;
}

const InspectorStoreContext = createContext<InspectorStoreValue | null>(null);

function errorMessage(caught: unknown, fallback: string): string {
  return caught instanceof Error && caught.message.trim().length > 0 ? caught.message : fallback;
}

export function InspectorProvider({
  children,
  onUnauthorized,
}: {
  children: ReactNode;
  onUnauthorized: () => void;
}) {
  const { activeWorkspace } = useWorkspaceStore();
  const { activeSession } = useSessionStore();

  const [diff, setDiff] = useState<DiffPreview | null>(null);
  const [diffLoading, setDiffLoading] = useState(false);
  const [diffLoaded, setDiffLoaded] = useState(false);
  const [diffError, setDiffError] = useState<string | null>(null);
  const [diffRequestId, setDiffRequestId] = useState(0);
  const [plan, setPlan] = useState<PlanSummaryDto | null>(null);
  const [planLoading, setPlanLoading] = useState(false);
  const [planLoaded, setPlanLoaded] = useState(false);
  const [planError, setPlanError] = useState<string | null>(null);
  const [files, setFiles] = useState<WorkspaceFileEntry[]>([]);
  const [filesError, setFilesError] = useState<string | null>(null);
  const [filesLoading, setFilesLoading] = useState(false);
  const [filesLoaded, setFilesLoaded] = useState(false);
  const [telemetry, setTelemetry] = useState<SessionDetail | null>(null);
  const [telemetryError, setTelemetryError] = useState<string | null>(null);
  const [telemetryLoading, setTelemetryLoading] = useState(false);
  const [telemetryLoaded, setTelemetryLoaded] = useState(false);
  const [requestedFilePath, setRequestedFilePath] = useState<string | null>(null);
  const requestFilePreview = useCallback((path: string | null) => {
    setRequestedFilePath(path);
  }, []);
  const [prsVersion, setPrsVersion] = useState(0);
  const bumpPrsVersion = useCallback(() => {
    setPrsVersion((current) => current + 1);
  }, []);

  const diffSeqRef = useRef(0);
  const planSeqRef = useRef(0);
  const filesSeqRef = useRef(0);
  const telemetrySeqRef = useRef(0);

  const handleFailure = useCallback(
    (caught: unknown): void => {
      if (caught instanceof ApiClientError && caught.isUnauthorized) {
        onUnauthorized();
      }
    },
    [onUnauthorized],
  );

  const workspaceId = activeWorkspace?.id ?? null;
  const sessionId = activeSession?.id ?? null;
  const currentWorkspaceIdRef = useRef(workspaceId);
  const currentSessionIdRef = useRef(sessionId);
  currentWorkspaceIdRef.current = workspaceId;
  currentSessionIdRef.current = sessionId;

  const refreshDiff = useCallback(
    async (options?: DiffRefreshOptions): Promise<DiffRefreshResult> => {
      const seq = diffSeqRef.current + 1;
      diffSeqRef.current = seq;
      setDiffRequestId(seq);
      options?.onRequestStart?.(seq);
      const scopedWorkspaceId = workspaceId;

      if (!scopedWorkspaceId) {
        setDiff(null);
        setDiffLoading(false);
        setDiffLoaded(false);
        setDiffError(null);
        return { diff: null, error: null, requestId: seq, current: false };
      }

      setDiffLoading(true);
      setDiffLoaded(false);
      setDiffError(null);

      try {
        const result = await api.workspaces.diff(scopedWorkspaceId);
        if (diffSeqRef.current !== seq || currentWorkspaceIdRef.current !== scopedWorkspaceId) {
          return { diff: null, error: null, requestId: seq, current: false };
        }
        // R38: never publish a response that belongs to another workspace to any
        // consumer. A current request with mismatched identity becomes an honest
        // retryable error state instead of clean/stale preview data.
        if (!isDiffForWorkspace(result, scopedWorkspaceId)) {
          const mismatch = 'The diff response did not match the active workspace.';
          setDiff(null);
          setDiffLoaded(false);
          setDiffError(mismatch);
          return { diff: null, error: mismatch, requestId: seq, current: true };
        }
        setDiff(result);
        setDiffLoaded(true);
        return { diff: result, error: null, requestId: seq, current: true };
      } catch (caught) {
        if (diffSeqRef.current !== seq || currentWorkspaceIdRef.current !== scopedWorkspaceId) {
          return { diff: null, error: null, requestId: seq, current: false };
        }
        handleFailure(caught);
        const message = errorMessage(caught, 'Could not load the changes');
        setDiff(null);
        setDiffLoaded(false);
        setDiffError(message);
        return { diff: null, error: message, requestId: seq, current: true };
      } finally {
        if (diffSeqRef.current === seq && currentWorkspaceIdRef.current === scopedWorkspaceId) {
          setDiffLoading(false);
        }
      }
    },
    [workspaceId, handleFailure],
  );

  const refreshPlan = useCallback(async (): Promise<void> => {
    const seq = planSeqRef.current + 1;
    planSeqRef.current = seq;
    const scopedWorkspaceId = workspaceId;

    if (!scopedWorkspaceId) {
      setPlan(null);
      setPlanLoading(false);
      setPlanLoaded(false);
      setPlanError(null);
      return;
    }

    setPlanLoading(true);
    setPlanLoaded(false);
    setPlanError(null);

    try {
      const result = await api.workspaces.plan(scopedWorkspaceId);
      if (planSeqRef.current !== seq || currentWorkspaceIdRef.current !== scopedWorkspaceId) {
        return;
      }
      setPlan(result);
      setPlanLoaded(true);
    } catch (caught) {
      if (planSeqRef.current !== seq || currentWorkspaceIdRef.current !== scopedWorkspaceId) {
        return;
      }
      handleFailure(caught);
      setPlan(null);
      setPlanLoaded(false);
      setPlanError(errorMessage(caught, 'Could not load PLAN.md'));
    } finally {
      if (planSeqRef.current === seq && currentWorkspaceIdRef.current === scopedWorkspaceId) {
        setPlanLoading(false);
      }
    }
  }, [workspaceId, handleFailure]);

  const refreshFiles = useCallback(async (): Promise<void> => {
    const seq = filesSeqRef.current + 1;
    filesSeqRef.current = seq;
    const scopedWorkspaceId = workspaceId;

    if (!scopedWorkspaceId) {
      setFiles([]);
      setFilesLoading(false);
      setFilesLoaded(false);
      setFilesError(null);
      return;
    }

    setFilesLoading(true);
    setFilesLoaded(false);
    setFilesError(null);

    try {
      const result = await api.workspaces.files(scopedWorkspaceId, { max_depth: 5 });
      if (filesSeqRef.current !== seq || currentWorkspaceIdRef.current !== scopedWorkspaceId) {
        return;
      }
      setFiles(result.files);
      setFilesLoaded(true);
    } catch (caught) {
      if (filesSeqRef.current !== seq || currentWorkspaceIdRef.current !== scopedWorkspaceId) {
        return;
      }
      handleFailure(caught);
      setFiles([]);
      setFilesLoaded(false);
      setFilesError(errorMessage(caught, 'Could not load workspace files'));
    } finally {
      if (filesSeqRef.current === seq && currentWorkspaceIdRef.current === scopedWorkspaceId) {
        setFilesLoading(false);
      }
    }
  }, [workspaceId, handleFailure]);

  const refreshTelemetry = useCallback(async (): Promise<void> => {
    const seq = telemetrySeqRef.current + 1;
    telemetrySeqRef.current = seq;
    const scopedSessionId = sessionId;

    if (!scopedSessionId) {
      setTelemetry(null);
      setTelemetryLoading(false);
      setTelemetryLoaded(false);
      setTelemetryError(null);
      return;
    }

    setTelemetryLoading(true);
    setTelemetryLoaded(false);
    setTelemetryError(null);

    try {
      const result = await api.sessions.get(scopedSessionId);
      if (telemetrySeqRef.current !== seq || currentSessionIdRef.current !== scopedSessionId) {
        return;
      }
      setTelemetry(result);
      setTelemetryLoaded(true);
    } catch (caught) {
      if (telemetrySeqRef.current !== seq || currentSessionIdRef.current !== scopedSessionId) {
        return;
      }
      handleFailure(caught);
      setTelemetry(null);
      setTelemetryLoaded(false);
      setTelemetryError(errorMessage(caught, 'Could not load usage data'));
    } finally {
      if (telemetrySeqRef.current === seq && currentSessionIdRef.current === scopedSessionId) {
        setTelemetryLoading(false);
      }
    }
  }, [sessionId, handleFailure]);

  // Reset and reload whenever the active workspace changes, so the previous
  // repository's diff/plan/files can never be shown under the new tab.
  useEffect(() => {
    setDiff(null);
    setDiffLoaded(false);
    setDiffError(null);
    setPlan(null);
    setPlanLoaded(false);
    setPlanError(null);
    setFiles([]);
    setFilesLoaded(false);
    setFilesError(null);
    setFilesLoading(false);
    setRequestedFilePath(null);
    void refreshDiff();
    void refreshPlan();
  }, [refreshDiff, refreshPlan]);

  useEffect(() => {
    setTelemetry(null);
    setTelemetryLoaded(false);
    setTelemetryError(null);
    void refreshTelemetry();
  }, [refreshTelemetry]);

  const value = useMemo<InspectorStoreValue>(
    () => ({
      diff,
      diffLoading,
      diffLoaded,
      diffError,
      diffRequestId,
      plan,
      planLoading,
      planLoaded,
      planError,
      files,
      filesError,
      filesLoading,
      filesLoaded,
      telemetry,
      telemetryError,
      telemetryLoading,
      telemetryLoaded,
      requestedFilePath,
      requestFilePreview,
      prsVersion,
      bumpPrsVersion,
      refreshDiff,
      refreshPlan,
      refreshFiles,
      refreshTelemetry,
    }),
    [
      diff,
      diffLoading,
      diffLoaded,
      diffError,
      diffRequestId,
      plan,
      planLoading,
      planLoaded,
      planError,
      files,
      filesError,
      filesLoading,
      filesLoaded,
      telemetry,
      telemetryError,
      telemetryLoading,
      telemetryLoaded,
      requestedFilePath,
      requestFilePreview,
      prsVersion,
      bumpPrsVersion,
      refreshDiff,
      refreshPlan,
      refreshFiles,
      refreshTelemetry,
    ],
  );

  return <InspectorStoreContext.Provider value={value}>{children}</InspectorStoreContext.Provider>;
}

export function useInspectorStore(): InspectorStoreValue {
  const value = useContext(InspectorStoreContext);

  if (!value) {
    throw new Error('useInspectorStore must be used inside <InspectorProvider>');
  }

  return value;
}
