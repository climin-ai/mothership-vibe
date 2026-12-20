import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { deriveAgentActivity, orbStateForActivity } from '@/lib/agent-activity';
import type { UIMessage } from 'ai';

const webRoot = path.resolve(import.meta.dirname, '../../..');
const source = (relative: string) => fs.readFileSync(path.join(webRoot, relative), 'utf8');
const manifest = JSON.parse(fs.readFileSync(path.join(webRoot, 'package.json'), 'utf8')) as {
  dependencies?: Record<string, string>;
};

const assistant = (parts: UIMessage['parts']): UIMessage =>
  ({ id: 'a', role: 'assistant', parts }) as UIMessage;

describe('Thinking orb in the canvas activity row', () => {
  it('installs the thinking-orbs package', () => {
    expect(manifest.dependencies?.['thinking-orbs']).toBeDefined();
  });

  it('renders an inline ThinkingOrb wired to the live activity', () => {
    const indicator = source('src/components/canvas/AgentActivityIndicator.tsx');
    expect(indicator).toContain("import { ThinkingOrb } from 'thinking-orbs';");
    expect(indicator).toContain('<ThinkingOrb');
    expect(indicator).toContain('state={orbStateForActivity(activity)}');
    expect(indicator).toContain('size={20}');
    expect(indicator).toContain('theme="auto"');
    expect(indicator).toContain('aria-hidden="true"');
    // The documented prop is `theme`; `dark` is not a prop of the package.
    expect(indicator).not.toContain('dark=');
  });

  it('keeps only one thinking row (no strip above the composer)', () => {
    const workspace = source('src/components/canvas/AgentWorkspace.tsx');
    expect(workspace).not.toContain('ActivityStrip');
    expect(fs.existsSync(path.join(webRoot, 'src/components/composer/ActivityStrip.tsx'))).toBe(
      false,
    );
  });

  it('maps each activity to the orb state that names it', () => {
    const thinking = deriveAgentActivity('submitted', []);
    expect(thinking).not.toBeNull();
    expect(orbStateForActivity(thinking!)).toBe('breathing');

    const searching = deriveAgentActivity('streaming', [
      assistant([{ type: 'tool-search_code', state: 'input-available', input: {} } as never]),
    ]);
    expect(orbStateForActivity(searching!)).toBe('searching');

    const solving = deriveAgentActivity('streaming', [
      assistant([{ type: 'tool-run_command', state: 'input-available', input: {} } as never]),
    ]);
    expect(orbStateForActivity(solving!)).toBe('solving');

    const reading = deriveAgentActivity('streaming', [
      assistant([{ type: 'tool-read_file', state: 'input-available', input: {} } as never]),
    ]);
    expect(orbStateForActivity(reading!)).toBe('working');

    const writing = deriveAgentActivity('streaming', [
      assistant([{ type: 'text', text: 'Hello' } as never]),
    ]);
    expect(writing?.phase).toBe('writing');
    expect(orbStateForActivity(writing!)).toBe('composing');
  });
});
