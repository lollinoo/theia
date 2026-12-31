/**
 * Component tests covering MonitoringWorkspace, SyslogSettingsDrawer, LogVolumePanels,
 * LogStreamTable (including >150-row virtualization), and LogExplorer end-to-end workflows.
 */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  LogAggregationsResponse,
  LogEntryDTO,
  LogHistogramResponse,
  LogQueryResponse,
  SavedLogQuery,
  SyslogSettingsResponse,
} from '../../api/monitoringLogs';
import { VictoriaLogsNotConfiguredError } from '../../api/monitoringLogs';
import type { Area, CanvasMap, Device } from '../../types/api';

let currentPermissions: string[] = ['monitoring:read', 'logs:read'];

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
}));

const mockQueryMonitoringLogs = vi.fn();
const mockFetchMonitoringLogHistogram = vi.fn();
const mockFetchMonitoringLogAggregations = vi.fn();
const mockExportMonitoringLogs = vi.fn();
const mockFetchSavedLogQueries = vi.fn();
const mockCreateSavedLogQuery = vi.fn();
const mockDeleteSavedLogQuery = vi.fn();
const mockFetchSyslogSettings = vi.fn();
const mockUpdateSyslogSettings = vi.fn();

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
    exportMonitoringLogs: (...args: unknown[]) => mockExportMonitoringLogs(...args),
    fetchSavedLogQueries: (...args: unknown[]) => mockFetchSavedLogQueries(...args),
    createSavedLogQuery: (...args: unknown[]) => mockCreateSavedLogQuery(...args),
    deleteSavedLogQuery: (...args: unknown[]) => mockDeleteSavedLogQuery(...args),
    fetchSyslogSettings: (...args: unknown[]) => mockFetchSyslogSettings(...args),
    updateSyslogSettings: (...args: unknown[]) => mockUpdateSyslogSettings(...args),
  };
});

vi.mock('./dashboard/DashboardsView', () => ({
  DashboardsView: () => <div data-testid="mock-dashboards-view">Dashboards View</div>,
}));

import { LogExplorer } from './LogExplorer';
import { LogStreamTable } from './LogStreamTable';
import { LogVolumePanels } from './LogVolumePanels';
import { MonitoringWorkspace } from './MonitoringWorkspace';
import { SyslogSettingsDrawer } from './SyslogSettingsDrawer';

const DEV_1_ID = '11111111-1111-4111-8111-111111111111';
const DEV_2_ID = '22222222-2222-4222-8222-222222222222';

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

function makeArea(overrides: Partial<Area> = {}): Area {
  return {
    id: 'area-1',
    name: 'Backbone',
    description: '',
    color: '#00E676',
    device_count: 2,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  };
}

function makeMap(overrides: Partial<CanvasMap> = {}): CanvasMap {
  return {
    id: 'map-1',
    name: 'Core Map',
    description: '',
    source_area_id: null,
    filter: {},
    is_default: true,
    device_count: 2,
    link_count: 1,
    position_count: 2,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  };
}

function makeLogEntry(index: number, overrides: Partial<LogEntryDTO> = {}): LogEntryDTO {
  return {
    timestamp: `2026-12-31T01:${String(Math.floor(index / 60) % 60).padStart(2, '0')}:${String(
      index % 60,
    ).padStart(2, '0')}.000Z`,
    message: `BGP neighbor flap #${index} on ether1`,
    source_type: 'syslog',
    severity: index % 3 === 0 ? 'error' : index % 2 === 0 ? 'warning' : 'info',
    facility: 'daemon',
    topic: 'bgp',
    topics: ['bgp', 'route'],
    device_id: DEV_1_ID,
    hostname: 'core-rtr-1',
    vendor: 'mikrotik',
    source_ip: '10.0.0.1',
    app_name: 'routeros',
    protocol: 'udp',
    stream_id: 'stream-1',
    extra_fields: { peer: '198.51.100.2' },
    ...overrides,
  };
}

const sampleDevices = [
  makeDevice(),
  makeDevice({ id: DEV_2_ID, hostname: 'edge-sw-2', ip: '10.0.0.2', vendor: 'cisco' }),
];
const sampleAreas = [makeArea(), makeArea({ id: 'area-2', name: 'Access', color: '#2979FF' })];
const sampleMaps = [makeMap(), makeMap({ id: 'map-2', name: 'Metro Ring', is_default: false })];

const sampleHistogram: LogHistogramResponse = {
  start: '2026-12-31T01:00:00.000Z',
  end: '2026-12-31T01:10:00.000Z',
  step_seconds: 300,
  group_by: 'topic',
  timestamps: ['2026-12-31T01:00:00.000Z', '2026-12-31T01:05:00.000Z'],
  series: [
    { key: 'bgp', label: 'bgp', values: [12, 8], total: 20 },
    { key: 'interface', label: 'interface', values: [4, 6], total: 10 },
  ],
  summary: {
    filtered: 120,
    critical_error: 14,
    warning: 27,
    by_severity: { critical: 4, error: 10, warning: 27, info: 70, debug: 9 },
  },
};

const sampleAggregations: LogAggregationsResponse = {
  start: '2026-12-31T01:00:00.000Z',
  end: '2026-12-31T01:10:00.000Z',
  summary: sampleHistogram.summary,
  top_topics: [
    { key: 'bgp', label: 'bgp', count: 20 },
    { key: 'interface', label: 'interface', count: 10 },
  ],
  top_devices: [
    {
      key: DEV_1_ID,
      label: 'core-rtr-1',
      count: 18,
      extra: { ip: '10.0.0.1', vendor: 'mikrotik' },
    },
  ],
  severities: [
    { key: 'critical', label: 'critical', count: 4 },
    { key: 'warning', label: 'warning', count: 27 },
  ],
  facets: {
    topics: ['bgp', 'interface', 'ospf'],
    vendors: ['cisco', 'mikrotik'],
    severities: ['critical', 'error', 'warning', 'info', 'debug'],
  },
};

const sampleQueryResponse: LogQueryResponse = {
  entries: [
    makeLogEntry(1),
    makeLogEntry(2, { severity: 'critical', topic: 'interface', topics: ['interface'] }),
  ],
  count: 2,
  has_more: true,
  truncated: false,
  duration_ms: 9,
  start: '2026-12-31T01:00:00.000Z',
  end: '2026-12-31T01:10:00.000Z',
  summary: sampleHistogram.summary,
};

const sampleSavedQuery: SavedLogQuery = {
  id: 'sq-1',
  name: 'Core BGP Flaps',
  description: 'Core routers only',
  filters: {
    scope_type: 'devices',
    device_ids: [DEV_1_ID],
    topics: ['bgp'],
    severities: ['error'],
    include_regex: 'neighbor',
    range_preset: '6h',
    step: '10m',
    group_by: 'severity',
  },
  created_by: 'u-1',
  is_shared: true,
  can_edit: true,
  created_at: '2026-12-31T00:00:00Z',
  updated_at: '2026-12-31T00:00:00Z',
};

const sampleSyslogSettings: SyslogSettingsResponse = {
  unknown_ip_policy: 'drop',
  allowed_cidrs: [],
  rate_limit_per_ip: 200,
  rate_burst_per_ip: 500,
  app_logs_enabled: false,
  runtime: {
    victorialogs_configured: true,
    syslog_enabled: true,
    udp_listen_addr: ':5514',
    tcp_listen_addr: ':5514',
  },
};

