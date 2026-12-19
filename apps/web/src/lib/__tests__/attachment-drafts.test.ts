import { describe, expect, it } from 'vitest';
import {
  attachmentsBlockReason,
  formatAttachmentSize,
  hasReadyAttachments,
  readyAttachmentParts,
  validateDraftFile,
  type DraftAttachment,
} from '../attachment-drafts';
import { ATTACHMENT_LIMITS } from '@mothership/shared';

/**
 * F5 — draft-attachment rules. Pure logic, so every validation, blocking and
 * submission rule is testable without a DOM.
 */

function draft(overrides: Partial<DraftAttachment> = {}): DraftAttachment {
  return {
    localId: `d-${Math.random()}`,
    file: new File([new Uint8Array(4)], 'a.txt'),
    name: 'a.txt',
    size: 4,
    kind: 'text',
    status: 'ready',
    progress: 100,
    id: 'att-1',
    mediaType: 'text/plain',
    ...overrides,
  };
}

describe('F5 validateDraftFile', () => {
  it('accepts a valid text file and an image', () => {
    expect(validateDraftFile({ name: 'PLAN.md', size: 100 }, []).error).toBeNull();
    expect(validateDraftFile({ name: 'shot.png', size: 100 }, []).error).toBeNull();
  });

  it('rejects an unsupported extension', () => {
    const result = validateDraftFile({ name: 'archive.zip', size: 10 }, []);
    expect(result.error).toMatch(/Unsupported file type/);
    expect(result.kind).toBeNull();
  });

  it('rejects an empty file', () => {
    expect(validateDraftFile({ name: 'empty.txt', size: 0 }, []).error).toMatch(/empty/);
  });

  it('enforces the per-kind size limits', () => {
    expect(
      validateDraftFile({ name: 'big.txt', size: ATTACHMENT_LIMITS.maxTextBytes + 1 }, []).error,
    ).toMatch(/2 MB/);
    expect(
      validateDraftFile({ name: 'big.png', size: ATTACHMENT_LIMITS.maxImageBytes + 1 }, []).error,
    ).toMatch(/10 MB/);
  });

  it('enforces the per-message count, image count and combined size', () => {
    const ten = Array.from({ length: 10 }, () => draft());
    expect(validateDraftFile({ name: 'x.txt', size: 10 }, ten).error).toMatch(/up to 10 files/);

    const threeImages = Array.from({ length: 3 }, () => draft({ kind: 'image', name: 'i.png' }));
    expect(validateDraftFile({ name: 'four.png', size: 10 }, threeImages).error).toMatch(
      /up to 3 images/,
    );

    const big = draft({ size: ATTACHMENT_LIMITS.maxMessageBytes - 5 });
    expect(validateDraftFile({ name: 'extra.txt', size: 100 }, [big]).error).toMatch(/25 MB/);
  });

  it('sanitizes a hostile name', () => {
    const result = validateDraftFile({ name: '../../etc/passwd.txt', size: 10 }, []);
    expect(result.name).toBe('passwd.txt');
  });
});

describe('F5 send blocking', () => {
  it('allows sending when every draft is ready or failed', () => {
    expect(attachmentsBlockReason([draft(), draft({ status: 'error' })])).toBeNull();
  });

  it('blocks while an upload is in flight or the server is processing', () => {
    expect(attachmentsBlockReason([draft({ status: 'uploading', progress: 40 })])).toMatch(
      /still uploading/,
    );
    expect(attachmentsBlockReason([draft({ status: 'processing' })])).toMatch(/still processing/);
  });

  it('never includes uploading, processing or failed drafts in the parts', () => {
    const parts = readyAttachmentParts([
      draft({ status: 'ready', id: 'att-ready' }),
      draft({ status: 'uploading', id: undefined }),
      draft({ status: 'processing', id: 'att-processing' }),
      draft({ status: 'error', id: 'att-failed' }),
    ]);

    expect(parts).toHaveLength(1);
    expect(parts[0]).toEqual({
      type: 'data-attachment',
      data: {
        id: 'att-ready',
        kind: 'text',
        media_type: 'text/plain',
        original_name: 'a.txt',
      },
    });
  });

  it('builds a part with the server metadata name', () => {
    const parts = readyAttachmentParts([
      draft({
        status: 'ready',
        id: 'att-9',
        kind: 'image',
        mediaType: 'image/png',
        metadata: {
          id: 'att-9',
          session_id: 's',
          original_name: 'shot.png',
          media_type: 'image/png',
          size_bytes: 4,
          kind: 'image',
          status: 'ready',
          derived: null,
          created_at: '',
          updated_at: '',
        },
      }),
    ]);

    expect(parts[0]?.data).toMatchObject({ id: 'att-9', kind: 'image', media_type: 'image/png' });
  });

  it('formats sizes for the chip', () => {
    expect(formatAttachmentSize(512)).toBe('512 B');
    expect(formatAttachmentSize(1536)).toBe('1.5 KB');
    expect(formatAttachmentSize(2 * 1024 * 1024)).toBe('2.0 MB');
  });
});

/**
 * F5-R1: an error-only draft list is not sendable. `canSendAttachments` used
 * `drafts.length > 0`, so a single failed chip with an empty textarea enabled
 * Send even though clicking it did nothing.
 */
describe('F5-R1 hasReadyAttachments', () => {
  it('is false for an error-only list', () => {
    expect(hasReadyAttachments([draft({ status: 'error', id: undefined })])).toBe(false);
  });

  it('is false while a draft is uploading or processing', () => {
    expect(hasReadyAttachments([draft({ status: 'uploading', id: undefined })])).toBe(false);
    expect(hasReadyAttachments([draft({ status: 'processing' })])).toBe(false);
  });

  it('is false for an empty list', () => {
    expect(hasReadyAttachments([])).toBe(false);
  });

  it('is true when at least one ready draft is present', () => {
    expect(
      hasReadyAttachments([
        draft({ status: 'error', id: undefined }),
        draft({ status: 'ready', id: 'att-ready' }),
      ]),
    ).toBe(true);
    expect(hasReadyAttachments([draft({ status: 'ready', id: 'att-ready' })])).toBe(true);
  });
});
