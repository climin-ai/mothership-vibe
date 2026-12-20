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
  Chat,
  ChevronDown,
  ChevronRight,
  Code,
  FolderOpen,
  LayoutSidebar,
  Plus,
  Search,
  Settings,
  Sparkles,
  Trash,
  UserGroup,
} from '@neaticons/react';
import type { SessionDto } from '@mothership/shared';
import { Spinner } from '@/components/ui/spinner';
import { VibeGlyph } from '@/components/brand/VibeGlyph';
import { UsageCard } from '@/components/widgets/UsageCard';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Skeleton } from '@/components/ui/skeleton';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { useInspectorStore } from '@/store/inspector-store';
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
import { cn, formatRelativeTime, latestCompletedRun } from '@/lib/utils';
import { planCounts } from '@/lib/next-slice';
import { forceRunDotClass, forceRunStatusLabel } from '@/lib/force-ui';
import { useOpenFolder } from '@/hooks/use-open-folder';
import { MessageSearchResults } from '@/components/layout/MessageSearchResults';
import { kbdClass } from '@/components/ui/kbd';

const FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';

/** Count badge (DESIGN.md §5.7): inline, no border, right-aligned. */
function CountBadge({ count, attention }: { count: number; attention?: boolean }) {
  return (
    <span
      className={cn(
        'ms-auto inline-flex h-5 min-w-5 shrink-0 items-center justify-center rounded-full px-1.5 text-center font-mono text-micro tabular-nums',
        attention ? 'bg-primary-surface text-primary-text' : 'bg-muted text-muted-foreground',
      )}
    >
      {count}
    </span>
  );
}

/** Identity tile (DESIGN.md §5.7): first letter of a workspace or provider. */
function IdentityTile({ label, size = 20 }: { label: string; size?: 20 | 24 }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        'grid shrink-0 place-items-center rounded-md bg-muted font-medium leading-none text-muted-foreground',
        size === 24 ? 'h-6 w-6 text-micro' : 'h-5 w-5 text-micro',
      )}
    >
      {label.slice(0, 1).toUpperCase() || '?'}
    </span>
  );
}

function modelLabel(modelId: string): string {
  return modelId.split('/').pop() ?? modelId;
}

/** Latest completed run's context usage, or null when capacity is unpublished. */
function contextPercent(telemetry: { runs: Array<Record<string, unknown>> } | null): number | null {
  const latest = latestCompletedRun(telemetry?.runs);
  if (!latest || latest.context_tokens == null || latest.context_limit == null) return null;
  if (latest.context_limit <= 0) return null;
  return (latest.context_tokens / latest.context_limit) * 100;
}

/**
 * Rail panel (DESIGN.md §5.6 / §6.2): the floating start-side panel with the
 * brand row, palette trigger, count-badged nav, workspaces + session tree,
 * Forces, usage card, Settings and the provider card. Collapses to the `56px`
 * icon rail (`Ctrl+B`) and resizes `200–360px` via the trailing separator.
 */
