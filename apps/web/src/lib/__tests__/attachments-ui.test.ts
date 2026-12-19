import fs from 'node:fs';
import path from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import type { AttachmentMetadata } from '@mothership/shared';
import { describe, expect, it } from 'vitest';
import { AttachmentCard } from '@/components/canvas/AttachmentCard';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

function meta(overrides: Partial<AttachmentMetadata> = {}): AttachmentMetadata {
  return {
    id: 'att_1',
    session_id: 'sess_1',
    original_name: 'notes.md',
    media_type: 'text/markdown',
    size_bytes: 2310,
    kind: 'text',
    status: 'ready',
    derived: { truncated: false, characters: 2310, originalCharacters: 2310 },
    created_at: '2026-12-19T10:00:00.000Z',
    updated_at: '2026-12-19T10:00:00.000Z',
    ...overrides,
  };
}

describe('P3.7 AttachmentCard rendering', () => {
  it('renders a ready text attachment with type label, size and download', () => {
    const html = renderToStaticMarkup(
      createElement(AttachmentCard, {
        id: 'att_1',
        fallbackName: 'notes.md',
        fallbackKind: 'text',
        metadata: meta(),
      }),
    );
    expect(html).toContain('data-attachment-card="att_1"');
    expect(html).toContain('data-state="ready"');
    expect(html).toContain('notes.md');
    expect(html).toContain('Markdown');
    expect(html).toContain('2.3 KB');
    expect(html).toContain('Download');
    expect(html).toContain('/api/v1/attachments/att_1/raw');
    expect(html).not.toContain('<img');
    expect(html).not.toContain('Attachment unavailable');
  });

  it('renders an image attachment with a preview image and dimensions metadata', () => {
    const html = renderToStaticMarkup(
      createElement(AttachmentCard, {
        id: 'att_2',
        fallbackName: 'shot.png',
        fallbackKind: 'image',
        metadata: meta({
          id: 'att_2',
          original_name: 'shot.png',
          media_type: 'image/png',
          kind: 'image',
          derived: { width: 800, height: 600, preview: 'preview.png' },
        }),
      }),
    );
    expect(html).toContain('data-state="ready"');
    expect(html).toContain('Image');
    expect(html).toContain('<img');
    expect(html).toContain('alt="Preview of shot.png"');
    expect(html).toContain('/api/v1/attachments/att_2/raw');
  });

  it('keeps a gone or failed attachment as "Attachment unavailable" without a download link', () => {
    for (const metadata of [null, meta({ status: 'failed' }), meta({ status: 'processing' })]) {
      const html = renderToStaticMarkup(
        createElement(AttachmentCard, {
          id: 'att_1',
          fallbackName: 'notes.md',
          fallbackKind: 'text',
          metadata,
        }),
      );
      expect(html).toContain('data-state="unavailable"');
      expect(html).toContain('Attachment unavailable');
      expect(html).not.toContain('Download');
    }
  });

  it('marks a truncated text attachment', () => {
    const html = renderToStaticMarkup(
      createElement(AttachmentCard, {
        id: 'att_1',
        fallbackName: 'big.log',
        fallbackKind: 'text',
        metadata: meta({
          original_name: 'big.log',
          media_type: 'text/plain',
          derived: { truncated: true, characters: 100000, originalCharacters: 150000 },
        }),
      }),
    );
    expect(html).toContain('Shortened for the model');
  });
});

describe('P3.7 AttachmentCard authenticated raw loading', () => {
  it('fetches the raw bytes with the bearer token and uses blob URLs for preview and download', () => {
    const blob = source('lib/attachment-blob.ts');
    expect(blob).toContain('api.attachments');
    expect(blob).toContain('.raw(id)');
    expect(blob).toContain('URL.createObjectURL(blob)');
    expect(blob).toContain('URL.revokeObjectURL(objectUrl)');
    expect(blob).toContain('cancelled = true');

    const card = source('components/canvas/AttachmentCard.tsx');
    expect(card).toContain('useAttachmentBlobUrl(id, ready)');
    // Same-origin fallback stays in place while loading / outside Tauri.
    expect(card).toContain('src={blobUrl ?? attachmentPreviewUrl(card.id)}');
    expect(card).toContain('href={blobUrl ?? attachmentPreviewUrl(card.id)}');
    expect(card).toContain('setImgFailed(true)');
  });
});

