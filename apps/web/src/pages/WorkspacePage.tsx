import { useRef, useState } from 'react';
import { CircleNotch } from '@phosphor-icons/react';
import { api } from '@/lib/api';
import { findUsableFocusTarget } from '@/lib/focus';
import { InspectorProvider } from '@/store/inspector-store';
import { Toaster } from '@/components/ui/toast';
import { SessionProvider, useSessionStore } from '@/store/session-store';
import { WorkspaceProvider, useWorkspaceStore } from '@/store/workspace-store';
import { TopWorkspaceBar } from '@/components/layout/TopWorkspaceBar';
import { LeftSidebar } from '@/components/layout/LeftSidebar';
import { WorkspaceSubHeader } from '@/components/layout/WorkspaceSubHeader';
import { AgentWorkspace } from '@/components/canvas/AgentWorkspace';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import { WorkspaceDetails } from '@/components/canvas/WorkspaceDetails';
import { CloneRepoModal } from '@/components/modals/CloneRepoModal';
import { ModelProviderModal } from '@/components/modals/ModelProviderModal';
import { ContextDrawer } from '@/components/drawers/ContextDrawer';
import { DocumentDrawer } from '@/components/drawers/DocumentDrawer';
import { VpsFilesDrawer } from '@/components/drawers/VpsFilesDrawer';
import { ChatModeWelcome } from '@/components/canvas/ChatModeWelcome';
import { SettingsDialog } from '@/components/settings/SettingsDialog';
import { StatusBar } from '@/components/layout/StatusBar';
import { usePreferences } from '@/lib/preferences';
import { useDocumentDraft } from '@/lib/document-draft';
import { WelcomeTourDialog } from '@/components/modals/WelcomeTourDialog';
import { isWelcomeTourDismissed } from '@/lib/welcome-tour';

interface WorkspacePageProps {
  domain: string;
  onSignedOut: () => void;
}

/**
 * Zone shell for the authenticated workspace (DESIGN.md §6.2).
 *
 * Zones 1 and 2 are persistent; the canvas shows the streaming agent when a
 * session is active and the repository summary when none is selected.
 */
