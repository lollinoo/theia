/**
 * Defines runtime patches behavior for the topology canvas.
 * Documents how canonical topology data is projected into the interactive view layer.
 */
import type { MouseEvent as ReactMouseEvent } from 'react';

import type { Device, Link } from '../../types/api';
import type {
  AlertDTO,
  DeviceMetricsDTO,
  LinkMetricsDTO,
  SnapshotPayload,
} from '../../types/metrics';
import type { DeviceNode, DeviceNodeRuntimeData } from '../DeviceCard';
import type { LinkEdgeType } from '../LinkEdge';
import type { LinkEdgeData } from '../linkSemantics';
import {
  alertStatusForLinkIndexed,
  buildEdgeData,
  buildLinkAlertsByDeviceMap,
} from './edgeBuilder';
import type { RuntimeState } from './runtimeAdapters';

/** Describes the runtime patch plan contract used by the topology canvas. */
export interface RuntimePatchPlan {
  deviceIds: Set<string>;
  edgeRelevantDeviceIds?: Set<string>;
  directLinkIds: Set<string>;
  edgeIds: Set<string>;
}

interface BuildRuntimePatchPlanInput {
  previousSnapshot: SnapshotPayload | null;
  nextSnapshot: SnapshotPayload;
  links: Link[];
}

interface PatchRuntimeNodesInput {
  nodes: DeviceNode[];
  runtimeState: RuntimeState;
  plan: RuntimePatchPlan;
  nodeIndexById?: ReadonlyMap<string, number>;
}

interface PatchRuntimeDevicesInput {
  devices: Device[];
  runtimeState: RuntimeState;
  plan: RuntimePatchPlan;
}

interface PatchRuntimeEdgesInput {
  edges: LinkEdgeType[];
  links: Link[];
  runtimeState: RuntimeState;
  alerts: AlertDTO[];
  onEdgeContextMenu?: (event: MouseEvent | ReactMouseEvent<SVGPathElement>, edgeID: string) => void;
  plan: RuntimePatchPlan;
  edgeIndexById?: ReadonlyMap<string, number>;
}

// collectChangedRuntimeIds identifies record keys whose runtime payload changed or disappeared.
function collectChangedRuntimeIds<T>(
  previousRecords: Record<string, T> | undefined,
  nextRecords: Record<string, T>,
): Set<string> {
  if (!previousRecords) {
    return new Set(Object.keys(nextRecords));
  }

  const ids = new Set([...Object.keys(previousRecords), ...Object.keys(nextRecords)]);
  const changedIds = new Set<string>();
  for (const id of ids) {
    if (!runtimeValueEqual(previousRecords[id], nextRecords[id])) {
      changedIds.add(id);
    }
  }
  return changedIds;
}

// runtimeValueEqual compares JSON-like runtime payloads without relying on object identity.
function runtimeValueEqual(left: unknown, right: unknown): boolean {
  if (Object.is(left, right)) {
    return true;
  }
  if (left === null || right === null || left === undefined || right === undefined) {
    return false;
  }
  if (Array.isArray(left) || Array.isArray(right)) {
    if (!Array.isArray(left) || !Array.isArray(right) || left.length !== right.length) {
      return false;
    }
    return left.every((value, index) => runtimeValueEqual(value, right[index]));
  }
  if (typeof left === 'object' && typeof right === 'object') {
    const leftRecord = left as Record<string, unknown>;
    const rightRecord = right as Record<string, unknown>;
    const leftKeys = Object.keys(leftRecord);
    const rightKeys = Object.keys(rightRecord);
    if (leftKeys.length !== rightKeys.length) {
      return false;
    }
    return leftKeys.every((key) => runtimeValueEqual(leftRecord[key], rightRecord[key]));
  }
  return false;
}

