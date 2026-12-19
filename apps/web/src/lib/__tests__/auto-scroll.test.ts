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

describe('G8 AgentWorkspace sticky auto-scroll contract', () => {
  const workspace = source('components/canvas/AgentWorkspace.tsx');

  it('keeps the scroll container and sticky follow wiring intact', () => {
    expect(workspace).toContain('min-w-0 w-full flex-1 overflow-y-auto');
    expect(workspace).toContain('relative flex min-h-0 min-w-0 w-full flex-1 flex-col');
    expect(workspace).toContain('scrollContainerRef');
    expect(workspace).toContain('scrollContentRef');
    expect(workspace).toContain('autoFollowRef');
    expect(workspace).toContain('programmaticScrollRef');
    expect(workspace).toContain('showJumpToBottom');
    expect(workspace).toContain("from '@/lib/auto-scroll'");
    expect(workspace).toContain('isNearBottom(el)');
    expect(workspace).toContain('hasScrollableOverflow(el)');
    expect(workspace).toContain('ResizeObserver');
    expect(workspace).toContain('requestAnimationFrame');
    expect(workspace).toContain('cancelAnimationFrame');
    expect(workspace).toContain('onScroll={handleScroll}');
    expect(workspace).toContain('prefers-reduced-motion: reduce');
    expect(workspace).toContain("behavior: 'smooth'");
  });

  it('renders the solid Jump to latest pill with ArrowDown', () => {
    expect(workspace).toContain("import { ArrowDown } from '@phosphor-icons/react'");
    expect(workspace).toContain('aria-label="Scroll to latest response"');
    expect(workspace).toContain('Jump to latest');
    expect(workspace).toContain('rounded-full border border-line bg-surface px-3 py-1.5');
    expect(workspace).toContain('shadow-popover transition-colors duration-150 hover:bg-elevated');
    expect(workspace).toContain('focus-visible:outline-2');
    expect(workspace).toContain('focus-visible:outline-offset-2');
    expect(workspace).toContain('focus-visible:outline-ring');
    // R28: the control lives in normal flow above the composer so it never
    // overlays active review fields/actions.
    expect(workspace).toContain('shrink-0 justify-center px-6 pb-1 sm:px-8');
    expect(workspace).not.toContain('absolute bottom-3 start-1/2');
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
