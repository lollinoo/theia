/**
 * Owns top-level application routing and provider composition.
 * Keeps global layout decisions separate from feature-specific components.
 */
import { ReactFlowProvider } from '@xyflow/react';
import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  createCanvasMap,
  deleteCanvasMap,
  duplicateCanvasMap,
  fetchCanvasMaps,
  setCanvasMapPrimary,
  updateCanvasMap,
} from './api/client';
import Canvas from './components/Canvas';
import type { ImportedNodePlacementRequest } from './components/canvas/importedNodePlacementRequest';
import { resolveDeviceVisualState } from './components/deviceVisualState';
import { EncryptionKeyOnboardingModal } from './components/EncryptionKeyOnboardingModal';
import { ErrorBoundary } from './components/ErrorBoundary';
import {
  BUILTIN_DASHBOARD_UIDS,
  type MonitoringAccess,
  type MonitoringDrilldownInput,
  type MonitoringDrilldownTarget,
} from './components/monitoring/drilldown';
import NavigationPill, { type FleetHealthSummary } from './components/NavigationPill';
import type { CreateMapDialogSubmit } from './components/topology-hub/CreateMapDialog';
import type { DuplicateMapDialogSubmit } from './components/topology-hub/DuplicateMapDialog';
import type { RenameMapDialogSubmit } from './components/topology-hub/RenameMapDialog';
import { Watermark } from './components/Watermark';
import { useAuth } from './contexts/AuthContext';
import { useRuntimeUpdatePause } from './hooks/useRuntimeUpdatePause';
import { useWebSocket } from './hooks/useWebSocket';
import type { Area, CanvasMap, CanvasMapFilter, Device, Link } from './types/api';
import {
  canvasMapErrorMessage,
  fallbackCanvasMap,
  mapFilterForArea,
  setPrimaryCanvasMap,
  upsertCanvasMap,
} from './utils/canvasMapState';
import { safeGetStorageItem, safeSetStorageItem } from './utils/storage';

const AdminDashboard = lazy(() =>
  import('./components/AdminDashboard').then((m) => ({
    default: m.AdminDashboard,
  })),
);
const Dashboard = lazy(() =>
  import('./components/Dashboard').then((m) => ({
    default: m.Dashboard,
  })),
);
const MonitoringWorkspace = lazy(() =>
  import('./components/monitoring/MonitoringWorkspace').then((m) => ({
    default: m.MonitoringWorkspace,
  })),
);
const TopologyHub = lazy(() =>
  import('./components/topology-hub/TopologyHub').then((m) => ({
    default: m.TopologyHub,
  })),
);
const UserSettingsPage = lazy(() =>
  import('./components/settings/UserSettingsPage').then((m) => ({
    default: m.UserSettingsPage,
  })),
);
const CreateMapDialog = lazy(() =>
  import('./components/topology-hub/CreateMapDialog').then((m) => ({
    default: m.CreateMapDialog,
  })),
);
const DuplicateMapDialog = lazy(() =>
  import('./components/topology-hub/DuplicateMapDialog').then((m) => ({
    default: m.DuplicateMapDialog,
  })),
);
const RenameMapDialog = lazy(() =>
  import('./components/topology-hub/RenameMapDialog').then((m) => ({
    default: m.RenameMapDialog,
  })),
);
const DeleteMapDialog = lazy(() =>
  import('./components/topology-hub/DeleteMapDialog').then((m) => ({
    default: m.DeleteMapDialog,
  })),
);

/** Top-level route-like application views rendered without unmounting the canvas runtime. */
export type ActiveView = 'hub' | 'canvas' | 'dashboard' | 'monitoring' | 'admin' | 'settings';

const viewLayerBaseClass = 'absolute inset-0 h-full w-full';
const canvasChromeHiddenStorageKey = 'theia.canvas.chromeHidden';

/** Reads the persisted canvas chrome preference before first render to avoid visible layout churn. */
function initialCanvasChromeHidden(): boolean {
  return safeGetStorageItem(canvasChromeHiddenStorageKey) === 'true';
}

/** Builds the absolute layer class used to keep inactive views mounted but non-interactive. */
function viewLayerClass(active: boolean, className = ''): string {
  const activeClass = active
    ? 'opacity-100 pointer-events-auto z-20 bg-bg'
    : 'opacity-0 theia-opacity-zero pointer-events-none z-0';
  return `${viewLayerBaseClass} ${activeClass} ${className}`.trim();
}

/** Mirrors layer visibility into accessibility state and inert handling for hidden views. */
function viewLayerStateProps(active: boolean): {
  'aria-hidden': boolean;
  inert?: boolean;
} {
  return active ? { 'aria-hidden': false } : { 'aria-hidden': true, inert: true };
}

function ViewLoadingFallback({ label }: { label: string }) {
  return (
    <div
      role="status"
      aria-live="polite"
      className="flex h-full w-full items-center justify-center bg-bg text-sm text-on-bg-secondary"
    >
      {`Loading ${label}...`}
    </div>
  );
}

