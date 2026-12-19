import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { contrastRatio, resolveColour } from '../theme-contrast';

/**
 * E1: the theme contract.
 *
 * The appearance contract lives in CSS custom properties, so a token that is
 * missing from one theme, an alias that points at nothing, or a colour that
 * silently drops below its contrast threshold fails without any visible error.
 * These tests read the real source files and compute WCAG ratios from the real
 * resolved colours, so E2 can drive the themes at runtime without re-litigating
 * them.
 */

const webRoot = path.resolve(import.meta.dirname, '../../..');
const css = fs.readFileSync(path.join(webRoot, 'src/index.css'), 'utf8');
const html = fs.readFileSync(path.join(webRoot, 'index.html'), 'utf8');
const entry = fs.readFileSync(path.join(webRoot, 'src/main.tsx'), 'utf8');

/** Parse the `--name: value` declarations of one selector block. */
function tokensOf(selector: string): Map<string, string> {
  const start = css.indexOf(selector);
  expect(start, `selector ${selector} not found`).toBeGreaterThan(-1);

  const open = css.indexOf('{', start);
  const close = css.indexOf('\n}', open);
  const tokens = new Map<string, string>();

  for (const line of css.slice(open + 1, close).split('\n')) {
    const match = line.match(/^\s*(--[a-z0-9-]+):\s*([^;]+);/i);
    if (match?.[1] && match[2]) tokens.set(match[1], match[2].trim());
  }

  return tokens;
}

/** The variables the `@theme inline` block maps into the utility vocabulary. */
function themeMappings(): Map<string, string> {
  const start = css.indexOf('@theme inline');
  const open = css.indexOf('{', start);
  const close = css.indexOf('\n}', open);
  const mappings = new Map<string, string>();

  for (const line of css.slice(open + 1, close).split('\n')) {
    const match = line.match(/^\s*--color-([a-z0-9-]+):\s*var\((--[a-z0-9-]+)\);/i);
    if (match?.[1] && match[2]) mappings.set(match[1], match[2]);
  }

  return mappings;
}

const light = tokensOf(':root {');
const dark = tokensOf('.dark {');

/** Resolve a token, failing loudly on a missing or unsupported value. */
function colour(tokens: Map<string, string>, token: string, theme: string) {
  const value = tokens.get(`--${token}`);
  expect(value, `${theme} --${token} is not declared`).toBeDefined();

  const resolved = resolveColour(value as string);
  expect(
    resolved,
    `${theme} --${token} is not a resolvable colour: ${String(value)}`,
  ).not.toBeNull();

  return resolved as NonNullable<ReturnType<typeof resolveColour>>;
}

