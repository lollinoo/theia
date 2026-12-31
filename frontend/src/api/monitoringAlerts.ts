/**
 * Provides typed API helpers for Milestone 6 Monitoring Alerting:
 * active incidents, 90-day history, alert rules CRUD & dry-run testing,
 * silences CRUD, and notification channels CRUD & delivery testing.
 */
import { requestJSON, requestJSONWithBody, type TransportRequestOptions } from './transport';

export type AlertRuleKind = 'metric' | 'log';
export type AlertSeverity = 'critical' | 'warning' | 'info';
export type AlertConditionOperator = '>' | '>=' | '<' | '<=' | '==' | '!=' | 'present';
export type AlertInstanceState = 'pending' | 'firing' | 'resolved';
export type AlertHistoryEventType =
  | 'firing'
  | 'resolved'
  | 'silenced'
  | 'notification_sent'
  | 'notification_failed';
export type AlertMatcherOperator = '=' | '!=' | '=~' | '!~';
export type NotificationChannelType = 'webhook' | 'telegram' | 'email' | 'slack';
export type SMTPTLSMode = 'starttls' | 'tls' | 'none';
export type NotificationChannelTestStatus =
  | 'ok'
  | 'auth_failed'
  | 'blocked'
  | 'timeout'
  | 'unreachable'
  | 'error';

/** Structured threshold and optional log-matching criteria for an alert rule. */
export interface AlertCondition {
  operator: AlertConditionOperator;
  threshold?: number | null;
  resolve_threshold?: number | null;
  log_window_seconds?: number;
  log_source_type?: string;
  log_severities?: string[];
  log_topics?: string[];
  log_pattern?: string;
  group_by?: string;
  log_device_id?: string;
}

/** Persistent alert rule (built-in preset or user-defined custom rule). */
export interface AlertRule {
  id: string;
  uid: string;
  name: string;
  description: string;
  rule_group: string;
  kind: AlertRuleKind;
  datasource_id?: string;
  query_expr: string;
  condition: AlertCondition;
  eval_interval_seconds: number;
  for_seconds: number;
  resolve_for_seconds: number;
  repeat_interval_seconds: number;
  severity: AlertSeverity;
  labels: Record<string, string>;
  annotations: Record<string, string>;
  channel_ids: string[];
  notify_on_resolve: boolean;
  enabled: boolean;
  is_builtin: boolean;
  builtin_version: number;
  required_permission?: string;
  last_eval_at?: string;
  last_eval_error?: string;
  created_by?: string;
  created_by_username?: string;
  updated_by?: string;
  updated_by_username?: string;
  created_at: string;
  updated_at: string;
}

export interface CreateAlertRuleInput {
  uid?: string;
  name: string;
  description?: string;
  rule_group?: string;
  kind: AlertRuleKind;
  datasource_id?: string;
  query_expr: string;
  condition: AlertCondition;
  eval_interval_seconds?: number;
  for_seconds?: number;
  resolve_for_seconds?: number;
  repeat_interval_seconds?: number;
  severity: AlertSeverity;
  labels?: Record<string, string>;
  annotations?: Record<string, string>;
  channel_ids?: string[];
  notify_on_resolve?: boolean;
  enabled?: boolean;
  required_permission?: string;
}

export interface UpdateAlertRuleInput {
  name?: string;
  description?: string;
  rule_group?: string;
  kind?: AlertRuleKind;
  datasource_id?: string;
  query_expr?: string;
  condition?: AlertCondition;
  eval_interval_seconds?: number;
  for_seconds?: number;
  resolve_for_seconds?: number;
  repeat_interval_seconds?: number;
  severity?: AlertSeverity;
  labels?: Record<string, string>;
  annotations?: Record<string, string>;
  channel_ids?: string[];
  notify_on_resolve?: boolean;
  enabled?: boolean;
  required_permission?: string;
}

