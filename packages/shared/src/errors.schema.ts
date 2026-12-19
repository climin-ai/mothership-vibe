import { z } from 'zod';

/**
 * The single standardized error envelope used by every non-2xx response of the
 * Go API sidecar (docs/API.md §1.3).
 */
export const ERROR_CODES = [
  'VALIDATION_ERROR',
  'UNAUTHORIZED',
  'SANDBOX_VIOLATION',
  'POLICY_BLOCKED',
  'NOT_FOUND',
  'METHOD_NOT_ALLOWED',
  'CONFLICT',
  'PAYLOAD_TOO_LARGE',
  'UNSUPPORTED_MEDIA_TYPE',
  'UNPROCESSABLE',
  'RATE_LIMITED',
  'INTERNAL_ERROR',
  'SERVICE_UNAVAILABLE',
] as const;

export const errorCodeSchema = z.enum(ERROR_CODES);
export type ErrorCode = z.infer<typeof errorCodeSchema>;

/** Canonical HTTP status for each error code (docs/API.md §1.3). */
export const ERROR_STATUS: Record<ErrorCode, number> = {
  VALIDATION_ERROR: 400,
  UNAUTHORIZED: 401,
  SANDBOX_VIOLATION: 403,
  POLICY_BLOCKED: 403,
  NOT_FOUND: 404,
  METHOD_NOT_ALLOWED: 405,
  CONFLICT: 409,
  PAYLOAD_TOO_LARGE: 413,
  UNSUPPORTED_MEDIA_TYPE: 415,
  UNPROCESSABLE: 422,
  RATE_LIMITED: 429,
  INTERNAL_ERROR: 500,
  SERVICE_UNAVAILABLE: 503,
};

export const apiErrorBodySchema = z
  .object({
    error: z
      .object({
        code: errorCodeSchema,
        message: z.string(),
        details: z.record(z.string(), z.unknown()).optional(),
      })
      .strict(),
  })
  .strict();

export type ApiErrorBody = z.infer<typeof apiErrorBodySchema>;

/** Format a Zod issue path consistently across Zod v3/v4 (PropertyKey includes symbols). */
export function formatZodIssuePath(path: readonly PropertyKey[]): string {
  return path
    .map((segment) =>
      typeof segment === 'symbol' ? (segment.description ?? 'symbol') : String(segment),
    )
    .join('.');
}

/** Thrown anywhere in the server and converted to the envelope by the error handler. */
export class ApiError extends Error {
  readonly code: ErrorCode;
  readonly status: number;
  readonly details?: Record<string, unknown>;

  constructor(code: ErrorCode, message: string, details?: Record<string, unknown>) {
    super(message);
    this.name = 'ApiError';
    this.code = code;
    this.status = ERROR_STATUS[code];
    this.details = details;
  }

  toBody(): ApiErrorBody {
    return {
      error: {
        code: this.code,
        message: this.message,
        ...(this.details ? { details: this.details } : {}),
      },
    };
  }
}

// ---------------------------------------------------------------------------
// Cursor pagination (docs/API.md §2)
// ---------------------------------------------------------------------------

export const LIST_DEFAULT_LIMIT = 50;
export const LIST_MAX_LIMIT = 200;

/**
 * Shared list query contract: `?limit=&cursor=&sort=&q=`.
 * `sort` is a comma-separated list of fields; prefix `-` for descending.
 */
export const listQuerySchema = z.object({
  limit: z.coerce.number().int().min(1).max(LIST_MAX_LIMIT).default(LIST_DEFAULT_LIMIT),
  cursor: z.string().trim().min(1).optional(),
  sort: z.string().trim().optional(),
  q: z.string().trim().optional(),
});

export type ListQuery = z.infer<typeof listQuerySchema>;

/** Every list endpoint returns this envelope. */
export interface ListResponse<T> {
  items: T[];
  /** Opaque cursor for the next page, or null on the last page. */
  next_cursor: string | null;
  has_more: boolean;
}

export function listResponseSchema<T extends z.ZodTypeAny>(item: T) {
  return z.object({
    items: z.array(item),
    next_cursor: z.string().nullable(),
    has_more: z.boolean(),
  });
}
