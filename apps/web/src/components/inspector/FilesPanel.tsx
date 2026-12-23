import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Refresh, ChevronRight, Download, FileText, Folder, Edit, Lightbulb, Play } from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import type { AttachmentMetadata } from '@mothership/shared';
import { api, type WorkspaceFilePreview } from '@/lib/api';
import { planCounts } from '@/lib/next-slice';
import { buildExplainFilePrompt } from '@/lib/explain';
import { copyTextToClipboard } from '@/lib/clipboard';
import { tokenizeCode, tokenClass } from '@/lib/code-highlight';
import { buildWorkspaceTree, type WorkspaceTreeNode } from '@/lib/file-tree';
import { attachmentPreviewUrl } from '@/lib/attachments';
import { useAttachmentBlobUrl } from '@/lib/attachment-blob';
import { formatAttachmentSize } from '@/lib/attachment-drafts';
import { cn, diffCount } from '@/lib/utils';
import { DiffViewerCard } from '@/components/canvas/DiffViewerCard';
import { useInspectorStore } from '@/store/inspector-store';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { Alert, AlertContent, AlertDescription, AlertIcon } from '@/components/motion/alert';

/** One session attachment row: authenticated blob preview + download (P3.7). */
function AttachmentRow({ attachment }: { attachment: AttachmentMetadata }) {
  const ready = attachment.status === 'ready';
  const { blobUrl } = useAttachmentBlobUrl(attachment.id, ready);
  return (
    <li
      data-drawer-attachment={attachment.id}
      className="flex items-center gap-2 rounded-md border border-border bg-card px-2 py-1.5"
    >
      {ready && attachment.kind === 'image' ? (
        <img
          src={blobUrl ?? attachmentPreviewUrl(attachment.id)}
          alt=""
          className="h-8 w-8 shrink-0 rounded border border-border bg-background object-contain"
        />
      ) : null}
      <span className="min-w-0 flex-1 text-start">
        <span title={attachment.original_name} className="block truncate text-ui text-foreground">{attachment.original_name}</span>
        <span className="block text-micro text-muted-foreground">
          {ready
            ? formatAttachmentSize(attachment.size_bytes)
            : attachment.status === 'failed'
              ? 'Unavailable'
              : 'Processing…'}
        </span>
      </span>
      {ready ? (
        <a
          href={blobUrl ?? attachmentPreviewUrl(attachment.id)}
          download={attachment.original_name}
          aria-label={`Download ${attachment.original_name}`}
          className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          <Download aria-hidden="true" className="h-3.5 w-3.5" />
        </a>
      ) : null}
    </li>
  );
}

/**
/** P4.4: how many upcoming slices the PLAN.md queue previews before "+N more". */
const QUEUE_PREVIEW = 8;

/**
 * Inspector Files tab (DESIGN.md §5.6 / §5.10 / §5.8): collapsible workspace
 * file tree with a read-only line-numbered preview, `Changed files`,
 * session `Attachments` and the `/next` PLAN queue.
 */
