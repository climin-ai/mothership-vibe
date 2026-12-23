import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import {
  MATCH_DESIGN_ACCEPT,
  MATCH_DESIGN_PROMPT,
  buildMatchDesignPrompt,
  findVisionModel,
  hasImageAttachment,
  validateMatchDesignFile,
  visionGateMessage,
  type DraftAttachment,
} from '../attachment-drafts';

const webRoot = path.resolve(import.meta.dirname, '../..');
const repoRoot = path.resolve(webRoot, '../../..');
const source = (relative: string) => fs.readFileSync(path.join(webRoot, relative), 'utf8');
const repoSource = (relative: string) => fs.readFileSync(path.join(repoRoot, relative), 'utf8');

function draft(overrides: Partial<DraftAttachment> = {}): DraftAttachment {
  return {
    localId: 'draft-1',
    file: new File(['x'], 'shot.png', { type: 'image/png' }),
    name: 'shot.png',
    size: 1,
    kind: 'image',
    status: 'ready',
    progress: 100,
    ...overrides,
  };
}

describe('VB-10 Match this design helpers', () => {
  it('sets a plain prompt template and preserves existing text', () => {
    expect(MATCH_DESIGN_PROMPT).toContain('Match this design.');
    expect(MATCH_DESIGN_PROMPT).toContain('attached screenshot');
    expect(MATCH_DESIGN_PROMPT).toContain('layout, spacing, typography, colours');
    expect(MATCH_DESIGN_PROMPT).toContain("existing components and design tokens");
    expect(MATCH_DESIGN_PROMPT).toContain('FR-3 skill');
    expect(MATCH_DESIGN_PROMPT).toContain('Run the preview before and after');
    expect(MATCH_DESIGN_PROMPT).toContain('keep the current behaviour working');

    expect(buildMatchDesignPrompt('')).toBe(MATCH_DESIGN_PROMPT);
    expect(buildMatchDesignPrompt('   ')).toBe(MATCH_DESIGN_PROMPT);
    const withText = buildMatchDesignPrompt('Make the header shorter.');
    expect(withText).toContain('Make the header shorter.');
    expect(withText).toContain(MATCH_DESIGN_PROMPT);
    // Applying the template twice does not duplicate it.
    expect(buildMatchDesignPrompt(withText)).toBe(withText);
  });

  it('accepts image screenshots only and respects the shared limits', () => {
    expect(MATCH_DESIGN_ACCEPT).toContain('.png');
    expect(MATCH_DESIGN_ACCEPT).toContain('.jpg');
    expect(MATCH_DESIGN_ACCEPT).toContain('.webp');
    expect(MATCH_DESIGN_ACCEPT).not.toContain('.md');

    expect(validateMatchDesignFile({ name: 'design.png', size: 1200 }, []).error).toBeNull();
    expect(validateMatchDesignFile({ name: 'design.jpg', size: 1200 }, []).kind).toBe('image');
    const text = validateMatchDesignFile({ name: 'notes.md', size: 1200 }, []);
    expect(text.kind).toBe('text');
    expect(text.error).toContain('PNG, JPG or WebP screenshot');
    expect(validateMatchDesignFile({ name: 'big.png', size: 11 * 1024 * 1024 }, []).error).toBe(
      'Images must be 10 MB or smaller',
    );
    expect(
      validateMatchDesignFile({ name: 'ok.png', size: 100 }, Array(4).fill(draft())).error,
    ).toMatch(/up to 3 images/);
  });

  it('detects image drafts and builds the vision-gate message', () => {
    expect(hasImageAttachment([draft()])).toBe(true);
    expect(hasImageAttachment([draft({ kind: 'text' })])).toBe(false);
    expect(hasImageAttachment([draft({ status: 'error' })])).toBe(false);
    const message = visionGateMessage('Text Only');
    expect(message).toContain('Text Only cannot read images.');
    expect(message).toContain('Remove the image or switch to a vision model');
    expect(visionGateMessage('')).toContain('This model cannot read images.');
  });

  it('finds another vision-capable model for one-click switching', () => {
    const models = [
      { id: 'text-1', label: 'Text One', supports_vision: false },
      { id: 'vision-1', label: 'Vision One', supports_vision: true },
      { id: 'vision-2', label: 'Vision Two', supports_vision: true },
    ];
    expect(findVisionModel(models, 'text-1')?.id).toBe('vision-1');
    expect(findVisionModel(models, 'vision-1')?.id).toBe('vision-2');
    expect(findVisionModel([models[0]!], 'text-1')).toBeNull();
    expect(findVisionModel([], null)).toBeNull();
  });
});

describe('VB-10 screenshot-to-UI wiring', () => {
  it('adds Match this design to the composer', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    for (const snippet of [
      'data-match-design',
      'MATCH_DESIGN_ACCEPT',
      'pickDesignFile',
      "onAddFiles([file], { purpose: 'design' })",
      'buildMatchDesignPrompt(value)',
      'Match this design',
      'Choose a design screenshot',
    ]) {
      expect(composer).toContain(snippet);
    }
    const drafts = source('lib/attachment-drafts.ts');
    expect(drafts).toContain('MATCH_DESIGN_PROMPT');
    expect(drafts).toContain('validateMatchDesignFile');
    expect(drafts).toContain("purpose?: 'design'");
    expect(source('components/canvas/AgentWorkspace.tsx')).toContain('validateMatchDesignFile');
    expect(source('components/canvas/AgentWorkspace.tsx')).toContain("purpose: 'design'");
    expect(source('components/canvas/AgentWorkspace.tsx')).toContain(
      'setDesignAttachmentId(metadata.id)',
    );
  });

  it('shows the clear vision gate and offers switching to a vision model', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    for (const snippet of [
      'data-vision-gate',
      'visionGateMessage(modelName)',
      'data-switch-vision-model',
      'isVisionSupported(selectedProvider.slug, selectedModelId)',
      'liveModel?.supports_vision',
      'findVisionModel(modelOptions, selectedModelId)',
      'selectModel(selectedProvider.id, visionCandidate.id)',
      "onOpenProviderModal(modelChipRef.current)",
      '!visionBlocked',
      'Switch to ${visionCandidate.label}',
      'Choose a vision model',
    ]) {
      expect(composer).toContain(snippet);
    }
    // Go still owns the final gate and returns the clear 422 message.
    const chat = repoSource('apps/server-go/internal/httpapi/chat.routes.go');
    expect(chat).toContain('does not support image attachments — remove the images or switch to a vision model');
    const chatTest = repoSource('apps/server-go/internal/httpapi/attachments_chat_test.go');
    expect(chatTest).toContain('does not support image attachments');
    expect(chatTest).toContain('TestChatAttachmentsVisionModel');
  });

  it('shows a before/after comparison using the VB-3 preview', () => {
    const preview = source('components/inspector/PreviewPanel.tsx');
    for (const snippet of [
      'data-compare-design',
      'data-before-after',
      'Before · design reference',
      'After · live preview',
      'useAttachmentBlobUrl',
      'designAttachmentId',
      'data-preview-iframe',
      'preview.url',
      'PREVIEW_FRAME_SANDBOX',
    ]) {
      expect(preview).toContain(snippet);
    }
    const store = source('store/session-store.tsx');
    expect(store).toContain('designAttachmentId');
    expect(store).toContain('setDesignAttachmentId');
  });
});
