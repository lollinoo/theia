/**
 * Provides typed API helpers for Milestone 3 Monitoring Datasources CRUD,
 * connection testing, and unified Metrics/Logs proxy query endpoints.
 */
import { ApiHttpError } from './errors';
import type { LogDirection, LogEntryDTO } from './monitoringLogs';
import {
  createRequestSignal,
  headersWithCsrf,
  requestJSON,
  requestJSONWithBody,
  type TransportRequestOptions,
  throwMappedResponseError,
} from './transport';

export type DatasourceKind = 'metrics' | 'logs';
export type DatasourceType = 'victoriametrics' | 'prometheus' | 'victorialogs' | 'loki';
export type DatasourceAuthType = 'none' | 'basic' | 'bearer' | 'header';

export type ConnectionTestStatus =
  | 'ok'
  | 'auth_failed'
  | 'blocked'
  | 'timeout'
  | 'unreachable'
  | 'error';

export interface DatasourceExtraConfig {
  org_id?: string;
}

export interface DatasourceAuthSecretsInput {
  basic_password?: string;
  bearer_token?: string;
  custom_headers?: Record<string, string>;
}

/** Public datasource representation returned by backend (zero secret values). */
export interface MonitoringDatasource {
  id: string;
  uid: string;
  name: string;
  kind: DatasourceKind;
  type: DatasourceType;
  url: string;
  is_system: boolean;
  is_default: boolean;
  configured: boolean;
  auth_type: DatasourceAuthType;
  basic_username?: string;
  custom_header_names: string[];
  has_secret: boolean;
  tls_skip_verify: boolean;
  timeout_seconds: number;
  extra: DatasourceExtraConfig;
  created_by?: string;
  created_by_username?: string;
  created_at: string;
  updated_at: string;
}

export interface MonitoringDatasourceListResponse {
  items: MonitoringDatasource[];
  legacy_prometheus_url?: string;
}

export interface CreateDatasourceInput {
  uid?: string;
  name: string;
  kind: DatasourceKind;
  type: DatasourceType;
  url: string;
  is_default?: boolean;
  auth_type: DatasourceAuthType;
  basic_username?: string;
  tls_skip_verify?: boolean;
  timeout_seconds?: number;
  extra?: DatasourceExtraConfig;
  secrets?: DatasourceAuthSecretsInput;
}

export interface UpdateDatasourceInput {
  name?: string;
  url?: string;
  is_default?: boolean;
  auth_type?: DatasourceAuthType;
  basic_username?: string;
  tls_skip_verify?: boolean;
  timeout_seconds?: number;
  extra?: DatasourceExtraConfig;
  secrets?: DatasourceAuthSecretsInput;
  clear_secret?: boolean;
}

export interface TestDatasourceDraftInput {
  datasource_id?: string;
  name?: string;
  kind: DatasourceKind;
  type: DatasourceType;
  url: string;
  auth_type: DatasourceAuthType;
  basic_username?: string;
  tls_skip_verify?: boolean;
  timeout_seconds?: number;
  extra?: DatasourceExtraConfig;
  secrets?: DatasourceAuthSecretsInput;
  clear_secret?: boolean;
}

export interface ConnectionTestResult {
  ok: boolean;
  status: ConnectionTestStatus;
  latency_ms: number;
  version?: string;
  message: string;
}

export type MetricsQueryType = 'range' | 'instant';

export interface MetricsQueryRequest {
  datasource_id?: string;
  query: string;
  query_type: MetricsQueryType;
  start?: string;
  end?: string;
  time?: string;
  step?: string;
  max_data_points?: number;
}

export interface MetricsSeriesPoint {
  timestampMs: number;
  value: number | null;
}

export interface MetricsSeries {
  metric: Record<string, string>;
  values: MetricsSeriesPoint[];
}

export interface MetricsQueryResponse {
  datasource_id: string;
  result_type: 'matrix' | 'vector' | 'scalar';
  series: MetricsSeries[];
  warnings?: string[];
  duration_ms: number;
  step_seconds?: number;
  start?: string;
  end?: string;
  truncated?: boolean;
}

