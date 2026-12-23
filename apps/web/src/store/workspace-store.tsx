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
import { pickFolder } from '@/lib/desktop';
import { LatestRequest, applyLatestSettled } from '@/lib/latest-request';
import type { SettingsSection } from '@/lib/settings-sections';
import {
  closeWorkspaceTab,
  openWorkspaceTab,
  reconcileOpenTabs,
  removeWorkspaceTabs,
} from '@/lib/workspace-tabs';

/**
 * UI shell state (ARCHITECTURE.md §4.1, DESIGN.md §5.6 / §6.2).
 *
 * One lightweight context owns the Vibe Shell: open workspaces, the active
 * workspace, app mode, the rail and inspector panels, Settings, and the Open
 * Folder flow. Server data stays plain typed fetches.
 */
export type AppMode = 'code' | 'chat';
export type InspectorTab = 'context' | 'preview' | 'files' | 'document' | 'force' | 'timeline';

interface WorkspaceStoreValue {
  workspaces: WorkspaceDto[];
  /** Non-destructive open strip; closed workspaces stay in `workspaces`. */
  openWorkspaceIds: string[];
  activeWorkspace: WorkspaceDto | null;
  appMode: AppMode;
  setAppMode: (mode: AppMode) => void;
  system: SystemInfo | null;
  healthy: boolean;
  healthLoading: boolean;
  loading: boolean;
  error: string | null;
  /** Rail panel expanded (`256px`) or collapsed to the `56px` icon rail. */
  railCollapsed: boolean;
  compactRail: boolean;
  toggleRail: () => void;
  expandRail: () => void;
  /** Right inspector dock (Context / Preview / Files / Timeline / Document / Force). */
  inspectorOpen: boolean;
  inspectorTab: InspectorTab;
  toggleInspector: () => void;
  openInspector: (tab?: InspectorTab) => void;
  closeInspector: () => void;
  setInspectorTab: (tab: InspectorTab) => void;
  /** Settings → Appearance etc. */
  settingsOpen: boolean;
  settingsTrigger: HTMLElement | null;
  settingsSection: SettingsSection | null;
  /** Open Folder flow: native picker → POST /workspaces → rail workspace + tab. */
  openFolderBusy: boolean;
  openFolderError: string | null;
  openFolder: () => Promise<WorkspaceDto | null>;
  clearOpenFolderError: () => void;
  refresh: () => Promise<void>;
  refreshHealth: () => Promise<void>;
  /** Re-read GET /system (capabilities/shell policy) after a Settings change. */
  refreshSystem: () => Promise<void>;
  selectWorkspace: (id: string) => void;
  closeWorkspace: (id: string) => void;
  addWorkspace: (workspace: WorkspaceDto) => void;
  removeWorkspace: (id: string, purgeFiles?: boolean) => Promise<void>;
  openSettings: (trigger?: HTMLElement | null, section?: SettingsSection) => void;
  setSettingsOpen: (open: boolean) => void;
  clearSettingsSection: () => void;
}

const WorkspaceStoreContext = createContext<WorkspaceStoreValue | null>(null);

interface WorkspaceProviderProps {
  children: ReactNode;
  /** Called when any request comes back 401 so the shell can react. */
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
  const [desktopCollapsed, setDesktopCollapsed] = useState(false);
  const [compactRail, setCompactRail] = useState(() => typeof window !== 'undefined' && window.matchMedia('(max-width: 767px)').matches);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const railCollapsed = compactRail ? !drawerOpen : desktopCollapsed;

