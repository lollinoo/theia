/**
 * Defines canvas render projection behavior for the topology canvas.
 * Documents how canonical topology data is projected into the interactive view layer.
 */
import type { Device, Link } from '../../types/api';
import type { DeviceNode } from '../DeviceCard';
import { resolveDeviceMonitoringState } from '../deviceVisualState';
import type { LinkEdgeType } from '../LinkEdge';
import type { RuntimeState } from './runtimeAdapters';

/** Describes the canvas render projection node cache entry contract used by the topology canvas. */
export interface CanvasRenderProjectionNodeCacheEntry {
  source: DeviceNode;
  areaColorMap: ReadonlyMap<string, string>;
  colorSignature: string;
  node: DeviceNode;
}

/** Describes the per-instance cached display-edge projection entry. */
export interface DisplayEdgesCacheEntry {
  edges: LinkEdgeType[];
  devices: Device[];
  effectiveAreaId: string | null;
  filteredLinks: Link[];
  areaColorMap: ReadonlyMap<string, string>;
  selectedRealNodeIds: ReadonlySet<string>;
  selectedEdgeIds: string[];
  edgesWithAreaColor: LinkEdgeType[];
  displayEdges: LinkEdgeType[];
}

/** Describes the project canvas render graph input contract used by the topology canvas. */
export interface ProjectCanvasRenderGraphInput {
  nodes: DeviceNode[];
  edges: LinkEdgeType[];
  devices: Device[];
  filteredDevices: Device[];
  filteredLinks: Link[];
  ghostDevices: Device[];
  runtimeState: RuntimeState;
  areaColorMap: ReadonlyMap<string, string>;
  effectiveAreaId: string | null;
  selectedRealNodeIds: ReadonlySet<string>;
  ghostMeasurements: ReadonlyMap<string, NonNullable<DeviceNode['measured']>>;
  areaColorNodeCache?: ReadonlyMap<string, CanvasRenderProjectionNodeCacheEntry>;
  ghostNodeCache?: ReadonlyMap<string, DeviceNode>;
  displayEdgesCache?: DisplayEdgesCacheEntry | null;
  onGhostClick: (deviceId: string) => void;
}

/** Describes the project canvas render graph result contract used by the topology canvas. */
export interface ProjectCanvasRenderGraphResult {
  nodesWithAreaColor: DeviceNode[];
  edgesWithAreaColor: LinkEdgeType[];
  displayNodes: DeviceNode[];
  displayEdges: LinkEdgeType[];
  areaColorNodeCache: Map<string, CanvasRenderProjectionNodeCacheEntry>;
  ghostNodeCache: Map<string, DeviceNode>;
  displayEdgesCache: DisplayEdgesCacheEntry;
}

function projectNodesWithAreaColor(
  nodes: DeviceNode[],
  areaColorMap: ReadonlyMap<string, string>,
  previousCache: ReadonlyMap<string, CanvasRenderProjectionNodeCacheEntry> | undefined,
): Pick<ProjectCanvasRenderGraphResult, 'nodesWithAreaColor' | 'areaColorNodeCache'> {
  const nextCache = new Map<string, CanvasRenderProjectionNodeCacheEntry>();
  const nodesWithAreaColor = nodes.map((node) => {
    const cached = previousCache?.get(node.id);
    if (cached?.source === node && cached.areaColorMap === areaColorMap) {
      nextCache.set(node.id, cached);
      return cached.node;
    }

    const colors = (node.data.device.area_ids ?? [])
      .map((id) => areaColorMap.get(id))
      .filter((color): color is string => !!color);
    const newColors = colors.length > 0 ? colors : undefined;
    const visualColor =
      node.data.device.device_type === 'virtual'
        ? (node.data.device.map_visual_color ?? undefined)
        : undefined;
    const colorSignature = `${visualColor ?? ''}\u0001${(newColors ?? []).join('\u0000')}`;
    if (cached?.source === node && cached.colorSignature === colorSignature) {
      const refreshedEntry: CanvasRenderProjectionNodeCacheEntry = {
        ...cached,
        areaColorMap,
      };
      nextCache.set(node.id, refreshedEntry);
      return cached.node;
    }

    const previousColors = node.data.areaColors;
    const colorsEqual =
      previousColors?.length === newColors?.length &&
      (previousColors ?? []).every((color, index) => color === newColors?.[index]);
    const projectedNode =
      colorsEqual && node.data.visualColor === visualColor
        ? node
        : { ...node, data: { ...node.data, areaColors: newColors, visualColor } };
    nextCache.set(node.id, {
      source: node,
      areaColorMap,
      colorSignature,
      node: projectedNode,
    });
    return projectedNode;
  });

  return { nodesWithAreaColor, areaColorNodeCache: nextCache };
}

