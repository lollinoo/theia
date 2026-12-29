/**
 * Exercises interface stats panel routes topology canvas behavior so refactors preserve the documented contract.
 */
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import { fetchDeviceInterfaces } from '../../api/client';
import type { Device, InterfaceInfo, Link } from '../../types/api';
import { runSessionResetHandlers } from '../../utils/sessionReset';
import {
  clearDeviceInterfacesCache,
  DeviceInterfaceStatsPanelRoute,
  LinkInterfaceStatsPanelRoute,
} from './InterfaceStatsPanelRoutes';
import { buildRuntimeState } from './runtimeAdapters';

vi.mock('../../api/client', () => ({
  fetchDeviceInterfaces: vi.fn(),
}));

const devicePanelRenderSpy = vi.hoisted(() => vi.fn());

vi.mock('../InterfaceStatsPanel', () => ({
  DeviceInterfaceStatsPanel: (props: {
    model: { sections: Array<{ ifName: string }> };
    onRefresh?: () => void;
  }) => {
    devicePanelRenderSpy(props.model);
    return (
      <div>
        <div>{props.model.sections.map((section) => section.ifName).join(',') || 'empty'}</div>
        {props.onRefresh && (
          <button type="button" onClick={props.onRefresh}>
            Refresh interfaces
          </button>
        )}
      </div>
    );
  },
  InterfaceStatsPanel: () => <div>link route</div>,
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

function mockDevice(overrides: Partial<Device> = {}): Device {
  return {
    id: 'dev-1',
    hostname: 'router-01',
    ip: '10.0.0.1',
    device_type: 'router',
    poll_class: 'standard',
    poll_interval_override: null,
    status: 'up',
    sys_name: 'router-01',
    sys_descr: 'RouterOS',
    hardware_model: 'RB4011',
    vendor: 'mikrotik',
    managed: true,
    interfaces: [],
    area_ids: [],
    backup_supported: true,
    metrics_source: 'prometheus',
    prometheus_label_name: 'instance',
    prometheus_label_value: '10.0.0.1:9100',
    ...overrides,
  };
}

function mockInterface(overrides: Partial<InterfaceInfo> = {}): InterfaceInfo {
  return {
    if_name: 'ether1',
    if_descr: 'Uplink',
    speed: 1_000_000_000,
    oper_status: 'up',
    admin_status: 'up',
    in_use: true,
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
    target_if_speed: 1_000_000_000,
    target_if_oper_status: 'up',
    ...overrides,
  };
}

describe('DeviceInterfaceStatsPanelRoute', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    clearDeviceInterfacesCache();
  });

  it('clears loaded interfaces immediately when device polling is disabled', async () => {
    const enabledDevice = mockDevice({ polling_enabled: true });
    const disabledDevice = mockDevice({ polling_enabled: false });
    const runtimeState = buildRuntimeState({
      devices: [enabledDevice],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });
    vi.mocked(fetchDeviceInterfaces).mockResolvedValueOnce([mockInterface({ if_name: 'ether1' })]);

    const { rerender } = render(
      <DeviceInterfaceStatsPanelRoute device={enabledDevice} runtimeState={runtimeState} />,
    );

    await screen.findByText('ether1');
    vi.mocked(fetchDeviceInterfaces).mockClear();

    rerender(
      <DeviceInterfaceStatsPanelRoute device={disabledDevice} runtimeState={runtimeState} />,
    );

    expect(screen.queryByText('ether1')).not.toBeInTheDocument();
    expect(screen.getByText('empty')).toBeInTheDocument();
    expect(fetchDeviceInterfaces).not.toHaveBeenCalled();
  });

  it('clears stale interfaces when switching devices before the next fetch resolves', async () => {
    const dev1 = mockDevice();
    const dev2 = mockDevice({
      id: 'dev-2',
      hostname: 'router-02',
      ip: '10.0.0.2',
      sys_name: 'router-02',
    });
    const runtimeState = buildRuntimeState({
      devices: [dev1, dev2],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });
    const firstFetch = deferred<InterfaceInfo[]>();
    const secondFetch = deferred<InterfaceInfo[]>();
    vi.mocked(fetchDeviceInterfaces)
      .mockReturnValueOnce(firstFetch.promise)
      .mockReturnValueOnce(secondFetch.promise);

    const { rerender } = render(
      <DeviceInterfaceStatsPanelRoute device={dev1} runtimeState={runtimeState} />,
    );

    firstFetch.resolve([mockInterface({ if_name: 'ether1' })]);
    await screen.findByText('ether1');

    rerender(<DeviceInterfaceStatsPanelRoute device={dev2} runtimeState={runtimeState} />);

    expect(screen.queryByText('ether1')).not.toBeInTheDocument();

    await waitFor(() => {
      expect(screen.queryByText('ether1')).not.toBeInTheDocument();
    });

    secondFetch.resolve([mockInterface({ if_name: 'ether9' })]);
    await screen.findByText('ether9');
  });

  it('renders an explicit error state when interface fetch fails', async () => {
    const dev1 = mockDevice();
    const runtimeState = buildRuntimeState({
      devices: [dev1],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });
    vi.mocked(fetchDeviceInterfaces).mockRejectedValueOnce(new Error('boom'));

    render(<DeviceInterfaceStatsPanelRoute device={dev1} runtimeState={runtimeState} />);

    expect(await screen.findByText('Unable to load interface details.')).toBeInTheDocument();
  });

  it('degrades gracefully for link routes when one endpoint fetch fails', async () => {
    const dev1 = mockDevice();
    const dev2 = mockDevice({
      id: 'dev-2',
      hostname: 'router-02',
      ip: '10.0.0.2',
      sys_name: 'router-02',
    });
    const link = mockLink();
    const runtimeState = buildRuntimeState({
      devices: [dev1, dev2],
      links: [link],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });
    vi.mocked(fetchDeviceInterfaces)
      .mockRejectedValueOnce(new Error('boom'))
      .mockResolvedValueOnce([mockInterface({ if_name: 'ether2' })]);

    render(
      <LinkInterfaceStatsPanelRoute
        link={link}
        sourceDevice={dev1}
        targetDevice={dev2}
        runtimeState={runtimeState}
      />,
    );

    expect(await screen.findByRole('alert')).toHaveTextContent(
      /Unable to load interface details for router-01/i,
    );
    expect(screen.getByText('link route')).toBeInTheDocument();
  });

  it('renders an explicit error state for link routes when all enabled endpoints fail', async () => {
    const dev1 = mockDevice();
    const dev2 = mockDevice({
      id: 'dev-2',
      hostname: 'router-02',
      ip: '10.0.0.2',
      sys_name: 'router-02',
    });
    const link = mockLink();
    const runtimeState = buildRuntimeState({
      devices: [dev1, dev2],
      links: [link],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });
    vi.mocked(fetchDeviceInterfaces)
      .mockRejectedValueOnce(new Error('boom-1'))
      .mockRejectedValueOnce(new Error('boom-2'));

    render(
      <LinkInterfaceStatsPanelRoute
        link={link}
        sourceDevice={dev1}
        targetDevice={dev2}
        runtimeState={runtimeState}
      />,
    );

    expect(await screen.findByText('Unable to load interface details.')).toBeInTheDocument();
    expect(screen.queryByText('link route')).not.toBeInTheDocument();
  });

  it('skips fetching interfaces for virtual endpoints on link routes', async () => {
    const physical = mockDevice();
    const virtual = mockDevice({
      id: 'dev-virtual',
      hostname: 'cloud-gw',
      ip: '',
      device_type: 'virtual',
      sys_name: 'cloud-gw',
    });
    const link = mockLink({ target_device_id: 'dev-virtual', target_if_name: '' });
    const runtimeState = buildRuntimeState({
      devices: [physical, virtual],
      links: [link],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });
    vi.mocked(fetchDeviceInterfaces).mockResolvedValueOnce([mockInterface({ if_name: 'ether1' })]);

    render(
      <LinkInterfaceStatsPanelRoute
        link={link}
        sourceDevice={physical}
        targetDevice={virtual}
        runtimeState={runtimeState}
      />,
    );

    expect(await screen.findByText('link route')).toBeInTheDocument();
    expect(fetchDeviceInterfaces).toHaveBeenCalledTimes(1);
    expect(fetchDeviceInterfaces).toHaveBeenCalledWith('dev-1', expect.any(AbortSignal));
  });

  it('caches per-device interfaces across unmount/remount, supports refresh, and clears on session reset', async () => {
    const dev1 = mockDevice();
    const runtimeState = buildRuntimeState({
      devices: [dev1],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });
    vi.mocked(fetchDeviceInterfaces)
      .mockResolvedValueOnce([mockInterface({ if_name: 'ether1' })])
      .mockResolvedValueOnce([mockInterface({ if_name: 'ether2' })])
      .mockResolvedValueOnce([mockInterface({ if_name: 'ether3' })]);

    const first = render(
      <DeviceInterfaceStatsPanelRoute device={dev1} runtimeState={runtimeState} />,
    );
    await screen.findByText('ether1');
    expect(fetchDeviceInterfaces).toHaveBeenCalledTimes(1);
    first.unmount();

    // Remounting (accordion toggle) hits cache without refetching.
    const second = render(
      <DeviceInterfaceStatsPanelRoute device={dev1} runtimeState={runtimeState} />,
    );
    expect(screen.getByText('ether1')).toBeInTheDocument();
    expect(fetchDeviceInterfaces).toHaveBeenCalledTimes(1);

    // Explicit refresh bypasses cache.
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Refresh interfaces' }));
    });
    await screen.findByText('ether2');
    expect(fetchDeviceInterfaces).toHaveBeenCalledTimes(2);
    second.unmount();

    // Auth session reset clears cached entries.
    runSessionResetHandlers();
    render(<DeviceInterfaceStatsPanelRoute device={dev1} runtimeState={runtimeState} />);
    await screen.findByText('ether3');
    expect(fetchDeviceInterfaces).toHaveBeenCalledTimes(3);
  });

  it('aborts in-flight fetchDeviceInterfaces requests on unmount', () => {
    const dev1 = mockDevice();
    const runtimeState = buildRuntimeState({
      devices: [dev1],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });
    let capturedSignal: AbortSignal | undefined;
    vi.mocked(fetchDeviceInterfaces).mockImplementationOnce((_deviceId, signal) => {
      capturedSignal = signal;
      return new Promise<InterfaceInfo[]>(() => {});
    });

    const { unmount } = render(
      <DeviceInterfaceStatsPanelRoute device={dev1} runtimeState={runtimeState} />,
    );

    expect(capturedSignal?.aborted).toBe(false);
    unmount();
    expect(capturedSignal?.aborted).toBe(true);
  });

  it('memoizes the device interface panel model when unrelated devices update in runtimeState', async () => {
    const dev1 = mockDevice();
    const dev2 = mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2' });
    const baseRuntime = buildRuntimeState({
      devices: [dev1, dev2],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });
    vi.mocked(fetchDeviceInterfaces).mockResolvedValueOnce([mockInterface({ if_name: 'ether1' })]);

    const { rerender } = render(
      <DeviceInterfaceStatsPanelRoute device={dev1} runtimeState={baseRuntime} />,
    );
    await screen.findByText('ether1');
    const firstModel = devicePanelRenderSpy.mock.calls.at(-1)?.[0];

    // New runtimeState reference where dev-1 entry is unchanged and only dev-2 changed.
    const nextDevicesById = new Map(baseRuntime.devicesById);
    nextDevicesById.set('dev-2', {
      ...baseRuntime.devicesById.get('dev-2')!,
      alertStatus: 'degraded',
    });
    const updatedRuntime = {
      ...baseRuntime,
      devicesById: nextDevicesById,
    };

    rerender(<DeviceInterfaceStatsPanelRoute device={dev1} runtimeState={updatedRuntime} />);
    const secondModel = devicePanelRenderSpy.mock.calls.at(-1)?.[0];

    expect(secondModel).toBe(firstModel);
  });

  it('renders a loading placeholder for link routes while endpoint interfaces are still loading', () => {
    const dev1 = mockDevice();
    const dev2 = mockDevice({
      id: 'dev-2',
      hostname: 'router-02',
      ip: '10.0.0.2',
      sys_name: 'router-02',
    });
    const link = mockLink();
    const runtimeState = buildRuntimeState({
      devices: [dev1, dev2],
      links: [link],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });
    const sourceFetch = deferred<InterfaceInfo[]>();
    const targetFetch = deferred<InterfaceInfo[]>();
    vi.mocked(fetchDeviceInterfaces)
      .mockReturnValueOnce(sourceFetch.promise)
      .mockReturnValueOnce(targetFetch.promise);

    render(
      <LinkInterfaceStatsPanelRoute
        link={link}
        sourceDevice={dev1}
        targetDevice={dev2}
        runtimeState={runtimeState}
      />,
    );

    expect(screen.getByText('Loading interface details...')).toBeInTheDocument();
  });
});
