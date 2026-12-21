import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const webRoot = path.resolve(import.meta.dirname, '../../..');
const source = (relative: string) => fs.readFileSync(path.join(webRoot, relative), 'utf8');
const manifest = JSON.parse(fs.readFileSync(path.join(webRoot, 'package.json'), 'utf8')) as {
  dependencies?: Record<string, string>;
};

describe('Gooey (liquid-gooey) message width control', () => {
  it('keeps the package installed for future gooey surfaces', () => {
    expect(manifest.dependencies?.['liquid-gooey']).toBeDefined();
  });

  it('no longer renders the message width segmented control', () => {
    // The compact/wide choice was removed: the canvas has one width
    // (CANVAS_MAX_WIDTH) and Settings has no Liquid move indicator left.
    const settings = source('src/components/settings/SettingsDialog.tsx');
    expect(settings).not.toContain('Message width');
    expect(settings).not.toContain("import { Liquid } from 'liquid-gooey';");
  });
});
