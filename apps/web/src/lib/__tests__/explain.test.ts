import fs from 'node:fs';
import path from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { GlossaryText } from '@/components/agents/glossary-text';
import { MarkdownText } from '@/components/canvas/MarkdownText';
import { SummaryCard } from '@/components/canvas/SummaryCard';
import { filterSlashCommands } from '../composer-menus';
import {
  buildExplainCommandPrompt,
  buildExplainDiffPrompt,
  buildExplainErrorPrompt,
  buildExplainFilePrompt,
  buildExplainTextPrompt,
  isPathLikeExplainTarget,
  parseExplainCommand,
} from '../explain';

const webRoot = path.resolve(import.meta.dirname, '../..');
const repoRoot = path.resolve(webRoot, '../../..');
const source = (relative: string) => fs.readFileSync(path.join(webRoot, relative), 'utf8');
const repoSource = (relative: string) => fs.readFileSync(path.join(repoRoot, relative), 'utf8');

describe('VB-9 explain helpers', () => {
  it('parses the /explain command and identifies file-like targets', () => {
    expect(parseExplainCommand('/explain src/app.ts')).toEqual({ target: 'src/app.ts' });
    expect(parseExplainCommand('/EXPLAIN what does this error mean?')).toEqual({
      target: 'what does this error mean?',
    });
    expect(parseExplainCommand('/explain')).toEqual({ target: '' });
    expect(parseExplainCommand('/explained nope')).toBeNull();
    expect(parseExplainCommand('explain this')).toBeNull();

    expect(isPathLikeExplainTarget('src/app.ts')).toBe(true);
    expect(isPathLikeExplainTarget('@README.md')).toBe(true);
    expect(isPathLikeExplainTarget('../secret.ts')).toBe(false);
    expect(isPathLikeExplainTarget('what does this mean')).toBe(false);
  });

  it('builds a short beginner prompt with analogy, deeper offer and no changes', () => {
    const filePrompt = buildExplainFilePrompt('src/app.ts');
    for (const want of [
      'Explain the file `src/app.ts` for a beginner.',
      'Use read_file to inspect `src/app.ts`',
      'everyday analogy',
      'offer a deeper explanation',
      'plain words',
      'Avoid jargon',
      'Do not change any files or run commands.',
    ]) {
      expect(filePrompt).toContain(want);
    }

    const errorPrompt = buildExplainErrorPrompt([
      ...Array.from({ length: 70 }, (_, i) => `line ${i + 1}`),
      'Error: boom ``` fence',
    ]);
    expect(errorPrompt).toContain('Explain this error for a beginner:');
    expect(errorPrompt).toContain('line 70');
    expect(errorPrompt).not.toContain('line 10\n');
    expect(errorPrompt).toContain("Error: boom ''' fence");
    expect(errorPrompt).not.toContain('``` fence');
    expect(errorPrompt).toContain('what the error means');

    const diffPrompt = buildExplainDiffPrompt([
      { path: 'src/a.ts', additions: 12, deletions: 3, status: 'modified' },
      { path: 'src/new.ts', additions: 5, deletions: 0, status: 'added' },
    ]);
    expect(diffPrompt).toContain('Explain this diff for a beginner.');
    expect(diffPrompt).toContain('- src/a.ts [modified] (12 added, 3 removed)');
    expect(diffPrompt).toContain('src/new.ts');
    expect(diffPrompt).toContain('git_diff');
    expect(diffPrompt).toContain('Do not change any files or run commands.');

    const textPrompt = buildExplainTextPrompt('TypeError: undefined is not a function');
    expect(textPrompt).toContain('Explain this for a beginner:');
    expect(textPrompt).toContain('TypeError: undefined is not a function');
  });

  it('routes /explain targets: files in workspace sessions, pasted text in Chat Mode', () => {
    const code = buildExplainCommandPrompt('src/app.ts', 'code');
    expect(code).toContain('Explain the file `src/app.ts`');
    const vibe = buildExplainCommandPrompt('@src/app.ts', 'vibe');
    expect(vibe).toContain('Use read_file');
    const chat = buildExplainCommandPrompt('src/app.ts', 'chat');
    expect(chat).toContain('Explain this for a beginner:');
    expect(chat).toContain('src/app.ts');
    expect(chat).not.toContain('read_file');
    const pasted = buildExplainCommandPrompt('Error: cannot find module', 'code');
    expect(pasted).toContain('Explain this for a beginner:');
    expect(pasted).not.toContain('Use read_file');
    expect(buildExplainCommandPrompt('   ', 'code')).toBe('');
  });

  it('registers /explain in the composer slash menu', () => {
    const matches = filterSlashCommands('exp');
    expect(matches).toEqual([
      expect.objectContaining({ command: '/explain', action: 'explain' }),
    ]);
    expect(matches[0]?.description).toContain('read-only');
  });
});

