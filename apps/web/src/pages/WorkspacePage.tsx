import { useEffect, useRef, useState } from 'react';
import { Spinner } from '@/components/ui/spinner';
import { Toaster } from '@/components/ui/toast';
import { findUsableFocusTarget } from '@/lib/focus';
import { matchShortcut } from '@/lib/shortcuts';
import { useDocumentDraft } from '@/lib/document-draft';
import { usePreferences } from '@/lib/preferences';
import { AppViewProvider, useAppViewStore } from '@/store/app-view-store';
import { InspectorProvider } from '@/store/inspector-store';
import { ForceProvider, useForceStore } from '@/store/force-store';
import { CommandProvider, useCommandStore } from '@/store/command-store';
import { SessionProvider, useSessionStore } from '@/store/session-store';
import { WorkspaceProvider, useWorkspaceStore } from '@/store/workspace-store';
import { RailPanel } from '@/components/layout/RailPanel';
import { MainHeader } from '@/components/layout/MainHeader';
import { Inspector } from '@/components/inspector/Inspector';
import { CommandPalette } from '@/components/command/CommandPalette';
import { QuickOpen } from '@/components/command/QuickOpen';
import { AgentWorkspace } from '@/components/canvas/AgentWorkspace';
import { ChatModeWelcome } from '@/components/canvas/ChatModeWelcome';
import { WorkspaceDetails } from '@/components/canvas/WorkspaceDetails';
import { CockpitPage } from '@/pages/CockpitPage';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import { ModelProviderModal } from '@/components/modals/ModelProviderModal';
import { StopForceDialog } from '@/components/modals/StopForceDialog';
import { ApplyWorkersDialog } from '@/components/modals/ApplyWorkersDialog';
import { WelcomeTourDialog } from '@/components/modals/WelcomeTourDialog';
import { SettingsDialog } from '@/components/settings/SettingsDialog';
import { useOpenFolder } from '@/hooks/use-open-folder';
import { isWelcomeTourDismissed } from '@/lib/welcome-tour';
import { windowStartDrag } from '@/lib/desktop';

/**
 * The Vibe Shell (DESIGN.md §5.6 / §6.2): a full-bleed two-column layout — the
 * rail panel separated from the main panel (header, canvas + inspector) by a
 * hairline divider — plus the command palette / quick open overlay and the
 * global shortcut map (§6.7). Pressing and holding on any non-interactive spot
 * drags the frameless window.
 */
