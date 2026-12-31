/**
 * Unit tests for Milestone 4 Monitoring Dashboards API client: list filters, presets,
 * CRUD, clone, AbortSignal propagation, and HTTP error mapping.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { setDocumentCookie } from '../test/documentCookie';
import { ApiHttpError, ServerError, ValidationError } from './errors';
import {
  cloneMonitoringDashboard,
  createMonitoringDashboard,
  type DashboardSpec,
  deleteMonitoringDashboard,
  exportMonitoringDashboard,
  getMonitoringDashboard,
  type ImportDashboardResult,
  importMonitoringDashboard,
  listMonitoringDashboardPresets,
  listMonitoringDashboards,
  type MonitoringDashboard,
  type MonitoringDashboardSummary,
  type NativeDashboardExportEnvelope,
  previewMonitoringDashboardImport,
  updateMonitoringDashboard,
} from './monitoringDashboards';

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

function makeSpec(): DashboardSpec {
  return {
    time_range: { from: 'now-1h', to: 'now' },
    refresh: '30s',
    timezone: 'browser',
    variables: [],
    panels: [
      {
        id: 'p1',
        type: 'stat',
        title: 'Devices Up',
        grid_pos: { x: 0, y: 0, w: 6, h: 4 },
        targets: [{ ref_id: 'A', kind: 'metrics', expr: 'theia_fleet_devices_total{status="up"}' }],
      },
    ],
  };
}

function makeSummary(
  overrides: Partial<MonitoringDashboardSummary> = {},
): MonitoringDashboardSummary {
  return {
    id: 'dash-1',
    uid: 'custom-noc',
    title: 'Custom NOC',
    description: 'Core backbone overview',
    folder: 'Operations',
    tags: ['noc', 'core'],
    is_builtin: false,
    builtin_version: 0,
    schema_version: 1,
    panel_count: 1,
    created_at: '2026-12-31T00:00:00Z',
    updated_at: '2026-12-31T00:00:00Z',
    ...overrides,
  };
}

function makeDashboard(overrides: Partial<MonitoringDashboard> = {}): MonitoringDashboard {
  return {
    ...makeSummary(),
    spec: makeSpec(),
    ...overrides,
  };
}

function parseJsonBody(init?: RequestInit): unknown {
  return init?.body ? JSON.parse(String(init.body)) : undefined;
}

describe('monitoringDashboards API', () => {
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

  describe('list, presets, and get', () => {
    it('lists dashboards with items and folders when no filters are supplied', async () => {
      const payload = {
        items: [makeSummary()],
        folders: ['Built-in', 'Operations'],
      };
      fetchMock.mockResolvedValueOnce(jsonResponse(payload));

      const result = await listMonitoringDashboards();

      expect(fetchMock).toHaveBeenCalledWith('/api/v1/monitoring/dashboards', {
        headers: { Accept: 'application/json' },
      });
      expect(result.items).toHaveLength(1);
      expect(result.folders).toEqual(['Built-in', 'Operations']);
    });

    it('encodes trimmed folder, tag, search, and builtin filters and omits blank values', async () => {
      fetchMock.mockResolvedValueOnce(jsonResponse({ items: [], folders: [] }));

      await listMonitoringDashboards({
        folder: '  Operations  ',
        tag: ' mikrotik ',
        search: ' core router ',
        builtin: false,
      });

      const [url] = fetchMock.mock.calls[0];
      expect(url).toBe(
        '/api/v1/monitoring/dashboards?folder=Operations&tag=mikrotik&search=core+router&builtin=false',
      );

      fetchMock.mockResolvedValueOnce(jsonResponse({ items: [], folders: [] }));
      await listMonitoringDashboards({
        folder: '   ',
        tag: '',
        search: '  ',
        builtin: true,
      });
      expect(fetchMock.mock.calls[1][0]).toBe('/api/v1/monitoring/dashboards?builtin=true');
    });

    it('lists built-in dashboard presets', async () => {
      const preset = makeSummary({
        id: 'builtin-fleet-overview',
        uid: 'builtin-fleet-overview',
        is_builtin: true,
        builtin_version: 1,
      });
      fetchMock.mockResolvedValueOnce(jsonResponse({ items: [preset] }));

      const result = await listMonitoringDashboardPresets();

      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/monitoring/dashboards/presets',
        expect.objectContaining({ headers: { Accept: 'application/json' } }),
      );
      expect(result.items).toEqual([preset]);
    });

    it('fetches a single dashboard with URL-encoded id or uid', async () => {
      const dashboard = makeDashboard({ uid: 'team/noc overview' });
      fetchMock.mockResolvedValueOnce(jsonResponse(dashboard));

      const result = await getMonitoringDashboard('team/noc overview');

      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/monitoring/dashboards/team%2Fnoc%20overview',
        expect.any(Object),
      );
      expect(result).toEqual(dashboard);
    });
  });

  describe('create, update, delete, and clone', () => {
    it('creates a custom dashboard via POST with CSRF header', async () => {
      const input = {
        uid: 'custom-noc',
        title: 'Custom NOC',
        folder: 'Operations',
        tags: ['noc'],
        spec: makeSpec(),
      };
      const created = makeDashboard();
      fetchMock.mockResolvedValueOnce(jsonResponse(created, { status: 201 }));

      const result = await createMonitoringDashboard(input);

      const [url, init] = fetchMock.mock.calls[0];
      expect(url).toBe('/api/v1/monitoring/dashboards');
      expect(init?.method).toBe('POST');
      expect(init?.headers).toEqual({
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'test-csrf-token',
      });
      expect(parseJsonBody(init)).toEqual(input);
      expect(result).toEqual(created);
    });

    it('updates a dashboard via PUT with encoded id/uid', async () => {
      const updated = makeDashboard({ title: 'Updated NOC' });
      fetchMock.mockResolvedValueOnce(jsonResponse(updated));

      const result = await updateMonitoringDashboard('dash/1', {
        title: 'Updated NOC',
        folder: 'Core',
      });

      const [url, init] = fetchMock.mock.calls[0];
      expect(url).toBe('/api/v1/monitoring/dashboards/dash%2F1');
      expect(init?.method).toBe('PUT');
      expect(init?.headers).toEqual({
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'test-csrf-token',
      });
      expect(parseJsonBody(init)).toEqual({ title: 'Updated NOC', folder: 'Core' });
      expect(result.title).toBe('Updated NOC');
    });

    it('deletes a dashboard via DELETE and resolves void on 204', async () => {
      fetchMock.mockResolvedValueOnce(
        new Response(null, { status: 204, statusText: 'No Content' }),
      );

      await expect(deleteMonitoringDashboard('dash/1')).resolves.toBeUndefined();

      const [url, init] = fetchMock.mock.calls[0];
      expect(url).toBe('/api/v1/monitoring/dashboards/dash%2F1');
      expect(init?.method).toBe('DELETE');
      expect(init?.body).toBeUndefined();
      expect(init?.headers).toMatchObject({ 'X-CSRF-Token': 'test-csrf-token' });
    });

    it('clones a dashboard with explicit input and defaults body to {} when omitted', async () => {
      const cloned = makeDashboard({ id: 'dash-2', uid: 'builtin-copy', title: 'Fleet Copy' });
      fetchMock.mockResolvedValueOnce(jsonResponse(cloned, { status: 201 }));

      const res1 = await cloneMonitoringDashboard('builtin-fleet-overview', {
        title: 'Fleet Copy',
        folder: 'Custom',
      });
      expect(fetchMock.mock.calls[0][0]).toBe(
        '/api/v1/monitoring/dashboards/builtin-fleet-overview/clone',
      );
      expect(fetchMock.mock.calls[0][1]?.method).toBe('POST');
      expect(parseJsonBody(fetchMock.mock.calls[0][1])).toEqual({
        title: 'Fleet Copy',
        folder: 'Custom',
      });
      expect(res1).toEqual(cloned);

      fetchMock.mockResolvedValueOnce(jsonResponse(cloned, { status: 201 }));
      await cloneMonitoringDashboard('builtin/fleet');
      expect(fetchMock.mock.calls[1][0]).toBe(
        '/api/v1/monitoring/dashboards/builtin%2Ffleet/clone',
      );
      expect(parseJsonBody(fetchMock.mock.calls[1][1])).toEqual({});
    });
  });

  describe('abort signal propagation', () => {
    it('forwards caller AbortSignal to every endpoint call', async () => {
      const controller = new AbortController();
      const opts = { signal: controller.signal };

      fetchMock
        .mockResolvedValueOnce(jsonResponse({ items: [], folders: [] }))
        .mockResolvedValueOnce(jsonResponse({ items: [] }))
        .mockResolvedValueOnce(jsonResponse(makeDashboard()))
        .mockResolvedValueOnce(jsonResponse(makeDashboard(), { status: 201 }))
        .mockResolvedValueOnce(jsonResponse(makeDashboard()))
        .mockResolvedValueOnce(new Response(null, { status: 204 }))
        .mockResolvedValueOnce(jsonResponse(makeDashboard(), { status: 201 }));

      await listMonitoringDashboards(undefined, opts);
      await listMonitoringDashboardPresets(opts);
      await getMonitoringDashboard('dash-1', opts);
      await createMonitoringDashboard({ title: 'New', spec: makeSpec() }, opts);
      await updateMonitoringDashboard('dash-1', { title: 'Edited' }, opts);
      await deleteMonitoringDashboard('dash-1', opts);
      await cloneMonitoringDashboard('dash-1', undefined, opts);

      expect(fetchMock).toHaveBeenCalledTimes(7);
      for (const [, init] of fetchMock.mock.calls) {
        expect(init?.signal).toBe(controller.signal);
      }
    });

    it('propagates abort errors when caller aborts an in-flight request', async () => {
      const controller = new AbortController();
      controller.abort(new DOMException('Cancelled', 'AbortError'));
      fetchMock.mockImplementationOnce(async (_url, init) => {
        if (init?.signal?.aborted) {
          throw init.signal.reason;
        }
        return jsonResponse({ items: [], folders: [] });
      });

      await expect(
        listMonitoringDashboards(undefined, { signal: controller.signal }),
      ).rejects.toThrow('Cancelled');
    });
  });

  describe('HTTP error mapping', () => {
    it('maps 400 builtin_dashboard_protected to ValidationError', async () => {
      fetchMock.mockResolvedValueOnce(
        jsonResponse(
          { error: 'builtin_dashboard_protected', code: 'builtin_dashboard_protected' },
          { status: 400, statusText: 'Bad Request' },
        ),
      );

      let caught: unknown;
      try {
        await deleteMonitoringDashboard('builtin-fleet-overview');
      } catch (err) {
        caught = err;
      }

      expect(caught).toBeInstanceOf(ValidationError);
      expect((caught as ValidationError).message).toBe('builtin_dashboard_protected');
    });

    it('maps 403 insufficient permissions to ApiHttpError with status 403', async () => {
      fetchMock.mockResolvedValueOnce(
        jsonResponse(
          { error: 'insufficient_permissions' },
          { status: 403, statusText: 'Forbidden' },
        ),
      );

      let caught: unknown;
      try {
        await getMonitoringDashboard('builtin-theia-metrics');
      } catch (err) {
        caught = err;
      }

      expect(caught).toBeInstanceOf(ApiHttpError);
      const httpErr = caught as ApiHttpError;
      expect(httpErr.status).toBe(403);
      expect(httpErr.path).toBe('/api/v1/monitoring/dashboards/builtin-theia-metrics');
      expect(httpErr.message).toContain('403');
      expect(httpErr.message).toContain('insufficient_permissions');
    });

    it('maps 404 missing dashboard to ApiHttpError with status 404', async () => {
      fetchMock.mockResolvedValueOnce(
        jsonResponse({ error: 'dashboard not found' }, { status: 404, statusText: 'Not Found' }),
      );

      let caught: unknown;
      try {
        await getMonitoringDashboard('missing-id');
      } catch (err) {
        caught = err;
      }

      expect(caught).toBeInstanceOf(ApiHttpError);
      const httpErr = caught as ApiHttpError;
      expect(httpErr.status).toBe(404);
      expect(httpErr.path).toBe('/api/v1/monitoring/dashboards/missing-id');
      expect(httpErr.message).toContain('404');
      expect(httpErr.message).toContain('dashboard not found');
    });

    it('maps 409 conflict to ValidationError', async () => {
      fetchMock.mockResolvedValueOnce(
        jsonResponse(
          { error: 'dashboard uid already exists' },
          { status: 409, statusText: 'Conflict' },
        ),
      );

      let caught: unknown;
      try {
        await createMonitoringDashboard({ uid: 'dup', title: 'Dup', spec: makeSpec() });
      } catch (err) {
        caught = err;
      }

      expect(caught).toBeInstanceOf(ValidationError);
      expect((caught as ValidationError).message).toBe('dashboard uid already exists');
    });

    it('maps 500 responses to ServerError preserving correlation ref', async () => {
      fetchMock.mockResolvedValueOnce(
        jsonResponse(
          { error: 'database exploded (ref: req-42)' },
          { status: 500, statusText: 'Internal Server Error' },
        ),
      );

      let caught: unknown;
      try {
        await listMonitoringDashboards();
      } catch (err) {
        caught = err;
      }

      expect(caught).toBeInstanceOf(ServerError);
      expect((caught as ServerError).correlationId).toBe('req-42');
    });
  });

  describe('export and import', () => {
    function makeExportEnvelope(
      overrides: Partial<NativeDashboardExportEnvelope> = {},
    ): NativeDashboardExportEnvelope {
      return {
        format: 'theia.monitoring.dashboard',
        version: 1,
        exported_at: '2026-12-31T05:00:00Z',
        dashboard: {
          uid: 'custom-noc',
          title: 'Custom NOC',
          description: 'Core backbone overview',
          folder: 'Operations',
          tags: ['noc', 'core'],
          schema_version: 1,
          spec: makeSpec(),
        },
        ...overrides,
      };
    }

    function makeImportResult(
      overrides: Partial<ImportDashboardResult> = {},
    ): ImportDashboardResult {
      return {
        source_format: 'grafana',
        grafana_schema_version: 42,
        uid_conflict: false,
        existing_dashboard_is_builtin: false,
        overwritten: false,
        dashboard: makeDashboard({ uid: 'imported-noc', title: 'Imported NOC' }),
        summary: {
          panels_total: 4,
          panels_imported: 3,
          panels_skipped: 1,
          rows_imported: 1,
          variables_imported: 2,
          targets_imported: 5,
        },
        warnings: [
          {
            code: 'unsupported_panel_type',
            path: 'panels[3]',
            panel_id: '99',
            panel_title: 'Geo Map',
            message: 'Panel type geomap is not supported and was skipped.',
          },
        ],
        ...overrides,
      };
    }

    it('exports a dashboard envelope via GET with URL-encoded id/uid and AbortSignal', async () => {
      const controller = new AbortController();
      const envelope = makeExportEnvelope();
      fetchMock.mockResolvedValueOnce(jsonResponse(envelope));

      const result = await exportMonitoringDashboard('team/noc overview', {
        signal: controller.signal,
      });

      const [url, init] = fetchMock.mock.calls[0];
      expect(url).toBe('/api/v1/monitoring/dashboards/team%2Fnoc%20overview/export');
      expect(init?.method).toBeUndefined();
      expect(init?.signal).toBe(controller.signal);
      expect(init?.headers).toEqual({ Accept: 'application/json' });
      expect(result).toEqual(envelope);
    });

    it('maps export HTTP errors cleanly', async () => {
      fetchMock.mockResolvedValueOnce(
        jsonResponse({ error: 'dashboard not found' }, { status: 404, statusText: 'Not Found' }),
      );

      let caught: unknown;
      try {
        await exportMonitoringDashboard('missing-uid');
      } catch (err) {
        caught = err;
      }

      expect(caught).toBeInstanceOf(ApiHttpError);
      expect((caught as ApiHttpError).status).toBe(404);
      expect((caught as ApiHttpError).path).toBe(
        '/api/v1/monitoring/dashboards/missing-uid/export',
      );
    });

    it('previews a dashboard import via POST with payload and returns reconciled result', async () => {
      const controller = new AbortController();
      const input = {
        format: 'auto' as const,
        folder: 'Imported',
        title: 'Grafana Core NOC',
        uid: 'grafana-core',
        payload: { title: 'Core NOC', schemaVersion: 42, panels: [] },
      };
      const expected = makeImportResult({
        uid_conflict: true,
        existing_dashboard_is_builtin: false,
      });
      fetchMock.mockResolvedValueOnce(jsonResponse(expected));

      const result = await previewMonitoringDashboardImport(input, {
        signal: controller.signal,
      });

      const [url, init] = fetchMock.mock.calls[0];
      expect(url).toBe('/api/v1/monitoring/dashboards/import/preview');
      expect(init?.method).toBe('POST');
      expect(init?.signal).toBe(controller.signal);
      expect(init?.headers).toEqual({
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'test-csrf-token',
      });
      expect(parseJsonBody(init)).toEqual(input);
      expect(result).toEqual(expected);
      expect(result.grafana_schema_version).toBe(42);
      expect(result.uid_conflict).toBe(true);
      expect(result.warnings).toHaveLength(1);
    });

    it('maps preview validation errors to ValidationError', async () => {
      fetchMock.mockResolvedValueOnce(
        jsonResponse(
          { error: 'invalid dashboard payload' },
          { status: 400, statusText: 'Bad Request' },
        ),
      );

      await expect(
        previewMonitoringDashboardImport({ format: 'grafana', payload: { panels: 'bad' } }),
      ).rejects.toBeInstanceOf(ValidationError);
    });

    it('imports a dashboard via POST with overwrite flag and returns reconciled result', async () => {
      const controller = new AbortController();
      const input = {
        format: 'native' as const,
        folder: 'Operations',
        title: 'Overwritten NOC',
        uid: 'custom-noc',
        overwrite: true,
        payload: makeExportEnvelope(),
      };
      const expected = makeImportResult({
        source_format: 'native',
        grafana_schema_version: undefined,
        overwritten: true,
        warnings: [],
      });
      fetchMock.mockResolvedValueOnce(jsonResponse(expected, { status: 201 }));

      const result = await importMonitoringDashboard(input, {
        signal: controller.signal,
      });

      const [url, init] = fetchMock.mock.calls[0];
      expect(url).toBe('/api/v1/monitoring/dashboards/import');
      expect(init?.method).toBe('POST');
      expect(init?.signal).toBe(controller.signal);
      expect(init?.headers).toEqual({
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'test-csrf-token',
      });
      expect(parseJsonBody(init)).toEqual(input);
      expect(result).toEqual(expected);
      expect(result.overwritten).toBe(true);
    });

    it('maps built-in overwrite conflict and forbidden import errors cleanly', async () => {
      fetchMock.mockResolvedValueOnce(
        jsonResponse(
          { error: 'builtin_dashboard_protected' },
          { status: 400, statusText: 'Bad Request' },
        ),
      );
      await expect(
        importMonitoringDashboard({
          uid: 'builtin-fleet-overview',
          overwrite: true,
          payload: {},
        }),
      ).rejects.toBeInstanceOf(ValidationError);

      fetchMock.mockResolvedValueOnce(
        jsonResponse(
          { error: 'insufficient_permissions' },
          { status: 403, statusText: 'Forbidden' },
        ),
      );
      let forbiddenErr: unknown;
      try {
        await importMonitoringDashboard({ payload: {} });
      } catch (err) {
        forbiddenErr = err;
      }
      expect(forbiddenErr).toBeInstanceOf(ApiHttpError);
      expect((forbiddenErr as ApiHttpError).status).toBe(403);
    });
  });
});
