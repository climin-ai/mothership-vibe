import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('Keyboard-only focus rings', () => {
  const css = source('index.css');

  it('installs the input modality tracker at startup', () => {
    const main = source('main.tsx');
    expect(main).toContain("import { initializeInputModality } from './lib/input-modality';");
    expect(main).toContain('initializeInputModality();');

    const modality = source('lib/input-modality.ts');
    expect(modality).toContain("root.dataset.inputModality = 'pointer'");
    expect(modality).toContain("root.dataset.inputModality = 'keyboard'");
    expect(modality).toContain("window.addEventListener('pointerdown', onPointerDown, true)");
    expect(modality).toContain("window.addEventListener('keydown', onKeyDown, true)");
    expect(modality).toContain("event.key === 'Tab'");
    expect(modality).toContain('isEditableTarget(event.target)');
  });

  it('suppresses focus-visible outlines in pointer modality only', () => {
    expect(css).toMatch(
      /html\[data-input-modality='pointer'\]\s+:focus-visible\s*\{[^}]*outline-width:\s*0;[^}]*outline-style:\s*none;/s,
    );
    // Keyboard rings stay: the base :focus-visible rule is unchanged.
    expect(css).toMatch(
      /:focus-visible\s*\{[^}]*outline-width:\s*2px;[^}]*outline-color:\s*var\(--ring\);/s,
    );
  });

  it('keeps the composer border calm when focused by pointer', () => {
    expect(css).toMatch(
      /html\[data-input-modality='pointer'\]\s+\.composer-surface:focus-within:not\(\.border-error-border\):not\(\.border-ring\)\s*\{[^}]*border-color:\s*var\(--border-strong\);/s,
    );
  });
});
