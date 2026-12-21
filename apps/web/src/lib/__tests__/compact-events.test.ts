import { describe, expect, it } from 'vitest';
import { formatCompactNotice, readCitationPart, readCompactEvent } from '@/lib/compact-events';

describe('compact-events', () => {
  it('parses valid compact_recommended and auto_compacted chunks', () => {
    expect(
      readCompactEvent({
        type: 'data-compact',
        data: {
          event: 'compact_recommended',
          context_tokens: 112400,
          context_limit: 128000,
        },
      }),
    ).toEqual({
      event: 'compact_recommended',
      contextTokens: 112400,
      contextLimit: 128000,
    });

    expect(
      readCompactEvent({
        type: 'data-compact',
        data: {
          event: 'auto_compacted',
          context_tokens: 9500,
          context_limit: 10000,
          summary: '  Summary text  ',
        },
      }),
    ).toEqual({
      event: 'auto_compacted',
      contextTokens: 9500,
      contextLimit: 10000,
      summary: 'Summary text',
    });
  });

  it('rejects non-compact or malformed payloads', () => {
    expect(readCompactEvent({ type: 'data-run', data: {} })).toBeNull();
    expect(readCompactEvent({ type: 'data-compact', data: null })).toBeNull();
    expect(
      readCompactEvent({
        type: 'data-compact',
        data: { event: 'unknown', context_tokens: 100, context_limit: 200 },
      }),
    ).toBeNull();
    expect(
      readCompactEvent({
        type: 'data-compact',
        data: { event: 'compact_recommended', context_tokens: -1, context_limit: 200 },
      }),
    ).toBeNull();
  });

  it('formats readable notices', () => {
    expect(
      formatCompactNotice({
        event: 'compact_recommended',
        contextTokens: 112400,
        contextLimit: 128000,
      }),
    ).toBe('Context is nearing the limit (112k / 128k tokens). Summarize to continue cleanly.');

    expect(
      formatCompactNotice({
        event: 'auto_compacted',
        contextTokens: 8600,
        contextLimit: 10000,
      }),
    ).toBe('Conversation auto-compacted at 8.6k / 10k tokens.');
  });

  it('parses valid http(s) citation parts and rejects unsafe URLs', () => {
    expect(
      readCitationPart(
        {
          type: 'data-citation',
          data: {
            url: 'https://example.com/doc',
            title: 'Example Doc',
            cited_text: 'Quoted snippet',
          },
        },
        'c1',
      ),
    ).toEqual({
      id: 'c1',
      url: 'https://example.com/doc',
      title: 'Example Doc',
      snippet: 'Quoted snippet',
    });

    expect(
      readCitationPart(
        {
          type: 'data-citation',
          data: { url: 'javascript:alert(1)', title: 'Bad' },
        },
        'c2',
      ),
    ).toBeNull();
  });
});