/** The WCAG ratio for a declared pair, rounded only for the failure message. */
function ratioOf(theme: 'light' | 'dark', foreground: string, background: string): number {
  const tokens = theme === 'light' ? light : dark;
  return contrastRatio(colour(tokens, foreground, theme), colour(tokens, background, theme));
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
  'input-border',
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

const PROJECT_TOKENS = [
  'primary-surface',
  'primary-text',
  'royal-surface',
  'royal-border',
  'royal-text',
  'text-muted',
  'backdrop',
  'success-bg',
  'success-border',
  'success-text',
  'warning-bg',
  'warning-border',
  'warning-text',
  'error-bg',
  'error-border',
  'error-text',
];

/** Every required token-level pair. Component-level gaps are listed in E3. */
const CONTRAST_MATRIX: Array<{
  theme: 'light' | 'dark';
  label: string;
  fg: string;
  bg: string;
  min: number;
}> = [
  {
    theme: 'light',
    label: 'body text on background',
    fg: 'foreground',
    bg: 'background',
    min: 4.5,
  },
  { theme: 'dark', label: 'body text on background', fg: 'foreground', bg: 'background', min: 4.5 },
  { theme: 'light', label: 'body text on card', fg: 'foreground', bg: 'card', min: 4.5 },
  { theme: 'dark', label: 'body text on card', fg: 'foreground', bg: 'card', min: 4.5 },
  { theme: 'light', label: 'popover text', fg: 'popover-foreground', bg: 'popover', min: 4.5 },
  { theme: 'dark', label: 'popover text', fg: 'popover-foreground', bg: 'popover', min: 4.5 },

  {
    theme: 'light',
    label: 'secondary text on background',
    fg: 'muted-foreground',
    bg: 'background',
    min: 4.5,
  },
  {
    theme: 'dark',
    label: 'secondary text on background',
    fg: 'muted-foreground',
    bg: 'background',
    min: 4.5,
  },
  { theme: 'light', label: 'secondary text on card', fg: 'muted-foreground', bg: 'card', min: 4.5 },
  { theme: 'dark', label: 'secondary text on card', fg: 'muted-foreground', bg: 'card', min: 4.5 },
  {
    theme: 'light',
    label: 'secondary text on muted',
    fg: 'muted-foreground',
    bg: 'muted',
    min: 4.5,
  },
  {
    theme: 'dark',
    label: 'secondary text on muted',
    fg: 'muted-foreground',
    bg: 'muted',
    min: 4.5,
  },
  {
    theme: 'light',
    label: 'secondary text on sidebar',
    fg: 'muted-foreground',
    bg: 'sidebar',
    min: 4.5,
  },
  {
    theme: 'dark',
    label: 'secondary text on sidebar',
    fg: 'muted-foreground',
    bg: 'sidebar',
    min: 4.5,
  },

  {
    theme: 'light',
    label: 'primary button text',
    fg: 'primary-foreground',
    bg: 'primary',
    min: 4.5,
  },
  {
    theme: 'dark',
    label: 'primary button text',
    fg: 'primary-foreground',
    bg: 'primary',
    min: 4.5,
  },
  {
    theme: 'light',
    label: 'primary hover text',
    fg: 'sidebar-primary-foreground',
    bg: 'sidebar-primary',
    min: 4.5,
  },
  {
    theme: 'dark',
    label: 'primary hover text',
    fg: 'sidebar-primary-foreground',
    bg: 'sidebar-primary',
    min: 4.5,
  },
  {
    theme: 'light',
    label: 'secondary button text',
    fg: 'secondary-foreground',
    bg: 'secondary',
    min: 4.5,
  },
  {
    theme: 'dark',
    label: 'secondary button text',
    fg: 'secondary-foreground',
    bg: 'secondary',
    min: 4.5,
  },
  { theme: 'light', label: 'accent text', fg: 'accent-foreground', bg: 'accent', min: 4.5 },
  { theme: 'dark', label: 'accent text', fg: 'accent-foreground', bg: 'accent', min: 4.5 },

  {
    theme: 'light',
    label: 'cherry text on surface',
    fg: 'primary-text',
    bg: 'primary-surface',
    min: 4.5,
  },
  {
    theme: 'dark',
    label: 'cherry text on surface',
    fg: 'primary-text',
    bg: 'primary-surface',
    min: 4.5,
  },
  {
    theme: 'light',
    label: 'cherry text on background',
    fg: 'primary-text',
    bg: 'background',
    min: 4.5,
  },
  {
    theme: 'dark',
    label: 'cherry text on background',
    fg: 'primary-text',
    bg: 'background',
    min: 4.5,
  },

  { theme: 'light', label: 'royal badge text', fg: 'royal-text', bg: 'royal-surface', min: 4.5 },
  { theme: 'dark', label: 'royal badge text', fg: 'royal-text', bg: 'royal-surface', min: 4.5 },
  {
    theme: 'light',
    label: 'royal text on background',
    fg: 'royal-text',
    bg: 'background',
    min: 4.5,
  },
  {
    theme: 'dark',
    label: 'royal text on background',
    fg: 'royal-text',
    bg: 'background',
    min: 4.5,
  },
  { theme: 'light', label: 'royal text on card', fg: 'royal-text', bg: 'card', min: 4.5 },
  { theme: 'dark', label: 'royal text on card', fg: 'royal-text', bg: 'card', min: 4.5 },

  { theme: 'light', label: 'success text', fg: 'success-text', bg: 'success-bg', min: 4.5 },
  { theme: 'dark', label: 'success text', fg: 'success-text', bg: 'success-bg', min: 4.5 },
  { theme: 'light', label: 'warning text', fg: 'warning-text', bg: 'warning-bg', min: 4.5 },
  { theme: 'dark', label: 'warning text', fg: 'warning-text', bg: 'warning-bg', min: 4.5 },
  { theme: 'light', label: 'error text', fg: 'error-text', bg: 'error-bg', min: 4.5 },
  { theme: 'dark', label: 'error text', fg: 'error-text', bg: 'error-bg', min: 4.5 },

  { theme: 'light', label: 'diff addition', fg: 'success-text', bg: 'success-bg', min: 4.5 },
  { theme: 'dark', label: 'diff addition', fg: 'success-text', bg: 'success-bg', min: 4.5 },
  { theme: 'light', label: 'diff deletion', fg: 'primary-text', bg: 'primary-surface', min: 4.5 },
  { theme: 'dark', label: 'diff deletion', fg: 'primary-text', bg: 'primary-surface', min: 4.5 },
  { theme: 'light', label: 'diff hunk header', fg: 'royal-text', bg: 'royal-surface', min: 4.5 },
  { theme: 'dark', label: 'diff hunk header', fg: 'royal-text', bg: 'royal-surface', min: 4.5 },

  { theme: 'light', label: 'focus ring on background', fg: 'ring', bg: 'background', min: 3 },
  { theme: 'dark', label: 'focus ring on background', fg: 'ring', bg: 'background', min: 3 },
  { theme: 'light', label: 'focus ring on card', fg: 'ring', bg: 'card', min: 3 },
  { theme: 'dark', label: 'focus ring on card', fg: 'ring', bg: 'card', min: 3 },
  { theme: 'light', label: 'focus ring on sidebar', fg: 'ring', bg: 'sidebar', min: 3 },
  { theme: 'dark', label: 'focus ring on sidebar', fg: 'ring', bg: 'sidebar', min: 3 },
  { theme: 'light', label: 'sidebar focus ring', fg: 'sidebar-ring', bg: 'sidebar', min: 3 },
  { theme: 'dark', label: 'sidebar focus ring', fg: 'sidebar-ring', bg: 'sidebar', min: 3 },

  { theme: 'light', label: 'interactive boundary on card', fg: 'input-border', bg: 'card', min: 3 },
  { theme: 'dark', label: 'interactive boundary on card', fg: 'input-border', bg: 'card', min: 3 },
  {
    theme: 'light',
    label: 'interactive boundary on background',
    fg: 'input-border',
    bg: 'background',
    min: 3,
  },
  {
    theme: 'dark',
    label: 'interactive boundary on background',
    fg: 'input-border',
    bg: 'background',
    min: 3,
  },

  {
    theme: 'light',
    label: 'destructive on background',
    fg: 'destructive',
    bg: 'background',
    min: 3,
  },
  {
    theme: 'dark',
    label: 'destructive on background',
    fg: 'destructive',
    bg: 'background',
    min: 3,
  },
];

describe('E1 colour maths', () => {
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
    const card = resolveColour('#16181d')!;
    const edge = resolveColour('oklch(1 0 0 / 15%)')!;

    // Linear-light compositing would report ~3.46:1 for this pair.
    expect(contrastRatio(edge, card)).toBeCloseTo(1.58, 1);
  });

  it('refuses to treat an unsupported colour as passing', () => {
    expect(resolveColour('rgb(1, 2, 3)')).toBeNull();
    expect(resolveColour('color-mix(in oklch, red, blue)')).toBeNull();
    expect(resolveColour('')).toBeNull();
  });
});

