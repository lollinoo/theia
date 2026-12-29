/**
 * Exercises ref-counted canvas interaction state across overlapping drag and zoom gestures.
 */
import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { useCanvasInteractionState } from './useCanvasInteractionState';

describe('useCanvasInteractionState', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('keeps interaction active across overlapping gestures until the last channel ends', () => {
    const onInteractionActiveChange = vi.fn();
    const { result } = renderHook(() => useCanvasInteractionState({ onInteractionActiveChange }));

    act(() => {
      // Begin node drag, then begin wheel-zoom concurrently.
      result.current.beginDragInteraction();
      result.current.beginMoveInteraction();
    });
    expect(result.current.canvasInteractionActive).toBe(true);

    act(() => {
      // Wheel-zoom ends while drag is still active.
      result.current.endMoveInteraction();
      vi.advanceTimersByTime(200);
    });
    expect(result.current.canvasInteractionActive).toBe(true);

    act(() => {
      // Node drag ends; idle delay clears interaction state.
      result.current.endDragInteraction();
      vi.advanceTimersByTime(140);
    });
    expect(result.current.canvasInteractionActive).toBe(false);
  });

  it('does not leak active state when a channel misses an end event or resets on remount', () => {
    const onInteractionActiveChange = vi.fn();
    const { result } = renderHook(() => useCanvasInteractionState({ onInteractionActiveChange }));

    act(() => {
      // Simulate an aborted drag missing endDragInteraction followed by a normal drag.
      result.current.beginDragInteraction();
      result.current.beginDragInteraction();
      result.current.endDragInteraction();
      vi.advanceTimersByTime(140);
    });
    expect(result.current.canvasInteractionActive).toBe(false);

    act(() => {
      result.current.beginMoveInteraction();
      result.current.beginConnectInteraction();
    });
    expect(result.current.canvasInteractionActive).toBe(true);

    act(() => {
      result.current.resetCanvasInteraction();
    });
    expect(result.current.canvasInteractionActive).toBe(false);
  });
});
