/**
 * Provides typed API helpers and canonical Milestone 4 contracts for Monitoring
 * Dashboards CRUD, built-in presets listing, and dashboard cloning.
 */
import { requestJSON, requestJSONWithBody, type TransportRequestOptions } from './transport';

export type DashboardPanelType =
  | 'timeseries'
  | 'stat'
  | 'gauge'
  | 'state-timeline'
  | 'table'
  | 'heatmap'
  | 'barchart'
  | 'bargauge'
  | 'logs'
  | 'row';

export type DashboardVariableType = 'query' | 'topology' | 'datasource' | 'custom' | 'textbox';
export type DashboardTopologySource = 'device' | 'area' | 'vendor' | 'map';

export interface DashboardVariableOption {
  label: string;
  value: string;
}

export interface DashboardVariable {
  name: string;
  label?: string;
  type: DashboardVariableType;
  datasource_kind?: 'metrics' | 'logs';
  datasource_uid?: string;
  query?: string;
  topology_source?: DashboardTopologySource;
  options?: DashboardVariableOption[];
  multi?: boolean;
  include_all?: boolean;
  all_value?: string;
  default_value?: string;
  hide?: boolean;
  refresh_on_time_change?: boolean;
}

export interface DashboardTimeRange {
  from: string;
  to: string;
}

export interface DashboardGridPos {
  x: number;
  y: number;
  w: number;
  h: number;
}

export type PanelLogQueryMode = 'stream' | 'histogram' | 'count' | 'top_stats';
export type PanelLogGroupBy = 'topic' | 'severity' | 'device_id' | 'vendor';

export interface PanelLogQuery {
  mode: PanelLogQueryMode;
  source_type?: 'syslog' | 'theia_backend' | 'all';
  device_id?: string;
  area_id?: string;
  vendor?: string;
  severities?: string[];
  topics?: string | string[];
  search?: string;
  include_regex?: string;
  exclude_regex?: string;
  group_by?: PanelLogGroupBy;
  step?: string;
  limit?: number;
}

export type PanelTargetFormat = 'time_series' | 'table' | 'heatmap' | 'logs';
export type PanelAxisSide = '' | 'left' | 'right';

export interface PanelTarget {
  ref_id: string;
  kind: 'metrics' | 'logs';
  expr?: string;
  instant?: boolean;
  format?: PanelTargetFormat;
  legend_format?: string;
  axis_side?: PanelAxisSide;
  unit?: string;
  hide?: boolean;
  log_query?: PanelLogQuery;
}

export interface PanelLegendOptions {
  show: boolean;
  placement?: 'bottom' | 'right';
  display_mode?: 'list' | 'table';
  calcs?: string[];
}

export interface PanelTooltipOptions {
  mode?: 'single' | 'multi' | 'none';
  sort?: 'none' | 'asc' | 'desc';
}

export interface PanelThresholdStep {
  value: number | null;
  color: string;
}

export interface PanelThresholds {
  mode?: 'absolute' | 'percentage';
  style?: 'off' | 'line' | 'area';
  steps: PanelThresholdStep[];
}

export interface PanelValueMapping {
  type: 'value' | 'range' | 'regex' | 'special';
  match?: string | number;
  from?: number | null;
  to?: number | null;
  text: string;
  color?: string;
}

export type PanelTransformationId =
  | 'seriesToRows'
  | 'organize'
  | 'sortBy'
  | 'renameByRegex'
  | 'limit';

export interface PanelTransformation {
  id: PanelTransformationId;
  options?: Record<string, unknown>;
}

export interface PanelHeatmapScale {
  scale?: 'linear' | 'exponential' | 'log';
  exponent?: number;
  steps?: number;
  cell_gap?: number;
  filter_le?: number;
  color_scheme?: string;
}

export interface PanelLogsOptions {
  show_time?: boolean;
  show_labels?: boolean;
  wrap_log_message?: boolean;
  sort_order?: 'desc' | 'asc';
  enable_details?: boolean;
  page_size?: number;
}

export interface PanelYAxisOptions {
  label?: string;
  unit?: string;
  min?: number;
  max?: number;
  decimals?: number;
}