  useEffect(() => {
    const query = window.matchMedia('(max-width: 767px)');
    const resize = () => {
      setCompactRail(query.matches);
      setDrawerOpen(false);
    };
    query.addEventListener('change', resize);
    return () => query.removeEventListener('change', resize);
  }, []);
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const [inspectorTab, setInspectorTabState] = useState<InspectorTab>('context');
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsTrigger, setSettingsTrigger] = useState<HTMLElement | null>(null);
  const [settingsSection, setSettingsSection] = useState<SettingsSection | null>(null);
  const [openFolderBusy, setOpenFolderBusy] = useState(false);
  const [openFolderError, setOpenFolderError] = useState<string | null>(null);

  /**
   * Refs mirror the latest committed state so async refreshes and callbacks
   * compute transitions once, outside deferred React state updaters.
   */
  const workspacesRef = useRef<WorkspaceDto[]>([]);
  const openWorkspaceIdsRef = useRef<string[]>([]);
  const knownWorkspaceIdsRef = useRef<string[]>([]);
  const activeWorkspaceIdRef = useRef<string | null>(null);
  const appModeRef = useRef(appMode);
  const hasLoadedRef = useRef(false);
  const listRequestRef = useRef(new LatestRequest());
  const healthRequestRef = useRef(new LatestRequest());
  const systemRequestRef = useRef(new LatestRequest());
  const openFolderBusyRef = useRef(false);

  workspacesRef.current = workspaces;
  openWorkspaceIdsRef.current = openWorkspaceIds;
  activeWorkspaceIdRef.current = activeWorkspaceId;
  appModeRef.current = appMode;

  const openSettings = useCallback((trigger?: HTMLElement | null, section?: SettingsSection) => {
    setSettingsTrigger(trigger ?? null);
    setSettingsSection(section ?? null);
    setSettingsOpen(true);
  }, []);

  const clearSettingsSection = useCallback(() => {
    setSettingsSection(null);
  }, []);

  const setAppMode = useCallback((mode: AppMode) => {
    setAppModeState(mode);
    appModeRef.current = mode;
    try {
      if (typeof window !== 'undefined') window.localStorage.setItem('mothership.appMode', mode);
    } catch {
      // Storage can be unavailable (private mode/quota); mode still works in memory.
    }
    // DESIGN.md §5.6: Chat Mode closes the Files/Preview tabs, Code Mode closes Document.
    setInspectorTabState((current) => {
      if (
        mode === 'chat' &&
        (current === 'files' || current === 'timeline' || current === 'preview')
      ) {
        return 'context';
      }
      if (mode === 'code' && current === 'document') return 'context';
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
      collectPaginated((cursor) => api.workspaces.list({ limit: 100, cursor })),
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

  /**
   * Open Folder (DESIGN.md §6.1): native folder picker → register the local
   * folder → the workspace appears in the rail and its tab opens. Returns the
   * created workspace so the caller can start a session for it.
   */
  const openFolder = useCallback(async (): Promise<WorkspaceDto | null> => {
    if (openFolderBusyRef.current) return null;
    openFolderBusyRef.current = true;
    setOpenFolderBusy(true);
    setOpenFolderError(null);
    try {
      const path = await pickFolder();
      if (!path) return null;

      const created = await api.workspaces.create({ local_path: path });
      addWorkspace(created);
      return created;
    } catch (caught) {
      if (caught instanceof ApiClientError && caught.isUnauthorized) {
        onUnauthorized();
        return null;
      }
      let message: string;
      if (caught instanceof ApiClientError) {
        if (caught.status === 409) message = 'That folder is already open as a workspace.';
        else if (caught.status === 400) message = caught.message || 'That folder cannot be opened.';
        else message = caught.message;
      } else if (caught instanceof Error && /Desktop bridge/i.test(caught.message)) {
        message = 'Open Folder needs the desktop app.';
      } else {
        message = 'Could not open that folder. Check that it exists and try again.';
      }
      setOpenFolderError(message);
      return null;
    } finally {
      openFolderBusyRef.current = false;
      setOpenFolderBusy(false);
    }
  }, [addWorkspace, onUnauthorized]);

  const clearOpenFolderError = useCallback(() => setOpenFolderError(null), []);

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
        // Closed workspaces stay closed; removing the last open tab leaves none active.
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

  const toggleRail = useCallback(() => {
    if (compactRail) setDrawerOpen((open) => !open);
    else setDesktopCollapsed((collapsed) => !collapsed);
  }, [compactRail]);
  const expandRail = useCallback(() => {
    if (compactRail) setDrawerOpen(true);
    else setDesktopCollapsed(false);
  }, [compactRail]);

  const toggleInspector = useCallback(() => setInspectorOpen((current) => !current), []);
  const closeInspector = useCallback(() => setInspectorOpen(false), []);
  const setInspectorTab = useCallback((tab: InspectorTab) => {
    setInspectorTabState(tab);
  }, []);
  const openInspector = useCallback((tab?: InspectorTab) => {
    if (tab) {
      const mode = appModeRef.current;
      if ((tab === 'files' || tab === 'timeline' || tab === 'preview') && mode === 'chat') {
        setInspectorTabState('context');
      } else if (tab === 'document' && mode === 'code') {
        setInspectorTabState('context');
      } else {
        setInspectorTabState(tab);
      }
    }
    setInspectorOpen(true);
  }, []);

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
      railCollapsed,
      compactRail,
      toggleRail,
      expandRail,
      inspectorOpen,
      inspectorTab,
      toggleInspector,
      openInspector,
      closeInspector,
      setInspectorTab,
      settingsOpen,
      settingsTrigger,
      settingsSection,
      openFolderBusy,
      openFolderError,
      openFolder,
      clearOpenFolderError,
      refresh,
      refreshHealth,
      refreshSystem,
      selectWorkspace,
      closeWorkspace,
      addWorkspace,
      removeWorkspace,
      openSettings,
      setSettingsOpen,
      clearSettingsSection,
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
      railCollapsed,
      compactRail,
      toggleRail,
      expandRail,
      inspectorOpen,
      inspectorTab,
      toggleInspector,
      openInspector,
      closeInspector,
      setInspectorTab,
      settingsOpen,
      settingsTrigger,
      settingsSection,
      openFolderBusy,
      openFolderError,
      openFolder,
      clearOpenFolderError,
      refresh,
      refreshHealth,
      refreshSystem,
      selectWorkspace,
      closeWorkspace,
      addWorkspace,
      removeWorkspace,
      openSettings,
      clearSettingsSection,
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