function projectEdgesWithAreaColor(
  edges: LinkEdgeType[],
  devices: Device[],
  areaColorMap: ReadonlyMap<string, string>,
): LinkEdgeType[] {
  if (areaColorMap.size === 0) {
    return edges;
  }

  const deviceAreaMap = new Map<string, string[]>();
  const deviceAreaSetMap = new Map<string, Set<string>>();
  for (const device of devices) {
    const areaIds = device.area_ids ?? [];
    deviceAreaMap.set(device.id, areaIds);
    deviceAreaSetMap.set(device.id, new Set(areaIds));
  }

  let changed = false;
  const nextEdges = edges.map((edge) => {
    const sourceAreas = deviceAreaSetMap.get(edge.source);
    const targetAreas = deviceAreaMap.get(edge.target);
    const sharedArea =
      sourceAreas && targetAreas
        ? targetAreas.find((areaId) => sourceAreas.has(areaId))
        : undefined;
    const color = sharedArea ? areaColorMap.get(sharedArea) : undefined;
    if (color === edge.data?.areaColor) {
      return edge;
    }
    changed = true;
    return { ...edge, data: { ...(edge.data ?? {}), areaColor: color } };
  });

  return changed ? nextEdges : edges;
}

function applyEdgeEmphasis(
  edges: LinkEdgeType[],
  selectedIds: ReadonlySet<string>,
): LinkEdgeType[] {
  if (selectedIds.size === 0) {
    let changed = false;
    const nextEdges = edges.map((edge) => {
      if (!edge.data?.emphasis || edge.data.emphasis === 'default') return edge;
      changed = true;
      return { ...edge, data: { ...edge.data, emphasis: 'default' as const } };
    });
    return changed ? nextEdges : edges;
  }

  let changed = false;
  const nextEdges = edges.map((edge) => {
    if (!edge.data) return edge;
    const emphasis =
      selectedIds.has(edge.source) || selectedIds.has(edge.target)
        ? ('connected' as const)
        : ('muted' as const);
    if (edge.data.emphasis === emphasis) return edge;
    changed = true;
    return { ...edge, data: { ...edge.data, emphasis } };
  });
  return changed ? nextEdges : edges;
}