function stubDefaultResponses() {
  mockFetchDevices.mockResolvedValue(sampleDevices);
  mockFetchAreas.mockResolvedValue(sampleAreas);
  mockQueryMonitoringLogs.mockResolvedValue(sampleQueryResponse);
  mockFetchMonitoringLogHistogram.mockResolvedValue(sampleHistogram);
  mockFetchMonitoringLogAggregations.mockResolvedValue(sampleAggregations);
  mockFetchSavedLogQueries.mockResolvedValue([sampleSavedQuery]);
  mockCreateSavedLogQuery.mockImplementation(async (input) => ({
    ...sampleSavedQuery,
    id: 'sq-new',
    name: input.name,
    description: input.description ?? '',
    filters: input.filters,
    is_shared: Boolean(input.is_shared),
  }));
  mockDeleteSavedLogQuery.mockResolvedValue(undefined);
  mockExportMonitoringLogs.mockResolvedValue({
    blob: new Blob(['col\nval\n'], { type: 'text/csv' }),
    filename: 'logs-export.csv',
  });
  mockFetchSyslogSettings.mockResolvedValue(sampleSyslogSettings);
  mockUpdateSyslogSettings.mockImplementation(async (input) => ({
    ...sampleSyslogSettings,
    ...input,
  }));
  mockListMonitoringDatasources.mockResolvedValue({
    items: [
      {
        id: 'bundled-victoriametrics',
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
      },
      {
        id: 'bundled-victorialogs',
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
      },
    ],
  });
  mockQueryMonitoringMetrics.mockResolvedValue({
    datasource_id: 'bundled-victoriametrics',
    result_type: 'matrix',
    series: [],
    duration_ms: 5,
    step_seconds: 15,
  });
  mockFetchMonitoringMetricLabels.mockResolvedValue({
    datasource_id: 'bundled-victoriametrics',
    labels: ['device_id', 'hostname', 'if_name'],
    duration_ms: 2,
  });
  mockFetchMonitoringMetricLabelValues.mockResolvedValue({
    datasource_id: 'bundled-victoriametrics',
    label: '__name__',
    values: ['theia_device_cpu_utilization_percent', 'theia_interface_rx_bytes_total'],
    duration_ms: 2,
  });
  mockQueryMonitoringRawLogs.mockResolvedValue({
    datasource_id: 'loki-ext',
    datasource_type: 'loki',
    entries: [makeLogEntry(77, { message: 'loki raw stream entry' })],
    count: 1,
    has_more: false,
    truncated: false,
    duration_ms: 6,
    start: '2026-12-31T01:00:00.000Z',
    end: '2026-12-31T01:10:00.000Z',
  });
}

function createSSELiveStream(entry: LogEntryDTO): Response {
  const encoder = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      controller.enqueue(encoder.encode('event: connected\ndata: {}\n\n'));
      controller.enqueue(encoder.encode(`event: log\ndata: ${JSON.stringify(entry)}\n\n`));
    },
  });
  return new Response(body, {
    status: 200,
    headers: { 'Content-Type': 'text/event-stream' },
  });
}

