#!/usr/bin/env node
/* global process, console */
/**
 * scripts/check-languages.mjs — mechanical enforcement of `languages.md` §6.
 *
 * `languages.md` is binding: Rust handles the OS, Go handles the brain, Python
 * handles scripting and analysis, TypeScript handles pixels. This script turns
 * the hard boundary rules that can be checked statically into a guard that runs
 * as part of `pnpm lint` (and in the Vitest suite via `languages-contract.test.ts`).
 *
 * Rules that need judgement (only Go decides allow/ask/deny, contracts defined
 * once) stay in the PR checklist in `languages.md` §9 and are reviewed by humans.
 *
 * Usage:
 *   node scripts/check-languages.mjs [--root <dir>]
 *
 * Exits 0 when the repository is clean, 1 when any violation is found.
 */

import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(SCRIPT_DIR, '..');

/** Directories that are never source code. */
const SKIP_DIRS = new Set([
  'node_modules',
  'dist',
  'build',
  'target',
  '.git',
  '__pycache__',
  '.venv',
]);

/**
 * `apps/web/src/lib/theme-bootstrap.ts` is a Vite build plugin (it emits the
 * pre-paint `/theme.js` asset), not browser code — recorded in languages.md §8.
 */
const TS_BUILD_PLUGIN_ALLOWLIST = new Set(['apps/web/src/lib/theme-bootstrap.ts']);

function isTestFile(relPath) {
  return (
    /(^|\/)__tests__\//.test(relPath) ||
    /\.(test|spec)\.[cm]?[jt]sx?$/.test(relPath) ||
    /(^|\/)tests\//.test(relPath) ||
    /(^|\/)conftest\.py$/.test(relPath)
  );
}

function walk(root, relDir, extensions, out) {
  const absDir = path.join(root, relDir);
  if (!fs.existsSync(absDir)) return;
  for (const entry of fs.readdirSync(absDir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      if (SKIP_DIRS.has(entry.name)) continue;
      walk(root, path.posix.join(relDir, entry.name), extensions, out);
    } else if (entry.isFile()) {
      if (extensions.some((ext) => entry.name.endsWith(ext))) {
        out.push(path.posix.join(relDir, entry.name));
      }
    }
  }
}

function collectFiles(root, dirs, extensions) {
  const files = [];
  for (const dir of dirs) {
    const abs = path.join(root, dir);
    if (!fs.existsSync(abs)) continue;
    if (fs.statSync(abs).isFile()) {
      files.push(dir);
      continue;
    }
    walk(root, dir, extensions, files);
  }
  return files.sort();
}

function scanLines(root, relPath, patterns, onMatch) {
  const abs = path.join(root, relPath);
  let text;
  try {
    text = fs.readFileSync(abs, 'utf8');
  } catch {
    return;
  }
  const lines = text.split(/\r?\n/);
  for (let i = 0; i < lines.length; i += 1) {
    for (const pattern of patterns) {
      pattern.lastIndex = 0;
      const match = pattern.exec(lines[i]);
      if (match) {
        onMatch({ line: i + 1, snippet: lines[i].trim().slice(0, 160), match: match[0] });
        break;
      }
    }
  }
}

/**
 * The hard boundary rules from languages.md §6 that can be checked statically.
 * Each rule names the section it enforces and the directories it scans.
 * `patterns` is a list; a line matching any of them is a violation.
 */