function VibeShell() {
  const { view } = useAppViewStore();
  const {
    activeWorkspace,
    appMode,
    setAppMode,
    loading,
    error,
    refresh,
    openSettings,
    settingsOpen,
    compactRail,
    railCollapsed,
    toggleRail,
    toggleInspector,
    selectWorkspace,
    openInspector,
    workspaces,
  } = useWorkspaceStore();
  const { requestForceMode } = useForceStore();
  const { activeSession, selectedProvider, createSession, createChatSession } =
    useSessionStore();
  const { openPalette, open: paletteOpen, closePalette } = useCommandStore();
  const preferences = usePreferences();
  const { draft: documentDraft, setDraft: setDocumentDraft } = useDocumentDraft(
    activeSession?.id ?? null,
  );
  const openFolder = useOpenFolder();

  // Frameless window: press-and-hold on any non-interactive surface drags the
  // window. The header keeps `data-tauri-drag-region`; conversation text and
  // controls opt out so selection and clicks keep working.
  useEffect(() => {
    function onMouseDown(event: MouseEvent): void {
      if (event.button !== 0) return;
      const target = event.target;
      if (!(target instanceof Element)) return;
      if (
        target.closest(
          'button, a, input, textarea, select, option, label, summary, pre, code, ' +
            '[contenteditable="true"], [role="button"], [role="link"], [role="menuitem"], ' +
            '[role="option"], [role="tab"], [role="checkbox"], [role="radio"], [role="switch"], ' +
            '[role="slider"], [role="combobox"], [role="dialog"], [role="alertdialog"], ' +
            '[role="menu"], [role="listbox"], [data-no-drag], [data-tauri-drag-region]',
        )
      ) {
        return;
      }
      void windowStartDrag();
    }
    window.addEventListener('mousedown', onMouseDown);
    return () => window.removeEventListener('mousedown', onMouseDown);
  }, []);

  const [tourOpen, setTourOpen] = useState(
    () => preferences.showWelcomeTour && !isWelcomeTourDismissed(),
  );
  const tourReturnFocusRef = useRef<HTMLElement | null>(null);
  const tourFromSettingsRef = useRef(false);

  const paletteOpenRef = useRef(paletteOpen);
  paletteOpenRef.current = paletteOpen;
  const settingsOpenRef = useRef(settingsOpen);
  settingsOpenRef.current = settingsOpen;

  function sendToDocument(markdown: string): void {
    // P3.5: fill the canvas and bring the Document tab into view.
    setDocumentDraft((current) => ({ ...current, content: markdown, view: 'preview' }));
    openInspector('document');
  }

  function openTourFromSettings(trigger?: HTMLElement | null): void {
    tourReturnFocusRef.current = trigger ?? null;
    tourFromSettingsRef.current = true;
    setTourOpen(true);
  }

  function resolveTourFocusTarget(): HTMLElement | null {
    return findUsableFocusTarget([tourReturnFocusRef.current], document.querySelector('main'));
  }

  // §6.7 keyboard map — global shortcuts. The palette owns its own keys while
  // open; Settings is a full-pane workspace so only Escape (its own handler)
  // applies there.
  useEffect(() => {
    function onKeyDown(event: KeyboardEvent): void {
      if (event.defaultPrevented || event.isComposing) return;
      if (paletteOpenRef.current) return;
      const matched = matchShortcut(event);
      if (!matched) return;

      if (matched.id === 'openSettings') {
        event.preventDefault();
        if (!settingsOpenRef.current) openSettings();
        return;
      }
      if (settingsOpenRef.current) return;

      switch (matched.id) {
        case 'commandPalette':
          event.preventDefault();
          openPalette('all');
          break;
        case 'quickOpen':
          event.preventDefault();
          openPalette('files');
          break;
        case 'toggleRail':
          event.preventDefault();
          toggleRail();
          break;
        case 'toggleInspector':
          event.preventDefault();
          toggleInspector();
          break;
        case 'newSession':
          event.preventDefault();
          if (activeWorkspace && selectedProvider) void createSession();
          break;
        case 'newChat':
          event.preventDefault();
          if (selectedProvider) void createChatSession();
          break;
        case 'switchWorkspace': {
          event.preventDefault();
          const target = matched.digit ? workspaces[matched.digit - 1] : undefined;
          if (target) selectWorkspace(target.id);
          break;
        }
        case 'focusSearch':
          event.preventDefault();
          openPalette('all');
          break;
      }
    }

    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    openPalette,
    toggleRail,
    toggleInspector,
    createSession,
    createChatSession,
    selectWorkspace,
    openSettings,
    activeWorkspace,
    selectedProvider,
    activeSession,
    workspaces,
  ]);

  // P5.7: "Launch Force" (command palette) switches the composer to Force mode
  // (Code Mode) and focuses it; the Force panel opens on launch.
  useEffect(() => {
    function onLaunchForce(): void {
      if (appMode === 'chat') setAppMode('code');
      requestForceMode();
    }
    window.addEventListener('vibe:launch-force', onLaunchForce);
    return () => window.removeEventListener('vibe:launch-force', onLaunchForce);
  }, [appMode, setAppMode, requestForceMode]);

  // P3.10 (PRD §5.1 A5): the native menu (apps/desktop/src-tauri/src/menu.rs)
  // dispatches `vibe-native-menu` with an action id; run the same action as
  // the matching keyboard shortcut.
  useEffect(() => {
    function onNativeMenu(event: Event): void {
      const action = (event as CustomEvent<string>).detail;
      switch (action) {
        case 'new-session':
          if (activeWorkspace && selectedProvider) void createSession();
          break;
        case 'new-chat':
          if (selectedProvider) void createChatSession();
          break;
        case 'open-folder':
          void openFolder();
          break;
        case 'settings':
          if (!settingsOpenRef.current) openSettings();
          break;
        case 'command-palette':
          openPalette('all');
          break;
        case 'toggle-rail':
          toggleRail();
          break;
        case 'toggle-inspector':
          toggleInspector();
          break;
        case 'welcome-tour':
          openTourFromSettings();
          break;
        case 'about':
          if (!settingsOpenRef.current) openSettings();
          window.dispatchEvent(
            new CustomEvent('vibe:settings-section', { detail: { section: 'about' } }),
          );
          break;
      }
    }
    window.addEventListener('vibe-native-menu', onNativeMenu);
    return () => window.removeEventListener('vibe-native-menu', onNativeMenu);
  }, [
    activeWorkspace,
    selectedProvider,
    createSession,
    createChatSession,
    openFolder,
    openSettings,
    openPalette,
    toggleRail,
    toggleInspector,
    openTourFromSettings,
  ]);

  return (
    <div className="flex h-dvh w-screen min-w-0 overflow-hidden rounded-lg bg-background">
      <RailPanel />
      {compactRail && !railCollapsed && (
        <button type="button" aria-label="Dismiss navigation" className="fixed inset-0 z-20 bg-backdrop" onClick={toggleRail} />
      )}
      <div inert={compactRail && !railCollapsed} className="flex min-w-0 flex-1 flex-col overflow-hidden bg-background">
        <MainHeader />

        <div className="relative flex min-h-0 min-w-0 flex-1 overflow-hidden">
          <main className="@container/canvas relative flex min-w-0 flex-1 flex-col overflow-hidden">
            {view === 'cockpit' ? (
              <CockpitPage />
            ) : appMode === 'chat' ? (
              activeSession?.kind === 'chat' ? (
                <ErrorBoundary key={activeSession.id} scope="The conversation view">
                  <AgentWorkspace onSendToDocument={sendToDocument} />
                </ErrorBoundary>
              ) : (
                <ChatModeWelcome />
              )
            ) : loading ? (
              <div className="flex flex-1 items-center justify-center gap-2 text-ui text-muted-foreground">
                <Spinner aria-hidden="true" className="h-4 w-4 animate-spin" />
                <span role="status">Loading workspaces…</span>
              </div>
            ) : error ? (
              <div className="p-4">
                <div
                  role="alert"
                  className="rounded-lg border border-error-border bg-error-bg px-3.5 py-2.5"
                >
                  <p className="text-ui text-error-text">{error}</p>
                  <button
                    type="button"
                    onClick={() => void refresh()}
                    className="mt-2 rounded-md border border-error-border px-2.5 py-1 text-ui text-error-text hover:bg-card focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                  >
                    Retry
                  </button>
                </div>
              </div>
            ) : !activeWorkspace ? (
              <WorkspaceDetails />
            ) : activeSession ? (
              // Keyed so switching sessions starts a clean streaming thread.
              <ErrorBoundary key={activeSession.id} scope="The conversation view">
                <AgentWorkspace />
              </ErrorBoundary>
            ) : (
              <WorkspaceDetails />
            )}
          </main>

          <Inspector draft={documentDraft} onDraftChange={setDocumentDraft} />
        </div>
      </div>

      <CommandPalette />
      <QuickOpen />
      <SettingsDialog onOpenTour={openTourFromSettings} />
      <ModelProviderModal />
      <StopForceDialog />
      <ApplyWorkersDialog />
      <WelcomeTourDialog
        open={tourOpen}
        onOpenChange={(open) => {
          setTourOpen(open);
          if (!open) closePalette();
        }}
        hasWorkspace={Boolean(activeWorkspace)}
        resolveFocusTarget={resolveTourFocusTarget}
        onFinish={() => {
          if (!activeWorkspace) {
            void openFolder();
            return true;
          }
          return false;
        }}
      />
    </div>
  );
}

export function WorkspacePage() {
  // C1: "Open Cockpit on launch" (default on). Off reopens the last session —
  // the providers auto-select the most recent workspace and the session store
  // selects its newest session, so the workspace view is that session.
  const preferences = usePreferences();
  const initialView = preferences.openCockpitOnLaunch ? 'cockpit' : 'workspace';
  return (
    <WorkspaceProvider onUnauthorized={() => undefined}>
      <SessionProvider onUnauthorized={() => undefined}>
        <InspectorProvider onUnauthorized={() => undefined}>
          <ForceProvider>
            <CommandProvider>
              <AppViewProvider initialView={initialView}>
                <Toaster>
                  <VibeShell />
                </Toaster>
              </AppViewProvider>
            </CommandProvider>
          </ForceProvider>
        </InspectorProvider>
      </SessionProvider>
    </WorkspaceProvider>
  );
}
