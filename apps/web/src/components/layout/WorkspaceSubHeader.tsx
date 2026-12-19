import { useEffect, useId, useRef, useState } from 'react';
import { Check, Sparkles, MoreHorizontal, Download, BookOpen, Edit, Trash, Layers, Close } from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import { api } from '@/lib/api';
import {
  downloadMarkdownFile,
  exportFilename,
  formatSessionMarkdown,
  type ExportMessage,
} from '@/lib/chat-export';
import { cn, latestCompletedRun } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { toast } from '@/components/ui/toast';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { useInspectorStore } from '@/store/inspector-store';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';
import { ContextRing } from '@/components/canvas/ContextRing';

/**
 * Zone 3 sub-header (DESIGN.md §6.2): breadcrumb plus the `...` session actions
 * menu. Rename edits in place; Delete asks for confirmation because it is
 * destructive. The Context Ring and drawer toggles land with their drawers.
 */
export function WorkspaceSubHeader() {
  const { activeWorkspace, appMode, drawer, setDrawer } = useWorkspaceStore();
  const { telemetry } = useInspectorStore();
  const {
    activeSession,
    activeMessages,
    selectedProvider,
    renameSession,
    deleteSession,
    openProviderModal,
  } = useSessionStore();

  const [exporting, setExporting] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [renameTargetId, setRenameTargetId] = useState<string | null>(null);
  const [draftTitle, setDraftTitle] = useState('');
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);

  const titleId = useId();

  useEffect(() => {
    setRenaming(false);
    setRenameTargetId(null);
    setDraftTitle('');
    setConfirmOpen(false);
    setDeleting(false);
  }, [activeSession?.id]);

  useEffect(() => {
    if (!renaming) return;
    inputRef.current?.focus();
    inputRef.current?.select();
  }, [renaming]);

  function startRename(): void {
    if (!activeSession) return;
    setRenameTargetId(activeSession.id);
    setDraftTitle(activeSession.title);
    setRenaming(true);
  }

  async function commitRename(): Promise<void> {
    const targetId = renameTargetId;
    if (!activeSession || !targetId || targetId !== activeSession.id) {
      setRenaming(false);
      setRenameTargetId(null);
      return;
    }
    const trimmed = draftTitle.trim();

    if (trimmed.length === 0) {
      setRenaming(false);
      setRenameTargetId(null);
      return;
    }

    await renameSession(targetId, trimmed);
    setRenaming(false);
    setRenameTargetId(null);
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
      let messages = activeMessages as ExportMessage[];
      let attachments = telemetry?.attachments ?? [];

      if (messages.length === 0) {
        const detail = await api.sessions.get(activeSession.id);
        messages = detail.messages;
        attachments = detail.attachments ?? [];
      }

      const markdown = formatSessionMarkdown({
        session: activeSession,
        messages,
        providerName: selectedProvider ? selectedProvider.name : null,
        workspaceName: activeWorkspace?.name ?? null,
        attachments,
      });
      downloadMarkdownFile(exportFilename(activeSession), markdown);
    } catch (caught) {
      toast.error(caught instanceof Error ? caught.message : 'Could not export this conversation.');
    } finally {
      setExporting(false);
    }
  }

  return (
    <div className="flex h-11 shrink-0 items-center justify-between gap-2 overflow-hidden border-b border-border bg-background px-3">
      <div className="flex min-w-0 flex-1 items-center gap-1 @2xl/canvas:gap-1.5">
        <span className="max-w-[40%] min-w-0 shrink-0 truncate text-ui text-muted-foreground">
          {appMode === 'chat'
            ? 'Chat Mode'
            : activeWorkspace
              ? activeWorkspace.name
              : 'No workspace'}
        </span>

        {activeSession ? (
          <>
            <span aria-hidden="true" className="hidden shrink-0 text-text-muted @xl/canvas:inline">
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
                  className="inline-flex h-6 w-6 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                >
                  <Check aria-hidden="true" className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  aria-label="Cancel rename"
                  onClick={() => setRenaming(false)}
                  className="inline-flex h-6 w-6 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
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
              <DropdownMenuTrigger
                aria-label="Session actions"
                className="inline-flex h-6 w-6 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              >
                <MoreHorizontal aria-hidden="true" className="h-3.5 w-3.5" />
              </DropdownMenuTrigger>

              <DropdownMenuContent align="start" className="min-w-[168px]">
                <DropdownMenuItem onClick={startRename}>
                  <Edit aria-hidden="true" />
                  <span>Rename</span>
                </DropdownMenuItem>

                <DropdownMenuItem
                  onClick={() => setConfirmOpen(true)}
                  className="text-error-text data-[highlighted]:bg-error-bg data-[highlighted]:text-error-text"
                >
                  <Trash aria-hidden="true" />
                  <span>Delete</span>
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </>
        ) : null}
      </div>

      <div className="flex min-w-0 shrink items-center gap-1.5">
        <ContextRing
          percent={contextPercent(telemetry)}
          onClick={() => setDrawer(drawer === 'context' ? null : 'context')}
          expanded={drawer === 'context'}
          labelClassName="hidden @xl/canvas:inline"
        />

        {activeSession ? (
          <Button
            variant="ghost"
            onClick={() => void handleExportMarkdown()}
            disabled={exporting}
            aria-label="Export chat as Markdown"
            title="Export chat as Markdown"
            className="h-8 shrink-0 px-2 @2xl/canvas:px-3"
          >
            <Download aria-hidden="true" className="shrink-0" />
            <span className="hidden @xl/canvas:inline">
              {exporting ? 'Exporting…' : 'Export .md'}
            </span>
          </Button>
        ) : null}

        {appMode === 'chat' ? (
          <Button
            variant="ghost"
            onClick={() => setDrawer(drawer === 'document' ? null : 'document')}
            aria-label="Toggle document canvas"
            aria-expanded={drawer === 'document'}
            className={cn(
              'h-8 shrink-0 px-2 @2xl/canvas:px-3',
              drawer === 'document'
                ? 'border-ring bg-muted text-foreground'
                : 'text-muted-foreground',
            )}
          >
            <BookOpen aria-hidden="true" className="shrink-0" />
            <span className="hidden @2xl/canvas:inline">Document</span>
          </Button>
        ) : (
          <Button
            variant="ghost"
            onClick={() => setDrawer(drawer === 'files' ? null : 'files')}
            aria-label="Toggle server files drawer"
            aria-expanded={drawer === 'files'}
            className={cn(
              'h-8 w-8 p-0',
              drawer === 'files' ? 'border-ring bg-muted text-foreground' : 'text-muted-foreground',
            )}
          >
            <Layers aria-hidden="true" />
          </Button>
        )}

        {/* R28: setup control stays compact and collapses to an icon based on
            the available central canvas width, not the full viewport width. */}
        <Button
          variant="ghost"
          onClick={(event) => openProviderModal(event.currentTarget)}
          title="Setup provider"
          aria-label="Setup provider"
          className="h-8 shrink-0 px-2 @2xl/canvas:px-3"
        >
          <Sparkles aria-hidden="true" className="shrink-0" />
          <span className="hidden @2xl/canvas:inline">Setup Provider</span>
        </Button>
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
                <Spinner aria-hidden="true" className="animate-spin" />
              ) : (
                <Trash aria-hidden="true" />
              )}
              <span>Delete session</span>
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

/** Latest completed run's context usage, or null when capacity is unpublished. */
function contextPercent(telemetry: { runs: Array<Record<string, unknown>> } | null): number | null {
  const latest = latestCompletedRun(telemetry?.runs);

  if (!latest || latest.context_tokens == null || latest.context_limit == null) return null;
  if (latest.context_limit <= 0) return null;

  return (latest.context_tokens / latest.context_limit) * 100;
}