export interface MonitoringLabelsRequest {
  datasource_id?: string;
  kind?: DatasourceKind;
  match?: string[];
  start?: string;
  end?: string;
}

export interface MonitoringLabelsResponse {
  datasource_id: string;
  labels: string[];
  duration_ms: number;
}

export interface MonitoringLabelValuesRequest {
  datasource_id?: string;
  kind?: DatasourceKind;
  label: string;
  match?: string[];
  start?: string;
  end?: string;
}

export interface MonitoringLabelValuesResponse {
  datasource_id: string;
  label: string;
  values: string[];
  duration_ms: number;
}

export interface MonitoringSeriesRequest {
  datasource_id?: string;
  match: string[];
  start?: string;
  end?: string;
  limit?: number;
}

export interface MonitoringSeriesResponse {
  datasource_id: string;
  series: Record<string, string>[];
  truncated: boolean;
  duration_ms: number;
}

export interface MonitoringRawLogsQueryRequest {
  datasource_id?: string;
  query: string;
  start?: string;
  end?: string;
  limit?: number;
  direction?: LogDirection;
}

export interface MonitoringRawLogsQueryResponse {
  datasource_id: string;
  datasource_type: DatasourceType;
  entries: LogEntryDTO[];
  count: number;
  has_more: boolean;
  truncated: boolean;
  duration_ms: number;
  start: string;
  end: string;
}

const NOT_CONFIGURED_CODES = new Set([
  'datasource_not_configured',
  'victoriametrics_not_configured',
  'victorialogs_not_configured',
]);

const UPSTREAM_PROXY_ERROR_CODES = new Set([
  'upstream_timeout',
  'upstream_error',
  'upstream_redirect_blocked',
  'upstream_response_too_large',
]);

function isUpstreamProxyErrorPayload(payload: unknown): payload is {
  code: string;
  error?: string;
} {
  return (
    typeof payload === 'object' &&
    payload !== null &&
    'code' in payload &&
    typeof (payload as { code?: unknown }).code === 'string' &&
    UPSTREAM_PROXY_ERROR_CODES.has((payload as { code: string }).code)
  );
}

/** Thrown when a requested monitoring datasource is not configured (HTTP 503). */
export class DatasourceNotConfiguredError extends ApiHttpError {
  readonly code: string;

  constructor(
    path: string,
    message = 'Monitoring datasource is not configured',
    code = 'datasource_not_configured',
  ) {
    super(503, path, message);
    this.name = 'DatasourceNotConfiguredError';
    this.code = code;
  }
}

export function isDatasourceNotConfiguredPayload(payload: unknown): payload is {
  code: string;
  error?: string;
} {
  return (
    typeof payload === 'object' &&
    payload !== null &&
    'code' in payload &&
    typeof (payload as { code?: unknown }).code === 'string' &&
    NOT_CONFIGURED_CODES.has((payload as { code: string }).code)
  );
}

function normalizeDatasource(raw: MonitoringDatasource): MonitoringDatasource {
  return {
    ...raw,
    custom_header_names: Array.isArray(raw.custom_header_names) ? raw.custom_header_names : [],
    extra: raw.extra && typeof raw.extra === 'object' ? raw.extra : {},
  };
}

function normalizeSamplePoint(raw: unknown): MetricsSeriesPoint | null {
  if (Array.isArray(raw) && raw.length >= 2) {
    const ts = Number(raw[0]);
    if (!Number.isFinite(ts)) {
      return null;
    }
    const rawVal = raw[1];
    if (rawVal === null || rawVal === undefined) {
      return { timestampMs: ts, value: null };
    }
    const num = typeof rawVal === 'number' ? rawVal : Number(rawVal);
    return { timestampMs: ts, value: Number.isFinite(num) ? num : null };
  }

  if (typeof raw === 'object' && raw !== null && 'timestampMs' in raw) {
    const rec = raw as { timestampMs: unknown; value?: unknown };
    const ts = Number(rec.timestampMs);
    if (!Number.isFinite(ts)) {
      return null;
    }
    if (rec.value === null || rec.value === undefined) {
      return { timestampMs: ts, value: null };
    }
    const num = typeof rec.value === 'number' ? rec.value : Number(rec.value);
    return { timestampMs: ts, value: Number.isFinite(num) ? num : null };
  }

  return null;
}

