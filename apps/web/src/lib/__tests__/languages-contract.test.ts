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

    const cockpit = read('cockpit.md');
    expect(cockpit).toContain('**Status:** Proposal');
    expect(cockpit).toContain('The Cockpit is the first screen users see');
    expect(cockpit).toContain('Verification results');
    for (const step of ['C0', 'C1', 'C2', 'C3']) {
      expect(cockpit).toContain(`| ${step} |`);
    }

    const vibe = read('vibe.md');
    expect(vibe).toContain('**Status:** Proposal');
    expect(vibe).toContain('Vibe mode');
    expect(vibe).toContain('Verification results');
    for (let i = 0; i <= 11; i += 1) {
      expect(vibe).toContain(`## VB-${i} —`);
    }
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
    expect(agents).toContain('cockpit.md');
    expect(agents).toContain('vibe.md');
    const pkg = JSON.parse(read('package.json')) as { scripts: Record<string, string> };
    expect(pkg.scripts.lint).toContain('scripts/check-languages.mjs');
    expect(pkg.scripts['check:languages']).toContain('scripts/check-languages.mjs');
  });

  it('pins the Cockpit and Vibe-mode governance rules', () => {
    const agents = read('AGENTS.md');
    // Source-of-truth order places the two specs right after PRD.md.
    expect(agents).toMatch(/3\. `cockpit\.md`/);
    expect(agents).toMatch(/4\. `vibe\.md`/);
    // Binding rules from cockpit.md / vibe.md.
    expect(agents).toContain('C0 → C1 → C2 → C3');
    expect(agents).toContain('Phase 0 VB-0 first');
    expect(agents).toContain('one engine, three profiles');
    expect(agents).toContain("Chat Mode and Code Mode keep today's defaults");
    expect(agents).toContain('the Cockpit starts things and decides nothing');
    expect(agents).toContain('`cost` is `null` unless pricing is known');
    expect(agents).toContain('Do not build Vibe Mode features before VB-0');
    expect(agents).toContain('"Coming soon" label until then');
    expect(agents).toContain('do not add an eighth locked tool');
    expect(agents).toContain('`ask_user`');

    // PLAN.md carries every C0–C3 and VB-0…VB-11 slice.
    const plan = read('PLAN.md');
    expect(plan).toContain('cockpit.md');
    expect(plan).toContain('vibe.md');
    for (const id of [
      'C0',
      'C1',
      'C2',
      'C3',
      'VB-0',
      'VB-1',
      'VB-2',
      'VB-3',
      'VB-4',
      'VB-5',
      'VB-6',
      'VB-7',
      'VB-8',
      'VB-9',
      'VB-10',
      'VB-11',
    ]) {
      expect(plan).toMatch(new RegExp(`^- \\[[ xX]\\] \\*\\*${id}\\b`, 'm'));
    }

    // PRD and README reference both specs; the PRD carries the Sam persona + three modes.
    const prd = read('PRD.md');
    expect(prd).toContain('cockpit.md');
    expect(prd).toContain('vibe.md');
    expect(prd).toContain('Sam, the idea-first builder');
    expect(prd).toContain('Three modes');
    const readme = read('README.md');
    expect(readme).toContain('cockpit.md');
    expect(readme).toContain('vibe.md');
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
      for (const doc of ['languages.md', 'future-requirements.md', 'cockpit.md', 'vibe.md']) {
        expect(result.stderr).toContain(`${doc} is missing`);
        expect(result.stderr).toContain(`AGENTS.md does not reference ${doc}`);
      }
    } finally {
      fs.rmSync(bare, { recursive: true, force: true });
    }
  });

  it('fails closed when a Cockpit/Vibe step is missing from its spec or from PLAN.md', () => {
    const root = fs.mkdtempSync(path.join(os.tmpdir(), 'mv-specs-'));
    try {
      writeFixture(root, 'AGENTS.md', 'languages.md future-requirements.md cockpit.md vibe.md\n');
      writeFixture(root, 'PRD.md', 'cockpit.md vibe.md\n');
      writeFixture(root, 'README.md', 'cockpit.md vibe.md\n');
      writeFixture(root, 'languages.md', '# languages\n');
      writeFixture(root, 'future-requirements.md', '# future\n');
      // cockpit.md defines C0–C2 only; vibe.md defines VB-0 only.
      writeFixture(root, 'cockpit.md', '| C0 | a |\n| C1 | b |\n| C2 | c |\n');
      writeFixture(root, 'vibe.md', '## VB-0 — Vibe mode\n');
      // PLAN.md references both docs and carries C0–C2 + VB-0, but not C3 / VB-1.
      writeFixture(
        root,
        'PLAN.md',
        '# PLAN\nSee cockpit.md and vibe.md.\n' +
          ['C0', 'C1', 'C2', 'VB-0'].map((id) => `- [ ] **${id} — slice** · Deps: none\n`).join(''),
      );

      const result = runChecker(root);
      expect(result.status).toBe(1);
      expect(result.stderr).toContain('cockpit.md is missing its build step C3');
      expect(result.stderr).toContain('vibe.md is missing its build step VB-1');
      expect(result.stderr).toContain('PLAN.md has no C3 slice for cockpit.md');
      expect(result.stderr).toContain('PLAN.md has no VB-1 slice for vibe.md');
    } finally {
      fs.rmSync(root, { recursive: true, force: true });
    }
  });
});
