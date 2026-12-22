import { useEscapeKey } from '@/hooks/use-escape-key';
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type PointerEvent as ReactPointerEvent,
} from 'react';
import {
  ChevronRight,
  Home,
  LayoutSidebar,
  Plus,
  Search,
  Settings,
  Trash,
} from '@neaticons/react';
import type { SessionDto } from '@mothership/shared';
import { Spinner } from '@/components/ui/spinner';
import { VibeGlyph } from '@/components/brand/VibeGlyph';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Skeleton } from '@/components/ui/skeleton';
import { Alert, AlertContent, AlertDescription, AlertIcon } from '@/components/motion/alert';
import { useAppViewStore } from '@/store/app-view-store';
import { useForceStore } from '@/store/force-store';
import { useCommandStore } from '@/store/command-store';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';
import {
  clampSidebarWidth,
  DEFAULT_SIDEBAR_WIDTH,
  MAX_SIDEBAR_WIDTH,
  MIN_SIDEBAR_WIDTH,
  updatePreferences,
  usePreferences,
} from '@/lib/preferences';
import { cn, formatRelativeTime } from '@/lib/utils';
import { forceRunDotClass, forceRunStatusLabel } from '@/lib/force-ui';
import { useOpenFolder } from '@/hooks/use-open-folder';

const FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';

const QUIET_BUTTON =
  'flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground disabled:cursor-not-allowed disabled:text-muted-foreground';

const graphemes = new Intl.Segmenter(undefined, { granularity: 'grapheme' });

/** Identity tile (DESIGN.md §5.7): first letter of a project. */
function IdentityTile({ label, size = 20 }: { label: string; size?: 20 | 24 }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        'grid shrink-0 place-items-center rounded-md bg-muted font-medium leading-none text-muted-foreground',
        size === 24 ? 'h-6 w-6 text-micro' : 'h-5 w-5 text-micro',
      )}
    >
      {graphemes.segment(label.trim()).containing(0)?.segment.toLocaleUpperCase() ?? '?'}
    </span>
  );
}

/**
 * Sidebar (DESIGN.md §5.6): a quiet, single-column rail — brand, one primary
 * action, search, projects with their sessions, chats, Force runs and Settings.
 * Collapses to the `56px` icon rail (`Ctrl+B`) and resizes `200–360px` via the
 * trailing separator.
 */
