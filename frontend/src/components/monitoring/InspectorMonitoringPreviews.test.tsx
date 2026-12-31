/**
 * Covers pure-SVG InlineSparkline geometry/states and lazy, abortable, WS-stable
 * monitoring preview tabs in DeviceDetailsPanel and LinkDetailsPanel.
 */
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { deleteLink, fetchDeviceInterfaces, updateLink } from '../../api/client';
import {
  DatasourceNotConfiguredError,
  type MetricsQueryResponse,
  type MetricsSeriesPoint,
  queryMonitoringMetrics,
} from '../../api/monitoringDatasources';
import {
  type LogQueryResponse,
  queryMonitoringLogs,
  VictoriaLogsNotConfiguredError,
} from '../../api/monitoringLogs';
import type { Device, InterfaceInfo, Link } from '../../types/api';
import type { DeviceMetricsDTO } from '../../types/metrics';
import { DeviceDetailsPanel } from '../DeviceDetailsPanel';
import { LinkDetailsPanel } from '../LinkDetailsPanel';
import { BUILTIN_DASHBOARD_UIDS, escapeRegexLiteral } from './drilldown';
import { InlineSparkline } from './InlineSparkline';

vi.mock('../../api/client', () => ({
  fetchDeviceInterfaces: vi.fn(),
  updateLink: vi.fn(),
  deleteLink: vi.fn(),
}));

vi.mock('../../api/monitoringDatasources', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api/monitoringDatasources')>();
  return {
    ...actual,
    queryMonitoringMetrics: vi.fn(),
  };
});

vi.mock('../../api/monitoringLogs', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api/monitoringLogs')>();
  return {
    ...actual,
    queryMonitoringLogs: vi.fn(),
  };
});

const ONE_HOUR_MS = 3_600_000;
const TWENTY_FOUR_HOURS_MS = 86_400_000;

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function mockMetricsResponse(
  values: MetricsSeriesPoint[] = [
    { timestampMs: 1_000, value: 20 },
    { timestampMs: 2_000, value: 40 },
  ],
): MetricsQueryResponse {
  return {
    datasource_id: 'ds-vm',
    result_type: 'matrix',
    series: [{ metric: { device_id: 'dev-1' }, values }],
    duration_ms: 5,
  };
}

function mockLogsResponse(overrides: Partial<LogQueryResponse> = {}): LogQueryResponse {
  return {
    entries: [
      {
        timestamp: '2026-12-31T04:00:00Z',
        message: 'link down on ether1 (wan)+[0]',
        source_type: 'syslog',
        severity: 'error',
        facility: 'daemon',
        topic: 'interface',
        topics: ['interface', 'error'],
        device_id: 'dev-1',
        hostname: 'router-01',
        vendor: 'mikrotik',
        stream_id: 'stream-1',
      },
    ],
    count: 1,
    has_more: false,
    truncated: false,
    duration_ms: 4,
    start: '2026-12-30T05:00:00Z',
    end: '2026-12-31T05:00:00Z',
    ...overrides,
  };
}

function mockDevice(overrides: Partial<Device> = {}): Device {
  return {
    id: 'dev-1',
    hostname: 'router-01',
    ip: '10.0.0.1',
    notes: null,
    device_type: 'router',
    poll_class: 'core',
    poll_interval_override: null,
    status: 'up',
    sys_name: 'router-01',
    sys_descr: 'RouterOS',
    hardware_model: 'RB4011',
    vendor: 'mikrotik',
    managed: true,
    interfaces: [],
    backup_supported: true,
    metrics_source: 'snmp',
    prometheus_label_name: 'instance',
    prometheus_label_value: '10.0.0.1:9100',
    area_ids: [],
    addresses: [],
    ...overrides,
  };
}

function mockDeviceMetrics(overrides: Partial<DeviceMetricsDTO> = {}): DeviceMetricsDTO {
  return {
    device_id: 'dev-1',
    operational_status: 'up',
    primary_health: 'up_fresh',
    runtime_flags: [],
    field_states: { uptime: 'ok', cpu: 'ok', memory: 'ok' },
    network_reachable: 'true',
    snmp_reachable: 'true',
    reachability: 'up',
    health: 'healthy',
    freshness: 'fresh',
    primary_reason: 'ok',
    metrics_status: 'available',
    metrics_reason: 'ok',
    alert_status: 'normal',
    firing_alert_count: 0,
    last_collected_at: '2026-12-31T04:59:00Z',
    last_polled_at: '2026-12-31T04:59:00Z',
    expected_poll_interval_seconds: 30,
    cpu_percent: 25,
    mem_percent: 40,
    temp_celsius: 46,
    uptime_secs: 3600,
    ...overrides,
  };
}