// buildRuntimeEdgeDataForLink projects link runtime and endpoint health into edge data.
function buildRuntimeEdgeDataForLink(
  linkId: string,
  runtimeState: RuntimeState,
): LinkEdgeData | undefined {
  const runtimeLink = runtimeState.linksById.get(linkId);
  if (!runtimeLink) {
    return undefined;
  }

  const sourceRuntimeDevice = runtimeState.devicesById.get(runtimeLink.link.source_device_id);
  const targetRuntimeDevice = runtimeState.devicesById.get(runtimeLink.link.target_device_id);

  return {
    sourceDeviceStatus: runtimeLink.sourceDeviceStatus,
    targetDeviceStatus: runtimeLink.targetDeviceStatus,
    sourceDeviceAlertStatus: sourceRuntimeDevice?.alertStatus,
    targetDeviceAlertStatus: targetRuntimeDevice?.alertStatus,
    sourceDeviceHealth: sourceRuntimeDevice?.metrics?.health,
    targetDeviceHealth: targetRuntimeDevice?.metrics?.health,
    sourceDevicePrimaryHealth: sourceRuntimeDevice?.primaryHealth ?? undefined,
    targetDevicePrimaryHealth: targetRuntimeDevice?.primaryHealth ?? undefined,
    sourceDeviceReachability: sourceRuntimeDevice?.metrics?.reachability,
    targetDeviceReachability: targetRuntimeDevice?.metrics?.reachability,
    sourceDeviceNetworkReachable: sourceRuntimeDevice?.metrics?.network_reachable,
    targetDeviceNetworkReachable: targetRuntimeDevice?.metrics?.network_reachable,
    sourceDeviceSnmpReachable: sourceRuntimeDevice?.metrics?.snmp_reachable,
    targetDeviceSnmpReachable: targetRuntimeDevice?.metrics?.snmp_reachable,
    metrics: runtimeLink.metrics,
    throughputLabel: runtimeLink.metricsUsable ? runtimeLink.throughputLabel : undefined,
    utilization: runtimeLink.metricsUsable ? runtimeLink.utilization : null,
  };
}

// runtimeNodeDataChanged checks whether rendered node runtime fields need patching.
function runtimeNodeDataChanged(
  node: DeviceNode,
  runtimeDevice: RuntimeState['devicesById'] extends Map<string, infer Model> ? Model : never,
): boolean {
  const runtimeStatus = runtimeDevice.device.status;

  return (
    node.data.runtime.status !== runtimeStatus ||
    !runtimeMetricRenderEqual(node.data.runtime.metrics, runtimeDevice.metrics) ||
    node.data.runtime.alertStatus !== runtimeDevice.alertStatus ||
    node.data.runtime.monitoringState !== runtimeDevice.monitoringState
  );
}

// buildNodeRuntimeData extracts the runtime subset stored on React Flow node data.
function buildNodeRuntimeData(
  runtimeDevice: RuntimeState['devicesById'] extends Map<string, infer Model> ? Model : never,
): DeviceNodeRuntimeData {
  return {
    status: runtimeDevice.device.status,
    metrics: runtimeDevice.metrics,
    alertStatus: runtimeDevice.alertStatus,
    monitoringState: runtimeDevice.monitoringState,
  };
}

// runtimeMetricRenderEqual compares metric fields that affect rendered node state.
function runtimeMetricRenderEqual(
  previous: DeviceMetricsDTO | null | undefined,
  next: DeviceMetricsDTO | null | undefined,
): boolean {
  if (previous === next) {
    return true;
  }
  if (!previous || !next) {
    return previous === next;
  }

  return (
    previous.operational_status === next.operational_status &&
    previous.primary_health === next.primary_health &&
    runtimeValueEqual(previous.runtime_flags, next.runtime_flags) &&
    runtimeValueEqual(previous.field_states, next.field_states) &&
    previous.network_reachable === next.network_reachable &&
    previous.snmp_reachable === next.snmp_reachable &&
    previous.reachability === next.reachability &&
    previous.cpu_percent === next.cpu_percent &&
    previous.mem_percent === next.mem_percent &&
    previous.uptime_secs === next.uptime_secs &&
    previous.health === next.health &&
    previous.freshness === next.freshness &&
    previous.primary_reason === next.primary_reason &&
    previous.metrics_status === next.metrics_status &&
    previous.metrics_reason === next.metrics_reason &&
    previous.alert_status === next.alert_status &&
    previous.firing_alert_count === next.firing_alert_count &&
    previous.expected_poll_interval_seconds === next.expected_poll_interval_seconds
  );
}

// deviceEdgeVisibleFieldsEqual compares only device runtime fields reflected on incident edges.
function deviceEdgeVisibleFieldsEqual(
  left: DeviceMetricsDTO | undefined,
  right: DeviceMetricsDTO | undefined,
): boolean {
  if (left === right) {
    return true;
  }
  if (!left || !right) {
    return false;
  }

  return (
    left.operational_status === right.operational_status &&
    left.alert_status === right.alert_status &&
    left.health === right.health &&
    left.primary_health === right.primary_health &&
    left.reachability === right.reachability &&
    left.network_reachable === right.network_reachable &&
    left.snmp_reachable === right.snmp_reachable
  );
}

