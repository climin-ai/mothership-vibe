import { useEffect, useMemo, useRef } from 'react';
import { Database, Plus, LayoutSidebar, Close } from '@neaticons/react';
import { shellState } from '@/lib/capabilities';
import { usePreferences } from '@/lib/preferences';
import { cn, formatBytes, formatTokensPerSecond } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { MothershipMark } from '@/components/brand/MothershipMark';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

interface TopWorkspaceBarProps {
  /** Live throughput from the streaming run; 0 when idle. */
  tokensPerSecond?: number;
  /** Whether a run is currently streaming; the top-bar readout is live-only. */
  streaming?: boolean;
}

/**
 * Zone 1 — Top horizontal workspace tab bar (DESIGN.md §5.5, §6.2).
 *
 * Each tab maps to one cloned repository on the VPS SSD. Tabs scroll
 * horizontally so a narrow laptop never breaks the 44px bar.
 */
export function TopWorkspaceBar({ tokensPerSecond = 0, streaming = false }: TopWorkspaceBarProps) {
  const {
    workspaces,
    openWorkspaceIds,
    activeWorkspace,
    appMode,
    system,
    sidebarCollapsed,
    mobileSidebarOpen,
    toggleSidebar,
    openMobileSidebar,
    closeMobileSidebar,
    selectWorkspace,
    closeWorkspace,
    openCloneModal,
  } = useWorkspaceStore();

  const preferences = usePreferences();
  const { activeSession, liveMode, livePermissionMode } = useSessionStore();
  const effectiveShell = shellState(
    system,
    liveMode ?? activeSession?.mode ?? null,
    livePermissionMode ?? activeSession?.permission_mode ?? null,
  );
  const shell = effectiveShell.available ? null : effectiveShell;
  const throughputActive = streaming && tokensPerSecond > 0;
  const activeTabRef = useRef<HTMLDivElement>(null);
  const openWorkspaces = useMemo(
    () =>
      openWorkspaceIds
        .map((id) => workspaces.find((workspace) => workspace.id === id))
        .filter((workspace): workspace is NonNullable<typeof workspace> => Boolean(workspace)),
    [openWorkspaceIds, workspaces],
  );

  useEffect(() => {
    activeTabRef.current?.scrollIntoView?.({ inline: 'nearest', block: 'nearest' });
  }, [activeWorkspace?.id, openWorkspaceIds.length]);

  return (
    <header className="flex h-[44px] shrink-0 items-center gap-2 overflow-hidden border-b border-border bg-sidebar px-2.5 ps-[max(0.625rem,env(safe-area-inset-left))] pe-[max(0.625rem,env(safe-area-inset-right))]">
      {/* E3: below `lg` the same control opens the off-canvas sidebar; above it,
          the original column collapse. Two buttons, so neither behaviour needs a
          viewport check at render time. */}
      <Button
        id="mobile-sidebar-trigger"
        variant="ghost"
        size="icon-sm"
        onClick={() => (mobileSidebarOpen ? closeMobileSidebar() : openMobileSidebar())}
        aria-label={mobileSidebarOpen ? 'Close sidebar' : 'Open sidebar'}
        aria-expanded={mobileSidebarOpen}
        aria-controls="mobile-sidebar"
        className="lg:hidden"
      >
        <LayoutSidebar aria-hidden="true" />
      </Button>

      <Button
        variant="ghost"
        size="icon-sm"
        onClick={toggleSidebar}
        aria-label={sidebarCollapsed ? 'Expand sidebar' : 'Collapse sidebar'}
        aria-expanded={!sidebarCollapsed}
        className="hidden lg:inline-flex"
      >
        <LayoutSidebar aria-hidden="true" />
      </Button>

      <div className="flex shrink-0 items-center gap-1.5">
        <MothershipMark className="h-5 w-5" />
        <span className="hidden text-ui font-semibold text-foreground lg:inline">Mothership</span>
      </div>

      <span
        className="hidden items-center gap-1.5 font-mono text-micro text-muted-foreground xl:flex"
        title="Server storage used by projects"
      >
        <Database aria-hidden="true" className="h-3 w-3" />
        {system
          ? `${system.hostname} · ${formatBytes(system.ssd.used_bytes)} / ${formatBytes(system.ssd.total_bytes)}`
          : 'Server metrics unavailable'}
      </span>

      {/* DESIGN.md §5.6: one quiet status dot, shown only when the bottom
          StatusBar is hidden so "Commands off" never appears twice. */}
      {!preferences.showStatusBar && shell && appMode === 'code' ? (
        <span
          className="flex shrink-0 items-center gap-1.5 font-mono text-micro text-muted-foreground"
          title={shell.title}
        >
          <span aria-hidden="true" className="h-1.5 w-1.5 rounded-full bg-warning-text" />
          <span>{shell.label}</span>
        </span>
      ) : null}

      <nav
        aria-label="Open workspaces"
        className="flex min-w-0 flex-1 items-stretch gap-1 overflow-x-auto"
      >
        {appMode === 'chat' ? (
          <span className="self-center px-2 font-mono text-micro text-muted-foreground">
            Chat Mode · no repository
          </span>
        ) : (
          <>
            {openWorkspaces.length === 0 ? (
              <span className="self-center px-2 font-mono text-micro text-muted-foreground">
                No open tabs
              </span>
            ) : null}
            {openWorkspaces.map((workspace) => {
              const isActive = workspace.id === activeWorkspace?.id;

              return (
                <div
                  key={workspace.id}
                  ref={isActive ? activeTabRef : undefined}
                  className="flex shrink-0 items-stretch"
                >
                  <button
                    type="button"
                    onClick={() => selectWorkspace(workspace.id)}
                    aria-current={isActive ? 'page' : undefined}
                    title={workspace.repo_url}
                    className={cn(
                      'flex items-center gap-1.5 rounded-b-md border-t-2 px-2.5 text-ui transition-colors duration-150',
                      isActive
                        ? 'border-primary bg-background font-medium text-foreground'
                        : 'border-transparent text-muted-foreground hover:bg-card hover:text-foreground',
                    )}
                  >
                    <span className="max-w-[180px] truncate">{workspace.name}</span>
                  </button>

                  <Button
                    variant="ghost"
                    size="icon-xs"
                    onClick={() => closeWorkspace(workspace.id)}
                    aria-label={`Close ${workspace.name} tab`}
                    className="ms-0.5 self-center"
                  >
                    <Close aria-hidden="true" />
                  </Button>
                </div>
              );
            })}
          </>
        )}
      </nav>

      {/* E3-R3: pinned outside the tab strip, so open tabs cannot scroll it away. */}
      <Button
        variant="outline"
        size="sm"
        onClick={(event) => openCloneModal(event.currentTarget)}
        aria-label="Clone Repo"
        className="shrink-0"
      >
        <Plus aria-hidden="true" data-icon="inline-start" />
        <span className="max-sm:sr-only">Clone Repo</span>
      </Button>

      {/* Only shown while a run is live: an idle "-- tokens/s" reads as broken. */}
      {throughputActive ? (
        <span
          className="hidden shrink-0 font-mono text-code text-success-text md:inline"
          aria-live="off"
        >
          {formatTokensPerSecond(tokensPerSecond)}
        </span>
      ) : null}
    </header>
  );
}