describe('Monitoring UI components', () => {
  const origCreateObjectURL = Object.getOwnPropertyDescriptor(URL, 'createObjectURL');
  const origRevokeObjectURL = Object.getOwnPropertyDescriptor(URL, 'revokeObjectURL');
  const origClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');

  beforeEach(() => {
    currentPermissions = ['monitoring:read', 'logs:read'];
    vi.clearAllMocks();
    stubDefaultResponses();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    if (origCreateObjectURL) {
      Object.defineProperty(URL, 'createObjectURL', origCreateObjectURL);
    }
    if (origRevokeObjectURL) {
      Object.defineProperty(URL, 'revokeObjectURL', origRevokeObjectURL);
    }
    if (origClipboard) {
      Object.defineProperty(navigator, 'clipboard', origClipboard);
    }
  });

  describe('MonitoringWorkspace', () => {
    it('gates Syslog Settings behind datasources:manage, shows RBAC tabs, and hydrates fleet inventory', async () => {
      currentPermissions = ['monitoring:read', 'logs:read', 'devices:read', 'topology:read'];
      const { rerender } = render(
        <MonitoringWorkspace
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          selectedAreaId={null}
          selectedMapId="map-1"
        />,
      );

      // Dashboards is first and selected by default when monitoring:read is granted.
      expect(screen.getByRole('tab', { name: 'Dashboards' })).toHaveAttribute(
        'aria-selected',
        'true',
      );
      expect(screen.getByRole('tab', { name: 'Metrics Explorer' })).toBeInTheDocument();
      expect(screen.getByRole('tab', { name: 'Log Explorer' })).toBeInTheDocument();
      expect(screen.queryByRole('tab', { name: 'Datasources' })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Syslog Settings' })).not.toBeInTheDocument();
      await waitFor(() => {
        expect(screen.getByTestId('mock-dashboards-view')).toBeInTheDocument();
      });

      await waitFor(() => {
        expect(mockFetchDevices).toHaveBeenCalledTimes(1);
        expect(mockFetchAreas).toHaveBeenCalledTimes(1);
        expect(mockListMonitoringDatasources).toHaveBeenCalledTimes(1);
      });

      // Switch to Log Explorer tab and verify logs query runs.
      fireEvent.click(screen.getByRole('tab', { name: 'Log Explorer' }));
      await waitFor(() => {
        expect(mockQueryMonitoringLogs).toHaveBeenCalled();
      });

      currentPermissions = ['monitoring:read', 'logs:read', 'datasources:manage'];
      rerender(
        <MonitoringWorkspace
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          selectedAreaId={null}
          selectedMapId="map-1"
        />,
      );

      expect(screen.getByRole('tab', { name: 'Datasources' })).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: 'Syslog Settings' }));
      await waitFor(() => {
        expect(mockFetchSyslogSettings).toHaveBeenCalledTimes(1);
      });
      expect(screen.getByTestId('syslog-settings-drawer')).toHaveAttribute('aria-hidden', 'false');
    });

    it('defaults to Dashboards and switches to Metrics Explorer when user has monitoring:read without logs:read', async () => {
      currentPermissions = ['monitoring:read'];
      render(
        <MonitoringWorkspace
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          selectedAreaId={null}
          selectedMapId="map-1"
        />,
      );

      expect(screen.getByRole('tab', { name: 'Dashboards' })).toHaveAttribute(
        'aria-selected',
        'true',
      );
      expect(screen.queryByRole('tab', { name: 'Log Explorer' })).not.toBeInTheDocument();
      await waitFor(() => {
        expect(screen.getByTestId('mock-dashboards-view')).toBeInTheDocument();
      });

      fireEvent.click(screen.getByRole('tab', { name: 'Metrics Explorer' }));
      expect(screen.getByRole('tab', { name: 'Metrics Explorer' })).toHaveAttribute(
        'aria-selected',
        'true',
      );
      expect(screen.getByRole('button', { name: 'Run Query' })).toBeInTheDocument();
      await waitFor(() => {
        expect(mockListMonitoringDatasources).toHaveBeenCalledTimes(1);
      });
      expect(mockQueryMonitoringLogs).not.toHaveBeenCalled();
    });

    it('shows Monitoring unavailable empty state when user lacks monitoring:read, logs:read, and datasources:manage', () => {
      currentPermissions = [];
      render(
        <MonitoringWorkspace
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          selectedAreaId={null}
          selectedMapId="map-1"
        />,
      );

      expect(screen.getByText('Monitoring unavailable')).toBeInTheDocument();
      expect(mockQueryMonitoringLogs).not.toHaveBeenCalled();
      expect(mockListMonitoringDatasources).not.toHaveBeenCalled();
      expect(mockFetchDevices).not.toHaveBeenCalled();
      expect(mockFetchAreas).not.toHaveBeenCalled();
    });

    it('hydrates LogExplorer drill-down target and routes Loki datasources to raw log query without calling structured VL endpoints', async () => {
      currentPermissions = ['logs:read', 'monitoring:system:read'];
      render(
        <LogExplorer
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          selectedAreaId={null}
          selectedMapId="map-1"
          initialTarget={{
            tab: 'logs',
            deviceId: DEV_1_ID,
            interfaceName: 'ether1 (wan)',
            start: '2026-12-31T00:00:00.000Z',
            end: '2026-12-31T01:00:00.000Z',
            requestId: 1,
          }}
          datasources={[
            {
              id: 'bundled-victorialogs',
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
            },
            {
              id: 'loki-ext',
              uid: 'loki-ext',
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
            },
          ]}
        />,
      );

      await waitFor(() => {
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

      const structuredCallsBeforeLoki = mockQueryMonitoringLogs.mock.calls.length;
      fireEvent.change(screen.getByLabelText('Logs datasource'), { target: { value: 'loki-ext' } });

      await waitFor(() => {
        expect(mockQueryMonitoringRawLogs).toHaveBeenCalledWith(
          expect.objectContaining({
            datasource_id: 'loki-ext',
            query: '{job=~".+"}',
          }),
          expect.any(Object),
        );
      });
      expect(mockQueryMonitoringLogs.mock.calls.length).toBe(structuredCallsBeforeLoki);
      expect(screen.getByRole('button', { name: 'Live Tail' })).toBeDisabled();
      expect(screen.queryByLabelText('System Logs')).not.toBeInTheDocument();
      expect(screen.getByText('loki raw stream entry')).toBeInTheDocument();
    });
  });

  describe('SyslogSettingsDrawer', () => {
    it('loads runtime status, validates inputs, toggles allowlist CIDRs, and saves settings', async () => {
      const onClose = vi.fn();
      render(<SyslogSettingsDrawer open={true} onClose={onClose} />);

      await waitFor(() => {
        expect(screen.getByText('Configured')).toBeInTheDocument();
      });
      expect(screen.getByText('Listening')).toBeInTheDocument();
      expect(screen.queryByLabelText('Allowed CIDRs')).not.toBeInTheDocument();

      // Invalid burst < rate limit
      fireEvent.change(screen.getByLabelText('Rate Limit / IP (msg/s)'), {
        target: { value: '500' },
      });
      fireEvent.change(screen.getByLabelText('Rate Burst / IP'), {
        target: { value: '100' },
      });
      fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
      expect(
        screen.getByText('Burst per IP must be greater than or equal to the per-IP rate limit.'),
      ).toBeInTheDocument();
      expect(mockUpdateSyslogSettings).not.toHaveBeenCalled();

      // Switch to allowlist and exceed 64 CIDRs
      fireEvent.change(screen.getByLabelText('Rate Burst / IP'), {
        target: { value: '600' },
      });
      fireEvent.change(screen.getByLabelText('Unknown Source IP Policy'), {
        target: { value: 'allowlist' },
      });
      const tooMany = Array.from({ length: 65 }, (_, i) => `10.${i}.0.0/24`).join('\n');
      fireEvent.change(screen.getByLabelText('Allowed CIDRs'), {
        target: { value: tooMany },
      });
      fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
      expect(screen.getByText('Allowed CIDRs cannot exceed 64 entries.')).toBeInTheDocument();

      // Valid submit
      fireEvent.change(screen.getByLabelText('Allowed CIDRs'), {
        target: { value: '10.0.0.0/8\n192.168.88.0/24, 172.16.0.0/12' },
      });
      fireEvent.click(screen.getByLabelText(/Ingest Theia Backend Logs/));
      fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));

      await waitFor(() => {
        expect(mockUpdateSyslogSettings).toHaveBeenCalledWith({
          unknown_ip_policy: 'allowlist',
          allowed_cidrs: ['10.0.0.0/8', '192.168.88.0/24', '172.16.0.0/12'],
          rate_limit_per_ip: 500,
          rate_burst_per_ip: 600,
          app_logs_enabled: true,
        });
      });
      expect(screen.getByText('Settings saved')).toBeInTheDocument();
    });

    it('renders load error notice when fetchSyslogSettings rejects', async () => {
      mockFetchSyslogSettings.mockRejectedValueOnce(new Error('permission denied'));
      render(<SyslogSettingsDrawer open={true} onClose={vi.fn()} />);

      await waitFor(() => {
        expect(screen.getByText('permission denied')).toBeInTheDocument();
      });
    });
  });

  describe('LogVolumePanels', () => {
    it('switches group-by, zooms on bucket click/Enter, resets zoom, and filters via breakdown/legend', () => {
      const onGroupByChange = vi.fn();
      const onZoomRange = vi.fn();
      const onResetZoom = vi.fn();
      const onFilterTopic = vi.fn();
      const onFilterSeverity = vi.fn();
      const onFilterDevice = vi.fn();

      const { rerender } = render(
        <LogVolumePanels
          histogram={sampleHistogram}
          aggregations={sampleAggregations}
          groupBy="topic"
          onGroupByChange={onGroupByChange}
          loading={false}
          isZoomed={true}
          onZoomRange={onZoomRange}
          onResetZoom={onResetZoom}
          onFilterTopic={onFilterTopic}
          onFilterSeverity={onFilterSeverity}
          onFilterDevice={onFilterDevice}
        />,
      );

      // Group-by switch
      fireEvent.click(screen.getByRole('button', { name: 'Severity' }));
      expect(onGroupByChange).toHaveBeenCalledWith('severity');
      fireEvent.click(screen.getByRole('button', { name: 'Device' }));
      expect(onGroupByChange).toHaveBeenCalledWith('device_id');

      // Reset zoom
      fireEvent.click(screen.getByRole('button', { name: 'Reset zoom' }));
      expect(onResetZoom).toHaveBeenCalledTimes(1);

      // Keyboard zoom + tooltip on focus
      const bars = screen
        .getAllByRole('button')
        .filter((btn) => btn.getAttribute('aria-label')?.endsWith('logs'));
      fireEvent.focus(bars[0]);
      expect(screen.getByRole('tooltip')).toBeInTheDocument();
      fireEvent.keyDown(bars[0], { key: 'Enter' });
      expect(onZoomRange).toHaveBeenCalledWith(
        '2026-12-31T01:00:00.000Z',
        '2026-12-31T01:05:00.000Z',
      );

      // Legend click filters topic
      const volumeSection = screen.getByText('Log Volume').closest('section');
      expect(volumeSection).not.toBeNull();
      fireEvent.click(within(volumeSection!).getByRole('button', { name: /interface\s*10/i }));
      expect(onFilterTopic).toHaveBeenCalledWith('interface');

      // Top Breakdown switch & click-to-filter across dimensions
      const breakdownGroup = screen.getByRole('group', { name: 'Breakdown dimension' });
      fireEvent.click(within(breakdownGroup).getByRole('button', { name: 'Devices' }));
      fireEvent.click(screen.getByRole('button', { name: /core-rtr-1/i }));
      expect(onFilterDevice).toHaveBeenCalledWith(DEV_1_ID);

      fireEvent.click(within(breakdownGroup).getByRole('button', { name: 'Severities' }));
      const breakdownSection = screen.getByText('Top Breakdown').closest('section');
      expect(breakdownSection).not.toBeNull();
      expect(
        within(breakdownSection!).getAllByTestId('status-glyph').length,
      ).toBeGreaterThanOrEqual(2);
      fireEvent.click(screen.getByRole('button', { name: /warning\s*27/i }));
      expect(onFilterSeverity).toHaveBeenCalledWith('warning');

      // Legend click for severity groupBy renders StatusGlyphs
      rerender(
        <LogVolumePanels
          histogram={{
            ...sampleHistogram,
            group_by: 'severity',
            series: [{ key: 'critical', label: 'critical', values: [2, 2], total: 4 }],
          }}
          aggregations={sampleAggregations}
          groupBy="severity"
          onGroupByChange={onGroupByChange}
          loading={false}
          isZoomed={false}
          onZoomRange={onZoomRange}
          onResetZoom={onResetZoom}
          onFilterTopic={onFilterTopic}
          onFilterSeverity={onFilterSeverity}
          onFilterDevice={onFilterDevice}
        />,
      );
      expect(within(volumeSection!).getAllByTestId('status-glyph')).toHaveLength(1);
      fireEvent.click(within(volumeSection!).getByRole('button', { name: /critical\s*4/i }));
      expect(onFilterSeverity).toHaveBeenCalledWith('critical');
    });

    it('disables click-to-filter on non-UUID, empty, and other device buckets', () => {
      const onFilterDevice = vi.fn();
      render(
        <LogVolumePanels
          histogram={{
            ...sampleHistogram,
            group_by: 'device_id',
            series: [
              { key: DEV_1_ID, label: 'core-rtr-1', values: [5, 5], total: 10 },
              { key: 'other', label: 'other', values: [2, 2], total: 4 },
              { key: '', label: 'unknown', values: [1, 1], total: 2 },
            ],
          }}
          aggregations={{
            ...sampleAggregations,
            top_devices: [
              { key: DEV_1_ID, label: 'core-rtr-1', count: 10 },
              { key: 'other', label: 'other', count: 4 },
              { key: '', label: 'unknown', count: 2 },
            ],
          }}
          groupBy="device_id"
          onGroupByChange={vi.fn()}
          loading={false}
          isZoomed={false}
          onZoomRange={vi.fn()}
          onResetZoom={vi.fn()}
          onFilterTopic={vi.fn()}
          onFilterSeverity={vi.fn()}
          onFilterDevice={onFilterDevice}
        />,
      );

      const volumeSection = screen.getByText('Log Volume').closest('section')!;
      const otherLegend = within(volumeSection).getByRole('button', { name: /other\s*4/i });
      const unknownLegend = within(volumeSection).getByRole('button', { name: /unknown\s*2/i });
      expect(otherLegend).toBeDisabled();
      expect(unknownLegend).toBeDisabled();
      fireEvent.click(otherLegend);
      fireEvent.click(unknownLegend);
      expect(onFilterDevice).not.toHaveBeenCalled();

      const breakdownGroup = screen.getByRole('group', { name: 'Breakdown dimension' });
      fireEvent.click(within(breakdownGroup).getByRole('button', { name: 'Devices' }));
      const breakdownSection = screen.getByText('Top Breakdown').closest('section')!;
      const otherRow = within(breakdownSection).getByRole('button', { name: /other\s*4/i });
      const unknownRow = within(breakdownSection).getByRole('button', { name: /unknown\s*2/i });
      expect(otherRow).toBeDisabled();
      expect(unknownRow).toBeDisabled();
      fireEvent.click(otherRow);
      fireEvent.click(unknownRow);
      expect(onFilterDevice).not.toHaveBeenCalled();
    });
  });

  describe('LogStreamTable', () => {
    it('virtualizes >150 rows smoothly and updates the visible slice on scroll', () => {
      const entries = Array.from({ length: 180 }, (_, idx) => makeLogEntry(idx));
      render(
        <LogStreamTable
          entries={entries}
          loading={false}
          loadingMore={false}
          hasMore={false}
          liveTailActive={false}
          direction="desc"
          onDirectionChange={vi.fn()}
          onLoadMore={vi.fn()}
          onFilterDevice={vi.fn()}
          onFilterSourceIp={vi.fn()}
          onFilterTopic={vi.fn()}
        />,
      );

      expect(screen.getByText('180 entries')).toBeInTheDocument();
      const initialRows = screen.getAllByRole('listitem');
      expect(initialRows.length).toBeGreaterThan(0);
      expect(initialRows.length).toBeLessThan(80);
      expect(screen.queryByText('BGP neighbor flap #170 on ether1')).not.toBeInTheDocument();

      const scroller = screen.getByTestId('log-stream-scroller');
      fireEvent.scroll(scroller, { target: { scrollTop: 5500 } });
      expect(screen.getByText('BGP neighbor flap #170 on ether1')).toBeInTheDocument();
    });

    it('supports Show time, Show labels, Wrap lines, row expansion, clipboard copy, quick filters, and Jump to latest', async () => {
      const writeText = vi.fn().mockResolvedValue(undefined);
      Object.defineProperty(navigator, 'clipboard', {
        configurable: true,
        value: { writeText },
      });

      const onFilterDevice = vi.fn();
      const onFilterSourceIp = vi.fn();
      const onFilterTopic = vi.fn();
      const onDirectionChange = vi.fn();
      const onLoadMore = vi.fn();

      const entries = [
        makeLogEntry(1),
        makeLogEntry(2, { device_id: undefined, hostname: '', source_ip: '198.51.100.7' }),
      ];
      const { rerender } = render(
        <LogStreamTable
          entries={entries}
          loading={false}
          loadingMore={false}
          hasMore={true}
          liveTailActive={false}
          direction="desc"
          onDirectionChange={onDirectionChange}
          onLoadMore={onLoadMore}
          onFilterDevice={onFilterDevice}
          onFilterSourceIp={onFilterSourceIp}
          onFilterTopic={onFilterTopic}
        />,
      );

      // Toggles: Show time, Show labels, Wrap lines
      expect(screen.getByText('core-rtr-1')).toBeInTheDocument();
      expect(screen.getAllByText('bgp').length).toBeGreaterThan(0);

      fireEvent.click(screen.getByLabelText('Show time'));
      expect(screen.queryByText(/2026-12-31 01:00:01\.000/)).not.toBeInTheDocument();

      fireEvent.click(screen.getByLabelText('Show labels'));
      expect(screen.queryByText('core-rtr-1')).not.toBeInTheDocument();

      fireEvent.click(screen.getByLabelText('Wrap lines'));
      expect(screen.getByText('BGP neighbor flap #1 on ether1').className).toContain(
        'whitespace-pre-wrap',
      );

      // Expand details & copy JSON / message
      const expandButtons = screen.getAllByLabelText('Expand log details');
      fireEvent.click(expandButtons[0]);
      expect(screen.getByText('Structured Log Details')).toBeInTheDocument();
      expect(screen.getByText('198.51.100.2')).toBeInTheDocument();

      fireEvent.click(screen.getByRole('button', { name: 'Copy JSON' }));
      await waitFor(() => {
        expect(screen.getByRole('button', { name: 'Copied JSON' })).toBeInTheDocument();
      });
      expect(writeText).toHaveBeenCalledWith(JSON.stringify(entries[0], null, 2));

      fireEvent.click(screen.getByRole('button', { name: 'Copy message' }));
      await waitFor(() => {
        expect(screen.getByRole('button', { name: 'Copied message' })).toBeInTheDocument();
      });
      expect(writeText).toHaveBeenCalledWith(entries[0].message);

      fireEvent.click(screen.getByRole('button', { name: 'Filter device' }));
      expect(onFilterDevice).toHaveBeenCalledWith(DEV_1_ID);
      fireEvent.click(screen.getByRole('button', { name: 'Filter topic' }));
      expect(onFilterTopic).toHaveBeenCalledWith('bgp');

      // Expand row without device_id to verify Filter IP
      fireEvent.click(expandButtons[1]);
      fireEvent.click(screen.getByRole('button', { name: 'Filter IP' }));
      expect(onFilterSourceIp).toHaveBeenCalledWith('198.51.100.7');

      // Direction & pagination
      fireEvent.click(screen.getByRole('button', { name: 'Newest first' }));
      expect(onDirectionChange).toHaveBeenCalledWith('asc');
      fireEvent.click(screen.getByRole('button', { name: 'Load older logs' }));
      expect(onLoadMore).toHaveBeenCalledTimes(1);

      // Live tail jump-to-latest
      rerender(
        <LogStreamTable
          entries={entries}
          loading={false}
          loadingMore={false}
          hasMore={false}
          liveTailActive={true}
          direction="desc"
          onDirectionChange={onDirectionChange}
          onLoadMore={onLoadMore}
          onFilterDevice={onFilterDevice}
          onFilterSourceIp={onFilterSourceIp}
          onFilterTopic={onFilterTopic}
        />,
      );
      const scroller = screen.getByTestId('log-stream-scroller');
      const scrollToSpy = vi.fn();
      scroller.scrollTo = scrollToSpy;
      fireEvent.scroll(scroller, { target: { scrollTop: 240 } });
      fireEvent.click(screen.getByRole('button', { name: 'Jump to latest' }));
      expect(scrollToSpy).toHaveBeenCalledWith({ top: 0, behavior: 'smooth' });
    });

    it('keeps expanded rows open across Live Tail prepends, prunes orphaned keys, resets scrollTop, styles INFO with --theia-info, and labels asc pagination', () => {
      const initial = [
        makeLogEntry(1, { severity: 'info', message: 'info target row' }),
        makeLogEntry(2, { severity: 'error', message: 'error row' }),
      ];
      const { rerender } = render(
        <LogStreamTable
          entries={initial}
          loading={false}
          loadingMore={false}
          hasMore={true}
          liveTailActive={false}
          direction="asc"
          onDirectionChange={vi.fn()}
          onLoadMore={vi.fn()}
          onFilterDevice={vi.fn()}
          onFilterSourceIp={vi.fn()}
          onFilterTopic={vi.fn()}
        />,
      );

      // Asc pagination label
      expect(screen.getByRole('button', { name: 'Load newer logs' })).toBeInTheDocument();

      // INFO badge uses blue --theia-info classes
      const infoBadge = screen.getByText('INFO').parentElement;
      expect(infoBadge?.className).toContain('border-info-border');
      expect(infoBadge?.className).toContain('bg-info-bg');
      expect(infoBadge?.className).toContain('text-info');

      // Expand first row, then prepend a Live Tail row: expanded details must remain open.
      fireEvent.click(screen.getAllByLabelText('Expand log details')[0]);
      expect(screen.getByText('Structured Log Details')).toBeInTheDocument();

      const prepended = [makeLogEntry(99, { message: 'prepended live row' }), ...initial];
      rerender(
        <LogStreamTable
          entries={prepended}
          loading={false}
          loadingMore={false}
          hasMore={false}
          liveTailActive={true}
          direction="desc"
          onDirectionChange={vi.fn()}
          onLoadMore={vi.fn()}
          onFilterDevice={vi.fn()}
          onFilterSourceIp={vi.fn()}
          onFilterTopic={vi.fn()}
        />,
      );
      expect(screen.getByText('Structured Log Details')).toBeInTheDocument();

      // Replace with 150 completely new entries: orphaned expandedKey is pruned so virtualization stays active.
      const largeBatch = Array.from({ length: 150 }, (_, idx) =>
        makeLogEntry(200 + idx, { message: `fresh batch row #${idx}` }),
      );
      rerender(
        <LogStreamTable
          entries={largeBatch}
          loading={false}
          loadingMore={false}
          hasMore={false}
          liveTailActive={false}
          direction="desc"
          onDirectionChange={vi.fn()}
          onLoadMore={vi.fn()}
          onFilterDevice={vi.fn()}
          onFilterSourceIp={vi.fn()}
          onFilterTopic={vi.fn()}
        />,
      );
      expect(screen.queryByText('Structured Log Details')).not.toBeInTheDocument();
      expect(screen.getAllByRole('listitem').length).toBeLessThan(80);

      // Scroll far down, empty entries, then repopulate 120 rows: scrollTop resets so rows are visible.
      const scroller = screen.getByTestId('log-stream-scroller');
      fireEvent.scroll(scroller, { target: { scrollTop: 4800 } });

      rerender(
        <LogStreamTable
          entries={[]}
          loading={false}
          loadingMore={false}
          hasMore={false}
          liveTailActive={false}
          direction="desc"
          onDirectionChange={vi.fn()}
          onLoadMore={vi.fn()}
          onFilterDevice={vi.fn()}
          onFilterSourceIp={vi.fn()}
          onFilterTopic={vi.fn()}
        />,
      );

      const repopulated = Array.from({ length: 120 }, (_, idx) =>
        makeLogEntry(500 + idx, { message: `repopulated row #${idx}` }),
      );
      rerender(
        <LogStreamTable
          entries={repopulated}
          loading={false}
          loadingMore={false}
          hasMore={false}
          liveTailActive={false}
          direction="desc"
          onDirectionChange={vi.fn()}
          onLoadMore={vi.fn()}
          onFilterDevice={vi.fn()}
          onFilterSourceIp={vi.fn()}
          onFilterTopic={vi.fn()}
        />,
      );
      expect(screen.getByText('repopulated row #0')).toBeInTheDocument();
    });

    it('preserves scrollTop when incoming entries arrive while wrapLines is enabled or a row is expanded', () => {
      const wrappedEntries = Array.from({ length: 10 }, (_, idx) =>
        makeLogEntry(idx, { message: `wrapped line #${idx} ${'x'.repeat(120)}` }),
      );
      const { rerender, unmount } = render(
        <LogStreamTable
          entries={wrappedEntries}
          loading={false}
          loadingMore={false}
          hasMore={false}
          liveTailActive={true}
          direction="desc"
          onDirectionChange={vi.fn()}
          onLoadMore={vi.fn()}
          onFilterDevice={vi.fn()}
          onFilterSourceIp={vi.fn()}
          onFilterTopic={vi.fn()}
        />,
      );

      fireEvent.click(screen.getByLabelText('Wrap lines'));
      const wrappedScroller = screen.getByTestId('log-stream-scroller');
      wrappedScroller.scrollTop = 420;
      fireEvent.scroll(wrappedScroller, { target: { scrollTop: 420 } });

      rerender(
        <LogStreamTable
          entries={[
            makeLogEntry(999, { message: 'incoming wrapped live entry' }),
            ...wrappedEntries,
          ]}
          loading={false}
          loadingMore={false}
          hasMore={false}
          liveTailActive={true}
          direction="desc"
          onDirectionChange={vi.fn()}
          onLoadMore={vi.fn()}
          onFilterDevice={vi.fn()}
          onFilterSourceIp={vi.fn()}
          onFilterTopic={vi.fn()}
        />,
      );
      expect(wrappedScroller.scrollTop).toBe(420);
      unmount();

      // Expanded row on a stream above VIRTUALIZE_LOG_THRESHOLD: scrollTop past estimated 34px ceiling must not be clamped.
      const largeEntries = Array.from({ length: 110 }, (_, idx) =>
        makeLogEntry(idx, { message: `expanded stream row #${idx}` }),
      );
      const { rerender: rerenderExpanded } = render(
        <LogStreamTable
          entries={largeEntries}
          loading={false}
          loadingMore={false}
          hasMore={false}
          liveTailActive={true}
          direction="desc"
          onDirectionChange={vi.fn()}
          onLoadMore={vi.fn()}
          onFilterDevice={vi.fn()}
          onFilterSourceIp={vi.fn()}
          onFilterTopic={vi.fn()}
        />,
      );

      fireEvent.click(screen.getAllByLabelText('Expand log details')[0]);
      const expandedScroller = screen.getByTestId('log-stream-scroller');
      expandedScroller.scrollTop = 4000;
      fireEvent.scroll(expandedScroller, { target: { scrollTop: 4000 } });

      rerenderExpanded(
        <LogStreamTable
          entries={[
            makeLogEntry(1000, { message: 'incoming expanded live entry' }),
            ...largeEntries,
          ]}
          loading={false}
          loadingMore={false}
          hasMore={false}
          liveTailActive={true}
          direction="desc"
          onDirectionChange={vi.fn()}
          onLoadMore={vi.fn()}
          onFilterDevice={vi.fn()}
          onFilterSourceIp={vi.fn()}
          onFilterTopic={vi.fn()}
        />,
      );
      expect(expandedScroller.scrollTop).toBe(4000);
    });
  });

  describe('LogExplorer', () => {
    it('renders KPI stats, StatusGlyph severity pills, scope switching, System Logs RBAC, topics, and regex omitting empty exclude', async () => {
      const { unmount } = render(
        <LogExplorer
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          selectedAreaId={null}
          selectedMapId="map-1"
        />,
      );

      await waitFor(() => {
        expect(screen.getByText('120')).toBeInTheDocument();
      });
      expect(screen.getByText('14')).toBeInTheDocument();
      expect(screen.getByText('27')).toBeInTheDocument();

      // System Logs hidden without monitoring:system:read
      expect(screen.queryByLabelText('System Logs')).not.toBeInTheDocument();

      // Severity pills carry color-blind-safe StatusGlyphs
      const sevGroup = screen.getByRole('group', { name: 'Severity filters' });
      const glyphs = sevGroup.querySelectorAll('[data-testid="status-glyph"]');
      expect(glyphs).toHaveLength(5);
      expect(Array.from(glyphs).map((el) => el.getAttribute('data-status'))).toEqual([
        'critical',
        'down',
        'warning',
        'probing',
        'unknown',
      ]);

      // Click-to-filter KPI cards
      const critBtn = screen.getByRole('button', { name: /Critical \/ Error Logs/i });
      const warnBtn = screen.getByRole('button', { name: /Warning Logs/i });
      const filteredBtn = screen.getByRole('button', { name: /Filtered Logs/i });
      expect(filteredBtn).toHaveAttribute('aria-pressed', 'true');
      expect(critBtn).toHaveAttribute('aria-pressed', 'false');
      expect(mockQueryMonitoringLogs).toHaveBeenCalledWith(
        expect.objectContaining({ include_summary: false }),
        expect.any(Object),
      );

      fireEvent.click(critBtn);
      expect(critBtn).toHaveAttribute('aria-pressed', 'true');
      await waitFor(() => {
        expect(mockQueryMonitoringLogs).toHaveBeenLastCalledWith(
          expect.objectContaining({ severities: ['critical', 'error'] }),
          expect.any(Object),
        );
      });

      fireEvent.click(warnBtn);
      expect(warnBtn).toHaveAttribute('aria-pressed', 'true');
      await waitFor(() => {
        expect(mockQueryMonitoringLogs).toHaveBeenLastCalledWith(
          expect.objectContaining({ severities: ['warning'] }),
          expect.any(Object),
        );
      });

      fireEvent.click(filteredBtn);
      await waitFor(() => {
        const lastCall = mockQueryMonitoringLogs.mock.lastCall?.[0] as Record<string, unknown>;
        expect(lastCall.severities).toBeUndefined();
      });

      // Scope switching: Devices, Areas, Saved Map, Vendor
      const scopeSelect = screen.getByLabelText('Log scope');
      fireEvent.change(scopeSelect, { target: { value: 'devices' } });
      fireEvent.click(screen.getByRole('button', { name: 'Select devices' }));
      fireEvent.click(screen.getByLabelText(/core-rtr-1/i));
      fireEvent.click(screen.getByRole('button', { name: 'Done' }));
      await waitFor(() => {
        expect(mockQueryMonitoringLogs).toHaveBeenLastCalledWith(
          expect.objectContaining({ device_ids: [DEV_1_ID] }),
          expect.any(Object),
        );
      });

      fireEvent.change(scopeSelect, { target: { value: 'areas' } });
      fireEvent.click(screen.getByRole('button', { name: 'Select areas' }));
      fireEvent.click(screen.getByLabelText('Backbone'));
      fireEvent.click(screen.getByRole('button', { name: 'Done' }));
      await waitFor(() => {
        expect(mockQueryMonitoringLogs).toHaveBeenLastCalledWith(
          expect.objectContaining({ area_ids: ['area-1'] }),
          expect.any(Object),
        );
      });

      fireEvent.change(scopeSelect, { target: { value: 'map' } });
      await waitFor(() => {
        expect(mockQueryMonitoringLogs).toHaveBeenLastCalledWith(
          expect.objectContaining({ map_id: 'map-1' }),
          expect.any(Object),
        );
      });

      fireEvent.change(scopeSelect, { target: { value: 'vendor' } });
      fireEvent.change(screen.getByLabelText('Vendor scope'), { target: { value: 'mikrotik' } });
      await waitFor(() => {
        expect(mockQueryMonitoringLogs).toHaveBeenLastCalledWith(
          expect.objectContaining({ vendors: ['mikrotik'] }),
          expect.any(Object),
        );
      });

      // Topic picker + removable chip
      const topicPickerButton = screen
        .getAllByRole('button', { name: 'Topics' })
        .find((btn) => !btn.hasAttribute('aria-pressed'));
      expect(topicPickerButton).toBeDefined();
      fireEvent.click(topicPickerButton!);
      fireEvent.click(screen.getByLabelText('bgp'));
      fireEvent.click(screen.getByRole('button', { name: 'Done' }));
      await waitFor(() => {
        expect(mockQueryMonitoringLogs).toHaveBeenLastCalledWith(
          expect.objectContaining({ topics: ['bgp'] }),
          expect.any(Object),
        );
      });
      expect(screen.getByText('topic=bgp')).toBeInTheDocument();

      // Include regex sent, empty exclude regex omitted
      const includeInput = screen.getByLabelText('Include regex or search');
      const excludeInput = screen.getByLabelText('Exclude regex');
      fireEvent.change(includeInput, { target: { value: 'ether1' } });
      fireEvent.keyDown(includeInput, { key: 'Enter' });
      fireEvent.change(excludeInput, { target: { value: '   ' } });
      fireEvent.keyDown(excludeInput, { key: 'Enter' });
      await waitFor(() => {
        const lastCall = mockQueryMonitoringLogs.mock.lastCall?.[0] as Record<string, unknown>;
        expect(lastCall.include_regex).toBe('ether1');
        expect(lastCall.exclude_regex).toBeUndefined();
        expect('exclude_regex' in lastCall).toBe(false);
      });

      unmount();

      // System Logs toggle visible and functional with monitoring:system:read
      currentPermissions = ['monitoring:read', 'logs:read', 'monitoring:system:read'];
      render(
        <LogExplorer
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          selectedAreaId={null}
          selectedMapId="map-1"
        />,
      );
      await waitFor(() => {
        expect(mockQueryMonitoringLogs).toHaveBeenCalled();
      });
      fireEvent.click(screen.getByLabelText('System Logs'));
      await waitFor(() => {
        expect(mockQueryMonitoringLogs).toHaveBeenLastCalledWith(
          expect.objectContaining({ source_type: 'all' }),
          expect.any(Object),
        );
      });
    });

    it('supports histogram bucket zoom + Clear zoom, saved queries save/load/delete, and CSV/JSON export', async () => {
      currentPermissions = ['monitoring:read', 'logs:read', 'dashboards:write'];
      const createObjectURL = vi.fn().mockReturnValue('blob:mock-url');
      const revokeObjectURL = vi.fn();
      Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: createObjectURL });
      Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: revokeObjectURL });
      const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});

      render(
        <LogExplorer
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          selectedAreaId={null}
          selectedMapId="map-1"
        />,
      );

      await waitFor(() => {
        expect(screen.getByText('120')).toBeInTheDocument();
      });

      // Histogram bucket click zoom + Clear zoom
      const bars = screen
        .getAllByRole('button')
        .filter((btn) => /:\s*\d+\s+logs$/.test(btn.getAttribute('aria-label') ?? ''));
      expect(bars.length).toBeGreaterThan(0);
      fireEvent.pointerDown(bars[0]);
      fireEvent.pointerUp(bars[0]);
      await waitFor(() => {
        expect(screen.getByRole('button', { name: 'Clear zoom' })).toBeInTheDocument();
      });
      expect(mockQueryMonitoringLogs).toHaveBeenLastCalledWith(
        expect.objectContaining({
          start: '2026-12-31T01:00:00.000Z',
          end: '2026-12-31T01:05:00.000Z',
        }),
        expect.any(Object),
      );
      fireEvent.click(screen.getByRole('button', { name: 'Clear zoom' }));
      await waitFor(() => {
        expect(screen.queryByRole('button', { name: 'Clear zoom' })).not.toBeInTheDocument();
      });

      // Saved queries: load existing, save new, delete existing
      fireEvent.click(screen.getByRole('button', { name: 'Saved' }));
      expect(screen.getByText('Core BGP Flaps')).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: 'Save current' }));
      fireEvent.change(screen.getByLabelText(/Query Name/i), {
        target: { value: 'Interface Errors' },
      });
      fireEvent.click(screen.getByLabelText('Share with all operators'));
      fireEvent.click(screen.getByRole('button', { name: 'Save query' }));
      await waitFor(() => {
        expect(mockCreateSavedLogQuery).toHaveBeenCalledWith(
          expect.objectContaining({
            name: 'Interface Errors',
            is_shared: true,
          }),
        );
      });

      fireEvent.click(screen.getByRole('button', { name: 'Saved' }));
      fireEvent.click(screen.getByText('Core BGP Flaps'));
      await waitFor(() => {
        expect(mockQueryMonitoringLogs).toHaveBeenLastCalledWith(
          expect.objectContaining({
            device_ids: [DEV_1_ID],
            topics: ['bgp'],
            severities: ['error'],
            include_regex: 'neighbor',
          }),
          expect.any(Object),
        );
      });

      fireEvent.click(screen.getByRole('button', { name: 'Saved' }));
      fireEvent.click(screen.getByRole('button', { name: 'Delete saved query Core BGP Flaps' }));
      await waitFor(() => {
        expect(mockDeleteSavedLogQuery).toHaveBeenCalledWith('sq-1');
      });

      // CSV & JSON export (object URL is revoked asynchronously after 1s)
      fireEvent.click(screen.getByRole('button', { name: 'CSV' }));
      await waitFor(() => {
        expect(mockExportMonitoringLogs).toHaveBeenCalledWith(
          expect.objectContaining({ format: 'csv' }),
        );
        expect(createObjectURL).toHaveBeenCalledTimes(1);
      });
      await waitFor(
        () => {
          expect(revokeObjectURL).toHaveBeenCalledWith('blob:mock-url');
        },
        { timeout: 2000 },
      );

      mockExportMonitoringLogs.mockResolvedValueOnce({
        blob: new Blob(['[]'], { type: 'application/json' }),
        filename: 'logs-export.json',
      });
      fireEvent.click(screen.getByRole('button', { name: 'JSON' }));
      await waitFor(() => {
        expect(mockExportMonitoringLogs).toHaveBeenCalledWith(
          expect.objectContaining({ format: 'json' }),
        );
        expect(clickSpy).toHaveBeenCalledTimes(2);
      });
    });

    it('toggles Live Tail, streams SSE rows, and stops cleanly', async () => {
      const fetchMock = vi.fn<typeof fetch>();
      const liveEntry = makeLogEntry(99, { message: 'live syslog packet arrived' });
      fetchMock.mockResolvedValueOnce(createSSELiveStream(liveEntry));
      vi.stubGlobal('fetch', fetchMock);

      render(
        <LogExplorer
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          selectedAreaId={null}
          selectedMapId="map-1"
        />,
      );

      await waitFor(() => {
        expect(screen.getByText('120')).toBeInTheDocument();
      });

      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Live Tail' }));
      });
      expect(screen.getByRole('button', { name: 'Stop Live Tail' })).toBeInTheDocument();
      expect(screen.queryByText('Filtered Logs')).not.toBeInTheDocument();

      await waitFor(
        () => {
          expect(screen.getByText('live syslog packet arrived')).toBeInTheDocument();
        },
        { timeout: 2000 },
      );

      fireEvent.click(screen.getByRole('button', { name: 'Stop Live Tail' }));
      expect(screen.getByRole('button', { name: 'Live Tail' })).toBeInTheDocument();
      await waitFor(() => {
        expect(screen.getByText('Filtered Logs')).toBeInTheDocument();
      });
    });

    it('renders VictoriaLogs unconfigured state on 503 victorialogs_not_configured', async () => {
      mockQueryMonitoringLogs.mockRejectedValueOnce(
        new VictoriaLogsNotConfiguredError('/api/v1/monitoring/logs/query', 'VL disabled'),
      );

      render(
        <LogExplorer
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          selectedAreaId={null}
          selectedMapId="map-1"
        />,
      );

      await waitFor(() => {
        expect(screen.getByText('VictoriaLogs is not configured')).toBeInTheDocument();
      });
      expect(screen.getByText(/THEIA_VICTORIALOGS_URL/i)).toBeInTheDocument();
    });

    it('validates custom time drafts, reverts on Cancel, and dismisses mutually-exclusive popovers on Escape', async () => {
      render(
        <LogExplorer
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          selectedAreaId={null}
          selectedMapId="map-1"
        />,
      );

      await waitFor(() => {
        expect(screen.getByText('120')).toBeInTheDocument();
      });
      const callsBefore = mockQueryMonitoringLogs.mock.calls.length;

      // Opening Topics then Saved closes Topics (mutual exclusion)
      const topicsBtn = screen
        .getAllByRole('button', { name: 'Topics' })
        .find((btn) => !btn.hasAttribute('aria-pressed'))!;
      const savedBtn = screen.getByRole('button', { name: 'Saved' });
      fireEvent.click(topicsBtn);
      expect(topicsBtn).toHaveAttribute('aria-expanded', 'true');
      fireEvent.click(savedBtn);
      expect(topicsBtn).toHaveAttribute('aria-expanded', 'false');
      expect(savedBtn).toHaveAttribute('aria-expanded', 'true');

      // Escape closes active popover
      fireEvent.keyDown(document, { key: 'Escape' });
      expect(savedBtn).toHaveAttribute('aria-expanded', 'false');

      // Custom time range draft edits do NOT fire queries; invalid range shows inline error
      const customBtn = screen.getByRole('button', { name: 'Custom' });
      fireEvent.click(customBtn);
      expect(customBtn).toHaveAttribute('aria-expanded', 'true');

      fireEvent.change(screen.getByLabelText('Start'), {
        target: { value: '2026-12-31T02:00' },
      });
      fireEvent.change(screen.getByLabelText('End'), {
        target: { value: '2026-12-31T01:00' },
      });
      expect(mockQueryMonitoringLogs.mock.calls.length).toBe(callsBefore);

      fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
      expect(screen.getByRole('alert')).toHaveTextContent('Start time must be before end time.');
      expect(mockQueryMonitoringLogs.mock.calls.length).toBe(callsBefore);

      // >90 days rejected
      fireEvent.change(screen.getByLabelText('Start'), {
        target: { value: '2026-01-01T00:00' },
      });
      fireEvent.change(screen.getByLabelText('End'), {
        target: { value: '2026-12-31T00:00' },
      });
      fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
      expect(screen.getByRole('alert')).toHaveTextContent('Custom range cannot exceed 90 days.');

      // Cancel closes without querying
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
      expect(customBtn).toHaveAttribute('aria-expanded', 'false');
      expect(mockQueryMonitoringLogs.mock.calls.length).toBe(callsBefore);

      // Valid Apply commits and queries
      fireEvent.click(customBtn);
      fireEvent.change(screen.getByLabelText('Start'), {
        target: { value: '2026-12-31T01:00' },
      });
      fireEvent.change(screen.getByLabelText('End'), {
        target: { value: '2026-12-31T02:00' },
      });
      fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
      await waitFor(() => {
        expect(mockQueryMonitoringLogs.mock.calls.length).toBe(callsBefore + 1);
      });
    });

    it('nudges pagination boundary by 1ms, deduplicates overlapping entries, and shows Reconnect on Live Tail error', async () => {
      const nowMs = Date.now();
      const entryATs = new Date(nowMs - 5 * 60_000).toISOString();
      const expectedNudgedEnd = new Date(Date.parse(entryATs) - 1).toISOString();
      const entryBTs = new Date(nowMs - 6 * 60_000).toISOString();
      const entryA = makeLogEntry(10, {
        timestamp: entryATs,
        message: 'page-1 row',
      });
      const entryB = makeLogEntry(11, {
        timestamp: entryBTs,
        message: 'page-2 row',
      });
      mockQueryMonitoringLogs
        .mockResolvedValueOnce({
          ...sampleQueryResponse,
          entries: [entryA],
          has_more: true,
        })
        .mockResolvedValueOnce({
          ...sampleQueryResponse,
          entries: [entryA, entryB],
          has_more: true,
        })
        .mockResolvedValueOnce({
          ...sampleQueryResponse,
          entries: [entryB],
          has_more: true,
        });

      render(
        <LogExplorer
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          selectedAreaId={null}
          selectedMapId="map-1"
        />,
      );

      await waitFor(() => {
        expect(screen.getByText('page-1 row')).toBeInTheDocument();
      });

      // Click Load older logs -> end nudged by 1ms, duplicate entryA filtered out
      fireEvent.click(screen.getByRole('button', { name: 'Load older logs' }));
      await waitFor(() => {
        expect(screen.getByText('page-2 row')).toBeInTheDocument();
      });
      expect(mockQueryMonitoringLogs).toHaveBeenLastCalledWith(
        expect.objectContaining({
          end: expectedNudgedEnd,
          include_summary: false,
        }),
        expect.objectContaining({ signal: expect.any(AbortSignal) }),
      );
      expect(screen.getAllByText('page-1 row')).toHaveLength(1);

      // Next page returns only already-seen entryB -> hasMore becomes false and button disappears
      fireEvent.click(screen.getByRole('button', { name: 'Load older logs' }));
      await waitFor(() => {
        expect(screen.queryByRole('button', { name: 'Load older logs' })).not.toBeInTheDocument();
      });

      // Live Tail error displays Reconnect button instead of Pause
      const fetchMock = vi.fn<typeof fetch>();
      fetchMock
        .mockResolvedValueOnce(
          new Response(JSON.stringify({ error: 'forbidden' }), {
            status: 403,
            headers: { 'Content-Type': 'application/json' },
          }),
        )
        .mockResolvedValueOnce(
          createSSELiveStream(makeLogEntry(50, { message: 'reconnected row' })),
        );
      vi.stubGlobal('fetch', fetchMock);

      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Live Tail' }));
      });
      await waitFor(() => {
        expect(screen.getByRole('button', { name: 'Reconnect' })).toBeInTheDocument();
      });
      expect(screen.queryByRole('button', { name: 'Pause' })).not.toBeInTheDocument();

      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Reconnect' }));
      });
      await waitFor(
        () => {
          expect(screen.getByText('reconnected row')).toBeInTheDocument();
        },
        { timeout: 2000 },
      );
    });
  });
});