describe('P3.7 composer attachments: chips, drag and paste', () => {
  const composer = source('components/composer/FloatingComposer.tsx');
  const bar = source('components/composer/AttachmentBar.tsx');

  it('wires AttachmentBar and the file picker in the composer', () => {
    expect(composer).toContain(
      "import { AttachmentBar } from '@/components/composer/AttachmentBar'",
    );
    expect(composer).toContain('<AttachmentBar');
    expect(composer).toContain('drafts={drafts}');
    expect(composer).toContain('onRemove={(localId) => onRemoveAttachment?.(localId)}');
    expect(composer).toContain('onRetry={(localId) => onRetryAttachment?.(localId)}');
    expect(composer).toContain('accept={ATTACHMENT_ACCEPT}');
    expect(composer).toContain('aria-label="Attach files"');
    expect(composer).toContain('attachmentsBlockReason(drafts)');
    expect(composer).toContain('hasReadyAttachments(drafts)');
  });

  it('supports drag-and-drop and pasted screenshots', () => {
    expect(composer).toContain('onDrop={handleDrop}');
    expect(composer).toContain('onDragOver={handleDragOver}');
    expect(composer).toContain('onDragLeave={handleDragLeave}');
    expect(composer).toContain('Drop to attach');
    expect(composer).toContain('onPaste={handlePaste}');
    expect(composer).toContain('pastedImageName(file, index)');
    expect(composer).toContain('renamedFile(file, pastedImageName(file, index))');
    expect(composer).toContain('onAddFiles(');
  });

  it('renders chip states: uploading progress, processing, ready, error with Retry/Remove', () => {
    expect(bar).toContain("draft.status === 'uploading'");
    expect(bar).toContain("draft.status === 'processing'");
    expect(bar).toContain('Processing…');
    expect(bar).toContain('role="alert"');
    expect(bar).toContain('onRetry(draft.localId)');
    expect(bar).toContain('aria-label={`Remove ${name}`}');
    expect(bar).toContain('Attachment upload in progress');
    expect(bar).toContain('failed to upload');
    // Image chips use an authenticated blob thumbnail with the same-origin fallback.
    expect(bar).toContain('useAttachmentBlobUrl(id)');
    expect(bar).toContain('src={blobUrl ?? attachmentPreviewUrl(id)}');
  });

  it('uploads and deletes attachments through the desktop bearer transport inside Tauri', () => {
    const transport = source('lib/attachments.ts');
    expect(transport).toContain(
      'apiUrl(`/sessions/${encodeURIComponent(input.sessionId)}/attachments`)',
    );
    expect(transport).toContain('xhr.withCredentials = !desktop');
    expect(transport).toContain('authHeaders()');
    expect(transport).toContain("credentials: 'omit' as const");
  });
});

describe('P3.7 feed + session wiring', () => {
  it('uploads to the session, sends data-attachment parts and clears drafts on submit/switch', () => {
    const ws = source('components/canvas/AgentWorkspace.tsx');
    expect(ws).toContain('uploadAttachment({');
    expect(ws).toContain('validateDraftFile(file, existing)');
    expect(ws).toContain('readyAttachmentParts(draftsRef.current)');
    expect(ws).toContain('const parts = [...textPart, ...attachmentParts]');
    expect(ws).toContain('void sendMessage({ parts } as never)');
    expect(ws).toContain('setDrafts([])');
    expect(ws).toContain('clearDrafts();');
    expect(ws).toContain('void deleteAttachment(target.id)');
    expect(ws).toContain('attachmentsBlockReason(draftsRef.current)');
    expect(ws).toContain('setSessionAttachments((current) => [');
    expect(ws).toContain('attachments={sessionAttachments}');
  });

  it('resolves data-attachment parts in the feed against the session attachment list', () => {
    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain("import { AttachmentCard } from '@/components/canvas/AttachmentCard'");
    expect(feed).toContain("part.type === 'data-attachment'");
    expect(feed).toContain('readAttachmentReference(');
    expect(feed).toContain('attachmentIndex.get(reference.id)');
    expect(feed).toContain('metadata={attachmentIndex.get(reference.id)}');
    // api.sessions.get loads the session's attachments for the feed + Files panel.
    const api = source('lib/api.ts');
    expect(api).toContain('/sessions/${encoded}/attachments?');
    expect(api).toContain('raw: async (id: string): Promise<Blob>');
    expect(api).toContain('/attachments/${encodeURIComponent(id)}/raw');
  });
});
