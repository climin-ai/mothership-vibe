import { useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowsClockwise,
  CaretRight,
  CircleNotch,
  DownloadSimple,
  FileCode,
  Folder,
  NotePencil,
  Play,
} from '@phosphor-icons/react';
import type { AttachmentMetadata } from '@mothership/shared';
import { api, type WorkspaceFilePreview } from '@/lib/api';
import { copyTextToClipboard } from '@/lib/clipboard';
import { tokenizeCode, tokenClass } from '@/lib/code-highlight';
import { buildWorkspaceTree, type WorkspaceTreeNode } from '@/lib/file-tree';
import { attachmentPreviewUrl } from '@/lib/attachments';
import { formatAttachmentSize } from '@/lib/attachment-drafts';
import { cn, diffCount } from '@/lib/utils';
import { useInspectorStore } from '@/store/inspector-store';
import { useSessionStore } from '@/store/session-store';
import { useWorkspaceStore } from '@/store/workspace-store';
import { SlideOverDrawer } from '@/components/drawers/SlideOverDrawer';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';

/**
 * VPS Files & PLAN.md drawer (DESIGN.md §6.3, docs/FEATURES.md Feature 6).
 *
 * Lists files changed on the VPS with their counts, then the `/next` queue card
 * showing the next unchecked slice and a one-click execute button.
 */
