import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { isPullRequestUrl } from '../ship-recovery';

const source = fs.readFileSync(
  path.resolve(import.meta.dirname, '../../components/canvas/DiffViewerCard.tsx'),
  'utf8',
);

describe('AUD-06 DiffViewerCard shipped PR URL validation', () => {
  it('accepts only GitHub pull request URLs and rejects unsafe/non-GitHub URLs', () => {
    expect(isPullRequestUrl('https://github.com/owner/name/pull/7')).toBe(true);
    expect(isPullRequestUrl('https://github.com/owner/name/pull/123456')).toBe(true);
    expect(isPullRequestUrl('https://evil.example/owner/name/pull/7')).toBe(false);
    expect(isPullRequestUrl('javascript:alert(1)')).toBe(false);
    expect(isPullRequestUrl('http://github.com/owner/name/pull/7')).toBe(false);
    expect(
      isPullRequestUrl('https://github.com/owner/name/pull/7?redirect=https://evil.example'),
    ).toBe(false);
  });

  it('validates shipped.url when storing and guards every shipped href with a non-link fallback', () => {
    expect(source).toContain('isPullRequestUrl(result.pr_url) ? result.pr_url : null');
    expect(source.match(/isPullRequestUrl\(shipped\.url\)/g)?.length).toBeGreaterThanOrEqual(2);

    const anchors = source.match(/href=\{shipped\.url\}/g)?.length ?? 0;
    const guards = source.match(/shipped\.url && isPullRequestUrl\(shipped\.url\)/g)?.length ?? 0;
    expect(anchors).toBeGreaterThanOrEqual(2);
    expect(guards).toBe(anchors);
    expect(source).toContain('role="status"');
    expect(source).toContain('PR #{shipped.number} Opened ✓');
  });
});