function runtimeLinkMetricsEqual(
  left: LinkMetricsDTO | null | undefined,
  right: LinkMetricsDTO | null | undefined,
): boolean {
  if (left === right) {
    return true;
  }
  if (!left || !right) {
    return false;
  }

  return (
    left.metrics_status === right.metrics_status &&
    left.metrics_reason === right.metrics_reason &&
    left.rx_bps === right.rx_bps &&
    left.tx_bps === right.tx_bps &&
    left.utilization === right.utilization
  );
}

function runtimeEdgeDataEqual(prev: LinkEdgeData, next: LinkEdgeData): boolean {
  return (
    prev.link === next.link &&
    prev.bandwidthLabel === next.bandwidthLabel &&
    prev.speedLabel === next.speedLabel &&
    prev.negotiationTitle === next.negotiationTitle &&
    prev.autonegTitle === next.autonegTitle &&
    prev.speedMismatch === next.speedMismatch &&
    prev.negotiationState === next.negotiationState &&
    prev.inertVirtualLink === next.inertVirtualLink &&
    prev.sourceIsVirtual === next.sourceIsVirtual &&
    prev.targetIsVirtual === next.targetIsVirtual &&
    prev.onContextMenu === next.onContextMenu &&
    prev.onSelfLinkClick === next.onSelfLinkClick &&
    prev.route === next.route &&
    prev.routeEditable === next.routeEditable &&
    prev.routeEditToken === next.routeEditToken &&
    prev.onRouteCommit === next.onRouteCommit &&
    runtimeLinkMetricsEqual(prev.metrics, next.metrics) &&
    prev.throughputLabel === next.throughputLabel &&
    prev.utilization === next.utilization &&
    prev.alertStatus === next.alertStatus &&
    prev.sourceIfStatus === next.sourceIfStatus &&
    prev.targetIfStatus === next.targetIfStatus &&
    prev.sourceDeviceStatus === next.sourceDeviceStatus &&
    prev.targetDeviceStatus === next.targetDeviceStatus &&
    prev.sourceDeviceAlertStatus === next.sourceDeviceAlertStatus &&
    prev.targetDeviceAlertStatus === next.targetDeviceAlertStatus &&
    prev.sourceDeviceHealth === next.sourceDeviceHealth &&
    prev.targetDeviceHealth === next.targetDeviceHealth &&
    prev.sourceDevicePrimaryHealth === next.sourceDevicePrimaryHealth &&
    prev.targetDevicePrimaryHealth === next.targetDevicePrimaryHealth &&
    prev.sourceDeviceReachability === next.sourceDeviceReachability &&
    prev.targetDeviceReachability === next.targetDeviceReachability &&
    prev.sourceDeviceNetworkReachable === next.sourceDeviceNetworkReachable &&
    prev.targetDeviceNetworkReachable === next.targetDeviceNetworkReachable &&
    prev.sourceDeviceSnmpReachable === next.sourceDeviceSnmpReachable &&
    prev.targetDeviceSnmpReachable === next.targetDeviceSnmpReachable &&
    prev.parallelIndex === next.parallelIndex &&
    prev.areaColor === next.areaColor &&
    prev.emphasis === next.emphasis &&
    prev.interactionMode === next.interactionMode
  );
}

function isIndexMapConsistent(
  items: { id: string }[],
  indexById: ReadonlyMap<string, number> | undefined,
): indexById is ReadonlyMap<string, number> {
  if (!indexById || indexById.size !== items.length) {
    return false;
  }
  if (items.length === 0) {
    return true;
  }
  const lastIndex = items.length - 1;
  return indexById.get(items[0].id) === 0 && indexById.get(items[lastIndex].id) === lastIndex;
}

