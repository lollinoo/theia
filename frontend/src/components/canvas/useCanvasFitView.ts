/**
 * Coordinates canvas fit view state for the topology canvas.
 * Keeps canvas lifecycle, projected graph state, and cleanup behavior explicit for callers.
 */
import type { FitViewOptions, ReactFlowInstance } from '@xyflow/react';
import type React from 'react';
import { useEffect, useLayoutEffect, useRef } from 'react';

import type { DeviceNode } from '../DeviceCard';
import type { LinkEdgeType } from '../LinkEdge';
import { recordCanvasDiagnosticEvent } from './canvasDiagnostics';

/** Pending cross-area device focus request coordinated with area-change fitView. */
export interface PendingCanvasFocus {
  deviceId: string;
  targetAreaId: string | null;
}

/** Parameters that decide when React Flow can safely fit the currently rendered topology. */
interface UseCanvasFitViewParams {
  visible: boolean;
  flowViewportReady: boolean;
  nodesInitialized: boolean;
  displayNodeCount: number;
  renderedMapKey: string | null;
  selectedTopologyMapKey: string;
  effectiveAreaId: string | null;
  fitViewRevision?: number;
  fitViewPadding: NonNullable<FitViewOptions['padding']>;
  initialHiddenChromePadding: NonNullable<FitViewOptions['padding']>;
  effectiveChromeHidden: boolean;
  mapId: string | null;
  reactFlow: ReactFlowInstance<DeviceNode, LinkEdgeType>;
  pendingFocusRef?: React.MutableRefObject<PendingCanvasFocus | null>;
  onPendingFocusReady?: (deviceId: string) => void;
}

/**
 * Coordinates fit-view requests for area changes, explicit canvas activation, and hidden-chrome restoration.
 * Requests wait for viewport/node readiness so React Flow is not asked to fit stale or unmounted graph state.
 */
