import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const webRoot = path.resolve(import.meta.dirname, '../../..');
const source = (relative: string) => fs.readFileSync(path.join(webRoot, relative), 'utf8');
const manifest = JSON.parse(fs.readFileSync(path.join(webRoot, 'package.json'), 'utf8')) as {
  dependencies?: Record<string, string>;
};

describe('Metal send button on the composer', () => {
  it('installs the metal-fx package', () => {
    expect(manifest.dependencies?.['metal-fx']).toBeDefined();
  });

  it('wraps the send button in a circle MetalFx with bend and a chip reflection', () => {
    const composer = source('src/components/composer/FloatingComposer.tsx');
    expect(composer).toContain("import { MetalFx, useMetalBend } from 'metal-fx';");
    expect(composer).toContain('<MetalFx');
    expect(composer).toContain('variant="circle"');
    expect(composer).toContain('preset="silver"');
    expect(composer).toContain('theme={theme}');
    expect(composer).toContain('strength={0.5}');
    expect(composer).toContain('innerShadow');
    expect(composer).toContain('reflectionTargets={reflectionTargets}');
    expect(composer).toContain('useMetalBend(ref');
    // The shader ignores prefers-reduced-motion on its own, so pause it ourselves.
    expect(composer).toContain('paused={disabled || reducedMotion}');
    expect(composer).toContain('disableGlow');
    // The model chip is the reflection target, memoised so reflections stay mounted.
    expect(composer).toContain('ref={modelChipRef}');
    expect(composer).toContain('modelChipRef as RefObject<HTMLElement | null>');
    // Send semantics stay on the real button.
    expect(composer).toContain('aria-label="Send prompt"');
    expect(composer).toContain('<MetalSendButton');
    // MetalFx spreads `style` before its own `opacity`, so disabled dimming lives on the wrapper.
    expect(composer).toContain("disabled && 'opacity-75'");
    expect(composer).not.toContain('style={{ opacity: disabled ? 0.45 : 1 }}');
    // MetalFx normalizes the child's background to transparent, so text-background makes the arrow invisible.
    expect(composer).toContain('text-foreground');
    expect(composer).not.toContain('bg-foreground text-background');
  });

  it('keeps index.html free of inline <style> tags so Tauri CSP allows runtime styles', () => {
    // Tauri 2 stamps a nonce on inline `<style>` tags in `index.html`, which makes
    // WebKitGTK ignore `'unsafe-inline'` and blocks metal-fx, border-beam, and
    // other runtime `<style>` injections in packaged builds.
    const html = source('index.html');
    expect(html).not.toMatch(/<style[\s>]/i);
    expect(html).toContain('href="/boot.css"');
  });

  it('provides layered containment fallback for metal-fx in index.css', () => {
    const css = source('src/index.css');
    expect(css).toContain('@layer components');
    expect(css).toContain('.metal-fx-root');
    expect(css).toContain('.metal-fx-canvas');
    expect(css).toContain('.metal-fx-content');
  });
});
