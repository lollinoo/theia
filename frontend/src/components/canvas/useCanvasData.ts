/**
 * Coordinates canvas data state for the topology canvas.
 * Keeps canvas lifecycle, projected graph state, and cleanup behavior explicit for callers.
 */
import type { ReactFlowInstance, SnapGrid } from '@xyflow/react';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';

import { createLink, fetchGrafanaDashboardConfig, fetchSettings } from '../../api/client';
import { publishCanvasRuntimeBootstrap } from '../../hooks/canvasRuntimeBootstrap';
import { type PositionState, usePositions } from '../../hooks/usePositions';
import type { Area, Device, GrafanaDashboardConfig, Link } from '../../types/api';
import {
  type AlertDTO,
  isPrometheusUnavailable,
  type PrometheusStatusPayload,
  type SnapshotPayload,
} from '../../types/metrics';
import type { DeviceNode } from '../DeviceCard';
import type { LinkEdgeType } from '../LinkEdge';
import { type LinkRouteCommit, type LinkRouteEditToken } from '../linkSemantics';
import { applyAlertStatusPatch } from './alertStatusPatch';
import { updateCanvasDiagnosticsState } from './canvasDiagnostics';
import { topologyFitViewPadding, viewportSize } from './canvasHelpers';
import { type CanvasMeasurementTrigger, measureCanvasAsyncWork } from './canvasInstrumentation';
import { recordCanvasLayoutCompleted, recordCanvasLayoutStarted } from './canvasLayoutDiagnostics';
import { mergeEdgeSelectionState } from './canvasPresentationPatches';
import { refreshCanvasSettings } from './canvasSettingsRefresh';
import {
  recordCanvasTopologyLoadFailed,
  recordCanvasTopologyLoadStarted,
  recordCanvasTopologyLoadSucceeded,
} from './canvasTopologyDiagnostics';
import { canvasMapKey, loadCanvasTopologySource } from './canvasTopologySource';
import {
  buildIncrementalLayoutInputs,
  computeIncrementalLayoutPositions,
} from './incrementalLayout';
import {
  prepareManualEdgeMigrationForTopologyLoad,
  recordSavedMapManualEdgeMigrationSkip,
  runDefaultMapManualEdgeMigrationForTopologyLoad,
} from './manualEdgeMigrationOrchestrator';
import { type ScreenRect } from './newNodePlacement';
import { buildExplicitNodePlacements } from './newNodePlacementAdapter';
import {
  buildManualNodePositionsUpdate,
  type ManualNodePositionChange,
} from './nodePositionUpdate';
import { buildRuntimeState, countCanvasActiveAlerts, type RuntimeState } from './runtimeAdapters';
import { applyRuntimeSnapshotPatch } from './runtimeSnapshotPatch';
import {
  createStructuralRefreshQueue,
  type StructuralRefreshQueue,
} from './structuralRefreshQueue';
import {
  buildCanvasTopologyCompositionCacheKey,
  createCanvasTopologyCompositionCache,
} from './topologyCompositionCache';
import { buildTopologyIdentity, collectPlacementDeviceIds } from './topologyIdentity';
import {
  buildNotModifiedTopologyLoadPlan,
  buildShouldFitViewAfterTopologyLoad,
  buildTopologySourceRequestPlan,
} from './topologyLoadPlan';
import {
  buildTopologyCompositionPositionPlan,
  buildTopologyPositionSavePlan,
  buildUsablePositionState,
  mergeNodePresentationState,
  nodePositionsToPositionMap,
} from './topologyPositionState';
import {
  buildTopologyRecoveryFailureNotice,
  buildTopologyRecoveryNotice,
  measurementTriggerForCauses,
  type StructuralRefreshCause,
  type TopologyRecoveryNotice,
} from './topologyRecovery';

export type { TopologyRecoveryNotice } from './topologyRecovery';

interface UseCanvasDataParams {
  mapId: string | null;
  mapName?: string;
  snapshot: SnapshotPayload | null;
  alerts?: AlertDTO[];
  prometheusStatus: PrometheusStatusPayload | null;
  editMode: boolean;
  openDeviceMenu: (event: React.MouseEvent, deviceId: string) => void;
  openEdgeMenu: (event: MouseEvent | React.MouseEvent<SVGPathElement>, edgeID: string) => void;
  onLinkRouteCommit?: LinkRouteCommit;
  getLinkRouteEditToken?: (edgeId: string) => LinkRouteEditToken | undefined;
  reconcileLinkRouteEdges?: (edges: LinkEdgeType[]) => LinkEdgeType[];
  openSelfLinkDetails?: (link: Link) => void;
  reactFlow: ReactFlowInstance<DeviceNode, LinkEdgeType>;
  getCanvasClientRect: () => ScreenRect | null;
  nodes: DeviceNode[];
  setNodes: React.Dispatch<React.SetStateAction<DeviceNode[]>>;
  setEdges: React.Dispatch<React.SetStateAction<LinkEdgeType[]>>;
  snapGrid: SnapGrid | null;
  nodeIndexByIdRef?: React.MutableRefObject<Map<string, number>>;
  edgeIndexByIdRef?: React.MutableRefObject<Map<string, number>>;
  onDevicesChange?: (devices: Device[]) => void;
  onLinksChange?: (links: Link[]) => void;
  onTopologyAreasChange?: (areas: Area[]) => void;
}

interface UseCanvasDataReturn {
  devices: Device[];
  setDevices: React.Dispatch<React.SetStateAction<Device[]>>;
  topologyLinks: Link[];
  topologyAreas: Area[];
  runtimeState: RuntimeState;
  runtimeSummary: RuntimeSummary;
  loading: boolean;
  error: string | null;
  renderedMapKey: string | null;
  loadTopology: (
    isSilentRefresh?: boolean,
    trigger?: CanvasMeasurementTrigger,
  ) => Promise<LoadTopologyResult>;
  requestNewNodePlacement: (deviceId: string) => Promise<void>;
  requestImportedNodePlacement: (
    deviceIds: Iterable<string>,
  ) => Promise<'applied' | 'pending' | 'failed'>;
  withPositionSaveFence: <Result>(operation: () => Promise<Result>) => Promise<Result>;
  grafanaUrlRef: React.MutableRefObject<string>;
  grafanaDashboardConfigRef: React.MutableRefObject<GrafanaDashboardConfig | null>;
  refreshSettings: () => void;
  topologyRecoveryNotice: TopologyRecoveryNotice | null;
  dismissTopologyRecoveryNotice: () => void;
  retryTopologyRefresh: () => void;
  updateNodePosition: (deviceId: string, position: { x: number; y: number }) => void;
  updateNodePositions: (updates: ManualNodePositionChange[]) => void;
}

