import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  ATTACHMENT_ACCEPT,
  attachmentPreviewUrl,
  deleteAttachment,
  pastedImageName,
  renamedFile,
  uploadAttachment,
} from '../attachments';
import { loadBootstrap, resetBootstrapForTests } from '../bootstrap';

const g = globalThis as unknown as { window?: Record<string, unknown> };

async function useTauriBootstrap(): Promise<void> {
  g.window = {
    __TAURI_INTERNALS__: {
      invoke: vi.fn().mockResolvedValue({
        apiBaseUrl: 'http://127.0.0.1:47613',
        token: 'tok-123',
        dataDir: '/home/u/.local/share/mothership-vibe',
      }),
    },
  };
  await loadBootstrap();
}

/**
 * F5 — the XHR upload transport. A fake `XMLHttpRequest` drives the success,
 * progress, error-envelope and abort paths deterministically.
 */

class FakeXhr {
  static last: FakeXhr | null = null;
  static status = 201;
  static responseText = '';
  static autoRespond = true;

  method = '';
  url = '';
  withCredentials = false;
  headers: Record<string, string> = {};
  responseType = '';
  body: FormData | null = null;
  aborted = false;
  status = FakeXhr.status;
  responseText = FakeXhr.responseText;

  upload: {
    onprogress:
      ((event: { lengthComputable: boolean; loaded: number; total: number }) => void) | null;
  } = {
    onprogress: null,
  };
  onload: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onabort: (() => void) | null = null;

  constructor() {
    FakeXhr.last = this;
  }

  open(method: string, url: string): void {
    this.method = method;
    this.url = url;
  }

  setRequestHeader(name: string, value: string): void {
    this.headers[name] = value;
  }

  send(body: FormData): void {
    this.body = body;
    if (!FakeXhr.autoRespond) return;

    queueMicrotask(() => {
      this.upload.onprogress?.({ lengthComputable: true, loaded: 50, total: 100 });
      this.upload.onprogress?.({ lengthComputable: true, loaded: 100, total: 100 });
      this.onload?.();
    });
  }

  abort(): void {
    this.aborted = true;
    this.onabort?.();
  }
}

const originalXhr = globalThis.XMLHttpRequest;

afterEach(() => {
  globalThis.XMLHttpRequest = originalXhr;
  FakeXhr.autoRespond = true;
  FakeXhr.status = 201;
  FakeXhr.responseText = '';
  resetBootstrapForTests();
  delete g.window;
  vi.restoreAllMocks();
});

function installFakeXhr(): void {
  globalThis.XMLHttpRequest = FakeXhr as unknown as typeof XMLHttpRequest;
}

