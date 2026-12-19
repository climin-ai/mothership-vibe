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
import type { WorkspaceDto } from '@mothership/shared';
import { ApiClientError, api, collectPaginated, type SystemInfo } from '@/lib/api';
import { LatestRequest, applyLatestSettled } from '@/lib/latest-request';
import {
  closeWorkspaceTab,
  openWorkspaceTab,
  reconcileOpenTabs,
  removeWorkspaceTabs,
} from '@/lib/workspace-tabs';

/**
 * UI shell state (ARCHITECTURE.md §4.1).
 *
 * One lightweight context owns everything that is not streaming chat state:
 * open workspace tabs, the active workspace, sidebar collapse, the slide-over
 * drawer and the clone modal. Server data stays plain typed fetches.
 */
export type AppMode = 'code' | 'chat';
export type DrawerKind = 'context' | 'files' | 'document' | null;

interface WorkspaceStoreValue {
  workspaces: WorkspaceDto[];
  /** Non-destructive open tab strip; closed repositories stay in `workspaces`. */
  openWorkspaceIds: string[];
  activeWorkspace: WorkspaceDto | null;
  appMode: AppMode;
  setAppMode: (mode: AppMode) => void;
  system: SystemInfo | null;
  healthy: boolean;
  healthLoading: boolean;
  loading: boolean;
  error: string | null;
  sidebarCollapsed: boolean;
  /** E3: the off-canvas sidebar state, used below the `lg` breakpoint. */
  mobileSidebarOpen: boolean;
  drawer: DrawerKind;
  cloneModalOpen: boolean;
  /** Element that opened the clone modal, so focus can return to it on close. */
  cloneModalTrigger: HTMLElement | null;
  /** E4: Settings → Appearance. */
  settingsOpen: boolean;
  settingsTrigger: HTMLElement | null;
  refresh: () => Promise<void>;
  refreshHealth: () => Promise<void>;
  selectWorkspace: (id: string) => void;
  closeWorkspace: (id: string) => void;
  addWorkspace: (workspace: WorkspaceDto) => void;
  removeWorkspace: (id: string, purgeFiles?: boolean) => Promise<void>;
  toggleSidebar: () => void;
  expandSidebar: () => void;
  openMobileSidebar: () => void;
  closeMobileSidebar: () => void;
  setDrawer: (drawer: DrawerKind) => void;
  openCloneModal: (trigger?: HTMLElement | null) => void;
  setCloneModalOpen: (open: boolean) => void;
  openSettings: (trigger?: HTMLElement | null) => void;
  setSettingsOpen: (open: boolean) => void;
}

const WorkspaceStoreContext = createContext<WorkspaceStoreValue | null>(null);

interface WorkspaceProviderProps {
  children: ReactNode;
  /** Called when any request comes back 401 so the shell can drop to /login. */
  onUnauthorized: () => void;
}

