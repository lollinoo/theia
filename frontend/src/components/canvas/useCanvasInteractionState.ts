/**
 * Coordinates canvas interaction state for the topology canvas.
 * Keeps canvas lifecycle, projected graph state, and cleanup behavior explicit for callers.
 */
import { useCallback, useEffect, useRef, useState } from 'react';

const canvasInteractionIdleDelayMs = 140;

type CanvasInteractionChannel = 'move' | 'drag' | 'connect' | 'default';

interface UseCanvasInteractionStateParams {
  onInteractionActiveChange?: (active: boolean) => void;
}

/** Coordinates canvas interaction state behavior for the topology canvas. */
export function useCanvasInteractionState({
  onInteractionActiveChange,
}: UseCanvasInteractionStateParams): {
  canvasInteractionActive: boolean;
  beginCanvasInteraction: () => void;
  endCanvasInteraction: () => void;
  beginMoveInteraction: () => void;
  endMoveInteraction: () => void;
  beginDragInteraction: () => void;
  endDragInteraction: () => void;
  beginConnectInteraction: () => void;
  endConnectInteraction: () => void;
  resetCanvasInteraction: () => void;
} {
  const [canvasInteractionActive, setCanvasInteractionActive] = useState(false);
  const interactionIdleTimerRef = useRef<number | null>(null);
  const activeChannelsRef = useRef<Set<CanvasInteractionChannel>>(new Set());

  useEffect(() => {
    onInteractionActiveChange?.(canvasInteractionActive);
  }, [canvasInteractionActive, onInteractionActiveChange]);

  useEffect(() => () => onInteractionActiveChange?.(false), [onInteractionActiveChange]);

  useEffect(
    () => () => {
      activeChannelsRef.current.clear();
      if (interactionIdleTimerRef.current !== null) {
        window.clearTimeout(interactionIdleTimerRef.current);
        interactionIdleTimerRef.current = null;
      }
    },
    [],
  );

  const beginChannel = useCallback((channel: CanvasInteractionChannel) => {
    activeChannelsRef.current.add(channel);
    if (interactionIdleTimerRef.current !== null) {
      window.clearTimeout(interactionIdleTimerRef.current);
      interactionIdleTimerRef.current = null;
    }
    setCanvasInteractionActive(true);
  }, []);

  const endChannel = useCallback((channel: CanvasInteractionChannel) => {
    activeChannelsRef.current.delete(channel);
    if (activeChannelsRef.current.size > 0) {
      return;
    }
    if (interactionIdleTimerRef.current !== null) {
      window.clearTimeout(interactionIdleTimerRef.current);
    }
    interactionIdleTimerRef.current = window.setTimeout(() => {
      interactionIdleTimerRef.current = null;
      if (activeChannelsRef.current.size === 0) {
        setCanvasInteractionActive(false);
      }
    }, canvasInteractionIdleDelayMs);
  }, []);

  const beginCanvasInteraction = useCallback(() => beginChannel('default'), [beginChannel]);
  const endCanvasInteraction = useCallback(() => endChannel('default'), [endChannel]);
  const beginMoveInteraction = useCallback(() => beginChannel('move'), [beginChannel]);
  const endMoveInteraction = useCallback(() => endChannel('move'), [endChannel]);
  const beginDragInteraction = useCallback(() => beginChannel('drag'), [beginChannel]);
  const endDragInteraction = useCallback(() => endChannel('drag'), [endChannel]);
  const beginConnectInteraction = useCallback(() => beginChannel('connect'), [beginChannel]);
  const endConnectInteraction = useCallback(() => endChannel('connect'), [endChannel]);

  const resetCanvasInteraction = useCallback(() => {
    activeChannelsRef.current.clear();
    if (interactionIdleTimerRef.current !== null) {
      window.clearTimeout(interactionIdleTimerRef.current);
      interactionIdleTimerRef.current = null;
    }
    setCanvasInteractionActive(false);
  }, []);

  return {
    canvasInteractionActive,
    beginCanvasInteraction,
    endCanvasInteraction,
    beginMoveInteraction,
    endMoveInteraction,
    beginDragInteraction,
    endDragInteraction,
    beginConnectInteraction,
    endConnectInteraction,
    resetCanvasInteraction,
  };
}
