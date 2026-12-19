import { describe, expect, it } from 'vitest';
import type { UIMessage } from 'ai';
import { deriveAgentActivity } from '../agent-activity';

let nextId = 0;

function message(role: UIMessage['role'], parts: Array<Record<string, unknown>>): UIMessage {
  nextId += 1;
  return { id: `msg-${nextId}`, role, parts } as unknown as UIMessage;
}

describe('G8 deriveAgentActivity', () => {
  it('returns null when the chat is ready or errored', () => {
    expect(deriveAgentActivity('ready', [])).toBeNull();
    expect(deriveAgentActivity('error', [])).toBeNull();
    expect(deriveAgentActivity(undefined, [])).toBeNull();
  });

  it('returns thinking when submitted', () => {
    const messages = [message('user', [{ type: 'text', text: 'Plan the slice' }])];
    expect(deriveAgentActivity('submitted', messages)).toEqual({
      phase: 'thinking',
      label: 'Thinking…',
      detail: 'Thinking through the next step',
    });
  });

  it('returns thinking while a reasoning part has no subsequent text', () => {
    const messages = [
      message('user', [{ type: 'text', text: 'Plan the slice' }]),
      message('assistant', [{ type: 'reasoning', text: 'Let me inspect the plan' }]),
    ];
    expect(deriveAgentActivity('streaming', messages)?.phase).toBe('thinking');
  });

  it('returns working with a mapped tool verb for running tools', () => {
    const streaming = [
      message('user', [{ type: 'text', text: 'Read the file' }]),
      message('assistant', [
        { type: 'tool-read_file', state: 'input-streaming', input: { path: 'README.md' } },
      ]),
    ];
    expect(deriveAgentActivity('streaming', streaming)).toEqual({
      phase: 'working',
      label: 'Working…',
      detail: 'Reading file',
    });

    const available = [
      message('user', [{ type: 'text', text: 'Run tests' }]),
      message('assistant', [
        { type: 'tool-run_command', state: 'input-available', input: { command: 'pnpm test' } },
      ]),
    ];
    expect(deriveAgentActivity('streaming', available)).toEqual({
      phase: 'working',
      label: 'Working…',
      detail: 'Running command',
    });

    const unknown = [message('assistant', [{ type: 'tool-mystery', state: 'input-streaming' }])];
    expect(deriveAgentActivity('streaming', unknown)?.detail).toBe('Running tool');
  });

  it('returns writing when a tool completed and text is streaming', () => {
    const messages = [
      message('user', [{ type: 'text', text: 'Explain the result' }]),
      message('assistant', [
        {
          type: 'tool-read_file',
          state: 'output-available',
          input: { path: 'README.md' },
          output: { ok: true },
        },
        { type: 'text', text: 'Here is what the file contains' },
      ]),
    ];
    expect(deriveAgentActivity('streaming', messages)).toEqual({
      phase: 'writing',
      label: 'Writing…',
      detail: 'Writing reply',
    });
  });

  it('returns writing once text follows a reasoning part', () => {
    const messages = [
      message('assistant', [
        { type: 'reasoning', text: 'Thinking it through' },
        { type: 'text', text: 'Final answer' },
      ]),
    ];
    expect(deriveAgentActivity('streaming', messages)?.phase).toBe('writing');
  });

  it('returns thinking when no non-empty assistant text exists yet', () => {
    const messages = [
      message('user', [{ type: 'text', text: 'Hello' }]),
      message('assistant', [{ type: 'text', text: '   ' }]),
    ];
    expect(deriveAgentActivity('streaming', messages)?.phase).toBe('thinking');
  });

  it('returns thinking when a previous assistant turn is followed by a new user prompt', () => {
    const messages = [
      message('assistant', [{ type: 'text', text: 'Previous answer' }]),
      message('user', [{ type: 'text', text: 'Follow-up prompt' }]),
    ];
    expect(deriveAgentActivity('submitted', messages)?.phase).toBe('thinking');
    expect(deriveAgentActivity('streaming', messages)?.phase).toBe('thinking');
  });
});
