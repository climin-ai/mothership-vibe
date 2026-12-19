import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type PointerEvent as ReactPointerEvent,
} from 'react';
import { ChevronDown, Chat, Code, FileText, Settings, Home, Search, Plus, Logout, Trash, Close } from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import type { SessionDto, WorkspaceDto } from '@mothership/shared';
import {
  clampSidebarWidth,
  DEFAULT_SIDEBAR_WIDTH,
  MAX_SIDEBAR_WIDTH,
  MIN_SIDEBAR_WIDTH,
  updatePreferences,
  usePreferences,
} from '@/lib/preferences';
import { getTabbableElements, isVisibleElement } from '@/lib/focus';
import { useEscapeKey } from '@/hooks/use-escape-key';
import { cn, formatRelativeTime } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Skeleton } from '@/components/ui/skeleton';
import { useInspectorStore } from '@/store/inspector-store';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

/**
 * Zone 2 — Left collapsible sidebar (DESIGN.md §6.2).
 *
 * Quick actions, live session search, the PLAN.md automations entry and the VPS
 * projects accordion with nested chat sessions. Loading uses solid skeleton
 * rows; an empty project says so rather than rendering a blank panel.
 */
export function LeftSidebar({ onSignOut }: { onSignOut: () => void }) {
  const {
    workspaces,
    activeWorkspace,
    selectWorkspace,
    healthy,
    healthLoading,
    sidebarCollapsed,
    mobileSidebarOpen,
    closeMobileSidebar,
    openMobileSidebar,
    expandSidebar,
    openSettings,
    openCloneModal,
    drawer,
    setDrawer,
    appMode,
    setAppMode,
  } = useWorkspaceStore();
  const { refreshPlan } = useInspectorStore();

  const {
    codeSessions,
    chatSessions,
    activeSession,
    sessionsLoading,
    sessionQuery,
    setSessionQuery,
    selectSession,
    createSession,
    createChatSession,
    deleteSession,
    selectedProvider,
  } = useSessionStore();

  const preferences = usePreferences();
  const sidebarWidth = preferences.sidebarWidth;
  const asideRef = useRef<HTMLElement>(null);
  const stopResizeRef = useRef<(() => void) | null>(null);

  const [creating, setCreating] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<SessionDto | null>(null);
  const [deletingSession, setDeletingSession] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  /** Explicit Ctrl/Cmd+K activation takes priority over initial drawer focus. */
  const searchFocusRequestedRef = useRef(false);

  // G8: clean up a live resize if the sidebar unmounts mid-drag.
  useEffect(() => () => stopResizeRef.current?.(), []);

  /** RTL-aware: dragging the trailing edge outward widens the sidebar. */
  function isRtlSidebar(): boolean {
    const aside = asideRef.current;
    return aside ? getComputedStyle(aside).direction === 'rtl' : false;
  }

  function handleResizePointerDown(event: ReactPointerEvent<HTMLDivElement>): void {
    if (event.button !== 0) return;
    event.preventDefault();
    stopResizeRef.current?.();

    const pointerId = event.pointerId;
    const startX = event.clientX;
    const startWidth = sidebarWidth;
    const rtl = isRtlSidebar();
    const previousUserSelect = document.body.style.userSelect;
    document.body.style.userSelect = 'none';

    function onPointerMove(moveEvent: PointerEvent): void {
      if (moveEvent.pointerId !== pointerId) return;
      const delta = (moveEvent.clientX - startX) * (rtl ? -1 : 1);
      updatePreferences({ sidebarWidth: clampSidebarWidth(startWidth + delta) });
    }

    function stop(): void {
      window.removeEventListener('pointermove', onPointerMove);
      window.removeEventListener('pointerup', stop);
      window.removeEventListener('pointercancel', stop);
      document.body.style.userSelect = previousUserSelect;
      if (stopResizeRef.current === stop) stopResizeRef.current = null;
    }

    stopResizeRef.current = stop;
    window.addEventListener('pointermove', onPointerMove);
    window.addEventListener('pointerup', stop);
    window.addEventListener('pointercancel', stop);
  }

  function handleResizeKeyDown(event: ReactKeyboardEvent<HTMLDivElement>): void {
    const rtl = isRtlSidebar();
    let next: number | null = null;

    if (event.key === 'ArrowLeft') {
      next = sidebarWidth + (rtl ? 16 : -16);
    } else if (event.key === 'ArrowRight') {
      next = sidebarWidth + (rtl ? -16 : 16);
    } else if (event.key === 'Home') {
      next = MIN_SIDEBAR_WIDTH;
    } else if (event.key === 'End') {
      next = MAX_SIDEBAR_WIDTH;
    }

    if (next === null) return;
    event.preventDefault();
    updatePreferences({ sidebarWidth: clampSidebarWidth(next) });
  }

  /** E3-R1: Escape closes the mobile drawer and puts focus back on its trigger. */
  useEscapeKey(
    mobileSidebarOpen,
    () => {
      closeMobileSidebar();
      document.getElementById('mobile-sidebar-trigger')?.focus();
      return true;
    },
    15,
  );

  // Modal sidebar focus: receive focus on open, contain Tab, and restore to a
  // visible trigger when closed by the backdrop or a selection.
  const mobileSidebarWasOpenRef = useRef(false);
  useEffect(() => {
    if (!mobileSidebarOpen) {
      if (mobileSidebarWasOpenRef.current) {
        const trigger = document.getElementById('mobile-sidebar-trigger');
        if (trigger && trigger.getClientRects().length > 0) trigger.focus();
      }
      mobileSidebarWasOpenRef.current = false;
      return;
    }
    mobileSidebarWasOpenRef.current = true;

    const frame = requestAnimationFrame(() => {
      if (searchFocusRequestedRef.current) {
        searchFocusRequestedRef.current = false;
        searchRef.current?.focus();
        return;
      }
      const aside = asideRef.current;
      if (!aside) return;
      const first = getTabbableElements(aside)[0];
      first?.focus();
    });

    function onKeyDown(event: KeyboardEvent): void {
      if (event.key !== 'Tab') return;
      const aside = asideRef.current;
      if (!aside) return;
      const focusable = getTabbableElements(aside);
      if (focusable.length === 0) return;
      const first = focusable[0] as HTMLElement;
      const last = focusable[focusable.length - 1] as HTMLElement;
      const active = document.activeElement;
      if (event.shiftKey && (active === first || !aside.contains(active))) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && (active === last || !aside.contains(active))) {
        event.preventDefault();
        first.focus();
      }
    }

    window.addEventListener('keydown', onKeyDown);
    return () => {
      cancelAnimationFrame(frame);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [mobileSidebarOpen]);

  /** E3-R1: a selection or a new session closes the drawer on a phone. */
  const closeDrawerAnd = (action: () => void): void => {
    action();
    closeMobileSidebar();
  };

  // When a collapsed desktop sidebar is expanded for Ctrl/Cmd+K, focus search
  // after the rail has actually become visible.
  useEffect(() => {
    if (sidebarCollapsed || !searchFocusRequestedRef.current) return;
    const frame = requestAnimationFrame(() => {
      searchFocusRequestedRef.current = false;
      searchRef.current?.focus();
    });
    return () => cancelAnimationFrame(frame);
  }, [sidebarCollapsed]);

  // DESIGN.md §7 — Ctrl/Cmd+K focuses usable session search.
  useEffect(() => {
    function onKeyDown(event: KeyboardEvent): void {
      if (!(event.ctrlKey || event.metaKey) || event.key.toLowerCase() !== 'k') return;
      // Higher-priority modals block search activation; the mobile sidebar
      // itself does not, because search lives inside it.
      const blockingDialog = Array.from(
        document.querySelectorAll<HTMLElement>(
          '[role="dialog"][aria-modal="true"], [role="alertdialog"][aria-modal="true"]',
        ),
      ).find((element) => element.id !== 'mobile-sidebar' && isVisibleElement(element));
      if (blockingDialog) return;

      event.preventDefault();
      const mobile =
        typeof window.matchMedia === 'function' && window.matchMedia('(max-width: 1023px)').matches;
      if (mobile) {
        if (!mobileSidebarOpen) {
          searchFocusRequestedRef.current = true;
          openMobileSidebar();
        } else {
          searchRef.current?.focus();
        }
      } else if (sidebarCollapsed) {
        searchFocusRequestedRef.current = true;
        expandSidebar();
      } else {
        searchRef.current?.focus();
      }
    }

    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [mobileSidebarOpen, sidebarCollapsed, openMobileSidebar, expandSidebar]);

  const needle = sessionQuery.trim().toLowerCase();

  const sessionsByWorkspace = useMemo(() => {
    const grouped = new Map<string, SessionDto[]>();

    for (const session of codeSessions) {
      if (!session.workspace_id) continue;
      if (needle && !session.title.toLowerCase().includes(needle)) continue;
      const list = grouped.get(session.workspace_id);
      if (list) list.push(session);
      else grouped.set(session.workspace_id, [session]);
    }

    return grouped;
  }, [codeSessions, needle]);

  const visibleChatSessions = useMemo(
    () => chatSessions.filter((session) => !needle || session.title.toLowerCase().includes(needle)),
    [chatSessions, needle],
  );

  const visibleWorkspaces = useMemo<WorkspaceDto[]>(() => {
    if (!needle) return workspaces;

    // Keep a project visible when its name matches or it has a matching session.
    return workspaces.filter(
      (workspace) =>
        workspace.name.toLowerCase().includes(needle) ||
        (sessionsByWorkspace.get(workspace.id)?.length ?? 0) > 0,
    );
  }, [workspaces, needle, sessionsByWorkspace]);

  async function handleNewSession(): Promise<void> {
    if (creating || !activeWorkspace) return;
    setCreating(true);
    await createSession();
    setCreating(false);
    closeDrawerAnd(() => undefined);
  }

  async function handleNewChat(): Promise<void> {
    if (creating || !selectedProvider) return;
    setCreating(true);
    await createChatSession();
    setCreating(false);
    closeDrawerAnd(() => undefined);
  }

  function openDeleteSession(session: SessionDto): void {
    setDeleteError(null);
    setDeletingSession(false);
    setDeleteTarget(session);
  }

  function handleDeleteDialogChange(open: boolean): void {
    if (!open && deletingSession) return;
    if (!open) {
      setDeleteTarget(null);
      setDeleteError(null);
    }
  }

  async function confirmDeleteSession(): Promise<void> {
    if (!deleteTarget || deletingSession) return;
    setDeletingSession(true);
    setDeleteError(null);
    try {
      await deleteSession(deleteTarget.id);
      setDeleteTarget(null);
    } catch (caught) {
      setDeleteError(caught instanceof Error ? caught.message : 'Could not delete this session.');
    } finally {
      setDeletingSession(false);
    }
  }

  const mountPath = activeWorkspace?.local_path.replace(/\/[^/]+$/, '') ?? '/workspaces';
  const canCreateSession = Boolean(activeWorkspace && selectedProvider);
  const canCreateChat = Boolean(selectedProvider);

  /**
   * E3 — the sidebar is a column on desktop and an off-canvas drawer below `lg`.
   *
   * A fixed 240px column on a 320-390px phone consumed most of the viewport and
   * pushed the canvas off-screen. Below `lg` it slides in over the canvas instead,
   * with a dismissible backdrop; from `lg` up the original collapse behaviour is
   * unchanged.
   */
  return (
    <>
      {mobileSidebarOpen ? (
        <button
          type="button"
          aria-label="Close sidebar"
          onClick={closeMobileSidebar}
          className="fixed inset-0 z-30 bg-backdrop lg:hidden"
        />
      ) : null}

      <aside
        ref={asideRef}
        id="mobile-sidebar"
        aria-label="Projects and sessions"
        role={mobileSidebarOpen ? 'dialog' : undefined}
        aria-modal={mobileSidebarOpen ? true : undefined}
        data-mobile-open={mobileSidebarOpen ? 'true' : 'false'}
        style={{ '--sidebar-width': `${sidebarWidth}px` } as CSSProperties}
        className={cn(
          'relative flex w-[240px] shrink-0 flex-col border-e border-border bg-sidebar lg:w-[var(--sidebar-width)]',
          'max-lg:fixed max-lg:inset-y-0 max-lg:start-0 max-lg:z-40 max-lg:w-[280px] max-lg:max-w-[85vw] max-lg:pb-[env(safe-area-inset-bottom)] max-lg:ps-[env(safe-area-inset-left)]',
          'max-lg:shadow-drawer max-lg:transition-transform max-lg:duration-150',
          mobileSidebarOpen
            ? 'max-lg:visible max-lg:translate-x-0'
            : 'max-lg:invisible max-lg:-translate-x-full rtl:max-lg:translate-x-full',
          sidebarCollapsed ? 'lg:hidden' : '',
        )}
      >
        {/* E3-R1: the drawer covers the top bar, so it carries its own close
            control and never traps the operator inside it. */}
        <button
          type="button"
          aria-label="Close sidebar"
          onClick={closeMobileSidebar}
          className="inline-flex max-lg:sticky max-lg:top-0 max-lg:z-10 self-end items-center justify-center rounded p-2 text-muted-foreground hover:bg-card hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring lg:hidden"
        >
          <Close aria-hidden="true" className="h-4 w-4" />
        </button>
        <div className="flex flex-col gap-1 p-2">
          <button
            type="button"
            aria-current={!activeSession ? 'page' : undefined}
            onClick={() => closeDrawerAnd(() => selectSession(null))}
            className={cn(
              'flex w-full items-center gap-2 rounded-md border-s-2 px-2 py-1.5 text-ui transition-colors duration-150 hover:bg-card hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
              !activeSession
                ? 'bg-muted font-medium text-foreground border-s-2 border-primary'
                : 'border-transparent text-muted-foreground',
            )}
          >
            <Home aria-hidden="true" className="h-3.5 w-3.5" />
            <span>Home</span>
          </button>

          <div className="relative">
            <Search
              aria-hidden="true"
              className="pointer-events-none absolute start-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-text-muted"
            />
            <Input
              ref={searchRef}
              type="search"
              value={sessionQuery}
              onChange={(event) => setSessionQuery(event.target.value)}
              placeholder="Search sessions…"
              aria-label="Search sessions"
              className="ps-7"
            />
          </div>

          <button
            type="button"
            aria-expanded={drawer === 'files'}
            onClick={() => {
              closeMobileSidebar();
              if (!activeWorkspace) {
                openCloneModal();
                return;
              }
              setAppMode('code');
              void refreshPlan();
              setDrawer('files');
            }}
            className={cn(
              'flex w-full items-center justify-between rounded-md px-2 py-1.5 text-ui transition-colors duration-150 hover:bg-card hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
              drawer === 'files' ? 'bg-muted text-foreground' : 'text-muted-foreground',
            )}
          >
            <span className="flex items-center gap-2">
              <FileText aria-hidden="true" className="h-3.5 w-3.5" />
              <span>Automations</span>
            </span>
            <span dir="ltr" className="font-mono text-code text-muted-foreground">
              /next
            </span>
          </button>

          <div role="group" aria-label="Workspace mode" className="mt-1 grid grid-cols-2 gap-1">
            <button
              type="button"
              aria-pressed={appMode === 'code'}
              onClick={() => setAppMode('code')}
              className={cn(
                'flex items-center justify-center gap-1 whitespace-nowrap rounded-md border px-1 py-1.5 text-micro transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                appMode === 'code'
                  ? 'border-border bg-muted font-medium text-foreground'
                  : 'border-transparent text-muted-foreground hover:bg-card hover:text-foreground',
              )}
            >
              <Code aria-hidden="true" className="h-3 w-3 shrink-0" />
              <span>Code Mode</span>
            </button>
            <button
              type="button"
              aria-pressed={appMode === 'chat'}
              onClick={() => setAppMode('chat')}
              className={cn(
                'flex items-center justify-center gap-1 whitespace-nowrap rounded-md border px-1 py-1.5 text-micro transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                appMode === 'chat'
                  ? 'border-border bg-muted font-medium text-foreground'
                  : 'border-transparent text-muted-foreground hover:bg-card hover:text-foreground',
              )}
            >
              <Chat aria-hidden="true" className="h-3 w-3 shrink-0" />
              <span>Chat Mode</span>
            </button>
          </div>

          {appMode === 'code' ? (
            <button
              type="button"
              onClick={() => void handleNewSession()}
              disabled={!canCreateSession || creating}
              className="mt-1 flex items-center justify-center gap-1.5 rounded-md border border-border bg-card px-2 py-1.5 text-ui text-foreground transition-colors duration-150 hover:border-border-strong hover:bg-muted disabled:cursor-not-allowed disabled:border-border disabled:bg-transparent disabled:text-muted-foreground"
            >
              <Plus aria-hidden="true" className="h-3.5 w-3.5" />
              <span>{creating ? 'Creating…' : 'New session'}</span>
            </button>
          ) : (
            <button
              type="button"
              onClick={() => void handleNewChat()}
              disabled={!canCreateChat || creating}
              className="mt-1 flex items-center justify-center gap-1.5 rounded-md border border-border bg-card px-2 py-1.5 text-ui text-foreground transition-colors duration-150 hover:border-border-strong hover:bg-muted disabled:cursor-not-allowed disabled:border-border disabled:bg-transparent disabled:text-muted-foreground"
            >
              <Plus aria-hidden="true" className="h-3.5 w-3.5" />
              <span>{creating ? 'Creating…' : 'New chat'}</span>
            </button>
          )}
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
          {appMode === 'code' ? (
            <>
              <p className="label-micro px-1 py-2">Projects</p>

              {sessionsLoading && workspaces.length === 0 ? (
                <div className="flex flex-col gap-1.5 px-1" aria-hidden="true">
                  <Skeleton className="h-4 w-3/4" />
                  <Skeleton className="h-4 w-2/3" />
                </div>
              ) : visibleWorkspaces.length === 0 ? (
                <p className="px-1 py-3 text-ui text-muted-foreground">
                  {workspaces.length === 0
                    ? 'No repositories cloned yet.'
                    : 'No sessions match that search.'}
                </p>
              ) : (
                <ul className="flex flex-col gap-0.5">
                  {visibleWorkspaces.map((workspace) => {
                    const isActive = workspace.id === activeWorkspace?.id;
                    const workspaceSessions = sessionsByWorkspace.get(workspace.id) ?? [];

                    return (
                      <li key={workspace.id}>
                        <details
                          className="group"
                          open={isActive || (needle.length > 0 && workspaceSessions.length > 0)}
                        >
                          <summary
                            className={cn(
                              'flex cursor-pointer list-none items-center gap-1.5 rounded-md px-1.5 py-1.5 text-ui transition-colors duration-150 hover:bg-card',
                              isActive
                                ? 'text-foreground font-medium'
                                : 'text-muted-foreground hover:text-foreground',
                            )}
                          >
                            <ChevronDown
                              aria-hidden="true"
                              className="h-3 w-3 shrink-0 -rotate-90 transition-transform duration-150 group-open:rotate-0"
                            />
                            <button
                              type="button"
                              onClick={() => closeDrawerAnd(() => selectWorkspace(workspace.id))}
                              className="min-w-0 flex-1 truncate text-start"
                              title={workspace.repo_url}
                            >
                              {workspace.name}
                            </button>
                            {workspace.has_plan_md ? (
                              <span dir="ltr" className="font-mono text-micro text-primary-text">
                                plan
                              </span>
                            ) : null}
                          </summary>

                          {sessionsLoading && workspaceSessions.length === 0 ? (
                            <div className="ms-6 flex flex-col gap-1 py-1" aria-hidden="true">
                              <Skeleton className="h-3 w-2/3" />
                              <Skeleton className="h-3 w-1/2" />
                            </div>
                          ) : workspaceSessions.length === 0 ? (
                            <p className="px-6 py-1.5 text-code font-mono text-muted-foreground">
                              No sessions yet
                            </p>
                          ) : (
                            <ul className="ms-3 flex flex-col gap-0.5 border-s border-border ps-2">
                              {workspaceSessions.map((session) => {
                                const isCurrent = session.id === activeSession?.id;

                                return (
                                  <li
                                    key={session.id}
                                    className="group/session flex items-center gap-1"
                                  >
                                    <button
                                      type="button"
                                      aria-current={isCurrent ? 'true' : undefined}
                                      onClick={() =>
                                        closeDrawerAnd(() => {
                                          if (session.workspace_id) {
                                            selectWorkspace(session.workspace_id);
                                          }
                                          selectSession(session.id);
                                        })
                                      }
                                      className={cn(
                                        'min-w-0 flex-1 flex flex-col rounded-md border-s-2 px-1.5 py-1 text-start transition-colors duration-150',
                                        isCurrent
                                          ? 'bg-muted font-medium text-foreground border-s-2 border-primary'
                                          : 'border-transparent text-muted-foreground hover:bg-card hover:text-foreground',
                                      )}
                                      title={session.title}
                                    >
                                      <span dir="auto" className="truncate text-ui">
                                        {session.title}
                                      </span>
                                      <span
                                        dir="ltr"
                                        className="truncate font-mono text-code text-muted-foreground"
                                      >
                                        {formatRelativeTime(session.last_activity_at)}
                                      </span>
                                    </button>
                                    <button
                                      type="button"
                                      aria-label={`Delete ${session.title}`}
                                      title="Delete session"
                                      onClick={() => openDeleteSession(session)}
                                      className="shrink-0 h-7 w-7 flex items-center justify-center rounded-md text-muted-foreground opacity-0 group-hover/session:opacity-100 group-focus-within/session:opacity-100 focus-visible:opacity-100 max-lg:opacity-100 hover:bg-error-bg hover:text-error-text transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                                    >
                                      <Trash aria-hidden="true" className="h-3.5 w-3.5" />
                                    </button>
                                  </li>
                                );
                              })}
                            </ul>
                          )}
                        </details>
                      </li>
                    );
                  })}
                </ul>
              )}
            </>
          ) : (
            <>
              <p className="label-micro px-1 py-2">Chat Sessions</p>
              {sessionsLoading && chatSessions.length === 0 ? (
                <div className="flex flex-col gap-1.5 px-1" aria-hidden="true">
                  <Skeleton className="h-4 w-3/4" />
                  <Skeleton className="h-4 w-2/3" />
                </div>
              ) : visibleChatSessions.length === 0 ? (
                <p className="px-1 py-3 text-ui text-muted-foreground">
                  {chatSessions.length === 0
                    ? 'No chat sessions yet.'
                    : 'No chats match that search.'}
                </p>
              ) : (
                <ul className="flex flex-col gap-0.5">
                  {visibleChatSessions.map((session) => {
                    const isCurrent = session.id === activeSession?.id;
                    const modelLabel = session.model_id.split('/').pop() ?? session.model_id;

                    return (
                      <li key={session.id} className="group/session flex items-center gap-1">
                        <button
                          type="button"
                          aria-current={isCurrent ? 'true' : undefined}
                          onClick={() => closeDrawerAnd(() => selectSession(session.id))}
                          className={cn(
                            'min-w-0 flex-1 flex flex-col rounded-md border-s-2 px-1.5 py-1 text-start transition-colors duration-150',
                            isCurrent
                              ? 'bg-muted font-medium text-foreground border-s-2 border-primary'
                              : 'border-transparent text-muted-foreground hover:bg-card hover:text-foreground',
                          )}
                          title={session.title}
                        >
                          <span dir="auto" className="truncate text-ui">
                            {session.title}
                          </span>
                          <span className="mt-0.5 flex min-w-0 items-center gap-1.5">
                            <span
                              dir="ltr"
                              className="truncate font-mono text-code text-muted-foreground"
                            >
                              {formatRelativeTime(session.last_activity_at)}
                            </span>
                            <span className="max-w-[96px] truncate rounded border border-border bg-muted px-1 font-mono text-micro text-muted-foreground">
                              {modelLabel}
                            </span>
                          </span>
                        </button>
                        <button
                          type="button"
                          aria-label={`Delete ${session.title}`}
                          title="Delete session"
                          onClick={() => openDeleteSession(session)}
                          className="shrink-0 h-7 w-7 flex items-center justify-center rounded-md text-muted-foreground opacity-0 group-hover/session:opacity-100 group-focus-within/session:opacity-100 focus-visible:opacity-100 max-lg:opacity-100 hover:bg-error-bg hover:text-error-text transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                        >
                          <Trash aria-hidden="true" className="h-3.5 w-3.5" />
                        </button>
                      </li>
                    );
                  })}
                </ul>
              )}
            </>
          )}
        </div>

        {/* E4: Settings lives in the sidebar footer, reachable on desktop and in
            the off-canvas drawer. On a phone the drawer closes so the dialog is
            not buried behind it. */}
        <div className="border-t border-border px-2 py-1.5">
          <button
            type="button"
            onClick={(event) => {
              // R30: keep the mobile sidebar open beneath Settings so Escape
              // closes Settings first and a second Escape closes the sidebar.
              const trigger = event.currentTarget;
              openSettings(trigger);
            }}
            aria-label="Settings"
            className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-ui text-muted-foreground transition-colors duration-150 hover:bg-card hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            <Settings aria-hidden="true" className="h-3.5 w-3.5" />
            <span>Settings</span>
          </button>
        </div>

        <div className="flex items-center justify-between gap-1 border-t border-border px-2 py-1.5">
          <span
            dir="ltr"
            className="truncate font-mono text-code text-muted-foreground"
            title={mountPath}
          >
            {mountPath}
          </span>

          <div className="flex shrink-0 items-center gap-1">
            <span
              className="flex items-center gap-1.5 font-mono text-code text-muted-foreground"
              title={
                healthLoading
                  ? 'Checking server health'
                  : healthy
                    ? 'Server is healthy'
                    : 'Server is unavailable'
              }
            >
              <span
                aria-hidden="true"
                className={cn(
                  'h-1.5 w-1.5 rounded-full',
                  healthLoading
                    ? 'bg-muted-foreground'
                    : healthy
                      ? 'bg-success-text'
                      : 'bg-error-text',
                )}
              />
              {healthLoading ? 'Checking…' : healthy ? 'Server OK' : 'Server down'}
            </span>

            <button
              type="button"
              onClick={onSignOut}
              aria-label="Sign out"
              title="Sign out"
              className="inline-flex h-6 w-6 items-center justify-center rounded text-muted-foreground transition-colors duration-150 hover:bg-card hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              <Logout aria-hidden="true" className="h-3.5 w-3.5" />
            </button>
          </div>
        </div>

        {/* G8: desktop-only trailing-edge resize handle (180–380px, persisted). */}
        {!sidebarCollapsed ? (
          <div
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize sidebar"
            aria-valuemin={MIN_SIDEBAR_WIDTH}
            aria-valuemax={MAX_SIDEBAR_WIDTH}
            aria-valuenow={sidebarWidth}
            tabIndex={0}
            onPointerDown={handleResizePointerDown}
            onKeyDown={handleResizeKeyDown}
            onDoubleClick={() => updatePreferences({ sidebarWidth: DEFAULT_SIDEBAR_WIDTH })}
            className="absolute inset-y-0 end-0 z-20 hidden lg:flex w-2 cursor-col-resize touch-none items-center justify-center transition-colors duration-150 hover:bg-ring focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            <span aria-hidden="true" className="h-8 w-0.5 rounded-full bg-border" />
          </div>
        ) : null}
      </aside>

      <Dialog open={deleteTarget !== null} onOpenChange={handleDeleteDialogChange}>
        <DialogContent className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-sm flex-col gap-4 overflow-y-auto p-4 sm:max-w-sm">
          <DialogHeader>
            <DialogTitle className="text-title">Delete session?</DialogTitle>
          </DialogHeader>

          <p className="text-body text-muted-foreground">
            <span className="font-medium text-foreground">{deleteTarget?.title}</span> will be
            soft-deleted. Its messages, runs and tool calls stay in the database, and its
            attachments are purged.
          </p>

          {deleteError ? (
            <p role="alert" className="text-micro text-error-text">
              {deleteError}
            </p>
          ) : null}

          <div className="flex justify-end gap-2">
            <Button
              variant="outline"
              disabled={deletingSession}
              onClick={() => handleDeleteDialogChange(false)}
            >
              Cancel
            </Button>
            <Button
              variant="outline"
              disabled={deletingSession}
              onClick={() => void confirmDeleteSession()}
              className="border-error-border bg-error-bg text-error-text hover:bg-error-border hover:text-error-text"
            >
              {deletingSession ? (
                <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Trash aria-hidden="true" className="h-3.5 w-3.5" />
              )}
              <span>{deletingSession ? 'Deleting…' : 'Delete session'}</span>
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}