// buildRuntimePatchPlan decides which nodes, devices, and edges need runtime-only updates.
export function buildRuntimePatchPlan({
  previousSnapshot,
  nextSnapshot,
  links,
}: BuildRuntimePatchPlanInput): RuntimePatchPlan {
  const deviceIds = collectChangedRuntimeIds(previousSnapshot?.devices, nextSnapshot.devices);
  const directLinkIds = collectChangedRuntimeIds(previousSnapshot?.links, nextSnapshot.links);
  const edgeIds = new Set(directLinkIds);
  const edgeRelevantDeviceIds = new Set<string>();

  for (const deviceId of deviceIds) {
    if (
      !deviceEdgeVisibleFieldsEqual(
        previousSnapshot?.devices[deviceId],
        nextSnapshot.devices[deviceId],
      )
    ) {
      edgeRelevantDeviceIds.add(deviceId);
    }
  }

  if (edgeRelevantDeviceIds.size > 0) {
    for (const link of links) {
      if (
        edgeRelevantDeviceIds.has(link.source_device_id) ||
        edgeRelevantDeviceIds.has(link.target_device_id)
      ) {
        edgeIds.add(link.id);
      }
    }
  }

  return { deviceIds, edgeRelevantDeviceIds, directLinkIds, edgeIds };
}

// hasRuntimePatchWork reports whether a runtime patch plan would update any rendered state.
export function hasRuntimePatchWork(plan: RuntimePatchPlan): boolean {
  return plan.deviceIds.size > 0 || plan.directLinkIds.size > 0 || plan.edgeIds.size > 0;
}

// patchRuntimeNodes updates node runtime data without rebuilding unchanged nodes.
export function patchRuntimeNodes({
  nodes,
  runtimeState,
  plan,
  nodeIndexById,
}: PatchRuntimeNodesInput): DeviceNode[] {
  if (plan.deviceIds.size === 0) {
    return nodes;
  }

  if (isIndexMapConsistent(nodes, nodeIndexById)) {
    let nextNodes: DeviceNode[] | null = null;
    let indexStale = false;

    for (const deviceId of plan.deviceIds) {
      const nodeIndex = nodeIndexById.get(deviceId);
      if (nodeIndex === undefined) {
        if (runtimeState.devicesById.has(deviceId)) {
          const scannedIndex = nodes.findIndex((candidate) => candidate.id === deviceId);
          if (scannedIndex >= 0) {
            indexStale = true;
            break;
          }
        }
        continue;
      }

      const node = nodes[nodeIndex];
      if (!node || node.id !== deviceId) {
        indexStale = true;
        break;
      }
      if (node.data.kind === 'ghost-device') {
        continue;
      }

      const runtimeDevice = runtimeState.devicesById.get(deviceId);
      if (!runtimeDevice || !runtimeNodeDataChanged(node, runtimeDevice)) {
        continue;
      }

      nextNodes ??= nodes.slice();
      nextNodes[nodeIndex] = {
        ...node,
        data: {
          ...node.data,
          runtime: buildNodeRuntimeData(runtimeDevice),
        },
      };
    }

    if (!indexStale) {
      return nextNodes ?? nodes;
    }
  }

  let changed = false;
  const nextNodes = nodes.map((node) => {
    if (!plan.deviceIds.has(node.id) || node.data.kind === 'ghost-device') {
      return node;
    }

    const runtimeDevice = runtimeState.devicesById.get(node.id);
    if (!runtimeDevice) {
      return node;
    }

    if (!runtimeNodeDataChanged(node, runtimeDevice)) {
      return node;
    }

    changed = true;
    return {
      ...node,
      data: {
        ...node.data,
        runtime: buildNodeRuntimeData(runtimeDevice),
      },
    };
  });

  return changed ? nextNodes : nodes;
}

// patchRuntimeDevices refreshes canonical device runtime state without touching unchanged devices.
export function patchRuntimeDevices({
  devices,
  runtimeState,
  plan,
}: PatchRuntimeDevicesInput): Device[] {
  if (plan.deviceIds.size === 0) {
    return devices;
  }

  let changed = false;
  const nextDevices = devices.map((device) => {
    if (!plan.deviceIds.has(device.id)) {
      return device;
    }

    const runtimeDevice = runtimeState.devicesById.get(device.id)?.device;
    if (!runtimeDevice || runtimeDevice === device) {
      return device;
    }

    changed = true;
    return runtimeDevice;
  });

  return changed ? nextDevices : devices;
}

