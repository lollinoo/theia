/**
 * Exercises runtime patches topology canvas behavior so refactors preserve the documented contract.
 */
import { describe, expect, it, vi } from 'vitest';
import { mockDevice, mockLink } from '../../test/canvasFixtures';
import type { Device, Link } from '../../types/api';
import type { DeviceRuntimeDTO, LinkRuntimeDTO, SnapshotPayload } from '../../types/metrics';
import type { DeviceNode } from '../DeviceCard';
import type { LinkEdgeType } from '../LinkEdge';
import { buildEdgeData } from './edgeBuilder';
import { buildRuntimeState } from './runtimeAdapters';
import {
  buildRuntimePatchPlan,
  patchRuntimeDevices,
  patchRuntimeEdges,
  patchRuntimeNodes,
} from './runtimePatches';

function mockDeviceRuntime(
  deviceId: string,
  overrides: Partial<DeviceRuntimeDTO> = {},
): DeviceRuntimeDTO {
  return {
    device_id: deviceId,
    operational_status: 'up',
    reachability: 'up',
    health: 'ok',
    freshness: 'fresh',
    primary_health: 'up_fresh',
    primary_reason: 'ok',
    metrics_status: 'available',
    metrics_reason: 'ok',
    alert_status: 'normal',
    firing_alert_count: 0,
    runtime_flags: [],
    last_collected_at: '2026-04-30T10:00:00Z',
    last_polled_at: '2026-04-30T10:00:00Z',
    expected_poll_interval_seconds: 60,
    cpu_percent: 12,
    mem_percent: 34,
    temp_celsius: null,
    uptime_secs: 1234,
    network_reachable: 'true',
    snmp_reachable: 'true',
    ...overrides,
  };
}

function mockLinkRuntime(
  linkId: string,
  sourceDeviceId: string,
  targetDeviceId: string,
  overrides: Partial<LinkRuntimeDTO> = {},
): LinkRuntimeDTO {
  return {
    link_id: linkId,
    source_device_id: sourceDeviceId,
    source_if_name: 'ether1',
    target_device_id: targetDeviceId,
    target_if_name: 'ether2',
    metrics_status: 'available',
    metrics_reason: 'ok',
    bitrate_bps: 1_000_000,
    rx_bps: 500_000,
    tx_bps: 500_000,
    utilization: 0.1,
    updated_at: '2026-04-30T10:00:00Z',
    ...overrides,
  };
}

function snapshot(
  devices: Record<string, DeviceRuntimeDTO>,
  links: Record<string, LinkRuntimeDTO> = {},
): SnapshotPayload {
  return { devices, links };
}

function nodeFor(device: Device): DeviceNode {
  return {
    id: device.id,
    type: 'device',
    position: { x: 0, y: 0 },
    data: {
      kind: 'device',
      device,
      runtime: {
        status: device.status,
        metrics: null,
        alertStatus: 'normal',
        monitoringState: 'monitorable',
      },
      pinned: false,
      highlighted: false,
      isVirtual: false,
    },
  };
}

function edgeFor(link: Link, devicesById: Map<string, Device>): LinkEdgeType {
  return {
    id: link.id,
    source: link.source_device_id,
    target: link.target_device_id,
    type: 'link',
    sourceHandle: 'right',
    targetHandle: 'left',
    data: buildEdgeData(link, devicesById, undefined, vi.fn()),
  };
}

