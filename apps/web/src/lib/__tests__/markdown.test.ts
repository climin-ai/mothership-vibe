import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { MarkdownText } from '@/components/canvas/MarkdownText';
import { parseMarkdown, parseMarkdownInline } from '../markdown';

function render(markdown: string): string {
  return renderToStaticMarkup(createElement(MarkdownText, { text: markdown }));
}

describe('parseMarkdown', () => {
  it('parses headings, paragraphs and horizontal rules', () => {
    const blocks = parseMarkdown('# Title\n\nSome **bold** text.\n\n---\n\n## Second\n\n### Third');

    expect(blocks.map((block) => block.type)).toEqual([
      'heading',
      'paragraph',
      'hr',
      'heading',
      'heading',
    ]);
    expect(blocks[0]).toMatchObject({ type: 'heading', level: 1 });
    expect(blocks[3]).toMatchObject({ type: 'heading', level: 2 });
    expect(blocks[4]).toMatchObject({ type: 'heading', level: 3 });
  });

  it('parses bold, italic and inline code', () => {
    expect(parseMarkdownInline('Hello **bold** and *italic* and `code`')).toEqual([
      { type: 'text', text: 'Hello ' },
      { type: 'bold', children: [{ type: 'text', text: 'bold' }] },
      { type: 'text', text: ' and ' },
      { type: 'italic', children: [{ type: 'text', text: 'italic' }] },
      { type: 'text', text: ' and ' },
      { type: 'code', text: 'code' },
    ]);
  });

  it('parses fenced code blocks with their language', () => {
    const blocks = parseMarkdown('```ts\nconst x = 1 < 2;\n```');

    expect(blocks).toEqual([{ type: 'code', language: 'ts', code: 'const x = 1 < 2;' }]);
  });

  it('keeps an inner triple-backtick example inside a ```markdown block as one code block', () => {
    const blocks = parseMarkdown(
      [
        '```markdown',
        '# Guide',
        '',
        '```bash',
        'git clone https://github.com/climin-ai/orbit-status-demo.git',
        '```',
        '',
        'Done.',
        '```',
      ].join('\n'),
    );

    expect(blocks).toHaveLength(1);
    expect(blocks[0]).toEqual({
      type: 'code',
      language: 'markdown',
      code: [
        '# Guide',
        '',
        '```bash',
        'git clone https://github.com/climin-ai/orbit-status-demo.git',
        '```',
        '',
        'Done.',
      ].join('\n'),
    });
    expect(blocks.some((block) => block.type === 'paragraph')).toBe(false);
  });

  it('keeps nested fences with whitespace before the info string inside a ```markdown block', () => {
    const blocks = parseMarkdown(
      [
        '```markdown',
        '# Guide',
        '``` bash',
        'git clone https://github.com/climin-ai/orbit-status-demo.git',
        '```',
        'Done.',
        '```',
      ].join('\n'),
    );

    expect(blocks).toHaveLength(1);
    expect(blocks[0]).toMatchObject({ type: 'code', language: 'markdown' });
    if (blocks[0]?.type === 'code') {
      expect(blocks[0].code).toContain('``` bash');
      expect(blocks[0].code).toContain('Done.');
    }
  });

  it('keeps inner triple-backticks inside a 4-backtick block until the matching closing fence', () => {
    const blocks = parseMarkdown(
      [
        '````markdown',
        '```bash',
        'echo nested',
        '```',
        'still inside',
        '````',
        '',
        'After the block.',
      ].join('\n'),
    );

    expect(blocks).toHaveLength(2);
    expect(blocks[0]).toEqual({
      type: 'code',
      language: 'markdown',
      code: ['```bash', 'echo nested', '```', 'still inside'].join('\n'),
    });
    expect(blocks[1]).toMatchObject({ type: 'paragraph' });
  });

  it('renders an unclosed fenced block cleanly through EOF', () => {
    const blocks = parseMarkdown('```ts\nconst unfinished = true;\nmore();');

    expect(blocks).toEqual([
      { type: 'code', language: 'ts', code: 'const unfinished = true;\nmore();' },
    ]);
  });

  it('supports tilde fences with variable lengths', () => {
    const blocks = parseMarkdown('~~~md\n# Inside\n~~~\n\nOutside');

    expect(blocks).toHaveLength(2);
    expect(blocks[0]).toEqual({ type: 'code', language: 'md', code: '# Inside' });
    expect(blocks[1]).toMatchObject({ type: 'paragraph' });
  });

  it('parses bullet and numbered lists', () => {
    const blocks = parseMarkdown('- one\n- **two**\n\n1. first\n2. second');

    expect(blocks[0]).toMatchObject({ type: 'list', ordered: false });
    expect(blocks[1]).toMatchObject({ type: 'list', ordered: true });
    if (blocks[0]?.type === 'list') expect(blocks[0].items).toHaveLength(2);
    if (blocks[1]?.type === 'list') expect(blocks[1].items).toHaveLength(2);
  });

  it('parses pipe tables with alignment and inline formatting', () => {
    const blocks = parseMarkdown('| Name | Value |\n| :--- | ---: |\n| **A** | `1` |\n| B | 2 |');

    expect(blocks).toHaveLength(1);
    expect(blocks[0]).toMatchObject({
      type: 'table',
      align: ['start', 'end'],
    });
    if (blocks[0]?.type === 'table') {
      expect(blocks[0].headers).toHaveLength(2);
      expect(blocks[0].rows).toHaveLength(2);
      expect(blocks[0].rows[0]?.[0]?.[0]).toEqual({
        type: 'bold',
        children: [{ type: 'text', text: 'A' }],
      });
    }
  });
});

describe('MarkdownText rendering', () => {
  it('renders headings, formatting, code blocks, lists, rules and tables', () => {
    const html = render(
      [
        '# Heading',
        '',
        'Paragraph with **bold**, *italic* and `inline`.',
        '',
        '```ts',
        'const x = 1 < 2;',
        '```',
        '',
        '- one',
        '- two',
        '',
        '---',
        '',
        '| Name | Value |',
        '| :--- | ---: |',
        '| A | 1 |',
      ].join('\n'),
    );

    expect(html).toContain('<h1');
    expect(html).toContain('Heading');
    expect(html).toContain('<strong');
    expect(html).toContain('<em');
    expect(html).toContain('<code');
    expect(html).toContain('overflow-x-auto');
    expect(html).toContain('bg-background');
    expect(html).toContain('border-border');
    expect(html).toContain('font-mono');
    expect(html.replace(/<[^>]+>/g, '')).toContain('const x = 1 &lt; 2;');
    expect(html).toContain('<ul');
    expect(html).toContain('<hr');
    expect(html).toContain('<table');
    expect(html).toContain('text-start');
    expect(html).toContain('text-end');
  });

  it('renders a Copy control on fenced code blocks', () => {
    const html = render('```ts\nconst x = 1;\n```');

    // beUI CodeBlock: icon-only copy with an accessible label and a visible
    // focus ring.
    expect(html).toContain('aria-label="Copy code"');
    expect(html).toContain('type="button"');
    expect(html).toContain('focus-visible:ring-2 focus-visible:ring-ring');
    expect(html).not.toContain('Copied ✓');
  });

  it('keeps raw HTML and script tags as escaped text, never markup', () => {
    const html = render('<script>alert("x")</script>\n\n<img src=x onerror=alert(1)>');

    expect(html).not.toContain('<script');
    expect(html).not.toContain('<img');
    expect(html).toContain('&lt;script&gt;');
    expect(html).toContain('&lt;img');
  });
});
