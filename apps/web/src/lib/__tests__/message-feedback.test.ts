import { describe, expect, it, vi, beforeEach } from 'vitest';
import {
  MESSAGE_FEEDBACK_STORAGE_KEY,
  getMessageFeedback,
  resetMessageFeedbackCache,
  setMessageFeedback,
  subscribeMessageFeedback,
} from '../message-feedback';

function memoryStorage(): Storage {
  const map = new Map<string, string>();
  return {
    get length() {
      return map.size;
    },
    clear: () => map.clear(),
    getItem: (key: string) => map.get(key) ?? null,
    key: (index: number) => [...map.keys()][index] ?? null,
    removeItem: (key: string) => void map.delete(key),
    setItem: (key: string, value: string) => void map.set(key, value),
  } as Storage;
}

describe('message feedback (👍/👎)', () => {
  beforeEach(() => {
    vi.stubGlobal('window', { localStorage: memoryStorage() });
    resetMessageFeedbackCache();
  });

  it('stores, reads back and clears a rating per message', () => {
    expect(getMessageFeedback('msg_1')).toBeNull();
    setMessageFeedback('msg_1', 'up');
    expect(getMessageFeedback('msg_1')).toBe('up');
    expect(getMessageFeedback('msg_2')).toBeNull();
    // A second rating on another message does not disturb the first.
    setMessageFeedback('msg_2', 'down');
    expect(getMessageFeedback('msg_1')).toBe('up');
    expect(getMessageFeedback('msg_2')).toBe('down');
    // Clearing (clicking the active rating again).
    setMessageFeedback('msg_1', null);
    expect(getMessageFeedback('msg_1')).toBeNull();
  });

  it('persists under the dedicated key and survives a cache reset', () => {
    setMessageFeedback('msg_9', 'down');
    const raw = window.localStorage.getItem(MESSAGE_FEEDBACK_STORAGE_KEY);
    expect(raw).toContain('"msg_9":"down"');
    resetMessageFeedbackCache();
    expect(getMessageFeedback('msg_9')).toBe('down');
  });

  it('notifies subscribers on every change', () => {
    const listener = vi.fn();
    const unsubscribe = subscribeMessageFeedback(listener);
    setMessageFeedback('msg_3', 'up');
    expect(listener).toHaveBeenCalledTimes(1);
    setMessageFeedback('msg_3', null);
    expect(listener).toHaveBeenCalledTimes(2);
    unsubscribe();
    setMessageFeedback('msg_4', 'up');
    expect(listener).toHaveBeenCalledTimes(2);
  });

  it('ignores corrupt storage and empty ids', () => {
    window.localStorage.setItem(MESSAGE_FEEDBACK_STORAGE_KEY, '{not json');
    resetMessageFeedbackCache();
    expect(getMessageFeedback('msg_1')).toBeNull();
    expect(setMessageFeedback('', 'up')).toBeNull();
  });
});
