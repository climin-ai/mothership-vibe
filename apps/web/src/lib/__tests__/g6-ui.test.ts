import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('G6 visual hierarchy contracts', () => {
  it('de-duplicates Shell disabled between TopWorkspaceBar and StatusBar', () => {
    const bar = source('components/layout/TopWorkspaceBar.tsx');
    expect(bar).toContain('usePreferences()');
    expect(bar).toContain('!preferences.showStatusBar && shell');
    expect(bar).toContain('h-1.5 w-1.5 rounded-full bg-amber-text');
    expect(bar).toContain(
      'hidden items-center gap-1.5 font-mono text-micro text-ink-secondary xl:flex',
    );
    expect(bar).not.toContain('border-amber-border bg-amber-bg');
    expect(bar).toContain('id="mobile-sidebar-trigger"');
    expect(bar).toContain('aria-controls="mobile-sidebar"');
    expect(bar).toContain('overflow-hidden');
    expect(bar).toContain('border-t-2');
    expect(bar).toContain('border-cherry bg-canvas');

    const status = source('components/layout/StatusBar.tsx');
    expect(status).toContain('h-7');
    expect(status).toContain('aria-label="Status bar"');
    expect(status).toContain("streaming ? 'session streaming' : 'ready'");
    expect(status).toContain('h-1.5 w-1.5 rounded-full');
    expect(status).toContain('bg-amber-text');
    expect(status).toContain('bg-emerald-text');
    expect(status).toContain('bg-crimson-text');
    expect(status).toContain('Commands off');
    expect(status).toContain('Server OK');
    expect(status).toContain('Server down');
    expect(status).toContain('Settings / About');
    // G6-R1: left group owns remaining width and clips before the right group;
    // Shell disabled and API health stay hidden below sm so mobile never overlaps.
    expect(status).toContain('flex min-w-0 flex-1 items-center gap-2 overflow-hidden');
    expect(status.match(/hidden shrink-0 items-center gap-1\.5 sm:inline-flex/g)?.length ?? 0).toBe(
      2,
    );
  });

  it('guards the workspace shell and scroll containers against horizontal bleed', () => {
    expect(source('pages/WorkspacePage.tsx')).toContain('min-w-0 w-full overflow-hidden');
    expect(source('components/canvas/AgentWorkspace.tsx')).toContain(
      'min-w-0 w-full flex-1 overflow-y-auto',
    );
    expect(source('components/canvas/AgentFeed.tsx')).toContain('min-w-0');
    expect(source('components/composer/FloatingComposer.tsx')).toContain('min-w-0');
  });

  it('keeps the VpsFilesDrawer sections on hairlines and the PLAN queue neutral', () => {
    const drawer = source('components/drawers/VpsFilesDrawer.tsx');
    expect(drawer).toContain('border-t border-line pt-3');
    expect(drawer).toContain('mt-4 rounded-lg border border-line bg-card p-3');
    expect(drawer).not.toContain('bg-royal');
    expect(drawer).not.toContain('border-royal-border');
    expect(drawer).toContain('Loading attachments…');
    expect(drawer).toContain('No attachments in this session');
    expect(drawer).toContain('label-micro text-royal-text">PLAN.md Tasks');
    expect(drawer).toContain('PLAN.md exists, but has no - [ ] **Task** items for /next.');
    expect(drawer).toContain('Run next task');
  });

  it('calms the LeftSidebar active hierarchy and plan indicator', () => {
    const sidebar = source('components/layout/LeftSidebar.tsx');
    expect(sidebar).toContain('bg-elevated font-medium text-ink border-s-2 border-cherry');
    expect(sidebar).not.toContain('bg-cherry-surface');
    expect(sidebar).not.toContain('text-cherry-text');
    expect(sidebar).toContain('text-ink font-medium');
    expect(sidebar).toContain(
      'border border-line bg-surface px-2 py-1.5 text-ui text-ink transition-colors duration-150 hover:border-line-strong hover:bg-elevated',
    );
    expect(sidebar).toContain('disabled:text-ink-secondary');
    expect(sidebar).toContain('<span dir="ltr" className="font-mono text-micro text-royal-text">');
    expect(sidebar).not.toContain('variant="outline" className="font-mono text-code"');
  });

  it('uses quiet inline rows for compact read-only tool calls', () => {
    const tool = source('components/canvas/ToolCallCard.tsx');
    const compactStart = tool.indexOf('if (isPill && !failed && !blocked)');
    const expandedStart = tool.indexOf('return (\n    <details', compactStart);
    expect(compactStart).toBeGreaterThan(-1);
    expect(expandedStart).toBeGreaterThan(compactStart);

    const compact = tool.slice(compactStart, expandedStart);
    expect(compact).not.toMatch(/bg-royal(?!-)/);
    expect(compact).not.toContain('border-royal-border');
    expect(compact).toContain('text-royal-text');
    expect(compact).toContain('font-mono text-code text-ink-secondary');
    expect(compact).toContain('font-mono text-code text-ink');
    expect(compact).toContain('truncate');
    expect(tool).toContain('overflow-auto');
    expect(tool).toContain('Edit File');
    expect(tool).toContain('RUNNING');
    expect(tool).toContain('BLOCKED');
    expect(tool).toContain('EXIT');
    expect(tool).toContain('TRUNCATED');
  });

  it('renders grouped read-only batches as collapsible hairline details in AgentFeed', () => {
    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain('groupMessageParts');
    expect(feed).toContain('summarizeToolGroup');
    expect(feed).toContain('data-tool-group');
    expect(feed).toContain('rounded-lg');
    expect(feed).toContain('border border-line bg-surface');
    expect(feed).toContain('border-t border-line');
    expect(feed).toContain('group-open:rotate-90');
    expect(feed).toContain('focus-visible:outline-2');
    expect(feed).toContain('focus-visible:outline-offset-2');
    expect(feed).toContain('focus-visible:outline-ring');
  });
});
