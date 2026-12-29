/**
 * Exercises use canvas data topology canvas behavior so refactors preserve the documented contract.
 */
import { act, renderHook } from '@testing-library/react';
import type { ReactFlowInstance, SnapGrid } from '@xyflow/react';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import {
  type CanvasTopologyFetchResult,
  createLink,
  fetchCanvasBootstrap,
  fetchCanvasMapBootstrap,
  fetchCanvasMapTopology,
  fetchCanvasTopology,
  fetchDevices,
  fetchGrafanaDashboardConfig,
  fetchLinks,
  fetchSettings,
} from '../../api/client';
import {
  getCanvasRuntimeBootstrap,
  resetCanvasRuntimeBootstrap,
} from '../../hooks/canvasRuntimeBootstrap';
import { computeForceLayout } from '../../hooks/useAutoLayout';
import { mockDevice, mockLink } from '../../test/canvasFixtures';
import type { Area, Device, LinkRoute } from '../../types/api';
import type { PrometheusStatusPayload, SnapshotPayload } from '../../types/metrics';
import type { DeviceNode } from '../DeviceCard';
import type { LinkEdgeType } from '../LinkEdge';
import { exportCanvasDiagnostics, resetCanvasDiagnostics } from './canvasDiagnostics';
import {
  defaultPollingIntervalMs,
  manualEdgeMigrationStorageKey,
  manualEdgeStorageKey,
} from './canvasHelpers';
import type { CanvasMeasurementRecord } from './canvasInstrumentation';
import { buildTopologyEdges } from './edgeBuilder';
import { manualEdgeMigrationMaxAttempts } from './manualEdgeMigration';
import type { ScreenRect } from './newNodePlacement';
import { useCanvasData } from './useCanvasData';

vi.mock('../../api/client', () => ({
  fetchCanvasBootstrap: vi.fn(),
  fetchCanvasMapBootstrap: vi.fn(),
  fetchCanvasMapTopology: vi.fn(),
  fetchCanvasTopology: vi.fn(),
  fetchDevices: vi.fn(),
  fetchGrafanaDashboardConfig: vi.fn(),
  fetchLinks: vi.fn(),
  fetchSettings: vi.fn(),
  createLink: vi.fn(),
}));

const manualEdgeMigrationOrchestratorControl = vi.hoisted(() => ({
  runOverride: null as null | (() => Promise<{ status: 'not-run'; appliedCount: 0 }>),
}));

vi.mock('./manualEdgeMigrationOrchestrator', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./manualEdgeMigrationOrchestrator')>();
  return {
    ...actual,
    runDefaultMapManualEdgeMigrationForTopologyLoad: (
      options: Parameters<typeof actual.runDefaultMapManualEdgeMigrationForTopologyLoad>[0],
    ) => {
      const override = manualEdgeMigrationOrchestratorControl.runOverride;
      return override
        ? override()
        : actual.runDefaultMapManualEdgeMigrationForTopologyLoad(options);
    },
  };
});

const positionMocks = vi.hoisted(() => {
  const fetchPositions = vi.fn();
  const savePositions = vi.fn();
  const savePositionsImmediately = vi.fn();
  return {
    fetchPositions,
    savePositions,
    savePositionsImmediately,
    usePositions: vi.fn((_mapId: string | null) => ({
      fetchPositions,
      savePositions,
      savePositionsImmediately,
    })),
  };
});

vi.mock('../../hooks/usePositions', () => ({
  usePositions: positionMocks.usePositions,
}));

vi.mock('../../hooks/useAutoLayout', () => ({
  computeForceLayout: vi.fn(() => new Map([['dev-1', { x: 120, y: 180 }]])),
}));

vi.mock('./edgeBuilder', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./edgeBuilder')>();
  return {
    ...actual,
    alertStatusForLink: vi.fn(() => 'normal'),
    alertStatusForLinkIndexed: vi.fn(() => 'normal'),
    buildLinkAlertsByDeviceMap: vi.fn(() => new Map()),
    buildEdgeData: vi.fn((link, _devicesById, existingData, onContextMenu) => ({
      link,
      ...existingData,
      onContextMenu,
    })),
    buildTopologyEdges: vi.fn(() => []),
    preferVisibleLinks: vi.fn((links) => links),
  };
});

function mockArea(overrides: Partial<Area> = {}): Area {
  return {
    id: 'area-1',
    name: 'Backbone',
    description: 'Core',
    color: '#00E676',
    device_count: 1,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  };
}

function mockSnapshot(overrides: Partial<SnapshotPayload> = {}): SnapshotPayload {
  return {
    devices: {
      'dev-1': {
        device_id: 'dev-1',
        operational_status: 'up',
        reachability: 'up',
        health: 'warning',
        freshness: 'fresh',
        primary_reason: 'ok',
        metrics_status: 'available',
        metrics_reason: 'ok',
        alert_status: 'normal',
        firing_alert_count: 0,
        last_collected_at: '2026-04-13T11:59:45Z',
        last_polled_at: '2026-04-13T11:59:45Z',
        expected_poll_interval_seconds: 60,
        cpu_percent: 42,
        mem_percent: 68,
        temp_celsius: null,
        uptime_secs: null,
      },
    },
    links: {},
    ...overrides,
  };
}

function renderUseCanvasData(
  snapshot: SnapshotPayload | null,
  prometheusStatus: PrometheusStatusPayload | null = null,
  options: {
    mapId?: string | null;
    mapName?: string;
    onDevicesChange?: (devices: Device[]) => void;
    onTopologyAreasChange?: (areas: Area[]) => void;
    getCanvasClientRect?: () => ScreenRect | null;
    snapGrid?: SnapGrid | null;
    editMode?: boolean;
    onLinkRouteCommit?: (edgeId: string, route: LinkRoute | null) => void;
    reconcileLinkRouteEdges?: (edges: LinkEdgeType[]) => LinkEdgeType[];
  } = {},
) {
  const canvasRect = { x: 100, y: 60, width: 1000, height: 700 };
  const getCanvasClientRect = options.getCanvasClientRect ?? vi.fn(() => canvasRect);
  const viewport = { x: -250, y: 90, zoom: 0.5 };
  let nodesForGeometry: DeviceNode[] = [];
  const reactFlow = {
    fitView: vi.fn(),
    getViewport: vi.fn(() => viewport),
    getNodes: vi.fn(() => nodesForGeometry),
    flowToScreenPosition: vi.fn(({ x, y }) => ({
      x: canvasRect.x + viewport.x + x * viewport.zoom,
      y: canvasRect.y + viewport.y + y * viewport.zoom,
    })),
    screenToFlowPosition: vi.fn(({ x, y }) => ({
      x: (x - canvasRect.x - viewport.x) / viewport.zoom,
      y: (y - canvasRect.y - viewport.y) / viewport.zoom,
    })),
  } as unknown as ReactFlowInstance<DeviceNode, LinkEdgeType>;
  const openDeviceMenu = vi.fn();
  const openEdgeMenu = vi.fn();

  interface RenderProps {
    currentSnapshot: SnapshotPayload | null;
    currentMapId?: string | null;
    currentMapName?: string;
    currentSnapGrid?: SnapGrid | null;
    currentEditMode?: boolean;
  }

  const rendered = renderHook(
    ({
      currentSnapshot,
      currentMapId = null,
      currentMapName = 'Default',
      currentSnapGrid = options.snapGrid ?? null,
      currentEditMode = options.editMode ?? false,
    }: RenderProps) => {
      const [nodes, setNodes] = useState<DeviceNode[]>([]);
      nodesForGeometry = nodes;
      const [edges, setEdges] = useState<LinkEdgeType[]>([]);

      const hook = useCanvasData({
        mapId: currentMapId,
        mapName: currentMapName,
        snapshot: currentSnapshot,
        reconnecting: false,
        prometheusStatus,
        editMode: currentEditMode,
        openDeviceMenu,
        openEdgeMenu,
        onLinkRouteCommit: options.onLinkRouteCommit,
        reconcileLinkRouteEdges: options.reconcileLinkRouteEdges,
        reactFlow,
        getCanvasClientRect,
        nodes,
        setNodes,
        setEdges,
        snapGrid: currentSnapGrid,
        onDevicesChange: options.onDevicesChange,
        onTopologyAreasChange: options.onTopologyAreasChange,
      });

      return {
        ...hook,
        nodes,
        edges,
        setNodesForTest: setNodes,
        setEdgesForTest: setEdges,
      };
    },
    {
      initialProps: {
        currentSnapshot: snapshot,
        currentMapId: options.mapId ?? null,
        currentMapName: options.mapName ?? 'Default',
        currentSnapGrid: options.snapGrid ?? null,
      } as RenderProps,
    },
  );

  return {
    ...rendered,
    reactFlow,
    canvasRect,
    viewport,
    getCanvasClientRect,
  };
}

function canvasMetrics(): CanvasMeasurementRecord[] {
  return window.__THEIA_CANVAS_METRICS__ ?? [];
}

function storedManualEdgeMigrationState(overrides: Record<string, unknown> = {}) {
  return {
    schema_version: 1,
    status: 'idle',
    attempt_count: 0,
    pending_count: 0,
    applied_count: 0,
    failed_count: 0,
    skipped_count: 0,
    applied_keys: [],
    failed_keys: [],
    ...overrides,
  };
}

function canvasTopologyOkResponse(
  overrides: Partial<Extract<CanvasTopologyFetchResult, { status: 'ok' }>['topology']> = {},
): Extract<CanvasTopologyFetchResult, { status: 'ok' }> {
  return {
    status: 'ok',
    etag: '"canvas-topology-1"',
    topology: {
      schema_version: 1,
      topology_version: 'topo-abc123',
      generated_at: '2026-04-30T12:00:00Z',
      devices: [
        mockDevice(),
        mockDevice({
          id: 'dev-2',
          hostname: 'router-02',
          ip: '10.0.0.2',
          sys_name: 'router-02',
        }),
      ],
      links: [],
      positions: {},
      areas: [],
      capabilities: {
        supports_topology_delta: false,
        supports_position_revision: false,
        supports_area_filtering: true,
      },
      settings: { layout: { version: 1 } },
      ...overrides,
    },
  };
}

function canvasBootstrapResponse(
  overrides: Partial<Extract<CanvasTopologyFetchResult, { status: 'ok' }>['topology']> = {},
): { topology: Extract<CanvasTopologyFetchResult, { status: 'ok' }>['topology'] } {
  return { topology: canvasTopologyOkResponse(overrides).topology };
}

function deferred<T>() {
  let resolve!: (value: T | PromiseLike<T>) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((promiseResolve, promiseReject) => {
    resolve = promiseResolve;
    reject = promiseReject;
  });
  return { promise, resolve, reject };
}

