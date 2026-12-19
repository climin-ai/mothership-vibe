import { z } from 'zod';

/**
 * F1 — attachment contract shared by the server and the SPA (PRD §2, `docs/API.md`
 * §3.5.1, `docs/DATABASE.md` §2.8).
 *
 * One source of truth for the limits, the enums, the filename rule and the public
 * DTO. No runtime side effects: importing this module never touches the
 * filesystem, network or environment.
 */

export const attachmentKindSchema = z.enum(['text', 'image']);
export type AttachmentKind = z.infer<typeof attachmentKindSchema>;

export const attachmentStatusSchema = z.enum(['processing', 'ready', 'failed']);
export type AttachmentStatus = z.infer<typeof attachmentStatusSchema>;

/**
 * The MVP limits (docs/API.md §3.5.1). Sizes are bytes; `MAX_IMAGE_DIMENSION`
 * is the longest side after downscaling.
 */
export const ATTACHMENT_LIMITS = {
  /** Per text / code file. */
  maxTextBytes: 2 * 1024 * 1024,
  /** Per image file. */
  maxImageBytes: 10 * 1024 * 1024,
  /** Files referenced by one message. */
  maxFilesPerMessage: 10,
  /** Combined upload size for one message. */
  maxMessageBytes: 25 * 1024 * 1024,
  /** Total stored bytes for one session. */
  maxSessionBytes: 100 * 1024 * 1024,
  /** Longest side of a processed image, in pixels. */
  maxImageDimension: 1568,
  /** Images sent to the model in a single turn. */
  maxImagesPerTurn: 3,
  /** Longest original filename kept for display. */
  maxNameLength: 120,
  /**
   * F3: the most text characters handed to the model from one attachment.
   * Longer files are truncated on a code-point boundary and the DTO records
   * `truncated: true` so nothing is silently shortened.
   */
  maxExtractedTextChars: 100_000,
  /**
   * F3: the decoded pixel ceiling for an image. A header claiming more pixels
   * than this is refused before any decode, which is the decompression-bomb
   * guard.
   */
  maxImagePixels: 24_000_000,
  /** F3: hard ceiling for one image normalization pass. */
  imageProcessingTimeoutMs: 15_000,
  /** F7: an unreferenced ready upload is swept after this window (24 hours). */
  abandonedRetentionMs: 24 * 60 * 60 * 1000,
} as const;

/** A conservative extension allowlist. Anything else is refused with an explanation. */
export const ATTACHMENT_TEXT_EXTENSIONS = [
  '.md',
  '.txt',
  '.log',
  '.ts',
  '.tsx',
  '.js',
  '.py',
  '.css',
  '.json',
  '.yaml',
  '.yml',
  '.xml',
  '.csv',
] as const;

export const ATTACHMENT_IMAGE_EXTENSIONS = ['.png', '.jpg', '.jpeg', '.webp'] as const;

/**
 * Processing metadata stored in `attachments.derived_json`. Every field is
 * optional so a row can record only what was actually derived for its kind.
 */
export const attachmentDerivedSchema = z
  .object({
    /** Text: content was cut to fit the context bound. */
    truncated: z.boolean().optional(),
    /** Text: characters kept after extraction. */
    characters: z.number().int().nonnegative().optional(),
    /** Text: original character count before truncation. */
    originalCharacters: z.number().int().nonnegative().optional(),
    /** Image: pixel dimensions after normalization. */
    width: z.number().int().positive().optional(),
    height: z.number().int().positive().optional(),
    /** Image: server-controlled preview filename inside the attachment directory. */
    preview: z.string().optional(),
  })
  .strict();

export type AttachmentDerived = z.infer<typeof attachmentDerivedSchema>;

/**
 * The public attachment DTO. It deliberately has **no `storage_key`** and no
 * filesystem path: `storage_key` is a server-side storage reference and an
 * absolute path must never leave the server.
 */
export const attachmentMetadataSchema = z
  .object({
    id: z.string().min(1),
    session_id: z.string().min(1),
    original_name: z.string().min(1),
    media_type: z.string().min(1),
    size_bytes: z.number().int().nonnegative(),
    kind: attachmentKindSchema,
    status: attachmentStatusSchema,
    derived: attachmentDerivedSchema.nullable(),
    created_at: z.string(),
    updated_at: z.string(),
  })
  .strict();

export type AttachmentMetadata = z.infer<typeof attachmentMetadataSchema>;

/** Drop NUL and every C0/DEL control character from a display name. */
function stripControlCharacters(value: string): string {
  let result = '';

  for (const character of value) {
    const code = character.codePointAt(0) ?? 0;
    if (code < 0x20 || code === 0x7f) continue;
    result += character;
  }

  return result;
}

/**
 * Sanitize a user-supplied filename for display and storage metadata.
 *
 * Never used to build a filesystem path — storage always uses server-controlled
 * names — but it must still be safe to render and to put in a
 * `Content-Disposition`. Path separators, `.` / `..`, NUL and control characters
 * are removed; the result is bounded and falls back to a safe name.
 */
export function sanitizeAttachmentName(input: unknown): string {
  const raw = typeof input === 'string' ? input : '';

  // Take only the final segment, whichever separator the client used.
  const segments = raw.split(/[/\\]+/).filter((segment) => segment.length > 0);
  let name = segments[segments.length - 1] ?? '';

  name = stripControlCharacters(name).trim();

  // A leading dot would hide the file; a bare `.` or `..` is traversal.
  while (name.startsWith('.')) name = name.slice(1);
  name = name.trim();

  if (name.length === 0) return 'attachment';

  if (name.length > ATTACHMENT_LIMITS.maxNameLength) {
    const dot = name.lastIndexOf('.');
    const extension = dot > 0 && name.length - dot <= 12 ? name.slice(dot) : '';
    const stem = extension ? name.slice(0, dot) : name;
    const keep = Math.max(1, ATTACHMENT_LIMITS.maxNameLength - extension.length);
    name = `${stem.slice(0, keep)}${extension}`;
  }

  return name;
}

/** Lower-cased extension including the dot, or an empty string. */
export function attachmentExtension(name: string): string {
  const dot = name.lastIndexOf('.');
  return dot > 0 ? name.slice(dot).toLowerCase() : '';
}

/** The kind implied by a sanitized filename, or `null` when unsupported. */
export function attachmentKindForName(name: string): AttachmentKind | null {
  const extension = attachmentExtension(name);

  if ((ATTACHMENT_TEXT_EXTENSIONS as readonly string[]).includes(extension)) return 'text';
  if ((ATTACHMENT_IMAGE_EXTENSIONS as readonly string[]).includes(extension)) return 'image';

  return null;
}
