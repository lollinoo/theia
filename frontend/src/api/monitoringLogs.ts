/**
 * Provides typed API helpers for Milestone 2 Monitoring Log Explorer, Saved Queries,
 * Syslog Settings, and Live Tail URL construction.
 */
import { ApiHttpError } from './errors';
import {
  createRequestSignal,
  headersWithCsrf,
  requestJSON,
  requestJSONWithBody,
  type TransportRequestOptions,
  throwMappedResponseError,
} from './transport';

export type LogSourceType = 'syslog' | 'theia_backend';
export type LogQuerySourceType = LogSourceType | 'all';
export type LogSeverity = 'critical' | 'error' | 'warning' | 'info' | 'debug';
export type LogDirection = 'desc' | 'asc';
export type LogHistogramGroupBy = 'topic' | 'severity' | 'device_id' | 'vendor';
export type LogExportFormat = 'csv' | 'json';
export type SyslogUnknownIPPolicy = 'drop' | 'allowlist';

export interface LogQueryFilter {
  datasource_id?: string;
  source_type?: LogQuerySourceType;
  device_ids?: string[];
  area_ids?: string[];
  map_id?: string;
  vendors?: string[];
  severities?: LogSeverity[];
  topics?: string[];
  source_ip?: string;
  search?: string;
  include_regex?: string;
  exclude_regex?: string;
}

export interface LogEntryDTO {
  timestamp: string;
  message: string;
  source_type: LogSourceType;
  severity: LogSeverity;
  facility: string;
  topic: string;
  topics: string[];
  device_id?: string;
  hostname: string;
  vendor: string;
  source_ip?: string;
  app_name?: string;
  protocol?: string;
  stream_id?: string;
  extra_fields?: Record<string, string>;
}

export interface LogSummaryCounts {
  filtered: number;
  critical_error: number;
  warning: number;
  by_severity: Record<LogSeverity, number>;
}

export interface LogQueryRequest extends LogQueryFilter {
  start?: string;
  end?: string;
  limit?: number;
  direction?: LogDirection;
  include_summary?: boolean;
}

export interface LogQueryResponse {
  entries: LogEntryDTO[];
  count: number;
  has_more: boolean;
  truncated: boolean;
  duration_ms: number;
  start: string;
  end: string;
  summary?: LogSummaryCounts;
}

export interface LogHistogramRequest extends LogQueryFilter {
  start?: string;
  end?: string;
  step?: string;
  group_by?: LogHistogramGroupBy;
  max_series?: number;
}

export interface LogHistogramSeries {
  key: string;
  label: string;
  values: number[];
  total: number;
}

export interface LogHistogramResponse {
  start: string;
  end: string;
  step_seconds: number;
  group_by: LogHistogramGroupBy;
  timestamps: string[];
  series: LogHistogramSeries[];
  summary: LogSummaryCounts;
}

export interface LogStatBucket {
  key: string;
  label: string;
  count: number;
  extra?: {
    ip?: string;
    vendor?: string;
  };
}

export interface LogAggregationsRequest extends LogQueryFilter {
  start?: string;
  end?: string;
  top_limit?: number;
  facet_limit?: number;
}

export interface LogAggregationsResponse {
  start: string;
  end: string;
  summary: LogSummaryCounts;
  top_topics: LogStatBucket[];
  top_devices: LogStatBucket[];
  severities: LogStatBucket[];
  facets: {
    topics: string[];
    vendors: string[];
    severities: LogSeverity[];
  };
}

export interface LogExportRequest extends LogQueryFilter {
  start?: string;
  end?: string;
  format: LogExportFormat;
  limit?: number;
  direction?: LogDirection;
}

export interface LogExportResult {
  blob: Blob;
  filename: string;
}

export interface LogTailParams extends LogQueryFilter {
  start_offset?: string;
  refresh_interval?: string;
}

export interface SavedLogQueryFilters extends LogQueryFilter {
  scope_type?: 'fleet' | 'devices' | 'areas' | 'map' | 'vendor';
  range_preset?: string;
  step?: string;
  group_by?: LogHistogramGroupBy;
}

export interface SavedLogQuery {
  id: string;
  name: string;
  description: string;
  filters: SavedLogQueryFilters;
  created_by: string | null;
  created_by_username?: string;
  is_shared: boolean;
  can_edit: boolean;
  created_at: string;
  updated_at: string;
}

export interface SavedLogQueryInput {
  name: string;
  description?: string;
  filters: SavedLogQueryFilters;
  is_shared?: boolean;
}

export interface SyslogRuntimeInfo {
  victorialogs_configured: boolean;
  syslog_enabled: boolean;
  udp_listen_addr: string;
  tcp_listen_addr: string;
}

