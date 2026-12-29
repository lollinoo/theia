/**
 * Exercises canvas fit-view coordination for cross-area focus handoff and node-count stability.
 */
import { renderHook } from '@testing-library/react';
import type { ReactFlowInstance } from '@xyflow/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { DeviceNode } from '../DeviceCard';
import type { LinkEdgeType } from '../LinkEdge';
import { type PendingCanvasFocus, useCanvasFitView } from './useCanvasFitView';

describe('useCanvasFitView', () => {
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

  function flushRaf() {
    const callbacks = rafQueue.splice(0);
    for (const entry of callbacks) {
      entry.callback(performance.now());
    }
  }

  it('suppresses area-switch fitView and triggers onPendingFocusReady once nodes initialize', () => {
    const reactFlow = {
      fitView: vi.fn(),
    } as unknown as ReactFlowInstance<DeviceNode, LinkEdgeType>;
    const pendingFocusRef = {
      current: { deviceId: 'dev-remote', targetAreaId: 'area-b' } as PendingCanvasFocus | null,
    };
    const onPendingFocusReady = vi.fn();

    const { rerender } = renderHook(
      ({ effectiveAreaId, nodesInitialized }) =>
        useCanvasFitView({
          visible: true,
          flowViewportReady: true,
          nodesInitialized,
          displayNodeCount: 2,
          renderedMapKey: 'default:',
          selectedTopologyMapKey: 'default:',
          effectiveAreaId,
          fitViewPadding: 0.1,
          initialHiddenChromePadding: 0.05,
          effectiveChromeHidden: false,
          mapId: null,
          reactFlow,
          pendingFocusRef,
          onPendingFocusReady,
        }),
      {
        initialProps: { effectiveAreaId: 'area-b' as string | null, nodesInitialized: false },
      },
    );

    flushRaf();
    expect(reactFlow.fitView).not.toHaveBeenCalled();
    expect(onPendingFocusReady).not.toHaveBeenCalled();

    rerender({ effectiveAreaId: 'area-b', nodesInitialized: true });
    flushRaf();

    expect(reactFlow.fitView).not.toHaveBeenCalled();
    expect(onPendingFocusReady).toHaveBeenCalledOnce();
    expect(onPendingFocusReady).toHaveBeenCalledWith('dev-remote');
    expect(pendingFocusRef.current).toBeNull();
  });

  it('completes pending focus back to global view even when leaving an empty area', () => {
    const reactFlow = {
      fitView: vi.fn(),
    } as unknown as ReactFlowInstance<DeviceNode, LinkEdgeType>;
    const pendingFocusRef = { current: null as PendingCanvasFocus | null };
    const onPendingFocusReady = vi.fn();

    const { rerender } = renderHook(
      ({ effectiveAreaId, displayNodeCount }) =>
        useCanvasFitView({
          visible: true,
          flowViewportReady: true,
          nodesInitialized: true,
          displayNodeCount,
          renderedMapKey: 'default:',
          selectedTopologyMapKey: 'default:',
          effectiveAreaId,
          fitViewPadding: 0.1,
          initialHiddenChromePadding: 0.05,
          effectiveChromeHidden: false,
          mapId: null,
          reactFlow,
          pendingFocusRef,
          onPendingFocusReady,
        }),
      {
        initialProps: { effectiveAreaId: 'empty-area' as string | null, displayNodeCount: 0 },
      },
    );

    pendingFocusRef.current = { deviceId: 'dev-unassigned', targetAreaId: null };
    rerender({ effectiveAreaId: null, displayNodeCount: 2 });
    flushRaf();

    expect(onPendingFocusReady).toHaveBeenCalledOnce();
    expect(onPendingFocusReady).toHaveBeenCalledWith('dev-unassigned');
    expect(pendingFocusRef.current).toBeNull();
    expect(reactFlow.fitView).not.toHaveBeenCalled();
  });

  it('clears stale pending focus and runs fitView if user navigates to a different area', () => {
    const reactFlow = {
      fitView: vi.fn(),
    } as unknown as ReactFlowInstance<DeviceNode, LinkEdgeType>;
    const pendingFocusRef = {
      current: { deviceId: 'dev-b', targetAreaId: 'area-b' } as PendingCanvasFocus | null,
    };
    const onPendingFocusReady = vi.fn();

    renderHook(() =>
      useCanvasFitView({
        visible: true,
        flowViewportReady: true,
        nodesInitialized: true,
        displayNodeCount: 2,
        renderedMapKey: 'default:',
        selectedTopologyMapKey: 'default:',
        effectiveAreaId: 'area-c',
        fitViewPadding: 0.1,
        initialHiddenChromePadding: 0.05,
        effectiveChromeHidden: false,
        mapId: null,
        reactFlow,
        pendingFocusRef,
        onPendingFocusReady,
      }),
    );

    flushRaf();
    expect(onPendingFocusReady).not.toHaveBeenCalled();
    expect(pendingFocusRef.current).toBeNull();
    expect(reactFlow.fitView).toHaveBeenCalledOnce();
  });

  it('does not let a concurrent fitViewRevision override a matching pending focus', () => {
    const reactFlow = {
      fitView: vi.fn(),
    } as unknown as ReactFlowInstance<DeviceNode, LinkEdgeType>;
    const pendingFocusRef = {
      current: { deviceId: 'dev-b', targetAreaId: 'area-b' } as PendingCanvasFocus | null,
    };
    const onPendingFocusReady = vi.fn();

    const { rerender } = renderHook(
      ({ effectiveAreaId, fitViewRevision, nodesInitialized }) =>
        useCanvasFitView({
          visible: true,
          flowViewportReady: true,
          nodesInitialized,
          displayNodeCount: 2,
          renderedMapKey: 'default:',
          selectedTopologyMapKey: 'default:',
          effectiveAreaId,
          fitViewRevision,
          fitViewPadding: 0.1,
          initialHiddenChromePadding: 0.05,
          effectiveChromeHidden: false,
          mapId: null,
          reactFlow,
          pendingFocusRef,
          onPendingFocusReady,
        }),
      {
        initialProps: {
          effectiveAreaId: 'area-b' as string | null,
          fitViewRevision: 0,
          nodesInitialized: false,
        },
      },
    );

    rerender({ effectiveAreaId: 'area-b', fitViewRevision: 1, nodesInitialized: true });
    flushRaf();

    expect(onPendingFocusReady).toHaveBeenCalledOnce();
    expect(onPendingFocusReady).toHaveBeenCalledWith('dev-b');
    expect(reactFlow.fitView).not.toHaveBeenCalled();
  });

  it('does not cancel a pending area-switch fitView RAF when displayNodeCount changes', () => {
    const reactFlow = {
      fitView: vi.fn(),
    } as unknown as ReactFlowInstance<DeviceNode, LinkEdgeType>;

    const { rerender } = renderHook(
      ({ effectiveAreaId, displayNodeCount }) =>
        useCanvasFitView({
          visible: true,
          flowViewportReady: true,
          nodesInitialized: true,
          displayNodeCount,
          renderedMapKey: 'default:',
          selectedTopologyMapKey: 'default:',
          effectiveAreaId,
          fitViewPadding: 0.1,
          initialHiddenChromePadding: 0.05,
          effectiveChromeHidden: false,
          mapId: null,
          reactFlow,
        }),
      {
        initialProps: { effectiveAreaId: 'area-a' as string | null, displayNodeCount: 3 },
      },
    );

    expect(rafQueue).toHaveLength(1);
    cancelRafSpy.mockClear();

    rerender({ effectiveAreaId: 'area-a', displayNodeCount: 4 });
    expect(cancelRafSpy).not.toHaveBeenCalled();

    flushRaf();
    expect(reactFlow.fitView).toHaveBeenCalledOnce();
  });
});
