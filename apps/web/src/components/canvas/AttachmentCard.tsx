import { useState } from 'react';
import { DownloadSimple, FileText, Image as ImageIcon } from '@phosphor-icons/react';
import { attachmentPreviewUrl } from '@/lib/attachments';
import {
  attachmentTypeLabel,
  resolveAttachmentCard,
  type ResolvedAttachmentCard,
} from '@/lib/attachment-cards';
import { formatAttachmentSize } from '@/lib/attachment-drafts';
import type { AttachmentMetadata } from '@mothership/shared';

/**
 * F6 — a persistent attachment card in the conversation feed (DESIGN.md §5.7).
 *
 * Solid tokens only, logical properties only, and **inert**: never cherry or
 * royal, because those accents belong to primary actions and tool badges. The
 * card never disappears: when the attachment is gone or failed it stays in place
 * as "Attachment unavailable" so history is not rewritten.
 */
interface AttachmentCardProps {
  id: string;
  fallbackName: string;
  fallbackKind?: 'text' | 'image' | null;
  metadata: AttachmentMetadata | null | undefined;
}

export function AttachmentCard({ id, fallbackName, fallbackKind, metadata }: AttachmentCardProps) {
  const [previewFailed, setPreviewFailed] = useState(false);

  const card: ResolvedAttachmentCard = resolveAttachmentCard({
    id,
    fallbackName,
    fallbackKind,
    metadata,
  });

  const unavailable = card.state !== 'ready' || (card.kind === 'image' && previewFailed);
  const typeLabel = attachmentTypeLabel(card.mediaType, card.kind);

  return (
    <div
      data-attachment-card={card.id}
      data-state={unavailable ? 'unavailable' : 'ready'}
      className="flex max-w-full flex-col gap-2 rounded-lg border border-border bg-card px-3 py-2"
    >
      <div className="flex min-w-0 items-center gap-2">
        {card.kind === 'image' ? (
          <ImageIcon aria-hidden="true" className="h-4 w-4 shrink-0 text-ink-secondary" />
        ) : (
          <FileText aria-hidden="true" className="h-4 w-4 shrink-0 text-ink-secondary" />
        )}

        <span className="min-w-0 flex-1 text-start">
          <span className="block truncate text-ui text-ink">{card.name}</span>
          <span className="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-micro text-ink-secondary">
            {unavailable ? (
              <span>Attachment unavailable</span>
            ) : (
              <>
                <span>{formatAttachmentSize(card.sizeBytes ?? 0)}</span>
                <span className="rounded border border-border bg-elevated px-1 py-0.5">
                  {typeLabel}
                </span>
                {card.truncated ? <span>Shortened for the model</span> : null}
              </>
            )}
          </span>
        </span>

        {!unavailable ? (
          <a
            href={attachmentPreviewUrl(card.id)}
            download={card.name}
            className="shrink-0 rounded px-1.5 py-1 text-ui text-ink-secondary transition-colors duration-150 hover:bg-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            <DownloadSimple aria-hidden="true" className="me-1 inline h-3.5 w-3.5" />
            Download
          </a>
        ) : null}
      </div>

      {!unavailable && card.kind === 'image' ? (
        <img
          src={attachmentPreviewUrl(card.id)}
          alt={`Preview of ${card.name}`}
          onError={() => setPreviewFailed(true)}
          className="max-h-48 max-w-full rounded border border-border bg-canvas object-contain"
        />
      ) : null}
    </div>
  );
}
