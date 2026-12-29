/**
 * Defines canvas presentation patches behavior for the topology canvas.
 * Documents how canonical topology data is projected into the interactive view layer.
 */
import type { AlertDTO, AlertStatus, SnapshotPayload } from '../../types/metrics';
import { buildAlertStatusByDeviceMap } from '../../types/metrics';
import type { DeviceNode } from '../DeviceCard';
import type { LinkEdgeType } from '../LinkEdge';
import {
  alertStatusForLinkIndexed,
  buildLinkAlertsByDeviceMap,
  type IndexedLinkAlert,
} from './edgeBuilder';

/** Describes the canvas graph item indices contract used by the topology canvas. */
export interface CanvasGraphItemIndices {
  nodeIndexById?: ReadonlyMap<string, number>;
  edgeIndexById?: ReadonlyMap<string, number>;
}

/** Describes the canvas graph items patch contract used by the topology canvas. */
export interface CanvasGraphItemsPatch {
  nodes: DeviceNode[];
  edges: LinkEdgeType[];
}

function runtimeAlertStatusForDevice(
  deviceId: string,
  snapshot: SnapshotPayload | null,
  alertStatusByDevice: ReadonlyMap<string, AlertStatus>,
): AlertStatus {
  return snapshot?.devices[deviceId]?.alert_status ?? alertStatusByDevice.get(deviceId) ?? 'normal';
}

/** Preserves live edge selection while accepting refreshed topology and route data. */
export function mergeEdgeSelectionState(
  nextEdges: LinkEdgeType[],
  currentEdges: LinkEdgeType[],
): LinkEdgeType[] {
  const currentById = new Map(currentEdges.map((edge) => [edge.id, edge]));
  let mergedEdges: LinkEdgeType[] | null = null;
  nextEdges.forEach((edge, index) => {
    const current = currentById.get(edge.id);
    if (!current || edge.selected === current.selected) return;
    mergedEdges ??= nextEdges.slice();
    mergedEdges[index] = { ...edge, selected: current.selected };
  });
  return mergedEdges ?? nextEdges;
}

/** Patches edit mode for the topology canvas. */
export function patchEditMode(nodes: DeviceNode[], editMode: boolean): DeviceNode[] {
  let nextNodes: DeviceNode[] | null = null;

  nodes.forEach((node, index) => {
    if (node.data.editMode === editMode) {
      return;
    }

    nextNodes ??= nodes.slice();
    nextNodes[index] = {
      ...node,
      data: {
        ...node.data,
        editMode,
      },
    };
  });

  return nextNodes ?? nodes;
}

/** Patches highlighted node for the topology canvas. */
export function patchHighlightedNode(
  nodes: DeviceNode[],
  nodeIndexById: ReadonlyMap<string, number> | undefined,
  deviceId: string,
  highlighted: boolean,
): DeviceNode[] {
  let nodeIndex = nodeIndexById?.get(deviceId);
  if (nodeIndex === undefined || nodes[nodeIndex]?.id !== deviceId) {
    nodeIndex = nodes.findIndex((candidate) => candidate.id === deviceId);
    if (nodeIndex < 0) {
      return nodes;
    }
  }

  const node = nodes[nodeIndex];
  if (!node || node.data.highlighted === highlighted) {
    return nodes;
  }

  const nextNodes = nodes.slice();
  nextNodes[nodeIndex] = {
    ...node,
    data: {
      ...node.data,
      highlighted,
    },
  };
  return nextNodes;
}

/** Patches highlighted node transition for the topology canvas. */
export function patchHighlightedNodeTransition(
  nodes: DeviceNode[],
  nodeIndexById: ReadonlyMap<string, number> | undefined,
  previousDeviceId: string | null | undefined,
  deviceId: string,
): DeviceNode[] {
  let nextNodes = nodes;
  if (
    previousDeviceId !== null &&
    previousDeviceId !== undefined &&
    previousDeviceId !== deviceId
  ) {
    nextNodes = patchHighlightedNode(nextNodes, nodeIndexById, previousDeviceId, false);
  }
  return patchHighlightedNode(nextNodes, nodeIndexById, deviceId, true);
}