describe('useCanvasData', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(buildTopologyEdges).mockReset().mockReturnValue([]);
    manualEdgeMigrationOrchestratorControl.runOverride = null;
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-04-13T12:00:00Z'));
    positionMocks.usePositions.mockImplementation((_mapId: string | null) => ({
      fetchPositions: positionMocks.fetchPositions,
      savePositions: positionMocks.savePositions,
      savePositionsImmediately: positionMocks.savePositionsImmediately,
    }));
    positionMocks.fetchPositions.mockResolvedValue(new Map());
    positionMocks.savePositionsImmediately.mockResolvedValue(true);
    vi.mocked(fetchCanvasBootstrap).mockRejectedValue({ status: 404 });
    vi.mocked(fetchCanvasMapBootstrap).mockRejectedValue({ status: 404 });
    vi.mocked(fetchCanvasMapTopology).mockRejectedValue({ status: 404 });
    vi.mocked(fetchCanvasTopology).mockRejectedValue({ status: 404 });
    vi.mocked(fetchDevices).mockResolvedValue([mockDevice()]);
    vi.mocked(fetchLinks).mockResolvedValue([]);
    vi.mocked(fetchSettings).mockResolvedValue({});
    vi.mocked(fetchGrafanaDashboardConfig).mockResolvedValue({
      profiles: [],
      default_profile_id: '',
      device_overrides: {},
    });
    vi.mocked(createLink).mockResolvedValue(undefined as never);
    vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
      callback(0);
      return 1;
    });
    vi.stubGlobal('cancelAnimationFrame', vi.fn());
    window.__THEIA_CANVAS_METRICS__ = [];
    resetCanvasDiagnostics();
    resetCanvasRuntimeBootstrap();
    window.localStorage.clear();
  });

  afterEach(() => {
    manualEdgeMigrationOrchestratorControl.runOverride = null;
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it.each([false, true])(
    'keeps current edit mode and edge selection when a refresh started with editMode=%s',
    async (initialEditMode) => {
      const route: LinkRoute = { version: 1, waypoints: [{ x: 30, y: 40 }] };
      const topology = { links: [mockLink()], link_routes: { 'link-1': route } };
      vi.mocked(buildTopologyEdges).mockImplementation((links, _devices, _nodes, data) =>
        links.map((link) => ({
          id: link.id,
          source: link.source_device_id,
          target: link.target_device_id,
          data: data?.get(link.id),
        })),
      );
      vi.mocked(fetchCanvasMapBootstrap).mockResolvedValueOnce(canvasBootstrapResponse(topology));
      const { result, rerender } = renderUseCanvasData(null, null, {
        mapId: 'map-a',
        editMode: initialEditMode,
        onLinkRouteCommit: vi.fn(),
      });
      await act(async () => {
        await Promise.resolve();
        await Promise.resolve();
      });
      const refresh = deferred<CanvasTopologyFetchResult>();
      vi.mocked(fetchCanvasMapTopology).mockReturnValueOnce(refresh.promise);
      let refreshComplete!: Promise<unknown>;
      await act(async () => {
        refreshComplete = result.current.loadTopology(true);
        await Promise.resolve();
      });
      rerender({ currentSnapshot: null, currentMapId: 'map-a', currentEditMode: !initialEditMode });
      act(() =>
        result.current.setEdgesForTest((edges) =>
          edges.map((edge) => ({ ...edge, selected: true })),
        ),
      );
      await act(async () => {
        refresh.resolve(canvasTopologyOkResponse(topology));
        await refreshComplete;
      });
      expect(result.current.edges[0]?.selected).toBe(true);
      expect(result.current.edges[0]?.data?.routeEditable).toBe(!initialEditMode);
      expect(result.current.edges[0]?.data?.route).toEqual(route);
    },
  );

  it('clears previous-map edge selection when the same link appears in another map', async () => {
    const topology = { links: [mockLink()] };
    vi.mocked(buildTopologyEdges).mockImplementation((links) =>
      links.map((link) => ({
        id: link.id,
        source: link.source_device_id,
        target: link.target_device_id,
      })),
    );
    vi.mocked(fetchCanvasMapBootstrap).mockResolvedValue(canvasBootstrapResponse(topology));
    vi.mocked(fetchCanvasMapTopology).mockResolvedValue(canvasTopologyOkResponse(topology));
    const { result, rerender } = renderUseCanvasData(null, null, { mapId: 'map-a' });
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    act(() =>
      result.current.setEdgesForTest((edges) => edges.map((edge) => ({ ...edge, selected: true }))),
    );
    rerender({ currentSnapshot: null, currentMapId: 'map-b' });
    await act(async () => {
      await result.current.loadTopology(true);
    });
    expect(result.current.renderedMapKey).toBe('map:map-b');
    expect(result.current.edges[0]?.id).toBe('link-1');
    expect(result.current.edges[0]?.selected).not.toBe(true);
  });

  it('uses default bootstrap when mapId is null', async () => {
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(canvasBootstrapResponse());

    renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(positionMocks.usePositions).toHaveBeenCalledWith(null, { trackState: false });
    expect(fetchCanvasBootstrap).toHaveBeenCalledWith({
      force: false,
      signal: expect.any(AbortSignal),
    });
    expect(fetchCanvasMapBootstrap).not.toHaveBeenCalled();
  });

  it('clears initial loading when a silent refresh supersedes the bootstrap request', async () => {
    const initialBootstrap = deferred<ReturnType<typeof canvasBootstrapResponse>>();
    vi.mocked(fetchCanvasBootstrap).mockReturnValueOnce(initialBootstrap.promise);
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(canvasTopologyOkResponse());
    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
    });
    expect(result.current.loading).toBe(true);

    await act(async () => {
      expect(await result.current.loadTopology(true)).toBe('applied');
    });
    expect(result.current.loading).toBe(false);
    const refreshedNodeIds = result.current.nodes.map((node) => node.id);

    await act(async () => {
      initialBootstrap.resolve(canvasBootstrapResponse({ devices: [] }));
      await initialBootstrap.promise;
    });
    expect(result.current.loading).toBe(false);
    expect(result.current.nodes.map((node) => node.id)).toEqual(refreshedNodeIds);
  });

  it('uses saved map bootstrap on initial load when mapId is set', async () => {
    vi.mocked(fetchCanvasMapBootstrap).mockResolvedValueOnce(canvasBootstrapResponse());

    renderUseCanvasData(null, null, { mapId: 'map-1', mapName: 'Core Map' });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(positionMocks.usePositions).toHaveBeenCalledWith('map-1', { trackState: false });
    expect(fetchCanvasMapBootstrap).toHaveBeenCalledWith('map-1', {
      force: false,
      signal: expect.any(AbortSignal),
    });
    expect(fetchCanvasBootstrap).not.toHaveBeenCalled();
  });

  it('threads loaded saved routes and the commit callback into edge composition', async () => {
    const link = mockLink();
    const route = { version: 1 as const, waypoints: [{ x: 12.5, y: -8 }] };
    const onLinkRouteCommit = vi.fn();
    vi.mocked(fetchCanvasMapBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        links: [link],
        link_routes: { 'link-1': route },
      }),
    );

    renderUseCanvasData(null, null, {
      mapId: 'map-1',
      mapName: 'Core Map',
      editMode: true,
      onLinkRouteCommit,
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    const edgeBuildCalls = vi.mocked(buildTopologyEdges).mock.calls;
    const edgeDataById = edgeBuildCalls[edgeBuildCalls.length - 1]?.[3];
    expect(edgeDataById?.get('link-1')).toMatchObject({
      route,
      routeEditable: true,
      onRouteCommit: onLinkRouteCommit,
    });
  });

  it('reconciles composed refresh edges before replacing canonical edge state', async () => {
    const staleEdge = {
      id: 'link-1',
      source: 'dev-1',
      target: 'dev-2',
      data: { route: { version: 1 as const, waypoints: [{ x: 10, y: 20 }] } },
    } as LinkEdgeType;
    const reconciledEdge = {
      ...staleEdge,
      data: { route: { version: 1 as const, waypoints: [{ x: 70, y: 80 }] } },
    } as LinkEdgeType;
    const reconcileLinkRouteEdges = vi.fn(() => [reconciledEdge]);
    vi.mocked(buildTopologyEdges).mockReturnValueOnce([staleEdge]);
    vi.mocked(fetchCanvasMapBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({ links: [mockLink()] }),
    );

    const { result } = renderUseCanvasData(null, null, {
      mapId: 'map-1',
      mapName: 'Core Map',
      reconcileLinkRouteEdges,
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(reconcileLinkRouteEdges).toHaveBeenCalledWith([staleEdge]);
    expect(result.current.edges).toEqual([reconciledEdge]);
  });

  it.each([
    { label: 'default canvas', mapId: null },
    { label: 'saved map', mapId: 'map-1' },
  ])(
    'ignores protocol-v2 stream recovery events on $label without structural fetches or notices',
    async ({ mapId }) => {
      const onTopologyAreasChange = vi.fn();
      const bootstrap = canvasBootstrapResponse({
        runtime_stream_id: 'runtime-stream-1',
        runtime_version: 7,
        runtime_identity: 'rt-sha256:initial',
        runtime_snapshot: mockSnapshot(),
      });
      if (mapId === null) {
        vi.mocked(fetchCanvasBootstrap).mockResolvedValue(bootstrap);
      } else {
        vi.mocked(fetchCanvasMapBootstrap).mockResolvedValue(bootstrap);
      }
      const { result } = renderUseCanvasData(null, null, {
        mapId,
        mapName: mapId === null ? 'Default' : 'Saved Map',
        onTopologyAreasChange,
      });

      await act(async () => {
        for (let turn = 0; turn < 6; turn += 1) {
          await Promise.resolve();
        }
      });

      vi.mocked(fetchCanvasBootstrap).mockClear();
      vi.mocked(fetchCanvasMapBootstrap).mockClear();
      vi.mocked(fetchCanvasTopology).mockClear();
      vi.mocked(fetchCanvasMapTopology).mockClear();
      vi.mocked(fetchDevices).mockClear();
      vi.mocked(fetchLinks).mockClear();
      vi.mocked(fetchSettings).mockClear();
      vi.mocked(fetchGrafanaDashboardConfig).mockClear();
      positionMocks.fetchPositions.mockClear();
      positionMocks.savePositions.mockClear();
      onTopologyAreasChange.mockClear();

      await act(async () => {
        window.dispatchEvent(
          new CustomEvent('backend-resync-required', { detail: { strategy: 'stream' } }),
        );
        await vi.advanceTimersByTimeAsync(250);
        for (let turn = 0; turn < 6; turn += 1) {
          await Promise.resolve();
        }
      });

      expect(fetchCanvasBootstrap).not.toHaveBeenCalled();
      expect(fetchCanvasMapBootstrap).not.toHaveBeenCalled();
      expect(fetchCanvasTopology).not.toHaveBeenCalled();
      expect(fetchCanvasMapTopology).not.toHaveBeenCalled();
      expect(fetchDevices).not.toHaveBeenCalled();
      expect(fetchLinks).not.toHaveBeenCalled();
      expect(positionMocks.fetchPositions).not.toHaveBeenCalled();
      expect(positionMocks.savePositions).not.toHaveBeenCalled();
      expect(fetchSettings).not.toHaveBeenCalled();
      expect(fetchGrafanaDashboardConfig).not.toHaveBeenCalled();
      expect(onTopologyAreasChange).not.toHaveBeenCalled();
      expect(result.current.topologyRecoveryNotice).toBeNull();
    },
  );

  it('continues to revalidate structure for topology changes and reconnects', async () => {
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(canvasBootstrapResponse());
    vi.mocked(fetchCanvasTopology)
      .mockResolvedValueOnce({ status: 'not-modified', etag: '"topo-abc123"' })
      .mockResolvedValueOnce({ status: 'not-modified', etag: '"topo-abc123"' });
    renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    vi.mocked(fetchCanvasTopology).mockClear();

    await act(async () => {
      window.dispatchEvent(new Event('topology-changed'));
      await vi.advanceTimersByTimeAsync(250);
      await Promise.resolve();
    });

    expect(fetchCanvasTopology).toHaveBeenCalledTimes(1);

    await act(async () => {
      window.dispatchEvent(new Event('backend-reconnected'));
      await vi.advanceTimersByTimeAsync(250);
      await Promise.resolve();
    });

    expect(fetchCanvasTopology).toHaveBeenCalledTimes(2);
  });

  it('runs one merged structural follow-up after the active refresh settles', async () => {
    const activeRefresh = deferred<CanvasTopologyFetchResult>();
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(canvasBootstrapResponse());
    vi.mocked(fetchCanvasTopology)
      .mockReturnValueOnce(activeRefresh.promise)
      .mockResolvedValueOnce({ status: 'not-modified', etag: '"topo-abc123"' });
    renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    await act(async () => {
      window.dispatchEvent(new Event('backend-reconnected'));
      await vi.advanceTimersByTimeAsync(250);
      await Promise.resolve();
    });

    expect(fetchCanvasTopology).toHaveBeenCalledTimes(1);

    await act(async () => {
      window.dispatchEvent(new Event('topology-changed'));
      window.dispatchEvent(new Event('backend-reconnected'));
      await vi.advanceTimersByTimeAsync(250);
    });

    expect(fetchCanvasTopology).toHaveBeenCalledTimes(1);

    await act(async () => {
      activeRefresh.resolve({ status: 'not-modified', etag: '"topo-abc123"' });
      await activeRefresh.promise;
      for (let turn = 0; turn < 4; turn += 1) {
        await Promise.resolve();
      }
    });

    expect(fetchCanvasTopology).toHaveBeenCalledTimes(2);
  });

  it('publishes topology areas from the active map load', async () => {
    const onTopologyAreasChange = vi.fn();
    const mapArea = mockArea({ id: 'map-area-1', name: 'Map Local Area' });
    vi.mocked(fetchCanvasMapBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({ areas: [mapArea] }),
    );

    const { result } = renderUseCanvasData(null, null, {
      mapId: 'map-1',
      mapName: 'Core Map',
      onTopologyAreasChange,
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.topologyAreas).toEqual([mapArea]);
    expect(onTopologyAreasChange).toHaveBeenCalledWith([mapArea]);
  });

  it('uses saved map topology on silent refresh when mapId is set', async () => {
    vi.mocked(fetchCanvasMapBootstrap).mockResolvedValueOnce(canvasBootstrapResponse());
    vi.mocked(fetchCanvasMapTopology).mockResolvedValueOnce({
      status: 'not-modified',
      etag: '"topo-abc123"',
    });
    const { result } = renderUseCanvasData(null, null, {
      mapId: 'map-1',
      mapName: 'Core Map',
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    const edgeBuildCallsAfterBootstrap = vi.mocked(buildTopologyEdges).mock.calls.length;

    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(fetchCanvasMapTopology).toHaveBeenCalledWith(
      'map-1',
      '"topo-abc123"',
      expect.any(AbortSignal),
    );
    expect(fetchCanvasTopology).not.toHaveBeenCalled();
    expect(buildTopologyEdges).toHaveBeenCalledTimes(edgeBuildCallsAfterBootstrap);
  });

  it('reuses composed topology when repeated forced bootstraps return the same canvas input', async () => {
    vi.mocked(fetchCanvasBootstrap).mockImplementation(() =>
      Promise.resolve(
        canvasBootstrapResponse({
          runtime_version: 3,
          runtime_identity: 'rt-sha256:stable',
          runtime_snapshot: mockSnapshot(),
        }),
      ),
    );
    renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    const edgeBuildCallsAfterInitialLoad = vi.mocked(buildTopologyEdges).mock.calls.length;

    await act(async () => {
      window.dispatchEvent(new Event('backend-resync-required'));
      vi.advanceTimersByTime(250);
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasBootstrap).toHaveBeenCalledTimes(2);

    const edgeBuildCallsAfterFirstResync = vi.mocked(buildTopologyEdges).mock.calls.length;
    expect(edgeBuildCallsAfterFirstResync).toBeGreaterThanOrEqual(edgeBuildCallsAfterInitialLoad);

    await act(async () => {
      window.dispatchEvent(new Event('backend-resync-required'));
      vi.advanceTimersByTime(250);
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasBootstrap).toHaveBeenCalledTimes(3);
    expect(buildTopologyEdges).toHaveBeenCalledTimes(edgeBuildCallsAfterFirstResync);
  });

  it('treats a saved map id matching the old internal default key as distinct from the default canvas', async () => {
    const defaultDevice = mockDevice({
      id: 'default-dev',
      hostname: 'default-router',
      ip: '10.0.0.10',
      sys_name: 'default-router',
    });
    const savedMapDevice = mockDevice({
      id: 'saved-default-dev',
      hostname: 'saved-default-router',
      ip: '10.0.0.20',
      sys_name: 'saved-default-router',
    });
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        devices: [defaultDevice],
        topology_version: 'topo-default-bootstrap',
      }),
    );
    vi.mocked(fetchCanvasMapTopology).mockImplementation((requestedMapId: string) => {
      if (requestedMapId === '__default__') {
        return Promise.resolve(
          canvasTopologyOkResponse({
            devices: [savedMapDevice],
            topology_version: 'topo-saved-default-id',
          }),
        );
      }
      return Promise.reject(new Error(`Unexpected map id ${requestedMapId}`));
    });

    const { result, rerender } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes.map((node) => node.id)).toEqual(['default-dev']);

    rerender({
      currentSnapshot: null,
      currentMapId: '__default__',
      currentMapName: 'Saved Default',
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasMapTopology).toHaveBeenCalledWith(
      '__default__',
      undefined,
      expect.any(AbortSignal),
    );
    expect(result.current.nodes.map((node) => node.id)).toEqual(['saved-default-dev']);
  });

  it('skips legacy manual edge migration for saved maps and retains localStorage', async () => {
    const storedEdges = [{ id: 'edge-1', source: 'dev-1', target: 'dev-2' }];
    window.localStorage.setItem(manualEdgeStorageKey, JSON.stringify(storedEdges));
    vi.mocked(fetchCanvasMapBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        devices: [
          mockDevice(),
          mockDevice({
            id: 'dev-2',
            hostname: 'router-02',
            ip: '10.0.0.2',
            sys_name: 'router-02',
          }),
        ],
      }),
    );

    renderUseCanvasData(null, null, { mapId: 'map-1', mapName: 'Core Map' });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(createLink).not.toHaveBeenCalled();
    expect(window.localStorage.getItem(manualEdgeStorageKey)).toBe(JSON.stringify(storedEdges));
    expect(exportCanvasDiagnostics().events).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          event: 'manual_edges.migration.skipped_saved_map',
          metadata: expect.objectContaining({ mapId: 'map-1' }),
        }),
      ]),
    );
  });

  it('keeps cached topology ETags scoped by map key', async () => {
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(canvasBootstrapResponse());
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce({
      ...canvasTopologyOkResponse({ topology_version: 'topo-default' }),
      etag: '"default-etag"',
    });
    vi.mocked(fetchCanvasMapTopology)
      .mockResolvedValueOnce({
        ...canvasTopologyOkResponse({
          topology_version: 'topo-map-1',
        }),
        etag: '"map-etag"',
      })
      .mockResolvedValueOnce({
        status: 'not-modified',
        etag: '"map-etag"',
      });
    const { result, rerender } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    await act(async () => {
      await result.current.loadTopology(true);
    });

    rerender({
      currentSnapshot: null,
      currentMapId: 'map-1',
      currentMapName: 'Core Map',
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(fetchCanvasTopology).toHaveBeenCalledWith('"topo-abc123"', expect.any(AbortSignal));
    expect(fetchCanvasMapTopology).toHaveBeenNthCalledWith(
      1,
      'map-1',
      undefined,
      expect.any(AbortSignal),
    );
    expect(fetchCanvasMapTopology).toHaveBeenNthCalledWith(
      2,
      'map-1',
      '"map-etag"',
      expect.any(AbortSignal),
    );
  });

  it('does not reuse a cached ETag when switching back to a map whose nodes are not rendered', async () => {
    const defaultDevice = mockDevice({
      id: 'default-dev',
      hostname: 'default-router',
      ip: '10.0.0.10',
      sys_name: 'default-router',
    });
    const mapDevice = mockDevice({
      id: 'map-dev',
      hostname: 'map-router',
      ip: '10.0.0.20',
      sys_name: 'map-router',
    });

    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        devices: [defaultDevice],
        topology_version: 'topo-default-bootstrap',
      }),
    );
    vi.mocked(fetchCanvasTopology).mockImplementation((etag?: string) => {
      if (etag === '"default-etag"') {
        return Promise.resolve({
          status: 'not-modified',
          etag: '"default-etag"',
        });
      }

      return Promise.resolve({
        ...canvasTopologyOkResponse({
          devices: [defaultDevice],
          topology_version: 'topo-default',
        }),
        etag: '"default-etag"',
      });
    });
    vi.mocked(fetchCanvasMapTopology).mockResolvedValue({
      ...canvasTopologyOkResponse({
        devices: [mapDevice],
        topology_version: 'topo-map-1',
      }),
      etag: '"map-etag"',
    });

    const { result, rerender } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    await act(async () => {
      await result.current.loadTopology(true);
    });

    rerender({
      currentSnapshot: null,
      currentMapId: 'map-1',
      currentMapName: 'Core Map',
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes.map((node) => node.id)).toEqual(['map-dev']);

    rerender({
      currentSnapshot: null,
      currentMapId: null,
      currentMapName: 'Default',
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasTopology).toHaveBeenLastCalledWith(undefined, expect.any(AbortSignal));
    expect(result.current.nodes.map((node) => node.id)).toEqual(['default-dev']);
  });

  it('ignores stale topology loads that resolve after the active map changes', async () => {
    const defaultLoad = deferred<ReturnType<typeof canvasBootstrapResponse>>();
    const defaultDevice = mockDevice({
      id: 'default-dev',
      hostname: 'default-router',
      ip: '10.0.0.10',
      sys_name: 'default-router',
    });
    const mapDevice = mockDevice({
      id: 'map-dev',
      hostname: 'map-router',
      ip: '10.0.0.20',
      sys_name: 'map-router',
    });
    vi.mocked(fetchCanvasBootstrap).mockReturnValueOnce(defaultLoad.promise);
    vi.mocked(fetchCanvasMapTopology).mockResolvedValueOnce({
      ...canvasTopologyOkResponse({
        devices: [mapDevice],
        topology_version: 'topo-map-1',
      }),
      etag: '"map-etag"',
    });

    const { result, rerender } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
    });

    rerender({
      currentSnapshot: null,
      currentMapId: 'map-1',
      currentMapName: 'Core Map',
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes.map((node) => node.id)).toEqual(['map-dev']);

    await act(async () => {
      defaultLoad.resolve(
        canvasBootstrapResponse({
          devices: [defaultDevice],
          topology_version: 'topo-default',
        }),
      );
      await defaultLoad.promise;
      await Promise.resolve();
    });

    expect(result.current.devices.map((device) => device.id)).toEqual(['map-dev']);
    expect(result.current.nodes.map((node) => node.id)).toEqual(['map-dev']);
    expect(exportCanvasDiagnostics().diagnostics.topology).toMatchObject({
      topologyVersion: 'topo-map-1',
      lastTopologyLoadStatus: 'success',
    });
  });

  it('loads saved-map topology when the map id changes', async () => {
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(canvasBootstrapResponse());
    vi.mocked(fetchCanvasMapTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        topology_version: 'topo-map-1',
      }),
    );
    const { rerender } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    rerender({
      currentSnapshot: null,
      currentMapId: 'map-1',
      currentMapName: 'Core Map',
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasMapTopology).toHaveBeenCalledWith(
      'map-1',
      undefined,
      expect.any(AbortSignal),
    );
  });

  it('does not reload topology when only the map name changes', async () => {
    vi.mocked(fetchCanvasMapBootstrap).mockResolvedValueOnce(canvasBootstrapResponse());
    const { rerender } = renderUseCanvasData(null, null, {
      mapId: 'map-1',
      mapName: 'Core Map',
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    vi.mocked(fetchCanvasMapBootstrap).mockClear();
    vi.mocked(fetchCanvasMapTopology).mockClear();

    rerender({
      currentSnapshot: null,
      currentMapId: 'map-1',
      currentMapName: 'Renamed Core Map',
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasMapBootstrap).not.toHaveBeenCalled();
    expect(fetchCanvasMapTopology).not.toHaveBeenCalled();
  });

  it('emits saved-map manual edge migration skip diagnostics once per pending payload', async () => {
    const storedEdges = [{ id: 'edge-1', source: 'dev-1', target: 'dev-2' }];
    window.localStorage.setItem(manualEdgeStorageKey, JSON.stringify(storedEdges));
    vi.mocked(fetchCanvasMapBootstrap).mockResolvedValueOnce(canvasBootstrapResponse());
    vi.mocked(fetchCanvasMapTopology).mockResolvedValue(canvasTopologyOkResponse());

    const { result } = renderUseCanvasData(null, null, {
      mapId: 'map-1',
      mapName: 'Core Map',
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    await act(async () => {
      await result.current.loadTopology(true);
      await result.current.loadTopology(true);
    });

    const skippedEvents = exportCanvasDiagnostics().events.filter(
      (event) => event.event === 'manual_edges.migration.skipped_saved_map',
    );
    expect(skippedEvents).toHaveLength(1);
    expect(skippedEvents[0]).toMatchObject({
      metadata: expect.objectContaining({
        reason: 'initial_load',
        silent: false,
        mapId: 'map-1',
        mapName: 'Core Map',
      }),
    });
  });

  it('keeps current node positions owned by their rendered map during map switches', async () => {
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        devices: [mockDevice()],
        positions: {
          'dev-1': {
            device_id: 'dev-1',
            x: 10,
            y: 20,
            pinned: true,
          },
        },
      }),
    );

    const { result, rerender } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes).toHaveLength(1);
    expect(result.current.nodes[0].position).toEqual({ x: 10, y: 20 });

    positionMocks.savePositions.mockClear();
    vi.mocked(fetchCanvasMapTopology).mockResolvedValueOnce({
      ...canvasTopologyOkResponse({
        devices: [mockDevice()],
        topology_version: 'topo-map-positions',
        positions: {
          'dev-1': {
            device_id: 'dev-1',
            x: 300,
            y: 400,
            pinned: true,
          },
        },
      }),
      etag: '"map-position-etag"',
    });

    rerender({
      currentSnapshot: null,
      currentMapId: 'map-1',
      currentMapName: 'Core Map',
    });

    expect(result.current.nodes[0].position).toEqual({ x: 10, y: 20 });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasMapTopology).toHaveBeenCalledWith(
      'map-1',
      undefined,
      expect.any(AbortSignal),
    );
    expect(result.current.nodes).toHaveLength(1);
    expect(result.current.nodes[0].position).toEqual({ x: 300, y: 400 });
    expect(positionMocks.savePositions).not.toHaveBeenCalled();
  });

  it('loads off-grid saved positions verbatim when snapping is enabled', async () => {
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        devices: [mockDevice()],
        positions: {
          'dev-1': { device_id: 'dev-1', x: 44, y: 46, pinned: true },
        },
      }),
    );

    const { result } = renderUseCanvasData(null, null, { snapGrid: [30, 30] });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes[0]?.position).toEqual({ x: 44, y: 46 });
    expect(positionMocks.savePositions).not.toHaveBeenCalled();
  });

  it('fits the view after switching maps even when the target map already has saved positions', async () => {
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        devices: [mockDevice()],
        positions: {
          'dev-1': {
            device_id: 'dev-1',
            x: 10,
            y: 20,
            pinned: true,
          },
        },
      }),
    );

    vi.mocked(fetchCanvasMapTopology).mockResolvedValueOnce({
      ...canvasTopologyOkResponse({
        devices: [mockDevice()],
        topology_version: 'topo-map-fit',
        positions: {
          'dev-1': {
            device_id: 'dev-1',
            x: 300,
            y: 400,
            pinned: true,
          },
        },
      }),
      etag: '"map-fit-etag"',
    });

    const { rerender, reactFlow } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(reactFlow.fitView).toHaveBeenCalledTimes(1);

    rerender({
      currentSnapshot: null,
      currentMapId: 'map-1',
      currentMapName: 'Core Map',
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(reactFlow.fitView).toHaveBeenCalledTimes(2);
    expect(reactFlow.fitView).toHaveBeenLastCalledWith({
      padding: { top: '96px', right: 0.08, bottom: 0.08, left: 0.08 },
      duration: 320,
    });
  });

  it('records topology diagnostics with map metadata', async () => {
    vi.mocked(fetchCanvasMapBootstrap).mockResolvedValueOnce(canvasBootstrapResponse());

    renderUseCanvasData(null, null, { mapId: 'map-1', mapName: 'Core Map' });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(exportCanvasDiagnostics().events).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          event: 'topology.load.started',
          metadata: expect.objectContaining({
            reason: 'initial_load',
            silent: false,
            mapId: 'map-1',
            mapName: 'Core Map',
          }),
        }),
        expect.objectContaining({
          event: 'topology.load.succeeded',
          metadata: expect.objectContaining({
            reason: 'initial_load',
            silent: false,
            mapId: 'map-1',
            mapName: 'Core Map',
          }),
        }),
      ]),
    );
  });

  it('snapshot application keeps overview metadata attached when device status is down', async () => {
    const { result } = renderUseCanvasData(
      mockSnapshot({
        devices: {
          'dev-1': {
            ...mockSnapshot().devices['dev-1'],
            operational_status: 'down',
          },
        },
      }),
    );

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.loading).toBe(false);
    expect(result.current.nodes).toHaveLength(1);
    expect(result.current.nodes[0].data.device.status).toBe('up');
    expect(result.current.nodes[0].data.runtime.status).toBe('down');
    expect(result.current.runtimeSummary).toEqual({
      alertCount: 0,
      prometheusDiagnosticsVisible: false,
    });
    expect(result.current.nodes[0].data.runtime.metrics).toMatchObject({
      health: 'warning',
      last_polled_at: '2026-04-13T11:59:45Z',
      expected_poll_interval_seconds: 60,
    });
  });

  it('records topology load diagnostics from the canvas read model', async () => {
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce({
      status: 'ok',
      etag: '"topo-1"',
      topology: {
        schema_version: 1,
        topology_version: 'topo-1',
        runtime_version: 1,
        generated_at: '2026-04-13T12:00:00Z',
        devices: [mockDevice()],
        links: [],
        positions: {},
        areas: [],
        capabilities: {
          supports_topology_delta: false,
          supports_position_revision: false,
          supports_area_filtering: true,
        },
        settings: { layout: { version: 1 } },
      },
    });

    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.loading).toBe(false);
    expect(exportCanvasDiagnostics().diagnostics.topology).toMatchObject({
      topologyVersion: 'topo-1',
      runtimeVersion: '1',
      schemaVersion: 1,
      lastTopologyLoadReason: 'initial_load',
      lastTopologyLoadStatus: 'success',
    });
    expect(exportCanvasDiagnostics().events.map((event) => event.event)).toEqual(
      expect.arrayContaining(['topology.load.started', 'topology.load.succeeded']),
    );
  });

  it('records failed topology load diagnostics', async () => {
    vi.mocked(fetchDevices).mockRejectedValueOnce(new Error('backend offline'));

    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.error).toContain('backend offline');
    expect(exportCanvasDiagnostics().diagnostics.topology).toMatchObject({
      lastTopologyLoadReason: 'initial_load',
      lastTopologyLoadStatus: 'error',
      lastTopologyLoadError: 'backend offline',
    });
    expect(exportCanvasDiagnostics().events.map((event) => event.event)).toContain(
      'topology.load.failed',
    );
  });

  it('keeps emitted devices static when runtime snapshot overrides persisted status', async () => {
    const onDevicesChange = vi.fn();

    const { result } = renderUseCanvasData(
      mockSnapshot({
        devices: {
          'dev-1': {
            ...mockSnapshot().devices['dev-1'],
            operational_status: 'down',
          },
        },
      }),
      null,
      { onDevicesChange },
    );

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.loading).toBe(false);
    expect(result.current.devices[0]?.status).toBe('up');
    expect(result.current.nodes[0].data.runtime.status).toBe('down');
    expect(onDevicesChange).toHaveBeenLastCalledWith([
      expect.objectContaining({ id: 'dev-1', status: 'up' }),
    ]);
  });

  it('snapshot application keeps no-ip virtual placeholders unmonitored and metric-free', async () => {
    vi.mocked(fetchDevices).mockResolvedValue([
      mockDevice({
        device_type: 'virtual',
        ip: '',
        status: 'down',
        tags: { display_name: 'Internet', virtual_subtype: 'internet' },
      }),
    ]);

    const { result } = renderUseCanvasData(
      mockSnapshot({
        devices: {
          'dev-1': {
            ...mockSnapshot().devices['dev-1'],
            operational_status: 'down',
          },
        },
      }),
    );

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.loading).toBe(false);
    expect(result.current.nodes).toHaveLength(1);
    expect(result.current.nodes[0].data.runtime.monitoringState).toBe('unmonitored');
    expect(result.current.nodes[0].data.runtime.metrics).toBeNull();
  });

  it('does not blank runtime telemetry client-side after a local stale timer expires', async () => {
    const { result } = renderUseCanvasData(mockSnapshot());

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    await act(async () => {
      await vi.advanceTimersByTimeAsync(defaultPollingIntervalMs * 2 + 10_000);
    });

    expect(result.current.nodes).toHaveLength(1);
    expect(result.current.nodes[0].data.runtime.metrics).toMatchObject({
      cpu_percent: 42,
      mem_percent: 68,
      temp_celsius: null,
      uptime_secs: null,
      health: 'warning',
      freshness: 'fresh',
      metrics_status: 'available',
      last_polled_at: '2026-04-13T11:59:45Z',
      expected_poll_interval_seconds: 60,
    });
  });

  it('does not let Prometheus status override normalized runtime status', async () => {
    const { result } = renderUseCanvasData(mockSnapshot(), { enabled: true, available: false });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.loading).toBe(false);
    expect(result.current.nodes).toHaveLength(1);
    expect(result.current.nodes[0].data.device.status).toBe('up');
    expect(result.current.nodes[0].data.runtime.status).toBe('up');
  });

  it('prefers normalized runtime firing alert counts over the raw alert feed', async () => {
    const { result } = renderUseCanvasData(
      mockSnapshot({
        devices: {
          'dev-1': {
            ...mockSnapshot().devices['dev-1'],
            firing_alert_count: 3,
          },
        },
      }),
      null,
    );

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.runtimeSummary).toEqual({
      alertCount: 3,
      prometheusDiagnosticsVisible: false,
    });
  });

  it('falls back to the raw alert feed when runtime snapshot devices are unavailable', async () => {
    const reactFlow = {
      fitView: vi.fn(),
    } as unknown as ReactFlowInstance<DeviceNode, LinkEdgeType>;
    const openDeviceMenu = vi.fn();
    const openEdgeMenu = vi.fn();

    const alerts = [
      {
        device_id: 'dev-1',
        alert_name: 'DeviceDown',
        severity: 'critical',
        state: 'firing',
        summary: 'legacy alert feed still firing',
      },
    ] as const;

    const { result } = renderHook(() => {
      const [nodes, setNodes] = useState<DeviceNode[]>([]);
      const [, setEdges] = useState<LinkEdgeType[]>([]);

      return useCanvasData({
        mapId: null,
        mapName: 'Default',
        snapshot: null,
        alerts,
        reconnecting: false,
        prometheusStatus: { enabled: true, available: false },
        editMode: false,
        openDeviceMenu,
        openEdgeMenu,
        reactFlow,
        getCanvasClientRect: () => null,
        nodes,
        setNodes,
        setEdges,
        snapGrid: null,
      });
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.runtimeSummary).toEqual({
      alertCount: 1,
      prometheusDiagnosticsVisible: true,
    });
  });

  it('surfaces Prometheus degradation as diagnostics without changing alert totals', async () => {
    const { result } = renderUseCanvasData(mockSnapshot(), { enabled: true, available: false });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.runtimeSummary).toEqual({
      alertCount: 0,
      prometheusDiagnosticsVisible: true,
    });
  });

  it('counts runtime-synthesized alerts in the toolbar summary', async () => {
    const { result } = renderUseCanvasData(
      mockSnapshot({
        devices: {
          'dev-1': {
            ...mockSnapshot().devices['dev-1'],
            operational_status: 'down',
            primary_health: 'unreachable',
            reachability: 'hard_down',
            health: 'critical',
            primary_reason: 'device_unreachable',
            metrics_status: 'unavailable',
            metrics_reason: 'device_unreachable',
            alert_status: 'normal',
            firing_alert_count: 0,
          },
        },
      }),
      null,
    );

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.runtimeSummary).toEqual({
      alertCount: 1,
      prometheusDiagnosticsVisible: false,
    });
  });

  it('counts normalized and raw firing alerts together during mixed runtime coverage', async () => {
    vi.mocked(fetchDevices).mockResolvedValue([
      mockDevice(),
      mockDevice({
        id: 'dev-2',
        hostname: 'switch-01',
        ip: '10.0.0.2',
        sys_name: 'switch-01',
      }),
    ]);

    const reactFlow = {
      fitView: vi.fn(),
    } as unknown as ReactFlowInstance<DeviceNode, LinkEdgeType>;
    const openDeviceMenu = vi.fn();
    const openEdgeMenu = vi.fn();

    const snapshot = mockSnapshot({
      devices: {
        'dev-1': {
          ...mockSnapshot().devices['dev-1'],
          firing_alert_count: 2,
        },
      },
      links: {},
    });
    const alerts = [
      {
        device_id: 'dev-2',
        alert_name: 'DeviceDown',
        severity: 'critical',
        state: 'firing',
        summary: 'legacy alert feed still firing',
      },
    ] as const;

    const { result } = renderHook(() => {
      const [nodes, setNodes] = useState<DeviceNode[]>([]);
      const [, setEdges] = useState<LinkEdgeType[]>([]);

      return useCanvasData({
        mapId: null,
        mapName: 'Default',
        snapshot,
        alerts,
        reconnecting: false,
        prometheusStatus: null,
        editMode: false,
        openDeviceMenu,
        openEdgeMenu,
        reactFlow,
        getCanvasClientRect: () => null,
        nodes,
        setNodes,
        setEdges,
        snapGrid: null,
      });
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.runtimeSummary).toEqual({
      alertCount: 3,
      prometheusDiagnosticsVisible: false,
    });
  });

  it('ignores runtime alert counts for snapshot devices outside the current topology inventory', async () => {
    const snapshot = mockSnapshot({
      devices: {
        'dev-1': {
          ...mockSnapshot().devices['dev-1'],
          firing_alert_count: 1,
        },
        'dev-2': {
          ...mockSnapshot().devices['dev-1'],
          device_id: 'dev-2',
          firing_alert_count: 5,
        },
      },
    });

    const { result } = renderUseCanvasData(snapshot);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.runtimeSummary).toEqual({
      alertCount: 1,
      prometheusDiagnosticsVisible: false,
    });
  });

  it('does not create manual edge migration state when no pending edge storage exists', async () => {
    renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(createLink).not.toHaveBeenCalled();
    expect(window.localStorage.getItem(manualEdgeStorageKey)).toBeNull();
    expect(window.localStorage.getItem(manualEdgeMigrationStorageKey)).toBeNull();
    expect(exportCanvasDiagnostics().diagnostics.manualEdgeMigration).toMatchObject({
      status: 'idle',
      attemptCount: 0,
    });
  });

  it('loads persisted terminal manual edge migration failures into diagnostics', async () => {
    const terminalState = storedManualEdgeMigrationState({
      status: 'failed',
      attempt_count: manualEdgeMigrationMaxAttempts,
      pending_count: 0,
      failed_count: 1,
      failed_keys: ['dev-1::dev-2'],
      last_attempt_at: '2026-05-05T00:00:00.000Z',
      last_completed_at: '2026-05-05T00:00:01.000Z',
      last_error: 'still unavailable',
    });
    const terminalStateRaw = JSON.stringify(terminalState);
    window.localStorage.setItem(manualEdgeMigrationStorageKey, terminalStateRaw);

    renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(createLink).not.toHaveBeenCalled();
    expect(window.localStorage.getItem(manualEdgeStorageKey)).toBeNull();
    expect(window.localStorage.getItem(manualEdgeMigrationStorageKey)).toBe(terminalStateRaw);
    expect(exportCanvasDiagnostics().diagnostics.manualEdgeMigration).toMatchObject({
      status: 'failed',
      pendingCount: 0,
      failedCount: 1,
      attemptCount: manualEdgeMigrationMaxAttempts,
      lastError: 'still unavailable',
    });
  });

  it('retains only failed manual edge migrations in localStorage', async () => {
    const storedEdges = [
      { id: 'edge-1', source: 'dev-1', target: 'dev-2' },
      { id: 'edge-2', source: 'dev-2', target: 'dev-3' },
    ];
    vi.mocked(fetchDevices).mockResolvedValue([
      mockDevice(),
      mockDevice({
        id: 'dev-2',
        hostname: 'router-02',
        ip: '10.0.0.2',
        sys_name: 'router-02',
      }),
      mockDevice({
        id: 'dev-3',
        hostname: 'router-03',
        ip: '10.0.0.3',
        sys_name: 'router-03',
      }),
    ]);
    vi.mocked(createLink)
      .mockResolvedValueOnce(undefined as never)
      .mockRejectedValueOnce(new Error('backend unavailable') as never);
    window.localStorage.setItem(manualEdgeStorageKey, JSON.stringify(storedEdges));

    renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(createLink).toHaveBeenCalledTimes(2);
    expect(createLink).toHaveBeenNthCalledWith(1, {
      source_device_id: 'dev-1',
      source_if_name: '',
      target_device_id: 'dev-2',
      target_if_name: '',
      migration_source: 'browser_localstorage',
    });
    expect(createLink).toHaveBeenNthCalledWith(2, {
      source_device_id: 'dev-2',
      source_if_name: '',
      target_device_id: 'dev-3',
      target_if_name: '',
      migration_source: 'browser_localstorage',
    });
    expect(window.localStorage.getItem(manualEdgeStorageKey)).toBe(
      JSON.stringify([storedEdges[1]]),
    );
    expect(exportCanvasDiagnostics().diagnostics.manualEdgeMigration).toMatchObject({
      status: 'failed',
      pendingCount: 1,
      failedCount: 1,
      lastError: 'backend unavailable',
    });
    expect(exportCanvasDiagnostics().events.map((event) => event.event)).toContain(
      'manual_edges.migration.failed',
    );
  });

  it('clears migrated manual edge storage after all links succeed', async () => {
    const storedEdges = [{ id: 'edge-1', source: 'dev-1', target: 'dev-2' }];
    vi.mocked(fetchDevices).mockResolvedValue([
      mockDevice(),
      mockDevice({
        id: 'dev-2',
        hostname: 'router-02',
        ip: '10.0.0.2',
        sys_name: 'router-02',
      }),
    ]);
    window.localStorage.setItem(manualEdgeStorageKey, JSON.stringify(storedEdges));

    renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(createLink).toHaveBeenCalledTimes(1);
    expect(createLink).toHaveBeenCalledWith({
      source_device_id: 'dev-1',
      source_if_name: '',
      target_device_id: 'dev-2',
      target_if_name: '',
      migration_source: 'browser_localstorage',
    });
    expect(window.localStorage.getItem(manualEdgeStorageKey)).toBeNull();
    expect(exportCanvasDiagnostics().diagnostics.manualEdgeMigration).toMatchObject({
      status: 'applied',
      pendingCount: 0,
      appliedCount: 1,
    });
    expect(exportCanvasDiagnostics().events.map((event) => event.event)).toContain(
      'manual_edges.migration.applied',
    );
  });

  it('dedupes duplicate reversed manual edge migrations before creating links', async () => {
    const storedEdges = [
      { id: 'edge-1', source: 'dev-1', target: 'dev-2' },
      { id: 'edge-2', source: 'dev-2', target: 'dev-1' },
    ];
    vi.mocked(fetchDevices).mockResolvedValue([
      mockDevice(),
      mockDevice({
        id: 'dev-2',
        hostname: 'router-02',
        ip: '10.0.0.2',
        sys_name: 'router-02',
      }),
    ]);
    window.localStorage.setItem(manualEdgeStorageKey, JSON.stringify(storedEdges));

    renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(createLink).toHaveBeenCalledTimes(1);
    expect(createLink).toHaveBeenCalledWith({
      source_device_id: 'dev-1',
      source_if_name: '',
      target_device_id: 'dev-2',
      target_if_name: '',
      migration_source: 'browser_localstorage',
    });
    expect(window.localStorage.getItem(manualEdgeStorageKey)).toBeNull();
  });

  it('skips stale pending manual edges that were already applied', async () => {
    const storedEdges = [{ id: 'edge-1', source: 'dev-1', target: 'dev-2' }];
    window.localStorage.setItem(manualEdgeStorageKey, JSON.stringify(storedEdges));
    window.localStorage.setItem(
      manualEdgeMigrationStorageKey,
      JSON.stringify(
        storedManualEdgeMigrationState({
          status: 'applied',
          attempt_count: 1,
          applied_count: 1,
          applied_keys: ['dev-1::dev-2'],
          last_attempt_at: '2026-05-05T00:00:00.000Z',
          last_completed_at: '2026-05-05T00:00:01.000Z',
        }),
      ),
    );

    renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(createLink).not.toHaveBeenCalled();
    expect(window.localStorage.getItem(manualEdgeStorageKey)).toBeNull();
    expect(exportCanvasDiagnostics().diagnostics.manualEdgeMigration).toMatchObject({
      status: 'applied',
      pendingCount: 0,
      appliedCount: 1,
      skippedCount: 1,
    });
    expect(exportCanvasDiagnostics().events.map((event) => event.event)).toContain(
      'manual_edges.migration.skipped',
    );
  });

  it('retries failed manual edge migrations on repeated topology load and then clears storage', async () => {
    const storedEdges = [{ id: 'edge-1', source: 'dev-1', target: 'dev-2' }];
    vi.mocked(createLink)
      .mockRejectedValueOnce(new Error('backend unavailable') as never)
      .mockResolvedValueOnce(undefined as never);
    window.localStorage.setItem(manualEdgeStorageKey, JSON.stringify(storedEdges));

    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(exportCanvasDiagnostics().diagnostics.manualEdgeMigration).toMatchObject({
      status: 'failed',
      pendingCount: 1,
      failedCount: 1,
      attemptCount: 1,
      lastError: 'backend unavailable',
    });

    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(createLink).toHaveBeenCalledTimes(2);
    expect(window.localStorage.getItem(manualEdgeStorageKey)).toBeNull();
    expect(exportCanvasDiagnostics().diagnostics.manualEdgeMigration).toMatchObject({
      status: 'applied',
      pendingCount: 0,
      failedCount: 0,
      attemptCount: 2,
    });
  });

  it('bypasses cached read model ETags to retry pending manual edge migrations', async () => {
    const storedEdges = [{ id: 'edge-1', source: 'dev-1', target: 'dev-2' }];
    const topologyOkResponse = canvasTopologyOkResponse();
    vi.mocked(fetchCanvasTopology).mockImplementation((etag?: string) => {
      if (etag === '"canvas-topology-1"') {
        return Promise.resolve({
          status: 'not-modified',
          etag: '"canvas-topology-1"',
        });
      }

      return Promise.resolve(topologyOkResponse);
    });
    vi.mocked(createLink)
      .mockRejectedValueOnce(new Error('backend unavailable') as never)
      .mockResolvedValueOnce(undefined as never);
    window.localStorage.setItem(manualEdgeStorageKey, JSON.stringify(storedEdges));

    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasTopology).toHaveBeenLastCalledWith(undefined, expect.any(AbortSignal));
    expect(createLink).toHaveBeenCalledTimes(1);
    expect(window.localStorage.getItem(manualEdgeStorageKey)).toBe(JSON.stringify(storedEdges));

    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(fetchCanvasTopology).toHaveBeenLastCalledWith(undefined, expect.any(AbortSignal));
    expect(createLink).toHaveBeenCalledTimes(2);
    expect(window.localStorage.getItem(manualEdgeStorageKey)).toBeNull();
    expect(exportCanvasDiagnostics().diagnostics.manualEdgeMigration).toMatchObject({
      status: 'applied',
      pendingCount: 0,
      attemptCount: 2,
    });
  });

  it('stops bypassing cached read model ETags after migration retry limit', async () => {
    const storedEdges = [{ id: 'edge-1', source: 'dev-1', target: 'dev-2' }];
    const topologyOkResponse = canvasTopologyOkResponse();
    vi.mocked(fetchCanvasTopology).mockImplementation((etag?: string) => {
      if (etag === '"canvas-topology-1"') {
        return Promise.resolve({
          status: 'not-modified',
          etag: '"canvas-topology-1"',
        });
      }

      return Promise.resolve(topologyOkResponse);
    });
    vi.mocked(createLink).mockRejectedValueOnce(new Error('still unavailable') as never);
    window.localStorage.setItem(manualEdgeStorageKey, JSON.stringify(storedEdges));
    window.localStorage.setItem(
      manualEdgeMigrationStorageKey,
      JSON.stringify(
        storedManualEdgeMigrationState({
          status: 'failed',
          attempt_count: manualEdgeMigrationMaxAttempts - 1,
          pending_count: 1,
          failed_count: 1,
          failed_keys: ['dev-1::dev-2'],
          last_error: 'backend unavailable',
        }),
      ),
    );

    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasTopology).toHaveBeenLastCalledWith(undefined, expect.any(AbortSignal));
    expect(createLink).toHaveBeenCalledTimes(1);
    expect(window.localStorage.getItem(manualEdgeStorageKey)).toBeNull();
    expect(exportCanvasDiagnostics().diagnostics.manualEdgeMigration).toMatchObject({
      status: 'failed',
      pendingCount: 0,
      failedCount: 1,
      attemptCount: manualEdgeMigrationMaxAttempts,
      lastError: 'still unavailable',
    });

    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(fetchCanvasTopology).toHaveBeenLastCalledWith(
      '"canvas-topology-1"',
      expect.any(AbortSignal),
    );
    expect(createLink).toHaveBeenCalledTimes(1);
  });

  it('does not recreate applied manual edges during backend resync refresh', async () => {
    const storedEdges = [{ id: 'edge-1', source: 'dev-1', target: 'dev-2' }];
    window.localStorage.setItem(manualEdgeStorageKey, JSON.stringify(storedEdges));

    renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(createLink).toHaveBeenCalledTimes(1);

    await act(async () => {
      window.dispatchEvent(new Event('backend-resync-required'));
      await vi.advanceTimersByTimeAsync(250);
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(createLink).toHaveBeenCalledTimes(1);
    expect(window.localStorage.getItem(manualEdgeStorageKey)).toBeNull();
  });

  it('preserves an unsaved in-memory node position across silent refreshes', async () => {
    vi.mocked(fetchDevices)
      .mockResolvedValueOnce([mockDevice()])
      .mockResolvedValueOnce([mockDevice()]);

    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    await act(async () => {
      result.current.setNodesForTest((currentNodes) =>
        currentNodes.map((node) => ({
          ...node,
          position: { x: 400, y: 500 },
        })),
      );
    });

    expect(result.current.nodes).toHaveLength(1);
    expect(result.current.nodes[0].position).toEqual({ x: 400, y: 500 });

    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(result.current.nodes).toHaveLength(1);
    expect(result.current.nodes[0].position).toEqual({ x: 400, y: 500 });
  });

  it('adopts persisted positions without writing stale canvas coordinates after import layout', async () => {
    vi.mocked(fetchDevices)
      .mockResolvedValueOnce([mockDevice()])
      .mockResolvedValueOnce([mockDevice()]);
    positionMocks.fetchPositions
      .mockResolvedValueOnce(new Map([['dev-1', { x: 120, y: 120, pinned: false }]]))
      .mockResolvedValueOnce(new Map([['dev-1', { x: 466, y: 256, pinned: false }]]));

    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    await act(async () => {
      result.current.setNodesForTest((currentNodes) =>
        currentNodes.map((node) => ({
          ...node,
          position: { x: 900, y: 900 },
        })),
      );
    });
    positionMocks.savePositions.mockClear();

    await act(async () => {
      await result.current.loadTopology(true, 'topology_import_layout');
    });

    expect(result.current.nodes[0].position).toEqual({ x: 466, y: 256 });
    expect(positionMocks.savePositions).not.toHaveBeenCalled();
  });

  it('rejects a failed authoritative topology-import layout reload', async () => {
    vi.mocked(fetchDevices)
      .mockResolvedValueOnce([mockDevice()])
      .mockRejectedValueOnce(new Error('authoritative reload failed'));

    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    await act(async () => {
      await expect(result.current.loadTopology(true, 'topology_import_layout')).rejects.toThrow(
        'authoritative reload failed',
      );
    });
  });

  it('does not fetch topology or rerun layout for runtime-only snapshot updates', async () => {
    const { rerender } = renderUseCanvasData(mockSnapshot());

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    vi.mocked(fetchDevices).mockClear();
    vi.mocked(fetchLinks).mockClear();
    vi.mocked(computeForceLayout).mockClear();
    vi.mocked(buildTopologyEdges).mockClear();

    rerender({
      currentSnapshot: mockSnapshot({
        devices: {
          'dev-1': {
            ...mockSnapshot().devices['dev-1'],
            operational_status: 'down',
          },
        },
      }),
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchDevices).not.toHaveBeenCalled();
    expect(fetchLinks).not.toHaveBeenCalled();
    expect(computeForceLayout).not.toHaveBeenCalled();
    expect(buildTopologyEdges).not.toHaveBeenCalled();
  });

  it('uses the canvas topology read model when available and skips legacy roundtrips', async () => {
    vi.mocked(fetchCanvasTopology).mockResolvedValue({
      status: 'ok',
      etag: '"canvas-topology-1"',
      topology: {
        schema_version: 1,
        topology_version: 'topo-abc123',
        generated_at: '2026-04-30T12:00:00Z',
        devices: [mockDevice()],
        links: [],
        positions: {
          'dev-1': {
            device_id: 'dev-1',
            x: 222,
            y: 333,
            pinned: true,
          },
        },
        areas: [],
        capabilities: {
          supports_topology_delta: false,
          supports_position_revision: false,
          supports_area_filtering: true,
        },
        settings: { layout: { version: 1 } },
      },
    });

    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasTopology).toHaveBeenCalledWith(undefined, expect.any(AbortSignal));
    expect(fetchDevices).not.toHaveBeenCalled();
    expect(fetchLinks).not.toHaveBeenCalled();
    expect(positionMocks.fetchPositions).not.toHaveBeenCalled();
    expect(result.current.nodes[0].position).toEqual({ x: 222, y: 333 });
  });

  it('uses the full canvas bootstrap on initial load and publishes runtime base for websocket', async () => {
    vi.mocked(fetchCanvasBootstrap).mockResolvedValue({
      topology: {
        schema_version: 1,
        topology_version: 'topo-abc123',
        runtime_version: 42,
        runtime_identity: 'rt-sha256:abc',
        runtime_snapshot: mockSnapshot({
          devices: {
            'dev-1': {
              ...mockSnapshot().devices['dev-1'],
              operational_status: 'down',
              primary_health: 'unreachable',
            },
          },
        }),
        generated_at: '2026-04-30T12:00:00Z',
        devices: [mockDevice()],
        links: [],
        positions: {},
        areas: [],
        capabilities: {
          supports_topology_delta: false,
          supports_position_revision: false,
          supports_area_filtering: true,
        },
        settings: { layout: { version: 1 } },
      },
    });

    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasBootstrap).toHaveBeenCalledTimes(1);
    expect(fetchCanvasTopology).not.toHaveBeenCalled();
    expect(result.current.nodes[0].data.device.status).toBe('up');
    expect(result.current.nodes[0].data.runtime.status).toBe('down');
    expect(getCanvasRuntimeBootstrap()).toMatchObject({
      runtimeVersion: 42,
      runtimeIdentity: 'rt-sha256:abc',
    });
    expect(getCanvasRuntimeBootstrap()?.snapshot.devices['dev-1'].operational_status).toBe('down');
  });

  it('does not let a stale topology load replace the active runtime cursor or snapshot', async () => {
    const initialBootstrap = deferred<ReturnType<typeof canvasBootstrapResponse>>();
    const activeSnapshot = mockSnapshot({
      devices: {
        'dev-1': {
          ...mockSnapshot().devices['dev-1'],
          cpu_percent: 84,
        },
      },
    });
    vi.mocked(fetchCanvasBootstrap).mockReturnValueOnce(initialBootstrap.promise);
    vi.mocked(fetchCanvasMapTopology)
      .mockResolvedValueOnce(
        canvasTopologyOkResponse({
          topology_version: 'topo-primary-map',
          runtime_stream_id: 'runtime-stream-primary',
          runtime_version: 7,
          runtime_identity: 'rt-sha256:primary',
          runtime_snapshot: activeSnapshot,
        }),
      )
      .mockResolvedValueOnce(
        canvasTopologyOkResponse({
          topology_version: 'topo-primary-map',
        }),
      );

    const { result, rerender } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
    });

    await act(async () => {
      rerender({
        currentSnapshot: null,
        currentMapId: 'primary-map',
        currentMapName: 'Primary Map',
      });
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes[0]?.data.runtime.metrics).toEqual(
      expect.objectContaining({ cpu_percent: 84 }),
    );

    await act(async () => {
      initialBootstrap.resolve(
        canvasBootstrapResponse({
          topology_version: 'topo-stale-default',
          runtime_stream_id: 'runtime-stream-stale',
          runtime_version: 42,
          runtime_identity: 'rt-sha256:stale',
          runtime_snapshot: mockSnapshot({
            devices: {
              'dev-1': {
                ...mockSnapshot().devices['dev-1'],
                cpu_percent: 13,
              },
            },
          }),
        }),
      );
      await initialBootstrap.promise;
      await Promise.resolve();
    });

    expect(fetchCanvasMapTopology).toHaveBeenCalledWith(
      'primary-map',
      undefined,
      expect.any(AbortSignal),
    );

    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(fetchCanvasMapTopology).toHaveBeenCalledTimes(2);
    expect(result.current.nodes[0]?.data.runtime.metrics).toEqual(
      expect.objectContaining({ cpu_percent: 84 }),
    );
    expect(getCanvasRuntimeBootstrap()).toMatchObject({
      runtimeStreamId: 'runtime-stream-primary',
      runtimeVersion: 7,
      runtimeIdentity: 'rt-sha256:primary',
    });
  });

  it('forces runtime bootstrap on backend resync after manual edge migration', async () => {
    const storedEdges = [{ id: 'edge-1', source: 'dev-1', target: 'dev-2' }];
    window.localStorage.setItem(manualEdgeStorageKey, JSON.stringify(storedEdges));
    const dev2 = mockDevice({
      id: 'dev-2',
      hostname: 'router-02',
      ip: '10.0.0.2',
      sys_name: 'router-02',
    });
    const bootstrapResponse = (runtimeVersion: number, runtimeIdentity: string, cpu: number) => ({
      topology: {
        schema_version: 1,
        topology_version: `topo-${runtimeVersion}`,
        runtime_version: runtimeVersion,
        runtime_identity: runtimeIdentity,
        runtime_snapshot: mockSnapshot({
          devices: {
            'dev-1': {
              ...mockSnapshot().devices['dev-1'],
              cpu_percent: cpu,
            },
          },
        }),
        generated_at: '2026-04-30T12:00:00Z',
        devices: [mockDevice(), dev2],
        links: [],
        positions: {},
        areas: [],
        capabilities: {
          supports_topology_delta: false,
          supports_position_revision: false,
          supports_area_filtering: true,
        },
        settings: { layout: { version: 1 } },
      },
    });
    vi.mocked(fetchCanvasBootstrap)
      .mockResolvedValueOnce(bootstrapResponse(1, 'rt-sha256:initial', 42))
      .mockResolvedValueOnce(bootstrapResponse(2, 'rt-sha256:resynced', 84));

    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasBootstrap).toHaveBeenNthCalledWith(1, {
      force: false,
      signal: expect.any(AbortSignal),
    });
    expect(createLink).toHaveBeenCalledTimes(1);
    expect(window.localStorage.getItem(manualEdgeStorageKey)).toBeNull();
    expect(getCanvasRuntimeBootstrap()).toMatchObject({
      runtimeVersion: 1,
      runtimeIdentity: 'rt-sha256:initial',
    });

    await act(async () => {
      window.dispatchEvent(
        new CustomEvent('backend-resync-required', { detail: { reason: 'legacy-backend' } }),
      );
      await vi.advanceTimersByTimeAsync(250);
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasBootstrap).toHaveBeenNthCalledWith(2, {
      force: true,
      signal: expect.any(AbortSignal),
    });
    expect(createLink).toHaveBeenCalledTimes(1);
    expect(getCanvasRuntimeBootstrap()).toMatchObject({
      runtimeVersion: 2,
      runtimeIdentity: 'rt-sha256:resynced',
    });
    expect(result.current.nodes.find((node) => node.id === 'dev-1')?.data.runtime.metrics).toEqual(
      expect.objectContaining({ cpu_percent: 84 }),
    );
  });

  it('refreshes composed runtime data when backend resync changes only runtime identity', async () => {
    const bootstrapResponse = (runtimeIdentity: string, cpu: number) => ({
      topology: {
        schema_version: 1,
        topology_version: 'topo-stable',
        runtime_version: 1,
        runtime_identity: runtimeIdentity,
        runtime_snapshot: mockSnapshot({
          devices: {
            'dev-1': {
              ...mockSnapshot().devices['dev-1'],
              cpu_percent: cpu,
            },
          },
        }),
        generated_at: '2026-04-30T12:00:00Z',
        devices: [mockDevice()],
        links: [],
        positions: {},
        areas: [],
        capabilities: {
          supports_topology_delta: false,
          supports_position_revision: false,
          supports_area_filtering: true,
        },
        settings: { layout: { version: 1 } },
      },
    });
    vi.mocked(fetchCanvasBootstrap)
      .mockResolvedValueOnce(bootstrapResponse('rt-sha256:before-restart', 42))
      .mockResolvedValueOnce(bootstrapResponse('rt-sha256:after-restart', 84));

    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasBootstrap).toHaveBeenNthCalledWith(1, {
      force: false,
      signal: expect.any(AbortSignal),
    });
    expect(getCanvasRuntimeBootstrap()).toMatchObject({
      runtimeVersion: 1,
      runtimeIdentity: 'rt-sha256:before-restart',
    });
    expect(result.current.nodes.find((node) => node.id === 'dev-1')?.data.runtime.metrics).toEqual(
      expect.objectContaining({ cpu_percent: 42 }),
    );

    await act(async () => {
      window.dispatchEvent(new Event('backend-resync-required'));
      await vi.advanceTimersByTimeAsync(250);
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchCanvasBootstrap).toHaveBeenNthCalledWith(2, {
      force: true,
      signal: expect.any(AbortSignal),
    });
    expect(getCanvasRuntimeBootstrap()).toMatchObject({
      runtimeVersion: 1,
      runtimeIdentity: 'rt-sha256:after-restart',
    });
    expect(result.current.nodes.find((node) => node.id === 'dev-1')?.data.runtime.metrics).toEqual(
      expect.objectContaining({ cpu_percent: 84 }),
    );
  });

  it('skips structural recomposition when the canvas read model is not modified', async () => {
    vi.mocked(fetchCanvasTopology)
      .mockResolvedValueOnce({
        status: 'ok',
        etag: '"canvas-topology-1"',
        topology: {
          schema_version: 1,
          topology_version: 'topo-abc123',
          generated_at: '2026-04-30T12:00:00Z',
          devices: [mockDevice()],
          links: [],
          positions: {},
          areas: [],
          capabilities: {
            supports_topology_delta: false,
            supports_position_revision: false,
            supports_area_filtering: true,
          },
          settings: { layout: { version: 1 } },
        },
      })
      .mockResolvedValueOnce({
        status: 'not-modified',
        etag: '"canvas-topology-1"',
      });

    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    vi.mocked(buildTopologyEdges).mockClear();

    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(fetchCanvasTopology).toHaveBeenLastCalledWith(
      '"canvas-topology-1"',
      expect.any(AbortSignal),
    );
    expect(buildTopologyEdges).not.toHaveBeenCalled();
    expect(result.current.nodes).toHaveLength(1);
  });

  it('preserves measured node dimensions across runtime-only snapshot updates', async () => {
    const { result, rerender } = renderUseCanvasData(mockSnapshot());

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    await act(async () => {
      result.current.setNodesForTest((currentNodes) =>
        currentNodes.map((node) => ({
          ...node,
          width: 268,
          height: 142,
          measured: { width: 268, height: 142 },
        })),
      );
    });

    rerender({
      currentSnapshot: mockSnapshot({
        devices: {
          'dev-1': {
            ...mockSnapshot().devices['dev-1'],
            cpu_percent: 83,
            mem_percent: 72,
          },
        },
      }),
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes[0]).toMatchObject({
      width: 268,
      height: 142,
      measured: { width: 268, height: 142 },
    });
  });

  it('owns drag position persistence by patching canonical nodes in useCanvasData', async () => {
    const { result } = renderUseCanvasData(mockSnapshot());

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    positionMocks.savePositions.mockClear();

    await act(async () => {
      result.current.updateNodePosition('dev-1', { x: 321, y: 654 });
    });

    expect(result.current.nodes).toHaveLength(1);
    expect(result.current.nodes[0]).toMatchObject({
      id: 'dev-1',
      position: { x: 321, y: 654 },
      data: { pinned: true },
    });
    expect(positionMocks.savePositions).toHaveBeenCalledWith([
      { device_id: 'dev-1', x: 321, y: 654, pinned: true },
    ]);
  });

  it('ignores retained drag callbacks after the active map changes before the next map finishes loading', async () => {
    const mapLoad = deferred<CanvasTopologyFetchResult>();
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        devices: [mockDevice()],
        positions: {
          'dev-1': {
            device_id: 'dev-1',
            x: 10,
            y: 20,
            pinned: true,
          },
        },
      }),
    );
    vi.mocked(fetchCanvasMapTopology).mockReturnValueOnce(mapLoad.promise);

    const { result, rerender } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    const staleUpdateNodePosition = result.current.updateNodePosition;
    expect(result.current.nodes[0].position).toEqual({ x: 10, y: 20 });
    positionMocks.savePositions.mockClear();

    rerender({
      currentSnapshot: null,
      currentMapId: 'map-1',
      currentMapName: 'Core Map',
    });

    await act(async () => {
      await Promise.resolve();
    });

    await act(async () => {
      staleUpdateNodePosition('dev-1', { x: 321, y: 654 });
    });

    expect(positionMocks.savePositions).not.toHaveBeenCalled();
    expect(result.current.nodes[0].position).toEqual({ x: 10, y: 20 });

    await act(async () => {
      mapLoad.resolve(
        canvasTopologyOkResponse({
          devices: [
            mockDevice({
              id: 'map-dev',
              hostname: 'map-router',
              ip: '10.0.0.20',
              sys_name: 'map-router',
            }),
          ],
          topology_version: 'topo-map-1',
        }),
      );
      await mapLoad.promise;
      await Promise.resolve();
    });

    expect(result.current.nodes.map((node) => node.id)).toEqual(['map-dev']);
  });

  it('ignores ghost node move requests before they can mutate canonical state', async () => {
    const { result } = renderUseCanvasData(mockSnapshot());

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    await act(async () => {
      result.current.setNodesForTest([
        {
          ...result.current.nodes[0],
          id: 'ghost-dev-1',
          position: { x: 10, y: 20 },
          data: {
            ...result.current.nodes[0].data,
            kind: 'ghost-device',
            isGhost: true,
            pinned: false,
          },
        },
      ]);
    });
    positionMocks.savePositions.mockClear();

    await act(async () => {
      result.current.updateNodePosition('ghost-dev-1', { x: 321, y: 654 });
    });

    expect(result.current.nodes[0]).toMatchObject({
      id: 'ghost-dev-1',
      position: { x: 10, y: 20 },
      data: { kind: 'ghost-device', isGhost: true, pinned: false },
    });
    expect(positionMocks.savePositions).not.toHaveBeenCalled();
  });

  it('shows reconnect-only recovery copy when reconnect is the sole structural cause', async () => {
    const { result } = renderUseCanvasData(mockSnapshot());

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    await act(async () => {
      window.dispatchEvent(new Event('backend-reconnected'));
      await vi.advanceTimersByTimeAsync(250);
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.topologyRecoveryNotice).toMatchObject({
      tone: 'success',
      message: 'Topology refreshed after reconnect',
    });
  });

  it('does not apply a recovery notice from a stale structural refresh after the active map changes', async () => {
    const map1Refresh = deferred<CanvasTopologyFetchResult>();
    const map1Device = mockDevice({
      id: 'map-1-dev',
      hostname: 'map-1-router',
      ip: '10.0.0.11',
      sys_name: 'map-1-router',
    });
    const map2Device = mockDevice({
      id: 'map-2-dev',
      hostname: 'map-2-router',
      ip: '10.0.0.12',
      sys_name: 'map-2-router',
    });

    vi.mocked(fetchCanvasMapBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        devices: [map1Device],
        topology_version: 'topo-map-1-bootstrap',
      }),
    );
    vi.mocked(fetchCanvasMapTopology).mockImplementation((requestedMapId: string) => {
      if (requestedMapId === 'map-1') {
        return map1Refresh.promise;
      }
      if (requestedMapId === 'map-2') {
        return Promise.resolve(
          canvasTopologyOkResponse({
            devices: [map2Device],
            topology_version: 'topo-map-2',
          }),
        );
      }
      return Promise.reject(new Error(`Unexpected map id ${requestedMapId}`));
    });

    const { result, rerender } = renderUseCanvasData(null, null, {
      mapId: 'map-1',
      mapName: 'Map 1',
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes.map((node) => node.id)).toEqual(['map-1-dev']);

    await act(async () => {
      window.dispatchEvent(new Event('backend-reconnected'));
      await vi.advanceTimersByTimeAsync(250);
      await Promise.resolve();
    });

    rerender({
      currentSnapshot: null,
      currentMapId: 'map-2',
      currentMapName: 'Map 2',
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes.map((node) => node.id)).toEqual(['map-2-dev']);

    await act(async () => {
      map1Refresh.resolve(
        canvasTopologyOkResponse({
          devices: [
            mockDevice({
              id: 'stale-map-1-dev',
              hostname: 'stale-map-1-router',
              ip: '10.0.0.21',
              sys_name: 'stale-map-1-router',
            }),
          ],
          topology_version: 'topo-map-1-stale',
        }),
      );
      await map1Refresh.promise;
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes.map((node) => node.id)).toEqual(['map-2-dev']);
    expect(result.current.topologyRecoveryNotice).toBeNull();
  });

  it('applies restored backend positions after reconnect when topology is unchanged', async () => {
    positionMocks.fetchPositions
      .mockResolvedValueOnce(new Map([['dev-1', { x: 10, y: 20, pinned: true }]]))
      .mockResolvedValueOnce(new Map([['dev-1', { x: 110.5, y: 220.25, pinned: true }]]));

    const { result } = renderUseCanvasData(mockSnapshot());

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes[0].position).toEqual({ x: 10, y: 20 });

    await act(async () => {
      window.dispatchEvent(new Event('backend-reconnected'));
      await vi.advanceTimersByTimeAsync(250);
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(positionMocks.fetchPositions).toHaveBeenCalledTimes(2);
    expect(result.current.nodes[0].position).toEqual({ x: 110.5, y: 220.25 });
    expect(result.current.nodes[0].data.pinned).toBe(true);
  });

  it('uses structural recovery copy for a legacy backend resync', async () => {
    const { result } = renderUseCanvasData(mockSnapshot());

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    await act(async () => {
      window.dispatchEvent(new Event('backend-resync-required'));
      await vi.advanceTimersByTimeAsync(250);
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.topologyRecoveryNotice).toMatchObject({
      tone: 'success',
      message: 'Topology refreshed after backend resync',
    });
  });

  it('places an added device inside the active canvas without moving existing nodes or fitting', async () => {
    const newDevice = mockDevice({
      id: 'dev-new',
      hostname: 'router-new',
      ip: '10.0.0.99',
      sys_name: 'router-new',
    });
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        devices: [mockDevice()],
        topology_version: 'topo-before-new-device',
      }),
    );
    const { result, reactFlow, canvasRect, viewport } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    const existingPosition = result.current.nodes.find((node) => node.id === 'dev-1')?.position;
    const fitViewCallCount = vi.mocked(reactFlow.fitView).mock.calls.length;
    positionMocks.savePositions.mockClear();
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [mockDevice(), newDevice],
        topology_version: 'topo-with-new-device',
      }),
    );

    await act(async () => {
      await result.current.requestNewNodePlacement('dev-new');
    });

    const addedNode = result.current.nodes.find((node) => node.id === 'dev-new');
    expect(addedNode).toBeDefined();
    if (!addedNode) return;

    const screenTopLeft = reactFlow.flowToScreenPosition(addedNode.position);
    const screenBounds = {
      ...screenTopLeft,
      width: 370 * viewport.zoom,
      height: 140 * viewport.zoom,
    };
    expect(screenBounds.x).toBeGreaterThanOrEqual(canvasRect.x + 16);
    expect(screenBounds.y).toBeGreaterThanOrEqual(canvasRect.y + 16);
    expect(screenBounds.x + screenBounds.width).toBeLessThanOrEqual(
      canvasRect.x + canvasRect.width - 16,
    );
    expect(screenBounds.y + screenBounds.height).toBeLessThanOrEqual(
      canvasRect.y + canvasRect.height - 16,
    );
    expect(result.current.nodes.find((node) => node.id === 'dev-1')?.position).toEqual(
      existingPosition,
    );
    expect(positionMocks.savePositions).toHaveBeenCalledTimes(1);
    expect(positionMocks.savePositions).toHaveBeenCalledWith(
      expect.arrayContaining([
        expect.objectContaining({
          device_id: 'dev-new',
          x: addedNode.position.x,
          y: addedNode.position.y,
        }),
      ]),
    );
    expect(fetchCanvasTopology).toHaveBeenLastCalledWith(undefined, expect.any(AbortSignal));
    expect(reactFlow.fitView).toHaveBeenCalledTimes(fitViewCallCount);
  });

  it('overrides a pending target already present far outside the active viewport', async () => {
    const targetDevice = mockDevice({
      id: 'dev-target',
      hostname: 'router-target',
      ip: '10.0.0.50',
      sys_name: 'router-target',
    });
    vi.mocked(fetchDevices).mockResolvedValueOnce([mockDevice(), targetDevice]);
    const { result, reactFlow } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    await act(async () => {
      result.current.setNodesForTest((currentNodes) =>
        currentNodes.map((node) =>
          node.id === targetDevice.id ? { ...node, position: { x: 9000, y: 9000 } } : node,
        ),
      );
    });
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [mockDevice(), targetDevice],
        topology_version: 'topo-target-present',
      }),
    );

    await act(async () => {
      await result.current.requestNewNodePlacement(targetDevice.id);
    });

    expect(result.current.nodes.find((node) => node.id === targetDevice.id)?.position).not.toEqual({
      x: 9000,
      y: 9000,
    });
    expect(reactFlow.screenToFlowPosition).toHaveBeenCalledTimes(1);
  });

  it('applies pending explicit placement when topology identity is unchanged', async () => {
    const { result, reactFlow } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    await act(async () => {
      result.current.setNodesForTest((currentNodes) =>
        currentNodes.map((node) => ({ ...node, position: { x: 7000, y: 7000 } })),
      );
    });
    vi.mocked(computeForceLayout).mockClear();
    positionMocks.savePositions.mockClear();
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [mockDevice()],
        topology_version: 'topo-same-identity',
      }),
    );

    await act(async () => {
      await result.current.requestNewNodePlacement('dev-1');
    });

    expect(computeForceLayout).not.toHaveBeenCalled();
    expect(result.current.nodes[0].position).not.toEqual({ x: 7000, y: 7000 });
    expect(reactFlow.screenToFlowPosition).toHaveBeenCalledTimes(1);
    expect(positionMocks.savePositions).toHaveBeenCalledWith(
      expect.arrayContaining([expect.objectContaining({ device_id: 'dev-1' })]),
    );
  });

  it('retains placement intent across a not-modified fast path', async () => {
    const newDevice = mockDevice({
      id: 'dev-fast-path',
      hostname: 'router-fast-path',
      ip: '10.0.0.51',
      sys_name: 'router-fast-path',
    });
    const { result, reactFlow } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce({
      status: 'not-modified',
      etag: '"topo-before-device-visible"',
    });

    await act(async () => {
      await result.current.requestNewNodePlacement(newDevice.id);
    });

    expect(result.current.nodes.find((node) => node.id === newDevice.id)).toBeUndefined();
    expect(reactFlow.screenToFlowPosition).not.toHaveBeenCalled();

    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [mockDevice(), newDevice],
        topology_version: 'topo-fast-path-recovered',
      }),
    );
    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(result.current.nodes.find((node) => node.id === newDevice.id)).toBeDefined();
    expect(reactFlow.screenToFlowPosition).toHaveBeenCalledTimes(1);
  });

  it('retains placement intent while the target is absent from topology', async () => {
    const newDevice = mockDevice({
      id: 'dev-late',
      hostname: 'router-late',
      ip: '10.0.0.52',
      sys_name: 'router-late',
    });
    const { result, reactFlow } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    vi.mocked(fetchCanvasTopology).mockClear();
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [mockDevice()],
        topology_version: 'topo-target-absent',
      }),
    );

    await act(async () => {
      await result.current.requestNewNodePlacement(newDevice.id);
    });

    expect(result.current.nodes.find((node) => node.id === newDevice.id)).toBeUndefined();
    expect(reactFlow.screenToFlowPosition).not.toHaveBeenCalled();

    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [mockDevice(), newDevice],
        topology_version: 'topo-target-arrived',
      }),
    );
    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(result.current.nodes.find((node) => node.id === newDevice.id)).toBeDefined();
    expect(reactFlow.screenToFlowPosition).toHaveBeenCalledTimes(1);
  });

  it('retains placement intent after a failed topology load', async () => {
    const newDevice = mockDevice({
      id: 'dev-after-failure',
      hostname: 'router-after-failure',
      ip: '10.0.0.53',
      sys_name: 'router-after-failure',
    });
    const { result, reactFlow } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    vi.mocked(fetchCanvasTopology).mockRejectedValueOnce(new Error('topology unavailable'));

    await act(async () => {
      await result.current.requestNewNodePlacement(newDevice.id);
    });

    expect(result.current.error).toBe('topology unavailable');
    expect(reactFlow.screenToFlowPosition).not.toHaveBeenCalled();

    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [mockDevice(), newDevice],
        topology_version: 'topo-after-failure',
      }),
    );
    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(result.current.error).toBeNull();
    expect(result.current.nodes.find((node) => node.id === newDevice.id)).toBeDefined();
    expect(reactFlow.screenToFlowPosition).toHaveBeenCalledTimes(1);
  });

  it('retries pending placement without an ETag after post-fetch application failure', async () => {
    const newDevice = mockDevice({
      id: 'dev-after-application-failure',
      hostname: 'router-after-application-failure',
      ip: '10.0.0.59',
      sys_name: 'router-after-application-failure',
    });
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        devices: [mockDevice()],
        topology_version: 'topo-before-application-failure',
      }),
    );
    const getCanvasClientRect = vi.fn((): ScreenRect | null => ({
      x: 100,
      y: 60,
      width: 1000,
      height: 700,
    }));
    const { result, reactFlow } = renderUseCanvasData(null, null, { getCanvasClientRect });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    const failedApplicationResponse = {
      ...canvasTopologyOkResponse({
        devices: [mockDevice(), newDevice],
        topology_version: 'topo-placement-application-failed',
      }),
      etag: '"topo-placement-application-failed"',
    };
    const recoveredResponse = {
      ...canvasTopologyOkResponse({
        devices: [mockDevice(), newDevice],
        topology_version: 'topo-placement-application-recovered',
      }),
      etag: '"topo-placement-application-recovered"',
    };
    getCanvasClientRect.mockImplementationOnce(() => {
      throw new Error('canvas geometry unavailable');
    });
    vi.mocked(fetchCanvasTopology)
      .mockResolvedValueOnce(failedApplicationResponse)
      .mockImplementationOnce((etag?: string) => {
        if (etag === failedApplicationResponse.etag) {
          return Promise.resolve({
            status: 'not-modified' as const,
            etag,
          });
        }
        return Promise.resolve(recoveredResponse);
      });

    await act(async () => {
      await result.current.requestNewNodePlacement(newDevice.id);
    });

    expect(result.current.error).toBe('canvas geometry unavailable');
    expect(result.current.nodes.find((node) => node.id === newDevice.id)).toBeUndefined();
    expect(reactFlow.screenToFlowPosition).not.toHaveBeenCalled();

    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect.soft(fetchCanvasTopology).toHaveBeenNthCalledWith(1, undefined, expect.any(AbortSignal));
    expect.soft(fetchCanvasTopology).toHaveBeenNthCalledWith(2, undefined, expect.any(AbortSignal));
    expect.soft(result.current.nodes.find((node) => node.id === newDevice.id)).toBeDefined();
    expect(reactFlow.screenToFlowPosition).toHaveBeenCalledTimes(1);
  });

  it('lets a winning refresh consume placement intent while an older request becomes stale', async () => {
    const newDevice = mockDevice({
      id: 'dev-race',
      hostname: 'router-race',
      ip: '10.0.0.54',
      sys_name: 'router-race',
    });
    const staleLoad = deferred<CanvasTopologyFetchResult>();
    const winningResponse = canvasTopologyOkResponse({
      devices: [mockDevice(), newDevice],
      topology_version: 'topo-race-winner',
    });
    const { result, reactFlow } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    vi.mocked(fetchCanvasTopology)
      .mockReturnValueOnce(staleLoad.promise)
      .mockResolvedValueOnce(winningResponse);
    let staleRequest!: Promise<void>;
    await act(async () => {
      staleRequest = result.current.requestNewNodePlacement(newDevice.id);
      await Promise.resolve();
    });

    await act(async () => {
      await result.current.loadTopology(true);
    });
    const winningPosition = result.current.nodes.find((node) => node.id === newDevice.id)?.position;
    expect(winningPosition).toBeDefined();
    expect(reactFlow.screenToFlowPosition).toHaveBeenCalledTimes(1);

    await act(async () => {
      staleLoad.resolve(
        canvasTopologyOkResponse({
          devices: [mockDevice(), newDevice],
          topology_version: 'topo-race-stale',
        }),
      );
      await staleRequest;
      await Promise.resolve();
    });

    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(winningResponse);
    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(result.current.nodes.find((node) => node.id === newDevice.id)?.position).toEqual(
      winningPosition,
    );
    expect(reactFlow.screenToFlowPosition).toHaveBeenCalledTimes(1);
  });

  it('rejects an older placement load that becomes stale while awaiting edge migration', async () => {
    const staleBaseDevice = mockDevice({
      hostname: 'stale-router',
      sys_name: 'stale-router',
    });
    const winningBaseDevice = mockDevice({
      hostname: 'winning-router',
      sys_name: 'winning-router',
    });
    const staleTargetDevice = mockDevice({
      id: 'dev-post-migration-race',
      hostname: 'stale-target',
      ip: '10.0.0.58',
      sys_name: 'stale-target',
    });
    const winningTargetDevice = {
      ...staleTargetDevice,
      hostname: 'winning-target',
      sys_name: 'winning-target',
    };
    const migrationEntered = deferred<void>();
    const migrationRelease = deferred<{ status: 'not-run'; appliedCount: 0 }>();
    const staleResponse = {
      ...canvasTopologyOkResponse({
        devices: [staleBaseDevice, staleTargetDevice],
        topology_version: 'topo-post-migration-stale',
      }),
      etag: '"topo-post-migration-stale"',
    };
    const winningResponse = {
      ...canvasTopologyOkResponse({
        devices: [winningBaseDevice, winningTargetDevice],
        topology_version: 'topo-post-migration-winner',
      }),
      etag: '"topo-post-migration-winner"',
    };
    const { result, reactFlow } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    positionMocks.savePositions.mockClear();
    vi.mocked(reactFlow.screenToFlowPosition).mockClear();
    vi.mocked(fetchCanvasTopology).mockClear();
    vi.mocked(fetchCanvasTopology)
      .mockResolvedValueOnce(staleResponse)
      .mockImplementationOnce((etag?: string) => {
        if (etag === staleResponse.etag) {
          return Promise.resolve({
            status: 'not-modified' as const,
            etag,
          });
        }
        return Promise.resolve(winningResponse);
      });
    manualEdgeMigrationOrchestratorControl.runOverride = () => {
      manualEdgeMigrationOrchestratorControl.runOverride = null;
      migrationEntered.resolve();
      return migrationRelease.promise;
    };

    let staleRequest!: Promise<void>;
    await act(async () => {
      staleRequest = result.current.requestNewNodePlacement(staleTargetDevice.id);
      await migrationEntered.promise;
    });

    await act(async () => {
      await result.current.loadTopology(true);
    });

    await act(async () => {
      migrationRelease.resolve({ status: 'not-run', appliedCount: 0 });
      await staleRequest;
      await Promise.resolve();
    });

    expect(fetchCanvasTopology).toHaveBeenNthCalledWith(2, undefined, expect.any(AbortSignal));
    const winningPosition = result.current.nodes.find(
      (node) => node.id === winningTargetDevice.id,
    )?.position;
    expect(winningPosition).toBeDefined();
    expect(reactFlow.screenToFlowPosition).toHaveBeenCalledTimes(1);
    expect(positionMocks.savePositions).toHaveBeenCalledTimes(1);
    expect(result.current.devices.find((device) => device.id === 'dev-1')?.hostname).toBe(
      'winning-router',
    );
    expect(
      result.current.nodes.find((node) => node.id === winningTargetDevice.id)?.data.device.hostname,
    ).toBe('winning-target');
    expect(
      result.current.nodes.find((node) => node.id === winningTargetDevice.id)?.position,
    ).toEqual(winningPosition);
    expect(reactFlow.screenToFlowPosition).toHaveBeenCalledTimes(1);
    expect(positionMocks.savePositions).toHaveBeenCalledTimes(1);

    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(winningResponse);
    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(fetchCanvasTopology).toHaveBeenNthCalledWith(
      3,
      winningResponse.etag,
      expect.any(AbortSignal),
    );
    expect(
      result.current.nodes.find((node) => node.id === winningTargetDevice.id)?.position,
    ).toEqual(winningPosition);
    expect(reactFlow.screenToFlowPosition).toHaveBeenCalledTimes(1);
  });

  it('keeps pending placement scoped to the map that requested it', async () => {
    const map1Device = mockDevice({
      id: 'map-1-existing',
      hostname: 'map-1-existing',
      ip: '10.0.1.1',
      sys_name: 'map-1-existing',
    });
    const isolatedTarget = mockDevice({
      id: 'map-1-target',
      hostname: 'map-1-target',
      ip: '10.0.1.2',
      sys_name: 'map-1-target',
    });
    vi.mocked(fetchCanvasMapBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        devices: [map1Device],
        topology_version: 'topo-map-1-initial',
      }),
    );
    const { result, rerender, reactFlow } = renderUseCanvasData(null, null, {
      mapId: 'map-1',
      mapName: 'Map 1',
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    vi.mocked(fetchCanvasMapTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [map1Device],
        topology_version: 'topo-map-1-target-absent',
      }),
    );
    await act(async () => {
      await result.current.requestNewNodePlacement(isolatedTarget.id);
    });

    vi.mocked(fetchCanvasMapTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [isolatedTarget],
        positions: {
          [isolatedTarget.id]: {
            device_id: isolatedTarget.id,
            x: 9000,
            y: 9000,
            pinned: true,
          },
        },
        topology_version: 'topo-map-2',
      }),
    );
    await act(async () => {
      rerender({
        currentSnapshot: null,
        currentMapId: 'map-2',
        currentMapName: 'Map 2',
      });
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes.find((node) => node.id === isolatedTarget.id)?.position).toEqual({
      x: 9000,
      y: 9000,
    });
    expect(reactFlow.screenToFlowPosition).not.toHaveBeenCalled();
  });

  it('does not fit while pending placement waits for canvas geometry', async () => {
    const pendingDevice = mockDevice({
      hostname: 'router-pending-geometry',
      sys_name: 'router-pending-geometry',
    });
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        devices: [],
        topology_version: 'topo-empty-before-pending-placement',
      }),
    );
    const getCanvasClientRect = vi.fn((): ScreenRect | null => null);
    const { result, reactFlow } = renderUseCanvasData(null, null, { getCanvasClientRect });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    vi.mocked(reactFlow.fitView).mockClear();
    vi.mocked(reactFlow.screenToFlowPosition).mockClear();
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [pendingDevice],
        topology_version: 'topo-pending-placement-without-geometry',
      }),
    );

    await act(async () => {
      await result.current.requestNewNodePlacement(pendingDevice.id);
    });

    expect(result.current.nodes.find((node) => node.id === pendingDevice.id)).toBeDefined();
    expect(reactFlow.screenToFlowPosition).not.toHaveBeenCalled();
    expect(reactFlow.fitView).not.toHaveBeenCalled();
  });

  it('retains placement intent when canvas geometry is invalid', async () => {
    const targetDevice = mockDevice({
      id: 'dev-invalid-geometry',
      hostname: 'router-invalid-geometry',
      ip: '10.0.0.55',
      sys_name: 'router-invalid-geometry',
    });
    vi.mocked(fetchDevices).mockResolvedValueOnce([mockDevice(), targetDevice]);
    const getCanvasClientRect = vi.fn((): ScreenRect | null => ({
      x: 100,
      y: 60,
      width: 0,
      height: 700,
    }));
    const { result, reactFlow } = renderUseCanvasData(null, null, { getCanvasClientRect });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    await act(async () => {
      result.current.setNodesForTest((currentNodes) =>
        currentNodes.map((node) =>
          node.id === targetDevice.id ? { ...node, position: { x: 9000, y: 9000 } } : node,
        ),
      );
    });
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [mockDevice(), targetDevice],
        topology_version: 'topo-invalid-geometry',
      }),
    );

    await act(async () => {
      await result.current.requestNewNodePlacement(targetDevice.id);
    });

    expect(result.current.nodes.find((node) => node.id === targetDevice.id)?.position).toEqual({
      x: 9000,
      y: 9000,
    });
    expect(reactFlow.screenToFlowPosition).not.toHaveBeenCalled();

    getCanvasClientRect.mockReturnValue({ x: 100, y: 60, width: 1000, height: 700 });
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [mockDevice(), targetDevice],
        topology_version: 'topo-valid-geometry',
      }),
    );
    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(result.current.nodes.find((node) => node.id === targetDevice.id)?.position).not.toEqual({
      x: 9000,
      y: 9000,
    });
    expect(reactFlow.screenToFlowPosition).toHaveBeenCalledTimes(1);
  });

  it('places and persists two pending device IDs exactly once each', async () => {
    const firstDevice = mockDevice({
      id: 'dev-pending-a',
      hostname: 'router-pending-a',
      ip: '10.0.0.56',
      sys_name: 'router-pending-a',
    });
    const secondDevice = mockDevice({
      id: 'dev-pending-b',
      hostname: 'router-pending-b',
      ip: '10.0.0.57',
      sys_name: 'router-pending-b',
    });
    const staleLoad = deferred<CanvasTopologyFetchResult>();
    const { result, reactFlow } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    positionMocks.savePositions.mockClear();
    vi.mocked(fetchCanvasTopology)
      .mockReturnValueOnce(staleLoad.promise)
      .mockResolvedValueOnce(
        canvasTopologyOkResponse({
          devices: [mockDevice(), firstDevice, secondDevice],
          topology_version: 'topo-two-pending',
        }),
      );
    let firstRequest!: Promise<void>;
    await act(async () => {
      firstRequest = result.current.requestNewNodePlacement(firstDevice.id);
      await Promise.resolve();
    });
    await act(async () => {
      await result.current.requestNewNodePlacement(secondDevice.id);
    });
    await act(async () => {
      staleLoad.resolve(
        canvasTopologyOkResponse({
          devices: [mockDevice(), firstDevice, secondDevice],
          topology_version: 'topo-two-pending-stale',
        }),
      );
      await firstRequest;
      await Promise.resolve();
    });

    expect(result.current.nodes.find((node) => node.id === firstDevice.id)).toBeDefined();
    expect(result.current.nodes.find((node) => node.id === secondDevice.id)).toBeDefined();
    expect(reactFlow.screenToFlowPosition).toHaveBeenCalledTimes(2);
    expect(positionMocks.savePositions).toHaveBeenCalledTimes(1);
    const savedPayload = positionMocks.savePositions.mock.calls[0]?.[0] ?? [];
    expect(savedPayload.filter((position) => position.device_id === firstDevice.id)).toHaveLength(
      1,
    );
    expect(savedPayload.filter((position) => position.device_id === secondDevice.id)).toHaveLength(
      1,
    );
  });

  it('atomically places an imported batch, preserves existing positions, and fits after save', async () => {
    const firstDevice = mockDevice({
      id: 'import-a',
      hostname: 'import-a',
      ip: '192.0.2.81',
      sys_name: 'import-a',
    });
    const secondDevice = mockDevice({
      id: 'import-b',
      hostname: 'import-b',
      ip: '192.0.2.82',
      sys_name: 'import-b',
    });
    const { result, reactFlow } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    const existingPosition = result.current.nodes.find((node) => node.id === 'dev-1')?.position;
    const fitViewCallsBeforeImport = vi.mocked(reactFlow.fitView).mock.calls.length;
    positionMocks.savePositions.mockClear();
    positionMocks.savePositionsImmediately.mockClear();
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [mockDevice(), firstDevice, secondDevice],
        topology_version: 'topo-imported-batch',
      }),
    );

    let outcome: unknown;
    await act(async () => {
      outcome = await result.current.requestImportedNodePlacement([
        secondDevice.id,
        firstDevice.id,
      ]);
    });

    expect(outcome).toBe('applied');
    expect(result.current.nodes.find((node) => node.id === 'dev-1')?.position).toEqual(
      existingPosition,
    );
    expect(result.current.nodes.find((node) => node.id === firstDevice.id)).toBeDefined();
    expect(result.current.nodes.find((node) => node.id === secondDevice.id)).toBeDefined();
    expect(positionMocks.savePositions).not.toHaveBeenCalled();
    expect(positionMocks.savePositionsImmediately).toHaveBeenCalledTimes(1);
    expect(positionMocks.savePositionsImmediately).toHaveBeenCalledWith(
      expect.arrayContaining([
        expect.objectContaining({ device_id: 'dev-1' }),
        expect.objectContaining({ device_id: firstDevice.id }),
        expect.objectContaining({ device_id: secondDevice.id }),
      ]),
    );
    expect(reactFlow.fitView).toHaveBeenCalledTimes(fitViewCallsBeforeImport + 1);
  });

  it('does not apply an imported topology load that becomes stale while its save is pending', async () => {
    const importedDevice = mockDevice({
      id: 'import-stale-save',
      hostname: 'import-stale-save',
      ip: '192.0.2.86',
      sys_name: 'import-stale-save',
    });
    const nextMapDevice = mockDevice({
      id: 'next-map-device',
      hostname: 'next-map-device',
      ip: '192.0.2.87',
      sys_name: 'next-map-device',
    });
    const immediateSave = deferred<boolean>();
    const { result, rerender } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [mockDevice(), importedDevice],
        topology_version: 'topo-import-stale-save',
      }),
    );
    vi.mocked(fetchCanvasMapTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [nextMapDevice],
        topology_version: 'topo-next-map',
      }),
    );
    positionMocks.savePositionsImmediately.mockReturnValueOnce(immediateSave.promise);

    let placementPromise!: Promise<'applied' | 'pending' | 'failed'>;
    await act(async () => {
      placementPromise = result.current.requestImportedNodePlacement([importedDevice.id]);
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(positionMocks.savePositionsImmediately).toHaveBeenCalledOnce();

    rerender({
      currentSnapshot: null,
      currentMapId: 'map-2',
      currentMapName: 'Map 2',
    });
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(result.current.nodes.map((node) => node.id)).toEqual([nextMapDevice.id]);

    let outcome: unknown;
    await act(async () => {
      immediateSave.resolve(true);
      outcome = await placementPromise;
    });

    expect(outcome).toBe('pending');
    expect(result.current.nodes.map((node) => node.id)).toEqual([nextMapDevice.id]);
  });

  it('keeps an imported placement pending until every requested device reaches topology', async () => {
    const importedDevice = mockDevice({
      id: 'import-late',
      hostname: 'import-late',
      ip: '192.0.2.83',
      sys_name: 'import-late',
    });
    const { result, reactFlow } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    const fitViewCallsBeforeImport = vi.mocked(reactFlow.fitView).mock.calls.length;
    positionMocks.savePositionsImmediately.mockClear();
    vi.mocked(fetchCanvasTopology)
      .mockResolvedValueOnce(
        canvasTopologyOkResponse({
          devices: [mockDevice()],
          topology_version: 'topo-before-import-visible',
        }),
      )
      .mockResolvedValueOnce(
        canvasTopologyOkResponse({
          devices: [mockDevice(), importedDevice],
          topology_version: 'topo-import-visible',
        }),
      );

    let firstOutcome: unknown;
    await act(async () => {
      firstOutcome = await result.current.requestImportedNodePlacement([importedDevice.id]);
    });

    expect(firstOutcome).toBe('pending');
    expect(positionMocks.savePositionsImmediately).not.toHaveBeenCalled();
    expect(reactFlow.fitView).toHaveBeenCalledTimes(fitViewCallsBeforeImport);

    let retryOutcome: unknown;
    await act(async () => {
      retryOutcome = await result.current.requestImportedNodePlacement([importedDevice.id]);
    });

    expect(retryOutcome).toBe('applied');
    expect(positionMocks.savePositionsImmediately).toHaveBeenCalledTimes(1);
    expect(reactFlow.fitView).toHaveBeenCalledTimes(fitViewCallsBeforeImport + 1);
  });

  it('does not replay an imported batch that was already persisted on the map', async () => {
    const importedDevice = mockDevice({
      id: 'import-once',
      hostname: 'import-once',
      ip: '192.0.2.85',
      sys_name: 'import-once',
    });
    const { result } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    vi.mocked(fetchCanvasTopology).mockClear();
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [mockDevice(), importedDevice],
        topology_version: 'topo-import-once',
      }),
    );
    positionMocks.savePositionsImmediately.mockClear();

    let firstOutcome: unknown;
    let repeatedOutcome: unknown;
    await act(async () => {
      firstOutcome = await result.current.requestImportedNodePlacement([importedDevice.id]);
      repeatedOutcome = await result.current.requestImportedNodePlacement([importedDevice.id]);
    });

    expect(firstOutcome).toBe('applied');
    expect(repeatedOutcome).toBe('applied');
    expect(positionMocks.savePositionsImmediately).toHaveBeenCalledTimes(1);
    expect(fetchCanvasTopology).toHaveBeenCalledTimes(1);
  });

  it('does not consume or fit a failed imported placement save and succeeds on retry', async () => {
    const importedDevice = mockDevice({
      id: 'import-retry',
      hostname: 'import-retry',
      ip: '192.0.2.84',
      sys_name: 'import-retry',
    });
    const topology = canvasTopologyOkResponse({
      devices: [mockDevice(), importedDevice],
      topology_version: 'topo-import-retry',
    });
    const { result, reactFlow } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    const nodesBeforeFailure = result.current.nodes;
    const fitViewCallsBeforeImport = vi.mocked(reactFlow.fitView).mock.calls.length;
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(topology).mockResolvedValueOnce(topology);
    positionMocks.savePositionsImmediately
      .mockRejectedValueOnce(new Error('position store unavailable'))
      .mockResolvedValueOnce(true);

    let firstOutcome: unknown;
    await act(async () => {
      firstOutcome = await result.current.requestImportedNodePlacement([importedDevice.id]);
    });

    expect(firstOutcome).toBe('failed');
    expect(result.current.nodes).toEqual(nodesBeforeFailure);
    expect(result.current.error).toBe('position store unavailable');
    expect(reactFlow.fitView).toHaveBeenCalledTimes(fitViewCallsBeforeImport);

    let retryOutcome: unknown;
    await act(async () => {
      retryOutcome = await result.current.requestImportedNodePlacement([importedDevice.id]);
    });

    expect(retryOutcome).toBe('applied');
    expect(result.current.nodes.find((node) => node.id === importedDevice.id)).toBeDefined();
    expect(positionMocks.savePositionsImmediately).toHaveBeenCalledTimes(2);
    expect(reactFlow.fitView).toHaveBeenCalledTimes(fitViewCallsBeforeImport + 1);
  });

  it('only places newly added devices and preserves existing positioned nodes', async () => {
    vi.mocked(fetchDevices)
      .mockResolvedValueOnce([mockDevice()])
      .mockResolvedValueOnce([
        mockDevice(),
        mockDevice({
          id: 'dev-2',
          hostname: 'router-02',
          ip: '10.0.0.2',
          sys_name: 'router-02',
        }),
      ]);
    vi.mocked(computeForceLayout)
      .mockReturnValueOnce(new Map([['dev-1', { x: 120, y: 180 }]]))
      .mockReturnValueOnce(new Map([['dev-2', { x: 320, y: 420 }]]));

    const { result, reactFlow } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    vi.mocked(computeForceLayout).mockClear();
    expect(result.current.nodes.find((node) => node.id === 'dev-1')?.position).toEqual({
      x: 120,
      y: 180,
    });

    await act(async () => {
      await result.current.loadTopology(true);
    });

    expect(computeForceLayout).toHaveBeenCalledTimes(1);
    expect(vi.mocked(computeForceLayout).mock.calls[0]?.[0]).toEqual([
      expect.objectContaining({ id: 'dev-2' }),
    ]);
    expect(result.current.nodes.find((node) => node.id === 'dev-1')?.position).toEqual({
      x: 120,
      y: 180,
    });
    expect(result.current.nodes.find((node) => node.id === 'dev-2')?.position).toEqual({
      x: 320,
      y: 420,
    });
    expect(reactFlow.fitView).toHaveBeenCalledTimes(1);
    expect(reactFlow.fitView).toHaveBeenCalledWith({
      padding: { top: '96px', right: 0.08, bottom: 0.08, left: 0.08 },
      duration: 320,
    });
  });

  it('coalesces reconnect, resync, and topology-changed events into one structural refresh pass', async () => {
    const { result } = renderUseCanvasData(mockSnapshot());

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    vi.mocked(fetchDevices).mockClear();
    vi.mocked(fetchLinks).mockClear();

    await act(async () => {
      window.dispatchEvent(new Event('backend-reconnected'));
      window.dispatchEvent(new Event('backend-resync-required'));
      window.dispatchEvent(new Event('topology-changed'));
      await vi.advanceTimersByTimeAsync(250);
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchDevices).toHaveBeenCalledTimes(1);
    expect(fetchLinks).toHaveBeenCalledTimes(1);
    expect(result.current.topologyRecoveryNotice).toMatchObject({
      tone: 'success',
      message: 'Topology refreshed',
    });
  });

  it('keeps the current graph visible and shows a retry notice when structural refresh fails', async () => {
    const { result } = renderUseCanvasData(mockSnapshot());

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes).toHaveLength(1);
    vi.mocked(fetchDevices).mockRejectedValueOnce(new Error('backend unavailable') as never);

    await act(async () => {
      window.dispatchEvent(new Event('backend-reconnected'));
      await vi.advanceTimersByTimeAsync(250);
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes).toHaveLength(1);
    expect(result.current.error).toBeNull();
    expect(result.current.topologyRecoveryNotice).toMatchObject({
      tone: 'warning',
      message: 'Live topology refresh delayed',
      actionLabel: 'Retry topology refresh',
    });
  });

  it('records stable topology and snapshot measurements without relayout on unchanged reconnects', async () => {
    const { rerender, reactFlow } = renderUseCanvasData(mockSnapshot());

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(canvasMetrics()).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ name: 'theia:canvas:topology-load', trigger: 'initial_load' }),
        expect.objectContaining({ name: 'theia:canvas:layout', trigger: 'initial_load' }),
        expect.objectContaining({ name: 'theia:canvas:snapshot-apply', trigger: 'snapshot' }),
      ]),
    );

    await act(async () => {
      window.dispatchEvent(new Event('backend-reconnected'));
      await vi.advanceTimersByTimeAsync(250);
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(canvasMetrics()).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          name: 'theia:canvas:topology-load',
          trigger: 'backend_reconnected',
        }),
      ]),
    );
    expect(canvasMetrics()).not.toEqual(
      expect.arrayContaining([
        expect.objectContaining({ name: 'theia:canvas:layout', trigger: 'backend_reconnected' }),
      ]),
    );
    expect(reactFlow.fitView).toHaveBeenCalledTimes(1);

    rerender({
      currentSnapshot: mockSnapshot({
        devices: {
          'dev-1': {
            ...mockSnapshot().devices['dev-1'],
            operational_status: 'down',
          },
        },
      }),
    });

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(canvasMetrics()).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ name: 'theia:canvas:snapshot-apply', trigger: 'snapshot' }),
      ]),
    );
    expect(canvasMetrics().every((measurement) => typeof measurement.durationMs === 'number')).toBe(
      true,
    );
  });

  it('aborts in-flight topology loads on unmount and does not schedule fitView', async () => {
    const pendingBootstrap = deferred<{
      topology: ReturnType<typeof canvasBootstrapResponse>['topology'];
    }>();
    let capturedSignal: AbortSignal | undefined;
    vi.mocked(fetchCanvasBootstrap).mockImplementationOnce((options) => {
      capturedSignal = options?.signal;
      return pendingBootstrap.promise;
    });

    const { unmount, reactFlow } = renderUseCanvasData(null);

    await act(async () => {
      await Promise.resolve();
    });
    expect(capturedSignal).toBeInstanceOf(AbortSignal);
    expect(capturedSignal?.aborted).toBe(false);

    unmount();
    expect(capturedSignal?.aborted).toBe(true);

    await act(async () => {
      pendingBootstrap.resolve(canvasBootstrapResponse());
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(reactFlow.fitView).not.toHaveBeenCalled();
  });

  it('reconciles a newer WebSocket snapshot that arrives while loadTopology awaits async saves', async () => {
    const saveGate = deferred<boolean>();
    positionMocks.savePositionsImmediately.mockReturnValueOnce(saveGate.promise);
    const initialSnapshot = mockSnapshot({
      devices: {
        'dev-1': {
          ...mockSnapshot().devices['dev-1'],
          operational_status: 'up',
          cpu_percent: 25,
        },
      },
    });
    const newerSnapshot = mockSnapshot({
      devices: {
        'dev-1': {
          ...mockSnapshot().devices['dev-1'],
          operational_status: 'down',
          cpu_percent: 95,
        },
      },
    });
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        devices: [mockDevice({ id: 'dev-1' })],
        positions: {},
        runtime_snapshot: initialSnapshot,
      }),
    );
    vi.mocked(fetchCanvasTopology).mockResolvedValueOnce(
      canvasTopologyOkResponse({
        devices: [mockDevice({ id: 'dev-1' })],
        positions: {},
        runtime_snapshot: initialSnapshot,
      }),
    );

    const { result, rerender } = renderUseCanvasData(initialSnapshot);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    let placementPromise: Promise<'applied' | 'pending' | 'failed'> | undefined;
    await act(async () => {
      placementPromise = result.current.requestImportedNodePlacement(['dev-1']);
      await Promise.resolve();
      await Promise.resolve();
    });

    // Newer WS snapshot arrives while savePositionsImmediately is still awaiting.
    rerender({ currentSnapshot: newerSnapshot });
    await act(async () => {
      await Promise.resolve();
    });

    await act(async () => {
      saveGate.resolve(true);
      await placementPromise;
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(result.current.nodes[0]?.data.runtime.status).toBe('down');
    expect(result.current.nodes[0]?.data.runtime.metrics?.cpu_percent).toBe(95);
  });

  it('pins multiple dragged nodes in one updateNodePositions batch without dropping concurrent data', async () => {
    vi.mocked(fetchCanvasBootstrap).mockResolvedValueOnce(
      canvasBootstrapResponse({
        devices: [mockDevice({ id: 'dev-1' }), mockDevice({ id: 'dev-2' })],
        positions: {
          'dev-1': { device_id: 'dev-1', x: 10, y: 20, pinned: false },
          'dev-2': { device_id: 'dev-2', x: 100, y: 200, pinned: false },
        },
      }),
    );

    const { result } = renderUseCanvasData(mockSnapshot());
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    positionMocks.savePositions.mockClear();

    await act(async () => {
      result.current.updateNodePositions([
        { deviceId: 'dev-1', position: { x: 50, y: 60 } },
        { deviceId: 'dev-2', position: { x: 150, y: 260 } },
      ]);
    });

    expect(result.current.nodes[0]).toMatchObject({
      id: 'dev-1',
      position: { x: 50, y: 60 },
      data: { pinned: true },
    });
    expect(result.current.nodes[1]).toMatchObject({
      id: 'dev-2',
      position: { x: 150, y: 260 },
      data: { pinned: true },
    });
    expect(positionMocks.savePositions).toHaveBeenCalledWith([
      { device_id: 'dev-1', x: 50, y: 60, pinned: true },
      { device_id: 'dev-2', x: 150, y: 260, pinned: true },
    ]);
  });
});
