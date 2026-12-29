import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';

import { fetchCanvasMapTopology } from '../../api/client';
import {
  applyDeviceImportTopologyLayout,
  continueDeviceImportTopologyRun,
  type DeviceImportTopologyRunSnapshot,
  fetchActiveDeviceImportTopologyRun,
  fetchDeviceImportTopologyRun,
  markDeviceImportTopologyManualEdit,
  retryDeviceImportTopologyRun,
} from '../../api/deviceImport';
import type { CanvasMeasurementTrigger } from './canvasInstrumentation';
import { canvasMapKey } from './canvasTopologySource';
import type { ImportedNodePlacementRequest } from './importedNodePlacementRequest';
import {
  computeTopologyImportLayout,
  type TopologyImportLayoutPosition,
} from './topologyImportLayout';

const POLL_INTERVAL_MS = 1000;
const AUTHORITATIVE_RELOAD_ATTEMPTS = 3;

type CanvasTopologyReloadResult = 'applied' | 'pending' | 'stale' | 'failed';

interface PendingAuthoritativeReload {
  applicationKey: string;
  runID: string;
  mapID: string;
  requestID: string | null;
}

interface PendingRetry {
  promise: Promise<void>;
  token: symbol;
}

export type DeviceImportTopologyPhase = 'discovery' | 'links' | 'layout' | 'complete';

export interface DeviceImportTopologyProgress {
  total: number;
  completed: number;
  running: number;
  warnings: number;
  failed: number;
  neighbors: number;
  linksCreated: number;
  unresolved: number;
}

interface UseDeviceImportTopologyRunInput {
  mapId: string | null;
  request: ImportedNodePlacementRequest | null | undefined;
  renderedMapKey: string | null;
  nodePositions?: Map<string, TopologyImportLayoutPosition>;
  getNodePositions?: () => Map<string, TopologyImportLayoutPosition>;
  reloadTopology: (
    force?: boolean,
    trigger?: CanvasMeasurementTrigger,
  ) => Promise<CanvasTopologyReloadResult>;
  withPositionSaveFence?: <Result>(operation: () => Promise<Result>) => Promise<Result>;
  onConsumed?: (requestId: string) => void;
}

export interface DeviceImportTopologyRunController {
  snapshot: DeviceImportTopologyRunSnapshot | null;
  phase: DeviceImportTopologyPhase | null;
  progress: DeviceImportTopologyProgress;
  applyingLayout: boolean;
  retryPending: boolean;
  mutationBlocked: boolean;
  error: string | null;
  retry: (deviceIDs?: string[]) => Promise<void>;
  continuePartial: () => Promise<void>;
  markManualEdit: () => Promise<void>;
  hasPendingManualEdit: () => boolean;
  refresh: () => Promise<void>;
}

function phaseForSnapshot(
  snapshot: DeviceImportTopologyRunSnapshot | null,
): DeviceImportTopologyPhase | null {
  switch (snapshot?.run.state) {
    case 'importing':
    case 'discovering':
    case 'followup':
      return 'discovery';
    case 'reconciling':
    case 'failed':
      return 'links';
    case 'ready_for_layout':
      return 'layout';
    case 'completed':
      return 'complete';
    default:
      return null;
  }
}

function progressForSnapshot(
  snapshot: DeviceImportTopologyRunSnapshot | null,
): DeviceImportTopologyProgress {
  const progress: DeviceImportTopologyProgress = {
    total: snapshot?.items.length ?? 0,
    completed: 0,
    running: 0,
    warnings: 0,
    failed: 0,
    neighbors: 0,
    linksCreated: 0,
    unresolved: 0,
  };
  for (const item of snapshot?.items ?? []) {
    if (item.state === 'running' || item.state === 'queued') progress.running += 1;
    if (item.state === 'succeeded' || item.state === 'warning' || item.state === 'failed') {
      progress.completed += 1;
    }
    if (item.state === 'warning') progress.warnings += 1;
    if (item.state === 'failed') progress.failed += 1;
    progress.neighbors += item.neighbor_count;
    progress.linksCreated += item.links_created;
    progress.unresolved += item.unresolved_neighbors;
  }
  return progress;
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : 'Topology Bootstrap-Once failed';
}

