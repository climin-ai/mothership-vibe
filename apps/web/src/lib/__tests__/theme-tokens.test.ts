import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { contrastRatio, over, resolveColour, type Srgb } from '../theme-contrast';

/**
 * P1.10 — the Sleek Pro theme contract (DESIGN.md §2).
 *
 * The appearance contract lives in CSS custom properties, so a token that is
 * missing from one theme, an alias that points at nothing, or a colour that
 * silently drops below its contrast threshold fails without any visible error.
 * These tests read the real source files and compute WCAG ratios from the real
 * resolved colours, so the Carbon (dark) and Slate (light) palettes cannot
 * drift from DESIGN.md §2.7.
 */

const webRoot = path.resolve(import.meta.dirname, '../../..');
const css = fs.readFileSync(path.join(webRoot, 'src/index.css'), 'utf8');
const html = fs.readFileSync(path.join(webRoot, 'index.html'), 'utf8');
const entry = fs.readFileSync(path.join(webRoot, 'src/main.tsx'), 'utf8');
const manifest = JSON.parse(fs.readFileSync(path.join(webRoot, 'package.json'), 'utf8')) as {
  dependencies?: Record<string, string>;
};
const componentsJson = JSON.parse(
  fs.readFileSync(path.join(webRoot, 'components.json'), 'utf8'),
) as { registries?: Record<string, unknown> };

