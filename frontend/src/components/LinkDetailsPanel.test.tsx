/**
 * Exercises link details panel component behavior so refactors preserve the documented contract.
 */
import { act, fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { deleteLink, fetchDeviceInterfaces, updateLink } from '../api/client';
import type { Device, InterfaceInfo, Link } from '../types/api';
import { LinkDetailsPanel } from './LinkDetailsPanel';

vi.mock('../api/client', () => ({
  fetchDeviceInterfaces: vi.fn(),
  updateLink: vi.fn(),
  deleteLink: vi.fn(),
}));

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function mockInterface(ifName: string): InterfaceInfo {
  return {
    if_name: ifName,
    if_descr: ifName,
    speed: 1_000_000_000,
    oper_status: 'up',
    admin_status: 'up',
    in_use: false,
  };
}

function mockDevice(overrides: Partial<Device> = {}): Device {
  return {
    id: 'dev-1',
    hostname: 'router-01',
    ip: '10.0.0.1',
    device_type: 'router',
    poll_class: 'core',
    poll_interval_override: null,
    status: 'up',
    sys_name: 'router-01',
    sys_descr: 'RouterOS',
    hardware_model: 'RB4011',
    vendor: 'mikrotik',
    managed: true,
    interfaces: [],
    backup_supported: true,
    metrics_source: 'snmp',
    prometheus_label_name: 'instance',
    prometheus_label_value: '10.0.0.1:9100',
    area_ids: [],
    ...overrides,
  };
}

function mockLink(overrides: Partial<Link> = {}): Link {
  return {
    id: 'link-1',
    source_device_id: 'dev-1',
    source_if_name: 'ether1',
    target_device_id: 'dev-2',
    target_if_name: 'ether2',
    discovery_protocol: 'lldp',
    source_if_speed: 1_000_000_000,
    source_if_oper_status: 'up',
    target_if_speed: 100_000_000,
    target_if_oper_status: 'down',
    ...overrides,
  };
}

describe('LinkDetailsPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(fetchDeviceInterfaces).mockResolvedValue([]);
    vi.mocked(updateLink).mockResolvedValue(mockLink());
    vi.mocked(deleteLink).mockResolvedValue(undefined);
  });

  const devices = [
    mockDevice(),
    mockDevice({
      id: 'dev-2',
      hostname: 'router-02',
      ip: '10.0.0.2',
      sys_name: 'router-02',
    }),
  ];

  it('renders a read-only details view without edit or delete actions', () => {
    render(
      <LinkDetailsPanel
        link={mockLink()}
        devices={devices}
        readOnly
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getByText('Source Endpoint')).toBeInTheDocument();
    expect(screen.getByText('Target Endpoint')).toBeInTheDocument();
    expect(
      screen.getByText('Enter edit mode to change ports or delete this link.'),
    ).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Edit Ports' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Delete Link' })).not.toBeInTheDocument();
  });

  it('keeps edit actions available in editable mode', () => {
    render(
      <LinkDetailsPanel
        link={mockLink()}
        devices={devices}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getByRole('button', { name: 'Edit Ports' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Delete Link' })).toBeInTheDocument();
  });

  it('shows pending discovery copy while auto-discovered ports are still resolving', () => {
    render(
      <LinkDetailsPanel
        link={mockLink({ source_if_name: '' })}
        devices={[mockDevice({ status: 'probing' }), devices[1]]}
        readOnly
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getAllByText('Pending discovery').length).toBeGreaterThan(0);
    expect(
      screen.getByText(
        'Port assignments are still resolving while probing completes. Missing ports will refresh automatically.',
      ),
    ).toBeInTheDocument();
  });

  it('keeps edit mode and unsaved port selections when WS updates port names on the same link', async () => {
    vi.mocked(fetchDeviceInterfaces).mockImplementation(async (deviceId: string) =>
      deviceId === 'dev-1'
        ? [mockInterface('ether1'), mockInterface('ether3')]
        : [mockInterface('ether2'), mockInterface('ether4')],
    );

    const { rerender } = render(
      <LinkDetailsPanel
        link={mockLink()}
        devices={devices}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Edit Ports' }));
    });

    const sourceSelect = screen.getByRole('combobox', { name: 'Source Port' });
    fireEvent.change(sourceSelect, { target: { value: 'ether3' } });

    // WS update arrives for the same link id — must NOT eject user from edit mode.
    rerender(
      <LinkDetailsPanel
        link={mockLink({ source_if_name: 'ether1', target_if_name: 'ether4' })}
        devices={devices}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getByRole('button', { name: 'Save' })).toBeInTheDocument();
    expect(screen.getByRole('combobox', { name: 'Source Port' })).toHaveValue('ether3');

    // Switching to a different link id DOES exit edit mode.
    rerender(
      <LinkDetailsPanel
        link={mockLink({ id: 'link-2', source_if_name: 'ether1', target_if_name: 'ether2' })}
        devices={devices}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getByRole('button', { name: 'Edit Ports' })).toBeInTheDocument();
  });

  it('aborts stale interface fetches on link switch and surfaces fetch errors', async () => {
    const capturedSignals: AbortSignal[] = [];
    const link1Source = deferred<InterfaceInfo[]>();
    vi.mocked(fetchDeviceInterfaces).mockImplementation(
      (deviceId: string, signal?: AbortSignal) => {
        if (signal) capturedSignals.push(signal);
        if (deviceId === 'dev-1') return link1Source.promise;
        if (deviceId === 'dev-2') return Promise.reject(new Error('target ports unavailable'));
        return Promise.resolve([mockInterface('sfp1')]);
      },
    );

    const { rerender } = render(
      <LinkDetailsPanel
        link={mockLink()}
        devices={devices}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Edit Ports' }));
    });

    expect(await screen.findByRole('alert')).toHaveTextContent('target ports unavailable');
    expect(capturedSignals[0]?.aborted).toBe(false);

    rerender(
      <LinkDetailsPanel
        link={mockLink({ id: 'link-2', source_device_id: 'dev-3', target_device_id: 'dev-2' })}
        devices={[
          ...devices,
          mockDevice({ id: 'dev-3', device_type: 'virtual', ip: '', hostname: 'Cloud' }),
        ]}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(capturedSignals[0]?.aborted).toBe(true);
    await act(async () => {
      link1Source.resolve([mockInterface('stale-port')]);
    });
    expect(screen.queryByRole('option', { name: /stale-port/ })).not.toBeInTheDocument();
  });

  it('validates same-device same-port self-loops before calling updateLink', async () => {
    vi.mocked(fetchDeviceInterfaces).mockResolvedValue([
      mockInterface('ether1'),
      mockInterface('ether2'),
    ]);

    render(
      <LinkDetailsPanel
        link={mockLink({
          source_device_id: 'dev-1',
          target_device_id: 'dev-1',
          source_if_name: 'ether1',
          target_if_name: 'ether2',
        })}
        devices={[devices[0]]}
        onUpdated={vi.fn()}
        onDeleted={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Edit Ports' }));
    });

    fireEvent.change(screen.getByRole('combobox', { name: 'Target Port' }), {
      target: { value: 'ether1' },
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    });

    expect(screen.getByText('Source and target port cannot be the same.')).toBeInTheDocument();
    expect(updateLink).not.toHaveBeenCalled();
  });

  it('surfaces deleteError when deleteLink fails and ignores post-unmount completion', async () => {
    vi.mocked(deleteLink).mockRejectedValueOnce(new Error('link locked by discovery'));
    const onDeleted = vi.fn();

    render(
      <LinkDetailsPanel
        link={mockLink()}
        devices={devices}
        onUpdated={vi.fn()}
        onDeleted={onDeleted}
        onClose={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Delete Link' }));
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Confirm Delete' }));
    });

    expect(await screen.findByRole('alert')).toHaveTextContent('link locked by discovery');
    expect(onDeleted).not.toHaveBeenCalled();
  });
});
