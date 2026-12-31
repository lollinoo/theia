/**
 * Vitest suite for Milestone 5 Dashboard Builder components: DashboardBuilderGrid,
 * PanelEditorModal, VariablesEditorDrawer, DashboardSettingsModal, and DashboardImportModal.
 */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  DashboardPanel,
  DashboardVariable,
  ImportDashboardResult,
  MonitoringDashboard,
} from '../../../../api/monitoringDashboards';
import type { MonitoringDatasource } from '../../../../api/monitoringDatasources';
import type { PanelDataContext } from '../panelDataFetcher';
import { DashboardBuilderGrid } from './DashboardBuilderGrid';
import { DashboardImportModal } from './DashboardImportModal';
import { type DashboardSettingsDraft, DashboardSettingsModal } from './DashboardSettingsModal';
import { PanelEditorModal } from './PanelEditorModal';
import { VariablesEditorDrawer } from './VariablesEditorDrawer';

// Capture react-grid-layout callbacks and props without requiring DOM layout measurements.
interface CapturedGridProps {
  layout: Array<{ i: string; x: number; y: number; w: number; h: number }>;
  onDragStop?: (layout: Array<{ i: string; x: number; y: number; w: number; h: number }>) => void;
  onResizeStop?: (layout: Array<{ i: string; x: number; y: number; w: number; h: number }>) => void;
}
let lastGridProps: CapturedGridProps | null = null;

vi.mock('react-grid-layout', () => ({
  verticalCompactor: { type: 'vertical' },
  useContainerWidth: () => ({
    width: 1200,
    containerRef: { current: null },
  }),
  GridLayout: ({
    children,
    layout,
    onDragStop,
    onResizeStop,
  }: CapturedGridProps & { children: ReactNode }) => {
    lastGridProps = { layout, onDragStop, onResizeStop };
    return <div data-testid="mock-rgl">{children}</div>;
  },
}));

// Lightweight DashboardPanelCard mock exposing live preview fields and edit-mode action buttons.
vi.mock('../DashboardPanelCard', () => ({
  DashboardPanelCard: ({
    panel,
    editMode,
    duplicateDisabled,
    onEditPanel,
    onDuplicatePanel,
    onDeletePanel,
  }: {
    panel: DashboardPanel;
    editMode?: boolean;
    duplicateDisabled?: boolean;
    onEditPanel?: (p: DashboardPanel) => void;
    onDuplicatePanel?: (p: DashboardPanel) => void;
    onDeletePanel?: (p: DashboardPanel) => void;
  }) => (
    <div
      data-testid={`mock-panel-card-${panel.id}`}
      data-title={panel.title}
      data-type={panel.type}
      data-unit={panel.options?.unit ?? ''}
      data-expr={panel.targets?.[0]?.expr ?? ''}
    >
      <span>{panel.title}</span>
      {editMode && (
        <div>
          <button type="button" onClick={() => onEditPanel?.(panel)}>
            Edit {panel.id}
          </button>
          <button
            type="button"
            disabled={duplicateDisabled}
            title={duplicateDisabled ? 'Maximum of 100 panels reached' : 'Duplicate panel'}
            onClick={() => onDuplicatePanel?.(panel)}
          >
            Duplicate {panel.id}
          </button>
          <button type="button" onClick={() => onDeletePanel?.(panel)}>
            Delete {panel.id}
          </button>
        </div>
      )}
    </div>
  ),
}));

const mockPreviewImport = vi.fn();
const mockCommitImport = vi.fn();

vi.mock('../../../../api/monitoringDashboards', async () => {
  const actual = await vi.importActual<typeof import('../../../../api/monitoringDashboards')>(
    '../../../../api/monitoringDashboards',
  );
  return {
    ...actual,
    previewMonitoringDashboardImport: (...args: unknown[]) => mockPreviewImport(...args),
    importMonitoringDashboard: (...args: unknown[]) => mockCommitImport(...args),
  };
});