function WorkspaceShell({ onSignedOut, domain }: { onSignedOut: () => void; domain: string }) {
  const { activeWorkspace, appMode, loading, error, refresh, drawer, setDrawer, openCloneModal } =
    useWorkspaceStore();
  const { activeSession, streaming, tokensPerSecond, setQueuedPrompt } = useSessionStore();
  const preferences = usePreferences();
  const { draft: documentDraft, setDraft: setDocumentDraft } = useDocumentDraft(
    activeSession?.id ?? null,
  );
  const [tourOpen, setTourOpen] = useState(
    () => preferences.showWelcomeTour && !isWelcomeTourDismissed(),
  );
  const tourReturnFocusRef = useRef<HTMLElement | null>(null);
  const tourFromSettingsRef = useRef(false);

  function sendToDocument(markdown: string): void {
    setDocumentDraft((current) => ({ ...current, content: markdown, view: 'preview' }));
    setDrawer('document');
  }

  function openTourFromDetails(trigger?: HTMLElement): void {
    tourReturnFocusRef.current = trigger ?? null;
    tourFromSettingsRef.current = false;
    setTourOpen(true);
  }

  function openTourFromSettings(trigger?: HTMLElement | null): void {
    tourReturnFocusRef.current = trigger ?? null;
    tourFromSettingsRef.current = true;
    setTourOpen(true);
  }

  function resolveTourFocusTarget(): HTMLElement | null {
    const candidates: Array<Element | null | undefined> = [tourReturnFocusRef.current];
    if (tourFromSettingsRef.current) {
      candidates.push(document.getElementById('mobile-sidebar-trigger'));
    }
    return findUsableFocusTarget(candidates, document.querySelector('main'));
  }

  return (
    <div className="flex h-full max-h-full w-full min-w-0 flex-col overflow-hidden bg-canvas h-dvh pb-[env(safe-area-inset-bottom)]">
      <TopWorkspaceBar tokensPerSecond={tokensPerSecond} streaming={streaming} />

      <div className="relative flex min-h-0 flex-1 min-w-0 w-full overflow-hidden">
        <LeftSidebar onSignOut={onSignedOut} />

        <main className="@container/canvas flex min-w-0 flex-1 flex-col overflow-hidden">
          <WorkspaceSubHeader />

          {appMode === 'chat' ? (
            activeSession?.kind === 'chat' ? (
              <ErrorBoundary key={activeSession.id} scope="The conversation view">
                <AgentWorkspace onSendToDocument={sendToDocument} />
              </ErrorBoundary>
            ) : (
              <ChatModeWelcome />
            )
          ) : loading ? (
            <div className="flex flex-1 items-center justify-center gap-2 text-ui text-ink-secondary">
              <CircleNotch aria-hidden="true" className="h-4 w-4 animate-spin" />
              <span role="status">Loading workspaces…</span>
            </div>
          ) : error ? (
            <div className="p-4">
              <div
                role="alert"
                className="rounded-lg border border-crimson-border bg-crimson-bg px-3.5 py-2.5"
              >
                <p className="text-ui text-crimson-text">{error}</p>
                <button
                  type="button"
                  onClick={() => void refresh()}
                  className="mt-2 rounded-md border border-crimson-border px-2.5 py-1 text-ui text-crimson-text hover:bg-surface"
                >
                  Retry
                </button>
              </div>
            </div>
          ) : !activeWorkspace ? (
            <div className="min-h-0 flex-1 overflow-y-auto">
              <WorkspaceDetails onOpenTour={openTourFromDetails} />
            </div>
          ) : activeSession ? (
            // Keyed so switching sessions starts a clean streaming thread.
            <ErrorBoundary key={activeSession.id} scope="The conversation view">
              <AgentWorkspace />
            </ErrorBoundary>
          ) : (
            <div className="min-h-0 flex-1 overflow-y-auto">
              <WorkspaceDetails onOpenTour={openTourFromDetails} />
            </div>
          )}
        </main>

        {/* G8: right drawers live inside the workspace flex row so on `lg+` they
            dock in-flow and keep `<main>` symmetrically centred between panels. */}
        <ContextDrawer open={drawer === 'context'} onClose={() => setDrawer(null)} />
        <VpsFilesDrawer
          open={drawer === 'files'}
          onClose={() => setDrawer(null)}
          onExecuteNextSlice={(prompt) => setQueuedPrompt(prompt)}
        />
        <DocumentDrawer
          open={drawer === 'document'}
          onClose={() => setDrawer(null)}
          draft={documentDraft}
          onDraftChange={setDocumentDraft}
        />
      </div>

      {preferences.showStatusBar ? <StatusBar /> : null}

      <CloneRepoModal />
      <SettingsDialog onOpenTour={openTourFromSettings} onSignOut={onSignedOut} domain={domain} />
      <ModelProviderModal />
      <WelcomeTourDialog
        open={tourOpen}
        onOpenChange={setTourOpen}
        hasWorkspace={Boolean(activeWorkspace)}
        resolveFocusTarget={resolveTourFocusTarget}
        onFinish={() => {
          if (!activeWorkspace) {
            openCloneModal();
            return true;
          }
          return false;
        }}
      />
    </div>
  );
}

export function WorkspacePage({ domain, onSignedOut }: WorkspacePageProps) {
  const [signingOut, setSigningOut] = useState(false);

  async function handleSignOut(): Promise<void> {
    if (signingOut) return;
    setSigningOut(true);
    try {
      await api.auth.logout();
    } catch {
      // A failed logout still drops the local session; the cookie expires on its own.
    } finally {
      setSigningOut(false);
      onSignedOut();
    }
  }

  return (
    <WorkspaceProvider onUnauthorized={onSignedOut}>
      <SessionProvider onUnauthorized={onSignedOut}>
        <InspectorProvider onUnauthorized={onSignedOut}>
          <Toaster>
            <WorkspaceShell onSignedOut={() => void handleSignOut()} domain={domain} />
          </Toaster>
        </InspectorProvider>
      </SessionProvider>
    </WorkspaceProvider>
  );
}
