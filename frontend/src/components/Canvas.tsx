/**
 * Renders canvas UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import {
  Background,
  type Connection,
  ConnectionMode,
  type EdgeChange,
  type FitViewOptions,
  MiniMap,
  type NodeChange,
  type OnMove,
  type OnNodeDrag,
  ReactFlow,
  SelectionMode,
  useNodesInitialized,
  useReactFlow,
  useStore,
} from '@xyflow/react';
import {
  lazy,
  memo,
  Suspense,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
} from 'react';
import { removeDeviceFromCanvasMap } from '../api/client';
import { adaptAreaColor, useTheme } from '../contexts/ThemeContext';
import { useKeyboardShortcuts } from '../hooks/useKeyboardShortcuts';
import { useWinboxFlow } from '../hooks/useWinboxFlow';
import type { Area, Device, Link } from '../types/api';
import type { AlertDTO, PrometheusStatusPayload, SnapshotPayload } from '../types/metrics';
import { resolveGrafanaDashboardUrl } from '../utils/grafanaDashboard';
import { CanvasChromeControls } from './canvas/CanvasChromeControls';
import { CanvasContextMenus } from './canvas/CanvasContextMenus';
import { CanvasErrorState } from './canvas/CanvasErrorState';
import { CanvasLoadingState } from './canvas/CanvasLoadingState';
import { CanvasOverlays } from './canvas/CanvasOverlays';
import { CanvasPanels } from './canvas/CanvasPanels';
import {
  recordCanvasDiagnosticEvent,
  updateCanvasDiagnosticsState,
} from './canvas/canvasDiagnostics';
import { canvasSnapGrid } from './canvas/canvasGrid';
import { isGhostDeviceNode, topologyFitViewPadding } from './canvas/canvasHelpers';
import {
  clearSelectedGraphItems,
  patchEditMode,
  patchHighlightedNode,
  patchHighlightedNodeTransition,
} from './canvas/canvasPresentationPatches';
import {
  type CanvasRenderProjectionNodeCacheEntry,
  type DisplayEdgesCacheEntry,
  projectCanvasRenderGraph,
} from './canvas/canvasRenderProjection';
import { getCanvasDetailDeviceId } from './canvas/detailSubscription';
import type { ImportedNodePlacementRequest } from './canvas/importedNodePlacementRequest';
import type { ScreenRect } from './canvas/newNodePlacement';
import { buildRuntimeState, type RuntimeState } from './canvas/runtimeAdapters';
import type { TopologyImportLayoutPosition } from './canvas/topologyImportLayout';
import { resolveTopologyZoomBand, type TopologyZoomBand } from './canvas/topologyZoom';
import { useAreaFilteredTopology } from './canvas/useAreaFilteredTopology';
import { useCanvasChrome } from './canvas/useCanvasChrome';
import { useCanvasData } from './canvas/useCanvasData';
import { useCanvasDiagnosticsToggle } from './canvas/useCanvasDiagnosticsToggle';
import { type PendingCanvasFocus, useCanvasFitView } from './canvas/useCanvasFitView';
import { useCanvasFrameMetrics } from './canvas/useCanvasFrameMetrics';
import { useCanvasGraphState } from './canvas/useCanvasGraphState';
import { useCanvasInteractionState } from './canvas/useCanvasInteractionState';
import { useCanvasLinkRoutes } from './canvas/useCanvasLinkRoutes';
import { useCanvasMenus } from './canvas/useCanvasMenus';
import { useCanvasSelection } from './canvas/useCanvasSelection';
import { useCanvasSnapPreference } from './canvas/useCanvasSnapPreference';
import { useDeviceImportTopologyRun } from './canvas/useDeviceImportTopologyRun';
import { useImportedNodePlacementRequest } from './canvas/useImportedNodePlacementRequest';
import DeviceCard, { type DeviceNode, resolveDeviceNodeReadabilityScale } from './DeviceCard';
import { minimapColorForDevice } from './deviceVisualState';
import { FloatingConnectionLine } from './FloatingConnectionLine';
import LinkEdge, { type LinkEdgeType } from './LinkEdge';
import { LinkLabelLayer } from './LinkLabelLayer';
import { type LinkRouteCommit, resolveLinkBadgeScale } from './linkSemantics';
import type { MonitoringAccess, MonitoringDrilldownInput } from './monitoring/drilldown';
import { SidePanel } from './SidePanel';
import { Toolbar } from './Toolbar';
import ZoomControls from './ZoomControls';
import './canvas/reactflow.css';

const CanvasDiagnosticsPanel = lazy(() =>
  import('./canvas/CanvasDiagnosticsPanel').then((module) => ({
    default: module.CanvasDiagnosticsPanel,
  })),
);
const DeviceImportTopologyOverlay = lazy(() =>
  import('./canvas/DeviceImportTopologyOverlay').then((module) => ({
    default: module.DeviceImportTopologyOverlay,
  })),
);
const SearchOverlay = lazy(() => import('./SearchOverlay'));
const ShortcutHelp = lazy(() =>
  import('./ShortcutHelp').then((module) => ({
    default: module.ShortcutHelp,
  })),
);

const nodeTypes = { device: DeviceCard };
const edgeTypes = { link: LinkEdge };
const emptyAlerts: AlertDTO[] = [];
const emptyDeviceNames = new Map<string, string>();
const emptyProjectionRuntimeState: RuntimeState = {
  prometheusDown: false,
  firingAlerts: [],
  devicesById: new Map(),
  linksById: new Map(),
  interfaceMetricsByDeviceId: new Map(),
};
const connectionLineStyle = { stroke: 'var(--color-edge-default)', strokeWidth: 10 };
const proOptions = { hideAttribution: true };
const minimapStyle = {
  backgroundColor: 'var(--nt-surface-container)',
  border: '1px solid var(--nt-outline)',
  borderRadius: 16,
  boxShadow: 'var(--nt-shadow-floating)',
};
const minimapMaskColor = 'var(--nt-minimap-mask, rgba(45, 45, 61, 0.55))';
const deviceNodeReadabilityScaleProperty = '--theia-device-node-readability-scale';
const linkBadgeReadabilityScaleProperty = '--theia-link-badge-readability-scale';
const topologyZoomBandAttribute = 'data-topology-zoom-band';
const topologyCleanViewFitPadding = 0.02;

/** Resolves minimap color from runtime status while preserving ghost-device visual treatment. */
function topologyMinimapNodeColor(node: DeviceNode): string {
  const data = node.data;
  const device =
    data.device.status === data.runtime.status
      ? data.device
      : { ...data.device, status: data.runtime.status };
  return minimapColorForDevice({
    device,
    metrics: data.runtime.metrics,
    isGhost: isGhostDeviceNode(node),
  });
}

/** React Flow minimap styled as part of canvas chrome and memoized to avoid graph-render churn. */
const TopologyMiniMap = memo(function TopologyMiniMap() {
  return (
    <MiniMap<DeviceNode>
      pannable
      zoomable
      className="!m-0 !right-4 !bottom-[calc(1rem+env(safe-area-inset-bottom))] sm:!bottom-4"
      nodeColor={topologyMinimapNodeColor}
      style={minimapStyle}
      maskColor={minimapMaskColor}
    />
  );
});