export interface TestAlertRuleInput {
  rule_id?: string;
  name?: string;
  kind: AlertRuleKind;
  datasource_id?: string;
  query_expr: string;
  condition: AlertCondition;
  severity?: AlertSeverity;
  labels?: Record<string, string>;
  annotations?: Record<string, string>;
  required_permission?: string;
}

export interface AlertRuleTestSample {
  fingerprint?: string;
  labels: Record<string, string>;
  device_id?: string;
  hostname?: string;
  value: number | null;
  breaching?: boolean;
  would_fire: boolean;
  summary: string;
  description?: string;
}

export interface AlertRuleTestResult {
  rule_id?: string;
  ok: boolean;
  would_fire: boolean;
  total_series: number;
  matching_count: number;
  duration_ms: number;
  samples: AlertRuleTestSample[];
  error?: string;
}

/** Active native alert instance evaluated by the backend alert engine. */
export interface ActiveAlertIncident {
  id: string;
  rule_id: string;
  rule_uid: string;
  rule_name: string;
  rule_group: string;
  kind: AlertRuleKind;
  is_builtin: boolean;
  fingerprint: string;
  state: AlertInstanceState;
  severity: AlertSeverity;
  device_id?: string;
  hostname?: string;
  labels: Record<string, string>;
  annotations: Record<string, string>;
  summary: string;
  description?: string;
  value?: number | null;
  pending_since?: string;
  firing_since?: string;
  resolved_at?: string;
  last_eval_at: string;
  silenced: boolean;
  silence_ids: string[];
  last_notified_at?: string;
  updated_at: string;
}

/** Passive external Prometheus firing alert surfaced alongside native incidents. */
export interface ExternalPrometheusAlert {
  device_id?: string;
  hostname?: string;
  instance?: string;
  severity: string;
  alert_name: string;
  state: string;
  summary: string;
  source?: string;
  labels?: Record<string, string>;
  active_at?: string;
}

export interface ActiveAlertsCounts {
  firing: number;
  pending: number;
  silenced: number;
  external_firing: number;
}

export interface ActiveAlertsResponse {
  native: ActiveAlertIncident[];
  external: ExternalPrometheusAlert[];
  counts: ActiveAlertsCounts;
}

/** Paginated alert history event entry (90-day default retention). */
export interface AlertHistoryEntry {
  id: string;
  rule_id?: string;
  rule_uid: string;
  rule_name: string;
  fingerprint: string;
  event_type: AlertHistoryEventType;
  previous_state: string;
  state: string;
  severity: AlertSeverity;
  device_id?: string;
  hostname?: string;
  summary: string;
  value?: number | null;
  labels: Record<string, string>;
  details: Record<string, unknown>;
  created_at: string;
}

export interface AlertHistoryQuery {
  rule_id?: string;
  device_id?: string;
  severity?: AlertSeverity;
  event_type?: AlertHistoryEventType;
  search?: string;
  start?: string;
  end?: string;
  limit?: number;
  offset?: number;
}

export interface AlertHistoryResponse {
  items: AlertHistoryEntry[];
  total: number;
  limit: number;
  offset: number;
  retention_days: number;
}

export interface AlertLabelMatcher {
  name: string;
  operator: AlertMatcherOperator;
  value: string;
}

export interface AlertSilence {
  id: string;
  comment: string;
  rule_id?: string;
  rule_name?: string;
  device_id?: string;
  device_hostname?: string;
  area_id?: string;
  area_name?: string;
  matchers: AlertLabelMatcher[];
  starts_at: string;
  ends_at: string;
  expired_at?: string | null;
  active: boolean;
  created_by?: string;
  created_by_username?: string;
  created_at: string;
  updated_at: string;
}

export interface CreateAlertSilenceInput {
  comment: string;
  rule_id?: string;
  device_id?: string;
  area_id?: string;
  matchers?: AlertLabelMatcher[];
  starts_at?: string;
  ends_at: string;
}