describe('E1 theme token contract', () => {
  it('declares every token in both themes', () => {
    for (const token of [...SHADCN_TOKENS, ...PROJECT_TOKENS]) {
      expect(light.has(`--${token}`), `light --${token}`).toBe(true);
      expect(dark.has(`--${token}`), `dark --${token}`).toBe(true);
    }
  });

  it('resolves every declared colour token in both themes', () => {
    for (const [theme, tokens] of [
      ['light', light],
      ['dark', dark],
    ] as const) {
      for (const [name, value] of tokens) {
        // Radius and shadow values are not colours.
        if (name === '--radius' || name.includes('shadow')) continue;
        expect(resolveColour(value), `${theme} ${name} = ${value}`).not.toBeNull();
      }
    }
  });

  it('declares a theme-independent radius once, on the root', () => {
    expect(light.has('--radius')).toBe(true);
    expect(dark.has('--radius')).toBe(false);
  });

  it('resolves every utility alias to a variable both themes define', () => {
    const mappings = themeMappings();

    expect(mappings.size).toBeGreaterThan(25);

    for (const [utility, variable] of mappings) {
      expect(light.has(variable), `light: ${utility} -> ${variable}`).toBe(true);
      expect(dark.has(variable), `dark: ${utility} -> ${variable}`).toBe(true);
    }
  });

  it('maps royal to dedicated tokens, not to neutral surfaces', () => {
    const mappings = themeMappings();

    expect(mappings.get('royal')).toBe('--royal-surface');
    expect(mappings.get('royal-border')).toBe('--royal-border');
    expect(mappings.get('royal-text')).toBe('--royal-text');

    // Royal blue is a hue, not a grey ramp.
    for (const token of ['royal-surface', 'royal-border', 'royal-text']) {
      const value = dark.get(`--${token}`) ?? '';
      expect(value, `dark --${token}`).toMatch(/^#[0-9a-f]{6}$/i);
    }
  });

  it('maps the boundary alias separately from the input fill', () => {
    const mappings = themeMappings();

    expect(mappings.get('line-strong')).toBe('--input-border');
    expect(mappings.get('input')).toBe('--input');
    /**
     * E1-R1: the primitives adopt `border-input-border` in E3. Tailwind 4 only
     * generates that utility when `--color-input-border` is mapped in
     * `@theme inline`, so the mapping itself is part of the contract.
     */
    expect(mappings.get('input-border')).toBe('--input-border');
    // Two different roles must not collapse into one token.
    expect(light.get('--input')).not.toBe(light.get('--input-border'));
    expect(dark.get('--input')).not.toBe(dark.get('--input-border'));
  });

  it('keeps the cherry-border alias that D5-R22 introduced', () => {
    expect(themeMappings().get('cherry-border')).toBe('--primary');
  });

  it('keeps the PRD cherry identity', () => {
    expect(dark.get('--primary')?.toLowerCase()).toBe('#8e132d');
    expect(dark.get('--sidebar-primary')?.toLowerCase()).toBe('#a81837');
    expect(dark.get('--primary-text')?.toLowerCase()).toBe('#e85a76');

    // The same brand red serves the light theme, where white on it is 9.21:1.
    expect(light.get('--primary')?.toLowerCase()).toBe('#8e132d');
    expect(light.get('--sidebar-primary')?.toLowerCase()).toBe('#a81837');
  });

  it('keeps the generic shadcn surfaces neutral', () => {
    for (const [theme, tokens] of [
      ['light', light],
      ['dark', dark],
    ] as const) {
      for (const token of ['secondary', 'muted', 'accent', 'card', 'background']) {
        const resolved = colour(tokens, token, theme);
        const chroma =
          Math.max(resolved.r, resolved.g, resolved.b) -
          Math.min(resolved.r, resolved.g, resolved.b);
        /**
         * A charcoal may lean cool (PRD `#1c1f26` spreads 10/255 ≈ 0.04), but a
         * royal surface spreads 40/255 ≈ 0.16. The threshold separates a tinted
         * grey from a blue surface.
         */
        expect(chroma, `${theme} --${token} should stay neutral`).toBeLessThan(0.06);
      }
    }
  });

  it('declares the native colour scheme per theme', () => {
    expect(css).toMatch(/:root\s*{[^}]*color-scheme:\s*light/s);
    expect(css).toMatch(/\.dark\s*{[^}]*color-scheme:\s*dark/s);
  });

  it('ships dark as the markup default, whatever the OS prefers', () => {
    expect(html).toMatch(/<html[^>]*class="[^"]*\bdark\b[^"]*"/);
    expect(html).not.toMatch(/prefers-color-scheme/);
  });

  it('keeps surfaces opaque', () => {
    for (const token of ['background', 'card', 'popover', 'sidebar', 'muted']) {
      expect(css).not.toMatch(new RegExp(`--${token}:\\s*oklch\\([^)]*\\/`));
    }
    expect(css.toLowerCase()).not.toContain('backdrop-blur');
  });
});

describe('E1 typography contract', () => {
  it('declares Geist for UI and Geist Mono for code', () => {
    expect(css).toMatch(/--font-sans:\s*'Geist', ui-sans-serif, system-ui, sans-serif;/);
    expect(css).toMatch(/--font-mono:\s*'Geist Mono', ui-monospace, SFMono-Regular, monospace;/);
  });

  it('bundles both families locally at the weights the type scale uses', () => {
    // 400 body, 500 UI/micro, 600 titles — all served from the app origin.
    expect(entry).toContain("'@fontsource/geist/400.css'");
    expect(entry).toContain("'@fontsource/geist/500.css'");
    expect(entry).toContain("'@fontsource/geist/600.css'");
    expect(entry).toContain("'@fontsource/geist-mono/400.css'");
    expect(entry).toContain("'@fontsource/geist-mono/600.css'");
    expect(entry).not.toContain('@fontsource/inter/');
    expect(entry).not.toContain('@fontsource/jetbrains-mono/');
  });

  it('never loads a font from another origin', () => {
    expect(entry).not.toMatch(/https?:\/\/[^'"]*fonts?\./i);
    expect(css).not.toMatch(/@import\s+url\(['"]?https?:/i);
  });
});

describe('E1 token-level contrast', () => {
  for (const check of CONTRAST_MATRIX) {
    it(`${check.theme}: ${check.label}`, () => {
      const ratio = ratioOf(check.theme, check.fg, check.bg);

      // Compare full precision; the message rounds for readability only.
      expect(
        ratio,
        `${check.theme} ${check.fg} on ${check.bg} = ${ratio.toFixed(3)}:1, needs ${check.min}:1`,
      ).toBeGreaterThanOrEqual(check.min);
    });
  }

  it('keeps the input fill legible for text and placeholders', () => {
    // The generated primitives paint `bg-input/50`, so the fill is a 50% tint of
    // --input over the card. Keeping that subtle is what keeps placeholders
    // readable; the 3:1 boundary is --input-border's job.
    for (const [theme, tokens] of [
      ['light', light],
      ['dark', dark],
    ] as const) {
      const card = colour(tokens, 'card', theme);
      const fill = {
        ...colour(tokens, 'input', theme),
        alpha: 0.5,
      };
      const composited = { ...fill };
      const withAlpha = contrastRatio(composited, card);

      expect(withAlpha, `${theme} input fill`).toBeGreaterThan(1);

      const placeholder = contrastRatio(colour(tokens, 'muted-foreground', theme), {
        r: fill.r * 0.5 + card.r * 0.5,
        g: fill.g * 0.5 + card.g * 0.5,
        b: fill.b * 0.5 + card.b * 0.5,
        alpha: 1,
      });

      expect(
        placeholder,
        `${theme} placeholder on the input fill = ${placeholder.toFixed(2)}:1`,
      ).toBeGreaterThanOrEqual(4.5);
    }
  });
});
