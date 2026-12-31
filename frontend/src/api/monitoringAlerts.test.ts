/**
 * Unit tests for Milestone 6 Monitoring Alerting API client:
 * covers all 17 endpoint helpers, URL/query encoding, request bodies, CSRF headers,
 * and defensive normalization of active alerts, history, rules, dry-runs, silences,
 * and full/redacted notification channels.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { setDocumentCookie } from '../test/documentCookie';
import {
  type ActiveAlertIncident,
  type ActiveAlertsResponse,
  type AlertHistoryEntry,
  type AlertRule,
  type AlertRuleTestResult,
  type AlertSilence,
  createMonitoringAlertRule,
  createMonitoringAlertSilence,
  createNotificationChannel,
  deleteMonitoringAlertRule,
  deleteNotificationChannel,
  expireMonitoringAlertSilence,
  fetchActiveMonitoringAlerts,
  fetchMonitoringAlertHistory,
  listMonitoringAlertRules,
  listMonitoringAlertSilences,
  listNotificationChannels,
  type NotificationChannel,
  testMonitoringAlertRuleById,
  testMonitoringAlertRuleDraft,
  testNotificationChannel,
  testNotificationChannelDraft,
  updateMonitoringAlertRule,
  updateNotificationChannel,
} from './monitoringAlerts';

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

function parseJsonBody(init?: RequestInit): unknown {
  return init?.body ? JSON.parse(String(init.body)) : undefined;
}

function makeRule(overrides: Partial<AlertRule> = {}): AlertRule {
  return {
    id: 'rule-1',
    uid: 'builtin-high-cpu',
    name: 'High CPU',
    description: 'Sustained CPU usage above 85%',
    rule_group: 'device-health',
    kind: 'metric',
    query_expr: 'theia_device_cpu_utilization_percent',
    condition: { operator: '>', threshold: 85, resolve_threshold: 75 },
    eval_interval_seconds: 60,
    for_seconds: 300,
    resolve_for_seconds: 60,
    repeat_interval_seconds: 14400,
    severity: 'warning',
    labels: { team: 'noc' },
    annotations: { summary: 'CPU high on {{ $labels.hostname }}' },
    channel_ids: ['ch-1'],
    notify_on_resolve: true,
    enabled: true,
    is_builtin: true,
    builtin_version: 1,
    created_at: '2026-12-31T00:00:00Z',
    updated_at: '2026-12-31T00:00:00Z',
    ...overrides,
  };
}

function makeIncident(overrides: Partial<ActiveAlertIncident> = {}): ActiveAlertIncident {
  return {
    id: 'inc-1',
    rule_id: 'rule-1',
    rule_uid: 'builtin-high-cpu',
    rule_name: 'High CPU',
    rule_group: 'device-health',
    kind: 'metric',
    is_builtin: true,
    fingerprint: 'fp-1',
    state: 'firing',
    severity: 'critical',
    device_id: 'dev-1',
    hostname: 'core-rtr-01',
    labels: { hostname: 'core-rtr-01' },
    annotations: { summary: 'CPU at 94%' },
    summary: 'CPU at 94%',
    value: 94.2,
    firing_since: '2026-12-31T05:00:00Z',
    last_eval_at: '2026-12-31T06:00:00Z',
    silenced: false,
    silence_ids: [],
    updated_at: '2026-12-31T06:00:00Z',
    ...overrides,
  };
}

function makeHistoryEntry(overrides: Partial<AlertHistoryEntry> = {}): AlertHistoryEntry {
  return {
    id: 'hist-1',
    rule_id: 'rule-1',
    rule_uid: 'builtin-high-cpu',
    rule_name: 'High CPU',
    fingerprint: 'fp-1',
    event_type: 'firing',
    previous_state: 'pending',
    state: 'firing',
    severity: 'critical',
    device_id: 'dev-1',
    hostname: 'core-rtr-01',
    summary: 'CPU crossed 85%',
    value: 91.5,
    labels: { hostname: 'core-rtr-01' },
    details: { channel_name: 'NOC Webhook', latency_ms: 42 },
    created_at: '2026-12-31T05:00:00Z',
    ...overrides,
  };
}

function makeSilence(overrides: Partial<AlertSilence> = {}): AlertSilence {
  return {
    id: 'sil-1',
    comment: 'Scheduled RouterOS upgrade',
    rule_id: 'rule-1',
    rule_name: 'High CPU',
    device_id: 'dev-1',
    device_hostname: 'core-rtr-01',
    matchers: [{ name: 'if_name', operator: '=', value: 'ether1' }],
    starts_at: '2026-12-31T05:00:00Z',
    ends_at: '2026-12-31T07:00:00Z',
    expired_at: null,
    active: true,
    created_by: 'user-1',
    created_by_username: 'admin',
    created_at: '2026-12-31T05:00:00Z',
    updated_at: '2026-12-31T05:00:00Z',
    ...overrides,
  };
}

function makeChannel(overrides: Partial<NotificationChannel> = {}): NotificationChannel {
  return {
    id: 'ch-1',
    name: 'NOC Webhook',
    type: 'webhook',
    enabled: true,
    config: {
      webhook_url: 'https://hooks.internal.example/alerts',
      webhook_method: 'POST',
      webhook_headers: { 'X-Team': 'noc' },
      tls_skip_verify: false,
    },
    has_secret: true,
    created_at: '2026-12-31T00:00:00Z',
    updated_at: '2026-12-31T00:00:00Z',
    ...overrides,
  };
}

describe('monitoringAlerts API', () => {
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

  describe('active alerts and history', () => {
    it('fetches and defensively normalizes ActiveAlertsResponse', async () => {
      const payload = {
        native: [
          {
            ...makeIncident(),
            rule_uid: undefined,
            rule_group: null,
            is_builtin: 1,
            labels: { hostname: 'core-rtr-01', bad: 42 },
            annotations: ['not-a-record'],
            summary: undefined,
            silenced: 0,
            silence_ids: ['sil-1', 99],
          },
        ],
        external: [
          {
            device_id: 'dev-2',
            hostname: 'edge-02',
            severity: undefined,
            alert_name: undefined,
            state: undefined,
            summary: null,
            labels: { instance: '10.0.0.2:9100', numeric: 7 },
          },
        ],
        counts: {
          firing: 2,
          pending: 'invalid',
          silenced: 1,
          external_firing: 3,
        },
      };
      fetchMock
        .mockResolvedValueOnce(jsonResponse(payload))
        .mockResolvedValueOnce(jsonResponse(null));

      const res = await fetchActiveMonitoringAlerts();
      expect(fetchMock).toHaveBeenNthCalledWith(
        1,
        '/api/v1/monitoring/alerts/active',
        expect.any(Object),
      );
      expect(res.native[0]).toMatchObject({
        rule_uid: '',
        rule_group: '',
        is_builtin: true,
        labels: { hostname: 'core-rtr-01' },
        annotations: {},
        summary: '',
        silenced: false,
        silence_ids: ['sil-1'],
      });
      expect(res.external[0]).toMatchObject({
        device_id: 'dev-2',
        hostname: 'edge-02',
        severity: 'warning',
        alert_name: '',
        state: 'firing',
        summary: '',
        labels: { instance: '10.0.0.2:9100' },
      });
      expect(res.counts).toEqual({
        firing: 2,
        pending: 0,
        silenced: 1,
        external_firing: 3,
      } satisfies ActiveAlertsResponse['counts']);

      const empty = await fetchActiveMonitoringAlerts();
      expect(empty).toEqual({
        native: [],
        external: [],
        counts: { firing: 0, pending: 0, silenced: 0, external_firing: 0 },
      });
    });

    it('encodes AlertHistoryQuery parameters and normalizes AlertHistoryResponse defaults', async () => {
      fetchMock
        .mockResolvedValueOnce(
          jsonResponse({
            items: [
              {
                ...makeHistoryEntry(),
                rule_uid: null,
                rule_name: undefined,
                previous_state: 123,
                state: null,
                summary: undefined,
                labels: { env: 'prod', count: 5 },
                details: ['bad'],
              },
            ],
            total: 120,
            limit: 25,
            offset: 50,
            retention_days: 90,
          }),
        )
        .mockResolvedValueOnce(jsonResponse(null));

      const filtered = await fetchMonitoringAlertHistory({
        rule_id: ' rule-1 ',
        device_id: ' dev-1 ',
        severity: 'critical',
        event_type: 'notification_failed',
        search: ' BGP flap ',
        start: ' 2026-12-30T00:00:00Z ',
        end: ' 2026-12-31T00:00:00Z ',
        limit: 25,
        offset: 50,
      });

      const calledUrl = String(fetchMock.mock.calls[0][0]);
      expect(calledUrl.startsWith('/api/v1/monitoring/alerts/history?')).toBe(true);
      const params = new URLSearchParams(calledUrl.split('?')[1]);
      expect(Object.fromEntries(params.entries())).toEqual({
        rule_id: 'rule-1',
        device_id: 'dev-1',
        severity: 'critical',
        event_type: 'notification_failed',
        search: 'BGP flap',
        start: '2026-12-30T00:00:00Z',
        end: '2026-12-31T00:00:00Z',
        limit: '25',
        offset: '50',
      });
      expect(filtered).toMatchObject({
        total: 120,
        limit: 25,
        offset: 50,
        retention_days: 90,
      });
      expect(filtered.items[0]).toMatchObject({
        rule_uid: '',
        rule_name: '',
        previous_state: '',
        state: '',
        summary: '',
        labels: { env: 'prod' },
        details: {},
      });

      const fallback = await fetchMonitoringAlertHistory({
        rule_id: '   ',
        search: '',
        limit: 0,
        offset: 0,
      });
      expect(fetchMock).toHaveBeenNthCalledWith(
        2,
        '/api/v1/monitoring/alerts/history?limit=0&offset=0',
        expect.any(Object),
      );
      expect(fallback).toEqual({
        items: [],
        total: 0,
        limit: 0,
        offset: 0,
        retention_days: 90,
      });
    });

    it('requests bare history URL when no query fields are supplied', async () => {
      fetchMock.mockResolvedValueOnce(jsonResponse({}));

      const res = await fetchMonitoringAlertHistory();

      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/monitoring/alerts/history',
        expect.any(Object),
      );
      expect(res).toEqual({
        items: [],
        total: 0,
        limit: 50,
        offset: 0,
        retention_days: 90,
      });
    });
  });

  describe('alert rules CRUD and dry-run testing', () => {
    it('lists rules from {items}, bare arrays, and null payloads with AlertRule normalization', async () => {
      const rawRule = {
        ...makeRule(),
        description: null,
        rule_group: undefined,
        query_expr: null,
        condition: {
          operator: undefined,
          threshold: 90,
          resolve_threshold: 80,
          log_window_seconds: 300,
          log_source_type: 'syslog',
          log_severities: ['error', 123],
          log_topics: ['bgp', null],
          log_pattern: 'down',
          group_by: 'device_id',
          log_device_id: 'dev-1',
        },
        labels: { role: 'core', bad: true },
        annotations: null,
        channel_ids: ['ch-1', 42],
        notify_on_resolve: 1,
        enabled: 0,
        is_builtin: 1,
        builtin_version: 'bad',
      };

      fetchMock
        .mockResolvedValueOnce(jsonResponse({ items: [rawRule] }))
        .mockResolvedValueOnce(jsonResponse([makeRule({ id: 'rule-arr', is_builtin: false })]))
        .mockResolvedValueOnce(jsonResponse(null));

      const wrapped = await listMonitoringAlertRules();
      expect(fetchMock).toHaveBeenNthCalledWith(
        1,
        '/api/v1/monitoring/alerts/rules',
        expect.any(Object),
      );
      expect(wrapped[0]).toMatchObject({
        description: '',
        rule_group: 'custom',
        query_expr: '',
        condition: {
          operator: '>',
          threshold: 90,
          resolve_threshold: 80,
          log_window_seconds: 300,
          log_source_type: 'syslog',
          log_severities: ['error'],
          log_topics: ['bgp'],
          log_pattern: 'down',
          group_by: 'device_id',
          log_device_id: 'dev-1',
        },
        labels: { role: 'core' },
        annotations: {},
        channel_ids: ['ch-1'],
        notify_on_resolve: true,
        enabled: false,
        is_builtin: true,
        builtin_version: 0,
      });

      const bareArray = await listMonitoringAlertRules();
      expect(bareArray).toHaveLength(1);
      expect(bareArray[0].id).toBe('rule-arr');

      const empty = await listMonitoringAlertRules();
      expect(empty).toEqual([]);
    });

    it('creates, updates, and deletes alert rules with encoded IDs and CSRF headers', async () => {
      const createInput = {
        name: 'BGP Flap Burst',
        kind: 'log' as const,
        query_expr: '"bgp down"',
        condition: {
          operator: '>=' as const,
          threshold: 3,
          log_window_seconds: 300,
          log_severities: ['error'],
        },
        severity: 'critical' as const,
        channel_ids: ['ch-1'],
      };
      const updateInput = {
        enabled: false,
        condition: { operator: '>=' as const, threshold: 5 },
      };

      fetchMock
        .mockResolvedValueOnce(
          jsonResponse(makeRule({ id: 'rule/a b', name: 'BGP Flap Burst', is_builtin: false }), {
            status: 201,
          }),
        )
        .mockResolvedValueOnce(
          jsonResponse(makeRule({ id: 'rule/a b', enabled: false, is_builtin: false })),
        )
        .mockResolvedValueOnce(new Response(null, { status: 204 }));

      const created = await createMonitoringAlertRule(createInput);
      const updated = await updateMonitoringAlertRule('rule/a b', updateInput);
      await deleteMonitoringAlertRule('rule/a b');

      expect(created.id).toBe('rule/a b');
      expect(updated.enabled).toBe(false);

      expect(fetchMock).toHaveBeenNthCalledWith(
        1,
        '/api/v1/monitoring/alerts/rules',
        expect.objectContaining({
          method: 'POST',
          headers: expect.objectContaining({ 'X-CSRF-Token': 'test-csrf-token' }),
        }),
      );
      expect(parseJsonBody(fetchMock.mock.calls[0][1])).toEqual(createInput);

      expect(fetchMock).toHaveBeenNthCalledWith(
        2,
        '/api/v1/monitoring/alerts/rules/rule%2Fa%20b',
        expect.objectContaining({ method: 'PUT' }),
      );
      expect(parseJsonBody(fetchMock.mock.calls[1][1])).toEqual(updateInput);

      expect(fetchMock).toHaveBeenNthCalledWith(
        3,
        '/api/v1/monitoring/alerts/rules/rule%2Fa%20b',
        expect.objectContaining({ method: 'DELETE' }),
      );
    });

    it('runs draft and saved rule dry-runs and normalizes AlertRuleTestResult', async () => {
      const draftInput = {
        name: 'Draft CPU',
        kind: 'metric' as const,
        query_expr: 'theia_device_cpu_utilization_percent',
        condition: { operator: '>' as const, threshold: 80 },
        severity: 'warning' as const,
      };
      const rawDraftResult = {
        rule_id: 'rule-1',
        would_fire: true,
        duration_ms: 18,
        samples: [
          {
            labels: { hostname: 'core-rtr-01', bad: 12 },
            hostname: 'core-rtr-01',
            value: 92.4,
            breaching: true,
            summary: undefined,
          },
          {
            labels: { hostname: 'core-rtr-02' },
            value: Number.POSITIVE_INFINITY,
            breaching: false,
            summary: 'Healthy',
          },
        ],
      };

      fetchMock
        .mockResolvedValueOnce(jsonResponse(rawDraftResult))
        .mockResolvedValueOnce(jsonResponse({ error: 'syntax error', samples: null }))
        .mockResolvedValueOnce(jsonResponse(null));

      const draftRes = await testMonitoringAlertRuleDraft(draftInput);
      expect(fetchMock).toHaveBeenNthCalledWith(
        1,
        '/api/v1/monitoring/alerts/rules/test',
        expect.objectContaining({ method: 'POST' }),
      );
      expect(parseJsonBody(fetchMock.mock.calls[0][1])).toEqual(draftInput);
      expect(draftRes).toEqual({
        rule_id: 'rule-1',
        ok: true,
        would_fire: true,
        total_series: 2,
        matching_count: 1,
        duration_ms: 18,
        samples: [
          {
            labels: { hostname: 'core-rtr-01' },
            hostname: 'core-rtr-01',
            value: 92.4,
            breaching: true,
            would_fire: true,
            summary: '',
          },
          {
            labels: { hostname: 'core-rtr-02' },
            value: null,
            breaching: false,
            would_fire: false,
            summary: 'Healthy',
          },
        ],
      } satisfies AlertRuleTestResult);

      const errRes = await testMonitoringAlertRuleById('rule/a b');
      expect(fetchMock).toHaveBeenNthCalledWith(
        2,
        '/api/v1/monitoring/alerts/rules/rule%2Fa%20b/test',
        expect.objectContaining({ method: 'POST' }),
      );
      expect(errRes).toEqual({
        ok: false,
        would_fire: false,
        total_series: 0,
        matching_count: 0,
        duration_ms: 0,
        samples: [],
        error: 'syntax error',
      });

      const nullRes = await testMonitoringAlertRuleById('rule-2');
      expect(nullRes).toEqual({
        ok: true,
        would_fire: false,
        total_series: 0,
        matching_count: 0,
        duration_ms: 0,
        samples: [],
      });
    });
  });

  describe('alert silences CRUD', () => {
    it('lists silences with optional status filter and normalizes missing fields', async () => {
      fetchMock
        .mockResolvedValueOnce(
          jsonResponse({
            items: [
              {
                ...makeSilence(),
                comment: null,
                matchers: 'not-an-array',
                active: 1,
              },
            ],
          }),
        )
        .mockResolvedValueOnce(jsonResponse([makeSilence({ id: 'sil-exp', active: false })]))
        .mockResolvedValueOnce(jsonResponse(null));

      const active = await listMonitoringAlertSilences('active');
      expect(fetchMock).toHaveBeenNthCalledWith(
        1,
        '/api/v1/monitoring/alerts/silences?status=active',
        expect.any(Object),
      );
      expect(active[0]).toMatchObject({
        comment: '',
        matchers: [],
        active: true,
      });

      const all = await listMonitoringAlertSilences();
      expect(fetchMock).toHaveBeenNthCalledWith(
        2,
        '/api/v1/monitoring/alerts/silences',
        expect.any(Object),
      );
      expect(all).toHaveLength(1);
      expect(all[0].id).toBe('sil-exp');

      const empty = await listMonitoringAlertSilences('expired');
      expect(fetchMock).toHaveBeenNthCalledWith(
        3,
        '/api/v1/monitoring/alerts/silences?status=expired',
        expect.any(Object),
      );
      expect(empty).toEqual([]);
    });

    it('creates and immediately expires silences with URL-encoded IDs', async () => {
      const createInput = {
        comment: 'Fiber cut maintenance',
        device_id: 'dev-1',
        matchers: [{ name: 'if_name', operator: '=~' as const, value: '^sfp-.*' }],
        starts_at: '2026-12-31T06:00:00Z',
        ends_at: '2026-12-31T08:00:00Z',
      };

      fetchMock
        .mockResolvedValueOnce(jsonResponse(makeSilence({ id: 'sil/1 2' }), { status: 201 }))
        .mockResolvedValueOnce(
          jsonResponse(
            makeSilence({
              id: 'sil/1 2',
              active: false,
              expired_at: '2026-12-31T06:10:00Z',
            }),
          ),
        );

      const created = await createMonitoringAlertSilence(createInput);
      const expired = await expireMonitoringAlertSilence('sil/1 2');

      expect(created.id).toBe('sil/1 2');
      expect(expired.active).toBe(false);
      expect(expired.expired_at).toBe('2026-12-31T06:10:00Z');

      expect(fetchMock).toHaveBeenNthCalledWith(
        1,
        '/api/v1/monitoring/alerts/silences',
        expect.objectContaining({
          method: 'POST',
          headers: expect.objectContaining({ 'X-CSRF-Token': 'test-csrf-token' }),
        }),
      );
      expect(parseJsonBody(fetchMock.mock.calls[0][1])).toEqual(createInput);

      expect(fetchMock).toHaveBeenNthCalledWith(
        2,
        '/api/v1/monitoring/alerts/silences/sil%2F1%202',
        expect.objectContaining({ method: 'DELETE' }),
      );
    });
  });

  describe('notification channels CRUD and delivery testing', () => {
    it('normalizes full, redacted, bare-array, and null channel list responses', async () => {
      fetchMock
        .mockResolvedValueOnce(
          jsonResponse({
            redacted: false,
            items: [
              makeChannel({
                config: {
                  webhook_url: 'https://hooks.internal.example/alerts',
                  webhook_headers: {
                    'X-Team': 'noc',
                    invalid: 123 as unknown as string,
                  },
                  smtp_to: ['noc@example.com', 99 as unknown as string],
                },
                enabled: 1 as unknown as boolean,
                has_secret: 1 as unknown as boolean,
              }),
            ],
          }),
        )
        .mockResolvedValueOnce(
          jsonResponse({
            redacted: true,
            items: [
              {
                id: 'ch-redacted',
                name: 'On-Call Telegram',
                type: 'telegram',
                enabled: true,
              },
            ],
          }),
        )
        .mockResolvedValueOnce(jsonResponse([makeChannel({ id: 'ch-arr' })]))
        .mockResolvedValueOnce(jsonResponse(null));

      const full = await listNotificationChannels();
      expect(full.redacted).toBe(false);
      expect(full.items[0]).toMatchObject({
        enabled: true,
        has_secret: true,
        config: {
          webhook_url: 'https://hooks.internal.example/alerts',
          webhook_headers: { 'X-Team': 'noc' },
          smtp_to: ['noc@example.com'],
        },
      });

      const redacted = await listNotificationChannels();
      expect(redacted.redacted).toBe(true);
      expect(redacted.items[0]).toEqual({
        id: 'ch-redacted',
        name: 'On-Call Telegram',
        type: 'telegram',
        enabled: true,
      });
      expect('config' in redacted.items[0]).toBe(false);
      expect('has_secret' in redacted.items[0]).toBe(false);

      const bareArray = await listNotificationChannels();
      expect(bareArray.redacted).toBe(false);
      expect(bareArray.items[0].id).toBe('ch-arr');

      const empty = await listNotificationChannels();
      expect(empty).toEqual({ items: [], redacted: false });
    });

    it('strips malformed non-object config values in normalizeNotificationChannel', async () => {
      fetchMock.mockResolvedValueOnce(
        jsonResponse({
          redacted: false,
          items: [
            {
              id: 'ch-arr-cfg',
              name: 'Bad Array Config',
              type: 'webhook',
              enabled: true,
              config: [],
            },
            {
              id: 'ch-null-cfg',
              name: 'Bad Null Config',
              type: 'webhook',
              enabled: true,
              config: null,
            },
            {
              id: 'ch-str-cfg',
              name: 'Bad String Config',
              type: 'webhook',
              enabled: true,
              config: 'invalid',
            },
          ],
        }),
      );

      const res = await listNotificationChannels();
      expect(res.items).toHaveLength(3);
      for (const item of res.items) {
        expect('config' in item).toBe(false);
        expect(item.config).toBeUndefined();
      }
    });

    it('creates, updates, deletes, and tests saved and draft notification channels', async () => {
      const createInput = {
        name: 'NOC Webhook',
        type: 'webhook' as const,
        enabled: true,
        config: {
          webhook_url: 'https://hooks.internal.example/alerts',
          webhook_method: 'POST' as const,
        },
        secrets: {
          webhook_auth_header: 'Bearer top-secret',
          webhook_secret: 'hmac-secret',
        },
      };
      const updateInput = {
        name: 'NOC Webhook v2',
        clear_secret: true,
      };
      const draftTestInput = {
        channel_id: 'ch/x y',
        name: 'NOC Webhook v2',
        type: 'webhook' as const,
        config: { webhook_url: 'https://hooks.internal.example/v2' },
        secrets: { webhook_auth_header: 'Bearer next' },
        clear_secret: false,
      };

      fetchMock
        .mockResolvedValueOnce(jsonResponse(makeChannel({ id: 'ch/x y' }), { status: 201 }))
        .mockResolvedValueOnce(
          jsonResponse(makeChannel({ id: 'ch/x y', name: 'NOC Webhook v2', has_secret: false })),
        )
        .mockResolvedValueOnce(new Response(null, { status: 204 }))
        .mockResolvedValueOnce(
          jsonResponse({ ok: true, status: 'ok', latency_ms: 21, message: '200 OK' }),
        )
        .mockResolvedValueOnce(
          jsonResponse({ ok: false, status: 'blocked', latency_ms: 4, message: 'SSRF blocked' }),
        );

      const created = await createNotificationChannel(createInput);
      const updated = await updateNotificationChannel('ch/x y', updateInput);
      await deleteNotificationChannel('ch/x y');
      const savedTest = await testNotificationChannel('ch/x y');
      const draftTest = await testNotificationChannelDraft(draftTestInput);

      expect(created.id).toBe('ch/x y');
      expect(updated.has_secret).toBe(false);
      expect(savedTest).toEqual({ ok: true, status: 'ok', latency_ms: 21, message: '200 OK' });
      expect(draftTest).toEqual({
        ok: false,
        status: 'blocked',
        latency_ms: 4,
        message: 'SSRF blocked',
      });

      expect(fetchMock).toHaveBeenNthCalledWith(
        1,
        '/api/v1/monitoring/alerts/channels',
        expect.objectContaining({
          method: 'POST',
          headers: expect.objectContaining({ 'X-CSRF-Token': 'test-csrf-token' }),
        }),
      );
      expect(parseJsonBody(fetchMock.mock.calls[0][1])).toEqual(createInput);

      expect(fetchMock).toHaveBeenNthCalledWith(
        2,
        '/api/v1/monitoring/alerts/channels/ch%2Fx%20y',
        expect.objectContaining({ method: 'PUT' }),
      );
      expect(parseJsonBody(fetchMock.mock.calls[1][1])).toEqual(updateInput);

      expect(fetchMock).toHaveBeenNthCalledWith(
        3,
        '/api/v1/monitoring/alerts/channels/ch%2Fx%20y',
        expect.objectContaining({ method: 'DELETE' }),
      );

      expect(fetchMock).toHaveBeenNthCalledWith(
        4,
        '/api/v1/monitoring/alerts/channels/ch%2Fx%20y/test',
        expect.objectContaining({ method: 'POST' }),
      );

      expect(fetchMock).toHaveBeenNthCalledWith(
        5,
        '/api/v1/monitoring/alerts/channels/test',
        expect.objectContaining({ method: 'POST' }),
      );
      expect(parseJsonBody(fetchMock.mock.calls[4][1])).toEqual(draftTestInput);
    });
  });
});
