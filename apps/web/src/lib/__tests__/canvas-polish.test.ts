import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('canvas polish — one width, aligned composer, per-turn changes', () => {
  const feed = source('components/canvas/AgentFeed.tsx');
  const workspace = source('components/canvas/AgentWorkspace.tsx');
  const composer = source('components/composer/FloatingComposer.tsx');
  const filesPanel = source('components/inspector/FilesPanel.tsx');
  const scroller = source('components/agents/message-scroller.tsx');
  const preferences = source('lib/preferences.ts');

  it('has exactly one canvas width, shared by transcript and composer', () => {
    expect(preferences).toContain("export const CANVAS_MAX_WIDTH = 'max-w-[1080px]'");
    expect(preferences).not.toContain('timelineWidthClass');
    for (const file of [feed, workspace, composer]) {
      expect(file).toContain('CANVAS_MAX_WIDTH');
      expect(file).not.toContain('timelineWidthClass');
    }
    // Symmetric side padding on both, so the two columns share one axis.
    expect(feed).toContain("'mx-auto w-full min-w-0 px-6 py-10 sm:px-8'");
    expect(composer).toContain("'mx-auto flex w-full min-w-0 flex-col gap-2 px-6");
    expect(composer).toContain('sm:px-8');
  });

  it('keeps the navigation rail out of the transcript column (no viewport shift)', () => {
    // The rail floats in the gutter; padding the scroll viewport shifted the
    // canvas away from the composer.
    expect(scroller).not.toContain('pe-10');
    expect(scroller).toContain('navigation === "rail"');
  });

  it('keeps the global changes card out of the transcript', () => {
    // The canvas shows per-turn change cards only; the working-tree diff and
    // its Discard action live in the inspector Files tab.
    expect(workspace).not.toContain('<DiffViewerCard');
    expect(filesPanel).toContain('<DiffViewerCard />');
  });

  it('renders the response action row: copy, fork, rating and time', () => {
    expect(feed).toContain('data-message-actions');
    expect(feed).toContain('label={copied ? \'Copied\' : \'Copy reply\'}');
    expect(feed).toContain('label="Fork from this reply"');
    expect(feed).toContain('setMessageFeedback(messageId, feedback === \'up\' ? null : \'up\')');
    expect(feed).toContain('setMessageFeedback(messageId, feedback === \'down\' ? null : \'down\')');
    expect(feed).toContain('formatRelativeTime(createdAt)');
    // The row only appears on a settled assistant reply.
    expect(feed).toContain('!isUser && message.id !== liveMessageId');
  });

  it('forks by persisted id, else by the index of the last persisted message', () => {
    expect(feed).toContain('function forkCutFor(');
    expect(feed).toContain("message.id.startsWith('msg_')");
    expect(feed).toContain('return { message_index: persistedBefore - 1 };');
    expect(workspace).toContain('api.sessions.fork(sourceId, cut)');
    expect(workspace).toContain('selectSession(forked.id)');
    // The reply's creation time rides in metadata for the timestamp.
    expect(workspace).toContain('if (row.created_at) metadata.created_at = row.created_at;');
  });
});