interface RuntimeSummary {
  alertCount: number;
  prometheusDiagnosticsVisible: boolean;
}

interface LoadTopologyOptions {
  suppressBlockingError?: boolean;
  rethrowOnError?: boolean;
  includeRuntimeBootstrap?: boolean;
  forceFitView?: boolean;
}

type LoadTopologyResult = 'applied' | 'pending' | 'stale' | 'failed';

const structuralRefreshDebounceMs = 250;
const maxCachedMapEntries = 16;
const emptyAlerts: AlertDTO[] = [];
const noopStorage: Pick<Storage, 'getItem' | 'setItem' | 'removeItem'> = {
  getItem: () => null,
  setItem: () => undefined,
  removeItem: () => undefined,
};

function getSafeBrowserStorage(): Pick<Storage, 'getItem' | 'setItem' | 'removeItem'> {
  try {
    return window.localStorage;
  } catch {
    return noopStorage;
  }
}

// nowMs prefers high-resolution browser timing for topology diagnostics.
function nowMs(): number {
  return typeof performance !== 'undefined' && typeof performance.now === 'function'
    ? performance.now()
    : Date.now();
}

function importedPlacementSignature(deviceIds: Iterable<string>): string {
  return JSON.stringify([...new Set(deviceIds)].sort((left, right) => left.localeCompare(right)));
}

function setBoundedMapEntry<V>(map: Map<string, V>, key: string, value: V): void {
  if (map.has(key)) {
    map.delete(key);
  }
  map.set(key, value);
  while (map.size > maxCachedMapEntries) {
    const oldestKey = map.keys().next().value;
    if (oldestKey === undefined) {
      break;
    }
    map.delete(oldestKey);
  }
}

function nodePositionsMatchMap(
  nodes: DeviceNode[],
  existing: Map<string, PositionState> | undefined,
): boolean {
  if (!existing || existing.size !== nodes.length) {
    return false;
  }
  for (let index = 0; index < nodes.length; index += 1) {
    const node = nodes[index];
    const entry = existing.get(node.id);
    if (
      !entry ||
      entry.x !== node.position.x ||
      entry.y !== node.position.y ||
      entry.pinned !== (node.data.pinned ?? false)
    ) {
      return false;
    }
  }
  return true;
}

