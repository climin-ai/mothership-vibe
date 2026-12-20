import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const webRoot = path.resolve(import.meta.dirname, '../../..');
const source = (relative: string) => fs.readFileSync(path.join(webRoot, relative), 'utf8');
const manifest = JSON.parse(fs.readFileSync(path.join(webRoot, 'package.json'), 'utf8')) as {
  dependencies?: Record<string, string>;
};

describe('Gooey (liquid-gooey) message width control', () => {
  it('installs the liquid-gooey package', () => {
    expect(manifest.dependencies?.['liquid-gooey']).toBeDefined();
  });

  it('turns the message width segmented control into a Liquid move indicator', () => {
    const settings = source('src/components/settings/SettingsDialog.tsx');
    expect(settings).toContain("import { Liquid } from 'liquid-gooey';");
    expect(settings).toContain('<Liquid');
    expect(settings).toContain('fill="var(--muted)"');
    expect(settings).toContain('<Liquid.Item effect="move"');
    expect(settings).toContain('move={{ stretch: 0.6, trail: 0.35 }}');
    // The indicator is driven by the saved preference and snaps under reduced motion.
    expect(settings).toContain("preferences.timelineWidth === 'wide' ? 92 : 0");
    expect(settings).toContain('motion-reduce:transition-none');
  });
});
