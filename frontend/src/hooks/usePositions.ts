/**
 * Coordinates positions state and side effects for consuming components.
 * Owns cleanup-sensitive lifecycle work so callers receive stable state and actions.
 */
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { headersWithCsrf } from '../api/client';
import {
  recordCanvasDiagnosticEvent,
  updateCanvasDiagnosticsState,
} from '../components/canvas/canvasDiagnostics';
import { type DevicePosition, parsePositionsResponse } from '../types/api';
import { registerBeforeLogoutHandler } from '../utils/sessionReset';

const KEEPALIVE_MAX_BODY_BYTES = 60 * 1024;

/** Describes the position state contract used by the React hook lifecycle. */
export interface PositionState {
  x: number;
  y: number;
  pinned: boolean;
}

/** Describes the position payload contract used by the React hook lifecycle. */
export interface PositionPayload {
  device_id: string;
  x: number;
  y: number;
  pinned: boolean;
}

/** Optional configuration for controlling whether position state triggers React re-renders. */
export interface UsePositionsOptions {
  trackState?: boolean;
}

interface PendingPositionsSave {
  endpoint: string;
  positions: PositionPayload[];
  token: number;
}

interface CommitOptions {
  keepalive?: boolean;
}

const activePositionFlushers = new Set<() => Promise<void>>();

/**
 * Flushes all pending debounced canvas position saves across currently mounted `usePositions`
 * hooks (for example right before logging out, while the auth session is still valid).
 */
export async function flushAllPendingPositions(): Promise<void> {
  if (activePositionFlushers.size === 0) {
    return;
  }
  await Promise.allSettled(Array.from(activePositionFlushers, (flush) => flush()));
}

function positionsEndpoint(mapId: string | null): string {
  return mapId === null
    ? '/api/v1/positions'
    : `/api/v1/canvas/maps/${encodeURIComponent(mapId)}/positions`;
}

function utf8ByteLength(value: string): number {
  if (typeof TextEncoder !== 'undefined') {
    return new TextEncoder().encode(value).byteLength;
  }
  return value.length;
}

function toPositionMap(
  positions: DevicePosition[] | PositionPayload[],
): Map<string, PositionState> {
  return new Map(
    positions.map((position) => [
      position.device_id,
      {
        x: position.x,
        y: position.y,
        pinned: position.pinned,
      },
    ]),
  );
}

function arePositionsEqual(
  prev: Map<string, PositionState>,
  nextPositions: DevicePosition[] | PositionPayload[],
): boolean {
  if (prev.size !== nextPositions.length) {
    return false;
  }
  if (prev.size === 0) {
    return true;
  }
  const seen = new Set<string>();
  for (const pos of nextPositions) {
    if (seen.has(pos.device_id)) {
      return false;
    }
    seen.add(pos.device_id);
    const existing = prev.get(pos.device_id);
    if (
      !existing ||
      existing.x !== pos.x ||
      existing.y !== pos.y ||
      existing.pinned !== pos.pinned
    ) {
      return false;
    }
  }
  return seen.size === prev.size;
}

function updatePositionsIfChanged(
  prev: Map<string, PositionState>,
  nextPositions: DevicePosition[] | PositionPayload[],
): Map<string, PositionState> {
  if (arePositionsEqual(prev, nextPositions)) {
    return prev;
  }
  return toPositionMap(nextPositions);
}

