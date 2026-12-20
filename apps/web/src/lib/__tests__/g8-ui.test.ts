import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const webRoot = path.resolve(srcRoot, '..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

function pngDimensions(relative: string): { width: number; height: number } {
  const buffer = fs.readFileSync(path.join(webRoot, relative));
  return { width: buffer.readUInt32BE(16), height: buffer.readUInt32BE(20) };
}

describe('G8 brand assets', () => {
  it('serves resized Zvirox and Climin logo assets from the app origin', () => {
    expect(pngDimensions('public/zvirox-logo.png')).toEqual({ width: 280, height: 142 });
    expect(pngDimensions('public/climin-logo.png')).toEqual({ width: 256, height: 256 });
  });

  it('serves the official Mothership Vibe logo at every required size', () => {
    expect(pngDimensions('public/mothership-logo.png')).toEqual({ width: 512, height: 512 });
    expect(pngDimensions('public/mothership-logo-dark.png')).toEqual({ width: 512, height: 512 });
    expect(pngDimensions('public/mothership-192.png')).toEqual({ width: 192, height: 192 });
    expect(pngDimensions('public/favicon.png')).toEqual({ width: 64, height: 64 });
    expect(pngDimensions('public/apple-touch-icon.png')).toEqual({ width: 180, height: 180 });
    const repo = path.resolve(webRoot, '../..');
    const png = (relative: string) => {
      const buffer = fs.readFileSync(path.join(repo, relative));
      return { width: buffer.readUInt32BE(16), height: buffer.readUInt32BE(20) };
    };
    // Desktop icon (Tauri) + packaging icons (deb/rpm/pkg.tar.zst) use the same logo.
    expect(png('apps/desktop/src-tauri/icons/icon.png')).toEqual({ width: 1024, height: 1024 });
    for (const size of [32, 64, 128, 256, 512]) {
      expect(png(`packaging/icons/hicolor/${size}x${size}/apps/mothership-vibe.png`)).toEqual({
        width: size,
        height: size,
      });
    }
  });

  it('renders the official logo through VibeGlyph and keeps the Vibe waveform', () => {
    const glyph = source('components/brand/VibeGlyph.tsx');
    expect(glyph).toContain('export function VibeGlyph');
    expect(glyph).toContain('src="/mothership-logo.png"');
    expect(glyph).toContain("alt={title ?? ''}");
    expect(glyph).toContain('draggable={false}');
    expect(glyph).not.toContain('fill-primary');
    expect(glyph).not.toContain('stroke-primary-foreground');
    expect(glyph).not.toContain('<line ');
    expect(glyph).not.toContain('<svg');
    expect(glyph).toContain('export function VibeWaveform');
    expect(glyph).toContain('const heights = [6, 10, 14, 10, 6]');
    expect(glyph).toContain('vibe-wave-bar');
    expect(glyph).toContain('bg-primary-text');
  });
});

describe('G8 layout polish contracts', () => {
  it('gives the rail a resizable handle bounded to 200–360px (default 256)', () => {
    const prefs = source('lib/preferences.ts');
    expect(prefs).toContain('MIN_SIDEBAR_WIDTH = 200');
    expect(prefs).toContain('MAX_SIDEBAR_WIDTH = 360');
    expect(prefs).toContain('DEFAULT_SIDEBAR_WIDTH = 256');
    expect(prefs).toContain('clampSidebarWidth');

    const rail = source('components/layout/RailPanel.tsx');
    expect(rail).toContain('role="separator"');
    expect(rail).toContain('aria-orientation="vertical"');
    expect(rail).toContain('aria-label="Resize sidebar"');
    expect(rail).toContain('aria-valuemin={MIN_SIDEBAR_WIDTH}');
    expect(rail).toContain('aria-valuemax={MAX_SIDEBAR_WIDTH}');
    expect(rail).toContain('aria-valuenow={railWidth}');
    expect(rail).toContain('tabIndex={0}');
    expect(rail).toContain('--rail-width');
    expect(rail).toContain('w-[var(--rail-width)]');
    expect(rail).toContain('w-14');
    expect(rail).toContain('pointermove');
    expect(rail).toContain('pointerup');
    expect(rail).toContain('pointercancel');
    expect(rail).toContain("event.key === 'ArrowLeft'");
    expect(rail).toContain("event.key === 'ArrowRight'");
    expect(rail).toContain("event.key === 'Home'");
    expect(rail).toContain("event.key === 'End'");
    expect(rail).toContain('onDoubleClick'.replace('Click', 'Click'));
    expect(rail).toContain('onDoubleClick');
    expect(rail).toContain('updatePreferences({ sidebarWidth');
    expect(rail).toContain('hover:bg-ring');
    expect(rail).toContain('focus-visible:outline-2');
    expect(rail).toContain('focus-visible:outline-offset-2');
    expect(rail).toContain('focus-visible:outline-ring');
  });

  it('docks the inspector inside the main panel and floats it below xl', () => {
    const page = source('pages/WorkspacePage.tsx');
    expect(page).toContain('gap-2');
    expect(page).toContain('p-2');
    expect(page).toContain('<RailPanel />');
    expect(page).toContain('<Inspector draft={documentDraft} onDraftChange={setDocumentDraft} />');

    const inspector = source('components/inspector/Inspector.tsx');
    expect(inspector).toContain('border-s border-border bg-sidebar');
    expect(inspector).toContain('max-xl:absolute max-xl:inset-y-0 max-xl:end-0 max-xl:z-30');
    expect(inspector).toContain('DOCUMENT_INSPECTOR_WIDTH = 440');
    expect(inspector).toContain('DEFAULT_INSPECTOR_WIDTH = 360');
    expect(inspector).toContain('MIN_INSPECTOR_WIDTH = 300');
    expect(inspector).toContain('MAX_INSPECTOR_WIDTH = 560');
    expect(inspector).toContain('role="separator"');
    expect(inspector).toContain('aria-label="Resize inspector"');
  });

  it('uses the wider centred timeline and symmetric canvas padding everywhere', () => {
    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain('timelineWidthClass(preferences.timelineWidth)');
    expect(feed).toContain('px-6 py-6 sm:px-8');
    expect(feed).toContain('min-w-0');

    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain('timelineWidthClass(preferences.timelineWidth)');
    expect(workspace).toContain('px-6 pb-4 sm:px-8');
    expect(workspace).toContain('min-w-0 w-full flex-1 overflow-y-auto');

    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('timelineWidthClass(preferences.timelineWidth)');
    expect(composer).toContain('px-6');
    expect(composer).toContain('sm:px-8');
    expect(composer).toContain('min-w-0');

    const details = source('components/canvas/WorkspaceDetails.tsx');
    // WorkspaceDetails is now a centered empty state without a timeline column.
    expect(details).toContain('px-6 py-10');
    expect(details).toContain('No folder open');
    expect(details).toContain('Open a folder to start working with the agent.');
    expect(details).not.toContain('timelineWidthClass');
  });

  it('wires the live activity indicator and activity strip from useChat status', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain('status={status}');
    expect(workspace).toContain('deriveAgentActivity(status, messages as UIMessage[])');
    expect(workspace).toContain('<ActivityStrip');
    expect(workspace).toContain('streaming && activity ?');

    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain('status?: string');
    expect(feed).toContain('deriveAgentActivity(status, messages)');
    expect(feed).toContain('<AgentActivityIndicator activity={activity} />');

    const indicator = source('components/canvas/AgentActivityIndicator.tsx');
    expect(indicator).toContain('role="status"');
    expect(indicator).toContain('aria-live="polite"');
    expect(indicator).toContain('data-agent-activity={activity.phase}');
    expect(indicator).toContain('rounded-lg border border-border bg-card px-3.5 py-2.5');
    expect(indicator).toContain('<VibeWaveform />');
    expect(indicator).toContain('text-primary-text');

    const strip = source('components/composer/ActivityStrip.tsx');
    expect(strip).toContain('role="status"');
    expect(strip).toContain('data-activity-strip={activity.phase}');
    expect(strip).toContain('<ThinkingOrb');
    expect(strip).toContain('state={orbStateForActivity(activity)}');
    expect(strip).toContain('size={20}');
    expect(strip).toContain('theme="auto"');
    // Plain-language activity only: no tok/s readout above the composer.
    expect(strip).not.toContain('tok/s');
  });
});
