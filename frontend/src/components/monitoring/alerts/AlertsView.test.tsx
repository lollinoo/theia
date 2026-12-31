/**
 * Comprehensive Vitest suite for the 5-tab Monitoring -> Alerts workspace (Milestone 6).
 * Covers RBAC gating, Active incidents KPI/actions/quick-silence jump, Rules CRUD/dry-run/
 * built-in locks, Silences creation/expiration, History retention/filters/pagination,
 * Channels secret preservation/origin warnings/Test Delivery, and debounced WS live refresh.
 */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  ActiveAlertsResponse,
  AlertHistoryResponse,
  AlertRule,
  AlertSilence,
  NotificationChannel,
} from '../../../api/monitoringAlerts';
import type { MonitoringDatasource } from '../../../api/monitoringDatasources';
import { MONITORING_ALERT_EVENT } from '../../../events/backend';
import type { Area, Device } from '../../../types/api';
import { AlertsView, type AlertsViewProps } from './AlertsView';

const fetchActiveMock = vi.fn();
const fetchHistoryMock = vi.fn();
const listRulesMock = vi.fn();
const createRuleMock = vi.fn();
const updateRuleMock = vi.fn();
const deleteRuleMock = vi.fn();
const testRuleDraftMock = vi.fn();
const testRuleByIdMock = vi.fn();
const listSilencesMock = vi.fn();
const createSilenceMock = vi.fn();
const expireSilenceMock = vi.fn();
const listChannelsMock = vi.fn();
const createChannelMock = vi.fn();
const updateChannelMock = vi.fn();
const deleteChannelMock = vi.fn();
const testChannelMock = vi.fn();
const testChannelDraftMock = vi.fn();

vi.mock('../../../api/monitoringAlerts', () => ({
  fetchActiveMonitoringAlerts: (...args: unknown[]) => fetchActiveMock(...args),
  fetchMonitoringAlertHistory: (...args: unknown[]) => fetchHistoryMock(...args),
  listMonitoringAlertRules: (...args: unknown[]) => listRulesMock(...args),
  createMonitoringAlertRule: (...args: unknown[]) => createRuleMock(...args),
  updateMonitoringAlertRule: (...args: unknown[]) => updateRuleMock(...args),
  deleteMonitoringAlertRule: (...args: unknown[]) => deleteRuleMock(...args),
  testMonitoringAlertRuleDraft: (...args: unknown[]) => testRuleDraftMock(...args),
  testMonitoringAlertRuleById: (...args: unknown[]) => testRuleByIdMock(...args),
  listMonitoringAlertSilences: (...args: unknown[]) => listSilencesMock(...args),
  createMonitoringAlertSilence: (...args: unknown[]) => createSilenceMock(...args),
  expireMonitoringAlertSilence: (...args: unknown[]) => expireSilenceMock(...args),
  listNotificationChannels: (...args: unknown[]) => listChannelsMock(...args),
  createNotificationChannel: (...args: unknown[]) => createChannelMock(...args),
  updateNotificationChannel: (...args: unknown[]) => updateChannelMock(...args),
  deleteNotificationChannel: (...args: unknown[]) => deleteChannelMock(...args),
  testNotificationChannel: (...args: unknown[]) => testChannelMock(...args),
  testNotificationChannelDraft: (...args: unknown[]) => testChannelDraftMock(...args),
}));

vi.mock('../../MaterialIcon', () => ({
  MaterialIcon: ({ name }: { name: string }) => (
    <span
      data-testid={`material-icon-${name}`}
      className="material-symbols-rounded"
      aria-hidden="true"
    >
      {name}
    </span>
  ),
}));

const sampleDevices: Device[] = [
  {
    id: 'dev-1',
    hostname: 'core-rtr-01',
    ip: '10.0.0.1',
    device_type: 'router',
    poll_class: 'standard',
    poll_interval_override: null,
    polling_enabled: true,
    status: 'up',
    sys_name: 'core-rtr-01',
    sys_descr: 'RouterOS 7.15',
    hardware_model: 'CCR2116',
    vendor: 'mikrotik',
    managed: true,
    interfaces: [],
    area_ids: ['area-1'],
    backup_supported: true,
    metrics_source: 'snmp',
    prometheus_label_name: 'instance',
    prometheus_label_value: '10.0.0.1:9100',
  },
  {
    id: 'dev-2',
    hostname: 'edge-sw-02',
    ip: '10.0.0.2',
    device_type: 'switch',
    poll_class: 'standard',
    poll_interval_override: null,
    polling_enabled: true,
    status: 'up',
    sys_name: 'edge-sw-02',
    sys_descr: 'CRS326',
    hardware_model: 'CRS326',
    vendor: 'mikrotik',
    managed: true,
    interfaces: [],
    area_ids: ['area-1'],
    backup_supported: true,
    metrics_source: 'snmp',
    prometheus_label_name: 'instance',
    prometheus_label_value: '10.0.0.2:9100',
  },
];

