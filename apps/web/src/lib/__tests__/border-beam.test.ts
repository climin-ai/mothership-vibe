import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const webRoot = path.resolve(import.meta.dirname, '../../..');
const source = (relative: string) => fs.readFileSync(path.join(webRoot, relative), 'utf8');
const manifest = JSON.parse(fs.readFileSync(path.join(webRoot, 'package.json'), 'utf8')) as {
  dependencies?: Record<string, string>;
};

describe('Border beam on the composer', () => {
  it('installs the border-beam package', () => {
    expect(manifest.dependencies?.['border-beam']).toBeDefined();
  });

  it('wraps the composer in an active-aware BorderBeam', () => {
    const composer = source('src/components/composer/FloatingComposer.tsx');
    expect(composer).toContain("import { BorderBeam } from 'border-beam';");
    expect(composer).toContain('<BorderBeam');
    expect(composer).toContain('size="md"');
    expect(composer).toContain('colorVariant="colorful"');
    expect(composer).toContain('strength={0.8}');
    expect(composer).toContain('theme={beamTheme}');
    // The beam only runs while a run is streaming and motion is allowed.
    expect(composer).toContain('active={streaming && !reducedMotion}');
    expect(composer).toContain("window.matchMedia('(prefers-reduced-motion: reduce)')");
    expect(composer).toContain("document.documentElement.classList.contains('dark')");
  });
});