export function VpsFilesDrawer({
  open,
  onClose,
  onExecuteNextSlice,
}: {
  open: boolean;
  onClose: () => void;
  onExecuteNextSlice: (prompt: string) => void;
}) {
  const { activeWorkspace, setDrawer } = useWorkspaceStore();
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
  } = useInspectorStore();
  const { activeSession, setQueuedPrompt } = useSessionStore();

  /**
   * F6: the session's attachments. Loaded from the session detail when the
   * drawer opens and reset on a session change, so another session's
   * attachments can never be shown. Failure is an explicit error state, never
   * an empty list.
   */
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

  useEffect(() => {
    const sessionId = activeSession?.id;
    const seq = attachmentsSeqRef.current + 1;
    attachmentsSeqRef.current = seq;
    setAttachments([]);
    setAttachmentsError(null);
    setAttachmentsLoaded(false);

    if (!open || !sessionId) {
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
  }, [open, activeSession?.id, attachmentsReload]);

  // Load the tree the first time the drawer opens.
  useEffect(() => {
    if (open) {
      void refreshFiles();
      void refreshPlan();
      void refreshDiff();
    }
  }, [open, refreshFiles, refreshPlan, refreshDiff]);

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
  }, [open, activeWorkspace?.id]);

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

  async function openFile(path: string): Promise<void> {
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
  }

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
    setDrawer(null);
    onClose();
  }

  const hasPlanFile =
    filesLoaded && files.some((file) => file.path === 'PLAN.md' && file.type === 'file');
  const changedFiles = diffLoaded && diff ? diff.files : [];

  /**
   * A6: the server owns the slice. Sending `/next` is enough — the route reads
   * PLAN.md and injects the task, so the client no longer composes the prompt.
   */
  function execute(): void {
    if (!plan?.next_slice) return;

    onExecuteNextSlice('/next');
    setDrawer(null);
    onClose();
  }

  return (
    <SlideOverDrawer open={open} onClose={onClose} title="Server Files" width="files">
      <div className="border-t border-line pt-3 pb-3">
        <div className="flex items-center justify-between">
          <p className="label-micro">Workspace Files</p>
          <span className="font-mono text-micro text-ink-secondary">
            {filesLoaded ? `${files.length} items` : '—'}
          </span>
        </div>
        {filesError ? (
          <div
            role="alert"
            className="mt-2 flex flex-wrap items-center justify-between gap-2 text-ui text-crimson-text"
          >
            <span className="min-w-0 break-words">{filesError}</span>
            <button
              type="button"
              onClick={() => void refreshFiles()}
              className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-crimson-border px-2.5 py-1 text-micro text-crimson-text hover:bg-surface focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              Retry
            </button>
          </div>
        ) : filesLoading && !filesLoaded ? (
          <div className="mt-2 flex flex-col gap-1.5" aria-hidden="true">
            <Skeleton className="h-3 w-3/4" />
            <Skeleton className="h-3 w-1/2" />
          </div>
        ) : !filesLoaded ? (
          <div className="mt-2 flex flex-wrap items-center justify-between gap-2 text-ui text-ink-secondary">
            <span>Workspace files unavailable.</span>
            <button
              type="button"
              onClick={() => void refreshFiles()}
              className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-line px-2.5 py-1 text-micro text-ink-secondary hover:bg-surface hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              Retry
            </button>
          </div>
        ) : tree.length === 0 ? (
          <p className="mt-2 text-ui text-ink-secondary">No files found in the workspace.</p>
        ) : (
          <div
            className="mt-2 max-h-56 overflow-y-auto rounded-md border border-line bg-card p-1.5"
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
          <div className="mt-3 rounded-md border border-line bg-canvas">
            <div className="flex flex-wrap items-center justify-between gap-1 border-b border-line px-2 py-1.5">
              <span
                className="min-w-0 flex-1 truncate font-mono text-code text-ink"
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
                  className="inline-flex min-h-6 items-center rounded-md border border-line bg-surface px-2.5 py-1 text-micro text-ink-secondary transition-colors duration-150 hover:bg-elevated hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:text-ink-secondary"
                >
                  <span aria-live="polite">
                    {previewCopyState === 'copied'
                      ? 'Copied ✓'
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
                  className="inline-flex min-h-6 items-center rounded-md border border-line bg-surface px-2.5 py-1 text-micro text-ink-secondary transition-colors duration-150 hover:bg-elevated hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:text-ink-secondary"
                >
                  Insert @path in prompt
                </button>
              </div>
            </div>
            {previewLoading ? (
              <p className="flex items-center gap-1.5 px-2 py-2 text-ui text-ink-secondary">
                <CircleNotch aria-hidden="true" className="h-3 w-3 animate-spin" />
                Loading file…
              </p>
            ) : previewError ? (
              <p role="alert" className="px-2 py-2 text-ui text-crimson-text">
                {previewError}
              </p>
            ) : previewReady && preview ? (
              <>
                <div className="max-h-64 overflow-auto p-2 font-mono text-code text-ink">
                  {tokenizeCode(preview.content).map((line) => (
                    <div key={line.number} className="flex min-w-0">
                      <span
                        aria-hidden="true"
                        className="me-2 inline-block w-6 shrink-0 select-none text-end text-ink-secondary"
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
                  <p className="border-t border-line px-2 py-1 text-micro text-amber-text">
                    Preview cut off at 500 lines / 50 KB.
                  </p>
                ) : null}
              </>
            ) : (
              <p className="px-2 py-2 text-ui text-ink-secondary">
                Preview unavailable for this file.
              </p>
            )}
          </div>
        ) : null}
      </div>

      <div className="border-t border-line pt-3 pb-3">
        <div className="flex items-center justify-between">
          <p className="label-micro">Changed on server</p>
          <button
            type="button"
            onClick={() => {
              void refreshFiles();
              void refreshPlan();
              void refreshDiff();
            }}
            aria-label="Refresh server files"
            className="inline-flex h-6 w-6 items-center justify-center rounded text-ink-secondary hover:bg-elevated hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            <ArrowsClockwise
              aria-hidden="true"
              className={cn('h-3 w-3', (filesLoading || diffLoading) && 'animate-spin')}
            />
          </button>
        </div>

        {diffError ? (
          <div className="mt-2 flex flex-wrap items-center justify-between gap-2 text-ui text-crimson-text">
            <span className="min-w-0 break-words">{diffError}</span>
            <button
              type="button"
              onClick={() => void refreshDiff()}
              className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-crimson-border px-2.5 py-1 text-micro text-crimson-text hover:bg-surface focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              Retry
            </button>
          </div>
        ) : diffLoading && !diffLoaded ? (
          <div className="mt-2 flex flex-col gap-1.5" aria-hidden="true">
            <Skeleton className="h-3 w-3/4" />
            <Skeleton className="h-3 w-2/3" />
            <Skeleton className="h-3 w-1/2" />
          </div>
        ) : !diffLoaded || !diff ? (
          <div className="mt-2 flex flex-wrap items-center justify-between gap-2 text-ui text-ink-secondary">
            <span>Changed files unavailable.</span>
            <button
              type="button"
              onClick={() => void refreshDiff()}
              className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-line px-2.5 py-1 text-micro text-ink-secondary hover:bg-surface hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              Retry
            </button>
          </div>
        ) : diff.files_changed === 0 ? (
          <p className="mt-2 text-ui text-ink-secondary">No files changed on this server.</p>
        ) : (
          <>
            <ul className="mt-2 flex flex-col gap-0.5">
              {changedFiles.map((file) => {
                const counts = diffCount(file.additions, file.deletions);
                return (
                  <li key={file.path} className="flex items-center gap-1.5">
                    <NotePencil aria-hidden="true" className="h-3 w-3 shrink-0 text-amber-text" />
                    <span
                      className="min-w-0 flex-1 truncate font-mono text-code text-ink"
                      title={file.path}
                    >
                      {file.path}
                    </span>
                    {file.collapsed ? (
                      <span className="shrink-0 rounded border border-line bg-canvas px-1 font-mono text-micro text-ink-secondary">
                        collapsed
                      </span>
                    ) : null}
                    <span className="shrink-0 rounded border border-line bg-canvas px-1 font-mono text-micro text-amber-text">
                      {file.status}
                    </span>
                    {counts.added ? (
                      <span className="shrink-0 font-mono text-micro text-emerald-text">
                        +{counts.added}
                      </span>
                    ) : null}
                    {counts.removed ? (
                      <span className="shrink-0 font-mono text-micro text-crimson-text">
                        -{counts.removed}
                      </span>
                    ) : null}
                  </li>
                );
              })}
            </ul>
            <p className="mt-2 font-mono text-code text-ink-secondary">
              +{diff.additions} / -{diff.deletions} across {diff.files_changed} file(s)
            </p>
          </>
        )}
      </div>

      {/* F6: session attachments, separate from the Git changed-files list. */}
      <div className="border-t border-line pt-3 pb-3">
        <p className="label-micro">Attachments</p>

        {attachmentsError ? (
          <div
            role="alert"
            className="mt-2 flex flex-wrap items-center justify-between gap-2 text-ui text-crimson-text"
          >
            <span className="min-w-0 break-words">{attachmentsError}</span>
            <button
              type="button"
              onClick={() => setAttachmentsReload((current) => current + 1)}
              className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-crimson-border px-2.5 py-1 text-micro text-crimson-text hover:bg-surface focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              Retry
            </button>
          </div>
        ) : attachmentsLoading && !attachmentsLoaded ? (
          <p className="mt-2 text-ui text-ink-secondary">Loading attachments…</p>
        ) : !attachmentsLoaded ? (
          <div className="mt-2 flex flex-wrap items-center justify-between gap-2 text-ui text-ink-secondary">
            <span>Attachments unavailable.</span>
            <button
              type="button"
              onClick={() => setAttachmentsReload((current) => current + 1)}
              className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-line px-2.5 py-1 text-micro text-ink-secondary hover:bg-surface hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            >
              Retry
            </button>
          </div>
        ) : attachments.length === 0 ? (
          <p className="mt-2 text-ui text-ink-secondary">No attachments in this session</p>
        ) : (
          <ul className="mt-2 flex flex-col gap-1.5">
            {attachments.map((attachment) => {
              const ready = attachment.status === 'ready';

              return (
                <li
                  key={attachment.id}
                  data-drawer-attachment={attachment.id}
                  className="flex items-center gap-2 rounded-md border border-border bg-card px-2 py-1.5"
                >
                  {ready && attachment.kind === 'image' ? (
                    <img
                      src={attachmentPreviewUrl(attachment.id)}
                      alt=""
                      className="h-8 w-8 shrink-0 rounded border border-border bg-canvas object-contain"
                    />
                  ) : null}
                  <span className="min-w-0 flex-1 text-start">
                    <span className="block truncate text-ui text-ink">
                      {attachment.original_name}
                    </span>
                    <span className="block text-micro text-ink-secondary">
                      {ready
                        ? formatAttachmentSize(attachment.size_bytes)
                        : attachment.status === 'failed'
                          ? 'Unavailable'
                          : 'Processing…'}
                    </span>
                  </span>
                  {ready ? (
                    <a
                      href={attachmentPreviewUrl(attachment.id)}
                      download={attachment.original_name}
                      aria-label={`Download ${attachment.original_name}`}
                      className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded text-ink-secondary transition-colors duration-150 hover:bg-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                    >
                      <DownloadSimple aria-hidden="true" className="h-3.5 w-3.5" />
                    </a>
                  ) : null}
                </li>
              );
            })}
          </ul>
        )}
      </div>

      <div className="border-t border-line">
        <div className="mt-4 rounded-lg border border-line bg-card p-3">
          <p className="label-micro text-royal-text">PLAN.md Tasks</p>

          {planError ? (
            <div
              role="alert"
              className="mt-1.5 flex flex-wrap items-center justify-between gap-2 text-ui text-crimson-text"
            >
              <span className="min-w-0 break-words">{planError}</span>
              <button
                type="button"
                onClick={() => void refreshPlan()}
                className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-crimson-border px-2.5 py-1 text-micro text-crimson-text hover:bg-surface focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              >
                Retry
              </button>
            </div>
          ) : planLoading && !planLoaded ? (
            <p className="mt-1.5 text-ui text-royal-text">Reading PLAN.md…</p>
          ) : !planLoaded || !plan ? (
            <div className="mt-1.5 flex flex-wrap items-center justify-between gap-2 text-ui text-ink-secondary">
              <span>PLAN.md unavailable.</span>
              <button
                type="button"
                onClick={() => void refreshPlan()}
                className="inline-flex min-h-6 shrink-0 items-center rounded-md border border-line px-2.5 py-1 text-micro text-ink-secondary hover:bg-surface hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              >
                Retry
              </button>
            </div>
          ) : !plan.has_plan_md ? (
            <p className="mt-1.5 text-ui text-royal-text">
              {hasPlanFile
                ? 'PLAN.md exists, but has no - [ ] **Task** items for /next.'
                : 'No PLAN.md found in the project root.'}
            </p>
          ) : plan.next_slice === null ? (
            <p className="mt-1.5 text-ui text-royal-text">
              All PLAN.md tasks complete ✓ ({plan.completed_count}/{plan.total_count})
            </p>
          ) : (
            <>
              <p className="mt-1.5 font-mono text-code text-royal-text">{plan.next_slice.phase}</p>
              <p className="mt-1 text-ui font-medium text-ink">{plan.next_slice.title}</p>
              {plan.next_slice.verify_command ? (
                <p className="mt-1 break-all font-mono text-code text-royal-text">
                  Check: {plan.next_slice.verify_command}
                </p>
              ) : null}
              <p className="mt-1 font-mono text-code text-royal-text">
                {plan.completed_count}/{plan.total_count} tasks complete
              </p>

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
      </div>

      {filesLoading ? (
        <p className="mt-2 flex items-center gap-1.5 text-code text-ink-secondary">
          <CircleNotch aria-hidden="true" className="h-3 w-3 animate-spin" />
          Reading server storage…
        </p>
      ) : null}
    </SlideOverDrawer>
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
                <summary className="flex min-h-6 cursor-pointer list-none items-center gap-1 rounded px-1.5 py-1 text-ui text-ink-secondary hover:bg-elevated hover:text-ink">
                  <CaretRight
                    aria-hidden="true"
                    className="h-3 w-3 shrink-0 -rotate-90 transition-transform duration-150 group-open:rotate-0"
                  />
                  <Folder aria-hidden="true" className="h-3 w-3 shrink-0" />
                  <span className="truncate font-mono text-code">{node.name}</span>
                </summary>
                <div className="ms-3 border-s border-line ps-2">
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
                  ? 'bg-elevated text-ink'
                  : 'text-ink-secondary hover:bg-elevated hover:text-ink',
              )}
            >
              <FileCode aria-hidden="true" className="h-3 w-3 shrink-0" />
              <span className="truncate font-mono text-code">{node.name}</span>
            </button>
          </li>
        );
      })}
    </ul>
  );
}
