/**
 * Exercises safe localStorage wrapper behavior under normal and restricted storage contexts.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { safeGetStorageItem, safeRemoveStorageItem, safeSetStorageItem } from './storage';

describe('storage helpers', () => {
  const originalLocalStorageDescriptor = Object.getOwnPropertyDescriptor(window, 'localStorage');

  beforeEach(() => {
    window.localStorage.clear();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    if (originalLocalStorageDescriptor) {
      Object.defineProperty(window, 'localStorage', originalLocalStorageDescriptor);
    }
  });

  it('reads, writes, and removes items when localStorage is accessible', () => {
    expect(safeGetStorageItem('missing-key')).toBeNull();
    expect(safeSetStorageItem('theia-theme', 'dark')).toBe(true);
    expect(safeGetStorageItem('theia-theme')).toBe('dark');
    expect(safeRemoveStorageItem('theia-theme')).toBe(true);
    expect(safeGetStorageItem('theia-theme')).toBeNull();
  });

  it('degrades gracefully when Storage methods throw SecurityError or QuotaExceededError', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('Blocked', 'SecurityError');
    });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('Quota exceeded', 'QuotaExceededError');
    });
    vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
      throw new DOMException('Blocked', 'SecurityError');
    });

    expect(safeGetStorageItem('theia-theme')).toBeNull();
    expect(safeSetStorageItem('theia-theme', 'dark')).toBe(false);
    expect(safeRemoveStorageItem('theia-theme')).toBe(false);
  });

  it('degrades gracefully when accessing window.localStorage getter itself throws', () => {
    Object.defineProperty(window, 'localStorage', {
      configurable: true,
      get() {
        throw new DOMException('Access denied', 'SecurityError');
      },
    });

    expect(safeGetStorageItem('theia-theme')).toBeNull();
    expect(safeSetStorageItem('theia-theme', 'dark')).toBe(false);
    expect(safeRemoveStorageItem('theia-theme')).toBe(false);
  });
});
