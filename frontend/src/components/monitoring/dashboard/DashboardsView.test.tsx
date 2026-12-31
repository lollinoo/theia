/**
 * Vitest suite for DashboardsView end-to-end interactions: catalog filtering, RBAC gating,
 * Clone/Delete ConfirmDialog, collapsible rows, variable bar query interpolation,
 * brush-zoom Undo stack, Open Matching Logs correlation, and StrictMode deep-link hydration.
 */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { StrictMode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  MonitoringDashboard,
  MonitoringDashboardSummary,
} from '../../../api/monitoringDashboards';
import type { MonitoringDatasource } from '../../../api/monitoringDatasources';
import { ThemeProvider } from '../../../contexts/ThemeContext';
import type { Area, CanvasMap, Device } from '../../../types/api';
import { BUILTIN_DASHBOARD_UIDS } from '../drilldown';
import { DashboardsView } from './DashboardsView';

let activePermissions: string[] = ['monitoring:read', 'logs:read'];

vi.mock('../../../contexts/AuthContext', () => ({
  useAuth: () => ({
    hasPermission: (perm: string) => activePermissions.includes(perm),
  }),
}));

const mockListDashboards = vi.fn();
const mockGetDashboard = vi.fn();
const mockCloneDashboard = vi.fn();
const mockDeleteDashboard = vi.fn();

vi.mock('../../../api/monitoringDashboards', async () => {
  const actual = await vi.importActual<typeof import('../../../api/monitoringDashboards')>(
    '../../../api/monitoringDashboards',
  );
  return {
    ...actual,
    listMonitoringDashboards: (...args: unknown[]) => mockListDashboards(...args),
    getMonitoringDashboard: (...args: unknown[]) => mockGetDashboard(...args),
    cloneMonitoringDashboard: (...args: unknown[]) => mockCloneDashboard(...args),
    deleteMonitoringDashboard: (...args: unknown[]) => mockDeleteDashboard(...args),
  };
});

const mockQueryMonitoringMetrics = vi.fn();
const mockFetchLabelValues = vi.fn();
vi.mock('../../../api/monitoringDatasources', async () => {
  const actual = await vi.importActual<typeof import('../../../api/monitoringDatasources')>(
    '../../../api/monitoringDatasources',
  );
  return {
    ...actual,
    queryMonitoringMetrics: (...args: unknown[]) => mockQueryMonitoringMetrics(...args),
    fetchMonitoringMetricLabelValues: (...args: unknown[]) => mockFetchLabelValues(...args),
  };
});

// Self-contained ECharts mock capturing ZRender pointer listeners for brush-zoom tests.
interface ZrMockState {
  testId: string;
  listeners: Record<string, Array<(evt: Record<string, unknown>) => void>>;
  convertFromPixel: (finder: unknown, pixelX: number) => number;
}
const zrStates = new Map<string, ZrMockState>();

vi.mock('../charts/echartsCore', () => {
  return {
    echarts: { connect: vi.fn(), disconnect: vi.fn() },
    initChart: (dom: HTMLElement) => {
      const testId = dom.parentElement?.getAttribute('data-testid') ?? 'chart';
      const state: ZrMockState = {
        testId,
        listeners: {},
        convertFromPixel: (_finder, pixelX) =>
          Date.parse('2026-12-31T00:00:00.000Z') + pixelX * 10_000,
      };
      zrStates.set(testId, state);
      const zr = {
        on: (event: string, fn: (evt: Record<string, unknown>) => void) => {
          state.listeners[event] = [...(state.listeners[event] ?? []), fn];
        },
        off: (event: string, fn: (evt: Record<string, unknown>) => void) => {
          state.listeners[event] = (state.listeners[event] ?? []).filter((f) => f !== fn);
        },
      };
      return {
        group: '',
        setOption: vi.fn(),
        resize: vi.fn(),
        dispose: vi.fn(),
        on: vi.fn(),
        off: vi.fn(),
        dispatchAction: vi.fn(),
        convertFromPixel: (finder: unknown, px: number) => state.convertFromPixel(finder, px),
        containPixel: () => true,
        getZr: () => zr,
      };
    },
    connectChartGroup: vi.fn(),
    disconnectChartGroup: vi.fn(),
    getChartGroupCount: vi.fn(() => 0),
  };
});