const sampleAreas: Area[] = [
  {
    id: 'area-1',
    name: 'Backbone',
    description: 'Core ring',
    color: '#00E676',
    device_count: 2,
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
  },
];

const sampleDatasources: MonitoringDatasource[] = [
  {
    id: 'ds-vm-1',
    uid: 'ds-vm-1',
    name: 'Bundled VM',
    kind: 'metrics',
    type: 'victoriametrics',
    url: 'http://vm:8428',
    is_system: true,
    is_default: true,
    configured: true,
    auth_type: 'none',
    custom_header_names: [],
    has_secret: false,
    tls_skip_verify: false,
    timeout_seconds: 15,
    extra: {},
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
  },
];

const builtinRule: AlertRule = {
  id: 'rule-builtin-1',
  uid: 'builtin-high-cpu',
  name: 'High CPU',
  description: 'Built-in CPU threshold alert',
  rule_group: 'device-health',
  kind: 'metric',
  query_expr: 'theia_device_cpu_utilization_percent',
  condition: { operator: '>', threshold: 85, resolve_threshold: 75 },
  eval_interval_seconds: 60,
  for_seconds: 300,
  resolve_for_seconds: 60,
  repeat_interval_seconds: 14400,
  severity: 'critical',
  labels: {},
  annotations: { summary: 'CPU above 85% on {{ $labels.hostname }}' },
  channel_ids: ['ch-webhook-1'],
  notify_on_resolve: true,
  enabled: true,
  is_builtin: true,
  builtin_version: 1,
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-01T00:00:00Z',
};

const customRule: AlertRule = {
  id: 'rule-custom-1',
  uid: 'custom-link-flap',
  name: 'Core Link Flaps',
  description: 'Custom interface flap alert',
  rule_group: 'custom',
  kind: 'metric',
  query_expr: 'increase(theia_interface_link_downs_total[15m])',
  condition: { operator: '>=', threshold: 3 },
  eval_interval_seconds: 60,
  for_seconds: 60,
  resolve_for_seconds: 0,
  repeat_interval_seconds: 3600,
  severity: 'warning',
  labels: {},
  annotations: { summary: 'Interface flapping' },
  channel_ids: [],
  notify_on_resolve: false,
  enabled: false,
  is_builtin: false,
  builtin_version: 0,
  created_at: '2026-12-02T00:00:00Z',
  updated_at: '2026-12-02T00:00:00Z',
};

const sampleActiveAlerts: ActiveAlertsResponse = {
  native: [
    {
      id: 'inc-1',
      rule_id: 'rule-builtin-1',
      rule_uid: 'builtin-high-cpu',
      rule_name: 'High CPU',
      rule_group: 'device-health',
      kind: 'metric',
      is_builtin: true,
      fingerprint: 'fp-cpu-1',
      state: 'firing',
      severity: 'critical',
      device_id: 'dev-1',
      hostname: 'core-rtr-01',
      labels: { hostname: 'core-rtr-01', ip: '10.0.0.1' },
      annotations: {},
      summary: 'CPU at 94% for 6m',
      value: 94.2,
      firing_since: '2026-12-31T05:30:00Z',
      last_eval_at: '2026-12-31T06:00:00Z',
      silenced: false,
      silence_ids: [],
      updated_at: '2026-12-31T06:00:00Z',
    },
  ],
  external: [
    {
      device_id: 'dev-2',
      hostname: 'edge-sw-02',
      instance: '10.0.0.2:9100',
      severity: 'warning',
      alert_name: 'ExternalHighTemp',
      state: 'firing',
      summary: 'Chassis temp 71C',
      active_at: '2026-12-31T05:45:00Z',
    },
  ],
  counts: {
    firing: 3,
    pending: 2,
    silenced: 1,
    external_firing: 4,
  },
};

const sampleSilence: AlertSilence = {
  id: 'sil-1',
  comment: 'RouterOS v7.16 upgrade',
  rule_id: 'rule-builtin-1',
  rule_name: 'High CPU',
  device_id: 'dev-1',
  device_hostname: 'core-rtr-01',
  matchers: [{ name: 'if_name', operator: '=', value: 'ether1' }],
  starts_at: '2026-12-31T05:00:00Z',
  ends_at: '2026-12-31T08:00:00Z',
  expired_at: null,
  active: true,
  created_by: 'user-1',
  created_by_username: 'admin',
  created_at: '2026-12-31T05:00:00Z',
  updated_at: '2026-12-31T05:00:00Z',
};

