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

    // The shipped-PR list was removed from WorkspaceDetails; the canvas is now
    // a minimal empty state (open a folder or start a session in the project).
    const details = source('components/canvas/WorkspaceDetails.tsx');
    expect(details).not.toContain('api.workspaces.prs');
    expect(details).not.toContain('Pull Requests');
    expect(details).not.toContain('safePullRequestUrl');
    expect(details).not.toContain('formatShippedPrDate');
    expect(details).toContain('No folder open');
    expect(details).toContain('Open a folder to start working with the agent.');
    expect(details).toContain('Open folder');
    expect(details).toContain('New session');
    expect(source('lib/shipped-prs.ts')).toContain('isPullRequestUrl');
  });
});

describe('G1 MarkdownText copy UI contract', () => {
  it('renders a Copy/Copied button with cleanup and solid tokens', () => {
    // C2 cleanup: the copy control is the beUI CodeBlock's (vendored
    // components/agents/code-block.tsx) — icon-only, clipboard failure
    // surfaced, useCopy owns the copied-state timer cleanup.
    const markdown = source('components/canvas/MarkdownText.tsx');
    expect(markdown).toContain('<BeuiCodeBlock');
    const codeBlock = source('components/agents/code-block.tsx');
    expect(codeBlock).toContain('aria-label={copyFailed ? t("copyFailed") : copied ? t("copied") : t("copy")}');
    const useCopyHook = source('lib/hooks/use-copy.ts');
    expect(useCopyHook).toContain('clearTimeout(timer.current)');
    expect(useCopyHook).toContain('timer.current = setTimeout');
    expect(codeBlock).toContain(
      'focus-visible:ring-2 focus-visible:ring-ring',
    );
    expect(codeBlock).toContain('bg-muted/80');
    expect(codeBlock).toContain('font-mono');
  });
});

describe('G1 sidebar navigation contract', () => {
  it('wires the minimal rail (search palette, projects, force runs) and keeps overview mode', () => {
    const sidebar = source('components/layout/RailPanel.tsx');
    expect(sidebar).toContain('useCommandStore');
    expect(sidebar).toContain("openPalette('all')");
    expect(sidebar).toContain('IdentityTile');
    expect(sidebar).toContain("setAppMode('code')");
    expect(sidebar).toContain("openInspector('force')");
    // The old rail nav (Sessions/Chat/Forces/Automations) was removed.
    expect(sidebar).not.toContain('Automations');
    expect(sidebar).not.toContain('useInspectorStore');
    expect(sidebar).not.toContain('refreshPlan');
    expect(sidebar).not.toContain("openInspector('files')");

    const store = source('store/session-store.tsx');
    expect(store).toContain('selectSession: (sessionId: string | null) => void');
    expect(store).toContain('overviewModeRef');
    expect(store).toContain('if (overviewModeRef.current) return null;');
    expect(store).toContain('setActiveSessionId(null);');
    expect(store).toContain('lastWorkspaceIdRef.current = workspaceId');
  });
});

describe('G1 Welcome Tour wiring contract', () => {
  it('opens automatically once, persists dismissal and reopens from Settings', () => {
    const page = source('pages/WorkspacePage.tsx');
    expect(page).toContain('isWelcomeTourDismissed()');
    expect(page).toContain('WelcomeTourDialog');
    expect(page).toContain('open={tourOpen}');
    expect(page).toContain('<SettingsDialog');
    expect(page).toContain('onOpenTour={openTourFromSettings}');
    // WorkspaceDetails no longer hosts a tour opener after the UI cleanup.
    expect(page).not.toContain('openTourFromDetails');

    const settings = [
      source('components/settings/SettingsDialog.tsx'),
      source('components/settings/AppearanceSection.tsx'),
      source('components/settings/AboutSection.tsx'),
    ].join('\n');
    expect(settings).toContain('Welcome tour');
    expect(settings).toContain('onOpenTour');
    expect(settings).toContain('closeSettings();');

    const details = source('components/canvas/WorkspaceDetails.tsx');
    expect(details).not.toContain('Welcome tour');
    expect(details).not.toContain('onOpenTour');

    const tour = source('components/modals/WelcomeTourDialog.tsx');
    expect(tour).toContain('dismissWelcomeTour()');
    expect(tour).toContain('Previous');
    expect(tour).toContain('Next');
    expect(tour).toContain('Skip');
    expect(tour).toContain('Get started');
    expect(tour).toContain('Open folder');
    expect(tour).toContain('ArrowLeft');
    expect(tour).toContain('ArrowRight');
    expect(tour).toContain('useEscapeKey(open');
    expect(tour).toContain('{step + 1} / {STEPS.length}');
    expect(tour.match(/title: '/g)?.length).toBe(5);
    expect(tour).toContain('Welcome to Mothership Vibe');
    expect(tour).toContain('Connect your AI provider');
    expect(tour).toContain('Run tasks and mention files');
    expect(tour).toContain('Review changes and stay in control');
    expect(tour).toContain('Attachments, images and themes');
  });

  it('describes optional runner execution and provider data processing accurately', () => {
    const tour = source('components/modals/WelcomeTourDialog.tsx');
    expect(tour).toContain(
      'Mothership Vibe is a private AI coding workspace that runs on your computer.',
    );
    expect(tour).toContain('Your folders and API keys stay on this machine.');
    expect(tour).toContain(
      'Only the code and attachments you send are shared with the AI provider you choose.',
    );
    expect(tour).toContain(
      'When commands are allowed, they run in a separate sandbox with the limits set for this app and session.',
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
  it('captures the Settings opener and resolves surviving targets', () => {
    const details = source('components/canvas/WorkspaceDetails.tsx');
    expect(details).not.toContain('onOpenTour');

    const page = source('pages/WorkspacePage.tsx');
    expect(page).toContain('tourReturnFocusRef');
    expect(page).toContain('tourFromSettingsRef');
    expect(page).not.toContain('openTourFromDetails');
    expect(page).toContain('openTourFromSettings(trigger?: HTMLElement | null)');
    expect(page).toContain('resolveTourFocusTarget');
    expect(page).toContain('findUsableFocusTarget');
    expect(page).toContain("document.querySelector('main')");
    expect(page).toContain('resolveFocusTarget={resolveTourFocusTarget}');
  });

  it('hands Settings-triggered tours the original Settings opener without competing restoration', () => {
    const settings = source('components/settings/SettingsDialog.tsx');
    expect(settings).toContain('onOpenTour?: (trigger?: HTMLElement | null) => void');
    expect(settings).toContain('closeSettings({ restoreFocus: false })');
    expect(settings.match(/closeSettings\(\{ restoreFocus: false \}\);/g)?.length).toBe(2);
    expect(settings.match(/onOpenTour\(settingsTrigger\)/g)?.length).toBe(2);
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
    expect(page).toContain('void openFolder();');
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