/** Clears selected graph items for the topology canvas. */
export function clearSelectedGraphItems(
  nodes: DeviceNode[],
  edges: LinkEdgeType[],
  _indices: CanvasGraphItemIndices = {},
): CanvasGraphItemsPatch {
  let nextNodes: DeviceNode[] | null = null;
  let nextEdges: LinkEdgeType[] | null = null;

  nodes.forEach((node, index) => {
    if (!node.selected) {
      return;
    }

    nextNodes ??= nodes.slice();
    nextNodes[index] = {
      ...node,
      selected: false,
    };
  });

  edges.forEach((edge, index) => {
    if (!edge.selected) {
      return;
    }

    nextEdges ??= edges.slice();
    nextEdges[index] = {
      ...edge,
      selected: false,
    };
  });

  return {
    nodes: nextNodes ?? nodes,
    edges: nextEdges ?? edges,
  };
}

function patchAlertNodesByScan(
  nodes: DeviceNode[],
  snapshot: SnapshotPayload | null,
  alertStatusByDevice: ReadonlyMap<string, AlertStatus>,
): DeviceNode[] {
  let nextNodes: DeviceNode[] | null = null;

  nodes.forEach((node, index) => {
    const alertStatus = runtimeAlertStatusForDevice(node.id, snapshot, alertStatusByDevice);
    if (node.data.runtime.alertStatus === alertStatus) {
      return;
    }

    nextNodes ??= nodes.slice();
    nextNodes[index] = {
      ...node,
      data: {
        ...node.data,
        runtime: {
          ...node.data.runtime,
          alertStatus,
        },
      },
    };
  });

  return nextNodes ?? nodes;
}

function patchAlertNodesByIndex(
  nodes: DeviceNode[],
  nodeIndexById: ReadonlyMap<string, number>,
  snapshot: SnapshotPayload | null,
  alertStatusByDevice: ReadonlyMap<string, AlertStatus>,
): DeviceNode[] {
  if (nodeIndexById.size !== nodes.length) {
    return patchAlertNodesByScan(nodes, snapshot, alertStatusByDevice);
  }

  let nextNodes: DeviceNode[] | null = null;

  for (const [deviceId, nodeIndex] of nodeIndexById) {
    const node = nodes[nodeIndex];
    if (!node || node.id !== deviceId) {
      return patchAlertNodesByScan(nodes, snapshot, alertStatusByDevice);
    }

    const alertStatus = runtimeAlertStatusForDevice(deviceId, snapshot, alertStatusByDevice);
    if (node.data.runtime.alertStatus === alertStatus) {
      continue;
    }

    nextNodes ??= nodes.slice();
    nextNodes[nodeIndex] = {
      ...node,
      data: {
        ...node.data,
        runtime: {
          ...node.data.runtime,
          alertStatus,
        },
      },
    };
  }

  return nextNodes ?? nodes;
}

function patchSingleAlertEdge(
  edge: LinkEdgeType,
  snapshot: SnapshotPayload | null,
  alertStatusByDevice: ReadonlyMap<string, AlertStatus>,
  linkAlertsByDevice: ReadonlyMap<string, IndexedLinkAlert[]>,
): LinkEdgeType | null {
  if (!edge.data) {
    return null;
  }

  const alertStatus = edge.data.link
    ? alertStatusForLinkIndexed(edge.data.link, linkAlertsByDevice)
    : undefined;
  const sourceDeviceId = edge.data.link?.source_device_id ?? edge.source;
  const targetDeviceId = edge.data.link?.target_device_id ?? edge.target;
  const suppressSource = Boolean(edge.data.inertVirtualLink && edge.data.sourceIsVirtual);
  const suppressTarget = Boolean(edge.data.inertVirtualLink && edge.data.targetIsVirtual);

  const nextSourceAlert = suppressSource
    ? undefined
    : runtimeAlertStatusForDevice(sourceDeviceId, snapshot, alertStatusByDevice);
  const nextTargetAlert = suppressTarget
    ? undefined
    : runtimeAlertStatusForDevice(targetDeviceId, snapshot, alertStatusByDevice);

  const prevSourceAlert = edge.data.sourceDeviceAlertStatus;
  const prevTargetAlert = edge.data.targetDeviceAlertStatus;
  const linkAlertChanged = edge.data.alertStatus !== alertStatus;
  const sourceAlertChanged = suppressSource
    ? prevSourceAlert !== undefined
    : (prevSourceAlert ?? 'normal') !== nextSourceAlert;
  const targetAlertChanged = suppressTarget
    ? prevTargetAlert !== undefined
    : (prevTargetAlert ?? 'normal') !== nextTargetAlert;

  if (!linkAlertChanged && !sourceAlertChanged && !targetAlertChanged) {
    return null;
  }

  return {
    ...edge,
    data: {
      ...edge.data,
      alertStatus,
      ...(sourceAlertChanged ? { sourceDeviceAlertStatus: nextSourceAlert } : {}),
      ...(targetAlertChanged ? { targetDeviceAlertStatus: nextTargetAlert } : {}),
    },
  };
}

