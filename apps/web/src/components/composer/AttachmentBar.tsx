import { Image, Attachment, Close } from '@neaticons/react';
import { Spinner } from '@/components/ui/spinner';
import { attachmentPreviewUrl } from '@/lib/attachments';
import { useAttachmentBlobUrl } from '@/lib/attachment-blob';
import { formatAttachmentSize, type DraftAttachment } from '@/lib/attachment-drafts';
import { cn } from '@/lib/utils';

/**
 * F5 — the composer attachment bar (DESIGN.md §5.7).
 *
 * Solid tokens only, logical properties only, no blur/glow/translucency, and the
 * same 2px `--ring` focus outline as every other control. Each draft renders in
 * one of four states: uploading (spinner + determinate bar), processing
 * ("Processing…"), ready (chip or image thumbnail), or error (`role="alert"`,
 * reason, Retry, Remove).
 */
interface AttachmentBarProps {
  drafts: DraftAttachment[];
  onRemove: (localId: string) => void;
  onRetry: (localId: string) => void;
  /** Streaming or otherwise disabled: readable, non-interactive. */
  disabled?: boolean;
}

/** Authenticated image thumbnail for a ready draft (blob URL, same-origin fallback). */
function DraftThumb({ id }: { id: string }) {
  const { blobUrl } = useAttachmentBlobUrl(id);
  return (
    <img
      src={blobUrl ?? attachmentPreviewUrl(id)}
      alt=""
      className="h-10 w-10 shrink-0 rounded border border-border bg-card object-contain"
    />
  );
}

function RemoveButton({
  name,
  onClick,
  disabled,
}: {
  name: string;
  onClick: () => void;
  disabled: boolean;
}) {
  return (
    <button
      type="button"
      aria-label={`Remove ${name}`}
      onClick={onClick}
      disabled={disabled}
      className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60 sm:h-6 sm:w-6"
    >
      <Close aria-hidden="true" className="h-3 w-3" />
    </button>
  );
}

export function AttachmentBar({ drafts, onRemove, onRetry, disabled = false }: AttachmentBarProps) {
  if (drafts.length === 0) return null;

  const busy = drafts.some(
    (draft) => draft.status === 'uploading' || draft.status === 'processing',
  );
  const failedCount = drafts.filter((draft) => draft.status === 'error').length;
  const announcement = busy
    ? 'Attachment upload in progress'
    : failedCount > 0
      ? `${failedCount} attachment${failedCount === 1 ? '' : 's'} failed to upload`
      : 'Attachments ready';

  return (
    <div className="flex flex-col gap-1 px-3.5 pb-1 pt-2">
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="sr-only" aria-live="polite">
          {announcement}
        </span>

        {drafts.map((draft) => {
          if (draft.status === 'error') {
            return (
              <div
                key={draft.localId}
                role="alert"
                className="flex min-w-0 max-w-full items-start gap-2 rounded-md border border-error-border bg-error-bg px-2 py-1 text-error-text"
              >
                <Attachment aria-hidden="true" className="mt-0.5 h-3 w-3 shrink-0" />
                <span className="min-w-0 flex-1 text-start">
                  <span className="block max-w-full break-all text-ui" title={draft.name}>
                    {draft.name}
                  </span>
                  <span
                    className="block whitespace-normal break-words text-micro"
                    title={draft.error ?? 'Upload failed'}
                  >
                    {draft.error ?? 'Upload failed'}
                  </span>
                </span>
                <button
                  type="button"
                  onClick={() => onRetry(draft.localId)}
                  disabled={disabled}
                  className="inline-flex min-h-6 shrink-0 items-center px-1 text-ui underline underline-offset-2 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60"
                >
                  Retry
                </button>
                <RemoveButton
                  name={draft.name}
                  onClick={() => onRemove(draft.localId)}
                  disabled={disabled}
                />
              </div>
            );
          }

          const uploading = draft.status === 'uploading';
          const processing = draft.status === 'processing';
          const isImage = draft.kind === 'image';

          return (
            <div
              key={draft.localId}
              data-status={draft.status}
              className={cn(
                'relative flex min-w-0 max-w-full items-center gap-2 rounded-md border border-border bg-muted px-2 py-1 text-foreground',
                disabled && 'opacity-60',
              )}
            >
              {isImage && draft.id ? (
                <DraftThumb id={draft.id} />
              ) : isImage ? (
                <span
                  aria-hidden="true"
                  className="flex h-10 w-10 shrink-0 items-center justify-center rounded border border-border bg-card text-muted-foreground"
                >
                  <Image className="h-4 w-4" />
                </span>
              ) : (
                <Attachment aria-hidden="true" className="h-3 w-3 shrink-0 text-muted-foreground" />
              )}

              <span className="min-w-0 flex-1">
                <span className="block max-w-[160px] truncate text-ui">{draft.name}</span>
                <span className="block text-micro text-muted-foreground">
                  {uploading
                    ? `${draft.progress}%`
                    : processing
                      ? 'Processing…'
                      : formatAttachmentSize(draft.size)}
                </span>
              </span>

              {uploading ? (
                <Spinner
                  aria-hidden="true"
                  className="h-3 w-3 shrink-0 animate-spin text-muted-foreground"
                />
              ) : null}

              <RemoveButton
                name={draft.name}
                onClick={() => onRemove(draft.localId)}
                disabled={disabled}
              />

              {uploading ? (
                <span
                  role="progressbar"
                  aria-valuenow={draft.progress}
                  aria-valuemin={0}
                  aria-valuemax={100}
                  aria-label={`Uploading ${draft.name}`}
                  className="absolute inset-x-2 bottom-0 h-0.5 overflow-hidden rounded bg-border"
                >
                  <span
                    className="block h-full bg-primary"
                    style={{ width: `${draft.progress}%` }}
                  />
                </span>
              ) : null}
            </div>
          );
        })}
      </div>

      {/* F7: what actually leaves the box when this message is sent. */}
      <p className="text-start text-micro text-muted-foreground">
        Attachments go to your AI provider. Text is trimmed to fit the context limit, and images are
        resized and sent only if the selected model can read images.
      </p>
    </div>
  );
}
