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

describe('G8 theme-aware brand logo', () => {
  it('serves 512x512 light and dark logo assets from the app origin', () => {
    expect(pngDimensions('public/mothership-logo.png')).toEqual({ width: 512, height: 512 });
    expect(pngDimensions('public/mothership-logo-dark.png')).toEqual({ width: 512, height: 512 });
  });

  it('serves resized Zvirox and Climin logo assets from the app origin', () => {
    expect(pngDimensions('public/zvirox-logo.png')).toEqual({ width: 280, height: 142 });
    expect(pngDimensions('public/climin-logo.png')).toEqual({ width: 256, height: 256 });
  });

  it('renders the dark navy logo in light mode and the pale logo in dark mode', () => {
    const mark = source('components/brand/MothershipMark.tsx');
    expect(mark).toContain('export function MothershipMark');
    expect(mark).toContain('src="/mothership-logo.png"');
    expect(mark).toContain('src="/mothership-logo-dark.png"');
    expect(mark).toContain('dark:hidden');
    expect(mark).toContain('hidden h-8 w-8');
    expect(mark).toContain('dark:block');
    expect(mark.match(/alt="Mothership Code"/g)?.length).toBe(2);
  });
});

describe('G8 Option A split-screen login', () => {
  it('uses the documented split grid and showcase mesh exception', () => {
    const login = source('pages/LoginPage.tsx');
    expect(login).toContain('grid min-h-dvh bg-canvas p-4 sm:p-6 lg:grid-cols-2 lg:p-8');
    expect(login).toContain('login-showcase-mesh');
    expect(login).toContain('rounded-2xl border border-cherry-border');
    expect(login).toContain('Ship code from any browser');
    expect(login).toContain(
      'A self-hosted AI coding workspace on your server. File tools stay inside the project,',
    );
    for (const feature of [
      'Scoped file access',
      'Image input',
      'Diffs & pull requests',
      'Sandboxed commands',
      'File mentions & summaries',
    ]) {
      expect(login).toContain(feature);
    }
    expect(login).toContain('login-ruler-ticks');
    expect(login).toContain('login-code-wordmark');
    expect(login).toContain('>Code<');
    expect(login).toContain('font-semibold');
    expect(login).toContain('animate-fade-in');
    expect(login).toContain('text-[#F2F4F7]');
    expect(login).toContain('border-b border-line pb-3 font-mono text-micro text-[#F2F4F7]');
    expect(login).toContain("SHOWCASE_FEATURES.join(' · ')");
    expect(login).toContain('Welcome to Mothership Code!');
    expect(login).toContain('"Find your vibe. Ship your code."');
    expect(login).toContain('Super User Sign in!');
    expect(login).toContain('text-page-title');
    expect(login).toContain('sm:text-3xl');
    expect(login).not.toContain('text-[26px]');
    expect(login).not.toContain('lg:text-[44px]');
    expect(login).not.toContain('login-float');
    expect(login.match(/<MothershipMark/g)?.length).toBe(1);
    expect(login).toContain('h-[280px] w-[280px] max-w-full sm:h-[360px] sm:w-[360px]');
    expect(login).toContain('lg:h-[400px] lg:w-[400px]');
    expect(login).toContain("import { Globe } from '@/components/ui/globe'");
    expect(login).toContain('<Globe className="h-full w-full" />');
    expect(login).not.toContain('login-orbit');
  });

  it('keeps the real single-admin password form with no fake OAuth and no text-white', () => {
    const login = source('pages/LoginPage.tsx');
    expect(login).toContain('Super User Sign in!');
    expect(login).toContain('Super Password');
    expect(login).toContain('Enter the admin password to continue.');
    expect(login).toContain('Incorrect password. Try again.');
    expect(login).toContain('Too many attempts. Wait a few minutes and try again.');
    expect(login).toContain('Could not reach the server. Check that it is running and try again.');
    expect(login).toContain('Signing in…');
    expect(login).toContain('Sign In');
    expect(login).toContain('Self-hosted · Secure sign-in session');
    expect(login).toContain('api.auth.login(password)');
    expect(login).toContain('text-primary-foreground');
    expect(login).toContain('max-w-[380px]');
    expect(login).not.toContain('text-white');
    expect(login).not.toMatch(/oauth/i);
    expect(login).not.toMatch(/continue with/i);
    expect(login).not.toMatch(/backdrop-blur|outline-none|color-mix\(/);
  });

  it('keeps the login backdrop static and wordmark quiet with reduced-motion guards', () => {
    const css = fs.readFileSync(path.join(srcRoot, 'index.css'), 'utf8');
    expect(css).toContain('.login-showcase-mesh');
    expect(css).not.toContain('@keyframes login-mesh-drift');
    expect(css).not.toContain('animation: login-mesh-drift');
    expect(css).not.toContain('@keyframes login-float');
    expect(css).not.toContain('.login-float');
    expect(css).toContain('.login-code-wordmark');
    expect(css).not.toContain('@keyframes login-code-shimmer');
    expect(css).not.toContain('background-clip: text');
    expect(css.match(/\.login-code-wordmark/g)?.length ?? 0).toBeGreaterThanOrEqual(2);
    expect(css).not.toContain('@keyframes login-orbit');
    expect(css).not.toContain('.login-orbit');
    expect(css).toContain('#111215');
    expect(css).toContain('#2b1219');
    expect(css).toContain('#8e132d');
    expect(css).toContain('@keyframes agent-activity-bar');
    expect(css).toContain('@keyframes agent-activity-orbit');
    expect(css).toContain('prefers-reduced-motion: reduce');
    expect(css).toContain('animation: none !important');
  });

  it('shares rounded-md input radius and scoped transitions across primitives', () => {
    const input = source('components/ui/input.tsx');
    expect(input).toContain('rounded-md');
    expect(input).not.toContain('rounded-3xl');

    const button = source('components/ui/button.tsx');
    expect(button).toContain('transition-[color,background-color,border-color,transform]');
    expect(button).not.toContain('transition-all');

    const badge = source('components/ui/badge.tsx');
    expect(badge).toContain('transition-colors');
    expect(badge).not.toContain('transition-all');
  });
});

describe('G8 layout polish contracts', () => {
  it('adds a resizable desktop sidebar handle bounded to 180–380px', () => {
    const prefs = source('lib/preferences.ts');
    expect(prefs).toContain('MIN_SIDEBAR_WIDTH = 180');
    expect(prefs).toContain('MAX_SIDEBAR_WIDTH = 380');
    expect(prefs).toContain('DEFAULT_SIDEBAR_WIDTH = 240');
    expect(prefs).toContain('clampSidebarWidth');

    const sidebar = source('components/layout/LeftSidebar.tsx');
    expect(sidebar).toContain('role="separator"');
    expect(sidebar).toContain('aria-orientation="vertical"');
    expect(sidebar).toContain('aria-label="Resize sidebar"');
    expect(sidebar).toContain('aria-valuemin={MIN_SIDEBAR_WIDTH}');
    expect(sidebar).toContain('aria-valuemax={MAX_SIDEBAR_WIDTH}');
    expect(sidebar).toContain('aria-valuenow={sidebarWidth}');
    expect(sidebar).toContain('tabIndex={0}');
    expect(sidebar).toContain('hidden lg:flex');
    expect(sidebar).toContain('--sidebar-width');
    expect(sidebar).toContain('w-[240px]');
    expect(sidebar).toContain('lg:w-[var(--sidebar-width)]');
    expect(sidebar).toContain('max-lg:w-[280px]');
    expect(sidebar).toContain('pointermove');
    expect(sidebar).toContain('pointerup');
    expect(sidebar).toContain('pointercancel');
    expect(sidebar).toContain("event.key === 'ArrowLeft'");
    expect(sidebar).toContain("event.key === 'ArrowRight'");
    expect(sidebar).toContain("event.key === 'Home'");
    expect(sidebar).toContain("event.key === 'End'");
    expect(sidebar).toContain('onDoubleClick');
    expect(sidebar).toContain('updatePreferences({ sidebarWidth');
    expect(sidebar).toContain('hover:bg-ring');
    expect(sidebar).toContain('focus-visible:outline-2');
    expect(sidebar).toContain('focus-visible:outline-offset-2');
    expect(sidebar).toContain('focus-visible:outline-ring');
  });

  it('docks right drawers inline inside the workspace flex row on lg+', () => {
    const page = source('pages/WorkspacePage.tsx');
    expect(page).toContain('min-w-0 w-full overflow-hidden');
    const rowStart = page.indexOf('min-w-0 w-full overflow-hidden');
    const statusBar = page.indexOf('{preferences.showStatusBar ? <StatusBar /> : null}');
    expect(rowStart).toBeGreaterThan(-1);
    expect(statusBar).toBeGreaterThan(rowStart);
    const row = page.slice(rowStart, statusBar);
    expect(row).toContain('<ContextDrawer');
    expect(row).toContain('<VpsFilesDrawer');

    const drawer = source('components/drawers/SlideOverDrawer.tsx');
    expect(drawer).toContain(
      'max-lg:absolute max-lg:bottom-0 max-lg:end-0 max-lg:top-[44px] max-lg:z-30 max-lg:shadow-drawer',
    );
    expect(drawer).toContain('lg:static lg:inset-auto lg:shrink-0 lg:shadow-none');
    expect(drawer).toContain('border-s border-line bg-sidebar');
    expect(drawer).toContain('max-lg:w-[calc(100vw-1rem)]');
    expect(drawer).toContain("width === 'files' ? 'lg:w-[340px]' : 'lg:w-[360px]'");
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
    expect(details).toContain('timelineWidthClass(preferences.timelineWidth)');
    expect(details).toContain('px-6');
    expect(details).toContain('sm:px-8');
  });

  it('implements the cobe globe with WebGL, resize and reduced-motion guards', () => {
    const globe = source('components/ui/globe.tsx');
    expect(globe).toContain("from 'cobe'");
    expect(globe).toContain('export function Globe');
    expect(globe).toContain('GLOBE_CONFIG');
    expect(globe).toContain('Math.min(window.devicePixelRatio || 1, 2)');
    expect(globe).toContain('dark: 0');
    expect(globe).toContain('diffuse: 0.4');
    expect(globe).toContain('mapBrightness: 1.2');
    expect(globe).toContain('baseColor: [0.96, 0.97, 0.99]');
    expect(globe).toContain('markerColor: [0.91, 0.22, 0.36]');
    expect(globe).toContain('glowColor: [0.92, 0.94, 0.98]');
    expect(globe).toContain('[39.04, -77.49]');
    expect(globe).toContain('aria-label="Interactive global infrastructure globe"');
    expect(globe).toContain('getContext(');
    expect(globe).toContain("getContext('webgl')");
    expect(globe).toContain('createGlobe(canvas');
    expect(globe).toContain('ResizeObserver');
    expect(globe).toContain("window.addEventListener('resize'");
    expect(globe).toContain('prefers-reduced-motion: reduce');
    expect(globe).toContain('onPointerDown');
    expect(globe).toContain('onPointerMove');
    expect(globe).toContain('onPointerUp');
    expect(globe).toContain('onPointerCancel');
    expect(globe).toContain('onPointerLeave');
    expect(globe).toContain('touch-none');
    expect(globe).toContain('cursor-grab');
    expect(globe).toContain('cursor-grabbing');
    expect(globe).toContain('phiRef');
    expect(globe).toContain('widthRef');
    expect(globe).toContain('pointerStartXRef');
    expect(globe).toContain('dragOffsetRef');
    expect(globe).toContain('reducedMotionRef');
    expect(globe).not.toContain('text-white');
    expect(globe).not.toContain('backdrop-blur');
    expect(globe).not.toMatch(/\bany\b/);
  });

  it('wires the live activity indicator from useChat status into the feed', () => {
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    expect(workspace).toContain('status={status}');

    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain('status?: string');
    expect(feed).toContain('deriveAgentActivity(status, messages)');
    expect(feed).toContain('<AgentActivityIndicator activity={activity} />');

    const indicator = source('components/canvas/AgentActivityIndicator.tsx');
    expect(indicator).toContain('role="status"');
    expect(indicator).toContain('aria-live="polite"');
    expect(indicator).toContain('data-agent-activity={activity.phase}');
    expect(indicator).toContain('rounded-lg border border-line bg-surface px-3.5 py-2.5');
    expect(indicator).toContain('agent-activity-orbit');
    expect(indicator).toContain('agent-activity-bar');
    expect(indicator).toContain('text-royal-text');
    expect(indicator).toContain('bg-royal-text');
    expect(indicator).toContain('text-cherry-text');
    expect(indicator).toContain('bg-cherry');
  });
});

describe('R3.3 attribution and setup trigger polish', () => {
  it('renders the Fireworks Nexus trademark attribution on the login showcase', () => {
    const login = source('pages/LoginPage.tsx');
    expect(login).toContain('text-micro text-[#A3AAB4]');
    expect(login).toContain(
      'Nexus Auto is a trademark of Fireworks AI, Inc. Used for API integration attribution;',
    );
    expect(login).toContain('Mothership Code is an independent project.');
  });

  it('uses the Setup Provider control without duplicating active model details', () => {
    const subheader = source('components/layout/WorkspaceSubHeader.tsx');
    expect(subheader).toContain('Setup Provider');
    expect(subheader).toContain('aria-label="Setup provider"');
    expect(subheader).toContain('title="Setup provider"');
    expect(subheader).toContain('openProviderModal(event.currentTarget)');
    expect(subheader).toContain('@2xl/canvas:inline');
    expect(subheader).not.toContain('REASONING_EFFORT_LABELS');
    expect(subheader).not.toContain('selectedModelId?.split');
  });
});