/** Public non-secret configuration for a notification channel. */
export interface NotificationChannelConfig {
  webhook_url?: string;
  webhook_method?: 'POST' | 'PUT';
  webhook_headers?: Record<string, string>;
  telegram_chat_id?: string;
  telegram_thread_id?: number | null;
  telegram_api_base_url?: string;
  smtp_host?: string;
  smtp_port?: number;
  smtp_username?: string;
  smtp_from?: string;
  smtp_to?: string[];
  smtp_tls_mode?: SMTPTLSMode;
  smtp_subject_prefix?: string;
  slack_channel?: string;
  slack_username?: string;
  tls_skip_verify?: boolean;
}

/** Write-only secret fields accepted on create/update/test and never returned by API responses. */
export interface NotificationChannelSecretsInput {
  webhook_auth_header?: string;
  webhook_secret?: string;
  telegram_bot_token?: string;
  smtp_password?: string;
  slack_webhook_url?: string;
}

/** Public or redacted summary view of a notification channel (zero plaintext secrets). */
export interface NotificationChannel {
  id: string;
  name: string;
  type: NotificationChannelType;
  enabled: boolean;
  config?: NotificationChannelConfig;
  has_secret?: boolean;
  created_by?: string;
  created_by_username?: string;
  updated_by?: string;
  updated_by_username?: string;
  created_at?: string;
  updated_at?: string;
}

export interface NotificationChannelListResponse {
  items: NotificationChannel[];
  redacted: boolean;
}

export interface CreateNotificationChannelInput {
  name: string;
  type: NotificationChannelType;
  enabled?: boolean;
  config: NotificationChannelConfig;
  secrets?: NotificationChannelSecretsInput;
}

export interface UpdateNotificationChannelInput {
  name?: string;
  enabled?: boolean;
  config?: NotificationChannelConfig;
  secrets?: NotificationChannelSecretsInput;
  clear_secret?: boolean;
}

export interface TestNotificationChannelDraftInput {
  channel_id?: string;
  name?: string;
  type: NotificationChannelType;
  config: NotificationChannelConfig;
  secrets?: NotificationChannelSecretsInput;
  clear_secret?: boolean;
}

export interface NotificationChannelTestResult {
  ok: boolean;
  status: NotificationChannelTestStatus;
  latency_ms: number;
  message: string;
}

function normalizeStringRecord(value: unknown): Record<string, string> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    return {};
  }
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
    if (typeof v === 'string') {
      out[k] = v;
    }
  }
  return out;
}

function normalizeUnknownRecord(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    return {};
  }
  return value as Record<string, unknown>;
}

function normalizeStringArray(value: unknown): string[] {
  if (!Array.isArray(value)) {
    return [];
  }
  return value.filter((item): item is string => typeof item === 'string');
}

function normalizeCondition(raw: AlertCondition | undefined): AlertCondition {
  const cond: AlertCondition = {
    operator: raw?.operator ?? '>',
  };
  if (raw?.threshold !== undefined) cond.threshold = raw.threshold;
  if (raw?.resolve_threshold !== undefined) cond.resolve_threshold = raw.resolve_threshold;
  if (typeof raw?.log_window_seconds === 'number') cond.log_window_seconds = raw.log_window_seconds;
  if (typeof raw?.log_source_type === 'string') cond.log_source_type = raw.log_source_type;
  if (Array.isArray(raw?.log_severities))
    cond.log_severities = normalizeStringArray(raw.log_severities);
  if (Array.isArray(raw?.log_topics)) cond.log_topics = normalizeStringArray(raw.log_topics);
  if (typeof raw?.log_pattern === 'string') cond.log_pattern = raw.log_pattern;
  if (typeof raw?.group_by === 'string') cond.group_by = raw.group_by;
  if (typeof raw?.log_device_id === 'string') cond.log_device_id = raw.log_device_id;
  return cond;
}