function projectDisplayNodes({
  nodesWithAreaColor,
  filteredDevices,
  filteredLinks,
  ghostDevices,
  runtimeState,
  effectiveAreaId,
  ghostMeasurements,
  ghostNodeCache: previousGhostNodeCache,
  onGhostClick,
}: Pick<
  ProjectCanvasRenderGraphInput,
  | 'filteredDevices'
  | 'filteredLinks'
  | 'ghostDevices'
  | 'runtimeState'
  | 'effectiveAreaId'
  | 'ghostMeasurements'
  | 'ghostNodeCache'
  | 'onGhostClick'
> & {
  nodesWithAreaColor: DeviceNode[];
}): { displayNodes: DeviceNode[]; ghostNodeCache: Map<string, DeviceNode> } {
  const nextGhostNodeCache = new Map<string, DeviceNode>();
  if (!effectiveAreaId) {
    return { displayNodes: nodesWithAreaColor, ghostNodeCache: nextGhostNodeCache };
  }

  const filteredDeviceIds = new Set(filteredDevices.map((device) => device.id));
  const areaNodes = nodesWithAreaColor.filter((node) => filteredDeviceIds.has(node.id));
  const nodesById = new Map(nodesWithAreaColor.map((node) => [node.id, node]));
  const areaNodesById = new Map(areaNodes.map((node) => [node.id, node]));

  const ghostDeviceIds = new Set(ghostDevices.map((device) => device.id));
  const firstInAreaDeviceIdByGhostId = new Map<string, string>();
  for (const link of filteredLinks) {
    if (
      ghostDeviceIds.has(link.source_device_id) &&
      !firstInAreaDeviceIdByGhostId.has(link.source_device_id)
    ) {
      firstInAreaDeviceIdByGhostId.set(link.source_device_id, link.target_device_id);
    }
    if (
      ghostDeviceIds.has(link.target_device_id) &&
      !firstInAreaDeviceIdByGhostId.has(link.target_device_id)
    ) {
      firstInAreaDeviceIdByGhostId.set(link.target_device_id, link.source_device_id);
    }
  }

  const ghostNodes: DeviceNode[] = ghostDevices.map((device) => {
    const existingNode = nodesById.get(device.id);
    const connectedRealDeviceId = firstInAreaDeviceIdByGhostId.get(device.id) ?? null;
    const connectedRealNode = connectedRealDeviceId
      ? areaNodesById.get(connectedRealDeviceId)
      : undefined;
    const basePosition =
      existingNode?.position ??
      (connectedRealNode
        ? {
            x: connectedRealNode.position.x + 200,
            y: connectedRealNode.position.y,
          }
        : { x: 0, y: 0 });
    const runtimeDevice = runtimeState.devicesById.get(device.id);
    const measured = ghostMeasurements.get(device.id);
    const runtimeData = existingNode?.data.runtime ?? {
      status: runtimeDevice?.device.status ?? device.status,
      metrics: runtimeDevice?.metrics ?? null,
      alertStatus: runtimeDevice?.alertStatus ?? 'normal',
      monitoringState: runtimeDevice?.monitoringState ?? resolveDeviceMonitoringState(device),
    };

    const cachedGhost = previousGhostNodeCache?.get(device.id);
    if (
      cachedGhost &&
      cachedGhost.position.x === basePosition.x &&
      cachedGhost.position.y === basePosition.y &&
      cachedGhost.measured === measured &&
      cachedGhost.data.device === device &&
      cachedGhost.data.onGhostClick === onGhostClick &&
      cachedGhost.data.runtime.status === runtimeData.status &&
      cachedGhost.data.runtime.metrics === runtimeData.metrics &&
      cachedGhost.data.runtime.alertStatus === runtimeData.alertStatus &&
      cachedGhost.data.runtime.monitoringState === runtimeData.monitoringState
    ) {
      nextGhostNodeCache.set(device.id, cachedGhost);
      return cachedGhost;
    }

    const ghostNode: DeviceNode = {
      id: device.id,
      type: 'device',
      position: basePosition,
      measured,
      draggable: false,
      selectable: false,
      data: {
        kind: 'ghost-device',
        device,
        runtime: runtimeData,
        pinned: false,
        isGhost: true,
        onGhostClick,
      },
    };
    nextGhostNodeCache.set(device.id, ghostNode);
    return ghostNode;
  });

  return { displayNodes: [...areaNodes, ...ghostNodes], ghostNodeCache: nextGhostNodeCache };
}

function projectDisplayEdges(
  edgesWithAreaColor: LinkEdgeType[],
  filteredLinks: Link[],
  effectiveAreaId: string | null,
  selectedRealNodeIds: ReadonlySet<string>,
): LinkEdgeType[] {
  if (!effectiveAreaId) {
    return applyEdgeEmphasis(edgesWithAreaColor, selectedRealNodeIds);
  }

  const filteredLinkIds = new Set(filteredLinks.map((link) => link.id));
  const areaEdges = edgesWithAreaColor.filter((edge) => filteredLinkIds.has(edge.id));
  return applyEdgeEmphasis(areaEdges, selectedRealNodeIds);
}

let fallbackDisplayEdgesCache: DisplayEdgesCacheEntry | null = null;

/** Clears module-level fallback display edges memoization cache for test isolation. */
export function clearDisplayEdgesCache(): void {
  fallbackDisplayEdgesCache = null;
}

