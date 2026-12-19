import {
  ATTACHMENT_IMAGE_EXTENSIONS,
  ATTACHMENT_TEXT_EXTENSIONS,
  type AttachmentMetadata,
} from '@mothership/shared';
import { ApiClientError, apiUrl, authHeaders } from './api';
import { getBootstrap } from './bootstrap';

/**
 * F5 — attachment transport for the composer.
 *
 * Uploads use `XMLHttpRequest` rather than `fetch` because only XHR exposes
 * upload progress events, and the composer shows a determinate bar. Everything
 * else (credentials, error envelope) mirrors `api.ts`.
 */

/** The `accept` attribute for the file picker, from the shared allowlist. */
export const ATTACHMENT_ACCEPT = [
  ...ATTACHMENT_TEXT_EXTENSIONS,
  ...ATTACHMENT_IMAGE_EXTENSIONS,
].join(',');

const BASE_PATH = '/api/v1';

/** True inside the Tauri shell, where requests target the loopback sidecar with a bearer token. */
function desktopTransport(): boolean {
  return Boolean(getBootstrap()?.apiBaseUrl);
}

export interface UploadAttachmentInput {
  sessionId: string;
  file: File;
  /** 0–100, called as the request body is sent. */
  onProgress?: (percent: number) => void;
  signal?: AbortSignal;
}

export interface UploadHandle {
  promise: Promise<AttachmentMetadata>;
  abort: () => void;
}

interface ErrorEnvelope {
  error?: { code?: string; message?: string; details?: Record<string, unknown> };
}

function parseErrorEnvelope(raw: string, status: number): ApiClientError {
  let body: ErrorEnvelope | null = null;

  try {
    body = JSON.parse(raw) as ErrorEnvelope;
  } catch {
    body = null;
  }

  return new ApiClientError(
    status,
    body?.error ? ({ error: body.error } as never) : null,
    `Upload failed with status ${status}`,
  );
}

/** Upload one file to a session, with progress and cancellation. */
export function uploadAttachment(input: UploadAttachmentInput): UploadHandle {
  const xhr = new XMLHttpRequest();

  const promise = new Promise<AttachmentMetadata>((resolve, reject) => {
    // Desktop bootstrap (P3.7): inside Tauri the API lives on the loopback
    // sidecar and requires the per-launch bearer token; outside it the request
    // is same-origin through the Vite proxy with the session cookie.
    xhr.open('POST', apiUrl(`/sessions/${encodeURIComponent(input.sessionId)}/attachments`));
    const desktop = desktopTransport();
    xhr.withCredentials = !desktop;
    if (desktop) {
      for (const [header, value] of Object.entries(authHeaders())) {
        xhr.setRequestHeader(header, value);
      }
    }
    xhr.responseType = 'text';

    xhr.upload.onprogress = (event) => {
      if (!event.lengthComputable || event.total === 0) return;
      input.onProgress?.(Math.min(100, Math.round((event.loaded / event.total) * 100)));
    };

    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve(JSON.parse(xhr.responseText) as AttachmentMetadata);
        } catch {
          reject(new ApiClientError(xhr.status, null, 'Could not read the upload response.'));
        }
        return;
      }

      reject(parseErrorEnvelope(xhr.responseText, xhr.status));
    };

    xhr.onerror = () => reject(new ApiClientError(0, null, 'Could not reach the server.'));
    xhr.onabort = () => reject(new ApiClientError(0, null, 'Upload canceled.'));

    input.signal?.addEventListener('abort', () => xhr.abort(), { once: true });

    const form = new FormData();
    form.set('file', input.file);

    input.onProgress?.(0);
    xhr.send(form);
  });

  return { promise, abort: () => xhr.abort() };
}

/** Best-effort delete of an uploaded attachment that was removed before sending. */
export async function deleteAttachment(id: string): Promise<void> {
  const desktop = desktopTransport();
  const response = await fetch(apiUrl(`/attachments/${encodeURIComponent(id)}`), {
    method: 'DELETE',
    ...(desktop
      ? { headers: authHeaders(), credentials: 'omit' as const }
      : { credentials: 'include' as const }),
  }).catch(() => null);

  // Cleanup is best effort: a failed delete must not disturb the composer.
  void response;
}

/** The authorised raw/preview URL for an attachment (same origin, no host). */
export function attachmentPreviewUrl(id: string): string {
  return `${BASE_PATH}/attachments/${encodeURIComponent(id)}/raw`;
}

/** A stable, human-friendly name for a pasted screenshot. */
export function pastedImageName(file: File, index: number): string {
  const existing = file.name?.trim();
  if (existing && existing !== 'image.png' && existing !== 'blob') return existing;

  const type = file.type === 'image/jpeg' ? 'jpg' : file.type === 'image/webp' ? 'webp' : 'png';
  return `pasted-screenshot${index > 0 ? `-${index + 1}` : ''}.${type}`;
}

/** Build a `File` with a chosen name, so a pasted blob gets a real filename. */
export function renamedFile(file: File, name: string): File {
  if (file.name === name) return file;
  return new File([file], name, { type: file.type });
}
