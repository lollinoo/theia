/**
 * Provides safe localStorage accessors that degrade gracefully under restricted storage contexts.
 */

/** Reads a key from window.localStorage, returning null if unavailable or access throws. */
export function safeGetStorageItem(key: string): string | null {
  try {
    if (typeof window === 'undefined') {
      return null;
    }
    return window.localStorage.getItem(key);
  } catch {
    return null;
  }
}

/** Writes a key/value pair to window.localStorage, returning false if unavailable or access throws. */
export function safeSetStorageItem(key: string, value: string): boolean {
  try {
    if (typeof window === 'undefined') {
      return false;
    }
    window.localStorage.setItem(key, value);
    return true;
  } catch {
    return false;
  }
}

/** Removes a key from window.localStorage, returning false if unavailable or access throws. */
export function safeRemoveStorageItem(key: string): boolean {
  try {
    if (typeof window === 'undefined') {
      return false;
    }
    window.localStorage.removeItem(key);
    return true;
  } catch {
    return false;
  }
}
