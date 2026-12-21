import { useCallback, useEffect, useState } from 'react';
import {
  AlertTriangle,
  ChartBar,
  Chat,
  Code,
  Lock,
  Palette,
  Sparkles,
} from '@neaticons/react';
import { ModeCard } from '@/components/cockpit/ModeCard';
import { ShortcutCard } from '@/components/cockpit/ShortcutCard';
import { getThemePreference, resolveTheme, type ThemePreference } from '@/lib/theme';
import { useAppViewStore } from '@/store/app-view-store';
import { useCommandStore } from '@/store/command-store';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

function themeLabel(preference: ThemePreference): string {
  const prefersDark =
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia('(prefers-color-scheme: dark)').matches
      : true;
  const resolved = resolveTheme(preference, prefersDark);
  const palette = resolved === 'dark' ? 'Carbon' : 'Slate';
  const prefName =
    preference === 'dark' ? 'Dark' : preference === 'light' ? 'Light' : 'System';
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
 * stay one click away. Decides nothing — it starts Chat/Code sessions or jumps
 * to Settings sections. Vibe stays disabled with "Coming soon" until VB-0.
 */
export function CockpitPage() {
  const { setView } = useAppViewStore();
  const {
    activeWorkspace,
    setAppMode,
    openFolder,
    openSettings,
    settingsOpen,
  } = useWorkspaceStore();
  const { providers, selectedProvider, createChatSession } = useSessionStore();
  const { open: paletteOpen } = useCommandStore();

  const [startingMode, setStartingMode] = useState<'chat' | 'code' | null>(null);
  const [themePref, setThemePref] = useState<ThemePreference>(() => getThemePreference());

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

  const connectedProviders = providers.filter((p) => p.has_api_key);
  const hasProviderKey = connectedProviders.length > 0;
  const activeConnected =
    selectedProvider && selectedProvider.has_api_key
      ? selectedProvider
      : connectedProviders[0] ?? null;

  const providerStatus = hasProviderKey
    ? `${activeConnected?.name ?? 'Provider'} connected`
    : 'Add your API key';

  const startChat = useCallback(async (): Promise<void> => {
    if (startingMode) return;
    if (!hasProviderKey) {
      openSettings(null, 'providers');
      return;
    }
    setStartingMode('chat');
    try {
      setAppMode('chat');
      const created = await createChatSession();
      if (created) setView('workspace');
    } finally {
      setStartingMode(null);
    }
  }, [createChatSession, hasProviderKey, openSettings, setAppMode, setView, startingMode]);

  const startCode = useCallback(async (): Promise<void> => {
    if (startingMode) return;
    if (!hasProviderKey) {
      openSettings(null, 'providers');
      return;
    }
    setStartingMode('code');
    try {
      setAppMode('code');
      if (activeWorkspace) {
        setView('workspace');
        return;
      }
      const opened = await openFolder();
      if (opened) setView('workspace');
    } finally {
      setStartingMode(null);
    }
  }, [activeWorkspace, hasProviderKey, openFolder, openSettings, setAppMode, setView, startingMode]);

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
        void startCode();
      }
      // Key '3' (Vibe) is intentionally a no-op until VB-0 ships.
    }
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [paletteOpen, settingsOpen, startChat, startCode]);

  return (
    <div
      data-cockpit-page
      className="flex min-h-0 flex-1 flex-col overflow-y-auto bg-background"
    >
      <div
        className="border-b border-border px-6 py-8 sm:px-8"
        style={{ backgroundImage: 'var(--gradient-mesh)' }}
      >
        <div className="mx-auto flex w-full max-w-5xl flex-wrap items-end justify-between gap-4">
          <div className="min-w-0">
            <h1 className="text-display text-foreground">Cockpit</h1>
            <p className="mt-1 text-body text-muted-foreground">
              Choose how you want to work. Start in two clicks.
            </p>
          </div>
        </div>
      </div>

      <div className="mx-auto flex w-full max-w-5xl flex-1 flex-col gap-6 px-6 py-6 sm:px-8">
        <section aria-label="Modes" className="grid grid-cols-1 gap-4 lg:grid-cols-3">
          <ModeCard
            id="chat"
            title="Chat"
            promise="Ask questions, write and think. No project needed."
            bestFor="Anyone"
            shortcutKey="1"
            icon={<Chat className="h-4 w-4" />}
            busy={startingMode === 'chat'}
            onStart={() => void startChat()}
          />
          <ModeCard
            id="code"
            title="Code"
            promise="The full coding agent with every control."
            bestFor="Developers"
            shortcutKey="2"
            icon={<Code className="h-4 w-4" />}
            busy={startingMode === 'code'}
            onStart={() => void startCode()}
          />
          <ModeCard
            id="vibe"
            title="Vibe"
            promise="Describe an idea and be guided from plan to a working app."
            bestFor="Vibe coders"
            shortcutKey="3"
            icon={<Sparkles className="h-4 w-4" />}
            disabled
            badge="Coming soon"
            onStart={() => undefined}
          />
        </section>

        <section aria-label="Settings shortcuts" className="grid grid-cols-1 gap-3 lg:grid-cols-3">
          <ShortcutCard
            id="providers"
            label="Providers"
            status={providerStatus}
            highlighted={!hasProviderKey}
            icon={
              hasProviderKey ? (
                <Lock className="h-4 w-4 text-success-text" />
              ) : (
                <AlertTriangle className="h-4 w-4 text-warning-text" />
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
            status="No usage yet"
            value="—"
            icon={<ChartBar className="h-4 w-4 text-muted-foreground" />}
            ariaLabel="Open Usage settings — No usage yet"
            onClick={(trigger) => openSettings(trigger, 'usage')}
          />
        </section>
      </div>
    </div>
  );
}
