/**
 * Exercises asynchronous polling lifecycle behavior.
 */

import { act, render, renderHook } from '@testing-library/react';
import React, { type ReactNode, StrictMode, useEffect } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useAsyncPolling } from './useAsyncPolling';

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((resolvePromise) => {
    resolve = resolvePromise;
  });
  return { promise, resolve };
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.clearAllTimers();
  vi.useRealTimers();
});

describe('useAsyncPolling', () => {
  it('never overlaps poll requests when restarted mid-flight and schedules the restart after settlement', async () => {
    const oldRequest = deferred<string>();
    const poll = vi
      .fn()
      .mockImplementationOnce(() => oldRequest.promise)
      .mockResolvedValue('new');
    const onResult = vi.fn();
    const { result } = renderHook(() => useAsyncPolling({ intervalMs: 1000, poll, onResult }));

    act(() => result.current.start());
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(poll).toHaveBeenCalledTimes(1);

    // Stop and restart for a new version while old request is still in flight
    act(() => {
      result.current.stop();
      result.current.start();
    });

    // Must NOT fire a second overlapping poll while oldRequest is still pending
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000);
    });
    expect(poll).toHaveBeenCalledTimes(1);

    // When the old request finally resolves, its result is discarded and the new loop schedules cleanly
    await act(async () => {
      oldRequest.resolve('old');
      await oldRequest.promise;
    });
    expect(onResult).not.toHaveBeenCalledWith('old');

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(poll).toHaveBeenCalledTimes(2);
    expect(onResult).toHaveBeenCalledWith('new');
  });

  it('never overlaps when start() is called directly mid-flight', async () => {
    const firstRequest = deferred<string>();
    const poll = vi
      .fn()
      .mockImplementationOnce(() => firstRequest.promise)
      .mockResolvedValue('second');
    const onResult = vi.fn();
    const { result } = renderHook(() => useAsyncPolling({ intervalMs: 1000, poll, onResult }));

    act(() => result.current.start());
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(poll).toHaveBeenCalledTimes(1);

    act(() => result.current.start());
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3000);
    });
    expect(poll).toHaveBeenCalledTimes(1);

    await act(async () => {
      firstRequest.resolve('stale');
      await firstRequest.promise;
    });
    expect(onResult).not.toHaveBeenCalled();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(poll).toHaveBeenCalledTimes(2);
    expect(onResult).toHaveBeenCalledWith('second');
  });

  it('does not deadlock when a child useEffect calls start() before the hook mount effect runs', async () => {
    const poll = vi.fn().mockResolvedValue('child-started');
    const onResult = vi.fn();

    function ChildStarter({ start }: { start: () => void }) {
      useEffect(() => {
        start();
      }, [start]);
      return null;
    }

    function ParentHost() {
      const polling = useAsyncPolling({ intervalMs: 1000, poll, onResult });
      return React.createElement(ChildStarter, { start: polling.start });
    }

    render(React.createElement(ParentHost));

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });

    expect(poll).toHaveBeenCalledTimes(1);
    expect(onResult).toHaveBeenCalledWith('child-started');
  });

  it('pauses polling when document is hidden and resumes when visible', async () => {
    const poll = vi.fn().mockResolvedValue('result');
    const onResult = vi.fn();
    const { result } = renderHook(() => useAsyncPolling({ intervalMs: 1000, poll, onResult }));

    let visibilityState = 'visible';
    Object.defineProperty(document, 'visibilityState', {
      configurable: true,
      get: () => visibilityState,
    });

    act(() => result.current.start());

    // Switch to hidden before timer fires
    visibilityState = 'hidden';
    document.dispatchEvent(new Event('visibilitychange'));

    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000);
    });
    expect(poll).not.toHaveBeenCalled();

    // Switch back to visible
    visibilityState = 'visible';
    document.dispatchEvent(new Event('visibilitychange'));

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(poll).toHaveBeenCalledTimes(1);
    expect(onResult).toHaveBeenCalledWith('result');
  });

  it('returns stable memoized controls across renders', () => {
    const poll = vi.fn().mockResolvedValue('test');
    const onResult = vi.fn();
    const { result, rerender } = renderHook(() =>
      useAsyncPolling({ intervalMs: 1000, poll, onResult }),
    );

    const initialControls = result.current;
    rerender();
    expect(result.current).toBe(initialControls);
    expect(result.current.start).toBe(initialControls.start);
    expect(result.current.stop).toBe(initialControls.stop);
  });

  it('clears a scheduled poll when unmounted', async () => {
    const poll = vi.fn().mockResolvedValue('unused');
    const onResult = vi.fn();
    const { result, unmount } = renderHook(() =>
      useAsyncPolling({ intervalMs: 1000, poll, onResult }),
    );

    act(() => result.current.start());
    unmount();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000);
    });

    expect(poll).not.toHaveBeenCalled();
    expect(onResult).not.toHaveBeenCalled();
  });

  it('retries after a rejected poll', async () => {
    const poll = vi
      .fn()
      .mockRejectedValueOnce(new Error('temporary'))
      .mockResolvedValue('recovered');
    const onResult = vi.fn();
    const onError = vi.fn();
    const { result } = renderHook(() =>
      useAsyncPolling({ intervalMs: 1000, poll, onResult, onError }),
    );

    act(() => result.current.start());
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(onError).toHaveBeenCalledTimes(1);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(poll).toHaveBeenCalledTimes(2);
    expect(onResult).toHaveBeenCalledWith('recovered');
  });

  it('keeps one polling loop under StrictMode effect replay', async () => {
    const poll = vi.fn().mockResolvedValue('result');
    const onResult = vi.fn();
    const wrapper = ({ children }: { children: ReactNode }) =>
      React.createElement(StrictMode, null, children);

    renderHook(
      () => {
        const polling = useAsyncPolling({ intervalMs: 1000, poll, onResult });
        useEffect(() => {
          polling.start();
          return polling.stop;
        }, [polling.start, polling.stop]);
      },
      { wrapper },
    );

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });

    expect(poll).toHaveBeenCalledTimes(1);
    expect(onResult).toHaveBeenCalledTimes(1);
  });
});