async function reloadAuthoritativeTopology(
  reloadTopology: UseDeviceImportTopologyRunInput['reloadTopology'],
): Promise<void> {
  let lastResult: Exclude<CanvasTopologyReloadResult, 'applied'> = 'stale';
  for (let attempt = 0; attempt < AUTHORITATIVE_RELOAD_ATTEMPTS; attempt += 1) {
    const result = await reloadTopology(true, 'topology_import_layout');
    if (result === 'applied') {
      return;
    }
    if (result === 'failed') {
      throw new Error('Authoritative map topology reload failed');
    }
    lastResult = result;
  }
  throw new Error(`Authoritative map topology reload remained ${lastResult}`);
}

/**
 * Resumes and coordinates one durable Bootstrap-Once run for the selected map. The backend
 * remains authoritative; polling makes the workflow restart-safe and WebSocket-independent.
 */
export function useDeviceImportTopologyRun({
  mapId,
  request,
  renderedMapKey,
  nodePositions,
  getNodePositions,
  reloadTopology,
  withPositionSaveFence,
  onConsumed,
}: UseDeviceImportTopologyRunInput): DeviceImportTopologyRunController {
  const [snapshot, setSnapshot] = useState<DeviceImportTopologyRunSnapshot | null>(null);
  const [applyingLayout, setApplyingLayout] = useState(false);
  const [retryPending, setRetryPending] = useState(false);
  const [manualEditPending, setManualEditPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [loadedScopeKey, setLoadedScopeKey] = useState<string | null>(null);
  const snapshotRef = useRef<DeviceImportTopologyRunSnapshot | null>(null);
  const scopeRevisionRef = useRef(0);
  const operationRevisionRef = useRef(0);
  const appliedTokensRef = useRef(new Set<string>());
  const applyingLayoutKeyRef = useRef<string | null>(null);
  const pendingAuthoritativeReloadRef = useRef<PendingAuthoritativeReload | null>(null);
  const retryPromisesRef = useRef(new Map<string, PendingRetry>());
  const manualEditRunIDsRef = useRef(new Set<string>());
  const manualEditPromisesRef = useRef(new Map<string, Promise<void>>());
  const requestedRunID =
    request?.mapId === mapId && request.topologyRunId ? request.topologyRunId : null;
  const lookupScopeKey = mapId ? `${mapId}:${requestedRunID ?? 'active'}` : null;
  const lookupPending = lookupScopeKey !== null && loadedScopeKey !== lookupScopeKey;
  const reloadTopologyRef = useRef(reloadTopology);
  const withPositionSaveFenceRef = useRef(withPositionSaveFence);
  const onConsumedRef = useRef(onConsumed);
  const nodePositionsRef = useRef(nodePositions);
  const getNodePositionsRef = useRef(getNodePositions);
  const lookupPendingRef = useRef(lookupPending);

  useLayoutEffect(() => {
    reloadTopologyRef.current = reloadTopology;
    withPositionSaveFenceRef.current = withPositionSaveFence;
    onConsumedRef.current = onConsumed;
    nodePositionsRef.current = nodePositions;
    getNodePositionsRef.current = getNodePositions;
    lookupPendingRef.current = lookupPending;
  }, [
    getNodePositions,
    lookupPending,
    nodePositions,
    onConsumed,
    reloadTopology,
    withPositionSaveFence,
  ]);

  const retainSnapshot = useCallback((next: DeviceImportTopologyRunSnapshot | null) => {
    snapshotRef.current = next;
    setSnapshot(next);
  }, []);

  const refreshSnapshot = useCallback(async () => {
    const scopeRevision = scopeRevisionRef.current;
    const operationRevision = operationRevisionRef.current;
    if (!mapId) {
      retainSnapshot(null);
      setLoadedScopeKey(null);
      return;
    }
    const scopedMapID = mapId;
    const current = snapshotRef.current;
    const runID = current?.run.map_id === scopedMapID ? current.run.id : requestedRunID;
    let next: DeviceImportTopologyRunSnapshot | null;
    try {
      next = runID
        ? await fetchDeviceImportTopologyRun(runID)
        : await fetchActiveDeviceImportTopologyRun(scopedMapID);
    } catch (refreshError) {
      if (
        scopeRevisionRef.current !== scopeRevision ||
        operationRevisionRef.current !== operationRevision
      ) {
        return;
      }
      throw refreshError;
    }
    if (
      scopeRevisionRef.current !== scopeRevision ||
      operationRevisionRef.current !== operationRevision ||
      (next && (next.run.map_id !== scopedMapID || (runID !== null && next.run.id !== runID)))
    ) {
      return;
    }
    retainSnapshot(next);
    setLoadedScopeKey(lookupScopeKey);
    if (pendingAuthoritativeReloadRef.current === null) {
      setError(null);
    }
  }, [lookupScopeKey, mapId, requestedRunID, retainSnapshot]);

  const finishAuthoritativeReload = useCallback(
    (pendingReload: PendingAuthoritativeReload): boolean => {
      const latestSnapshot = snapshotRef.current;
      if (
        latestSnapshot === null ||
        latestSnapshot.run.id !== pendingReload.runID ||
        latestSnapshot.run.map_id !== pendingReload.mapID
      ) {
        return false;
      }

      pendingAuthoritativeReloadRef.current = null;
      applyingLayoutKeyRef.current = null;
      retainSnapshot({
        ...latestSnapshot,
        run: {
          ...latestSnapshot.run,
          state: 'completed',
          completed_at: latestSnapshot.run.completed_at ?? new Date().toISOString(),
        },
      });
      setApplyingLayout(false);
      setError(null);
      if (pendingReload.requestID !== null) {
        onConsumedRef.current?.(pendingReload.requestID);
      }
      return true;
    },
    [retainSnapshot],
  );

  const refresh = useCallback(async () => {
    const scopeRevision = scopeRevisionRef.current;
    const pendingReload = pendingAuthoritativeReloadRef.current;
    if (pendingReload !== null && pendingReload.mapID === mapId) {
      setError(null);
      setApplyingLayout(true);
      try {
        const reload = () => reloadAuthoritativeTopology(reloadTopologyRef.current);
        if (withPositionSaveFenceRef.current) {
          await withPositionSaveFenceRef.current(reload);
        } else {
          await reload();
        }
        if (
          scopeRevisionRef.current === scopeRevision &&
          pendingAuthoritativeReloadRef.current === pendingReload
        ) {
          finishAuthoritativeReload(pendingReload);
        }
      } catch (refreshError) {
        if (
          scopeRevisionRef.current === scopeRevision &&
          pendingAuthoritativeReloadRef.current === pendingReload
        ) {
          setError(errorMessage(refreshError));
        }
      }
      return;
    }

    appliedTokensRef.current.clear();
    setError(null);
    try {
      await refreshSnapshot();
    } catch (refreshError) {
      if (scopeRevisionRef.current === scopeRevision) {
        setError(errorMessage(refreshError));
      }
    }
  }, [finishAuthoritativeReload, mapId, refreshSnapshot]);

  useEffect(() => {
    const scopeRevision = scopeRevisionRef.current + 1;
    scopeRevisionRef.current = scopeRevision;
    operationRevisionRef.current += 1;
    retainSnapshot(null);
    setError(null);
    setApplyingLayout(false);
    applyingLayoutKeyRef.current = null;
    pendingAuthoritativeReloadRef.current = null;
    retryPromisesRef.current.clear();
    setRetryPending(false);
    setManualEditPending(false);
    setLoadedScopeKey(null);
    appliedTokensRef.current.clear();
    manualEditRunIDsRef.current.clear();
    manualEditPromisesRef.current.clear();
    if (!mapId) {
      return () => {
        scopeRevisionRef.current += 1;
      };
    }

    void (
      requestedRunID
        ? fetchDeviceImportTopologyRun(requestedRunID)
        : fetchActiveDeviceImportTopologyRun(mapId)
    )
      .then((next) => {
        if (
          scopeRevisionRef.current !== scopeRevision ||
          (next !== null && next.run.map_id !== mapId)
        )
          return;
        retainSnapshot(next);
        setLoadedScopeKey(lookupScopeKey);
        setError(null);
      })
      .catch((loadError) => {
        if (scopeRevisionRef.current !== scopeRevision) return;
        setError(errorMessage(loadError));
      });

    return () => {
      scopeRevisionRef.current += 1;
    };
  }, [lookupScopeKey, mapId, requestedRunID, retainSnapshot]);

  useEffect(() => {
    const run = snapshot?.run;
    if (!run || run.state === 'completed' || run.state === 'superseded') return;
    const scopeRevision = scopeRevisionRef.current;
    const operationRevision = operationRevisionRef.current;
    const scopedMapID = mapId;
    let cancelled = false;
    let timerId: number | null = null;
    let activeController: AbortController | null = null;

    const scheduleNextPoll = () => {
      if (cancelled) return;
      timerId = window.setTimeout(() => {
        timerId = null;
        if (cancelled) return;
        const controller = new AbortController();
        activeController = controller;
        void fetchDeviceImportTopologyRun(run.id, controller.signal)
          .then((next) => {
            if (
              cancelled ||
              controller.signal.aborted ||
              scopeRevisionRef.current !== scopeRevision ||
              operationRevisionRef.current !== operationRevision ||
              snapshotRef.current?.run.id !== run.id ||
              next.run.id !== run.id ||
              next.run.map_id !== scopedMapID
            ) {
              return;
            }
            retainSnapshot(next);
            if (pendingAuthoritativeReloadRef.current === null) {
              setError(null);
            }
          })
          .catch((pollError) => {
            if (
              !cancelled &&
              !controller.signal.aborted &&
              scopeRevisionRef.current === scopeRevision &&
              operationRevisionRef.current === operationRevision
            ) {
              setError(errorMessage(pollError));
            }
          })
          .finally(() => {
            if (activeController === controller) {
              activeController = null;
            }
            if (
              !cancelled &&
              scopeRevisionRef.current === scopeRevision &&
              operationRevisionRef.current === operationRevision &&
              snapshotRef.current?.run.id === run.id &&
              snapshotRef.current.run.state !== 'completed' &&
              snapshotRef.current.run.state !== 'superseded'
            ) {
              scheduleNextPoll();
            }
          });
      }, POLL_INTERVAL_MS);
    };

    scheduleNextPoll();
    return () => {
      cancelled = true;
      if (timerId !== null) {
        window.clearTimeout(timerId);
      }
      activeController?.abort();
    };
  }, [mapId, retainSnapshot, snapshot?.run.id, snapshot?.run.state]);

  useEffect(() => {
    if (!mapId) return;
    const handleInvalidation = (event: Event) => {
      const detail = (event as CustomEvent<{ run_id?: string; map_id?: string }>).detail;
      if (
        detail?.map_id !== mapId ||
        (snapshotRef.current && detail.run_id !== snapshotRef.current.run.id)
      ) {
        return;
      }
      const scopeRevision = scopeRevisionRef.current;
      void refreshSnapshot().catch((refreshError) => {
        if (scopeRevisionRef.current === scopeRevision) {
          setError(errorMessage(refreshError));
        }
      });
    };
    window.addEventListener('device-import-topology-run-changed', handleInvalidation);
    return () =>
      window.removeEventListener('device-import-topology-run-changed', handleInvalidation);
  }, [mapId, refreshSnapshot]);

  useEffect(() => {
    if (snapshot === null) return;
    const currentSnapshot = snapshot;
    const current = currentSnapshot.run;
    const inputToken = current.layout_input_token;
    const hasIssues = currentSnapshot.items.some(
      (item) =>
        item.state === 'warning' || item.state === 'failed' || item.unresolved_neighbors > 0,
    );
    const hasOnlyEmptyTopologyOutcomes =
      currentSnapshot.items.length > 0 &&
      currentSnapshot.items.every(
        (item) =>
          (item.result_code === 'snmp_unreachable' || item.result_code === 'no_neighbors') &&
          item.neighbor_count === 0 &&
          item.links_created === 0 &&
          item.unresolved_neighbors === 0,
      );
    if (
      current.state !== 'ready_for_layout' ||
      !current.auto_layout_allowed ||
      (hasIssues && !hasOnlyEmptyTopologyOutcomes && !current.backgrounded) ||
      !inputToken ||
      !mapId ||
      current.map_id !== mapId ||
      renderedMapKey !== canvasMapKey(mapId)
    ) {
      return;
    }
    const applicationKey = `${current.id}:${inputToken}`;
    if (appliedTokensRef.current.has(applicationKey)) return;
    appliedTokensRef.current.add(applicationKey);
    const scopeRevision = scopeRevisionRef.current;
    const operationRevision = operationRevisionRef.current;
    applyingLayoutKeyRef.current = applicationKey;
    setApplyingLayout(true);
    setError(null);

    const applyLayout = () =>
      fetchCanvasMapTopology(mapId).then(async (result) => {
        if (result.status !== 'ok') throw new Error('Map topology was not available for layout');
        if (
          scopeRevisionRef.current !== scopeRevision ||
          operationRevisionRef.current !== operationRevision ||
          snapshotRef.current?.run.id !== current.id ||
          snapshotRef.current.run.map_id !== mapId
        ) {
          return;
        }
        const positions = new Map<string, TopologyImportLayoutPosition>();
        for (const [deviceID, position] of Object.entries(result.topology.positions)) {
          positions.set(deviceID, position);
        }
        const currentNodePositions = getNodePositionsRef.current
          ? getNodePositionsRef.current()
          : nodePositionsRef.current;
        if (currentNodePositions) {
          for (const [deviceID, position] of currentNodePositions) {
            if (!positions.has(deviceID)) positions.set(deviceID, position);
          }
        }
        const attentionDeviceIds = new Set(
          currentSnapshot.items
            .filter(
              (item) =>
                item.state === 'failed' ||
                item.state === 'warning' ||
                item.unresolved_neighbors > 0,
            )
            .map((item) => item.device_id),
        );
        const layout = await computeTopologyImportLayout({
          deviceIds: result.topology.devices.map((device) => device.id),
          links: result.topology.links.map((link) => ({
            id: link.id,
            source: link.source_device_id,
            target: link.target_device_id,
            waypoints: result.topology.link_routes?.[link.id]?.waypoints,
          })),
          positions,
          importedDeviceIds: new Set(currentSnapshot.items.map((item) => item.device_id)),
          attentionDeviceIds,
          scope: current.layout_scope,
        });
        if (
          scopeRevisionRef.current !== scopeRevision ||
          operationRevisionRef.current !== operationRevision ||
          snapshotRef.current?.run.id !== current.id ||
          snapshotRef.current.run.map_id !== mapId
        ) {
          return;
        }
        await applyDeviceImportTopologyLayout(current.id, {
          input_token: inputToken,
          positions: layout.positions,
          reset_link_route_ids: layout.resetLinkRouteIds,
        });
        if (
          scopeRevisionRef.current !== scopeRevision ||
          operationRevisionRef.current !== operationRevision ||
          snapshotRef.current?.run.id !== current.id ||
          snapshotRef.current.run.map_id !== mapId
        ) {
          return;
        }
        const pendingReload: PendingAuthoritativeReload = {
          applicationKey,
          runID: current.id,
          mapID: mapId,
          requestID: request?.topologyRunId === current.id ? request.requestId : null,
        };
        pendingAuthoritativeReloadRef.current = pendingReload;
        await reloadAuthoritativeTopology(reloadTopologyRef.current);
        if (
          scopeRevisionRef.current !== scopeRevision ||
          operationRevisionRef.current !== operationRevision ||
          snapshotRef.current?.run.id !== current.id ||
          snapshotRef.current.run.map_id !== mapId
        ) {
          return;
        }
        finishAuthoritativeReload(pendingReload);
      });
    const fencedLayout = withPositionSaveFenceRef.current
      ? withPositionSaveFenceRef.current(applyLayout)
      : applyLayout();

    void fencedLayout
      .catch((layoutError) => {
        if (
          scopeRevisionRef.current !== scopeRevision ||
          operationRevisionRef.current !== operationRevision ||
          snapshotRef.current?.run.id !== current.id ||
          snapshotRef.current.run.map_id !== mapId
        ) {
          return;
        }
        if (errorMessage(layoutError).toLowerCase().includes('stale')) {
          appliedTokensRef.current.delete(applicationKey);
        }
        setError(errorMessage(layoutError));
      })
      .finally(() => {
        if (
          scopeRevisionRef.current === scopeRevision &&
          applyingLayoutKeyRef.current === applicationKey &&
          pendingAuthoritativeReloadRef.current?.applicationKey !== applicationKey
        ) {
          applyingLayoutKeyRef.current = null;
          setApplyingLayout(false);
        }
      });
  }, [finishAuthoritativeReload, mapId, renderedMapKey, request, snapshot]);

  const continuePartial = useCallback(async () => {
    const current = snapshotRef.current?.run;
    if (!current) return;
    const scopeRevision = scopeRevisionRef.current;
    const stillCurrent = () =>
      scopeRevisionRef.current === scopeRevision &&
      snapshotRef.current?.run.id === current.id &&
      snapshotRef.current.run.map_id === current.map_id;
    setError(null);
    try {
      await continueDeviceImportTopologyRun(current.id);
      if (!stillCurrent()) return;
      await refreshSnapshot();
    } catch (actionError) {
      if (stillCurrent()) setError(errorMessage(actionError));
    }
  }, [refreshSnapshot]);

  const retry = useCallback(
    (deviceIDs: string[] = []): Promise<void> => {
      const current = snapshotRef.current?.run;
      if (!current) return Promise.resolve();
      const existing = retryPromisesRef.current.get(current.id);
      if (existing) return existing.promise;
      const scopeRevision = scopeRevisionRef.current;
      const stillCurrent = () =>
        scopeRevisionRef.current === scopeRevision &&
        snapshotRef.current?.run.id === current.id &&
        snapshotRef.current.run.map_id === current.map_id;
      const token = Symbol(current.id);
      setRetryPending(true);
      setError(null);
      const operation = retryDeviceImportTopologyRun(current.id, deviceIDs)
        .then(async () => {
          if (!stillCurrent()) return;
          await refreshSnapshot();
        })
        .catch((actionError) => {
          if (stillCurrent()) setError(errorMessage(actionError));
        })
        .finally(() => {
          if (retryPromisesRef.current.get(current.id)?.token !== token) return;
          retryPromisesRef.current.delete(current.id);
          if (scopeRevisionRef.current === scopeRevision) setRetryPending(false);
        });
      retryPromisesRef.current.set(current.id, { promise: operation, token });
      return operation;
    },
    [refreshSnapshot],
  );

  const markManualEdit = useCallback(async () => {
    if (lookupPending) {
      const lookupError = new Error('Topology import status is still loading');
      setError(lookupError.message);
      throw lookupError;
    }
    const current = snapshotRef.current;
    if (!current?.run.auto_layout_allowed || manualEditRunIDsRef.current.has(current.run.id)) {
      return;
    }
    const existing = manualEditPromisesRef.current.get(current.run.id);
    if (existing) return existing;
    const scopeRevision = scopeRevisionRef.current;
    operationRevisionRef.current += 1;
    const operationRevision = operationRevisionRef.current;
    setManualEditPending(true);
    setError(null);
    const operation = markDeviceImportTopologyManualEdit(current.run.id)
      .then(() => {
        if (
          scopeRevisionRef.current !== scopeRevision ||
          operationRevisionRef.current !== operationRevision ||
          snapshotRef.current?.run.id !== current.run.id ||
          snapshotRef.current.run.map_id !== current.run.map_id
        ) {
          return;
        }
        manualEditRunIDsRef.current.add(current.run.id);
        retainSnapshot({
          ...snapshotRef.current,
          run: {
            ...snapshotRef.current.run,
            state: 'completed',
            auto_layout_allowed: false,
            completed_at: new Date().toISOString(),
          },
        });
      })
      .catch((actionError) => {
        if (
          scopeRevisionRef.current === scopeRevision &&
          operationRevisionRef.current === operationRevision
        ) {
          setError(errorMessage(actionError));
        }
        throw actionError;
      })
      .finally(() => {
        manualEditPromisesRef.current.delete(current.run.id);
        if (
          scopeRevisionRef.current === scopeRevision &&
          operationRevisionRef.current === operationRevision
        ) {
          setManualEditPending(false);
        }
      });
    manualEditPromisesRef.current.set(current.run.id, operation);
    return operation;
  }, [lookupPending, retainSnapshot]);

  const hasPendingManualEdit = useCallback((): boolean => {
    if (lookupPendingRef.current) {
      return true;
    }
    const current = snapshotRef.current;
    return Boolean(
      current?.run.auto_layout_allowed && !manualEditRunIDsRef.current.has(current.run.id),
    );
  }, []);

  const mutationBlocked =
    lookupPending ||
    applyingLayout ||
    manualEditPending ||
    (snapshot !== null &&
      snapshot.run.state !== 'completed' &&
      snapshot.run.state !== 'superseded' &&
      snapshot.run.auto_layout_allowed);

  return useMemo(
    () => ({
      snapshot,
      phase: applyingLayout ? 'layout' : phaseForSnapshot(snapshot),
      progress: progressForSnapshot(snapshot),
      applyingLayout,
      retryPending,
      mutationBlocked,
      error,
      retry,
      continuePartial,
      markManualEdit,
      hasPendingManualEdit,
      refresh,
    }),
    [
      applyingLayout,
      continuePartial,
      error,
      hasPendingManualEdit,
      markManualEdit,
      mutationBlocked,
      refresh,
      retry,
      retryPending,
      snapshot,
    ],
  );
}
