import { useEffect, useId, useRef, useState } from 'react';
import {
  Check,
  Close,
  Download,
  Edit,
  Expand,
  Minus,
  MoreHorizontal,
  Trash,
} from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import { VibeWaveform } from '@/components/brand/VibeGlyph';
import { RingMeter } from '@/components/widgets/RingMeter';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { toast } from '@/components/ui/toast';
import { api } from '@/lib/api';
import {
  downloadMarkdownFile,
  exportFilename,
  formatSessionMarkdown,
  type ExportMessage,
} from '@/lib/chat-export';
import { windowClose, windowMinimize, windowToggleMaximize } from '@/lib/desktop';
import { cn, latestCompletedRun } from '@/lib/utils';
import { useInspectorStore } from '@/store/inspector-store';
import { useForceStore } from '@/store/force-store';
import { forceIndicatorLabel } from '@/lib/force-ui';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';

const FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';

const ICON_BUTTON = cn(
  'flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground disabled:cursor-not-allowed disabled:text-muted-foreground',
  FOCUS_RING,
);

/** Latest completed run's context usage, or null when capacity is unpublished. */
function contextPercent(telemetry: { runs: Array<Record<string, unknown>> } | null): number | null {
  const latest = latestCompletedRun(telemetry?.runs);
  if (!latest || latest.context_tokens == null || latest.context_limit == null) return null;
  if (latest.context_limit <= 0) return null;
  return (latest.context_tokens / latest.context_limit) * 100;
}

/**
 * Main header (DESIGN.md §5.6 / §6.2): `h-11`, carries `data-tauri-drag-region`
 * for the frameless window, the `Workspace / Session` breadcrumb + `…` session
 * menu on the left, and the live cluster (waveform + tok/s, Force indicator,
 * Context ring, Export .md, API dot, inspector toggle, window controls) on the
 * right.
 */
