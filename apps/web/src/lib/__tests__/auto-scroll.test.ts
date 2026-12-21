import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import {
  AUTO_SCROLL_THRESHOLD_PX,
  distanceFromBottom,
  hasScrollableOverflow,
  isNearBottom,
  type ScrollMetrics,
} from '../auto-scroll';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

function metrics(partial: Partial<ScrollMetrics>): ScrollMetrics {
  return { scrollHeight: 1000, scrollTop: 200, clientHeight: 500, ...partial };
}

describe('G8 auto-scroll math', () => {
  it('exports the 80px sticky follow threshold', () => {
    expect(AUTO_SCROLL_THRESHOLD_PX).toBe(80);
  });

  it('computes distance from bottom and clamps overscroll to zero', () => {
    expect(distanceFromBottom(metrics({}))).toBe(300);
    expect(distanceFromBottom(metrics({ scrollTop: 500 }))).toBe(0);
    expect(distanceFromBottom(metrics({ scrollTop: 650 }))).toBe(0);
  });

  it('treats within-threshold positions as near bottom', () => {
    expect(isNearBottom(metrics({ scrollTop: 420 }))).toBe(true);
    expect(isNearBottom(metrics({ scrollTop: 419 }))).toBe(false);
    expect(isNearBottom(metrics({ scrollTop: 480 }), 20)).toBe(true);
    expect(isNearBottom(metrics({ scrollTop: 479 }), 20)).toBe(false);
  });

  it('detects scrollable overflow above the minimum threshold', () => {
    expect(hasScrollableOverflow(metrics({ scrollHeight: 524, clientHeight: 500 }))).toBe(false);
    expect(hasScrollableOverflow(metrics({ scrollHeight: 525, clientHeight: 500 }))).toBe(true);
    expect(hasScrollableOverflow(metrics({ scrollHeight: 520, clientHeight: 500 }), 10)).toBe(true);
  });
});

describe('G8 AgentWorkspace MessageScroller auto-scroll contract', () => {
  const workspace = source('components/canvas/AgentWorkspace.tsx');

  it('hands sticky follow and the jump pill to the beUI MessageScroller', () => {
    expect(workspace).toContain('<MessageScroller');
    expect(workspace).toContain('viewportRef={scrollContainerRef}');
    expect(workspace).toContain('followOutput');
    expect(workspace).toContain('busy={streaming}');
    expect(workspace).toContain('label="Agent conversation"');
    // The beUI message navigation rail (jump points with preview cards) is
    // enabled for both the chat and code canvas (one shared scroller).
    expect(workspace).toContain('navigation="rail"');
    // The scrollable viewport is the scroller's, sized for the canvas.
    expect(workspace).toContain('viewportClassName="min-h-0 min-w-0 w-full flex-1"');
    // Submitting a prompt jumps to the live response, which re-engages follow.
    expect(workspace).toContain("if (status !== 'submitted') return;");
    expect(workspace).toContain('scrollToBottom');
    // The hand-rolled follow system is gone.
    expect(workspace).not.toContain('autoFollowRef');
    expect(workspace).not.toContain('programmaticScrollRef');
    expect(workspace).not.toContain('showJumpToBottom');
    expect(workspace).not.toContain("from '@/lib/auto-scroll'");
    expect(workspace).not.toContain('lucide-react');
  });

  it('contains no forbidden visual tokens or opacity modifiers', () => {
    for (const pattern of [
      /backdrop-blur/,
      /backdrop-saturate/,
      /\btext-white\b/,
      /\boutline-none\b/,
      /color-mix\(/,
      /\b(?:bg|text|border|ring)-[a-z-]+\/\d/,
    ]) {
      expect(workspace).not.toMatch(pattern);
    }
  });
});