export function RailPanel() {
  const {
    workspaces,
    activeWorkspace,
    appMode,
    setAppMode,
    railCollapsed,
    toggleRail,
    expandRail,
    openInspector,
    inspectorOpen,
    inspectorTab,
    openFolderBusy,
    openFolderError,
    clearOpenFolderError,
    selectWorkspace,
    openSettings,
    system,
  } = useWorkspaceStore();
  const {
    codeSessions,
    chatSessions,
    activeSession,
    sessionsLoading,
    sessionQuery,
    setSessionQuery,
    selectSession,
    openSessionById,
    createSession,
    createChatSession,
    deleteSession,
    selectedProvider,
    selectedModelId,
    openProviderModal,
  } = useSessionStore();
  const { plan, refreshPlan, diff, diffLoaded, telemetry } = useInspectorStore();
  const openFolderFlow = useOpenFolder();
  const { openPalette } = useCommandStore();
  const preferences = usePreferences();
  const railWidth = preferences.sidebarWidth;

  const asideRef = useRef<HTMLElement>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  const stopResizeRef = useRef<(() => void) | null>(null);

  const [creating, setCreating] = useState(false);
  const [expandedIds, setExpandedIds] = useState<Set<string>>(() => new Set());
  const [forcesOpen, setForcesOpen] = useState(true);
  const [deleteTarget, setDeleteTarget] = useState<SessionDto | null>(null);
  const [deletingSession, setDeletingSession] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);

  const activeWorkspaceId = activeWorkspace?.id ?? null;

  // The active workspace's session tree is expanded by default.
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

  // Ctrl+F: focus the live session search in the rail.
  useEffect(() => {
    function onFocusSearch(): void {
      expandRail();
      requestAnimationFrame(() => {
        searchRef.current?.focus();
        searchRef.current?.select();
      });
    }
    window.addEventListener('vibe:focus-session-search', onFocusSearch);
    return () => window.removeEventListener('vibe:focus-session-search', onFocusSearch);
  }, [expandRail]);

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

  const visibleWorkspaces = useMemo(() => {
    if (!needle) return workspaces;
    return workspaces.filter(
      (workspace) =>
        workspace.name.toLowerCase().includes(needle) ||
        (sessionsByWorkspace.get(workspace.id)?.length ?? 0) > 0,
    );
  }, [workspaces, needle, sessionsByWorkspace]);

  // P5.8: the Forces list shows the active workspace's Force runs (history +
  // live), from the Force store; a finished run re-opens read-only.
  const { runs: forceRuns, run: selectedForceRun, selectRun: selectForceRun } = useForceStore();

  const planRemaining = planCounts(plan)?.remaining ?? null;

  async function handleNewSession(): Promise<void> {
    if (creating || !activeWorkspace || !selectedProvider) return;
    setCreating(true);
    await createSession();
    setCreating(false);
  }

  async function handleNewChat(): Promise<void> {
    if (creating || !selectedProvider) return;
    setCreating(true);
    await createChatSession();
    setCreating(false);
  }

  function toggleExpanded(id: string): void {
    setExpandedIds((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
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

  const usagePercent = contextPercent(telemetry);
  const providerModel = selectedModelId ? modelLabel(selectedModelId) : '—';
  const keyringAvailable = system?.keyring?.available ?? null;
  const dataDir = system?.data_dir ?? system?.config_dir ?? 'Data directory unknown';

  const workspaceSwitcherLabel =
    appMode === 'chat' ? 'Chat Mode' : (activeWorkspace?.name ?? 'No workspace');

  const deleteDialog = (
    <Dialog open={deleteTarget !== null} onOpenChange={handleDeleteDialogChange}>
      <DialogContent className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-sm flex-col gap-4 overflow-y-auto p-4 sm:max-w-sm">
        <DialogHeader>
          <DialogTitle className="text-title">Delete session?</DialogTitle>
        </DialogHeader>

        <p className="text-body text-muted-foreground">
          <span className="font-medium text-foreground">{deleteTarget?.title}</span> will be
          soft-deleted. Its messages, runs and tool calls stay in the database, and its attachments
          are purged.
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
  );

  if (railCollapsed) {
    return (
      <>
        <aside
          aria-label="Navigation"
          data-rail="collapsed"
          className="flex w-14 shrink-0 flex-col items-center gap-1 rounded-xl border border-border bg-sidebar py-2 shadow-highlight"
        >
          <button
            type="button"
            aria-label="Expand rail (Ctrl B)"
            title="Expand rail (Ctrl B)"
            onClick={toggleRail}
            className={cn('mb-1 flex h-8 w-8 items-center justify-center rounded-lg', FOCUS_RING)}
          >
            <VibeGlyph title="Mothership Vibe" />
          </button>

          <button
            type="button"
            aria-label="Search or run a command (Ctrl K)"
            title="Search or run a command (Ctrl K)"
            onClick={() => openPalette('all')}
            className={cn(
              'flex h-8 w-8 items-center justify-center rounded-lg text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground',
              FOCUS_RING,
            )}
          >
            <Search aria-hidden="true" className="h-4 w-4" />
          </button>

          <button
            type="button"
            aria-label="Sessions"
            title="Sessions"
            aria-pressed={appMode === 'code'}
            onClick={() => setAppMode('code')}
            className={cn(
              'flex h-8 w-8 items-center justify-center rounded-lg transition-colors duration-150 hover:bg-muted hover:text-foreground',
              appMode === 'code' ? 'bg-muted font-medium text-foreground' : 'text-muted-foreground',
              FOCUS_RING,
            )}
          >
            <Code
              aria-hidden="true"
              className={cn('h-4 w-4', appMode === 'code' && 'text-primary-text')}
            />
          </button>

          <button
            type="button"
            aria-label="Chat"
            title="Chat"
            aria-pressed={appMode === 'chat'}
            onClick={() => setAppMode('chat')}
            className={cn(
              'flex h-8 w-8 items-center justify-center rounded-lg transition-colors duration-150 hover:bg-muted hover:text-foreground',
              appMode === 'chat' ? 'bg-muted font-medium text-foreground' : 'text-muted-foreground',
              FOCUS_RING,
            )}
          >
            <Chat
              aria-hidden="true"
              className={cn('h-4 w-4', appMode === 'chat' && 'text-primary-text')}
            />
          </button>

          <button
            type="button"
            aria-label="Forces"
            title="Forces"
            aria-pressed={inspectorOpen && inspectorTab === 'force'}
            onClick={() => openInspector('force')}
            className={cn(
              'flex h-8 w-8 items-center justify-center rounded-lg transition-colors duration-150 hover:bg-muted hover:text-foreground',
              inspectorOpen && inspectorTab === 'force'
                ? 'bg-muted font-medium text-foreground'
                : 'text-muted-foreground',
              FOCUS_RING,
            )}
          >
            <UserGroup aria-hidden="true" className="h-4 w-4" />
          </button>

          <div className="my-1 h-px w-6 bg-border" aria-hidden="true" />

          <div className="flex min-h-0 flex-1 flex-col items-center gap-1 overflow-y-auto">
            {workspaces.map((workspace) => (
              <button
                key={workspace.id}
                type="button"
                aria-label={workspace.name}
                title={`${workspace.name} · ${workspace.local_path}`}
                aria-current={workspace.id === activeWorkspace?.id ? 'true' : undefined}
                onClick={() => selectWorkspace(workspace.id)}
                className={cn(
                  'flex h-8 w-8 items-center justify-center rounded-lg transition-colors duration-150 hover:bg-muted',
                  workspace.id === activeWorkspace?.id && 'bg-muted',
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
            className={cn(
              'flex h-8 w-8 items-center justify-center rounded-lg text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground',
              FOCUS_RING,
            )}
          >
            <Settings aria-hidden="true" className="h-4 w-4" />
          </button>

          <button
            type="button"
            aria-label={`Provider and model: ${selectedProvider?.name ?? 'No AI provider'}, ${providerModel}`}
            title={`${selectedProvider?.name ?? 'No AI provider'} · ${providerModel}`}
            onClick={(event) => openProviderModal(event.currentTarget)}
            className={cn(
              'flex h-8 w-8 items-center justify-center rounded-lg transition-colors duration-150 hover:bg-muted',
              FOCUS_RING,
            )}
          >
            <IdentityTile label={selectedProvider?.name ?? '?'} size={24} />
          </button>
        </aside>
        {deleteDialog}
      </>
    );
  }

  return (
    <>
      <aside
        ref={asideRef}
        aria-label="Navigation"
        data-rail="expanded"
        style={{ '--rail-width': `${railWidth}px` } as React.CSSProperties}
        className="relative flex w-[var(--rail-width)] shrink-0 flex-col rounded-xl border border-border bg-sidebar shadow-highlight"
      >
        {/* Brand row */}
        <div className="flex h-12 shrink-0 items-center gap-1 px-3">
          <VibeGlyph title="Mothership Vibe" />

          <DropdownMenu>
            <DropdownMenuTrigger
              aria-label="Switch workspace"
              className={cn(
                'flex min-w-0 flex-1 items-center gap-1 rounded-md px-1.5 py-1 text-start transition-colors duration-150 hover:bg-muted',
                FOCUS_RING,
              )}
            >
              <span className="min-w-0 flex-1 truncate text-ui font-medium text-foreground">
                {workspaceSwitcherLabel}
              </span>
              <ChevronDown aria-hidden="true" className="h-3 w-3 shrink-0 text-muted-foreground" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start" className="min-w-[200px]">
              {workspaces.map((workspace) => (
                <DropdownMenuItem key={workspace.id} onClick={() => selectWorkspace(workspace.id)}>
                  <IdentityTile label={workspace.name} />
                  <span className="min-w-0 flex-1 truncate">{workspace.name}</span>
                </DropdownMenuItem>
              ))}
              <DropdownMenuItem onClick={() => void openFolderFlow()}>
                <FolderOpen aria-hidden="true" />
                <span>Open folder…</span>
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>

          <button
            type="button"
            aria-label="Search or run a command (Ctrl K)"
            title="Search or run a command (Ctrl K)"
            onClick={() => openPalette('all')}
            className={cn(
              'flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground',
              FOCUS_RING,
            )}
          >
            <Search aria-hidden="true" className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            aria-label="Collapse rail"
            title="Collapse rail (Ctrl B)"
            onClick={toggleRail}
            className={cn(
              'flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground',
              FOCUS_RING,
            )}
          >
            <LayoutSidebar aria-hidden="true" className="h-3.5 w-3.5" />
          </button>
        </div>

        {/* Palette trigger */}
        <button
          type="button"
          onClick={() => openPalette('all')}
          aria-label="Search or run a command"
          className={cn(
            'mx-2 flex h-8 shrink-0 items-center gap-2 rounded-lg border border-border bg-muted px-2 text-ui text-muted-foreground transition-colors duration-150 hover:bg-accent hover:text-foreground',
            FOCUS_RING,
          )}
        >
          <Search aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />
          <span className="min-w-0 flex-1 truncate text-start">Search or run a command…</span>
          <span className="flex shrink-0 items-center gap-0.5">
            <kbd className={kbdClass}>Ctrl</kbd>
            <kbd className={kbdClass}>K</kbd>
          </span>
        </button>

        {/* Primary nav */}
        <nav aria-label="Primary" className="mt-2 flex shrink-0 flex-col gap-0.5 px-2">
          <button
            type="button"
            aria-current={appMode === 'code' ? 'page' : undefined}
            onClick={() => setAppMode('code')}
            className={cn(
              'flex h-8 items-center gap-2 rounded-lg px-2.5 text-ui transition-colors duration-150 hover:bg-muted hover:text-foreground',
              appMode === 'code' ? 'bg-muted font-medium text-foreground' : 'text-muted-foreground',
              FOCUS_RING,
            )}
          >
            <Code
              aria-hidden="true"
              className={cn('h-4 w-4 shrink-0', appMode === 'code' && 'text-primary-text')}
            />
            <span>Sessions</span>
            <CountBadge count={codeSessions.length} attention={appMode === 'code'} />
          </button>
          <button
            type="button"
            aria-current={appMode === 'chat' ? 'page' : undefined}
            onClick={() => setAppMode('chat')}
            className={cn(
              'flex h-8 items-center gap-2 rounded-lg px-2.5 text-ui transition-colors duration-150 hover:bg-muted hover:text-foreground',
              appMode === 'chat' ? 'bg-muted font-medium text-foreground' : 'text-muted-foreground',
              FOCUS_RING,
            )}
          >
            <Chat
              aria-hidden="true"
              className={cn('h-4 w-4 shrink-0', appMode === 'chat' && 'text-primary-text')}
            />
            <span>Chat</span>
            <CountBadge count={chatSessions.length} attention={appMode === 'chat'} />
          </button>
          <button
            type="button"
            aria-pressed={inspectorOpen && inspectorTab === 'force'}
            onClick={() => openInspector('force')}
            className={cn(
              'flex h-8 items-center gap-2 rounded-lg px-2.5 text-ui transition-colors duration-150 hover:bg-muted hover:text-foreground',
              inspectorOpen && inspectorTab === 'force'
                ? 'bg-muted font-medium text-foreground'
                : 'text-muted-foreground',
              FOCUS_RING,
            )}
          >
            <UserGroup
              aria-hidden="true"
              className={cn(
                'h-4 w-4 shrink-0',
                inspectorOpen && inspectorTab === 'force' && 'text-primary-text',
              )}
            />
            <span>Forces</span>
            {forceRuns.length > 0 ? <CountBadge count={forceRuns.length} /> : null}
          </button>
          <button
            type="button"
            aria-pressed={inspectorOpen && inspectorTab === 'files'}
            onClick={() => {
              setAppMode('code');
              void refreshPlan();
              openInspector('files');
            }}
            className={cn(
              'flex h-8 items-center gap-2 rounded-lg px-2.5 text-ui transition-colors duration-150 hover:bg-muted hover:text-foreground',
              inspectorOpen && inspectorTab === 'files'
                ? 'bg-muted font-medium text-foreground'
                : 'text-muted-foreground',
              FOCUS_RING,
            )}
          >
            <Sparkles
              aria-hidden="true"
              className={cn(
                'h-4 w-4 shrink-0',
                inspectorOpen && inspectorTab === 'files' && 'text-primary-text',
              )}
            />
            <span>Automations</span>
            <span className="ms-auto font-mono text-micro text-muted-foreground">/next</span>
            {planRemaining !== null && planRemaining > 0 ? (
              <CountBadge count={planRemaining} />
            ) : null}
          </button>
        </nav>

        {/* Workspaces + sessions */}
        <div className="mt-2 flex min-h-0 flex-1 flex-col overflow-hidden">
          <div className="flex h-7 shrink-0 items-center justify-between px-2.5">
            <span className="label-micro">{appMode === 'chat' ? 'Chats' : 'Workspaces'}</span>
            <button
              type="button"
              aria-label="Open folder"
              title="Open folder"
              disabled={openFolderBusy}
              onClick={() => void openFolderFlow()}
              className={cn(
                'flex h-6 w-6 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground disabled:cursor-not-allowed disabled:text-muted-foreground',
                FOCUS_RING,
              )}
            >
              {openFolderBusy ? (
                <Spinner aria-hidden="true" className="h-3 w-3 animate-spin" />
              ) : (
                <Plus aria-hidden="true" className="h-3.5 w-3.5" />
              )}
            </button>
          </div>

          <div className="relative mx-2 mb-1 shrink-0">
            <Search
              aria-hidden="true"
              className="pointer-events-none absolute start-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground"
            />
            <Input
              ref={searchRef}
              type="search"
              value={sessionQuery}
              onChange={(event) => setSessionQuery(event.target.value)}
              placeholder="Search sessions…"
              aria-label="Search sessions"
              className="h-8 ps-7 text-ui"
            />
          </div>

          {openFolderError ? (
            <div
              role="alert"
              className="mx-2 mb-1 flex items-start justify-between gap-2 rounded-md border border-error-border bg-error-bg px-2 py-1.5 text-micro text-error-text"
            >
              <span className="min-w-0 break-words">{openFolderError}</span>
              <button
                type="button"
                onClick={clearOpenFolderError}
                className={cn('shrink-0 rounded px-1 hover:bg-card', FOCUS_RING)}
              >
                Dismiss
              </button>
            </div>
          ) : null}

          <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
            {appMode === 'chat' ? (
              <>
                {sessionsLoading && chatSessions.length === 0 ? (
                  <div className="flex flex-col gap-1.5 px-1 py-1" aria-hidden="true">
                    <Skeleton className="h-4 w-3/4" />
                    <Skeleton className="h-4 w-2/3" />
                  </div>
                ) : visibleChatSessions.length === 0 ? (
                  <p className="px-1 py-2 text-ui text-muted-foreground">
                    {chatSessions.length === 0
                      ? 'No chat sessions yet.'
                      : 'No chats match that search.'}
                  </p>
                ) : (
                  <ul className="flex flex-col gap-0.5">
                    {visibleChatSessions.map((session) => {
                      const isCurrent = session.id === activeSession?.id;
                      return (
                        <li key={session.id} className="group/session flex items-center gap-1">
                          <button
                            type="button"
                            aria-current={isCurrent ? 'true' : undefined}
                            onClick={() => selectSession(session.id)}
                            className={cn(
                              'flex min-w-0 flex-1 flex-col rounded-lg px-2 py-1 text-start transition-colors duration-150',
                              isCurrent
                                ? 'bg-muted font-medium text-foreground'
                                : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                              FOCUS_RING,
                            )}
                            title={session.title}
                          >
                            <span dir="auto" className="truncate text-ui">
                              {session.title}
                            </span>
                            <span className="mt-0.5 flex min-w-0 items-center gap-1.5">
                              <span
                                dir="ltr"
                                className="truncate font-mono text-micro text-muted-foreground"
                              >
                                {formatRelativeTime(session.last_activity_at)}
                              </span>
                              <span aria-hidden="true" className="text-text-muted">
                                ·
                              </span>
                              <span className="max-w-[96px] truncate font-mono text-micro text-text-muted">
                                {modelLabel(session.model_id)}
                              </span>
                            </span>
                          </button>
                          <button
                            type="button"
                            aria-label={`Delete ${session.title}`}
                            title="Delete session"
                            onClick={() => openDeleteSession(session)}
                            className={cn(
                              'flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-muted-foreground opacity-0 transition-colors duration-150 hover:bg-error-bg hover:text-error-text focus-visible:opacity-100 group-hover/session:opacity-100 group-focus-within/session:opacity-100 max-lg:opacity-100',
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

                <button
                  type="button"
                  onClick={() => void handleNewChat()}
                  disabled={!selectedProvider || creating}
                  className={cn(
                    'mt-2 flex h-8 w-full items-center justify-center gap-1.5 rounded-lg border border-border bg-card px-2 text-ui text-foreground transition-colors duration-150 hover:border-border-strong hover:bg-muted disabled:cursor-not-allowed disabled:border-border disabled:bg-transparent disabled:text-muted-foreground',
                    FOCUS_RING,
                  )}
                >
                  <Plus aria-hidden="true" className="h-3.5 w-3.5" />
                  <span>{creating ? 'Creating…' : 'New chat'}</span>
                </button>
              </>
            ) : (
              <>
                {sessionsLoading && workspaces.length === 0 ? (
                  <div className="flex flex-col gap-1.5 px-1 py-1" aria-hidden="true">
                    <Skeleton className="h-4 w-3/4" />
                    <Skeleton className="h-4 w-2/3" />
                  </div>
                ) : visibleWorkspaces.length === 0 ? (
                  <p className="px-1 py-2 text-ui text-muted-foreground">
                    {workspaces.length === 0
                      ? 'No workspaces yet. Open a folder to start.'
                      : 'No chats match that search.'}
                  </p>
                ) : (
                  <ul className="flex flex-col gap-0.5">
                    {visibleWorkspaces.map((workspace) => {
                      const isActive = workspace.id === activeWorkspace?.id;
                      const workspaceSessions = sessionsByWorkspace.get(workspace.id) ?? [];
                      const expanded =
                        expandedIds.has(workspace.id) ||
                        (needle.length > 0 && workspaceSessions.length > 0);
                      const changed =
                        isActive && diffLoaded && diff && diff.workspace_id === workspace.id
                          ? diff.files_changed
                          : 0;
                      const statusText =
                        changed > 0
                          ? `${changed} changed`
                          : workspace.is_git_repo
                            ? `/${workspace.default_branch}`
                            : 'no git';

                      return (
                        <li key={workspace.id}>
                          <div
                            className={cn(
                              'flex h-8 items-center gap-1 rounded-lg px-2 text-ui transition-colors duration-150',
                              isActive
                                ? 'bg-muted text-foreground'
                                : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                            )}
                          >
                            <button
                              type="button"
                              aria-current={isActive ? 'true' : undefined}
                              onClick={() => selectWorkspace(workspace.id)}
                              title={workspace.local_path}
                              className={cn(
                                'flex min-w-0 flex-1 items-center gap-1.5 text-start',
                                FOCUS_RING,
                              )}
                            >
                              <IdentityTile label={workspace.name} />
                              <span className="min-w-0 flex-1 truncate">{workspace.name}</span>
                              <span
                                className={cn(
                                  'shrink-0 font-mono text-micro',
                                  changed > 0
                                    ? 'text-foreground'
                                    : workspace.is_git_repo
                                      ? 'text-success-text'
                                      : 'text-muted-foreground',
                                )}
                              >
                                {statusText}
                              </span>
                            </button>
                            <button
                              type="button"
                              aria-label={`${expanded ? 'Collapse' : 'Expand'} sessions for ${workspace.name}`}
                              aria-expanded={expanded}
                              onClick={() => toggleExpanded(workspace.id)}
                              className={cn(
                                'flex h-6 w-6 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-accent hover:text-foreground',
                                FOCUS_RING,
                              )}
                            >
                              <ChevronDown
                                aria-hidden="true"
                                className={cn(
                                  'h-3 w-3 transition-transform duration-150',
                                  !expanded && '-rotate-90 rtl:rotate-90',
                                )}
                              />
                            </button>
                          </div>

                          {expanded ? (
                            sessionsLoading && workspaceSessions.length === 0 ? (
                              <div
                                className="ms-3 flex flex-col gap-1 border-s border-border py-1 ps-2"
                                aria-hidden="true"
                              >
                                <Skeleton className="h-3 w-2/3" />
                                <Skeleton className="h-3 w-1/2" />
                              </div>
                            ) : workspaceSessions.length === 0 ? (
                              <p className="ms-3 border-s border-border py-1 ps-2 font-mono text-code text-muted-foreground">
                                {needle
                                  ? 'No chats match that search.'
                                  : 'No sessions yet. Start one below.'}
                              </p>
                            ) : (
                              <ul className="ms-3 mt-0.5 flex flex-col gap-0.5 border-s border-border ps-2">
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
                                        onClick={() => {
                                          selectWorkspace(workspace.id);
                                          selectSession(session.id);
                                        }}
                                        className={cn(
                                          'flex min-w-0 flex-1 flex-col rounded-lg px-2 py-1 text-start transition-colors duration-150',
                                          isCurrent
                                            ? 'bg-muted font-medium text-foreground'
                                            : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                                          FOCUS_RING,
                                        )}
                                        title={session.title}
                                      >
                                        <span
                                          dir="auto"
                                          className={cn(
                                            'flex items-center gap-1.5 truncate text-ui',
                                            isCurrent && 'font-medium',
                                          )}
                                        >
                                          {isCurrent ? (
                                            <Code
                                              aria-hidden="true"
                                              className="h-3 w-3 shrink-0 text-primary-text"
                                            />
                                          ) : null}
                                          {session.title}
                                        </span>
                                        <span className="mt-0.5 flex min-w-0 items-center gap-1.5">
                                          <span
                                            dir="ltr"
                                            className="truncate font-mono text-micro text-muted-foreground"
                                          >
                                            {formatRelativeTime(session.last_activity_at)}
                                          </span>
                                          <span aria-hidden="true" className="text-text-muted">
                                            ·
                                          </span>
                                          <span className="max-w-[96px] truncate font-mono text-micro text-text-muted">
                                            {modelLabel(session.model_id)}
                                          </span>
                                        </span>
                                      </button>
                                      <button
                                        type="button"
                                        aria-label={`Delete ${session.title}`}
                                        title="Delete session"
                                        onClick={() => openDeleteSession(session)}
                                        className={cn(
                                          'flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-muted-foreground opacity-0 transition-colors duration-150 hover:bg-error-bg hover:text-error-text focus-visible:opacity-100 group-hover/session:opacity-100 group-focus-within/session:opacity-100 max-lg:opacity-100',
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

                <button
                  type="button"
                  onClick={() => void handleNewSession()}
                  disabled={!activeWorkspace || !selectedProvider || creating}
                  className={cn(
                    'mt-2 flex h-8 w-full items-center justify-center gap-1.5 rounded-lg border border-border bg-card px-2 text-ui text-foreground transition-colors duration-150 hover:border-border-strong hover:bg-muted disabled:cursor-not-allowed disabled:border-border disabled:bg-transparent disabled:text-muted-foreground',
                    FOCUS_RING,
                  )}
                >
                  <Plus aria-hidden="true" className="h-3.5 w-3.5" />
                  <span>{creating ? 'Creating…' : 'New session'}</span>
                </button>
              </>
            )}

            {forceRuns.length > 0 ? (
              <div className="mt-3">
                <button
                  type="button"
                  aria-expanded={forcesOpen}
                  onClick={() => setForcesOpen((current) => !current)}
                  className={cn(
                    'flex h-7 w-full items-center gap-1 rounded-md px-2.5 text-start uppercase text-micro text-muted-foreground hover:text-foreground',
                    FOCUS_RING,
                  )}
                >
                  <ChevronDown
                    aria-hidden="true"
                    className={cn(
                      'h-3 w-3 transition-transform duration-150',
                      !forcesOpen && '-rotate-90 rtl:rotate-90',
                    )}
                  />
                  <span>Forces</span>
                </button>
                {forcesOpen ? (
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
                            <span className="min-w-0 flex-1 truncate">{forceRun.title}</span>
                            <span className="shrink-0 font-mono text-micro">
                              {formatRelativeTime(finishedAt)}
                            </span>
                          </button>
                        </li>
                      );
                    })}
                  </ul>
                ) : null}
              </div>
            ) : null}

            {needle.length > 0 ? (
              <MessageSearchResults
                query={sessionQuery}
                onOpenSession={(sessionId) => void openSessionById(sessionId)}
              />
            ) : null}
          </div>
        </div>

        {/* Footer */}
        <div className="flex shrink-0 flex-col gap-1.5 border-t border-border p-2">
          <UsageCard
            percent={usagePercent}
            label="Context · session"
            onClick={() => openInspector('context')}
          />

          <button
            type="button"
            aria-label="Settings"
            onClick={(event) => openSettings(event.currentTarget)}
            className={cn(
              'flex h-8 w-full items-center gap-2 rounded-lg px-2.5 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground',
              FOCUS_RING,
            )}
          >
            <Settings aria-hidden="true" className="h-4 w-4 shrink-0" />
            <span>Settings</span>
            <kbd className={cn(kbdClass, 'ms-auto')}>Ctrl ,</kbd>
          </button>

          <div
            className="flex items-center gap-1.5 px-2.5 font-mono text-micro text-muted-foreground"
            title={dataDir}
          >
            <span
              aria-hidden="true"
              className={cn(
                'h-1.5 w-1.5 shrink-0 rounded-full',
                keyringAvailable === null
                  ? 'bg-muted-foreground'
                  : keyringAvailable
                    ? 'bg-success-text'
                    : 'bg-warning-text',
              )}
            />
            <span className="truncate">
              {keyringAvailable === null
                ? 'Keyring unknown'
                : keyringAvailable
                  ? 'Keyring ready'
                  : 'Keyring unavailable'}
            </span>
          </div>

          <button
            type="button"
            onClick={(event) => openProviderModal(event.currentTarget)}
            aria-label={`Provider and model: ${selectedProvider?.name ?? 'No AI provider'}, ${providerModel}`}
            title="Choose provider, model and reasoning effort"
            className={cn(
              'flex w-full items-center gap-2 rounded-lg border border-border bg-card p-2 text-start shadow-highlight transition-colors duration-150 hover:bg-muted',
              FOCUS_RING,
            )}
          >
            <IdentityTile label={selectedProvider?.name ?? '?'} size={24} />
            <span className="min-w-0 flex-1">
              <span className="block truncate text-ui font-medium text-foreground">
                {selectedProvider?.name ?? 'No AI provider'}
              </span>
              <span className="block truncate font-mono text-micro text-muted-foreground">
                {providerModel}
              </span>
            </span>
            <ChevronRight
              aria-hidden="true"
              className="h-3.5 w-3.5 shrink-0 text-muted-foreground"
            />
          </button>
        </div>

        {/* Resize handle (DESIGN.md §5.6) */}
        <div
          role="separator"
          aria-orientation="vertical"
          aria-label="Resize rail panel"
          aria-valuemin={MIN_SIDEBAR_WIDTH}
          aria-valuemax={MAX_SIDEBAR_WIDTH}
          aria-valuenow={railWidth}
          tabIndex={0}
          onPointerDown={handleResizePointerDown}
          onKeyDown={handleResizeKeyDown}
          onDoubleClick={() => updatePreferences({ sidebarWidth: DEFAULT_SIDEBAR_WIDTH })}
          className={cn(
            'absolute inset-y-0 end-0 z-20 flex w-2 cursor-col-resize touch-none items-center justify-center transition-colors duration-150 hover:bg-ring',
            FOCUS_RING,
          )}
        >
          <span aria-hidden="true" className="h-8 w-0.5 rounded-full bg-border" />
        </div>
      </aside>
      {deleteDialog}
    </>
  );
}
