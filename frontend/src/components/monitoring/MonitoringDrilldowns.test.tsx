/**
 * Integration tests covering all Milestone 3 contextual drill-down entry points,
 * DeviceRow backward compatibility, LogExplorer Loki raw query mode, and
 * MonitoringWorkspace tab switching & cross-tab Metrics -> Logs jumps.
 */
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { MonitoringDatasource } from '../../api/monitoringDatasources';
import { isVictoriaLogsNotConfiguredPayload } from '../../api/monitoringLogs';
import type { Area, CanvasMap, Device, Link } from '../../types/api';
import type { LinkEdgeType } from '../LinkEdge';

let currentPermissions: string[] = ['monitoring:read', 'logs:read', 'datasources:manage'];

vi.mock('../../contexts/AuthContext', () => ({
  useAuth: () => ({
    hasPermission: (permission: string) => currentPermissions.includes(permission),
  }),
}));

vi.mock('../../contexts/ThemeContext', () => ({
  useTheme: () => ({
    theme: 'dark' as const,
    resolvedTheme: 'dark' as const,
    setTheme: vi.fn(),
  }),
  adaptAreaColor: (hex: string) => hex,
}));

const mockFetchDevices = vi.fn<() => Promise<Device[]>>();
const mockFetchAreas = vi.fn<() => Promise<Area[]>>();
vi.mock('../../api/client', () => ({
  fetchDevices: () => mockFetchDevices(),
  fetchAreas: () => mockFetchAreas(),
  fetchDeviceInterfaces: vi.fn().mockResolvedValue([]),
  updateLink: vi.fn(),
  deleteLink: vi.fn(),
  createArea: vi.fn(),
  updateArea: vi.fn(),
  deleteArea: vi.fn(),
  updateDevice: vi.fn(),
  createCanvasMapArea: vi.fn(),
  updateCanvasMapArea: vi.fn(),
  deleteCanvasMapArea: vi.fn(),
  updateCanvasMapDeviceAreas: vi.fn(),
}));

const mockListMonitoringDatasources = vi.fn();
const mockQueryMonitoringMetrics = vi.fn();
const mockFetchMonitoringMetricLabels = vi.fn();
const mockFetchMonitoringMetricLabelValues = vi.fn();
const mockQueryMonitoringRawLogs = vi.fn();

vi.mock('../../api/monitoringDatasources', async () => {
  const actual = await vi.importActual<typeof import('../../api/monitoringDatasources')>(
    '../../api/monitoringDatasources',
  );
  return {
    ...actual,
    listMonitoringDatasources: (...args: unknown[]) => mockListMonitoringDatasources(...args),
    queryMonitoringMetrics: (...args: unknown[]) => mockQueryMonitoringMetrics(...args),
    fetchMonitoringMetricLabels: (...args: unknown[]) => mockFetchMonitoringMetricLabels(...args),
    fetchMonitoringMetricLabelValues: (...args: unknown[]) =>
      mockFetchMonitoringMetricLabelValues(...args),
    queryMonitoringRawLogs: (...args: unknown[]) => mockQueryMonitoringRawLogs(...args),
  };
});

const mockQueryMonitoringLogs = vi.fn();
const mockFetchMonitoringLogHistogram = vi.fn();
const mockFetchMonitoringLogAggregations = vi.fn();
const mockFetchSavedLogQueries = vi.fn();

vi.mock('../../api/monitoringLogs', async () => {
  const actual = await vi.importActual<typeof import('../../api/monitoringLogs')>(
    '../../api/monitoringLogs',
  );
  return {
    ...actual,
    queryMonitoringLogs: (...args: unknown[]) => mockQueryMonitoringLogs(...args),
    fetchMonitoringLogHistogram: (...args: unknown[]) => mockFetchMonitoringLogHistogram(...args),
    fetchMonitoringLogAggregations: (...args: unknown[]) =>
      mockFetchMonitoringLogAggregations(...args),
    fetchSavedLogQueries: (...args: unknown[]) => mockFetchSavedLogQueries(...args),
  };
});

vi.mock('./dashboard/DashboardsView', () => ({
  DashboardsView: ({
    initialTarget,
    onOpenLogs,
    onOpenMetrics,
  }: {
    initialTarget?: { dashboardUid?: string; requestId?: number } | null;
    onOpenLogs?: (target: { tab: 'logs'; deviceId?: string; start?: string; end?: string }) => void;
    onOpenMetrics?: (target: { tab: 'metrics'; query?: string; deviceId?: string }) => void;
  }) => (
    <div data-testid="mock-dashboards-view" data-target-uid={initialTarget?.dashboardUid ?? ''}>
      <span>Dashboards View</span>
      <span data-testid="mock-dashboards-target">{initialTarget?.dashboardUid ?? 'catalog'}</span>
      {onOpenLogs && (
        <button
          type="button"
          onClick={() =>
            onOpenLogs({
              tab: 'logs',
              deviceId: DEV_1_ID,
              start: '2026-12-31T00:15:00.000Z',
              end: '2026-12-31T00:45:00.000Z',
            })
          }
        >
          Jump Dashboard Logs
        </button>
      )}
      {onOpenMetrics && (
        <button
          type="button"
          onClick={() =>
            onOpenMetrics({
              tab: 'metrics',
              query: 'up{job="theia-backend"}',
              deviceId: DEV_1_ID,
            })
          }
        >
          Jump Dashboard Metrics
        </button>
      )}
    </div>
  ),
}));

