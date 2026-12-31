/**
 * Vitest suite covering all 9 Monitoring Dashboard panel renderers in both
 * Mineral Slate (dark) and Birch Paper (light) themes via ThemeProvider.
 */
import { fireEvent, render, screen, within } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { DashboardPanel } from '../../../../api/monitoringDashboards';
import type { LogEntryDTO } from '../../../../api/monitoringLogs';
import { type ResolvedTheme, ThemeProvider } from '../../../../contexts/ThemeContext';
import type { TheiaChartOption } from '../../charts/echartsCore';
import {
  buildHeatmapColorRamp,
  CHART_PALETTE_DARK,
  CHART_PALETTE_LIGHT,
} from '../../charts/echartsTheme';
import type { PanelDataResult } from '../panelDataFetcher';
import { BarChartPanel } from './BarChartPanel';
import { BarGaugePanel } from './BarGaugePanel';
import { GaugePanel } from './GaugePanel';
import { HeatmapPanel } from './HeatmapPanel';
import { LogsPanel } from './LogsPanel';
import { StateTimelinePanel } from './StateTimelinePanel';
import { StatPanel } from './StatPanel';
import { TablePanel } from './TablePanel';
import { TimeSeriesPanel } from './TimeSeriesPanel';

interface RecordedChart {
  testId: string;
  option: TheiaChartOption | null;
  setOptionCalls: TheiaChartOption[];
}

const recordedCharts = new Map<string, RecordedChart>();
const groupCounts = new Map<string, number>();

vi.mock('../../charts/echartsCore', () => {
  const createInstance = (dom: HTMLElement) => {
    const testId =
      dom.parentElement?.getAttribute('data-testid') ??
      dom.getAttribute('aria-label') ??
      `chart-${recordedCharts.size}`;
    const record: RecordedChart = {
      testId,
      option: null,
      setOptionCalls: [],
    };
    recordedCharts.set(testId, record);
    const zr = {
      on: vi.fn(),
      off: vi.fn(),
    };
    return {
      group: '',
      setOption: vi.fn((opt: TheiaChartOption) => {
        record.option = opt;
        record.setOptionCalls.push(opt);
      }),
      resize: vi.fn(),
      dispose: vi.fn(),
      on: vi.fn(),
      off: vi.fn(),
      dispatchAction: vi.fn(),
      convertFromPixel: vi.fn(() => 0),
      containPixel: vi.fn(() => true),
      getZr: () => zr,
    };
  };

  return {
    echarts: {
      connect: vi.fn(),
      disconnect: vi.fn(),
    },
    initChart: (dom: HTMLElement) => createInstance(dom),
    connectChartGroup: (groupId: string) => {
      const key = groupId.trim();
      if (!key) return;
      groupCounts.set(key, (groupCounts.get(key) ?? 0) + 1);
    },
    disconnectChartGroup: (groupId: string) => {
      const key = groupId.trim();
      if (!key) return;
      const count = groupCounts.get(key) ?? 0;
      if (count <= 1) {
        groupCounts.delete(key);
      } else {
        groupCounts.set(key, count - 1);
      }
    },
    getChartGroupCount: (groupId: string) => groupCounts.get(groupId.trim()) ?? 0,
  };
});

class MockResizeObserver {
  observe = vi.fn();
  unobserve = vi.fn();
  disconnect = vi.fn();
}

const THEME_TOKENS: Record<ResolvedTheme, Record<string, string>> = {
  dark: {
    '--theia-surface': '#151b19',
    '--theia-surface-container': '#1b2320',
    '--theia-elevated': '#26312d',
    '--theia-text-primary': '#eef3f1',
    '--theia-text-secondary': '#b3c2bc',
    '--theia-text-muted': '#859891',
    '--theia-outline': '#2a3632',
    '--theia-outline-strong': '#485b54',
    '--theia-primary': '#3cc496',
    '--theia-info': '#66aeff',
    '--theia-status-ok': '#43d19e',
    '--theia-status-warning': '#f2b729',
    '--theia-status-probing': '#f0d848',
    '--theia-status-critical': '#ff7e8b',
    '--theia-status-down': '#f85b66',
    '--theia-status-unknown': '#92a39d',
    '--theia-chart-1': CHART_PALETTE_DARK[0],
    '--theia-chart-2': CHART_PALETTE_DARK[1],
    '--theia-chart-3': CHART_PALETTE_DARK[2],
    '--theia-chart-4': CHART_PALETTE_DARK[3],
    '--theia-chart-5': CHART_PALETTE_DARK[4],
    '--theia-chart-6': CHART_PALETTE_DARK[5],
    '--theia-chart-7': CHART_PALETTE_DARK[6],
    '--theia-chart-8': CHART_PALETTE_DARK[7],
  },
  light: {
    '--theia-surface': '#ffffff',
    '--theia-surface-container': '#f4f6f3',
    '--theia-elevated': '#ffffff',
    '--theia-text-primary': '#121c18',
    '--theia-text-secondary': '#3d4f48',
    '--theia-text-muted': '#53665f',
    '--theia-outline': '#ccd5cf',
    '--theia-outline-strong': '#879991',
    '--theia-primary': '#0c6e50',
    '--theia-info': '#1858b8',
    '--theia-status-ok': '#0c6e50',
    '--theia-status-warning': '#8a5600',
    '--theia-status-probing': '#735f00',
    '--theia-status-critical': '#ad2439',
    '--theia-status-down': '#b81d2b',
    '--theia-status-unknown': '#51625c',
    '--theia-chart-1': CHART_PALETTE_LIGHT[0],
    '--theia-chart-2': CHART_PALETTE_LIGHT[1],
    '--theia-chart-3': CHART_PALETTE_LIGHT[2],
    '--theia-chart-4': CHART_PALETTE_LIGHT[3],
    '--theia-chart-5': CHART_PALETTE_LIGHT[4],
    '--theia-chart-6': CHART_PALETTE_LIGHT[5],
    '--theia-chart-7': CHART_PALETTE_LIGHT[6],
    '--theia-chart-8': CHART_PALETTE_LIGHT[7],
  },
};

