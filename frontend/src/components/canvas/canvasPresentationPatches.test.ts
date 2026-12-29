/**
 * Exercises canvas presentation patches topology canvas behavior so refactors preserve the documented contract.
 */
import { describe, expect, it } from 'vitest';

import type { Device, Link } from '../../types/api';
import type { AlertDTO, AlertStatus, SnapshotPayload } from '../../types/metrics';
import type { DeviceNode } from '../DeviceCard';
import type { LinkEdgeType } from '../LinkEdge';
import {
  clearSelectedGraphItems,
  mergeEdgeSelectionState,
  patchAlertStatuses,
  patchEditMode,
  patchHighlightedNode,
  patchHighlightedNodeTransition,
} from './canvasPresentationPatches';

function mockDevice(id: string): Device {
  return {
    id,
    hostname: id,
    ip: `10.0.0.${id.slice(-1)}`,
    device_type: 'router',
    poll_class: 'standard',
    poll_interval_override: null,
    status: 'up',
    sys_name: id,
    sys_descr: 'RouterOS',
    hardware_model: 'RB4011',
    vendor: 'mikrotik',
    managed: true,
    interfaces: [],
    area_ids: [],
    backup_supported: true,
    metrics_source: 'prometheus',
    prometheus_label_name: 'instance',
    prometheus_label_value: `10.0.0.${id.slice(-1)}:9100`,
  };
}

function mockNode(
  id: string,
  overrides: {
    alertStatus?: AlertStatus;
    editMode?: boolean;
    highlighted?: boolean;
    selected?: boolean;
  } = {},
): DeviceNode {
  return {
    id,
    type: 'device',
    position: { x: 0, y: 0 },
    selected: overrides.selected,
    data: {
      kind: 'device',
      device: mockDevice(id),
      runtime: {
        status: 'up',
        metrics: null,
        alertStatus: overrides.alertStatus ?? 'normal',
        monitoringState: 'monitorable',
      },
      pinned: false,
      editMode: overrides.editMode,
      highlighted: overrides.highlighted,
      isVirtual: false,
    },
  };
}

function mockLink(
  id: string,
  sourceDeviceId: string,
  targetDeviceId: string,
  sourceIfName: string,
  targetIfName: string,
): Link {
  return {
    id,
    source_device_id: sourceDeviceId,
    source_if_name: sourceIfName,
    source_if_mac: '',
    source_if_speed: 1_000_000_000,
    source_if_oper_status: 'up',
    target_device_id: targetDeviceId,
    target_if_name: targetIfName,
    target_if_mac: '',
    target_if_speed: 1_000_000_000,
    target_if_oper_status: 'up',
    discovery_protocol: 'lldp',
  };
}

function mockEdge(
  link: Link,
  overrides: { alertStatus?: AlertStatus; selected?: boolean } = {},
): LinkEdgeType {
  return {
    id: link.id,
    source: link.source_device_id,
    target: link.target_device_id,
    type: 'link',
    selected: overrides.selected,
    data: {
      link,
      alertStatus: overrides.alertStatus ?? 'normal',
    },
  };
}