// useCanvasData orchestrates topology loading, runtime patches, position saves, and recovery notices.
export function useCanvasData({
  mapId,
  mapName,
  snapshot,
  alerts = emptyAlerts,
  prometheusStatus,
  editMode,
  openDeviceMenu,
  openEdgeMenu,
  onLinkRouteCommit,
  getLinkRouteEditToken,
  reconcileLinkRouteEdges,
  openSelfLinkDetails,
  reactFlow,
  getCanvasClientRect,
  nodes,
  setNodes,
  setEdges,
  snapGrid,
  nodeIndexByIdRef,
  edgeIndexByIdRef,
  onDevicesChange,
  onLinksChange,
  onTopologyAreasChange,
}: UseCanvasDataParams): UseCanvasDataReturn {
  const mapKey = canvasMapKey(mapId);
  const diagnosticMapId = mapId ?? 'default';
  const diagnosticMapName = mapName ?? 'Default';
  const [devices, setDevices] = useState<Device[]>([]);
  const [topologyLinks, setTopologyLinks] = useState<Link[]>([]);
  const [topologyAreas, setTopologyAreas] = useState<Area[]>([]);
  const [renderedMapKey, setRenderedMapKey] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const snapshotRef = useRef<SnapshotPayload | null>(null);
  const lastAppliedRuntimeSnapshotRef = useRef<SnapshotPayload | null>(null);
  const alertsRef = useRef<AlertDTO[]>(alerts);
  const prometheusStatusRef = useRef<PrometheusStatusPayload | null>(prometheusStatus);
  const devicesRef = useRef<Device[]>([]);
  const topologyLinksRef = useRef<Link[]>([]);
  const nodesRef = useRef<DeviceNode[]>(nodes);
  const snapGridRef = useRef<SnapGrid | null>(snapGrid);
  const editModeRef = useRef(editMode);
  const activeMapKeyRef = useRef<string>(mapKey);
  const mountedMapKeyRef = useRef<string | null>(null);
  const topologyLoadSequenceRef = useRef(0);
  const topologyLoadAbortControllerRef = useRef<AbortController | null>(null);
  const fitViewRafIdRef = useRef<number | null>(null);
  const nodesOwnerMapKeyRef = useRef<string>(mapKey);
  const lastTopologyIdentityByMapRef = useRef<Map<string, string | null>>(new Map());
  const lastCanvasTopologyEtagByMapRef = useRef<Map<string, string | null>>(new Map());
  const lastUsablePositionStateByMapRef = useRef<Map<string, string>>(new Map());
  const currentNodePositionsByMapRef = useRef<Map<string, Map<string, PositionState>>>(new Map());
  const pendingNewNodePlacementIdsByMapRef = useRef<Map<string, Set<string>>>(new Map());
  const pendingImportedNodePlacementIdsByMapRef = useRef<Map<string, Set<string>>>(new Map());
  const completedImportedPlacementSignaturesByMapRef = useRef<Map<string, Set<string>>>(new Map());
  const topologyCompositionCacheRef = useRef(createCanvasTopologyCompositionCache());
  const skippedSavedMapManualEdgeMigrationRef = useRef<Set<string>>(new Set());
  const grafanaUrlRef = useRef<string>('');
  const grafanaDashboardConfigRef = useRef<GrafanaDashboardConfig | null>(null);
  const { fetchPositions, savePositions, savePositionsImmediately, withPositionSaveFence } =
    usePositions(mapId, { trackState: false });

  const lastBuiltRuntimeStateRef = useRef<{
    devices: Device[];
    links: Link[];
    snapshot: SnapshotPayload | null;
    alerts: AlertDTO[];
    prometheusStatus: PrometheusStatusPayload | null;
    result: RuntimeState;
  } | null>(null);

  const runtimeState = useMemo<RuntimeState>(() => {
    const cached = lastBuiltRuntimeStateRef.current;
    if (
      cached &&
      cached.devices === devices &&
      cached.links === topologyLinks &&
      cached.snapshot === snapshot &&
      cached.alerts === alerts &&
      cached.prometheusStatus === prometheusStatus
    ) {
      return cached.result;
    }
    return buildRuntimeState({
      devices,
      links: topologyLinks,
      snapshot,
      alerts,
      prometheusStatus,
    });
  }, [alerts, devices, prometheusStatus, snapshot, topologyLinks]);
  const runtimeStateRef = useRef<RuntimeState>(runtimeState);

  const runtimeSummary = useMemo<RuntimeSummary>(() => {
    return {
      alertCount: countCanvasActiveAlerts(runtimeState, alerts),
      prometheusDiagnosticsVisible: isPrometheusUnavailable(prometheusStatus),
    };
  }, [alerts, prometheusStatus, runtimeState]);

  const [topologyRecoveryNotice, setTopologyRecoveryNotice] =
    useState<TopologyRecoveryNotice | null>(null);
  const structuralRefreshRunnerRef = useRef<
    (causes: Set<StructuralRefreshCause>) => void | Promise<void>
  >(() => undefined);
  const structuralRefreshQueueRef = useRef<StructuralRefreshQueue | null>(null);
  const lastStructuralRefreshCausesRef = useRef<Set<StructuralRefreshCause>>(new Set());

  // Sync committed state into refs in useLayoutEffect for React 19 concurrent safety.
  useLayoutEffect(() => {
    runtimeStateRef.current = runtimeState;
    prometheusStatusRef.current = prometheusStatus;
    devicesRef.current = devices;
    topologyLinksRef.current = topologyLinks;
    nodesRef.current = nodes;
    snapGridRef.current = snapGrid;
    editModeRef.current = editMode;
    activeMapKeyRef.current = mapKey;
  }, [devices, editMode, mapKey, nodes, prometheusStatus, runtimeState, snapGrid, topologyLinks]);

  // Keep refs in sync so async loadTopology and snapshot effect can read the latest state
  useEffect(() => {
    snapshotRef.current = snapshot;
  }, [snapshot]);
  useEffect(() => {
    alertsRef.current = alerts;
  }, [alerts]);

  useEffect(() => {
    const ownerMapKey = nodesOwnerMapKeyRef.current;
    const existingPositions = currentNodePositionsByMapRef.current.get(ownerMapKey);
    if (nodePositionsMatchMap(nodes, existingPositions)) {
      return;
    }
    setBoundedMapEntry(
      currentNodePositionsByMapRef.current,
      ownerMapKey,
      nodePositionsToPositionMap(nodes),
    );
  }, [nodes]);

  useEffect(() => {
    return () => {
      topologyLoadSequenceRef.current += 1;
      topologyLoadAbortControllerRef.current?.abort();
      topologyLoadAbortControllerRef.current = null;
      if (fitViewRafIdRef.current !== null) {
        window.cancelAnimationFrame(fitViewRafIdRef.current);
        fitViewRafIdRef.current = null;
      }
    };
  }, []);

  useEffect(() => {
    return () => {
      pendingNewNodePlacementIdsByMapRef.current.delete(mapKey);
      pendingImportedNodePlacementIdsByMapRef.current.delete(mapKey);
      completedImportedPlacementSignaturesByMapRef.current.delete(mapKey);
    };
  }, [mapKey]);

  // Propagate device state changes to parent (for Dashboard view)
  useEffect(() => {
    onDevicesChange?.(devices);
  }, [devices, onDevicesChange]);

  // Propagate link state changes to parent (for Hub view)
  useEffect(() => {
    onLinksChange?.(topologyLinks);
  }, [topologyLinks, onLinksChange]);

  useEffect(() => {
    onTopologyAreasChange?.(topologyAreas);
  }, [topologyAreas, onTopologyAreasChange]);

  const loadTopology = useCallback(
    async (
      isSilentRefresh = false,
      trigger: CanvasMeasurementTrigger = 'manual_refresh',
      options: LoadTopologyOptions = {},
    ): Promise<LoadTopologyResult> =>
      measureCanvasAsyncWork('theia:canvas:topology-load', trigger, async () => {
        const requestMapKey = mapKey;
        if (activeMapKeyRef.current !== requestMapKey) {
          return 'stale';
        }
        const importedPlacementRequested =
          (pendingImportedNodePlacementIdsByMapRef.current.get(requestMapKey)?.size ?? 0) > 0;
        const requestSequence = topologyLoadSequenceRef.current + 1;
        topologyLoadSequenceRef.current = requestSequence;
        topologyLoadAbortControllerRef.current?.abort();
        const abortController = new AbortController();
        topologyLoadAbortControllerRef.current = abortController;
        const isCurrentTopologyLoad = () =>
          topologyLoadSequenceRef.current === requestSequence &&
          activeMapKeyRef.current === requestMapKey;
        const requestFitViewAfterLoad = (duration = 320) => {
          if (fitViewRafIdRef.current !== null) {
            window.cancelAnimationFrame(fitViewRafIdRef.current);
          }
          fitViewRafIdRef.current = window.requestAnimationFrame(() => {
            fitViewRafIdRef.current = null;
            if (!isCurrentTopologyLoad()) {
              return;
            }
            reactFlow.fitView({ padding: topologyFitViewPadding, duration });
          });
        };

        const loadStartedAt = nowMs();
        const topologyLoadMetadata = {
          reason: trigger,
          silent: isSilentRefresh,
          mapId: diagnosticMapId,
          mapName: diagnosticMapName,
        };
        recordCanvasTopologyLoadStarted(topologyLoadMetadata);

        if (!isSilentRefresh) {
          setLoading(true);
        }
        setError(null);

        try {
          const browserStorage = getSafeBrowserStorage();
          const manualEdgeMigrationPlan = prepareManualEdgeMigrationForTopologyLoad({
            storage: browserStorage,
            mapId,
          });
          const lastCanvasTopologyEtag =
            lastCanvasTopologyEtagByMapRef.current.get(requestMapKey) ?? null;
          const topologyRequestPlan = buildTopologySourceRequestPlan({
            trigger,
            options,
            mapKey,
            nodesOwnerMapKey: nodesOwnerMapKeyRef.current,
            lastCanvasTopologyEtag,
            manualEdgeMigrationPlan,
          });
          const topologySource = await loadCanvasTopologySource({
            mapId,
            fetchPositions,
            etag: topologyRequestPlan.etag,
            includeRuntimeBootstrap: topologyRequestPlan.includeRuntimeBootstrap,
            forceRuntimeBootstrap: topologyRequestPlan.forceRuntimeBootstrap,
            signal: abortController.signal,
          });
          if (!isCurrentTopologyLoad()) {
            return 'stale';
          }
          let bootstrapAccepted = false;
          if (topologySource.status === 'ok' && topologySource.runtimeSnapshot !== undefined) {
            bootstrapAccepted = publishCanvasRuntimeBootstrap({
              snapshot: topologySource.runtimeSnapshot,
              runtimeStreamId: topologySource.runtimeStreamId,
              runtimeVersion: topologySource.runtimeVersion,
              runtimeIdentity: topologySource.runtimeIdentity,
            });
            if (bootstrapAccepted || snapshotRef.current === null) {
              snapshotRef.current = topologySource.runtimeSnapshot;
            }
          }
          recordSavedMapManualEdgeMigrationSkip({
            plan: manualEdgeMigrationPlan,
            mapId,
            mapKey,
            skippedKeys: skippedSavedMapManualEdgeMigrationRef.current,
            topologyLoadMetadata,
          });
          if (topologySource.status === 'not-modified') {
            const notModifiedPlan = buildNotModifiedTopologyLoadPlan({
              responseEtag: topologySource.etag,
              lastCanvasTopologyEtag,
              forceFitView: options.forceFitView === true,
            });
            setBoundedMapEntry(
              lastCanvasTopologyEtagByMapRef.current,
              requestMapKey,
              notModifiedPlan.etag,
            );
            if (notModifiedPlan.shouldFitView && !importedPlacementRequested) {
              requestFitViewAfterLoad();
            }
            recordCanvasTopologyLoadSucceeded({
              metadata: topologyLoadMetadata,
              durationMs: nowMs() - loadStartedAt,
              notModified: true,
            });
            return importedPlacementRequested ? 'pending' : 'applied';
          }

          const fetchedDevices = topologySource.devices;
          const fetchedLinks = topologySource.links;
          const fetchedLinkRoutes = topologySource.linkRoutes ?? {};
          const fetchedAreas = topologySource.areas;
          const savedPositions = topologySource.positions;
          const useBootstrapSnapshot =
            topologySource.runtimeSnapshot !== undefined &&
            (bootstrapAccepted || snapshotRef.current === null);
          const runtimeSnapshot = useBootstrapSnapshot
            ? topologySource.runtimeSnapshot!
            : snapshotRef.current;
          updateCanvasDiagnosticsState({
            topology: {
              topologyVersion: topologySource.topologyVersion,
              runtimeVersion:
                topologySource.runtimeVersion === undefined
                  ? undefined
                  : String(topologySource.runtimeVersion),
              schemaVersion: topologySource.schemaVersion,
            },
            graph: {
              canonicalNodeCount: fetchedDevices.length,
              canonicalEdgeCount: fetchedLinks.length,
            },
          });

          const manualEdgeMigrationResult = await runDefaultMapManualEdgeMigrationForTopologyLoad({
            plan: manualEdgeMigrationPlan,
            storage: browserStorage,
            existingLinks: fetchedLinks,
            createLink,
            isCurrentTopologyLoad,
          });
          if (!isCurrentTopologyLoad()) {
            return 'stale';
          }
          if (manualEdgeMigrationResult.status === 'stale') {
            return 'stale';
          }
          const nextCanvasTopologyEtag =
            manualEdgeMigrationResult.appliedCount > 0 ? null : (topologySource.etag ?? null);

          const topologyIdentity = buildTopologyIdentity(fetchedDevices, fetchedLinks);
          const currentNodePositions =
            currentNodePositionsByMapRef.current.get(mapKey) ?? new Map();
          const structureChanged =
            lastTopologyIdentityByMapRef.current.get(mapKey) !== topologyIdentity.signature;
          const { effectivePositions, currentPositionsForComposition } =
            buildTopologyCompositionPositionPlan({
              trigger,
              savedPositions,
              currentNodePositions,
            });

          const usablePositionState = buildUsablePositionState(
            fetchedDevices,
            currentNodePositions,
            savedPositions,
          );
          // Read any pending snapshot so first-load metrics are included in the
          // initial node/edge data -- eliminates the race where the WS snapshot
          // arrives before loadTopology resolves and the snapshot effect maps over
          // an empty node array.
          const currentPrometheusStatus = prometheusStatusRef.current;
          const currentAlerts = alertsRef.current;
          const runtimeState = buildRuntimeState({
            devices: fetchedDevices,
            links: fetchedLinks,
            snapshot: runtimeSnapshot,
            alerts: currentAlerts,
            prometheusStatus: currentPrometheusStatus,
          });
          lastBuiltRuntimeStateRef.current = {
            devices: fetchedDevices,
            links: fetchedLinks,
            snapshot: runtimeSnapshot,
            alerts: currentAlerts,
            prometheusStatus: currentPrometheusStatus,
            result: runtimeState,
          };
          const pendingImportedDeviceIds = new Set(
            pendingImportedNodePlacementIdsByMapRef.current.get(requestMapKey) ?? [],
          );
          const strictImportedPlacement = pendingImportedDeviceIds.size > 0;
          const pendingDeviceIds = strictImportedPlacement
            ? pendingImportedDeviceIds
            : new Set(pendingNewNodePlacementIdsByMapRef.current.get(requestMapKey) ?? []);
          if (strictImportedPlacement) {
            const fetchedDeviceIds = new Set(fetchedDevices.map((device) => device.id));
            for (const deviceId of pendingImportedDeviceIds) {
              if (!fetchedDeviceIds.has(deviceId)) {
                return 'pending';
              }
            }
          }
          const canvasRect = getCanvasClientRect();
          const explicitPlacement =
            pendingDeviceIds.size > 0 && canvasRect !== null
              ? buildExplicitNodePlacements({
                  reactFlow,
                  canvasRect,
                  devices: fetchedDevices,
                  links: fetchedLinks,
                  deviceIds: pendingDeviceIds,
                  snapGrid: snapGridRef.current,
                  collisionPolicy: strictImportedPlacement ? 'expand-collision-free' : 'viewport',
                })
              : {
                  positions: new Map<string, { x: number; y: number }>(),
                  placedDeviceIds: new Set<string>(),
                  unplacedDeviceIds: strictImportedPlacement
                    ? new Set(pendingImportedDeviceIds)
                    : new Set<string>(),
                };
          if (strictImportedPlacement && explicitPlacement.unplacedDeviceIds.size > 0) {
            throw new Error('Unable to place imported nodes without overlap');
          }
          const shouldFitViewAfterLoad =
            strictImportedPlacement ||
            (pendingDeviceIds.size === 0 &&
              buildShouldFitViewAfterTopologyLoad({
                trigger,
                forceFitView: options.forceFitView === true,
                usablePositionState,
              }));
          const consumeAppliedExplicitPlacements = () => {
            if (strictImportedPlacement) {
              const completedForMap =
                completedImportedPlacementSignaturesByMapRef.current.get(requestMapKey) ??
                new Set<string>();
              completedForMap.add(importedPlacementSignature(pendingImportedDeviceIds));
              setBoundedMapEntry(
                completedImportedPlacementSignaturesByMapRef.current,
                requestMapKey,
                completedForMap,
              );
              pendingImportedNodePlacementIdsByMapRef.current.delete(requestMapKey);
              return;
            }
            const pendingForMap = pendingNewNodePlacementIdsByMapRef.current.get(requestMapKey);
            if (!pendingForMap) return;
            for (const deviceId of explicitPlacement.placedDeviceIds) {
              pendingForMap.delete(deviceId);
            }
            if (pendingForMap.size === 0) {
              pendingNewNodePlacementIdsByMapRef.current.delete(requestMapKey);
            }
          };
          const composeTopologyWithCache = (
            computedPositions: Map<string, { x: number; y: number }>,
            placementDeviceIds: Set<string>,
          ) => {
            // A refresh can cross an edit-mode toggle while its HTTP request is pending.
            const currentEditMode = editModeRef.current;
            const compositionInput = {
              devices: fetchedDevices,
              links: fetchedLinks,
              linkRoutes: fetchedLinkRoutes,
              onLinkRouteCommit,
              getLinkRouteEditToken,
              runtimeState,
              savedPositions: effectivePositions,
              computedPositions,
              currentPositions: currentPositionsForComposition,
              explicitPositions: explicitPlacement.positions,
              editMode: currentEditMode,
              openDeviceMenu,
              openEdgeMenu,
              openSelfLinkDetails,
              placementDeviceIds,
              alerts: alertsRef.current,
              snapGrid: snapGridRef.current,
            };
            const composition = topologyCompositionCacheRef.current.compose(
              compositionInput,
              buildCanvasTopologyCompositionCacheKey({
                mapKey,
                topologySignature: topologyIdentity.signature,
                topologyVersion: topologySource.topologyVersion,
                topologyEtag: topologySource.etag,
                schemaVersion: topologySource.schemaVersion,
                devices: fetchedDevices,
                links: fetchedLinks,
                linkRoutes: fetchedLinkRoutes,
                savedPositions: effectivePositions,
                computedPositions,
                currentPositions: currentPositionsForComposition,
                explicitPositions: explicitPlacement.positions,
                editMode: currentEditMode,
                snapGrid: snapGridRef.current,
                placementDeviceIds,
                runtimeIdentity: topologySource.runtimeIdentity,
                runtimeVersion: topologySource.runtimeVersion,
                runtimeSnapshot,
                runtimeSnapshotAuthoritative: useBootstrapSnapshot,
                alerts: alertsRef.current,
                prometheusStatus: currentPrometheusStatus,
                openDeviceMenu,
                openEdgeMenu,
                openSelfLinkDetails,
                onLinkRouteCommit,
              }),
            );
            const reconciledEdges = reconcileLinkRouteEdges?.(composition.edges);
            if (reconciledEdges === undefined || reconciledEdges === composition.edges) {
              return composition;
            }
            return { ...composition, edges: reconciledEdges };
          };

          const reconcileLatestSnapshotAfterCommit = () => {
            const latestSnapshot = snapshotRef.current;
            if (latestSnapshot !== null && latestSnapshot !== runtimeSnapshot) {
              lastAppliedRuntimeSnapshotRef.current = applyRuntimeSnapshotPatch({
                previousSnapshot: runtimeSnapshot,
                snapshot: latestSnapshot,
                devices: fetchedDevices,
                links: fetchedLinks,
                alerts: alertsRef.current,
                prometheusStatus: prometheusStatusRef.current,
                setNodes,
                setEdges,
                openEdgeMenu,
                nodeIndexById: nodeIndexByIdRef?.current,
                edgeIndexById: edgeIndexByIdRef?.current,
                setDevices,
              });
            }
          };

          const preserveEdgeSelection = nodesOwnerMapKeyRef.current === requestMapKey;

          if (!structureChanged) {
            const { nodes: nextNodes, edges: nextEdges } = composeTopologyWithCache(
              new Map<string, { x: number; y: number }>(),
              new Set(),
            );
            const positionSavePlan = buildTopologyPositionSavePlan(nextNodes, savedPositions);
            if (strictImportedPlacement && positionSavePlan.shouldSave) {
              const saveRemainsCurrent = await savePositionsImmediately(positionSavePlan.payload);
              if (!saveRemainsCurrent || !isCurrentTopologyLoad()) {
                return 'stale';
              }
            }
            setDevices(fetchedDevices);
            setTopologyLinks(fetchedLinks);
            setTopologyAreas(fetchedAreas);
            nodesOwnerMapKeyRef.current = mapKey;
            setRenderedMapKey(mapKey);
            setBoundedMapEntry(
              currentNodePositionsByMapRef.current,
              mapKey,
              nodePositionsToPositionMap(nextNodes),
            );
            setNodes((currentNodes) => mergeNodePresentationState(nextNodes, currentNodes));
            setEdges((currentEdges) =>
              preserveEdgeSelection ? mergeEdgeSelectionState(nextEdges, currentEdges) : nextEdges,
            );
            lastAppliedRuntimeSnapshotRef.current = runtimeSnapshot;
            reconcileLatestSnapshotAfterCommit();
            if (!strictImportedPlacement && positionSavePlan.shouldSave) {
              void savePositions(positionSavePlan.payload);
            }
            consumeAppliedExplicitPlacements();
            setBoundedMapEntry(
              lastTopologyIdentityByMapRef.current,
              mapKey,
              topologyIdentity.signature,
            );
            setBoundedMapEntry(
              lastUsablePositionStateByMapRef.current,
              mapKey,
              usablePositionState,
            );
            recordCanvasTopologyLoadSucceeded({
              metadata: topologyLoadMetadata,
              durationMs: nowMs() - loadStartedAt,
              deviceCount: fetchedDevices.length,
              linkCount: fetchedLinks.length,
              positionCount: savedPositions.size,
              placementDeviceCount: explicitPlacement.placedDeviceIds.size,
              structureChanged,
            });
            if (shouldFitViewAfterLoad) {
              requestFitViewAfterLoad();
            }
            setBoundedMapEntry(
              lastCanvasTopologyEtagByMapRef.current,
              requestMapKey,
              nextCanvasTopologyEtag,
            );
            return 'applied';
          }

          const placementDeviceIds = collectPlacementDeviceIds(
            fetchedDevices,
            currentNodePositions,
            savedPositions,
            currentNodePositions.keys(),
          );
          const { width, height } = viewportSize();
          const { layoutNodes, layoutEdges } = buildIncrementalLayoutInputs({
            devices: fetchedDevices,
            links: fetchedLinks,
            placementDeviceIds,
            effectivePositions,
          });
          const computedPositions =
            layoutNodes.length > 0
              ? await measureCanvasAsyncWork('theia:canvas:layout', trigger, async () => {
                  const layoutStartedAt = nowMs();
                  recordCanvasLayoutStarted({
                    reason: trigger,
                    nodeCount: layoutNodes.length,
                    edgeCount: layoutEdges.length,
                  });
                  const positions = await computeIncrementalLayoutPositions({
                    layoutNodes,
                    layoutEdges,
                    placementDeviceIds,
                    width,
                    height,
                  });
                  if (!isCurrentTopologyLoad()) {
                    return positions;
                  }
                  recordCanvasLayoutCompleted({
                    reason: trigger,
                    nodeCount: layoutNodes.length,
                    durationMs: nowMs() - layoutStartedAt,
                  });
                  return positions;
                })
              : new Map<string, { x: number; y: number }>();
          if (!isCurrentTopologyLoad()) {
            return 'stale';
          }

          const { nodes: composedNodes, edges: composedEdges } = composeTopologyWithCache(
            computedPositions,
            placementDeviceIds,
          );
          const positionSavePlan = buildTopologyPositionSavePlan(composedNodes, savedPositions);
          if (strictImportedPlacement && positionSavePlan.shouldSave) {
            const saveRemainsCurrent = await savePositionsImmediately(positionSavePlan.payload);
            if (!saveRemainsCurrent || !isCurrentTopologyLoad()) {
              return 'stale';
            }
          }

          // Apply all state updates together as urgent (not in startTransition).
          // Previously these were wrapped in startTransition which made them
          // low-priority, allowing WebSocket snapshot effects (which depend on
          // devices.length) to interrupt and race with the transition's setNodes,
          // sometimes causing all canvas nodes to vanish after a device delete.
          setDevices(fetchedDevices);
          setTopologyLinks(fetchedLinks);
          setTopologyAreas(fetchedAreas);
          nodesOwnerMapKeyRef.current = mapKey;
          setRenderedMapKey(mapKey);
          setBoundedMapEntry(
            currentNodePositionsByMapRef.current,
            mapKey,
            nodePositionsToPositionMap(composedNodes),
          );
          setNodes((currentNodes) => {
            return mergeNodePresentationState(composedNodes, currentNodes);
          });
          setEdges((currentEdges) =>
            preserveEdgeSelection
              ? mergeEdgeSelectionState(composedEdges, currentEdges)
              : composedEdges,
          );
          lastAppliedRuntimeSnapshotRef.current = runtimeSnapshot;
          reconcileLatestSnapshotAfterCommit();

          if (!strictImportedPlacement && positionSavePlan.shouldSave) {
            void savePositions(positionSavePlan.payload);
          }
          consumeAppliedExplicitPlacements();

          if (shouldFitViewAfterLoad) {
            requestFitViewAfterLoad();
          }

          setBoundedMapEntry(
            lastTopologyIdentityByMapRef.current,
            mapKey,
            topologyIdentity.signature,
          );
          setBoundedMapEntry(lastUsablePositionStateByMapRef.current, mapKey, usablePositionState);
          const appliedPlacementDeviceIds = new Set([
            ...placementDeviceIds,
            ...explicitPlacement.placedDeviceIds,
          ]);
          recordCanvasTopologyLoadSucceeded({
            metadata: topologyLoadMetadata,
            durationMs: nowMs() - loadStartedAt,
            deviceCount: fetchedDevices.length,
            linkCount: fetchedLinks.length,
            positionCount: savedPositions.size,
            placementDeviceCount: appliedPlacementDeviceIds.size,
            structureChanged,
          });
          setBoundedMapEntry(
            lastCanvasTopologyEtagByMapRef.current,
            requestMapKey,
            nextCanvasTopologyEtag,
          );
          return 'applied';
        } catch (loadError) {
          if (!isCurrentTopologyLoad() || abortController.signal.aborted) {
            return 'stale';
          }
          const topologyError =
            loadError instanceof Error ? loadError : new Error('Failed to load topology');
          recordCanvasTopologyLoadFailed({
            metadata: topologyLoadMetadata,
            durationMs: nowMs() - loadStartedAt,
            error: topologyError.message,
          });

          if (!options.suppressBlockingError) {
            setError(topologyError.message);
          }

          if (options.rethrowOnError) {
            throw topologyError;
          }
          return 'failed';
        } finally {
          if (topologyLoadAbortControllerRef.current === abortController) {
            topologyLoadAbortControllerRef.current = null;
          }
          // A silent request may supersede a blocking load and inherit its spinner.
          if (isCurrentTopologyLoad()) {
            setLoading(false);
          }
        }
      }),
    [
      openDeviceMenu,
      openEdgeMenu,
      openSelfLinkDetails,
      onLinkRouteCommit,
      getLinkRouteEditToken,
      reconcileLinkRouteEdges,
      reactFlow,
      getCanvasClientRect,
      setNodes,
      setEdges,
      nodeIndexByIdRef,
      edgeIndexByIdRef,
      fetchPositions,
      savePositions,
      savePositionsImmediately,
      mapId,
      mapKey,
      diagnosticMapId,
      diagnosticMapName,
    ],
  );

  const requestNewNodePlacement = useCallback(
    async (deviceId: string) => {
      if (deviceId.length === 0) return;

      const pendingForMap =
        pendingNewNodePlacementIdsByMapRef.current.get(mapKey) ?? new Set<string>();
      pendingForMap.add(deviceId);
      setBoundedMapEntry(pendingNewNodePlacementIdsByMapRef.current, mapKey, pendingForMap);

      setBoundedMapEntry(lastCanvasTopologyEtagByMapRef.current, mapKey, null);
      await loadTopology(true, 'manual_refresh');
    },
    [loadTopology, mapKey],
  );

  const requestImportedNodePlacement = useCallback(
    async (deviceIds: Iterable<string>): Promise<'applied' | 'pending' | 'failed'> => {
      const normalizedDeviceIds = new Set(
        [...deviceIds].map((deviceId) => deviceId.trim()).filter(Boolean),
      );
      if (normalizedDeviceIds.size === 0) return 'pending';
      const signature = importedPlacementSignature(normalizedDeviceIds);
      if (
        completedImportedPlacementSignaturesByMapRef.current.get(mapKey)?.has(signature) === true
      ) {
        return 'applied';
      }

      setBoundedMapEntry(
        pendingImportedNodePlacementIdsByMapRef.current,
        mapKey,
        normalizedDeviceIds,
      );
      setBoundedMapEntry(lastCanvasTopologyEtagByMapRef.current, mapKey, null);
      const result = await loadTopology(true, 'manual_refresh');
      if (result === 'applied' || result === 'failed' || result === 'pending') return result;
      return 'pending';
    },
    [loadTopology, mapKey],
  );

  const dismissTopologyRecoveryNotice = useCallback(() => {
    setTopologyRecoveryNotice(null);
  }, []);

  const loadTopologyForConsumer = useCallback(
    (isSilentRefresh = false, trigger: CanvasMeasurementTrigger = 'manual_refresh') =>
      loadTopology(
        isSilentRefresh,
        trigger,
        trigger === 'topology_import_layout'
          ? { suppressBlockingError: true, rethrowOnError: true }
          : {},
      ),
    [loadTopology],
  );

  const runStructuralRefresh = useCallback(
    async (causes: Set<StructuralRefreshCause>) => {
      const refreshCauses = new Set(causes);
      lastStructuralRefreshCausesRef.current = refreshCauses;
      setTopologyRecoveryNotice(null);

      try {
        const loadResult = await loadTopology(true, measurementTriggerForCauses(refreshCauses), {
          suppressBlockingError: true,
          rethrowOnError: true,
          includeRuntimeBootstrap: refreshCauses.has('backend-resync-required'),
        });
        if (loadResult !== 'applied') {
          return;
        }
        setTopologyRecoveryNotice(buildTopologyRecoveryNotice(refreshCauses));
      } catch {
        setTopologyRecoveryNotice(buildTopologyRecoveryFailureNotice());
      }
    },
    [loadTopology],
  );

  useEffect(() => {
    structuralRefreshRunnerRef.current = (causes) => {
      return runStructuralRefresh(causes);
    };
  }, [runStructuralRefresh]);

  const retryTopologyRefresh = useCallback(() => {
    const retryCauses =
      lastStructuralRefreshCausesRef.current.size > 0
        ? new Set(lastStructuralRefreshCausesRef.current)
        : new Set<StructuralRefreshCause>(['topology-changed']);
    void runStructuralRefresh(retryCauses);
  }, [runStructuralRefresh]);

  const updateNodePositions = useCallback(
    (updates: ManualNodePositionChange[]) => {
      if (updates.length === 0) {
        return;
      }
      const activeMapKey = activeMapKeyRef.current;
      if (mapKey !== activeMapKey || nodesOwnerMapKeyRef.current !== activeMapKey) {
        return;
      }

      const updatePlan = buildManualNodePositionsUpdate({
        updates,
        nodes: nodesRef.current,
        devices: devicesRef.current,
        links: topologyLinksRef.current,
        openEdgeMenu,
        snapGrid: snapGridRef.current,
      });
      if (updatePlan === null) {
        return;
      }

      const ownerMapKey = nodesOwnerMapKeyRef.current;

      setNodes(updatePlan.applyToNodes);
      setBoundedMapEntry(currentNodePositionsByMapRef.current, ownerMapKey, updatePlan.positionMap);
      setEdges(updatePlan.buildEdges);
      if (ownerMapKey === activeMapKeyRef.current) {
        void savePositions(updatePlan.positionPayload);
      }
    },
    [mapKey, openEdgeMenu, savePositions, setEdges, setNodes],
  );

  const updateNodePosition = useCallback(
    (deviceId: string, position: { x: number; y: number }) => {
      updateNodePositions([{ deviceId, position }]);
    },
    [updateNodePositions],
  );

  const queueStructuralRefresh = useCallback((cause: StructuralRefreshCause) => {
    if (structuralRefreshQueueRef.current === null) {
      structuralRefreshQueueRef.current = createStructuralRefreshQueue({
        debounceMs: structuralRefreshDebounceMs,
        runRefresh: (causes) => structuralRefreshRunnerRef.current(causes),
        setTimeoutFn: window.setTimeout.bind(window),
        clearTimeoutFn: window.clearTimeout.bind(window),
      });
    }

    structuralRefreshQueueRef.current.queue(cause);
  }, []);

  // Initial load
  useEffect(() => {
    void loadTopology(false, 'initial_load');
  }, []);

  useEffect(() => {
    if (mountedMapKeyRef.current === null) {
      mountedMapKeyRef.current = mapKey;
      return;
    }

    if (mountedMapKeyRef.current === mapKey) {
      return;
    }

    mountedMapKeyRef.current = mapKey;
    void loadTopology(false, 'manual_refresh', { forceFitView: true });
  }, [loadTopology, mapKey]);

  useEffect(() => {
    window.__THEIA_CANVAS_FORCE_REFRESH__ = () => {
      void loadTopology(true, 'manual_refresh');
    };

    return () => {
      if (window.__THEIA_CANVAS_FORCE_REFRESH__) {
        window.__THEIA_CANVAS_FORCE_REFRESH__ = undefined;
      }
    };
  }, [loadTopology]);

  // Route reconnect, resync, and topology notifications through one structural
  // refresh scheduler so clustered events produce a single revalidation pass.
  useEffect(() => {
    const handleReconnect = () => {
      queueStructuralRefresh('backend-reconnected');
    };
    const handleResyncRequired = (event: Event) => {
      const detail = 'detail' in event ? event.detail : undefined;
      if (
        typeof detail === 'object' &&
        detail !== null &&
        'strategy' in detail &&
        detail.strategy === 'stream'
      ) {
        return;
      }
      queueStructuralRefresh('backend-resync-required');
    };
    const handleTopologyChanged = () => {
      queueStructuralRefresh('topology-changed');
    };

    window.addEventListener('backend-reconnected', handleReconnect);
    window.addEventListener('backend-resync-required', handleResyncRequired);
    window.addEventListener('topology-changed', handleTopologyChanged);

    return () => {
      structuralRefreshQueueRef.current?.cancel();
      window.removeEventListener('backend-reconnected', handleReconnect);
      window.removeEventListener('backend-resync-required', handleResyncRequired);
      window.removeEventListener('topology-changed', handleTopologyChanged);
    };
  }, [queueStructuralRefresh]);

  // Re-fetch settings (Grafana URLs) on demand; called on mount and after
  // any settings panel or device config panel saves Grafana URL changes.
  const refreshSettings = useCallback(() => {
    refreshCanvasSettings({
      fetchSettings,
      fetchGrafanaDashboardConfig,
      grafanaUrlRef,
      grafanaDashboardConfigRef,
    });
  }, []);

  // Fetch settings on mount
  useEffect(() => {
    refreshSettings();
  }, [refreshSettings]);

  useEffect(() => {
    if (topologyRecoveryNotice?.tone !== 'success') {
      return;
    }

    const timer = window.setTimeout(() => {
      setTopologyRecoveryNotice((current) => (current?.tone === 'success' ? null : current));
    }, 4000);

    return () => {
      window.clearTimeout(timer);
    };
  }, [topologyRecoveryNotice]);

  // Apply snapshot data to nodes and edges.
  //
  // IMPORTANT: This effect intentionally does NOT depend on devices.length or
  // topologyLinks.length. Previously those were included to re-apply snapshot
  // data after topology changes (add/delete device or link), but loadTopology
  // already bakes snapshot data into the nodes/edges it builds (via
  // snapshotRef.current). The redundant re-trigger caused a cascade of
  // competing setNodes/setEdges calls that produced rendering glitches:
  //   loadTopology setNodes -> devices.length changes -> snapshot effect
  //   setNodes again -> displayNodes new refs -> StoreUpdater replace cycle.
  // By only reacting to actual snapshot or Prometheus status changes, we
  // eliminate the double-update after add/delete operations.
  //
  // The promDown override uses devicesRef (always current) instead of the
  // devices state variable so it doesn't need devices.length as a dependency.
  useEffect(() => {
    if (snapshot === null) {
      return;
    }

    lastAppliedRuntimeSnapshotRef.current = applyRuntimeSnapshotPatch({
      previousSnapshot: lastAppliedRuntimeSnapshotRef.current,
      snapshot,
      devices: devicesRef.current,
      links: topologyLinksRef.current,
      alerts: alertsRef.current,
      prometheusStatus,
      setNodes,
      setEdges,
      openEdgeMenu,
      nodeIndexById: nodeIndexByIdRef?.current,
      edgeIndexById: edgeIndexByIdRef?.current,
      runtimeState: runtimeStateRef.current,
      setDevices,
    });
  }, [
    edgeIndexByIdRef,
    nodeIndexByIdRef,
    openEdgeMenu,
    prometheusStatus,
    setDevices,
    setEdges,
    setNodes,
    snapshot,
  ]);

  useEffect(() => {
    applyAlertStatusPatch({
      snapshot,
      alerts,
      setNodes,
      setEdges,
      nodeIndexById: nodeIndexByIdRef?.current,
      edgeIndexById: edgeIndexByIdRef?.current,
    });
  }, [alerts, edgeIndexByIdRef, nodeIndexByIdRef, setEdges, setNodes]);

  return {
    devices,
    setDevices,
    topologyLinks,
    topologyAreas,
    runtimeState,
    runtimeSummary,
    loading,
    error,
    renderedMapKey,
    loadTopology: loadTopologyForConsumer,
    requestNewNodePlacement,
    requestImportedNodePlacement,
    withPositionSaveFence,
    grafanaUrlRef,
    grafanaDashboardConfigRef,
    refreshSettings,
    topologyRecoveryNotice,
    dismissTopologyRecoveryNotice,
    retryTopologyRefresh,
    updateNodePosition,
    updateNodePositions,
  };
}
