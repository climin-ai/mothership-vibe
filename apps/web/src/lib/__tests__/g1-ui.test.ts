import fs from 'node:fs';
import path from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { copyTextToClipboard } from '../clipboard';
import { formatShippedPrDate, safePullRequestUrl } from '../shipped-prs';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('G1 shipped PR helpers', () => {
  it('only allows strict GitHub pull request URLs as links', () => {
    expect(safePullRequestUrl('https://github.com/zvirox/net-watch-pro/pull/3')).toBe(
      'https://github.com/zvirox/net-watch-pro/pull/3',
    );
    expect(safePullRequestUrl('javascript:alert(1)')).toBeNull();
    expect(safePullRequestUrl('https://evil.example/o/r/pull/3')).toBeNull();
    expect(safePullRequestUrl('https://github.com/zvirox/net-watch-pro')).toBeNull();
    expect(safePullRequestUrl(null)).toBeNull();
    expect(safePullRequestUrl(undefined)).toBeNull();
  });

  it('formats a created_at timestamp and preserves an invalid value', () => {
    const formatted = formatShippedPrDate('2026-12-16T12:00:00.000Z');
    expect(formatted).toContain('Dec 16, 2026');
    expect(formatShippedPrDate('not-a-date')).toBe('not-a-date');
  });
});

describe('G1 clipboard helper', () => {
  it('uses navigator.clipboard.writeText when available', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { clipboard: { writeText } });

    await expect(copyTextToClipboard('hello')).resolves.toBe(true);
    expect(writeText).toHaveBeenCalledWith('hello');
  });

  it('returns false safely when neither clipboard nor document exists', async () => {
    vi.stubGlobal('navigator', {});
    vi.stubGlobal('document', undefined);

    await expect(copyTextToClipboard('hello')).resolves.toBe(false);
  });

  it('falls back to execCommand when the clipboard API rejects', async () => {
    const textarea = {
      value: '',
      style: {} as Record<string, string>,
      setAttribute: vi.fn(),
      select: vi.fn(),
    };
    const execCommand = vi.fn(() => true);
    const documentStub = {
      createElement: vi.fn(() => textarea),
      body: { appendChild: vi.fn(), removeChild: vi.fn() },
      execCommand,
    };
    vi.stubGlobal('navigator', {
      clipboard: { writeText: vi.fn().mockRejectedValue(new Error('denied')) },
    });
    vi.stubGlobal('document', documentStub);

    await expect(copyTextToClipboard('fallback')).resolves.toBe(true);
    expect(execCommand).toHaveBeenCalledWith('copy');
    expect(textarea.value).toBe('fallback');
    expect(documentStub.body.removeChild).toHaveBeenCalledWith(textarea);
  });
});

describe('G1 WorkspaceDetails Shipped PRs contract', () => {
  it('uses the exact GET /workspaces/:id/prs list type and safe rendering', () => {
    const api = source('lib/api.ts');
    expect(api).toContain('export interface WorkspacePullRequest');
    expect(api).toContain('pr_number: number | null');
    expect(api).toContain('title: string');
    expect(api).toContain('pr_url: string | null');
    expect(api).toContain('get<ListResponse<WorkspacePullRequest>>');
    // ShippedPullRequest remains the createPr response type.
    expect(api).toContain('export interface ShippedPullRequest');
    expect(api).toContain('branch_name: string');
    expect(api).toContain('commit_sha: string');

    const details = source('components/canvas/WorkspaceDetails.tsx');
    expect(details).toContain('api.workspaces.prs(activeWorkspaceId)');
    expect(details).toContain('let cancelled = false;');
    expect(details).toContain('if (!cancelled) setPrs(result.items)');
    expect(details).toContain('return () => {');
    expect(details).toContain('cancelled = true;');
    expect(details).toContain('safePullRequestUrl(pr.pr_url)');
    expect(details).toContain('formatShippedPrDate(pr.created_at)');
    expect(details).toContain('PR #${pr.pr_number}');
    expect(details).toContain('Pull request pending');
    expect(details).toContain('Loading pull requests…');
    expect(details).toContain('No pull requests opened from this workspace yet.');
    expect(details).toContain('role="alert"');
    expect(details).toContain('Pull Requests');
    expect(source('lib/shipped-prs.ts')).toContain('isPullRequestUrl');
  });
});