export function WorkspaceProvider({ children, onUnauthorized }: WorkspaceProviderProps) {
  const [workspaces, setWorkspaces] = useState<WorkspaceDto[]>([]);
  const [openWorkspaceIds, setOpenWorkspaceIds] = useState<string[]>([]);
  const [activeWorkspaceId, setActiveWorkspaceId] = useState<string | null>(null);
  const [appMode, setAppModeState] = useState<AppMode>(() => {
    if (typeof window === 'undefined') return 'code';
    try {
      return window.localStorage.getItem('mothership.appMode') === 'chat' ? 'chat' : 'code';
    } catch {
      return 'code';
    }
  });
  const [system, setSystem] = useState<SystemInfo | null>(null);
  const [healthy, setHealthy] = useState(false);
  const [healthLoading, setHealthLoading] = useState(true);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);
  const [mobileSidebarOpen, setMobileSidebarOpen] = useState(false);
  const [drawer, setDrawer] = useState<DrawerKind>(null);
  const [cloneModalOpen, setCloneModalOpen] = useState(false);
  const [cloneModalTrigger, setCloneModalTrigger] = useState<HTMLElement | null>(null);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsTrigger, setSettingsTrigger] = useState<HTMLElement | null>(null);

  /**
   * Refs mirror the latest committed state so async refreshes and callbacks
   * compute transitions once, outside deferred React state updaters. This is
   * important under StrictMode, where an updater can run more than once.
   */
  const workspacesRef = useRef<WorkspaceDto[]>([]);
  const openWorkspaceIdsRef = useRef<string[]>([]);
  const knownWorkspaceIdsRef = useRef<string[]>([]);
  const activeWorkspaceIdRef = useRef<string | null>(null);
  const hasLoadedRef = useRef(false);
  const listRequestRef = useRef(new LatestRequest());
  const healthRequestRef = useRef(new LatestRequest());
  const systemRequestRef = useRef(new LatestRequest());

  workspacesRef.current = workspaces;
  openWorkspaceIdsRef.current = openWorkspaceIds;
  activeWorkspaceIdRef.current = activeWorkspaceId;

  const openCloneModal = useCallback((trigger?: HTMLElement | null) => {
    setCloneModalTrigger(trigger ?? null);
    setCloneModalOpen(true);
  }, []);

  const openSettings = useCallback((trigger?: HTMLElement | null) => {
    setSettingsTrigger(trigger ?? null);
    setSettingsOpen(true);
  }, []);

  const setAppMode = useCallback((mode: AppMode) => {
    setAppModeState(mode);
    try {
      if (typeof window !== 'undefined') window.localStorage.setItem('mothership.appMode', mode);
    } catch {
      // Storage can be unavailable (private mode/quota); mode still works in memory.
    }
    setDrawer((current) => {
      if (mode === 'chat' && current === 'files') return null;
      if (mode === 'code' && current === 'document') return null;
      return current;
    });
  }, []);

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

  /** Latest-request protected health check; an older response never wins. */
  const refreshHealth = useCallback(async (): Promise<void> => {
    const token = healthRequestRef.current.start();
    setHealthLoading(true);
    try {
      const result = await api.system.health();
      if (!healthRequestRef.current.isCurrent(token)) return;
      setHealthy(result.status === 'ok');
    } catch {
      if (!healthRequestRef.current.isCurrent(token)) return;
      setHealthy(false);
    } finally {
      if (healthRequestRef.current.isCurrent(token)) setHealthLoading(false);
    }
  }, []);

  /** Latest-request protected system capability refresh for reconnect. */
  const refreshSystem = useCallback(async (): Promise<void> => {
    const token = systemRequestRef.current.start();
    try {
      const info = await api.system.info();
      const update = applyLatestSettled(systemRequestRef.current, token, {
        status: 'fulfilled',
        value: info,
      });
      if (update.apply) setSystem(update.value);
    } catch (caught) {
      const update = applyLatestSettled<SystemInfo>(systemRequestRef.current, token, {
        status: 'rejected',
        reason: caught,
      });
      if (update.apply) setSystem(update.value);
    }
  }, []);

  const refresh = useCallback(async (): Promise<void> => {
    setLoading(true);
    setError(null);

    const listToken = listRequestRef.current.start();
    const healthToken = healthRequestRef.current.start();
    const systemToken = systemRequestRef.current.start();
    setHealthLoading(true);

    const [listResult, infoResult, healthResult] = await Promise.allSettled([
      collectPaginated((offset) => api.workspaces.list({ limit: 100, offset })),
      api.system.info(),
      api.system.health(),
    ]);

    if (listRequestRef.current.isCurrent(listToken)) {
      if (listResult.status === 'fulfilled') {
        const list = listResult.value;
        const initial = !hasLoadedRef.current;
        const reconciled = reconcileOpenTabs({
          openIds: openWorkspaceIdsRef.current,
          knownIds: knownWorkspaceIdsRef.current,
          activeId: activeWorkspaceIdRef.current,
          workspaceIds: list.map((workspace) => workspace.id),
          initial,
        });

        workspacesRef.current = list;
        openWorkspaceIdsRef.current = reconciled.openIds;
        knownWorkspaceIdsRef.current = reconciled.knownIds;
        activeWorkspaceIdRef.current = reconciled.activeId;
        hasLoadedRef.current = true;

        setWorkspaces(list);
        setOpenWorkspaceIds(reconciled.openIds);
        setActiveWorkspaceId(reconciled.activeId);
      } else {
        handleFailure(listResult.reason);
      }
      setLoading(false);
    }

    if (healthRequestRef.current.isCurrent(healthToken)) {
      setHealthy(healthResult.status === 'fulfilled' && healthResult.value.status === 'ok');
      setHealthLoading(false);
    }

    // Latest system information wins: a stale response (success or failure)
    // must never overwrite a newer capability result or erase a newer success.
    const systemUpdate = applyLatestSettled(systemRequestRef.current, systemToken, infoResult);
    if (systemUpdate.apply) setSystem(systemUpdate.value);
  }, [handleFailure]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  useEffect(() => {
    function onOnline(): void {
      void refreshHealth();
      void refreshSystem();
    }
    function onOffline(): void {
      healthRequestRef.current.invalidate();
      systemRequestRef.current.invalidate();
      setHealthy(false);
      setHealthLoading(false);
      // Capability is unknown while disconnected; shell fails closed.
      setSystem(null);
    }
    function onVisibility(): void {
      if (document.visibilityState === 'visible') void refreshHealth();
    }
    window.addEventListener('online', onOnline);
    window.addEventListener('offline', onOffline);
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.removeEventListener('online', onOnline);
      window.removeEventListener('offline', onOffline);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [refreshHealth, refreshSystem]);

  const selectWorkspace = useCallback((id: string) => {
    const nextOpen = openWorkspaceTab(openWorkspaceIdsRef.current, id);
    openWorkspaceIdsRef.current = nextOpen;
    activeWorkspaceIdRef.current = id;
    setOpenWorkspaceIds(nextOpen);
    setActiveWorkspaceId(id);
  }, []);

  const closeWorkspace = useCallback((id: string) => {
    const next = closeWorkspaceTab(openWorkspaceIdsRef.current, activeWorkspaceIdRef.current, id);
    openWorkspaceIdsRef.current = next.openIds;
    activeWorkspaceIdRef.current = next.activeId;
    setOpenWorkspaceIds(next.openIds);
    setActiveWorkspaceId(next.activeId);
  }, []);

  const addWorkspace = useCallback((workspace: WorkspaceDto) => {
    const nextWorkspaces = [
      workspace,
      ...workspacesRef.current.filter((item) => item.id !== workspace.id),
    ];
    workspacesRef.current = nextWorkspaces;
    knownWorkspaceIdsRef.current = Array.from(
      new Set([...knownWorkspaceIdsRef.current, workspace.id]),
    );
    const nextOpen = openWorkspaceTab(openWorkspaceIdsRef.current, workspace.id);
    openWorkspaceIdsRef.current = nextOpen;
    activeWorkspaceIdRef.current = workspace.id;
    setWorkspaces(nextWorkspaces);
    setOpenWorkspaceIds(nextOpen);
    setActiveWorkspaceId(workspace.id);
  }, []);

  const removeWorkspace = useCallback(
    async (id: string, purgeFiles = false): Promise<void> => {
      try {
        await api.workspaces.remove(id, purgeFiles);
        const nextWorkspaces = workspacesRef.current.filter((workspace) => workspace.id !== id);
        const tabState = removeWorkspaceTabs(
          openWorkspaceIdsRef.current,
          activeWorkspaceIdRef.current,
          [id],
        );
        // Never fall back to next[0]?.id ?? null: closed repositories stay closed.
        // If the last open tab was removed, active stays null (No open workspace).
        const nextActive = tabState.activeId;

        workspacesRef.current = nextWorkspaces;
        openWorkspaceIdsRef.current = tabState.openIds;
        knownWorkspaceIdsRef.current = knownWorkspaceIdsRef.current.filter(
          (knownId) => knownId !== id,
        );
        activeWorkspaceIdRef.current = nextActive;

        setWorkspaces(nextWorkspaces);
        setOpenWorkspaceIds(tabState.openIds);
        setActiveWorkspaceId(nextActive);
        if (typeof window !== 'undefined') {
          window.dispatchEvent(new Event('mothership:workspace-removed'));
        }
      } catch (caught) {
        if (caught instanceof ApiClientError && caught.isUnauthorized) {
          onUnauthorized();
        }
        const message = caught instanceof Error ? caught.message : 'Could not remove workspace.';
        throw caught instanceof Error ? caught : new Error(message);
      }
    },
    [onUnauthorized],
  );

  const toggleSidebar = useCallback(() => {
    setSidebarCollapsed((current) => !current);
  }, []);

  const expandSidebar = useCallback(() => {
    setSidebarCollapsed(false);
  }, []);

  /**
   * E3: below `lg` the sidebar is off-canvas, so the same control opens and
   * closes a drawer instead of collapsing a column. Desktop keeps the collapse.
   */
  const openMobileSidebar = useCallback(() => setMobileSidebarOpen(true), []);
  const closeMobileSidebar = useCallback(() => setMobileSidebarOpen(false), []);

  const activeWorkspace = useMemo(
    () =>
      workspaces.find(
        (workspace) =>
          workspace.id === activeWorkspaceId && openWorkspaceIds.includes(workspace.id),
      ) ?? null,
    [workspaces, activeWorkspaceId, openWorkspaceIds],
  );

  const value = useMemo<WorkspaceStoreValue>(
    () => ({
      workspaces,
      openWorkspaceIds,
      activeWorkspace,
      appMode,
      setAppMode,
      system,
      healthy,
      healthLoading,
      loading,
      error,
      sidebarCollapsed,
      mobileSidebarOpen,
      drawer,
      cloneModalOpen,
      cloneModalTrigger,
      settingsOpen,
      settingsTrigger,
      refresh,
      refreshHealth,
      selectWorkspace,
      closeWorkspace,
      addWorkspace,
      removeWorkspace,
      toggleSidebar,
      expandSidebar,
      openMobileSidebar,
      closeMobileSidebar,
      setDrawer,
      openCloneModal,
      setCloneModalOpen,
      openSettings,
      setSettingsOpen,
    }),
    [
      workspaces,
      openWorkspaceIds,
      activeWorkspace,
      appMode,
      setAppMode,
      system,
      healthy,
      healthLoading,
      loading,
      error,
      sidebarCollapsed,
      mobileSidebarOpen,
      drawer,
      cloneModalOpen,
      cloneModalTrigger,
      settingsOpen,
      settingsTrigger,
      refresh,
      refreshHealth,
      selectWorkspace,
      closeWorkspace,
      addWorkspace,
      removeWorkspace,
      toggleSidebar,
      expandSidebar,
      openMobileSidebar,
      closeMobileSidebar,
      openCloneModal,
      openSettings,
    ],
  );

  return <WorkspaceStoreContext.Provider value={value}>{children}</WorkspaceStoreContext.Provider>;
}

export function useWorkspaceStore(): WorkspaceStoreValue {
  const value = useContext(WorkspaceStoreContext);

  if (!value) {
    throw new Error('useWorkspaceStore must be used inside <WorkspaceProvider>');
  }

  return value;
}