export interface SyslogSettingsResponse {
  unknown_ip_policy: SyslogUnknownIPPolicy;
  allowed_cidrs: string[];
  rate_limit_per_ip: number;
  rate_burst_per_ip: number;
  app_logs_enabled: boolean;
  runtime: SyslogRuntimeInfo;
}

export interface UpdateSyslogSettingsInput {
  unknown_ip_policy: SyslogUnknownIPPolicy;
  allowed_cidrs: string[];
  rate_limit_per_ip: number;
  rate_burst_per_ip: number;
  app_logs_enabled: boolean;
}

/** Thrown when VictoriaLogs is not configured on the backend (503 victorialogs_not_configured). */
export class VictoriaLogsNotConfiguredError extends ApiHttpError {
  constructor(path: string, message = 'VictoriaLogs is not configured') {
    super(503, path, message);
    this.name = 'VictoriaLogsNotConfiguredError';
  }
}

export function isVictoriaLogsNotConfiguredPayload(payload: unknown): payload is {
  code: 'victorialogs_not_configured' | 'datasource_not_configured';
  error?: string;
} {
  if (typeof payload !== 'object' || payload === null || !('code' in payload)) {
    return false;
  }
  const code = (payload as { code?: unknown }).code;
  return code === 'victorialogs_not_configured' || code === 'datasource_not_configured';
}

function cleanStringList(values?: string[]): string[] | undefined {
  if (!values || values.length === 0) {
    return undefined;
  }
  const cleaned = values.map((v) => v.trim()).filter((v) => v.length > 0);
  return cleaned.length > 0 ? cleaned : undefined;
}

function cleanNonEmpty(value?: string): string | undefined {
  const trimmed = value?.trim();
  return trimmed && trimmed.length > 0 ? trimmed : undefined;
}

/** Builds a clean filter payload omitting empty regexes and default source_type. */
export function serializeLogFilter(filter: LogQueryFilter): LogQueryFilter {
  const out: LogQueryFilter = {};
  const datasourceId = cleanNonEmpty(filter.datasource_id);
  if (datasourceId) out.datasource_id = datasourceId;
  if (filter.source_type === 'theia_backend' || filter.source_type === 'all') {
    out.source_type = filter.source_type;
  }
  const deviceIds = cleanStringList(filter.device_ids);
  if (deviceIds) out.device_ids = deviceIds;
  const areaIds = cleanStringList(filter.area_ids);
  if (areaIds) out.area_ids = areaIds;
  const mapId = cleanNonEmpty(filter.map_id);
  if (mapId) out.map_id = mapId;
  const vendors = cleanStringList(filter.vendors);
  if (vendors) out.vendors = vendors;
  if (filter.severities && filter.severities.length > 0) {
    out.severities = filter.severities;
  }
  const topics = cleanStringList(filter.topics);
  if (topics) out.topics = topics;
  const sourceIp = cleanNonEmpty(filter.source_ip);
  if (sourceIp) out.source_ip = sourceIp;
  const search = cleanNonEmpty(filter.search);
  if (search) out.search = search;
  const includeRegex = cleanNonEmpty(filter.include_regex);
  if (includeRegex) out.include_regex = includeRegex;
  const excludeRegex = cleanNonEmpty(filter.exclude_regex);
  if (excludeRegex) out.exclude_regex = excludeRegex;
  return out;
}

async function postMonitoringJSON<T>(
  path: string,
  body: unknown,
  options: TransportRequestOptions = {},
): Promise<T> {
  const signalScope = createRequestSignal(options.signal, options.timeoutMs);
  const requestInit: RequestInit = {
    method: 'POST',
    headers: headersWithCsrf({
      Accept: 'application/json',
      'Content-Type': 'application/json',
    }),
    body: JSON.stringify(body),
  };
  if (signalScope.signal !== undefined) {
    requestInit.signal = signalScope.signal;
  }

  try {
    const response = await fetch(path, requestInit);
    const payload = (await response.json().catch(() => null)) as unknown;
    if (!response.ok) {
      throwMappedResponseError(path, response, payload, {
        mapStatusError: ({ status, errorMessage, payload: raw }) => {
          if (status === 503 && isVictoriaLogsNotConfiguredPayload(raw)) {
            return new VictoriaLogsNotConfiguredError(path, errorMessage);
          }
          return undefined;
        },
      });
    }
    return payload as T;
  } finally {
    signalScope.cleanup();
  }
}