import { AreaManager } from '../AreaManager';
import { CanvasContextMenus } from '../canvas/CanvasContextMenus';
import { DeviceDetailsPanel } from '../DeviceDetailsPanel';
import { DeviceRow } from '../dashboard/DeviceRow';
import { buildRuntimeDeviceRows } from '../dashboard/runtimeDeviceRows';
import { LinkDetailsPanel } from '../LinkDetailsPanel';
import { AreaSummaryCard } from '../topology-hub/AreaSummaryCard';
import { MapSummaryCard } from '../topology-hub/MapSummaryCard';
import { BUILTIN_DASHBOARD_UIDS } from './drilldown';
import { LogExplorer } from './LogExplorer';
import { MetricsExplorer } from './MetricsExplorer';
import { MonitoringWorkspace } from './MonitoringWorkspace';

const DEV_1_ID = '11111111-1111-4111-8111-111111111111';
const DEV_VIRT_ID = '33333333-3333-4333-8333-333333333333';

function makeDevice(overrides: Partial<Device> = {}): Device {
  return {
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
    area_ids: ['area-1'],
    backup_supported: true,
    metrics_source: 'snmp',
    prometheus_label_name: 'instance',
    prometheus_label_value: '10.0.0.1',
    ...overrides,
  };
}

const realDevice = makeDevice();
const virtualDevice = makeDevice({
  id: DEV_VIRT_ID,
  hostname: 'cloud-wan',
  ip: '',
  device_type: 'virtual',
  vendor: '',
  area_ids: [],
});

const realLink: Link = {
  id: 'link-11111111',
  source_device_id: DEV_1_ID,
  target_device_id: DEV_VIRT_ID,
  source_if_name: 'ether1 (wan)',
  target_if_name: '',
  source_if_speed: 1_000_000_000,
  target_if_speed: 0,
  source_if_oper_status: 'up',
  target_if_oper_status: 'unknown',
  discovery_protocol: 'manual',
};

const virtualOnlyLink: Link = {
  ...realLink,
  id: 'link-virt',
  source_device_id: DEV_VIRT_ID,
  target_device_id: DEV_VIRT_ID,
};

const sampleArea: Area = {
  id: 'area-1',
  name: 'Backbone',
  description: 'Core routers',
  color: '#00E676',
  device_count: 1,
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
};

const sampleMap: CanvasMap = {
  id: 'map-1',
  name: 'Core Map',
  description: 'Primary topology',
  source_area_id: null,
  filter: {},
  is_default: true,
  device_count: 2,
  link_count: 1,
  position_count: 2,
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
};

const vmDatasource: MonitoringDatasource = {
  id: 'bundled-vm',
  uid: 'bundled-victoriametrics',
  name: 'VictoriaMetrics (Bundled)',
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
};

const vlDatasource: MonitoringDatasource = {
  id: 'bundled-vl',
  uid: 'bundled-victorialogs',
  name: 'VictoriaLogs (Bundled)',
  kind: 'logs',
  type: 'victorialogs',
  url: 'http://victorialogs:9428',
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
};

const lokiDatasource: MonitoringDatasource = {
  id: 'ext-loki',
  uid: 'ext-loki',
  name: 'External Loki',
  kind: 'logs',
  type: 'loki',
  url: 'https://loki.internal:3100',
  is_system: false,
  is_default: false,
  configured: true,
  auth_type: 'none',
  custom_header_names: [],
  has_secret: false,
  tls_skip_verify: false,
  timeout_seconds: 15,
  extra: { org_id: 'tenant-1' },
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
};

