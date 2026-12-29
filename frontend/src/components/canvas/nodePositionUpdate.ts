/**
 * Defines node position update behavior for the topology canvas.
 * Documents how canonical topology data is projected into the interactive view layer.
 */
import type { SnapGrid } from '@xyflow/react';

import type { PositionState } from '../../hooks/usePositions';
import type { Device, Link } from '../../types/api';
import type { DeviceNode } from '../DeviceCard';
import type { LinkEdgeType } from '../LinkEdge';
import { snapPositionToGrid } from './canvasGrid';
import { buildPositionPayload, isGhostDeviceNode } from './canvasHelpers';
import { getHandleSide } from './edgeBuilder';
import { nodePositionsToPositionMap } from './topologyPositionState';

/** Represents one manually dragged canonical device node and its new position. */
export interface ManualNodePositionChange {
  deviceId: string;
  position: { x: number; y: number };
}

interface ManualNodePositionsUpdateInput {
  updates: readonly ManualNodePositionChange[];
  nodes: DeviceNode[];
  devices?: Device[];
  links: Link[];
  openEdgeMenu?: (event: MouseEvent | React.MouseEvent<SVGPathElement>, edgeID: string) => void;
  snapGrid: SnapGrid | null;
}

interface ManualNodePositionUpdateInput {
  deviceId: string;
  position: { x: number; y: number };
  nodes: DeviceNode[];
  devices: Device[];
  links: Link[];
  openEdgeMenu: (event: MouseEvent | React.MouseEvent<SVGPathElement>, edgeID: string) => void;
  snapGrid: SnapGrid | null;
}

/** Describes the planned node, position, and incident-edge updates for a manual drag stop. */
export interface ManualNodePositionUpdatePlan {
  nodes: DeviceNode[];
  movedDeviceIds: Set<string>;
  positionMap: Map<string, PositionState>;
  positionPayload: ReturnType<typeof buildPositionPayload>;
  applyToNodes: (currentNodes: DeviceNode[]) => DeviceNode[];
  buildEdges: (currentEdges: LinkEdgeType[]) => LinkEdgeType[];
}

function resolvePositionUpdates(
  updates: readonly ManualNodePositionChange[],
  snapGrid: SnapGrid | null,
): Map<string, { x: number; y: number }> {
  const resolvedByDeviceId = new Map<string, { x: number; y: number }>();
  for (let index = 0; index < updates.length; index += 1) {
    const update = updates[index];
    const resolvedPosition = snapGrid
      ? snapPositionToGrid(update.position, snapGrid)
      : update.position;
    resolvedByDeviceId.set(update.deviceId, resolvedPosition);
  }
  return resolvedByDeviceId;
}

function applyResolvedPositionsToNodes(
  nodes: DeviceNode[],
  resolvedByDeviceId: ReadonlyMap<string, { x: number; y: number }>,
): { nodes: DeviceNode[]; movedDeviceIds: Set<string> } {
  const movedDeviceIds = new Set<string>();
  let nextNodes: DeviceNode[] | null = null;

  for (let index = 0; index < nodes.length; index += 1) {
    const node = nodes[index];
    if (isGhostDeviceNode(node)) {
      continue;
    }
    const resolvedPosition = resolvedByDeviceId.get(node.id);
    if (resolvedPosition === undefined) {
      continue;
    }
    movedDeviceIds.add(node.id);
    nextNodes ??= nodes.slice();
    nextNodes[index] = {
      ...node,
      position: resolvedPosition,
      data: {
        ...node.data,
        pinned: true,
      },
    };
  }

  return {
    nodes: nextNodes ?? nodes,
    movedDeviceIds,
  };
}

/**
 * Pins one or more manually moved nodes and returns a plan that updates only
 * handle sides on incident edges while preserving unaffected edge references.
 */
export function buildManualNodePositionsUpdate({
  updates,
  nodes,
  links,
  snapGrid,
}: ManualNodePositionsUpdateInput): ManualNodePositionUpdatePlan | null {
  if (updates.length === 0) {
    return null;
  }

  const resolvedByDeviceId = resolvePositionUpdates(updates, snapGrid);
  const { nodes: nextNodes, movedDeviceIds } = applyResolvedPositionsToNodes(
    nodes,
    resolvedByDeviceId,
  );
  if (movedDeviceIds.size === 0) {
    return null;
  }

  const positionByNodeId = new Map<string, { x: number; y: number }>();
  for (let index = 0; index < nextNodes.length; index += 1) {
    const node = nextNodes[index];
    positionByNodeId.set(node.id, node.position);
  }

  return {
    nodes: nextNodes,
    movedDeviceIds,
    positionMap: nodePositionsToPositionMap(nextNodes),
    positionPayload: buildPositionPayload(nextNodes),
    applyToNodes: (currentNodes) =>
      applyResolvedPositionsToNodes(currentNodes, resolvedByDeviceId).nodes,
    // buildEdges updates handle sides ONLY for edges incident to moved devices,
    // preserving reference identity for all unaffected edges.
    buildEdges: (currentEdges) => {
      if (currentEdges.length === 0) {
        return currentEdges;
      }

      let linksById: Map<string, Link> | null = null;
      let nextEdges: LinkEdgeType[] | null = null;

      for (let index = 0; index < currentEdges.length; index += 1) {
        const edge = currentEdges[index];
        let sourceId: string | undefined = edge.source ?? edge.data?.link?.source_device_id;
        let targetId: string | undefined = edge.target ?? edge.data?.link?.target_device_id;
        if (!sourceId || !targetId) {
          linksById ??= new Map(links.map((link) => [link.id, link]));
          const fallbackLink = linksById.get(edge.id);
          sourceId = sourceId || fallbackLink?.source_device_id;
          targetId = targetId || fallbackLink?.target_device_id;
        }
        if (!sourceId || !targetId) {
          continue;
        }
        if (!movedDeviceIds.has(sourceId) && !movedDeviceIds.has(targetId)) {
          continue;
        }

        const sourcePosition = positionByNodeId.get(sourceId);
        const targetPosition = positionByNodeId.get(targetId);
        if (!sourcePosition || !targetPosition) {
          continue;
        }

        const { sourceHandle, targetHandle } = getHandleSide(
          sourcePosition,
          targetPosition,
          sourceId === targetId,
        );
        if (edge.sourceHandle === sourceHandle && edge.targetHandle === targetHandle) {
          continue;
        }

        nextEdges ??= currentEdges.slice();
        nextEdges[index] = {
          ...edge,
          sourceHandle,
          targetHandle,
        };
      }

      return nextEdges ?? currentEdges;
    },
  };
}

// buildManualNodePositionUpdate pins one node and returns the dependent position and edge updates.
export function buildManualNodePositionUpdate({
  deviceId,
  position,
  nodes,
  devices,
  links,
  openEdgeMenu,
  snapGrid,
}: ManualNodePositionUpdateInput): ManualNodePositionUpdatePlan | null {
  return buildManualNodePositionsUpdate({
    updates: [{ deviceId, position }],
    nodes,
    devices,
    links,
    openEdgeMenu,
    snapGrid,
  });
}
