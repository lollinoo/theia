/**
 * Exercises alerts panel component behavior so refactors preserve the documented contract.
 */
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { AlertsPanel, alertRowKey } from './AlertsPanel';
import type { AlertsPanelModel } from './panelModels';

vi.mock('./MaterialIcon', () => ({
  MaterialIcon: ({ name }: { name: string }) => (
    <span data-testid={`material-icon-${name}`} className="material-symbols-rounded">
      {name}
    </span>
  ),
}));

function mockAlert(
  overrides: Partial<AlertsPanelModel['firingAlerts'][number]> = {},
): AlertsPanelModel['firingAlerts'][number] {
  return {
    deviceId: 'dev-1',
    deviceLabel: 'router-01',
    alertName: 'HighCPU',
    severity: 'critical',
    state: 'firing',
    summary: 'CPU usage is high',
    ...overrides,
  };
}

function mockModel(overrides: Partial<AlertsPanelModel> = {}): AlertsPanelModel {
  return {
    activeAlertCount: 1,
    firingAlerts: [mockAlert()],
    resolvedAlerts: [],
    prometheusDiagnostics: null,
    ...overrides,
  };
}

describe('AlertsPanel (COMP-06)', () => {
  it('uses alert row occurrence as a final key tie breaker for duplicate alert rows', () => {
    const alert = mockAlert();

    expect(alertRowKey(alert, 'firing', 0)).not.toBe(alertRowKey(alert, 'firing', 1));
  });

  it('firing status dot has animate-pulse class', () => {
    const alerts = [mockAlert({ state: 'firing' })];
    const { container } = render(<AlertsPanel model={mockModel({ firingAlerts: alerts })} />);
    const spans = Array.from(container.querySelectorAll('span'));
    const firingDot = spans.find(
      (s) => s.className.includes('bg-status-down') && s.className.includes('animate-pulse'),
    );
    expect(firingDot).not.toBeUndefined();
  });

  it('uses the semantic down glow for firing alerts', () => {
    const { container } = render(<AlertsPanel model={mockModel()} />);
    const firingDot = container.querySelector('.bg-status-down');

    expect(firingDot).toHaveStyle({ boxShadow: 'var(--nt-glow-status-down)' });
  });

  it('uses the semantic ok glow for resolved alerts', () => {
    const { container } = render(
      <AlertsPanel
        model={mockModel({
          firingAlerts: [],
          resolvedAlerts: [mockAlert({ state: 'resolved' })],
        })}
      />,
    );
    const resolvedDot = container.querySelector('.bg-status-up');

    expect(resolvedDot).toHaveStyle({ boxShadow: 'var(--nt-glow-status-ok)' });
  });

  it('alert cards do not have border border-outline class', () => {
    const alerts = [mockAlert({ state: 'firing' })];
    const { container } = render(<AlertsPanel model={mockModel({ firingAlerts: alerts })} />);
    const alertCard = container.querySelector('.bg-elevated');
    expect(alertCard).not.toBeNull();
    expect(alertCard?.className).not.toContain('border border-outline');
  });

  it('has motion-reduce:animate-none on pulse elements', () => {
    const alerts = [mockAlert({ state: 'firing' })];
    const { container } = render(<AlertsPanel model={mockModel({ firingAlerts: alerts })} />);
    expect(container.innerHTML).toContain('motion-reduce:animate-none');
  });

  it('renders Prometheus health as diagnostics only', () => {
    const { getByText } = render(
      <AlertsPanel
        model={mockModel({
          activeAlertCount: 0,
          firingAlerts: [],
          prometheusDiagnostics: {
            title: 'Prometheus diagnostics unavailable',
            detail:
              'Runtime status and alerts use normalized telemetry. Prometheus health is shown here for operator diagnostics only.',
          },
        })}
      />,
    );

    expect(getByText('Prometheus diagnostics unavailable')).toBeInTheDocument();
    expect(getByText(/operator diagnostics only/i)).toBeInTheDocument();
  });

  it('renders resolved alerts from the adapted model', () => {
    const { getByText } = render(
      <AlertsPanel
        model={mockModel({
          activeAlertCount: 0,
          firingAlerts: [],
          resolvedAlerts: [mockAlert({ state: 'resolved', alertName: 'RecoveredCPU' })],
        })}
      />,
    );

    expect(getByText('Resolved alerts (1)')).toBeInTheDocument();
    expect(getByText('Problem: Recovered CPU')).toBeInTheDocument();
  });

  it('shows the authoritative active alert count when normalized totals exceed rendered rows', () => {
    const { getByText } = render(
      <AlertsPanel
        model={mockModel({
          firingAlerts: [mockAlert()],
          activeAlertCount: 3,
        })}
      />,
    );

    expect(getByText('Active alerts (3)')).toBeInTheDocument();
    expect(
      getByText(
        /runtime reports 3 active alerts, but only 1 can be shown as individual rows right now/i,
      ),
    ).toBeInTheDocument();
  });

  it('shows runtime active alert count when no individual rows can be rendered', () => {
    const { getByText, queryByText } = render(
      <AlertsPanel
        model={mockModel({
          activeAlertCount: 2,
          firingAlerts: [],
        })}
      />,
    );

    expect(getByText('Active alerts (2)')).toBeInTheDocument();
    expect(
      getByText(/runtime reports 2 active alerts, but no individual rows can be shown right now/i),
    ).toBeInTheDocument();
    expect(queryByText('No active alerts')).not.toBeInTheDocument();
  });

  it('uses singular active alert copy when one runtime alert has no row', () => {
    const { getByText, queryByText } = render(
      <AlertsPanel
        model={mockModel({
          activeAlertCount: 1,
          firingAlerts: [],
        })}
      />,
    );

    expect(getByText('Active alerts (1)')).toBeInTheDocument();
    expect(
      getByText(/runtime reports 1 active alert, but no individual rows can be shown right now/i),
    ).toBeInTheDocument();
    expect(queryByText('No active alerts')).not.toBeInTheDocument();
  });

  it.each([
    ['HighCPU', 'High CPU'],
    ['SNMPDegraded', 'SNMP degraded'],
    ['ALERT_CPU_HIGH', 'Alert CPU high'],
    ['HTTP5xxErrors', 'HTTP 5xx errors'],
    ['BGPNeighborDown', 'BGP neighbor down'],
  ])('renders %s as the readable problem title %s', (alertName, expectedTitle) => {
    const { getByText } = render(
      <AlertsPanel
        model={mockModel({
          firingAlerts: [mockAlert({ alertName })],
        })}
      />,
    );

    expect(getByText(`Problem: ${expectedTitle}`)).toBeInTheDocument();
  });

  it('renders the device label as the primary location and normalizes the problem title', () => {
    const { getByText } = render(
      <AlertsPanel
        model={mockModel({
          firingAlerts: [
            mockAlert({
              deviceLabel: 'core-router-01',
              alertName: 'LinkTelemetryUnavailable',
            }),
          ],
        })}
      />,
    );

    expect(getByText('core-router-01')).toHaveClass('text-sm', 'font-medium', 'text-on-bg');
    expect(getByText('Problem: Link telemetry unavailable')).toBeInTheDocument();
    expect(getByText('Details: CPU usage is high')).toBeInTheDocument();
  });

  it('does not render Prometheus diagnostics without a diagnostics model', () => {
    const { queryByText } = render(
      <AlertsPanel model={mockModel({ activeAlertCount: 0, firingAlerts: [] })} />,
    );

    expect(queryByText('Prometheus diagnostics unavailable')).not.toBeInTheDocument();
  });

  it('keeps alertRowKey stable across mutable summary and label changes', () => {
    const first = mockAlert({ deviceLabel: 'core-1', summary: 'CPU at 91%' });
    const updated = mockAlert({ deviceLabel: 'core-1-renamed', summary: 'CPU at 97%' });

    expect(alertRowKey(first, 'firing', 0)).toBe('firing:dev-1:HighCPU');
    expect(alertRowKey(updated, 'firing', 0)).toBe('firing:dev-1:HighCPU');
    expect(alertRowKey(first, 'firing', 1)).toBe('firing:dev-1:HighCPU:1');
  });

  it('windows large outage lists above 100 alerts and expands on Show more', () => {
    const firingAlerts = Array.from({ length: 130 }, (_, index) =>
      mockAlert({
        deviceId: `dev-${index}`,
        deviceLabel: `router-${index}`,
        alertName: 'DeviceUnreachable',
      }),
    );

    const { container } = render(
      <AlertsPanel model={mockModel({ activeAlertCount: 130, firingAlerts })} />,
    );

    expect(container.querySelectorAll('.bg-elevated')).toHaveLength(100);
    expect(screen.getByText('Showing 100 of 130 active alerts')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Show more (30 remaining)' }));
    expect(container.querySelectorAll('.bg-elevated')).toHaveLength(130);
  });

  it('renders optional Manage Alerts button when onOpenAlertsWorkspace is provided', () => {
    const onOpenAlertsWorkspace = vi.fn();
    const { rerender } = render(<AlertsPanel model={mockModel()} />);

    expect(screen.queryByRole('button', { name: /Manage Alerts/ })).not.toBeInTheDocument();

    rerender(<AlertsPanel model={mockModel()} onOpenAlertsWorkspace={onOpenAlertsWorkspace} />);
    fireEvent.click(screen.getByRole('button', { name: /Manage Alerts/ }));

    expect(onOpenAlertsWorkspace).toHaveBeenCalledTimes(1);
  });

  it('gates per-device Silence button on onSilenceDevice, canManageAlerts, and deviceId', () => {
    const onSilenceDevice = vi.fn();
    const { rerender } = render(
      <AlertsPanel model={mockModel()} onSilenceDevice={onSilenceDevice} canManageAlerts={false} />,
    );

    expect(screen.queryByRole('button', { name: /Silence/i })).not.toBeInTheDocument();

    rerender(
      <AlertsPanel
        model={mockModel({ firingAlerts: [mockAlert({ deviceId: '' })] })}
        onSilenceDevice={onSilenceDevice}
        canManageAlerts
      />,
    );
    expect(screen.queryByRole('button', { name: /Silence/i })).not.toBeInTheDocument();

    rerender(
      <AlertsPanel
        model={mockModel({
          firingAlerts: [mockAlert({ deviceId: 'dev-42', deviceLabel: 'edge-gw-42' })],
        })}
        onSilenceDevice={onSilenceDevice}
        canManageAlerts
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Silence alerts for edge-gw-42' }));
    expect(onSilenceDevice).toHaveBeenCalledWith('dev-42');
  });
});