describe('canvas presentation patches', () => {
  it('returns the same node array when every node already has the requested edit mode', () => {
    const nodes = [mockNode('dev-a', { editMode: true }), mockNode('dev-b', { editMode: true })];

    const result = patchEditMode(nodes, true);

    expect(result).toBe(nodes);
    expect(result[0]).toBe(nodes[0]);
    expect(result[1]).toBe(nodes[1]);
  });

  it('patches a highlighted node by id without changing other node references', () => {
    const nodes = [mockNode('dev-a'), mockNode('dev-b'), mockNode('dev-c')];
    const nodeIndexById = new Map(nodes.map((node, index) => [node.id, index]));

    const result = patchHighlightedNode(nodes, nodeIndexById, 'dev-b', true);

    expect(result).not.toBe(nodes);
    expect(result[0]).toBe(nodes[0]);
    expect(result[1]).not.toBe(nodes[1]);
    expect(result[1].data.highlighted).toBe(true);
    expect(result[2]).toBe(nodes[2]);
  });

  it('patches a highlight transition by previous and current ids only', () => {
    const nodes = [
      mockNode('dev-a', { highlighted: true }),
      mockNode('dev-b'),
      mockNode('dev-c', { highlighted: true }),
    ];
    const nodeIndexById = new Map(nodes.map((node, index) => [node.id, index]));

    const result = patchHighlightedNodeTransition(nodes, nodeIndexById, 'dev-a', 'dev-b');

    expect(result).not.toBe(nodes);
    expect(result[0]).not.toBe(nodes[0]);
    expect(result[0].data.highlighted).toBe(false);
    expect(result[1]).not.toBe(nodes[1]);
    expect(result[1].data.highlighted).toBe(true);
    expect(result[2]).toBe(nodes[2]);
    expect(result[2].data.highlighted).toBe(true);
  });

  it('patches alert statuses and endpoint device alert statuses without changing unaffected references', () => {
    const nodes = [mockNode('dev-a'), mockNode('dev-b'), mockNode('dev-c'), mockNode('dev-d')];
    const edgeA = mockEdge(mockLink('link-a', 'dev-a', 'dev-b', 'ether1', 'ether2'));
    const edgeB = mockEdge(mockLink('link-b', 'dev-b', 'dev-c', 'ether3', 'ether4'));
    const edgeUnaffected = mockEdge(mockLink('link-c', 'dev-a', 'dev-d', 'ether5', 'ether6'));
    const edges = [edgeA, edgeB, edgeUnaffected];
    const snapshot = {
      devices: {
        'dev-b': { alert_status: 'degraded' },
      },
      links: {},
    } as unknown as SnapshotPayload;
    const alerts: AlertDTO[] = [
      {
        device_id: 'dev-c',
        severity: 'critical',
        alert_name: 'LinkDown',
        state: 'firing',
        summary: 'ether4 is down',
      },
    ];

    const result = patchAlertStatuses(
      nodes,
      edges,
      {
        nodeIndexById: new Map(nodes.map((node, index) => [node.id, index])),
        edgeIndexById: new Map(edges.map((edge, index) => [edge.id, index])),
      },
      snapshot,
      alerts,
    );

    expect(result.nodes).not.toBe(nodes);
    expect(result.nodes[0]).toBe(nodes[0]);
    expect(result.nodes[1]).not.toBe(nodes[1]);
    expect(result.nodes[1].data.runtime.alertStatus).toBe('degraded');
    expect(result.nodes[2]).not.toBe(nodes[2]);
    expect(result.nodes[2].data.runtime.alertStatus).toBe('down');
    expect(result.nodes[3]).toBe(nodes[3]);

    expect(result.edges).not.toBe(edges);
    expect(result.edges[0]).not.toBe(edges[0]);
    expect(result.edges[0].data?.alertStatus).toBe('normal');
    expect(result.edges[0].data?.targetDeviceAlertStatus).toBe('degraded');
    expect(result.edges[1]).not.toBe(edges[1]);
    expect(result.edges[1].data?.alertStatus).toBe('down');
    expect(result.edges[1].data?.sourceDeviceAlertStatus).toBe('degraded');
    expect(result.edges[1].data?.targetDeviceAlertStatus).toBe('down');
    expect(result.edges[2]).toBe(edges[2]);
  });

  it('falls back to scanning when alert status index maps are stale or incomplete', () => {
    const nodes = [mockNode('dev-a'), mockNode('dev-b'), mockNode('dev-c')];
    const edgeA = mockEdge(mockLink('link-a', 'dev-a', 'dev-b', 'ether1', 'ether2'));
    const edgeB = mockEdge(mockLink('link-b', 'dev-b', 'dev-c', 'ether3', 'ether4'));
    const edges = [edgeA, edgeB];
    const snapshot = {
      devices: {
        'dev-a': { alert_status: 'degraded' },
        'dev-b': { alert_status: 'degraded' },
        'dev-c': { alert_status: 'down' },
        'dev-missing': { alert_status: 'down' },
      },
      links: {},
    } as unknown as SnapshotPayload;
    const alerts: AlertDTO[] = [
      {
        device_id: 'dev-b',
        severity: 'critical',
        alert_name: 'LinkDown',
        state: 'firing',
        summary: 'ether2 is down',
      },
      {
        device_id: 'dev-c',
        severity: 'critical',
        alert_name: 'LinkDown',
        state: 'firing',
        summary: 'ether4 is down',
      },
    ];

    const result = patchAlertStatuses(
      nodes,
      edges,
      {
        nodeIndexById: new Map([
          ['dev-b', 99],
          ['dev-c', 2],
        ]),
        edgeIndexById: new Map([
          ['link-a', 99],
          ['link-b', 1],
        ]),
      },
      snapshot,
      alerts,
    );

    expect(result.nodes).not.toBe(nodes);
    expect(result.nodes[0].data.runtime.alertStatus).toBe('degraded');
    expect(result.nodes[1].data.runtime.alertStatus).toBe('degraded');
    expect(result.nodes[2].data.runtime.alertStatus).toBe('down');

    expect(result.edges).not.toBe(edges);
    expect(result.edges[0].data?.alertStatus).toBe('down');
    expect(result.edges[0].data?.sourceDeviceAlertStatus).toBe('degraded');
    expect(result.edges[0].data?.targetDeviceAlertStatus).toBe('degraded');
    expect(result.edges[1].data?.alertStatus).toBe('down');
    expect(result.edges[1].data?.sourceDeviceAlertStatus).toBe('degraded');
    expect(result.edges[1].data?.targetDeviceAlertStatus).toBe('down');
  });

  it('clears stale alert statuses when snapshot and alerts return to normal', () => {
    const nodes = [mockNode('dev-a', { alertStatus: 'down' }), mockNode('dev-b')];
    const edgeA = mockEdge(mockLink('link-a', 'dev-a', 'dev-b', 'ether1', 'ether2'), {
      alertStatus: 'down',
    });
    const edges = [edgeA];
    const snapshot = { devices: {}, links: {} } as SnapshotPayload;

    const result = patchAlertStatuses(
      nodes,
      edges,
      {
        nodeIndexById: new Map(nodes.map((node, index) => [node.id, index])),
        edgeIndexById: new Map(edges.map((edge, index) => [edge.id, index])),
      },
      snapshot,
      [],
    );

    expect(result.nodes).not.toBe(nodes);
    expect(result.nodes[0]).not.toBe(nodes[0]);
    expect(result.nodes[0].data.runtime.alertStatus).toBe('normal');
    expect(result.nodes[1]).toBe(nodes[1]);

    expect(result.edges).not.toBe(edges);
    expect(result.edges[0]).not.toBe(edges[0]);
    expect(result.edges[0].data?.alertStatus).toBe('normal');
  });

  it('preserves node and edge arrays when clearing selection with nothing selected', () => {
    const nodes = [mockNode('dev-a'), mockNode('dev-b')];
    const edges = [mockEdge(mockLink('link-a', 'dev-a', 'dev-b', 'ether1', 'ether2'))];

    const result = clearSelectedGraphItems(nodes, edges, {
      nodeIndexById: new Map(nodes.map((node, index) => [node.id, index])),
      edgeIndexById: new Map(edges.map((edge, index) => [edge.id, index])),
    });

    expect(result.nodes).toBe(nodes);
    expect(result.edges).toBe(edges);
    expect(result.nodes[0]).toBe(nodes[0]);
    expect(result.nodes[1]).toBe(nodes[1]);
    expect(result.edges[0]).toBe(edges[0]);
  });

  it('propagates non-link device alerts to edge endpoint statuses while respecting inert virtual suppression', () => {
    const physicalEdge = mockEdge(mockLink('link-phys', 'dev-a', 'dev-b', 'ether1', 'ether2'));
    const inertVirtualEdge: LinkEdgeType = {
      ...mockEdge(mockLink('link-virt', 'dev-a', 'virt-1', 'ether3', '')),
      data: {
        link: mockLink('link-virt', 'dev-a', 'virt-1', 'ether3', ''),
        alertStatus: 'normal',
        inertVirtualLink: true,
        sourceIsVirtual: false,
        targetIsVirtual: true,
      },
    };
    const alerts: AlertDTO[] = [
      {
        device_id: 'dev-a',
        severity: 'critical',
        alert_name: 'HighCPU',
        state: 'firing',
        summary: 'CPU at 99%',
      },
      {
        device_id: 'virt-1',
        severity: 'critical',
        alert_name: 'DeviceDown',
        state: 'firing',
        summary: 'Virtual node down',
      },
    ];

    const result = patchAlertStatuses([], [physicalEdge, inertVirtualEdge], {}, null, alerts);

    expect(result.edges[0].data?.sourceDeviceAlertStatus).toBe('down');
    expect(result.edges[0].data?.targetDeviceAlertStatus).toBeUndefined();
    expect(result.edges[1].data?.sourceDeviceAlertStatus).toBe('down');
    expect(result.edges[1].data?.targetDeviceAlertStatus).toBeUndefined();
  });

  it('falls back to linear lookup in patchHighlightedNode when nodeIndexById is stale', () => {
    const nodes = [mockNode('dev-a'), mockNode('dev-b')];
    const staleIndex = new Map([['dev-b', 99]]);

    const result = patchHighlightedNode(nodes, staleIndex, 'dev-b', true);

    expect(result).not.toBe(nodes);
    expect(result[0]).toBe(nodes[0]);
    expect(result[1].data.highlighted).toBe(true);
  });
});

