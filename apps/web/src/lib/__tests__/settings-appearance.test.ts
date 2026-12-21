import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { getThemePreference, setThemePreference, THEME_PREFERENCES } from '../theme';

/**
 * E4 — Settings → Appearance, and the pre-CSP font fix.
 *
 * The dialog is a thin mirror of `theme.ts`: it reads the preference, writes it
 * through `setThemePreference`, and never keeps its own copy. These tests pin
 * the contract that makes that true — the option set, the ARIA radio group, the
 * immediate switch, persistence, and the build setting that keeps fonts
 * same-origin.
 */

const webRoot = path.resolve(import.meta.dirname, '../../..');
  const settingsDir = path.join(webRoot, 'src/components/settings');
  const settings = [
    ...fs
      .readdirSync(settingsDir)
      .filter((name) => name.endsWith('.tsx'))
      .map((name) => fs.readFileSync(path.join(settingsDir, name), 'utf8')),
    fs.readFileSync(path.join(webRoot, 'src/lib/escape-stack.ts'), 'utf8'),
  ].join('\n');
const sidebar = fs.readFileSync(path.join(webRoot, 'src/components/layout/RailPanel.tsx'), 'utf8');
const viteConfig = fs.readFileSync(path.join(webRoot, 'vite.config.ts'), 'utf8');

describe('E4 Settings → Appearance contract', () => {
  it('offers exactly Dark, Light and System', () => {
    expect(THEME_PREFERENCES).toEqual(['dark', 'light', 'system']);
    expect(settings).toContain("value: 'dark', label: 'Dark'");
    expect(settings).toContain("value: 'light', label: 'Light'");
    expect(settings).toContain("value: 'system', label: 'System'");
    // No deferred preset sneaks in.
    expect(settings.match(/value: '(dark|light|system)'/g)?.length).toBe(3);
  });

  it('uses the ARIA radio group pattern with a roving tab stop', () => {
    expect(settings).toContain('role="radiogroup"');
    expect(settings).toContain('role="radio"');
    expect(settings).toContain('aria-checked={selected}');
    expect(settings).toContain('tabIndex={selected ? 0 : -1}');
    // Arrow keys, Home and End move within the group.
    expect(settings).toContain("event.key === 'ArrowDown'");
    expect(settings).toContain("event.key === 'ArrowUp'");
    expect(settings).toContain("event.key === 'Home'");
    expect(settings).toContain("event.key === 'End'");
    expect(settings).toContain('aria-labelledby={labelId}');
  });

  it('switches immediately through the theme runtime and re-reads it', () => {
    // The dialog calls the runtime and mirrors the value it returns — it never
    // owns the preference, so it cannot go stale.
    expect(settings).toContain('onChoose(next, focus)');
    expect(settings).toContain('setThemePreference(next)');
    expect(settings).toContain('getThemePreference()');
    expect(settings).toContain('setPreference(getThemePreference())');
    // Opening the dialog re-reads, so a change made elsewhere is reflected.
    expect(settings).toContain('if (settingsOpen) setPreference(getThemePreference())');
  });

  it('is a full-pane Settings workspace that returns focus to its trigger', () => {
    expect(settings).toContain('fixed inset-0');
    expect(settings).toContain('h-dvh');
    expect(settings).toContain('overflow-hidden');
    expect(settings).toContain('overflow-y-auto');
    expect(settings).toContain('aria-label="Close settings"');
    expect(settings).toContain('bg-backdrop');
    expect(settings).toContain('settingsTrigger?.focus()');
    expect(settings).toContain("event.key !== 'Escape'");
    expect(settings).toContain("window.addEventListener('keydown', onKeyDown)");
    // The trigger stores the element so focus can return to it.
    expect(sidebar).toContain('openSettings(event.currentTarget)');
  });

  it('is reachable from the rail footer and the collapsed icon rail', () => {
    expect(sidebar).toContain('aria-label="Settings"');
    expect(sidebar).toContain('openSettings(event.currentTarget)');
    expect(sidebar).toContain('Ctrl ,');
  });

  it('keeps chrome neutral: no royal accent and no decorative text token', () => {
    expect(settings).not.toContain('royal');
    expect(settings).not.toContain('text-text-muted');
    // Selected and unselected states both use approved tokens.
    expect(settings).toContain('border-primary-border bg-muted text-foreground');
    expect(settings).toContain('border-border bg-card text-muted-foreground');
    expect(settings).toContain(
      'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
    );
  });

  it('uses RTL logical properties', () => {
    expect(settings).not.toMatch(/\b(?:ml|mr|pl|pr|text-left|text-right)-/);
    expect(settings).toContain('text-start');
  });
});

describe('PRE-CSP-FONT build contract', () => {
  it('never inlines assets, so no font becomes a data: URI', () => {
    expect(viteConfig).toMatch(/assetsInlineLimit:\s*0/);
  });

  it('emits no data:font URI once a build exists', () => {
    const assetsDir = path.join(webRoot, 'dist/assets');

    // `pnpm -r build` produces this; a source-only checkout skips the check
    // rather than failing on a missing artefact.
    if (!fs.existsSync(assetsDir)) return;

    const cssFiles = fs.readdirSync(assetsDir).filter((name) => name.endsWith('.css'));
    expect(cssFiles.length).toBeGreaterThan(0);

    for (const name of cssFiles) {
      const css = fs.readFileSync(path.join(assetsDir, name), 'utf8');
      expect(css.includes('data:font/'), `${name} still inlines a font`).toBe(false);
    }
  });
});

describe('E4 theme runtime integration', () => {
  it('persists a switch made through the same runtime the dialog calls', () => {
    // `setThemePreference` is what the dialog invokes; with no DOM it still
    // updates the module's active preference without throwing.
    const before = getThemePreference();
    expect(() => setThemePreference('light')).not.toThrow();
    expect(getThemePreference()).toBe('light');

    setThemePreference(before);
    expect(getThemePreference()).toBe(before);
  });
});