/** Updates persisted-route gesture availability only when edit ownership changes. */
function setLinkRouteAvailability(
  edges: LinkEdgeType[],
  editMode: boolean,
  onRouteCommit: LinkRouteCommit | undefined,
): LinkEdgeType[] {
  let nextEdges: LinkEdgeType[] | null = null;

  edges.forEach((edge, edgeIndex) => {
    const routeEditable =
      editMode && onRouteCommit !== undefined && edge.data?.routeEditToken !== undefined;
    const edgeRouteCommit = routeEditable ? onRouteCommit : undefined;
    if (
      edge.data?.routeEditable === routeEditable &&
      edge.data?.onRouteCommit === edgeRouteCommit
    ) {
      return;
    }

    nextEdges ??= edges.slice();
    nextEdges[edgeIndex] = {
      ...edge,
      data: {
        ...(edge.data ?? {}),
        routeEditable,
        onRouteCommit: edgeRouteCommit,
      },
    };
  });

  return nextEdges ?? edges;
}

/**
 * Describes the canonical topology inputs and host callbacks owned by App.
 * Canvas projects these inputs into React Flow nodes/edges while reporting selected detail state upward.
 */
interface CanvasProps {
  snapshot: SnapshotPayload | null;
  alerts?: AlertDTO[];
  reconnecting: boolean;
  prometheusStatus: PrometheusStatusPayload | null;
  selectedAreaId: string | null;
  mapId: string | null;
  mapName: string;
  visible?: boolean;
  fitViewRevision?: number;
  topologyRefreshRevision?: number;
  searchRequestRevision?: number;
  alertsRequestRevision?: number;
  topologyImportEnabled?: boolean;
  importedNodePlacementRequest?: ImportedNodePlacementRequest | null;
  onImportedNodePlacementConsumed?: (requestId: string) => void;
  onDevicesChange?: (devices: Device[]) => void;
  onLinksChange?: (links: Link[]) => void;
  onAreaSelect?: (areaId: string | null) => void;
  onTopologyAreasChange?: (areas: Area[]) => void;
  onTopologyLoadingChange?: (loading: boolean) => void;
  onDetailDeviceChange?: (deviceId: string | null) => void;
  onInteractionActiveChange?: (active: boolean) => void;
  onActiveAlertCountChange?: (count: number) => void;
  chromeHidden?: boolean;
  onChromeHiddenChange?: (hidden: boolean) => void;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
  monitoringAccess?: MonitoringAccess;
}

type FitViewPadding = NonNullable<FitViewOptions['padding']>;

/**
 * Renders the topology canvas and owns the projection from canonical graph data to interactive display graph.
 * It coordinates runtime deltas, area/map filtering, ghost devices, fit-view lifecycle, and canvas diagnostics.
 */
