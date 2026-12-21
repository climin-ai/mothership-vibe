import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const webRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) =>
  fs.readFileSync(path.join(webRoot, relative), 'utf8');

describe('beUI motion/button adoption: spring-press + stateful button', () => {
  it('keeps the full variant/size API with the polish tokens', () => {
    const button = source('components/ui/button.tsx');
    for (const variant of ['default', 'outline', 'secondary', 'ghost', 'destructive', 'link']) {
      expect(button).toContain(`${variant}:`);
    }
    for (const size of ['default', 'xs', 'sm', 'lg', 'icon', "'icon-xs'", "'icon-sm'", "'icon-lg'"]) {
      expect(button).toContain(`${size}:`);
    }
    expect(button).toContain('disabled:bg-muted disabled:text-muted-foreground');
    expect(button).toContain('hover:bg-primary-hover');
    expect(button).not.toContain('disabled:opacity-50');
    expect(button).toContain('rounded-md');
  });

  it('adds the beUI spring press and retires the CSS active translate', () => {
    const button = source('components/ui/button.tsx');
    expect(button).toContain('SPRING_PRESS');
    expect(button).toContain('useReducedMotion');
    expect(button).toContain('whileTap={pressable ? PRESS_SCALE : undefined}');
    // Press feedback is transform-only motion; the old CSS press translate is
    // gone so the two never double up.
    expect(button).not.toContain('active:not-aria-[haspopup]:translate-y-px');
    // No tap scale for disabled buttons or menu triggers, and reduced motion
    // is honored.
    expect(button).toContain("!disabled && !hasPopup && !reduce");
  });

  it('renders through the motion element without clobbering type="submit"', () => {
    const button = source('components/ui/button.tsx');
    // The motion element in `render` carries no `type`, so a caller's
    // type="submit" (ModelProviderModal, SettingsDialog, FloatingComposer)
    // reaches the DOM unchanged via ButtonPrimitive's prop merge.
    expect(button).toContain('render={\n        <motion.button');
    expect(button).not.toMatch(/<motion\.button[^>]*type=/);
  });

  it('wires the stateful button only where real async transitions exist', () => {
    for (const file of [
      'components/modals/RevertTurnDialog.tsx',
      'components/canvas/DiffViewerCard.tsx',
      'components/modals/ModelProviderModal.tsx',
    ]) {
      expect(source(file)).toContain('StatefulButton');
    }
    // The wired sites keep their form semantics: the provider modal's add
    // button still submits.
    const modal = source('components/modals/ModelProviderModal.tsx');
    expect(modal).toContain('type="submit"');
  });

  it('keeps metallic/magnetic unwired (DESIGN.md §2.1/§4 conflicts)', () => {
    const walk = (dir: string): string[] =>
      fs
        .readdirSync(path.join(webRoot, dir), { withFileTypes: true })
        .flatMap((entry) =>
          entry.isDirectory()
            ? walk(path.posix.join(dir, entry.name))
            : [path.posix.join(dir, entry.name)],
        );
    const sources = walk('.');
    const importers = sources.filter((file) => {
      if (file.includes('__tests__') || file.includes('/index') || file.includes('motion/button/')) {
        return false;
      }
      const code = fs.readFileSync(path.join(webRoot, file), 'utf8');
      return /MetallicButton|MagneticButton/.test(code);
    });
    expect(importers).toEqual([]);
  });
});
