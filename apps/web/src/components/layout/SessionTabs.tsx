import { useEffect, useMemo, useRef } from 'react';
import { Chat, Close, Code, MoreHorizontal, Plus, UserGroup } from '@neaticons/react';
import type { SessionDto } from '@mothership/shared';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { cn } from '@/lib/utils';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

const FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';

function KindGlyph({ kind }: { kind: SessionDto['kind'] }) {
  if (kind === 'chat') return <Chat aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
  if (kind === 'force') return <UserGroup aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
  return <Code aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
}

/**
 * Session tab strip (DESIGN.md §5.6 / §6.2): `h-9`, horizontally scrollable
 * pills for the open sessions of the active workspace (or Chat Mode), a
 * trailing `+` (New session, `Ctrl+N`) and a `…` overflow for closed tabs.
 * Closing a tab is non-destructive: the session stays in the rail and reopens
 * on selection.
 */
export function SessionTabs() {
  const { activeWorkspace, appMode } = useWorkspaceStore();
  const {
    sessions,
    openTabIds,
    activeSession,
    selectSession,
    closeSessionTab,
    createSession,
    createChatSession,
    selectedProvider,
  } = useSessionStore();

  const activeTabRef = useRef<HTMLDivElement>(null);

  const scopeSessions = useMemo(() => {
    if (appMode === 'chat') return sessions.filter((session) => session.kind === 'chat');
    if (!activeWorkspace) return [];
    return sessions.filter(
      (session) => session.kind === 'code' && session.workspace_id === activeWorkspace.id,
    );
  }, [sessions, appMode, activeWorkspace]);

  const openTabs = useMemo(() => {
    const byId = new Map(scopeSessions.map((session) => [session.id, session]));
    return openTabIds
      .map((id) => byId.get(id))
      .filter((session): session is SessionDto => Boolean(session));
  }, [openTabIds, scopeSessions]);

  const closedTabs = useMemo(() => {
    const openSet = new Set(openTabs.map((session) => session.id));
    return scopeSessions.filter((session) => !openSet.has(session.id));
  }, [scopeSessions, openTabs]);

  useEffect(() => {
    activeTabRef.current?.scrollIntoView?.({ inline: 'nearest', block: 'nearest' });
  }, [activeSession?.id, openTabs.length]);

  const canCreate = Boolean(selectedProvider && (appMode === 'chat' || activeWorkspace));

  return (
    <div
      role="tablist"
      aria-label="Open sessions"
      className="flex h-9 shrink-0 items-center gap-1 overflow-x-auto border-b border-border px-1.5"
    >
      {openTabs.length === 0 ? (
        <span className="px-1.5 font-mono text-micro text-muted-foreground">
          {appMode === 'chat' ? 'No open chat tabs' : 'No open session tabs'}
        </span>
      ) : null}

      {openTabs.map((session) => {
        const active = session.id === activeSession?.id;
        return (
          <div
            key={session.id}
            ref={active ? activeTabRef : undefined}
            role="tab"
            aria-selected={active}
            className={cn(
              'group/tab relative flex h-7 shrink-0 items-center rounded-md transition-colors duration-150',
              active
                ? 'bg-muted font-medium text-foreground'
                : 'text-muted-foreground hover:bg-muted hover:text-foreground',
            )}
          >
            <button
              type="button"
              onClick={() => selectSession(session.id)}
              title={session.title}
              className={cn(
                'flex h-7 min-w-0 items-center gap-1.5 rounded-md px-2.5 text-ui',
                FOCUS_RING,
              )}
            >
              <KindGlyph kind={session.kind} />
              <span className="max-w-[160px] truncate">{session.title}</span>
            </button>
            <button
              type="button"
              aria-label={`Close ${session.title}`}
              title="Close tab (Ctrl W)"
              onClick={() => closeSessionTab(session.id)}
              className={cn(
                'me-1 flex h-5 w-5 shrink-0 items-center justify-center rounded text-muted-foreground transition-colors duration-150 hover:bg-accent hover:text-foreground',
                active
                  ? 'opacity-100'
                  : 'opacity-0 group-hover/tab:opacity-100 group-focus-within/tab:opacity-100',
                FOCUS_RING,
              )}
            >
              <Close aria-hidden="true" className="h-3 w-3" />
            </button>
            {active ? (
              <span
                aria-hidden="true"
                className="absolute inset-x-1 bottom-0 h-0.5 rounded-full bg-primary"
              />
            ) : null}
          </div>
        );
      })}

      <button
        type="button"
        aria-label="New session"
        title={appMode === 'chat' ? 'New chat (Ctrl Shift N)' : 'New session (Ctrl N)'}
        disabled={!canCreate}
        onClick={() => void (appMode === 'chat' ? createChatSession() : createSession())}
        className={cn(
          'flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground disabled:cursor-not-allowed disabled:text-muted-foreground',
          FOCUS_RING,
        )}
      >
        <Plus aria-hidden="true" className="h-3.5 w-3.5" />
      </button>

      <div className="ms-auto flex shrink-0 items-center pe-1">
        <DropdownMenu>
          <DropdownMenuTrigger
            aria-label="Closed tabs"
            title="Closed tabs"
            className={cn(
              'flex h-7 w-7 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground',
              FOCUS_RING,
            )}
          >
            <MoreHorizontal aria-hidden="true" className="h-3.5 w-3.5" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-[200px]">
            <DropdownMenuLabel>Closed tabs</DropdownMenuLabel>
            {closedTabs.length === 0 ? (
              <div className="px-2 py-1.5 text-ui text-muted-foreground">No closed tabs</div>
            ) : (
              closedTabs.map((session) => (
                <DropdownMenuItem key={session.id} onClick={() => selectSession(session.id)}>
                  <KindGlyph kind={session.kind} />
                  <span className="min-w-0 flex-1 truncate">{session.title}</span>
                </DropdownMenuItem>
              ))
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </div>
  );
}
