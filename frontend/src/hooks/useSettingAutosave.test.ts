/**
 * Exercises debounced setting autosave lifecycle, unmount flushes, error preservation, and StrictMode safety.
 */
import { act, renderHook } from '@testing-library/react';
import React, { type ReactNode, StrictMode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useSettingAutosave } from './useSettingAutosave';

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe('useSettingAutosave', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.clearAllTimers();
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('flushes a pending debounced edit fire-and-forget on unmount without leaving timers or unhandled rejections', async () => {
    const persist = vi.fn().mockRejectedValueOnce(new Error('network gone'));
    const { result, unmount } = renderHook(() => useSettingAutosave(persist));

    act(() => {
      result.current.save('prometheus_url', 'http://prom.internal:9090');
    });

    expect(persist).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(1);

    unmount();

    expect(vi.getTimerCount()).toBe(0);
    expect(persist).toHaveBeenCalledTimes(1);
    expect(persist).toHaveBeenCalledWith('prometheus_url', 'http://prom.internal:9090');

    await act(async () => {
      await Promise.resolve();
    });
  });

  it('serializes a queued follow-up edit after an in-flight request completes when unmounted mid-flight', async () => {
    const first = deferred<void>();
    const persist = vi
      .fn()
      .mockImplementationOnce(() => first.promise)
      .mockResolvedValueOnce(undefined);
    const { result, unmount } = renderHook(() => useSettingAutosave(persist));

    await act(async () => {
      result.current.save('bridge_port', '1337', { delayMs: 0 });
      await Promise.resolve();
    });
    expect(persist).toHaveBeenCalledTimes(1);
    expect(persist).toHaveBeenCalledWith('bridge_port', '1337');

    act(() => {
      result.current.save('bridge_port', '9000');
    });

    unmount();

    // Follow-up edit waits for the in-flight request so writes stay strictly ordered.
    expect(persist).toHaveBeenCalledTimes(1);

    await act(async () => {
      first.resolve();
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(persist).toHaveBeenCalledTimes(2);
    expect(persist).toHaveBeenLastCalledWith('bridge_port', '9000');
  });

  it('does not flush cancelled edits on unmount', () => {
    const persist = vi.fn().mockResolvedValue(undefined);
    const { result, unmount } = renderHook(() => useSettingAutosave(persist));

    act(() => {
      result.current.save('bridge_port', '99999');
      result.current.cancel('bridge_port');
    });

    unmount();
    expect(persist).not.toHaveBeenCalled();
  });

  it('preserves backend Error messages on failure and falls back to generic copy otherwise', async () => {
    const persist = vi
      .fn()
      .mockRejectedValueOnce(new Error('Blocked host address'))
      .mockRejectedValueOnce(new Error(''))
      .mockRejectedValueOnce('raw string rejection');
    const { result } = renderHook(() => useSettingAutosave(persist));

    await act(async () => {
      result.current.save('prometheus_url', 'http://169.254.169.254', { delayMs: 0 });
      await Promise.resolve();
    });
    expect(result.current.states['prometheus_url']).toEqual({
      status: 'error',
      error: 'Blocked host address',
    });

    await act(async () => {
      result.current.save('grafana_url', 'http://bad', { delayMs: 0 });
      await Promise.resolve();
    });
    expect(result.current.states['grafana_url']).toEqual({
      status: 'error',
      error: 'Failed to save setting. Please try again.',
    });

    await act(async () => {
      result.current.save('bridge_port', 'bad', { delayMs: 0 });
      await Promise.resolve();
    });
    expect(result.current.states['bridge_port']).toEqual({
      status: 'error',
      error: 'Failed to save setting. Please try again.',
    });
  });

  it('works cleanly under React StrictMode remounts and ignores post-unmount save state mutations', async () => {
    const persist = vi.fn().mockResolvedValue(undefined);
    const onSuccess = vi.fn();
    const wrapper = ({ children }: { children: ReactNode }) =>
      React.createElement(StrictMode, null, children);

    const { result, unmount } = renderHook(() => useSettingAutosave(persist), { wrapper });

    await act(async () => {
      result.current.save('timezone', 'UTC', { delayMs: 0, onSuccess });
      await Promise.resolve();
    });

    expect(result.current.states['timezone']).toEqual({ status: 'saved', error: null });
    expect(onSuccess).toHaveBeenCalledTimes(1);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });
    expect(result.current.states['timezone']).toEqual({ status: 'idle', error: null });

    const saveAfterUnmount = result.current.save;
    unmount();

    // Calling save after unmount must not throw or schedule state updates.
    act(() => {
      saveAfterUnmount('timezone', 'America/New_York', { delayMs: 0 });
    });
  });
});