function triggerBrushZoom(testId: string, startPx: number, endPx: number) {
  const state = zrStates.get(testId);
  if (!state) {
    throw new Error(`Expected mocked ZRender instance for "${testId}"`);
  }
  const emit = (type: string, evt: Record<string, unknown>) => {
    for (const fn of state.listeners[type] ?? []) {
      fn(evt);
    }
  };
  act(() => {
    emit('mousedown', { offsetX: startPx, offsetY: 40 });
    emit('mousemove', { offsetX: endPx, offsetY: 40 });
    emit('mouseup', { offsetX: endPx, offsetY: 40 });
  });
}

class MockResizeObserver {
  observe = vi.fn();
  unobserve = vi.fn();
  disconnect = vi.fn();
}

// Immediately mark panels intersecting so Viewer tests render all uncollapsed panels.
class ImmediateIntersectionObserver {
  private readonly callback: IntersectionObserverCallback;
  constructor(callback: IntersectionObserverCallback) {
    this.callback = callback;
  }
  observe(target: Element) {
    this.callback(
      [{ isIntersecting: true, target, intersectionRatio: 1 } as IntersectionObserverEntry],
      this as unknown as IntersectionObserver,
    );
  }
  unobserve() {}
  disconnect() {}
}

const DEV_1_ID = '11111111-1111-4111-8111-111111111111';
const DEV_2_ID = '22222222-2222-4222-8222-222222222222';
const AREA_1_ID = 'area-backbone';
const AREA_2_ID = 'area-access';

const sampleDevices: Device[] = [
  {
    id: DEV_1_ID,
    hostname: 'core-rtr-1',
    ip: '10.0.0.1',
    addresses: [],
    probe_ports: null,
    device_type: 'router',
    poll_class: 'core',
    poll_interval_override: null,
    polling_enabled: true,
    status: 'up',
    sys_name: 'core-rtr-1',
    sys_descr: 'RouterOS',
    hardware_model: 'CCR2004',
    vendor: 'mikrotik',
    managed: true,
    interfaces: [],
    area_ids: [AREA_1_ID],
    backup_supported: true,
    metrics_source: 'snmp',
    prometheus_label_name: 'instance',
    prometheus_label_value: '10.0.0.1',
  },
  {
    id: DEV_2_ID,
    hostname: 'edge-rtr-2',
    ip: '10.0.0.2',
    addresses: [],
    probe_ports: null,
    device_type: 'router',
    poll_class: 'core',
    poll_interval_override: null,
    polling_enabled: true,
    status: 'up',
    sys_name: 'edge-rtr-2',
    sys_descr: 'RouterOS',
    hardware_model: 'RB5009',
    vendor: 'mikrotik',
    managed: true,
    interfaces: [],
    area_ids: [AREA_2_ID],
    backup_supported: true,
    metrics_source: 'snmp',
    prometheus_label_name: 'instance',
    prometheus_label_value: '10.0.0.2',
  },
];

