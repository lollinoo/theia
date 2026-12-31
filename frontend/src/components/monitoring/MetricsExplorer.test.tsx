/**
 * Component tests for MetricsExplorer and pure-SVG MetricsPreviewChart:
 * datasource selection, 503 unconfigured notice, Visual Builder <-> Raw PromQL sync,
 * autocomplete fetches, Ctrl+Enter, Range/Instant chart rendering + legend toggle + tooltip,
 * sortable Result Table, drill-down hydration, and Open Matching Logs callback.
 */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { StrictMode } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  DatasourceNotConfiguredError,
  type MetricsQueryResponse,
  type MonitoringDatasource,
} from '../../api/monitoringDatasources';
import type { Area, CanvasMap, Device } from '../../types/api';

const mockQueryMonitoringMetrics = vi.fn();
const mockFetchMonitoringMetricLabels = vi.fn();
const mockFetchMonitoringMetricLabelValues = vi.fn();
const mockFetchCanvasMapBootstrap = vi.fn();

vi.mock('../../api/client', async () => {
  const actual = await vi.importActual<typeof import('../../api/client')>('../../api/client');
  return {
    ...actual,
    fetchCanvasMapBootstrap: (...args: unknown[]) => mockFetchCanvasMapBootstrap(...args),
  };
});

vi.mock('../../api/monitoringDatasources', async () => {
  const actual = await vi.importActual<typeof import('../../api/monitoringDatasources')>(
    '../../api/monitoringDatasources',
  );
  return {
    ...actual,
    queryMonitoringMetrics: (...args: unknown[]) => mockQueryMonitoringMetrics(...args),
    fetchMonitoringMetricLabels: (...args: unknown[]) => mockFetchMonitoringMetricLabels(...args),
    fetchMonitoringMetricLabelValues: (...args: unknown[]) =>
      mockFetchMonitoringMetricLabelValues(...args),
  };
});

import { MetricsExplorer } from './MetricsExplorer';

const DEV_1_ID = '11111111-1111-4111-8111-111111111111';
const DEV_2_ID = '22222222-2222-4222-8222-222222222222';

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
    area_ids: ['area-1'],
    backup_supported: true,
    metrics_source: 'snmp',
    prometheus_label_name: 'instance',
    prometheus_label_value: '10.0.0.1',
  },
  {
    id: DEV_2_ID,
    hostname: 'edge-sw-2',
    ip: '10.0.0.2',
    addresses: [],
    probe_ports: null,
    device_type: 'switch',
    poll_class: 'edge',
    poll_interval_override: null,
    polling_enabled: true,
    status: 'up',
    sys_name: 'edge-sw-2',
    sys_descr: 'RouterOS',
    hardware_model: 'CRS326',
    vendor: 'mikrotik',
    managed: true,
    interfaces: [],
    area_ids: ['area-2'],
    backup_supported: true,
    metrics_source: 'snmp',
    prometheus_label_name: 'instance',
    prometheus_label_value: '10.0.0.2',
  },
];