function areSelectedNodeIdsEqual(a: ReadonlySet<string>, b: ReadonlySet<string>): boolean {
  if (a === b) return true;
  if (a.size !== b.size) return false;
  for (const id of a) {
    if (!b.has(id)) return false;
  }
  return true;
}

function getSelectedEdgeIds(edges: LinkEdgeType[]): string[] {
  const ids: string[] = [];
  for (const edge of edges) {
    if (edge.selected) {
      ids.push(edge.id);
    }
  }
  return ids;
}

/** Project canvas render graph for the topology canvas. */
export function projectCanvasRenderGraph(
  input: ProjectCanvasRenderGraphInput,
): ProjectCanvasRenderGraphResult {
  const { nodesWithAreaColor, areaColorNodeCache } = projectNodesWithAreaColor(
    input.nodes,
    input.areaColorMap,
    input.areaColorNodeCache,
  );

  const hasPerInstanceCache = input.displayEdgesCache !== undefined;
  const activeEdgesCache = hasPerInstanceCache
    ? input.displayEdgesCache
    : fallbackDisplayEdgesCache;
  // Short-circuit getSelectedEdgeIds when input.edges reference is identical to the cached array.
  const canReuseDisplayEdges =
    activeEdgesCache !== null &&
    activeEdgesCache !== undefined &&
    activeEdgesCache.edges === input.edges &&
    activeEdgesCache.devices === input.devices &&
    activeEdgesCache.effectiveAreaId === input.effectiveAreaId &&
    activeEdgesCache.filteredLinks === input.filteredLinks &&
    activeEdgesCache.areaColorMap === input.areaColorMap &&
    (activeEdgesCache.selectedRealNodeIds === input.selectedRealNodeIds ||
      areSelectedNodeIdsEqual(activeEdgesCache.selectedRealNodeIds, input.selectedRealNodeIds));

  let edgesWithAreaColor: LinkEdgeType[];
  let displayEdges: LinkEdgeType[];
  let nextDisplayEdgesCache: DisplayEdgesCacheEntry;

  if (canReuseDisplayEdges && activeEdgesCache) {
    edgesWithAreaColor = activeEdgesCache.edgesWithAreaColor;
    displayEdges = activeEdgesCache.displayEdges;
    nextDisplayEdgesCache = activeEdgesCache;
  } else {
    const currentSelectedEdgeIds = getSelectedEdgeIds(input.edges);
    edgesWithAreaColor = projectEdgesWithAreaColor(input.edges, input.devices, input.areaColorMap);
    displayEdges = projectDisplayEdges(
      edgesWithAreaColor,
      input.filteredLinks,
      input.effectiveAreaId,
      input.selectedRealNodeIds,
    );
    nextDisplayEdgesCache = {
      edges: input.edges,
      devices: input.devices,
      effectiveAreaId: input.effectiveAreaId,
      filteredLinks: input.filteredLinks,
      areaColorMap: input.areaColorMap,
      selectedRealNodeIds: input.selectedRealNodeIds,
      selectedEdgeIds: currentSelectedEdgeIds,
      edgesWithAreaColor,
      displayEdges,
    };
    if (!hasPerInstanceCache) {
      fallbackDisplayEdgesCache = nextDisplayEdgesCache;
    }
  }

  const { displayNodes, ghostNodeCache } = projectDisplayNodes({
    nodesWithAreaColor,
    filteredDevices: input.filteredDevices,
    filteredLinks: input.filteredLinks,
    ghostDevices: input.ghostDevices,
    runtimeState: input.runtimeState,
    effectiveAreaId: input.effectiveAreaId,
    ghostMeasurements: input.ghostMeasurements,
    ghostNodeCache: input.ghostNodeCache,
    onGhostClick: input.onGhostClick,
  });

  return {
    nodesWithAreaColor,
    edgesWithAreaColor,
    displayNodes,
    displayEdges,
    areaColorNodeCache,
    ghostNodeCache,
    displayEdgesCache: nextDisplayEdgesCache,
  };
}