function CanvasInner({
  snapshot,
  alerts = emptyAlerts,
  reconnecting,
  prometheusStatus,
  selectedAreaId,
  mapId,
  mapName,
  visible = true,
  fitViewRevision,
  topologyRefreshRevision,
  searchRequestRevision = 0,
  alertsRequestRevision = 0,
  topologyImportEnabled = false,
  importedNodePlacementRequest,
  onImportedNodePlacementConsumed,
  onDevicesChange,
  onLinksChange,
  onAreaSelect,
  onTopologyAreasChange,
  onTopologyLoadingChange,
  onDetailDeviceChange,
  onInteractionActiveChange,
  onActiveAlertCountChange,
  chromeHidden,
  onChromeHiddenChange,
  onOpenMonitoring,
  monitoringAccess,
}: CanvasProps) {
  const requestedTopologyRunID =
    importedNodePlacementRequest?.mapId === mapId
      ? importedNodePlacementRequest.topologyRunId
      : undefined;
  const topologyRunLookupScopeKey =
    topologyImportEnabled && mapId ? `${mapId}:${requestedTopologyRunID ?? 'active'}` : null;
  const { snapToGrid, toggleSnapToGrid } = useCanvasSnapPreference();
  const topologyManualEditRef = useRef<() => Promise<void>>(async () => undefined);
  const topologyHasPendingManualEditRef = useRef<() => boolean>(() => false);
  const {
    nodes,
    edges,
    setNodes,
    setEdges,
    onNodesChange,
    onEdgesChange,
    nodeIndexByIdRef,
    edgeIndexByIdRef,
  } = useCanvasGraphState({ snapToGrid, snapGrid: canvasSnapGrid });
  const nodesRef = useRef(nodes);
  useLayoutEffect(() => {
    nodesRef.current = nodes;
  }, [nodes]);
  const {
    commitOwnedLinkRoute,
    getLinkRouteEditToken,
    routeOwnerToken,
    resetLinkRoute,
    reconcileLinkRouteEdges,
    linkRouteError,
    dismissLinkRouteError,
  } = useCanvasLinkRoutes({ mapId, setEdges, edgeIndexByIdRef });
  const onLinkRouteCommit = useMemo<LinkRouteCommit | undefined>(() => {
    if (routeOwnerToken === null) {
      return undefined;
    }
    return (edgeId, route, editToken) => {
      if (editToken.owner !== routeOwnerToken) {
        return;
      }
      if (!topologyHasPendingManualEditRef.current()) {
        commitOwnedLinkRoute(edgeId, route, editToken);
        return;
      }
      return topologyManualEditRef
        .current()
        .then(() => {
          commitOwnedLinkRoute(edgeId, route, editToken);
          return true;
        })
        .catch(() => false);
    };
  }, [commitOwnedLinkRoute, routeOwnerToken]);
  const { diagnosticsVisible, closeDiagnostics } = useCanvasDiagnosticsToggle();
  const {
    canvasInteractionActive,
    beginMoveInteraction,
    endMoveInteraction,
    beginDragInteraction,
    endDragInteraction,
    beginConnectInteraction,
    endConnectInteraction,
    resetCanvasInteraction,
  } = useCanvasInteractionState({ onInteractionActiveChange });
  const canvasRootRef = useRef<HTMLDivElement | null>(null);
  const deviceNodeReadabilityScaleRef = useRef('1');
  const linkBadgeReadabilityScaleRef = useRef('1');
  const topologyZoomBandRef = useRef<TopologyZoomBand>('detail');
  const highlightTimerRef = useRef<number | null>(null);
  const focusRafRef = useRef<number | null>(null);
  const pendingFocusRef = useRef<PendingCanvasFocus | null>(null);
  const highlightedDeviceIdRef = useRef<string | null>(null);
  const areaColorNodeCacheRef = useRef(new Map<string, CanvasRenderProjectionNodeCacheEntry>());
  const ghostNodeCacheRef = useRef(new Map<string, DeviceNode>());
  const displayEdgesCacheRef = useRef<DisplayEdgesCacheEntry | null>(null);
  const ghostNodeMeasurementCacheRef = useRef(
    new Map<string, NonNullable<DeviceNode['measured']>>(),
  );
  const lastProjectionDiagnosticsSignatureRef = useRef<string>('');
  const fitViewPaddingRef = useRef<FitViewPadding>(topologyFitViewPadding);
  const reactFlow = useReactFlow<DeviceNode, LinkEdgeType>();
  const showDiagnostics = diagnosticsVisible;
  useCanvasFrameMetrics(showDiagnostics);
  const { resolvedTheme } = useTheme();
  const {
    bridgeChecked,
    bridgeRunning,
    deviceWinboxState,
    deviceWinboxErrors,
    winboxError,
    openDeviceMenu: refreshWinboxFlow,
    launchWinbox,
    clearWinboxError,
    setDeviceWinboxAvailability,
  } = useWinboxFlow();
  const {
    deviceMenu,
    setDeviceMenu,
    edgeMenu,
    setEdgeMenu,
    panelContent,
    setPanelContent,
    showShortcuts,
    setShowShortcuts,
    showSearch,
    setShowSearch,
    editMode,
    setEditMode,
    shortcuts,
    getPanelTitle,
  } = useCanvasMenus({ reactFlow, fitViewPaddingRef });
  const editModeRef = useRef(editMode);
  useLayoutEffect(() => {
    editModeRef.current = editMode;
  }, [editMode]);
  const previousEditModeRef = useRef(editMode);
  const previousTopologyRunLookupScopeRef = useRef(topologyRunLookupScopeKey);
  const pendingEditModeEntryScopeRef = useRef<string | null>(null);
  const {
    selectedNodeCount,
    selectedRealNodeIds,
    setSelectedNodeCount,
    handleSelectionChange,
    openBulkEditPanel,
  } = useCanvasSelection({
    nodes,
    editMode,
    reactFlow,
    setPanelContent,
  });
  const fitTopologyView = useCallback(
    (padding: FitViewPadding) => {
      void reactFlow.fitView({
        padding,
        duration: 280,
      });
    },
    [reactFlow],
  );
  const closeCanvasOverlays = useCallback(() => {
    setPanelContent(null);
    setDeviceMenu(null);
    setEdgeMenu(null);
    setShowSearch(false);
    setShowShortcuts(false);
  }, [setDeviceMenu, setEdgeMenu, setPanelContent, setShowSearch, setShowShortcuts]);
  const { effectiveChromeHidden, currentTopologyFitViewPadding, handleToggleChrome } =
    useCanvasChrome({
      chromeHidden,
      onChromeHiddenChange,
      mapId,
      normalPadding: topologyFitViewPadding,
      hiddenPadding: topologyCleanViewFitPadding,
      fitTopologyView,
      closeCanvasOverlays,
    });
  useLayoutEffect(() => {
    fitViewPaddingRef.current = currentTopologyFitViewPadding;
  }, [currentTopologyFitViewPadding]);
  const fitViewOptions = useMemo<FitViewOptions>(
    () => ({ padding: currentTopologyFitViewPadding }),
    [currentTopologyFitViewPadding],
  );
  const selectedMapKey = mapId ?? '__default__';
  const previousMapKeyRef = useRef<string | null>(null);
  const previousTopologyRefreshRevisionRef = useRef(topologyRefreshRevision);

  useEffect(() => {
    onDetailDeviceChange?.(getCanvasDetailDeviceId(panelContent));
  }, [panelContent, onDetailDeviceChange]);

  useEffect(() => () => onDetailDeviceChange?.(null), [onDetailDeviceChange]);

  useEffect(() => {
    if (!effectiveChromeHidden) return;
    closeCanvasOverlays();
  }, [closeCanvasOverlays, effectiveChromeHidden]);

  useEffect(() => {
    if (previousMapKeyRef.current === null) {
      previousMapKeyRef.current = selectedMapKey;
      return;
    }
    if (previousMapKeyRef.current === selectedMapKey) {
      return;
    }

    previousMapKeyRef.current = selectedMapKey;
    pendingFocusRef.current = null;
    resetCanvasInteraction();
    setPanelContent(null);
    setDeviceMenu(null);
    setEdgeMenu(null);
    setShowSearch(false);
    setSelectedNodeCount(0);
    ghostNodeMeasurementCacheRef.current.clear();
    ghostNodeCacheRef.current.clear();
    areaColorNodeCacheRef.current.clear();
    displayEdgesCacheRef.current = null;
    setNodes(
      (currentNodes) =>
        clearSelectedGraphItems(currentNodes, [], {
          nodeIndexById: nodeIndexByIdRef.current,
        }).nodes,
    );
    setEdges(
      (currentEdges) =>
        clearSelectedGraphItems([], currentEdges, {
          edgeIndexById: edgeIndexByIdRef.current,
        }).edges,
    );
  }, [
    edgeIndexByIdRef,
    nodeIndexByIdRef,
    resetCanvasInteraction,
    selectedMapKey,
    setDeviceMenu,
    setEdgeMenu,
    setEdges,
    setNodes,
    setPanelContent,
    setSelectedNodeCount,
    setShowSearch,
  ]);

  const setDeviceNodeReadabilityScale = useCallback((zoom: number) => {
    const nextScale = String(resolveDeviceNodeReadabilityScale(zoom));
    if (deviceNodeReadabilityScaleRef.current === nextScale) {
      return;
    }

    deviceNodeReadabilityScaleRef.current = nextScale;
    canvasRootRef.current?.style.setProperty(deviceNodeReadabilityScaleProperty, nextScale);
  }, []);

  const setLinkBadgeReadabilityScale = useCallback((zoom: number) => {
    const nextScale = String(resolveLinkBadgeScale(zoom));
    if (linkBadgeReadabilityScaleRef.current === nextScale) {
      return;
    }

    linkBadgeReadabilityScaleRef.current = nextScale;
    canvasRootRef.current?.style.setProperty(linkBadgeReadabilityScaleProperty, nextScale);
  }, []);

  const setTopologyZoomBand = useCallback((zoom: number) => {
    const nextBand = resolveTopologyZoomBand(zoom);
    if (topologyZoomBandRef.current === nextBand) {
      return;
    }

    topologyZoomBandRef.current = nextBand;
    canvasRootRef.current?.setAttribute(topologyZoomBandAttribute, nextBand);
  }, []);

  const handleCanvasMove = useCallback<OnMove>(
    (_event, viewport) => {
      setDeviceNodeReadabilityScale(viewport.zoom);
      setLinkBadgeReadabilityScale(viewport.zoom);
      setTopologyZoomBand(viewport.zoom);
    },
    [setDeviceNodeReadabilityScale, setLinkBadgeReadabilityScale, setTopologyZoomBand],
  );

  const topologySafeShortcuts = useMemo(
    () => ({
      ...shortcuts,
      addDevice: {
        ...shortcuts.addDevice,
        handler: () => {
          void topologyManualEditRef
            .current()
            .then(() => setPanelContent({ type: 'addDevice' }))
            .catch(() => undefined);
        },
      },
      createLink: {
        ...shortcuts.createLink,
        handler: () => {
          void topologyManualEditRef
            .current()
            .then(() => setPanelContent({ type: 'create-link' }))
            .catch(() => undefined);
        },
      },
    }),
    [setPanelContent, shortcuts],
  );
  useKeyboardShortcuts(topologySafeShortcuts);

  const openEdgeMenu = useCallback(
    (event: MouseEvent | React.MouseEvent<SVGPathElement>, edgeID: string) => {
      // Bridge health is only checked for device menus because WinBox launch
      // is not available from edge menus.
      setEdgeMenu({ edgeID, x: event.clientX, y: event.clientY });
    },
    [setEdgeMenu],
  );
  const openSelfLinkDetails = useCallback(
    (link: Link) => {
      setPanelContent({ type: 'link-details', data: { link } });
    },
    [setPanelContent],
  );
  const openDeviceMenu = useCallback(
    (event: React.MouseEvent, deviceId: string) => {
      refreshWinboxFlow(deviceId);
      setDeviceMenu({ deviceId, x: event.clientX, y: event.clientY });
    },
    [refreshWinboxFlow, setDeviceMenu],
  );
  const getCanvasClientRect = useCallback((): ScreenRect | null => {
    const rect = canvasRootRef.current?.getBoundingClientRect();
    if (!rect) return null;
    return {
      x: rect.left,
      y: rect.top,
      width: rect.width,
      height: rect.height,
    };
  }, []);

  const {
    devices,
    setDevices,
    topologyLinks,
    topologyAreas = [],
    runtimeState: canvasRuntimeState,
    loading,
    error,
    renderedMapKey,
    loadTopology,
    requestNewNodePlacement,
    requestImportedNodePlacement,
    withPositionSaveFence,
    runtimeSummary,
    grafanaUrlRef,
    grafanaDashboardConfigRef,
    refreshSettings,
    topologyRecoveryNotice,
    dismissTopologyRecoveryNotice,
    retryTopologyRefresh,
    updateNodePosition,
    updateNodePositions,
  } = useCanvasData({
    mapId,
    mapName,
    snapshot,
    alerts,
    prometheusStatus,
    editMode,
    onLinkRouteCommit,
    getLinkRouteEditToken,
    reconcileLinkRouteEdges,
    openDeviceMenu,
    openEdgeMenu,
    openSelfLinkDetails,
    reactFlow,
    getCanvasClientRect,
    nodes,
    setNodes,
    setEdges,
    snapGrid: snapToGrid ? canvasSnapGrid : null,
    nodeIndexByIdRef,
    edgeIndexByIdRef,
    onDevicesChange,
    onLinksChange,
    onTopologyAreasChange,
  });
  const devicesRef = useRef(devices);
  useLayoutEffect(() => {
    devicesRef.current = devices;
  }, [devices]);

  // Re-apply readability scales & zoom band whenever the root container remounts after loading/error,
  // and clear any in-flight interaction channels when React Flow unmounts for loading/error states.
  useLayoutEffect(() => {
    if (loading || error) {
      resetCanvasInteraction();
      return;
    }
    canvasRootRef.current?.style.setProperty(
      deviceNodeReadabilityScaleProperty,
      deviceNodeReadabilityScaleRef.current,
    );
    canvasRootRef.current?.style.setProperty(
      linkBadgeReadabilityScaleProperty,
      linkBadgeReadabilityScaleRef.current,
    );
    canvasRootRef.current?.setAttribute(topologyZoomBandAttribute, topologyZoomBandRef.current);
  }, [error, loading, resetCanvasInteraction]);

  const getTopologyNodePositions = useCallback(
    () =>
      new Map<string, TopologyImportLayoutPosition>(
        nodesRef.current.map((node) => [
          node.id,
          { x: node.position.x, y: node.position.y, pinned: node.data.pinned },
        ]),
      ),
    [],
  );
  const topologyRun = useDeviceImportTopologyRun({
    mapId: topologyImportEnabled ? mapId : null,
    request: importedNodePlacementRequest,
    renderedMapKey,
    getNodePositions: getTopologyNodePositions,
    reloadTopology: loadTopology,
    withPositionSaveFence,
    onConsumed: onImportedNodePlacementConsumed,
  });
  useLayoutEffect(() => {
    topologyManualEditRef.current = topologyRun.markManualEdit;
    topologyHasPendingManualEditRef.current = topologyRun.hasPendingManualEdit;
  }, [topologyRun.hasPendingManualEdit, topologyRun.markManualEdit]);
  useEffect(() => {
    const lookupScopeChanged =
      previousTopologyRunLookupScopeRef.current !== topologyRunLookupScopeKey;
    previousTopologyRunLookupScopeRef.current = topologyRunLookupScopeKey;
    if (lookupScopeChanged) pendingEditModeEntryScopeRef.current = null;
    const enteredEditMode = editMode && !previousEditModeRef.current;
    previousEditModeRef.current = editMode;
    if (!editMode) {
      pendingEditModeEntryScopeRef.current = null;
      return;
    }
    if (enteredEditMode) pendingEditModeEntryScopeRef.current = topologyRunLookupScopeKey;
    // Lifecycle updates are not edits unless an operator transition is waiting for run lookup.
    const pendingScopeKey = pendingEditModeEntryScopeRef.current;
    if (pendingScopeKey === null || pendingScopeKey !== topologyRunLookupScopeKey) return;
    void topologyRun
      .markManualEdit()
      .then(() => {
        if (pendingEditModeEntryScopeRef.current === pendingScopeKey) {
          pendingEditModeEntryScopeRef.current = null;
        }
      })
      .catch(() => undefined);
  }, [editMode, topologyRun.markManualEdit, topologyRunLookupScopeKey]);
  const legacyImportedNodePlacementRequest = importedNodePlacementRequest?.topologyRunId
    ? null
    : importedNodePlacementRequest;
  const importedPlacementTopologyRevision = useMemo(() => {
    if (!legacyImportedNodePlacementRequest) return '';
    return JSON.stringify({
      deviceIds: devices
        .map((device) => device.id)
        .sort((left, right) => left.localeCompare(right)),
      nodePositions: nodes
        .map((node) => ({ id: node.id, x: node.position.x, y: node.position.y }))
        .sort((left, right) => left.id.localeCompare(right.id)),
    });
  }, [devices, legacyImportedNodePlacementRequest, nodes]);
  const importedNodeCount =
    legacyImportedNodePlacementRequest?.mapId === mapId
      ? legacyImportedNodePlacementRequest.deviceIds.length
      : undefined;

  useImportedNodePlacementRequest({
    request: legacyImportedNodePlacementRequest,
    activeMapId: mapId,
    renderedMapKey,
    topologyRevision: importedPlacementTopologyRevision,
    placeImportedNodes: requestImportedNodePlacement,
    onConsumed: onImportedNodePlacementConsumed,
  });

  useEffect(() => {
    setEdges((currentEdges) =>
      setLinkRouteAvailability(
        currentEdges,
        editMode && !topologyRun.mutationBlocked,
        onLinkRouteCommit,
      ),
    );
  }, [editMode, onLinkRouteCommit, setEdges, topologyRun.mutationBlocked]);

  useEffect(() => {
    onTopologyLoadingChange?.(loading);
  }, [loading, onTopologyLoadingChange]);

  useEffect(() => () => onTopologyLoadingChange?.(false), [onTopologyLoadingChange]);

  useEffect(() => {
    if (topologyRefreshRevision === undefined) {
      return;
    }
    if (previousTopologyRefreshRevisionRef.current === topologyRefreshRevision) {
      return;
    }

    previousTopologyRefreshRevisionRef.current = topologyRefreshRevision;
    void loadTopology(true);
  }, [loadTopology, topologyRefreshRevision]);

  const handleRemoveDeviceFromMap = useCallback(
    async (deviceId: string) => {
      if (!mapId) {
        return;
      }
      await topologyRun.markManualEdit();
      await removeDeviceFromCanvasMap(mapId, deviceId);
      setPanelContent(null);
      await loadTopology(true);
    },
    [loadTopology, mapId, setPanelContent, topologyRun.markManualEdit],
  );

  const effectiveAreaId = selectedAreaId;
  const selectedTopologyMapKey = mapId === null ? 'default:' : `map:${mapId}`;
  const nodesInitialized = useNodesInitialized();
  const flowViewportReady = useStore((state) => state.width > 0 && state.height > 0);

  // Area filtering: derive filtered devices/links and ghost devices
  const { filteredDevices, filteredLinks, ghostDevices } = useAreaFilteredTopology(
    devices,
    topologyLinks,
    effectiveAreaId,
  );
  const runtimeState = useMemo(
    () =>
      canvasRuntimeState ??
      buildRuntimeState({
        devices,
        links: topologyLinks,
        snapshot,
        alerts,
        prometheusStatus,
      }),
    [canvasRuntimeState, devices, topologyLinks, snapshot, alerts, prometheusStatus],
  );

  // Build a lookup for area colors (adapted for current theme)
  const areaColorMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const area of topologyAreas) {
      map.set(area.id, adaptAreaColor(area.color, resolvedTheme));
    }
    return map;
  }, [topologyAreas, resolvedTheme]);

  const ghostDeviceIds = useMemo(
    () => new Set(ghostDevices.map((device) => device.id)),
    [ghostDevices],
  );
  const handleGhostClick = useCallback(
    (deviceId: string) => {
      const clickedDevice = devicesRef.current.find((device) => device.id === deviceId);
      if (clickedDevice?.area_ids?.[0] && onAreaSelect) {
        onAreaSelect(clickedDevice.area_ids[0]);
      }
    },
    [onAreaSelect],
  );
  const projectionRuntimeState =
    ghostDevices.length > 0 ? runtimeState : emptyProjectionRuntimeState;
  const renderProjection = useMemo(
    () =>
      projectCanvasRenderGraph({
        nodes,
        edges,
        devices,
        filteredDevices,
        filteredLinks,
        ghostDevices,
        runtimeState: projectionRuntimeState,
        areaColorMap,
        effectiveAreaId,
        selectedRealNodeIds,
        ghostMeasurements: ghostNodeMeasurementCacheRef.current,
        areaColorNodeCache: areaColorNodeCacheRef.current,
        ghostNodeCache: ghostNodeCacheRef.current,
        displayEdgesCache: displayEdgesCacheRef.current,
        onGhostClick: handleGhostClick,
      }),
    [
      nodes,
      edges,
      devices,
      filteredDevices,
      filteredLinks,
      ghostDevices,
      projectionRuntimeState,
      areaColorMap,
      effectiveAreaId,
      selectedRealNodeIds,
      handleGhostClick,
    ],
  );
  const { displayNodes, displayEdges } = renderProjection;
  useLayoutEffect(() => {
    areaColorNodeCacheRef.current = renderProjection.areaColorNodeCache;
    ghostNodeCacheRef.current = renderProjection.ghostNodeCache;
    displayEdgesCacheRef.current = renderProjection.displayEdgesCache;
  }, [renderProjection]);
  const handleNodesChange = useCallback(
    (changes: NodeChange<DeviceNode>[]) => {
      if (!effectiveAreaId || ghostDeviceIds.size === 0) {
        onNodesChange(changes);
        return;
      }

      const canonicalChanges: NodeChange<DeviceNode>[] = [];
      for (const change of changes) {
        if (change.type === 'add') {
          canonicalChanges.push(change);
          continue;
        }

        if (!ghostDeviceIds.has(change.id)) {
          canonicalChanges.push(change);
          continue;
        }

        if (change.type === 'dimensions' && change.dimensions) {
          ghostNodeMeasurementCacheRef.current.set(change.id, {
            width: change.dimensions.width,
            height: change.dimensions.height,
          });
        }
      }

      if (canonicalChanges.length > 0) {
        onNodesChange(canonicalChanges);
      }
    },
    [effectiveAreaId, ghostDeviceIds, onNodesChange],
  );

  const showTopologyImportOverlay =
    (topologyRun.snapshot !== null && topologyRun.phase !== null) || topologyRun.error !== null;
  const topologyDeviceNames = useMemo(() => {
    if (!showTopologyImportOverlay) {
      return emptyDeviceNames;
    }
    return new Map(
      devices.map((device) => [
        device.id,
        device.tags?.display_name || device.sys_name || device.hostname || device.ip,
      ]),
    );
  }, [devices, showTopologyImportOverlay]);

  useEffect(() => {
    let selectedEdgeCount = 0;
    for (let i = 0; i < displayEdges.length; i += 1) {
      if (displayEdges[i]?.selected) {
        selectedEdgeCount += 1;
      }
    }

    const projectionSignature = [
      effectiveAreaId ?? 'global',
      nodes.length,
      edges.length,
      displayNodes.length,
      displayEdges.length,
      ghostDevices.length,
      selectedNodeCount,
      selectedEdgeCount,
    ].join(':');
    if (lastProjectionDiagnosticsSignatureRef.current === projectionSignature) {
      return;
    }
    lastProjectionDiagnosticsSignatureRef.current = projectionSignature;
    updateCanvasDiagnosticsState({
      graph: {
        canonicalNodeCount: nodes.length,
        canonicalEdgeCount: edges.length,
        displayedNodeCount: displayNodes.length,
        displayedEdgeCount: displayEdges.length,
        ghostNodeCount: ghostDevices.length,
        selectedAreaId: effectiveAreaId,
        selectedNodeCount,
        selectedEdgeCount,
      },
    });
    recordCanvasDiagnosticEvent({
      level: 'info',
      source: 'projection',
      event: 'projection.area.changed',
      message: 'Canvas area projection changed',
      metadata: {
        selectedAreaId: effectiveAreaId,
        canonicalNodeCount: nodes.length,
        canonicalEdgeCount: edges.length,
        displayedNodeCount: displayNodes.length,
        displayedEdgeCount: displayEdges.length,
        ghostNodeCount: ghostDevices.length,
      },
    });
  }, [
    effectiveAreaId,
    nodes.length,
    edges.length,
    displayNodes.length,
    displayEdges,
    ghostDevices.length,
    selectedNodeCount,
  ]);

  useEffect(() => {
    setNodes((prev) => patchEditMode(prev, editMode));
    if (!editMode) setSelectedNodeCount(0);
  }, [editMode, setNodes, setSelectedNodeCount]);
  useEffect(
    () => () => {
      if (highlightTimerRef.current !== null) window.clearTimeout(highlightTimerRef.current);
      if (focusRafRef.current !== null) {
        window.cancelAnimationFrame(focusRafRef.current);
        focusRafRef.current = null;
      }
    },
    [],
  );

  const applyDeviceHighlight = useCallback(
    (deviceID: string) => {
      const previousDeviceId = highlightedDeviceIdRef.current;
      highlightedDeviceIdRef.current = deviceID;
      setNodes((currentNodes) =>
        patchHighlightedNodeTransition(
          currentNodes,
          nodeIndexByIdRef.current,
          previousDeviceId,
          deviceID,
        ),
      );
    },
    [nodeIndexByIdRef, setNodes],
  );

  const scheduleHighlightClear = useCallback(
    (deviceID: string) => {
      if (highlightTimerRef.current !== null) window.clearTimeout(highlightTimerRef.current);
      highlightTimerRef.current = window.setTimeout(() => {
        setNodes((currentNodes) =>
          patchHighlightedNode(currentNodes, nodeIndexByIdRef.current, deviceID, false),
        );
        if (highlightedDeviceIdRef.current === deviceID) {
          highlightedDeviceIdRef.current = null;
        }
      }, 2000);
    },
    [nodeIndexByIdRef, setNodes],
  );

  const centerAndHighlightDevice = useCallback(
    (deviceID: string) => {
      const target = reactFlow.getNodes().find((node) => node.id === deviceID);
      if (!target) {
        return;
      }
      reactFlow.setCenter(
        target.position.x + (target.measured?.width ?? 220) / 2,
        target.position.y + (target.measured?.height ?? 88) / 2,
        {
          zoom: 1.2,
          duration: 500,
        },
      );
      applyDeviceHighlight(deviceID);
      scheduleHighlightClear(deviceID);
    },
    [applyDeviceHighlight, reactFlow, scheduleHighlightClear],
  );

  useCanvasFitView({
    visible,
    flowViewportReady,
    nodesInitialized,
    displayNodeCount: displayNodes.length,
    renderedMapKey,
    selectedTopologyMapKey,
    effectiveAreaId,
    fitViewRevision,
    fitViewPadding: currentTopologyFitViewPadding,
    initialHiddenChromePadding: topologyCleanViewFitPadding,
    effectiveChromeHidden,
    mapId,
    reactFlow,
    pendingFocusRef,
    onPendingFocusReady: centerAndHighlightDevice,
  });

  const handleEdgesChange = useCallback(
    (changes: EdgeChange<LinkEdgeType>[]) => {
      onEdgesChange(changes);
    },
    [onEdgesChange],
  );
  const handleConnect = useCallback(
    (connection: Connection) => {
      if (
        !editMode ||
        !connection.source ||
        !connection.target ||
        connection.source === connection.target
      )
        return;
      void topologyRun
        .markManualEdit()
        .then(() => {
          setPanelContent({
            type: 'create-link',
            data: {
              initialSourceDeviceId: connection.source!,
              initialTargetDeviceId: connection.target!,
            },
          });
        })
        .catch(() => undefined);
    },
    [editMode, setPanelContent, topologyRun.markManualEdit],
  );

  const focusOnDevice = useCallback(
    (deviceID: string) => {
      if (focusRafRef.current !== null) {
        window.cancelAnimationFrame(focusRafRef.current);
        focusRafRef.current = null;
      }
      pendingFocusRef.current = null;

      // If the target device is not in the current area view, switch to its area first
      // and hand off centering to useCanvasFitView so area-switch fitView does not override focus.
      const device = devicesRef.current.find((d) => d.id === deviceID);
      if (device && effectiveAreaId && !device.area_ids?.includes(effectiveAreaId)) {
        const targetAreaId = device.area_ids?.[0] ?? null;
        if (onAreaSelect) {
          pendingFocusRef.current = { deviceId: deviceID, targetAreaId };
          onAreaSelect(targetAreaId);
          return;
        }
        focusRafRef.current = window.requestAnimationFrame(() => {
          focusRafRef.current = window.requestAnimationFrame(() => {
            focusRafRef.current = null;
            centerAndHighlightDevice(deviceID);
          });
        });
        return;
      }

      centerAndHighlightDevice(deviceID);
    },
    [centerAndHighlightDevice, effectiveAreaId, onAreaSelect],
  );

  // Resolve Grafana URL for a device (per-device override or global)
  const grafanaUrl = useCallback(
    (device?: Device): string => {
      if (device) {
        return resolveGrafanaDashboardUrl(
          grafanaDashboardConfigRef.current,
          device,
          { mapId, mapName },
          grafanaUrlRef.current,
        );
      }
      return grafanaUrlRef.current;
    },
    [grafanaDashboardConfigRef, grafanaUrlRef, mapId, mapName],
  );

  const handleToggleSearch = useCallback(() => {
    setShowSearch((current) => !current);
  }, [setShowSearch]);

  const handleHiddenChromeFitView = useCallback(() => {
    fitTopologyView(topologyCleanViewFitPadding);
    recordCanvasDiagnosticEvent({
      level: 'debug',
      source: 'reactflow',
      event: 'reactflow.fit_view',
      message: 'React Flow fitView requested from hidden chrome controls',
    });
  }, [fitTopologyView]);

  const handleToolbarAddDevice = useCallback(() => {
    void topologyManualEditRef
      .current()
      .then(() => setPanelContent({ type: 'addDevice' }))
      .catch(() => undefined);
  }, [setPanelContent]);

  const handleToolbarCreateLink = useCallback(() => {
    void topologyManualEditRef
      .current()
      .then(() => setPanelContent({ type: 'create-link' }))
      .catch(() => undefined);
  }, [setPanelContent]);

  const handleToolbarAlerts = useCallback(() => {
    setPanelContent({ type: 'alerts' });
  }, [setPanelContent]);

  useEffect(() => {
    if (searchRequestRevision > 0) {
      setShowSearch(true);
    }
  }, [searchRequestRevision, setShowSearch]);

  useEffect(() => {
    if (alertsRequestRevision > 0) {
      setPanelContent({ type: 'alerts' });
    }
  }, [alertsRequestRevision, setPanelContent]);

  useEffect(() => {
    onActiveAlertCountChange?.(runtimeSummary.alertCount);
  }, [onActiveAlertCountChange, runtimeSummary.alertCount]);

  const handleToggleEditMode = useCallback(() => {
    setEditMode((current) => !current);
  }, [setEditMode]);

  const handleResetLinkRoute = useCallback(
    (edgeID: string) => {
      void topologyManualEditRef
        .current()
        .then(() => resetLinkRoute(edgeID))
        .catch(() => undefined);
    },
    [resetLinkRoute],
  );

  const handleClosePanel = useCallback(() => {
    setPanelContent(null);
  }, [setPanelContent]);

  const handleWinBoxAvailabilityChange = useCallback(
    (deviceId: string, hasWinboxProfile: boolean) => {
      setDeviceWinboxAvailability(deviceId, hasWinboxProfile);
    },
    [setDeviceWinboxAvailability],
  );

  const handleCloseShortcuts = useCallback(() => {
    setShowShortcuts(false);
  }, [setShowShortcuts]);

  const handleImportContinue = useCallback(() => {
    void topologyRun.continuePartial();
  }, [topologyRun.continuePartial]);

  const handleImportRetry = useCallback(
    (deviceIDs: string[]) => {
      void topologyRun.retry(deviceIDs);
    },
    [topologyRun.retry],
  );

  const handleImportConfigureDevice = useCallback(
    (deviceID: string) => {
      setPanelContent({ type: 'deviceConfig', data: { deviceId: deviceID } });
    },
    [setPanelContent],
  );

  const handleImportCreateManualLink = useCallback(() => {
    void topologyManualEditRef
      .current()
      .then(() => {
        setEditMode(true);
        setPanelContent({ type: 'create-link' });
      })
      .catch(() => undefined);
  }, [setEditMode, setPanelContent]);

  const handleImportRefresh = useCallback(() => {
    void topologyRun.refresh();
  }, [topologyRun.refresh]);

  const handleZoomIn = useCallback(() => {
    void reactFlow.zoomIn({ duration: 200 });
  }, [reactFlow]);

  const handleZoomOut = useCallback(() => {
    void reactFlow.zoomOut({ duration: 200 });
  }, [reactFlow]);

  const handleZoomControlsFitView = useCallback(() => {
    fitTopologyView(fitViewPaddingRef.current);
    recordCanvasDiagnosticEvent({
      level: 'debug',
      source: 'reactflow',
      event: 'reactflow.fit_view',
      message: 'React Flow fitView requested from zoom controls',
    });
  }, [fitTopologyView]);

  const handleDiagnosticsForceRefresh = useCallback(() => {
    window.__THEIA_CANVAS_FORCE_REFRESH__?.();
  }, []);

  const handleDiagnosticsFitView = useCallback(() => {
    void reactFlow.fitView({
      padding: fitViewPaddingRef.current,
      duration: 280,
    });
    recordCanvasDiagnosticEvent({
      level: 'debug',
      source: 'reactflow',
      event: 'reactflow.fit_view',
      message: 'React Flow fitView requested from diagnostics panel',
    });
  }, [reactFlow]);

  const handleRetryLoadTopology = useCallback(() => {
    void loadTopology();
  }, [loadTopology]);

  const handlePaneClick = useCallback(() => {
    setEdgeMenu(null);
    setDeviceMenu(null);
    setPanelContent(null);
    setShowSearch(false);
    setShowShortcuts(false);
  }, [setDeviceMenu, setEdgeMenu, setPanelContent, setShowSearch, setShowShortcuts]);

  const handleNodeClick = useCallback(
    (_ev: React.MouseEvent, node: DeviceNode) => {
      if (isGhostDeviceNode(node)) return;
      // Exclude cross-area ghost nodes from real-device bulk-edit selection.
      const selectedRealNodes = reactFlow
        .getNodes()
        .filter((candidate) => candidate.selected && !isGhostDeviceNode(candidate));
      if (selectedRealNodes.length > 1 && editModeRef.current) {
        setPanelContent({
          type: 'bulkEdit',
          data: { deviceIds: selectedRealNodes.map((candidate) => candidate.id) },
        });
      } else {
        const clickedDevice = devicesRef.current.find((d) => d.id === node.id);
        if (clickedDevice) {
          setPanelContent({
            type: 'deviceDetails',
            data: { deviceId: clickedDevice.id },
          });
        }
      }
    },
    [reactFlow, setPanelContent],
  );

  const handleEdgeClick = useCallback(
    (_ev: React.MouseEvent, edge: LinkEdgeType) => {
      const clickedLink = edge.data?.link;
      if (!clickedLink) return;
      setPanelContent({
        type: 'link-details',
        data: { link: clickedLink },
      });
    },
    [setPanelContent],
  );

  const handleNodeDragStart = useCallback(() => {
    void topologyManualEditRef.current().catch(() => undefined);
    beginDragInteraction();
  }, [beginDragInteraction]);

  const handleNodeDragStop = useCallback<OnNodeDrag<DeviceNode>>(
    (_ev, node, draggedNodes) => {
      endDragInteraction();
      const movedNodes = (
        Array.isArray(draggedNodes) && draggedNodes.length > 0 ? draggedNodes : [node]
      ).filter((candidate) => !isGhostDeviceNode(candidate));
      if (movedNodes.length === 0) return;

      const applyMovedPositions = () => {
        if (movedNodes.length === 1) {
          const single = movedNodes[0]!;
          updateNodePosition(single.id, single.position);
          return;
        }
        if (updateNodePositions) {
          updateNodePositions(
            movedNodes.map((candidate) => ({
              deviceId: candidate.id,
              position: candidate.position,
            })),
          );
          return;
        }
        for (const candidate of movedNodes) {
          updateNodePosition(candidate.id, candidate.position);
        }
      };

      if (!topologyHasPendingManualEditRef.current()) {
        applyMovedPositions();
        return;
      }
      void topologyManualEditRef
        .current()
        .then(applyMovedPositions)
        .catch(() => undefined);
    },
    [endDragInteraction, updateNodePosition, updateNodePositions],
  );

  if (loading) {
    if (importedNodeCount !== undefined) {
      return <CanvasLoadingState importedNodeCount={importedNodeCount} />;
    }
    return <CanvasLoadingState />;
  }

  if (error) {
    return <CanvasErrorState error={error} onRetry={handleRetryLoadTopology} />;
  }

  return (
    <div
      ref={canvasRootRef}
      data-testid="topology-canvas-root"
      data-topology-zoom-band="detail"
      aria-busy={
        importedNodeCount !== undefined ||
        (topologyRun.phase !== null && topologyRun.phase !== 'complete') ||
        undefined
      }
      className={`topology-import-placement-surface topology-backdrop relative h-full w-full bg-bg ${
        importedNodeCount !== undefined ? 'topology-import-placement-pending' : ''
      } ${canvasInteractionActive ? 'topology-interacting' : ''}`}
    >
      <CanvasChromeControls
        chromeHidden={effectiveChromeHidden}
        onToggleChrome={handleToggleChrome}
        onSearch={handleToggleSearch}
        onFitView={handleHiddenChromeFitView}
      />
      {showSearch && (
        <Suspense fallback={null}>
          <SearchOverlay devices={devices} onSelectDevice={focusOnDevice} />
        </Suspense>
      )}
      {!effectiveChromeHidden && (
        <Toolbar
          onSearch={handleToggleSearch}
          onAddDevice={handleToolbarAddDevice}
          onCreateLink={handleToolbarCreateLink}
          onAlerts={handleToolbarAlerts}
          onToggleEditMode={handleToggleEditMode}
          onToggleSnapToGrid={toggleSnapToGrid}
          editMode={editMode}
          snapToGrid={snapToGrid}
          alertCount={runtimeSummary.alertCount}
        />
      )}
      <CanvasContextMenus
        deviceMenu={deviceMenu}
        edgeMenu={edgeMenu}
        devices={devices}
        edges={edges}
        bridgeChecked={bridgeChecked}
        bridgeRunning={bridgeRunning}
        deviceWinboxState={deviceWinboxState}
        deviceWinboxErrors={deviceWinboxErrors}
        launchWinbox={launchWinbox}
        grafanaUrl={grafanaUrl}
        setDeviceMenu={setDeviceMenu}
        setEdgeMenu={setEdgeMenu}
        setPanelContent={setPanelContent}
        editMode={editMode}
        resetLinkRoute={handleResetLinkRoute}
        onOpenMonitoring={onOpenMonitoring}
        monitoringAccess={monitoringAccess}
      />

      <SidePanel
        open={!!panelContent}
        onClose={handleClosePanel}
        title={getPanelTitle()}
        testId={getCanvasDetailDeviceId(panelContent) !== null ? 'device-detail-panel' : undefined}
      >
        <CanvasPanels
          panelContent={panelContent}
          setPanelContent={setPanelContent}
          alerts={alerts}
          devices={devices}
          topologyLinks={topologyLinks}
          topologyAreas={topologyAreas}
          loadTopology={loadTopology}
          requestNewNodePlacement={requestNewNodePlacement}
          setDevices={setDevices}
          setNodes={setNodes}
          runtimeState={runtimeState}
          mapId={mapId}
          mapName={mapName}
          editMode={editMode}
          mutationBlocked={topologyRun.mutationBlocked}
          onRemoveDeviceFromMap={handleRemoveDeviceFromMap}
          onSettingsChange={refreshSettings}
          onWinBoxAvailabilityChange={handleWinBoxAvailabilityChange}
          onOpenMonitoring={onOpenMonitoring}
          monitoringAccess={monitoringAccess}
        />
      </SidePanel>

      {!effectiveChromeHidden && showShortcuts && (
        <Suspense fallback={null}>
          <ShortcutHelp open onClose={handleCloseShortcuts} />
        </Suspense>
      )}
      <CanvasOverlays
        editMode={editMode}
        reconnecting={reconnecting}
        linkRouteError={linkRouteError}
        dismissLinkRouteError={dismissLinkRouteError}
        topologyRecoveryNotice={topologyRecoveryNotice}
        dismissTopologyRecoveryNotice={dismissTopologyRecoveryNotice}
        retryTopologyRefresh={retryTopologyRefresh}
        selectedNodeCount={selectedNodeCount}
        prometheusDiagnosticsVisible={runtimeSummary.prometheusDiagnosticsVisible}
        onBulkEditClick={openBulkEditPanel}
      />
      {showTopologyImportOverlay && (
        <Suspense fallback={null}>
          <DeviceImportTopologyOverlay
            snapshot={topologyRun.snapshot}
            phase={topologyRun.phase}
            progress={topologyRun.progress}
            applyingLayout={topologyRun.applyingLayout}
            retryPending={topologyRun.retryPending}
            error={topologyRun.error}
            deviceNames={topologyDeviceNames}
            onContinue={handleImportContinue}
            onRetry={handleImportRetry}
            onConfigureDevice={handleImportConfigureDevice}
            onCreateManualLink={handleImportCreateManualLink}
            onRefresh={handleImportRefresh}
          />
        </Suspense>
      )}
      {/* WinBox launch error toast */}
      {winboxError && (
        <div
          data-testid="winbox-error-toast"
          className="absolute top-20 bottom-auto left-1/2 z-50 flex -translate-x-1/2 items-center gap-2 rounded-full border border-status-down/35 bg-surface-container-high px-4 py-2.5 text-xs text-status-down shadow-floating sm:top-auto sm:bottom-16"
        >
          <span>{winboxError}</span>
          <button type="button" onClick={clearWinboxError} className="ml-1 hover:opacity-70">
            &times;
          </button>
        </div>
      )}

      {!effectiveChromeHidden && (
        <ZoomControls
          onZoomIn={handleZoomIn}
          onZoomOut={handleZoomOut}
          onFitView={handleZoomControlsFitView}
        />
      )}
      {diagnosticsVisible && (
        <Suspense fallback={null}>
          <CanvasDiagnosticsPanel
            open
            onClose={closeDiagnostics}
            onForceRefresh={handleDiagnosticsForceRefresh}
            onFitView={handleDiagnosticsFitView}
          />
        </Suspense>
      )}

      <ReactFlow
        data-testid="topology-canvas"
        nodes={displayNodes}
        edges={displayEdges}
        nodeTypes={nodeTypes}
        edgeTypes={edgeTypes}
        onNodesChange={handleNodesChange}
        onEdgesChange={handleEdgesChange}
        onConnect={handleConnect}
        onConnectStart={beginConnectInteraction}
        onConnectEnd={endConnectInteraction}
        onMoveStart={beginMoveInteraction}
        onMove={handleCanvasMove}
        onMoveEnd={endMoveInteraction}
        onSelectionChange={handleSelectionChange}
        onPaneClick={handlePaneClick}
        onNodeClick={handleNodeClick}
        onEdgeClick={handleEdgeClick}
        onNodeDragStart={handleNodeDragStart}
        onNodeDragStop={handleNodeDragStop}
        selectionOnDrag={editMode}
        selectionMode={SelectionMode.Partial}
        selectionKeyCode="Shift"
        connectionMode={ConnectionMode.Loose}
        minZoom={0.1}
        maxZoom={2}
        fitView
        fitViewOptions={fitViewOptions}
        onlyRenderVisibleElements
        nodesDraggable={editMode && !topologyRun.mutationBlocked}
        nodesConnectable={editMode && !topologyRun.mutationBlocked}
        snapToGrid={snapToGrid}
        snapGrid={canvasSnapGrid}
        panOnDrag
        zoomOnScroll
        zoomOnDoubleClick={false}
        connectionLineComponent={FloatingConnectionLine}
        connectionLineStyle={connectionLineStyle}
        proOptions={proOptions}
        className="bg-transparent"
      >
        <Background color="var(--color-edge-muted)" gap={canvasSnapGrid[0]} size={1.1} />
        <LinkLabelLayer />
        {!effectiveChromeHidden && <TopologyMiniMap />}
      </ReactFlow>
      {importedNodeCount !== undefined && (
        <CanvasLoadingState importedNodeCount={importedNodeCount} overlay />
      )}
    </div>
  );
}