export function RailPanel() {
  const { view, goToCockpit, goToWorkspace: showWorkspace } = useAppViewStore();
  const {
    workspaces,
    activeWorkspace,
    appMode,
    setAppMode,
    compactRail,
    railCollapsed,
    toggleRail,
    inspectorOpen,
    inspectorTab,
    openInspector,
    openFolderBusy,
    openFolderError,
    clearOpenFolderError,
    selectWorkspace,
    openSettings,
  } = useWorkspaceStore();
  const {
    codeSessions,
    chatSessions,
    activeSession,
    sessionsLoading,
    selectSession,
    createSession,
    createChatSession,
    deleteSession,
    selectedProvider,
  } = useSessionStore();
  const { runs: forceRuns, run: selectedForceRun, selectRun: selectForceRun } = useForceStore();
  const openFolderFlow = useOpenFolder();
  const { openPalette } = useCommandStore();
  const preferences = usePreferences();
  const railWidth = preferences.sidebarWidth;
  function closeDrawer() {
    if (compactRail && !railCollapsed) toggleRail();
  }
  useEscapeKey(compactRail && !railCollapsed, closeDrawer, 15);
  function goToWorkspace() {
    closeDrawer();
    showWorkspace();
  }

  const asideRef = useRef<HTMLElement>(null);
  const expandRef = useRef<HTMLButtonElement>(null);
  const wasOpen = useRef(false);
  useEffect(() => {
    const open = compactRail && !railCollapsed;
    if (open) asideRef.current?.querySelector('button')?.focus();
    else if (wasOpen.current && document.activeElement === document.body) expandRef.current?.focus();
    wasOpen.current = open;
  }, [compactRail, railCollapsed]);
  const stopResizeRef = useRef<(() => void) | null>(null);

  const [creating, setCreating] = useState(false);
  const [expandedIds, setExpandedIds] = useState<Set<string>>(() => new Set());
  const [deleteTarget, setDeleteTarget] = useState<SessionDto | null>(null);
  const [deletingSession, setDeletingSession] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);

  const activeWorkspaceId = activeWorkspace?.id ?? null;

  // The active project's session tree is expanded by default.
  useEffect(() => {
    if (!activeWorkspaceId) return;
    setExpandedIds((current) => {
      if (current.has(activeWorkspaceId)) return current;
      const next = new Set(current);
      next.add(activeWorkspaceId);
      return next;
    });
  }, [activeWorkspaceId]);

  useEffect(() => () => stopResizeRef.current?.(), []);

  const isRtl = useCallback((): boolean => {
    const aside = asideRef.current;
    return aside ? getComputedStyle(aside).direction === 'rtl' : false;
  }, []);

  function handleResizePointerDown(event: ReactPointerEvent<HTMLDivElement>): void {
    if (event.button !== 0) return;
    event.preventDefault();
    stopResizeRef.current?.();

    const pointerId = event.pointerId;
    const startX = event.clientX;
    const startWidth = railWidth;
    const rtl = isRtl();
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
    const rtl = isRtl();
    let next: number | null = null;
    if (event.key === 'ArrowLeft') next = railWidth + (rtl ? 16 : -16);
    else if (event.key === 'ArrowRight') next = railWidth + (rtl ? -16 : 16);
    else if (event.key === 'Home') next = MIN_SIDEBAR_WIDTH;
    else if (event.key === 'End') next = MAX_SIDEBAR_WIDTH;
    if (next === null) return;
    event.preventDefault();
    updatePreferences({ sidebarWidth: clampSidebarWidth(next) });
  }

  const sessionsByWorkspace = useMemo(() => {
    const grouped = new Map<string, SessionDto[]>();
    for (const session of codeSessions) {
      if (!session.workspace_id) continue;
      const list = grouped.get(session.workspace_id);
      if (list) list.push(session);
      else grouped.set(session.workspace_id, [session]);
    }
    return grouped;
  }, [codeSessions]);

  // The primary action follows the current mode: a project session in Code
  // mode with an open project, a chat otherwise.
  const primaryIsSession = appMode === 'code' && activeWorkspace !== null;
  const primaryDisabled = creating || !selectedProvider || (primaryIsSession && !activeWorkspace);

  async function handlePrimaryAction(): Promise<void> {
    if (primaryDisabled) return;
    setCreating(true);
    try {
      if (primaryIsSession) await createSession();
      else await createChatSession();
      goToWorkspace();
    } finally {
      setCreating(false);
    }
  }

  async function startChat(): Promise<void> {
    if (creating || !selectedProvider) return;
    setCreating(true);
    try {
      await createChatSession();
      goToWorkspace();
    } finally {
      setCreating(false);
    }
  }

  async function startSessionIn(workspaceId: string): Promise<void> {
    if (creating || !selectedProvider) return;
    setCreating(true);
    try {
      selectWorkspace(workspaceId);
      setAppMode('code');
      await createSession(workspaceId);
      goToWorkspace();
    } finally {
      setCreating(false);
    }
  }

  function toggleExpanded(id: string): void {
    setExpandedIds((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  function openWorkspace(workspaceId: string): void {
    selectWorkspace(workspaceId);
    setAppMode('code');
    goToWorkspace();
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
      setDeleteError(caught instanceof Error ? caught.message : 'Could not delete this conversation.');
    } finally {
      setDeletingSession(false);
    }
  }

  const deleteDialog = (
    <Dialog open={deleteTarget !== null} onOpenChange={handleDeleteDialogChange}>
      <DialogContent className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-sm flex-col gap-4 overflow-y-auto p-4 sm:max-w-sm">
        <DialogHeader>
          <DialogTitle className="text-title">Delete conversation?</DialogTitle>
        </DialogHeader>

        <p className="text-body text-muted-foreground">
          <span className="font-medium text-foreground">{deleteTarget?.title}</span> will be removed
          from your list.
        </p>

        {deleteError ? (
          <Alert variant="destructive" role="alert" className="rounded-lg px-2.5 py-2 text-micro">
            <AlertIcon />
            <AlertContent>
              <AlertDescription className="text-current">{deleteError}</AlertDescription>
            </AlertContent>
          </Alert>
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
            <span>{deletingSession ? 'Deleting…' : 'Delete'}</span>
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );

  if (railCollapsed) {
    return (
      <>
        <aside
          aria-label="Navigation"
          data-rail="collapsed"
          className="flex w-14 max-sm:w-12 shrink-0 flex-col items-center gap-1 border-e border-border bg-sidebar py-2"
        >
          <button
            type="button"
            ref={expandRef}
            aria-label="Expand sidebar"
            title="Expand sidebar (Ctrl B)"
            onClick={toggleRail}
            className={cn('mb-1 flex h-8 w-8 items-center justify-center rounded-lg', FOCUS_RING)}
          >
            <VibeGlyph title="Mothership Vibe" />
          </button>

          <button
            type="button"
            aria-label="Cockpit"
            title="Cockpit"
            aria-current={view === 'cockpit' ? 'page' : undefined}
            onClick={() => { closeDrawer(); goToCockpit(); }}
            className={cn(
              QUIET_BUTTON,
              'h-8 w-8 rounded-lg',
              view === 'cockpit' && 'bg-primary-surface text-primary-text',
            )}
          >
            <Home aria-hidden="true" className="h-4 w-4" />
          </button>

          <button
            type="button"
            aria-label="Search"
            title="Search (Ctrl K)"
            onClick={() => openPalette('all')}
            className={cn(QUIET_BUTTON, 'h-8 w-8 rounded-lg')}
          >
            <Search aria-hidden="true" className="h-4 w-4" />
          </button>

          <button
            type="button"
            aria-label={primaryIsSession ? 'New session' : 'New chat'}
            title={primaryIsSession ? 'New session' : 'New chat'}
            disabled={primaryDisabled}
            onClick={() => void handlePrimaryAction()}
            className={cn(
              'flex h-8 w-8 items-center justify-center rounded-lg text-foreground transition-colors duration-150 hover:bg-muted disabled:cursor-not-allowed disabled:bg-muted disabled:text-muted-foreground',
              FOCUS_RING,
            )}
          >
            <Plus aria-hidden="true" className="h-4 w-4" />
          </button>

          <div className="my-1 h-px w-6 bg-border" aria-hidden="true" />

          <div className="flex min-h-0 flex-1 flex-col items-center gap-1 overflow-y-auto">
            {workspaces.map((workspace) => (
              <button
                key={workspace.id}
                type="button"
                aria-label={workspace.name}
                title={workspace.name}
                aria-current={workspace.id === activeWorkspace?.id ? 'true' : undefined}
                onClick={() => openWorkspace(workspace.id)}
                className={cn(
                  'flex h-8 w-8 items-center justify-center rounded-lg transition-colors duration-150 hover:bg-muted',
                  workspace.id === activeWorkspace?.id && appMode === 'code' && 'bg-muted',
                  FOCUS_RING,
                )}
              >
                <IdentityTile label={workspace.name} size={20} />
              </button>
            ))}
          </div>

          <button
            type="button"
            aria-label="Settings"
            title="Settings (Ctrl ,)"
            onClick={(event) => openSettings(event.currentTarget)}
            className={cn(QUIET_BUTTON, 'h-8 w-8 rounded-lg')}
          >
            <Settings aria-hidden="true" className="h-4 w-4" />
          </button>
        </aside>
        {deleteDialog}
      </>
    );
  }

  const chatRows = chatSessions;

  return (
    <>
      <aside
        ref={asideRef}
        aria-label="Navigation"
        data-rail="expanded"
        style={{ '--rail-width': `${railWidth}px` } as React.CSSProperties}
        className="relative flex w-[var(--rail-width)] min-w-[12rem] shrink-0 flex-col border-e border-border bg-sidebar max-md:fixed max-md:inset-y-0 max-md:start-0 max-md:z-40 max-md:min-w-0 max-md:max-w-[calc(100vw-3rem)]"
      >
        {/* Brand */}
        <div className="flex h-11 shrink-0 items-center gap-2 px-3">
          <VibeGlyph title="Mothership Vibe" />
          <span className="min-w-0 flex-1 truncate text-ui font-medium text-foreground">
            Mothership Vibe
          </span>
          <button
            type="button"
            aria-label="Collapse sidebar"
            title="Collapse sidebar (Ctrl B)"
            onClick={toggleRail}
            className={QUIET_BUTTON}
          >
            <LayoutSidebar aria-hidden="true" className="h-3.5 w-3.5" />
          </button>
        </div>

        {/* Primary action + search */}
        <div className="flex shrink-0 flex-col gap-1 px-2">
          <button
            type="button"
            onClick={() => void handlePrimaryAction()}
            disabled={primaryDisabled}
            className={cn(
              'flex h-8 w-full items-center gap-2 rounded-md px-3 text-ui font-medium text-foreground transition-colors duration-150 hover:bg-muted disabled:cursor-not-allowed disabled:bg-muted disabled:text-muted-foreground',
              FOCUS_RING,
            )}
          >
            <Plus aria-hidden="true" className="h-4 w-4" />
            <span>
              {creating ? 'Starting…' : primaryIsSession ? 'New session' : 'New chat'}
            </span>
          </button>
          <button
            type="button"
            onClick={() => { closeDrawer(); goToCockpit(); }}
            aria-current={view === 'cockpit' ? 'page' : undefined}
            className={cn(
              'flex h-8 w-full items-center gap-2 rounded-md px-3 text-ui transition-colors duration-150 hover:bg-muted hover:text-foreground',
              view === 'cockpit' ? 'bg-primary-surface font-medium text-primary-text' : 'text-muted-foreground',
              FOCUS_RING,
            )}
          >
            <Home aria-hidden="true" className="h-4 w-4 shrink-0" />
            <span className="min-w-0 flex-1 truncate text-start">Cockpit</span>
          </button>
          <button
            type="button"
            onClick={() => { closeDrawer(); openPalette('all'); }}
            aria-label="Search"
            className={cn(
              'flex h-8 w-full items-center gap-2 rounded-md px-3 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground',
              FOCUS_RING,
            )}
          >
            <Search aria-hidden="true" className="h-4 w-4 shrink-0" />
            <span className="min-w-0 flex-1 truncate text-start">Search</span>
          </button>
        </div>

        {/* Projects, chats and Force runs */}
        <div className="mt-2 min-h-0 flex-1 overflow-y-auto px-2 pb-2">
          <div className="flex h-7 shrink-0 items-center justify-between px-1.5">
            <span className="label-micro">Projects</span>
            <button
              type="button"
              aria-label="Open folder"
              title="Open folder"
              disabled={openFolderBusy}
              onClick={() => void openFolderFlow()}
              className={QUIET_BUTTON}
            >
              {openFolderBusy ? (
                <Spinner aria-hidden="true" className="h-3 w-3 animate-spin" />
              ) : (
                <Plus aria-hidden="true" className="h-3.5 w-3.5" />
              )}
            </button>
          </div>

          {openFolderError ? (
            <Alert
              variant="destructive"
              role="alert"
              className="mx-1 mb-1 rounded-lg px-2 py-1.5 text-micro"
              contentClassName="items-start gap-2"
            >
              <AlertIcon />
              <AlertContent className="flex items-start justify-between gap-2 space-y-0">
                <AlertDescription className="min-w-0 break-words text-current">
                  {openFolderError}
                </AlertDescription>
                <button
                  type="button"
                  onClick={clearOpenFolderError}
                  className={cn('shrink-0 rounded px-1 text-current hover:bg-card', FOCUS_RING)}
                >
                  Dismiss
                </button>
              </AlertContent>
            </Alert>
          ) : null}

          {sessionsLoading && workspaces.length === 0 ? (
            <div className="flex flex-col gap-1.5 px-1.5 py-1" aria-hidden="true">
              <Skeleton className="h-4 w-3/4" />
              <Skeleton className="h-4 w-2/3" />
            </div>
          ) : workspaces.length === 0 ? (
            <p className="px-1.5 py-1 text-ui text-muted-foreground">No folders yet.</p>
          ) : (
            <ul className="flex flex-col gap-0.5">
              {workspaces.map((workspace) => {
                const isActive = workspace.id === activeWorkspace?.id && appMode === 'code';
                const workspaceSessions = sessionsByWorkspace.get(workspace.id) ?? [];
                const expanded = expandedIds.has(workspace.id);

                return (
                  <li key={workspace.id}>
                    <div
                      className={cn(
                        'group/workspace flex h-8 items-center gap-1 rounded-lg px-1.5 text-ui transition-colors duration-150',
                        isActive
                          ? 'bg-muted text-foreground'
                          : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                      )}
                    >
                      <button
                        type="button"
                        aria-label={`${expanded ? 'Collapse' : 'Expand'} sessions for ${workspace.name}`}
                        aria-expanded={expanded}
                        onClick={() => toggleExpanded(workspace.id)}
                        className={cn(
                          'flex h-6 w-5 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:text-foreground',
                          FOCUS_RING,
                        )}
                      >
                        <ChevronRight
                          aria-hidden="true"
                          className={cn(
                            'h-3 w-3 transition-transform duration-150',
                            expanded && 'rotate-90',
                          )}
                        />
                      </button>
                      <button
                        type="button"
                        aria-current={isActive ? 'true' : undefined}
                        onClick={() => openWorkspace(workspace.id)}
                        title={workspace.local_path}
                        className={cn(
                          'flex min-w-0 flex-1 items-center gap-1.5 text-start',
                          FOCUS_RING,
                        )}
                      >
                        <IdentityTile label={workspace.name} />
                        <span className="min-w-0 flex-1 truncate">{workspace.name}</span>
                      </button>
                      <button
                        type="button"
                        aria-label={`New session in ${workspace.name}`}
                        title="New session"
                        disabled={!selectedProvider || creating}
                        onClick={() => void startSessionIn(workspace.id)}
                        className={cn(
                          'flex h-6 w-6 shrink-0 items-center justify-center rounded-md text-muted-foreground opacity-0 transition-colors duration-150 hover:bg-card hover:text-foreground focus-visible:opacity-100 group-hover/workspace:opacity-100 disabled:cursor-not-allowed max-lg:opacity-100 [@media(hover:none)]:opacity-100',
                          FOCUS_RING,
                        )}
                      >
                        <Plus aria-hidden="true" className="h-3.5 w-3.5" />
                      </button>
                    </div>

                    {expanded ? (
                      workspaceSessions.length === 0 ? (
                        <p className="ms-3 border-s border-border py-1 ps-2 text-micro text-muted-foreground">
                          {sessionsLoading ? 'Loading…' : 'No sessions yet.'}
                        </p>
                      ) : (
                        <ul className="ms-3 mt-0.5 flex flex-col gap-0.5 border-s border-border ps-2">
                          {workspaceSessions.map((session) => {
                            const isCurrent = view === 'workspace' && session.id === activeSession?.id;
                            return (
                              <li
                                key={session.id}
                                className="group/session flex items-center gap-1"
                              >
                                <button
                                  type="button"
                                  aria-current={isCurrent ? 'true' : undefined}
                                  onClick={() => {
                                    selectWorkspace(workspace.id);
                                    selectSession(session.id);
                                    // Opening a session starts work: the
                                    // Cockpit must not keep the canvas.
                                    goToWorkspace();
                                  }}
                                  className={cn(
                                    'flex min-w-0 flex-1 items-center gap-2 rounded-md px-2 py-1.5 text-start text-ui transition-colors duration-150',
                                    isCurrent
                                      ? 'bg-muted font-medium text-foreground'
                                      : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                                    FOCUS_RING,
                                  )}
                                  title={session.title}
                                >
                                  <span dir="auto" className="min-w-0 flex-1 truncate">
                                    {session.title}
                                  </span>
                                  <span
                                    dir="ltr"
                                    className="shrink-0 text-micro text-muted-foreground"
                                  >
                                    {formatRelativeTime(session.last_activity_at)}
                                  </span>
                                </button>
                                <button
                                  type="button"
                                  aria-label={`Delete ${session.title}`}
                                  title="Delete"
                                  onClick={() => openDeleteSession(session)}
                                  className={cn(
                                    'flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-muted-foreground opacity-0 transition-colors duration-150 hover:bg-error-bg hover:text-error-text focus-visible:opacity-100 group-hover/session:opacity-100 group-focus-within/session:opacity-100 max-lg:opacity-100 [@media(hover:none)]:opacity-100',
                                    FOCUS_RING,
                                  )}
                                >
                                  <Trash aria-hidden="true" className="h-3.5 w-3.5" />
                                </button>
                              </li>
                            );
                          })}
                        </ul>
                      )
                    ) : null}
                  </li>
                );
              })}
            </ul>
          )}

          {/* Chats */}
          <div className="mt-3 flex h-7 shrink-0 items-center justify-between px-1.5">
            <span className="label-micro">Chats</span>
            {primaryIsSession ? (
              <button
                type="button"
                aria-label="New chat"
                title="New chat"
                disabled={!selectedProvider || creating}
                onClick={() => void startChat()}
                className={QUIET_BUTTON}
              >
                <Plus aria-hidden="true" className="h-3.5 w-3.5" />
              </button>
            ) : null}
          </div>
          {chatRows.length === 0 ? (
            <p className="px-1.5 py-1 text-ui text-muted-foreground">No chats yet.</p>
          ) : (
            <ul className="flex flex-col gap-0.5">
              {chatRows.map((session) => {
                const isCurrent = view === 'workspace' && session.id === activeSession?.id && appMode === 'chat';
                return (
                  <li key={session.id} className="group/session flex items-center gap-1">
                    <button
                      type="button"
                      aria-current={isCurrent ? 'true' : undefined}
                      onClick={() => { selectSession(session.id); goToWorkspace(); }}
                      className={cn(
                        'flex min-w-0 flex-1 items-center gap-2 rounded-md px-2 py-1.5 text-start text-ui transition-colors duration-150',
                        isCurrent
                          ? 'bg-muted font-medium text-foreground'
                          : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                        FOCUS_RING,
                      )}
                      title={session.title}
                    >
                      <span dir="auto" className="min-w-0 flex-1 truncate">
                        {session.title}
                      </span>
                      <span dir="ltr" className="shrink-0 text-micro text-muted-foreground">
                        {formatRelativeTime(session.last_activity_at)}
                      </span>
                    </button>
                    <button
                      type="button"
                      aria-label={`Delete ${session.title}`}
                      title="Delete"
                      onClick={() => openDeleteSession(session)}
                      className={cn(
                        'flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-muted-foreground opacity-0 transition-colors duration-150 hover:bg-error-bg hover:text-error-text focus-visible:opacity-100 group-hover/session:opacity-100 group-focus-within/session:opacity-100 max-lg:opacity-100 [@media(hover:none)]:opacity-100',
                        FOCUS_RING,
                      )}
                    >
                      <Trash aria-hidden="true" className="h-3.5 w-3.5" />
                    </button>
                  </li>
                );
              })}
            </ul>
          )}

          {/* Force runs */}
          {forceRuns.length > 0 ? (
            <div className="mt-3">
              <div className="flex h-7 shrink-0 items-center px-1.5">
                <span className="label-micro">Force runs</span>
              </div>
              <ul aria-label="Force runs" className="flex flex-col gap-0.5">
                {forceRuns.map((forceRun) => {
                  const selected =
                    selectedForceRun?.id === forceRun.id &&
                    inspectorOpen &&
                    inspectorTab === 'force';
                  const finishedAt = forceRun.finished_at ?? forceRun.updated_at;
                  return (
                    <li key={forceRun.id}>
                      <button
                        type="button"
                        data-force-run={forceRun.id}
                        title={`${forceRunStatusLabel(forceRun.status)} · ${forceRun.title}`}
                        aria-current={selected ? 'true' : undefined}
                        onClick={() => {
                          closeDrawer();
                          void selectForceRun(forceRun.id);
                          openInspector('force');
                        }}
                        className={cn(
                          'flex h-8 w-full items-center gap-2 rounded-lg px-2 text-start text-ui transition-colors duration-150 hover:bg-muted hover:text-foreground',
                          selected
                            ? 'bg-muted font-medium text-foreground'
                            : 'text-muted-foreground',
                          FOCUS_RING,
                        )}
                      >
                        <span
                          aria-hidden="true"
                          className={cn(
                            'h-1.5 w-1.5 shrink-0 rounded-full',
                            forceRunDotClass(forceRun.status),
                          )}
                        />
                        <span title={forceRun.title} className="min-w-0 flex-1 truncate">{forceRun.title}</span>
                        <span className="shrink-0 text-micro text-muted-foreground">
                          {formatRelativeTime(finishedAt)}
                        </span>
                      </button>
                    </li>
                  );
                })}
              </ul>
            </div>
          ) : null}
        </div>

        {/* Footer */}
        <div className="shrink-0 border-t border-border p-2">
          <button
            type="button"
            aria-label="Settings"
            onClick={(event) => openSettings(event.currentTarget)}
            className={cn(
              'flex h-8 w-full items-center gap-2 rounded-md px-3 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground',
              FOCUS_RING,
            )}
          >
            <Settings aria-hidden="true" className="h-4 w-4 shrink-0" />
            <span>Settings</span>
          </button>
        </div>

        {/* Resize handle (DESIGN.md §5.6) */}
        <div
          role="separator"
          aria-orientation="vertical"
          aria-label="Resize sidebar"
          aria-valuemin={MIN_SIDEBAR_WIDTH}
          aria-valuemax={MAX_SIDEBAR_WIDTH}
          aria-valuenow={railWidth}
          tabIndex={0}
          onPointerDown={handleResizePointerDown}
          onKeyDown={handleResizeKeyDown}
          onDoubleClick={() => updatePreferences({ sidebarWidth: DEFAULT_SIDEBAR_WIDTH })}
          className={cn(
            'absolute inset-y-0 end-0 z-20 w-1.5 cursor-col-resize touch-none transition-colors duration-150 hover:bg-ring',
            FOCUS_RING,
          )}
        />
      </aside>
      {deleteDialog}
    </>
  );
}