/**
 * Coordinates application-level view state, saved topology map ownership, and runtime update pause state.
 * The canvas remains mounted across view changes so WebSocket/runtime state and React Flow state are preserved.
 */
function App() {
  const [activeView, setActiveView] = useState<ActiveView>('canvas');
  const [selectedAreaId, setSelectedAreaId] = useState<string | null>(null);
  const [selectedMapId, setSelectedMapId] = useState<string | null>(null);
  const selectedMapIdRef = useRef<string | null>(null);
  const [detailDeviceId, setDetailDeviceId] = useState<string | null>(null);
  const [canvasDevices, setCanvasDevices] = useState<Device[]>([]);
  const [canvasLinks, setCanvasLinks] = useState<Link[]>([]);
  const [canvasTopologyAreas, setCanvasTopologyAreas] = useState<Area[]>([]);
  const [canvasTopologyLoading, setCanvasTopologyLoading] = useState(true);
  const [canvasMaps, setCanvasMaps] = useState<CanvasMap[]>([]);
  const canvasMapsRef = useRef<CanvasMap[]>([]);
  const [canvasMapsLoading, setCanvasMapsLoading] = useState(false);
  const [canvasMapsLoaded, setCanvasMapsLoaded] = useState(false);
  const [canvasMapsError, setCanvasMapsError] = useState<string | null>(null);
  const [createMapDialogOpen, setCreateMapDialogOpen] = useState(false);
  const [createMapSourceArea, setCreateMapSourceArea] = useState<Area | null>(null);
  const [createMapLoading, setCreateMapLoading] = useState(false);
  const [renameMapSource, setRenameMapSource] = useState<CanvasMap | null>(null);
  const [renameMapLoading, setRenameMapLoading] = useState(false);
  const [duplicateMapSource, setDuplicateMapSource] = useState<CanvasMap | null>(null);
  const [duplicateMapLoading, setDuplicateMapLoading] = useState(false);
  const [deleteMapSource, setDeleteMapSource] = useState<CanvasMap | null>(null);
  const [deleteMapLoading, setDeleteMapLoading] = useState(false);
  const [mapDialogError, setMapDialogError] = useState<string | null>(null);
  const [fitViewRevision, setFitViewRevision] = useState(0);
  const [topologyRefreshRevision, setTopologyRefreshRevision] = useState(0);
  const [searchRequestRevision, setSearchRequestRevision] = useState(0);
  const [alertsRequestRevision, setAlertsRequestRevision] = useState(0);
  const [canvasAlertCount, setCanvasAlertCount] = useState<number | null>(null);
  const [importedNodePlacementRequest, setImportedNodePlacementRequest] =
    useState<ImportedNodePlacementRequest | null>(null);
  const [canvasInteractionActive, setCanvasInteractionActive] = useState(false);
  const [canvasChromeHidden, setCanvasChromeHidden] = useState(initialCanvasChromeHidden);
  const [logoutError, setLogoutError] = useState<string | null>(null);
  const [monitoringTarget, setMonitoringTarget] = useState<MonitoringDrilldownTarget | null>(null);

  const monitoringRequestSeqRef = useRef(0);
  const loadMapsSeqRef = useRef(0);
  const loadMapsAbortControllerRef = useRef<AbortController | null>(null);
  const createMapInFlightRef = useRef(false);
  const duplicateMapInFlightRef = useRef(false);
  const renameMapInFlightRef = useRef(false);
  const setPrimaryMapInFlightRef = useRef(false);
  const deleteMapInFlightRef = useRef(false);

  useLayoutEffect(() => {
    selectedMapIdRef.current = selectedMapId;
    canvasMapsRef.current = canvasMaps;
  }, [canvasMaps, selectedMapId]);

  const runtimeUpdatesPaused = useRuntimeUpdatePause(canvasInteractionActive);
  const effectiveRuntimeUpdatesPaused =
    runtimeUpdatesPaused || activeView === 'admin' || activeView === 'settings';
  const { hasPermission, logout, user } = useAuth();
  const canReadMetrics = hasPermission('monitoring:read');
  const canReadLogs = hasPermission('logs:read');
  const canReadSystemMetrics = hasPermission('monitoring:system:read');
  const canManageAlerts = hasPermission('alerts:manage');
  const canManageDatasources = hasPermission('datasources:manage');
  const canViewAlerts = canReadMetrics || canManageAlerts || canManageDatasources;
  const canViewMonitoring =
    canReadMetrics || canReadLogs || canManageAlerts || canManageDatasources;
  const monitoringAccess = useMemo<MonitoringAccess>(
    () => ({
      metrics: canReadMetrics,
      logs: canReadLogs,
      alerts: canViewAlerts,
      manageAlerts: canManageAlerts,
    }),
    [canManageAlerts, canReadLogs, canReadMetrics, canViewAlerts],
  );
  const canViewAdmin = hasPermission('admin:dashboard:read');
  const canReadSettings = hasPermission('settings:read');
  const canUpdateSettings = hasPermission('settings:update');
  const canOpenSettings = canViewAdmin && canReadSettings && canUpdateSettings;
  const canOpenUserSettings = hasPermission('account:manage');
  const canCoordinateTopologyImport =
    canViewAdmin &&
    hasPermission('devices:read') &&
    hasPermission('devices:create') &&
    hasPermission('topology:read') &&
    hasPermission('topology:update') &&
    hasPermission('credentials:read');

  const { snapshot, alerts, reconnecting, prometheusStatus } = useWebSocket(
    '/api/v1/ws',
    detailDeviceId,
    {
      requireRuntimeBootstrap: true,
      runtimeUpdatesPaused: effectiveRuntimeUpdatesPaused,
      trackConnected: false,
      trackPollingHealth: false,
    },
  );

  const invalidateInFlightMapLoads = useCallback(() => {
    loadMapsSeqRef.current += 1;
    loadMapsAbortControllerRef.current?.abort();
    loadMapsAbortControllerRef.current = null;
    setCanvasMapsLoading(false);
  }, []);

  const loadCanvasMaps = useCallback(async (): Promise<CanvasMap[] | null> => {
    loadMapsAbortControllerRef.current?.abort();
    const controller = new AbortController();
    loadMapsAbortControllerRef.current = controller;
    const seq = ++loadMapsSeqRef.current;

    setCanvasMapsLoading(true);
    setCanvasMapsError(null);

    try {
      const nextMaps = await fetchCanvasMaps(controller.signal);
      if (seq !== loadMapsSeqRef.current || controller.signal.aborted) {
        return null;
      }
      setCanvasMaps(nextMaps);
      setCanvasMapsLoaded(true);
      const currentSelectedId = selectedMapIdRef.current;
      const defaultMap = fallbackCanvasMap(nextMaps);
      if (
        nextMaps.length > 0 &&
        (currentSelectedId === null || !nextMaps.some((map) => map.id === currentSelectedId))
      ) {
        const fallbackTarget = defaultMap ?? nextMaps[0] ?? null;
        const nextId = fallbackTarget?.id ?? null;
        setSelectedMapId(nextId);
        if (currentSelectedId !== null && currentSelectedId !== nextId) {
          setSelectedAreaId(null);
          setCanvasTopologyAreas([]);
        }
      }
      return nextMaps;
    } catch (error) {
      if (seq !== loadMapsSeqRef.current || controller.signal.aborted) {
        return null;
      }
      setCanvasMapsError(canvasMapErrorMessage(error, 'Failed to load maps'));
      return null;
    } finally {
      if (seq === loadMapsSeqRef.current) {
        if (loadMapsAbortControllerRef.current === controller) {
          loadMapsAbortControllerRef.current = null;
        }
        setCanvasMapsLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    void loadCanvasMaps();
    return () => {
      loadMapsSeqRef.current += 1;
      loadMapsAbortControllerRef.current?.abort();
      loadMapsAbortControllerRef.current = null;
    };
  }, [loadCanvasMaps]);

  // Re-fetch maps when switching to hub view if not yet loaded and not already in an error state.
  useEffect(() => {
    if (
      activeView === 'hub' &&
      !canvasMapsLoaded &&
      !canvasMapsLoading &&
      canvasMapsError === null
    ) {
      void loadCanvasMaps();
    }
  }, [activeView, canvasMapsError, canvasMapsLoaded, canvasMapsLoading, loadCanvasMaps]);

  const handleCanvasDevicesChange = useCallback((devices: Device[]) => {
    setCanvasDevices(devices);
  }, []);

  const handleCanvasLinksChange = useCallback((links: Link[]) => {
    setCanvasLinks(links);
  }, []);

  const requestCanvasFitView = useCallback(() => {
    setFitViewRevision((revision) => revision + 1);
  }, []);

  const handleCanvasChromeHiddenChange = useCallback((hidden: boolean) => {
    setCanvasChromeHidden(hidden);
    safeSetStorageItem(canvasChromeHiddenStorageKey, String(hidden));
  }, []);

  const openCanvasView = useCallback(() => {
    setActiveView('canvas');
    requestCanvasFitView();
  }, [requestCanvasFitView]);

  const handleOpenMonitoring = useCallback(
    (input: MonitoringDrilldownInput) => {
      if (input.tab === 'dashboards') {
        if (!canReadMetrics) {
          return;
        }
        if (input.dashboardUid === BUILTIN_DASHBOARD_UIDS.THEIA_METRICS && !canReadSystemMetrics) {
          return;
        }
      } else if (
        (input.tab === 'metrics' && !canReadMetrics) ||
        (input.tab === 'logs' && !canReadLogs) ||
        (input.tab === 'alerts' && !canViewAlerts)
      ) {
        return;
      }
      const requestId = ++monitoringRequestSeqRef.current;
      setMonitoringTarget({ ...input, requestId });
      setActiveView('monitoring');
    },
    [canReadLogs, canReadMetrics, canReadSystemMetrics, canViewAlerts],
  );
  const onOpenMonitoring =
    canReadMetrics || canReadLogs || canViewAlerts ? handleOpenMonitoring : undefined;

  const handleViewChange = useCallback(
    (view: ActiveView) => {
      if (view === 'monitoring' && !canViewMonitoring) {
        return;
      }
      if (view === 'monitoring') {
        setMonitoringTarget(null);
      }
      if (view === 'admin' && !canViewAdmin) {
        return;
      }
      if (view === 'settings' && !canOpenUserSettings) {
        return;
      }
      setActiveView(view);
      if (view === 'canvas') {
        requestCanvasFitView();
      }
    },
    [canOpenUserSettings, canViewAdmin, canViewMonitoring, requestCanvasFitView],
  );

  const handleManageMaps = useCallback(() => {
    setActiveView('hub');
  }, []);

  const handleLogout = useCallback(() => {
    setLogoutError(null);
    void logout().catch((error: unknown) => {
      setLogoutError(
        error instanceof Error
          ? error.message
          : 'Unable to log out. Check your connection and try again.',
      );
    });
  }, [logout]);

  const handleDismissLogoutError = useCallback(() => {
    setLogoutError(null);
  }, []);

  const handleRetryLoadMaps = useCallback(() => {
    void loadCanvasMaps();
  }, [loadCanvasMaps]);

  const handleOpenSettings = useCallback(() => {
    if (!canOpenSettings) {
      return;
    }
    setActiveView('admin');
  }, [canOpenSettings]);

  useEffect(() => {
    if (activeView === 'monitoring' && !canViewMonitoring) {
      setActiveView('canvas');
    }
    if (activeView === 'admin' && !canViewAdmin) {
      setActiveView('canvas');
    }
    if (activeView === 'settings' && !canOpenUserSettings) {
      setActiveView('canvas');
    }
  }, [activeView, canOpenUserSettings, canViewAdmin, canViewMonitoring]);

  const handleSelectMapContext = useCallback((map: CanvasMap) => {
    const isSameMap = selectedMapIdRef.current === map.id;
    setCanvasMaps((maps) =>
      maps.some((candidate) => candidate.id === map.id) ? maps : [...maps, map],
    );
    setSelectedMapId(map.id);
    if (!isSameMap) {
      setSelectedAreaId(null);
      setCanvasTopologyAreas([]);
    }
  }, []);

  const handleOpenMap = useCallback(
    (map: CanvasMap, placementRequest?: ImportedNodePlacementRequest) => {
      if (placementRequest?.mapId === map.id) {
        setImportedNodePlacementRequest(placementRequest);
      }
      handleSelectMapContext(map);
      openCanvasView();
    },
    [handleSelectMapContext, openCanvasView],
  );

  const handleImportedNodePlacementConsumed = useCallback((requestId: string) => {
    setImportedNodePlacementRequest((current) =>
      current?.requestId === requestId ? null : current,
    );
  }, []);

  const handleNavigationMapSelect = useCallback(
    (map: CanvasMap) => {
      handleSelectMapContext(map);
      if (activeView === 'hub') {
        openCanvasView();
      } else {
        requestCanvasFitView();
      }
    },
    [activeView, handleSelectMapContext, openCanvasView, requestCanvasFitView],
  );

  useEffect(() => {
    if (selectedMapId !== null || canvasMaps.length === 0) {
      return;
    }

    const defaultMap = fallbackCanvasMap(canvasMaps);
    if (defaultMap) {
      handleSelectMapContext(defaultMap);
    }
  }, [canvasMaps, handleSelectMapContext, selectedMapId]);

  const handleAreaFilterSelect = useCallback((areaId: string | null) => {
    setSelectedAreaId(areaId);
  }, []);

  const handleNavigationAreaSelect = useCallback(
    (areaId: string | null) => {
      setSelectedAreaId(areaId);
      openCanvasView();
    },
    [openCanvasView],
  );

  const handleOpenArea = useCallback(
    (areaId: string | null) => {
      setSelectedAreaId(areaId);
      openCanvasView();
    },
    [openCanvasView],
  );

  const handleAreasChange = useCallback(() => {
    if (selectedMapIdRef.current) {
      setTopologyRefreshRevision((revision) => revision + 1);
    }
  }, []);

  const handleCreateMapFromArea = useCallback((area: Area) => {
    setMapDialogError(null);
    setCanvasMapsError(null);
    setCreateMapSourceArea(area);
    setCreateMapDialogOpen(true);
  }, []);

  const handleCreateEmptyMap = useCallback(() => {
    setMapDialogError(null);
    setCanvasMapsError(null);
    setCreateMapSourceArea(null);
    setCreateMapDialogOpen(true);
  }, []);

  const handleDuplicateMap = useCallback((map: CanvasMap) => {
    setMapDialogError(null);
    setCanvasMapsError(null);
    setDuplicateMapSource(map);
  }, []);

  const handleRenameMap = useCallback((map: CanvasMap) => {
    setMapDialogError(null);
    setCanvasMapsError(null);
    setRenameMapSource(map);
  }, []);

  const handleCloseCreateMapDialog = useCallback(() => {
    if (!createMapLoading) {
      setCreateMapDialogOpen(false);
      setCreateMapSourceArea(null);
      setMapDialogError(null);
    }
  }, [createMapLoading]);

  const handleCloseDuplicateMapDialog = useCallback(() => {
    if (!duplicateMapLoading) {
      setDuplicateMapSource(null);
      setMapDialogError(null);
    }
  }, [duplicateMapLoading]);

  const handleCloseRenameMapDialog = useCallback(() => {
    if (!renameMapLoading) {
      setRenameMapSource(null);
      setMapDialogError(null);
    }
  }, [renameMapLoading]);

  const handleCloseDeleteMapDialog = useCallback(() => {
    if (!deleteMapLoading) {
      setDeleteMapSource(null);
      setMapDialogError(null);
    }
  }, [deleteMapLoading]);

  const handleCreateMap = useCallback(
    async ({ name, sourceArea }: CreateMapDialogSubmit) => {
      if (createMapInFlightRef.current) {
        return;
      }

      createMapInFlightRef.current = true;
      setMapDialogError(null);
      setCreateMapLoading(true);

      try {
        const sourceMapId = sourceArea
          ? (selectedMapIdRef.current ?? fallbackCanvasMap(canvasMapsRef.current)?.id ?? null)
          : null;
        const payload: {
          name: string;
          source_area_id: string | null;
          source_map_id?: string;
          filter: CanvasMapFilter;
        } = {
          name,
          source_area_id: sourceArea?.id ?? null,
          filter: sourceArea ? mapFilterForArea(sourceArea) : {},
        };
        if (sourceMapId) {
          payload.source_map_id = sourceMapId;
        }

        const createdMap = await createCanvasMap(payload);
        invalidateInFlightMapLoads();
        setCreateMapDialogOpen(false);
        setCreateMapSourceArea(null);
        setMapDialogError(null);
        setCanvasMaps((maps) => upsertCanvasMap(maps, createdMap));
        handleOpenMap(createdMap);
      } catch (error) {
        setMapDialogError(canvasMapErrorMessage(error, 'Failed to create map'));
      } finally {
        createMapInFlightRef.current = false;
        setCreateMapLoading(false);
      }
    },
    [handleOpenMap, invalidateInFlightMapLoads],
  );

  const handleDuplicateMapSubmit = useCallback(
    async ({ name, sourceMap }: DuplicateMapDialogSubmit) => {
      if (duplicateMapInFlightRef.current) {
        return;
      }

      duplicateMapInFlightRef.current = true;
      setMapDialogError(null);
      setDuplicateMapLoading(true);

      try {
        const duplicatedMap = await duplicateCanvasMap(sourceMap.id, { name });
        invalidateInFlightMapLoads();
        setDuplicateMapSource(null);
        setMapDialogError(null);
        setCanvasMaps((maps) => upsertCanvasMap(maps, duplicatedMap));
        handleOpenMap(duplicatedMap);
      } catch (error) {
        setMapDialogError(canvasMapErrorMessage(error, 'Failed to duplicate map'));
      } finally {
        duplicateMapInFlightRef.current = false;
        setDuplicateMapLoading(false);
      }
    },
    [handleOpenMap, invalidateInFlightMapLoads],
  );

  const handleRenameMapSubmit = useCallback(
    async ({ name, map }: RenameMapDialogSubmit) => {
      if (renameMapInFlightRef.current) {
        return;
      }

      renameMapInFlightRef.current = true;
      setMapDialogError(null);
      setRenameMapLoading(true);

      try {
        const renamedMap = await updateCanvasMap(map.id, { name });
        invalidateInFlightMapLoads();
        setRenameMapSource(null);
        setMapDialogError(null);
        setCanvasMaps((maps) => upsertCanvasMap(maps, renamedMap));
        if (
          selectedMapIdRef.current === map.id ||
          (selectedMapIdRef.current === null && map.is_default)
        ) {
          setSelectedMapId(renamedMap.id);
        }
      } catch (error) {
        setMapDialogError(canvasMapErrorMessage(error, 'Failed to rename map'));
      } finally {
        renameMapInFlightRef.current = false;
        setRenameMapLoading(false);
      }
    },
    [invalidateInFlightMapLoads],
  );

  const handleSetPrimaryMap = useCallback(
    async (map: CanvasMap) => {
      if (setPrimaryMapInFlightRef.current) {
        return;
      }
      setPrimaryMapInFlightRef.current = true;
      setCanvasMapsError(null);

      try {
        const primaryMap = await setCanvasMapPrimary(map.id);
        invalidateInFlightMapLoads();
        setCanvasMaps((maps) => setPrimaryCanvasMap(maps, primaryMap));
        handleSelectMapContext(primaryMap);
      } catch (error) {
        setCanvasMapsError(canvasMapErrorMessage(error, 'Failed to set primary map'));
      } finally {
        setPrimaryMapInFlightRef.current = false;
      }
    },
    [handleSelectMapContext, invalidateInFlightMapLoads],
  );

  const handleDeleteMap = useCallback((map: CanvasMap) => {
    if (map.is_default) {
      return;
    }

    setMapDialogError(null);
    setCanvasMapsError(null);
    setDeleteMapSource(map);
  }, []);

  const handleDeleteMapConfirm = useCallback(
    async (map: CanvasMap) => {
      if (map.is_default || deleteMapInFlightRef.current) {
        return;
      }

      deleteMapInFlightRef.current = true;
      setMapDialogError(null);
      setDeleteMapLoading(true);

      try {
        await deleteCanvasMap(map.id);
        invalidateInFlightMapLoads();
        setDeleteMapSource(null);
        setMapDialogError(null);
        const remainingForFallback = canvasMapsRef.current.filter(
          (candidate) => candidate.id !== map.id,
        );
        setCanvasMaps((maps) => maps.filter((candidate) => candidate.id !== map.id));
        if (selectedMapIdRef.current === map.id) {
          const fallbackMap = fallbackCanvasMap(remainingForFallback);
          setSelectedMapId(fallbackMap?.id ?? null);
          setSelectedAreaId(null);
          setCanvasTopologyAreas([]);
        }
      } catch (error) {
        setMapDialogError(canvasMapErrorMessage(error, 'Failed to delete map'));
      } finally {
        deleteMapInFlightRef.current = false;
        setDeleteMapLoading(false);
      }
    },
    [invalidateInFlightMapLoads],
  );

  const selectedMapName = canvasMaps.find((map) => map.id === selectedMapId)?.name ?? 'Default';
  const navigationAreas = canvasTopologyAreas;
  const savedMapContextResolved =
    selectedMapId !== null || (canvasMapsLoaded && canvasMaps.length === 0);
  const showShellChrome = !(activeView === 'canvas' && canvasChromeHidden);

  const fleetHealth = useMemo<FleetHealthSummary>(() => {
    let up = 0;
    let probing = 0;
    let warning = 0;
    let down = 0;
    for (const device of canvasDevices) {
      const runtime = snapshot?.devices?.[device.id];
      const visual = resolveDeviceVisualState(device, runtime);
      if (visual.dotStatus === 'up') {
        up += 1;
      } else if (visual.dotStatus === 'probing') {
        probing += 1;
      } else if (visual.dotStatus === 'degraded') {
        warning += 1;
      } else if (visual.dotStatus === 'down' || visual.dotStatus === 'critical') {
        down += 1;
      }
    }
    return { up, probing, warning, down, total: canvasDevices.length };
  }, [canvasDevices, snapshot]);

  const activeAlertCount = useMemo(() => {
    if (canvasAlertCount !== null) {
      return canvasAlertCount;
    }
    let deviceFiringTotal = 0;
    for (const device of canvasDevices) {
      deviceFiringTotal += snapshot?.devices?.[device.id]?.firing_alert_count ?? 0;
    }
    const rawFiring = alerts.filter((alert) => alert.state === 'firing').length;
    return Math.max(deviceFiringTotal, rawFiring);
  }, [alerts, canvasAlertCount, canvasDevices, snapshot]);

  const handleQuickSearch = useCallback(() => {
    setActiveView('canvas');
    setSearchRequestRevision((current) => current + 1);
  }, []);

  const handleQuickAlerts = useCallback(() => {
    setActiveView('canvas');
    setAlertsRequestRevision((current) => current + 1);
  }, []);

  return (
    <div
      className={`relative flex h-screen w-screen flex-col overflow-hidden bg-bg text-on-bg ${
        showShellChrome ? 'lg:pl-14' : ''
      }`}
    >
      {showShellChrome && (
        <NavigationPill
          activeView={activeView}
          selectedAreaId={selectedAreaId}
          selectedMapId={selectedMapId}
          selectedMapName={selectedMapName}
          maps={canvasMaps}
          areas={navigationAreas}
          fleetHealth={fleetHealth}
          alertCount={activeAlertCount}
          onQuickSearch={handleQuickSearch}
          onQuickAlerts={handleQuickAlerts}
          canViewMonitoring={canViewMonitoring}
          canViewAdmin={canViewAdmin}
          canViewSettings={canOpenUserSettings}
          userLabel={user?.display_name || user?.username || 'User'}
          onViewChange={handleViewChange}
          onAreaSelect={handleNavigationAreaSelect}
          onMapSelect={handleNavigationMapSelect}
          onManageMaps={handleManageMaps}
          onLogout={handleLogout}
        />
      )}
      <main className="relative min-h-0 min-w-0 flex-1 overflow-hidden">
        {/* Inactive top-level views are mounted on demand; Canvas stays mounted to preserve React Flow dimensions and runtime state. */}
        {activeView === 'hub' && (
          <div
            {...viewLayerStateProps(activeView === 'hub')}
            className={viewLayerClass(activeView === 'hub', 'overflow-y-auto')}
          >
            <ErrorBoundary label="Topology Hub" resetKey={activeView}>
              <Suspense fallback={<ViewLoadingFallback label="Topology Hub" />}>
                <TopologyHub
                  devices={canvasDevices}
                  areas={navigationAreas}
                  links={canvasLinks}
                  snapshot={snapshot}
                  maps={canvasMaps}
                  mapsLoading={canvasMapsLoading}
                  mapsError={canvasMapsError}
                  selectedMapId={selectedMapId}
                  selectedMapName={selectedMapName}
                  onOpenArea={handleOpenArea}
                  onSelectMap={handleSelectMapContext}
                  onOpenMap={handleOpenMap}
                  onCreateEmptyMap={handleCreateEmptyMap}
                  onCreateMapFromArea={handleCreateMapFromArea}
                  onAreasChange={handleAreasChange}
                  onRenameMap={handleRenameMap}
                  onDuplicateMap={handleDuplicateMap}
                  onDeleteMap={handleDeleteMap}
                  onSetPrimaryMap={handleSetPrimaryMap}
                  canOpenSettings={canOpenSettings}
                  onOpenSettings={handleOpenSettings}
                  onOpenMonitoring={onOpenMonitoring}
                  monitoringAccess={monitoringAccess}
                />
              </Suspense>
            </ErrorBoundary>
          </div>
        )}
        <div
          {...viewLayerStateProps(activeView === 'canvas')}
          className={viewLayerClass(activeView === 'canvas', 'overflow-hidden')}
        >
          <Watermark
            activeView={activeView}
            selectedAreaId={selectedAreaId}
            areas={navigationAreas}
            mapName={selectedMapName}
            compact={canvasChromeHidden}
          />
          {savedMapContextResolved ? (
            <ErrorBoundary label="topology canvas" resetKey={selectedMapId ?? 'default'}>
              <ReactFlowProvider>
                <Canvas
                  snapshot={snapshot}
                  alerts={alerts}
                  reconnecting={reconnecting}
                  prometheusStatus={prometheusStatus}
                  selectedAreaId={selectedAreaId}
                  mapId={selectedMapId}
                  mapName={selectedMapName}
                  visible={activeView === 'canvas'}
                  fitViewRevision={fitViewRevision}
                  topologyRefreshRevision={topologyRefreshRevision}
                  searchRequestRevision={searchRequestRevision}
                  alertsRequestRevision={alertsRequestRevision}
                  topologyImportEnabled={canCoordinateTopologyImport}
                  importedNodePlacementRequest={importedNodePlacementRequest}
                  onImportedNodePlacementConsumed={handleImportedNodePlacementConsumed}
                  chromeHidden={canvasChromeHidden}
                  onDevicesChange={handleCanvasDevicesChange}
                  onLinksChange={handleCanvasLinksChange}
                  onAreaSelect={handleAreaFilterSelect}
                  onTopologyAreasChange={setCanvasTopologyAreas}
                  onTopologyLoadingChange={setCanvasTopologyLoading}
                  onDetailDeviceChange={setDetailDeviceId}
                  onInteractionActiveChange={setCanvasInteractionActive}
                  onActiveAlertCountChange={setCanvasAlertCount}
                  onChromeHiddenChange={handleCanvasChromeHiddenChange}
                  onOpenMonitoring={onOpenMonitoring}
                  monitoringAccess={monitoringAccess}
                />
              </ReactFlowProvider>
            </ErrorBoundary>
          ) : (
            <div className="flex h-full w-full flex-col items-center justify-center gap-3 px-6 text-center text-sm text-on-bg-secondary">
              <span>{canvasMapsError ?? 'Loading maps'}</span>
              {canvasMapsError !== null && (
                <button
                  type="button"
                  onClick={handleRetryLoadMaps}
                  disabled={canvasMapsLoading}
                  className="rounded-lg bg-primary px-3.5 py-2 text-xs font-semibold text-on-primary transition-colors hover:bg-primary/90 disabled:cursor-not-allowed disabled:opacity-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-bg"
                >
                  Retry
                </button>
              )}
            </div>
          )}
        </div>
        {activeView === 'dashboard' && (
          <div
            {...viewLayerStateProps(activeView === 'dashboard')}
            className={viewLayerClass(activeView === 'dashboard', 'overflow-hidden')}
          >
            <ErrorBoundary label="Devices" resetKey={activeView}>
              <Suspense fallback={<ViewLoadingFallback label="Devices" />}>
                <Dashboard
                  devices={canvasDevices}
                  areas={navigationAreas}
                  snapshot={snapshot}
                  selectedAreaId={selectedAreaId}
                  onAreaSelect={handleAreaFilterSelect}
                  onOpenMap={openCanvasView}
                  loading={canvasTopologyLoading}
                  onOpenMonitoring={onOpenMonitoring}
                  monitoringAccess={monitoringAccess}
                />
              </Suspense>
            </ErrorBoundary>
          </div>
        )}
        {canViewMonitoring && activeView === 'monitoring' && (
          <div
            {...viewLayerStateProps(activeView === 'monitoring')}
            className={viewLayerClass(activeView === 'monitoring', 'overflow-hidden')}
          >
            <ErrorBoundary label="Monitoring" resetKey={activeView}>
              <Suspense fallback={<ViewLoadingFallback label="Monitoring" />}>
                <MonitoringWorkspace
                  devices={canvasDevices}
                  areas={navigationAreas}
                  savedMaps={canvasMaps}
                  selectedAreaId={selectedAreaId}
                  selectedMapId={selectedMapId}
                  initialTarget={monitoringTarget}
                />
              </Suspense>
            </ErrorBoundary>
          </div>
        )}
        {canViewAdmin && activeView === 'admin' && (
          <div
            {...viewLayerStateProps(activeView === 'admin')}
            className={viewLayerClass(activeView === 'admin', 'overflow-y-auto')}
          >
            <ErrorBoundary label="Admin" resetKey={activeView}>
              <Suspense fallback={<ViewLoadingFallback label="Admin" />}>
                <AdminDashboard
                  visible={activeView === 'admin'}
                  onOpenMap={handleOpenMap}
                  {...(onOpenMonitoring ? { onOpenMonitoring } : {})}
                />
              </Suspense>
            </ErrorBoundary>
          </div>
        )}
        {canOpenUserSettings && activeView === 'settings' && (
          <div
            {...viewLayerStateProps(activeView === 'settings')}
            className={viewLayerClass(activeView === 'settings', 'overflow-y-auto')}
          >
            <ErrorBoundary label="Settings" resetKey={activeView}>
              <Suspense fallback={<ViewLoadingFallback label="Settings" />}>
                <UserSettingsPage />
              </Suspense>
            </ErrorBoundary>
          </div>
        )}
      </main>
      {createMapDialogOpen && (
        <ErrorBoundary label="Create map dialog" onReset={handleCloseCreateMapDialog}>
          <Suspense fallback={null}>
            <CreateMapDialog
              open={createMapDialogOpen}
              sourceArea={createMapSourceArea}
              submitting={createMapLoading}
              error={mapDialogError}
              onCreate={handleCreateMap}
              onClose={handleCloseCreateMapDialog}
            />
          </Suspense>
        </ErrorBoundary>
      )}
      {duplicateMapSource !== null && (
        <ErrorBoundary label="Duplicate map dialog" onReset={handleCloseDuplicateMapDialog}>
          <Suspense fallback={null}>
            <DuplicateMapDialog
              open
              sourceMap={duplicateMapSource}
              submitting={duplicateMapLoading}
              error={mapDialogError}
              onDuplicate={handleDuplicateMapSubmit}
              onClose={handleCloseDuplicateMapDialog}
            />
          </Suspense>
        </ErrorBoundary>
      )}
      {renameMapSource !== null && (
        <ErrorBoundary label="Rename map dialog" onReset={handleCloseRenameMapDialog}>
          <Suspense fallback={null}>
            <RenameMapDialog
              open
              map={renameMapSource}
              submitting={renameMapLoading}
              error={mapDialogError}
              onRename={handleRenameMapSubmit}
              onClose={handleCloseRenameMapDialog}
            />
          </Suspense>
        </ErrorBoundary>
      )}
      {deleteMapSource !== null && (
        <ErrorBoundary label="Delete map dialog" onReset={handleCloseDeleteMapDialog}>
          <Suspense fallback={null}>
            <DeleteMapDialog
              open
              map={deleteMapSource}
              submitting={deleteMapLoading}
              error={mapDialogError}
              onDelete={handleDeleteMapConfirm}
              onClose={handleCloseDeleteMapDialog}
            />
          </Suspense>
        </ErrorBoundary>
      )}
      <EncryptionKeyOnboardingModal
        enabled={canViewAdmin && hasPermission('backups:read') && hasPermission('backups:update')}
      />
      {logoutError && (
        <div
          role="alert"
          className="fixed bottom-4 right-4 z-50 flex max-w-md items-center gap-3 rounded-lg border border-status-down/40 bg-surface px-4 py-3 text-sm text-on-bg shadow-panel"
        >
          <span className="flex-1 text-status-down">{logoutError}</span>
          <button
            type="button"
            aria-label="Dismiss logout error"
            onClick={handleDismissLogoutError}
            className="rounded-md px-2 py-1 text-xs font-medium text-on-bg-secondary transition-colors hover:bg-surface-container hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
          >
            Dismiss
          </button>
        </div>
      )}
    </div>
  );
}

export default App;