const sampleDatasources: MonitoringDatasource[] = [
  {
    id: 'ds-vm-id',
    uid: 'bundled-vm',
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
  {
    id: 'ds-vl-id',
    uid: 'bundled-vl',
    name: 'VictoriaLogs',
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
];

const sampleContext: PanelDataContext = {
  startIso: '2026-12-31T00:00:00.000Z',
  endIso: '2026-12-31T01:00:00.000Z',
  stepSeconds: 15,
  variables: [],
  variableValues: {},
  datasources: sampleDatasources,
};

function makeImportedDashboard(overrides: Partial<MonitoringDashboard> = {}): MonitoringDashboard {
  return {
    id: 'imp-1',
    uid: 'grafana-router-noc',
    title: 'Router NOC',
    description: 'Imported from Grafana',
    folder: 'Custom',
    tags: ['mikrotik'],
    is_builtin: false,
    builtin_version: 0,
    schema_version: 1,
    created_at: '2026-12-31T00:00:00Z',
    updated_at: '2026-12-31T00:00:00Z',
    spec: {
      time_range: { from: 'now-1h', to: 'now' },
      variables: [],
      panels: [],
    },
    ...overrides,
  };
}

function makeImportResult(overrides: Partial<ImportDashboardResult> = {}): ImportDashboardResult {
  return {
    source_format: 'grafana',
    grafana_schema_version: 42,
    uid_conflict: false,
    existing_dashboard_is_builtin: false,
    overwritten: false,
    dashboard: makeImportedDashboard(),
    summary: {
      panels_total: 6,
      panels_imported: 5,
      panels_skipped: 1,
      rows_imported: 2,
      variables_imported: 3,
      targets_imported: 7,
    },
    warnings: [
      {
        code: 'unsupported_panel_type',
        path: 'panels[4]',
        panel_id: '42',
        panel_title: 'Legacy Map',
        message: 'Geomap panels are skipped during import.',
      },
    ],
    ...overrides,
  };
}

describe('DashboardBuilderGrid', () => {
  beforeEach(() => {
    lastGridProps = null;
  });

  it('renders empty state with Add Panel and Add Row actions', () => {
    const onAddPanel = vi.fn();
    const onAddRow = vi.fn();

    render(
      <DashboardBuilderGrid
        panels={[]}
        context={sampleContext}
        onLayoutChange={vi.fn()}
        onEditPanel={vi.fn()}
        onDuplicatePanel={vi.fn()}
        onDeletePanel={vi.fn()}
        onToggleRowCollapse={vi.fn()}
        onRenameRow={vi.fn()}
        onDeleteRow={vi.fn()}
        onAddPanel={onAddPanel}
        onAddRow={onAddRow}
      />,
    );

    expect(screen.getByText('Empty dashboard')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Add Panel' }));
    fireEvent.click(screen.getByRole('button', { name: 'Add Row' }));
    expect(onAddPanel).toHaveBeenCalledTimes(1);
    expect(onAddRow).toHaveBeenCalledTimes(1);
  });

  it('renders row headers and visible panels, reconciles only changed drag/resize commits, and wires row/panel actions', () => {
    const panels: DashboardPanel[] = [
      {
        id: 'row-1',
        type: 'row',
        title: 'Compute',
        collapsed: false,
        grid_pos: { x: 0, y: 0, w: 24, h: 1 },
      },
      {
        id: 'p-1',
        type: 'timeseries',
        title: 'CPU',
        grid_pos: { x: 0, y: 1, w: 12, h: 6 },
        targets: [{ ref_id: 'A', kind: 'metrics', expr: 'cpu_usage' }],
      },
      {
        id: 'row-2',
        type: 'row',
        title: 'Sensors',
        collapsed: true,
        grid_pos: { x: 0, y: 7, w: 24, h: 1 },
      },
      {
        id: 'p-hidden',
        type: 'stat',
        title: 'Temp',
        grid_pos: { x: 0, y: 8, w: 6, h: 4 },
        targets: [{ ref_id: 'A', kind: 'metrics', expr: 'temp_c' }],
      },
    ];

    const onLayoutChange = vi.fn();
    const onEditPanel = vi.fn();
    const onDuplicatePanel = vi.fn();
    const onDeletePanel = vi.fn();
    const onToggleRowCollapse = vi.fn();
    const onRenameRow = vi.fn();
    const onDeleteRow = vi.fn();

    render(
      <DashboardBuilderGrid
        panels={panels}
        context={sampleContext}
        onLayoutChange={onLayoutChange}
        onEditPanel={onEditPanel}
        onDuplicatePanel={onDuplicatePanel}
        onDeletePanel={onDeletePanel}
        onToggleRowCollapse={onToggleRowCollapse}
        onRenameRow={onRenameRow}
        onDeleteRow={onDeleteRow}
      />,
    );

    expect(screen.getByTestId('dashboard-builder-row-row-1')).toBeInTheDocument();
    expect(screen.getByTestId('dashboard-builder-row-row-2')).toBeInTheDocument();
    expect(screen.getByTestId('mock-panel-card-p-1')).toBeInTheDocument();
    expect(screen.queryByTestId('mock-panel-card-p-hidden')).not.toBeInTheDocument();
    // Collapsed row still displays its accurate child count.
    expect(
      within(screen.getByTestId('dashboard-builder-row-row-2')).getByText('1 panel'),
    ).toBeInTheDocument();

    // Identical coordinates do not trigger onLayoutChange.
    act(() => {
      lastGridProps?.onDragStop?.([
        { i: 'row-1', x: 0, y: 0, w: 24, h: 1 },
        { i: 'p-1', x: 0, y: 1, w: 12, h: 6 },
        { i: 'row-2', x: 0, y: 7, w: 24, h: 1 },
      ]);
    });
    expect(onLayoutChange).not.toHaveBeenCalled();

    // Resizing a panel triggers onLayoutChange with reconciled layout while preserving collapsed child.
    act(() => {
      lastGridProps?.onResizeStop?.([
        { i: 'row-1', x: 0, y: 0, w: 24, h: 1 },
        { i: 'p-1', x: 0, y: 1, w: 18, h: 8 },
        { i: 'row-2', x: 0, y: 9, w: 24, h: 1 },
      ]);
    });
    expect(onLayoutChange).toHaveBeenCalledTimes(1);
    const updated = onLayoutChange.mock.calls[0][0] as DashboardPanel[];
    expect(updated.find((p) => p.id === 'p-1')?.grid_pos).toEqual({ x: 0, y: 1, w: 18, h: 8 });
    expect(updated.find((p) => p.id === 'p-hidden')?.grid_pos.y).toBe(10);

    // Inline row rename: Escape cancels without calling onRenameRow.
    fireEvent.click(screen.getByRole('button', { name: 'Rename row Compute' }));
    const escapeInput = screen.getByLabelText('Row title');
    fireEvent.change(escapeInput, { target: { value: 'Ignored Name' } });
    fireEvent.keyDown(escapeInput, { key: 'Escape' });
    expect(onRenameRow).not.toHaveBeenCalled();
    expect(screen.queryByLabelText('Row title')).not.toBeInTheDocument();

    // Inline row rename: Enter commits trimmed title.
    fireEvent.click(screen.getByRole('button', { name: 'Rename row Compute' }));
    const enterInput = screen.getByLabelText('Row title');
    fireEvent.change(enterInput, { target: { value: '  Core Compute  ' } });
    fireEvent.keyDown(enterInput, { key: 'Enter' });
    expect(onRenameRow).toHaveBeenCalledWith('row-1', 'Core Compute');

    // Row collapse toggle & delete divider.
    fireEvent.click(screen.getByRole('button', { name: 'Collapse row Compute' }));
    fireEvent.click(screen.getByRole('button', { name: 'Expand row Sensors' }));
    fireEvent.click(screen.getByRole('button', { name: 'Delete row Compute' }));
    expect(onToggleRowCollapse).toHaveBeenNthCalledWith(1, 'row-1');
    expect(onToggleRowCollapse).toHaveBeenNthCalledWith(2, 'row-2');
    expect(onDeleteRow).toHaveBeenCalledWith('row-1');

    // Panel action callbacks.
    fireEvent.click(screen.getByRole('button', { name: 'Edit p-1' }));
    fireEvent.click(screen.getByRole('button', { name: 'Duplicate p-1' }));
    fireEvent.click(screen.getByRole('button', { name: 'Delete p-1' }));
    expect(onEditPanel).toHaveBeenCalledWith(panels[1]);
    expect(onDuplicatePanel).toHaveBeenCalledWith(panels[1]);
    expect(onDeletePanel).toHaveBeenCalledWith(panels[1]);
  });

  it('disables Duplicate panel buttons with cap tooltip once the dashboard reaches 100 panels', async () => {
    const panels: DashboardPanel[] = Array.from({ length: 100 }, (_, idx) => ({
      id: `p-${idx}`,
      type: 'stat',
      title: `Panel ${idx}`,
      grid_pos: { x: (idx % 4) * 6, y: Math.floor(idx / 4) * 4, w: 6, h: 4 },
      targets: [{ ref_id: 'A', kind: 'metrics', expr: 'up' }],
    }));

    const { unmount } = render(
      <DashboardBuilderGrid
        panels={panels}
        context={sampleContext}
        onLayoutChange={vi.fn()}
        onEditPanel={vi.fn()}
        onDuplicatePanel={vi.fn()}
        onDeletePanel={vi.fn()}
        onToggleRowCollapse={vi.fn()}
        onRenameRow={vi.fn()}
        onDeleteRow={vi.fn()}
      />,
    );

    const dupBtn = screen.getByRole('button', { name: 'Duplicate p-0' });
    expect(dupBtn).toBeDisabled();
    expect(dupBtn).toHaveAttribute('title', 'Maximum of 100 panels reached');
    unmount();

    // Also verify the real DashboardPanelCard IconButton honors duplicateDisabled and cap title.
    const { DashboardPanelCard: RealDashboardPanelCard } =
      await vi.importActual<typeof import('../DashboardPanelCard')>('../DashboardPanelCard');
    render(
      <RealDashboardPanelCard
        panel={panels[0]}
        context={sampleContext}
        editMode
        duplicateDisabled
        onDuplicatePanel={vi.fn()}
      />,
    );
    const realDupBtn = screen.getByRole('button', { name: 'Duplicate panel' });
    expect(realDupBtn).toBeDisabled();
    expect(realDupBtn).toHaveAttribute('title', 'Maximum of 100 panels reached');
  });
});

describe('PanelEditorModal', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('debounces query edits by 350ms while updating visual edits immediately in live preview', () => {
    vi.useFakeTimers();

    const panel: DashboardPanel = {
      id: 'p-1',
      type: 'timeseries',
      title: 'CPU Load',
      grid_pos: { x: 0, y: 0, w: 12, h: 8 },
      targets: [
        {
          ref_id: 'A',
          kind: 'metrics',
          expr: 'theia_device_cpu_utilization_percent',
        },
      ],
    };

    render(
      <PanelEditorModal
        open={true}
        panel={panel}
        panelContext={sampleContext}
        onClose={vi.fn()}
        onApply={vi.fn()}
      />,
    );

    const getPreview = () => screen.getByTestId('mock-panel-card-p-1');
    expect(getPreview()).toHaveAttribute('data-expr', 'theia_device_cpu_utilization_percent');

    // Query edit in Visual mode (Metric Name) is debounced by 350ms.
    const metricInput = screen.getByDisplayValue('theia_device_cpu_utilization_percent');
    fireEvent.change(metricInput, {
      target: { value: 'theia_device_memory_utilization_percent' },
    });
    expect(getPreview()).toHaveAttribute('data-expr', 'theia_device_cpu_utilization_percent');

    act(() => {
      vi.advanceTimersByTime(349);
    });
    expect(getPreview()).toHaveAttribute('data-expr', 'theia_device_cpu_utilization_percent');

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(getPreview()).toHaveAttribute('data-expr', 'theia_device_memory_utilization_percent');

    // Visual-only edits update live preview synchronously without waiting 350ms.
    fireEvent.click(screen.getByRole('tab', { name: 'Visualization' }));
    const titleInput = screen.getByDisplayValue('CPU Load');
    fireEvent.change(titleInput, { target: { value: 'Memory Load' } });
    expect(getPreview()).toHaveAttribute('data-title', 'Memory Load');
    expect(getPreview()).toHaveAttribute('data-expr', 'theia_device_memory_utilization_percent');

    const unitField = screen.getAllByText('Unit')[0].closest('div')!;
    const unitSelect = unitField.querySelector('select')!;
    fireEvent.change(unitSelect, { target: { value: 'percent' } });
    expect(getPreview()).toHaveAttribute('data-unit', 'percent');

    // Collapsible preview toggle.
    fireEvent.click(screen.getByRole('button', { name: 'Hide Preview' }));
    expect(screen.queryByTestId('panel-editor-live-preview')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Show Preview' }));
    expect(screen.getByTestId('panel-editor-live-preview')).toBeInTheDocument();
  });

  it('syncs Visual <-> Raw PromQL and warns non-destructively on unparseable expressions', () => {
    const complexExpr =
      'histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket[$__rate_interval])))';
    const panel: DashboardPanel = {
      id: 'p-prom',
      type: 'timeseries',
      title: 'Latency P95',
      grid_pos: { x: 0, y: 0, w: 12, h: 8 },
      targets: [{ ref_id: 'A', kind: 'metrics', expr: complexExpr }],
    };

    const onApply = vi.fn();
    render(
      <PanelEditorModal
        open={true}
        panel={panel}
        panelContext={sampleContext}
        variables={[{ name: 'device', type: 'topology', topology_source: 'device' }]}
        onClose={vi.fn()}
        onApply={onApply}
      />,
    );

    // Unparseable expression opens in Raw mode with intact text.
    expect(screen.getByDisplayValue(complexExpr)).toBeInTheDocument();

    // Switching to Visual shows non-destructive warning without clobbering raw PromQL.
    fireEvent.click(screen.getByRole('button', { name: 'Visual' }));
    expect(screen.getByText('Expression cannot be edited in Visual mode')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Edit in Raw Mode' }));
    expect(screen.getByDisplayValue(complexExpr)).toBeInTheDocument();

    // Replacing with a simple expression enables Visual <-> Raw round-trip sync.
    const rawTextarea = screen.getByDisplayValue(complexExpr);
    fireEvent.change(rawTextarea, {
      target: { value: 'theia_device_cpu_utilization_percent{device_id="$device"}' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Visual' }));
    expect(screen.getByDisplayValue('theia_device_cpu_utilization_percent')).toBeInTheDocument();
    fireEvent.change(screen.getByDisplayValue('theia_device_cpu_utilization_percent'), {
      target: { value: 'theia_device_voltage_volts' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Raw' }));
    expect(
      screen.getByDisplayValue('theia_device_voltage_volts{device_id="$device"}'),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Apply Panel' }));
    expect(onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        targets: [
          expect.objectContaining({ expr: 'theia_device_voltage_volts{device_id="$device"}' }),
        ],
      }),
    );
  });

  it('gates theia_backend log sources behind canReadSystemMetrics and toggles Structured/Raw Logs mode', () => {
    const logsPanel: DashboardPanel = {
      id: 'p-logs',
      type: 'logs',
      title: 'Syslog Stream',
      grid_pos: { x: 0, y: 0, w: 24, h: 10 },
      targets: [
        {
          ref_id: 'A',
          kind: 'logs',
          format: 'logs',
          log_query: { mode: 'stream', source_type: 'syslog', limit: 100 },
        },
      ],
    };

    const { rerender } = render(
      <PanelEditorModal
        open={true}
        panel={logsPanel}
        panelContext={sampleContext}
        canReadSystemMetrics={false}
        onClose={vi.fn()}
        onApply={vi.fn()}
      />,
    );

    expect(screen.queryByRole('option', { name: 'Theia Backend' })).not.toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'All Sources' })).not.toBeInTheDocument();

    rerender(
      <PanelEditorModal
        open={true}
        panel={logsPanel}
        panelContext={sampleContext}
        canReadSystemMetrics={true}
        onClose={vi.fn()}
        onApply={vi.fn()}
      />,
    );

    expect(screen.getByRole('option', { name: 'Theia Backend' })).toBeInTheDocument();
    fireEvent.change(screen.getByDisplayValue('Device Syslog'), {
      target: { value: 'theia_backend' },
    });

    // Switch to Raw LogsQL and back to Structured.
    fireEvent.click(screen.getByRole('button', { name: 'Raw' }));
    expect(screen.getByText('Raw LogsQL Expression')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Structured' }));
    expect(screen.getByText('Log Query Mode')).toBeInTheDocument();
  });

  it('renders visualization controls across panel types and configures thresholds, mappings, overrides, transforms, and Apply validation', () => {
    const panel: DashboardPanel = {
      id: 'p-cfg',
      type: 'timeseries',
      title: 'Interface Traffic',
      grid_pos: { x: 0, y: 0, w: 12, h: 8 },
      targets: [{ ref_id: 'A', kind: 'metrics', expr: 'theia_interface_rx_bytes_total' }],
    };

    const onApply = vi.fn();
    render(
      <PanelEditorModal
        open={true}
        panel={panel}
        panelContext={sampleContext}
        onClose={vi.fn()}
        onApply={onApply}
      />,
    );

    // Visualization controls across panel types.
    fireEvent.click(screen.getByRole('tab', { name: 'Visualization' }));
    expect(screen.getByText('Left Y-Axis')).toBeInTheDocument();
    expect(screen.getByText('Right Y-Axis')).toBeInTheDocument();

    const typeSelect = screen.getByDisplayValue('Time Series');
    fireEvent.change(typeSelect, { target: { value: 'stat' } });
    expect(screen.getByText('Graph Mode')).toBeInTheDocument();

    fireEvent.change(typeSelect, { target: { value: 'bargauge' } });
    expect(screen.getByText('Bar Orientation')).toBeInTheDocument();

    fireEvent.change(typeSelect, { target: { value: 'state-timeline' } });
    expect(screen.getByText('Merge adjacent equal values')).toBeInTheDocument();

    fireEvent.change(typeSelect, { target: { value: 'heatmap' } });
    expect(screen.getByText('Heatmap Scale')).toBeInTheDocument();

    fireEvent.change(typeSelect, { target: { value: 'logs' } });
    expect(screen.getByText('Logs Display Options')).toBeInTheDocument();

    fireEvent.change(typeSelect, { target: { value: 'table' } });
    expect(screen.getByText('Value Reduce Calculation')).toBeInTheDocument();

    fireEvent.change(typeSelect, { target: { value: 'timeseries' } });

    // Thresholds & Value Mappings.
    fireEvent.click(screen.getByRole('tab', { name: /Thresholds & Mappings/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Add Step' }));
    fireEvent.change(screen.getByLabelText('Threshold step 2 value'), { target: { value: '85' } });
    fireEvent.change(screen.getByLabelText('Threshold step 2 color'), {
      target: { value: 'critical' },
    });

    fireEvent.click(screen.getByRole('button', { name: 'Add Mapping' }));
    fireEvent.change(screen.getByPlaceholderText('1 or > 0'), { target: { value: '1' } });
    fireEvent.change(screen.getByPlaceholderText('UP'), { target: { value: 'Online' } });

    // Overrides & Transforms.
    fireEvent.click(screen.getByRole('tab', { name: /Overrides & Transforms/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Add Override' }));
    fireEvent.change(screen.getByPlaceholderText('tx_bps'), { target: { value: 'tx_bytes' } });
    fireEvent.change(screen.getByPlaceholderText('Custom label'), { target: { value: 'Egress' } });

    fireEvent.change(screen.getByLabelText('Transformation type to add'), {
      target: { value: 'limit' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Add Transform' }));
    fireEvent.change(screen.getByPlaceholderText('20'), { target: { value: '10' } });

    // Apply validation: blank title disables Apply Panel.
    fireEvent.click(screen.getByRole('tab', { name: 'Visualization' }));
    const titleInput = screen.getByDisplayValue('Interface Traffic');
    fireEvent.change(titleInput, { target: { value: '   ' } });
    expect(screen.getByRole('button', { name: 'Apply Panel' })).toBeDisabled();
    expect(screen.getByText('Panel title is required.')).toBeInTheDocument();

    fireEvent.change(titleInput, { target: { value: 'Validated Traffic' } });

    // Empty query disables Apply Panel.
    fireEvent.click(screen.getByRole('tab', { name: /Query/ }));
    const metricInput = screen.getByDisplayValue('theia_interface_rx_bytes_total');
    fireEvent.change(metricInput, { target: { value: '' } });
    expect(screen.getByRole('button', { name: 'Apply Panel' })).toBeDisabled();
    expect(screen.getByText('At least one valid target query is required.')).toBeInTheDocument();

    // Restoring valid query allows Apply Panel and emits full config.
    fireEvent.change(metricInput, { target: { value: 'theia_interface_rx_bytes_total' } });
    fireEvent.click(screen.getByRole('button', { name: 'Apply Panel' }));

    expect(onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        title: 'Validated Traffic',
        overrides: [
          expect.objectContaining({
            matcher: { id: 'byName', value: 'tx_bytes' },
            title: 'Egress',
          }),
        ],
        options: expect.objectContaining({
          thresholds: expect.objectContaining({
            steps: [
              { value: null, color: 'ok' },
              { value: 85, color: 'critical' },
            ],
          }),
          value_mappings: [expect.objectContaining({ type: 'value', match: '1', text: 'Online' })],
          transformations: [{ id: 'limit', options: { limitField: 10 } }],
        }),
      }),
    );
  });

  it('enforces backend schema parity (reduce_calc allowlist, decimals 0..6, integer clamping, every-target/override/min-max validation)', () => {
    const panel: DashboardPanel = {
      id: 'p-schema',
      type: 'stat',
      title: 'Schema Parity',
      grid_pos: { x: 0, y: 0, w: 6, h: 4 },
      targets: [{ ref_id: 'A', kind: 'metrics', expr: 'up' }],
    };

    const onApply = vi.fn();
    render(
      <PanelEditorModal
        open={true}
        panel={panel}
        panelContext={sampleContext}
        onClose={vi.fn()}
        onApply={onApply}
      />,
    );

    // Adding an empty target B must block Apply Panel (every target must be valid).
    fireEvent.click(screen.getByRole('button', { name: 'Add Target' }));
    expect(screen.getByRole('button', { name: 'Apply Panel' })).toBeDisabled();
    expect(screen.getByText('Target B requires a non-empty query.')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Remove target B' }));
    expect(screen.getByRole('button', { name: 'Apply Panel' })).not.toBeDisabled();

    // Check REDUCE_CALCS matches backend allowlist strictly.
    fireEvent.click(screen.getByRole('tab', { name: 'Visualization' }));
    const reduceSelect = screen.getByDisplayValue('Last (non-null)') as HTMLSelectElement;
    const reduceValues = Array.from(reduceSelect.options).map((o) => o.value);
    expect(reduceValues).toEqual(['lastNotNull', 'firstNotNull', 'mean', 'max', 'min', 'sum']);
    fireEvent.change(reduceSelect, { target: { value: 'firstNotNull' } });

    // Decimals clamped to integer 0..6 with max=6.
    const decimalsField = screen.getByText('Decimals').closest('div')!;
    const decimalsInput = decimalsField.querySelector('input') as HTMLInputElement;
    expect(decimalsInput.max).toBe('6');
    fireEvent.change(decimalsInput, { target: { value: '8.7' } });
    expect(decimalsInput.value).toBe('6');

    // Min > Max blocks Apply Panel.
    const minInput = screen
      .getByText('Min', { selector: 'label' })
      .closest('div')!
      .querySelector('input')!;
    const maxInput = screen
      .getByText('Max', { selector: 'label' })
      .closest('div')!
      .querySelector('input')!;
    fireEvent.change(minInput, { target: { value: '100' } });
    fireEvent.change(maxInput, { target: { value: '50' } });
    expect(screen.getByRole('button', { name: 'Apply Panel' })).toBeDisabled();
    expect(screen.getByText('Panel Min must be less than or equal to Max.')).toBeInTheDocument();
    fireEvent.change(maxInput, { target: { value: '200' } });
    expect(screen.getByRole('button', { name: 'Apply Panel' })).not.toBeDisabled();

    // Empty override matcher value blocks Apply Panel; override decimals clamps to 0..6.
    fireEvent.click(screen.getByRole('tab', { name: /Overrides & Transforms/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Add Override' }));
    expect(screen.getByRole('button', { name: 'Apply Panel' })).toBeDisabled();
    expect(screen.getByText('Override #1 requires a matcher value.')).toBeInTheDocument();
    fireEvent.change(screen.getByPlaceholderText('tx_bps'), { target: { value: 'rx_bps' } });
    const ovDecimalsInput = screen
      .getByText('Decimals')
      .closest('div')!
      .querySelector('input') as HTMLInputElement;
    expect(ovDecimalsInput.max).toBe('6');
    fireEvent.change(ovDecimalsInput, { target: { value: '9' } });
    expect(ovDecimalsInput.value).toBe('6');

    fireEvent.click(screen.getByRole('button', { name: 'Apply Panel' }));
    expect(onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        options: expect.objectContaining({
          reduce_calc: 'firstNotNull',
          decimals: 6,
          min: 100,
          max: 200,
        }),
        overrides: [
          expect.objectContaining({
            matcher: { id: 'byName', value: 'rx_bps' },
            decimals: 6,
          }),
        ],
      }),
    );
  });

  it('keeps Visual PromQL filter rows, Scale Multiplier, pre-metric rate/aggregation, comma lists, and organize inputs editable', () => {
    const panel: DashboardPanel = {
      id: 'p-controlled',
      type: 'timeseries',
      title: 'Controlled Inputs',
      grid_pos: { x: 0, y: 0, w: 12, h: 8 },
      targets: [{ ref_id: 'A', kind: 'metrics', expr: '' }],
    };

    const onApply = vi.fn();
    render(
      <PanelEditorModal
        open={true}
        panel={panel}
        panelContext={sampleContext}
        onClose={vi.fn()}
        onApply={onApply}
      />,
    );

    // Selecting Rate Function and Aggregation BEFORE entering a metric must not snap back.
    const rateSelect = screen
      .getByText('Rate Function')
      .closest('div')!
      .querySelector('select') as HTMLSelectElement;
    const aggSelect = screen
      .getByText('Aggregation')
      .closest('div')!
      .querySelector('select') as HTMLSelectElement;
    fireEvent.change(rateSelect, { target: { value: 'rate' } });
    fireEvent.change(aggSelect, { target: { value: 'sum' } });
    expect(rateSelect.value).toBe('rate');
    expect(aggSelect.value).toBe('sum');

    // Group By Labels preserves trailing comma mid-keystroke.
    const groupByInput = screen.getByPlaceholderText('hostname, if_name') as HTMLInputElement;
    fireEvent.change(groupByInput, { target: { value: 'hostname, ' } });
    expect(groupByInput.value).toBe('hostname, ');
    fireEvent.change(groupByInput, { target: { value: 'hostname, if_name' } });
    expect(groupByInput.value).toBe('hostname, if_name');

    // Scale Multiplier allows typing '1' -> '10' -> '1.5' without erasing '1'.
    const scaleInput = screen.getByPlaceholderText('1') as HTMLInputElement;
    fireEvent.change(scaleInput, { target: { value: '1' } });
    expect(scaleInput.value).toBe('1');
    fireEvent.change(scaleInput, { target: { value: '10' } });
    expect(scaleInput.value).toBe('10');

    // Add Filter adds an editable blank row; clearing label keeps row editable.
    fireEvent.click(screen.getByRole('button', { name: 'Add Filter' }));
    const labelInput = screen.getByLabelText('Label name') as HTMLInputElement;
    const valInput = screen.getByLabelText('Label value') as HTMLInputElement;
    expect(labelInput).toBeInTheDocument();
    fireEvent.change(labelInput, { target: { value: 'device_id' } });
    fireEvent.change(valInput, { target: { value: '$device' } });
    fireEvent.change(labelInput, { target: { value: '' } });
    expect(screen.getByLabelText('Label name')).toBeInTheDocument();
    fireEvent.change(labelInput, { target: { value: 'device_id' } });

    // Enter metric name and verify built PromQL includes all visual selections.
    fireEvent.change(screen.getByPlaceholderText('theia_device_cpu_utilization_percent'), {
      target: { value: 'theia_interface_rx_bytes_total' },
    });

    // Add a Logs target and verify Topics preserves trailing comma mid-keystroke.
    fireEvent.click(screen.getByRole('button', { name: 'Add Target' }));
    fireEvent.change(screen.getByLabelText('Target B kind'), { target: { value: 'logs' } });
    const topicsInput = screen.getByPlaceholderText('system, interface, bgp') as HTMLInputElement;
    fireEvent.change(topicsInput, { target: { value: 'system, ' } });
    expect(topicsInput.value).toBe('system, ');
    fireEvent.change(topicsInput, { target: { value: 'system, bgp' } });

    // Organize transform preserves partial typing in Exclude, Rename (old=new), and Column Order.
    fireEvent.click(screen.getByRole('tab', { name: /Overrides & Transforms/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Add Transform' }));

    const excludeInput = screen.getByPlaceholderText('instance, job') as HTMLInputElement;
    fireEvent.change(excludeInput, { target: { value: 'instance, ' } });
    expect(excludeInput.value).toBe('instance, ');
    fireEvent.change(excludeInput, { target: { value: 'instance, job' } });

    const renameInput = screen.getByPlaceholderText(
      'hostname=Device, Value=CPU',
    ) as HTMLInputElement;
    fireEvent.change(renameInput, { target: { value: 'hostname' } });
    expect(renameInput.value).toBe('hostname');
    fireEvent.change(renameInput, { target: { value: 'hostname=Device, Value=CPU' } });

    const orderInput = screen.getByPlaceholderText('hostname=0, Value=1') as HTMLInputElement;
    fireEvent.change(orderInput, { target: { value: 'hostname' } });
    expect(orderInput.value).toBe('hostname');
    fireEvent.change(orderInput, { target: { value: 'hostname=0, Value=1' } });

    fireEvent.click(screen.getByRole('button', { name: 'Apply Panel' }));
    expect(onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        targets: [
          expect.objectContaining({
            ref_id: 'A',
            expr: 'sum by (hostname, if_name)(rate(theia_interface_rx_bytes_total{device_id="$device"}[5m])) * 10',
          }),
          expect.objectContaining({
            ref_id: 'B',
            kind: 'logs',
            log_query: expect.objectContaining({ topics: ['system', 'bgp'] }),
          }),
        ],
        options: expect.objectContaining({
          transformations: [
            {
              id: 'organize',
              options: {
                excludeByName: { instance: true, job: true },
                renameByName: { hostname: 'Device', Value: 'CPU' },
                indexByName: { hostname: 0, Value: 1 },
              },
            },
          ],
        }),
      }),
    );
  });

  it('keeps Visual Builder mounted on transient invalid metric typos or negative Scale Multiplier, clears Logs topics across Structured -> Raw -> Structured, and validates state-timeline row_height', () => {
    const panel: DashboardPanel = {
      id: 'p-regressions',
      type: 'state-timeline',
      title: 'Regression Checks',
      grid_pos: { x: 0, y: 0, w: 12, h: 8 },
      targets: [
        { ref_id: 'A', kind: 'metrics', expr: 'theia_device_up' },
        {
          ref_id: 'B',
          kind: 'logs',
          log_query: { mode: 'stream', source_type: 'syslog', topics: ['system', 'bgp'] },
        },
      ],
    };

    const onApply = vi.fn();
    render(
      <PanelEditorModal
        open={true}
        panel={panel}
        panelContext={sampleContext}
        onClose={vi.fn()}
        onApply={onApply}
      />,
    );

    // 1. Typing a transient invalid metric name ('theia-') and negative Scale Multiplier ('-1')
    // must NOT unmount the Visual Builder mid-keystroke.
    const metricInput = screen.getByDisplayValue('theia_device_up') as HTMLInputElement;
    fireEvent.change(metricInput, { target: { value: 'theia-' } });
    expect(
      screen.queryByText('Expression cannot be edited in Visual mode'),
    ).not.toBeInTheDocument();
    expect(screen.getByDisplayValue('theia-')).toBeInTheDocument();

    fireEvent.change(metricInput, { target: { value: 'theia_interface_tx_bytes_total' } });
    const scaleInput = screen.getByPlaceholderText('1') as HTMLInputElement;
    fireEvent.change(scaleInput, { target: { value: '-1' } });
    expect(
      screen.queryByText('Expression cannot be edited in Visual mode'),
    ).not.toBeInTheDocument();
    expect(scaleInput.value).toBe('-1');

    // 2. Logs target Structured -> Raw -> Structured must clear stale topics draft.
    expect(screen.getByDisplayValue('system, bgp')).toBeInTheDocument();
    const rawButtons = screen.getAllByRole('button', { name: 'Raw' });
    fireEvent.click(rawButtons[1]);
    fireEvent.click(screen.getByRole('button', { name: 'Structured' }));
    const topicsInput = screen.getByPlaceholderText('system, interface, bgp') as HTMLInputElement;
    expect(topicsInput.value).toBe('');

    // 3. State Timeline row_height outside 0.1..1.0 must disable Apply Panel.
    fireEvent.click(screen.getByRole('tab', { name: 'Visualization' }));
    const rowHeightInput = screen.getByPlaceholderText('0.8') as HTMLInputElement;
    fireEvent.change(rowHeightInput, { target: { value: '0' } });
    expect(screen.getByRole('button', { name: 'Apply Panel' })).toBeDisabled();
    expect(screen.getByText('Row height must be between 0.1 and 1.0.')).toBeInTheDocument();

    fireEvent.change(rowHeightInput, { target: { value: '2' } });
    expect(screen.getByRole('button', { name: 'Apply Panel' })).toBeDisabled();
    expect(screen.getByText('Row height must be between 0.1 and 1.0.')).toBeInTheDocument();

    fireEvent.change(rowHeightInput, { target: { value: '0.75' } });
    expect(screen.getByRole('button', { name: 'Apply Panel' })).not.toBeDisabled();

    fireEvent.click(screen.getByRole('button', { name: 'Apply Panel' }));
    expect(onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        targets: [
          expect.objectContaining({
            ref_id: 'A',
            expr: 'theia_interface_tx_bytes_total * -1',
          }),
          expect.objectContaining({
            ref_id: 'B',
            kind: 'logs',
            log_query: expect.objectContaining({ topics: undefined }),
          }),
        ],
        options: expect.objectContaining({ row_height: 0.75 }),
      }),
    );
  });
});

describe('VariablesEditorDrawer', () => {
  it('supports add/edit/reorder/delete across all 5 variable types and validates names', () => {
    const initial: DashboardVariable[] = [
      {
        name: 'device',
        label: 'Device',
        type: 'topology',
        topology_source: 'device',
        include_all: true,
        default_value: '__all__',
      },
    ];
    const onApply = vi.fn();

    render(
      <VariablesEditorDrawer
        open={true}
        variables={initial}
        datasources={sampleDatasources}
        onClose={vi.fn()}
        onApply={onApply}
      />,
    );

    const drawer = screen.getByTestId('variables-editor-drawer');

    // Validation: invalid identifier & duplicate name.
    fireEvent.click(within(drawer).getByRole('button', { name: 'Add Variable' }));
    fireEvent.change(within(drawer).getByLabelText(/Variable Name/), {
      target: { value: '123-bad' },
    });
    fireEvent.click(within(drawer).getByRole('button', { name: 'Add Variable' }));
    expect(
      within(drawer).getByText(/Name must start with a letter or underscore/),
    ).toBeInTheDocument();

    fireEvent.change(within(drawer).getByLabelText(/Variable Name/), {
      target: { value: 'device' },
    });
    fireEvent.click(within(drawer).getByRole('button', { name: 'Add Variable' }));
    expect(within(drawer).getByText('Variable "$device" already exists.')).toBeInTheDocument();

    // Add query variable (also tests empty query validation).
    fireEvent.change(within(drawer).getByLabelText(/Variable Name/), {
      target: { value: 'if_name' },
    });
    fireEvent.change(within(drawer).getByLabelText('Type'), { target: { value: 'query' } });
    fireEvent.click(within(drawer).getByRole('button', { name: 'Add Variable' }));
    expect(
      within(drawer).getByText('Query expression is required for query variables.'),
    ).toBeInTheDocument();
    fireEvent.change(within(drawer).getByLabelText(/^Query/), {
      target: { value: 'label_values(theia_interface_rx_bytes_total, if_name)' },
    });
    fireEvent.click(within(drawer).getByRole('button', { name: 'Add Variable' }));

    // Add datasource variable.
    fireEvent.click(within(drawer).getByRole('button', { name: 'Add Variable' }));
    fireEvent.change(within(drawer).getByLabelText(/Variable Name/), {
      target: { value: 'ds' },
    });
    fireEvent.change(within(drawer).getByLabelText('Type'), { target: { value: 'datasource' } });
    fireEvent.click(within(drawer).getByRole('button', { name: 'Add Variable' }));

    // Add custom variable.
    fireEvent.click(within(drawer).getByRole('button', { name: 'Add Variable' }));
    fireEvent.change(within(drawer).getByLabelText(/Variable Name/), {
      target: { value: 'env' },
    });
    fireEvent.change(within(drawer).getByLabelText('Type'), { target: { value: 'custom' } });
    fireEvent.change(within(drawer).getByLabelText('Option 1 label'), {
      target: { value: 'Prod' },
    });
    fireEvent.change(within(drawer).getByLabelText('Option 1 value'), {
      target: { value: 'prod' },
    });
    fireEvent.click(within(drawer).getByRole('button', { name: 'Add Variable' }));

    // Add textbox variable (no multi / include_all checkboxes).
    fireEvent.click(within(drawer).getByRole('button', { name: 'Add Variable' }));
    fireEvent.change(within(drawer).getByLabelText(/Variable Name/), {
      target: { value: 'search' },
    });
    fireEvent.change(within(drawer).getByLabelText('Type'), { target: { value: 'textbox' } });
    expect(within(drawer).queryByText('Include All option')).not.toBeInTheDocument();
    fireEvent.click(within(drawer).getByRole('button', { name: 'Add Variable' }));

    // Edit topology variable label.
    fireEvent.click(within(drawer).getByRole('button', { name: 'Edit device' }));
    fireEvent.change(within(drawer).getByLabelText('Label'), {
      target: { value: 'Core Device' },
    });
    fireEvent.click(within(drawer).getByRole('button', { name: 'Update Variable' }));

    // Reorder: move if_name up above device.
    fireEvent.click(within(drawer).getByRole('button', { name: 'Move if_name up' }));

    // Delete textbox variable.
    fireEvent.click(within(drawer).getByRole('button', { name: 'Delete search' }));

    // Apply emits final ordered array.
    fireEvent.click(within(drawer).getByRole('button', { name: 'Apply Variables' }));
    expect(onApply).toHaveBeenCalledTimes(1);
    const result = onApply.mock.calls[0][0] as DashboardVariable[];
    expect(result.map((v) => v.name)).toEqual(['if_name', 'device', 'ds', 'env']);
    expect(result[1].label).toBe('Core Device');
    expect(result[0].type).toBe('query');
    expect(result[2].type).toBe('datasource');
    expect(result[3]).toMatchObject({
      type: 'custom',
      options: [{ label: 'Prod', value: 'prod' }],
    });
  });
});

describe('DashboardSettingsModal', () => {
  const baseValue: DashboardSettingsDraft = {
    title: 'Core NOC',
    description: 'Backbone metrics',
    folder: 'Operations',
    tags: ['noc', 'core'],
    uid: 'core-noc',
    time_range_from: 'now-1h',
    refresh: '30s',
    timezone: 'browser',
  };

  it('allows UID editing and validates reserved UIDs on new drafts', () => {
    const onApply = vi.fn();

    render(
      <DashboardSettingsModal
        open={true}
        isNewDraft={true}
        canReadSystemMetrics={true}
        value={{ ...baseValue, uid: '' }}
        onClose={vi.fn()}
        onApply={onApply}
      />,
    );

    const uidInput = screen.getByLabelText('UID');
    expect(uidInput).not.toBeDisabled();
    expect(uidInput).not.toHaveAttribute('readonly');

    fireEvent.change(uidInput, { target: { value: 'builtin-clash' } });
    fireEvent.click(screen.getByRole('button', { name: 'Apply Settings' }));
    expect(
      screen.getByText('UID cannot be "import", "presets", or start with "builtin-".'),
    ).toBeInTheDocument();
    expect(onApply).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText(/^Title/), { target: { value: '  Edge Fleet  ' } });
    fireEvent.change(screen.getByLabelText('Folder'), { target: { value: '  Edge  ' } });
    fireEvent.change(screen.getByLabelText('Tags'), {
      target: { value: 'mikrotik, core, mikrotik,  ' },
    });
    fireEvent.change(uidInput, { target: { value: 'edge-fleet' } });
    fireEvent.change(screen.getByLabelText('Required Permission'), {
      target: { value: 'monitoring:system:read' },
    });
    fireEvent.change(screen.getByLabelText('Default Range'), { target: { value: 'now-6h' } });
    fireEvent.change(screen.getByLabelText('Auto Refresh'), { target: { value: '1m' } });
    fireEvent.change(screen.getByLabelText('Timezone'), { target: { value: 'utc' } });

    fireEvent.click(screen.getByRole('button', { name: 'Apply Settings' }));
    expect(onApply).toHaveBeenCalledWith({
      title: 'Edge Fleet',
      description: 'Backbone metrics',
      folder: 'Edge',
      tags: ['mikrotik', 'core'],
      uid: 'edge-fleet',
      required_permission: 'monitoring:system:read',
      time_range_from: 'now-6h',
      refresh: '1m',
      timezone: 'utc',
    });
  });

  it('keeps UID read-only on saved dashboards and hides required_permission without system access', () => {
    const onApply = vi.fn();

    render(
      <DashboardSettingsModal
        open={true}
        isNewDraft={false}
        canReadSystemMetrics={false}
        value={baseValue}
        onClose={vi.fn()}
        onApply={onApply}
      />,
    );

    const uidInput = screen.getByLabelText('UID');
    expect(uidInput).toBeDisabled();
    expect(uidInput).toHaveAttribute('readonly');
    expect(screen.queryByLabelText('Required Permission')).not.toBeInTheDocument();

    fireEvent.change(screen.getByLabelText(/^Title/), { target: { value: 'Renamed NOC' } });
    fireEvent.click(screen.getByRole('button', { name: 'Apply Settings' }));
    expect(onApply).toHaveBeenCalledWith({
      title: 'Renamed NOC',
      description: 'Backbone metrics',
      folder: 'Operations',
      tags: ['noc', 'core'],
      uid: 'core-noc',
      time_range_from: 'now-1h',
      refresh: '30s',
      timezone: 'browser',
    });
  });
});

describe('DashboardImportModal', () => {
  beforeEach(() => {
    mockPreviewImport.mockReset();
    mockCommitImport.mockReset();
  });

  it('validates invalid JSON client-side and accepts file uploads', async () => {
    const { container } = render(
      <DashboardImportModal open={true} onClose={vi.fn()} onImported={vi.fn()} />,
    );

    const textarea = screen.getByLabelText('Dashboard JSON');
    fireEvent.change(textarea, { target: { value: '{not valid json' } });
    fireEvent.click(screen.getByRole('button', { name: 'Preview Import' }));
    expect(await screen.findByText(/Invalid JSON:/)).toBeInTheDocument();
    expect(mockPreviewImport).not.toHaveBeenCalled();

    // File input upload populates JSON textarea and shows filename.
    const fileInput = container.querySelector('input[type="file"]') as HTMLInputElement;
    const payload = { title: 'Uploaded Dashboard', schemaVersion: 42, panels: [] };
    const file = new File([JSON.stringify(payload)], 'router-noc.json', {
      type: 'application/json',
    });
    if (typeof file.text !== 'function') {
      Object.defineProperty(file, 'text', { value: async () => JSON.stringify(payload) });
    }
    fireEvent.change(fileInput, { target: { files: [file] } });

    await waitFor(() => {
      expect(screen.getByText('router-noc.json')).toBeInTheDocument();
      expect(textarea).toHaveValue(JSON.stringify(payload));
    });
  });

  it('previews Grafana v42 badge, summary counts, itemized warnings, custom overwrite conflict, and commits import', async () => {
    const previewRes = makeImportResult({
      uid_conflict: true,
      existing_dashboard_is_builtin: false,
    });
    const commitRes = makeImportResult({ overwritten: true });
    mockPreviewImport.mockResolvedValueOnce(previewRes);
    mockCommitImport.mockResolvedValueOnce(commitRes);

    const onImported = vi.fn();
    render(<DashboardImportModal open={true} onClose={vi.fn()} onImported={onImported} />);

    fireEvent.change(screen.getByLabelText('Dashboard JSON'), {
      target: { value: JSON.stringify({ title: 'Router NOC', schemaVersion: 42 }) },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Preview Import' }));

    await waitFor(() => {
      expect(screen.getByText('Grafana v42')).toBeInTheDocument();
    });

    expect(screen.getByText('5/6')).toBeInTheDocument();
    expect(screen.getByText('unsupported_panel_type')).toBeInTheDocument();
    expect(screen.getByText('Legacy Map')).toBeInTheDocument();
    expect(screen.getByText('Geomap panels are skipped during import.')).toBeInTheDocument();
    expect(screen.getByText('Existing Custom Dashboard UID Conflict')).toBeInTheDocument();

    const importBtn = screen.getByRole('button', { name: 'Import Dashboard' });
    expect(importBtn).toBeDisabled();

    fireEvent.click(screen.getByLabelText('Overwrite existing custom dashboard'));
    expect(importBtn).not.toBeDisabled();

    fireEvent.click(importBtn);
    await waitFor(() => {
      expect(mockCommitImport).toHaveBeenCalledWith(
        {
          format: 'auto',
          payload: { title: 'Router NOC', schemaVersion: 42 },
          title: 'Router NOC',
          folder: 'Custom',
          uid: 'grafana-router-noc',
          overwrite: true,
        },
        expect.objectContaining({ signal: expect.any(AbortSignal) }),
      );
      expect(onImported).toHaveBeenCalledWith(commitRes);
    });
  });

  it('blocks import on built-in UID conflict until the UID is changed', async () => {
    mockPreviewImport.mockResolvedValueOnce(
      makeImportResult({
        uid_conflict: true,
        existing_dashboard_is_builtin: true,
        dashboard: makeImportedDashboard({ uid: 'builtin-fleet-overview' }),
      }),
    );

    render(<DashboardImportModal open={true} onClose={vi.fn()} onImported={vi.fn()} />);

    fireEvent.change(screen.getByLabelText('Dashboard JSON'), {
      target: { value: JSON.stringify({ title: 'Clashing Builtin', schemaVersion: 42 }) },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Preview Import' }));

    await waitFor(() => {
      expect(screen.getByText('Built-in Dashboard UID Conflict')).toBeInTheDocument();
    });

    const importBtn = screen.getByRole('button', { name: 'Import Dashboard' });
    expect(importBtn).toBeDisabled();
    expect(screen.queryByLabelText('Overwrite existing custom dashboard')).not.toBeInTheDocument();

    // Clearing UID to empty string must NOT clear the conflict guard or re-enable import.
    fireEvent.change(screen.getByLabelText('UID'), { target: { value: '' } });
    expect(screen.getByText('Built-in Dashboard UID Conflict')).toBeInTheDocument();
    expect(importBtn).toBeDisabled();

    // Changing UID away from the conflicting built-in UID re-enables import.
    fireEvent.change(screen.getByLabelText('UID'), {
      target: { value: 'custom-fleet-copy' },
    });
    expect(importBtn).not.toBeDisabled();
  });
});