/** Flat panel display/threshold/transformation options matching Go domain.PanelOptions. */
export interface PanelOptions {
  unit?: string;
  decimals?: number;
  min?: number;
  max?: number;
  draw_style?: 'line' | 'bars' | 'points';
  bar_alignment?: -1 | 0 | 1;
  stacking?: 'none' | 'normal' | 'percent';
  fill_opacity?: number;
  line_width?: number;
  span_nulls?: boolean;
  legend?: PanelLegendOptions;
  tooltip?: PanelTooltipOptions;
  text_mode?: 'auto' | 'value' | 'name' | 'value_and_name';
  label_field?: string;
  graph_mode?: 'none' | 'area';
  reduce_calc?: string;
  thresholds?: PanelThresholds;
  value_mappings?: PanelValueMapping[];
  transformations?: PanelTransformation[];
  bar_orientation?: 'auto' | 'horizontal' | 'vertical';
  bar_display_mode?: 'basic' | 'gradient' | 'lcd';
  show_unfilled?: boolean;
  merge_values?: boolean;
  row_height?: number;
  heatmap_scale?: PanelHeatmapScale;
  logs_options?: PanelLogsOptions;
  left_y_axis?: PanelYAxisOptions;
  right_y_axis?: PanelYAxisOptions;
}

export interface PanelFieldOverrideMatcher {
  id: 'byFrameRefID' | 'byName' | 'byRegexp';
  value: string;
}

export interface PanelFieldOverride {
  matcher: PanelFieldOverrideMatcher;
  axis_side?: PanelAxisSide;
  unit?: string;
  color?: string;
  title?: string;
  decimals?: number;
  thresholds?: PanelThresholds;
}

export interface PanelDrilldown {
  target_dashboard_uid?: string;
  target_tab?: 'dashboards' | 'logs' | 'metrics';
  params?: Record<string, string>;
}

export interface DashboardPanel {
  id: string;
  type: DashboardPanelType;
  title: string;
  description?: string;
  collapsed?: boolean;
  grid_pos: DashboardGridPos;
  datasource_uid?: string;
  targets?: PanelTarget[];
  options?: PanelOptions;
  overrides?: PanelFieldOverride[];
  drilldown?: PanelDrilldown;
}

export interface DashboardSpec {
  time_range: DashboardTimeRange;
  refresh?: string;
  timezone?: string;
  variables: DashboardVariable[];
  panels: DashboardPanel[];
}

export interface MonitoringDashboardSummary {
  id: string;
  uid: string;
  title: string;
  description: string;
  folder: string;
  tags: string[];
  is_builtin: boolean;
  builtin_version: number;
  required_permission?: string;
  schema_version: number;
  panel_count?: number;
  created_by?: string;
  created_by_username?: string;
  updated_by?: string;
  updated_by_username?: string;
  created_at: string;
  updated_at: string;
}

export interface MonitoringDashboard extends MonitoringDashboardSummary {
  spec: DashboardSpec;
}

export interface MonitoringDashboardListResponse {
  items: MonitoringDashboardSummary[];
  folders: string[];
}

export interface MonitoringDashboardPresetsResponse {
  items: MonitoringDashboardSummary[];
}

export interface ListMonitoringDashboardsParams {
  folder?: string;
  tag?: string;
  search?: string;
  builtin?: boolean;
}

export interface CreateMonitoringDashboardInput {
  uid?: string;
  title: string;
  description?: string;
  folder?: string;
  tags?: string[];
  required_permission?: string;
  schema_version?: number;
  spec: DashboardSpec;
}

export interface UpdateMonitoringDashboardInput {
  title?: string;
  description?: string;
  folder?: string;
  tags?: string[];
  required_permission?: string;
  schema_version?: number;
  spec?: DashboardSpec;
}

export interface CloneMonitoringDashboardInput {
  title?: string;
  folder?: string;
}

const DASHBOARDS_BASE_PATH = '/api/v1/monitoring/dashboards';

/** Lists monitoring dashboards filtered by optional folder, tag, search, or built-in flag. */
export async function listMonitoringDashboards(
  params?: ListMonitoringDashboardsParams,
  options?: TransportRequestOptions,
): Promise<MonitoringDashboardListResponse> {
  const searchParams = new URLSearchParams();
  if (params?.folder?.trim()) {
    searchParams.set('folder', params.folder.trim());
  }
  if (params?.tag?.trim()) {
    searchParams.set('tag', params.tag.trim());
  }
  if (params?.search?.trim()) {
    searchParams.set('search', params.search.trim());
  }
  if (typeof params?.builtin === 'boolean') {
    searchParams.set('builtin', params.builtin ? 'true' : 'false');
  }

  const query = searchParams.toString();
  const path = query ? `${DASHBOARDS_BASE_PATH}?${query}` : DASHBOARDS_BASE_PATH;
  return (await requestJSON(path, options)) as MonitoringDashboardListResponse;
}

/** Lists built-in monitoring dashboard presets visible to the caller. */
export async function listMonitoringDashboardPresets(
  options?: TransportRequestOptions,
): Promise<MonitoringDashboardPresetsResponse> {
  return (await requestJSON(
    `${DASHBOARDS_BASE_PATH}/presets`,
    options,
  )) as MonitoringDashboardPresetsResponse;
}

