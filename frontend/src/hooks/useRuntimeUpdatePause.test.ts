/**
 * Exercises use runtime update pause hook lifecycle behavior so refactors preserve the documented contract.
 */
import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { useRuntimeUpdatePause } from './useRuntimeUpdatePause';

describe('useRuntimeUpdatePause', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('keeps runtime updates paused until the interaction idle delay elapses', () => {
    const { result, rerender } = renderHook(
      ({ active }: { active: boolean }) => useRuntimeUpdatePause(active),
      { initialProps: { active: false } },
    );

    expect(result.current).toBe(false);

    rerender({ active: true });
    expect(result.current).toBe(true);

    rerender({ active: false });
    expect(result.current).toBe(true);

    act(() => {
      vi.advanceTimersByTime(1499);
    });
    expect(result.current).toBe(true);

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(result.current).toBe(false);
  });

  it('engages pause synchronously on drag start in a single render with zero leak window', () => {
    const observedResults: boolean[] = [];
    const { result, rerender } = renderHook(
      ({ active }: { active: boolean }) => {
        const paused = useRuntimeUpdatePause(active);
        observedResults.push(paused);
        return paused;
      },
      { initialProps: { active: false } },
    );

    expect(observedResults).toEqual([false]);
    observedResults.length = 0;

    // Starting interaction must return true on the very first render and trigger no follow-up render.
    rerender({ active: true });
    expect(result.current).toBe(true);
    expect(observedResults).toEqual([true]);

    // Ending interaction must never emit a transient false gap before the cooldown effect runs.
    observedResults.length = 0;
    rerender({ active: false });
    expect(result.current).toBe(true);
    expect(observedResults.every((value) => value === true)).toBe(true);
  });

  it('restarts the cooldown timer if interaction resumes mid-cooldown and cleans up on unmount', () => {
    const { result, rerender, unmount } = renderHook(
      ({ active }: { active: boolean }) => useRuntimeUpdatePause(active),
      { initialProps: { active: false } },
    );

    rerender({ active: true });
    rerender({ active: false });

    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(result.current).toBe(true);

    // Start dragging again before the 1500ms cooldown expires.
    rerender({ active: true });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(result.current).toBe(true);

    // End drag again: a full fresh 1500ms cooldown applies.
    rerender({ active: false });
    act(() => {
      vi.advanceTimersByTime(1499);
    });
    expect(result.current).toBe(true);

    expect(vi.getTimerCount()).toBe(1);
    unmount();
    expect(vi.getTimerCount()).toBe(0);
  });
});
