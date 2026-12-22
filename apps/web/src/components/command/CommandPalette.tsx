import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
} from 'react';
import {
  Chat,
  Code,
  Command,
  FileText,
  FolderOpen,
  Home,
  Plus,
  Search,
  Settings,
  Sparkles,
  UserGroup,
} from '@neaticons/react';
import type { SessionDto } from '@mothership/shared';
import { Spinner } from '@/components/ui/spinner';
import { api } from '@/lib/api';
import {
  buildCommands,
  buildWorkspaceItems,
  filterCommands,
  groupCommands,
  matchesQuery,
  type CommandGroup,
  type CommandIcon,
  type CommandItem,
} from '@/lib/commands';
import { getTabbableElements, isVisibleElement } from '@/lib/focus';
import { SHORTCUTS, SHORTCUT_MAP_EXTRAS } from '@/lib/shortcuts';
import { getThemePreference, setThemePreference, type ThemePreference } from '@/lib/theme';
import { cn, formatRelativeTime } from '@/lib/utils';
import { useEscapeKey } from '@/hooks/use-escape-key';
import { useOpenFolder } from '@/hooks/use-open-folder';
import { useCommandStore, type PaletteMode, type PaletteScope } from '@/store/command-store';
import { kbdClass } from '@/components/ui/kbd';
import { useAppViewStore } from '@/store/app-view-store';
import { useInspectorStore } from '@/store/inspector-store';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

const NEXT_THEME: Record<ThemePreference, ThemePreference> = {
  dark: 'light',
  light: 'system',
  system: 'dark',
};

function CommandGlyph({ icon }: { icon: CommandIcon }) {
  switch (icon) {
    case 'home':
      return <Home aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
    case 'plus':
      return <Plus aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
    case 'chat':
      return <Chat aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
    case 'folder':
      return <FolderOpen aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
    case 'sidebar':
    case 'inspector':
      return <Command aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
    case 'theme':
      return <Sparkles aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
    case 'next':
      return <Sparkles aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
    case 'force':
      return <UserGroup aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
    case 'compact':
    case 'export':
      return <FileText aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
    case 'settings':
      return <Settings aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
    case 'session':
      return <Code aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
    case 'workspace':
      return <FolderOpen aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
    case 'file':
      return <FileText aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
    default:
      return <Command aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />;
  }
}

const SCOPE_CHIPS: Array<{ scope: PaletteScope; label: string }> = [
  { scope: 'all', label: 'All' },
  { scope: 'commands', label: 'Commands' },
  { scope: 'sessions', label: 'Sessions' },
  { scope: 'files', label: 'Files' },
];

function sessionItem(session: SessionDto, run: () => void): CommandItem {
  return {
    id: `session-${session.id}`,
    group: 'Sessions',
    label: session.title,
    description: `${session.kind} · ${formatRelativeTime(session.last_activity_at)}`,
    icon: 'session',
    run,
  };
}

/**
 * The palette overlay (DESIGN.md §5.3) shared by `CommandPalette` (`Ctrl+K`)
 * and `QuickOpen` (`Ctrl+P`). Focus is trapped while open, keyboard actions
 * never wait for animation, and Escape returns focus to the previous control.
 */
