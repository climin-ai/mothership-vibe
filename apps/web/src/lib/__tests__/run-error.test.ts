import { describe, expect, it } from 'vitest';
import { readableRunError } from '../run-error';

/**
 * D1: a refused `/next` must read as a sentence in the toast, not as the raw
 * JSON error envelope the transport puts in `Error.message`.
 */
describe('readableRunError', () => {
  it('unwraps the API error envelope', () => {
    const caught = new Error(
      JSON.stringify({
        error: {
          code: 'CONFLICT',
          message: 'Ask mode is read-only, so /next will not run a task.',
        },
      }),
    );

    expect(readableRunError(caught)).toBe('Ask mode is read-only, so /next will not run a task.');
  });

  it('leaves a plain error message alone', () => {
    expect(readableRunError(new Error('Failed to fetch'))).toBe('Failed to fetch');
  });

  it('falls back when the failure is not an Error', () => {
    expect(readableRunError('nope')).toBe('Check the API key and try again.');
  });

  it('returns the raw message when the body is malformed JSON', () => {
    expect(readableRunError(new Error('{"error":'))).toBe('{"error":');
  });

  it('ignores an envelope without a message', () => {
    const caught = new Error(JSON.stringify({ error: { code: 'CONFLICT' } }));
    expect(readableRunError(caught)).toBe(caught.message);
  });
});