describe('VB-9 glossary tooltips', () => {
  it('wraps glossary terms in tooltips and leaves other words plain', () => {
    const html = renderToStaticMarkup(
      createElement(GlossaryText, {
        text: 'A commit is like a save point; the diff shows what changed.',
      }),
    );
    expect(html).toContain('data-glossary-term="commit"');
    expect(html).toContain('data-glossary-term="diff"');
    expect(html).toContain('save point');
    expect(html).not.toContain('data-glossary-term="like"');
  });

  it('shares the VB-1 glossary in SummaryCard and Vibe assistant Markdown', () => {
    const summaryHtml = renderToStaticMarkup(
      createElement(SummaryCard, {
        summary: { changed: 'Fixed the build by updating a dependency.' },
      }),
    );
    expect(summaryHtml).toContain('data-glossary-term="build"');
    expect(summaryHtml).toContain('data-glossary-term="dependency"');

    const marked = renderToStaticMarkup(
      createElement(MarkdownText, {
        text: 'A commit saves a snapshot of the branch.',
        glossary: true,
      }),
    );
    expect(marked).toContain('data-glossary-term="commit"');
    expect(marked).toContain('data-glossary-term="branch"');

    const plain = renderToStaticMarkup(
      createElement(MarkdownText, { text: 'A commit saves a branch.', glossary: false }),
    );
    expect(plain).not.toContain('data-glossary-term=');

    const card = source('components/canvas/SummaryCard.tsx');
    expect(card).toContain('GlossaryText');
    const markdown = source('components/canvas/MarkdownText.tsx');
    expect(markdown).toContain('GlossaryText');
    expect(markdown).toContain('glossary?: boolean');
    const feed = source('components/canvas/AgentFeed.tsx');
    expect(feed).toContain('glossary={vibeMode}');
    const glossary = source('lib/glossary.ts');
    for (const term of ['commit', 'branch', 'dependency', 'port', 'build', 'api', 'function', 'repository']) {
      expect(glossary).toContain(`${term}:`);
    }
  });
});

describe('VB-9 explain mode wiring', () => {
  it('wires /explain through the composer and AgentWorkspace with explain: true', () => {
    const menus = source('lib/composer-menus.ts');
    expect(menus).toContain("command: '/explain'");
    expect(menus).toContain("action: 'explain'");
    const composer = source('components/composer/FloatingComposer.tsx');
    expect(composer).toContain("command.command === '/explain'");
    expect(composer).toContain("const next = '/explain '");
    const workspace = source('components/canvas/AgentWorkspace.tsx');
    for (const snippet of [
      'parseExplainCommand',
      'buildExplainCommandPrompt',
      'sendExplainPrompt',
      'explainNextRef.current = true',
      '...(explain ? { explain: true } : {})',
      'queuedExplainPrompt',
      'setQueuedExplainPrompt',
      "setInput('/explain ')",
    ]) {
      expect(workspace).toContain(snippet);
    }
    const store = source('store/session-store.tsx');
    expect(store).toContain('queuedExplainPrompt');
    expect(store).toContain('setQueuedExplainPrompt');
  });

  it('adds Explain this actions on files, errors and diffs', () => {
    const files = source('components/inspector/FilesPanel.tsx');
    expect(files).toContain('data-explain-file');
    expect(files).toContain('buildExplainFilePrompt');
    expect(files).toContain('setQueuedExplainPrompt');
    const preview = source('components/inspector/PreviewPanel.tsx');
    expect(preview).toContain('data-explain-error');
    expect(preview).toContain('buildExplainErrorPrompt');
    expect(preview).toContain('setQueuedExplainPrompt');
    const turnDiff = source('components/canvas/TurnDiffCard.tsx');
    expect(turnDiff).toContain('data-explain-diff');
    expect(turnDiff).toContain('buildExplainDiffPrompt');
    expect(turnDiff).toContain('onExplain?: (prompt: string) => void');
    expect(source('components/canvas/AgentFeed.tsx')).toContain('onExplain={onExplain}');
    expect(source('components/canvas/AgentWorkspace.tsx')).toContain('onExplain={setQueuedExplainPrompt}');
    const diffViewer = source('components/canvas/DiffViewerCard.tsx');
    expect(diffViewer).toContain('data-explain-diff');
    expect(diffViewer).toContain('buildExplainDiffPrompt');
    expect(diffViewer).toContain('onExplain?: (prompt: string) => void');
    expect(source('components/inspector/FilesPanel.tsx')).toContain('<DiffViewerCard onExplain={setQueuedExplainPrompt} />');
  });

  it('forces explain turns read-only and adds the beginner prompt in Go', () => {
    const prompts = repoSource('apps/server-go/internal/agent/prompts.go');
    for (const snippet of [
      'Explain bool',
      'func explainPromptGuidance',
      'Explanation mode (vibe.md VB-9)',
      'explain for a beginner in short, plain words',
      'everyday analogy',
      'offer a deeper explanation',
      'Do not change files or run commands.',
      'never leave jargon unexplained',
      'commit, branch, dependency, port, build, sandbox, checkpoint, diff and shell',
    ]) {
      expect(prompts).toContain(snippet);
    }
    const chat = repoSource('apps/server-go/internal/httpapi/chat.routes.go');
    for (const snippet of [
      'Explain  bool        `json:"explain"`',
      'if body.Explain {',
      'permission = string(policy.ModeReadOnly)',
      'Explain:        body.Explain',
      'workspace.IsGitRepo && !body.Explain',
    ]) {
      expect(chat).toContain(snippet);
    }
    const explainTest = repoSource('apps/server-go/internal/httpapi/explain_routes_test.go');
    expect(explainTest).toContain('TestExplainTurnIsReadOnlyAndUsesExplainPrompt');
  });
});
