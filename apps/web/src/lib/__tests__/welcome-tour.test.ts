import { describe, expect, it } from 'vitest';
import {
  dismissWelcomeTour,
  isWelcomeTourDismissed,
  WELCOME_TOUR_STORAGE_KEY,
  type WelcomeTourStorage,
} from '../welcome-tour';

function memoryStorage(
  initial: string | null = null,
): WelcomeTourStorage & { value: string | null } {
  return {
    value: initial,
    getItem(key) {
      return key === WELCOME_TOUR_STORAGE_KEY ? this.value : null;
    },
    setItem(key, value) {
      if (key === WELCOME_TOUR_STORAGE_KEY) this.value = value;
    },
  };
}

function throwingStorage(): WelcomeTourStorage {
  return {
    getItem() {
      throw new Error('SecurityError: storage is disabled');
    },
    setItem() {
      throw new Error('SecurityError: storage is disabled');
    },
  };
}

describe('welcome-tour persistence', () => {
  it('uses the dedicated localStorage key and starts undismissed', () => {
    expect(WELCOME_TOUR_STORAGE_KEY).toBe('mothership.tour.dismissed');
    const storage = memoryStorage();
    expect(isWelcomeTourDismissed(storage)).toBe(false);
  });

  it('persists dismissal and reads it back', () => {
    const storage = memoryStorage();
    expect(dismissWelcomeTour(storage)).toBe(true);
    expect(storage.value).toBe('true');
    expect(isWelcomeTourDismissed(storage)).toBe(true);
  });

  it('fails safe when storage is missing or throws', () => {
    expect(isWelcomeTourDismissed(null)).toBe(false);
    expect(dismissWelcomeTour(null)).toBe(false);
    expect(isWelcomeTourDismissed(throwingStorage())).toBe(false);
    expect(dismissWelcomeTour(throwingStorage())).toBe(false);
  });

  it('treats unexpected stored values as not dismissed', () => {
    expect(isWelcomeTourDismissed(memoryStorage('false'))).toBe(false);
    expect(isWelcomeTourDismissed(memoryStorage('1'))).toBe(false);
    expect(isWelcomeTourDismissed(memoryStorage(''))).toBe(false);
  });
});