function mockInterface(ifName: string): InterfaceInfo {
  return {
    if_name: ifName,
    if_descr: ifName,
    speed: 1_000_000_000,
    oper_status: 'up',
    admin_status: 'up',
    in_use: false,
  };
}

function mockLink(overrides: Partial<Link> = {}): Link {
  return {
    id: 'link-1',
    source_device_id: 'dev-1',
    source_if_name: 'ether1',
    target_device_id: 'dev-2',
    target_if_name: 'ether2',
    discovery_protocol: 'lldp',
    source_if_speed: 1_000_000_000,
    source_if_oper_status: 'up',
    target_if_speed: 1_000_000_000,
    target_if_oper_status: 'up',
    ...overrides,
  };
}

describe('InlineSparkline', () => {
  it('renders SVG line path, area path, latest point circle, and formatted Min/Avg/Latest values', () => {
    const { container } = render(
      <InlineSparkline
        label="CPU"
        unit="percent"
        colorSlot={2}
        points={[
          { timestampMs: 1_000, value: 10 },
          { timestampMs: 2_000, value: 20 },
          { timestampMs: 3_000, value: 30 },
        ]}
      />,
    );

    const svg = container.querySelector('svg');
    expect(svg).toBeInTheDocument();
    const paths = svg?.querySelectorAll('path') ?? [];
    expect(paths).toHaveLength(2);
    expect(paths[0]).toHaveAttribute('fill-opacity', '0.14');
    expect(paths[0].getAttribute('d')).toMatch(/^M.+Z$/);
    expect(paths[1]).toHaveAttribute('fill', 'none');
    expect(paths[1]).toHaveAttribute('stroke', 'var(--theia-chart-2, var(--theia-primary))');
    expect(svg?.querySelectorAll('circle')).toHaveLength(1);
    expect(svg?.querySelector('circle')).toHaveAttribute('r', '2.5');

    expect(screen.getByText('CPU')).toBeInTheDocument();
    expect(screen.getByText('30.0%')).toBeInTheDocument();
    expect(screen.getByText('Min 10.0%')).toBeInTheDocument();
    expect(screen.getByText('Avg 20.0%')).toBeInTheDocument();
    expect(screen.getByText('Latest 30.0%')).toBeInTheDocument();
  });

  it('splits NaN and null gaps into separate path segments and renders dots for isolated points', () => {
    const { container } = render(
      <InlineSparkline
        label="RX Traffic"
        unit="bps"
        points={[
          { timestampMs: 1_000, value: 1_000_000 },
          { timestampMs: 2_000, value: 2_000_000 },
          { timestampMs: 3_000, value: null },
          { timestampMs: 4_000, value: 3_000_000 },
          { timestampMs: 5_000, value: Number.NaN },
          { timestampMs: 6_000, value: 4_000_000 },
          { timestampMs: 7_000, value: 5_000_000 },
        ]}
      />,
    );

    const svg = container.querySelector('svg');
    expect(svg).toBeInTheDocument();
    expect(svg?.querySelectorAll('g')).toHaveLength(2);
    expect(svg?.querySelectorAll('path[fill="none"]')).toHaveLength(2);
    expect(svg?.querySelectorAll('path[fill-opacity="0.14"]')).toHaveLength(2);
    // One dot for the isolated 3 Mbps point plus one latest-point circle.
    expect(svg?.querySelectorAll('circle')).toHaveLength(2);

    expect(screen.getByText('Min 1.00 Mbps')).toBeInTheDocument();
    expect(screen.getByText('Avg 3.00 Mbps')).toBeInTheDocument();
    expect(screen.getByText('Latest 5.00 Mbps')).toBeInTheDocument();
  });

  it('pads constant series without NaN coordinates and respects minFloor/maxCeil', () => {
    const { container } = render(
      <InlineSparkline
        label="Voltage"
        unit="volts"
        minFloor={0}
        maxCeil={100}
        points={[
          { timestampMs: 1_000, value: 24 },
          { timestampMs: 2_000, value: 24 },
        ]}
      />,
    );

    const linePath = container.querySelector('path[fill="none"]');
    const areaPath = container.querySelector('path[fill-opacity="0.14"]');
    expect(linePath?.getAttribute('d')).toBeTruthy();
    expect(linePath?.getAttribute('d')).not.toMatch(/NaN|Infinity/);
    expect(areaPath?.getAttribute('d')).not.toMatch(/NaN|Infinity/);
    expect(screen.getByText('Min 24.00 V')).toBeInTheDocument();
    expect(screen.getByText('Avg 24.00 V')).toBeInTheDocument();
    expect(screen.getByText('Latest 24.00 V')).toBeInTheDocument();
  });

  it('handles constant series clamped at minFloor and maxCeil without division by zero', () => {
    const { container } = render(
      <InlineSparkline
        label="Temp"
        unit="celsius"
        minFloor={50}
        maxCeil={50}
        points={[
          { timestampMs: 1_000, value: 50 },
          { timestampMs: 2_000, value: 50 },
        ]}
      />,
    );

    const linePath = container.querySelector('path[fill="none"]');
    expect(linePath?.getAttribute('d')).not.toMatch(/NaN|Infinity/);
    expect(screen.getByText('Latest 50.0 °C')).toBeInTheDocument();
  });

  it('renders loading skeleton, error text, and custom empty label states', () => {
    const { container, rerender } = render(
      <InlineSparkline label="CPU" unit="percent" loading points={[]} />,
    );

    expect(container.querySelector('svg')).not.toBeInTheDocument();
    expect(container.querySelector('.animate-pulse')).toBeInTheDocument();
    expect(screen.getByText('—')).toBeInTheDocument();
    expect(screen.getByText('Min —')).toBeInTheDocument();
    expect(screen.getByText('Avg —')).toBeInTheDocument();
    expect(screen.getByText('Latest —')).toBeInTheDocument();

    rerender(
      <InlineSparkline label="CPU" unit="percent" error="metrics backend failed" points={[]} />,
    );
    expect(container.querySelector('svg')).not.toBeInTheDocument();
    expect(screen.getByText('metrics backend failed')).toBeInTheDocument();

    rerender(
      <InlineSparkline
        label="CPU"
        unit="percent"
        emptyLabel="Awaiting samples"
        points={[{ timestampMs: 1_000, value: null }]}
      />,
    );
    expect(container.querySelector('svg')).not.toBeInTheDocument();
    expect(screen.getByText('Awaiting samples')).toBeInTheDocument();
  });

  it('renders em-dash placeholders in footer during loading=true even when previous points exist', () => {
    render(
      <InlineSparkline
        label="CPU"
        unit="percent"
        loading
        points={[
          { timestampMs: 1_000, value: 12 },
          { timestampMs: 2_000, value: 48 },
        ]}
      />,
    );

    expect(screen.getByText('—')).toBeInTheDocument();
    expect(screen.getByText('Min —')).toBeInTheDocument();
    expect(screen.getByText('Avg —')).toBeInTheDocument();
    expect(screen.getByText('Latest —')).toBeInTheDocument();
    expect(screen.queryByText('Min 12.0%')).not.toBeInTheDocument();
    expect(screen.queryByText('Latest 48.0%')).not.toBeInTheDocument();
  });
});

