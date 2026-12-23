import { useCallback, useEffect, useState } from 'react';
import { AlertTriangle, ChartBar, Chat, Code, Lock, Palette, Sparkles } from '@neaticons/react';
import { FolderPicker } from '@/components/cockpit/FolderPicker';
import { ModeCard } from '@/components/cockpit/ModeCard';
import { ShortcutCard } from '@/components/cockpit/ShortcutCard';
import { getThemePreference, resolveTheme, type ThemePreference } from '@/lib/theme';
import { cn } from '@/lib/utils';
import { useAppViewStore } from '@/store/app-view-store';
import { useCommandStore } from '@/store/command-store';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';
import { useOpenFolder } from '@/hooks/use-open-folder';
import { api } from '@/lib/api';
import { formatCount } from '@/lib/utils';
import type { SessionDto, UsageSummary } from '@mothership/shared';

const FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';

function themeLabel(preference: ThemePreference): string {
  const prefersDark =
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia('(prefers-color-scheme: dark)').matches
      : true;
  const resolved = resolveTheme(preference, prefersDark);
  const palette = resolved === 'dark' ? 'Carbon' : 'Slate';
  const prefName = preference === 'dark' ? 'Dark' : preference === 'light' ? 'Light' : 'System';
  return `${prefName} · ${palette}`;
}

function isInteractiveTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  return (
    tag === 'INPUT' ||
    tag === 'TEXTAREA' ||
    tag === 'SELECT' ||
    tag === 'BUTTON' ||
    target.isContentEditable
  );
}

/**
 * Landing dashboard (cockpit.md C0, DESIGN.md §5.15 / §6.9).
 *
 * Replaces the main canvas while keeping the rail visible so existing sessions
 * stay one click away. Decides nothing — it starts Chat/Code/Vibe sessions or
 * jumps to Settings sections; policy and execution stay in Go.
 */