function normalizeAlertRule(raw: AlertRule): AlertRule {
  return {
    ...raw,
    description: typeof raw.description === 'string' ? raw.description : '',
    rule_group: typeof raw.rule_group === 'string' ? raw.rule_group : 'custom',
    query_expr: typeof raw.query_expr === 'string' ? raw.query_expr : '',
    condition: normalizeCondition(raw.condition),
    labels: normalizeStringRecord(raw.labels),
    annotations: normalizeStringRecord(raw.annotations),
    channel_ids: normalizeStringArray(raw.channel_ids),
    notify_on_resolve: Boolean(raw.notify_on_resolve),
    enabled: Boolean(raw.enabled),
    is_builtin: Boolean(raw.is_builtin),
    builtin_version: typeof raw.builtin_version === 'number' ? raw.builtin_version : 0,
  };
}

function normalizeAlertIncident(raw: ActiveAlertIncident): ActiveAlertIncident {
  return {
    ...raw,
    rule_uid: typeof raw.rule_uid === 'string' ? raw.rule_uid : '',
    rule_group: typeof raw.rule_group === 'string' ? raw.rule_group : '',
    is_builtin: Boolean(raw.is_builtin),
    labels: normalizeStringRecord(raw.labels),
    annotations: normalizeStringRecord(raw.annotations),
    summary: typeof raw.summary === 'string' ? raw.summary : '',
    silenced: Boolean(raw.silenced),
    silence_ids: normalizeStringArray(raw.silence_ids),
  };
}

function normalizeExternalAlert(raw: ExternalPrometheusAlert): ExternalPrometheusAlert {
  return {
    ...raw,
    severity: typeof raw.severity === 'string' ? raw.severity : 'warning',
    alert_name: typeof raw.alert_name === 'string' ? raw.alert_name : '',
    state: typeof raw.state === 'string' ? raw.state : 'firing',
    summary: typeof raw.summary === 'string' ? raw.summary : '',
    ...(raw.labels !== undefined ? { labels: normalizeStringRecord(raw.labels) } : {}),
  };
}

function normalizeAlertHistoryEntry(raw: AlertHistoryEntry): AlertHistoryEntry {
  return {
    ...raw,
    rule_uid: typeof raw.rule_uid === 'string' ? raw.rule_uid : '',
    rule_name: typeof raw.rule_name === 'string' ? raw.rule_name : '',
    previous_state: typeof raw.previous_state === 'string' ? raw.previous_state : '',
    state: typeof raw.state === 'string' ? raw.state : '',
    summary: typeof raw.summary === 'string' ? raw.summary : '',
    labels: normalizeStringRecord(raw.labels),
    details: normalizeUnknownRecord(raw.details),
  };
}

function normalizeAlertSilence(raw: AlertSilence): AlertSilence {
  return {
    ...raw,
    comment: typeof raw.comment === 'string' ? raw.comment : '',
    matchers: Array.isArray(raw.matchers) ? raw.matchers : [],
    active: Boolean(raw.active),
  };
}

function normalizeChannelConfig(
  raw: NotificationChannelConfig | undefined,
): NotificationChannelConfig | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
    return undefined;
  }
  return {
    ...raw,
    ...(raw.webhook_headers !== undefined
      ? { webhook_headers: normalizeStringRecord(raw.webhook_headers) }
      : {}),
    ...(raw.smtp_to !== undefined ? { smtp_to: normalizeStringArray(raw.smtp_to) } : {}),
  };
}

function normalizeNotificationChannel(raw: NotificationChannel): NotificationChannel {
  const { config: rawConfig, ...rest } = raw;
  const normalizedConfig = normalizeChannelConfig(rawConfig);
  return {
    ...rest,
    enabled: Boolean(raw.enabled),
    ...(normalizedConfig !== undefined ? { config: normalizedConfig } : {}),
    ...(raw.has_secret !== undefined ? { has_secret: Boolean(raw.has_secret) } : {}),
  };
}