/** Queries historical logs from VictoriaLogs via the Theia backend. */
export async function queryMonitoringLogs(
  request: LogQueryRequest,
  options: TransportRequestOptions = {},
): Promise<LogQueryResponse> {
  const payload: LogQueryRequest = {
    ...serializeLogFilter(request),
    ...(request.start ? { start: request.start } : {}),
    ...(request.end ? { end: request.end } : {}),
    ...(request.limit !== undefined ? { limit: request.limit } : {}),
    ...(request.direction ? { direction: request.direction } : {}),
    ...(request.include_summary !== undefined ? { include_summary: request.include_summary } : {}),
  };
  return postMonitoringJSON<LogQueryResponse>('/api/v1/monitoring/logs/query', payload, options);
}

/** Fetches time-bucketed stacked volume histogram series from the backend. */
export async function fetchMonitoringLogHistogram(
  request: LogHistogramRequest,
  options: TransportRequestOptions = {},
): Promise<LogHistogramResponse> {
  const payload: LogHistogramRequest = {
    ...serializeLogFilter(request),
    ...(request.start ? { start: request.start } : {}),
    ...(request.end ? { end: request.end } : {}),
    ...(request.step && request.step !== 'auto' ? { step: request.step } : {}),
    ...(request.group_by ? { group_by: request.group_by } : {}),
    ...(request.max_series !== undefined ? { max_series: request.max_series } : {}),
  };
  return postMonitoringJSON<LogHistogramResponse>(
    '/api/v1/monitoring/logs/histogram',
    payload,
    options,
  );
}

/** Fetches KPI summary counts, top topics/devices/severities, and filter facets. */
export async function fetchMonitoringLogAggregations(
  request: LogAggregationsRequest,
  options: TransportRequestOptions = {},
): Promise<LogAggregationsResponse> {
  const payload: LogAggregationsRequest = {
    ...serializeLogFilter(request),
    ...(request.start ? { start: request.start } : {}),
    ...(request.end ? { end: request.end } : {}),
    ...(request.top_limit !== undefined ? { top_limit: request.top_limit } : {}),
    ...(request.facet_limit !== undefined ? { facet_limit: request.facet_limit } : {}),
  };
  return postMonitoringJSON<LogAggregationsResponse>(
    '/api/v1/monitoring/logs/aggregations',
    payload,
    options,
  );
}

