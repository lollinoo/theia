/**
 * Exercises use device Winbox availability hook lifecycle behavior so refactors preserve the documented contract.
 */
import { act, renderHook } from '@testing-library/react';
import React, { type ReactNode, StrictMode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useDeviceWinboxAvailability } from './useDeviceWinboxAvailability';

vi.mock('../api/client', () => ({
  fetchDeviceCredentialProfiles: vi.fn(),
}));

describe('useDeviceWinboxAvailability', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('does not fetch until explicitly refreshed', () => {
    const { result } = renderHook(() => useDeviceWinboxAvailability());
    expect(result.current.deviceWinboxState).toEqual({});
  });

  it('stores true when the device has a WinBox profile', async () => {
    const { fetchDeviceCredentialProfiles } = await import('../api/client');
    (fetchDeviceCredentialProfiles as ReturnType<typeof vi.fn>).mockResolvedValue([
      { profile_id: 'p1', name: 'Admin', role: 'Admin', is_winbox: true },
    ]);

    const { result } = renderHook(() => useDeviceWinboxAvailability());
    act(() => {
      result.current.refreshDeviceWinboxAvailability('dev-1');
    });

    await act(async () => {
      await Promise.resolve();
    });

    expect(result.current.deviceWinboxState['dev-1']).toBe(true);
  });

  it('fetches again every time the menu is opened', async () => {
    const { fetchDeviceCredentialProfiles } = await import('../api/client');
    (fetchDeviceCredentialProfiles as ReturnType<typeof vi.fn>).mockResolvedValue([
      { profile_id: 'p1', name: 'Admin', role: 'Admin', is_winbox: true },
    ]);

    const { result } = renderHook(() => useDeviceWinboxAvailability());
    act(() => {
      result.current.refreshDeviceWinboxAvailability('dev-1');
    });
    await act(async () => {
      await Promise.resolve();
    });

    act(() => {
      result.current.refreshDeviceWinboxAvailability('dev-1');
    });
    await act(async () => {
      await Promise.resolve();
    });

    expect(fetchDeviceCredentialProfiles).toHaveBeenCalledTimes(2);
  });

  it('keeps in-flight refreshes isolated per device', async () => {
    const { fetchDeviceCredentialProfiles } = await import('../api/client');
    let resolveDeviceA: ((value: Array<{ is_winbox: boolean }>) => void) | null = null;
    let resolveDeviceB: ((value: Array<{ is_winbox: boolean }>) => void) | null = null;
    (fetchDeviceCredentialProfiles as ReturnType<typeof vi.fn>).mockImplementation(
      (deviceId: string) => {
        if (deviceId === 'dev-a') {
          return new Promise((resolve) => {
            resolveDeviceA = resolve;
          });
        }

        return new Promise((resolve) => {
          resolveDeviceB = resolve;
        });
      },
    );

    const { result } = renderHook(() => useDeviceWinboxAvailability());

    act(() => {
      result.current.refreshDeviceWinboxAvailability('dev-a');
      result.current.refreshDeviceWinboxAvailability('dev-b');
    });

    await act(async () => {
      resolveDeviceB?.([{ is_winbox: false }]);
      await Promise.resolve();
    });

    await act(async () => {
      resolveDeviceA?.([{ is_winbox: true }]);
      await Promise.resolve();
    });

    expect(result.current.deviceWinboxState['dev-a']).toBe(true);
    expect(result.current.deviceWinboxState['dev-b']).toBe(false);
  });

  it('accepts direct cache updates from the device config panel', () => {
    const { result } = renderHook(() => useDeviceWinboxAvailability());

    act(() => {
      result.current.setDeviceWinboxAvailability('dev-1', true);
    });

    expect(result.current.deviceWinboxState['dev-1']).toBe(true);
  });

  it('ignores an older in-flight refresh after an explicit cache update for the same device', async () => {
    const { fetchDeviceCredentialProfiles } = await import('../api/client');
    let resolveRefresh: ((value: Array<{ is_winbox: boolean }>) => void) | null = null;
    (fetchDeviceCredentialProfiles as ReturnType<typeof vi.fn>).mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveRefresh = resolve;
        }),
    );

    const { result } = renderHook(() => useDeviceWinboxAvailability());

    act(() => {
      result.current.refreshDeviceWinboxAvailability('dev-1');
    });

    act(() => {
      result.current.setDeviceWinboxAvailability('dev-1', true);
    });

    await act(async () => {
      resolveRefresh?.([{ is_winbox: false }]);
      await Promise.resolve();
    });

    expect(result.current.deviceWinboxState['dev-1']).toBe(true);
  });

  it('does not coerce transient network or server errors to false and records error state', async () => {
    const { fetchDeviceCredentialProfiles } = await import('../api/client');
    (fetchDeviceCredentialProfiles as ReturnType<typeof vi.fn>)
      .mockRejectedValueOnce(new Error('HTTP 500'))
      .mockResolvedValueOnce([{ profile_id: 'p1', name: 'Admin', role: 'Admin', is_winbox: true }]);

    const { result } = renderHook(() => useDeviceWinboxAvailability());

    act(() => {
      result.current.refreshDeviceWinboxAvailability('dev-1');
    });
    await act(async () => {
      await Promise.resolve();
    });

    expect(result.current.deviceWinboxState['dev-1']).toBeUndefined();
    expect(result.current.deviceWinboxErrors['dev-1']).toBe('HTTP 500');

    // Recovery clears the recorded error and populates availability.
    act(() => {
      result.current.refreshDeviceWinboxAvailability('dev-1');
    });
    await act(async () => {
      await Promise.resolve();
    });

    expect(result.current.deviceWinboxState['dev-1']).toBe(true);
    expect(result.current.deviceWinboxErrors['dev-1']).toBeUndefined();
  });

  it('aborts superseded and unmounted availability requests and works cleanly under React StrictMode', async () => {
    const { fetchDeviceCredentialProfiles } = await import('../api/client');
    const signals: AbortSignal[] = [];
    let resolveSlow: ((value: Array<{ is_winbox: boolean }>) => void) | null = null;
    (fetchDeviceCredentialProfiles as ReturnType<typeof vi.fn>).mockImplementation(
      (_deviceId: string, signal?: AbortSignal) => {
        if (signal) signals.push(signal);
        return new Promise((resolve) => {
          resolveSlow = resolve;
        });
      },
    );

    const { result: unmountResult, unmount } = renderHook(() => useDeviceWinboxAvailability());
    act(() => {
      unmountResult.current.refreshDeviceWinboxAvailability('dev-unmount');
    });
    expect(signals).toHaveLength(1);
    expect(signals[0].aborted).toBe(false);

    // Superseding a refresh for the same device aborts the prior request signal.
    act(() => {
      unmountResult.current.refreshDeviceWinboxAvailability('dev-unmount');
    });
    expect(signals).toHaveLength(2);
    expect(signals[0].aborted).toBe(true);
    expect(signals[1].aborted).toBe(false);

    unmount();
    expect(signals[1].aborted).toBe(true);

    await act(async () => {
      resolveSlow?.([{ is_winbox: true }]);
      await Promise.resolve();
    });

    (fetchDeviceCredentialProfiles as ReturnType<typeof vi.fn>).mockResolvedValueOnce([
      { profile_id: 'p1', name: 'Admin', role: 'Admin', is_winbox: true },
    ]);
    const wrapper = ({ children }: { children: ReactNode }) =>
      React.createElement(StrictMode, null, children);
    const { result: strictResult } = renderHook(() => useDeviceWinboxAvailability(), { wrapper });

    act(() => {
      strictResult.current.refreshDeviceWinboxAvailability('dev-strict');
    });
    await act(async () => {
      await Promise.resolve();
    });

    expect(strictResult.current.deviceWinboxState['dev-strict']).toBe(true);
  });
});