/** Fetches a single monitoring dashboard (including full spec) by ID or UID. */
export async function getMonitoringDashboard(
  idOrUid: string,
  options?: TransportRequestOptions,
): Promise<MonitoringDashboard> {
  return (await requestJSON(
    `${DASHBOARDS_BASE_PATH}/${encodeURIComponent(idOrUid)}`,
    options,
  )) as MonitoringDashboard;
}

/** Creates a new custom monitoring dashboard. */
export async function createMonitoringDashboard(
  input: CreateMonitoringDashboardInput,
  options?: TransportRequestOptions,
): Promise<MonitoringDashboard> {
  return (await requestJSONWithBody(
    DASHBOARDS_BASE_PATH,
    'POST',
    input,
    options,
  )) as MonitoringDashboard;
}

/** Updates an existing custom monitoring dashboard by ID or UID. */
export async function updateMonitoringDashboard(
  idOrUid: string,
  input: UpdateMonitoringDashboardInput,
  options?: TransportRequestOptions,
): Promise<MonitoringDashboard> {
  return (await requestJSONWithBody(
    `${DASHBOARDS_BASE_PATH}/${encodeURIComponent(idOrUid)}`,
    'PUT',
    input,
    options,
  )) as MonitoringDashboard;
}

/** Deletes a custom monitoring dashboard by ID or UID. */
export async function deleteMonitoringDashboard(
  idOrUid: string,
  options?: TransportRequestOptions,
): Promise<void> {
  await requestJSONWithBody(
    `${DASHBOARDS_BASE_PATH}/${encodeURIComponent(idOrUid)}`,
    'DELETE',
    undefined,
    options,
  );
}

/** Clones an existing built-in or custom monitoring dashboard into a new custom copy. */
export async function cloneMonitoringDashboard(
  idOrUid: string,
  input?: CloneMonitoringDashboardInput,
  options?: TransportRequestOptions,
): Promise<MonitoringDashboard> {
  return (await requestJSONWithBody(
    `${DASHBOARDS_BASE_PATH}/${encodeURIComponent(idOrUid)}/clone`,
    'POST',
    input ?? {},
    options,
  )) as MonitoringDashboard;
}

export interface ExportedDashboard {
  uid: string;
  title: string;
  description?: string;
  folder: string;
  tags: string[];
  required_permission?: string;
  schema_version: number;
  spec: DashboardSpec;
}

export interface NativeDashboardExportEnvelope {
  format: 'theia.monitoring.dashboard';
  version: number;
  exported_at: string;
  dashboard: ExportedDashboard;
}

export type DashboardImportFormat = 'auto' | 'native' | 'grafana';
export type DashboardImportSourceFormat = 'native' | 'grafana';

export interface ImportMonitoringDashboardInput {
  format?: DashboardImportFormat;
  folder?: string;
  title?: string;
  uid?: string;
  overwrite?: boolean;
  payload: unknown;
}

export interface DashboardImportWarning {
  code: string;
  path: string;
  panel_id?: string;
  panel_title?: string;
  message: string;
}

export interface ImportSummary {
  panels_total: number;
  panels_imported: number;
  panels_skipped: number;
  rows_imported: number;
  variables_imported: number;
  targets_imported: number;
}

export interface ImportDashboardResult {
  source_format: DashboardImportSourceFormat;
  grafana_schema_version?: number;
  uid_conflict?: boolean;
  existing_dashboard_is_builtin?: boolean;
  overwritten?: boolean;
  dashboard: MonitoringDashboard;
  summary: ImportSummary;
  warnings: DashboardImportWarning[];
}

/** Exports a monitoring dashboard in Theia's portable versioned JSON envelope. */
export async function exportMonitoringDashboard(
  idOrUid: string,
  options?: TransportRequestOptions,
): Promise<NativeDashboardExportEnvelope> {
  return (await requestJSON(
    `${DASHBOARDS_BASE_PATH}/${encodeURIComponent(idOrUid)}/export`,
    options,
  )) as NativeDashboardExportEnvelope;
}

/** Validates and previews a native or Grafana dashboard JSON import without persisting it. */
export async function previewMonitoringDashboardImport(
  input: ImportMonitoringDashboardInput,
  options?: TransportRequestOptions,
): Promise<ImportDashboardResult> {
  return (await requestJSONWithBody(
    `${DASHBOARDS_BASE_PATH}/import/preview`,
    'POST',
    input,
    options,
  )) as ImportDashboardResult;
}

/** Imports a native Theia or best-effort Grafana dashboard JSON into PostgreSQL. */
export async function importMonitoringDashboard(
  input: ImportMonitoringDashboardInput,
  options?: TransportRequestOptions,
): Promise<ImportDashboardResult> {
  return (await requestJSONWithBody(
    `${DASHBOARDS_BASE_PATH}/import`,
    'POST',
    input,
    options,
  )) as ImportDashboardResult;
}