const sampleAreas: Area[] = [
  {
    id: AREA_1_ID,
    name: 'Backbone',
    description: '',
    color: '#00E676',
    device_count: 1,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
  {
    id: AREA_2_ID,
    name: 'Access',
    description: '',
    color: '#2979FF',
    device_count: 1,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
];

const sampleMaps: CanvasMap[] = [];
const sampleDatasources: MonitoringDatasource[] = [
  {
    id: 'bundled-vm',
    uid: 'bundled-victoriametrics',
    name: 'VictoriaMetrics',
    kind: 'metrics',
    type: 'victoriametrics',
    url: 'http://victoriametrics:8428',
    is_system: true,
    is_default: true,
    configured: true,
    auth_type: 'none',
    custom_header_names: [],
    has_secret: false,
    tls_skip_verify: false,
    timeout_seconds: 15,
    extra: {},
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
];

const deviceOpsSummary: MonitoringDashboardSummary = {
  id: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
  uid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
  title: 'Device Operations',
  description: 'Router CPU, memory, and interface throughput.',
  folder: 'Operations',
  tags: ['mikrotik', 'snmp'],
  is_builtin: true,
  builtin_version: 1,
  schema_version: 1,
  panel_count: 2,
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
};

const theiaMetricsSummary: MonitoringDashboardSummary = {
  id: BUILTIN_DASHBOARD_UIDS.THEIA_METRICS,
  uid: BUILTIN_DASHBOARD_UIDS.THEIA_METRICS,
  title: 'Theia Metrics',
  description: 'Internal Go runtime and collector metrics.',
  folder: 'Platform',
  tags: ['system', 'self-metrics'],
  is_builtin: true,
  builtin_version: 1,
  required_permission: 'monitoring:system:read',
  schema_version: 1,
  panel_count: 65,
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
};

const customSummary: MonitoringDashboardSummary = {
  id: 'custom-noc-1',
  uid: 'custom-noc-1',
  title: 'NOC Backbone Watch',
  description: 'Operator custom view.',
  folder: 'Custom',
  tags: ['noc', 'wan'],
  is_builtin: false,
  builtin_version: 0,
  schema_version: 1,
  panel_count: 1,
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
};

const deviceOpsFull: MonitoringDashboard = {
  ...deviceOpsSummary,
  spec: {
    time_range: { from: 'now-1h', to: 'now' },
    refresh: '',
    variables: [
      {
        name: 'device_id',
        label: 'Device',
        type: 'topology',
        topology_source: 'device',
        include_all: false,
      },
      {
        name: 'area_id',
        label: 'Area',
        type: 'topology',
        topology_source: 'area',
        include_all: true,
      },
    ],
    panels: [
      {
        id: 'row-compute',
        type: 'row',
        title: 'Compute Section',
        collapsed: false,
        grid_pos: { x: 0, y: 0, w: 24, h: 1 },
      },
      {
        id: 'p-cpu',
        type: 'timeseries',
        title: 'CPU Utilization',
        grid_pos: { x: 0, y: 1, w: 12, h: 6 },
        targets: [
          {
            ref_id: 'A',
            kind: 'metrics',
            expr: 'theia_device_cpu_utilization_percent{device_id="$device_id"}',
          },
        ],
      },
      {
        id: 'row-collapsed',
        type: 'row',
        title: 'Collapsed Sensors',
        collapsed: true,
        grid_pos: { x: 0, y: 7, w: 24, h: 1 },
      },
      {
        id: 'p-temp',
        type: 'stat',
        title: 'Temperature',
        grid_pos: { x: 0, y: 8, w: 6, h: 4 },
        targets: [
          {
            ref_id: 'A',
            kind: 'metrics',
            expr: 'theia_device_temperature_celsius{device_id="$device_id"}',
          },
        ],
      },
    ],
  },
};

describe('DashboardsView', () => {
  beforeEach(() => {
    activePermissions = ['monitoring:read', 'logs:read'];
    zrStates.clear();
    mockListDashboards.mockReset();
    mockGetDashboard.mockReset();
    mockCloneDashboard.mockReset();
    mockDeleteDashboard.mockReset();
    mockQueryMonitoringMetrics.mockReset();
    mockFetchLabelValues.mockReset();

    mockListDashboards.mockResolvedValue({
      items: [deviceOpsSummary, theiaMetricsSummary, customSummary],
      folders: ['Operations', 'Platform', 'Custom'],
    });
    mockGetDashboard.mockResolvedValue(deviceOpsFull);
    mockQueryMonitoringMetrics.mockResolvedValue({
      datasource_id: 'bundled-vm',
      query_type: 'range',
      result_type: 'matrix',
      series: [
        {
          metric: { device_id: DEV_1_ID },
          values: [
            { timestampMs: Date.parse('2026-12-31T00:00:00.000Z'), value: 25 },
            { timestampMs: Date.parse('2026-12-31T00:30:00.000Z'), value: 45 },
          ],
        },
      ],
      duration_ms: 1,
    });

    window.localStorage.setItem('theia-theme', 'dark');
    vi.stubGlobal('ResizeObserver', MockResizeObserver);
    vi.stubGlobal('IntersectionObserver', ImmediateIntersectionObserver);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    window.localStorage.clear();
  });

  it('filters catalog by search, scope pills, and folder pills with RBAC hiding', async () => {
    render(
      <ThemeProvider>
        <DashboardsView
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          datasources={sampleDatasources}
          datasourcesLoading={false}
          canReadLogs={true}
        />
      </ThemeProvider>,
    );

    await waitFor(() => {
      expect(screen.getByText('Device Operations')).toBeInTheDocument();
    });

    // monitoring:system:read missing -> Theia Metrics hidden (and Platform folder hidden)
    expect(screen.queryByText('Theia Metrics')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Platform' })).not.toBeInTheDocument();
    expect(screen.getByText('NOC Backbone Watch')).toBeInTheDocument();

    // !dashboards:write -> Clone and Delete buttons hidden
    expect(screen.queryByRole('button', { name: /Clone/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Delete/ })).not.toBeInTheDocument();

    // Scope pills
    const scopeGroup = screen.getByRole('group', { name: 'Dashboard scope' });
    fireEvent.click(within(scopeGroup).getByRole('button', { name: 'Custom' }));
    expect(screen.queryByText('Device Operations')).not.toBeInTheDocument();
    expect(screen.getByText('NOC Backbone Watch')).toBeInTheDocument();

    fireEvent.click(within(scopeGroup).getByRole('button', { name: 'Built-in' }));
    expect(screen.getByText('Device Operations')).toBeInTheDocument();
    expect(screen.queryByText('NOC Backbone Watch')).not.toBeInTheDocument();

    fireEvent.click(within(scopeGroup).getByRole('button', { name: 'All' }));

    // Folder pill
    const foldersGroup = screen.getByRole('group', { name: 'Dashboard folders' });
    fireEvent.click(within(foldersGroup).getByRole('button', { name: 'Operations' }));
    expect(screen.getByText('Device Operations')).toBeInTheDocument();
    expect(screen.queryByText('NOC Backbone Watch')).not.toBeInTheDocument();

    fireEvent.click(within(foldersGroup).getByRole('button', { name: 'All folders' }));

    // Search + clear
    const searchInput = screen.getByLabelText('Search dashboards');
    fireEvent.change(searchInput, { target: { value: 'backbone' } });
    expect(screen.queryByText('Device Operations')).not.toBeInTheDocument();
    expect(screen.getByText('NOC Backbone Watch')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Clear search' }));
    expect(screen.getByText('Device Operations')).toBeInTheDocument();
  });

  it('shows monitoring:system:read dashboard and enables Clone + ConfirmDialog Delete with dashboards:write', async () => {
    activePermissions = [
      'monitoring:read',
      'logs:read',
      'dashboards:write',
      'monitoring:system:read',
    ];
    const clonedDashboard: MonitoringDashboard = {
      ...deviceOpsFull,
      id: 'cloned-1',
      uid: 'cloned-1',
      title: 'Device Operations (Copy)',
      is_builtin: false,
      builtin_version: 0,
    };
    mockCloneDashboard.mockResolvedValue(clonedDashboard);
    mockDeleteDashboard.mockResolvedValue(undefined);

    render(
      <ThemeProvider>
        <DashboardsView
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          datasources={sampleDatasources}
          datasourcesLoading={false}
          canReadLogs={true}
        />
      </ThemeProvider>,
    );

    await waitFor(() => {
      expect(screen.getByText('Theia Metrics')).toBeInTheDocument();
    });

    // Built-in allows Clone, hides Delete
    const builtInCard = screen.getByText('Device Operations').closest('.flex-col.justify-between')!;
    expect(
      within(builtInCard as HTMLElement).getByRole('button', { name: 'Clone' }),
    ).toBeInTheDocument();
    expect(
      within(builtInCard as HTMLElement).queryByRole('button', { name: 'Delete' }),
    ).not.toBeInTheDocument();

    // Custom allows Delete with ConfirmDialog
    const customCard = screen.getByText('NOC Backbone Watch').closest('.flex-col.justify-between')!;
    fireEvent.click(within(customCard as HTMLElement).getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog');
    expect(within(dialog).getByText(/Delete "NOC Backbone Watch"\?/)).toBeInTheDocument();

    // Cancel aborts deletion
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(mockDeleteDashboard).not.toHaveBeenCalled();

    // Confirm executes deletion and refreshes catalog
    fireEvent.click(within(customCard as HTMLElement).getByRole('button', { name: 'Delete' }));
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Delete' }));
    await waitFor(() => {
      expect(mockDeleteDashboard).toHaveBeenCalledWith('custom-noc-1');
    });

    // Clone on built-in opens cloned dashboard in viewer
    fireEvent.click(within(builtInCard as HTMLElement).getByRole('button', { name: 'Clone' }));
    await waitFor(() => {
      expect(mockCloneDashboard).toHaveBeenCalledWith(BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS);
      expect(screen.getByTestId('dashboard-viewer')).toBeInTheDocument();
      expect(screen.getByText('Device Operations (Copy)')).toBeInTheDocument();
    });
  });

  it('supports collapsible rows, variable updates, brush-zoom Undo stack, and Open Matching Logs correlation', async () => {
    const onOpenLogs = vi.fn();

    render(
      <ThemeProvider>
        <DashboardsView
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          datasources={sampleDatasources}
          datasourcesLoading={false}
          canReadLogs={true}
          onOpenLogs={onOpenLogs}
        />
      </ThemeProvider>,
    );

    await waitFor(() => {
      expect(screen.getByText('Device Operations')).toBeInTheDocument();
    });

    const builtInCard = screen.getByText('Device Operations').closest('.flex-col.justify-between')!;
    fireEvent.click(within(builtInCard as HTMLElement).getByRole('button', { name: 'Open' }));

    await waitFor(() => {
      expect(screen.getByTestId('dashboard-viewer')).toBeInTheDocument();
      expect(screen.getByTestId('dashboard-panel-card-p-cpu')).toBeInTheDocument();
    });

    // Initially collapsed row unmounts its child panel
    expect(screen.queryByTestId('dashboard-panel-card-p-temp')).not.toBeInTheDocument();

    // Expand collapsed row -> mounts child panel
    fireEvent.click(screen.getByRole('button', { name: /Collapsed Sensors/ }));
    await waitFor(() => {
      expect(screen.getByTestId('dashboard-panel-card-p-temp')).toBeInTheDocument();
    });

    // Collapse active Compute Section -> unmounts CPU panel
    fireEvent.click(screen.getByRole('button', { name: /Compute Section/ }));
    expect(screen.queryByTestId('dashboard-panel-card-p-cpu')).not.toBeInTheDocument();

    // Re-expand Compute Section
    fireEvent.click(screen.getByRole('button', { name: /Compute Section/ }));
    await waitFor(() => {
      expect(screen.getByTestId('echarts-timeseries-p-cpu')).toBeInTheDocument();
    });

    // Changing variable bar device & area updates subsequent PromQL queries
    mockQueryMonitoringMetrics.mockClear();
    fireEvent.change(screen.getByLabelText('Device'), { target: { value: DEV_2_ID } });
    fireEvent.change(screen.getByLabelText('Area'), { target: { value: AREA_2_ID } });

    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledWith(
        expect.objectContaining({
          query: `theia_device_cpu_utilization_percent{device_id="${DEV_2_ID}"}`,
        }),
        expect.anything(),
      );
    });

    // Brush-zoom twice onto Undo Zoom history stack (10->110 then 20->60)
    expect(screen.queryByRole('button', { name: 'Undo Zoom' })).not.toBeInTheDocument();
    triggerBrushZoom('echarts-timeseries-p-cpu', 10, 110);
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Undo Zoom' })).toBeInTheDocument();
    });
    const firstZoomStart = new Date(Date.parse('2026-12-31T00:00:00.000Z') + 100_000).toISOString();
    const firstZoomEnd = new Date(Date.parse('2026-12-31T00:00:00.000Z') + 1_100_000).toISOString();

    triggerBrushZoom('echarts-timeseries-p-cpu', 20, 60);
    const secondZoomStart = new Date(
      Date.parse('2026-12-31T00:00:00.000Z') + 200_000,
    ).toISOString();
    const secondZoomEnd = new Date(Date.parse('2026-12-31T00:00:00.000Z') + 600_000).toISOString();

    // Open Matching Logs (toolbar button) forwards zoomed [start, end] + active device & area scope
    const openLogsButton = screen.getAllByRole('button', { name: /Open Matching Logs/ })[0];
    fireEvent.click(openLogsButton);
    expect(onOpenLogs).toHaveBeenLastCalledWith({
      tab: 'logs',
      start: secondZoomStart,
      end: secondZoomEnd,
      deviceId: DEV_2_ID,
      areaId: AREA_2_ID,
      vendor: undefined,
      mapId: undefined,
    });

    // First Undo Zoom restores the first zoom window
    fireEvent.click(screen.getByRole('button', { name: 'Undo Zoom' }));
    fireEvent.click(screen.getAllByRole('button', { name: /Open Matching Logs/ })[0]);
    expect(onOpenLogs).toHaveBeenLastCalledWith({
      tab: 'logs',
      start: firstZoomStart,
      end: firstZoomEnd,
      deviceId: DEV_2_ID,
      areaId: AREA_2_ID,
      vendor: undefined,
      mapId: undefined,
    });

    // Second Undo Zoom pops back to the initial preset and hides Undo Zoom button
    fireEvent.click(screen.getByRole('button', { name: 'Undo Zoom' }));
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Undo Zoom' })).not.toBeInTheDocument();
    });
    expect(screen.getByLabelText('Time range')).toHaveValue('1h');
  });

  it('hydrates deep-link initialTarget cleanly under React.StrictMode double-mount', async () => {
    const start = '2026-12-31T00:10:00.000Z';
    const end = '2026-12-31T00:40:00.000Z';

    render(
      <StrictMode>
        <ThemeProvider>
          <DashboardsView
            devices={sampleDevices}
            areas={sampleAreas}
            savedMaps={sampleMaps}
            datasources={sampleDatasources}
            datasourcesLoading={false}
            canReadLogs={true}
            initialTarget={{
              tab: 'dashboards',
              dashboardUid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
              deviceId: DEV_2_ID,
              areaId: AREA_1_ID,
              start,
              end,
              requestId: 77,
            }}
          />
        </ThemeProvider>
      </StrictMode>,
    );

    await waitFor(() => {
      expect(mockGetDashboard).toHaveBeenCalledWith(
        BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
        expect.anything(),
      );
      expect(screen.getByTestId('dashboard-viewer')).toBeInTheDocument();
    });

    expect(screen.getByLabelText('Device')).toHaveValue(DEV_2_ID);
    expect(screen.getByLabelText('Area')).toHaveValue(AREA_1_ID);
    expect(screen.getByLabelText('Time range')).toHaveValue('custom');

    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledWith(
        expect.objectContaining({
          query: `theia_device_cpu_utilization_percent{device_id="${DEV_2_ID}"}`,
          start,
          end,
        }),
        expect.anything(),
      );
    });
  });

  it('blocks deep-link to monitoring:system:read dashboard when unpermitted', async () => {
    activePermissions = ['monitoring:read', 'logs:read'];

    render(
      <ThemeProvider>
        <DashboardsView
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          datasources={sampleDatasources}
          datasourcesLoading={false}
          canReadLogs={true}
          initialTarget={{
            tab: 'dashboards',
            dashboardUid: BUILTIN_DASHBOARD_UIDS.THEIA_METRICS,
            requestId: 99,
          }}
        />
      </ThemeProvider>,
    );

    await waitFor(() => {
      expect(screen.getByText('Device Operations')).toBeInTheDocument();
    });
    expect(mockGetDashboard).not.toHaveBeenCalled();
    expect(screen.queryByTestId('dashboard-viewer')).not.toBeInTheDocument();
  });

  it('pushes only one Undo Zoom entry per brush drag under React.StrictMode', async () => {
    render(
      <StrictMode>
        <ThemeProvider>
          <DashboardsView
            devices={sampleDevices}
            areas={sampleAreas}
            savedMaps={sampleMaps}
            datasources={sampleDatasources}
            datasourcesLoading={false}
            canReadLogs={true}
            initialTarget={{
              tab: 'dashboards',
              dashboardUid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
              requestId: 101,
            }}
          />
        </ThemeProvider>
      </StrictMode>,
    );

    await waitFor(() => {
      expect(screen.getByTestId('echarts-timeseries-p-cpu')).toBeInTheDocument();
    });

    triggerBrushZoom('echarts-timeseries-p-cpu', 10, 80);
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Undo Zoom' })).toBeInTheDocument();
    });

    // Single Undo Zoom click must pop back to the initial preset (not 2 clicks).
    fireEvent.click(screen.getByRole('button', { name: 'Undo Zoom' }));
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Undo Zoom' })).not.toBeInTheDocument();
    });
  });

  it('auto-commits chained datasource/job/instance variables and normalizes $__all default_value', async () => {
    activePermissions = ['monitoring:read', 'logs:read', 'monitoring:system:read'];
    const chainedDashboard: MonitoringDashboard = {
      ...theiaMetricsSummary,
      spec: {
        time_range: { from: 'now-1h', to: 'now' },
        variables: [
          {
            name: 'datasource',
            label: 'Datasource',
            type: 'datasource',
            datasource_kind: 'metrics',
          },
          {
            name: 'job',
            label: 'Job',
            type: 'query',
            datasource_uid: '$datasource',
            query: 'label_values(up, job)',
          },
          {
            name: 'instance',
            label: 'Instance',
            type: 'query',
            datasource_uid: '$datasource',
            query: 'label_values(up{job="$job"}, instance)',
          },
          {
            name: 'task_kind',
            label: 'Task Kind',
            type: 'custom',
            include_all: true,
            default_value: '$__all',
            options: [{ label: 'essential', value: 'essential' }],
          },
        ],
        panels: [
          {
            id: 'p-up',
            type: 'stat',
            title: 'Target Up',
            grid_pos: { x: 0, y: 0, w: 6, h: 4 },
            targets: [
              {
                ref_id: 'A',
                kind: 'metrics',
                expr: 'up{job="$job",instance="$instance",task_kind=~"$task_kind"}',
              },
            ],
            drilldown: {
              target_tab: 'logs',
              // biome-ignore lint/suspicious/noTemplateCurlyInString: Tests literal ${label.device_id} drilldown placeholder.
              params: { device_id: '${label.device_id}' },
            },
          },
        ],
      },
    };
    mockGetDashboard.mockResolvedValueOnce(chainedDashboard);
    mockFetchLabelValues
      .mockResolvedValueOnce({
        datasource_id: 'bundled-vm',
        label: 'job',
        values: ['theia-backend'],
        duration_ms: 1,
      })
      .mockResolvedValue({
        datasource_id: 'bundled-vm',
        label: 'instance',
        values: ['127.0.0.1:8080'],
        duration_ms: 1,
      });

    const onOpenLogs = vi.fn();
    render(
      <ThemeProvider>
        <DashboardsView
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          datasources={sampleDatasources}
          datasourcesLoading={false}
          canReadLogs={true}
          onOpenLogs={onOpenLogs}
          initialTarget={{
            tab: 'dashboards',
            dashboardUid: BUILTIN_DASHBOARD_UIDS.THEIA_METRICS,
            requestId: 102,
          }}
        />
      </ThemeProvider>,
    );

    await waitFor(() => {
      expect(screen.getByLabelText('Job')).toHaveValue('theia-backend');
      expect(screen.getByLabelText('Instance')).toHaveValue('127.0.0.1:8080');
      expect(screen.getByLabelText('Task Kind')).toHaveValue('__all__');
    });

    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledWith(
        expect.objectContaining({
          query: 'up{job="theia-backend",instance="127.0.0.1:8080",task_kind=~".*"}',
        }),
        expect.anything(),
      );
    });

    // Clicking StatPanel with panel.drilldown resolves ${label.device_id} cleanly without leaking literal placeholder.
    const statBtn = within(screen.getByTestId('panel-stat-p-up')).getByRole('button');
    fireEvent.click(statBtn);
    expect(onOpenLogs).toHaveBeenCalledWith(
      expect.objectContaining({
        tab: 'logs',
        deviceId: DEV_1_ID,
      }),
    );
  });
});