describe('DeviceDetailsPanel monitoring previews', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(queryMonitoringMetrics).mockResolvedValue(mockMetricsResponse());
    vi.mocked(queryMonitoringLogs).mockResolvedValue(mockLogsResponse());
  });

  it('renders Overview/History/Recent Logs tabs and performs zero monitoring fetches on Overview', () => {
    render(
      <DeviceDetailsPanel
        device={mockDevice()}
        detailMetrics={mockDeviceMetrics()}
        onOpenMonitoring={vi.fn()}
      />,
    );

    expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('tab', { name: 'History' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: 'Recent Logs' })).toBeInTheDocument();
    expect(queryMonitoringMetrics).not.toHaveBeenCalled();
    expect(queryMonitoringLogs).not.toHaveBeenCalled();
  });

  it('lazily fetches 1h CPU/RAM/Temp/Voltage sparklines on History and wires drill-down actions', async () => {
    const onOpenMonitoring = vi.fn();
    render(
      <DeviceDetailsPanel
        device={mockDevice()}
        detailMetrics={mockDeviceMetrics()}
        onOpenMonitoring={onOpenMonitoring}
      />,
    );

    fireEvent.click(screen.getByRole('tab', { name: 'History' }));

    await waitFor(() => expect(queryMonitoringMetrics).toHaveBeenCalledTimes(4));
    const queries = vi.mocked(queryMonitoringMetrics).mock.calls.map(([req]) => req);
    expect(queries.map((q) => q.query)).toEqual([
      'theia_device_cpu_utilization_percent{device_id="dev-1"}',
      'theia_device_memory_utilization_percent{device_id="dev-1"}',
      'theia_device_temperature_celsius{device_id="dev-1"}',
      'theia_device_voltage_volts{device_id="dev-1"}',
    ]);
    for (const req of queries) {
      expect(req.query_type).toBe('range');
      expect(req.max_data_points).toBe(60);
      const spanMs = new Date(req.end!).getTime() - new Date(req.start!).getTime();
      expect(spanMs).toBe(ONE_HOUR_MS);
    }

    expect(await screen.findByText('CPU')).toBeInTheDocument();
    expect(screen.getByText('Memory')).toBeInTheDocument();
    expect(screen.getByText('Temperature')).toBeInTheDocument();
    expect(screen.getByText('Voltage')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Open Device Dashboard' }));
    expect(onOpenMonitoring).toHaveBeenCalledWith({
      tab: 'dashboards',
      dashboardUid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
      deviceId: 'dev-1',
      hostname: 'router-01',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
    });

    fireEvent.click(screen.getByRole('button', { name: 'Open in Metrics Explorer' }));
    expect(onOpenMonitoring).toHaveBeenCalledWith({
      tab: 'metrics',
      deviceId: 'dev-1',
      hostname: 'router-01',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
    });
  });

  it('lazily fetches 24h logs on Recent Logs and wires Open in Log Explorer', async () => {
    const onOpenMonitoring = vi.fn();
    render(
      <DeviceDetailsPanel
        device={mockDevice()}
        detailMetrics={mockDeviceMetrics()}
        onOpenMonitoring={onOpenMonitoring}
      />,
    );

    fireEvent.click(screen.getByRole('tab', { name: 'Recent Logs' }));

    await waitFor(() => expect(queryMonitoringLogs).toHaveBeenCalledTimes(1));
    const [req, opts] = vi.mocked(queryMonitoringLogs).mock.calls[0];
    expect(req.device_ids).toEqual(['dev-1']);
    expect(req.limit).toBe(15);
    expect(req.direction).toBe('desc');
    expect(req.include_summary).toBe(false);
    expect(req.include_regex).toBeUndefined();
    expect(new Date(req.end!).getTime() - new Date(req.start!).getTime()).toBe(
      TWENTY_FOUR_HOURS_MS,
    );
    expect(opts?.signal).toBeInstanceOf(AbortSignal);

    expect(await screen.findByText('link down on ether1 (wan)+[0]')).toBeInTheDocument();
    expect(screen.getByText('ERR')).toBeInTheDocument();
    expect(screen.getByText('interface')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Open in Log Explorer' }));
    expect(onOpenMonitoring).toHaveBeenCalledWith({
      tab: 'logs',
      deviceId: 'dev-1',
      hostname: 'router-01',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
    });
  });

  it('aborts in-flight History and Recent Logs requests on tab switch and unmount', async () => {
    const historySignals: AbortSignal[] = [];
    vi.mocked(queryMonitoringMetrics).mockImplementation((_req, opts) => {
      if (opts?.signal) historySignals.push(opts.signal);
      return deferred<MetricsQueryResponse>().promise;
    });

    const { unmount } = render(
      <DeviceDetailsPanel
        device={mockDevice()}
        detailMetrics={mockDeviceMetrics()}
        onOpenMonitoring={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('tab', { name: 'History' }));
    await waitFor(() => expect(historySignals).toHaveLength(4));
    expect(historySignals.every((s) => !s.aborted)).toBe(true);

    fireEvent.click(screen.getByRole('tab', { name: 'Overview' }));
    expect(historySignals.every((s) => s.aborted)).toBe(true);

    const logsSignals: AbortSignal[] = [];
    vi.mocked(queryMonitoringLogs).mockImplementation((_req, opts) => {
      if (opts?.signal) logsSignals.push(opts.signal);
      return deferred<LogQueryResponse>().promise;
    });

    fireEvent.click(screen.getByRole('tab', { name: 'Recent Logs' }));
    await waitFor(() => expect(logsSignals).toHaveLength(1));
    expect(logsSignals[0].aborted).toBe(false);

    unmount();
    expect(logsSignals[0].aborted).toBe(true);
  });

  it('renders consolidated 503 info notices for unconfigured metrics and logs datasources', async () => {
    vi.mocked(queryMonitoringMetrics).mockRejectedValue(
      new DatasourceNotConfiguredError('/api/v1/monitoring/query/range'),
    );
    vi.mocked(queryMonitoringLogs).mockRejectedValue(
      new VictoriaLogsNotConfiguredError('/api/v1/monitoring/logs/query'),
    );

    render(
      <DeviceDetailsPanel
        device={mockDevice()}
        detailMetrics={mockDeviceMetrics()}
        onOpenMonitoring={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('tab', { name: 'History' }));
    expect(await screen.findByText('Metrics datasource is not configured.')).toBeInTheDocument();
    expect(screen.queryByText('CPU')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('tab', { name: 'Recent Logs' }));
    expect(await screen.findByText('Log storage is not configured.')).toBeInTheDocument();
  });

  it('does not re-trigger preview fetches on live WS device object updates with the same id', async () => {
    const { rerender } = render(
      <DeviceDetailsPanel
        device={mockDevice()}
        detailMetrics={mockDeviceMetrics()}
        onOpenMonitoring={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('tab', { name: 'History' }));
    await waitFor(() => expect(queryMonitoringMetrics).toHaveBeenCalledTimes(4));
    expect(await screen.findByText('CPU')).toBeInTheDocument();

    rerender(
      <DeviceDetailsPanel
        device={mockDevice({ sys_descr: 'RouterOS 7.16' })}
        detailMetrics={mockDeviceMetrics({ cpu_percent: 88 })}
        onOpenMonitoring={vi.fn()}
      />,
    );
    expect(queryMonitoringMetrics).toHaveBeenCalledTimes(4);

    fireEvent.click(screen.getByRole('tab', { name: 'Recent Logs' }));
    await waitFor(() => expect(queryMonitoringLogs).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('link down on ether1 (wan)+[0]')).toBeInTheDocument();

    rerender(
      <DeviceDetailsPanel
        device={mockDevice({ sys_descr: 'RouterOS 7.17' })}
        detailMetrics={mockDeviceMetrics({ cpu_percent: 91 })}
        onOpenMonitoring={vi.fn()}
      />,
    );
    expect(queryMonitoringLogs).toHaveBeenCalledTimes(1);
  });

  it('hides monitoring tabs for virtual devices', () => {
    render(
      <DeviceDetailsPanel
        device={mockDevice({ device_type: 'virtual' })}
        detailMetrics={mockDeviceMetrics()}
        onOpenMonitoring={vi.fn()}
      />,
    );

    expect(
      screen.queryByRole('tablist', { name: 'Device details sections' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'History' })).not.toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'Recent Logs' })).not.toBeInTheDocument();
    expect(queryMonitoringMetrics).not.toHaveBeenCalled();
    expect(queryMonitoringLogs).not.toHaveBeenCalled();
  });

  it('resets synchronously to Overview on device.id change with zero monitoring fetches for the new device', async () => {
    const { rerender } = render(
      <DeviceDetailsPanel
        device={mockDevice({ id: 'dev-1', hostname: 'router-01' })}
        detailMetrics={mockDeviceMetrics()}
        onOpenMonitoring={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('tab', { name: 'History' }));
    await waitFor(() => expect(queryMonitoringMetrics).toHaveBeenCalledTimes(4));

    rerender(
      <DeviceDetailsPanel
        device={mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2' })}
        detailMetrics={mockDeviceMetrics({ device_id: 'dev-2' })}
        onOpenMonitoring={vi.fn()}
      />,
    );
    expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true');
    expect(queryMonitoringMetrics).toHaveBeenCalledTimes(4);

    fireEvent.click(screen.getByRole('tab', { name: 'Recent Logs' }));
    await waitFor(() => expect(queryMonitoringLogs).toHaveBeenCalledTimes(1));

    rerender(
      <DeviceDetailsPanel
        device={mockDevice({ id: 'dev-3', hostname: 'router-03', ip: '10.0.0.3' })}
        detailMetrics={mockDeviceMetrics({ device_id: 'dev-3' })}
        onOpenMonitoring={vi.fn()}
      />,
    );
    expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true');
    expect(queryMonitoringLogs).toHaveBeenCalledTimes(1);
  });

  it('renders same-second logs with identical stream_id using unique React keys', async () => {
    const consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    try {
      vi.mocked(queryMonitoringLogs).mockResolvedValueOnce(
        mockLogsResponse({
          entries: [
            {
              timestamp: '2026-12-31T04:00:00Z',
              message: 'first same-second burst message',
              source_type: 'syslog',
              severity: 'warning',
              facility: 'daemon',
              topic: 'interface',
              topics: ['interface', 'warning'],
              device_id: 'dev-1',
              hostname: 'router-01',
              vendor: 'mikrotik',
              stream_id: 'stream-1',
            },
            {
              timestamp: '2026-12-31T04:00:00Z',
              message: 'second same-second burst message',
              source_type: 'syslog',
              severity: 'error',
              facility: 'daemon',
              topic: 'interface',
              topics: ['interface', 'error'],
              device_id: 'dev-1',
              hostname: 'router-01',
              vendor: 'mikrotik',
              stream_id: 'stream-1',
            },
          ],
          count: 2,
        }),
      );

      render(
        <DeviceDetailsPanel
          device={mockDevice()}
          detailMetrics={mockDeviceMetrics()}
          onOpenMonitoring={vi.fn()}
        />,
      );

      fireEvent.click(screen.getByRole('tab', { name: 'Recent Logs' }));
      expect(await screen.findByText('first same-second burst message')).toBeInTheDocument();
      expect(screen.getByText('second same-second burst message')).toBeInTheDocument();
      const duplicateKeyWarnings = consoleErrorSpy.mock.calls.filter((args) =>
        args.some((arg) => typeof arg === 'string' && arg.includes('same key')),
      );
      expect(duplicateKeyWarnings).toHaveLength(0);
    } finally {
      consoleErrorSpy.mockRestore();
    }
  });
});

describe('LinkDetailsPanel monitoring previews', () => {
  const devices = [
    mockDevice(),
    mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2', sys_name: 'router-02' }),
  ];

  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(fetchDeviceInterfaces).mockResolvedValue([
      mockInterface('ether1'),
      mockInterface('ether2'),
      mockInterface('ether3'),
    ]);
    vi.mocked(updateLink).mockResolvedValue(mockLink());
    vi.mocked(deleteLink).mockResolvedValue(undefined);
    vi.mocked(queryMonitoringMetrics).mockResolvedValue(mockMetricsResponse());
    vi.mocked(queryMonitoringLogs).mockResolvedValue(mockLogsResponse());
  });

  it('exposes RX/TX sparklines and escaped interface regex logs in readOnly mode', async () => {
    const specialIfName = 'ether1 (wan)+[0].vlan';
    const onOpenMonitoring = vi.fn();
    render(
      <LinkDetailsPanel
        link={mockLink({ source_if_name: specialIfName })}
        devices={devices}
        readOnly
        onOpenMonitoring={onOpenMonitoring}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.queryByRole('button', { name: 'Edit Ports' })).not.toBeInTheDocument();
    expect(queryMonitoringMetrics).not.toHaveBeenCalled();
    expect(queryMonitoringLogs).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('tab', { name: 'History' }));
    await waitFor(() => expect(queryMonitoringMetrics).toHaveBeenCalledTimes(2));

    const metricQueries = vi.mocked(queryMonitoringMetrics).mock.calls.map(([req]) => req);
    expect(metricQueries.map((q) => q.query)).toEqual([
      `rate(theia_interface_rx_bytes_total{device_id="dev-1",if_name="${specialIfName}"}[5m]) * 8`,
      `rate(theia_interface_tx_bytes_total{device_id="dev-1",if_name="${specialIfName}"}[5m]) * 8`,
    ]);
    expect(metricQueries.every((q) => q.max_data_points === 60 && q.query_type === 'range')).toBe(
      true,
    );
    expect(await screen.findByText('RX Traffic')).toBeInTheDocument();
    expect(screen.getByText('TX Traffic')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('tab', { name: 'Recent Logs' }));
    await waitFor(() => expect(queryMonitoringLogs).toHaveBeenCalledTimes(1));
    expect(vi.mocked(queryMonitoringLogs).mock.calls[0][0]).toMatchObject({
      device_ids: ['dev-1'],
      include_regex: escapeRegexLiteral(specialIfName),
      limit: 15,
      direction: 'desc',
      include_summary: false,
    });
    expect(await screen.findByText('link down on ether1 (wan)+[0]')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Open in Log Explorer' }));
    expect(onOpenMonitoring).toHaveBeenCalledWith({
      tab: 'logs',
      deviceId: 'dev-1',
      hostname: 'router-01',
      ip: '10.0.0.1',
      vendor: 'mikrotik',
      interfaceName: specialIfName,
    });
  });

  it('shows pending-discovery info notice on History when interface name is unresolved', () => {
    render(
      <LinkDetailsPanel
        link={mockLink({ source_if_name: '', discovery_protocol: 'lldp' })}
        devices={devices}
        readOnly
        onOpenMonitoring={vi.fn()}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('tab', { name: 'History' }));
    expect(
      screen.getByText(
        'Port name is not resolved yet. Historical link traffic will appear once discovery completes.',
      ),
    ).toBeInTheDocument();
    expect(queryMonitoringMetrics).not.toHaveBeenCalled();
  });

  it('preserves edit state across tab switches and live WS link updates with the same id', async () => {
    const initialLink = mockLink({ source_if_name: 'ether1', target_if_name: 'ether2' });
    const { rerender } = render(
      <LinkDetailsPanel
        link={initialLink}
        devices={devices}
        onOpenMonitoring={vi.fn()}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Edit Ports' }));
    const sourceSelect = (await screen.findByLabelText('Source Port')) as HTMLSelectElement;
    await waitFor(() =>
      expect(within(sourceSelect).getByRole('option', { name: /ether3/ })).toBeInTheDocument(),
    );
    fireEvent.change(sourceSelect, { target: { value: 'ether3' } });
    expect(sourceSelect).toHaveValue('ether3');

    fireEvent.click(screen.getByRole('tab', { name: 'History' }));
    await waitFor(() => expect(queryMonitoringMetrics).toHaveBeenCalledTimes(2));

    rerender(
      <LinkDetailsPanel
        link={mockLink({
          source_if_name: 'ether1',
          target_if_name: 'ether2',
          source_if_oper_status: 'down',
        })}
        devices={devices}
        onOpenMonitoring={vi.fn()}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('tab', { name: 'Recent Logs' }));
    await waitFor(() => expect(queryMonitoringLogs).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('tab', { name: 'Overview' }));
    expect(screen.getByText('Edit Port Assignments')).toBeInTheDocument();
    expect(screen.getByLabelText('Source Port')).toHaveValue('ether3');
  });

  it('resets synchronously to Overview on link.id change with zero monitoring fetches for the new link', async () => {
    const { rerender } = render(
      <LinkDetailsPanel
        link={mockLink({ id: 'link-1', source_device_id: 'dev-1', source_if_name: 'ether1' })}
        devices={devices}
        readOnly
        onOpenMonitoring={vi.fn()}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('tab', { name: 'History' }));
    await waitFor(() => expect(queryMonitoringMetrics).toHaveBeenCalledTimes(2));

    rerender(
      <LinkDetailsPanel
        link={mockLink({
          id: 'link-2',
          source_device_id: 'dev-2',
          target_device_id: 'dev-1',
          source_if_name: 'ether2',
        })}
        devices={devices}
        readOnly
        onOpenMonitoring={vi.fn()}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );
    expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true');
    expect(queryMonitoringMetrics).toHaveBeenCalledTimes(2);

    fireEvent.click(screen.getByRole('tab', { name: 'Recent Logs' }));
    await waitFor(() => expect(queryMonitoringLogs).toHaveBeenCalledTimes(1));

    rerender(
      <LinkDetailsPanel
        link={mockLink({
          id: 'link-3',
          source_device_id: 'dev-1',
          target_device_id: 'dev-2',
          source_if_name: 'ether3',
        })}
        devices={devices}
        readOnly
        onOpenMonitoring={vi.fn()}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );
    expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true');
    expect(queryMonitoringLogs).toHaveBeenCalledTimes(1);
  });
});