const sampleWebhookChannel: NotificationChannel = {
  id: 'ch-webhook-1',
  name: 'NOC Ops Webhook',
  type: 'webhook',
  enabled: true,
  config: {
    webhook_url: 'https://hooks.internal.example/alerts?token=hidden',
    webhook_method: 'POST',
    webhook_headers: { 'X-Team': 'noc' },
    tls_skip_verify: false,
  },
  has_secret: true,
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-01T00:00:00Z',
};

const sampleSmtpChannel: NotificationChannel = {
  id: 'ch-smtp-1',
  name: 'NOC Email Relay',
  type: 'email',
  enabled: true,
  config: {
    smtp_host: 'smtp.internal.example',
    smtp_port: 587,
    smtp_tls_mode: 'starttls',
    smtp_username: 'theia',
    smtp_from: 'theia@example.com',
    smtp_to: ['noc@example.com'],
    tls_skip_verify: false,
  },
  has_secret: true,
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-01T00:00:00Z',
};

function makeHistoryPage(offset: number, total: number): AlertHistoryResponse {
  return {
    items: [
      {
        id: `hist-${offset}`,
        rule_id: 'rule-builtin-1',
        rule_uid: 'builtin-high-cpu',
        rule_name: 'High CPU',
        fingerprint: 'fp-cpu-1',
        event_type: offset === 0 ? 'notification_failed' : 'resolved',
        previous_state: 'pending',
        state: offset === 0 ? 'firing' : 'resolved',
        severity: 'critical',
        device_id: 'dev-1',
        hostname: 'core-rtr-01',
        summary: `History entry at offset ${offset}`,
        value: offset === 0 ? 94.2 : 41.0,
        labels: { hostname: 'core-rtr-01' },
        details: {
          error: '502 Bad Gateway',
          channel_name: 'NOC Ops Webhook',
          webhook_secret: 'must-never-render',
        },
        created_at: '2026-12-31T05:00:00Z',
      },
    ],
    total,
    limit: 50,
    offset,
    retention_days: 90,
  };
}

function renderAlertsView(overrides: Partial<AlertsViewProps> = {}) {
  const props: AlertsViewProps = {
    devices: sampleDevices,
    areas: sampleAreas,
    datasources: sampleDatasources,
    canManageAlerts: true,
    canManageDatasources: true,
    canReadMetrics: true,
    canReadLogs: true,
    ...overrides,
  };
  return render(<AlertsView {...props} />);
}