describe('mergeEdgeSelectionState', () => {
  it('retains selection without restoring stale routes or deleted edges', () => {
    const route = { version: 1 as const, waypoints: [{ x: 10, y: 20 }] };
    const current = [
      { id: 'selected', source: 'a', target: 'a', selected: true, data: { route } },
      { id: 'deselected', source: 'a', target: 'b', selected: false },
      { id: 'deleted', source: 'a', target: 'c', selected: true },
    ] as LinkEdgeType[];
    const next = [
      { id: 'selected', source: 'a', target: 'a', data: { routeEditable: true } },
      { id: 'deselected', source: 'a', target: 'b', selected: true },
      { id: 'new', source: 'a', target: 'd' },
    ] as LinkEdgeType[];
    const merged = mergeEdgeSelectionState(next, current);
    expect(merged.map((edge) => edge.id)).toEqual(['selected', 'deselected', 'new']);
    expect(merged[0]?.selected).toBe(true);
    expect(merged[0]?.data).toBe(next[0]?.data);
    expect(merged[0]?.data?.route).toBeUndefined();
    expect(merged[1]?.selected).toBe(false);
    expect(merged[2]).toBe(next[2]);
    expect(next[0]?.selected).toBeUndefined();
    expect(mergeEdgeSelectionState(next, [])).toBe(next);
  });
});
