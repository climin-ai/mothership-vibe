import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import {
  CitationList,
  safeHref,
  type CitationItem,
} from '@/components/agents/citations';

function render(citations: CitationItem[]): string {
  return renderToStaticMarkup(
    createElement(CitationList, { citations, idPrefix: 'test-citations' }),
  );
}

describe('HD-4 citation link allowlist', () => {
  it('accepts only absolute http(s) hrefs', () => {
    expect(safeHref('https://example.com/doc')).toBe('https://example.com/doc');
    expect(safeHref('http://example.com')).toBe('http://example.com/');
    expect(safeHref('javascript:alert(1)')).toBeUndefined();
    expect(safeHref('data:text/html,<script>alert(1)</script>')).toBeUndefined();
    expect(safeHref('file:///etc/passwd')).toBeUndefined();
    expect(safeHref('/relative/path')).toBeUndefined();
    expect(safeHref('//example.com/page')).toBeUndefined();
    expect(safeHref('')).toBeUndefined();
    expect(safeHref(undefined)).toBeUndefined();
  });

  it('renders unsafe citation URLs as plain rows without anchors', () => {
    const html = render([
      { id: 'c1', title: 'JS', url: 'javascript:alert(1)' },
      { id: 'c2', title: 'Data', url: 'data:text/html,<script>alert(1)</script>' },
      { id: 'c3', title: 'File', url: 'file:///etc/passwd' },
      { id: 'c4', title: 'Relative', url: '/docs/page' },
    ]);
    expect(html).not.toContain('<a ');
    expect(html).not.toContain('href=');
    expect(html).toContain('JS');
    expect(html).toContain('File');
  });

  it('renders an anchor for a safe https URL', () => {
    const html = render([
      { id: 'c1', title: 'Safe', url: 'https://example.com/doc' },
    ]);
    expect(html).toContain('href="https://example.com/doc"');
    expect(html).toContain('target="_blank"');
    expect(html).toContain('rel="noreferrer noopener"');
  });
});
