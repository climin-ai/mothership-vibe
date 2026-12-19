import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

/**
 * E3 — appearance tokens across every interface.
 *
 * The component layer is the one place the theme contract can quietly rot: a
 * generated primitive carries a translucent fill or a 30%-alpha focus ring, and
 * nothing fails until someone looks at a screenshot. These tests read the real
 * component sources and pin the rules, so the defect cannot come back.
 */

const srcRoot = path.resolve(import.meta.dirname, '../..');

function readAll(dir: string): Array<{ file: string; code: string }> {
  const entries = fs.readdirSync(path.join(srcRoot, dir), { withFileTypes: true });
  const files: Array<{ file: string; code: string }> = [];

  for (const entry of entries) {
    const relative = path.posix.join(dir, entry.name);

    if (entry.isDirectory()) {
      files.push(...readAll(relative));
      continue;
    }

    if (entry.name.endsWith('.tsx') || entry.name.endsWith('.ts')) {
      files.push({ file: relative, code: fs.readFileSync(path.join(srcRoot, relative), 'utf8') });
    }
  }

  return files;
}

const uiFiles = readAll('components/ui');
const componentFiles = [...readAll('components'), ...readAll('pages')];

/** Every file that renders application chrome. */
const allFiles = componentFiles;

/** Class strings that must never come back. */
const FORBIDDEN: Array<{ pattern: RegExp; why: string }> = [
  { pattern: /backdrop-blur/, why: 'glassmorphism is forbidden (DESIGN.md §1)' },
  { pattern: /backdrop-saturate/, why: 'glassmorphism is forbidden (DESIGN.md §1)' },
  { pattern: /bg-popover\/\d/, why: 'popover surfaces must be opaque' },
  { pattern: /ring-ring\/\d/, why: 'focus rings must be full-opacity --ring' },
  { pattern: /ring-foreground\/\d/, why: 'hairlines must use --border, not a tint' },
  { pattern: /bg-primary\/\d/, why: 'primary fills must be solid' },
  { pattern: /bg-destructive\/\d/, why: 'destructive fills must be the error tokens' },
  { pattern: /bg-input\/\d/, why: 'inputs must use the solid boundary and a solid surface' },
  { pattern: /\btext-white\b/, why: 'use the primary-foreground token' },
  // E3-R4: no opacity modifier on a semantic class, and no colour mixing.
  { pattern: /bg-secondary\/\d/, why: 'secondary fills must be solid' },
  { pattern: /bg-error-border\/\d/, why: 'error fills must be solid' },
  { pattern: /text-destructive\/\d/, why: 'destructive text must be a solid token' },
  { pattern: /color-mix\(/, why: 'colour mixing is not an approved token' },
];

describe('E3 component token migration', () => {
  it('has no translucent surfaces, blur or tinted focus rings', () => {
    for (const { file, code } of allFiles) {
      for (const { pattern, why } of FORBIDDEN) {
        expect(pattern.test(code), `${file}: ${why} (${pattern})`).toBe(false);
      }
    }
  });

  it('gives focus a visible 2px outline instead of suppressing it', () => {
    const interactive = ['button.tsx', 'badge.tsx', 'input.tsx', 'textarea.tsx', 'toast.tsx'];

    for (const name of interactive) {
      const file = uiFiles.find((entry) => entry.file.endsWith(`/${name}`));
      expect(file, name).toBeDefined();

      const code = file!.code;
      // DESIGN.md §7: 2px ring, 2px offset, --ring.
      expect(code, name).toContain('focus-visible:outline-2');
      expect(code, name).toContain('focus-visible:outline-offset-2');
      expect(code, name).toContain('focus-visible:outline-ring');
      // `outline-none` would cancel the global focus rule.
      expect(/\boutline-none\b/.test(code.replace(/aria-invalid[^']*/g, '')), name).toBe(false);
    }
  });

  it('gives inputs and textareas a solid boundary and a solid surface', () => {
    for (const name of ['input.tsx', 'textarea.tsx']) {
      const file = uiFiles.find((entry) => entry.file.endsWith(`/${name}`));
      expect(file, name).toBeDefined();

      expect(file!.code, name).toContain('border-border-strong');
      expect(file!.code, name).toContain('bg-background');
      expect(file!.code, name).not.toContain('border-transparent');
    }
  });

  it('keeps the destructive and error families on their semantic tokens', () => {
    const button = uiFiles.find((entry) => entry.file.endsWith('/button.tsx'))!.code;
    const badge = uiFiles.find((entry) => entry.file.endsWith('/badge.tsx'))!.code;

    expect(button).toContain('bg-error-bg');
    expect(button).toContain('text-error-text');
    expect(badge).toContain('bg-error-bg');
    expect(badge).toContain('text-error-text');
  });

  it('keeps primary fills solid and hover on the brand hover token', () => {
    const button = uiFiles.find((entry) => entry.file.endsWith('/button.tsx'))!.code;

    expect(button).toContain('bg-primary text-primary-foreground hover:bg-primary-hover');
  });

  it('uses the primary foreground token on the cherry send and PR buttons', () => {
    for (const relative of [
      'components/composer/FloatingComposer.tsx',
      'components/canvas/DiffViewerCard.tsx',
      'components/modals/ModelProviderModal.tsx',
    ]) {
      const code = allFiles.find((entry) => entry.file === relative)!.code;
      expect(code, relative).toContain('text-primary-foreground');
    }
  });

  it('never uses the decorative text token for meaningful labels', () => {
    // `--text-muted` is decorative only (DESIGN.md §2.7). A disabled control, a
    // field hint and a permission description all carry information.
    const checks: Array<[string, RegExp]> = [
      ['components/layout/LeftSidebar.tsx', /disabled:text-muted-foreground/],
      ['components/modals/ModelProviderModal.tsx', /disabled:text-muted-foreground/],
      [
        'components/modals/CloneRepoModal.tsx'.replace('modals', 'modals'),
        /text-muted-foreground">\(optional\)/,
      ],
      ['components/composer/PermissionSelector.tsx', /leading-4 text-muted-foreground/],
    ];

    for (const [relative, pattern] of checks) {
      const code = allFiles.find((entry) => entry.file === relative)?.code;
      expect(code, relative).toBeDefined();
      expect(pattern.test(code!), relative).toBe(true);
    }
  });

  it('keeps drawers and dialogs inside the viewport', () => {
    const drawer = allFiles.find((entry) => entry.file.endsWith('SlideOverDrawer.tsx'))!.code;
    expect(drawer).toContain('max-lg:w-[calc(100vw-1rem)]');

    const provider = allFiles.find((entry) => entry.file.endsWith('ModelProviderModal.tsx'))!.code;
    expect(provider).toContain('w-[calc(100%-2rem)]');
  });

  it('scrolls wide content inside its own container', () => {
    const diff = allFiles.find((entry) => entry.file.endsWith('DiffViewerCard.tsx'))!.code;
    const tool = allFiles.find((entry) => entry.file.endsWith('ToolCallCard.tsx'))!.code;

    // Diff and shell output scroll horizontally without widening the page.
    expect(diff).toContain('overflow-auto');
    expect(tool).toContain('overflow-auto');
  });
});

describe('E3 focus indicator contract', () => {
  const css = fs.readFileSync(path.join(srcRoot, 'index.css'), 'utf8');

  it('declares the focus ring as longhands in the utilities layer', () => {
    // The shorthand with a `var()` colour was dropped by the minifier, leaving
    // the browser's default ring in `currentColor`.
    const utilities = css.slice(css.indexOf('@layer utilities'));

    expect(utilities).toContain(':focus-visible {');
    expect(utilities).toContain('outline-width: 2px;');
    expect(utilities).toContain('outline-style: solid;');
    expect(utilities).toContain('outline-color: var(--ring);');
    expect(utilities).toContain('outline-offset: 2px;');
    expect(utilities).not.toContain('outline: 2px solid var(--ring)');
  });

  it('pins the outline colour on every element', () => {
    // A component that sets only width/style must not fall back to currentColor.
    expect(css).toMatch(/\*\s*\{[^}]*outline-color:\s*var\(--ring\)/s);
  });
});

describe('E3 responsive layout contract', () => {
  it('turns the sidebar into an off-canvas drawer below lg', () => {
    const sidebar = allFiles.find((entry) => entry.file.endsWith('LeftSidebar.tsx'))!.code;

    expect(sidebar).toContain('max-lg:fixed');
    expect(sidebar).toContain('max-lg:start-0');
    expect(sidebar).toContain('max-lg:max-w-[85vw]');
    // Off-canvas until opened, and the desktop collapse is preserved.
    expect(sidebar).toContain('max-lg:-translate-x-full');
    expect(sidebar).toContain('max-lg:translate-x-0');
    expect(sidebar).toContain("sidebarCollapsed ? 'lg:hidden' : ''");
    // A dismissible backdrop covers the canvas while it is open.
    expect(sidebar).toContain('aria-label="Close sidebar"');
  });

  it('exposes a mobile sidebar control and keeps the desktop collapse', () => {
    const bar = allFiles.find((entry) => entry.file.endsWith('TopWorkspaceBar.tsx'))!.code;

    expect(bar).toContain("'Open sidebar'");
    expect(bar).toContain('className="lg:hidden"');
    expect(bar).toContain('className="hidden lg:inline-flex"');
    // The bar clips its own overflow so the tab strip cannot widen the page.
    expect(bar).toContain('overflow-hidden');
  });

  it('wraps the composer toolbar instead of clipping it', () => {
    const composer = allFiles.find((entry) => entry.file.endsWith('FloatingComposer.tsx'))!.code;

    expect(composer).toContain('flex-wrap items-center');
  });
});

describe('F5 composer attachment contract', () => {
  const file = (relative: string) => allFiles.find((entry) => entry.file === relative)?.code ?? '';

  it('discloses what is sent to the provider in neutral tokens', () => {
    const bar = file('components/composer/AttachmentBar.tsx');
    expect(bar).toContain('Attachments go to your AI provider.');
    expect(bar).toContain('Text is trimmed to fit the context limit');
    expect(bar).toContain('resized and sent only if the selected model can read images');
    expect(bar).toContain('text-start text-micro text-muted-foreground');
  });

  it('renders the attachment bar with approved solid tokens only', () => {
    const bar = file('components/composer/AttachmentBar.tsx');
    expect(bar).not.toBe('');
    // No blur, glow, translucency or suppressed focus.
    expect(bar).not.toMatch(/backdrop-blur|shadow-|\/\d{1,2}\b|outline-none/);
    // The documented tokens for chips, progress and errors.
    expect(bar).toContain('bg-muted');
    expect(bar).toContain('bg-error-bg');
    expect(bar).toContain('border-error-border');
    expect(bar).toContain('text-error-text');
    expect(bar).toContain('bg-primary');
    expect(bar).toContain('bg-border');
    // 40px image thumbnail and the documented focus ring.
    expect(bar).toContain('h-10 w-10');
    expect(bar).toContain(
      'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
    );
    // Accessible roles and labels.
    expect(bar).toContain('role="alert"');
    expect(bar).toContain('aria-live="polite"');
    expect(bar).toContain('role="progressbar"');
    expect(bar).toContain('aria-label={`Remove ${name}`}');
    expect(bar).toContain('Retry');
    expect(bar).toContain('Processing…');
  });

  it('wires the picker, drag-and-drop and paste into the composer', () => {
    const composer = file('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('aria-label="Attach files"');
    expect(composer).toContain('type="file"');
    expect(composer).toContain('multiple');
    expect(composer).toContain('accept={ATTACHMENT_ACCEPT}');
    // Reset after selection so picking the same file again works.
    expect(composer).toContain("event.target.value = ''");
    // Drag handlers + the solid hint.
    expect(composer).toContain('onDragEnter={handleDragEnter}');
    expect(composer).toContain('onDragOver={handleDragOver}');
    expect(composer).toContain('onDragLeave={handleDragLeave}');
    expect(composer).toContain('onDrop={handleDrop}');
    expect(composer).toContain('Drop to attach');
    expect(composer).toContain("dragging && 'border-ring'");
    // Paste on the textarea.
    expect(composer).toContain('onPaste={handlePaste}');
    expect(composer).toContain("item.type.startsWith('image/')");
    // Send is blocked while an attachment is pending.
    expect(composer).toContain('attachmentsBlockReason(drafts)');
    expect(composer).toContain('!attachmentBlock');
    // F5-R1: Send is enabled only by a READY draft, never by an error chip.
    expect(composer).toContain('hasReadyAttachments(drafts)');
    expect(composer).not.toContain('drafts.length > 0 && !attachmentBlock');
  });

  it('isolates drafts per session and sends data-attachment parts', () => {
    const workspace = file('components/canvas/AgentWorkspace.tsx');
    // Session switch aborts in-flight uploads and clears drafts.
    expect(workspace).toContain('clearDrafts');
    expect(workspace).toContain('draft.abort?.()');
    expect(workspace).toContain('}, [activeSession?.id, clearDrafts]);');
    // Send builds the parts from ready drafts only.
    expect(workspace).toContain('readyAttachmentParts(draftsRef.current)');
    expect(workspace).toContain('sendMessage({ parts } as never)');
    expect(workspace).toContain('attachmentPending');
  });
});

describe('F6 persistent attachment cards contract', () => {
  const file = (relative: string) => allFiles.find((entry) => entry.file === relative)?.code ?? '';

  it('renders an inert feed card on solid tokens only', () => {
    const card = file('components/canvas/AttachmentCard.tsx');
    expect(card).not.toBe('');
    // DESIGN.md §5.7: solid tokens, no blur/translucency, no suppressed focus.
    expect(card).not.toMatch(/backdrop-blur|shadow-|\/\d{1,2}\b|outline-none/);
    expect(card).toContain('bg-card');
    expect(card).toContain('border-border');
    expect(card).toContain('rounded-lg');
    // Inert: never cherry or royal classes on a feed attachment card.
    expect(card).not.toMatch(/(?:bg|text|border)-(?:cherry|royal)/);
    // The unavailable fallback keeps the card in place with no preview.
    expect(card).toContain('Attachment unavailable');
    expect(card).toContain('data-state');
    // Authorized preview + download from the same-origin raw endpoint.
    expect(card).toContain('attachmentPreviewUrl');
    expect(card).toContain('onError={() => setPreviewFailed(true)}');
    expect(card).toContain('Download');
    expect(card).toContain('max-h-48');
    expect(card).toContain('Shortened for the model');
    expect(card).toContain(
      'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
    );
  });

  it('renders attachment parts in the feed', () => {
    const feed = file('components/canvas/AgentFeed.tsx');
    expect(feed).toContain("part.type === 'data-attachment'");
    expect(feed).toContain('AttachmentCard');
    expect(feed).toContain('attachments = []');
  });

  it('lists session attachments in the Files drawer, separate from Git files', () => {
    const drawer = file('components/drawers/VpsFilesDrawer.tsx');
    expect(drawer).toContain('label-micro">Attachments');
    expect(drawer).toContain('No attachments in this session');
    expect(drawer).toContain('attachmentPreviewUrl');
    expect(drawer).toContain('border border-border bg-card');
    expect(drawer).toContain("attachment.status === 'ready'");
    // Loaded from the active session and reset on a session change.
    expect(drawer).toContain('api.sessions.get(sessionId)');
    expect(drawer).toContain('setAttachments([])');
    expect(drawer).not.toMatch(/(?:bg|text|border)-(?:cherry)/);
  });
});

describe('E3 review corrections', () => {
  const file = (relative: string) => allFiles.find((entry) => entry.file === relative)?.code ?? '';

  it('R1 — closes the drawer on selection, creation and Escape', () => {
    const sidebar = file('components/layout/LeftSidebar.tsx');

    // Every action that changes the operator's context dismisses the drawer.
    expect(sidebar.match(/closeDrawerAnd\(/g)?.length ?? 0).toBeGreaterThanOrEqual(3);
    // The drawer carries its own close control, reachable when it covers the bar.
    expect(sidebar).toContain('aria-label="Close sidebar"');
    expect(sidebar).toContain('lg:hidden');
    // Escape restores focus to the trigger, which the bar carries.
    expect(sidebar).toContain("getElementById('mobile-sidebar-trigger')");
    expect(sidebar).toMatch(/useEscapeKey\(\s*mobileSidebarOpen/);
  });

  it('R1 — keeps the off-screen drawer out of the tab order and the tree', () => {
    const sidebar = file('components/layout/LeftSidebar.tsx');
    // `visibility: hidden` removes it from both the tab order and the a11y tree.
    expect(sidebar).toContain('max-lg:invisible');
    expect(sidebar).toContain('max-lg:visible');
    // Desktop still shows the column, and the modal semantics are only for the overlay.
    expect(sidebar).toContain("sidebarCollapsed ? 'lg:hidden' : ''");
    expect(sidebar).toContain("mobileSidebarOpen ? 'dialog' : undefined");
    expect(sidebar).toContain('aria-modal={mobileSidebarOpen ? true : undefined}');
  });

  it('R1 — names the trigger so focus has a target', () => {
    const bar = file('components/layout/TopWorkspaceBar.tsx');
    expect(bar).toContain('id="mobile-sidebar-trigger"');
    expect(bar).toContain('aria-controls="mobile-sidebar"');
  });

  it('R2 — stacks the provider modal and bounds its height', () => {
    const modal = file('components/modals/ModelProviderModal.tsx');

    expect(modal).toContain('max-h-[90dvh]');
    expect(modal).toContain('flex-col sm:flex-row');
    expect(modal).toContain(
      'w-full border-t border-border px-3 py-3 sm:w-[208px] sm:shrink-0 sm:border-t-0 sm:border-s',
    );
    // The raw inputs adopt the boundary token and a solid surface.
    expect(modal).not.toContain('border-muted-foreground bg-background');
    expect(modal.match(/border-border-strong bg-background/g)?.length ?? 0).toBeGreaterThanOrEqual(
      2,
    );
  });

  it('R2 — keeps the clone modal scrollable and dismissible', () => {
    const modal = file('components/modals/CloneRepoModal.tsx');
    expect(modal).toContain('max-h-[90dvh]');
    expect(modal).toContain('overflow-y-auto');
  });

  it('R3 — pins Clone Repo outside the scrolling tab strip', () => {
    const bar = file('components/layout/TopWorkspaceBar.tsx');
    const jsx = bar.slice(bar.indexOf('return ('));
    const navEnd = jsx.indexOf('</nav>');
    const nav = jsx.slice(0, navEnd);

    // The clone control is no longer inside the scrolling nav.
    expect(nav).not.toContain('openCloneModal');
    expect(jsx.slice(navEnd)).toContain('openCloneModal');
    expect(bar).toContain('className="shrink-0"');
    expect(bar).toContain('max-sm:sr-only');
  });

  it('R3 — uses dynamic viewport height and safe areas', () => {
    expect(file('pages/WorkspacePage.tsx')).toContain('h-dvh');
    expect(file('pages/WorkspacePage.tsx')).toContain('pb-[env(safe-area-inset-bottom)]');
    expect(file('components/composer/FloatingComposer.tsx')).toContain(
      'pb-[max(1rem,env(safe-area-inset-bottom))]',
    );
    expect(file('components/drawers/SlideOverDrawer.tsx')).toContain(
      'max-lg:pb-[env(safe-area-inset-bottom)]',
    );
    expect(file('components/layout/LeftSidebar.tsx')).toContain(
      'max-lg:ps-[env(safe-area-inset-left)]',
    );
  });

  it('R4 — keeps the raw message log roles neutral', () => {
    const drawer = file('components/drawers/ContextDrawer.tsx');
    expect(drawer).toContain("message.role === 'assistant'");
    expect(drawer).toContain('font-medium text-foreground');
    expect(drawer).toContain('text-muted-foreground');
    expect(drawer).not.toContain('text-primary-text');
    expect(drawer).not.toContain('text-primary-text');
  });

  it('R4 — gives the destructive confirm a distinct hover', () => {
    expect(file('components/layout/WorkspaceSubHeader.tsx')).toContain('hover:bg-error-border');
  });

  it('R4 — uses the boundary token on the raw inputs in the diff card', () => {
    const diff = file('components/canvas/DiffViewerCard.tsx');
    expect(diff.match(/border-border-strong bg-background/g)?.length ?? 0).toBeGreaterThanOrEqual(3);
    expect(diff).not.toContain('border-muted-foreground bg-background');
  });
});

describe('E3 RTL and layout hygiene', () => {
  it('uses logical properties instead of physical ones', () => {
    // DESIGN.md §8. `left-1/2`-style centring pairs are direction-neutral.
    const physical = /\b(?:ml|mr|pl|pr|text-left|text-right)-[a-z0-9[]/;

    for (const { file, code } of allFiles) {
      const offending = code
        .split('\n')
        .filter((line) => physical.test(line))
        .filter((line) => !line.includes('left-1/2') && !line.includes('right-1/2'));

      expect(offending, `${file}: ${offending.join(' | ')}`).toEqual([]);
    }
  });
});

describe('R2 provider, plan, markdown, PAT and ship contracts', () => {
  const file = (relative: string) => allFiles.find((entry) => entry.file === relative)?.code ?? '';
  const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

  it('locks unconfigured provider models while keeping provider headers clickable', () => {
    const modal = file('components/modals/ModelProviderModal.tsx');
    expect(modal).toContain('persistSelection');
    expect(modal).toContain('canUseModelSelection');
    expect(modal).toContain('PROVIDER_KEY_LOCK_NOTE');
    expect(modal).toContain('disabled={locked}');
    expect(modal).toContain('disabled:text-muted-foreground');
    expect(modal).toContain('savingSelection');
    expect(modal).toContain('role="alert"');
    expect(modal).toContain('aria-pressed={draftProviderId === provider.id}');
    expect(modal).toContain('defaultDraftModelForProvider');

    const selection = source('lib/model-selection.ts');
    expect(selection).toContain('Add an API key below to load models');
    expect(selection).toContain('default_model: input.modelId');
    expect(selection).toContain('is_default: true');
    expect(selection).toContain('provider_id: input.providerId');
    expect(selection).toContain('model_id: input.modelId');
    expect(selection).toContain('reasoning_effort: input.reasoningEffort');

    const store = source('store/session-store.tsx');
    expect(store).toContain('persistModelSelection(api');
    expect(store).toContain('await Promise.all([refreshProviders(), refreshSessions()])');
    expect(store).toContain('throw caught');

    const composer = file('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('providerNeedsKey');
    expect(composer).toContain('Add API key');
    expect(file('components/canvas/AgentWorkspace.tsx')).toContain('isProviderKeyMissing');
  });

  it('distinguishes an empty PLAN.md from a missing one and advertises /next only for runnable slices', () => {
    const drawer = file('components/drawers/VpsFilesDrawer.tsx');
    expect(drawer).toContain('PLAN.md exists, but has no - [ ] **Task** items for /next.');
    expect(drawer).toContain("file.path === 'PLAN.md'");
    expect(file('components/canvas/WorkspaceDetails.tsx')).toContain('plan?.has_plan_md');
  });

  it('renders safe markdown without raw HTML and scrolls wide blocks internally', () => {
    const markdown = file('components/canvas/MarkdownText.tsx');
    expect(markdown).not.toContain('dangerouslySetInnerHTML');
    expect(markdown).toContain('overflow-x-auto');
    expect(markdown).toContain('bg-background');
    expect(markdown).toContain('border-border');
    expect(markdown).toContain('font-mono');
    expect(markdown).toContain('text-start');
    expect(file('components/canvas/AgentFeed.tsx')).toContain('MarkdownText');
    expect(file('components/canvas/AgentFeed.tsx')).toContain('visibleFeedMessages');
  });

  it('collapses the diff card after shipping and offers inline PAT update with approved tokens', () => {
    const diff = file('components/canvas/DiffViewerCard.tsx');
    expect(diff).toContain('showShippedSummary');
    expect(diff).toContain('aria-label="Pull request shipped"');
    expect(diff).toContain('PR #{shipped.number} Opened ✓');
    expect(diff).toContain('shouldClearShipped');

    const details = file('components/canvas/WorkspaceDetails.tsx');
    expect(details).toContain('api.workspaces.update(activeWorkspace.id, { github_pat: trimmed })');
    expect(details).toContain('border-border-strong bg-background');
    expect(details).toContain(
      'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
    );
    expect(details).toContain('role="alert"');
    expect(details).toContain('Replace token');
    expect(details).toContain('Add token');
    expect(details).toContain('type="password"');
    expect(details).toContain('autoComplete="off"');
    expect(details).toContain('await refresh()');
    // Never echo a stored PAT into the form.
    expect(details).not.toContain('activeWorkspace.github_pat');
  });
});

describe('G1 welcome tour and navigation appearance contract', () => {
  const file = (relative: string) => allFiles.find((entry) => entry.file === relative)?.code ?? '';
  const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

  it('keeps WelcomeTourDialog viewport-bounded, solid and keyboard accessible', () => {
    const tour = file('components/modals/WelcomeTourDialog.tsx');
    expect(tour).not.toBe('');
    expect(tour).toContain('max-h-[90dvh]');
    expect(tour).toContain('w-[calc(100%-2rem)]');
    expect(tour).toContain('max-w-2xl');
    expect(tour).toContain('h-[190px]');
    expect(tour).toContain('sm:h-[220px]');
    expect(tour).toContain('sm:w-[250px]');
    expect(tour).toContain('overflow-y-auto');
    expect(tour).toContain('focus-visible:outline-2');
    expect(tour).toContain('focus-visible:outline-offset-2');
    expect(tour).toContain('focus-visible:outline-ring');
    expect(tour).not.toMatch(/backdrop-blur|shadow-|opacity-|outline-none|\/\d{1,2}\b/);
    expect(tour).toContain('bg-primary');
    expect(tour).toContain('text-primary-foreground');
    expect(tour).toContain('border-border');
    expect(tour).toContain('text-start');
  });

  it('gives each welcome tour card its own solid-token animated SVG graphic', () => {
    const tour = file('components/modals/WelcomeTourDialog.tsx');
    const css = fs.readFileSync(path.join(srcRoot, 'index.css'), 'utf8');
    expect(tour).toContain('data-tour-graphic={step}');
    expect(tour).toContain('className="tour-motion h-full w-full"');
    expect(tour.match(/<svg/g)?.length).toBe(5);
    expect(tour).toContain('Graphic: WelcomeGraphic');
    expect(tour).toContain('Graphic: ProviderGraphic');
    expect(tour).toContain('Graphic: TasksGraphic');
    expect(tour).toContain('Graphic: ReviewGraphic');
    expect(tour).toContain('Graphic: AttachmentsGraphic');
    expect(tour).not.toMatch(/<linearGradient|<radialGradient|<filter|backdrop-blur/);
    expect(css).toContain('@keyframes tour-spin');
    expect(css).toContain('@keyframes tour-pulse');
    expect(css).toContain('@keyframes tour-flow');
    expect(css).toContain('.tour-motion,');
    expect(css).toContain('--dur-tour-pulse');
  });

  it('keeps the new helpers and copy control within the solid token contract', () => {
    const markdown = file('components/canvas/MarkdownText.tsx');
    expect(markdown).toContain('aria-label="Copy code"');
    expect(markdown).toContain('Copied ✓');
    expect(markdown).toContain('bg-card');
    expect(markdown).toContain('text-muted-foreground');
    expect(markdown).not.toMatch(/backdrop-blur|shadow-|outline-none|\/\d{1,2}\b/);

    const details = file('components/canvas/WorkspaceDetails.tsx');
    expect(details).toContain('Pull Requests');
    expect(details).toContain('border border-border bg-card');
    expect(details).toContain('text-success-text');

    const sidebar = file('components/layout/LeftSidebar.tsx');
    expect(sidebar).toContain('aria-current={!activeSession ?');
    expect(sidebar).toContain('focus-visible:outline-2');
    expect(sidebar).toContain("setDrawer('files')");

    expect(source('lib/welcome-tour.ts')).toContain('mothership.tour.dismissed');
    expect(source('lib/shipped-prs.ts')).toContain('isPullRequestUrl');
  });
});

describe('G2/G3 composer, provider and compact appearance contract', () => {
  const file = (relative: string) => allFiles.find((entry) => entry.file === relative)?.code ?? '';

  it('keeps composer popovers solid, logical and keyboard accessible', () => {
    const composer = file('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('bg-popover');
    expect(composer).toContain('border-border');
    expect(composer).toContain('role="listbox"');
    expect(composer).toContain('focus-visible:outline-2');
    expect(composer).toContain('shellStateFromCapability');
    expect(composer).toContain('shell.hint');
    expect(composer).not.toMatch(/backdrop-blur|outline-none|\/\d{1,2}\b/);
  });

  it('keeps the Add Provider form and Vision badge on solid tokens', () => {
    const modal = file('components/modals/ModelProviderModal.tsx');
    expect(modal).toContain('+ Add Provider');
    expect(modal).toMatch(/>\s*Images\s*</);
    expect(modal).toContain('border-border-strong bg-background');
    expect(modal).toContain(
      'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
    );
    expect(modal).toContain('max-h-[90dvh]');
    expect(modal).toContain('role="alert"');
    expect(modal).not.toMatch(/backdrop-blur|opacity-|outline-none/);
  });

  it('keeps the ContextDrawer Compact action on solid tokens with a focus ring', () => {
    const drawer = file('components/drawers/ContextDrawer.tsx');
    expect(drawer).toContain('Summarize');
    expect(drawer).toContain('Summarizing…');
    expect(drawer).toContain('border-muted-foreground bg-muted');
    expect(drawer).toContain('focus-visible:outline-2');
    expect(drawer).not.toMatch(/backdrop-blur|outline-none|\/\d{1,2}\b/);
  });
});

describe('G4 live model discovery and filter appearance contract', () => {
  const file = (relative: string) => allFiles.find((entry) => entry.file === relative)?.code ?? '';
  const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

  it('adds All/Free/Paid filters, Refresh and unconfigured-provider collapse on solid tokens', () => {
    const modal = file('components/modals/ModelProviderModal.tsx');
    expect(modal).toContain('role="group"');
    expect(modal).toContain('aria-label="Filter models by pricing"');
    expect(modal).toContain('aria-pressed={pricingFilter === filter}');
    expect(modal).toContain("filter === 'all' ? 'All' : filter === 'free' ? 'Free' : 'Paid'");
    expect(modal).toContain('counts[filter]');
    expect(modal).toContain('Refresh');
    expect(modal).toContain('Refresh');
    expect(modal).toContain('api.providers.models(providerId)');
    expect(modal).toContain('PROVIDER_KEY_LOCK_NOTE');
    expect(modal).toContain('meta?.warning');
    expect(modal).toContain('context_limit');
    expect(modal).toContain('Free');
    expect(modal).toContain('Paid');
    expect(modal).toContain('border-border-strong bg-background');
    expect(modal).toContain(
      'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
    );
    expect(modal).toContain('max-h-[90dvh]');
    expect(modal).not.toMatch(/backdrop-blur|opacity-|outline-none/);

    expect(source('lib/model-selection.ts')).toContain('Add an API key below to load models');
    expect(source('lib/model-filters.ts')).toContain("PricingFilter = 'all' | 'free' | 'paid'");
    expect(source('lib/model-filters.ts')).toContain('countModelsByPricing');
  });
});
