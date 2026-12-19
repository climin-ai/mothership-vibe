import { describe, expect, it } from 'vitest';
import { tokenClass, tokenizeCode } from '../code-highlight';

describe('G5 code highlighting', () => {
  it('tokenizes keywords, strings, numbers and comments per line', () => {
    const lines = tokenizeCode('const answer = "hello" + 42; // note', 'ts');

    expect(lines).toHaveLength(1);
    expect(lines[0]?.number).toBe(1);
    expect(lines[0]?.tokens).toEqual(
      expect.arrayContaining([
        { kind: 'keyword', text: 'const' },
        { kind: 'string', text: '"hello"' },
        { kind: 'number', text: '42' },
        { kind: 'comment', text: '// note' },
      ]),
    );
  });

  it('tracks block comments across lines and preserves line numbers', () => {
    const lines = tokenizeCode('/* start\nstill comment\n*/ const x = 1', 'js');

    expect(lines.map((line) => line.number)).toEqual([1, 2, 3]);
    expect(lines[0]?.tokens[0]).toMatchObject({ kind: 'comment' });
    expect(lines[1]?.tokens[0]).toMatchObject({ kind: 'comment' });
    expect(lines[2]?.tokens[0]).toMatchObject({ kind: 'comment', text: '*/' });
    expect(
      lines[2]?.tokens.some((token) => token.kind === 'keyword' && token.text === 'const'),
    ).toBe(true);
  });

  it('maps every token kind to an approved DESIGN.md colour token', () => {
    const allowed = new Set([
      'text-royal-text',
      'text-emerald-text',
      'text-cherry-text',
      'text-amber-text',
      'text-ink-secondary',
      'text-ink',
    ]);
    for (const kind of ['plain', 'keyword', 'string', 'number', 'comment'] as const) {
      expect(allowed.has(tokenClass(kind))).toBe(true);
    }
  });
});