/** Coordinates positions behavior for the React hook lifecycle. */
export function usePositions(mapId: string | null, options?: UsePositionsOptions) {
  const trackState = options?.trackState ?? true;
  const trackStateRef = useRef(trackState);

  const currentEndpoint = positionsEndpoint(mapId);
  const [positions, setPositions] = useState<Map<string, PositionState>>(new Map());
  const [loading, setLoading] = useState(false);
  const timerRef = useRef<number | null>(null);
  const pendingRef = useRef<PendingPositionsSave | null>(null);
  const pendingSaveCountRef = useRef(0);
  const endpointRef = useRef(currentEndpoint);
  const previousEffectEndpointRef = useRef(currentEndpoint);
  const fetchSequenceRef = useRef(0);
  const fetchEndpointRef = useRef<string | null>(null);
  const fetchAbortControllerRef = useRef<AbortController | null>(null);
  const latestSaveTokenByEndpointRef = useRef(new Map<string, number>());
  const saveQueueByEndpointRef = useRef(new Map<string, Promise<void>>());
  const positionSaveFenceDepthByEndpointRef = useRef(new Map<string, number>());

  // Sync committed endpoint/state-tracking refs in useLayoutEffect so React 19
  // concurrent renders never mutate active refs before commit, while still
  // running before child/parent useEffects.
  useLayoutEffect(() => {
    trackStateRef.current = trackState;
    endpointRef.current = currentEndpoint;
  }, [currentEndpoint, trackState]);

  const nextSaveToken = useCallback((endpoint: string): number => {
    const next = (latestSaveTokenByEndpointRef.current.get(endpoint) ?? 0) + 1;
    latestSaveTokenByEndpointRef.current.set(endpoint, next);
    return next;
  }, []);

  const fetchPositions = useCallback(async () => {
    if (fetchAbortControllerRef.current !== null) {
      fetchAbortControllerRef.current.abort();
    }
    const controller = new AbortController();
    fetchAbortControllerRef.current = controller;

    const requestEndpoint = endpointRef.current;
    fetchEndpointRef.current = requestEndpoint;
    const requestSequence = fetchSequenceRef.current + 1;
    fetchSequenceRef.current = requestSequence;
    const isCurrentRequest = () =>
      fetchSequenceRef.current === requestSequence &&
      endpointRef.current === requestEndpoint &&
      fetchAbortControllerRef.current === controller;

    if (trackStateRef.current) {
      setLoading(true);
    }
    try {
      const response = await fetch(requestEndpoint, {
        signal: controller.signal,
        headers: {
          Accept: 'application/json',
        },
      });
      const payload = await response.json().catch(() => null);

      if (!isCurrentRequest() || controller.signal.aborted) {
        return new Map<string, PositionState>();
      }

      if (!response.ok) {
        const message =
          typeof payload === 'object' &&
          payload !== null &&
          'error' in payload &&
          typeof payload.error === 'string'
            ? payload.error
            : response.statusText;
        throw new Error(`Failed to fetch positions: ${response.status} ${message}`);
      }

      const parsed = parsePositionsResponse(payload);
      const nextPositions = toPositionMap(parsed);
      if (!isCurrentRequest() || controller.signal.aborted) {
        return new Map<string, PositionState>();
      }

      if (trackStateRef.current) {
        setPositions((prev) => updatePositionsIfChanged(prev, parsed));
      }
      return nextPositions;
    } catch (error) {
      if (!isCurrentRequest() || controller.signal.aborted) {
        return new Map<string, PositionState>();
      }
      if (
        (error instanceof DOMException && error.name === 'AbortError') ||
        (error instanceof Error && error.name === 'AbortError')
      ) {
        return new Map<string, PositionState>();
      }
      throw error;
    } finally {
      if (isCurrentRequest()) {
        if (trackStateRef.current) {
          setLoading(false);
        }
        fetchAbortControllerRef.current = null;
        fetchEndpointRef.current = null;
      }
    }
  }, []);

  const commitPositionsToEndpoint = useCallback(
    async (
      endpoint: string,
      nextPositions: PositionPayload[],
      token: number,
      commitOptions?: CommitOptions,
    ) => {
      const startedAt = performance.now();
      recordCanvasDiagnosticEvent({
        level: 'debug',
        source: 'positions',
        event: 'positions.save.started',
        message: 'Canvas position save started',
        metadata: {
          endpoint,
          positionCount: nextPositions.length,
          token,
        },
      });

      const body = JSON.stringify({ positions: nextPositions });
      const requestInit: RequestInit = {
        method: 'PUT',
        headers: headersWithCsrf({
          'Content-Type': 'application/json',
          Accept: 'application/json',
        }),
        body,
      };
      if (commitOptions?.keepalive && utf8ByteLength(body) < KEEPALIVE_MAX_BODY_BYTES) {
        requestInit.keepalive = true;
      }

      const response = await fetch(endpoint, requestInit);

      if (!response.ok) {
        const payload = await response.json().catch(() => null);
        const message =
          typeof payload === 'object' &&
          payload !== null &&
          'error' in payload &&
          typeof payload.error === 'string'
            ? payload.error
            : response.statusText;
        throw new Error(`Failed to save positions: ${response.status} ${message}`);
      }

      if (token !== latestSaveTokenByEndpointRef.current.get(endpoint)) {
        return;
      }

      if (endpoint === endpointRef.current) {
        pendingSaveCountRef.current = 0;
        updateCanvasDiagnosticsState({
          positions: {
            pendingSaveCount: 0,
            lastSaveAt: new Date().toISOString(),
            lastSaveDurationMs: Number((performance.now() - startedAt).toFixed(3)),
            lastSaveStatus: 'success',
            lastSaveError: undefined,
          },
        });
      }
      recordCanvasDiagnosticEvent({
        level: 'info',
        source: 'positions',
        event: 'positions.save.succeeded',
        message: 'Canvas positions saved',
        metadata: {
          endpoint,
          positionCount: nextPositions.length,
          token,
        },
      });
    },
    [],
  );

  const enqueuePositionsCommit = useCallback(
    (
      endpoint: string,
      nextPositions: PositionPayload[],
      token: number,
      commitOptions?: CommitOptions,
    ): Promise<void> => {
      const previousCommit = saveQueueByEndpointRef.current.get(endpoint);
      const queuedCommit = previousCommit
        ? previousCommit
            .catch(() => undefined)
            .then(() => commitPositionsToEndpoint(endpoint, nextPositions, token, commitOptions))
        : commitPositionsToEndpoint(endpoint, nextPositions, token, commitOptions);
      saveQueueByEndpointRef.current.set(endpoint, queuedCommit);

      const clearCompletedCommit = () => {
        if (saveQueueByEndpointRef.current.get(endpoint) === queuedCommit) {
          saveQueueByEndpointRef.current.delete(endpoint);
        }
      };
      void queuedCommit.then(clearCompletedCommit, clearCompletedCommit);
      return queuedCommit;
    },
    [commitPositionsToEndpoint],
  );

  const handleSaveFailure = useCallback(
    (error: unknown, endpoint: string, positionCount: number, token: number) => {
      console.error(error);

      if (token !== latestSaveTokenByEndpointRef.current.get(endpoint)) {
        return;
      }

      const saveError = error instanceof Error ? error.message : 'Failed to save positions';
      if (endpoint === endpointRef.current) {
        pendingSaveCountRef.current = 0;
        updateCanvasDiagnosticsState({
          positions: {
            pendingSaveCount: 0,
            lastSaveAt: new Date().toISOString(),
            lastSaveStatus: 'error',
            lastSaveError: saveError,
          },
        });
      }
      recordCanvasDiagnosticEvent({
        level: 'error',
        source: 'positions',
        event: 'positions.save.failed',
        message: 'Canvas position save failed',
        metadata: {
          endpoint,
          error: saveError,
          positionCount,
          token,
        },
      });
    },
    [],
  );

  const flushPendingPositions = useCallback(
    async (flushOptions?: CommitOptions): Promise<void> => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
        timerRef.current = null;
      }
      const pendingPayload = pendingRef.current;
      pendingRef.current = null;

      if (pendingPayload !== null) {
        try {
          await enqueuePositionsCommit(
            pendingPayload.endpoint,
            pendingPayload.positions,
            pendingPayload.token,
            flushOptions,
          );
        } catch (error) {
          handleSaveFailure(
            error,
            pendingPayload.endpoint,
            pendingPayload.positions.length,
            pendingPayload.token,
          );
        }
      }

      const inFlightCommits = Array.from(saveQueueByEndpointRef.current.values());
      if (inFlightCommits.length > 0) {
        await Promise.allSettled(inFlightCommits);
      }
    },
    [enqueuePositionsCommit, handleSaveFailure],
  );

  const flushPreviousEndpointPending = useCallback(
    (targetEndpoint: string) => {
      const pendingPayload = pendingRef.current;
      if (pendingPayload === null || pendingPayload.endpoint === targetEndpoint) {
        return;
      }
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
        timerRef.current = null;
      }
      pendingRef.current = null;
      void enqueuePositionsCommit(
        pendingPayload.endpoint,
        pendingPayload.positions,
        pendingPayload.token,
      ).catch((error) => {
        handleSaveFailure(
          error,
          pendingPayload.endpoint,
          pendingPayload.positions.length,
          pendingPayload.token,
        );
      });
    },
    [enqueuePositionsCommit, handleSaveFailure],
  );

  const schedulePendingSave = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
    }

    timerRef.current = window.setTimeout(() => {
      const payload = pendingRef.current;
      pendingRef.current = null;
      timerRef.current = null;

      if (!payload) {
        return;
      }

      void enqueuePositionsCommit(payload.endpoint, payload.positions, payload.token).catch(
        (error) => {
          handleSaveFailure(error, payload.endpoint, payload.positions.length, payload.token);
        },
      );
    }, 1000);
  }, [enqueuePositionsCommit, handleSaveFailure]);

  useEffect(() => {
    if (previousEffectEndpointRef.current === currentEndpoint) {
      return;
    }
    const previousEndpoint = previousEffectEndpointRef.current;
    previousEffectEndpointRef.current = currentEndpoint;

    if (fetchAbortControllerRef.current !== null && fetchEndpointRef.current === previousEndpoint) {
      fetchAbortControllerRef.current.abort();
      fetchAbortControllerRef.current = null;
      fetchEndpointRef.current = null;
    }

    flushPreviousEndpointPending(currentEndpoint);

    if (fetchEndpointRef.current !== currentEndpoint) {
      fetchSequenceRef.current += 1;
      if (trackStateRef.current) {
        setLoading(false);
      }
    }
    if (trackStateRef.current) {
      setPositions((prev) => (prev.size === 0 ? prev : new Map()));
    }
  }, [currentEndpoint, flushPreviousEndpointPending]);

  const savePositions = useCallback(
    async (nextPositions: PositionPayload[]) => {
      const endpoint = endpointRef.current;
      if ((positionSaveFenceDepthByEndpointRef.current.get(endpoint) ?? 0) > 0) {
        return;
      }
      flushPreviousEndpointPending(endpoint);

      if (trackStateRef.current) {
        setPositions((prev) => updatePositionsIfChanged(prev, nextPositions));
      }
      const token = nextSaveToken(endpoint);
      pendingRef.current = { endpoint, positions: nextPositions, token };
      pendingSaveCountRef.current = 1;
      updateCanvasDiagnosticsState({
        positions: {
          pendingSaveCount: pendingSaveCountRef.current,
          lastSaveStatus: 'pending',
          lastSaveError: undefined,
        },
      });
      recordCanvasDiagnosticEvent({
        level: 'debug',
        source: 'positions',
        event: 'positions.save.queued',
        message: 'Canvas position save queued',
        metadata: {
          endpoint,
          positionCount: nextPositions.length,
          token,
        },
      });

      schedulePendingSave();
    },
    [flushPreviousEndpointPending, nextSaveToken, schedulePendingSave],
  );

  const savePositionsImmediately = useCallback(
    async (nextPositions: PositionPayload[]) => {
      const endpoint = endpointRef.current;
      if ((positionSaveFenceDepthByEndpointRef.current.get(endpoint) ?? 0) > 0) {
        return false;
      }

      flushPreviousEndpointPending(endpoint);
      const displacedPendingSave =
        pendingRef.current !== null && pendingRef.current.endpoint === endpoint
          ? pendingRef.current
          : null;
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
        timerRef.current = null;
      }
      pendingRef.current = null;

      const token = nextSaveToken(endpoint);
      pendingSaveCountRef.current = 1;
      updateCanvasDiagnosticsState({
        positions: {
          pendingSaveCount: 1,
          lastSaveStatus: 'pending',
          lastSaveError: undefined,
        },
      });
      recordCanvasDiagnosticEvent({
        level: 'debug',
        source: 'positions',
        event: 'positions.save.queued',
        message: 'Canvas position save queued',
        metadata: {
          endpoint,
          positionCount: nextPositions.length,
          token,
          immediate: true,
        },
      });

      try {
        await enqueuePositionsCommit(endpoint, nextPositions, token);
      } catch (error) {
        handleSaveFailure(error, endpoint, nextPositions.length, token);
        const canRestorePendingSave =
          displacedPendingSave !== null &&
          displacedPendingSave.endpoint === endpoint &&
          endpoint === endpointRef.current &&
          token === latestSaveTokenByEndpointRef.current.get(endpoint) &&
          pendingRef.current === null;
        if (canRestorePendingSave) {
          const restoredToken = nextSaveToken(endpoint);
          pendingRef.current = {
            ...displacedPendingSave,
            token: restoredToken,
          };
          pendingSaveCountRef.current = 1;
          updateCanvasDiagnosticsState({
            positions: {
              pendingSaveCount: 1,
              lastSaveStatus: 'pending',
              lastSaveError: undefined,
            },
          });
          recordCanvasDiagnosticEvent({
            level: 'debug',
            source: 'positions',
            event: 'positions.save.queued',
            message: 'Canvas position save restored after immediate save failure',
            metadata: {
              endpoint,
              positionCount: displacedPendingSave.positions.length,
              token: restoredToken,
              restored: true,
            },
          });
          schedulePendingSave();
        }
        throw error;
      }

      const saveRemainsCurrent =
        token === latestSaveTokenByEndpointRef.current.get(endpoint) &&
        endpoint === endpointRef.current;
      if (saveRemainsCurrent && trackStateRef.current) {
        setPositions((prev) => updatePositionsIfChanged(prev, nextPositions));
      }
      return saveRemainsCurrent;
    },
    [
      enqueuePositionsCommit,
      flushPreviousEndpointPending,
      handleSaveFailure,
      nextSaveToken,
      schedulePendingSave,
    ],
  );

  // Serializes a server-authoritative layout after older canvas saves and suppresses
  // provisional writes until the authoritative topology has been rendered.
  const withPositionSaveFence = useCallback(
    async <Result>(operation: () => Promise<Result>): Promise<Result> => {
      const endpoint = endpointRef.current;
      positionSaveFenceDepthByEndpointRef.current.set(
        endpoint,
        (positionSaveFenceDepthByEndpointRef.current.get(endpoint) ?? 0) + 1,
      );

      const pendingPayload = pendingRef.current;
      if (pendingPayload?.endpoint === endpoint) {
        if (timerRef.current !== null) {
          window.clearTimeout(timerRef.current);
          timerRef.current = null;
        }
        pendingRef.current = null;
        nextSaveToken(endpoint);
        pendingSaveCountRef.current = 0;
        updateCanvasDiagnosticsState({
          positions: {
            pendingSaveCount: 0,
            lastSaveStatus: 'idle',
            lastSaveError: undefined,
          },
        });
        recordCanvasDiagnosticEvent({
          level: 'debug',
          source: 'positions',
          event: 'positions.save.discarded',
          message: 'Queued canvas positions discarded before an authoritative update',
          metadata: {
            endpoint,
            positionCount: pendingPayload.positions.length,
            token: pendingPayload.token,
          },
        });
      }

      try {
        const inFlightSave = saveQueueByEndpointRef.current.get(endpoint);
        if (inFlightSave) {
          await inFlightSave.catch(() => undefined);
        }
        return await operation();
      } finally {
        const remainingDepth = (positionSaveFenceDepthByEndpointRef.current.get(endpoint) ?? 1) - 1;
        if (remainingDepth > 0) {
          positionSaveFenceDepthByEndpointRef.current.set(endpoint, remainingDepth);
        } else {
          positionSaveFenceDepthByEndpointRef.current.delete(endpoint);
        }
      }
    },
    [nextSaveToken],
  );

  useEffect(() => {
    const flusher = () => flushPendingPositions();
    activePositionFlushers.add(flusher);
    const unregisterBeforeLogout = registerBeforeLogoutHandler(flusher);

    const handlePageHide = () => {
      void flushPendingPositions({ keepalive: true });
    };

    const handleVisibilityChange = () => {
      if (document.visibilityState === 'hidden') {
        void flushPendingPositions({ keepalive: true });
      }
    };

    if (typeof window !== 'undefined') {
      window.addEventListener('pagehide', handlePageHide);
    }
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', handleVisibilityChange);
    }

    return () => {
      unregisterBeforeLogout();
      activePositionFlushers.delete(flusher);
      if (typeof window !== 'undefined') {
        window.removeEventListener('pagehide', handlePageHide);
      }
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', handleVisibilityChange);
      }
      if (fetchAbortControllerRef.current !== null) {
        fetchAbortControllerRef.current.abort();
        fetchAbortControllerRef.current = null;
        fetchEndpointRef.current = null;
      }
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
        timerRef.current = null;
      }
      const pendingPayload = pendingRef.current;
      pendingRef.current = null;

      if (pendingPayload !== null) {
        void enqueuePositionsCommit(
          pendingPayload.endpoint,
          pendingPayload.positions,
          pendingPayload.token,
        ).catch((error) => {
          handleSaveFailure(
            error,
            pendingPayload.endpoint,
            pendingPayload.positions.length,
            pendingPayload.token,
          );
        });
      }
    };
  }, [enqueuePositionsCommit, flushPendingPositions, handleSaveFailure]);

  return {
    positions,
    loading,
    fetchPositions,
    savePositions,
    savePositionsImmediately,
    withPositionSaveFence,
    flushPendingPositions,
  };
}
