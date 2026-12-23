import { describe, expect, it } from 'vitest';
import { stripVibeControlBlocks } from '../vibe-blocks';

describe('Vibe streaming control blocks', () => {
  it('hides a trailing summary block and keeps the prose before it', () => {
    const text = 'Done.\n\n--- summary ---\nchanged: Added the page\nwhy: It works\ncheck: Open it';
    expect(stripVibeControlBlocks(text)).toBe('Done.');
  });

  it('hides a trailing plan block even when the JSON is still streaming', () => {
    const text = 'Here is a plan.\n\n--- plan ---\n{"goal": "Build a page", "steps": [';
    expect(stripVibeControlBlocks(text)).toBe('Here is a plan.');
  });

  it('leaves ordinary prose and mid-line dashes untouched', () => {
    expect(stripVibeControlBlocks('A plain reply.')).toBe('A plain reply.');
    expect(stripVibeControlBlocks('Use --- summary --- only in prompts, not prose.')).toBe(
      'Use --- summary --- only in prompts, not prose.',
    );
  });

  it('handles a block at the very start and CRLF line endings', () => {
    expect(stripVibeControlBlocks('--- summary ---\nchanged: x')).toBe('');
    expect(stripVibeControlBlocks('Line one\r\n--- plan ---\r\n{}')).toBe('Line one');
  });
});
