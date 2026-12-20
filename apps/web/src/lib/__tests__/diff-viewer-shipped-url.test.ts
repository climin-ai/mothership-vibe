import { describe, expect, it } from 'vitest';
import { safePullRequestUrl } from '../shipped-prs';

describe('safePullRequestUrl', () => {
  it('accepts only strict GitHub pull request URLs', () => {
    expect(safePullRequestUrl('https://github.com/climin-ai/mothership-vibe/pull/12')).toBe(
      'https://github.com/climin-ai/mothership-vibe/pull/12',
    );
  });

  it('rejects other schemes, hosts and paths', () => {
    expect(safePullRequestUrl('javascript:alert(1)')).toBeNull();
    expect(safePullRequestUrl('https://evil.example/o/r/pull/1')).toBeNull();
    expect(safePullRequestUrl('https://github.com/o/r/issues/1')).toBeNull();
    expect(safePullRequestUrl('https://github.com/o/r/pull/abc')).toBeNull();
    expect(safePullRequestUrl(null)).toBeNull();
    expect(safePullRequestUrl(undefined)).toBeNull();
  });
});
