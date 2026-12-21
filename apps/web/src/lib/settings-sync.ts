import type { AppSettings } from '@/lib/api';

type SettingsListener = (settings: AppSettings) => void;

const listeners = new Set<SettingsListener>();

/**
 * Notify mounted views (such as ContextPanel) immediately after PATCH /settings
 * succeeds, without forcing a full remount or redundant network fetch.
 */
export function notifySettingsChanged(settings: AppSettings): void {
  for (const listener of listeners) {
    listener(settings);
  }
}

export function subscribeSettingsChanged(listener: SettingsListener): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