describe('runtime canvas patching', () => {
  it('targets only changed runtime devices and their adjacent edges', () => {
    const links = [mockLink('link-1', 'dev-1', 'dev-2'), mockLink('link-2', 'dev-2', 'dev-3')];
    const previousDeviceRuntime = mockDeviceRuntime('dev-1');
    const previous = snapshot({
      'dev-1': previousDeviceRuntime,
      'dev-2': mockDeviceRuntime('dev-2'),
      'dev-3': mockDeviceRuntime('dev-3'),
    });
    const next = snapshot({
      ...previous.devices,
      'dev-1': mockDeviceRuntime('dev-1', {
        operational_status: 'down',
        health: 'critical',
        primary_health: 'unreachable',
      }),
    });

    const plan = buildRuntimePatchPlan({
      previousSnapshot: previous,
      nextSnapshot: next,
      links,
    });

    expect([...plan.deviceIds]).toEqual(['dev-1']);
    expect([...plan.directLinkIds]).toEqual([]);
    expect([...plan.edgeIds]).toEqual(['link-1']);
  });

  it('targets direct link telemetry changes without touching unrelated nodes', () => {
    const links = [mockLink('link-1', 'dev-1', 'dev-2'), mockLink('link-2', 'dev-2', 'dev-3')];
    const previousLinkRuntime = mockLinkRuntime('link-2', 'dev-2', 'dev-3');
    const previous = snapshot(
      {
        'dev-1': mockDeviceRuntime('dev-1'),
        'dev-2': mockDeviceRuntime('dev-2'),
        'dev-3': mockDeviceRuntime('dev-3'),
      },
      {
        'link-2': previousLinkRuntime,
      },
    );
    const next = snapshot(previous.devices, {
      ...previous.links,
      'link-2': mockLinkRuntime('link-2', 'dev-2', 'dev-3', { utilization: 0.82 }),
    });

    const plan = buildRuntimePatchPlan({
      previousSnapshot: previous,
      nextSnapshot: next,
      links,
    });

    expect([...plan.deviceIds]).toEqual([]);
    expect([...plan.directLinkIds]).toEqual(['link-2']);
    expect([...plan.edgeIds]).toEqual(['link-2']);
  });

  it('does not target cloned runtime records when their values are unchanged', () => {
    const links = [mockLink('link-1', 'dev-1', 'dev-2')];
    const previous = snapshot(
      {
        'dev-1': mockDeviceRuntime('dev-1'),
        'dev-2': mockDeviceRuntime('dev-2'),
      },
      {
        'link-1': mockLinkRuntime('link-1', 'dev-1', 'dev-2'),
      },
    );
    const next = snapshot(
      {
        'dev-1': { ...previous.devices['dev-1'], runtime_flags: [] },
        'dev-2': { ...previous.devices['dev-2'] },
      },
      {
        'link-1': { ...previous.links['link-1'] },
      },
    );

    const plan = buildRuntimePatchPlan({
      previousSnapshot: previous,
      nextSnapshot: next,
      links,
    });

    expect([...plan.deviceIds]).toEqual([]);
    expect([...plan.directLinkIds]).toEqual([]);
    expect([...plan.edgeIds]).toEqual([]);
  });

  it('patches only impacted node data and runtime-aware device records', () => {
    const devices = [mockDevice('dev-1'), mockDevice('dev-2')];
    const nodes = devices.map(nodeFor);
    const runtimeState = buildRuntimeState({
      devices,
      links: [],
      snapshot: snapshot({
        'dev-1': mockDeviceRuntime('dev-1', {
          operational_status: 'down',
          health: 'critical',
          cpu_percent: 91,
        }),
        'dev-2': mockDeviceRuntime('dev-2'),
      }),
      alerts: [],
      prometheusStatus: null,
    });
    const plan = {
      deviceIds: new Set(['dev-1']),
      directLinkIds: new Set<string>(),
      edgeIds: new Set<string>(),
    };

    const patchedNodes = patchRuntimeNodes({ nodes, runtimeState, plan });
    const patchedDevices = patchRuntimeDevices({ devices, runtimeState, plan });

    expect(patchedNodes).not.toBe(nodes);
    expect(patchedNodes[0]).not.toBe(nodes[0]);
    expect(patchedNodes[1]).toBe(nodes[1]);
    expect(patchedNodes[0].data.device.status).toBe('up');
    expect(patchedNodes[0].data.runtime.status).toBe('down');
    expect(patchedNodes[0].data.runtime.metrics?.cpu_percent).toBe(91);
    expect(patchedDevices[0]).not.toBe(devices[0]);
    expect(patchedDevices[0].status).toBe('down');
    expect(patchedDevices[1]).toBe(devices[1]);
  });

  it('patches runtime node data without replacing static device identity', () => {
    const devices = [mockDevice('dev-1', { status: 'up' })];
    const nodes = devices.map(nodeFor);
    const runtimeState = buildRuntimeState({
      devices,
      links: [],
      snapshot: snapshot({
        'dev-1': mockDeviceRuntime('dev-1', {
          operational_status: 'down',
          health: 'critical',
          primary_health: 'unreachable',
          cpu_percent: 91,
        }),
      }),
      alerts: [],
      prometheusStatus: null,
    });
    const plan = {
      deviceIds: new Set(['dev-1']),
      directLinkIds: new Set<string>(),
      edgeIds: new Set<string>(),
    };

    const patchedNodes = patchRuntimeNodes({ nodes, runtimeState, plan });

    expect(patchedNodes).not.toBe(nodes);
    expect(patchedNodes[0].data.device).toBe(devices[0]);
    expect(patchedNodes[0].data.device.status).toBe('up');
    expect(patchedNodes[0].data.runtime).toMatchObject({
      status: 'down',
      metrics: expect.objectContaining({ cpu_percent: 91 }),
    });
  });

  it('keeps node references stable when an included runtime patch does not alter render data', () => {
    const devices = [mockDevice('dev-1')];
    const runtimeState = buildRuntimeState({
      devices,
      links: [],
      snapshot: snapshot({
        'dev-1': mockDeviceRuntime('dev-1'),
      }),
      alerts: [],
      prometheusStatus: null,
    });
    const runtimeDevice = runtimeState.devicesById.get('dev-1')!;
    const node = nodeFor(runtimeDevice.device);
    node.data.runtime = {
      status: runtimeDevice.device.status,
      metrics: runtimeDevice.metrics,
      alertStatus: runtimeDevice.alertStatus,
      monitoringState: runtimeDevice.monitoringState,
    };
    node.data.isVirtual = false;
    node.data.subtype = undefined;
    const nodes = [node];
    const plan = {
      deviceIds: new Set(['dev-1']),
      directLinkIds: new Set<string>(),
      edgeIds: new Set<string>(),
    };

    const patchedNodes = patchRuntimeNodes({ nodes, runtimeState, plan });

    expect(patchedNodes).toBe(nodes);
    expect(patchedNodes[0]).toBe(node);
  });

  it('keeps node references stable when only non-rendered runtime fields change', () => {
    const devices = [mockDevice('dev-1')];
    const baseRuntime = mockDeviceRuntime('dev-1', {
      temp_celsius: 45,
      last_polled_at: '2026-04-30T10:00:00Z',
    });
    const currentRuntimeState = buildRuntimeState({
      devices,
      links: [],
      snapshot: snapshot({ 'dev-1': baseRuntime }),
      alerts: [],
      prometheusStatus: null,
    });
    const currentRuntimeDevice = currentRuntimeState.devicesById.get('dev-1')!;
    const node = nodeFor(currentRuntimeDevice.device);
    node.data.runtime = {
      status: currentRuntimeDevice.device.status,
      metrics: currentRuntimeDevice.metrics,
      alertStatus: currentRuntimeDevice.alertStatus,
      monitoringState: currentRuntimeDevice.monitoringState,
    };
    node.data.isVirtual = false;

    const nextRuntimeState = buildRuntimeState({
      devices,
      links: [],
      snapshot: snapshot({
        'dev-1': {
          ...baseRuntime,
          temp_celsius: 51,
          last_polled_at: '2026-04-30T10:01:00Z',
        },
      }),
      alerts: [],
      prometheusStatus: null,
    });
    const plan = {
      deviceIds: new Set(['dev-1']),
      directLinkIds: new Set<string>(),
      edgeIds: new Set<string>(),
    };

    const nodes = [node];
    const patchedNodes = patchRuntimeNodes({ nodes, runtimeState: nextRuntimeState, plan });

    expect(patchedNodes).toBe(nodes);
    expect(patchedNodes[0]).toBe(node);
  });

  it('patches runtime nodes through a sparse index without replacing unrelated node objects', () => {
    const devices = [mockDevice('dev-1'), mockDevice('dev-2'), mockDevice('dev-3')];
    const nodes = devices.map(nodeFor);
    const runtimeState = buildRuntimeState({
      devices,
      links: [],
      snapshot: snapshot({
        'dev-1': mockDeviceRuntime('dev-1'),
        'dev-2': mockDeviceRuntime('dev-2', {
          operational_status: 'down',
          health: 'critical',
          cpu_percent: 88,
        }),
        'dev-3': mockDeviceRuntime('dev-3', {
          operational_status: 'down',
          health: 'warning',
          cpu_percent: 71,
        }),
      }),
      alerts: [],
      prometheusStatus: null,
    });
    const plan = {
      deviceIds: new Set(['dev-2']),
      directLinkIds: new Set<string>(),
      edgeIds: new Set<string>(),
    };

    const patchedNodes = patchRuntimeNodes({
      nodes,
      runtimeState,
      plan,
      nodeIndexById: new Map([['dev-2', 1]]),
    });

    expect(patchedNodes).not.toBe(nodes);
    expect(patchedNodes[0]).toBe(nodes[0]);
    expect(patchedNodes[1]).not.toBe(nodes[1]);
    expect(patchedNodes[2]).toBe(nodes[2]);
    expect(patchedNodes[1].data.runtime.status).toBe('down');
    expect(patchedNodes[1].data.runtime.metrics?.cpu_percent).toBe(88);
  });

  it('falls back to linear scan when nodeIndexById is stale or incomplete', () => {
    const devices = [mockDevice('dev-1'), mockDevice('dev-2')];
    const nodes = devices.map(nodeFor);
    const runtimeState = buildRuntimeState({
      devices,
      links: [],
      snapshot: snapshot({
        'dev-1': mockDeviceRuntime('dev-1'),
        'dev-2': mockDeviceRuntime('dev-2', {
          operational_status: 'down',
          health: 'critical',
          cpu_percent: 88,
        }),
      }),
      alerts: [],
      prometheusStatus: null,
    });
    const plan = {
      deviceIds: new Set(['dev-2']),
      directLinkIds: new Set<string>(),
      edgeIds: new Set<string>(),
    };

    const patchedNodes = patchRuntimeNodes({
      nodes,
      runtimeState,
      plan,
      nodeIndexById: new Map([['dev-1', 0]]),
    });

    expect(patchedNodes).not.toBe(nodes);
    expect(patchedNodes[0]).toBe(nodes[0]);
    expect(patchedNodes[1]).not.toBe(nodes[1]);
    expect(patchedNodes[1].data.runtime.status).toBe('down');
    expect(patchedNodes[1].data.runtime.metrics?.cpu_percent).toBe(88);
  });

  it('patches only impacted edge data with link and endpoint runtime', () => {
    const devices = [mockDevice('dev-1'), mockDevice('dev-2'), mockDevice('dev-3')];
    const links = [mockLink('link-1', 'dev-1', 'dev-2'), mockLink('link-2', 'dev-2', 'dev-3')];
    const devicesById = new Map(devices.map((device) => [device.id, device]));
    const edges = links.map((link) => edgeFor(link, devicesById));
    const runtimeState = buildRuntimeState({
      devices,
      links,
      snapshot: snapshot(
        {
          'dev-1': mockDeviceRuntime('dev-1', {
            operational_status: 'down',
            health: 'critical',
            primary_health: 'unreachable',
          }),
          'dev-2': mockDeviceRuntime('dev-2'),
          'dev-3': mockDeviceRuntime('dev-3'),
        },
        {
          'link-1': mockLinkRuntime('link-1', 'dev-1', 'dev-2', {
            utilization: 0.77,
          }),
        },
      ),
      alerts: [],
      prometheusStatus: null,
    });
    const plan = {
      deviceIds: new Set(['dev-1']),
      directLinkIds: new Set<string>(),
      edgeIds: new Set(['link-1']),
    };

    const patchedEdges = patchRuntimeEdges({
      edges,
      links,
      runtimeState,
      alerts: [],
      onEdgeContextMenu: vi.fn(),
      plan,
    });

    expect(patchedEdges).not.toBe(edges);
    expect(patchedEdges[0]).not.toBe(edges[0]);
    expect(patchedEdges[1]).toBe(edges[1]);
    expect(patchedEdges[0].data?.sourceDeviceStatus).toBe('down');
    expect(patchedEdges[0].data?.sourceDeviceHealth).toBe('critical');
    expect(patchedEdges[0].data?.utilization).toBe(0.77);
  });

  it('preserves saved route controls while patching edge runtime data', () => {
    const devices = [mockDevice('dev-1'), mockDevice('dev-2')];
    const link = mockLink('link-1', 'dev-1', 'dev-2');
    const devicesById = new Map(devices.map((device) => [device.id, device]));
    const edge = edgeFor(link, devicesById);
    const route = { version: 1 as const, waypoints: [{ x: 12.5, y: -8 }] };
    const onRouteCommit = vi.fn();
    edge.data = {
      ...edge.data!,
      route,
      routeEditable: true,
      onRouteCommit,
    };
    const runtimeState = buildRuntimeState({
      devices,
      links: [link],
      snapshot: snapshot(
        {
          'dev-1': mockDeviceRuntime('dev-1'),
          'dev-2': mockDeviceRuntime('dev-2'),
        },
        {
          'link-1': mockLinkRuntime('link-1', 'dev-1', 'dev-2', { utilization: 0.77 }),
        },
      ),
      alerts: [],
      prometheusStatus: null,
    });

    const patchedEdges = patchRuntimeEdges({
      edges: [edge],
      links: [link],
      runtimeState,
      alerts: [],
      onEdgeContextMenu: vi.fn(),
      plan: {
        deviceIds: new Set<string>(),
        directLinkIds: new Set(['link-1']),
        edgeIds: new Set(['link-1']),
      },
    });

    expect(patchedEdges[0].data?.utilization).toBe(0.77);
    expect(patchedEdges[0].data?.route).toBe(route);
    expect(patchedEdges[0].data?.routeEditable).toBe(true);
    expect(patchedEdges[0].data?.onRouteCommit).toBe(onRouteCommit);
  });

  it('patches runtime edges through a sparse index without replacing unrelated edge objects', () => {
    const devices = [mockDevice('dev-1'), mockDevice('dev-2'), mockDevice('dev-3')];
    const links = [mockLink('link-1', 'dev-1', 'dev-2'), mockLink('link-2', 'dev-2', 'dev-3')];
    const devicesById = new Map(devices.map((device) => [device.id, device]));
    const edges = links.map((link) => edgeFor(link, devicesById));
    const runtimeState = buildRuntimeState({
      devices,
      links,
      snapshot: snapshot(
        {
          'dev-1': mockDeviceRuntime('dev-1'),
          'dev-2': mockDeviceRuntime('dev-2'),
          'dev-3': mockDeviceRuntime('dev-3'),
        },
        {
          'link-1': mockLinkRuntime('link-1', 'dev-1', 'dev-2', {
            utilization: 0.21,
          }),
          'link-2': mockLinkRuntime('link-2', 'dev-2', 'dev-3', {
            utilization: 0.82,
          }),
        },
      ),
      alerts: [],
      prometheusStatus: null,
    });
    const plan = {
      deviceIds: new Set<string>(),
      directLinkIds: new Set(['link-2']),
      edgeIds: new Set(['link-2']),
    };

    const patchedEdges = patchRuntimeEdges({
      edges,
      links,
      runtimeState,
      alerts: [],
      onEdgeContextMenu: vi.fn(),
      plan,
      edgeIndexById: new Map([['link-2', 1]]),
    });

    expect(patchedEdges).not.toBe(edges);
    expect(patchedEdges[0]).toBe(edges[0]);
    expect(patchedEdges[1]).not.toBe(edges[1]);
    expect(patchedEdges[1].data?.utilization).toBe(0.82);
  });

  it('does not read unrelated runtime links when sparse edge indices are provided', () => {
    const devices = [mockDevice('dev-1'), mockDevice('dev-2'), mockDevice('dev-3')];
    const links = [mockLink('link-1', 'dev-1', 'dev-2'), mockLink('link-2', 'dev-2', 'dev-3')];
    const devicesById = new Map(devices.map((device) => [device.id, device]));
    const edges = links.map((link) => edgeFor(link, devicesById));
    const runtimeState = buildRuntimeState({
      devices,
      links,
      snapshot: snapshot(
        {
          'dev-1': mockDeviceRuntime('dev-1'),
          'dev-2': mockDeviceRuntime('dev-2'),
          'dev-3': mockDeviceRuntime('dev-3'),
        },
        {
          'link-2': mockLinkRuntime('link-2', 'dev-2', 'dev-3', {
            utilization: 0.82,
          }),
        },
      ),
      alerts: [],
      prometheusStatus: null,
    });
    runtimeState.linksById.set('link-unrelated', {
      get link() {
        throw new Error('unrelated runtime link was read');
      },
    } as never);
    const plan = {
      deviceIds: new Set<string>(),
      directLinkIds: new Set(['link-2']),
      edgeIds: new Set(['link-2']),
    };

    expect(() =>
      patchRuntimeEdges({
        edges,
        links,
        runtimeState,
        alerts: [],
        onEdgeContextMenu: vi.fn(),
        plan,
        edgeIndexById: new Map([['link-2', 1]]),
      }),
    ).not.toThrow();
  });

  it('falls back to linear scan when edgeIndexById is stale or incomplete', () => {
    const devices = [mockDevice('dev-1'), mockDevice('dev-2'), mockDevice('dev-3')];
    const links = [mockLink('link-1', 'dev-1', 'dev-2'), mockLink('link-2', 'dev-2', 'dev-3')];
    const devicesById = new Map(devices.map((device) => [device.id, device]));
    const edges = links.map((link) => edgeFor(link, devicesById));
    const runtimeState = buildRuntimeState({
      devices,
      links,
      snapshot: snapshot(
        {
          'dev-1': mockDeviceRuntime('dev-1'),
          'dev-2': mockDeviceRuntime('dev-2'),
          'dev-3': mockDeviceRuntime('dev-3'),
        },
        {
          'link-2': mockLinkRuntime('link-2', 'dev-2', 'dev-3', {
            utilization: 0.82,
          }),
        },
      ),
      alerts: [],
      prometheusStatus: null,
    });
    const plan = {
      deviceIds: new Set<string>(),
      directLinkIds: new Set(['link-2']),
      edgeIds: new Set(['link-2']),
    };

    const patchedEdges = patchRuntimeEdges({
      edges,
      links,
      runtimeState,
      alerts: [],
      onEdgeContextMenu: vi.fn(),
      plan,
      edgeIndexById: new Map([['link-1', 0]]),
    });

    expect(patchedEdges).not.toBe(edges);
    expect(patchedEdges[0]).toBe(edges[0]);
    expect(patchedEdges[1]).not.toBe(edges[1]);
    expect(patchedEdges[1].data?.utilization).toBe(0.82);
  });

  it('returns exact original arrays for empty sparse runtime patch plans', () => {
    const devices = [mockDevice('dev-1'), mockDevice('dev-2')];
    const links = [mockLink('link-1', 'dev-1', 'dev-2')];
    const devicesById = new Map(devices.map((device) => [device.id, device]));
    const nodes = devices.map(nodeFor);
    const edges = links.map((link) => edgeFor(link, devicesById));
    const runtimeState = buildRuntimeState({
      devices,
      links,
      snapshot: snapshot(
        {
          'dev-1': mockDeviceRuntime('dev-1', { operational_status: 'down' }),
          'dev-2': mockDeviceRuntime('dev-2'),
        },
        {
          'link-1': mockLinkRuntime('link-1', 'dev-1', 'dev-2', {
            utilization: 0.82,
          }),
        },
      ),
      alerts: [],
      prometheusStatus: null,
    });
    const plan = {
      deviceIds: new Set<string>(),
      directLinkIds: new Set<string>(),
      edgeIds: new Set<string>(),
    };

    expect(
      patchRuntimeNodes({
        nodes,
        runtimeState,
        plan,
        nodeIndexById: new Map([
          ['dev-1', 0],
          ['dev-2', 1],
        ]),
      }),
    ).toBe(nodes);
    expect(
      patchRuntimeEdges({
        edges,
        links,
        runtimeState,
        alerts: [],
        onEdgeContextMenu: vi.fn(),
        plan,
        edgeIndexById: new Map([['link-1', 0]]),
      }),
    ).toBe(edges);
  });

  it('skips edge updates when only non-edge-visible device telemetry changes', () => {
    const links = [mockLink('link-1', 'dev-1', 'dev-2'), mockLink('link-2', 'dev-2', 'dev-3')];
    const previous = snapshot({
      'dev-1': mockDeviceRuntime('dev-1', { cpu_percent: 10, mem_percent: 20, uptime_secs: 100 }),
      'dev-2': mockDeviceRuntime('dev-2'),
    });
    const next = snapshot({
      'dev-1': mockDeviceRuntime('dev-1', {
        cpu_percent: 85,
        mem_percent: 72,
        uptime_secs: 160,
        last_collected_at: '2026-04-30T10:01:00Z',
      }),
      'dev-2': mockDeviceRuntime('dev-2'),
    });

    const plan = buildRuntimePatchPlan({
      previousSnapshot: previous,
      nextSnapshot: next,
      links,
    });

    expect([...plan.deviceIds]).toEqual(['dev-1']);
    expect([...(plan.edgeRelevantDeviceIds ?? [])]).toEqual([]);
    expect([...plan.edgeIds]).toEqual([]);
  });

  it('preserves edge references when recomputed runtime edge data is structurally unchanged', () => {
    const devices = [mockDevice('dev-1'), mockDevice('dev-2')];
    const links = [mockLink('link-1', 'dev-1', 'dev-2')];
    const devicesById = new Map(devices.map((device) => [device.id, device]));
    const onEdgeContextMenu = vi.fn();
    const initialEdge = edgeFor(links[0], devicesById);
    initialEdge.data = { ...initialEdge.data!, onContextMenu: onEdgeContextMenu };
    const runtimeState = buildRuntimeState({
      devices,
      links,
      snapshot: snapshot(
        {
          'dev-1': mockDeviceRuntime('dev-1'),
          'dev-2': mockDeviceRuntime('dev-2'),
        },
        {
          'link-1': mockLinkRuntime('link-1', 'dev-1', 'dev-2', { utilization: 0.4 }),
        },
      ),
      alerts: [],
      prometheusStatus: null,
    });
    const plan = {
      deviceIds: new Set<string>(),
      directLinkIds: new Set(['link-1']),
      edgeIds: new Set(['link-1']),
    };

    const hydratedEdges = patchRuntimeEdges({
      edges: [initialEdge],
      links,
      runtimeState,
      alerts: [],
      onEdgeContextMenu,
      plan,
    });
    const secondPass = patchRuntimeEdges({
      edges: hydratedEdges,
      links,
      runtimeState,
      alerts: [],
      onEdgeContextMenu,
      plan,
    });

    expect(secondPass).toBe(hydratedEdges);
    expect(secondPass[0]).toBe(hydratedEdges[0]);
  });
});