describe('AlertsView', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    fetchActiveMock.mockResolvedValue(sampleActiveAlerts);
    listRulesMock.mockResolvedValue([builtinRule, customRule]);
    listChannelsMock.mockResolvedValue({
      items: [sampleWebhookChannel, sampleSmtpChannel],
      redacted: false,
    });
    listSilencesMock.mockResolvedValue([sampleSilence]);
    fetchHistoryMock.mockResolvedValue(makeHistoryPage(0, 75));
    createRuleMock.mockResolvedValue({ ...customRule, id: 'rule-new' });
    updateRuleMock.mockResolvedValue({ ...builtinRule, enabled: false });
    deleteRuleMock.mockResolvedValue(undefined);
    testRuleByIdMock.mockResolvedValue({
      rule_id: builtinRule.id,
      ok: true,
      would_fire: true,
      total_series: 2,
      matching_count: 1,
      duration_ms: 12,
      samples: [
        {
          fingerprint: 'fp-1',
          labels: { hostname: 'core-rtr-01' },
          hostname: 'core-rtr-01',
          value: 93.4,
          would_fire: true,
          summary: 'CPU at 93.4%',
        },
      ],
    });
    testRuleDraftMock.mockResolvedValue({
      ok: true,
      would_fire: false,
      total_series: 1,
      matching_count: 0,
      duration_ms: 9,
      samples: [],
    });
    createSilenceMock.mockResolvedValue(sampleSilence);
    expireSilenceMock.mockResolvedValue({ ...sampleSilence, active: false });
    createChannelMock.mockResolvedValue({ ...sampleWebhookChannel, id: 'ch-new' });
    updateChannelMock.mockResolvedValue(sampleWebhookChannel);
    deleteChannelMock.mockResolvedValue(undefined);
    testChannelMock.mockResolvedValue({
      ok: true,
      status: 'ok',
      latency_ms: 28,
      message: 'Delivered HTTP 200',
    });
    testChannelDraftMock.mockResolvedValue({
      ok: true,
      status: 'ok',
      latency_ms: 35,
      message: 'Draft delivered HTTP 200',
    });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  describe('RBAC and tab strip', () => {
    it('renders all 5 sub-tabs when user has alerts:manage and datasources:manage', async () => {
      renderAlertsView({ canManageAlerts: true, canManageDatasources: true });

      await waitFor(() => expect(fetchActiveMock).toHaveBeenCalledTimes(1));
      const tablist = screen.getByRole('tablist', { name: 'Alerting sections' });
      const tabs = within(tablist).getAllByRole('tab');
      expect(tabs.map((tab) => tab.textContent)).toEqual([
        'Active',
        'Rules',
        'Silences',
        'History',
        'Channels',
      ]);
    });

    it('hides Channels tab, issues zero channel fetches, and shows read-only notices for monitoring:read-only users', async () => {
      renderAlertsView({
        canManageAlerts: false,
        canManageDatasources: false,
        canReadMetrics: true,
        canReadLogs: false,
      });

      await waitFor(() => expect(fetchActiveMock).toHaveBeenCalledTimes(1));
      expect(screen.queryByRole('tab', { name: 'Channels' })).not.toBeInTheDocument();
      expect(listChannelsMock).not.toHaveBeenCalled();
      expect(createChannelMock).not.toHaveBeenCalled();
      expect(updateChannelMock).not.toHaveBeenCalled();
      expect(deleteChannelMock).not.toHaveBeenCalled();
      expect(screen.queryByRole('button', { name: 'Silence' })).not.toBeInTheDocument();

      fireEvent.click(screen.getByRole('tab', { name: 'Rules' }));
      expect(await screen.findByText('Read-only view')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'New Rule' })).not.toBeInTheDocument();

      fireEvent.click(screen.getByRole('tab', { name: 'Silences' }));
      expect(await screen.findByText('Read-only access')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'New Silence' })).not.toBeInTheDocument();
    });

    it('shows permission notice and makes zero channel fetches when directly targeting channels without datasources:manage', async () => {
      renderAlertsView({
        canManageAlerts: false,
        canManageDatasources: false,
        initialTarget: { tab: 'alerts', alertSubTab: 'channels', requestId: 1 },
      });

      expect(await screen.findByText('Permission required')).toBeInTheDocument();
      expect(listChannelsMock).not.toHaveBeenCalled();
    });
  });

  describe('Active incidents tab', () => {
    it('shows KPI counts, native and external alerts, drill-down callbacks, and quick Silence prefill jump', async () => {
      const onOpenMetrics = vi.fn();
      const onOpenLogs = vi.fn();

      renderAlertsView({ onOpenMetrics, onOpenLogs });

      expect(await screen.findByText('CPU at 94% for 6m')).toBeInTheDocument();
      expect(screen.getByText('3')).toBeInTheDocument();
      expect(screen.getByText('2')).toBeInTheDocument();
      expect(screen.getByText('1')).toBeInTheDocument();
      expect(screen.getByText('4')).toBeInTheDocument();
      expect(screen.getByText('External Prometheus Firing Alerts')).toBeInTheDocument();
      expect(screen.getByText('ExternalHighTemp')).toBeInTheDocument();
      expect(screen.getByText('edge-sw-02')).toBeInTheDocument();

      fireEvent.click(screen.getByRole('button', { name: 'Open Metrics' }));
      expect(onOpenMetrics).toHaveBeenCalledWith({
        tab: 'metrics',
        deviceId: 'dev-1',
        hostname: 'core-rtr-01',
      });

      fireEvent.click(screen.getByRole('button', { name: 'Open Logs' }));
      expect(onOpenLogs).toHaveBeenCalledWith({
        tab: 'logs',
        deviceId: 'dev-1',
        hostname: 'core-rtr-01',
      });

      fireEvent.click(screen.getByRole('button', { name: 'Silence' }));
      const dialog = await screen.findByRole('dialog', { name: 'Create Alert Silence' });
      expect(within(dialog).getByLabelText('Alert Rule')).toHaveValue('rule-builtin-1');
      expect(within(dialog).getByLabelText('Device')).toHaveValue('dev-1');
      expect(screen.getByRole('tab', { name: 'Silences' })).toHaveAttribute(
        'aria-selected',
        'true',
      );
    });
  });

  describe('Rules tab', () => {
    it('toggles rule enabled, protects built-in delete, locks immutable built-in fields, and runs Test Rule dry-run', async () => {
      renderAlertsView();
      await waitFor(() => expect(listRulesMock).toHaveBeenCalledTimes(1));

      fireEvent.click(screen.getByRole('tab', { name: 'Rules' }));
      expect(await screen.findByText('High CPU')).toBeInTheDocument();
      expect(screen.getByText('Core Link Flaps')).toBeInTheDocument();

      expect(screen.getByRole('button', { name: 'Delete rule High CPU' })).toBeDisabled();
      expect(screen.getByRole('button', { name: 'Delete rule Core Link Flaps' })).toBeEnabled();

      fireEvent.click(screen.getByRole('switch', { name: 'Disable rule High CPU' }));
      await waitFor(() =>
        expect(updateRuleMock).toHaveBeenCalledWith('rule-builtin-1', { enabled: false }),
      );

      fireEvent.click(screen.getByRole('button', { name: 'Edit rule High CPU' }));
      const dialog = await screen.findByRole('dialog', { name: 'Edit Alert Rule' });
      expect(within(dialog).getByLabelText(/Rule Name/)).toBeDisabled();
      expect(within(dialog).getByLabelText(/Rule Group/)).toBeDisabled();
      expect(within(dialog).getByLabelText(/Rule Kind/)).toBeDisabled();
      expect(within(dialog).getByLabelText(/PromQL Query Expression/)).toBeDisabled();
      expect(within(dialog).getByLabelText(/Operator/)).toBeDisabled();
      expect(within(dialog).getByLabelText(/^Threshold\s*\*?$/)).toBeEnabled();

      fireEvent.click(within(dialog).getByRole('button', { name: 'Test Rule' }));
      expect(await within(dialog).findByText('1 / 2 matching')).toBeInTheDocument();
      expect(within(dialog).getByText('core-rtr-01')).toBeInTheDocument();
      expect(within(dialog).getByText('Would Fire')).toBeInTheDocument();
      expect(testRuleByIdMock).toHaveBeenCalledWith('rule-builtin-1');
    });

    it('creates and edits a custom rule and runs draft dry-run testing', async () => {
      renderAlertsView();
      await waitFor(() => expect(listRulesMock).toHaveBeenCalledTimes(1));

      fireEvent.click(screen.getByRole('tab', { name: 'Rules' }));
      fireEvent.click(await screen.findByRole('button', { name: 'New Rule' }));

      const createDialog = await screen.findByRole('dialog', { name: 'New Alert Rule' });
      fireEvent.change(within(createDialog).getByLabelText(/Rule Name/), {
        target: { value: 'High Memory' },
      });
      fireEvent.change(within(createDialog).getByLabelText(/PromQL Query Expression/), {
        target: { value: 'theia_device_memory_utilization_percent' },
      });
      fireEvent.change(within(createDialog).getByLabelText(/^Threshold\s*\*?$/), {
        target: { value: '90' },
      });

      fireEvent.click(within(createDialog).getByRole('button', { name: 'Test Rule' }));
      expect(await within(createDialog).findByText('0 / 1 matching')).toBeInTheDocument();
      expect(testRuleDraftMock).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'High Memory',
          kind: 'metric',
          query_expr: 'theia_device_memory_utilization_percent',
          condition: { operator: '>', threshold: 90 },
        }),
      );

      fireEvent.click(within(createDialog).getByRole('button', { name: 'Create Rule' }));
      await waitFor(() =>
        expect(createRuleMock).toHaveBeenCalledWith(
          expect.objectContaining({
            name: 'High Memory',
            kind: 'metric',
            query_expr: 'theia_device_memory_utilization_percent',
            condition: { operator: '>', threshold: 90 },
          }),
        ),
      );

      fireEvent.click(await screen.findByRole('button', { name: 'Edit rule Core Link Flaps' }));
      const editDialog = await screen.findByRole('dialog', { name: 'Edit Alert Rule' });
      fireEvent.change(within(editDialog).getByLabelText(/Rule Name/), {
        target: { value: 'Core Link Flaps Updated' },
      });
      fireEvent.click(within(editDialog).getByRole('button', { name: 'Save Rule' }));

      await waitFor(() =>
        expect(updateRuleMock).toHaveBeenCalledWith(
          'rule-custom-1',
          expect.objectContaining({ name: 'Core Link Flaps Updated' }),
        ),
      );
    });

    it('preserves required_permission, extra annotations, labels, and unknown datasource_id on custom metric rule edit & dry-run', async () => {
      const systemCustomMetricRule: AlertRule = {
        ...customRule,
        id: 'rule-sys-metric',
        name: 'System Queue Depth',
        datasource_id: 'ds-external-99',
        required_permission: 'monitoring:system:read',
        labels: { tier: 'system' },
        annotations: {
          summary: 'Queue high',
          runbook_url: 'https://runbooks.internal/queue',
        },
      };
      listRulesMock.mockResolvedValueOnce([builtinRule, systemCustomMetricRule]);

      renderAlertsView();
      await waitFor(() => expect(listRulesMock).toHaveBeenCalledTimes(1));

      fireEvent.click(screen.getByRole('tab', { name: 'Rules' }));
      fireEvent.click(await screen.findByRole('button', { name: 'Edit rule System Queue Depth' }));

      const editDialog = await screen.findByRole('dialog', { name: 'Edit Alert Rule' });
      const dsSelect = within(editDialog).getByLabelText(/Datasource/) as HTMLSelectElement;
      expect(dsSelect.value).toBe('ds-external-99');
      expect(within(editDialog).getByText('Datasource (ds-external-99)')).toBeInTheDocument();

      fireEvent.click(within(editDialog).getByRole('button', { name: 'Test Rule' }));
      await waitFor(() =>
        expect(testRuleDraftMock).toHaveBeenCalledWith(
          expect.objectContaining({
            rule_id: 'rule-sys-metric',
            datasource_id: 'ds-external-99',
            required_permission: 'monitoring:system:read',
            labels: { tier: 'system' },
            annotations: {
              summary: 'Queue high',
              runbook_url: 'https://runbooks.internal/queue',
            },
          }),
        ),
      );

      fireEvent.click(within(editDialog).getByRole('button', { name: 'Save Rule' }));
      await waitFor(() =>
        expect(updateRuleMock).toHaveBeenCalledWith(
          'rule-sys-metric',
          expect.objectContaining({
            datasource_id: 'ds-external-99',
            required_permission: 'monitoring:system:read',
            annotations: {
              summary: 'Queue high',
              runbook_url: 'https://runbooks.internal/queue',
            },
          }),
        ),
      );
    });
  });

  describe('Silences tab', () => {
    it('creates a silence with scope, label matcher, and duration preset, and expires via ConfirmDialog', async () => {
      renderAlertsView();
      await waitFor(() => expect(listRulesMock).toHaveBeenCalledTimes(1));

      fireEvent.click(screen.getByRole('tab', { name: 'Silences' }));
      expect(await screen.findByText('RouterOS v7.16 upgrade')).toBeInTheDocument();

      fireEvent.click(screen.getByRole('button', { name: 'New Silence' }));
      const dialog = await screen.findByRole('dialog', { name: 'Create Alert Silence' });

      fireEvent.change(within(dialog).getByLabelText('Device'), { target: { value: 'dev-2' } });
      fireEvent.change(within(dialog).getByLabelText('Area'), { target: { value: 'area-1' } });
      fireEvent.click(within(dialog).getByRole('button', { name: 'Add Matcher' }));
      fireEvent.change(within(dialog).getByLabelText('Matcher label name 1'), {
        target: { value: 'if_name' },
      });
      fireEvent.change(within(dialog).getByLabelText('Matcher operator 1'), {
        target: { value: '=~' },
      });
      fireEvent.change(within(dialog).getByLabelText('Matcher value 1'), {
        target: { value: 'ether.*' },
      });
      fireEvent.click(within(dialog).getByRole('button', { name: '4h' }));
      fireEvent.change(within(dialog).getByLabelText(/Reason \/ Comment/), {
        target: { value: 'Planned fiber splice' },
      });

      fireEvent.click(within(dialog).getByRole('button', { name: 'Create Silence' }));
      await waitFor(() =>
        expect(createSilenceMock).toHaveBeenCalledWith(
          expect.objectContaining({
            comment: 'Planned fiber splice',
            device_id: 'dev-2',
            area_id: 'area-1',
            matchers: [{ name: 'if_name', operator: '=~', value: 'ether.*' }],
          }),
        ),
      );

      fireEvent.click(screen.getByRole('button', { name: 'Expire Now' }));
      const confirmDialog = await screen.findByRole('dialog', { name: 'Expire Alert Silence' });
      fireEvent.click(within(confirmDialog).getByRole('button', { name: 'Expire Now' }));
      await waitFor(() => expect(expireSilenceMock).toHaveBeenCalledWith('sil-1'));
    });

    it('labels future scheduled silences as Scheduled and allows cancelling with Expire Now', async () => {
      const futureStart = new Date(Date.now() + 2 * 60 * 60 * 1000).toISOString();
      const futureEnd = new Date(Date.now() + 4 * 60 * 60 * 1000).toISOString();
      const scheduledSilence: AlertSilence = {
        ...sampleSilence,
        id: 'sil-scheduled',
        comment: 'Overnight core switch replacement',
        starts_at: futureStart,
        ends_at: futureEnd,
        expired_at: null,
        active: false,
      };
      listSilencesMock.mockResolvedValue([scheduledSilence]);

      renderAlertsView();
      await waitFor(() => expect(listRulesMock).toHaveBeenCalledTimes(1));

      fireEvent.click(screen.getByRole('tab', { name: 'Silences' }));
      expect(await screen.findByText('Overnight core switch replacement')).toBeInTheDocument();
      expect(screen.getByText('Scheduled')).toBeInTheDocument();
      expect(screen.getByText(/^Starts in /)).toBeInTheDocument();

      fireEvent.click(screen.getByRole('button', { name: 'Expire Now' }));
      const confirmDialog = await screen.findByRole('dialog', { name: 'Expire Alert Silence' });
      fireEvent.click(within(confirmDialog).getByRole('button', { name: 'Expire Now' }));
      await waitFor(() => expect(expireSilenceMock).toHaveBeenCalledWith('sil-scheduled'));
    });
  });

  describe('History tab', () => {
    it('displays Retention: 90d badge, hides secret details, applies filters, and paginates', async () => {
      fetchHistoryMock.mockImplementation(async (query: { offset?: number }) =>
        makeHistoryPage(query.offset ?? 0, 75),
      );

      renderAlertsView();
      await waitFor(() => expect(fetchActiveMock).toHaveBeenCalledTimes(1));

      fireEvent.click(screen.getByRole('tab', { name: 'History' }));
      expect(await screen.findByText('Retention: 90d')).toBeInTheDocument();
      expect(await screen.findByText('History entry at offset 0')).toBeInTheDocument();
      expect(screen.getByText('Showing 1–1 of 75')).toBeInTheDocument();
      expect(screen.queryByText(/must-never-render/)).not.toBeInTheDocument();

      fireEvent.change(screen.getByLabelText('Filter history by severity'), {
        target: { value: 'critical' },
      });
      await waitFor(() =>
        expect(fetchHistoryMock).toHaveBeenLastCalledWith(
          expect.objectContaining({ severity: 'critical', limit: 50, offset: 0 }),
          expect.any(Object),
        ),
      );

      fireEvent.change(screen.getByLabelText('Filter history by event type'), {
        target: { value: 'notification_failed' },
      });
      fireEvent.change(screen.getByLabelText('Filter history by device'), {
        target: { value: 'dev-1' },
      });
      await waitFor(() =>
        expect(fetchHistoryMock).toHaveBeenLastCalledWith(
          expect.objectContaining({
            severity: 'critical',
            event_type: 'notification_failed',
            device_id: 'dev-1',
            offset: 0,
          }),
          expect.any(Object),
        ),
      );

      fireEvent.click(screen.getByRole('button', { name: 'Next' }));
      await waitFor(() =>
        expect(fetchHistoryMock).toHaveBeenLastCalledWith(
          expect.objectContaining({ offset: 50, limit: 50 }),
          expect.any(Object),
        ),
      );
      expect(await screen.findByText('History entry at offset 50')).toBeInTheDocument();

      fireEvent.click(screen.getByRole('button', { name: 'Previous' }));
      await waitFor(() =>
        expect(fetchHistoryMock).toHaveBeenLastCalledWith(
          expect.objectContaining({ offset: 0, limit: 50 }),
          expect.any(Object),
        ),
      );
    });
  });

  describe('Channels tab', () => {
    it('creates a channel, runs row & draft Test Delivery, preserves saved secrets, and warns on webhook origin change', async () => {
      renderAlertsView();
      await waitFor(() => expect(listChannelsMock).toHaveBeenCalledTimes(1));

      fireEvent.click(screen.getByRole('tab', { name: 'Channels' }));
      expect(await screen.findByText('NOC Ops Webhook')).toBeInTheDocument();
      // Target summary strips query token from webhook URL.
      expect(screen.getByText('https://hooks.internal.example/alerts')).toBeInTheDocument();
      expect(screen.queryByText(/token=hidden/)).not.toBeInTheDocument();

      // Inline row Test Delivery.
      const webhookRow = screen.getByText('NOC Ops Webhook').closest('div.space-y-2');
      expect(webhookRow).not.toBeNull();
      fireEvent.click(
        within(webhookRow as HTMLElement).getByRole('button', { name: 'Test Delivery' }),
      );
      expect(await screen.findByText('Delivered HTTP 200')).toBeInTheDocument();
      expect(testChannelMock).toHaveBeenCalledWith('ch-webhook-1');

      // Create new channel with draft Test Delivery.
      fireEvent.click(screen.getByRole('button', { name: 'New Channel' }));
      const createDialog = await screen.findByRole('dialog', { name: 'Add Notification Channel' });
      fireEvent.change(within(createDialog).getByLabelText(/Channel Name/), {
        target: { value: 'Paging Webhook' },
      });
      fireEvent.change(within(createDialog).getByLabelText(/Webhook URL/), {
        target: { value: 'https://pager.internal.example/hook' },
      });
      fireEvent.click(within(createDialog).getByRole('button', { name: 'Test Delivery' }));
      expect(await within(createDialog).findByText('Draft delivered HTTP 200')).toBeInTheDocument();
      expect(testChannelDraftMock).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'Paging Webhook',
          type: 'webhook',
          config: expect.objectContaining({ webhook_url: 'https://pager.internal.example/hook' }),
        }),
      );
      fireEvent.click(within(createDialog).getByRole('button', { name: 'Add Channel' }));
      await waitFor(() =>
        expect(createChannelMock).toHaveBeenCalledWith(
          expect.objectContaining({ name: 'Paging Webhook', type: 'webhook' }),
        ),
      );

      // Edit saved webhook channel: preserves secret when blank, warns on origin change.
      fireEvent.click(await screen.findByRole('button', { name: 'Edit channel NOC Ops Webhook' }));
      const editDialog = await screen.findByRole('dialog', { name: 'Edit Notification Channel' });
      expect(within(editDialog).getByText('Credentials saved')).toBeInTheDocument();
      expect(within(editDialog).getByLabelText(/Authorization Header/)).toHaveAttribute(
        'placeholder',
        'Leave blank to keep saved credentials',
      );
      expect(
        within(editDialog).queryByText('Target host or origin changed'),
      ).not.toBeInTheDocument();

      fireEvent.change(within(editDialog).getByLabelText(/Webhook URL/), {
        target: { value: 'https://different-origin.example/alerts' },
      });
      expect(within(editDialog).getByText('Target host or origin changed')).toBeInTheDocument();

      // Revert to original origin so save preserves secret without re-entering.
      fireEvent.change(within(editDialog).getByLabelText(/Webhook URL/), {
        target: { value: 'https://hooks.internal.example/alerts?token=hidden' },
      });
      fireEvent.click(within(editDialog).getByRole('button', { name: 'Save Channel' }));
      await waitFor(() => {
        expect(updateChannelMock).toHaveBeenCalledTimes(1);
        const [, payload] = updateChannelMock.mock.calls[0];
        expect(payload.secrets).toBeUndefined();
        expect(payload.clear_secret).toBeUndefined();
      });
    });

    it('warns when SMTP host changes or TLS mode is downgraded to none', async () => {
      renderAlertsView();
      await waitFor(() => expect(listChannelsMock).toHaveBeenCalledTimes(1));

      fireEvent.click(screen.getByRole('tab', { name: 'Channels' }));
      fireEvent.click(await screen.findByRole('button', { name: 'Edit channel NOC Email Relay' }));

      const editDialog = await screen.findByRole('dialog', { name: 'Edit Notification Channel' });
      expect(within(editDialog).getByText('Credentials saved')).toBeInTheDocument();

      fireEvent.change(within(editDialog).getByLabelText(/SMTP Host/), {
        target: { value: 'relay2.internal.example' },
      });
      expect(within(editDialog).getByText('Target host or origin changed')).toBeInTheDocument();

      fireEvent.change(within(editDialog).getByLabelText(/TLS Mode/), {
        target: { value: 'none' },
      });
      expect(within(editDialog).getByText('TLS mode downgraded to None')).toBeInTheDocument();

      fireEvent.click(within(editDialog).getByRole('button', { name: 'Test Delivery' }));
      await waitFor(() =>
        expect(testChannelDraftMock).toHaveBeenCalledWith(
          expect.objectContaining({
            channel_id: 'ch-smtp-1',
            type: 'email',
            clear_secret: true,
            config: expect.objectContaining({ smtp_tls_mode: 'none' }),
          }),
        ),
      );

      fireEvent.click(within(editDialog).getByRole('button', { name: 'Save Channel' }));
      await waitFor(() =>
        expect(updateChannelMock).toHaveBeenCalledWith(
          'ch-smtp-1',
          expect.objectContaining({
            clear_secret: true,
            config: expect.objectContaining({ smtp_tls_mode: 'none' }),
          }),
        ),
      );
    });
  });

  describe('Live WebSocket refresh', () => {
    it('debounces MONITORING_ALERT_EVENT bursts into a single Active alerts refresh', async () => {
      vi.useFakeTimers();

      renderAlertsView();
      await act(async () => {
        await Promise.resolve();
      });
      expect(fetchActiveMock).toHaveBeenCalledTimes(1);

      act(() => {
        window.dispatchEvent(new CustomEvent(MONITORING_ALERT_EVENT, { detail: { id: 'inc-1' } }));
        vi.advanceTimersByTime(150);
        window.dispatchEvent(new CustomEvent(MONITORING_ALERT_EVENT, { detail: { id: 'inc-2' } }));
        vi.advanceTimersByTime(250);
      });
      expect(fetchActiveMock).toHaveBeenCalledTimes(1);

      await act(async () => {
        vi.advanceTimersByTime(60);
        await Promise.resolve();
      });
      expect(fetchActiveMock).toHaveBeenCalledTimes(2);
    });
  });
});
