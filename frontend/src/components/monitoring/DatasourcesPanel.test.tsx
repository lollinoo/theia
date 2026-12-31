/**
 * Component tests for DatasourcesPanel and DatasourceFormModal:
 * Metrics/Logs grouping, System (Bundled) protection, Add/Edit modal lifecycle
 * (kind/type lock, auth_type none/basic/bearer/header, saved secret hints & clear_secret,
 * Loki Org ID, TLS skip verify warning, inline draft Test Connection),
 * ConfirmDialog deletion, and legacy_prometheus_url prefill banner.
 */
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { MonitoringDatasource } from '../../api/monitoringDatasources';

const mockCreateMonitoringDatasource = vi.fn();
const mockUpdateMonitoringDatasource = vi.fn();
const mockDeleteMonitoringDatasource = vi.fn();
const mockTestMonitoringDatasource = vi.fn();
const mockTestMonitoringDatasourceDraft = vi.fn();

vi.mock('../../api/monitoringDatasources', async () => {
  const actual = await vi.importActual<typeof import('../../api/monitoringDatasources')>(
    '../../api/monitoringDatasources',
  );
  return {
    ...actual,
    createMonitoringDatasource: (...args: unknown[]) => mockCreateMonitoringDatasource(...args),
    updateMonitoringDatasource: (...args: unknown[]) => mockUpdateMonitoringDatasource(...args),
    deleteMonitoringDatasource: (...args: unknown[]) => mockDeleteMonitoringDatasource(...args),
    testMonitoringDatasource: (...args: unknown[]) => mockTestMonitoringDatasource(...args),
    testMonitoringDatasourceDraft: (...args: unknown[]) =>
      mockTestMonitoringDatasourceDraft(...args),
  };
});

import { DatasourcesPanel } from './DatasourcesPanel';

function makeDatasource(overrides: Partial<MonitoringDatasource> = {}): MonitoringDatasource {
  return {
    id: 'ds-1',
    uid: 'ds-1',
    name: 'External Prom',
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
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  };
}

const bundledMetrics = makeDatasource({
  id: 'bundled-vm',
  uid: 'bundled-victoriametrics',
  name: 'VictoriaMetrics (Bundled)',
  type: 'victoriametrics',
  url: 'http://victoriametrics:8428',
  is_system: true,
  is_default: false,
});

const externalMetrics = makeDatasource({
  id: 'ext-prom',
  uid: 'ext-prom',
  name: 'Regional Prometheus',
  type: 'prometheus',
  url: 'https://prom.internal:9090',
  is_system: false,
  is_default: true,
  auth_type: 'header',
  custom_header_names: ['X-API-Key'],
  has_secret: true,
});

const bundledLogs = makeDatasource({
  id: 'bundled-vl',
  uid: 'bundled-victorialogs',
  name: 'VictoriaLogs (Bundled)',
  kind: 'logs',
  type: 'victorialogs',
  url: 'http://victorialogs:9428',
  is_system: true,
  is_default: true,
});

const externalLoki = makeDatasource({
  id: 'ext-loki',
  uid: 'ext-loki',
  name: 'Tenant Loki',
  kind: 'logs',
  type: 'loki',
  url: 'https://loki.internal:3100',
  is_system: false,
  is_default: false,
  auth_type: 'basic',
  basic_username: 'ops',
  has_secret: true,
  extra: { org_id: 'tenant-prod' },
});

