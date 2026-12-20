import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('Floating composer unified focus surface', () => {
  it('integrates the textarea into one composer surface without an inner pill', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain('composer-surface');
    expect(composer).toContain('composer-input');
    expect(composer).toContain('focus-within:border-ring');
    expect(composer).toContain('border-error-border');
    expect(composer).not.toContain('outline-none');

    const css = fs.readFileSync(path.join(srcRoot, 'index.css'), 'utf8');
    expect(css).toContain('.composer-surface .composer-input');
    expect(css).toContain('border-radius: 0;');
    expect(css).toContain('box-shadow: none;');
    expect(css).toMatch(
      /\.composer-surface \.composer-input:focus,\s*\.composer-surface \.composer-input:focus-visible\s*\{[^}]*outline:\s*0;/s,
    );
    expect(css).toMatch(
      /html:not\(\[data-input-modality='pointer'\]\)\s+\.composer-surface:has\(\.composer-input:focus\)\s*\{[^}]*outline-width:\s*2px;[^}]*outline-style:\s*solid;[^}]*outline-color:\s*var\(--ring\);[^}]*outline-offset:\s*2px;/s,
    );
  });

  it('keeps the shared Textarea primitive focus behavior intact elsewhere', () => {
    const textarea = source('components/ui/textarea.tsx');
    expect(textarea).toContain('rounded-2xl');
    expect(textarea).toContain('focus-visible:border-ring');
    expect(textarea).toContain('focus-visible:outline-2');
    expect(textarea).toContain('focus-visible:outline-offset-2');
    expect(textarea).toContain('focus-visible:outline-ring');
  });

  it('keeps toolbar controls independently focusable and composer tokens solid', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain(
      'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
    );
    expect(composer).not.toMatch(/backdrop-blur|text-white|color-mix\(/);
  });
});
