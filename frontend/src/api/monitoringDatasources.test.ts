/**
 * Unit tests for Milestone 3 Monitoring Datasources CRUD, connection testing,
 * unified PromQL/LogsQL proxy endpoints, sample normalization, and 503 error mapping.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { setDocumentCookie } from '../test/documentCookie';
import { ApiHttpError, ServerError, ValidationError } from './errors';
import {
  createMonitoringDatasource,
  DatasourceNotConfiguredError,
  deleteMonitoringDatasource,
  fetchMonitoringMetricLabels,
  fetchMonitoringMetricLabelValues,
  fetchMonitoringMetricSeries,
  getMonitoringDatasource,
  isDatasourceNotConfiguredPayload,
  listMonitoringDatasources,
  type MonitoringDatasource,
  queryMonitoringMetrics,
  queryMonitoringRawLogs,
  testMonitoringDatasource,
  testMonitoringDatasourceDraft,
  updateMonitoringDatasource,
} from './monitoringDatasources';

function jsonResponse(body: unknown, init: ResponseInit = {}): Response {
  const headers = new Headers(init.headers);
  if (!headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }
  return new Response(body === null ? null : JSON.stringify(body), {
    status: init.status ?? 200,
    statusText: init.statusText ?? 'OK',
    headers,
  });
}

function makeDatasource(overrides: Partial<MonitoringDatasource> = {}): MonitoringDatasource {
  return {
    id: 'ds-1',
    uid: 'ds-1',
    name: 'Core Prometheus',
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
    created_at: '2026-12-31T00:00:00Z',
    updated_at: '2026-12-31T00:00:00Z',
    ...overrides,
  };
}

function parseJsonBody(init?: RequestInit): unknown {
  return init?.body ? JSON.parse(String(init.body)) : undefined;
}

describe('monitoringDatasources API', () => {
  const fetchMock = vi.fn<typeof fetch>();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    setDocumentCookie('theia_csrf=test-csrf-token');
  });

  afterEach(() => {
    setDocumentCookie('theia_csrf=; max-age=0');
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  describe('datasource CRUD and connection tests', () => {
    it('lists datasources with legacy_prometheus_url and normalizes missing arrays/objects', async () => {
      const rawItem = {
        ...makeDatasource(),
        custom_header_names: undefined,
        extra: undefined,
      };
      fetchMock.mockResolvedValueOnce(
        jsonResponse({
          items: [rawItem],
          legacy_prometheus_url: 'http://legacy-prom:9090',
        }),
      );

      const res = await listMonitoringDatasources();

      expect(fetchMock).toHaveBeenCalledWith('/api/v1/monitoring/datasources', expect.any(Object));
      expect(res.legacy_prometheus_url).toBe('http://legacy-prom:9090');
      expect(res.items).toHaveLength(1);
      expect(res.items[0].custom_header_names).toEqual([]);
      expect(res.items[0].extra).toEqual({});
    });

    it('filters listMonitoringDatasources by kind and handles array responses', async () => {
      fetchMock.mockResolvedValueOnce(
        jsonResponse([makeDatasource({ kind: 'logs', type: 'loki' })]),
      );

      const res = await listMonitoringDatasources({ kind: 'logs' });

      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/monitoring/datasources?kind=logs',
        expect.any(Object),
      );
      expect(res.legacy_prometheus_url).toBeUndefined();
      expect(res.items).toHaveLength(1);
      expect(res.items[0].type).toBe('loki');
    });

    it('fetches a single datasource with URL-encoded id', async () => {
      fetchMock.mockResolvedValueOnce(
        jsonResponse({
          ...makeDatasource({ id: 'ds/special 1' }),
          custom_header_names: null,
          extra: null,
        }),
      );

      const ds = await getMonitoringDatasource('ds/special 1');

      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/monitoring/datasources/ds%2Fspecial%201',
        expect.any(Object),
      );
      expect(ds.custom_header_names).toEqual([]);
      expect(ds.extra).toEqual({});
    });

    it('creates datasources with canonical auth_type, basic_username, extra.org_id, and secrets', async () => {
      fetchMock
        .mockResolvedValueOnce(
          jsonResponse(
            makeDatasource({
              auth_type: 'header',
              custom_header_names: ['X-API-Key'],
              has_secret: true,
            }),
            { status: 201 },
          ),
        )
        .mockResolvedValueOnce(
          jsonResponse(
            makeDatasource({
              kind: 'logs',
              type: 'loki',
              auth_type: 'basic',
              basic_username: 'reader',
              extra: { org_id: 'tenant-1' },
              has_secret: true,
            }),
            { status: 201 },
          ),
        )
        .mockResolvedValueOnce(
          jsonResponse(makeDatasource({ auth_type: 'bearer', has_secret: true }), { status: 201 }),
        );

      await createMonitoringDatasource({
        name: 'Custom Header VM',
        kind: 'metrics',
        type: 'victoriametrics',
        url: 'https://vm.internal:8428',
        auth_type: 'header',
        secrets: { custom_headers: { 'X-API-Key': 'secret-key' } },
      });

      await createMonitoringDatasource({
        name: 'Multi-tenant Loki',
        kind: 'logs',
        type: 'loki',
        url: 'https://loki.internal:3100',
        auth_type: 'basic',
        basic_username: 'reader',
        extra: { org_id: 'tenant-1' },
        secrets: { basic_password: 'pw' },
      });

      await createMonitoringDatasource({
        name: 'Bearer Prom',
        kind: 'metrics',
        type: 'prometheus',
        url: 'https://prom.internal:9090',
        auth_type: 'bearer',
        secrets: { bearer_token: 'tok-123' },
      });

      expect(fetchMock).toHaveBeenNthCalledWith(
        1,
        '/api/v1/monitoring/datasources',
        expect.objectContaining({
          method: 'POST',
          headers: expect.objectContaining({ 'X-CSRF-Token': 'test-csrf-token' }),
        }),
      );
      expect(parseJsonBody(fetchMock.mock.calls[0][1])).toEqual({
        name: 'Custom Header VM',
        kind: 'metrics',
        type: 'victoriametrics',
        url: 'https://vm.internal:8428',
        auth_type: 'header',
        secrets: { custom_headers: { 'X-API-Key': 'secret-key' } },
      });
      expect(parseJsonBody(fetchMock.mock.calls[1][1])).toEqual({
        name: 'Multi-tenant Loki',
        kind: 'logs',
        type: 'loki',
        url: 'https://loki.internal:3100',
        auth_type: 'basic',
        basic_username: 'reader',
        extra: { org_id: 'tenant-1' },
        secrets: { basic_password: 'pw' },
      });
      expect(parseJsonBody(fetchMock.mock.calls[2][1])).toEqual({
        name: 'Bearer Prom',
        kind: 'metrics',
        type: 'prometheus',
        url: 'https://prom.internal:9090',
        auth_type: 'bearer',
        secrets: { bearer_token: 'tok-123' },
      });
    });

    it('updates datasources with clear_secret and deletes non-system datasources', async () => {
      fetchMock
        .mockResolvedValueOnce(jsonResponse(makeDatasource({ has_secret: false })))
        .mockResolvedValueOnce(new Response(null, { status: 204 }));

      await updateMonitoringDatasource('ds/1', {
        name: 'Updated Prom',
        auth_type: 'header',
        clear_secret: true,
        is_default: true,
        extra: { org_id: 'tenant-2' },
      });
      await deleteMonitoringDatasource('ds/1');

      expect(fetchMock).toHaveBeenNthCalledWith(
        1,
        '/api/v1/monitoring/datasources/ds%2F1',
        expect.objectContaining({ method: 'PUT' }),
      );
      expect(parseJsonBody(fetchMock.mock.calls[0][1])).toEqual({
        name: 'Updated Prom',
        auth_type: 'header',
        clear_secret: true,
        is_default: true,
        extra: { org_id: 'tenant-2' },
      });
      expect(fetchMock).toHaveBeenNthCalledWith(
        2,
        '/api/v1/monitoring/datasources/ds%2F1',
        expect.objectContaining({ method: 'DELETE' }),
      );
    });

    it('runs saved and draft connection tests with datasource_id and canonical auth fields', async () => {
      fetchMock
        .mockResolvedValueOnce(
          jsonResponse({
            ok: true,
            status: 'ok',
            latency_ms: 14,
            version: '2.51.0',
            message: 'ok',
          }),
        )
        .mockResolvedValueOnce(
          jsonResponse({ ok: false, status: 'auth_failed', latency_ms: 33, message: '401' }),
        );

      const savedRes = await testMonitoringDatasource('ds/1');
      const draftRes = await testMonitoringDatasourceDraft({
        datasource_id: 'ds-1',
        kind: 'logs',
        type: 'loki',
        url: 'https://loki.internal:3100',
        auth_type: 'header',
        extra: { org_id: 'tenant-a' },
        secrets: { custom_headers: { 'X-Token': 'abc' } },
        clear_secret: false,
      });

      expect(savedRes).toEqual({
        ok: true,
        status: 'ok',
        latency_ms: 14,
        version: '2.51.0',
        message: 'ok',
      });
      expect(draftRes.status).toBe('auth_failed');

      expect(fetchMock).toHaveBeenNthCalledWith(
        1,
        '/api/v1/monitoring/datasources/ds%2F1/test',
        expect.objectContaining({ method: 'POST' }),
      );
      expect(fetchMock).toHaveBeenNthCalledWith(
        2,
        '/api/v1/monitoring/datasources/test',
        expect.objectContaining({ method: 'POST' }),
      );
      expect(parseJsonBody(fetchMock.mock.calls[1][1])).toEqual({
        datasource_id: 'ds-1',
        kind: 'logs',
        type: 'loki',
        url: 'https://loki.internal:3100',
        auth_type: 'header',
        extra: { org_id: 'tenant-a' },
        secrets: { custom_headers: { 'X-Token': 'abc' } },
        clear_secret: false,
      });
    });
  });

  describe('queryMonitoringMetrics routing and normalization', () => {
    it('routes instant queries to POST /query/instant and normalizes single value samples', async () => {
      fetchMock.mockResolvedValueOnce(
        jsonResponse({
          datasource_id: 'ds-prom',
          result_type: 'vector',
          duration_ms: 7,
          series: [
            {
              metric: { __name__: 'theia_device_cpu_utilization_percent', hostname: 'core-1' },
              value: [1735603200000, '38.5'],
            },
            {
              metric: { hostname: 'core-2' },
              value: [1735603200000, null],
            },
          ],
        }),
      );

      const res = await queryMonitoringMetrics({
        datasource_id: ' ds-prom ',
        query: 'theia_device_cpu_utilization_percent',
        query_type: 'instant',
        time: '2026-12-31T00:00:00Z',
        start: 'should-be-omitted',
        end: 'should-be-omitted',
        step: '5m',
        max_data_points: 200,
      });

      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/monitoring/query/instant',
        expect.objectContaining({
          method: 'POST',
          headers: expect.objectContaining({ 'X-CSRF-Token': 'test-csrf-token' }),
        }),
      );
      expect(parseJsonBody(fetchMock.mock.calls[0][1])).toEqual({
        datasource_id: 'ds-prom',
        query: 'theia_device_cpu_utilization_percent',
        time: '2026-12-31T00:00:00Z',
      });
      expect(res.result_type).toBe('vector');
      expect(res.duration_ms).toBe(7);
      expect(res.series).toEqual([
        {
          metric: { __name__: 'theia_device_cpu_utilization_percent', hostname: 'core-1' },
          values: [{ timestampMs: 1735603200000, value: 38.5 }],
        },
        {
          metric: { hostname: 'core-2' },
          values: [{ timestampMs: 1735603200000, value: null }],
        },
      ]);
    });

    it('routes range queries to POST /query/range, omits auto step, and normalizes [tsMs, val|null] tuples', async () => {
      fetchMock.mockResolvedValueOnce(
        jsonResponse({
          datasource_id: 'bundled-victoriametrics',
          result_type: 'matrix',
          duration_ms: 19,
          step_seconds: 30,
          start: '2026-12-31T00:00:00Z',
          end: '2026-12-31T01:00:00Z',
          truncated: true,
          warnings: ['partial response'],
          series: [
            {
              metric: { hostname: 'core-1' },
              values: [
                [1735603200000, 12.5],
                [1735603230000, null],
                [1735603260000, 'NaN'],
                [1735603290000, '44.2'],
                ['not-a-ts', 5],
                { timestampMs: 1735603320000, value: undefined },
              ],
            },
          ],
        }),
      );

      const res = await queryMonitoringMetrics({
        datasource_id: '   ',
        query: 'rate(theia_interface_rx_bytes_total[5m]) * 8',
        query_type: 'range',
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
        step: 'auto',
        max_data_points: 600,
      });

      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/monitoring/query/range',
        expect.objectContaining({ method: 'POST' }),
      );
      expect(parseJsonBody(fetchMock.mock.calls[0][1])).toEqual({
        query: 'rate(theia_interface_rx_bytes_total[5m]) * 8',
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
        max_data_points: 600,
      });
      expect(res.truncated).toBe(true);
      expect(res.step_seconds).toBe(30);
      expect(res.warnings).toEqual(['partial response']);
      expect(res.series[0].values).toEqual([
        { timestampMs: 1735603200000, value: 12.5 },
        { timestampMs: 1735603230000, value: null },
        { timestampMs: 1735603260000, value: null },
        { timestampMs: 1735603290000, value: 44.2 },
        { timestampMs: 1735603320000, value: null },
      ]);
    });

    it('sends explicit non-auto step on range queries', async () => {
      fetchMock.mockResolvedValueOnce(jsonResponse({ series: [] }));

      const res = await queryMonitoringMetrics({
        query: 'up',
        query_type: 'range',
        step: '5m',
      });

      expect(parseJsonBody(fetchMock.mock.calls[0][1])).toEqual({
        query: 'up',
        step: '5m',
      });
      expect(res.result_type).toBe('matrix');
      expect(res.series).toEqual([]);
    });
  });

  describe('metadata and raw logs query endpoints', () => {
    it('posts to /query/labels, /query/label-values, /query/series, and /query/logs', async () => {
      fetchMock
        .mockResolvedValueOnce(
          jsonResponse({ datasource_id: 'ds-1', labels: ['__name__', 'hostname'], duration_ms: 3 }),
        )
        .mockResolvedValueOnce(
          jsonResponse({
            datasource_id: 'ds-1',
            label: '__name__',
            values: ['theia_device_cpu_utilization_percent'],
            duration_ms: 4,
          }),
        )
        .mockResolvedValueOnce(
          jsonResponse({
            datasource_id: 'ds-1',
            series: [{ __name__: 'theia_device_up', hostname: 'core-1' }],
            truncated: false,
            duration_ms: 5,
          }),
        )
        .mockResolvedValueOnce(
          jsonResponse({
            datasource_id: 'loki-1',
            datasource_type: 'loki',
            entries: [
              {
                timestamp: '2026-12-31T00:00:00Z',
                message: 'bgp up',
                source_type: 'syslog',
                severity: 'info',
              },
            ],
            count: 1,
            has_more: true,
            truncated: false,
            duration_ms: 8,
            start: '2026-12-31T00:00:00Z',
            end: '2026-12-31T01:00:00Z',
          }),
        );

      const labelsRes = await fetchMonitoringMetricLabels({
        datasource_id: 'ds-1',
        match: ['theia_device_cpu_utilization_percent'],
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
      });
      const valuesRes = await fetchMonitoringMetricLabelValues({
        datasource_id: 'ds-1',
        label: '__name__',
        match: ['theia_device_cpu_utilization_percent'],
      });
      const seriesRes = await fetchMonitoringMetricSeries({
        datasource_id: 'ds-1',
        match: ['theia_device_up'],
        limit: 50,
      });
      const logsRes = await queryMonitoringRawLogs({
        datasource_id: 'loki-1',
        query: '{job="routeros"}',
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
        limit: 100,
        direction: 'desc',
      });

      expect(fetchMock).toHaveBeenNthCalledWith(
        1,
        '/api/v1/monitoring/query/labels',
        expect.objectContaining({ method: 'POST' }),
      );
      expect(fetchMock).toHaveBeenNthCalledWith(
        2,
        '/api/v1/monitoring/query/label-values',
        expect.objectContaining({ method: 'POST' }),
      );
      expect(fetchMock).toHaveBeenNthCalledWith(
        3,
        '/api/v1/monitoring/query/series',
        expect.objectContaining({ method: 'POST' }),
      );
      expect(fetchMock).toHaveBeenNthCalledWith(
        4,
        '/api/v1/monitoring/query/logs',
        expect.objectContaining({ method: 'POST' }),
      );

      expect(labelsRes.labels).toEqual(['__name__', 'hostname']);
      expect(valuesRes.values).toEqual(['theia_device_cpu_utilization_percent']);
      expect(seriesRes.series).toEqual([{ __name__: 'theia_device_up', hostname: 'core-1' }]);
      expect(logsRes.datasource_type).toBe('loki');
      expect(logsRes.count).toBe(1);
      expect(logsRes.has_more).toBe(true);
      expect(parseJsonBody(fetchMock.mock.calls[3][1])).toEqual({
        datasource_id: 'loki-1',
        query: '{job="routeros"}',
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
        limit: 100,
        direction: 'desc',
      });
    });

    it('serializes optional kind on /query/labels and /query/label-values when provided', async () => {
      fetchMock
        .mockResolvedValueOnce(
          jsonResponse({
            datasource_id: 'bundled-vl',
            labels: ['hostname', 'topic'],
            duration_ms: 2,
          }),
        )
        .mockResolvedValueOnce(
          jsonResponse({
            datasource_id: 'bundled-vl',
            label: 'hostname',
            values: ['core-rtr-1', 'edge-rtr-2'],
            duration_ms: 3,
          }),
        );

      const labelsRes = await fetchMonitoringMetricLabels({
        kind: 'logs',
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
      });
      const valuesRes = await fetchMonitoringMetricLabelValues({
        kind: 'logs',
        label: 'hostname',
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
      });

      expect(parseJsonBody(fetchMock.mock.calls[0][1])).toEqual({
        kind: 'logs',
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
      });
      expect(parseJsonBody(fetchMock.mock.calls[1][1])).toEqual({
        kind: 'logs',
        label: 'hostname',
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
      });
      expect(labelsRes.labels).toEqual(['hostname', 'topic']);
      expect(valuesRes.values).toEqual(['core-rtr-1', 'edge-rtr-2']);
    });
  });

  describe('error mapping', () => {
    it('recognizes all not-configured error codes', () => {
      expect(isDatasourceNotConfiguredPayload({ code: 'datasource_not_configured' })).toBe(true);
      expect(isDatasourceNotConfiguredPayload({ code: 'victoriametrics_not_configured' })).toBe(
        true,
      );
      expect(isDatasourceNotConfiguredPayload({ code: 'victorialogs_not_configured' })).toBe(true);
      expect(isDatasourceNotConfiguredPayload({ code: 'upstream_timeout' })).toBe(false);
      expect(isDatasourceNotConfiguredPayload(null)).toBe(false);
    });

    it('maps HTTP 503 datasource_not_configured payloads to DatasourceNotConfiguredError', async () => {
      fetchMock
        .mockResolvedValueOnce(
          jsonResponse(
            { code: 'datasource_not_configured', error: 'No metrics backend configured' },
            { status: 503 },
          ),
        )
        .mockResolvedValueOnce(
          jsonResponse(
            { code: 'victoriametrics_not_configured', error: 'VM missing' },
            { status: 503 },
          ),
        )
        .mockResolvedValueOnce(
          jsonResponse(
            { code: 'victorialogs_not_configured', error: 'VL missing' },
            { status: 503 },
          ),
        );

      await expect(
        queryMonitoringMetrics({ query: 'up', query_type: 'instant' }),
      ).rejects.toMatchObject({
        name: 'DatasourceNotConfiguredError',
        status: 503,
        code: 'datasource_not_configured',
        message: 'No metrics backend configured',
      });

      await expect(fetchMonitoringMetricLabels()).rejects.toBeInstanceOf(
        DatasourceNotConfiguredError,
      );

      await expect(queryMonitoringRawLogs({ query: '{job="syslog"}' })).rejects.toMatchObject({
        name: 'DatasourceNotConfiguredError',
        status: 503,
        code: 'victorialogs_not_configured',
      });
    });

    it('maps HTTP 502/504 known upstream proxy error codes to actionable ApiHttpError messages', async () => {
      const cases = [
        {
          status: 504,
          code: 'upstream_timeout',
          error: 'Upstream metrics query timed out after 15s',
        },
        { status: 502, code: 'upstream_error', error: 'Upstream returned HTTP 401 Unauthorized' },
        {
          status: 502,
          code: 'upstream_redirect_blocked',
          error: 'Upstream redirect blocked by security policy',
        },
        {
          status: 502,
          code: 'upstream_response_too_large',
          error: 'Upstream response exceeded 16 MiB cap',
        },
      ];

      for (const tc of cases) {
        fetchMock.mockResolvedValueOnce(
          jsonResponse({ code: tc.code, error: tc.error }, { status: tc.status }),
        );
        const rejected = await queryMonitoringMetrics({
          query: 'up',
          query_type: 'instant',
        }).catch((err: unknown) => err);

        expect(rejected).toBeInstanceOf(ApiHttpError);
        expect(rejected).not.toBeInstanceOf(ServerError);
        expect(rejected).toMatchObject({
          status: tc.status,
          message: tc.error,
        });
      }
    });

    it('preserves standard transport errors for non-matching 503, 404, 400, and 500 responses', async () => {
      fetchMock
        .mockResolvedValueOnce(jsonResponse({ error: 'temporarily unavailable' }, { status: 503 }))
        .mockResolvedValueOnce(jsonResponse({ error: 'not found' }, { status: 404 }))
        .mockResolvedValueOnce(jsonResponse({ error: 'bad query syntax' }, { status: 400 }))
        .mockResolvedValueOnce(jsonResponse({ error: 'internal failure' }, { status: 500 }));

      await expect(
        queryMonitoringMetrics({ query: 'up', query_type: 'instant' }),
      ).rejects.toBeInstanceOf(ServerError);
      await expect(
        queryMonitoringMetrics({ query: 'up', query_type: 'instant' }),
      ).rejects.toBeInstanceOf(ApiHttpError);
      await expect(
        queryMonitoringMetrics({ query: 'up{', query_type: 'instant' }),
      ).rejects.toBeInstanceOf(ValidationError);
      await expect(
        queryMonitoringMetrics({ query: 'up', query_type: 'range' }),
      ).rejects.toBeInstanceOf(ServerError);
    });
  });
});