function applyThemeTokens(theme: ResolvedTheme) {
  window.localStorage.setItem('theia-theme', theme);
  document.documentElement.setAttribute('data-theme', theme);
  for (const [key, value] of Object.entries(THEME_TOKENS[theme])) {
    document.documentElement.style.setProperty(key, value);
  }
}

function clearThemeTokens() {
  for (const key of Object.keys(THEME_TOKENS.dark)) {
    document.documentElement.style.removeProperty(key);
  }
  document.documentElement.removeAttribute('data-theme');
  window.localStorage.clear();
}

function renderWithTheme(theme: ResolvedTheme, ui: ReactNode) {
  applyThemeTokens(theme);
  return render(<ThemeProvider>{ui}</ThemeProvider>);
}

function getOption(testId: string): TheiaChartOption {
  const opt = recordedCharts.get(testId)?.option;
  if (!opt) {
    throw new Error(`Expected ECharts option recorded for testId "${testId}"`);
  }
  return opt;
}

const T0 = Date.parse('2026-12-31T01:00:00.000Z');
const T1 = T0 + 60_000;
const T2 = T0 + 120_000;
const T3 = T0 + 180_000;

function makePanel(
  type: DashboardPanel['type'],
  overrides: Partial<DashboardPanel> = {},
): DashboardPanel {
  return {
    id: `panel-${type}`,
    type,
    title: `Panel ${type}`,
    grid_pos: { x: 0, y: 0, w: 12, h: 6 },
    targets: [
      {
        ref_id: 'A',
        kind: type === 'logs' ? 'logs' : 'metrics',
        expr: 'theia_device_cpu_utilization_percent',
      },
    ],
    ...overrides,
  };
}

function makeMetricsData(
  seriesList: PanelDataResult['metricsResults'][number]['series'],
  refId = 'A',
  legendFormat?: string,
  axisSide: '' | 'left' | 'right' = '',
): PanelDataResult {
  return {
    kind: 'metrics',
    metricsResults: [
      {
        refId,
        target: {
          ref_id: refId,
          kind: 'metrics',
          expr: 'metric',
          legend_format: legendFormat,
          axis_side: axisSide,
        },
        series: seriesList,
      },
    ],
    warnings: [],
  };
}

function makeLogEntry(index: number, overrides: Partial<LogEntryDTO> = {}): LogEntryDTO {
  return {
    timestamp: new Date(T0 + index * 1000).toISOString(),
    message: `Interface ether1 link event #${index}`,
    source_type: 'syslog',
    severity: index % 3 === 0 ? 'error' : index % 2 === 0 ? 'warning' : 'info',
    facility: 'local0',
    topic: index % 2 === 0 ? 'interface' : 'system',
    topics: ['interface', 'system'],
    device_id: 'dev-1',
    hostname: 'core-rtr-1',
    vendor: 'mikrotik',
    source_ip: '10.0.0.1',
    protocol: 'udp',
    stream_id: `stream-${index}`,
    ...overrides,
  };
}

const THEMES: readonly ResolvedTheme[] = ['dark', 'light'];