// patchRuntimeEdges refreshes edge runtime and alert data without full topology recomposition.
export function patchRuntimeEdges({
  edges,
  links,
  runtimeState,
  alerts,
  onEdgeContextMenu,
  plan,
  edgeIndexById,
}: PatchRuntimeEdgesInput): LinkEdgeType[] {
  if (plan.edgeIds.size === 0) {
    return edges;
  }

  let linksById: Map<string, Link> | null = null;
  let changed = false;
  const linkAlertsByDevice = buildLinkAlertsByDeviceMap(alerts);
  // linkForEdge prefers existing edge data and lazily indexes canonical links only when needed.
  const linkForEdge = (edge: LinkEdgeType, edgeId: string): Link | undefined => {
    if (edge.data?.link) {
      return edge.data.link;
    }
    linksById ??= new Map(links.map((link) => [link.id, link]));
    return linksById.get(edgeId);
  };
  // runtimeDevicesByIdForLink supplies runtime endpoint devices for edge data recomputation.
  const runtimeDevicesByIdForLink = (link: Link): Map<string, Device> => {
    const runtimeDevicesById = new Map<string, Device>();
    const sourceRuntimeDevice = runtimeState.devicesById.get(link.source_device_id)?.device;
    const targetRuntimeDevice = runtimeState.devicesById.get(link.target_device_id)?.device;
    if (sourceRuntimeDevice) {
      runtimeDevicesById.set(sourceRuntimeDevice.id, sourceRuntimeDevice);
    }
    if (targetRuntimeDevice) {
      runtimeDevicesById.set(targetRuntimeDevice.id, targetRuntimeDevice);
    }
    return runtimeDevicesById;
  };
  // buildPatchedEdge rebuilds one edge's data while preserving layout-only presentation fields.
  const buildPatchedEdge = (edge: LinkEdgeType, edgeId: string): LinkEdgeType | null => {
    const link = linkForEdge(edge, edgeId);
    if (!link || !edge.data) {
      return null;
    }

    const runtimeEdgeData = buildRuntimeEdgeDataForLink(edgeId, runtimeState);
    const nextCoreData = buildEdgeData(
      link,
      runtimeDevicesByIdForLink(link),
      {
        ...edge.data,
        ...runtimeEdgeData,
      },
      onEdgeContextMenu ?? edge.data.onContextMenu,
    );
    const nextData: LinkEdgeData = {
      ...nextCoreData,
      alertStatus: alertStatusForLinkIndexed(link, linkAlertsByDevice),
      parallelIndex: edge.data.parallelIndex,
      areaColor: edge.data.areaColor,
      emphasis: edge.data.emphasis,
      interactionMode: edge.data.interactionMode,
    };

    if (runtimeEdgeDataEqual(edge.data, nextData)) {
      return null;
    }

    return {
      ...edge,
      data: nextData,
    };
  };

  if (isIndexMapConsistent(edges, edgeIndexById)) {
    let nextEdges: LinkEdgeType[] | null = null;
    let indexStale = false;
    let scannedEdgeIds: Set<string> | null = null;

    for (const edgeId of plan.edgeIds) {
      const edgeIndex = edgeIndexById.get(edgeId);
      if (edgeIndex === undefined) {
        if (edges.length > 0 && runtimeState.linksById.has(edgeId)) {
          // Lazily index rendered edge IDs at most once per pass so hidden/deduplicated links
          // do not incur repeated O(E) findIndex scans.
          if (scannedEdgeIds === null) {
            scannedEdgeIds = new Set();
            for (let i = 0; i < edges.length; i += 1) {
              scannedEdgeIds.add(edges[i]!.id);
            }
          }
          if (scannedEdgeIds.has(edgeId)) {
            indexStale = true;
            break;
          }
        }
        continue;
      }

      const edge = edges[edgeIndex];
      if (!edge || edge.id !== edgeId) {
        indexStale = true;
        break;
      }

      const patchedEdge = buildPatchedEdge(edge, edgeId);
      if (!patchedEdge) {
        continue;
      }

      nextEdges ??= edges.slice();
      nextEdges[edgeIndex] = patchedEdge;
    }

    if (!indexStale) {
      return nextEdges ?? edges;
    }
  }

  const nextEdges = edges.map((edge) => {
    if (!plan.edgeIds.has(edge.id)) {
      return edge;
    }

    const patchedEdge = buildPatchedEdge(edge, edge.id);
    if (!patchedEdge) {
      return edge;
    }

    changed = true;
    return patchedEdge;
  });

  return changed ? nextEdges : edges;
}