describe('G1 MarkdownText copy UI contract', () => {
  it('renders a Copy/Copied button with cleanup and solid tokens', () => {
    const markdown = source('components/canvas/MarkdownText.tsx');
    expect(markdown).toContain('aria-label="Copy code"');
    expect(markdown).toContain("copied ? 'Copied ✓' : 'Copy'");
    expect(markdown).toContain('copyTextToClipboard(code)');
    expect(markdown).toContain('clearTimeout(timerRef.current)');
    expect(markdown).toContain('timerRef.current = setTimeout');
    expect(markdown).toContain(
      'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
    );
    expect(markdown).toContain('bg-background');
    expect(markdown).toContain('border-border');
    expect(markdown).toContain('font-mono');
  });
});

describe('G1 sidebar navigation contract', () => {
  it('wires Home to overview mode and Automations to the VPS Files drawer', () => {
    const sidebar = source('components/layout/LeftSidebar.tsx');
    expect(sidebar).toContain('useInspectorStore');
    expect(sidebar).toContain('refreshPlan');
    expect(sidebar).toContain("aria-current={!activeSession ? 'page' : undefined}");
    expect(sidebar).toContain('selectSession(null)');
    expect(sidebar).toContain('closeMobileSidebar();');
    expect(sidebar).toContain('openCloneModal();');
    expect(sidebar).toContain("setDrawer('files')");

    const store = source('store/session-store.tsx');
    expect(store).toContain('selectSession: (sessionId: string | null) => void');
    expect(store).toContain('overviewModeRef');
    expect(store).toContain('if (overviewModeRef.current) return null;');
    expect(store).toContain('setActiveSessionId(null);');
    expect(store).toContain('lastWorkspaceIdRef.current = workspaceId');
  });
});