const sampleAreas: Area[] = [
  {
    id: 'area-1',
    name: 'Backbone',
    description: '',
    color: '#00E676',
    device_count: 1,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
];

const sampleMaps: CanvasMap[] = [
  {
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
  },
];

const sampleDatasources: MonitoringDatasource[] = [
  {
    id: 'vm-bundled',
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
    id: 'prom-ext',
    uid: 'prom-ext',
    name: 'External Prometheus',
    kind: 'metrics',
    type: 'prometheus',
    url: 'https://prom.internal:9090',
    is_system: false,
    is_default: false,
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

const sampleRangeResponse: MetricsQueryResponse = {
  datasource_id: 'vm-bundled',
  result_type: 'matrix',
  duration_ms: 12,
  step_seconds: 60,
  truncated: true,
  warnings: ['sample warning'],
  series: [
    {
      metric: { __name__: 'theia_device_cpu_utilization_percent', hostname: 'core-rtr-1' },
      values: [
        { timestampMs: 1735603200000, value: 22.5 },
        { timestampMs: 1735603260000, value: null },
        { timestampMs: 1735603320000, value: 65.0 },
      ],
    },
    {
      metric: { __name__: 'theia_device_cpu_utilization_percent', hostname: 'edge-sw-2' },
      values: [
        { timestampMs: 1735603200000, value: 15.0 },
        { timestampMs: 1735603260000, value: 18.0 },
        { timestampMs: 1735603320000, value: 12.0 },
      ],
    },
  ],
};

function renderExplorer(overrides: Partial<React.ComponentProps<typeof MetricsExplorer>> = {}) {
  return render(
    <MetricsExplorer
      devices={sampleDevices}
      areas={sampleAreas}
      savedMaps={sampleMaps}
      datasources={sampleDatasources}
      datasourcesLoading={false}
      canReadLogs={true}
      onOpenLogs={vi.fn()}
      {...overrides}
    />,
  );
}

describe('MetricsExplorer', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockFetchMonitoringMetricLabelValues.mockImplementation(
      async ({ label }: { label: string }) => ({
        datasource_id: 'vm-bundled',
        label,
        values:
          label === '__name__'
            ? [
                'theia_device_cpu_utilization_percent',
                'theia_device_memory_utilization_percent',
                'theia_interface_rx_bytes_total',
              ]
            : ['core-rtr-1', 'edge-sw-2'],
        duration_ms: 2,
      }),
    );
    mockFetchMonitoringMetricLabels.mockResolvedValue({
      datasource_id: 'vm-bundled',
      labels: ['__name__', 'device_id', 'hostname', 'if_name'],
      duration_ms: 2,
    });
    mockQueryMonitoringMetrics.mockResolvedValue(sampleRangeResponse);
  });

  it('fetches metric/label autocomplete metadata, supports datasource selection, and shows 503 unconfigured notice', async () => {
    renderExplorer();

    await waitFor(() => {
      expect(mockFetchMonitoringMetricLabelValues).toHaveBeenCalledWith(
        { datasource_id: 'vm-bundled', label: '__name__' },
        expect.any(Object),
      );
      expect(mockFetchMonitoringMetricLabels).toHaveBeenCalledWith(
        { datasource_id: 'vm-bundled', match: ['theia_device_cpu_utilization_percent'] },
        expect.any(Object),
      );
    });

    fireEvent.change(screen.getByLabelText('Metrics datasource'), {
      target: { value: 'prom-ext' },
    });

    await waitFor(() => {
      expect(mockFetchMonitoringMetricLabelValues).toHaveBeenCalledWith(
        { datasource_id: 'prom-ext', label: '__name__' },
        expect.any(Object),
      );
    });

    mockQueryMonitoringMetrics.mockRejectedValueOnce(
      new DatasourceNotConfiguredError(
        '/api/v1/monitoring/query/range',
        'VictoriaMetrics is not configured',
        'datasource_not_configured',
      ),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Run Query' }));

    await waitFor(() => {
      expect(screen.getByText('Metrics datasource is not configured')).toBeInTheDocument();
    });
  });

  it('syncs Visual Builder and Raw PromQL both ways and preserves unparseable raw expressions with info notice', async () => {
    renderExplorer();

    fireEvent.click(screen.getByRole('button', { name: 'Add filter' }));
    fireEvent.focus(screen.getByLabelText('Filter value 1'));

    await waitFor(() => {
      expect(mockFetchMonitoringMetricLabelValues).toHaveBeenCalledWith(
        {
          datasource_id: 'vm-bundled',
          label: 'device_id',
          match: ['theia_device_cpu_utilization_percent'],
        },
        expect.any(Object),
      );
    });

    fireEvent.change(screen.getByLabelText('Filter value 1'), { target: { value: DEV_1_ID } });
    fireEvent.change(screen.getByLabelText('Range Function'), { target: { value: 'rate' } });
    fireEvent.change(screen.getByLabelText('Aggregate'), { target: { value: 'avg' } });
    fireEvent.change(screen.getByLabelText('Group By'), { target: { value: 'hostname' } });

    const compiled = `avg by (hostname)(rate(theia_device_cpu_utilization_percent{device_id="${DEV_1_ID}"}[5m]))`;
    fireEvent.click(screen.getByRole('button', { name: 'Raw PromQL' }));
    const rawEditor = screen.getByLabelText('PromQL query') as HTMLTextAreaElement;
    expect(rawEditor.value).toBe(compiled);

    // Edit raw query to a parseable expression and switch back to Visual Builder.
    fireEvent.change(rawEditor, {
      target: {
        value: 'sum by (hostname)(theia_device_memory_utilization_percent{device_id="d2"})',
      },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Visual Builder' }));
    expect((screen.getByLabelText('Metric') as HTMLInputElement).value).toBe(
      'theia_device_memory_utilization_percent',
    );
    expect((screen.getByLabelText('Aggregate') as HTMLSelectElement).value).toBe('sum');
    expect((screen.getByLabelText('Filter value 1') as HTMLInputElement).value).toBe('d2');

    // Switch to Raw PromQL, enter an unparseable binary expression, verify warning + preservation.
    const complexExpr =
      'theia_device_cpu_utilization_percent / theia_device_memory_utilization_percent';
    fireEvent.click(screen.getByRole('button', { name: 'Raw PromQL' }));
    fireEvent.change(screen.getByLabelText('PromQL query'), { target: { value: complexExpr } });

    fireEvent.click(screen.getByRole('button', { name: 'Visual Builder' }));
    expect(
      screen.getByText(/Complex PromQL expression cannot be losslessly edited in Visual Builder/),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Raw PromQL' }));
    expect((screen.getByLabelText('PromQL query') as HTMLTextAreaElement).value).toBe(complexExpr);
  });

  it('executes Raw PromQL via Ctrl+Enter, inserts label chips, and formats queries', async () => {
    renderExplorer();

    await waitFor(() => {
      expect(mockFetchMonitoringMetricLabels).toHaveBeenCalled();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Raw PromQL' }));
    const textarea = screen.getByLabelText('PromQL query') as HTMLTextAreaElement;
    fireEvent.change(textarea, { target: { value: 'theia_device_cpu_utilization_percent   ' } });
    fireEvent.click(screen.getByRole('button', { name: 'Format' }));
    expect(textarea.value).toBe('theia_device_cpu_utilization_percent');

    fireEvent.keyDown(textarea, { key: 'Enter', ctrlKey: true });

    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledWith(
        expect.objectContaining({
          datasource_id: 'vm-bundled',
          query: 'theia_device_cpu_utilization_percent',
          query_type: 'range',
        }),
        expect.any(Object),
      );
    });
  });

  it('renders Range SVG polylines, legend toggles, hover tooltip, warnings metadata, and Instant bar summary', async () => {
    renderExplorer();

    fireEvent.click(screen.getByRole('button', { name: 'Run Query' }));

    await waitFor(() => {
      expect(screen.getByRole('img', { name: 'Metrics time-series chart' })).toBeInTheDocument();
    });

    expect(screen.getByText('Duration: 12 ms')).toBeInTheDocument();
    expect(screen.getByText('Step: 60s')).toBeInTheDocument();
    expect(screen.getByText('Truncated')).toBeInTheDocument();
    expect(screen.getByText('sample warning')).toBeInTheDocument();

    const chartSvg = screen.getByRole('img', { name: 'Metrics time-series chart' });
    // Series 1 has a null gap -> 2 isolated circles; Series 2 is continuous -> 1 path.
    expect(chartSvg.querySelectorAll('path')).toHaveLength(1);
    expect(chartSvg.querySelectorAll('circle')).toHaveLength(2);

    // Toggle both legend pills to hide/show series.
    const legendGroup = screen.getByRole('group', { name: 'Chart series legend' });
    const legendButtons = within(legendGroup).getAllByRole('button');
    expect(legendButtons).toHaveLength(2);

    fireEvent.click(legendButtons[1]);
    expect(legendButtons[1]).toHaveAttribute('aria-pressed', 'false');
    expect(chartSvg.querySelectorAll('path')).toHaveLength(0);

    fireEvent.click(legendButtons[0]);
    expect(
      screen.getByText('All series are hidden. Click a legend item below to show it again.'),
    ).toBeInTheDocument();

    // Restore Series 2 and test hover tooltip.
    fireEvent.click(legendButtons[1]);
    const restoredSvg = screen.getByRole('img', { name: 'Metrics time-series chart' });
    vi.spyOn(restoredSvg, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      top: 0,
      right: 720,
      bottom: 260,
      width: 720,
      height: 260,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    fireEvent.pointerMove(restoredSvg, { clientX: 200, clientY: 120 });
    expect(screen.getByRole('tooltip')).toBeInTheDocument();
    fireEvent.pointerLeave(restoredSvg);
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();

    // Switch to Instant mode and assert horizontal bar summary without SVG.
    mockQueryMonitoringMetrics.mockResolvedValueOnce({
      datasource_id: 'vm-bundled',
      result_type: 'vector',
      duration_ms: 5,
      series: [
        {
          metric: { __name__: 'theia_device_cpu_utilization_percent', hostname: 'core-rtr-1' },
          values: [{ timestampMs: 1735603320000, value: 65 }],
        },
      ],
    });
    fireEvent.click(screen.getByRole('button', { name: 'instant' }));
    fireEvent.click(screen.getByRole('button', { name: 'Run Query' }));

    await waitFor(() => {
      expect(screen.getByText('Instant Value Summary')).toBeInTheDocument();
    });
    expect(mockQueryMonitoringMetrics).toHaveBeenLastCalledWith(
      expect.objectContaining({ query_type: 'instant' }),
      expect.any(Object),
    );
    expect(
      screen.queryByRole('img', { name: 'Metrics time-series chart' }),
    ).not.toBeInTheDocument();
  });

  it('sorts Result Table rows across Latest and Series columns', async () => {
    renderExplorer();
    fireEvent.click(screen.getByRole('button', { name: 'Run Query' }));

    await waitFor(() => {
      expect(screen.getByText('Series Summary')).toBeInTheDocument();
    });

    const getBodyRowTexts = () =>
      screen
        .getAllByRole('row')
        .slice(1)
        .map((row) => row.textContent ?? '');

    // Default sort: latest desc -> core-rtr-1 (65.0%) before edge-sw-2 (12.0%)
    expect(getBodyRowTexts()[0]).toContain('core-rtr-1');
    expect(getBodyRowTexts()[1]).toContain('edge-sw-2');

    // Toggle Latest to ascending.
    fireEvent.click(screen.getByRole('button', { name: 'Latest' }));
    expect(screen.getByRole('columnheader', { name: /Latest/ })).toHaveAttribute(
      'aria-sort',
      'ascending',
    );
    expect(getBodyRowTexts()[0]).toContain('edge-sw-2');

    // Sort by Series ascending, then descending.
    fireEvent.click(screen.getByRole('button', { name: 'Series' }));
    expect(getBodyRowTexts()[0]).toContain('core-rtr-1');
    fireEvent.click(screen.getByRole('button', { name: 'Series' }));
    expect(getBodyRowTexts()[0]).toContain('edge-sw-2');
  });

  it('hydrates device/interface and area drill-down targets, switches templates, and calls onOpenLogs', async () => {
    const onOpenLogs = vi.fn();
    const { rerender } = renderExplorer({
      initialTarget: {
        tab: 'metrics',
        deviceId: DEV_1_ID,
        hostname: 'core-rtr-1',
        ip: '10.0.0.1',
        interfaceName: 'ether1 (wan)',
        vendor: 'mikrotik',
        start: '2026-12-31T00:00:00.000Z',
        end: '2026-12-31T01:00:00.000Z',
        requestId: 1,
      },
      onOpenLogs,
    });

    expect(screen.getByText('Scope: core-rtr-1 • ether1 (wan)')).toBeInTheDocument();

    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledWith(
        expect.objectContaining({
          query: `rate(theia_interface_rx_bytes_total{device_id="${DEV_1_ID}",if_name="ether1 (wan)"}[5m]) * 8`,
          start: '2026-12-31T00:00:00.000Z',
          end: '2026-12-31T01:00:00.000Z',
        }),
        expect.any(Object),
      );
    });

    // Switch to device-scoped template -> drops if_name label.
    fireEvent.click(screen.getByRole('button', { name: 'Device CPU' }));
    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenLastCalledWith(
        expect.objectContaining({
          query: `theia_device_cpu_utilization_percent{device_id="${DEV_1_ID}"}`,
        }),
        expect.any(Object),
      );
    });

    fireEvent.click(screen.getByRole('button', { name: 'Open Matching Logs' }));
    expect(onOpenLogs).toHaveBeenCalledWith({
      tab: 'logs',
      deviceId: DEV_1_ID,
      deviceIds: undefined,
      hostname: 'core-rtr-1',
      ip: '10.0.0.1',
      interfaceName: 'ether1 (wan)',
      areaId: undefined,
      mapId: undefined,
      vendor: 'mikrotik',
      start: '2026-12-31T00:00:00.000Z',
      end: '2026-12-31T01:00:00.000Z',
    });

    // Re-hydrate with an area target (resolves areaId -> deviceIds).
    rerender(
      <MetricsExplorer
        devices={sampleDevices}
        areas={sampleAreas}
        savedMaps={sampleMaps}
        datasources={sampleDatasources}
        datasourcesLoading={false}
        initialTarget={{
          tab: 'metrics',
          areaId: 'area-1',
          requestId: 2,
        }}
        canReadLogs={false}
        onOpenLogs={onOpenLogs}
      />,
    );

    expect(screen.getByText('Scope: Area: Backbone')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Open Matching Logs' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Clear drill-down scope' }));
    expect(screen.queryByText('Scope: Area: Backbone')).not.toBeInTheDocument();
  });

  it('allows typing commas in Visual Builder Group By and clears scaleMultiplier on metric or rate edits', async () => {
    renderExplorer();

    // Select Interface Rx Traffic template (attaches scaleMultiplier: 8).
    fireEvent.click(screen.getByRole('button', { name: 'Interface Rx Traffic' }));
    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledWith(
        expect.objectContaining({
          query: 'rate(theia_interface_rx_bytes_total[5m]) * 8',
        }),
        expect.any(Object),
      );
    });

    // Enable aggregation and type a trailing comma in Group By without losing it.
    fireEvent.change(screen.getByLabelText('Aggregate'), { target: { value: 'sum' } });
    const groupByInput = screen.getByLabelText('Group By') as HTMLInputElement;
    fireEvent.change(groupByInput, { target: { value: 'hostname,' } });
    expect(groupByInput.value).toBe('hostname,');
    fireEvent.change(groupByInput, { target: { value: 'hostname, if_name' } });
    expect(groupByInput.value).toBe('hostname, if_name');

    // Editing metric drops the hidden '* 8' scaleMultiplier.
    fireEvent.change(screen.getByLabelText('Metric'), {
      target: { value: 'theia_device_cpu_utilization_percent' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Raw PromQL' }));
    expect((screen.getByLabelText('PromQL query') as HTMLTextAreaElement).value).toBe(
      'sum by (hostname, if_name)(rate(theia_device_cpu_utilization_percent[5m]))',
    );
  });

  it('resolves saved-map non-virtual devices via fetchCanvasMapBootstrap and shows info notice on empty map or area', async () => {
    mockFetchCanvasMapBootstrap.mockResolvedValueOnce({
      topology: {
        devices: [sampleDevices[0], { ...sampleDevices[1], id: 'virt-1', device_type: 'virtual' }],
        links: [],
        areas: [],
      },
    });

    const { rerender } = renderExplorer({
      initialTarget: {
        tab: 'metrics',
        mapId: 'map-1',
        requestId: 101,
      },
    });

    expect(screen.getByText('Scope: Map: Core Map')).toBeInTheDocument();
    await waitFor(() => {
      expect(mockFetchCanvasMapBootstrap).toHaveBeenCalledWith('map-1', expect.any(Object));
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledWith(
        expect.objectContaining({
          query: `theia_device_cpu_utilization_percent{device_id="${DEV_1_ID}"}`,
        }),
        expect.any(Object),
      );
    });

    // Empty area (no matching non-virtual devices) shows info notice and skips fleet query.
    mockQueryMonitoringMetrics.mockClear();
    rerender(
      <MetricsExplorer
        devices={sampleDevices}
        areas={[
          ...sampleAreas,
          {
            id: 'area-empty',
            name: 'Empty POP',
            description: '',
            color: '#00E676',
            device_count: 0,
            created_at: '2026-01-01T00:00:00Z',
            updated_at: '2026-01-01T00:00:00Z',
          },
        ]}
        savedMaps={sampleMaps}
        datasources={sampleDatasources}
        datasourcesLoading={false}
        initialTarget={{
          tab: 'metrics',
          areaId: 'area-empty',
          requestId: 102,
        }}
        canReadLogs={true}
        onOpenLogs={vi.fn()}
      />,
    );

    expect(screen.getByText('No monitorable devices in scope')).toBeInTheDocument();
    expect(mockQueryMonitoringMetrics).not.toHaveBeenCalled();

    // Empty saved map (only virtual nodes) shows info notice and skips fleet query.
    mockFetchCanvasMapBootstrap.mockResolvedValueOnce({
      topology: {
        devices: [{ ...sampleDevices[1], id: 'virt-only', device_type: 'virtual' }],
        links: [],
        areas: [],
      },
    });
    rerender(
      <MetricsExplorer
        devices={sampleDevices}
        areas={sampleAreas}
        savedMaps={sampleMaps}
        datasources={sampleDatasources}
        datasourcesLoading={false}
        initialTarget={{
          tab: 'metrics',
          mapId: 'map-1',
          requestId: 103,
        }}
        canReadLogs={true}
        onOpenLogs={vi.fn()}
      />,
    );

    await waitFor(() => {
      expect(screen.getByText('No monitorable devices in scope')).toBeInTheDocument();
    });
    expect(mockQueryMonitoringMetrics).not.toHaveBeenCalled();
  });

  it('normalizes wide-screen pointer X coordinates on MetricsPreviewChart when SVG is stretched past 720px', async () => {
    renderExplorer();
    fireEvent.click(screen.getByRole('button', { name: 'Run Query' }));

    await waitFor(() => {
      expect(screen.getByRole('img', { name: 'Metrics time-series chart' })).toBeInTheDocument();
    });

    const chartSvg = screen.getByRole('img', { name: 'Metrics time-series chart' });
    vi.spyOn(chartSvg, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      top: 0,
      right: 1440,
      bottom: 260,
      width: 1440,
      height: 260,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });

    // Hover on the right half (clientX = 1080 > 720) — normalized relX still resolves inside plot!
    fireEvent.pointerMove(chartSvg, { clientX: 1080, clientY: 120 });
    expect(screen.getByRole('tooltip')).toBeInTheDocument();
  });

  it('completes initialTarget drill-down hydration and renders series cleanly under React.StrictMode', async () => {
    render(
      <StrictMode>
        <MetricsExplorer
          devices={sampleDevices}
          areas={sampleAreas}
          savedMaps={sampleMaps}
          datasources={sampleDatasources}
          datasourcesLoading={false}
          initialTarget={{
            tab: 'metrics',
            deviceId: DEV_1_ID,
            hostname: 'core-rtr-1',
            ip: '10.0.0.1',
            vendor: 'mikrotik',
            requestId: 501,
          }}
          canReadLogs={true}
          onOpenLogs={vi.fn()}
        />
      </StrictMode>,
    );

    await waitFor(() => {
      expect(screen.getByRole('img', { name: 'Metrics time-series chart' })).toBeInTheDocument();
    });
    expect(screen.getByText('Series Summary')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Run Query' })).not.toBeDisabled();
  });

  it('aborts pending saved-map bootstrap on Clear Scope / Run Query and ignores template clicks while bootstrap is pending', async () => {
    let resolveBootstrap!: (val: unknown) => void;
    let bootstrapSignal: AbortSignal | undefined;
    mockFetchCanvasMapBootstrap.mockImplementationOnce(
      (_mapId: string, opts?: { signal?: AbortSignal }) => {
        bootstrapSignal = opts?.signal;
        return new Promise((resolve) => {
          resolveBootstrap = resolve;
        });
      },
    );

    renderExplorer({
      initialTarget: {
        tab: 'metrics',
        mapId: 'map-1',
        requestId: 601,
      },
    });

    expect(screen.getByText('Scope: Map: Core Map')).toBeInTheDocument();
    expect(mockFetchCanvasMapBootstrap).toHaveBeenCalledTimes(1);

    // Clicking a template while map bootstrap is pending must NOT fire an unfiltered fleet query.
    fireEvent.click(screen.getByRole('button', { name: 'Device Memory' }));
    expect(mockQueryMonitoringMetrics).not.toHaveBeenCalled();

    // Clearing drill-down scope aborts the pending map bootstrap so its late resolution cannot overwrite state.
    fireEvent.click(screen.getByRole('button', { name: 'Clear drill-down scope' }));
    expect(screen.queryByText('Scope: Map: Core Map')).not.toBeInTheDocument();
    expect(bootstrapSignal?.aborted).toBe(true);

    // Late resolution of the aborted bootstrap must be ignored.
    await act(async () => {
      resolveBootstrap({
        topology: {
          devices: [sampleDevices[0]],
          links: [],
          areas: [],
        },
      });
      await Promise.resolve();
    });
    expect(screen.queryByText('Scope: Map: Core Map')).not.toBeInTheDocument();
    expect(mockQueryMonitoringMetrics).not.toHaveBeenCalled();

    // Now test Run Query aborting a pending map bootstrap as well.
    let resolveBootstrap2!: (val: unknown) => void;
    let bootstrapSignal2: AbortSignal | undefined;
    mockFetchCanvasMapBootstrap.mockImplementationOnce(
      (_mapId: string, opts?: { signal?: AbortSignal }) => {
        bootstrapSignal2 = opts?.signal;
        return new Promise((resolve) => {
          resolveBootstrap2 = resolve;
        });
      },
    );

    const { unmount } = renderExplorer({
      initialTarget: {
        tab: 'metrics',
        mapId: 'map-1',
        requestId: 602,
      },
    });

    const runButtons = screen.getAllByRole('button', { name: 'Run Query' });
    fireEvent.click(runButtons[runButtons.length - 1]);
    expect(bootstrapSignal2?.aborted).toBe(true);

    await act(async () => {
      resolveBootstrap2({
        topology: {
          devices: [sampleDevices[1]],
          links: [],
          areas: [],
        },
      });
      await Promise.resolve();
    });
    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledTimes(1);
      expect(screen.getByRole('img', { name: 'Metrics time-series chart' })).toBeInTheDocument();
    });
    unmount();
  });
});
