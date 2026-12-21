import { useSyncExternalStore } from 'react';

/**
 * Message feedback (the 👍/👎 in the response action row). Stored locally per
 * message id under `mothership.message-feedback`: the app has no server-side
 * feedback table yet, so a rating survives reloads on this machine but is not
 * synced. Guarded storage like the other preference modules.
 */
export const MESSAGE_FEEDBACK_STORAGE_KEY = 'mothership.message-feedback';

export type MessageFeedback = 'up' | 'down';

type FeedbackMap = Record<string, MessageFeedback>;

function browserStorage(): Storage | null {
  try {
    if (typeof window === 'undefined') return null;
    return window.localStorage;
  } catch {
    return null;
  }
}

function readMap(storage: Storage | null = browserStorage()): FeedbackMap {
  if (!storage) return {};
  try {
    const raw = storage.getItem(MESSAGE_FEEDBACK_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    const out: FeedbackMap = {};
    for (const [id, value] of Object.entries(parsed as Record<string, unknown>)) {
      if (value === 'up' || value === 'down') out[id] = value;
    }
    return out;
  } catch {
    return {};
  }
}

let cache: FeedbackMap | null = null;
const listeners = new Set<() => void>();

function current(): FeedbackMap {
  if (!cache) cache = readMap();
  return cache;
}

function emit(): void {
  for (const listener of listeners) listener();
}

export function getMessageFeedback(messageId: string): MessageFeedback | null {
  if (!messageId) return null;
  return current()[messageId] ?? null;
}

/**
 * Set (or clear, with `null`) the rating for one message. Clicking the active
 * rating again clears it, which is what the toggle buttons do.
 */
export function setMessageFeedback(
  messageId: string,
  value: MessageFeedback | null,
): MessageFeedback | null {
  if (!messageId) return null;
  const next = { ...current() };
  if (value === null) delete next[messageId];
  else next[messageId] = value;
  cache = next;
  const storage = browserStorage();
  if (storage) {
    try {
      storage.setItem(MESSAGE_FEEDBACK_STORAGE_KEY, JSON.stringify(next));
    } catch {
      // Storage full/unavailable: keep the in-memory value.
    }
  }
  emit();
  return value;
}

export function subscribeMessageFeedback(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/** Reactive rating for one message. */
export function useMessageFeedback(messageId: string): MessageFeedback | null {
  const map = useSyncExternalStore(subscribeMessageFeedback, current, () => ({}) as FeedbackMap);
  return messageId ? (map[messageId] ?? null) : null;
}

/** Test helper: drop the cached map so the next read hits storage again. */
export function resetMessageFeedbackCache(): void {
  cache = null;
  emit();
}