/** Strip CSS comments so token values are read cleanly. */
function stripComments(input: string): string {
  return input.replace(/\/\*[\s\S]*?\*\//g, '');
}

const cleanCss = stripComments(css);

interface TokenBlock {
  selector: string;
  tokens: Map<string, string>;
}

/** Every top-level `selector { … }` block that declares custom properties. */
function tokenBlocks(source: string): TokenBlock[] {
  const blocks: TokenBlock[] = [];
  const blockStart = /(^|\n)([^{}\n][^{}]*?)\s*\{/g;
  let match: RegExpExecArray | null;

  while ((match = blockStart.exec(source)) !== null) {
    const open = blockStart.lastIndex - 1;
    const close = source.indexOf('}', open);
    if (close === -1) break;

    const body = source.slice(open + 1, close);
    const tokens = new Map<string, string>();
    for (const declaration of body.split(';')) {
      const kv = declaration.match(/^\s*(--[a-z0-9-]+)\s*:\s*([\s\S]+)$/i);
      if (kv?.[1] && kv[2]) tokens.set(kv[1], kv[2].replace(/\s+/g, ' ').trim());
    }

    const selector = (match[2] ?? '').trim();
    if (tokens.size > 0 && (selector === ':root' || selector === '.dark' || selector === 'html')) {
      blocks.push({ selector, tokens });
    }
    blockStart.lastIndex = close + 1;
  }

  return blocks;
}

const blocks = tokenBlocks(cleanCss);

const lightBlock = blocks.find(
  (block) => block.selector === ':root' && block.tokens.has('--background'),
);
const darkBlock = blocks.find((block) => block.selector === '.dark');
const aliasBlock = blocks.find(
  (block) => block.selector === ':root' && block.tokens.has('--brand'),
);
const motionBlock = blocks.find((block) => block.selector === 'html');

const light = lightBlock?.tokens ?? new Map<string, string>();
const dark = darkBlock?.tokens ?? new Map<string, string>();
const aliases = aliasBlock?.tokens ?? new Map<string, string>();

/** The variables the `@theme inline` block maps into the utility vocabulary. */
function themeMappings(): Map<string, string> {
  const start = cleanCss.indexOf('@theme inline');
  expect(start, '@theme inline block').toBeGreaterThan(-1);
  const open = cleanCss.indexOf('{', start);
  const close = cleanCss.indexOf('\n}', open);
  const mappings = new Map<string, string>();

  for (const line of cleanCss.slice(open + 1, close).split('\n')) {
    const match = line.match(/^\s*--color-([a-z0-9-]+):\s*var\((--[a-z0-9-]+)\);/i);
    if (match?.[1] && match[2]) mappings.set(match[1], match[2]);
  }

  return mappings;
}

/** Follow `var(--x)` references until a concrete value is reached. */
function resolveValue(tokens: Map<string, string>, value: string, depth = 0): string | null {
  if (depth > 6) return null;
  const ref = value.match(/^var\((--[a-z0-9-]+)\)$/i);
  if (!ref?.[1]) return value;

  const next = tokens.get(ref[1]) ?? aliases.get(ref[1]);
  if (next === undefined) return null;
  return resolveValue(tokens, next, depth + 1);
}

/** Resolve a token to an sRGB colour, failing loudly on a missing value. */
function colour(tokens: Map<string, string>, token: string, theme: string): Srgb {
  const raw = tokens.get(`--${token}`);
  expect(raw, `${theme} --${token} is not declared`).toBeDefined();

  const value = resolveValue(tokens, raw as string);
  const resolved = value === null ? null : resolveColour(value);
  expect(resolved, `${theme} --${token} is not a resolvable colour: ${String(raw)}`).not.toBeNull();

  return resolved as Srgb;
}

/** Contrast of a foreground token on a background token (alpha composited). */
function ratioOf(theme: 'light' | 'dark', fg: string, bg: string, overToken?: string): number {
  const tokens = theme === 'light' ? light : dark;
  const background = colour(tokens, bg, theme);
  const base = overToken ? colour(tokens, overToken, theme) : null;
  const resolvedBg = base ? over(background, base) : background;
  return contrastRatio(colour(tokens, fg, theme), resolvedBg);
}

const SHADCN_TOKENS = [
  'background',
  'foreground',
  'card',
  'card-foreground',
  'popover',
  'popover-foreground',
  'primary',
  'primary-foreground',
  'secondary',
  'secondary-foreground',
  'muted',
  'muted-foreground',
  'accent',
  'accent-foreground',
  'destructive',
  'border',
  'input',
  'ring',
  'sidebar',
  'sidebar-foreground',
  'sidebar-primary',
  'sidebar-primary-foreground',
  'sidebar-accent',
  'sidebar-accent-foreground',
  'sidebar-border',
  'sidebar-ring',
];

/** DESIGN.md §2.2 / §2.3 — every Sleek Pro token is declared in both themes. */
const VIBE_TOKENS = [
  'primary-hover',
  'primary-text',
  'primary-surface',
  'primary-border',
  'brand-accent',
  'border-strong',
  'overlay-surface',
  'text-muted',
  'backdrop',
  'destructive-fill',
  'destructive-fill-hover',
  'success-bg',
  'success-border',
  'success-text',
  'warning-bg',
  'warning-border',
  'warning-text',
  'error-bg',
  'error-border',
  'error-text',
  'diff-add-bg',
  'diff-add-text',
  'diff-del-bg',
  'diff-del-text',
  'diff-hunk-bg',
  'diff-hunk-text',
  'heat-0',
  'heat-1',
  'heat-2',
  'heat-3',
  'heat-4',
];

const NON_COLOUR_TOKENS = [
  'highlight',
  'gradient-spotlight',
  'gradient-mesh',
  'shadow-popover-value',
  'shadow-dialog-value',
];

/** DESIGN.md §2.7 — the measured contrast outcomes. */
const DOCUMENTED: Array<{ label: string; fg: string; bg: string; over?: string; ratio: number }> = [
  { label: 'body text / card', fg: 'foreground', bg: 'card', ratio: 15.26 },
  { label: 'body text / background', fg: 'foreground', bg: 'background', ratio: 17.36 },
  { label: 'secondary text / card', fg: 'muted-foreground', bg: 'card', ratio: 7.56 },
  { label: 'secondary text / background', fg: 'muted-foreground', bg: 'background', ratio: 8.6 },
  { label: 'secondary text / input fill', fg: 'muted-foreground', bg: 'input', ratio: 6.85 },
  { label: 'primary text / card', fg: 'primary-text', bg: 'card', ratio: 6.85 },
  {
    label: 'primary text / primary wash over card',
    fg: 'primary-text',
    bg: 'primary-surface',
    over: 'card',
    ratio: 6.18,
  },
  { label: 'white on primary fill', fg: 'primary-foreground', bg: 'primary', ratio: 8.44 },
  { label: 'white on primary hover', fg: 'primary-foreground', bg: 'primary-hover', ratio: 10.42 },
  { label: 'focus ring / card', fg: 'ring', bg: 'card', ratio: 5.05 },
  { label: 'focus ring / muted', fg: 'ring', bg: 'muted', ratio: 4.33 },
  { label: 'interactive boundary / card', fg: 'border-strong', bg: 'card', ratio: 3.66 },
  {
    label: 'interactive boundary / background',
    fg: 'border-strong',
    bg: 'background',
    ratio: 3.74,
  },
  { label: 'success text / success bg', fg: 'success-text', bg: 'success-bg', ratio: 8.15 },
  { label: 'warning text / warning bg', fg: 'warning-text', bg: 'warning-bg', ratio: 9.88 },
  { label: 'error text / error bg', fg: 'error-text', bg: 'error-bg', ratio: 6.31 },
  {
    label: 'diff addition text / addition bg over card',
    fg: 'diff-add-text',
    bg: 'diff-add-bg',
    over: 'card',
    ratio: 7.11,
  },
  {
    label: 'diff deletion text / deletion bg over card',
    fg: 'diff-del-text',
    bg: 'diff-del-bg',
    over: 'card',
    ratio: 6.05,
  },
  {
    label: 'white on destructive fill',
    fg: 'primary-foreground',
    bg: 'destructive-fill',
    ratio: 5.05,
  },
  {
    label: 'white on destructive fill hover',
    fg: 'primary-foreground',
    bg: 'destructive-fill-hover',
    ratio: 4.83,
  },
  { label: 'text muted / card', fg: 'text-muted', bg: 'card', ratio: 3.71 },
];

/** The dark column of DESIGN.md §2.7 (Carbon). */
const DOCUMENTED_DARK = [
  15.26, 17.36, 7.56, 8.6, 6.85, 6.85, 6.18, 8.44, 10.42, 5.05, 4.33, 3.66, 3.74, 8.15, 9.88, 6.31,
  7.11, 6.05, 5.05, 4.83, 3.71,
];

/** The light column of DESIGN.md §2.7 (Slate). */
const DOCUMENTED_LIGHT = [
  11.31, 12.4, 5.81, 6.37, 5.38, 7.03, 5.99, 8.44, 10.42, 7.03, 6.03, 3.17, 3.27, 4.81, 5.33, 6.08,
  4.85, 5.63, 5.05, 4.83, 4.22,
];

/** Every required token-level pair (DESIGN.md §2.7 closing paragraph). */
const CONTRAST_MATRIX: Array<{
  label: string;
  fg: string;
  bg: string;
  over?: string;
  min: number;
}> = [
  { label: 'body text on background', fg: 'foreground', bg: 'background', min: 4.5 },
  { label: 'body text on card', fg: 'foreground', bg: 'card', min: 4.5 },
  { label: 'body text on sidebar', fg: 'foreground', bg: 'sidebar', min: 4.5 },
  { label: 'popover text', fg: 'popover-foreground', bg: 'popover', min: 4.5 },
  { label: 'secondary text on background', fg: 'muted-foreground', bg: 'background', min: 4.5 },
  { label: 'secondary text on card', fg: 'muted-foreground', bg: 'card', min: 4.5 },
  { label: 'secondary text on muted', fg: 'muted-foreground', bg: 'muted', min: 4.5 },
  { label: 'secondary text on sidebar', fg: 'muted-foreground', bg: 'sidebar', min: 4.5 },
  { label: 'secondary text on popover', fg: 'muted-foreground', bg: 'popover', min: 4.5 },
  { label: 'placeholder on input fill', fg: 'muted-foreground', bg: 'input', min: 4.5 },
  { label: 'primary text on card', fg: 'primary-text', bg: 'card', min: 4.5 },
  { label: 'primary text on background', fg: 'primary-text', bg: 'background', min: 4.5 },
  {
    label: 'primary text on primary wash over card',
    fg: 'primary-text',
    bg: 'primary-surface',
    over: 'card',
    min: 4.5,
  },
  { label: 'primary button text', fg: 'primary-foreground', bg: 'primary', min: 4.5 },
  { label: 'primary hover text', fg: 'primary-foreground', bg: 'primary-hover', min: 4.5 },
  { label: 'secondary button text', fg: 'secondary-foreground', bg: 'secondary', min: 4.5 },
  { label: 'accent text', fg: 'accent-foreground', bg: 'accent', min: 4.5 },
  { label: 'destructive text on card', fg: 'destructive', bg: 'card', min: 4.5 },
  {
    label: 'white on destructive fill',
    fg: 'primary-foreground',
    bg: 'destructive-fill',
    min: 4.5,
  },
  {
    label: 'white on destructive fill hover',
    fg: 'primary-foreground',
    bg: 'destructive-fill-hover',
    min: 4.5,
  },
  { label: 'success text', fg: 'success-text', bg: 'success-bg', min: 4.5 },
  { label: 'warning text', fg: 'warning-text', bg: 'warning-bg', min: 4.5 },
  { label: 'error text', fg: 'error-text', bg: 'error-bg', min: 4.5 },
  {
    label: 'diff addition',
    fg: 'diff-add-text',
    bg: 'diff-add-bg',
    over: 'card',
    min: 4.5,
  },
  {
    label: 'diff deletion',
    fg: 'diff-del-text',
    bg: 'diff-del-bg',
    over: 'card',
    min: 4.5,
  },
  {
    label: 'diff hunk header',
    fg: 'diff-hunk-text',
    bg: 'diff-hunk-bg',
    over: 'card',
    min: 4.5,
  },
  { label: 'focus ring on background', fg: 'ring', bg: 'background', min: 3 },
  { label: 'focus ring on card', fg: 'ring', bg: 'card', min: 3 },
  { label: 'focus ring on muted', fg: 'ring', bg: 'muted', min: 3 },
  { label: 'sidebar focus ring', fg: 'sidebar-ring', bg: 'sidebar', min: 3 },
  { label: 'interactive boundary on card', fg: 'border-strong', bg: 'card', min: 3 },
  { label: 'interactive boundary on background', fg: 'border-strong', bg: 'background', min: 3 },
  { label: 'interactive boundary on sidebar', fg: 'border-strong', bg: 'sidebar', min: 3 },
  // Decorative only — never meaningful text, but must stay visible.
  { label: 'text muted on card (decorative)', fg: 'text-muted', bg: 'card', min: 3 },
];

describe('colour maths', () => {
  it('matches the WCAG reference pairs', () => {
    const black = resolveColour('#000000');
    const white = resolveColour('#ffffff');

    expect(black).not.toBeNull();
    expect(white).not.toBeNull();
    // 21:1 is the maximum possible ratio; anything else means the maths is wrong.
    expect(contrastRatio(black!, white!)).toBeCloseTo(21, 5);
    expect(contrastRatio(white!, white!)).toBeCloseTo(1, 5);
  });

  it('composites alpha in sRGB, matching the browser', () => {
    const card = resolveColour('#1e1222')!;
    const edge = resolveColour('rgba(255, 255, 255, 0.38)')!;

    // Gamma-encoded sRGB compositing over a dark card.
    const composited = over(edge, card);
    expect(contrastRatio(composited, card)).toBeCloseTo(3.56, 1);
  });

  it('resolves rgba, rgb, hex and oklch, and refuses unsupported formats', () => {
    expect(resolveColour('rgba(200, 64, 122, 0.2)')).toMatchObject({ alpha: 0.2 });
    expect(resolveColour('rgb(18, 10, 20)')).toMatchObject({ alpha: 1 });
    expect(resolveColour('oklch(1 0 0 / 15%)')).toMatchObject({ alpha: 0.15 });
    expect(resolveColour('color-mix(in oklch, red, blue)')).toBeNull();
    expect(resolveColour('')).toBeNull();
  });
});

describe('Sleek Pro theme token contract', () => {
  it('finds the Carbon (dark), Slate (light), alias and motion blocks', () => {
    expect(lightBlock, ':root light theme block').toBeDefined();
    expect(darkBlock, '.dark theme block').toBeDefined();
    expect(aliasBlock, ':root alias block').toBeDefined();
    expect(motionBlock, 'html motion block').toBeDefined();
  });

  it('declares every token in both themes', () => {
    for (const token of [...SHADCN_TOKENS, ...VIBE_TOKENS, ...NON_COLOUR_TOKENS]) {
      expect(light.has(`--${token}`), `light --${token}`).toBe(true);
      expect(dark.has(`--${token}`), `dark --${token}`).toBe(true);
    }
  });

  it('resolves every colour token in both themes', () => {
    for (const [theme, tokens] of [
      ['light', light],
      ['dark', dark],
    ] as const) {
      for (const token of [...SHADCN_TOKENS, ...VIBE_TOKENS]) {
        expect(() => colour(tokens, token, theme), `${theme} --${token}`).not.toThrow();
      }
    }
  });

  it('uses the exact Carbon and Slate anchor colours', () => {
    // DESIGN.md §2 anchor table.
    expect(dark.get('--background')).toBe('#121314');
    expect(dark.get('--card')).toBe('#1e2022');
    expect(dark.get('--sidebar')).toBe('#1e2022');
    expect(dark.get('--primary')).toBe('#0047ab');
    expect(dark.get('--brand-accent')).toBe('#e66a3b');
    expect(dark.get('--foreground')).toBe('#f8f7f4');

    expect(light.get('--background')).toBe('#f2f5f7');
    expect(light.get('--card')).toBe('#e6ebef');
    expect(light.get('--sidebar')).toBe('#e6ebef');
    expect(light.get('--primary')).toBe('#0047ab');
    expect(light.get('--brand-accent')).toBe('#e66a3b');
    expect(light.get('--foreground')).toBe('#272f36');
  });

  it('declares a theme-independent radius once, on the root', () => {
    expect(light.get('--radius')).toBe('0.5rem');
    expect(dark.has('--radius')).toBe(false);
  });

  it('declares the Vibe aliases once on the root and points them at per-theme tokens', () => {
    expect(aliases.get('--surface-1')).toBe('var(--card)');
    expect(aliases.get('--surface-2')).toBe('var(--muted)');
    expect(aliases.get('--surface-3')).toBe('var(--popover)');
    expect(aliases.get('--hairline')).toBe('var(--border)');
    expect(aliases.get('--hairline-strong')).toBe('var(--border-strong)');
    expect(aliases.get('--brand')).toBe('var(--primary)');
    expect(aliases.get('--brand-hover')).toBe('var(--primary-hover)');
    expect(aliases.get('--brand-text')).toBe('var(--primary-text)');
    expect(aliases.get('--brand-surface')).toBe('var(--primary-surface)');
    expect(aliases.get('--brand-border')).toBe('var(--primary-border)');
    expect(aliases.get('--status-done')).toBe('var(--success-text)');
    expect(aliases.get('--status-failed')).toBe('var(--error-text)');

    for (const [name, value] of aliases) {
      const ref = value.match(/^var\((--[a-z0-9-]+)\)$/i);
      expect(ref, `${name} should resolve to a variable`).not.toBeNull();
      expect(light.has(ref![1]!), `light defines ${ref![1]}`).toBe(true);
      expect(dark.has(ref![1]!), `dark defines ${ref![1]}`).toBe(true);
    }
  });

  it('resolves every utility alias to a variable both themes define', () => {
    const mappings = themeMappings();

    expect(mappings.size).toBeGreaterThan(40);

    for (const [utility, variable] of mappings) {
      const defined = (light.has(variable) && dark.has(variable)) || aliases.has(variable);
      expect(defined, `${utility} -> ${variable} must be defined`).toBe(true);
    }
  });

  it('maps the shadcn vocabulary and the Vibe aliases', () => {
    const mappings = themeMappings();

    for (const [utility, variable] of [
      ['background', '--background'],
      ['foreground', '--foreground'],
      ['card', '--card'],
      ['primary', '--primary'],
      ['primary-foreground', '--primary-foreground'],
      ['primary-hover', '--primary-hover'],
      ['primary-text', '--primary-text'],
      ['primary-surface', '--primary-surface'],
      ['border-strong', '--border-strong'],
      ['surface-1', '--surface-1'],
      ['hairline', '--hairline'],
      ['brand', '--brand'],
      ['brand-accent', '--brand-accent'],
      ['text-muted', '--text-muted'],
      ['success-text', '--success-text'],
      ['warning-text', '--warning-text'],
      ['error-text', '--error-text'],
      ['diff-add-text', '--diff-add-text'],
      ['heat-4', '--heat-4'],
      ['backdrop', '--backdrop'],
    ] as const) {
      expect(mappings.get(utility), utility).toBe(variable);
    }
  });

  it('carries no legacy Mothership Code palette aliases', () => {
    const mappings = themeMappings();

    for (const legacy of [
      'canvas',
      'surface',
      'elevated',
      'line',
      'line-strong',
      'ink',
      'ink-secondary',
      'ink-muted',
      'cherry',
      'cherry-hover',
      'cherry-surface',
      'cherry-text',
      'cherry-border',
      'royal',
      'royal-border',
      'royal-text',
      'emerald-bg',
      'emerald-border',
      'emerald-text',
      'amber-bg',
      'amber-border',
      'amber-text',
      'crimson-bg',
      'crimson-border',
      'crimson-text',
      'focusring',
      'input-border',
    ]) {
      expect(mappings.has(legacy), `legacy alias ${legacy}`).toBe(false);
    }
  });

  it('keeps the border fill separate from the interactive boundary', () => {
    // DESIGN.md §2.3.1: --input is the fill tint, --border-strong the boundary.
    expect(light.get('--input')).not.toBe(light.get('--border-strong'));
    expect(dark.get('--input')).not.toBe(dark.get('--border-strong'));
    expect(dark.get('--border')).not.toBe(dark.get('--border-strong'));
    expect(light.get('--border')).not.toBe(light.get('--border-strong'));
  });

  it('declares the native colour scheme per theme', () => {
    expect(cleanCss).toMatch(/:root\s*{[^}]*color-scheme:\s*light/s);
    expect(cleanCss).toMatch(/\.dark\s*{[^}]*color-scheme:\s*dark/s);
  });

  it('ships dark as the markup default, whatever the OS prefers', () => {
    expect(html).toMatch(/<html[^>]*class="[^"]*\bdark\b[^"]*"/);
    expect(html).not.toMatch(/prefers-color-scheme/);
  });

  it('keeps the base surfaces opaque', () => {
    for (const token of ['background', 'card', 'popover', 'sidebar', 'muted']) {
      expect(light.get(`--${token}`), `light --${token}`).toMatch(/^#[0-9a-f]{6}$/i);
      expect(dark.get(`--${token}`), `dark --${token}`).toMatch(/^#[0-9a-f]{6}$/i);
    }
  });

  it('limits backdrop blur to the floating overlay surface', () => {
    // DESIGN.md §2.1: translucency + blur belong to floating layers only.
    expect(dark.get('--overlay-surface')).toMatch(/^rgba\(/);
    expect(light.get('--overlay-surface')).toMatch(/^rgba\(/);
    expect(cleanCss).not.toContain('backdrop-blur');
  });

  it('declares the motion tokens from DESIGN.md §4', () => {
    const motion = motionBlock!.tokens;

    expect(motion.get('--ease-out')).toBe('cubic-bezier(0.23, 1, 0.32, 1)');
    expect(motion.get('--ease-in-out')).toBe('cubic-bezier(0.77, 0, 0.175, 1)');
    expect(motion.get('--ease-drawer')).toBe('cubic-bezier(0.32, 0.72, 0, 1)');
    expect(motion.get('--duration-press')).toBe('100ms');
    expect(motion.get('--duration-hover')).toBe('140ms');
    expect(motion.get('--duration-panel')).toBe('200ms');
    expect(motion.get('--duration-exit')).toBe('90ms');
  });
});

describe('Sleek Pro typography contract', () => {
  it('declares DM Sans Variable for UI and JetBrains Mono Variable for code', () => {
    expect(cleanCss).toMatch(
      /--font-sans:\s*'DM Sans Variable', 'DM Sans', ui-sans-serif, system-ui, sans-serif;/,
    );
    expect(cleanCss).toMatch(
      /--font-mono:\s*'JetBrains Mono Variable', 'JetBrains Mono', ui-monospace, SFMono-Regular, monospace;/,
    );
  });

  it('bundles both families locally via @fontsource-variable', () => {
    expect(entry).toContain("import '@fontsource-variable/dm-sans';");
    expect(entry).toContain("import '@fontsource-variable/jetbrains-mono';");
    expect(entry).not.toContain('@fontsource/geist');
    expect(entry).not.toContain('@fontsource-variable/inter');
    expect(entry).not.toContain('@fontsource-variable/instrument-sans');
    expect(entry).not.toContain('public-sans');
  });

  it('never loads a font from another origin', () => {
    expect(entry).not.toMatch(/https?:\/\/[^'"]*fonts?\./i);
    expect(cleanCss).not.toMatch(/@import\s+url\(['"]?https?:/i);
  });

  it('declares the DESIGN.md §3 type scale', () => {
    for (const token of ['display', 'title', 'body', 'ui', 'code', 'micro']) {
      expect(cleanCss).toContain(`--text-${token}:`);
      expect(cleanCss).toContain(`--text-${token}--line-height:`);
      expect(cleanCss).toContain(`--text-${token}--font-weight:`);
    }
  });
});

describe('Sleek Pro stack contract', () => {
  it('uses Neat Icons and drops Phosphor and Lucide', () => {
    expect(manifest.dependencies?.['@neaticons/react']).toBeDefined();
    expect(manifest.dependencies?.['@phosphor-icons/react']).toBeUndefined();
    expect(manifest.dependencies?.['lucide-react']).toBeUndefined();
  });

  it('wraps the app in AnimateUIProvider with the DESIGN.md §4 settings', () => {
    expect(manifest.dependencies?.['motion']).toBeDefined();
    expect(manifest.dependencies?.['@animate-ui/react']).toBeDefined();
    expect(entry).toContain("from '@animate-ui/react/provider'");
    expect(entry).toContain('<AnimateUIProvider tempo={1} checkAnimation="draw">');
  });

  it('declares the SVGL registry in components.json', () => {
    expect(componentsJson.registries?.['@svgl']).toBe('https://svgl.app/r/{name}.json');
  });
});

describe('Sleek Pro token-level contrast', () => {
  for (const check of CONTRAST_MATRIX) {
    for (const theme of ['dark', 'light'] as const) {
      it(`${theme}: ${check.label}`, () => {
        const ratio = ratioOf(theme, check.fg, check.bg, check.over);

        // Compare full precision; the message rounds for readability only.
        expect(
          ratio,
          `${theme} ${check.fg} on ${check.bg}${check.over ? ` over ${check.over}` : ''} = ${ratio.toFixed(3)}:1, needs ${check.min}:1`,
        ).toBeGreaterThanOrEqual(check.min);
      });
    }
  }

  it('matches every measured ratio in DESIGN.md §2.7', () => {
    DOCUMENTED.forEach((entryRow, index) => {
      const darkRatio = ratioOf('dark', entryRow.fg, entryRow.bg, entryRow.over);
      const lightRatio = ratioOf('light', entryRow.fg, entryRow.bg, entryRow.over);

      expect(darkRatio, `dark ${entryRow.label}`).toBeCloseTo(DOCUMENTED_DARK[index]!, 1);
      expect(lightRatio, `light ${entryRow.label}`).toBeCloseTo(DOCUMENTED_LIGHT[index]!, 1);
      expect(darkRatio, `dark ${entryRow.label} vs doc`).toBeCloseTo(entryRow.ratio, 1);
    });
  });
});
