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
// Vendored beUI components (components/agents, components/motion) keep their
// upstream styling — upstream utility composition (translucent glass layers,
// physical spacing helpers) is reviewed upstream, not by this contract.
const VENDORED = ['components/agents/', 'components/motion/'];
const componentFiles = [...readAll('components'), ...readAll('pages')].filter(
  (entry) => !VENDORED.some((prefix) => entry.file.startsWith(prefix)),
);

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
    // DESIGN.md §8.3: `backdrop-blur` is allowed only on the floating command
    // palette overlay (`bg-overlay-surface`), never on in-flow surfaces.
    const blurAllowed = new Set(['components/command/CommandPalette.tsx']);

    for (const { file, code } of allFiles) {
      for (const { pattern, why } of FORBIDDEN) {
        if (pattern.source === 'backdrop-blur' && blurAllowed.has(file)) continue;
        expect(pattern.test(code), `${file}: ${why} (${pattern})`).toBe(false);
      }
    }

    const palette = allFiles.find(
      (entry) => entry.file === 'components/command/CommandPalette.tsx',
    )!.code;
    expect(palette).toContain('bg-overlay-surface');
    expect(palette).toContain('backdrop-blur-xl');
    expect(palette).toContain('shadow-palette shadow-highlight');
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
    const composer = allFiles.find(
      (entry) => entry.file === 'components/composer/FloatingComposer.tsx',
    )!.code;
    expect(composer).toContain('text-primary-foreground');
    // The modal and PR actions use the shared Button primitive, which carries
    // the primary foreground token in ui/button.tsx.
    for (const relative of [
      'components/canvas/DiffViewerCard.tsx',
      'components/modals/ModelProviderModal.tsx',
    ]) {
      const code = allFiles.find((entry) => entry.file === relative)!.code;
      expect(code, relative).toContain('<Button');
    }
  });

  it('never uses the decorative text token for meaningful labels', () => {
    // `--text-muted` is decorative only (DESIGN.md §2.7). A disabled control, a
    // field hint and a permission description all carry information.
    const checks: Array<[string, RegExp]> = [
      ['components/layout/RailPanel.tsx', /disabled:text-muted-foreground/],
      ['components/modals/ModelProviderModal.tsx', /disabled:text-muted-foreground/],
      ['components/composer/PermissionSelector.tsx', /leading-4 text-muted-foreground/],
    ];

    for (const [relative, pattern] of checks) {
      const code = allFiles.find((entry) => entry.file === relative)?.code;
      expect(code, relative).toBeDefined();
      expect(pattern.test(code!), relative).toBe(true);
    }
  });

  it('keeps the palette, inspector and dialogs inside the viewport', () => {
    const palette = allFiles.find((entry) => entry.file.endsWith('CommandPalette.tsx'))!.code;
    expect(palette).toContain('max-w-160');
    expect(palette).toContain('pt-22');
    expect(palette).toContain('max-h-[min(520px,calc(100dvh-112px))]');

    const inspector = allFiles.find((entry) => entry.file.endsWith('Inspector.tsx'))!.code;
    expect(inspector).toContain('max-xl:absolute max-xl:inset-y-0 max-xl:end-0 max-xl:z-30');

    const provider = allFiles.find((entry) => entry.file.endsWith('ModelProviderModal.tsx'))!.code;
    expect(provider).toContain('w-[calc(100%-2rem)]');
  });

  it('scrolls wide content inside its own container', () => {
    // C2 wiring: DiffViewerCard and TurnDiffCard render the beUI FileDiff,
    // whose viewport scrolls (vendored file, read directly).
    const diffCard = allFiles.find((entry) => entry.file.endsWith('DiffViewerCard.tsx'))!.code;
    const fileDiff = fs.readFileSync(
      path.join(srcRoot, 'components/agents/file-diff.tsx'),
      'utf8',
    );
    const tool = fs.readFileSync(
      path.join(srcRoot, 'components/agents/tool-result.tsx'),
      'utf8',
    );

    expect(diffCard).toContain('<FileDiff');
    // Diff and shell output scroll without widening the page.
    expect(fileDiff).toContain('overflow-auto');
    expect(tool).toContain('overflow-y-auto');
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
  it('collapses the rail panel to the 56px icon rail', () => {
    const rail = allFiles.find((entry) => entry.file.endsWith('RailPanel.tsx'))!.code;

    expect(rail).toContain('data-rail="expanded"');
    expect(rail).toContain('data-rail="collapsed"');
    expect(rail).toContain('w-14');
    expect(rail).toContain('aria-label="Collapse sidebar"');
    expect(rail).toContain('aria-label="Expand sidebar"');
    expect(rail).toContain('title="Expand sidebar (Ctrl B)"');
    expect(rail).toContain('bg-sidebar');
    // Flat hairline shell: the rail is separated by a border, not a floating card.
    expect(rail).toContain('border-e border-border bg-sidebar');
  });

  it('gives the main header drag region and window controls', () => {
    const header = allFiles.find((entry) => entry.file.endsWith('MainHeader.tsx'))!.code;

    expect(header).toContain('data-tauri-drag-region');
    expect(header).toContain('aria-label="Minimize window"');
    expect(header).toContain("aria-label={maximized ? 'Restore window' : 'Maximize window'}");
    expect(header).toContain('aria-label="Close window"');
    expect(header).toContain('hover:bg-destructive-fill hover:text-primary-foreground');
    // Compact square window controls (32px hit area, 2px gap).
    expect(header).toContain('h-8 w-8');
    expect(header).toContain('gap-0.5');
    expect(header).not.toContain('h-10 w-10 items-center justify-center');
    // The header clips its own overflow so the cluster cannot widen the page.
    expect(header).toContain('overflow-hidden');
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
    expect(card).toContain('onError={() => setImgFailed(true)}');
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

  it('lists session attachments in the Files panel, separate from Git files', () => {
    const drawer = file('components/inspector/FilesPanel.tsx');
    expect(drawer).toContain('>Attachments</p>');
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

  it('R1 — the rail exposes accessible nav, search and palette controls', () => {
    const rail = file('components/layout/RailPanel.tsx');
    expect(rail).toContain('aria-label="Navigation"');
    expect(rail).toContain('aria-label="Search"');
    expect(rail).toContain("openPalette('all')");
    expect(rail).toContain('aria-label="Open folder"');
    expect(rail).toContain('aria-label="Settings"');
    expect(rail).toContain("aria-label={primaryIsSession ? 'New session' : 'New chat'}");
    // The old rail workspace switcher, sessions search and mode nav are gone.
    expect(rail).not.toContain('aria-label="Switch workspace"');
    expect(rail).not.toContain('aria-label="Search or run a command"');
    expect(rail).not.toContain('aria-label="Search sessions"');
    expect(rail).not.toContain('MessageSearchResults');
  });

  it('R1 — the inspector closes on Escape and exposes its tabs', () => {
    const inspector = file('components/inspector/Inspector.tsx');
    expect(inspector).toContain('role="tablist"');
    expect(inspector).toContain('aria-selected={active}');
    expect(inspector).toContain('aria-label="Close inspector"');
    expect(inspector).toMatch(/useEscapeKey\(\s*inspectorOpen/);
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

  it('R3 — has no session tab strip or status bar; focusSearch opens the palette', () => {
    expect(file('components/layout/SessionTabs.tsx')).toBe('');
    expect(file('components/layout/StatusStrip.tsx')).toBe('');
    const page = file('pages/WorkspacePage.tsx');
    expect(page).not.toContain('SessionTabs');
    expect(page).not.toContain('StatusStrip');
    expect(page).toContain("case 'focusSearch':");
    expect(page).toContain("openPalette('all')");
  });

  it('R3 — uses dynamic viewport height and safe areas', () => {
    expect(file('pages/WorkspacePage.tsx')).toContain('h-dvh');
    expect(file('pages/WorkspacePage.tsx')).toContain('overflow-hidden rounded-lg');
    expect(file('components/composer/FloatingComposer.tsx')).toContain(
      'pb-[max(1rem,env(safe-area-inset-bottom))]',
    );
  });

  it('R4 — keeps the raw message log roles neutral', () => {
    const drawer = file('components/inspector/ContextPanel.tsx');
    expect(drawer).toContain("message.role === 'assistant'");
    expect(drawer).toContain('font-medium text-foreground');
    expect(drawer).toContain('text-muted-foreground');
    expect(drawer).not.toContain('text-primary-text');
    expect(drawer).not.toContain('text-primary-text');
  });

  it('R4 — gives the destructive confirm and close control a distinct hover', () => {
    expect(file('components/layout/RailPanel.tsx')).toContain('hover:bg-error-border');
    expect(file('components/layout/MainHeader.tsx')).toContain(
      'hover:bg-destructive-fill hover:text-primary-foreground',
    );
  });

  it('R4 — keeps the diff card preview on solid tokens without raw inputs', () => {
    const diff = file('components/canvas/DiffViewerCard.tsx');
    expect(diff).toContain('bg-background');
    expect(diff).toContain('border-border');
    expect(diff).not.toContain('border-muted-foreground bg-background');
    expect(diff).not.toContain('<input');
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
    expect(composer).toContain('Add an API key to use {providerLabel}.');
    expect(composer).toContain('Add key');
    expect(file('components/canvas/AgentWorkspace.tsx')).toContain('isProviderKeyMissing');
  });

  it('distinguishes an empty PLAN.md from a missing one and advertises /next only for runnable slices', () => {
    const drawer = file('components/inspector/FilesPanel.tsx');
    expect(drawer).toContain('PLAN.md exists, but has no - [ ] **Task** items for /next.');
    expect(drawer).toContain("file.path === 'PLAN.md'");
    // The PLAN.md banner left the canvas; WorkspaceDetails is now the plain empty state.
    const details = file('components/canvas/WorkspaceDetails.tsx');
    expect(details).toContain('New session');
    expect(details).toContain('Add an AI provider in Settings to start a session.');
    expect(details).not.toContain('PLAN.md');
  });

  it('renders safe markdown without raw HTML and scrolls wide blocks internally', () => {
    const markdown = file('components/canvas/MarkdownText.tsx');
    expect(markdown).not.toContain('dangerouslySetInnerHTML');
    // The fenced-code chrome moved to the vendored beUI CodeBlock; its
    // viewport and code surface keep the scrolling + solid tokens.
    const codeBlock = fs.readFileSync(
      path.join(srcRoot, 'components/agents/code-block.tsx'),
      'utf8',
    );
    expect(codeBlock).toContain('overflow-auto');
    expect(codeBlock).toContain('font-mono');
    expect(markdown).toContain('overflow-x-auto');
    expect(markdown).toContain('font-mono');
    expect(markdown).toContain('text-start');
    expect(file('components/canvas/AgentFeed.tsx')).toContain('MarkdownText');
    expect(file('components/canvas/AgentFeed.tsx')).toContain('visibleFeedMessages');
  });

  it('keeps the diff card to working-tree changes and drops PR shipping and inline PAT UI', () => {
    const diff = file('components/canvas/DiffViewerCard.tsx');
    expect(diff).toContain('aria-label="Changes"');
    expect(diff).toContain('Discard changes');
    expect(diff).toContain('This diff is too large to preview. Review it in the terminal or editor.');
    expect(diff).toContain('Could not load changes.');
    // A clean working tree renders nothing.
    expect(diff).toContain('if (diffLoaded && filesChanged === 0)');
    for (const removed of ['showShippedSummary', 'Pull request', 'PR #', 'shouldClearShipped']) {
      expect(diff).not.toContain(removed);
    }

    const details = file('components/canvas/WorkspaceDetails.tsx');
    expect(details).toContain('No folder open');
    expect(details).toContain('Open folder');
    expect(details).toContain('Add an AI provider in Settings to start a session.');
    // No inline GitHub token form and no PR history on the canvas.
    expect(details).not.toContain('github_pat');
    expect(details).not.toContain('type="password"');
    expect(details).not.toContain('Replace token');
    expect(details).not.toContain('Add token');
    expect(details).not.toContain('Pull Requests');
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
    expect(tour).toContain('h-48');
    expect(tour).toContain('sm:h-56');
    expect(tour).toContain('sm:w-64');
    expect(tour).toContain('overflow-y-auto');
    expect(tour).toContain('focus-visible:outline-2');
    expect(tour).toContain('focus-visible:outline-offset-2');
    expect(tour).toContain('focus-visible:outline-ring');
    expect(tour).not.toMatch(/backdrop-blur|shadow-|opacity-|outline-none|\/\d{1,2}\b/);
    expect(tour).toContain('<Button');
    expect(tour).toContain('variant="outline"');
    expect(tour).toContain('border-border');
    expect(tour).toContain('text-start');
  });

  it('gives each welcome tour card its own static solid-token SVG graphic', () => {
    const tour = file('components/modals/WelcomeTourDialog.tsx');
    const css = fs.readFileSync(path.join(srcRoot, 'index.css'), 'utf8');
    expect(tour).toContain('data-tour-graphic={step}');
    expect(tour).toContain('className="h-full w-full"');
    expect(tour.match(/<svg/g)?.length).toBe(5);
    expect(tour).toContain('Graphic: WelcomeGraphic');
    expect(tour).toContain('Graphic: ProviderGraphic');
    expect(tour).toContain('Graphic: TasksGraphic');
    expect(tour).toContain('Graphic: ReviewGraphic');
    expect(tour).toContain('Graphic: AttachmentsGraphic');
    expect(tour).not.toMatch(/<linearGradient|<radialGradient|<filter|backdrop-blur/);
    // Explanatory graphics are static: no infinite ambient loops (UI-003).
    expect(tour).not.toMatch(/tour-(?:orbit|pulse|pulse-delayed|flow|scan|float|float-delayed|knob)/);
    expect(css).not.toContain('@keyframes tour-');
    expect(css).not.toContain('--dur-tour-');
  });

  it('keeps the new helpers and copy control within the solid token contract', () => {
    const markdown = file('components/canvas/MarkdownText.tsx');
    // The copy control is the beUI CodeBlock's (icon + label, ring focus).
    const codeBlock = fs.readFileSync(
      path.join(srcRoot, 'components/agents/code-block.tsx'),
      'utf8',
    );
    expect(codeBlock).toContain('aria-label={copyFailed ? t("copyFailed") : copied ? t("copied") : t("copy")}');
    expect(markdown).toContain('bg-card');
    expect(markdown).toContain('text-muted-foreground');
    expect(markdown).not.toMatch(/backdrop-blur|shadow-|outline-none|\/\d{1,2}\b/);
    expect(codeBlock).not.toContain('backdrop-blur');

    const details = file('components/canvas/WorkspaceDetails.tsx');
    expect(details).toContain('Open a folder to start working with the agent.');
    expect(details).toContain('border border-border bg-muted');
    expect(details).not.toContain('Pull Requests');
    expect(details).not.toContain('github_pat');

    const sidebar = file('components/layout/RailPanel.tsx');
    expect(sidebar).toContain('focus-visible:outline-2');
    expect(sidebar).toContain("openPalette('all')");
    expect(sidebar).not.toContain('UsageCard');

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
    // The hint paragraph was removed; the toolbar keeps only model + effort.
    expect(composer).not.toContain('shell.hint');
    expect(composer).not.toMatch(/backdrop-blur|outline-none|\/\d{1,2}\b/);
  });

  it('keeps the Add Provider form and Vision badge on solid tokens', () => {
    const modal = file('components/modals/ModelProviderModal.tsx');
    expect(modal).toContain('+ Add provider');
    expect(modal).toMatch(/>\s*Images\s*</);
    expect(modal).toContain('border-border-strong bg-background');
    expect(modal).toContain(
      'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
    );
    expect(modal).toContain('max-h-[90dvh]');
    expect(modal).toContain('role="alert"');
    expect(modal).not.toMatch(/backdrop-blur|opacity-|outline-none/);
  });

  it('keeps the ContextPanel Compact action on solid tokens with a focus ring', () => {
    const panel = file('components/inspector/ContextPanel.tsx');
    expect(panel).toContain('Compact');
    expect(panel).toContain('Summarizing…');
    expect(panel).toContain('border-border bg-card');
    expect(panel).toContain('focus-visible:outline-2');
    expect(panel).not.toMatch(/backdrop-blur|outline-none|\/\d{1,2}\b/);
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
    expect(modal).toContain('api.providers.models(providerId, force)');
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