export function PaletteOverlay({ mode, onClose }: { mode: PaletteMode; onClose: () => void }) {
  const { query, setQuery, scope, setScope } = useCommandStore();
  const { goToCockpit, goToWorkspace } = useAppViewStore();
  const {
    workspaces,
    activeWorkspace,
    selectWorkspace,
    toggleRail,
    toggleInspector,
    openInspector,
    openSettings,
  } = useWorkspaceStore();
  const {
    sessions,
    activeSession,
    sessionsLoading,
    selectSession,
    createSession,
    createChatSession,
    compactSession,
    setQueuedPrompt,
  } = useSessionStore();
  const { plan, planLoaded, requestFilePreview } = useInspectorStore();

  const openFolder = useOpenFolder();

  const [files, setFiles] = useState<string[]>([]);
  const [filesLoading, setFilesLoading] = useState(false);
  const [filesError, setFilesError] = useState<string | null>(null);
  const [filesReload, setFilesReload] = useState(0);
  const [selectedIndex, setSelectedIndex] = useState(0);

  const inputRef = useRef<HTMLInputElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const restoreFocusRef = useRef<HTMLElement | null>(null);
  const listId = useId();

  const workspaceId = activeWorkspace?.id ?? null;
  const fileMode = mode === 'files';

  // Capture the previously focused control so Escape can return focus to it.
  useEffect(() => {
    restoreFocusRef.current =
      document.activeElement instanceof HTMLElement ? document.activeElement : null;
    return () => {
      const target = restoreFocusRef.current;
      if (target && target.isConnected && isVisibleElement(target)) target.focus();
    };
  }, []);

  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  useEscapeKey(
    true,
    () => {
      onClose();
      return true;
    },
    25,
  );

  // Load workspace files for the Files section / quick open.
  useEffect(() => {
    if (!workspaceId) {
      setFiles([]);
      setFilesLoading(false);
      setFilesError(null);
      return;
    }
    let cancelled = false;
    setFilesLoading(true);
    setFilesError(null);
    void api.workspaces
      .files(workspaceId, { max_depth: 5 })
      .then((result) => {
        if (cancelled) return;
        setFiles(result.files.filter((file) => file.type === 'file').map((file) => file.path));
      })
      .catch((caught: unknown) => {
        if (cancelled) return;
        setFiles([]);
        setFilesError(caught instanceof Error ? caught.message : 'Could not load workspace files.');
      })
      .finally(() => {
        if (!cancelled) setFilesLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [workspaceId, filesReload]);

  const closeAnd = useCallback(
    (action: () => void) => {
      onClose();
      action();
    },
    [onClose],
  );

  const commands = useMemo(
    () =>
      buildCommands({
        actions: {
          goToCockpit: () => closeAnd(goToCockpit),
          newSession: () =>
            closeAnd(() => {
              void createSession();
              goToWorkspace();
            }),
          newChat: () =>
            closeAnd(() => {
              void createChatSession();
              goToWorkspace();
            }),
          openFolder: () => closeAnd(() => void openFolder()),
          toggleRail: () => closeAnd(toggleRail),
          toggleInspector: () => closeAnd(toggleInspector),
          switchTheme: () =>
            closeAnd(() => {
              setThemePreference(NEXT_THEME[getThemePreference()]);
            }),
          runNext: () => closeAnd(() => setQueuedPrompt('/next')),
          launchForce: () =>
            closeAnd(() => {
              // P5.7: switch the composer to Force mode and focus it.
              window.dispatchEvent(new CustomEvent('vibe:launch-force'));
            }),
          compact: () =>
            closeAnd(() => {
              void compactSession().catch(() => undefined);
            }),
          exportMarkdown: () =>
            closeAnd(() => window.dispatchEvent(new CustomEvent('vibe:export-session'))),
          openSettings: () => closeAnd(() => openSettings()),
        },
        activeWorkspace,
        hasProvider: true,
        hasActiveSession: Boolean(activeSession),
        hasNextSlice: Boolean(plan?.next),
        planLoaded,
        isGitRepo: Boolean(activeWorkspace?.is_git_repo),
      }),
    [
      closeAnd,
      goToCockpit,
      goToWorkspace,
      createSession,
      createChatSession,
      openFolder,
      toggleRail,
      toggleInspector,
      setQueuedPrompt,
      compactSession,
      openSettings,
      activeWorkspace,
      activeSession,
      plan,
      planLoaded,
    ],
  );

  const sections = useMemo(() => {
    const needle = query.trim();
    const showShortcutMap = needle === '?' && !fileMode;
    if (showShortcutMap)
      return {
        shortcutMap: true,
        sections: [] as Array<{ group: CommandGroup; items: CommandItem[] }>,
      };

    const effectiveScope: PaletteScope = fileMode ? 'files' : scope;
    const items: CommandItem[] = [];

    if (effectiveScope === 'all' || effectiveScope === 'commands') {
      items.push(...filterCommands(commands, needle));
    }
    if (effectiveScope === 'all' || effectiveScope === 'sessions') {
      const sessionItems = sessions
        .filter((session) => matchesQuery(needle, session.title, session.kind))
        .map((session) => sessionItem(session, () => closeAnd(() => selectSession(session.id))));
      items.push(...sessionItems);
    }
    if (effectiveScope === 'all' || effectiveScope === 'sessions') {
      items.push(
        ...buildWorkspaceItems(workspaces, (id) => closeAnd(() => selectWorkspace(id))).filter(
          (item) => matchesQuery(needle, item.label, item.description),
        ),
      );
    }
    if (effectiveScope === 'all' || effectiveScope === 'files') {
      const fileItems: CommandItem[] = files
        .filter((path) => matchesQuery(needle, path))
        .slice(0, 50)
        .map((path) => ({
          id: `file-${path}`,
          group: 'Files',
          label: path,
          icon: 'file',
          run: () =>
            closeAnd(() => {
              requestFilePreview(path);
              openInspector('files');
            }),
        }));
      items.push(...fileItems);
    }

    return { shortcutMap: false, sections: groupCommands(items) };
  }, [
    query,
    scope,
    fileMode,
    commands,
    sessions,
    workspaces,
    files,
    closeAnd,
    selectSession,
    selectWorkspace,
    requestFilePreview,
    openInspector,
  ]);

  const flatItems = useMemo(
    () => sections.sections.flatMap((section) => section.items),
    [sections],
  );

  useEffect(() => {
    setSelectedIndex(0);
  }, [query, scope]);

  const safeIndex = flatItems.length > 0 ? Math.min(selectedIndex, flatItems.length - 1) : 0;

  useEffect(() => {
    const selected = flatItems[safeIndex];
    if (!selected) return;
    document.getElementById(`${listId}-${selected.id}`)?.scrollIntoView?.({ block: 'nearest' });
  }, [safeIndex, flatItems, listId]);

  function runItem(item: CommandItem | undefined): void {
    if (!item || item.disabled) return;
    item.run();
  }

  function handleKeyDown(event: ReactKeyboardEvent<HTMLInputElement>): void {
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      if (flatItems.length > 0) setSelectedIndex((safeIndex + 1) % flatItems.length);
      return;
    }
    if (event.key === 'ArrowUp') {
      event.preventDefault();
      if (flatItems.length > 0) {
        setSelectedIndex((safeIndex - 1 + flatItems.length) % flatItems.length);
      }
      return;
    }
    if (event.key === 'Home') {
      event.preventDefault();
      setSelectedIndex(0);
      return;
    }
    if (event.key === 'End') {
      event.preventDefault();
      setSelectedIndex(Math.max(0, flatItems.length - 1));
      return;
    }
    if (event.key === 'Enter') {
      event.preventDefault();
      runItem(flatItems[safeIndex]);
      return;
    }
    if (event.key === 'Tab') {
      // Keep focus trapped inside the palette.
      const panel = panelRef.current;
      if (!panel) return;
      const focusable = getTabbableElements(panel);
      if (focusable.length === 0) return;
      const first = focusable[0] as HTMLElement;
      const last = focusable[focusable.length - 1] as HTMLElement;
      const active = document.activeElement;
      if (event.shiftKey && (active === first || !panel.contains(active))) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && (active === last || !panel.contains(active))) {
        event.preventDefault();
        first.focus();
      }
    }
  }

  const trimmed = query.trim();
  const loading = sessionsLoading || (filesLoading && files.length === 0);
  const showShortcutMap = sections.shortcutMap;
  const fileErrorShown = Boolean(filesError) || (fileMode && !workspaceId);
  const isEmpty = !showShortcutMap && flatItems.length === 0 && !loading && !fileErrorShown;

  let emptyCopy = `No commands match "${trimmed}"`;
  if (fileMode || scope === 'files') {
    emptyCopy = activeWorkspace ? `No files match "${trimmed}"` : 'Open a folder to search files';
  } else if (scope === 'sessions') {
    emptyCopy = `No sessions match "${trimmed}"`;
  }

  return (
    <div
      data-palette-backdrop
      className="fixed inset-0 z-50 flex items-start justify-center rounded-lg bg-backdrop px-4 pt-22"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget) onClose();
      }}
    >
      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-label={fileMode ? 'Quick open files' : 'Command palette'}
        data-palette
        className="flex max-h-[min(520px,calc(100dvh-112px))] w-full max-w-160 flex-col overflow-hidden rounded-xl border border-border bg-overlay-surface shadow-palette backdrop-blur-xl"
      >
        <div className="flex h-12 shrink-0 items-center gap-2 border-b border-border px-4">
          <Search aria-hidden="true" className="h-4 w-4 shrink-0 text-muted-foreground" />
          <input
            ref={inputRef}
            type="text"
            role="combobox"
            aria-expanded="true"
            aria-controls={listId}
            aria-activedescendant={
              flatItems[safeIndex] ? `${listId}-${flatItems[safeIndex]!.id}` : undefined
            }
            aria-label={fileMode ? 'Search files' : 'Search commands, sessions and files'}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={handleKeyDown}
            placeholder={fileMode ? 'Search files in this workspace…' : 'Search or run a command…'}
            className="min-w-0 flex-1 border-0 bg-transparent text-body text-foreground outline-none placeholder:text-muted-foreground focus-visible:outline-none"
          />
          <kbd className={kbdClass}>Esc</kbd>
        </div>

        {!fileMode ? (
          <div
            role="group"
            aria-label="Filter palette scope"
            className="flex shrink-0 items-center gap-1.5 border-b border-border px-3 py-2"
          >
            {SCOPE_CHIPS.map((chip) => (
              <button
                key={chip.scope}
                type="button"
                aria-pressed={scope === chip.scope}
                onClick={() => setScope(chip.scope)}
                className={cn(
                  'h-7 rounded-full px-2.5 text-ui transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                  scope === chip.scope
                    ? 'border border-primary-border bg-primary-surface text-primary-text'
                    : 'border border-transparent text-muted-foreground hover:bg-muted hover:text-foreground',
                )}
              >
                {chip.label}
              </button>
            ))}
          </div>
        ) : null}

        <div
          id={listId}
          role="listbox"
          aria-label={fileMode ? 'Files' : 'Palette results'}
          className="min-h-0 max-h-[380px] flex-1 overflow-y-auto overscroll-contain p-1.5"
        >
          {showShortcutMap ? (
            <div data-shortcut-map className="flex flex-col gap-0.5">
              <p className="px-2.5 py-1.5 uppercase text-micro text-muted-foreground">
                Keyboard shortcuts
              </p>
              {SHORTCUTS.map((shortcut) => (
                <div
                  key={shortcut.id}
                  className="flex h-9 items-center justify-between gap-2 rounded-md px-2.5 text-ui"
                >
                  <span className="text-foreground">{shortcut.label}</span>
                  <kbd className={kbdClass}>{shortcut.keys}</kbd>
                </div>
              ))}
              {SHORTCUT_MAP_EXTRAS.map((extra) => (
                <div
                  key={extra.keys}
                  className="flex h-9 items-center justify-between gap-2 rounded-md px-2.5 text-ui"
                >
                  <span className="text-foreground">{extra.label}</span>
                  <kbd className={kbdClass}>{extra.keys}</kbd>
                </div>
              ))}
            </div>
          ) : null}

          {!showShortcutMap && loading && flatItems.length === 0 ? (
            <p className="flex items-center gap-2 px-2.5 py-3 text-ui text-muted-foreground">
              <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
              <span>Loading…</span>
            </p>
          ) : null}

          {!showShortcutMap && (filesError || (fileMode && !workspaceId)) ? (
            fileMode && !workspaceId ? (
              <p className="px-2.5 py-3 text-ui text-muted-foreground">
                Open a folder to search files
              </p>
            ) : (
              <div
                role="alert"
                className="mx-1.5 flex flex-wrap items-center justify-between gap-2 rounded-md border border-error-border bg-error-bg px-2.5 py-2 text-ui text-error-text"
              >
                <span className="min-w-0 break-words">{filesError}</span>
                <button
                  type="button"
                  onClick={() => setFilesReload((current) => current + 1)}
                  className="shrink-0 rounded-md border border-error-border px-2 py-1 text-micro text-error-text hover:bg-card focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                >
                  Retry
                </button>
              </div>
            )
          ) : null}

          {!showShortcutMap && isEmpty ? (
            <div data-palette-empty className="flex flex-col items-start gap-2 px-2.5 py-3">
              <p className="text-ui text-muted-foreground">{emptyCopy}</p>
              {query.length > 0 ? (
                <button
                  type="button"
                  onClick={() => setQuery('')}
                  className="rounded-md px-1.5 py-1 text-ui text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                >
                  Clear search
                </button>
              ) : null}
            </div>
          ) : null}

          {!showShortcutMap
            ? sections.sections.map((section) => (
                <div key={section.group} role="group" aria-label={section.group} className="mb-1">
                  <p className="px-2.5 py-1 uppercase text-micro text-muted-foreground">
                    {section.group}
                  </p>
                  {section.items.map((item) => {
                    const index = flatItems.indexOf(item);
                    const selected = index === safeIndex;
                    return (
                      <div
                        key={item.id}
                        id={`${listId}-${item.id}`}
                        role="option"
                        aria-selected={selected}
                        aria-disabled={item.disabled || undefined}
                        data-palette-item
                        onMouseMove={() => setSelectedIndex(index)}
                        onClick={() => runItem(item)}
                        className={cn(
                          'relative flex h-9 cursor-pointer items-center gap-2.5 rounded-md px-2.5 text-ui transition-colors duration-150',
                          selected ? 'bg-muted text-foreground' : 'hover:bg-muted',
                          item.disabled ? 'text-muted-foreground' : 'text-foreground',
                        )}
                      >
                        {selected ? (
                          <span
                            aria-hidden="true"
                            className="absolute inset-y-1 start-0 w-0.5 rounded-full bg-primary"
                          />
                        ) : null}
                        <span className="text-muted-foreground">
                          <CommandGlyph icon={item.icon} />
                        </span>
                        <span className="min-w-0 flex-1 truncate">{item.label}</span>
                        {item.description ? (
                          <span className="hidden min-w-0 max-w-[45%] truncate text-micro text-muted-foreground sm:inline">
                            {item.description}
                          </span>
                        ) : null}
                        {item.shortcut ? <kbd className={kbdClass}>{item.shortcut}</kbd> : null}
                      </div>
                    );
                  })}
                </div>
              ))
            : null}
        </div>

        <div className="flex h-8 shrink-0 items-center justify-between border-t border-border px-4 font-mono text-micro text-muted-foreground">
          <span>↑↓ navigate · ↵ select · esc close</span>
          {!fileMode ? <span>? shortcuts</span> : null}
        </div>
      </div>
    </div>
  );
}

/** Command palette (`Ctrl+K`): commands, sessions, workspaces and files. */
export function CommandPalette() {
  const { open, mode, closePalette } = useCommandStore();
  if (!open || mode !== 'all') return null;
  return <PaletteOverlay mode="all" onClose={closePalette} />;
}
