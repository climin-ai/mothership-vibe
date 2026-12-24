import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const srcRoot = path.resolve(import.meta.dirname, '../..');
const source = (relative: string) => fs.readFileSync(path.join(srcRoot, relative), 'utf8');

describe('MR-6 by-role usage UI', () => {
  it('extends the Usage breakdown with By role and maps logical role names', () => {
    const section = source('components/settings/UsageSection.tsx');
    expect(section).toContain("title: 'By role'");
    expect(section).toContain('rows: summary.by_role.map');
    expect(section).toContain("orchestrator: 'Orchestrator'");
    expect(section).toContain("executor: 'Executor'");
    expect(section).toContain("verifier: 'Verifier'");
    expect(section).toContain("judge: 'Judge'");
    expect(section).toContain("fallback: 'Fallback'");
    // Keeps the shared usage summary type (by_role) and privacy rule.
    expect(section).toContain('UsageSummary');
    expect(section).toContain('No prompt or response text');
  });
});
