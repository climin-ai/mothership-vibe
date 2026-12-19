import { describe, expect, it } from 'vitest';
import type { AttachmentMetadata } from '@mothership/shared';
import {
  attachmentTypeLabel,
  indexAttachments,
  readAttachmentReference,
  resolveAttachmentCard,
} from '../attachment-cards';

/**
 * F6 — resolving a persisted `data-attachment` part into the card state.
 * A missing, failed or still-processing attachment must render as
 * "Attachment unavailable" while the card stays in the feed.
 */

function meta(overrides: Partial<AttachmentMetadata> = {}): AttachmentMetadata {
  return {
    id: 'att-1',
    session_id: 'sess-1',
    original_name: 'PLAN.md',
    media_type: 'text/markdown',
    size_bytes: 1234,
    kind: 'text',
    status: 'ready',
    derived: { truncated: false, characters: 10, originalCharacters: 10 },
    created_at: '',
    updated_at: '',
    ...overrides,
  };
}

describe('F6 readAttachmentReference', () => {
  it('reads a valid data-attachment part', () => {
    const ref = readAttachmentReference({
      type: 'data-attachment',
      data: { id: 'att-1', kind: 'image', original_name: 'shot.png' },
    });
    expect(ref).toEqual({ id: 'att-1', name: 'shot.png', kind: 'image' });
  });

  it('rejects non-attachment parts and URL-shaped ids', () => {
    expect(readAttachmentReference({ type: 'text' })).toBeNull();
    expect(
      readAttachmentReference({ type: 'data-attachment', data: { id: 'https://evil.test/x' } }),
    ).toBeNull();
  });
});

describe('F6 resolveAttachmentCard', () => {
  it('resolves a ready text attachment', () => {
    const card = resolveAttachmentCard({
      id: 'att-1',
      fallbackName: 'PLAN.md',
      metadata: meta(),
    });

    expect(card).toMatchObject({
      state: 'ready',
      name: 'PLAN.md',
      kind: 'text',
      sizeBytes: 1234,
      mediaType: 'text/markdown',
      truncated: false,
    });
  });

  it('reports truncation for the model', () => {
    const card = resolveAttachmentCard({
      id: 'att-1',
      fallbackName: 'big.txt',
      metadata: meta({ derived: { truncated: true, characters: 100, originalCharacters: 900 } }),
    });
    expect(card.truncated).toBe(true);
  });

  it('is unavailable when metadata is missing (404 / deleted)', () => {
    const card = resolveAttachmentCard({
      id: 'att-gone',
      fallbackName: 'gone.txt',
      metadata: null,
    });
    expect(card.state).toBe('unavailable');
    expect(card.name).toBe('gone.txt');
    expect(card.sizeBytes).toBeNull();
  });

  it('is unavailable for failed or processing attachments', () => {
    for (const status of ['failed', 'processing'] as const) {
      const card = resolveAttachmentCard({
        id: 'att-1',
        fallbackName: 'x.txt',
        metadata: meta({ status }),
      });
      expect(card.state, status).toBe('unavailable');
    }
  });

  it('indexes attachments by id', () => {
    const index = indexAttachments([meta({ id: 'a' }), meta({ id: 'b' })]);
    expect(index.get('b')?.id).toBe('b');
    expect(indexAttachments(undefined).size).toBe(0);
  });

  it('labels the type badge in sentence case', () => {
    expect(attachmentTypeLabel('text/markdown', 'text')).toBe('Markdown');
    expect(attachmentTypeLabel('image/png', 'image')).toBe('Image');
    expect(attachmentTypeLabel('application/json', 'text')).toBe('JSON');
    expect(attachmentTypeLabel(null, 'text')).toBe('Text');
  });
});
