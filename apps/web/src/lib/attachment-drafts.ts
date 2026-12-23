import {
  ATTACHMENT_IMAGE_EXTENSIONS,
  ATTACHMENT_LIMITS,
  attachmentExtension,
  attachmentKindForName,
  sanitizeAttachmentName,
  type AttachmentKind,
  type AttachmentMetadata,
} from '@mothership/shared';

/**
 * F5 — the composer's draft-attachment model.
 *
 * Pure logic with no DOM, so every rule (validation, send blocking, the parts
 * handed to `sendMessage`) is unit-testable. The React layer only renders this
 * state and calls these functions.
 */

export type DraftStatus = 'uploading' | 'processing' | 'ready' | 'error';

export interface DraftAttachment {
  /** Client-side id for this draft (never the server attachment id). */
  localId: string;
  file: File;
  name: string;
  size: number;
  kind: AttachmentKind | null;
  status: DraftStatus;
  /** 0–100 while uploading. */
  progress: number;
  /** Server id once uploaded. */
  id?: string;
  mediaType?: string;
  /** Ready metadata from the server, including `derived` (width/height/preview). */
  metadata?: AttachmentMetadata;
  error?: string;
  /** A pending upload can be aborted (session switch, remove). */
  abort?: () => void;
  /** VB-10: the image was attached via "Match this design" (before/after preview). */
  purpose?: 'design';
}

export interface DraftFileLike {
  name: string;
  size: number;
}

export interface DraftValidation {
  kind: AttachmentKind | null;
  name: string;
  error: string | null;
}

const kindLabels: Record<AttachmentKind, string> = { text: 'text', image: 'image' };

/**
 * Validate one file against the shared limits and the drafts already queued.
 *
 * Returns the sanitized display name and the first reason the file cannot be
 * accepted, or `null` when it is fine.
 */
export function validateDraftFile(
  file: DraftFileLike,
  existing: DraftAttachment[],
): DraftValidation {
  const name = sanitizeAttachmentName(file.name);
  const extension = attachmentExtension(name);
  const kind = attachmentKindForName(name);

  if (!kind) {
    return {
      kind: null,
      name,
      error: extension
        ? `Unsupported file type ${extension}`
        : 'Choose a file with a supported extension',
    };
  }

  if (file.size === 0) {
    return { kind, name, error: 'This file is empty' };
  }

  if (kind === 'text' && file.size > ATTACHMENT_LIMITS.maxTextBytes) {
    return { kind, name, error: 'Text files must be 2 MB or smaller' };
  }

  if (kind === 'image' && file.size > ATTACHMENT_LIMITS.maxImageBytes) {
    return { kind, name, error: 'Images must be 10 MB or smaller' };
  }

  if (existing.length + 1 > ATTACHMENT_LIMITS.maxFilesPerMessage) {
    return {
      kind,
      name,
      error: `You can attach up to ${ATTACHMENT_LIMITS.maxFilesPerMessage} files to one message`,
    };
  }

  const images =
    existing.filter((draft) => draft.kind === 'image').length + (kind === 'image' ? 1 : 0);
  if (images > ATTACHMENT_LIMITS.maxImagesPerTurn) {
    return {
      kind,
      name,
      error: `You can send up to ${ATTACHMENT_LIMITS.maxImagesPerTurn} images in one message`,
    };
  }

  const total = existing.reduce((sum, draft) => sum + draft.size, 0) + file.size;
  if (total > ATTACHMENT_LIMITS.maxMessageBytes) {
    return { kind, name, error: 'Attachments must total 25 MB or less' };
  }

  return { kind, name, error: null };
}

/** The drafts that are still uploading or being processed by the server. */
export function pendingDrafts(drafts: DraftAttachment[]): DraftAttachment[] {
  return drafts.filter((draft) => draft.status === 'uploading' || draft.status === 'processing');
}

/**
 * Why Send must be blocked for the current drafts, or `null` when it may send.
 *
 * An uploading or processing attachment is a hard block: sending a `processing`
 * id would be rejected by the server, and sending before the bytes land would
 * silently drop the attachment. Failed chips do not block — they are excluded
 * from the parts and the operator can retry or remove them.
 */