describe('Monitoring drill-downs, Loki mode, and workspace navigation', () => {
  beforeEach(() => {
    currentPermissions = ['monitoring:read', 'logs:read', 'datasources:manage'];
    vi.clearAllMocks();
    mockFetchDevices.mockResolvedValue([realDevice, virtualDevice]);
    mockFetchAreas.mockResolvedValue([sampleArea]);
    mockListMonitoringDatasources.mockResolvedValue({
      items: [vmDatasource, vlDatasource, lokiDatasource],
    });
    mockQueryMonitoringMetrics.mockResolvedValue({
      datasource_id: 'bundled-vm',
      result_type: 'matrix',
      series: [],
      duration_ms: 4,
    });
    mockFetchMonitoringMetricLabels.mockResolvedValue({
      datasource_id: 'bundled-vm',
      labels: ['__name__', 'device_id', 'if_name'],
      duration_ms: 2,
    });
    mockFetchMonitoringMetricLabelValues.mockResolvedValue({
      datasource_id: 'bundled-vm',
      label: '__name__',
      values: ['theia_device_cpu_utilization_percent'],
      duration_ms: 2,
    });
    mockQueryMonitoringLogs.mockResolvedValue({
      entries: [],
      count: 0,
      has_more: false,
      truncated: false,
      duration_ms: 5,
      start: '2026-12-31T00:00:00Z',
      end: '2026-12-31T01:00:00Z',
    });
    mockFetchMonitoringLogHistogram.mockResolvedValue({
      start: '2026-12-31T00:00:00Z',
      end: '2026-12-31T01:00:00Z',
      step_seconds: 300,
      group_by: 'topic',
      timestamps: [],
      series: [],
    });
    mockFetchMonitoringLogAggregations.mockResolvedValue({
      start: '2026-12-31T00:00:00Z',
      end: '2026-12-31T01:00:00Z',
      summary: {
        filtered: 0,
        critical_error: 0,
        warning: 0,
        by_severity: { critical: 0, error: 0, warning: 0, info: 0, debug: 0 },
      },
      top_topics: [],
      top_devices: [],
      severities: [],
      facets: { topics: [], vendors: [], severities: [] },
    });
    mockFetchSavedLogQueries.mockResolvedValue([]);
    mockQueryMonitoringRawLogs.mockResolvedValue({
      datasource_id: 'ext-loki',
      datasource_type: 'loki',
      entries: [],
      count: 0,
      has_more: false,
      truncated: false,
      duration_ms: 6,
      start: '2026-12-31T00:00:00Z',
      end: '2026-12-31T01:00:00Z',
    });
  });

  it('orders CanvasContextMenus Open Dashboard first before View Metrics/Logs and Open in Grafana and hides them on virtual nodes/links', () => {
    const onOpenMonitoring = vi.fn();
    const edge: LinkEdgeType = {
      id: 'edge-1',
      source: DEV_1_ID,
      target: DEV_VIRT_ID,
      data: { link: realLink },
    };
    const virtualEdge: LinkEdgeType = {
      id: 'edge-virt',
      source: DEV_VIRT_ID,
      target: DEV_VIRT_ID,
      data: { link: virtualOnlyLink },
    };

    const { rerender } = render(
      <CanvasContextMenus
        deviceMenu={{ deviceId: DEV_1_ID, x: 100, y: 100 }}
        edgeMenu={null}
        devices={[realDevice, virtualDevice]}
        edges={[edge, virtualEdge]}
        bridgeChecked={true}
        bridgeRunning={true}
        deviceWinboxState={{ [DEV_1_ID]: true }}
        launchWinbox={vi.fn()}
        grafanaUrl={() => 'https://grafana.internal'}
        setDeviceMenu={vi.fn()}
        setEdgeMenu={vi.fn()}
        setPanelContent={vi.fn()}
        editMode={false}
        resetLinkRoute={vi.fn()}
        onOpenMonitoring={onOpenMonitoring}
      />,
    );

    const deviceButtons = screen.getAllByRole('button');
    const deviceDashboardIdx = deviceButtons.findIndex((b) =>
      b.textContent?.includes('Open Dashboard'),
    );
    const deviceMetricsIdx = deviceButtons.findIndex((b) =>
      b.textContent?.includes('View Metrics'),
    );
    const deviceLogsIdx = deviceButtons.findIndex((b) => b.textContent?.includes('View Logs'));
    const deviceGrafanaIdx = deviceButtons.findIndex((b) =>
      b.textContent?.includes('Open in Grafana'),
    );
    expect(deviceDashboardIdx).toBeGreaterThanOrEqual(0);
    expect(deviceMetricsIdx).toBeGreaterThan(deviceDashboardIdx);
    expect(deviceLogsIdx).toBeGreaterThan(deviceMetricsIdx);
    expect(deviceGrafanaIdx).toBeGreaterThan(deviceLogsIdx);

    fireEvent.click(screen.getByRole('button', { name: 'Open Dashboard' }));
    expect(onOpenMonitoring).toHaveBeenCalledWith({
      tab: 'dashboards',
      dashboardUid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
      deviceId: DEV_1_ID,
      hostname: 'core-rtr-1',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
    });

    fireEvent.click(screen.getByRole('button', { name: 'View Metrics' }));
    expect(onOpenMonitoring).toHaveBeenLastCalledWith({
      tab: 'metrics',
      deviceId: DEV_1_ID,
      hostname: 'core-rtr-1',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
    });

    // Virtual device hides Open Dashboard / View Metrics / View Logs.
    rerender(
      <CanvasContextMenus
        deviceMenu={{ deviceId: DEV_VIRT_ID, x: 100, y: 100 }}
        edgeMenu={null}
        devices={[realDevice, virtualDevice]}
        edges={[edge, virtualEdge]}
        bridgeChecked={true}
        bridgeRunning={true}
        deviceWinboxState={{}}
        launchWinbox={vi.fn()}
        grafanaUrl={() => 'https://grafana.internal'}
        setDeviceMenu={vi.fn()}
        setEdgeMenu={vi.fn()}
        setPanelContent={vi.fn()}
        editMode={false}
        resetLinkRoute={vi.fn()}
        onOpenMonitoring={onOpenMonitoring}
      />,
    );
    expect(screen.queryByRole('button', { name: 'Open Dashboard' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'View Metrics' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'View Logs' })).not.toBeInTheDocument();

    // Edge menu puts Open Dashboard first above View Metrics / View Logs / Open in Grafana and passes interfaceName.
    rerender(
      <CanvasContextMenus
        deviceMenu={null}
        edgeMenu={{ edgeID: 'edge-1', x: 100, y: 100 }}
        devices={[realDevice, virtualDevice]}
        edges={[edge, virtualEdge]}
        bridgeChecked={true}
        bridgeRunning={true}
        deviceWinboxState={{}}
        launchWinbox={vi.fn()}
        grafanaUrl={() => 'https://grafana.internal'}
        setDeviceMenu={vi.fn()}
        setEdgeMenu={vi.fn()}
        setPanelContent={vi.fn()}
        editMode={false}
        resetLinkRoute={vi.fn()}
        onOpenMonitoring={onOpenMonitoring}
      />,
    );

    const edgeButtons = screen.getAllByRole('button');
    const edgeDashboardIdx = edgeButtons.findIndex((b) =>
      b.textContent?.includes('Open Dashboard'),
    );
    const edgeMetricsIdx = edgeButtons.findIndex((b) => b.textContent?.includes('View Metrics'));
    const edgeLogsIdx = edgeButtons.findIndex((b) => b.textContent?.includes('View Logs'));
    const edgeGrafanaIdx = edgeButtons.findIndex((b) => b.textContent?.includes('Open in Grafana'));
    expect(edgeDashboardIdx).toBeGreaterThanOrEqual(0);
    expect(edgeMetricsIdx).toBeGreaterThan(edgeDashboardIdx);
    expect(edgeLogsIdx).toBeGreaterThan(edgeMetricsIdx);
    expect(edgeGrafanaIdx).toBeGreaterThan(edgeLogsIdx);

    fireEvent.click(screen.getByRole('button', { name: 'Open Dashboard' }));
    expect(onOpenMonitoring).toHaveBeenLastCalledWith({
      tab: 'dashboards',
      dashboardUid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
      deviceId: DEV_1_ID,
      hostname: 'core-rtr-1',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
      interfaceName: 'ether1 (wan)',
    });

    fireEvent.click(screen.getByRole('button', { name: 'View Logs' }));
    expect(onOpenMonitoring).toHaveBeenLastCalledWith({
      tab: 'logs',
      deviceId: DEV_1_ID,
      hostname: 'core-rtr-1',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
      interfaceName: 'ether1 (wan)',
    });

    // Virtual-only edge hides Open Dashboard / View Metrics / View Logs.
    rerender(
      <CanvasContextMenus
        deviceMenu={null}
        edgeMenu={{ edgeID: 'edge-virt', x: 100, y: 100 }}
        devices={[realDevice, virtualDevice]}
        edges={[edge, virtualEdge]}
        bridgeChecked={true}
        bridgeRunning={true}
        deviceWinboxState={{}}
        launchWinbox={vi.fn()}
        grafanaUrl={() => 'https://grafana.internal'}
        setDeviceMenu={vi.fn()}
        setEdgeMenu={vi.fn()}
        setPanelContent={vi.fn()}
        editMode={false}
        resetLinkRoute={vi.fn()}
        onOpenMonitoring={onOpenMonitoring}
      />,
    );
    expect(screen.queryByRole('button', { name: 'Open Dashboard' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'View Metrics' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'View Logs' })).not.toBeInTheDocument();
  });

  it('wires DeviceDetailsPanel and LinkDetailsPanel (even when readOnly=true) with Open Dashboard first', () => {
    const onOpenMonitoring = vi.fn();
    const { rerender } = render(
      <DeviceDetailsPanel
        device={realDevice}
        detailMetrics={null}
        onOpenMonitoring={onOpenMonitoring}
      />,
    );

    const deviceButtons = screen.getAllByRole('button');
    const devDashIdx = deviceButtons.findIndex((b) => b.textContent?.includes('Open Dashboard'));
    const devMetricsIdx = deviceButtons.findIndex((b) => b.textContent?.includes('View Metrics'));
    const devLogsIdx = deviceButtons.findIndex((b) => b.textContent?.includes('View Logs'));
    expect(devDashIdx).toBeGreaterThanOrEqual(0);
    expect(devMetricsIdx).toBeGreaterThan(devDashIdx);
    expect(devLogsIdx).toBeGreaterThan(devMetricsIdx);

    fireEvent.click(screen.getByRole('button', { name: 'Open Dashboard' }));
    fireEvent.click(screen.getByRole('button', { name: 'View Metrics' }));
    fireEvent.click(screen.getByRole('button', { name: 'View Logs' }));
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(1, {
      tab: 'dashboards',
      dashboardUid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
      deviceId: DEV_1_ID,
      hostname: 'core-rtr-1',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
    });
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(2, {
      tab: 'metrics',
      deviceId: DEV_1_ID,
      hostname: 'core-rtr-1',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
    });
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(3, {
      tab: 'logs',
      deviceId: DEV_1_ID,
      hostname: 'core-rtr-1',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
    });

    // Virtual device hides buttons.
    rerender(
      <DeviceDetailsPanel
        device={virtualDevice}
        detailMetrics={null}
        onOpenMonitoring={onOpenMonitoring}
      />,
    );
    expect(screen.queryByRole('button', { name: 'Open Dashboard' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'View Metrics' })).not.toBeInTheDocument();

    // LinkDetailsPanel with readOnly=true still renders monitoring actions with Open Dashboard first.
    rerender(
      <LinkDetailsPanel
        link={realLink}
        devices={[realDevice, virtualDevice]}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
        readOnly={true}
        onOpenMonitoring={onOpenMonitoring}
      />,
    );
    const linkButtons = screen.getAllByRole('button');
    const linkDashIdx = linkButtons.findIndex((b) => b.textContent?.includes('Open Dashboard'));
    const linkMetricsIdx = linkButtons.findIndex((b) => b.textContent?.includes('View Metrics'));
    const linkLogsIdx = linkButtons.findIndex((b) => b.textContent?.includes('View Logs'));
    expect(linkDashIdx).toBeGreaterThanOrEqual(0);
    expect(linkMetricsIdx).toBeGreaterThan(linkDashIdx);
    expect(linkLogsIdx).toBeGreaterThan(linkMetricsIdx);

    fireEvent.click(screen.getByRole('button', { name: 'Open Dashboard' }));
    expect(onOpenMonitoring).toHaveBeenLastCalledWith({
      tab: 'dashboards',
      dashboardUid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
      deviceId: DEV_1_ID,
      hostname: 'core-rtr-1',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
      interfaceName: 'ether1 (wan)',
    });
    fireEvent.click(screen.getByRole('button', { name: 'View Metrics' }));
    expect(onOpenMonitoring).toHaveBeenLastCalledWith({
      tab: 'metrics',
      deviceId: DEV_1_ID,
      hostname: 'core-rtr-1',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
      interfaceName: 'ether1 (wan)',
    });

    // Link between virtual nodes hides buttons.
    rerender(
      <LinkDetailsPanel
        link={virtualOnlyLink}
        devices={[virtualDevice]}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
        readOnly={true}
        onOpenMonitoring={onOpenMonitoring}
      />,
    );
    expect(screen.queryByRole('button', { name: 'Open Dashboard' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'View Metrics' })).not.toBeInTheDocument();
  });

  it('keeps DeviceRow at 4 buttons when onOpenMonitoring is omitted, adds 3 with Open Dashboard first when provided, and hides them on virtual devices', () => {
    const row = buildRuntimeDeviceRows({ devices: [realDevice], snapshot: null })[0];
    const virtualRow = buildRuntimeDeviceRows({ devices: [virtualDevice], snapshot: null })[0];
    const onOpenMonitoring = vi.fn();
    const { rerender } = render(
      <table>
        <tbody>
          <DeviceRow
            row={row}
            areaMap={new Map([['area-1', sampleArea]])}
            resolvedTheme="dark"
            onSSHCredentials={vi.fn()}
            onBackup={vi.fn()}
            onBackupHistory={vi.fn()}
            onViewConfig={vi.fn()}
          />
        </tbody>
      </table>,
    );

    expect(screen.getAllByRole('button')).toHaveLength(4);

    rerender(
      <table>
        <tbody>
          <DeviceRow
            row={row}
            areaMap={new Map([['area-1', sampleArea]])}
            resolvedTheme="dark"
            onSSHCredentials={vi.fn()}
            onBackup={vi.fn()}
            onBackupHistory={vi.fn()}
            onViewConfig={vi.fn()}
            onOpenMonitoring={onOpenMonitoring}
          />
        </tbody>
      </table>,
    );

    const rowButtons = screen.getAllByRole('button');
    expect(rowButtons).toHaveLength(7);
    const rowDashIdx = rowButtons.findIndex(
      (b) => b.getAttribute('aria-label') === 'Open Dashboard',
    );
    const rowMetricsIdx = rowButtons.findIndex(
      (b) => b.getAttribute('aria-label') === 'View Metrics',
    );
    const rowLogsIdx = rowButtons.findIndex((b) => b.getAttribute('aria-label') === 'View Logs');
    expect(rowDashIdx).toBeGreaterThanOrEqual(0);
    expect(rowMetricsIdx).toBeGreaterThan(rowDashIdx);
    expect(rowLogsIdx).toBeGreaterThan(rowMetricsIdx);

    fireEvent.click(screen.getByRole('button', { name: 'Open Dashboard' }));
    fireEvent.click(screen.getByRole('button', { name: 'View Metrics' }));
    fireEvent.click(screen.getByRole('button', { name: 'View Logs' }));
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(1, {
      tab: 'dashboards',
      dashboardUid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
      deviceId: DEV_1_ID,
      hostname: 'core-rtr-1',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
    });
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(2, {
      tab: 'metrics',
      deviceId: DEV_1_ID,
      hostname: 'core-rtr-1',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
    });
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(3, {
      tab: 'logs',
      deviceId: DEV_1_ID,
      hostname: 'core-rtr-1',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
    });

    // Virtual device hides monitoring actions.
    rerender(
      <table>
        <tbody>
          <DeviceRow
            row={virtualRow}
            areaMap={new Map([['area-1', sampleArea]])}
            resolvedTheme="dark"
            onSSHCredentials={vi.fn()}
            onBackup={vi.fn()}
            onBackupHistory={vi.fn()}
            onViewConfig={vi.fn()}
            onOpenMonitoring={onOpenMonitoring}
          />
        </tbody>
      </table>,
    );
    expect(screen.queryByRole('button', { name: 'Open Dashboard' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'View Metrics' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'View Logs' })).not.toBeInTheDocument();
  });

  it('wires AreaManager, AreaSummaryCard, and MapSummaryCard drill-down callbacks with Open Dashboard first', () => {
    const onOpenMonitoring = vi.fn();
    const onSelectMap = vi.fn();

    render(
      <div>
        <div data-testid="area-manager-wrap">
          <AreaManager
            areas={[sampleArea]}
            devices={[realDevice]}
            onOpenMonitoring={onOpenMonitoring}
          />
        </div>
        <div data-testid="area-summary-wrap">
          <AreaSummaryCard
            areaModel={{
              area: sampleArea,
              healthLabel: 'Healthy',
              deviceCount: 1,
              activeLinkCount: 1,
              degradedDeviceCount: 0,
              degradedLinkCount: 0,
            }}
            deviceIds={[DEV_1_ID]}
            onOpenArea={vi.fn()}
            onCreateMapFromArea={vi.fn()}
            onOpenMonitoring={onOpenMonitoring}
          />
        </div>
        <ul data-testid="map-summary-wrap">
          <MapSummaryCard
            map={sampleMap}
            selected={false}
            onSelect={onSelectMap}
            onOpen={vi.fn()}
            onDuplicate={vi.fn()}
            onDelete={vi.fn()}
            onOpenMonitoring={onOpenMonitoring}
          />
        </ul>
      </div>,
    );

    const assertOrder = (
      containerTestId: string,
      dashboardLabel: string,
      metricsLabel: string,
      logsLabel: string,
    ) => {
      const buttons = within(screen.getByTestId(containerTestId)).getAllByRole('button');
      const dashIdx = buttons.findIndex((b) => b.getAttribute('aria-label') === dashboardLabel);
      const metricsIdx = buttons.findIndex((b) => b.getAttribute('aria-label') === metricsLabel);
      const logsIdx = buttons.findIndex((b) => b.getAttribute('aria-label') === logsLabel);
      expect(dashIdx).toBeGreaterThanOrEqual(0);
      expect(metricsIdx).toBeGreaterThan(dashIdx);
      expect(logsIdx).toBeGreaterThan(metricsIdx);
    };

    assertOrder(
      'area-manager-wrap',
      'Open dashboard for area Backbone',
      'View metrics for area Backbone',
      'View logs for area Backbone',
    );
    assertOrder(
      'area-summary-wrap',
      'Open dashboard for area Backbone',
      'View metrics for area Backbone',
      'View logs for area Backbone',
    );
    assertOrder(
      'map-summary-wrap',
      'Open dashboard for map Core Map',
      'View metrics for map Core Map',
      'View logs for map Core Map',
    );

    const dashboardAreaButtons = screen.getAllByRole('button', {
      name: 'Open dashboard for area Backbone',
    });
    const metricsAreaButtons = screen.getAllByRole('button', {
      name: 'View metrics for area Backbone',
    });
    const logsAreaButtons = screen.getAllByRole('button', {
      name: 'View logs for area Backbone',
    });
    expect(dashboardAreaButtons).toHaveLength(2);
    expect(metricsAreaButtons).toHaveLength(2);
    expect(logsAreaButtons).toHaveLength(2);

    fireEvent.click(dashboardAreaButtons[0]);
    fireEvent.click(metricsAreaButtons[0]);
    fireEvent.click(logsAreaButtons[0]);
    fireEvent.click(dashboardAreaButtons[1]);
    fireEvent.click(metricsAreaButtons[1]);
    fireEvent.click(logsAreaButtons[1]);
    fireEvent.click(screen.getByRole('button', { name: 'Open dashboard for map Core Map' }));
    fireEvent.click(screen.getByRole('button', { name: 'View metrics for map Core Map' }));
    fireEvent.click(screen.getByRole('button', { name: 'View logs for map Core Map' }));

    expect(onSelectMap).not.toHaveBeenCalled();
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(1, {
      tab: 'dashboards',
      dashboardUid: BUILTIN_DASHBOARD_UIDS.FLEET_OVERVIEW,
      areaId: 'area-1',
    });
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(2, {
      tab: 'metrics',
      areaId: 'area-1',
      deviceIds: [DEV_1_ID],
    });
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(3, { tab: 'logs', areaId: 'area-1' });
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(4, {
      tab: 'dashboards',
      dashboardUid: BUILTIN_DASHBOARD_UIDS.FLEET_OVERVIEW,
      areaId: 'area-1',
    });
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(5, {
      tab: 'metrics',
      areaId: 'area-1',
      deviceIds: [DEV_1_ID],
    });
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(6, { tab: 'logs', areaId: 'area-1' });
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(7, {
      tab: 'dashboards',
      dashboardUid: BUILTIN_DASHBOARD_UIDS.FLEET_OVERVIEW,
      mapId: 'map-1',
    });
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(8, { tab: 'metrics', mapId: 'map-1' });
    expect(onOpenMonitoring).toHaveBeenNthCalledWith(9, { tab: 'logs', mapId: 'map-1' });
  });

  it('switches LogExplorer to Loki mode without firing histogram or aggregations and disables Live Tail & System Logs', async () => {
    currentPermissions = ['logs:read', 'monitoring:system:read'];
    render(
      <LogExplorer
        devices={[realDevice]}
        areas={[sampleArea]}
        savedMaps={[sampleMap]}
        selectedAreaId={null}
        selectedMapId="map-1"
        datasources={[lokiDatasource]}
      />,
    );

    await waitFor(() => {
      expect(mockQueryMonitoringRawLogs).toHaveBeenCalledWith(
        expect.objectContaining({
          datasource_id: 'ext-loki',
          query: '{job=~".+"}',
        }),
        expect.any(Object),
      );
    });

    expect(mockQueryMonitoringLogs).not.toHaveBeenCalled();
    expect(mockFetchMonitoringLogHistogram).not.toHaveBeenCalled();
    expect(mockFetchMonitoringLogAggregations).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: 'Live Tail' })).toBeDisabled();
    expect(screen.queryByLabelText('System Logs')).not.toBeInTheDocument();

    fireEvent.change(screen.getByLabelText('Loki LogQL query'), {
      target: { value: '{app="routeros"}' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Run LogQL' }));

    await waitFor(() => {
      expect(mockQueryMonitoringRawLogs).toHaveBeenLastCalledWith(
        expect.objectContaining({ query: '{app="routeros"}' }),
        expect.any(Object),
      );
    });
  });

  it('switches MonitoringWorkspace tabs and jumps cross-tab from Metrics to Logs carrying scope and time window', async () => {
    render(
      <MonitoringWorkspace
        devices={[realDevice]}
        areas={[sampleArea]}
        savedMaps={[sampleMap]}
        selectedAreaId={null}
        selectedMapId="map-1"
        initialTarget={{
          tab: 'metrics',
          deviceId: DEV_1_ID,
          hostname: 'core-rtr-1',
          ip: '10.0.0.1',
          interfaceName: 'ether1 (wan)',
          start: '2026-12-31T00:00:00.000Z',
          end: '2026-12-31T01:00:00.000Z',
          requestId: 10,
        }}
      />,
    );

    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalled();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Open Matching Logs' }));

    await waitFor(() => {
      expect(screen.getByRole('tab', { name: 'Log Explorer' })).toHaveAttribute(
        'aria-selected',
        'true',
      );
      expect(mockQueryMonitoringLogs).toHaveBeenCalledWith(
        expect.objectContaining({
          device_ids: [DEV_1_ID],
          include_regex: 'ether1 \\(wan\\)',
          start: '2026-12-31T00:00:00.000Z',
          end: '2026-12-31T01:00:00.000Z',
        }),
        expect.any(Object),
      );
    });

    fireEvent.click(screen.getByRole('tab', { name: 'Datasources' }));
    const metricsHeader = within(screen.getByTestId('monitoring-workspace')).getByText(
      'Metrics Datasources',
    );
    expect(metricsHeader).toBeInTheDocument();
  });

  it('resolves physical target endpoint on virtual-source to physical-target edges in CanvasContextMenus', () => {
    const onOpenMonitoring = vi.fn();
    const virtToPhysLink: Link = {
      ...realLink,
      id: 'link-virt-to-phys',
      source_device_id: DEV_VIRT_ID,
      target_device_id: DEV_1_ID,
      source_if_name: '',
      target_if_name: 'sfp-sfpplus1',
    };
    const edge: LinkEdgeType = {
      id: 'edge-virt-phys',
      source: DEV_VIRT_ID,
      target: DEV_1_ID,
      data: { link: virtToPhysLink },
    };

    render(
      <CanvasContextMenus
        deviceMenu={null}
        edgeMenu={{ edgeID: 'edge-virt-phys', x: 100, y: 100 }}
        devices={[realDevice, virtualDevice]}
        edges={[edge]}
        bridgeChecked={true}
        bridgeRunning={true}
        deviceWinboxState={{}}
        launchWinbox={vi.fn()}
        grafanaUrl={() => 'https://grafana.internal'}
        setDeviceMenu={vi.fn()}
        setEdgeMenu={vi.fn()}
        setPanelContent={vi.fn()}
        editMode={false}
        resetLinkRoute={vi.fn()}
        onOpenMonitoring={onOpenMonitoring}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'View Metrics' }));
    expect(onOpenMonitoring).toHaveBeenCalledWith({
      tab: 'metrics',
      deviceId: DEV_1_ID,
      hostname: 'core-rtr-1',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
      interfaceName: 'sfp-sfpplus1',
    });
  });

  it('sends datasource_id for default external VictoriaLogs and recognizes datasource_not_configured 503 payload', async () => {
    expect(isVictoriaLogsNotConfiguredPayload({ code: 'victorialogs_not_configured' })).toBe(true);
    expect(isVictoriaLogsNotConfiguredPayload({ code: 'datasource_not_configured' })).toBe(true);
    expect(isVictoriaLogsNotConfiguredPayload({ code: 'other_error' })).toBe(false);

    const defaultExternalVL: MonitoringDatasource = {
      ...vlDatasource,
      id: 'ext-vl-default',
      uid: 'ext-vl-default',
      name: 'External VictoriaLogs',
      is_system: false,
      is_default: true,
    };

    render(
      <LogExplorer
        devices={[realDevice]}
        areas={[sampleArea]}
        savedMaps={[sampleMap]}
        selectedAreaId={null}
        selectedMapId="map-1"
        datasources={[{ ...vlDatasource, is_default: false }, defaultExternalVL]}
      />,
    );

    await waitFor(() => {
      expect(mockQueryMonitoringLogs).toHaveBeenCalledWith(
        expect.objectContaining({
          datasource_id: 'ext-vl-default',
        }),
        expect.any(Object),
      );
    });
  });

  it('sends explicit datasource_id when switching to non-default bundled VictoriaLogs while external Loki is default', async () => {
    const nonDefaultBundledVL: MonitoringDatasource = {
      ...vlDatasource,
      id: 'bundled-victorialogs',
      uid: 'bundled-victorialogs',
      is_system: true,
      is_default: false,
    };
    const defaultExternalLoki: MonitoringDatasource = {
      ...lokiDatasource,
      id: 'ext-loki-default',
      uid: 'ext-loki-default',
      name: 'External Loki',
      is_system: false,
      is_default: true,
    };

    render(
      <LogExplorer
        devices={[realDevice]}
        areas={[sampleArea]}
        savedMaps={[sampleMap]}
        selectedAreaId={null}
        selectedMapId="map-1"
        datasources={[nonDefaultBundledVL, defaultExternalLoki]}
      />,
    );

    await waitFor(() => {
      expect(mockQueryMonitoringRawLogs).toHaveBeenCalledWith(
        expect.objectContaining({
          datasource_id: 'ext-loki-default',
        }),
        expect.any(Object),
      );
    });

    fireEvent.change(screen.getByLabelText('Logs datasource'), {
      target: { value: 'bundled-victorialogs' },
    });

    await waitFor(() => {
      expect(mockQueryMonitoringLogs).toHaveBeenCalledWith(
        expect.objectContaining({
          datasource_id: 'bundled-victorialogs',
        }),
        expect.any(Object),
      );
    });
  });

  it('does not flash unconfigured notice on initial MonitoringWorkspace render while datasources are loading', () => {
    mockListMonitoringDatasources.mockReturnValueOnce(new Promise(() => {}));

    render(
      <MonitoringWorkspace
        devices={[realDevice]}
        areas={[sampleArea]}
        savedMaps={[sampleMap]}
        selectedAreaId={null}
        selectedMapId="map-1"
        initialTarget={{ tab: 'metrics', requestId: 99 }}
      />,
    );

    expect(screen.getByRole('tab', { name: 'Metrics Explorer' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    expect(screen.queryByText('Metrics datasource is not configured')).not.toBeInTheDocument();
  });

  it('defaults to Dashboards and routes cross-tab jumps to Log Explorer and Metrics Explorer', async () => {
    render(
      <MonitoringWorkspace
        devices={[realDevice]}
        areas={[sampleArea]}
        savedMaps={[sampleMap]}
        selectedAreaId={null}
        selectedMapId="map-1"
      />,
    );

    expect(screen.getByRole('tab', { name: 'Dashboards' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    await waitFor(() => {
      expect(screen.getByTestId('mock-dashboards-view')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Jump Dashboard Logs' }));
    await waitFor(() => {
      expect(screen.getByRole('tab', { name: 'Log Explorer' })).toHaveAttribute(
        'aria-selected',
        'true',
      );
      expect(mockQueryMonitoringLogs).toHaveBeenCalledWith(
        expect.objectContaining({
          device_ids: [DEV_1_ID],
          start: '2026-12-31T00:15:00.000Z',
          end: '2026-12-31T00:45:00.000Z',
        }),
        expect.any(Object),
      );
    });

    fireEvent.click(screen.getByRole('tab', { name: 'Dashboards' }));
    await waitFor(() => {
      expect(screen.getByTestId('mock-dashboards-view')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Jump Dashboard Metrics' }));
    await waitFor(() => {
      expect(screen.getByRole('tab', { name: 'Metrics Explorer' })).toHaveAttribute(
        'aria-selected',
        'true',
      );
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledWith(
        expect.objectContaining({
          query: 'up{job="theia-backend"}',
        }),
        expect.any(Object),
      );
    });
  });

  it('clears workspaceTarget on manual tab switch so returning to a tab never replays stale drill-downs', async () => {
    render(
      <MonitoringWorkspace
        devices={[realDevice]}
        areas={[sampleArea]}
        savedMaps={[sampleMap]}
        selectedAreaId={null}
        selectedMapId="map-1"
        initialTarget={{
          tab: 'dashboards',
          dashboardUid: 'builtin-device-operations',
          deviceId: DEV_1_ID,
          requestId: 42,
        }}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('mock-dashboards-target')).toHaveTextContent(
        'builtin-device-operations',
      );
    });

    fireEvent.click(screen.getByRole('tab', { name: 'Metrics Explorer' }));
    expect(screen.getByRole('tab', { name: 'Metrics Explorer' })).toHaveAttribute(
      'aria-selected',
      'true',
    );

    fireEvent.click(screen.getByRole('tab', { name: 'Dashboards' }));
    await waitFor(() => {
      expect(screen.getByTestId('mock-dashboards-target')).toHaveTextContent('catalog');
    });
  });

  it('executes explicit initialTarget.query in MetricsExplorer even when areaId has 0 non-virtual devices', async () => {
    const areaQuery = 'theia_area_availability_percent{area_id="area-1"}';
    render(
      <MetricsExplorer
        devices={[]}
        areas={[sampleArea]}
        savedMaps={[sampleMap]}
        datasources={[vmDatasource]}
        datasourcesLoading={false}
        canReadLogs={true}
        initialTarget={{
          tab: 'metrics',
          areaId: 'area-1',
          query: areaQuery,
          start: '2026-12-31T00:00:00.000Z',
          end: '2026-12-31T01:00:00.000Z',
          requestId: 55,
        }}
      />,
    );

    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledWith(
        expect.objectContaining({
          query: areaQuery,
          query_type: 'range',
          start: '2026-12-31T00:00:00.000Z',
          end: '2026-12-31T01:00:00.000Z',
        }),
        expect.any(Object),
      );
    });
    expect(screen.queryByText(/No monitorable devices found/)).not.toBeInTheDocument();

    // Clicking a device quick template must remain guarded by activeScope.deviceIds = [].
    const callsBeforeTemplate = mockQueryMonitoringMetrics.mock.calls.length;
    fireEvent.click(screen.getByRole('button', { name: 'Device CPU' }));
    expect(mockQueryMonitoringMetrics).toHaveBeenCalledTimes(callsBeforeTemplate);
  });
});
