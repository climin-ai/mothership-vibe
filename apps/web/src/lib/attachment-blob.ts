import { useEffect, useState } from 'react';
import { api } from './api';

/**
 * P3.7 — authenticated attachment bytes as a blob URL.
 *
 * Inside the Tauri shell the raw endpoint requires the per-launch bearer token,
 * so an `<img src="/api/v1/attachments/{id}/raw">` or a plain download link
 * cannot authenticate. Fetch the bytes through `api.attachments.raw` and hand
 * the UI an object URL; callers keep the same-origin preview URL as a fallback
 * while loading and outside Tauri.
 */
export interface AttachmentBlobState {
  blobUrl: string | null;
  failed: boolean;
}

export function useAttachmentBlobUrl(id: string, enabled = true): AttachmentBlobState {
  const [blobUrl, setBlobUrl] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    if (!enabled) {
      setBlobUrl(null);
      setFailed(false);
      return;
    }

    let cancelled = false;
    let objectUrl: string | null = null;
    setFailed(false);

    void api.attachments
      .raw(id)
      .then((blob) => {
        if (cancelled || typeof URL === 'undefined' || typeof URL.createObjectURL !== 'function') {
          return;
        }
        objectUrl = URL.createObjectURL(blob);
        setBlobUrl(objectUrl);
      })
      .catch(() => {
        if (!cancelled) setFailed(true);
      });

    return () => {
      cancelled = true;
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  }, [id, enabled]);

  return { blobUrl, failed };
}
