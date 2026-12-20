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
    expect(composer).toContain('preset="chromatic"');
    expect(composer).toContain('theme={theme}');
    expect(composer).toContain('strength={0.9}');
    expect(composer).toContain('innerShadow');
    expect(composer).toContain('reflectionTargets={reflectionTargets}');
    expect(composer).toContain('useMetalBend(ref');
    // The shader ignores prefers-reduced-motion on its own, so pause it ourselves.
    expect(composer).toContain('paused={reducedMotion}');
    expect(composer).toContain('disableGlow={reducedMotion}');
    // The model chip is the reflection target, memoised so reflections stay mounted.
    expect(composer).toContain('ref={modelChipRef}');
    expect(composer).toContain('modelChipRef as RefObject<HTMLElement | null>');
    // Send semantics stay on the real button.
    expect(composer).toContain('aria-label="Send prompt"');
    expect(composer).toContain('<MetalSendButton');
  });
});