interface RawMetricsSeries {
  metric?: Record<string, string>;
  value?: unknown;
  values?: unknown[];
}

interface RawMetricsQueryResponse {
  datasource_id?: string;
  result_type?: 'matrix' | 'vector' | 'scalar';
  series?: RawMetricsSeries[];
  warnings?: string[];
  duration_ms?: number;
  step_seconds?: number;
  start?: string;
  end?: string;
  truncated?: boolean;
}

function normalizeMetricsSeries(raw: RawMetricsSeries): MetricsSeries {
  const metric = raw.metric && typeof raw.metric === 'object' ? raw.metric : {};
  const points: MetricsSeriesPoint[] = [];

  if (Array.isArray(raw.values)) {
    for (const item of raw.values) {
      const point = normalizeSamplePoint(item);
      if (point) {
        points.push(point);
      }
    }
  } else if (raw.value !== undefined) {
    const point = normalizeSamplePoint(raw.value);
    if (point) {
      points.push(point);
    }
  }

  return { metric, values: points };
}

async function postQueryJSON<T>(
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
          if (status === 503 && isDatasourceNotConfiguredPayload(raw)) {
            return new DatasourceNotConfiguredError(path, errorMessage, raw.code);
          }
          if ((status === 502 || status === 504) && isUpstreamProxyErrorPayload(raw)) {
            return new ApiHttpError(status, path, errorMessage);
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

/** Lists configured monitoring datasources, optionally filtered by kind. */
export async function listMonitoringDatasources(
  params?: { kind?: DatasourceKind },
  options: TransportRequestOptions = {},
): Promise<MonitoringDatasourceListResponse> {
  const qs = params?.kind ? `?kind=${encodeURIComponent(params.kind)}` : '';
  const payload = (await requestJSON(`/api/v1/monitoring/datasources${qs}`, {
    signal: options.signal,
    timeoutMs: options.timeoutMs,
  })) as
    | { items?: MonitoringDatasource[]; legacy_prometheus_url?: string }
    | MonitoringDatasource[]
    | null;

  if (Array.isArray(payload)) {
    return { items: payload.map(normalizeDatasource) };
  }

  const items = Array.isArray(payload?.items) ? payload.items.map(normalizeDatasource) : [];
  return {
    items,
    ...(payload?.legacy_prometheus_url
      ? { legacy_prometheus_url: payload.legacy_prometheus_url }
      : {}),
  };
}

/** Fetches a single monitoring datasource by ID. */
export async function getMonitoringDatasource(
  id: string,
  options: TransportRequestOptions = {},
): Promise<MonitoringDatasource> {
  const payload = (await requestJSON(`/api/v1/monitoring/datasources/${encodeURIComponent(id)}`, {
    signal: options.signal,
    timeoutMs: options.timeoutMs,
  })) as MonitoringDatasource;
  return normalizeDatasource(payload);
}

/** Creates an external monitoring datasource. */
export async function createMonitoringDatasource(
  input: CreateDatasourceInput,
  options: TransportRequestOptions = {},
): Promise<MonitoringDatasource> {
  const payload = (await requestJSONWithBody(
    '/api/v1/monitoring/datasources',
    'POST',
    input,
    options,
  )) as MonitoringDatasource;
  return normalizeDatasource(payload);
}

/** Updates an existing monitoring datasource (or toggles default on a bundled system datasource). */
export async function updateMonitoringDatasource(
  id: string,
  input: UpdateDatasourceInput,
  options: TransportRequestOptions = {},
): Promise<MonitoringDatasource> {
  const payload = (await requestJSONWithBody(
    `/api/v1/monitoring/datasources/${encodeURIComponent(id)}`,
    'PUT',
    input,
    options,
  )) as MonitoringDatasource;
  return normalizeDatasource(payload);
}

/** Deletes a non-system monitoring datasource by ID. */
export async function deleteMonitoringDatasource(
  id: string,
  options: TransportRequestOptions = {},
): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/monitoring/datasources/${encodeURIComponent(id)}`,
    'DELETE',
    undefined,
    options,
  );
}

/** Runs a live connectivity check against a saved monitoring datasource. */
export async function testMonitoringDatasource(
  id: string,
  options: TransportRequestOptions = {},
): Promise<ConnectionTestResult> {
  return (await requestJSONWithBody(
    `/api/v1/monitoring/datasources/${encodeURIComponent(id)}/test`,
    'POST',
    undefined,
    options,
  )) as ConnectionTestResult;
}

/** Runs a live connectivity check against an unsaved or edited datasource draft. */
export async function testMonitoringDatasourceDraft(
  input: TestDatasourceDraftInput,
  options: TransportRequestOptions = {},
): Promise<ConnectionTestResult> {
  return (await requestJSONWithBody(
    '/api/v1/monitoring/datasources/test',
    'POST',
    input,
    options,
  )) as ConnectionTestResult;
}

/** Executes an instant or range PromQL query via the unified backend proxy. */
export async function queryMonitoringMetrics(
  request: MetricsQueryRequest,
  options: TransportRequestOptions = {},
): Promise<MetricsQueryResponse> {
  const isInstant = request.query_type === 'instant';
  const path = isInstant ? '/api/v1/monitoring/query/instant' : '/api/v1/monitoring/query/range';

  const body: Record<string, unknown> = {
    query: request.query,
  };
  if (request.datasource_id?.trim()) {
    body.datasource_id = request.datasource_id.trim();
  }
  if (isInstant) {
    if (request.time?.trim()) {
      body.time = request.time.trim();
    }
  } else {
    if (request.start?.trim()) body.start = request.start.trim();
    if (request.end?.trim()) body.end = request.end.trim();
    if (request.step?.trim() && request.step.trim() !== 'auto') {
      body.step = request.step.trim();
    }
    if (request.max_data_points !== undefined) {
      body.max_data_points = request.max_data_points;
    }
  }

  const raw = await postQueryJSON<RawMetricsQueryResponse>(path, body, options);
  const series = Array.isArray(raw?.series) ? raw.series.map(normalizeMetricsSeries) : [];

  return {
    datasource_id: raw?.datasource_id ?? request.datasource_id ?? '',
    result_type: raw?.result_type ?? (isInstant ? 'vector' : 'matrix'),
    series,
    warnings: Array.isArray(raw?.warnings) ? raw.warnings : undefined,
    duration_ms: typeof raw?.duration_ms === 'number' ? raw.duration_ms : 0,
    ...(raw?.step_seconds !== undefined ? { step_seconds: raw.step_seconds } : {}),
    ...(raw?.start !== undefined ? { start: raw.start } : {}),
    ...(raw?.end !== undefined ? { end: raw.end } : {}),
    ...(raw?.truncated !== undefined ? { truncated: raw.truncated } : {}),
  };
}

/** Fetches available label names from a metrics or logs datasource. */
export async function fetchMonitoringMetricLabels(
  params: MonitoringLabelsRequest = {},
  options: TransportRequestOptions = {},
): Promise<MonitoringLabelsResponse> {
  const body: Record<string, unknown> = {};
  if (params.datasource_id?.trim()) body.datasource_id = params.datasource_id.trim();
  if (params.kind) body.kind = params.kind;
  if (params.match && params.match.length > 0) body.match = params.match;
  if (params.start?.trim()) body.start = params.start.trim();
  if (params.end?.trim()) body.end = params.end.trim();

  const raw = await postQueryJSON<MonitoringLabelsResponse>(
    '/api/v1/monitoring/query/labels',
    body,
    options,
  );
  return {
    datasource_id: raw?.datasource_id ?? params.datasource_id ?? '',
    labels: Array.isArray(raw?.labels) ? raw.labels : [],
    duration_ms: typeof raw?.duration_ms === 'number' ? raw.duration_ms : 0,
  };
}

/** Fetches distinct label values for a label name from a metrics or logs datasource. */
export async function fetchMonitoringMetricLabelValues(
  params: MonitoringLabelValuesRequest,
  options: TransportRequestOptions = {},
): Promise<MonitoringLabelValuesResponse> {
  const body: Record<string, unknown> = {
    label: params.label,
  };
  if (params.datasource_id?.trim()) body.datasource_id = params.datasource_id.trim();
  if (params.kind) body.kind = params.kind;
  if (params.match && params.match.length > 0) body.match = params.match;
  if (params.start?.trim()) body.start = params.start.trim();
  if (params.end?.trim()) body.end = params.end.trim();

  const raw = await postQueryJSON<MonitoringLabelValuesResponse>(
    '/api/v1/monitoring/query/label-values',
    body,
    options,
  );
  return {
    datasource_id: raw?.datasource_id ?? params.datasource_id ?? '',
    label: raw?.label ?? params.label,
    values: Array.isArray(raw?.values) ? raw.values : [],
    duration_ms: typeof raw?.duration_ms === 'number' ? raw.duration_ms : 0,
  };
}

/** Fetches matching time-series label sets from a metrics datasource. */
export async function fetchMonitoringMetricSeries(
  params: MonitoringSeriesRequest,
  options: TransportRequestOptions = {},
): Promise<MonitoringSeriesResponse> {
  const body: Record<string, unknown> = {
    match: params.match,
  };
  if (params.datasource_id?.trim()) body.datasource_id = params.datasource_id.trim();
  if (params.start?.trim()) body.start = params.start.trim();
  if (params.end?.trim()) body.end = params.end.trim();
  if (params.limit !== undefined) body.limit = params.limit;

  const raw = await postQueryJSON<MonitoringSeriesResponse>(
    '/api/v1/monitoring/query/series',
    body,
    options,
  );
  return {
    datasource_id: raw?.datasource_id ?? params.datasource_id ?? '',
    series: Array.isArray(raw?.series) ? raw.series : [],
    truncated: Boolean(raw?.truncated),
    duration_ms: typeof raw?.duration_ms === 'number' ? raw.duration_ms : 0,
  };
}

/** Executes a raw LogsQL or LogQL query via POST /api/v1/monitoring/query/logs. */
export async function queryMonitoringRawLogs(
  params: MonitoringRawLogsQueryRequest,
  options: TransportRequestOptions = {},
): Promise<MonitoringRawLogsQueryResponse> {
  const body: Record<string, unknown> = {
    query: params.query,
  };
  if (params.datasource_id?.trim()) body.datasource_id = params.datasource_id.trim();
  if (params.start?.trim()) body.start = params.start.trim();
  if (params.end?.trim()) body.end = params.end.trim();
  if (params.limit !== undefined) body.limit = params.limit;
  if (params.direction) body.direction = params.direction;

  const raw = await postQueryJSON<MonitoringRawLogsQueryResponse>(
    '/api/v1/monitoring/query/logs',
    body,
    options,
  );
  return {
    datasource_id: raw?.datasource_id ?? params.datasource_id ?? '',
    datasource_type: raw?.datasource_type ?? 'victorialogs',
    entries: Array.isArray(raw?.entries) ? raw.entries : [],
    count: typeof raw?.count === 'number' ? raw.count : 0,
    has_more: Boolean(raw?.has_more),
    truncated: Boolean(raw?.truncated),
    duration_ms: typeof raw?.duration_ms === 'number' ? raw.duration_ms : 0,
    start: raw?.start ?? '',
    end: raw?.end ?? '',
  };
}
