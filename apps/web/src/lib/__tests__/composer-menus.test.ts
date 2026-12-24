import { describe, expect, it } from 'vitest';
import {
  filterFileMentions,
  filterSlashCommands,
  findFileMention,
  findSlashQuery,
  insertFileMention,
  SHELL_DISABLED_MESSAGE,
  shellDisabledSubmissionError,
  SLASH_COMMANDS,
} from '../composer-menus';

describe('G2 @file mentions', () => {
  it('detects @ at the start or after whitespace, not mid-word', () => {
    expect(findFileMention('@src/', 5)).toEqual({ start: 0, end: 5, query: 'src/' });
    expect(findFileMention('look at @src/app.ts', 19)).toEqual({
      start: 8,
      end: 19,
      query: 'src/app.ts',
    });
    expect(findFileMention('mail@example.com', 16)).toBeNull();
    expect(findFileMention('@src/app.ts', 4)).toEqual({ start: 0, end: 4, query: 'src' });
  });

  it('filters files by substring and caps the menu at 12', () => {
    const files = Array.from({ length: 20 }, (_, index) => `src/file-${index}.ts`);
    files.push('README.md');

    const matches = filterFileMentions(files, 'file');
    expect(matches).toHaveLength(12);
    expect(matches.every((path) => path.includes('file'))).toBe(true);
    expect(filterFileMentions(files, 'readme')).toEqual(['README.md']);
  });

  it('inserts @path cleanly and returns the next caret position', () => {
    const value = 'Please inspect @src/ap today';
    const caret = 'Please inspect @src/ap'.length;
    const token = findFileMention(value, caret);
    expect(token).not.toBeNull();
    if (!token) return;

    const inserted = insertFileMention(value, token, 'src/app.ts');
    expect(inserted.value).toBe('Please inspect @src/app.ts today');
    expect(inserted.caret).toBe('Please inspect @src/app.ts'.length);
    expect(inserted.completed).toEqual({
      start: 'Please inspect '.length,
      end: 'Please inspect @src/app.ts'.length,
      text: '@src/app.ts',
    });
  });
});

describe('G2 slash commands', () => {
  it('detects / only at the start of the input before whitespace', () => {
    expect(findSlashQuery('/co', 3)).toEqual({ start: 0, end: 3, query: 'co' });
    expect(findSlashQuery('/compact ', 9)).toBeNull();
    expect(findSlashQuery('hello /co', 9)).toBeNull();
  });

  it('lists all required commands and filters by prefix', () => {
    const commands = SLASH_COMMANDS.map((entry) => entry.command);
    expect(commands).toEqual([
      '/next',
      '/compact',
      '/explain',
      '/direct',
      '/diff',
      '/clear',
      '/build',
      '/plan',
      '/ask',
      '/force',
    ]);
    expect(filterSlashCommands('co').map((entry) => entry.command)).toEqual(['/compact']);
    expect(filterSlashCommands('').map((entry) => entry.command)).toEqual(commands);
    expect(filterSlashCommands('zzz')).toEqual([]);
  });

  it('blocks ! shell submissions when D2.1 disables shell execution', () => {
    expect(shellDisabledSubmissionError('!run ls', false)).toBe(SHELL_DISABLED_MESSAGE);
    expect(shellDisabledSubmissionError('  !pwd', false)).toBe(SHELL_DISABLED_MESSAGE);
    expect(shellDisabledSubmissionError('run ls', false)).toBeNull();
    expect(shellDisabledSubmissionError('!run ls', true)).toBeNull();
  });
});