export function CockpitPage() {
  const { setView } = useAppViewStore();
  const { activeWorkspace, setAppMode, openSettings, settingsOpen, workspaces } =
    useWorkspaceStore();
  const {
    providers,
    selectedProvider,
    createChatSession,
    createSession,
    createVibeSession,
    sessions,
    selectSession,
  } = useSessionStore();
  const { selectWorkspace } = useWorkspaceStore();
  const { open: paletteOpen } = useCommandStore();
  const openFolderFlow = useOpenFolder();

  const [startingMode, setStartingMode] = useState<'chat' | 'code' | 'vibe' | null>(null);
  // The mode whose Start led to provider setup; once a key is saved and
  // Settings closes, the chosen mode continues instead of leaving a dead end.
  const [pendingMode, setPendingMode] = useState<'chat' | 'code' | 'vibe' | null>(null);
  const [folderPickerOpen, setFolderPickerOpen] = useState(false);
  // VB-0: whether the folder picker was opened for a Vibe start (the session
  // created after the pick is a vibe session, not a code one).
  const [vibePickerIntent, setVibePickerIntent] = useState(false);
  const [themePref, setThemePref] = useState<ThemePreference>(() => getThemePreference());
  // C2: 7-day usage for the Usage shortcut card. A failure (sidecar still
  // waking) leaves the card on its "No usage yet" fallback — not an error.
  const [usage, setUsage] = useState<UsageSummary | null>(null);

  useEffect(() => {
    let alive = true;
    const usageRequest = api.usage.summary('7d');
    usageRequest
      .then((summary) => {
        if (alive) setUsage(summary);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, []);

  useEffect(() => {
    setThemePref(getThemePreference());
  }, [settingsOpen]);

  useEffect(() => {
    const sync = () => setThemePref(getThemePreference());
    window.addEventListener('storage', sync);
    window.addEventListener('mothership:theme-change', sync);
    return () => {
      window.removeEventListener('storage', sync);
      window.removeEventListener('mothership:theme-change', sync);
    };
  }, []);

  // Cancel closes the folder step; drop any pending Vibe intent so a later
  // Code start never inherits it.
  useEffect(() => {
    if (!folderPickerOpen) setVibePickerIntent(false);
  }, [folderPickerOpen]);

  // C1: the most recent session across all modes drives the header Continue
  // link; the per-card links filter by mode. Sessions arrive newest-first.
  const latestSession = sessions[0] ?? null;
  const latestChat = sessions.find((session) => session.kind === 'chat') ?? null;
  const latestCode =
    sessions.find((session) => session.kind === 'code' || session.kind === 'force') ?? null;
  const latestVibe = sessions.find((session) => session.kind === 'vibe') ?? null;

  const connectedProviders = providers.filter((p) => p.has_api_key);
  const hasProviderKey = connectedProviders.length > 0;
  const activeConnected =
    selectedProvider && selectedProvider.has_api_key
      ? selectedProvider
      : (connectedProviders[0] ?? null);

  const providerStatus = hasProviderKey
    ? `${activeConnected?.name ?? 'Provider'} connected`
    : 'Add your API key';

  // C2: the Usage card shows the 7-day token total and a by-day micro meter;
  // with no data at all it stays on "—" / "No usage yet" (never a fake 0).
  const usageTotals = usage
    ? usage.totals.input_tokens + usage.totals.output_tokens + usage.totals.cache_read_tokens
    : 0;
  const usageHasData = Boolean(usage && usage.totals.runs > 0);
  const usageValue = usageHasData ? formatCount(usageTotals) : '—';
  const usageStatus = usageHasData
    ? `${formatCount(usageTotals)} tokens in the last 7 days`
    : 'No usage yet';
  // Last 7 UTC days as 0–1 fills, newest last; days with no runs still get
  // their slot so the meter reads as a week.
  const usageMeter = (() => {
    if (!usage || !usageHasData) return null;
    const byDay = new Map(usage.by_day.map((day) => [day.day, day]));
    const days: number[] = [];
    const now = new Date();
    for (let offset = 6; offset >= 0; offset -= 1) {
      const date = new Date(now);
      date.setUTCDate(date.getUTCDate() - offset);
      const key = date.toISOString().slice(0, 10);
      const entry = byDay.get(key);
      days.push(entry ? entry.input_tokens + entry.output_tokens : 0);
    }
    const max = Math.max(...days, 1);
    return days.map((tokens) => tokens / max);
  })();

  const startChat = useCallback(async (): Promise<void> => {
    if (startingMode) return;
    if (!hasProviderKey) {
      setPendingMode('chat');
      openSettings(null, 'providers');
      return;
    }
    setPendingMode(null);
    setStartingMode('chat');
    try {
      setAppMode('chat');
      const created = await createChatSession();
      if (created) setView('workspace');
    } finally {
      setStartingMode(null);
    }
  }, [createChatSession, hasProviderKey, openSettings, setAppMode, setView, startingMode]);

  const startCode = useCallback((): void => {
    if (startingMode) return;
    if (!hasProviderKey) {
      setPendingMode('code');
      openSettings(null, 'providers');
      return;
    }
    setPendingMode(null);
    setVibePickerIntent(false);
    if (activeWorkspace) {
      // Already in a folder: open its Code session — never a Vibe session.
      const existingCode = sessions.find(
        (session) => session.kind === 'code' && session.workspace_id === activeWorkspace.id,
      );
      if (existingCode) {
        setAppMode('code');
        selectSession(existingCode.id);
        setView('workspace');
        return;
      }
      setAppMode('code');
      setStartingMode('code');
      void (async () => {
        try {
          const created = await createSession(activeWorkspace.id);
          if (created) setView('workspace');
        } finally {
          setStartingMode(null);
        }
      })();
      return;
    }
    // C1: the folder step — recent workspaces + the native Open folder flow.
    setAppMode('code');
    setFolderPickerOpen(true);
  }, [
    activeWorkspace,
    createSession,
    hasProviderKey,
    openSettings,
    selectSession,
    sessions,
    setAppMode,
    setView,
    startingMode,
  ]);

  /** C1: continue a session — select its workspace + tab and open the canvas. */
  const continueSession = useCallback(
    (session: SessionDto): void => {
      if (session.workspace_id) {
        selectWorkspace(session.workspace_id);
      }
      setAppMode(session.kind === 'chat' ? 'chat' : 'code');
      selectSession(session.id);
      setView('workspace');
    },
    [selectSession, selectWorkspace, setAppMode, setView],
  );

  /** C1: a recent workspace was picked — select it and make sure a code session exists. */
  const pickExistingWorkspace = useCallback(
    async (workspaceId: string): Promise<void> => {
      selectWorkspace(workspaceId);
      setAppMode('code');
      if (vibePickerIntent) {
        // VB-0: the Vibe card's folder step — start the guided flow.
        setStartingMode('vibe');
        try {
          await createVibeSession(workspaceId);
        } finally {
          setStartingMode(null);
        }
        setFolderPickerOpen(false);
        setVibePickerIntent(false);
        setView('workspace');
        return;
      }
      const existingCode = sessions.find(
        (session) => session.kind === 'code' && session.workspace_id === workspaceId,
      );
      if (existingCode) {
        selectSession(existingCode.id);
      } else if (selectedProvider) {
        await createSession(workspaceId);
      }
      setFolderPickerOpen(false);
      setView('workspace');
    },
    [
      createSession,
      createVibeSession,
      selectSession,
      selectWorkspace,
      selectedProvider,
      sessions,
      setAppMode,
      setView,
      vibePickerIntent,
    ],
  );

  /** VB-0: start a Vibe session — same folder step as Code, vibe kind. */
  const startVibe = useCallback((): void => {
    if (startingMode) return;
    if (!hasProviderKey) {
      setPendingMode('vibe');
      openSettings(null, 'providers');
      return;
    }
    setPendingMode(null);
    setAppMode('code');
    if (activeWorkspace) {
      // Already working in a folder: the guided session starts in it.
      setStartingMode('vibe');
      void (async () => {
        try {
          await createVibeSession();
        } finally {
          setStartingMode(null);
        }
        setView('workspace');
      })();
      return;
    }
    // No folder yet: the folder step (the intent makes the picked/opened
    // folder start a vibe session, not a code one).
    setVibePickerIntent(true);
    setFolderPickerOpen(true);
  }, [
    activeWorkspace,
    createVibeSession,
    hasProviderKey,
    openSettings,
    setAppMode,
    setView,
    startingMode,
  ]);

  /** C1: the native Open folder flow from the picker; a cancelled picker keeps it open. */
  const openFolderFromPicker = useCallback(async (): Promise<void> => {
    // Vibe starts its own guided session below — never an extra Code session.
    const created = await openFolderFlow({ startCodeSession: !vibePickerIntent });
    if (created) {
      setAppMode('code');
      if (vibePickerIntent) {
        // VB-0: a folder opened for Vibe starts the guided session in it.
        setStartingMode('vibe');
        try {
          await createVibeSession(created.id);
        } finally {
          setStartingMode(null);
        }
        setVibePickerIntent(false);
      }
      setFolderPickerOpen(false);
      setView('workspace');
    }
  }, [createVibeSession, openFolderFlow, setAppMode, setView, vibePickerIntent]);

  // cockpit.md C1: when a Start click first opened provider setup, continue
  // into the chosen mode after a key is saved and Settings closes (or drop the
  // intent when it closes without a key).
  useEffect(() => {
    if (!pendingMode || settingsOpen) return;
    const mode = pendingMode;
    setPendingMode(null);
    if (!hasProviderKey) return;
    if (mode === 'chat') {
      void startChat();
    } else if (mode === 'code') {
      startCode();
    } else {
      startVibe();
    }
  }, [hasProviderKey, pendingMode, settingsOpen, startChat, startCode, startVibe]);

  // Keys 1 / 2 / 3 start the matching mode while the Cockpit is visible and
  // no dialog, palette, or text field owns the keyboard.
  useEffect(() => {
    function onKeyDown(event: KeyboardEvent): void {
      if (event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return;
      if (settingsOpen || paletteOpen) return;
      if (isInteractiveTarget(event.target)) return;
      if (event.key === '1') {
        event.preventDefault();
        void startChat();
      } else if (event.key === '2') {
        event.preventDefault();
        startCode();
      } else if (event.key === '3') {
        // VB-0: Vibe is live — key 3 starts it like the card.
        event.preventDefault();
        startVibe();
      }
    }
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [paletteOpen, settingsOpen, startChat, startCode, startVibe]);

  return (
    <div data-cockpit-page className="@container/cockpit flex min-h-0 flex-1 flex-col overflow-y-auto overscroll-contain bg-background">
      <div
        className="mx-auto w-full max-w-4xl px-4 pt-6 @lg/cockpit:px-8 @2xl/cockpit:pt-12"
      >
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div className="min-w-0">
            <h1 className="text-display text-foreground">Cockpit</h1>
            <p className="mt-1 text-body text-muted-foreground">
              Choose a mode to start a session
            </p>
          </div>
          {latestSession ? (
            <button
              type="button"
              title={latestSession.title}
              data-cockpit-continue
              onClick={() => continueSession(latestSession)}
              className={cn(
                'max-w-full truncate rounded-md border border-border bg-card @lg/cockpit:max-w-[48%] px-3 py-2 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground',
                FOCUS_RING,
              )}
            >
              Continue: {latestSession.title}
            </button>
          ) : null}
        </div>
      </div>

      <div className="mx-auto flex w-full max-w-4xl flex-col gap-8 px-4 py-6 @lg/cockpit:px-8 @2xl/cockpit:py-8">
        {folderPickerOpen ? (
          <section
            aria-label="Open a folder"
            className="flex flex-1 items-start justify-center py-6"
          >
            <FolderPicker
              workspaces={workspaces}
              activeWorkspaceId={activeWorkspace?.id ?? null}
              mode={vibePickerIntent ? 'vibe' : 'code'}
              onPickExisting={(id) => void pickExistingWorkspace(id)}
              onOpenFolder={() => void openFolderFromPicker()}
              onCancel={() => setFolderPickerOpen(false)}
            />
          </section>
        ) : (
          <section aria-label="Modes" className="group/modes grid grid-cols-1 gap-4 @2xl/cockpit:grid-cols-3">
            <ModeCard
              id="chat"
              title="Chat"
              promise="Ask questions, write and think. No project needed."
              bestFor="Anyone"
              shortcutKey="1"
              icon={<Chat className="h-6 w-6" />}
              busy={startingMode === 'chat'}
              onStart={() => void startChat()}
              continueLabel={latestChat?.title ?? null}
              onContinue={latestChat ? () => continueSession(latestChat) : undefined}
            />
            <ModeCard
              id="code"
              title="Code"
              promise="The full coding agent with every control."
              bestFor="Developers"
              shortcutKey="2"
              icon={<Code className="h-6 w-6" />}
              busy={startingMode === 'code'}
              onStart={startCode}
              continueLabel={latestCode?.title ?? null}
              onContinue={latestCode ? () => continueSession(latestCode) : undefined}
            />
            <ModeCard
              id="vibe"
              title="Vibe"
              promise="Describe an idea and be guided from plan to a working app."
              bestFor="Vibe coders"
              shortcutKey="3"
              icon={<Sparkles className="h-6 w-6" />}
              busy={startingMode === 'vibe'}
              onStart={startVibe}
              continueLabel={latestVibe?.title ?? null}
              onContinue={latestVibe ? () => continueSession(latestVibe) : undefined}
            />
          </section>
        )}

        <section aria-label="Settings shortcuts" className="grid grid-cols-1 gap-2 border-t border-border pt-5 @2xl/cockpit:grid-cols-3">
          <ShortcutCard
            id="providers"
            label="Providers"
            status={providerStatus}
            highlighted={!hasProviderKey}
            icon={
              hasProviderKey ? (
                <Lock className="h-4 w-4 text-success-text" />
              ) : (
                <AlertTriangle className="h-4 w-4 text-primary-text" />
              )
            }
            ariaLabel={`Open Providers settings — ${providerStatus}`}
            onClick={(trigger) => openSettings(trigger, 'providers')}
          />
          <ShortcutCard
            id="appearance"
            label="Appearance"
            status={themeLabel(themePref)}
            icon={<Palette className="h-4 w-4 text-muted-foreground" />}
            ariaLabel={`Open Appearance settings — ${themeLabel(themePref)}`}
            onClick={(trigger) => openSettings(trigger, 'appearance')}
          />
          <ShortcutCard
            id="usage"
            label="Usage"
            status={usageStatus}
            value={usageValue}
            meter={usageMeter}
            icon={<ChartBar className="h-4 w-4 text-muted-foreground" />}
            ariaLabel={`Open Usage settings — ${usageStatus}`}
            onClick={(trigger) => openSettings(trigger, 'usage')}
          />
        </section>
      </div>
    </div>
  );
}
