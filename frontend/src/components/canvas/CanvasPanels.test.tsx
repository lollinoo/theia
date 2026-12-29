/**
 * Exercises canvas panels topology canvas behavior so refactors preserve the documented contract.
 */
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import type React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { checkDeviceAddressReachability, updateDevice } from '../../api/client';
import type { Device, Link } from '../../types/api';
import type { AlertDTO, DeviceMetricsDTO } from '../../types/metrics';
import type { DeviceNode } from '../DeviceCard';
import type { AlertsPanelModel } from '../panelModels';
import { CanvasPanels } from './CanvasPanels';
import { buildRuntimeState } from './runtimeAdapters';

vi.mock('../../api/client', () => ({
  checkDeviceAddressReachability: vi.fn().mockResolvedValue([]),
  fetchDevices: vi.fn().mockResolvedValue([]),
  updateDevice: vi.fn().mockResolvedValue({}),
}));

vi.mock('../AddDevicePanel', () => ({
  AddDevicePanel: ({ onDeviceAdded }: { onDeviceAdded: (deviceId: string) => void }) => (
    <button type="button" onClick={() => onDeviceAdded('new-dev')}>
      Complete mocked add
    </button>
  ),
}));

vi.mock('../DeviceConfigPanel', () => ({
  DeviceConfigPanel: (props: {
    device: Device;
    readOnly?: boolean;
    areas?: { id: string; name: string }[];
    mapContext?: { mapId: string; mapName: string };
    onDeviceUpdated?: (device: Device) => void;
    onRemoveFromMap?: (deviceId: string) => void;
    onWinBoxAvailabilityChange?: (hasWinboxProfile: boolean) => void;
  }) => (
    <div>
      <div>Config device:{props.device.hostname}</div>
      <div>Device config read-only:{String(props.readOnly)}</div>
      <div>Device config map:{props.mapContext?.mapName ?? 'none'}</div>
      <div>Device config areas:{props.areas?.map((area) => area.name).join('|') ?? 'none'}</div>
      <button type="button" onClick={() => props.onWinBoxAvailabilityChange?.(true)}>
        Notify WinBox
      </button>
      <button type="button" onClick={() => props.onRemoveFromMap?.(props.device.id)}>
        Remove mocked map device
      </button>
      <button
        type="button"
        onClick={() =>
          props.onDeviceUpdated?.({
            ...props.device,
            ip: '10.0.0.2',
            prometheus_label_value: '10.0.0.2:9100',
          })
        }
      >
        Save IP change
      </button>
      <button
        type="button"
        onClick={() =>
          props.onDeviceUpdated?.({
            ...props.device,
            area_ids: ['map-area-1'],
          })
        }
      >
        Save area change
      </button>
      <button
        type="button"
        onClick={() =>
          props.onDeviceUpdated?.({
            ...props.device,
            device_type: 'virtual',
            ip: '',
            tags: { ...props.device.tags, virtual_subtype: 'cloud' },
          })
        }
      >
        Save virtual change
      </button>
    </div>
  ),
}));

vi.mock('../BulkEditPanel', () => ({
  BulkEditPanel: (props: {
    devices: Device[];
    onDevicesUpdated?: (devices: Device[]) => void;
    onPartialDevicesDeleted?: (deletedIds: string[]) => void;
  }) => (
    <div>
      <div>Bulk edit count:{props.devices.length}</div>
      <div>Bulk edit ids:{props.devices.map((d) => d.id).join(',')}</div>
      <button
        type="button"
        onClick={() =>
          props.onDevicesUpdated?.(
            props.devices.map((d) => ({
              ...d,
              device_type: 'virtual',
              ip: '',
              tags: { ...d.tags, virtual_subtype: 'cloud' },
            })),
          )
        }
      >
        Save bulk devices
      </button>
      <button
        type="button"
        onClick={() =>
          props.onDevicesUpdated?.(
            props.devices.map((d) => ({
              ...d,
              polling_enabled: false,
            })),
          )
        }
      >
        Save bulk polling disabled
      </button>
      <button
        type="button"
        onClick={() => {
          if (props.devices[0]) {
            props.onPartialDevicesDeleted?.([props.devices[0].id]);
          }
        }}
      >
        Partial delete first device
      </button>
    </div>
  ),
}));