const RULES = [
  {
    id: 'languages.md §6.1 — only Go writes to SQLite',
    message: 'SQLite access outside Go (the database is owned by apps/server-go/internal/db)',
    dirs: ['apps/web/src', 'apps/desktop/src-tauri', 'apps/automation-py', 'packages/shared/src'],
    extensions: ['.ts', '.tsx', '.rs', '.py', '.toml'],
    patterns: [
      /\b(better-sqlite3|node:sqlite|sqlite3|rusqlite|sqlx|sqlalchemy|modernc\.org\/sqlite)\b/i,
      // SQL statements are matched case-sensitively so prose like "select … from" is ignored.
      /\b(CREATE TABLE|INSERT INTO|DELETE FROM|UPDATE\s+\w+\s+SET|SELECT\s+\S+\s+FROM)\b/,
    ],
  },
  {
    id: 'languages.md §6.3 — Python reaches files, commands and LLMs only through Go',
    message: 'direct file, command, database or LLM access in the Python automation sidecar',
    dirs: ['apps/automation-py'],
    extensions: ['.py'],
    excludeTests: true,
    patterns: [
      /\b(import\s+sqlite3|from\s+sqlite3\b|import\s+subprocess|from\s+subprocess\b|os\.(system|popen|execv|execve|spawn\w*)|import\s+requests\b|from\s+requests\b|import\s+httpx\b|from\s+httpx\b|import\s+aiohttp\b|urllib\.request|import\s+openai\b|from\s+openai\b|import\s+anthropic\b|from\s+anthropic\b|import\s+litellm\b)/,
      /\bopen\s*\(/,
    ],
  },
  {
    id: 'languages.md §6.4 — TypeScript talks to Go over HTTP, and to Rust only for native actions',
    message:
      'disk, process or direct-network access in browser TypeScript (build plugins excepted)',
    dirs: ['apps/web/src'],
    extensions: ['.ts', '.tsx'],
    excludeTests: true,
    exclude: (rel) => TS_BUILD_PLUGIN_ALLOWLIST.has(rel),
    patterns: [
      /from\s+['"](node:fs|fs|node:fs\/promises|fs\/promises|node:child_process|child_process|node:net|net|node:http|http|node:https|https|node:dgram)['"]/,
      /require\(\s*['"](node:fs|fs|child_process|node:child_process)['"]\s*\)/,
    ],
  },
  {
    id: 'languages.md §6.6 — secrets never cross into TypeScript or Python',
    message: 'master key or encrypted secret column referenced outside Rust/Go',
    dirs: ['apps/web/src', 'packages/shared/src', 'apps/automation-py'],
    extensions: ['.ts', '.tsx', '.py'],
    excludeTests: true,
    patterns: [
      /\b(VIBE_MASTER_KEY|api_key_encrypted|github_pat_encrypted)\b/,
      /\bmaster_key\b(?!_created_at)/,
    ],
  },
  {
    id: 'languages.md §6.5 — Rust holds no business logic, only OS glue',
    message: 'database, LLM or HTTP-client code in the Rust shell (it only supervises sidecars)',
    dirs: ['apps/desktop/src-tauri'],
    extensions: ['.rs', '.toml'],
    patterns: [
      /\b(rusqlite|sqlx|reqwest|ureq|surf|chat\/completions|\/v1\/chat|openai|anthropic|PLAN\.md)\b/i,
    ],
  },
  {
    id: 'languages.md §6.7 — contracts are defined once in packages/shared',
    message: 'Zod schema declared outside packages/shared',
    dirs: ['apps/web/src'],
    extensions: ['.ts', '.tsx'],
    excludeTests: true,
    patterns: [/from\s+['"]zod['"]/],
  },
];

/** Docs that must exist at the repository root and be wired into AGENTS.md. */
const REQUIRED_DOCS = ['languages.md', 'future-requirements.md', 'cockpit.md', 'vibe.md'];

/** Proposal specs that must also be referenced from PRD.md and README.md. */
const SPEC_DOCS = ['cockpit.md', 'vibe.md'];

/** Build-step ids each spec defines and PLAN.md must carry as slices. */
const SPEC_STEPS = {
  'cockpit.md': ['C0', 'C1', 'C2', 'C3'],
  'vibe.md': [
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
  ],
};

function docViolation(rule, file, message) {
  return { rule, file, line: 0, snippet: '', message };
}

function hasSlice(planText, id) {
  const escaped = id.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  return new RegExp(`^- \\[[ xX]\\] \\*\\*${escaped}\\b`, 'm').test(planText);
}

function checkDocs(root) {
  const violations = [];
  for (const doc of REQUIRED_DOCS) {
    if (!fs.existsSync(path.join(root, doc))) {
      violations.push(
        docViolation(
          'docs — required files present',
          doc,
          `${doc} is missing from the repository root`,
        ),
      );
    }
  }

  const readIfPresent = (rel) => {
    const abs = path.join(root, rel);
    return fs.existsSync(abs) ? fs.readFileSync(abs, 'utf8') : null;
  };

  // AGENTS.md must wire every required doc.
  const agents = readIfPresent('AGENTS.md');
  if (agents !== null) {
    for (const doc of REQUIRED_DOCS) {
      if (!agents.includes(doc)) {
        violations.push(
          docViolation(
            'docs — wired into AGENTS.md',
            'AGENTS.md',
            `AGENTS.md does not reference ${doc}`,
          ),
        );
      }
    }
  }

  // The proposal specs must keep their build steps and be wired into PLAN.md.
  for (const doc of SPEC_DOCS) {
    const text = readIfPresent(doc);
    if (text === null) continue;
    for (const id of SPEC_STEPS[doc]) {
      const present = new RegExp(`\\b${id.replace('-', '\\-')}\\b`).test(text);
      if (!present) {
        violations.push(
          docViolation('docs — build steps present', doc, `${doc} is missing its build step ${id}`),
        );
      }
    }
  }

  const plan = readIfPresent('PLAN.md');
  if (plan !== null) {
    for (const doc of SPEC_DOCS) {
      if (!plan.includes(doc)) {
        violations.push(
          docViolation('docs — wired into PLAN.md', 'PLAN.md', `PLAN.md does not reference ${doc}`),
        );
      }
      for (const id of SPEC_STEPS[doc]) {
        if (!hasSlice(plan, id)) {
          violations.push(
            docViolation(
              'docs — build steps wired into PLAN.md',
              'PLAN.md',
              `PLAN.md has no ${id} slice for ${doc}`,
            ),
          );
        }
      }
    }
  }

  for (const rel of ['PRD.md', 'README.md']) {
    const text = readIfPresent(rel);
    if (text === null) continue;
    for (const doc of SPEC_DOCS) {
      if (!text.includes(doc)) {
        violations.push(
          docViolation(`docs — referenced by ${rel}`, rel, `${rel} does not reference ${doc}`),
        );
      }
    }
  }
  return violations;
}

/**
 * Check a repository root against the static language-boundary rules.
 * Returns `{ violations, filesScanned }`.
 */
export function checkLanguages(root = REPO_ROOT) {
  const violations = [];
  let filesScanned = 0;

  for (const rule of RULES) {
    const files = collectFiles(root, rule.dirs, rule.extensions);
    for (const rel of files) {
      if (rule.excludeTests && isTestFile(rel)) continue;
      if (rule.exclude && rule.exclude(rel)) continue;
      filesScanned += 1;
      scanLines(root, rel, rule.patterns, (hit) => {
        violations.push({
          rule: rule.id,
          file: rel,
          line: hit.line,
          snippet: hit.snippet,
          message: rule.message,
        });
      });
    }
  }

  violations.push(...checkDocs(root));
  return { violations, filesScanned };
}

function main() {
  const rootFlag = process.argv.indexOf('--root');
  const root =
    rootFlag !== -1 && process.argv[rootFlag + 1]
      ? path.resolve(process.argv[rootFlag + 1])
      : REPO_ROOT;
  const { violations, filesScanned } = checkLanguages(root);

  if (violations.length === 0) {
    console.log(`[languages] ok — ${filesScanned} files checked against languages.md §6`);
    return 0;
  }

  console.error(`[languages] ${violations.length} violation(s) of languages.md §6:`);
  for (const v of violations) {
    const where = v.line > 0 ? `${v.file}:${v.line}` : v.file;
    console.error(`  ${where} — ${v.message} (${v.rule})`);
    if (v.snippet) console.error(`    ${v.snippet}`);
  }
  console.error('Fix the code, or update languages.md §8 with the exception in the same change.');
  return 1;
}

const invokedDirectly =
  process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);

if (invokedDirectly) {
  process.exitCode = main();
}