describe('F5 uploadAttachment', () => {
  it('uploads multipart with credentials, reports progress and resolves metadata', async () => {
    installFakeXhr();
    FakeXhr.status = 201;
    FakeXhr.responseText = JSON.stringify({ id: 'att-1', status: 'ready' });

    const progress: number[] = [];
    const file = new File([new Uint8Array(8)], 'notes.md');
    const handle = uploadAttachment({
      sessionId: 'sess-1',
      file,
      onProgress: (percent) => progress.push(percent),
    });

    const metadata = await handle.promise;

    expect(metadata.id).toBe('att-1');
    expect(FakeXhr.last?.method).toBe('POST');
    expect(FakeXhr.last?.url).toBe('/api/v1/sessions/sess-1/attachments');
    expect(FakeXhr.last?.withCredentials).toBe(true);
    expect(FakeXhr.last?.body?.get('file')).toBeInstanceOf(File);
    expect(progress[0]).toBe(0);
    expect(progress).toContain(50);
    expect(progress.at(-1)).toBe(100);
  });

  it('parses the standard error envelope on a non-2xx response', async () => {
    installFakeXhr();
    FakeXhr.status = 400;
    FakeXhr.responseText = JSON.stringify({
      error: { code: 'VALIDATION_ERROR', message: 'Unsupported file type .zip' },
    });

    await expect(
      uploadAttachment({ sessionId: 's', file: new File(['x'], 'x.zip') }).promise,
    ).rejects.toMatchObject({
      status: 400,
      code: 'VALIDATION_ERROR',
      message: 'Unsupported file type .zip',
    });
  });

  it('reports a network failure as status 0', async () => {
    installFakeXhr();
    FakeXhr.autoRespond = false;

    const handle = uploadAttachment({ sessionId: 's', file: new File(['x'], 'x.txt') });
    FakeXhr.last?.onerror?.();

    await expect(handle.promise).rejects.toMatchObject({ status: 0 });
  });

  it('aborts an in-flight upload when the signal fires', async () => {
    installFakeXhr();
    FakeXhr.autoRespond = false;

    const controller = new AbortController();
    const handle = uploadAttachment({
      sessionId: 's',
      file: new File(['x'], 'x.txt'),
      signal: controller.signal,
    });

    controller.abort();

    expect(FakeXhr.last?.aborted).toBe(true);
    await expect(handle.promise).rejects.toMatchObject({ status: 0 });
  });

  it('P3.7 uploads to the loopback sidecar with the bearer token inside Tauri', async () => {
    await useTauriBootstrap();
    installFakeXhr();
    FakeXhr.status = 201;
    FakeXhr.responseText = JSON.stringify({ id: 'att-2', status: 'ready' });

    await uploadAttachment({ sessionId: 'sess 1', file: new File(['x'], 'notes.md') }).promise;

    expect(FakeXhr.last?.url).toBe('http://127.0.0.1:47613/api/v1/sessions/sess%201/attachments');
    expect(FakeXhr.last?.withCredentials).toBe(false);
    expect(FakeXhr.last?.headers).toEqual({ Authorization: 'Bearer tok-123' });
  });
});

describe('F5 attachment helpers', () => {
  it('builds a same-origin preview URL', () => {
    expect(attachmentPreviewUrl('att-9')).toBe('/api/v1/attachments/att-9/raw');
  });

  it('accepts exactly the shared extensions', () => {
    expect(ATTACHMENT_ACCEPT).toContain('.md');
    expect(ATTACHMENT_ACCEPT).toContain('.png');
    expect(ATTACHMENT_ACCEPT).not.toContain('.svg');
  });

  it('names a pasted screenshot when the clipboard gives no useful name', () => {
    const png = new File([new Uint8Array(2)], 'image.png', { type: 'image/png' });
    expect(pastedImageName(png, 0)).toBe('pasted-screenshot.png');
    expect(pastedImageName(new File([new Uint8Array(2)], 'blob', { type: 'image/jpeg' }), 1)).toBe(
      'pasted-screenshot-2.jpg',
    );
    expect(
      pastedImageName(new File([new Uint8Array(2)], 'real.png', { type: 'image/png' }), 0),
    ).toBe('real.png');
  });

  it('renames a pasted file cleanly', () => {
    const renamed = renamedFile(
      new File([new Uint8Array(2)], 'image.png', { type: 'image/png' }),
      'pasted-screenshot.png',
    );
    expect(renamed.name).toBe('pasted-screenshot.png');
    expect(renamed.type).toBe('image/png');
  });

  it('deletes best-effort without throwing on a failed request', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockRejectedValue(new Error('offline'));
    await expect(deleteAttachment('att-1')).resolves.toBeUndefined();
    expect(fetchSpy).toHaveBeenCalledWith('/api/v1/attachments/att-1', {
      method: 'DELETE',
      credentials: 'include',
    });
  });

  it('P3.7 deletes against the loopback sidecar with the bearer token inside Tauri', async () => {
    await useTauriBootstrap();
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(new Response(null, { status: 204 }));
    await expect(deleteAttachment('att 1')).resolves.toBeUndefined();
    expect(fetchSpy).toHaveBeenCalledWith('http://127.0.0.1:47613/api/v1/attachments/att%201', {
      method: 'DELETE',
      headers: { Authorization: 'Bearer tok-123' },
      credentials: 'omit',
    });
  });
});