/** Avoids re-rendering hidden Canvas subtrees on live WS snapshot/alert ticks until visible again. */
function areCanvasPropsEqual(prev: CanvasProps, next: CanvasProps): boolean {
  const bothHidden = prev.visible === false && next.visible === false;
  if (!bothHidden) {
    if (
      prev.snapshot !== next.snapshot ||
      prev.alerts !== next.alerts ||
      prev.reconnecting !== next.reconnecting ||
      prev.prometheusStatus !== next.prometheusStatus
    ) {
      return false;
    }
  }
  return (
    prev.selectedAreaId === next.selectedAreaId &&
    prev.mapId === next.mapId &&
    prev.mapName === next.mapName &&
    prev.visible === next.visible &&
    prev.fitViewRevision === next.fitViewRevision &&
    prev.topologyRefreshRevision === next.topologyRefreshRevision &&
    prev.topologyImportEnabled === next.topologyImportEnabled &&
    prev.importedNodePlacementRequest === next.importedNodePlacementRequest &&
    prev.onImportedNodePlacementConsumed === next.onImportedNodePlacementConsumed &&
    prev.onDevicesChange === next.onDevicesChange &&
    prev.onLinksChange === next.onLinksChange &&
    prev.onAreaSelect === next.onAreaSelect &&
    prev.onTopologyAreasChange === next.onTopologyAreasChange &&
    prev.onTopologyLoadingChange === next.onTopologyLoadingChange &&
    prev.onDetailDeviceChange === next.onDetailDeviceChange &&
    prev.onInteractionActiveChange === next.onInteractionActiveChange &&
    prev.chromeHidden === next.chromeHidden &&
    prev.onChromeHiddenChange === next.onChromeHiddenChange &&
    prev.onOpenMonitoring === next.onOpenMonitoring &&
    prev.monitoringAccess?.metrics === next.monitoringAccess?.metrics &&
    prev.monitoringAccess?.logs === next.monitoringAccess?.logs &&
    prev.monitoringAccess?.alerts === next.monitoringAccess?.alerts &&
    prev.monitoringAccess?.manageAlerts === next.monitoringAccess?.manageAlerts
  );
}

export default memo(CanvasInner, areCanvasPropsEqual);
