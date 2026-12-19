import {
  attachmentReferenceSchema,
  type AttachmentKind,
  type AttachmentMetadata,
} from '@mothership/shared';

/**
 * F6 — resolving a persisted `data-attachment` part into what the card shows.
 *
 * The conversation stores only the reference (`id` + display hints). The live
 * metadata comes from the session's attachment list (or a direct lookup). When
 * the attachment is gone — deleted, failed, still processing, or owned by
 * another session — the card must stay in the feed as "Attachment unavailable"
 * rather than disappear and rewrite history.
 */

export type AttachmentCardState = 'ready' | 'unavailable';

export interface ResolvedAttachmentCard {
  id: string;
  name: string;
  kind: AttachmentKind;
  state: AttachmentCardState;
  /** Present only when ready. */
  sizeBytes: number | null;
  mediaType: string | null;
  width: number | null;
  height: number | null;
  /** True when the model only received a bounded prefix. */
  truncated: boolean;
  /** True when the preview failed to load and the card fell back. */
  previewFailed?: boolean;
}

export interface AttachmentPartLike {
  type?: string;
  data?: unknown;
}

/** Pull the reference out of a `data-attachment` UI part, or `null`. */
export function readAttachmentReference(part: AttachmentPartLike): {
  id: string;
  name: string;
  kind: AttachmentKind | null;
} | null {
  if (part?.type !== 'data-attachment') return null;

  const parsed = attachmentReferenceSchema.safeParse(part.data);
  if (!parsed.success) return null;

  return {
    id: parsed.data.id,
    name: parsed.data.original_name ?? 'attachment',
    kind: parsed.data.kind ?? null,
  };
}

/**
 * Resolve a reference against the session's live attachments.
 *
 * `ready` requires a matching metadata row whose status is `ready`. Anything
 * else — missing row, `processing`, `failed` — is `unavailable`.
 */
export function resolveAttachmentCard(input: {
  id: string;
  fallbackName: string;
  fallbackKind?: AttachmentKind | null;
  metadata: AttachmentMetadata | null | undefined;
}): ResolvedAttachmentCard {
  const { id, fallbackName, metadata } = input;
  const kind: AttachmentKind = metadata?.kind ?? input.fallbackKind ?? 'text';

  if (!metadata || metadata.status !== 'ready') {
    return {
      id,
      name: metadata?.original_name ?? fallbackName,
      kind,
      state: 'unavailable',
      sizeBytes: null,
      mediaType: null,
      width: null,
      height: null,
      truncated: false,
    };
  }

  return {
    id,
    name: metadata.original_name,
    kind: metadata.kind,
    state: 'ready',
    sizeBytes: metadata.size_bytes,
    mediaType: metadata.media_type,
    width: metadata.derived?.width ?? null,
    height: metadata.derived?.height ?? null,
    truncated: metadata.derived?.truncated === true,
  };
}

/** Index a session's attachments by id for O(1) card resolution. */
export function indexAttachments(
  attachments: AttachmentMetadata[] | undefined,
): Map<string, AttachmentMetadata> {
  const map = new Map<string, AttachmentMetadata>();
  for (const attachment of attachments ?? []) map.set(attachment.id, attachment);
  return map;
}

/** A sentence-case label for the type badge. */
export function attachmentTypeLabel(mediaType: string | null, kind: AttachmentKind): string {
  if (kind === 'image') return 'Image';
  if (!mediaType) return 'Text';

  const subtype = mediaType.split('/')[1] ?? '';
  const labels: Record<string, string> = {
    markdown: 'Markdown',
    plain: 'Text',
    json: 'JSON',
    csv: 'CSV',
    xml: 'XML',
  };

  return labels[subtype] ?? 'Text';
}
