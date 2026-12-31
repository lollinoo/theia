/**
 * Unit tests for Milestone 2 Monitoring Log Explorer API helpers, filter serialization,
 * export filename parsing, saved log query CRUD, Syslog settings, Live Tail URL construction,
 * and 503 victorialogs_not_configured error mapping.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { setDocumentCookie } from '../test/documentCookie';
import { ApiHttpError, ServerError, ValidationError } from './errors';
import {
  buildLogTailUrl,
  createSavedLogQuery,
  deleteSavedLogQuery,
  exportMonitoringLogs,
  fetchMonitoringLogAggregations,
  fetchMonitoringLogHistogram,
  fetchSavedLogQueries,
  fetchSyslogSettings,
  isVictoriaLogsNotConfiguredPayload,
  type LogAggregationsResponse,
  type LogHistogramResponse,
  type LogQueryResponse,
  queryMonitoringLogs,
  type SavedLogQuery,
  type SyslogSettingsResponse,
  serializeLogFilter,
  updateSavedLogQuery,
  updateSyslogSettings,
  VictoriaLogsNotConfiguredError,
} from './monitoringLogs';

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

describe('monitoringLogs API', () => {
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

  describe('serializeLogFilter', () => {
    it('omits empty regexes, blank lists, and default syslog source_type', () => {
      expect(
        serializeLogFilter({
          source_type: 'syslog',
          device_ids: [' ', ''],
          area_ids: [],
          map_id: '   ',
          vendors: [''],
          severities: [],
          topics: ['  '],
          source_ip: '  ',
          search: '',
          include_regex: '   ',
          exclude_regex: '',
        }),
      ).toEqual({});
    });

    it('preserves trimmed values and elevated source_type values', () => {
      expect(
        serializeLogFilter({
          source_type: 'all',
          device_ids: [' dev-1 ', ''],
          area_ids: ['area-1'],
          map_id: ' map-1 ',
          vendors: [' mikrotik '],
          severities: ['critical', 'error'],
          topics: [' bgp ', 'system'],
          source_ip: ' 10.0.0.1 ',
          search: ' link down ',
          include_regex: ' ether1 ',
          exclude_regex: ' keepalive ',
        }),
      ).toEqual({
        source_type: 'all',
        device_ids: ['dev-1'],
        area_ids: ['area-1'],
        map_id: 'map-1',
        vendors: ['mikrotik'],
        severities: ['critical', 'error'],
        topics: ['bgp', 'system'],
        source_ip: '10.0.0.1',
        search: 'link down',
        include_regex: 'ether1',
        exclude_regex: 'keepalive',
      });

      expect(serializeLogFilter({ source_type: 'theia_backend' })).toEqual({
        source_type: 'theia_backend',
      });
    });
  });

  describe('isVictoriaLogsNotConfiguredPayload', () => {
    it('matches only objects with code victorialogs_not_configured', () => {
      expect(
        isVictoriaLogsNotConfiguredPayload({
          code: 'victorialogs_not_configured',
          error: 'not configured',
        }),
      ).toBe(true);
      expect(isVictoriaLogsNotConfiguredPayload({ code: 'other' })).toBe(false);
      expect(isVictoriaLogsNotConfiguredPayload(null)).toBe(false);
      expect(isVictoriaLogsNotConfiguredPayload('victorialogs_not_configured')).toBe(false);
    });
  });

  describe('queryMonitoringLogs', () => {
    it('posts cleaned filter payload with CSRF header and returns entries', async () => {
      const responsePayload: LogQueryResponse = {
        entries: [
          {
            timestamp: '2026-12-31T01:00:00Z',
            message: 'link down on ether1',
            source_type: 'syslog',
            severity: 'error',
            facility: 'daemon',
            topic: 'interface',
            topics: ['interface', 'error'],
            device_id: 'dev-1',
            hostname: 'core-rtr-1',
            vendor: 'mikrotik',
            source_ip: '10.0.0.1',
          },
        ],
        count: 1,
        has_more: false,
        truncated: false,
        duration_ms: 12,
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
      };
      fetchMock.mockResolvedValueOnce(jsonResponse(responsePayload));

      const result = await queryMonitoringLogs({
        source_type: 'syslog',
        severities: ['error'],
        topics: ['interface'],
        include_regex: 'ether1',
        exclude_regex: '   ',
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
        limit: 200,
        direction: 'desc',
        include_summary: true,
      });

      expect(result).toEqual(responsePayload);
      expect(fetchMock).toHaveBeenCalledTimes(1);
      const [url, init] = fetchMock.mock.calls[0];
      expect(url).toBe('/api/v1/monitoring/logs/query');
      expect(init?.method).toBe('POST');
      expect(init?.headers).toEqual({
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'test-csrf-token',
      });
      expect(JSON.parse(String(init?.body))).toEqual({
        severities: ['error'],
        topics: ['interface'],
        include_regex: 'ether1',
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
        limit: 200,
        direction: 'desc',
        include_summary: true,
      });
    });

    it('forwards caller AbortSignal', async () => {
      const controller = new AbortController();
      fetchMock.mockResolvedValueOnce(
        jsonResponse({
          entries: [],
          count: 0,
          has_more: false,
          truncated: false,
          duration_ms: 1,
          start: '2026-12-31T00:00:00Z',
          end: '2026-12-31T01:00:00Z',
        }),
      );

      await queryMonitoringLogs({}, { signal: controller.signal });
      expect(fetchMock.mock.calls[0][1]?.signal).toBe(controller.signal);
    });
  });

  describe('fetchMonitoringLogHistogram', () => {
    it('omits step when auto and sends explicit step, group_by, and max_series', async () => {
      const histogram: LogHistogramResponse = {
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
        step_seconds: 300,
        group_by: 'severity',
        timestamps: ['2026-12-31T00:00:00Z'],
        series: [{ key: 'error', label: 'error', values: [3], total: 3 }],
        summary: {
          filtered: 3,
          critical_error: 3,
          warning: 0,
          by_severity: { critical: 0, error: 3, warning: 0, info: 0, debug: 0 },
        },
      };
      fetchMock
        .mockResolvedValueOnce(jsonResponse(histogram))
        .mockResolvedValueOnce(jsonResponse(histogram));

      await fetchMonitoringLogHistogram({
        step: 'auto',
        exclude_regex: '',
        source_type: 'all',
        group_by: 'topic',
      });
      expect(JSON.parse(String(fetchMock.mock.calls[0][1]?.body))).toEqual({
        source_type: 'all',
        group_by: 'topic',
      });

      const result = await fetchMonitoringLogHistogram({
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
        step: '5m',
        group_by: 'severity',
        max_series: 8,
      });
      expect(result).toEqual(histogram);
      expect(fetchMock.mock.calls[1][0]).toBe('/api/v1/monitoring/logs/histogram');
      expect(JSON.parse(String(fetchMock.mock.calls[1][1]?.body))).toEqual({
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
        step: '5m',
        group_by: 'severity',
        max_series: 8,
      });
    });
  });

  describe('fetchMonitoringLogAggregations', () => {
    it('posts aggregation parameters with cleaned filter and returns summary/facets', async () => {
      const aggregations: LogAggregationsResponse = {
        start: '2026-12-31T00:00:00Z',
        end: '2026-12-31T01:00:00Z',
        summary: {
          filtered: 10,
          critical_error: 2,
          warning: 3,
          by_severity: { critical: 1, error: 1, warning: 3, info: 5, debug: 0 },
        },
        top_topics: [{ key: 'bgp', label: 'bgp', count: 6 }],
        top_devices: [
          {
            key: 'dev-1',
            label: 'core-rtr-1',
            count: 10,
            extra: { ip: '10.0.0.1', vendor: 'mikrotik' },
          },
        ],
        severities: [{ key: 'warning', label: 'warning', count: 3 }],
        facets: { topics: ['bgp'], vendors: ['mikrotik'], severities: ['warning'] },
      };
      fetchMock.mockResolvedValueOnce(jsonResponse(aggregations));

      const result = await fetchMonitoringLogAggregations({
        vendors: ['mikrotik'],
        include_regex: '',
        exclude_regex: '  ',
        top_limit: 10,
        facet_limit: 50,
      });

      expect(result).toEqual(aggregations);
      expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/monitoring/logs/aggregations');
      expect(JSON.parse(String(fetchMock.mock.calls[0][1]?.body))).toEqual({
        vendors: ['mikrotik'],
        top_limit: 10,
        facet_limit: 50,
      });
    });
  });

  describe('exportMonitoringLogs', () => {
    it('sends CSRF header, sets Accept for CSV, parses quoted filename, and returns blob', async () => {
      fetchMock.mockResolvedValueOnce(
        new Response('timestamp,message\n2026-12-31T00:00:00Z,hello\n', {
          status: 200,
          headers: {
            'Content-Type': 'text/csv',
            'Content-Disposition': 'attachment; filename="core-logs-2026.csv"',
          },
        }),
      );

      const result = await exportMonitoringLogs({
        format: 'csv',
        topics: ['bgp'],
        exclude_regex: '',
        direction: 'desc',
        limit: 500,
      });

      expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/monitoring/logs/export');
      expect(fetchMock.mock.calls[0][1]?.headers).toEqual({
        Accept: 'text/csv, application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'test-csrf-token',
      });
      expect(JSON.parse(String(fetchMock.mock.calls[0][1]?.body))).toEqual({
        format: 'csv',
        topics: ['bgp'],
        direction: 'desc',
        limit: 500,
      });
      expect(result.filename).toBe('core-logs-2026.csv');
      expect(result.blob).toBeInstanceOf(Blob);
      expect(await result.blob.text()).toContain('hello');
    });

    it('parses RFC 5987 UTF-8 filenames and falls back on malformed encoding or missing header', async () => {
      fetchMock
        .mockResolvedValueOnce(
          new Response('[]', {
            status: 200,
            headers: {
              'Content-Disposition': "attachment; filename*=UTF-8''core%20router%20logs.json",
            },
          }),
        )
        .mockResolvedValueOnce(
          new Response('[]', {
            status: 200,
            headers: {
              'Content-Disposition': 'attachment; filename="%E0%A4%A.json"',
            },
          }),
        )
        .mockResolvedValueOnce(new Response('[]', { status: 200 }));

      const decoded = await exportMonitoringLogs({ format: 'json' });
      expect(decoded.filename).toBe('core router logs.json');
      expect(fetchMock.mock.calls[0][1]?.headers).toEqual({
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'test-csrf-token',
      });

      const malformed = await exportMonitoringLogs({ format: 'json' });
      expect(malformed.filename).toBe('%E0%A4%A.json');

      const fallback = await exportMonitoringLogs({ format: 'json' });
      expect(fallback.filename).toMatch(/^theia-logs-\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}\.json$/);
    });
  });

  describe('saved log queries CRUD', () => {
    const sampleQuery: SavedLogQuery = {
      id: 'q/1',
      name: 'Core BGP Flaps',
      description: 'Tracks BGP state transitions',
      filters: { scope_type: 'fleet', topics: ['bgp'], range_preset: '1h', step: '5m' },
      created_by: 'u-1',
      created_by_username: 'alice',
      is_shared: true,
      can_edit: true,
      created_at: '2026-12-31T00:00:00Z',
      updated_at: '2026-12-31T00:00:00Z',
    };

    it('fetches saved queries and returns empty array when items are absent', async () => {
      fetchMock
        .mockResolvedValueOnce(jsonResponse({ items: [sampleQuery] }))
        .mockResolvedValueOnce(jsonResponse({}));

      expect(await fetchSavedLogQueries()).toEqual([sampleQuery]);
      expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/monitoring/logs/saved-queries');
      expect(await fetchSavedLogQueries()).toEqual([]);
    });

    it('creates, updates (URL-encoding id), and deletes saved log queries', async () => {
      fetchMock
        .mockResolvedValueOnce(jsonResponse(sampleQuery, { status: 201 }))
        .mockResolvedValueOnce(jsonResponse({ ...sampleQuery, name: 'Updated Query' }))
        .mockResolvedValueOnce(new Response(null, { status: 204 }));

      const created = await createSavedLogQuery({
        name: '  Core BGP Flaps  ',
        description: '  Tracks BGP state transitions  ',
        is_shared: true,
        filters: {
          scope_type: 'fleet',
          topics: [' bgp '],
          range_preset: '1h',
          step: '5m',
          group_by: 'topic',
        },
      });
      expect(created).toEqual(sampleQuery);
      expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/monitoring/logs/saved-queries');
      expect(fetchMock.mock.calls[0][1]?.method).toBe('POST');
      expect(fetchMock.mock.calls[0][1]?.headers).toEqual({
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'test-csrf-token',
      });
      expect(JSON.parse(String(fetchMock.mock.calls[0][1]?.body))).toEqual({
        name: 'Core BGP Flaps',
        description: 'Tracks BGP state transitions',
        is_shared: true,
        filters: {
          scope_type: 'fleet',
          topics: ['bgp'],
          range_preset: '1h',
          step: '5m',
          group_by: 'topic',
        },
      });

      const updated = await updateSavedLogQuery('q/1', {
        name: ' Updated Query ',
        filters: { scope_type: 'vendor', vendors: [' mikrotik '] },
      });
      expect(updated.name).toBe('Updated Query');
      expect(fetchMock.mock.calls[1][0]).toBe('/api/v1/monitoring/logs/saved-queries/q%2F1');
      expect(fetchMock.mock.calls[1][1]?.method).toBe('PUT');
      expect(JSON.parse(String(fetchMock.mock.calls[1][1]?.body))).toEqual({
        name: 'Updated Query',
        description: '',
        filters: { scope_type: 'vendor', vendors: ['mikrotik'] },
      });

      await deleteSavedLogQuery('q/1');
      expect(fetchMock.mock.calls[2][0]).toBe('/api/v1/monitoring/logs/saved-queries/q%2F1');
      expect(fetchMock.mock.calls[2][1]?.method).toBe('DELETE');
    });

    it('strips blank filter keys and default syslog source_type while keeping defined UI preset fields', async () => {
      fetchMock
        .mockResolvedValueOnce(jsonResponse(sampleQuery, { status: 201 }))
        .mockResolvedValueOnce(jsonResponse(sampleQuery));

      await createSavedLogQuery({
        name: 'Clean Filters',
        filters: {
          source_type: 'syslog',
          device_ids: [' ', ''],
          area_ids: [],
          exclude_regex: '',
          include_regex: '  bgp  ',
          search: '   ',
          scope_type: 'fleet',
          range_preset: '6h',
          step: '5m',
          group_by: 'severity',
        },
      });

      expect(JSON.parse(String(fetchMock.mock.calls[0][1]?.body))).toEqual({
        name: 'Clean Filters',
        description: '',
        filters: {
          include_regex: 'bgp',
          scope_type: 'fleet',
          range_preset: '6h',
          step: '5m',
          group_by: 'severity',
        },
      });

      await updateSavedLogQuery('q-2', {
        name: 'Clean Update',
        filters: {
          source_type: 'syslog',
          device_ids: [''],
          exclude_regex: '   ',
          range_preset: '   ',
          step: '',
        },
      });

      expect(JSON.parse(String(fetchMock.mock.calls[1][1]?.body))).toEqual({
        name: 'Clean Update',
        description: '',
        filters: {},
      });
    });
  });

  describe('syslog settings', () => {
    const sampleSettings: SyslogSettingsResponse = {
      unknown_ip_policy: 'allowlist',
      allowed_cidrs: ['10.0.0.0/8'],
      rate_limit_per_ip: 200,
      rate_burst_per_ip: 500,
      app_logs_enabled: true,
      runtime: {
        victorialogs_configured: true,
        syslog_enabled: true,
        udp_listen_addr: ':5514',
        tcp_listen_addr: ':5514',
      },
    };

    it('fetches and updates syslog settings with CSRF header', async () => {
      fetchMock
        .mockResolvedValueOnce(jsonResponse(sampleSettings))
        .mockResolvedValueOnce(jsonResponse(sampleSettings));

      expect(await fetchSyslogSettings()).toEqual(sampleSettings);
      expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/monitoring/syslog/settings');

      const payload = {
        unknown_ip_policy: 'allowlist' as const,
        allowed_cidrs: ['10.0.0.0/8'],
        rate_limit_per_ip: 200,
        rate_burst_per_ip: 500,
        app_logs_enabled: true,
      };
      expect(await updateSyslogSettings(payload)).toEqual(sampleSettings);
      expect(fetchMock.mock.calls[1][0]).toBe('/api/v1/monitoring/syslog/settings');
      expect(fetchMock.mock.calls[1][1]?.method).toBe('PUT');
      expect(fetchMock.mock.calls[1][1]?.headers).toEqual({
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'test-csrf-token',
      });
      expect(JSON.parse(String(fetchMock.mock.calls[1][1]?.body))).toEqual(payload);
    });
  });

  describe('buildLogTailUrl', () => {
    it('omits empty regexes and default syslog source_type', () => {
      expect(
        buildLogTailUrl({
          source_type: 'syslog',
          include_regex: '  ',
          exclude_regex: '',
          topics: [],
        }),
      ).toBe('/api/v1/monitoring/logs/tail');
    });

    it('includes source_type when system logs are toggled and encodes active params', () => {
      const url = buildLogTailUrl({
        source_type: 'all',
        device_ids: ['dev-1', 'dev-2'],
        area_ids: ['area-1'],
        map_id: 'map-1',
        vendors: ['mikrotik'],
        severities: ['critical', 'error'],
        topics: ['bgp', 'interface'],
        source_ip: '10.0.0.1',
        search: 'down',
        include_regex: 'ether[12]',
        exclude_regex: '   ',
        start_offset: '30s',
        refresh_interval: '1s',
      });
      const parsed = new URL(url, 'http://localhost');
      expect(parsed.pathname).toBe('/api/v1/monitoring/logs/tail');
      expect(parsed.searchParams.get('source_type')).toBe('all');
      expect(parsed.searchParams.get('device_ids')).toBe('dev-1,dev-2');
      expect(parsed.searchParams.get('area_ids')).toBe('area-1');
      expect(parsed.searchParams.get('map_id')).toBe('map-1');
      expect(parsed.searchParams.get('vendors')).toBe('mikrotik');
      expect(parsed.searchParams.get('severities')).toBe('critical,error');
      expect(parsed.searchParams.get('topics')).toBe('bgp,interface');
      expect(parsed.searchParams.get('source_ip')).toBe('10.0.0.1');
      expect(parsed.searchParams.get('search')).toBe('down');
      expect(parsed.searchParams.get('include_regex')).toBe('ether[12]');
      expect(parsed.searchParams.has('exclude_regex')).toBe(false);
      expect(parsed.searchParams.get('start_offset')).toBe('30s');
      expect(parsed.searchParams.get('refresh_interval')).toBe('1s');
    });
  });

  describe('error mapping', () => {
    it('maps 503 victorialogs_not_configured to VictoriaLogsNotConfiguredError across endpoints', async () => {
      const payload = {
        code: 'victorialogs_not_configured',
        error: 'VictoriaLogs URL is not set',
      };
      fetchMock
        .mockResolvedValueOnce(jsonResponse(payload, { status: 503, statusText: 'Unavailable' }))
        .mockResolvedValueOnce(jsonResponse(payload, { status: 503, statusText: 'Unavailable' }))
        .mockResolvedValueOnce(jsonResponse(payload, { status: 503, statusText: 'Unavailable' }))
        .mockResolvedValueOnce(jsonResponse(payload, { status: 503, statusText: 'Unavailable' }));

      for (const call of [
        () => queryMonitoringLogs({}),
        () => fetchMonitoringLogHistogram({}),
        () => fetchMonitoringLogAggregations({}),
        () => exportMonitoringLogs({ format: 'csv' }),
      ]) {
        const err = await call().catch((e: unknown) => e);
        expect(err).toBeInstanceOf(VictoriaLogsNotConfiguredError);
        expect(err).toBeInstanceOf(ApiHttpError);
        expect((err as VictoriaLogsNotConfiguredError).status).toBe(503);
        expect((err as VictoriaLogsNotConfiguredError).name).toBe('VictoriaLogsNotConfiguredError');
        expect((err as VictoriaLogsNotConfiguredError).message).toBe('VictoriaLogs URL is not set');
      }
    });

    it('maps generic 503 to ServerError, 400 to ValidationError, and 403 to ApiHttpError', async () => {
      fetchMock
        .mockResolvedValueOnce(
          jsonResponse({ error: 'backend down (ref: abc-123)' }, { status: 503 }),
        )
        .mockResolvedValueOnce(jsonResponse({ error: 'invalid regex' }, { status: 400 }))
        .mockResolvedValueOnce(jsonResponse({ error: 'forbidden' }, { status: 403 }));

      await expect(queryMonitoringLogs({})).rejects.toBeInstanceOf(ServerError);
      await expect(fetchMonitoringLogHistogram({})).rejects.toBeInstanceOf(ValidationError);
      const forbidden = await fetchMonitoringLogAggregations({}).catch((e: unknown) => e);
      expect(forbidden).toBeInstanceOf(ApiHttpError);
      expect((forbidden as ApiHttpError).status).toBe(403);
    });
  });
});