vi.mock('../DeviceDetailsPanel', () => ({
  DeviceDetailsPanel: (props: {
    device: Device;
    interfaceStats?: React.ReactNode;
    addressReachabilityState?: {
      results: { address: string }[];
      loading: boolean;
      error: string | null;
    };
    onCheckAddressReachability?: (deviceId: string) => Promise<unknown>;
    onPromoteAddress?: (addressId: string) => Promise<void>;
  }) => (
    <div>
      <div>Details device:{props.device.hostname}</div>
      {props.interfaceStats}
      <div>Address reachability defined:{String(props.addressReachabilityState !== undefined)}</div>
      <div>
        Address reachability loading:{String(props.addressReachabilityState?.loading ?? false)}
      </div>
      <div>Address reachability results:{props.addressReachabilityState?.results.length ?? 0}</div>
      <div>Address reachability error:{props.addressReachabilityState?.error ?? 'none'}</div>
      <div>Address promotion enabled:{String(Boolean(props.onPromoteAddress))}</div>
      <button type="button" onClick={() => props.onCheckAddressReachability?.(props.device.id)}>
        Check mocked address reachability
      </button>
      <button type="button" onClick={() => props.onPromoteAddress?.('addr-2')}>
        Promote mocked address
      </button>
    </div>
  ),
}));

vi.mock('../LinkDetailsPanel', () => ({
  LinkDetailsPanel: (props: { readOnly?: boolean; link: { target_if_name: string } }) => (
    <div>
      {props.readOnly ? 'Link Details Read Only' : 'Link Details Editable'}:
      {props.link.target_if_name}
    </div>
  ),
}));

vi.mock('../AlertsPanel', () => ({
  AlertsPanel: (props: { model: AlertsPanelModel }) => (
    <div>
      Alert count: {props.model.firingAlerts.length}
      {props.model.firingAlerts[0]
        ? ` ${props.model.firingAlerts[0].deviceLabel} ${props.model.firingAlerts[0].alertName}`
        : ''}
    </div>
  ),
}));

vi.mock('./InterfaceStatsPanelRoutes', () => ({
  LinkInterfaceStatsPanelRoute: (props: { link: { source_if_name: string } }) => (
    <div>Link interface model:{props.link.source_if_name}</div>
  ),
  DeviceInterfaceStatsPanelRoute: (props: { device: { id: string } }) => (
    <div>Device interface model:{props.device.id}</div>
  ),
}));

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
    addresses: [
      {
        id: 'addr-1',
        device_id: 'dev-1',
        address: '10.0.0.1',
        label: 'Primary',
        role: 'primary',
        is_primary: true,
        priority: 0,
        probe_ports: [22],
      },
    ],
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

function mockAlert(overrides: Partial<AlertDTO> = {}): AlertDTO {
  return {
    device_id: 'dev-1',
    severity: 'critical',
    alert_name: 'DeviceDown',
    state: 'firing',
    summary: 'router unreachable',
    ...overrides,
  };
}

function mockMetrics(overrides: Partial<DeviceMetricsDTO> = {}): DeviceMetricsDTO {
  return {
    device_id: 'dev-1',
    operational_status: 'up',
    primary_health: 'up_fresh',
    runtime_flags: [],
    field_states: { uptime: 'missing', cpu: 'ok', memory: 'ok' },
    network_reachable: 'true',
    snmp_reachable: 'true',
    reachability: 'up',
    health: 'healthy',
    freshness: 'fresh',
    primary_reason: 'ok',
    metrics_status: 'available',
    metrics_reason: 'ok',
    alert_status: 'normal',
    firing_alert_count: 0,
    last_collected_at: '2026-04-27T08:30:00Z',
    last_polled_at: '2026-04-27T08:30:00Z',
    expected_poll_interval_seconds: 30,
    cpu_percent: 42,
    mem_percent: 68,
    temp_celsius: null,
    uptime_secs: null,
    ...overrides,
  };
}

