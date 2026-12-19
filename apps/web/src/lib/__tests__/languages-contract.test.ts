import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

/**
 * languages.md is binding. These tests pin the enforcement, not the prose:
 * the static boundary checker must pass on this repo, must fail closed on a
 * seeded violation, and the binding docs must stay wired into AGENTS.md and
 * `pnpm lint`.
 */

const repoRoot = path.resolve(import.meta.dirname, '../../../../..');
const checker = path.join(repoRoot, 'scripts/check-languages.mjs');
const read = (relative: string) => fs.readFileSync(path.join(repoRoot, relative), 'utf8');

function runChecker(root: string): { status: number; stdout: string; stderr: string } {
  try {
    const stdout = execFileSync(process.execPath, [checker, '--root', root], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    return { status: 0, stdout, stderr: '' };
  } catch (error) {
    const failure = error as { status?: number; stdout?: string; stderr?: string };
    return {
      status: failure.status ?? 1,
      stdout: String(failure.stdout ?? ''),
      stderr: String(failure.stderr ?? ''),
    };
  }
}

function writeFixture(root: string, relative: string, content: string): void {
  const target = path.join(root, relative);
  fs.mkdirSync(path.dirname(target), { recursive: true });
  fs.writeFileSync(target, content, 'utf8');
}

describe('languages.md enforcement', () => {
  it('keeps the binding docs at the repo root', () => {
    const languages = read('languages.md');
    expect(languages).toContain('**Status:** Binding');
    expect(languages).toContain('Only Go writes to SQLite');
    expect(languages).toContain('Only Go decides allow, ask or deny');

    const future = read('future-requirements.md');
    expect(future).toContain('Parking lot for ideas that are not scheduled yet');
    expect(future).toContain('How to promote an item');
  });

  it('passes on this repository', () => {
    const result = runChecker(repoRoot);
    expect(result.stderr).toBe('');
    expect(result.status).toBe(0);
    expect(result.stdout).toContain('[languages] ok');
  });

  it('is wired into AGENTS.md and pnpm lint', () => {
    const agents = read('AGENTS.md');
    expect(agents).toContain('languages.md');
    expect(agents).toContain('future-requirements.md');
    const pkg = JSON.parse(read('package.json')) as { scripts: Record<string, string> };
    expect(pkg.scripts.lint).toContain('scripts/check-languages.mjs');
    expect(pkg.scripts['check:languages']).toContain('scripts/check-languages.mjs');
  });

  it('fails closed on seeded violations and missing docs', () => {
    const root = fs.mkdtempSync(path.join(os.tmpdir(), 'mv-languages-'));
    try {
      writeFixture(root, 'AGENTS.md', 'Read languages.md and future-requirements.md.\n');
      writeFixture(
        root,
        'apps/web/src/leak.ts',
        "import fs from 'node:fs';\nexport const key = process.env.VIBE_MASTER_KEY;\n",
      );
      writeFixture(
        root,
        'apps/automation-py/vibe_automation/workflow.py',
        'import subprocess\ndata = open("x.txt").read()\n',
      );
      writeFixture(
        root,
        'apps/desktop/src-tauri/src/main.rs',
        'fn main() { let _ = reqwest::get("https://api.openai.com/v1/chat/completions"); }\n',
      );

      const result = runChecker(root);
      expect(result.status).toBe(1);
      expect(result.stderr).toContain('apps/web/src/leak.ts:1');
      expect(result.stderr).toContain('§6.4');
      expect(result.stderr).toContain('apps/web/src/leak.ts:2');
      expect(result.stderr).toContain('§6.6');
      expect(result.stderr).toContain('apps/automation-py/vibe_automation/workflow.py:1');
      expect(result.stderr).toContain('apps/automation-py/vibe_automation/workflow.py:2');
      expect(result.stderr).toContain('§6.3');
      expect(result.stderr).toContain('apps/desktop/src-tauri/src/main.rs:1');
      expect(result.stderr).toContain('§6.5');
    } finally {
      fs.rmSync(root, { recursive: true, force: true });
    }

    const bare = fs.mkdtempSync(path.join(os.tmpdir(), 'mv-languages-bare-'));
    try {
      writeFixture(bare, 'AGENTS.md', 'No references here.\n');
      const result = runChecker(bare);
      expect(result.status).toBe(1);
      expect(result.stderr).toContain('languages.md is missing');
      expect(result.stderr).toContain('future-requirements.md is missing');
      expect(result.stderr).toContain('AGENTS.md does not reference languages.md');
      expect(result.stderr).toContain('AGENTS.md does not reference future-requirements.md');
    } finally {
      fs.rmSync(bare, { recursive: true, force: true });
    }
  });
});