function normalizeRuleTestSample(raw: AlertRuleTestSample): AlertRuleTestSample {
  const wouldFire = typeof raw.would_fire === 'boolean' ? raw.would_fire : Boolean(raw.breaching);
  return {
    ...raw,
    labels: normalizeStringRecord(raw.labels),
    value: typeof raw.value === 'number' && Number.isFinite(raw.value) ? raw.value : null,
    would_fire: wouldFire,
    summary: typeof raw.summary === 'string' ? raw.summary : '',
  };
}

function normalizeRuleTestResult(raw: AlertRuleTestResult | null | undefined): AlertRuleTestResult {
  const samples = Array.isArray(raw?.samples) ? raw.samples.map(normalizeRuleTestSample) : [];
  const matchingCount =
    typeof raw?.matching_count === 'number'
      ? raw.matching_count
      : samples.filter((sample) => sample.would_fire).length;
  const totalSeries = typeof raw?.total_series === 'number' ? raw.total_series : samples.length;
  return {
    ...(raw?.rule_id ? { rule_id: raw.rule_id } : {}),
    ok: raw?.ok ?? !raw?.error,
    would_fire: Boolean(raw?.would_fire),
    total_series: totalSeries,
    matching_count: matchingCount,
    duration_ms: typeof raw?.duration_ms === 'number' ? raw.duration_ms : 0,
    samples,
    ...(typeof raw?.error === 'string' && raw.error.length > 0 ? { error: raw.error } : {}),
  };
}

/** Fetches active native alert incidents, external Prometheus alerts, and summary counts. */
export async function fetchActiveMonitoringAlerts(
  options: TransportRequestOptions = {},
): Promise<ActiveAlertsResponse> {
  const payload = (await requestJSON('/api/v1/monitoring/alerts/active', {
    signal: options.signal,
    timeoutMs: options.timeoutMs,
  })) as Partial<ActiveAlertsResponse> | null;

  const native = Array.isArray(payload?.native) ? payload.native.map(normalizeAlertIncident) : [];
  const external = Array.isArray(payload?.external)
    ? payload.external.map(normalizeExternalAlert)
    : [];
  const rawCounts = payload?.counts;

  return {
    native,
    external,
    counts: {
      firing: typeof rawCounts?.firing === 'number' ? rawCounts.firing : 0,
      pending: typeof rawCounts?.pending === 'number' ? rawCounts.pending : 0,
      silenced: typeof rawCounts?.silenced === 'number' ? rawCounts.silenced : 0,
      external_firing:
        typeof rawCounts?.external_firing === 'number' ? rawCounts.external_firing : 0,
    },
  };
}

/** Fetches paginated 90-day alert history events with optional filters. */
export async function fetchMonitoringAlertHistory(
  query: AlertHistoryQuery = {},
  options: TransportRequestOptions = {},
): Promise<AlertHistoryResponse> {
  const params = new URLSearchParams();
  if (query.rule_id?.trim()) params.set('rule_id', query.rule_id.trim());
  if (query.device_id?.trim()) params.set('device_id', query.device_id.trim());
  if (query.severity) params.set('severity', query.severity);
  if (query.event_type) params.set('event_type', query.event_type);
  if (query.search?.trim()) params.set('search', query.search.trim());
  if (query.start?.trim()) params.set('start', query.start.trim());
  if (query.end?.trim()) params.set('end', query.end.trim());
  if (query.limit !== undefined) params.set('limit', String(query.limit));
  if (query.offset !== undefined) params.set('offset', String(query.offset));

  const qs = params.toString();
  const payload = (await requestJSON(`/api/v1/monitoring/alerts/history${qs ? `?${qs}` : ''}`, {
    signal: options.signal,
    timeoutMs: options.timeoutMs,
  })) as Partial<AlertHistoryResponse> | null;

  return {
    items: Array.isArray(payload?.items) ? payload.items.map(normalizeAlertHistoryEntry) : [],
    total: typeof payload?.total === 'number' ? payload.total : 0,
    limit: typeof payload?.limit === 'number' ? payload.limit : (query.limit ?? 50),
    offset: typeof payload?.offset === 'number' ? payload.offset : (query.offset ?? 0),
    retention_days: typeof payload?.retention_days === 'number' ? payload.retention_days : 90,
  };
}