function filenameFromDisposition(disposition: string | null, format: LogExportFormat): string {
  if (disposition) {
    const match = /filename\*?=(?:UTF-8''|")?([^";\r\n"]+)/i.exec(disposition);
    if (match?.[1]) {
      try {
        return decodeURIComponent(match[1].trim());
      } catch {
        return match[1].trim();
      }
    }
  }
  const stamp = new Date().toISOString().replace(/[:.]/g, '-').slice(0, 19);
  return `theia-logs-${stamp}.${format}`;
}

/** Exports matching logs as a CSV or JSON file attachment. */
export async function exportMonitoringLogs(
  request: LogExportRequest,
  options: TransportRequestOptions = {},
): Promise<LogExportResult> {
  const path = '/api/v1/monitoring/logs/export';
  const payload: LogExportRequest = {
    ...serializeLogFilter(request),
    format: request.format,
    ...(request.start ? { start: request.start } : {}),
    ...(request.end ? { end: request.end } : {}),
    ...(request.limit !== undefined ? { limit: request.limit } : {}),
    ...(request.direction ? { direction: request.direction } : {}),
  };

  const signalScope = createRequestSignal(options.signal, options.timeoutMs);
  const requestInit: RequestInit = {
    method: 'POST',
    headers: headersWithCsrf({
      Accept: request.format === 'csv' ? 'text/csv, application/json' : 'application/json',
      'Content-Type': 'application/json',
    }),
    body: JSON.stringify(payload),
  };
  if (signalScope.signal !== undefined) {
    requestInit.signal = signalScope.signal;
  }

  try {
    const response = await fetch(path, requestInit);
    if (!response.ok) {
      const errPayload = (await response.json().catch(() => null)) as unknown;
      throwMappedResponseError(path, response, errPayload, {
        mapStatusError: ({ status, errorMessage, payload: raw }) => {
          if (status === 503 && isVictoriaLogsNotConfiguredPayload(raw)) {
            return new VictoriaLogsNotConfiguredError(path, errorMessage);
          }
          return undefined;
        },
      });
    }
    const blob = await response.blob();
    const filename = filenameFromDisposition(
      response.headers.get('Content-Disposition'),
      request.format,
    );
    return { blob, filename };
  } finally {
    signalScope.cleanup();
  }
}

/** Lists saved log queries visible to the authenticated user. */
export async function fetchSavedLogQueries(
  options: TransportRequestOptions = {},
): Promise<SavedLogQuery[]> {
  const payload = (await requestJSON('/api/v1/monitoring/logs/saved-queries', {
    signal: options.signal,
    timeoutMs: options.timeoutMs,
  })) as { items?: SavedLogQuery[] } | null;
  return Array.isArray(payload?.items) ? payload.items : [];
}

/** Builds a clean saved-query filter payload without leaking blank or default keys. */
function serializeSavedLogQueryFilters(filters: SavedLogQueryFilters): SavedLogQueryFilters {
  const out: SavedLogQueryFilters = {
    ...serializeLogFilter(filters),
  };
  if (filters.scope_type !== undefined) {
    out.scope_type = filters.scope_type;
  }
  const rangePreset = cleanNonEmpty(filters.range_preset);
  if (rangePreset) {
    out.range_preset = rangePreset;
  }
  const step = cleanNonEmpty(filters.step);
  if (step) {
    out.step = step;
  }
  if (filters.group_by !== undefined) {
    out.group_by = filters.group_by;
  }
  return out;
}

/** Creates a new saved log query. */
export async function createSavedLogQuery(
  input: SavedLogQueryInput,
  options: TransportRequestOptions = {},
): Promise<SavedLogQuery> {
  const payload = {
    name: input.name.trim(),
    description: input.description?.trim() ?? '',
    filters: serializeSavedLogQueryFilters(input.filters),
    ...(input.is_shared !== undefined ? { is_shared: input.is_shared } : {}),
  };
  return (await requestJSONWithBody(
    '/api/v1/monitoring/logs/saved-queries',
    'POST',
    payload,
    options,
  )) as SavedLogQuery;
}

/** Updates an existing saved log query by ID. */
export async function updateSavedLogQuery(
  queryId: string,
  input: SavedLogQueryInput,
  options: TransportRequestOptions = {},
): Promise<SavedLogQuery> {
  const payload = {
    name: input.name.trim(),
    description: input.description?.trim() ?? '',
    filters: serializeSavedLogQueryFilters(input.filters),
    ...(input.is_shared !== undefined ? { is_shared: input.is_shared } : {}),
  };
  return (await requestJSONWithBody(
    `/api/v1/monitoring/logs/saved-queries/${encodeURIComponent(queryId)}`,
    'PUT',
    payload,
    options,
  )) as SavedLogQuery;
}

/** Deletes a saved log query by ID. */
export async function deleteSavedLogQuery(
  queryId: string,
  options: TransportRequestOptions = {},
): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/monitoring/logs/saved-queries/${encodeURIComponent(queryId)}`,
    'DELETE',
    undefined,
    options,
  );
}

/** Fetches the runtime Syslog receiver configuration and status. */
export async function fetchSyslogSettings(
  options: TransportRequestOptions = {},
): Promise<SyslogSettingsResponse> {
  return (await requestJSON('/api/v1/monitoring/syslog/settings', {
    signal: options.signal,
    timeoutMs: options.timeoutMs,
  })) as SyslogSettingsResponse;
}

/** Persists live-reloadable Syslog receiver settings. */
export async function updateSyslogSettings(
  input: UpdateSyslogSettingsInput,
  options: TransportRequestOptions = {},
): Promise<SyslogSettingsResponse> {
  return (await requestJSONWithBody(
    '/api/v1/monitoring/syslog/settings',
    'PUT',
    input,
    options,
  )) as SyslogSettingsResponse;
}

/** Builds the GET /api/v1/monitoring/logs/tail SSE URL for active filters. */
export function buildLogTailUrl(params: LogTailParams): string {
  const clean = serializeLogFilter(params);
  const qs = new URLSearchParams();

  if (clean.datasource_id) qs.set('datasource_id', clean.datasource_id);
  if (clean.source_type) qs.set('source_type', clean.source_type);
  if (clean.device_ids) qs.set('device_ids', clean.device_ids.join(','));
  if (clean.area_ids) qs.set('area_ids', clean.area_ids.join(','));
  if (clean.map_id) qs.set('map_id', clean.map_id);
  if (clean.vendors) qs.set('vendors', clean.vendors.join(','));
  if (clean.severities) qs.set('severities', clean.severities.join(','));
  if (clean.topics) qs.set('topics', clean.topics.join(','));
  if (clean.source_ip) qs.set('source_ip', clean.source_ip);
  if (clean.search) qs.set('search', clean.search);
  if (clean.include_regex) qs.set('include_regex', clean.include_regex);
  if (clean.exclude_regex) qs.set('exclude_regex', clean.exclude_regex);
  if (params.start_offset) qs.set('start_offset', params.start_offset);
  if (params.refresh_interval) qs.set('refresh_interval', params.refresh_interval);

  const queryString = qs.toString();
  return queryString
    ? `/api/v1/monitoring/logs/tail?${queryString}`
    : '/api/v1/monitoring/logs/tail';
}