export function FilesPanel({ onOpenDocument }: { onOpenDocument?: () => void }) {
  const { activeWorkspace, closeInspector } = useWorkspaceStore();
  const {
    plan,
    planLoading,
    planLoaded,
    planError,
    files,
    filesError,
    filesLoading,
    filesLoaded,
    refreshFiles,
    refreshPlan,
    diff,
    diffLoading,
    diffLoaded,
    diffError,
    refreshDiff,
    requestedFilePath,
    requestFilePreview,
  } = useInspectorStore();
  const { activeSession, setQueuedPrompt, setQueuedExplainPrompt } = useSessionStore();
  void onOpenDocument;

  const [attachments, setAttachments] = useState<AttachmentMetadata[]>([]);
  const [attachmentsLoading, setAttachmentsLoading] = useState(false);
  const [attachmentsLoaded, setAttachmentsLoaded] = useState(false);
  const [attachmentsError, setAttachmentsError] = useState<string | null>(null);
  const [attachmentsReload, setAttachmentsReload] = useState(0);
  const attachmentsSeqRef = useRef(0);

  const [selectedPath, setSelectedPath] = useState<string | null>(null);
  const [preview, setPreview] = useState<WorkspaceFilePreview | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState<string | null>(null);
  const [previewCopyState, setPreviewCopyState] = useState<'idle' | 'copied' | 'failed'>('idle');
  const previewTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const previewSeqRef = useRef(0);
  const workspaceIdRef = useRef<string | null>(activeWorkspace?.id ?? null);
  workspaceIdRef.current = activeWorkspace?.id ?? null;

  // Session attachments, reset on session change so another session's never show.
  useEffect(() => {
    const sessionId = activeSession?.id;
    const seq = attachmentsSeqRef.current + 1;
    attachmentsSeqRef.current = seq;
    setAttachments([]);
    setAttachmentsError(null);
    setAttachmentsLoaded(false);

    if (!sessionId) {
      setAttachmentsLoading(false);
      return;
    }

    let cancelled = false;
    setAttachmentsLoading(true);

    void (async () => {
      try {
        const detail = await api.sessions.get(sessionId);
        if (cancelled || attachmentsSeqRef.current !== seq) return;
        setAttachments(detail.attachments ?? []);
        setAttachmentsLoaded(true);
      } catch (caught) {
        if (cancelled || attachmentsSeqRef.current !== seq) return;
        setAttachments([]);
        setAttachmentsLoaded(false);
        setAttachmentsError(
          caught instanceof Error ? caught.message : 'Could not load session attachments.',
        );
      } finally {
        if (!cancelled && attachmentsSeqRef.current === seq) setAttachmentsLoading(false);
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [activeSession?.id, attachmentsReload]);

  // Load the tree, plan and diff when the panel opens.
  useEffect(() => {
    void refreshFiles();
    void refreshPlan();
    void refreshDiff();
  }, [refreshFiles, refreshPlan, refreshDiff]);

  useEffect(() => {
    previewSeqRef.current += 1;
    if (previewTimerRef.current) {
      clearTimeout(previewTimerRef.current);
      previewTimerRef.current = null;
    }
    setSelectedPath(null);
    setPreview(null);
    setPreviewError(null);
    setPreviewLoading(false);
    setPreviewCopyState('idle');
  }, [activeWorkspace?.id]);

  useEffect(() => {
    return () => {
      if (previewTimerRef.current) clearTimeout(previewTimerRef.current);
    };
  }, []);

  const tree = useMemo(() => buildWorkspaceTree(files), [files]);

  const previewReady = Boolean(
    preview &&
    !previewLoading &&
    !previewError &&
    selectedPath &&
    preview.path === selectedPath &&
    activeWorkspace &&
    preview.workspace_id === activeWorkspace.id,
  );
  const canInsertMention = Boolean(previewReady && selectedPath && activeSession);

  const openFile = useCallback(
    async (path: string): Promise<void> => {
      if (!activeWorkspace) return;
      const workspaceId = activeWorkspace.id;
      const sequence = previewSeqRef.current + 1;
      previewSeqRef.current = sequence;
      if (previewTimerRef.current) {
        clearTimeout(previewTimerRef.current);
        previewTimerRef.current = null;
      }
      setSelectedPath(path);
      setPreview(null);
      setPreviewError(null);
      setPreviewCopyState('idle');
      setPreviewLoading(true);

      try {
        const result = await api.workspaces.file(workspaceId, path);
        if (previewSeqRef.current !== sequence || workspaceIdRef.current !== workspaceId) return;
        setPreview(result);
      } catch (caught) {
        if (previewSeqRef.current !== sequence || workspaceIdRef.current !== workspaceId) return;
        setPreviewError(caught instanceof Error ? caught.message : 'Could not read this file.');
      } finally {
        if (previewSeqRef.current === sequence && workspaceIdRef.current === workspaceId) {
          setPreviewLoading(false);
        }
      }
    },
    [activeWorkspace],
  );

  // Quick open (Ctrl+P) hands a file path over; open it and clear the request.
  useEffect(() => {
    if (!requestedFilePath || !activeWorkspace) return;
    const path = requestedFilePath;
    requestFilePreview(null);
    void openFile(path);
  }, [requestedFilePath, activeWorkspace, requestFilePreview, openFile]);

  async function copyPreview(): Promise<void> {
    if (!previewReady || !preview) return;
    const sequence = previewSeqRef.current;
    const ok = await copyTextToClipboard(preview.content);
    if (previewSeqRef.current !== sequence) return;
    setPreviewCopyState(ok ? 'copied' : 'failed');
    if (previewTimerRef.current) clearTimeout(previewTimerRef.current);
    previewTimerRef.current = setTimeout(() => {
      if (previewSeqRef.current !== sequence) return;
      setPreviewCopyState('idle');
      previewTimerRef.current = null;
    }, 1500);
  }

  function insertMention(): void {
    if (!canInsertMention || !selectedPath) return;
    setQueuedPrompt(`@${selectedPath} `);
  }

  /** VB-9: explain the selected file in a read-only turn (no disk changes). */
  function explainFile(): void {
    if (!previewReady || !selectedPath || !activeSession) return;
    setQueuedExplainPrompt(buildExplainFilePrompt(selectedPath));
  }

  const hasPlanFile =
    filesLoaded && files.some((file) => file.path === 'PLAN.md' && file.type === 'file');
  const counts = planCounts(plan);
  const changedFiles = diffLoaded && diff ? diff.files : [];

  /**
   * P4.4: sending `/next` runs the next slice — the canvas asks Go for the
   * slice prompt (POST /automations/next), sends it as the turn's prompt and
   * checks the box after the turn succeeds. The queue then shows the next slice.
   */
  function execute(): void {
    if (!plan?.next) return;
    setQueuedPrompt('/next');
    closeInspector();
  }

  return (
    <div data-files-panel className="flex flex-col gap-4">
      <section aria-label="Workspace files" className="flex flex-col gap-2">
        <div className="flex items-center justify-between">
          <p className="label-micro">Project files</p>
          <span className="font-mono text-micro text-muted-foreground">
            {filesLoaded ? `${files.length} items` : '—'}
          </span>
        </div>
        {filesError ? (
          <Alert
            variant="destructive"
            role="alert"
            className="rounded-lg px-2.5 py-2 text-ui"
            contentClassName="items-center gap-2"
          >
            <AlertIcon className="mt-0" />
            <AlertContent className="flex flex-wrap items-center justify-between gap-2 space-y-0">
              <AlertDescription className="min-w-0 break-words text-current">
                {filesError}
              </AlertDescription>
              <button
                type="button"
                onClick={() => void refreshFiles()}
                className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-error-border px-2.5 py-1 text-micro text-current hover:bg-card focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              >
                Retry
              </button>
            </AlertContent>
          </Alert>
        ) : filesLoading && !filesLoaded ? (
          <div className="flex flex-col gap-1.5" aria-hidden="true">
            <Skeleton className="h-3 w-3/4" />
            <Skeleton className="h-3 w-1/2" />
          </div>
        ) : !filesLoaded ? (
          <div className="flex flex-wrap items-center justify-between gap-2 text-ui text-muted-foreground">
            <span>Files unavailable.</span>
            <button
              type="button"
              onClick={() => void refreshFiles()}
              className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-border px-2.5 py-1 text-micro text-muted-foreground hover:bg-card hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              Retry
            </button>
          </div>
        ) : tree.length === 0 ? (
          <p className="text-ui text-muted-foreground">No files found in this folder.</p>
        ) : (
          <div
            className="max-h-56 overflow-y-auto rounded-lg border border-border bg-card p-1.5"
            data-file-tree
          >
            <FileTree
              nodes={tree}
              depth={0}
              selectedPath={selectedPath}
              onSelect={(path) => void openFile(path)}
            />
          </div>
        )}

        {selectedPath ? (
          <div className="rounded-lg border border-border bg-background">
            <div className="flex flex-wrap items-center justify-between gap-1 border-b border-border px-2 py-1.5">
              <span
                className="min-w-0 flex-1 truncate font-mono text-code text-foreground"
                title={selectedPath}
              >
                {selectedPath}
              </span>
              <div className="flex shrink-0 items-center gap-1">
                <button
                  type="button"
                  aria-label="Copy file content"
                  disabled={!previewReady}
                  onClick={() => void copyPreview()}
                  className="inline-flex min-h-6 items-center rounded-md border border-border bg-card px-2.5 py-1 text-micro text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:text-muted-foreground"
                >
                  <span aria-live="polite">
                    {previewCopyState === 'copied'
                      ? 'Copied'
                      : previewCopyState === 'failed'
                        ? 'Copy failed'
                        : 'Copy'}
                  </span>
                </button>
                <button
                  type="button"
                  disabled={!canInsertMention}
                  onClick={insertMention}
                  title={
                    !activeSession
                      ? 'Start a session before inserting a file mention'
                      : !previewReady
                        ? 'Wait for the file preview to load'
                        : undefined
                  }
                  className="inline-flex min-h-6 items-center rounded-md border border-border bg-card px-2.5 py-1 text-micro text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:text-muted-foreground"
                >
                  Insert @path in prompt
                </button>
                <button
                  type="button"
                  data-explain-file
                  disabled={!previewReady || !activeSession}
                  onClick={explainFile}
                  title={
                    !activeSession
                      ? 'Start a session before explaining a file'
                      : !previewReady
                        ? 'Wait for the file preview to load'
                        : 'Explain this file in plain words (read-only)'
                  }
                  className="inline-flex min-h-6 items-center gap-1 rounded-md border border-border bg-card px-2.5 py-1 text-micro text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:text-muted-foreground"
                >
                  <Lightbulb aria-hidden="true" className="h-3 w-3" />
                  <span>Explain this</span>
                </button>
              </div>
            </div>
            {previewLoading ? (
              <p className="flex items-center gap-1.5 px-2 py-2 text-ui text-muted-foreground">
                <Spinner aria-hidden="true" className="h-3 w-3 animate-spin" />
                Loading file…
              </p>
            ) : previewError ? (
              <Alert
                variant="destructive"
                role="alert"
                className="rounded-none border-t border-destructive/20 px-2.5 py-2 text-ui"
              >
                <AlertIcon />
                <AlertContent>
                  <AlertDescription className="text-current">{previewError}</AlertDescription>
                </AlertContent>
              </Alert>
            ) : previewReady && preview ? (
              <>
                <div className="max-h-64 overflow-auto p-2 font-mono text-code text-foreground">
                  {tokenizeCode(preview.content).map((line) => (
                    <div key={line.number} className="flex min-w-0">
                      <span
                        aria-hidden="true"
                        className="me-2 inline-block w-6 shrink-0 select-none text-end text-muted-foreground"
                      >
                        {line.number}
                      </span>
                      <span className="min-w-0 flex-1 whitespace-pre">
                        {line.tokens.map((token, index) => (
                          <span key={index} className={tokenClass(token.kind)}>
                            {token.text}
                          </span>
                        ))}
                      </span>
                    </div>
                  ))}
                </div>
                {preview.truncated ? (
                  <p className="border-t border-border px-2 py-1 text-micro text-warning-text">
                    Preview cut off at 500 lines / 50 KB.
                  </p>
                ) : null}
              </>
            ) : (
              <p className="px-2 py-2 text-ui text-muted-foreground">
                Preview unavailable for this file.
              </p>
            )}
          </div>
        ) : null}
      </section>

      <section
        aria-label="Changed files"
        className="flex flex-col gap-2 border-t border-border pt-3"
      >
        <div className="flex items-center justify-between">
          <p className="label-micro">Changes</p>
          <button
            type="button"
            onClick={() => {
              void refreshFiles();
              void refreshPlan();
              void refreshDiff();
            }}
            aria-label="Refresh files"
            className="inline-flex h-6 w-6 items-center justify-center rounded text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            <Refresh
              aria-hidden="true"
              className={cn('h-3 w-3', (filesLoading || diffLoading) && 'animate-spin')}
            />
          </button>
        </div>

        {diffError ? (
          <div className="flex flex-wrap items-center justify-between gap-2 text-ui text-error-text">
            <span className="min-w-0 break-words">{diffError}</span>
            <button
              type="button"
              onClick={() => void refreshDiff()}
              className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-error-border px-2.5 py-1 text-micro text-error-text hover:bg-card focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              Retry
            </button>
          </div>
        ) : diffLoading && !diffLoaded ? (
          <div className="flex flex-col gap-1.5" aria-hidden="true">
            <Skeleton className="h-3 w-3/4" />
            <Skeleton className="h-3 w-2/3" />
            <Skeleton className="h-3 w-1/2" />
          </div>
        ) : !diffLoaded || !diff ? (
          <div className="flex flex-wrap items-center justify-between gap-2 text-ui text-muted-foreground">
            <span>Changes unavailable.</span>
            <button
              type="button"
              onClick={() => void refreshDiff()}
              className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-border px-2.5 py-1 text-micro text-muted-foreground hover:bg-card hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              Retry
            </button>
          </div>
        ) : diff.files_changed === 0 ? (
          <p className="text-ui text-muted-foreground">No changes</p>
        ) : (
          <>
            <ul className="flex flex-col gap-0.5">
              {changedFiles.map((file) => {
                const counts = diffCount(file.additions, file.deletions);
                return (
                  <li key={file.path} className="flex items-center gap-1.5">
                    <Edit aria-hidden="true" className="h-3 w-3 shrink-0 text-warning-text" />
                    <span
                      className="min-w-0 flex-1 truncate font-mono text-code text-foreground"
                      title={file.path}
                    >
                      {file.path}
                    </span>
                    {file.collapsed ? (
                      <span className="shrink-0 rounded border border-border bg-background px-1 font-mono text-micro text-muted-foreground">
                        collapsed
                      </span>
                    ) : null}
                    <span className="shrink-0 rounded border border-border bg-background px-1 font-mono text-micro text-warning-text">
                      {file.status}
                    </span>
                    {counts.added ? (
                      <span className="shrink-0 font-mono text-micro text-success-text">
                        {counts.added}
                      </span>
                    ) : null}
                    {counts.removed ? (
                      <span className="shrink-0 font-mono text-micro text-error-text">
                        {counts.removed}
                      </span>
                    ) : null}
                  </li>
                );
              })}
            </ul>
            <p className="font-mono text-code text-muted-foreground">
              +{diff.additions} / -{diff.deletions} across {diff.files_changed} file(s)
            </p>
            {/* The full unified diff + guarded Discard changes — the canvas
                keeps only the per-turn change cards. */}
            <DiffViewerCard onExplain={setQueuedExplainPrompt} />
          </>
        )}
      </section>

      {/* Session attachments, separate from the Git changed-files list. */}
      <section aria-label="Attachments" className="flex flex-col gap-2 border-t border-border pt-3">
        <p className="label-micro">Attachments</p>

        {attachmentsError ? (
          <Alert
            variant="destructive"
            role="alert"
            className="rounded-lg px-2.5 py-2 text-ui"
            contentClassName="items-center gap-2"
          >
            <AlertIcon className="mt-0" />
            <AlertContent className="flex flex-wrap items-center justify-between gap-2 space-y-0">
              <AlertDescription className="min-w-0 break-words text-current">
                {attachmentsError}
              </AlertDescription>
              <button
                type="button"
                onClick={() => setAttachmentsReload((current) => current + 1)}
                className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-error-border px-2.5 py-1 text-micro text-current hover:bg-card focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              >
                Retry
              </button>
            </AlertContent>
          </Alert>
        ) : attachmentsLoading && !attachmentsLoaded ? (
          <p className="text-ui text-muted-foreground">Loading attachments…</p>
        ) : !attachmentsLoaded ? (
          <div className="flex flex-wrap items-center justify-between gap-2 text-ui text-muted-foreground">
            <span>Attachments unavailable.</span>
            <button
              type="button"
              onClick={() => setAttachmentsReload((current) => current + 1)}
              className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-border px-2.5 py-1 text-micro text-muted-foreground hover:bg-card hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              Retry
            </button>
          </div>
        ) : attachments.length === 0 ? (
          <p className="text-ui text-muted-foreground">No attachments in this session</p>
        ) : (
          <ul className="flex flex-col gap-1.5">
            {attachments.map((attachment) => (
              <AttachmentRow key={attachment.id} attachment={attachment} />
            ))}
          </ul>
        )}
      </section>

      <section aria-label="PLAN.md tasks" className="border-t border-border pt-3">
        <div className="rounded-lg border border-border bg-card p-3 shadow-highlight">
          <div className="flex items-center justify-between gap-2">
            <p className="label-micro">PLAN.md · /next queue</p>
            {counts && plan?.has_plan_md ? (
              <span className="font-mono text-micro tabular-nums text-muted-foreground">
                {counts.completed}/{counts.total}
              </span>
            ) : null}
          </div>

          {planError ? (
            <Alert
              variant="destructive"
              role="alert"
              className="mt-1.5 rounded-lg px-2.5 py-2 text-ui"
              contentClassName="items-center gap-2"
            >
              <AlertIcon className="mt-0" />
              <AlertContent className="flex flex-wrap items-center justify-between gap-2 space-y-0">
                <AlertDescription className="min-w-0 break-words text-current">
                  {planError}
                </AlertDescription>
                <button
                  type="button"
                  onClick={() => void refreshPlan()}
                  className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-error-border px-2.5 py-1 text-micro text-current hover:bg-card focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                >
                  Retry
                </button>
              </AlertContent>
            </Alert>
          ) : planLoading && !planLoaded ? (
            <p className="mt-1.5 text-ui text-muted-foreground">Reading PLAN.md…</p>
          ) : !planLoaded || !plan ? (
            <div className="mt-1.5 flex flex-wrap items-center justify-between gap-2 text-ui text-muted-foreground">
              <span>PLAN.md unavailable.</span>
              <button
                type="button"
                onClick={() => void refreshPlan()}
                className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-border px-2.5 py-1 text-micro text-muted-foreground hover:bg-card hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              >
                Retry
              </button>
            </div>
          ) : !plan.has_plan_md ? (
            <p className="mt-1.5 text-ui text-muted-foreground">
              {hasPlanFile
                ? 'PLAN.md exists, but has no - [ ] **Task** items for /next.'
                : 'No PLAN.md found in the project root.'}
            </p>
          ) : plan.next === null || !counts ? (
            <p className="mt-1.5 text-ui text-muted-foreground">
              All PLAN.md tasks complete ({counts?.completed ?? 0}/{counts?.total ?? 0})
            </p>
          ) : (
            <>
              <p className="mt-1.5 font-mono text-code text-primary-text">
                {plan.next.phase ?? 'Unphased'}
              </p>
              <p className="mt-1 text-ui font-medium text-foreground">{plan.next.title}</p>
              {plan.next.verify_command ? (
                <p className="mt-1 break-all font-mono text-code text-muted-foreground">
                  Check: {plan.next.verify_command}
                </p>
              ) : null}
              <p className="mt-1 font-mono text-code text-muted-foreground">
                {counts.completed}/{counts.total} tasks complete
              </p>

              {counts.upcoming.length > 0 ? (
                <ol aria-label="PLAN.md queue" className="mt-2.5 flex flex-col gap-0.5">
                  {counts.upcoming.slice(0, QUEUE_PREVIEW).map((slice, index) => (
                    <li
                      key={`${slice.line}-${slice.title}`}
                      aria-current={index === 0 ? 'step' : undefined}
                      className={cn(
                        'flex min-w-0 items-center gap-1.5 rounded-md px-1.5 py-1 font-mono text-micro',
                        index === 0 ? 'bg-muted text-foreground' : 'text-muted-foreground',
                      )}
                    >
                      <span aria-hidden="true" className="shrink-0">
                        {index === 0 ? '▸' : '·'}
                      </span>
                      <span className="shrink-0 tabular-nums text-muted-foreground">
                        L{slice.line}
                      </span>
                      <span className="min-w-0 flex-1 truncate" title={slice.title}>
                        {slice.title}
                      </span>
                      {index === 0 ? (
                        <span className="shrink-0 rounded border border-border bg-card px-1 text-micro text-muted-foreground">
                          Next
                        </span>
                      ) : null}
                    </li>
                  ))}
                </ol>
              ) : null}
              {counts.upcoming.length > QUEUE_PREVIEW ? (
                <p className="mt-1 px-1.5 font-mono text-micro text-muted-foreground">
                  +{counts.upcoming.length - QUEUE_PREVIEW} more task(s) in the queue
                </p>
              ) : null}

              <Button
                type="button"
                onClick={execute}
                disabled={!activeSession}
                className="mt-2.5 w-full"
              >
                <Play aria-hidden="true" data-icon="inline-start" />
                <span>{activeSession ? 'Run next task' : 'Start a session first'}</span>
              </Button>
            </>
          )}
        </div>
      </section>

      {filesLoading ? (
        <p className="flex items-center gap-1.5 text-code text-muted-foreground">
          <Spinner aria-hidden="true" className="h-3 w-3 animate-spin" />
          Reading workspace files…
        </p>
      ) : null}
    </div>
  );
}

function FileTree({
  nodes,
  depth,
  selectedPath,
  onSelect,
}: {
  nodes: WorkspaceTreeNode[];
  depth: number;
  selectedPath: string | null;
  onSelect: (path: string) => void;
}) {
  return (
    <ul className="flex flex-col gap-0.5">
      {nodes.map((node) => {
        if (node.type === 'dir') {
          return (
            <li key={node.path}>
              <details open={depth === 0} className="group">
                <summary className="flex min-h-6 cursor-pointer list-none items-center gap-1 rounded px-1.5 py-1 text-ui text-muted-foreground hover:bg-muted hover:text-foreground">
                  <ChevronRight
                    aria-hidden="true"
                    className="h-3 w-3 shrink-0 -rotate-90 transition-transform duration-150 group-open:rotate-0"
                  />
                  <Folder aria-hidden="true" className="h-3 w-3 shrink-0" />
                  <span className="truncate font-mono text-code">{node.name}</span>
                </summary>
                <div className="ms-3 border-s border-border ps-2">
                  <FileTree
                    nodes={node.children}
                    depth={depth + 1}
                    selectedPath={selectedPath}
                    onSelect={onSelect}
                  />
                </div>
              </details>
            </li>
          );
        }

        const selected = selectedPath === node.path;
        return (
          <li key={node.path}>
            <button
              type="button"
              onClick={() => onSelect(node.path)}
              className={cn(
                'flex min-h-6 w-full items-center gap-1 rounded px-1.5 py-1 text-start text-ui transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
                selected
                  ? 'bg-muted text-foreground'
                  : 'text-muted-foreground hover:bg-muted hover:text-foreground',
              )}
            >
              <FileText aria-hidden="true" className="h-3 w-3 shrink-0" />
              <span className="truncate font-mono text-code">{node.name}</span>
            </button>
          </li>
        );
      })}
    </ul>
  );
}