/** Lists all visible built-in and custom alert rules. */
export async function listMonitoringAlertRules(
  options: TransportRequestOptions = {},
): Promise<AlertRule[]> {
  const payload = (await requestJSON('/api/v1/monitoring/alerts/rules', {
    signal: options.signal,
    timeoutMs: options.timeoutMs,
  })) as { items?: AlertRule[] } | AlertRule[] | null;

  if (Array.isArray(payload)) {
    return payload.map(normalizeAlertRule);
  }
  return Array.isArray(payload?.items) ? payload.items.map(normalizeAlertRule) : [];
}

/** Creates a custom alert rule. */
export async function createMonitoringAlertRule(
  input: CreateAlertRuleInput,
  options: TransportRequestOptions = {},
): Promise<AlertRule> {
  const payload = (await requestJSONWithBody(
    '/api/v1/monitoring/alerts/rules',
    'POST',
    input,
    options,
  )) as AlertRule;
  return normalizeAlertRule(payload);
}

/** Updates a custom alert rule or tunes editable fields on a built-in rule. */
export async function updateMonitoringAlertRule(
  id: string,
  input: UpdateAlertRuleInput,
  options: TransportRequestOptions = {},
): Promise<AlertRule> {
  const payload = (await requestJSONWithBody(
    `/api/v1/monitoring/alerts/rules/${encodeURIComponent(id)}`,
    'PUT',
    input,
    options,
  )) as AlertRule;
  return normalizeAlertRule(payload);
}

