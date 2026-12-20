import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('G6 visual hierarchy contracts', () => {
  it('keeps the minimal rail header and removes the status strip and usage card', () => {
    const rail = source('components/layout/RailPanel.tsx');
    expect(rail).toContain('aria-label="Search"');
    expect(rail).toContain("openPalette('all')");
    expect(rail).toContain('title="Search (Ctrl K)"');
    expect(rail).toContain('aria-label="Open folder"');
    expect(rail).toContain('IdentityTile');
    expect(rail).toContain('aria-label="Settings"');
    expect(rail).not.toContain('Search or run a command…');
    expect(rail).not.toContain('UsageCard');
    expect(rail).not.toContain('border-warning-border bg-warning-bg');

    expect(fs.existsSync(path.join(srcRoot, 'components/layout/StatusStrip.tsx'))).toBe(false);
    expect(source('pages/WorkspacePage.tsx')).not.toContain('StatusStrip');
    expect(fs.existsSync(path.join(srcRoot, 'components/widgets/UsageCard.tsx'))).toBe(false);
  });

  it('guards the workspace shell and scroll containers against horizontal bleed', () => {
    expect(source('pages/WorkspacePage.tsx')).toContain('overflow-hidden rounded-2xl bg-background');
    expect(source('components/canvas/AgentWorkspace.tsx')).toContain(
      'min-w-0 w-full flex-1 overflow-y-auto',
    );
    expect(source('components/canvas/AgentFeed.tsx')).toContain('min-w-0');
    expect(source('components/composer/FloatingComposer.tsx')).toContain('min-w-0');
  });

  it('keeps the Files panel sections on hairlines and the PLAN queue neutral', () => {
    const panel = source('components/inspector/FilesPanel.tsx');
    expect(panel).toContain('border-t border-border pt-3');
    expect(panel).toContain('rounded-lg border border-border bg-card p-3 shadow-highlight');
    expect(panel).not.toContain('bg-primary-surface');
    expect(panel).not.toContain('border-primary-border');
    expect(panel).toContain('Loading attachments…');
    expect(panel).toContain('No attachments in this session');
    expect(panel).toContain('PLAN.md · /next queue');
    expect(panel).toContain('PLAN.md exists, but has no - [ ] **Task** items for /next.');
    expect(panel).toContain('Run next task');
  });

  it('calms the RailPanel active hierarchy and session rows', () => {
    const rail = source('components/layout/RailPanel.tsx');
    expect(rail).toContain('bg-muted font-medium text-foreground');
    expect(rail).not.toContain('bg-primary-surface text-foreground');
    expect(rail).toContain('disabled:text-muted-foreground');
    expect(rail).toContain('No sessions yet.');
    expect(rail).toContain('No chats yet.');
    expect(rail).toContain('aria-label={`Delete ${session.title}`}');
    expect(rail).toContain('Delete conversation?');
    expect(rail).not.toContain('Delete session?');
  });

  it('uses quiet inline rows for compact read-only tool calls', () => {
    const tool = source('components/canvas/ToolCallCard.tsx');
    const compactStart = tool.indexOf('if (isPill && !failed && !blocked)');
    const expandedStart = tool.indexOf('return (\n    <details', compactStart);
    expect(compactStart).toBeGreaterThan(-1);
    expect(expandedStart).toBeGreaterThan(compactStart);

    const compact = tool.slice(compactStart, expandedStart);
    expect(compact).not.toMatch(/bg-primary-surface(?!-)/);
    expect(compact).not.toContain('border-primary-border');
    expect(compact).toContain('text-primary-text');
    expect(compact).toContain('font-mono text-code text-muted-foreground');
    expect(compact).toContain('font-mono text-code text-foreground');
    expect(compact).toContain('truncate');
    expect(tool).toContain('overflow-auto');
    // Sentence-case labels and plain statuses replaced the boxed uppercase badges.
    expect(tool).toContain('Edit file');
    expect(tool).toContain('Running');
    expect(tool).toContain('Blocked');
    expect(tool).toContain('Failed (exit ${exitCode})');
    expect(tool).toContain('Truncated');
    expect(tool).toContain('Done');
    expect(tool).not.toContain("label: 'Edit File'");
    expect(tool).not.toContain('>RUNNING');
  });

  it('renders grouped read-only batches as collapsible hairline details in AgentFeed', () => {
    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain('groupMessageParts');
    expect(feed).toContain('summarizeToolGroup');
    expect(feed).toContain('data-tool-group');
    expect(feed).toContain('rounded-lg');
    expect(feed).toContain('border border-border bg-card');
    expect(feed).toContain('border-t border-border');
    expect(feed).toContain('group-open:rotate-90');
    expect(feed).toContain('focus-visible:outline-2');
    expect(feed).toContain('focus-visible:outline-offset-2');
    expect(feed).toContain('focus-visible:outline-ring');
  });
});