describe('CanvasPanels', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('closes the add-device panel and requests placement for the exact added device', async () => {
    const setPanelContent = vi.fn();
    const loadTopology = vi.fn().mockResolvedValue(undefined);
    const requestNewNodePlacement = vi.fn().mockResolvedValue(undefined);

    render(
      <CanvasPanels
        panelContent={{ type: 'addDevice' }}
        setPanelContent={setPanelContent}
        devices={[]}
        topologyLinks={[]}
        loadTopology={loadTopology}
        requestNewNodePlacement={requestNewNodePlacement}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={buildRuntimeState({
          devices: [],
          links: [],
          snapshot: null,
          alerts: [],
          prometheusStatus: null,
        })}
      />,
    );

    const completeAddButton = await screen.findByRole('button', { name: 'Complete mocked add' });
    await act(async () => {
      fireEvent.click(completeAddButton);
    });

    expect(setPanelContent).toHaveBeenCalledWith(null);
    expect(requestNewNodePlacement).toHaveBeenCalledWith('new-dev');
    expect(loadTopology).not.toHaveBeenCalled();
  });

  it('replaces mutation-only panels while topology bootstrap owns the map', () => {
    render(
      <CanvasPanels
        panelContent={{ type: 'addDevice' }}
        setPanelContent={vi.fn()}
        devices={[]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={buildRuntimeState({
          devices: [],
          links: [],
          snapshot: null,
          alerts: [],
          prometheusStatus: null,
        })}
        mutationBlocked
      />,
    );

    expect(screen.queryByRole('button', { name: 'Complete mocked add' })).not.toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent(
      'Manual changes are paused while Bootstrap-Once owns the map.',
    );
  });

  it('forwards WinBox availability updates for the open device config panel', async () => {
    const onWinBoxAvailabilityChange = vi.fn();
    const device = mockDevice();
    const runtimeState = buildRuntimeState({
      devices: [device],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{ type: 'deviceConfig', data: { deviceId: device.id } }}
        setPanelContent={vi.fn()}
        devices={[device]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
        onWinBoxAvailabilityChange={onWinBoxAvailabilityChange}
      />,
    );

    fireEvent.click(await screen.findByRole('button', { name: 'Notify WinBox' }));

    expect(onWinBoxAvailabilityChange).toHaveBeenCalledWith(device.id, true);
  });

  it('looks up the live device for device config panels by device id', async () => {
    const staleDevice = mockDevice({ hostname: 'stale-router' });
    const liveDevice = mockDevice({ hostname: 'live-router' });
    const runtimeState = buildRuntimeState({
      devices: [liveDevice],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{
          type: 'deviceConfig',
          data: { deviceId: staleDevice.id, device: staleDevice },
        }}
        setPanelContent={vi.fn()}
        devices={[liveDevice]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
      />,
    );

    expect(await screen.findByText('Config device:live-router')).toBeInTheDocument();
  });

  it('passes device config panels as read-only unless edit mode is enabled', async () => {
    const device = mockDevice();
    const runtimeState = buildRuntimeState({
      devices: [device],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    const { rerender } = render(
      <CanvasPanels
        panelContent={{ type: 'deviceConfig', data: { deviceId: device.id } }}
        setPanelContent={vi.fn()}
        devices={[device]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
        editMode={false}
      />,
    );

    expect(await screen.findByText('Device config read-only:true')).toBeInTheDocument();

    rerender(
      <CanvasPanels
        panelContent={{ type: 'deviceConfig', data: { deviceId: device.id } }}
        setPanelContent={vi.fn()}
        devices={[device]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
        editMode
      />,
    );

    expect(await screen.findByText('Device config read-only:false')).toBeInTheDocument();
  });

  it('passes saved map context and remove callback to device config panels', async () => {
    const device = mockDevice();
    const onRemoveDeviceFromMap = vi.fn();
    const runtimeState = buildRuntimeState({
      devices: [device],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{ type: 'deviceConfig', data: { deviceId: device.id } }}
        setPanelContent={vi.fn()}
        devices={[device]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
        mapId="map-1"
        mapName="Backbone"
        onRemoveDeviceFromMap={onRemoveDeviceFromMap}
      />,
    );

    expect(await screen.findByText('Device config map:Backbone')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Remove mocked map device' }));

    expect(onRemoveDeviceFromMap).toHaveBeenCalledWith(device.id);
  });

  it('passes map-local topology areas to device config panels', async () => {
    const device = mockDevice();
    const runtimeState = buildRuntimeState({
      devices: [device],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{ type: 'deviceConfig', data: { deviceId: device.id } }}
        setPanelContent={vi.fn()}
        devices={[device]}
        topologyLinks={[]}
        topologyAreas={[
          {
            id: 'map-area-1',
            name: 'Map Local Area',
            description: '',
            color: '#2979FF',
            device_count: 1,
            created_at: '2026-01-01T00:00:00Z',
            updated_at: '2026-01-01T00:00:00Z',
          },
        ]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
        mapId="map-1"
        mapName="Backbone"
      />,
    );

    expect(await screen.findByText('Device config areas:Map Local Area')).toBeInTheDocument();
  });

  it('refreshes saved-map topology after device area assignment changes', async () => {
    const device = mockDevice();
    const loadTopology = vi.fn().mockResolvedValue(undefined);
    const runtimeState = buildRuntimeState({
      devices: [device],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{ type: 'deviceConfig', data: { deviceId: device.id } }}
        setPanelContent={vi.fn()}
        devices={[device]}
        topologyLinks={[]}
        loadTopology={loadTopology}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
        mapId="map-1"
        mapName="Backbone"
        onRemoveDeviceFromMap={vi.fn()}
      />,
    );

    fireEvent.click(await screen.findByRole('button', { name: 'Save area change' }));

    expect(loadTopology).toHaveBeenCalledWith(true);
  });

  it('does not host the global settings panel inside canvas side panels', () => {
    const runtimeState = buildRuntimeState({
      devices: [],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{ type: 'settings' }}
        setPanelContent={vi.fn()}
        devices={[]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
      />,
    );

    expect(screen.queryByText('Polling Interval')).not.toBeInTheDocument();
  });

  it('clears node metrics immediately when a device config update changes the IP', async () => {
    const device = mockDevice();
    const runtimeState = buildRuntimeState({
      devices: [device],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });
    const setNodes = vi.fn();

    render(
      <CanvasPanels
        panelContent={{ type: 'deviceConfig', data: { deviceId: device.id } }}
        setPanelContent={vi.fn()}
        devices={[device]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={setNodes}
        runtimeState={runtimeState}
        editMode
      />,
    );

    fireEvent.click(await screen.findByRole('button', { name: 'Save IP change' }));

    const updateNodes = setNodes.mock.calls[0]?.[0] as
      | ((nodes: DeviceNode[]) => DeviceNode[])
      | undefined;
    if (!updateNodes) {
      throw new Error('expected setNodes updater to be called');
    }
    const previousNode: DeviceNode = {
      id: device.id,
      type: 'device',
      position: { x: 0, y: 0 },
      data: {
        device,
        runtime: {
          status: device.status,
          metrics: mockMetrics(),
          alertStatus: 'normal',
          monitoringState: 'monitorable',
        },
        pinned: false,
      },
    };

    const [updatedNode] = updateNodes([previousNode]);

    expect(updatedNode.data.device.ip).toBe('10.0.0.2');
    expect(updatedNode.data.runtime.metrics).toBeNull();
    expect(updatedNode.data.runtime.monitoringState).toBe('monitorable');
    expect(
      (updatedNode.data as unknown as Record<string, unknown>).monitoringState,
    ).toBeUndefined();
    expect(updatedNode.data.isVirtual).toBe(false);
    expect(updatedNode.data.subtype).toBeUndefined();
  });

  it('renders link details in read-only mode when edit mode is disabled', async () => {
    const sourceDevice = mockDevice();
    const targetDevice = mockDevice({
      id: 'dev-2',
      hostname: 'router-02',
      ip: '10.0.0.2',
      sys_name: 'router-02',
    });
    const runtimeState = buildRuntimeState({
      devices: [sourceDevice, targetDevice],
      links: [mockLink()],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{ type: 'link-details', data: { link: mockLink() } }}
        setPanelContent={vi.fn()}
        devices={[sourceDevice, targetDevice]}
        topologyLinks={[mockLink()]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
      />,
    );

    expect(await screen.findByText('Link Details Read Only:ether2')).toBeInTheDocument();
  });

  it('updates link details read-only state when edit mode changes', async () => {
    const sourceDevice = mockDevice();
    const targetDevice = mockDevice({
      id: 'dev-2',
      hostname: 'router-02',
      ip: '10.0.0.2',
      sys_name: 'router-02',
    });
    const runtimeState = buildRuntimeState({
      devices: [sourceDevice, targetDevice],
      links: [mockLink()],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });
    const sharedProps = {
      panelContent: { type: 'link-details', data: { link: mockLink() } },
      setPanelContent: vi.fn(),
      devices: [sourceDevice, targetDevice],
      topologyLinks: [mockLink()],
      loadTopology: vi.fn().mockResolvedValue(undefined),
      requestNewNodePlacement: vi.fn().mockResolvedValue(undefined),
      setDevices: vi.fn(),
      setNodes: vi.fn(),
      runtimeState,
    };

    const { rerender } = render(<CanvasPanels {...sharedProps} editMode={false} />);

    expect(await screen.findByText('Link Details Read Only:ether2')).toBeInTheDocument();

    rerender(<CanvasPanels {...sharedProps} editMode />);

    expect(await screen.findByText('Link Details Editable:ether2')).toBeInTheDocument();
  });

  it('keeps link details read-only while topology bootstrap owns the map', async () => {
    const sourceDevice = mockDevice();
    const targetDevice = mockDevice({ id: 'dev-2', hostname: 'router-02', ip: '10.0.0.2' });
    const link = mockLink();

    render(
      <CanvasPanels
        panelContent={{ type: 'link-details', data: { link } }}
        setPanelContent={vi.fn()}
        devices={[sourceDevice, targetDevice]}
        topologyLinks={[link]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={buildRuntimeState({
          devices: [sourceDevice, targetDevice],
          links: [link],
          snapshot: null,
          alerts: [],
          prometheusStatus: null,
        })}
        editMode
        mutationBlocked
      />,
    );

    expect(await screen.findByText('Link Details Read Only:ether2')).toBeInTheDocument();
  });

  it('renders live device details from a deviceDetails panel target', async () => {
    const staleDevice = mockDevice({ hostname: 'stale-router' });
    const liveDevice = mockDevice({ hostname: 'live-router' });
    const runtimeState = buildRuntimeState({
      devices: [liveDevice],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{
          type: 'deviceDetails',
          data: { deviceId: staleDevice.id, device: staleDevice },
        }}
        setPanelContent={vi.fn()}
        devices={[liveDevice]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
      />,
    );

    expect(await screen.findByText('Details device:live-router')).toBeInTheDocument();
    expect(screen.getByText('Address reachability defined:true')).toBeInTheDocument();
  });

  it('wires device address reachability checks into the details panel', async () => {
    const device = mockDevice();
    const runtimeState = buildRuntimeState({
      devices: [device],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{ type: 'deviceDetails', data: { deviceId: device.id } }}
        setPanelContent={vi.fn()}
        devices={[device]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
      />,
    );

    const checkBtn = await screen.findByRole('button', {
      name: 'Check mocked address reachability',
    });
    await act(async () => {
      fireEvent.click(checkBtn);
    });

    expect(checkDeviceAddressReachability).toHaveBeenCalledWith('dev-1');
  });

  it('preserves in-flight address reachability state when closing and reopening details panel', async () => {
    const device = mockDevice();
    const runtimeState = buildRuntimeState({
      devices: [device],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });
    const setPanelContent = vi.fn();
    let resolveProbe: (results: unknown[]) => void = () => {};
    const probePromise = new Promise<unknown[]>((resolve) => {
      resolveProbe = resolve;
    });
    (checkDeviceAddressReachability as ReturnType<typeof vi.fn>).mockImplementationOnce(
      () => probePromise,
    );

    const commonProps = {
      setPanelContent,
      devices: [device],
      topologyLinks: [],
      loadTopology: vi.fn().mockResolvedValue(undefined),
      requestNewNodePlacement: vi.fn().mockResolvedValue(undefined),
      setDevices: vi.fn(),
      setNodes: vi.fn(),
      runtimeState,
    };

    const { rerender } = render(
      <CanvasPanels
        panelContent={{ type: 'deviceDetails', data: { deviceId: device.id } }}
        {...commonProps}
      />,
    );

    fireEvent.click(
      await screen.findByRole('button', { name: 'Check mocked address reachability' }),
    );

    expect(screen.getByText('Address reachability loading:true')).toBeInTheDocument();

    rerender(<CanvasPanels panelContent={null} {...commonProps} />);
    expect(screen.queryByText('Details device:router-01')).not.toBeInTheDocument();

    rerender(
      <CanvasPanels
        panelContent={{ type: 'deviceDetails', data: { deviceId: device.id } }}
        {...commonProps}
      />,
    );

    expect(screen.getByText('Address reachability loading:true')).toBeInTheDocument();

    await act(async () => {
      resolveProbe([
        {
          address_id: 'addr-1',
          address: '10.0.0.1',
          role: 'primary',
          label: 'Primary',
          is_primary: true,
          probe_ports: [22],
          reachable_ports: [{ port: 22, reachable: true, error: '' }],
          reachable: true,
          error: '',
        },
      ]);
      await probePromise;
    });

    expect(screen.getByText('Address reachability loading:false')).toBeInTheDocument();
    expect(screen.getByText('Address reachability results:1')).toBeInTheDocument();
  });

  it('promotes a selected address to primary from the details panel', async () => {
    const device = mockDevice({
      addresses: [
        {
          id: 'addr-1',
          device_id: 'dev-1',
          address: '10.0.0.1',
          label: 'Primary',
          role: 'primary',
          is_primary: true,
          priority: 7,
          probe_ports: [22],
        },
        {
          id: 'addr-2',
          device_id: 'dev-1',
          address: '198.51.100.10',
          label: 'Backup',
          role: 'backup',
          is_primary: false,
          priority: 11,
          probe_ports: [2222],
        },
      ],
    });
    const loadTopology = vi.fn().mockResolvedValue(undefined);
    const runtimeState = buildRuntimeState({
      devices: [device],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{ type: 'deviceDetails', data: { deviceId: device.id } }}
        setPanelContent={vi.fn()}
        devices={[device]}
        topologyLinks={[]}
        loadTopology={loadTopology}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
      />,
    );

    fireEvent.click(await screen.findByRole('button', { name: 'Promote mocked address' }));

    expect(updateDevice).toHaveBeenCalledWith('dev-1', {
      ip: '198.51.100.10',
      addresses: [
        {
          address: '10.0.0.1',
          label: 'Primary',
          role: 'other',
          is_primary: false,
          priority: 7,
          probe_ports: [22],
        },
        {
          address: '198.51.100.10',
          label: 'Backup',
          role: 'primary',
          is_primary: true,
          priority: 0,
          probe_ports: [2222],
        },
      ],
    });
    await waitFor(() => {
      expect(loadTopology).toHaveBeenCalledWith(true);
    });
  });

  it('disables address promotion while topology bootstrap owns the map', async () => {
    const device = mockDevice();

    render(
      <CanvasPanels
        panelContent={{ type: 'deviceDetails', data: { deviceId: device.id } }}
        setPanelContent={vi.fn()}
        devices={[device]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={buildRuntimeState({
          devices: [device],
          links: [],
          snapshot: null,
          alerts: [],
          prometheusStatus: null,
        })}
        mutationBlocked
      />,
    );

    expect(await screen.findByText('Address promotion enabled:false')).toBeInTheDocument();
  });

  it('prefers the live topology link over stale panel data for link details', async () => {
    const sourceDevice = mockDevice();
    const targetDevice = mockDevice({
      id: 'dev-2',
      hostname: 'router-02',
      ip: '10.0.0.2',
      sys_name: 'router-02',
    });
    const runtimeState = buildRuntimeState({
      devices: [sourceDevice, targetDevice],
      links: [mockLink({ target_if_name: 'ether2' })],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{
          type: 'link-details',
          data: { link: mockLink({ target_if_name: '' }), readOnly: true },
        }}
        setPanelContent={vi.fn()}
        devices={[sourceDevice, targetDevice]}
        topologyLinks={[mockLink({ target_if_name: 'ether2' })]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
      />,
    );

    expect(await screen.findByText('Link Details Read Only:ether2')).toBeInTheDocument();
  });

  it('passes separate alert state through to the alerts panel', async () => {
    const device = mockDevice();
    const runtimeState = buildRuntimeState({
      devices: [device],
      links: [],
      snapshot: null,
      alerts: [mockAlert()],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        {...({
          panelContent: { type: 'alerts' },
          setPanelContent: vi.fn(),
          alerts: [mockAlert()],
          devices: [device],
          topologyLinks: [],
          loadTopology: vi.fn().mockResolvedValue(undefined),
          requestNewNodePlacement: vi.fn().mockResolvedValue(undefined),
          setDevices: vi.fn(),
          setNodes: vi.fn(),
          runtimeState,
        } as const)}
      />,
    );

    expect(await screen.findByText('Alert count: 1 router-01 DeviceDown')).toBeInTheDocument();
  });

  it('routes link interface panels by link id against live topology state', async () => {
    const sourceDevice = mockDevice();
    const targetDevice = mockDevice({
      id: 'dev-2',
      hostname: 'router-02',
      ip: '10.0.0.2',
      sys_name: 'router-02',
    });
    const staleLink = mockLink({ source_if_name: 'stale-ether1' });
    const liveLink = mockLink({ source_if_name: 'ether1' });
    const runtimeState = buildRuntimeState({
      devices: [sourceDevice, targetDevice],
      links: [liveLink],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{
          type: 'interfaceStats',
          data: { linkId: staleLink.id, link: staleLink, sourceDevice, targetDevice },
        }}
        setPanelContent={vi.fn()}
        devices={[sourceDevice, targetDevice]}
        topologyLinks={[liveLink]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
      />,
    );

    expect(await screen.findByText('Link interface model:ether1')).toBeInTheDocument();
  });

  it('does not render the removed device-scoped interface stats panel', () => {
    const staleDevice = mockDevice({ id: 'dev-2' });
    const liveDevice = mockDevice({ id: 'dev-2', hostname: 'live-router-02' });
    const runtimeState = buildRuntimeState({
      devices: [liveDevice],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{
          type: 'interfaceStats',
          data: { deviceId: staleDevice.id, device: staleDevice },
        }}
        setPanelContent={vi.fn()}
        devices={[liveDevice]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
      />,
    );

    expect(screen.queryByText('Device interface model:dev-2')).not.toBeInTheDocument();
  });

  it('updates runtime.monitoringState, isVirtual, and subtype without top-level monitoringState on device update', async () => {
    const device = mockDevice();
    const setNodes = vi.fn();
    const runtimeState = buildRuntimeState({
      devices: [device],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{ type: 'deviceConfig', data: { deviceId: device.id } }}
        setPanelContent={vi.fn()}
        devices={[device]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={setNodes}
        runtimeState={runtimeState}
        editMode
      />,
    );

    fireEvent.click(await screen.findByRole('button', { name: 'Save virtual change' }));

    const updateNodes = setNodes.mock.calls[0]?.[0] as
      | ((nodes: DeviceNode[]) => DeviceNode[])
      | undefined;
    if (!updateNodes) {
      throw new Error('expected setNodes updater to be called');
    }
    const previousNode: DeviceNode = {
      id: device.id,
      type: 'device',
      position: { x: 0, y: 0 },
      data: {
        device,
        runtime: {
          status: device.status,
          metrics: mockMetrics(),
          alertStatus: 'normal',
          monitoringState: 'monitorable',
        },
        pinned: false,
      },
    };

    const [updatedNode] = updateNodes([previousNode]);

    expect(updatedNode.data.device.device_type).toBe('virtual');
    expect(updatedNode.data.isVirtual).toBe(true);
    expect(updatedNode.data.subtype).toBe('cloud');
    expect(updatedNode.data.runtime.monitoringState).toBe('unmonitored');
    expect(
      (updatedNode.data as unknown as Record<string, unknown>).monitoringState,
    ).toBeUndefined();
  });

  it('updates runtime.monitoringState, isVirtual, and subtype on bulk devices update', async () => {
    const dev1 = mockDevice({ id: 'dev-1', ip: '10.0.0.1' });
    const dev2 = mockDevice({ id: 'dev-2', ip: '10.0.0.2' });
    const setNodes = vi.fn();
    const setDevices = vi.fn();
    const setPanelContent = vi.fn();
    const runtimeState = buildRuntimeState({
      devices: [dev1, dev2],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{
          type: 'bulkEdit',
          data: { deviceIds: ['dev-1', 'dev-2'] },
        }}
        setPanelContent={setPanelContent}
        devices={[dev1, dev2]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={setDevices}
        setNodes={setNodes}
        runtimeState={runtimeState}
      />,
    );

    expect(await screen.findByText('Bulk edit count:2')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Save bulk devices' }));

    expect(setDevices).toHaveBeenCalled();
    expect(setPanelContent).toHaveBeenCalledWith({
      type: 'bulkEdit',
      data: { deviceIds: ['dev-1', 'dev-2'] },
    });

    const updateNodes = setNodes.mock.calls[0]?.[0] as
      | ((nodes: DeviceNode[]) => DeviceNode[])
      | undefined;
    if (!updateNodes) {
      throw new Error('expected setNodes updater to be called');
    }

    const previousNodes: DeviceNode[] = [
      {
        id: 'dev-1',
        type: 'device',
        position: { x: 0, y: 0 },
        data: {
          device: dev1,
          runtime: {
            status: 'up',
            metrics: null,
            alertStatus: 'normal',
            monitoringState: 'monitorable',
          },
          pinned: false,
        },
      },
      {
        id: 'dev-2',
        type: 'device',
        position: { x: 100, y: 100 },
        data: {
          device: dev2,
          runtime: {
            status: 'up',
            metrics: null,
            alertStatus: 'normal',
            monitoringState: 'monitorable',
          },
          pinned: false,
        },
      },
    ];

    const updated = updateNodes(previousNodes);
    expect(updated[0].data.device.device_type).toBe('virtual');
    expect(updated[0].data.isVirtual).toBe(true);
    expect(updated[0].data.subtype).toBe('cloud');
    expect(updated[0].data.runtime.monitoringState).toBe('unmonitored');
    expect((updated[0].data as unknown as Record<string, unknown>).monitoringState).toBeUndefined();

    expect(updated[1].data.device.device_type).toBe('virtual');
    expect(updated[1].data.isVirtual).toBe(true);
    expect(updated[1].data.subtype).toBe('cloud');
    expect(updated[1].data.runtime.monitoringState).toBe('unmonitored');
    expect((updated[1].data as unknown as Record<string, unknown>).monitoringState).toBeUndefined();
  });

  it('sanitizes node display metrics when bulk edit disables polling on selected devices', async () => {
    const dev1 = mockDevice({ id: 'dev-1', ip: '10.0.0.1', polling_enabled: true });
    const dev2 = mockDevice({ id: 'dev-2', ip: '10.0.0.2', polling_enabled: true });
    const setNodes = vi.fn();
    const runtimeState = buildRuntimeState({
      devices: [dev1, dev2],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    render(
      <CanvasPanels
        panelContent={{ type: 'bulkEdit', data: { deviceIds: ['dev-1', 'dev-2'] } }}
        setPanelContent={vi.fn()}
        devices={[dev1, dev2]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={setNodes}
        runtimeState={runtimeState}
      />,
    );

    fireEvent.click(await screen.findByRole('button', { name: 'Save bulk polling disabled' }));

    const updateNodes = setNodes.mock.calls[0]?.[0] as (nodes: DeviceNode[]) => DeviceNode[];
    const previousNodes: DeviceNode[] = [dev1, dev2].map((device) => ({
      id: device.id,
      type: 'device',
      position: { x: 0, y: 0 },
      data: {
        device,
        runtime: {
          status: 'up',
          metrics: mockMetrics({ device_id: device.id }),
          alertStatus: 'normal',
          monitoringState: 'monitorable',
        },
        pinned: false,
      },
    }));

    const updated = updateNodes(previousNodes);
    expect(updated[0].data.runtime.monitoringState).toBe('monitorable');
    expect(updated[0].data.runtime.metrics).toBeNull();
    expect(updated[1].data.runtime.monitoringState).toBe('monitorable');
    expect(updated[1].data.runtime.metrics).toBeNull();
  });

  it('keeps BulkEditPanel open with remaining device IDs and reloads topology on partial bulk delete', async () => {
    const dev1 = mockDevice({ id: 'dev-1', ip: '10.0.0.1' });
    const dev2 = mockDevice({ id: 'dev-2', ip: '10.0.0.2' });
    const setPanelContent = vi.fn();
    const loadTopology = vi.fn().mockResolvedValue(undefined);
    const runtimeState = buildRuntimeState({
      devices: [dev1, dev2],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });

    const { rerender } = render(
      <CanvasPanels
        panelContent={{ type: 'bulkEdit', data: { deviceIds: ['dev-1', 'dev-2'] } }}
        setPanelContent={setPanelContent}
        devices={[dev1, dev2]}
        topologyLinks={[]}
        loadTopology={loadTopology}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
      />,
    );

    fireEvent.click(await screen.findByRole('button', { name: 'Partial delete first device' }));

    expect(setPanelContent).toHaveBeenCalledWith({
      type: 'bulkEdit',
      data: { deviceIds: ['dev-2'] },
    });
    expect(loadTopology).toHaveBeenCalledWith(true);

    rerender(
      <CanvasPanels
        panelContent={{ type: 'bulkEdit', data: { deviceIds: ['dev-2'] } }}
        setPanelContent={setPanelContent}
        devices={[dev2]}
        topologyLinks={[]}
        loadTopology={loadTopology}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
      />,
    );

    expect(await screen.findByText('Bulk edit ids:dev-2')).toBeInTheDocument();
  });

  it('clears cached address reachability after address promotion succeeds', async () => {
    const device = mockDevice({
      addresses: [
        {
          id: 'addr-1',
          device_id: 'dev-1',
          address: '10.0.0.1',
          label: 'Primary',
          role: 'primary',
          is_primary: true,
          priority: 0,
          probe_ports: [22],
        },
        {
          id: 'addr-2',
          device_id: 'dev-1',
          address: '198.51.100.10',
          label: 'Backup',
          role: 'backup',
          is_primary: false,
          priority: 1,
          probe_ports: [22],
        },
      ],
    });
    const runtimeState = buildRuntimeState({
      devices: [device],
      links: [],
      snapshot: null,
      alerts: [],
      prometheusStatus: null,
    });
    vi.mocked(checkDeviceAddressReachability).mockResolvedValueOnce([
      {
        address_id: 'addr-1',
        address: '10.0.0.1',
        role: 'primary',
        label: 'Primary',
        is_primary: true,
        probe_ports: [22],
        reachable_ports: [{ port: 22, reachable: true, error: '' }],
        reachable: true,
        error: '',
      },
    ]);

    render(
      <CanvasPanels
        panelContent={{ type: 'deviceDetails', data: { deviceId: device.id } }}
        setPanelContent={vi.fn()}
        devices={[device]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={runtimeState}
      />,
    );

    await act(async () => {
      fireEvent.click(
        await screen.findByRole('button', { name: 'Check mocked address reachability' }),
      );
    });
    expect(screen.getByText('Address reachability results:1')).toBeInTheDocument();

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Promote mocked address' }));
    });
    await waitFor(() => {
      expect(screen.getByText('Address reachability results:0')).toBeInTheDocument();
    });
  });

  it('ignores reachability resolution after CanvasPanels unmounts', async () => {
    const device = mockDevice();
    let resolveProbe: (results: unknown[]) => void = () => {};
    vi.mocked(checkDeviceAddressReachability).mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveProbe = resolve;
        }),
    );

    const { unmount } = render(
      <CanvasPanels
        panelContent={{ type: 'deviceDetails', data: { deviceId: device.id } }}
        setPanelContent={vi.fn()}
        devices={[device]}
        topologyLinks={[]}
        loadTopology={vi.fn().mockResolvedValue(undefined)}
        requestNewNodePlacement={vi.fn().mockResolvedValue(undefined)}
        setDevices={vi.fn()}
        setNodes={vi.fn()}
        runtimeState={buildRuntimeState({
          devices: [device],
          links: [],
          snapshot: null,
          alerts: [],
          prometheusStatus: null,
        })}
      />,
    );

    fireEvent.click(
      await screen.findByRole('button', { name: 'Check mocked address reachability' }),
    );
    unmount();

    await act(async () => {
      resolveProbe([
        {
          address_id: 'addr-1',
          address: '10.0.0.1',
          role: 'primary',
          label: 'Primary',
          is_primary: true,
          probe_ports: [22],
          reachable_ports: [{ port: 22, reachable: true, error: '' }],
          reachable: true,
          error: '',
        },
      ]);
    });

    expect(checkDeviceAddressReachability).toHaveBeenCalledTimes(1);
  });
});