/** Deletes a custom alert rule by ID. */
export async function deleteMonitoringAlertRule(
  id: string,
  options: TransportRequestOptions = {},
): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/monitoring/alerts/rules/${encodeURIComponent(id)}`,
    'DELETE',
    undefined,
    options,
  );
}

/** Executes a side-effect-free dry-run evaluation for a draft alert rule. */
export async function testMonitoringAlertRuleDraft(
  input: TestAlertRuleInput,
  options: TransportRequestOptions = {},
): Promise<AlertRuleTestResult> {
  const payload = (await requestJSONWithBody(
    '/api/v1/monitoring/alerts/rules/test',
    'POST',
    input,
    options,
  )) as AlertRuleTestResult | null;
  return normalizeRuleTestResult(payload);
}

/** Executes a side-effect-free dry-run evaluation for a saved alert rule by ID. */
export async function testMonitoringAlertRuleById(
  id: string,
  options: TransportRequestOptions = {},
): Promise<AlertRuleTestResult> {
  const payload = (await requestJSONWithBody(
    `/api/v1/monitoring/alerts/rules/${encodeURIComponent(id)}/test`,
    'POST',
    undefined,
    options,
  )) as AlertRuleTestResult | null;
  return normalizeRuleTestResult(payload);
}

/** Lists alert silences, optionally filtered by lifecycle status. */
export async function listMonitoringAlertSilences(
  status?: 'active' | 'expired' | 'all',
  options: TransportRequestOptions = {},
): Promise<AlertSilence[]> {
  const qs = status ? `?status=${encodeURIComponent(status)}` : '';
  const payload = (await requestJSON(`/api/v1/monitoring/alerts/silences${qs}`, {
    signal: options.signal,
    timeoutMs: options.timeoutMs,
  })) as { items?: AlertSilence[] } | AlertSilence[] | null;

  if (Array.isArray(payload)) {
    return payload.map(normalizeAlertSilence);
  }
  return Array.isArray(payload?.items) ? payload.items.map(normalizeAlertSilence) : [];
}

/** Creates a new alert silence window. */
export async function createMonitoringAlertSilence(
  input: CreateAlertSilenceInput,
  options: TransportRequestOptions = {},
): Promise<AlertSilence> {
  const payload = (await requestJSONWithBody(
    '/api/v1/monitoring/alerts/silences',
    'POST',
    input,
    options,
  )) as AlertSilence;
  return normalizeAlertSilence(payload);
}

/** Immediately expires an active alert silence and returns the updated record. */
export async function expireMonitoringAlertSilence(
  id: string,
  options: TransportRequestOptions = {},
): Promise<AlertSilence> {
  const payload = (await requestJSONWithBody(
    `/api/v1/monitoring/alerts/silences/${encodeURIComponent(id)}`,
    'DELETE',
    undefined,
    options,
  )) as AlertSilence;
  return normalizeAlertSilence(payload);
}

/** Lists notification channels (full non-secret config or redacted summary depending on RBAC). */
export async function listNotificationChannels(
  options: TransportRequestOptions = {},
): Promise<NotificationChannelListResponse> {
  const payload = (await requestJSON('/api/v1/monitoring/alerts/channels', {
    signal: options.signal,
    timeoutMs: options.timeoutMs,
  })) as { items?: NotificationChannel[]; redacted?: boolean } | NotificationChannel[] | null;

  if (Array.isArray(payload)) {
    return {
      items: payload.map(normalizeNotificationChannel),
      redacted: false,
    };
  }

  return {
    items: Array.isArray(payload?.items) ? payload.items.map(normalizeNotificationChannel) : [],
    redacted: Boolean(payload?.redacted),
  };
}

/** Creates a notification channel with encrypted write-only secrets. */
export async function createNotificationChannel(
  input: CreateNotificationChannelInput,
  options: TransportRequestOptions = {},
): Promise<NotificationChannel> {
  const payload = (await requestJSONWithBody(
    '/api/v1/monitoring/alerts/channels',
    'POST',
    input,
    options,
  )) as NotificationChannel;
  return normalizeNotificationChannel(payload);
}

/** Updates a notification channel while preserving saved secrets unless replaced or cleared. */
export async function updateNotificationChannel(
  id: string,
  input: UpdateNotificationChannelInput,
  options: TransportRequestOptions = {},
): Promise<NotificationChannel> {
  const payload = (await requestJSONWithBody(
    `/api/v1/monitoring/alerts/channels/${encodeURIComponent(id)}`,
    'PUT',
    input,
    options,
  )) as NotificationChannel;
  return normalizeNotificationChannel(payload);
}

/** Deletes a notification channel by ID. */
export async function deleteNotificationChannel(
  id: string,
  options: TransportRequestOptions = {},
): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/monitoring/alerts/channels/${encodeURIComponent(id)}`,
    'DELETE',
    undefined,
    options,
  );
}

/** Sends a test notification through a saved channel by ID. */
export async function testNotificationChannel(
  id: string,
  options: TransportRequestOptions = {},
): Promise<NotificationChannelTestResult> {
  return (await requestJSONWithBody(
    `/api/v1/monitoring/alerts/channels/${encodeURIComponent(id)}/test`,
    'POST',
    undefined,
    options,
  )) as NotificationChannelTestResult;
}

/** Sends a test notification through an unsaved or edited channel draft. */
export async function testNotificationChannelDraft(
  input: TestNotificationChannelDraftInput,
  options: TransportRequestOptions = {},
): Promise<NotificationChannelTestResult> {
  return (await requestJSONWithBody(
    '/api/v1/monitoring/alerts/channels/test',
    'POST',
    input,
    options,
  )) as NotificationChannelTestResult;
}