export function MainHeader() {
  const {
    activeWorkspace,
    appMode,
    healthy,
    healthLoading,
    inspectorOpen,
    inspectorTab,
    toggleInspector,
    openInspector,
  } = useWorkspaceStore();
  const {
    activeSession,
    activeMessages,
    selectedProvider,
    streaming,
    tokensPerSecond,
    renameSession,
    deleteSession,
  } = useSessionStore();
  const { telemetry } = useInspectorStore();

  const [exporting, setExporting] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [draftTitle, setDraftTitle] = useState('');
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [maximized, setMaximized] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);
  const titleId = useId();

  useEffect(() => {
    setRenaming(false);
    setDraftTitle('');
    setConfirmOpen(false);
    setDeleting(false);
  }, [activeSession?.id]);

  useEffect(() => {
    if (!renaming) return;
    inputRef.current?.focus();
    inputRef.current?.select();
  }, [renaming]);

  // Palette command "Export .md" triggers the header's export action.
  const exportRef = useRef<() => void>(() => undefined);
  exportRef.current = () => void handleExportMarkdown();
  useEffect(() => {
    function onExport(): void {
      exportRef.current();
    }
    window.addEventListener('vibe:export-session', onExport);
    return () => window.removeEventListener('vibe:export-session', onExport);
  }, []);

  function startRename(): void {
    if (!activeSession) return;
    setDraftTitle(activeSession.title);
    setRenaming(true);
  }

  async function commitRename(): Promise<void> {
    if (!activeSession || !renaming) {
      setRenaming(false);
      return;
    }
    const trimmed = draftTitle.trim();
    setRenaming(false);
    if (trimmed.length === 0 || trimmed === activeSession.title) return;
    await renameSession(activeSession.id, trimmed);
  }

  async function confirmDelete(): Promise<void> {
    if (!activeSession) return;
    setDeleting(true);
    try {
      await deleteSession(activeSession.id);
      setConfirmOpen(false);
    } catch (caught) {
      toast.error(caught instanceof Error ? caught.message : 'Could not delete this session.');
    } finally {
      setDeleting(false);
    }
  }

  function handleDialogChange(open: boolean): void {
    if (!open && deleting) return;
    setConfirmOpen(open);
  }

  async function handleExportMarkdown(): Promise<void> {
    if (!activeSession || exporting) return;
    setExporting(true);
    try {
      let filename: string;
      let markdown: string;
      try {
        // P3.5: the server renders the transcript (GET /sessions/{id}/export),
        // including messages that were never streamed into this tab.
        const exported = await api.sessions.export(activeSession.id, 'md');
        filename = exported.filename;
        markdown = exported.content;
      } catch {
        // Fallback: format the in-memory transcript when the server export is
        // unavailable (offline / older sidecar).
        let messages = activeMessages as ExportMessage[];
        let attachments = telemetry?.attachments ?? [];

        if (messages.length === 0) {
          const detail = await api.sessions.get(activeSession.id);
          messages = detail.messages;
          attachments = detail.attachments ?? [];
        }

        filename = exportFilename(activeSession);
        markdown = formatSessionMarkdown({
          session: activeSession,
          messages,
          providerName: selectedProvider ? selectedProvider.name : null,
          workspaceName: activeWorkspace?.name ?? null,
          attachments,
        });
      }
      downloadMarkdownFile(filename, markdown);
      toast.success(`Exported ${filename}`);
    } catch (caught) {
      toast.error(caught instanceof Error ? caught.message : 'Could not export this conversation.');
    } finally {
      setExporting(false);
    }
  }

  async function handleToggleMaximize(): Promise<void> {
    try {
      setMaximized(await windowToggleMaximize());
    } catch {
      // Window controls are a desktop nicety; a failure must not disturb the UI.
    }
  }

  const percent = contextPercent(telemetry);
  const percentText = percent === null ? '—' : `${percent.toFixed(1)}%`;
  // P5.7: the Force indicator reflects the live run from the Force store
  // (roster statuses streamed over SSE); `Force · N working` toggles the panel.
  const { activeRun: forceRun } = useForceStore();
  const forceActive = forceRun !== null;
  const forceLabel = forceIndicatorLabel(forceRun);
  const contextActive = inspectorOpen && inspectorTab === 'context';
  const apiLabel = healthLoading ? 'API checking…' : healthy ? 'API OK' : 'API DOWN';
  const apiDotClass = healthLoading
    ? 'bg-muted-foreground'
    : healthy
      ? 'bg-success-text'
      : 'bg-error-text';

  const breadcrumbParent =
    appMode === 'chat' ? 'Chat Mode' : (activeWorkspace?.name ?? 'No workspace');

  return (
    <header
      data-tauri-drag-region
      aria-label="Main header"
      className="flex h-11 shrink-0 items-center justify-between gap-2 overflow-hidden bg-background px-3"
    >
      <div className="flex min-w-0 flex-1 items-center gap-1">
        <span
          data-tauri-drag-region
          className="min-w-0 max-w-[45%] shrink-0 truncate text-ui text-muted-foreground"
        >
          {breadcrumbParent}
        </span>

        {activeSession ? (
          <>
            <span aria-hidden="true" className="shrink-0 text-muted-foreground">
              /
            </span>

            {renaming ? (
              <span className="flex min-w-0 items-center gap-1">
                <label htmlFor={titleId} className="sr-only">
                  Session title
                </label>
                <input
                  id={titleId}
                  ref={inputRef}
                  value={draftTitle}
                  onChange={(event) => setDraftTitle(event.target.value)}
                  onKeyDown={(event) => {
                    if (event.key === 'Enter') {
                      event.preventDefault();
                      void commitRename();
                    }
                    if (event.key === 'Escape') {
                      event.preventDefault();
                      setRenaming(false);
                    }
                  }}
                  onBlur={() => void commitRename()}
                  maxLength={120}
                  className="min-w-0 rounded-md border border-ring bg-background px-1.5 py-0.5 text-ui text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                />
                <button
                  type="button"
                  aria-label="Save title"
                  onClick={() => void commitRename()}
                  className={ICON_BUTTON}
                >
                  <Check aria-hidden="true" className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  aria-label="Cancel rename"
                  onClick={() => setRenaming(false)}
                  className={ICON_BUTTON}
                >
                  <Close aria-hidden="true" className="h-3.5 w-3.5" />
                </button>
              </span>
            ) : (
              <span className="min-w-0 flex-1 truncate text-ui font-medium text-foreground">
                {activeSession.title}
              </span>
            )}

            <DropdownMenu>
              <DropdownMenuTrigger aria-label="Session actions" className={ICON_BUTTON}>
                <MoreHorizontal aria-hidden="true" className="h-3.5 w-3.5" />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start" className="min-w-[168px]">
                <DropdownMenuItem onClick={startRename}>
                  <Edit aria-hidden="true" />
                  <span>Rename</span>
                </DropdownMenuItem>
                <DropdownMenuItem variant="destructive" onClick={() => setConfirmOpen(true)}>
                  <Trash aria-hidden="true" />
                  <span>Delete</span>
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </>
        ) : null}
      </div>

      <div className="flex min-w-0 shrink-0 items-center gap-1">
        {streaming ? (
          <span
            data-streaming-indicator
            className="hidden items-center gap-2 pe-1 sm:flex"
            aria-live="off"
          >
            <VibeWaveform />
            <span className="font-mono text-code tabular-nums text-primary-text">
              {tokensPerSecond > 0 ? `${Math.round(tokensPerSecond)} tok/s` : '…'}
            </span>
          </span>
        ) : null}

        {forceActive ? (
          <button
            type="button"
            onClick={() => openInspector('force')}
            aria-pressed={inspectorOpen && inspectorTab === 'force'}
            className={cn(
              'hidden items-center gap-1.5 rounded-full border border-primary-border bg-primary-surface px-2 py-0.5 text-micro font-medium text-primary-text lg:inline-flex',
              FOCUS_RING,
            )}
          >
            <span aria-hidden="true" className="h-1.5 w-1.5 rounded-full bg-status-working" />
            <span>{forceLabel ?? 'Force'}</span>
          </button>
        ) : null}

        <button
          type="button"
          onClick={() => openInspector('context')}
          aria-label={
            percent === null ? 'Context usage not available' : `Context usage ${percentText}`
          }
          aria-pressed={contextActive}
          title="Open Context panel"
          className={cn(
            'flex h-8 shrink-0 items-center gap-1.5 rounded-md px-1.5 transition-colors duration-150 hover:bg-muted',
            contextActive && 'bg-muted',
            FOCUS_RING,
          )}
        >
          <RingMeter percent={percent} size={20} />
          <span className="font-mono text-micro tabular-nums text-primary-text">{percentText}</span>
        </button>

        {activeSession ? (
          <button
            type="button"
            onClick={() => void handleExportMarkdown()}
            disabled={exporting}
            aria-label="Export chat as Markdown"
            title="Export chat as Markdown"
            className={cn(
              'hidden h-8 shrink-0 items-center gap-1.5 rounded-md px-2 text-ui text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground md:inline-flex',
              FOCUS_RING,
            )}
          >
            {exporting ? (
              <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Download aria-hidden="true" className="h-3.5 w-3.5" />
            )}
            <span>{exporting ? 'Exporting…' : 'Export .md'}</span>
          </button>
        ) : null}

        <span
          className="hidden shrink-0 items-center gap-1.5 px-1 font-mono text-micro text-muted-foreground xl:inline-flex"
          title={
            healthLoading
              ? 'Checking API health'
              : healthy
                ? 'API is healthy'
                : 'API is unavailable'
          }
        >
          <span aria-hidden="true" className={cn('h-1.5 w-1.5 rounded-full', apiDotClass)} />
          <span>{apiLabel}</span>
        </span>

        <button
          type="button"
          aria-label={inspectorOpen ? 'Close inspector' : 'Open inspector'}
          aria-pressed={inspectorOpen}
          title="Toggle inspector (Ctrl Shift I)"
          onClick={toggleInspector}
          className={cn(ICON_BUTTON, inspectorOpen && 'bg-muted text-foreground')}
        >
          <svg
            viewBox="0 0 16 16"
            aria-hidden="true"
            className="h-4 w-4"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinecap="round"
          >
            <rect x="1.75" y="2.75" width="12.5" height="10.5" rx="2" />
            <line x1="10" y1="2.75" x2="10" y2="13.25" />
          </svg>
        </button>

        <div className="ms-1 flex shrink-0 items-center" data-window-controls>
          <button
            type="button"
            aria-label="Minimize window"
            title="Minimize"
            onClick={() => void windowMinimize()}
            className={cn(
              'flex h-10 w-10 items-center justify-center text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground',
              FOCUS_RING,
            )}
          >
            <Minus aria-hidden="true" className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            aria-label={maximized ? 'Restore window' : 'Maximize window'}
            title={maximized ? 'Restore' : 'Maximize'}
            onClick={() => void handleToggleMaximize()}
            className={cn(
              'flex h-10 w-10 items-center justify-center text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground',
              FOCUS_RING,
            )}
          >
            <Expand aria-hidden="true" className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            aria-label="Close window"
            title="Close"
            onClick={() => void windowClose()}
            className={cn(
              'flex h-10 w-10 items-center justify-center text-muted-foreground transition-colors duration-150 hover:bg-destructive-fill hover:text-primary-foreground',
              FOCUS_RING,
            )}
          >
            <Close aria-hidden="true" className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>

      <Dialog open={confirmOpen} onOpenChange={handleDialogChange}>
        <DialogContent className="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-sm flex-col gap-4 overflow-y-auto p-4 sm:max-w-sm">
          <DialogHeader>
            <DialogTitle className="text-title">Delete session?</DialogTitle>
          </DialogHeader>

          <p className="text-body text-muted-foreground">
            <span className="font-medium text-foreground">{activeSession?.title}</span> will be
            soft-deleted. Its messages, runs, and tool calls stay in the database.
          </p>

          <div className="flex justify-end gap-2">
            <Button variant="outline" disabled={deleting} onClick={() => handleDialogChange(false)}>
              Cancel
            </Button>
            <Button
              variant="outline"
              disabled={deleting}
              onClick={() => void confirmDelete()}
              className="border-error-border bg-error-bg text-error-text hover:bg-error-border hover:text-error-text"
            >
              {deleting ? (
                <Spinner aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Trash aria-hidden="true" />
              )}
              <span>Delete session</span>
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </header>
  );
}
