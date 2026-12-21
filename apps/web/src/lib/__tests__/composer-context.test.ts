import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('ContextMeter lives in the composer', () => {
  it('sits next to the send/stop button, fed from the session telemetry', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain("import { ContextMeter } from '@/components/agents/context-meter';");
    expect(composer).toContain('<ContextMeter');
    expect(composer).toContain('latestRunContext(telemetry)');
    expect(composer).toContain('tokens: context.tokens');
    expect(composer).toContain('limit={context.limit}');
  });

  it('stays visible before the first run via the model catalog fallback', () => {
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain("getContextLimit,");
    expect(composer).toContain('const context = latestContext ?? catalogContext;');
    expect(composer).toContain(
      'getContextLimit(selectedProvider.slug, selectedModelId)',
    );
  });

  it('is gone from the main header', () => {
    const header = source('components/layout/MainHeader.tsx');
    expect(header).not.toContain('<ContextMeter');
    expect(header).not.toContain("from '@/components/agents/context-meter'");
  });
});