describe('DatasourcesPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockCreateMonitoringDatasource.mockResolvedValue(externalMetrics);
    mockUpdateMonitoringDatasource.mockResolvedValue(externalMetrics);
    mockDeleteMonitoringDatasource.mockResolvedValue(undefined);
    mockTestMonitoringDatasource.mockResolvedValue({
      ok: true,
      status: 'ok',
      latency_ms: 18,
      version: '2.51.0',
      message: 'Ready',
    });
    mockTestMonitoringDatasourceDraft.mockResolvedValue({
      ok: true,
      status: 'ok',
      latency_ms: 27,
      version: '1.159.0',
      message: 'Connected',
    });
  });

  it('groups metrics and logs datasources, protects system rows, supports Set Default and row Test Connection', async () => {
    const onRefresh = vi.fn().mockResolvedValue(undefined);
    render(
      <DatasourcesPanel
        datasources={[bundledMetrics, externalMetrics, bundledLogs, externalLoki]}
        loading={false}
        error={null}
        onRefresh={onRefresh}
      />,
    );

    const metricsSection = screen.getByText('Metrics Datasources').closest('section')!;
    const logsSection = screen.getByText('Logs Datasources').closest('section')!;

    expect(within(metricsSection).getByText('VictoriaMetrics (Bundled)')).toBeInTheDocument();
    expect(within(metricsSection).getByText('Regional Prometheus')).toBeInTheDocument();
    expect(within(logsSection).getByText('VictoriaLogs (Bundled)')).toBeInTheDocument();
    expect(within(logsSection).getByText('Tenant Loki')).toBeInTheDocument();

    // System datasources have System (Bundled) badge and no Edit/Delete buttons.
    expect(screen.getAllByText('System (Bundled)')).toHaveLength(2);
    expect(
      screen.queryByRole('button', { name: 'Edit datasource VictoriaMetrics (Bundled)' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Delete datasource VictoriaMetrics (Bundled)' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Edit datasource VictoriaLogs (Bundled)' }),
    ).not.toBeInTheDocument();

    // Set Default works on a bundled system datasource.
    fireEvent.click(within(metricsSection).getByRole('button', { name: 'Set Default' }));
    await waitFor(() => {
      expect(mockUpdateMonitoringDatasource).toHaveBeenCalledWith('bundled-vm', {
        is_default: true,
      });
      expect(onRefresh).toHaveBeenCalledTimes(1);
    });

    // Row Test Connection displays status, latency, and version.
    const testButtons = within(metricsSection).getAllByRole('button', { name: 'Test Connection' });
    fireEvent.click(testButtons[0]);
    await waitFor(() => {
      expect(mockTestMonitoringDatasource).toHaveBeenCalledWith('bundled-vm');
      expect(within(metricsSection).getByText('Healthy')).toBeInTheDocument();
      expect(within(metricsSection).getByText('18 ms')).toBeInTheDocument();
      expect(within(metricsSection).getByText('v2.51.0')).toBeInTheDocument();
    });
  });

  it('supports Add modal dynamic auth rows, Loki Org ID visibility, TLS warning, and inline draft Test Connection', async () => {
    const onRefresh = vi.fn().mockResolvedValue(undefined);
    render(
      <DatasourcesPanel
        datasources={[bundledMetrics, bundledLogs]}
        loading={false}
        error={null}
        onRefresh={onRefresh}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Add Datasource' }));
    const dialog = screen.getByRole('dialog');

    fireEvent.change(within(dialog).getByLabelText(/Name/), { target: { value: 'Edge Loki' } });
    expect(within(dialog).queryByLabelText(/Loki Org ID/)).not.toBeInTheDocument();

    // Switch kind to logs and type to loki -> Org ID input becomes visible.
    fireEvent.change(within(dialog).getByLabelText(/^Kind/), { target: { value: 'logs' } });
    fireEvent.change(within(dialog).getByLabelText(/^Type/), { target: { value: 'loki' } });
    expect(within(dialog).getByLabelText(/Loki Org ID/)).toBeInTheDocument();

    fireEvent.change(within(dialog).getByLabelText(/Loki Org ID/), {
      target: { value: 'isp-tenant-1' },
    });
    fireEvent.change(within(dialog).getByLabelText(/Endpoint URL/), {
      target: { value: 'https://loki.internal:3100' },
    });

    // Dynamic custom headers (auth_type: 'header') with show/hide secret toggle.
    fireEvent.change(within(dialog).getByLabelText('Auth Type'), {
      target: { value: 'header' },
    });
    fireEvent.change(within(dialog).getByLabelText('Header name 1'), {
      target: { value: 'X-API-Key' },
    });
    const headerVal1 = within(dialog).getByLabelText('Header value 1') as HTMLInputElement;
    expect(headerVal1.type).toBe('password');
    fireEvent.click(within(dialog).getByRole('button', { name: 'Show header values' }));
    expect(headerVal1.type).toBe('text');
    fireEvent.click(within(dialog).getByRole('button', { name: 'Hide header values' }));
    expect(headerVal1.type).toBe('password');
    fireEvent.change(headerVal1, {
      target: { value: 'k-123' },
    });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Add header' }));
    fireEvent.change(within(dialog).getByLabelText('Header name 2'), {
      target: { value: 'X-Env' },
    });
    fireEvent.change(within(dialog).getByLabelText('Header value 2'), {
      target: { value: 'prod' },
    });

    // TLS skip verify warning.
    fireEvent.click(within(dialog).getByLabelText('Skip TLS certificate verification'));
    expect(within(dialog).getByText(/Disables TLS certificate verification/)).toBeInTheDocument();

    // Inline draft Test Connection shows status, latency, and version.
    fireEvent.click(within(dialog).getByRole('button', { name: 'Test Connection' }));
    await waitFor(() => {
      expect(mockTestMonitoringDatasourceDraft).toHaveBeenCalledWith({
        name: 'Edge Loki',
        kind: 'logs',
        type: 'loki',
        url: 'https://loki.internal:3100',
        auth_type: 'header',
        tls_skip_verify: true,
        timeout_seconds: 15,
        extra: { org_id: 'isp-tenant-1' },
        secrets: { custom_headers: { 'X-API-Key': 'k-123', 'X-Env': 'prod' } },
      });
      expect(within(dialog).getByText('Connection healthy')).toBeInTheDocument();
      expect(within(dialog).getByText('27 ms')).toBeInTheDocument();
      expect(within(dialog).getByText('v1.159.0')).toBeInTheDocument();
    });

    // Remove second header row and submit.
    fireEvent.click(within(dialog).getByRole('button', { name: 'Remove header row 2' }));
    fireEvent.click(within(dialog).getByRole('button', { name: 'Add Datasource' }));

    await waitFor(() => {
      expect(mockCreateMonitoringDatasource).toHaveBeenCalledWith({
        name: 'Edge Loki',
        kind: 'logs',
        type: 'loki',
        url: 'https://loki.internal:3100',
        is_default: false,
        auth_type: 'header',
        tls_skip_verify: true,
        timeout_seconds: 15,
        extra: { org_id: 'isp-tenant-1' },
        secrets: { custom_headers: { 'X-API-Key': 'k-123' } },
      });
      expect(onRefresh).toHaveBeenCalledTimes(1);
    });
  });

  it('locks kind/type on edit, shows saved secret hint, supports clear_secret, and passes datasource_id to draft test', async () => {
    const onRefresh = vi.fn().mockResolvedValue(undefined);
    render(
      <DatasourcesPanel
        datasources={[bundledMetrics, externalMetrics, externalLoki]}
        loading={false}
        error={null}
        onRefresh={onRefresh}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Edit datasource Regional Prometheus' }));
    const dialog = screen.getByRole('dialog');

    expect(within(dialog).getByLabelText(/^Kind/)).toBeDisabled();
    expect(within(dialog).getByLabelText(/^Type/)).toBeDisabled();
    expect(within(dialog).getByLabelText(/Set as default metrics datasource/)).toBeDisabled();
    expect(
      within(dialog).getByText('Mark another metrics datasource as default to switch.'),
    ).toBeInTheDocument();
    expect(within(dialog).getByText('Saved headers:')).toBeInTheDocument();
    expect(within(dialog).getByText('X-API-Key')).toBeInTheDocument();

    // Draft test includes datasource_id without forcing re-entry of saved secret.
    fireEvent.click(within(dialog).getByRole('button', { name: 'Test Connection' }));
    await waitFor(() => {
      expect(mockTestMonitoringDatasourceDraft).toHaveBeenCalledWith(
        expect.objectContaining({
          datasource_id: 'ext-prom',
          auth_type: 'header',
        }),
      );
    });

    // Toggle clear_secret and save.
    fireEvent.click(within(dialog).getByLabelText('Clear saved secret'));
    expect(within(dialog).getByLabelText('Header name 1')).toBeDisabled();
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save Datasource' }));

    await waitFor(() => {
      expect(mockUpdateMonitoringDatasource).toHaveBeenCalledWith(
        'ext-prom',
        expect.objectContaining({
          clear_secret: true,
        }),
      );
      expect(onRefresh).toHaveBeenCalledTimes(1);
    });
  });

  it('confirms deletion via ConfirmDialog and supports legacy_prometheus_url prefill banner', async () => {
    const onRefresh = vi.fn().mockResolvedValue(undefined);
    const { rerender } = render(
      <DatasourcesPanel
        datasources={[bundledMetrics, externalMetrics]}
        legacyPrometheusUrl="http://legacy-prom:9090"
        loading={false}
        error={null}
        onRefresh={onRefresh}
      />,
    );

    // Legacy banner visible and opens prefilled modal.
    expect(screen.getByText('Legacy Prometheus URL detected')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Add as Datasource' }));
    const createDialog = screen.getByRole('dialog');
    expect((within(createDialog).getByLabelText(/Name/) as HTMLInputElement).value).toBe(
      'Legacy Prometheus',
    );
    expect((within(createDialog).getByLabelText(/Endpoint URL/) as HTMLInputElement).value).toBe(
      'http://legacy-prom:9090',
    );
    fireEvent.click(within(createDialog).getByRole('button', { name: 'Cancel' }));

    // Delete confirmation flow.
    fireEvent.click(screen.getByRole('button', { name: 'Delete datasource Regional Prometheus' }));
    const confirmDialog = screen.getByRole('dialog');
    expect(
      within(confirmDialog).getByRole('heading', { name: 'Delete Datasource' }),
    ).toBeInTheDocument();
    fireEvent.click(within(confirmDialog).getByRole('button', { name: 'Delete Datasource' }));

    await waitFor(() => {
      expect(mockDeleteMonitoringDatasource).toHaveBeenCalledWith('ext-prom');
      expect(onRefresh).toHaveBeenCalledTimes(1);
    });

    // Banner hides when URL already exists (ignoring case & trailing slash).
    rerender(
      <DatasourcesPanel
        datasources={[bundledMetrics, externalMetrics]}
        legacyPrometheusUrl="HTTPS://PROM.INTERNAL:9090/"
        loading={false}
        error={null}
        onRefresh={onRefresh}
      />,
    );
    expect(screen.queryByText('Legacy Prometheus URL detected')).not.toBeInTheDocument();
  });
});