describe('G1 Welcome Tour wiring contract', () => {
  it('opens automatically once, persists dismissal and reopens from Settings/WorkspaceDetails', () => {
    const page = source('pages/WorkspacePage.tsx');
    expect(page).toContain('isWelcomeTourDismissed()');
    expect(page).toContain('WelcomeTourDialog');
    expect(page).toContain('open={tourOpen}');
    expect(page).toContain('<SettingsDialog');
    expect(page).toContain('onOpenTour={openTourFromSettings}');
    expect(page).toContain('onOpenTour={openTourFromDetails}');

    const settings = source('components/settings/SettingsDialog.tsx');
    expect(settings).toContain('Welcome Tour');
    expect(settings).toContain('onOpenTour');
    expect(settings).toContain('closeSettings();');

    const details = source('components/canvas/WorkspaceDetails.tsx');
    expect(details).toContain('Welcome Tour');
    expect(details).toContain('onOpenTour');

    const tour = source('components/modals/WelcomeTourDialog.tsx');
    expect(tour).toContain('dismissWelcomeTour()');
    expect(tour).toContain('Previous');
    expect(tour).toContain('Next');
    expect(tour).toContain('Skip');
    expect(tour).toContain('Get Started');
    expect(tour).toContain('Clone Your First Repo');
    expect(tour).toContain('ArrowLeft');
    expect(tour).toContain('ArrowRight');
    expect(tour).toContain('useEscapeKey(open');
    expect(tour).toContain('{step + 1} / {STEPS.length}');
    expect(tour.match(/title: '/g)?.length).toBe(5);
    expect(tour).toContain('Welcome to Mothership Code');
    expect(tour).toContain('Connect Your AI Provider');
    expect(tour).toContain('Run Tasks & Mention Files');
    expect(tour).toContain('Review Changes & Open Pull Requests');
    expect(tour).toContain('Attachments, Images & Themes');
  });

  it('describes optional runner execution and provider data processing accurately', () => {
    const tour = source('components/modals/WelcomeTourDialog.tsx');
    expect(tour).toContain(
      'Mothership Code is a private AI coding workspace that runs on your own server.',
    );
    expect(tour).toContain(
      'Your repositories, API keys, and GitHub access tokens stay on that server.',
    );
    expect(tour).toContain(
      'Only the code and attachments you send are shared with the AI provider you choose.',
    );
    expect(tour).toContain(
      'When commands are allowed, they run in a separate sandbox with the limits set for this server and session.',
    );
    expect(tour).not.toContain('keep your code and secrets on your own box');
    expect(tour).not.toContain('On production, shell execution is disabled by security policy');
    expect(tour).not.toContain('Shell disabled badge is honest protection');
    expect(tour).not.toContain('always available');
    expect(tour).not.toContain('host-level');
    expect(tour).not.toContain('unrestricted shell');
    expect(tour.match(/title: '/g)?.length).toBe(5);
  });
});

describe('D5 Welcome Tour focus restoration wiring', () => {
  it('captures explicit Product Tour and Settings openers and resolves surviving targets', () => {
    const details = source('components/canvas/WorkspaceDetails.tsx');
    expect(details).toContain('onOpenTour?: (trigger?: HTMLElement) => void');
    expect(
      details.match(/onClick=\{\(event\) => onOpenTour\(event\.currentTarget\)\}/g)?.length,
    ).toBe(3);

    const page = source('pages/WorkspacePage.tsx');
    expect(page).toContain('tourReturnFocusRef');
    expect(page).toContain('tourFromSettingsRef');
    expect(page).toContain('openTourFromDetails(trigger?: HTMLElement)');
    expect(page).toContain('openTourFromSettings(trigger?: HTMLElement | null)');
    expect(page).toContain('resolveTourFocusTarget');
    expect(page).toContain('findUsableFocusTarget');
    expect(page).toContain("document.getElementById('mobile-sidebar-trigger')");
    expect(page).toContain("document.querySelector('main')");
    expect(page).toContain('resolveFocusTarget={resolveTourFocusTarget}');
  });

  it('hands Settings-triggered tours the original Settings opener without competing restoration', () => {
    const settings = source('components/settings/SettingsDialog.tsx');
    expect(settings).toContain('onOpenTour?: (trigger?: HTMLElement | null) => void');
    expect(settings).toContain('closeSettings({ restoreFocus: false })');
    expect(settings.match(/onOpenTour\?\.\(settingsTrigger\)/g)?.length).toBe(2);
    expect(settings).toContain('isTabbableElement(settingsTrigger)');
    expect(settings).toContain('isTabbableElement(fallback)');
    expect(settings).toContain('settingsTrigger?.focus()');
  });

  it('uses UI SDK finalFocus, suppresses restoration when clone modal opens, and never accepts body', () => {
    const tour = source('components/modals/WelcomeTourDialog.tsx');
    expect(tour).toContain('resolveFocusTarget?: () => HTMLElement | null');
    expect(tour).toContain('suppressRestoreRef');
    expect(tour).toContain("finalFocus={suppressRestoreRef.current ? 'none' : resolveFinalFocus}");
    expect(tour).toContain('if (suppressRestoreRef.current) return null');
    expect(tour).toContain('return resolveFocusTarget?.() ?? null');
    expect(tour).toContain('onFinish?.() === true');

    const page = source('pages/WorkspacePage.tsx');
    expect(page).toContain('openCloneModal();');
    expect(page).toContain('return true;');
    expect(page).toContain('return false;');
  });

  it('uses the existing focus helpers and rejects disabled, inert, hidden or removed targets', () => {
    const focus = source('lib/focus.ts');
    expect(focus).toContain('isUsableFocusTarget');
    expect(focus).toContain('element.isConnected');
    expect(focus).toContain('isTabbableElement(element)');
    expect(focus).toContain('pickUsableFocusTarget');
    expect(focus).toContain('findUsableFocusTarget');
    expect(focus).toContain('Never returns body');
  });
});