function patchAlertEdgesByScan(
  edges: LinkEdgeType[],
  snapshot: SnapshotPayload | null,
  alertStatusByDevice: ReadonlyMap<string, AlertStatus>,
  linkAlertsByDevice: ReadonlyMap<string, IndexedLinkAlert[]>,
): LinkEdgeType[] {
  let nextEdges: LinkEdgeType[] | null = null;

  edges.forEach((edge, index) => {
    const patchedEdge = patchSingleAlertEdge(
      edge,
      snapshot,
      alertStatusByDevice,
      linkAlertsByDevice,
    );
    if (!patchedEdge) {
      return;
    }

    nextEdges ??= edges.slice();
    nextEdges[index] = patchedEdge;
  });

  return nextEdges ?? edges;
}

function patchAlertEdgesByIndex(
  edges: LinkEdgeType[],
  edgeIndexById: ReadonlyMap<string, number>,
  snapshot: SnapshotPayload | null,
  alertStatusByDevice: ReadonlyMap<string, AlertStatus>,
  linkAlertsByDevice: ReadonlyMap<string, IndexedLinkAlert[]>,
): LinkEdgeType[] {
  if (edgeIndexById.size !== edges.length) {
    return patchAlertEdgesByScan(edges, snapshot, alertStatusByDevice, linkAlertsByDevice);
  }

  let nextEdges: LinkEdgeType[] | null = null;

  for (const [edgeId, edgeIndex] of edgeIndexById) {
    const edge = edges[edgeIndex];
    if (!edge || edge.id !== edgeId) {
      return patchAlertEdgesByScan(edges, snapshot, alertStatusByDevice, linkAlertsByDevice);
    }

    const patchedEdge = patchSingleAlertEdge(
      edge,
      snapshot,
      alertStatusByDevice,
      linkAlertsByDevice,
    );
    if (!patchedEdge) {
      continue;
    }

    nextEdges ??= edges.slice();
    nextEdges[edgeIndex] = patchedEdge;
  }

  return nextEdges ?? edges;
}

/** Patches alert statuses for the topology canvas. */
export function patchAlertStatuses(
  nodes: DeviceNode[],
  edges: LinkEdgeType[],
  indices: CanvasGraphItemIndices,
  snapshot: SnapshotPayload | null,
  alerts: AlertDTO[],
): CanvasGraphItemsPatch {
  if (nodes.length === 0 && edges.length === 0) {
    return { nodes, edges };
  }

  const alertStatusByDevice = buildAlertStatusByDeviceMap(alerts);
  const nextNodes =
    nodes.length === 0
      ? nodes
      : indices.nodeIndexById
        ? patchAlertNodesByIndex(nodes, indices.nodeIndexById, snapshot, alertStatusByDevice)
        : patchAlertNodesByScan(nodes, snapshot, alertStatusByDevice);

  if (edges.length === 0) {
    return { nodes: nextNodes, edges };
  }

  const linkAlertsByDevice = buildLinkAlertsByDeviceMap(alerts);
  const nextEdges = indices.edgeIndexById
    ? patchAlertEdgesByIndex(
        edges,
        indices.edgeIndexById,
        snapshot,
        alertStatusByDevice,
        linkAlertsByDevice,
      )
    : patchAlertEdgesByScan(edges, snapshot, alertStatusByDevice, linkAlertsByDevice);

  return {
    nodes: nextNodes,
    edges: nextEdges,
  };
}