export function attachmentsBlockReason(drafts: DraftAttachment[]): string | null {
  const pending = pendingDrafts(drafts);

  if (pending.length === 0) return null;

  if (pending.some((draft) => draft.status === 'uploading')) {
    return 'An attachment is still uploading. Wait for it to finish before sending.';
  }

  return 'An attachment is still processing. Wait for it to finish before sending.';
}

/**
 * F5-R1: whether at least one draft can actually be sent.
 *
 * An error-only list (unsupported file, failed upload) is not sendable: the
 * composer must not enable Send on it, because `readyAttachmentParts` would
 * produce nothing and the click would silently do nothing.
 */
export function hasReadyAttachments(drafts: DraftAttachment[]): boolean {
  return readyAttachmentParts(drafts).length > 0;
}

/** The `data-attachment` parts for the drafts that are ready to send. */
export function readyAttachmentParts(drafts: DraftAttachment[]): Array<{
  type: 'data-attachment';
  data: { id: string; kind: AttachmentKind; media_type: string; original_name: string };
}> {
  return drafts
    .filter((draft) => draft.status === 'ready' && typeof draft.id === 'string')
    .map((draft) => ({
      type: 'data-attachment' as const,
      data: {
        id: draft.id as string,
        kind: (draft.kind ?? 'text') as AttachmentKind,
        media_type: draft.mediaType ?? draft.metadata?.media_type ?? 'text/plain',
        original_name: draft.metadata?.original_name ?? draft.name,
      },
    }));
}

/** `1234` → `1.2 KB`. */
export function formatAttachmentSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

/** A readable sentence for a failed upload, without leaking server paths. */
export function uploadErrorMessage(error: unknown): string {
  if (error && typeof error === 'object' && 'message' in error) {
    const message = String((error as { message?: unknown }).message ?? '').trim();
    if (message.length > 0) return message;
  }

  return 'The upload failed';
}

export function kindLabel(kind: AttachmentKind | null): string {
  return kind ? kindLabels[kind] : 'file';
}

// ---------------------------------------------------------------------------
// VB-10 — Screenshot-to-UI ("Match this design")
// ---------------------------------------------------------------------------

/** File picker filter for the design screenshot (images only). */
export const MATCH_DESIGN_ACCEPT = ATTACHMENT_IMAGE_EXTENSIONS.join(',');

/** Prompt template set when the user picks a design screenshot. */
export const MATCH_DESIGN_PROMPT = [
  'Match this design. Rebuild the UI to match the attached screenshot as closely as possible — layout, spacing, typography, colours, borders and interactive states.',
  "Reuse the project's existing components and design tokens, and keep the current behaviour working.",
  'If a design or UI skill is available (for example a built-in FR-3 skill), use it.',
  'Run the preview before and after so I can compare.',
].join(' ');

/** Keep what the user typed, then append the Match this design template once. */
export function buildMatchDesignPrompt(existing: string): string {
  const trimmed = existing.trim();
  if (!trimmed) return MATCH_DESIGN_PROMPT;
  if (trimmed.includes(MATCH_DESIGN_PROMPT)) return trimmed;
  return `${trimmed}\n\n${MATCH_DESIGN_PROMPT}`;
}

/** Validate a Match this design screenshot (image kind + the normal limits). */
export function validateMatchDesignFile(
  file: DraftFileLike,
  existing: DraftAttachment[],
): DraftValidation {
  const validation = validateDraftFile(file, existing);
  if (validation.error) return validation;
  if (validation.kind !== 'image') {
    return {
      ...validation,
      error: 'Choose a PNG, JPG or WebP screenshot for Match this design',
    };
  }
  return validation;
}

/** True when a sendable image draft is attached. */
export function hasImageAttachment(drafts: DraftAttachment[]): boolean {
  return drafts.some((draft) => draft.kind === 'image' && draft.status !== 'error');
}

/** Clear vision-gate sentence shown when an image is attached to a text-only model. */
export function visionGateMessage(modelLabel: string): string {
  const label = modelLabel.trim() || 'This model';
  return `${label} cannot read images. Remove the image or switch to a vision model to send a screenshot.`;
}

export interface VisionModelCandidate {
  id: string;
  label: string;
  supports_vision?: boolean;
}

/** Pick another model in the list that advertises vision support. */
export function findVisionModel<T extends VisionModelCandidate>(
  models: T[],
  currentModelId: string | null,
): T | null {
  return (
    models.find((model) => model.supports_vision === true && model.id !== currentModelId) ?? null
  );
}