describe('Dashboard Panels (Dark & Light Themes)', () => {
  beforeEach(() => {
    recordedCharts.clear();
    groupCounts.clear();
    vi.stubGlobal('ResizeObserver', MockResizeObserver);
  });

  afterEach(() => {
    clearThemeTokens();
    vi.unstubAllGlobals();
  });

  describe.each(THEMES)('TimeSeriesPanel (%s theme)', (theme) => {
    const tokens = THEME_TOKENS[theme];
    const palette = theme === 'dark' ? CHART_PALETTE_DARK : CHART_PALETTE_LIGHT;

    it('renders multi-series lines with resolved palette colors and matte tooltip', () => {
      const panel = makePanel('timeseries', {
        id: 'ts-lines',
        title: 'CPU & Memory',
        options: {
          unit: 'percent',
          legend: { show: true, display_mode: 'table', calcs: ['lastNotNull', 'mean', 'max'] },
        },
      });
      const data = makeMetricsData(
        [
          {
            metric: { hostname: 'rtr-1' },
            values: [
              { timestampMs: T0, value: 20 },
              { timestampMs: T1, value: 40 },
            ],
          },
          {
            metric: { hostname: 'rtr-2' },
            values: [
              { timestampMs: T0, value: 50 },
              { timestampMs: T1, value: 70 },
            ],
          },
        ],
        'A',
        '{{hostname}}',
      );

      renderWithTheme(theme, <TimeSeriesPanel panel={panel} data={data} syncGroup="dash-sync" />);

      expect(document.documentElement.getAttribute('data-theme')).toBe(theme);
      const opt = getOption('echarts-timeseries-ts-lines');
      const series = opt.series as Array<{
        type: string;
        name: string;
        lineStyle: { color: string };
      }>;
      expect(series).toHaveLength(2);
      expect(series[0].type).toBe('line');
      expect(series[0].lineStyle.color).toBe(palette[0]);
      expect(series[1].lineStyle.color).toBe(palette[1]);

      const tooltip = opt.tooltip as {
        backgroundColor: string;
        borderColor: string;
        extraCssText: string;
        formatter: (params: unknown) => string;
      };
      expect(tooltip.backgroundColor).toBe(tokens['--theia-elevated']);
      expect(tooltip.borderColor).toBe(tokens['--theia-outline-strong']);
      expect(tooltip.extraCssText).toContain('backdrop-filter: none');
      expect(
        tooltip.formatter([{ axisValue: T0, seriesName: 'rtr-1', value: [T0, 20] }]),
      ).toContain('20.0%');

      // MikroTik <pppoe-alice> and XSS payloads are HTML-escaped in tooltips
      const xssTooltip = tooltip.formatter([
        {
          axisValue: T0,
          seriesName: 'Download | <pppoe-alice><img src=x onerror=1>',
          value: [T0, 20],
        },
      ]);
      expect(xssTooltip).toContain('&lt;pppoe-alice&gt;');
      expect(xssTooltip).not.toContain('<img ');

      // Legend toggle hides and restores a series in the ECharts option
      const rtr1Row = screen.getByText('rtr-1').closest('tr');
      expect(rtr1Row).not.toBeNull();
      fireEvent.click(rtr1Row!);
      const afterHide = getOption('echarts-timeseries-ts-lines').series as Array<{ name: string }>;
      expect(afterHide.map((s) => s.name)).toEqual(['rtr-2']);

      fireEvent.click(rtr1Row!);
      const afterRestore = getOption('echarts-timeseries-ts-lines').series as Array<{
        name: string;
      }>;
      expect(afterRestore.map((s) => s.name)).toEqual(['rtr-1', 'rtr-2']);
    });

    it('renders dual Y-axis left+right via field overrides and target axis_side', () => {
      const panel = makePanel('timeseries', {
        id: 'ts-dual',
        options: {
          left_y_axis: { label: 'Traffic', unit: 'bps' },
          right_y_axis: { label: 'Errors', unit: 'dec' },
        },
        overrides: [
          {
            matcher: { id: 'byFrameRefID', value: 'B' },
            axis_side: 'right',
            unit: 'dec',
            color: 'warning',
          },
        ],
      });
      const data: PanelDataResult = {
        kind: 'metrics',
        metricsResults: [
          {
            refId: 'A',
            target: { ref_id: 'A', kind: 'metrics', legend_format: 'RX', axis_side: 'left' },
            series: [{ metric: {}, values: [{ timestampMs: T0, value: 1_000_000 }] }],
          },
          {
            refId: 'B',
            target: { ref_id: 'B', kind: 'metrics', legend_format: 'FCS' },
            series: [{ metric: {}, values: [{ timestampMs: T0, value: 3 }] }],
          },
        ],
        warnings: [],
      };

      renderWithTheme(theme, <TimeSeriesPanel panel={panel} data={data} />);

      const opt = getOption('echarts-timeseries-ts-dual');
      const yAxes = opt.yAxis as Array<{ position?: string; name?: string }>;
      expect(yAxes).toHaveLength(2);
      expect(yAxes[0].name).toBe('Traffic');
      expect(yAxes[1].position).toBe('right');
      expect(yAxes[1].name).toBe('Errors');

      const series = opt.series as Array<{ yAxisIndex: number; lineStyle: { color: string } }>;
      expect(series[0].yAxisIndex).toBe(0);
      expect(series[1].yAxisIndex).toBe(1);
      expect(series[1].lineStyle.color).toBe(tokens['--theia-status-warning']);

      // Explicit axis_side: 'left' override takes precedence over target.axis_side: 'right'
      const overrideLeftPanel = makePanel('timeseries', {
        id: 'ts-override-left',
        overrides: [{ matcher: { id: 'byFrameRefID', value: 'A' }, axis_side: 'left' }],
      });
      renderWithTheme(
        theme,
        <TimeSeriesPanel
          panel={overrideLeftPanel}
          data={makeMetricsData(
            [{ metric: {}, values: [{ timestampMs: T0, value: 5 }] }],
            'A',
            'TX',
            'right',
          )}
        />,
      );
      const overrideOpt = getOption('echarts-timeseries-ts-override-left');
      expect(overrideOpt.yAxis as unknown[]).toHaveLength(1);
    });

    it('renders bar draw_style, stacked area, and threshold markLine/markArea', () => {
      const barPanel = makePanel('timeseries', {
        id: 'ts-bars',
        options: {
          draw_style: 'bars',
          stacking: 'normal',
          thresholds: {
            style: 'line',
            steps: [
              { value: 0, color: 'ok' },
              { value: 10, color: 'critical' },
            ],
          },
        },
      });
      const histData: PanelDataResult = {
        kind: 'logs',
        metricsResults: [],
        logsHistogram: {
          start: new Date(T0).toISOString(),
          end: new Date(T2).toISOString(),
          step_seconds: 60,
          group_by: 'topic',
          timestamps: [new Date(T0).toISOString(), new Date(T1).toISOString()],
          series: [
            { key: 'system', label: 'system', values: [4, 6], total: 10 },
            { key: 'interface', label: 'interface', values: [2, 8], total: 10 },
          ],
          summary: {
            filtered: 20,
            critical_error: 2,
            warning: 3,
            by_severity: { critical: 0, error: 2, warning: 3, info: 15, debug: 0 },
          },
        },
        warnings: [],
      };

      renderWithTheme(theme, <TimeSeriesPanel panel={barPanel} data={histData} />);

      const barOpt = getOption('echarts-timeseries-ts-bars');
      const barSeries = barOpt.series as Array<{
        type: string;
        stack?: string;
        markLine?: { data: Array<{ yAxis: number; lineStyle: { color: string } }> };
      }>;
      expect(barSeries[0].type).toBe('bar');
      expect(barSeries[0].stack).toBe('total');
      expect(barSeries[0].markLine?.data).toHaveLength(2);
      expect(barSeries[0].markLine?.data[1].yAxis).toBe(10);
      expect(barSeries[0].markLine?.data[1].lineStyle.color).toBe(
        tokens['--theia-status-critical'],
      );

      // Stacked area + markArea
      const areaPanel = makePanel('timeseries', {
        id: 'ts-area',
        options: {
          draw_style: 'line',
          stacking: 'normal',
          fill_opacity: 40,
          thresholds: {
            style: 'area',
            steps: [
              { value: 0, color: 'ok' },
              { value: 80, color: 'warning' },
            ],
          },
        },
      });
      const areaData = makeMetricsData([
        { metric: { if_name: 'ether1' }, values: [{ timestampMs: T0, value: 50 }] },
      ]);
      renderWithTheme(theme, <TimeSeriesPanel panel={areaPanel} data={areaData} />);

      const areaOpt = getOption('echarts-timeseries-ts-area');
      const areaSeries = areaOpt.series as Array<{
        stack?: string;
        areaStyle?: { color: string };
        markLine?: { data: unknown[] };
        markArea?: { data: unknown[] };
      }>;
      expect(areaSeries[0].stack).toBe('total');
      expect(areaSeries[0].areaStyle?.color).toContain('rgba(');
      expect(areaSeries[0].markLine?.data).toHaveLength(2);
      expect(areaSeries[0].markArea?.data).toHaveLength(2);
    });
  });

  describe.each(THEMES)('StatPanel (%s theme)', (theme) => {
    it('supports numeric reducers, text_mode=name with label_field + renameByRegex, and sparkline', () => {
      const meanPanel = makePanel('stat', {
        id: 'stat-mean',
        options: {
          reduce_calc: 'mean',
          unit: 'percent',
          decimals: 1,
          graph_mode: 'area',
          thresholds: {
            steps: [
              { value: null, color: 'ok' },
              { value: 50, color: 'warning' },
            ],
          },
        },
      });
      const numericData = makeMetricsData([
        {
          metric: { hostname: 'rtr-1' },
          values: [
            { timestampMs: T0, value: 40 },
            { timestampMs: T1, value: 80 },
          ],
        },
      ]);

      const { container } = renderWithTheme(
        theme,
        <StatPanel panel={meanPanel} data={numericData} />,
      );
      expect(screen.getByText('60.0%')).toBeInTheDocument();
      expect(screen.getByTestId('status-glyph')).toHaveAttribute('data-status', 'warning');
      expect(container.querySelector('svg path')).not.toBeNull();

      const labelPanel = makePanel('stat', {
        id: 'stat-label',
        options: {
          text_mode: 'name',
          label_field: 'sys_descr',
          transformations: [
            {
              id: 'renameByRegex',
              options: { regex: '^RouterOS\\s+(.+)$', renamePattern: 'ROS $1' },
            },
          ],
        },
      });
      const labelData = makeMetricsData([
        {
          metric: { sys_descr: 'RouterOS 7.16.2' },
          values: [{ timestampMs: T0, value: 1 }],
        },
      ]);
      renderWithTheme(theme, <StatPanel panel={labelPanel} data={labelData} />);
      expect(screen.getByText('ROS 7.16.2')).toBeInTheDocument();
    });

    it('renders inverted P65 UP/DOWN thresholds and "> 0" value mappings with StatusGlyph', () => {
      const p65Panel = makePanel('stat', {
        id: 'stat-p65',
        options: {
          thresholds: {
            steps: [
              { value: null, color: 'down' },
              { value: 1, color: 'ok' },
            ],
          },
          value_mappings: [
            { type: 'value', match: 0, text: 'DOWN', color: 'down' },
            { type: 'value', match: 1, text: 'UP', color: 'ok' },
          ],
        },
      });

      const { unmount } = renderWithTheme(
        theme,
        <StatPanel
          panel={p65Panel}
          data={makeMetricsData([{ metric: {}, values: [{ timestampMs: T0, value: 0 }] }])}
        />,
      );
      expect(screen.getByText('DOWN')).toBeInTheDocument();
      expect(screen.getByTestId('status-glyph')).toHaveAttribute('data-status', 'down');
      unmount();

      renderWithTheme(
        theme,
        <StatPanel
          panel={p65Panel}
          data={makeMetricsData([{ metric: {}, values: [{ timestampMs: T0, value: 1 }] }])}
        />,
      );
      expect(screen.getByText('UP')).toBeInTheDocument();
      expect(screen.getByTestId('status-glyph')).toHaveAttribute('data-status', 'ok');

      const gtZeroPanel = makePanel('stat', {
        id: 'stat-gt-zero',
        options: {
          value_mappings: [{ type: 'value', match: '> 0', text: 'Errors', color: 'critical' }],
        },
      });
      renderWithTheme(
        theme,
        <StatPanel
          panel={gtZeroPanel}
          data={makeMetricsData([{ metric: {}, values: [{ timestampMs: T0, value: 5 }] }])}
        />,
      );
      expect(screen.getByText('Errors')).toBeInTheDocument();
      const glyphs = screen.getAllByTestId('status-glyph');
      expect(glyphs[glyphs.length - 1]).toHaveAttribute('data-status', 'critical');
    });

    it('supports clickable drilldown and multi-tile grid for multi-target stats', () => {
      const onDrilldown = vi.fn();
      const multiPanel = makePanel('stat', {
        id: 'stat-throughput',
        options: { unit: 'bps' },
      });
      const multiData: PanelDataResult = {
        kind: 'metrics',
        metricsResults: [
          {
            refId: 'A',
            target: { ref_id: 'A', kind: 'metrics', legend_format: 'RX' },
            series: [
              { metric: { device_id: 'dev-1' }, values: [{ timestampMs: T0, value: 1_000_000 }] },
            ],
          },
          {
            refId: 'B',
            target: { ref_id: 'B', kind: 'metrics', legend_format: 'TX' },
            series: [
              { metric: { device_id: 'dev-1' }, values: [{ timestampMs: T0, value: 2_000_000 }] },
            ],
          },
        ],
        warnings: [],
      };
      renderWithTheme(
        theme,
        <StatPanel panel={multiPanel} data={multiData} onDrilldown={onDrilldown} />,
      );
      expect(screen.getByText('RX')).toBeInTheDocument();
      expect(screen.getByText('TX')).toBeInTheDocument();
      fireEvent.click(screen.getByText('RX').closest('button')!);
      expect(onDrilldown).toHaveBeenCalledWith({ device_id: 'dev-1' });
    });

    it('preserves formatted numeric value on color-only value mappings while applying color', () => {
      const colorOnlyPanel = makePanel('stat', {
        id: 'stat-color-only',
        options: {
          unit: 'dec',
          decimals: 0,
          value_mappings: [
            { type: 'value', match: 0, text: '', color: 'green' },
            { type: 'value', match: '> 0', text: '   ', color: 'red' },
          ],
        },
      });

      const { unmount } = renderWithTheme(
        theme,
        <StatPanel
          panel={colorOnlyPanel}
          data={makeMetricsData([{ metric: {}, values: [{ timestampMs: T0, value: 0 }] }])}
        />,
      );
      expect(screen.getByText('0')).toBeInTheDocument();
      expect(screen.getByTestId('status-glyph')).toHaveAttribute('data-status', 'ok');
      unmount();

      renderWithTheme(
        theme,
        <StatPanel
          panel={colorOnlyPanel}
          data={makeMetricsData([{ metric: {}, values: [{ timestampMs: T0, value: 5 }] }])}
        />,
      );
      expect(screen.getByText('5')).toBeInTheDocument();
      expect(screen.getByTestId('status-glyph')).toHaveAttribute('data-status', 'critical');
    });
  });

  describe.each(THEMES)('GaugePanel (%s theme)', (theme) => {
    const tokens = THEME_TOKENS[theme];

    it('renders semicircular arc, threshold bands, and tabular readout', () => {
      const panel = makePanel('gauge', {
        id: 'gauge-cpu',
        title: 'CPU Gauge',
        options: {
          min: 0,
          max: 100,
          unit: 'percent',
          decimals: 1,
          thresholds: {
            steps: [
              { value: null, color: 'ok' },
              { value: 70, color: 'warning' },
              { value: 90, color: 'critical' },
            ],
          },
        },
      });
      const data = makeMetricsData([{ metric: {}, values: [{ timestampMs: T0, value: 78.5 }] }]);

      renderWithTheme(theme, <GaugePanel panel={panel} data={data} />);

      const opt = getOption('echarts-gauge-gauge-cpu');
      const gauge = (
        opt.series as Array<{
          type: string;
          startAngle: number;
          endAngle: number;
          progress: { itemStyle: { color: string } };
          axisLine: { lineStyle: { color: Array<[number, string]> } };
          detail: { fontFamily: string; color: string; formatter: () => string };
        }>
      )[0];

      expect(gauge.type).toBe('gauge');
      expect(gauge.startAngle).toBe(200);
      expect(gauge.endAngle).toBe(-20);
      expect(gauge.progress.itemStyle.color).toBe(tokens['--theia-status-warning']);
      expect(gauge.axisLine.lineStyle.color).toEqual([
        [0.7, tokens['--theia-status-ok']],
        [0.9, tokens['--theia-status-warning']],
        [1, tokens['--theia-status-critical']],
      ]);
      expect(gauge.detail.fontFamily).toContain('JetBrains Mono');
      expect(gauge.detail.color).toBe(tokens['--theia-text-primary']);
      expect(gauge.detail.formatter()).toBe('78.5%');
      expect(screen.getByText('78.5%')).toBeInTheDocument();
      expect(screen.getByTestId('status-glyph')).toHaveAttribute('data-status', 'warning');

      // Multi-series gauge grid (e.g., P121 Link Downs per interface)
      const multiGauge = makePanel('gauge', {
        id: 'gauge-ports',
        options: { min: 0, max: 10, unit: 'dec', decimals: 0 },
      });
      const multiData = makeMetricsData(
        [
          { metric: { if_name: 'ether1' }, values: [{ timestampMs: T0, value: 0 }] },
          { metric: { if_name: 'sfp1' }, values: [{ timestampMs: T0, value: 3 }] },
        ],
        'A',
        '{{if_name}}',
      );
      renderWithTheme(theme, <GaugePanel panel={multiGauge} data={multiData} />);
      expect(screen.getByText('ether1')).toBeInTheDocument();
      expect(screen.getByText('sfp1')).toBeInTheDocument();
    });

    it('preserves formatted numeric readout on color-only value mappings while applying color', () => {
      const colorOnlyGauge = makePanel('gauge', {
        id: 'gauge-color-only',
        title: 'Dropped Events',
        options: {
          min: 0,
          max: 10,
          unit: 'dec',
          decimals: 0,
          value_mappings: [
            { type: 'value', match: 0, text: '', color: 'green' },
            { type: 'value', match: '> 0', text: '  ', color: 'red' },
          ],
        },
      });

      const { unmount } = renderWithTheme(
        theme,
        <GaugePanel
          panel={colorOnlyGauge}
          data={makeMetricsData([{ metric: {}, values: [{ timestampMs: T0, value: 0 }] }])}
        />,
      );
      let gauge = (
        getOption('echarts-gauge-gauge-color-only').series as Array<{
          progress: { itemStyle: { color: string } };
          detail: { formatter: () => string };
        }>
      )[0];
      expect(gauge.detail.formatter()).toBe('0');
      expect(gauge.progress.itemStyle.color).toBe(tokens['--theia-status-ok']);
      expect(screen.getByText('0')).toBeInTheDocument();
      expect(screen.getByTestId('status-glyph')).toHaveAttribute('data-status', 'ok');
      unmount();

      renderWithTheme(
        theme,
        <GaugePanel
          panel={colorOnlyGauge}
          data={makeMetricsData([{ metric: {}, values: [{ timestampMs: T0, value: 5 }] }])}
        />,
      );
      gauge = (
        getOption('echarts-gauge-gauge-color-only').series as Array<{
          progress: { itemStyle: { color: string } };
          detail: { formatter: () => string };
        }>
      )[0];
      expect(gauge.detail.formatter()).toBe('5');
      expect(gauge.progress.itemStyle.color).toBe(tokens['--theia-status-critical']);
      expect(screen.getByText('5')).toBeInTheDocument();
      expect(screen.getByTestId('status-glyph')).toHaveAttribute('data-status', 'critical');
    });
  });

  describe.each(THEMES)('StateTimelinePanel (%s theme)', (theme) => {
    const tokens = THEME_TOKENS[theme];

    it('maps RFC 2863 codes 1..7 swimlanes and respects merge_values coalescing', () => {
      const seriesData = makeMetricsData(
        [
          {
            metric: { if_name: 'ether1' },
            values: [
              { timestampMs: T0, value: 1 },
              { timestampMs: T1, value: 1 },
              { timestampMs: T2, value: 2 },
              { timestampMs: T3, value: 3 },
            ],
          },
          {
            metric: { if_name: 'ether2' },
            values: [
              { timestampMs: T0, value: 4 },
              { timestampMs: T1, value: 5 },
              { timestampMs: T2, value: 6 },
              { timestampMs: T3, value: 7 },
            ],
          },
        ],
        'A',
        '{{if_name}}',
      );

      const mergedPanel = makePanel('state-timeline', {
        id: 'st-merged',
        options: { merge_values: true },
      });
      renderWithTheme(theme, <StateTimelinePanel panel={mergedPanel} data={seriesData} />);

      const mergedOpt = getOption('echarts-state-timeline-st-merged');
      const mergedSeries = (
        mergedOpt.series as Array<{
          type: string;
          data: Array<{
            itemStyle: { color: string };
            segment: { stateLabel: string; rowLabel: string };
          }>;
        }>
      )[0];
      expect(mergedSeries.type).toBe('custom');
      // 3 segments on ether1 (1+1 merged, 2, 3) + 4 segments on ether2 (4, 5, 6, 7) = 7
      expect(mergedSeries.data).toHaveLength(7);
      expect(mergedSeries.data.map((d) => d.segment.stateLabel)).toEqual([
        'Up',
        'Down',
        'Testing',
        'Unknown',
        'Dormant',
        'NotPresent',
        'LowerLayerDown',
      ]);
      expect(mergedSeries.data[0].itemStyle.color).toBe(tokens['--theia-status-ok']);
      expect(mergedSeries.data[1].itemStyle.color).toBe(tokens['--theia-status-down']);
      expect(mergedSeries.data[2].itemStyle.color).toBe(tokens['--theia-status-probing']);
      expect(mergedSeries.data[4].itemStyle.color).toBe(tokens['--theia-status-warning']);
      expect(mergedSeries.data[6].itemStyle.color).toBe(tokens['--theia-status-critical']);

      const tooltip = mergedOpt.tooltip as {
        backgroundColor: string;
        formatter: (raw: unknown) => string;
      };
      expect(tooltip.backgroundColor).toBe(tokens['--theia-elevated']);
      expect(tooltip.formatter({ data: mergedSeries.data[0] })).toContain('Up');

      const unmergedPanel = makePanel('state-timeline', {
        id: 'st-unmerged',
        options: { merge_values: false },
      });
      renderWithTheme(theme, <StateTimelinePanel panel={unmergedPanel} data={seriesData} />);
      const unmergedSeries = (
        getOption('echarts-state-timeline-st-unmerged').series as Array<{ data: unknown[] }>
      )[0];
      expect(unmergedSeries.data).toHaveLength(8);
    });

    it('preserves formatted numeric label on color-only value mappings while applying color', () => {
      const colorOnlyPanel = makePanel('state-timeline', {
        id: 'st-color-only',
        options: {
          unit: 'dec',
          decimals: 0,
          value_mappings: [
            { type: 'value', match: 0, text: '', color: 'green' },
            { type: 'value', match: '> 0', text: ' ', color: 'red' },
          ],
        },
      });
      const data = makeMetricsData(
        [
          {
            metric: { instance: 'theia-1' },
            values: [
              { timestampMs: T0, value: 0 },
              { timestampMs: T1, value: 5 },
            ],
          },
        ],
        'A',
        '{{instance}}',
      );

      renderWithTheme(theme, <StateTimelinePanel panel={colorOnlyPanel} data={data} />);

      const series = (
        getOption('echarts-state-timeline-st-color-only').series as Array<{
          data: Array<{
            itemStyle: { color: string };
            segment: { stateLabel: string };
          }>;
        }>
      )[0];
      expect(series.data).toHaveLength(2);
      expect(series.data[0].segment.stateLabel).toBe('0');
      expect(series.data[0].itemStyle.color).toBe(tokens['--theia-status-ok']);
      expect(series.data[1].segment.stateLabel).toBe('5');
      expect(series.data[1].itemStyle.color).toBe(tokens['--theia-status-critical']);
    });
  });

  describe.each(THEMES)('TablePanel (%s theme)', (theme) => {
    it('applies seriesToRows + organize, sorts columns, renders threshold pills, and triggers drilldown', () => {
      const onDrilldown = vi.fn();
      const panel = makePanel('table', {
        id: 'tbl-devices',
        options: {
          unit: 'percent',
          decimals: 0,
          thresholds: {
            steps: [
              { value: null, color: 'ok' },
              { value: 80, color: 'critical' },
            ],
          },
          transformations: [
            { id: 'seriesToRows' },
            {
              id: 'organize',
              options: {
                excludeByName: { vendor: true },
                renameByName: { hostname: 'Device', Value: 'CPU' },
                indexByName: { hostname: 0, device_id: 1, Value: 2 },
              },
            },
          ],
        },
        overrides: [
          {
            matcher: { id: 'byName', value: 'CPU' },
            unit: 'percent',
            thresholds: {
              steps: [
                { value: null, color: 'ok' },
                { value: 80, color: 'critical' },
              ],
            },
          },
        ],
      });

      const data = makeMetricsData([
        {
          metric: { device_id: 'dev-1', hostname: 'alpha-rtr', vendor: 'mikrotik' },
          values: [{ timestampMs: T0, value: 30 }],
        },
        {
          metric: { device_id: 'dev-2', hostname: 'beta-rtr', vendor: 'mikrotik' },
          values: [{ timestampMs: T0, value: 92 }],
        },
      ]);

      renderWithTheme(theme, <TablePanel panel={panel} data={data} onDrilldown={onDrilldown} />);

      const headers = screen.getAllByRole('columnheader').map((th) => th.textContent);
      expect(headers).toEqual(['Device', 'device_id', 'CPU']);
      expect(screen.queryByText('vendor')).not.toBeInTheDocument();

      // Numeric threshold pills render StatusGlyph
      expect(
        screen.getAllByTestId('status-glyph').map((g) => g.getAttribute('data-status')),
      ).toEqual(['ok', 'critical']);

      // Click CPU column header -> numeric sort defaults descending (92% first)
      fireEvent.click(screen.getByRole('button', { name: /CPU/ }));
      let rows = screen.getAllByRole('row').slice(1);
      expect(within(rows[0]).getByText('beta-rtr')).toBeInTheDocument();

      // Click CPU again -> ascending (30% first)
      fireEvent.click(screen.getByRole('button', { name: /CPU/ }));
      rows = screen.getAllByRole('row').slice(1);
      expect(within(rows[0]).getByText('alpha-rtr')).toBeInTheDocument();

      // Row drilldown callback
      fireEvent.click(rows[0]);
      expect(onDrilldown).toHaveBeenCalledWith({
        Device: 'alpha-rtr',
        device_id: 'dev-1',
        CPU: '30',
      });
    });

    it('preserves unit & threshold pills when organize renames Value and adds Metric column for multi-target tables', () => {
      const renamedPanel = makePanel('table', {
        id: 'tbl-renamed',
        options: {
          unit: 's',
          decimals: 2,
          thresholds: {
            steps: [
              { value: null, color: 'ok' },
              { value: 1, color: 'warning' },
              { value: 2, color: 'critical' },
            ],
          },
          transformations: [
            {
              id: 'organize',
              options: { renameByName: { Value: 'Last duration' } },
            },
          ],
        },
      });
      const multiTargetData: PanelDataResult = {
        kind: 'metrics',
        metricsResults: [
          {
            refId: 'A',
            target: { ref_id: 'A', kind: 'metrics', legend_format: 'SNMP Poll' },
            series: [{ metric: { hostname: 'rtr-1' }, values: [{ timestampMs: T0, value: 2.5 }] }],
          },
          {
            refId: 'B',
            target: { ref_id: 'B', kind: 'metrics', legend_format: 'ICMP Ping' },
            series: [{ metric: { hostname: 'rtr-1' }, values: [{ timestampMs: T0, value: 0.4 }] }],
          },
        ],
        warnings: [],
      };
      renderWithTheme(theme, <TablePanel panel={renamedPanel} data={multiTargetData} />);
      expect(screen.getByText('Last duration')).toBeInTheDocument();
      expect(screen.getByText('Metric')).toBeInTheDocument();
      expect(screen.getByText('SNMP Poll')).toBeInTheDocument();
      expect(screen.getByText('ICMP Ping')).toBeInTheDocument();
      expect(screen.getByText('2.50 s')).toBeInTheDocument();
      expect(
        screen.getAllByTestId('status-glyph').map((g) => g.getAttribute('data-status')),
      ).toEqual(['critical', 'ok']);
    });

    it('preserves formatted numeric and string cell values on color-only value mappings', () => {
      const colorOnlyPanel = makePanel('table', {
        id: 'tbl-color-only',
        options: {
          unit: 'dec',
          decimals: 0,
          value_mappings: [
            { type: 'value', match: 0, text: '', color: 'green' },
            { type: 'value', match: '> 0', text: '   ', color: 'red' },
            { type: 'value', match: 'degraded', text: '', color: 'warning' },
          ],
        },
      });
      const data = makeMetricsData([
        {
          metric: { state: 'degraded' },
          values: [{ timestampMs: T0, value: 0 }],
        },
        {
          metric: { state: 'active' },
          values: [{ timestampMs: T0, value: 5 }],
        },
      ]);

      renderWithTheme(theme, <TablePanel panel={colorOnlyPanel} data={data} />);

      expect(screen.getByText('0')).toBeInTheDocument();
      expect(screen.getByText('5')).toBeInTheDocument();
      expect(screen.getByText('degraded')).toBeInTheDocument();
      expect(
        screen.getAllByTestId('status-glyph').map((g) => g.getAttribute('data-status')),
      ).toEqual(['warning', 'ok', 'critical']);
    });
  });

  describe.each(THEMES)('HeatmapPanel (%s theme)', (theme) => {
    const tokens = THEME_TOKENS[theme];

    it('uses exponential visualMap, suppresses filter_le zeros, and applies theme-safe ramp', () => {
      const panel = makePanel('heatmap', {
        id: 'hm-lat',
        title: 'Latency Heatmap',
        options: {
          unit: 'ms',
          heatmap_scale: {
            scale: 'exponential',
            exponent: 0.5,
            filter_le: 0,
          },
        },
      });
      const data = makeMetricsData([
        {
          metric: { le: '10' },
          values: [
            { timestampMs: T0, value: 0 }, // suppressed by filter_le: 0
            { timestampMs: T1, value: 16 }, // scaled -> 4
          ],
        },
        {
          metric: { le: '100' },
          values: [
            { timestampMs: T0, value: 9 }, // scaled -> 3
            { timestampMs: T1, value: 0 }, // suppressed
          ],
        },
      ]);

      renderWithTheme(theme, <HeatmapPanel panel={panel} data={data} />);

      const opt = getOption('echarts-heatmap-hm-lat');
      const visualMap = opt.visualMap as {
        min: number;
        max: number;
        inRange: { color: string[] };
      };
      expect(visualMap.min).toBe(0);
      expect(visualMap.max).toBe(4);
      expect(visualMap.inRange.color).toEqual(buildHeatmapColorRamp(theme));

      const series = (
        opt.series as Array<{
          type: string;
          data: Array<{ value: [number, number, number]; rawValue: number }>;
          itemStyle: { borderColor: string };
        }>
      )[0];
      expect(series.type).toBe('heatmap');
      expect(series.data).toHaveLength(2);
      expect(series.data.map((d) => d.rawValue)).toEqual([16, 9]);
      expect(series.data.map((d) => d.value[2])).toEqual([4, 3]);
      expect(series.itemStyle.borderColor).toBe(tokens['--theia-surface']);

      const tooltip = opt.tooltip as {
        backgroundColor: string;
        formatter: (raw: unknown) => string;
      };
      expect(tooltip.backgroundColor).toBe(tokens['--theia-elevated']);
      expect(tooltip.formatter({ data: { tsMs: T0, bucket: '<pppoe-x>', rawValue: 5 } })).toContain(
        '&lt;pppoe-x&gt;',
      );

      // P34-style heatmap without le/bucket falls back to legend_format rows
      const p34Panel = makePanel('heatmap', { id: 'hm-p34', title: 'Dispatch heatmap' });
      const p34Data = makeMetricsData(
        [
          {
            metric: { task_kind: 'essential', volatility_class: 'fast' },
            values: [{ timestampMs: T0, value: 4 }],
          },
          {
            metric: { task_kind: 'static', volatility_class: 'slow' },
            values: [{ timestampMs: T0, value: 2 }],
          },
        ],
        'A',
        '{{task_kind}} / {{volatility_class}}',
      );
      renderWithTheme(theme, <HeatmapPanel panel={p34Panel} data={p34Data} />);
      const p34Opt = getOption('echarts-heatmap-hm-p34');
      expect((p34Opt.yAxis as { data: string[] }).data).toEqual([
        'essential / fast',
        'static / slow',
      ]);
    });
  });

  describe.each(THEMES)('BarChartPanel (%s theme)', (theme) => {
    const palette = theme === 'dark' ? CHART_PALETTE_DARK : CHART_PALETTE_LIGHT;

    it('renders vertical, horizontal, stacked, and scalar bar modes', () => {
      const scalarData = makeMetricsData(
        [
          { metric: { name: 'eth0' }, values: [{ timestampMs: T0, value: 120 }] },
          { metric: { name: 'eth1' }, values: [{ timestampMs: T0, value: 80 }] },
        ],
        'A',
        '{{name}}',
      );

      // Vertical scalar mode
      renderWithTheme(
        theme,
        <BarChartPanel
          panel={makePanel('barchart', {
            id: 'bc-vert',
            options: { bar_orientation: 'vertical', unit: 'dec' },
          })}
          data={scalarData}
        />,
      );
      const vertOpt = getOption('echarts-barchart-bc-vert');
      expect((vertOpt.xAxis as { type: string }).type).toBe('category');
      expect((vertOpt.yAxis as { type: string }).type).toBe('value');
      const vertBars = (
        vertOpt.series as Array<{
          type: string;
          data: Array<{ value: number; itemStyle: { borderColor: string } }>;
        }>
      )[0];
      expect(vertBars.type).toBe('bar');
      expect(vertBars.data[0].itemStyle.borderColor).toBe(palette[0]);
      expect(vertBars.data[1].itemStyle.borderColor).toBe(palette[1]);

      // Horizontal mode
      renderWithTheme(
        theme,
        <BarChartPanel
          panel={makePanel('barchart', {
            id: 'bc-horiz',
            options: { bar_orientation: 'horizontal' },
          })}
          data={scalarData}
        />,
      );
      const horizOpt = getOption('echarts-barchart-bc-horiz');
      expect((horizOpt.xAxis as { type: string }).type).toBe('value');
      expect((horizOpt.yAxis as { type: string }).type).toBe('category');

      // Stacked multi-point time-series mode
      const tsData = makeMetricsData(
        [
          {
            metric: { queue: 'q1' },
            values: [
              { timestampMs: T0, value: 10 },
              { timestampMs: T1, value: 20 },
            ],
          },
          {
            metric: { queue: 'q2' },
            values: [
              { timestampMs: T0, value: 5 },
              { timestampMs: T1, value: 15 },
            ],
          },
        ],
        'A',
        '{{queue}}',
      );
      renderWithTheme(
        theme,
        <BarChartPanel
          panel={makePanel('barchart', {
            id: 'bc-stack',
            options: { stacking: 'normal' },
          })}
          data={tsData}
        />,
      );
      const stackOpt = getOption('echarts-barchart-bc-stack');
      expect((stackOpt.xAxis as { type: string }).type).toBe('time');
      const stackSeries = stackOpt.series as Array<{ stack?: string; type: string }>;
      expect(stackSeries).toHaveLength(2);
      expect(stackSeries[0].stack).toBe('total');
      expect(stackSeries[1].stack).toBe('total');
    });
  });

  describe.each(THEMES)('BarGaugePanel (%s theme)', (theme) => {
    it('renders ranked horizontal bars with unfilled track, tabular values, and drilldown', () => {
      const onDrilldown = vi.fn();
      const panel = makePanel('bargauge', {
        id: 'bg-topics',
        options: {
          show_unfilled: true,
          unit: 'dec',
          decimals: 0,
        },
        targets: [
          {
            ref_id: 'A',
            kind: 'logs',
            log_query: { mode: 'top_stats', group_by: 'topic', limit: 5 },
          },
        ],
      });
      const data: PanelDataResult = {
        kind: 'logs',
        metricsResults: [],
        logsAggregations: {
          start: new Date(T0).toISOString(),
          end: new Date(T1).toISOString(),
          summary: {
            filtered: 150,
            critical_error: 20,
            warning: 30,
            by_severity: { critical: 5, error: 15, warning: 30, info: 100, debug: 0 },
          },
          top_topics: [
            { key: 'bgp', label: 'bgp', count: 30 },
            { key: 'interface', label: 'interface', count: 120 },
          ],
          top_devices: [],
          severities: [],
          facets: { topics: ['bgp', 'interface'], vendors: [], severities: [] },
        },
        warnings: [],
      };

      const { container } = renderWithTheme(
        theme,
        <BarGaugePanel panel={panel} data={data} onDrilldown={onDrilldown} />,
      );

      const buttons = screen.getAllByRole('button');
      expect(buttons).toHaveLength(2);
      // Sorted descending: interface (120) before bgp (30)
      expect(buttons[0]).toHaveTextContent('interface');
      expect(buttons[0]).toHaveTextContent('120');
      expect(buttons[1]).toHaveTextContent('bgp');
      expect(buttons[1]).toHaveTextContent('30');

      const valueEl = within(buttons[0]).getByText('120');
      expect(valueEl.className).toContain('theia-tabular');
      expect(valueEl.className).toContain('font-mono');
      expect(container.querySelector('.bg-surface-container')).not.toBeNull();

      fireEvent.click(buttons[0]);
      expect(onDrilldown).toHaveBeenCalledWith({ topic: 'interface' });
    });
  });

  describe.each(THEMES)('LogsPanel (%s theme)', (theme) => {
    it('renders virtualized LogStreamTable entries, Load more, and Open in Log Explorer', () => {
      const onLoadMore = vi.fn();
      const onOpenLogExplorer = vi.fn();
      const onDrilldown = vi.fn();
      const entries = Array.from({ length: 120 }, (_, i) => makeLogEntry(i));

      const panel = makePanel('logs', {
        id: 'logs-stream',
        title: 'Router Logs',
      });
      const data: PanelDataResult = {
        kind: 'logs',
        metricsResults: [],
        logsEntries: entries,
        logsHasMore: true,
        warnings: [],
      };

      renderWithTheme(
        theme,
        <LogsPanel
          panel={panel}
          data={data}
          direction="desc"
          onLoadMore={onLoadMore}
          onOpenLogExplorer={onOpenLogExplorer}
          onDrilldown={onDrilldown}
        />,
      );

      expect(screen.getByText('120 entries')).toBeInTheDocument();
      // Virtualized slice should render fewer than all 120 entries in DOM
      expect(screen.queryByText('Interface ether1 link event #119')).not.toBeInTheDocument();
      expect(screen.getByText('Interface ether1 link event #0')).toBeInTheDocument();

      fireEvent.click(screen.getByRole('button', { name: /Open in Log Explorer/ }));
      expect(onOpenLogExplorer).toHaveBeenCalledTimes(1);

      fireEvent.click(screen.getByRole('button', { name: /Load older logs/ }));
      expect(onLoadMore).toHaveBeenCalledTimes(1);
    });
  });
});
