/**
 * Exercises canvas chrome visibility toggling and pending animation frame cleanup.
 */
import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { useCanvasChrome } from './useCanvasChrome';

describe('useCanvasChrome', () => {
  let rafQueue: Array<{ id: number; callback: FrameRequestCallback }>;
  let nextRafId: number;
  let rafSpy: ReturnType<typeof vi.spyOn>;
  let cancelRafSpy: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    rafQueue = [];
    nextRafId = 1;
    rafSpy = vi.spyOn(window, 'requestAnimationFrame').mockImplementation((callback) => {
      const id = nextRafId++;
      rafQueue.push({ id, callback });
      return id;
    });
    cancelRafSpy = vi.spyOn(window, 'cancelAnimationFrame').mockImplementation((id) => {
      rafQueue = rafQueue.filter((entry) => entry.id !== id);
    });
  });

  afterEach(() => {
    rafSpy.mockRestore();
    cancelRafSpy.mockRestore();
  });

  it('cancels superseded RAFs on rapid re-toggle and cancels pending RAF on unmount', () => {
    const fitTopologyView = vi.fn();
    const closeCanvasOverlays = vi.fn();

    const { result, unmount } = renderHook(() =>
      useCanvasChrome({
        mapId: null,
        normalPadding: 0.12,
        hiddenPadding: 0.04,
        fitTopologyView,
        closeCanvasOverlays,
      }),
    );

    act(() => {
      result.current.handleToggleChrome();
    });
    expect(rafQueue).toHaveLength(1);
    const firstRafId = rafQueue[0]!.id;

    act(() => {
      result.current.handleToggleChrome();
    });
    expect(cancelRafSpy).toHaveBeenCalledWith(firstRafId);
    expect(rafQueue).toHaveLength(1);
    const secondRafId = rafQueue[0]!.id;

    unmount();
    expect(cancelRafSpy).toHaveBeenCalledWith(secondRafId);
    expect(fitTopologyView).not.toHaveBeenCalled();
  });
});