export function useCanvasFitView({
  visible,
  flowViewportReady,
  nodesInitialized,
  displayNodeCount,
  renderedMapKey,
  selectedTopologyMapKey,
  effectiveAreaId,
  fitViewRevision,
  fitViewPadding,
  initialHiddenChromePadding,
  effectiveChromeHidden,
  mapId,
  reactFlow,
  pendingFocusRef,
  onPendingFocusReady,
}: UseCanvasFitViewParams) {
  const previousAreaRef = useRef<string | null>(null);
  const previousFitViewRevisionRef = useRef(fitViewRevision);
  const shouldApplyInitialChromeHiddenFitRef = useRef(effectiveChromeHidden);
  const initialChromeHiddenFitAppliedRef = useRef(false);
  const displayNodeCountRef = useRef(displayNodeCount);
  const onPendingFocusReadyRef = useRef(onPendingFocusReady);

  useLayoutEffect(() => {
    displayNodeCountRef.current = displayNodeCount;
    onPendingFocusReadyRef.current = onPendingFocusReady;
  }, [displayNodeCount, onPendingFocusReady]);

  const canFitVisibleTopology =
    visible &&
    flowViewportReady &&
    nodesInitialized &&
    displayNodeCount > 0 &&
    renderedMapKey === selectedTopologyMapKey;

  useEffect(() => {
    if (!canFitVisibleTopology) {
      return undefined;
    }

    const pendingFocus = pendingFocusRef?.current ?? null;
    const matchesPendingFocusArea =
      pendingFocus !== null && pendingFocus.targetAreaId === effectiveAreaId;
    const areaChanged = previousAreaRef.current !== effectiveAreaId;

    if (!matchesPendingFocusArea && !areaChanged) {
      return undefined;
    }

    let canceled = false;
    const frameId = window.requestAnimationFrame(() => {
      if (canceled) {
        return;
      }
      previousAreaRef.current = effectiveAreaId;
      const latestPendingFocus = pendingFocusRef?.current ?? null;
      if (latestPendingFocus !== null) {
        if (latestPendingFocus.targetAreaId === effectiveAreaId) {
          if (pendingFocusRef) {
            pendingFocusRef.current = null;
          }
          onPendingFocusReadyRef.current?.(latestPendingFocus.deviceId);
          return;
        }
        // The user navigated to a different area before the original pending focus settled.
        if (pendingFocusRef) {
          pendingFocusRef.current = null;
        }
      }
      reactFlow.fitView({ padding: fitViewPadding, duration: 280 });
      recordCanvasDiagnosticEvent({
        level: 'debug',
        source: 'reactflow',
        event: 'reactflow.fit_view',
        message: 'React Flow fitView requested after area change',
        metadata: {
          selectedAreaId: effectiveAreaId,
          displayedNodeCount: displayNodeCountRef.current,
        },
      });
    });
    return () => {
      canceled = true;
      window.cancelAnimationFrame(frameId);
    };
  }, [canFitVisibleTopology, fitViewPadding, effectiveAreaId, pendingFocusRef, reactFlow]);

  useEffect(() => {
    if (fitViewRevision === undefined) {
      return;
    }
    if (previousFitViewRevisionRef.current === fitViewRevision) {
      return;
    }
    if (!canFitVisibleTopology) {
      return;
    }
    const pendingFocus = pendingFocusRef?.current ?? null;
    if (pendingFocus !== null && pendingFocus.targetAreaId === effectiveAreaId) {
      previousFitViewRevisionRef.current = fitViewRevision;
      return;
    }

    let canceled = false;
    const frameId = window.requestAnimationFrame(() => {
      if (canceled) {
        return;
      }
      previousFitViewRevisionRef.current = fitViewRevision;
      const latestPendingFocus = pendingFocusRef?.current ?? null;
      if (latestPendingFocus !== null && latestPendingFocus.targetAreaId === effectiveAreaId) {
        return;
      }
      if (pendingFocusRef && latestPendingFocus !== null) {
        pendingFocusRef.current = null;
      }
      reactFlow.fitView({ padding: fitViewPadding, duration: 280 });
      recordCanvasDiagnosticEvent({
        level: 'debug',
        source: 'reactflow',
        event: 'reactflow.fit_view',
        message: 'React Flow fitView requested after canvas context activation',
        metadata: {
          selectedAreaId: effectiveAreaId,
          mapId: mapId ?? 'default',
          displayedNodeCount: displayNodeCountRef.current,
        },
      });
    });
    return () => {
      canceled = true;
      window.cancelAnimationFrame(frameId);
    };
  }, [
    canFitVisibleTopology,
    effectiveAreaId,
    fitViewPadding,
    fitViewRevision,
    mapId,
    pendingFocusRef,
    reactFlow,
  ]);

  useEffect(() => {
    if (
      !shouldApplyInitialChromeHiddenFitRef.current ||
      initialChromeHiddenFitAppliedRef.current ||
      !effectiveChromeHidden ||
      !canFitVisibleTopology
    ) {
      return undefined;
    }

    let canceled = false;
    const applyFitView = () => {
      if (canceled) {
        return;
      }
      initialChromeHiddenFitAppliedRef.current = true;
      reactFlow.fitView({ padding: initialHiddenChromePadding, duration: 280 });
      recordCanvasDiagnosticEvent({
        level: 'debug',
        source: 'reactflow',
        event: 'reactflow.fit_view',
        message: 'React Flow fitView requested after initial hidden canvas chrome restore',
        metadata: {
          mapId: mapId ?? 'default',
          displayedNodeCount: displayNodeCountRef.current,
        },
      });
    };

    if (typeof window.requestAnimationFrame === 'function') {
      const frameId = window.requestAnimationFrame(applyFitView);
      return () => {
        canceled = true;
        window.cancelAnimationFrame(frameId);
      };
    }

    applyFitView();
    return () => {
      canceled = true;
    };
  }, [canFitVisibleTopology, effectiveChromeHidden, initialHiddenChromePadding, mapId, reactFlow]);
}
