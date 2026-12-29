/**
 * Coordinates deterministic force-directed auto-layout computation for topology nodes.
 */
import {
  forceCenter,
  forceCollide,
  forceLink,
  forceManyBody,
  forceSimulation,
  type SimulationLinkDatum,
  type SimulationNodeDatum,
} from 'd3-force';

/** Describes the auto layout node contract used by the topology layout engine. */
export interface AutoLayoutNode {
  id: string;
  x?: number;
  y?: number;
  pinned?: boolean;
}

/** Describes the auto layout edge contract used by the topology layout engine. */
export interface AutoLayoutEdge {
  source: string;
  target: string;
}

interface ForceNode extends SimulationNodeDatum {
  id: string;
  pinned: boolean;
}

interface ForceEdge extends SimulationLinkDatum<ForceNode> {
  source: string;
  target: string;
}

const NODE_MARGIN = 128;
const LAYER_GAP = 280;
const ROW_GAP = 156;
const COMPONENT_GAP = 240;
const WORLD_CELL_SPAN = 320;
const MAX_SIMULATION_TICKS = 300;

function compareIds(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

function clamp(value: number, min: number, max: number): number {
  if (max < min) {
    return min;
  }
  return Math.max(min, Math.min(max, value));
}

function computeWorldBounds(
  nodeCount: number,
  width: number,
  height: number,
): { worldWidth: number; worldHeight: number } {
  const safeWidth = Math.max(width, 960);
  const safeHeight = Math.max(height, 720);
  const dynamicSpan =
    nodeCount > 1 ? Math.ceil(Math.sqrt(nodeCount)) * WORLD_CELL_SPAN + NODE_MARGIN * 2 : 0;
  return {
    worldWidth: Math.max(safeWidth, dynamicSpan),
    worldHeight: Math.max(safeHeight, dynamicSpan),
  };
}

function fallbackCoordinate(index: number, axisSize: number, axis: 'x' | 'y'): number {
  const columns = Math.max(1, Math.floor(axisSize / 260));
  if (axis === 'x') {
    return NODE_MARGIN + (index % columns) * 240;
  }
  return NODE_MARGIN + Math.floor(index / columns) * 180;
}

function buildAdjacency(
  nodes: AutoLayoutNode[],
  edges: AutoLayoutEdge[],
): Map<string, Set<string>> {
  const adjacency = new Map<string, Set<string>>();

  for (const node of nodes) {
    adjacency.set(node.id, new Set());
  }
  for (const edge of edges) {
    const sourceNeighbors = adjacency.get(edge.source);
    const targetNeighbors = adjacency.get(edge.target);
    if (!sourceNeighbors || !targetNeighbors) continue;
    sourceNeighbors.add(edge.target);
    targetNeighbors.add(edge.source);
  }

  return adjacency;
}

function collectComponent(
  startId: string,
  adjacency: Map<string, Set<string>>,
  visited: Set<string>,
): string[] {
  const queue = [startId];
  let head = 0;
  visited.add(startId);

  while (head < queue.length) {
    const current = queue[head++];
    const neighbors = adjacency.get(current);
    if (!neighbors) continue;

    for (const neighbor of neighbors) {
      if (visited.has(neighbor)) continue;
      visited.add(neighbor);
      queue.push(neighbor);
    }
  }

  return queue;
}

function computeLayerSeedPositions(
  nodes: AutoLayoutNode[],
  edges: AutoLayoutEdge[],
  worldWidth: number,
  worldHeight: number,
): Map<string, { x: number; y: number }> {
  const nodesById = new Map(nodes.map((node) => [node.id, node]));
  const adjacency = buildAdjacency(nodes, edges);
  const visited = new Set<string>();
  const componentStarts = [...nodes]
    .sort(
      (a, b) =>
        (adjacency.get(b.id)?.size ?? 0) - (adjacency.get(a.id)?.size ?? 0) ||
        compareIds(a.id, b.id),
    )
    .map((node) => node.id);
  const positions = new Map<string, { x: number; y: number }>();

  let cursorX = NODE_MARGIN;
  let cursorY = NODE_MARGIN;
  let currentRowHeight = 0;

  for (const startId of componentStarts) {
    if (visited.has(startId)) continue;

    // componentStarts is already sorted by (degree desc, id asc), so startId is guaranteed
    // to be the highest-degree deterministic root of its connected component.
    collectComponent(startId, adjacency, visited);
    const root = startId;

    const layers: string[][] = [];
    const queue: Array<{ id: string; depth: number }> = [{ id: root, depth: 0 }];
    let head = 0;
    const layeredVisited = new Set<string>([root]);

    while (head < queue.length) {
      const item = queue[head++];
      let bucket = layers[item.depth];
      if (!bucket) {
        bucket = [];
        layers[item.depth] = bucket;
      }
      bucket.push(item.id);

      const neighborSet = adjacency.get(item.id);
      if (!neighborSet || neighborSet.size === 0) continue;

      const neighbors = [...neighborSet].sort((a, b) => {
        const aNode = nodesById.get(a);
        const bNode = nodesById.get(b);
        if (aNode?.y !== undefined && bNode?.y !== undefined && aNode.y !== bNode.y) {
          return aNode.y - bNode.y;
        }
        return (adjacency.get(b)?.size ?? 0) - (adjacency.get(a)?.size ?? 0) || compareIds(a, b);
      });

      for (const neighbor of neighbors) {
        if (layeredVisited.has(neighbor)) continue;
        layeredVisited.add(neighbor);
        queue.push({ id: neighbor, depth: item.depth + 1 });
      }
    }

    let widestLayer = 1;
    for (const ids of layers) {
      if (ids.length > widestLayer) {
        widestLayer = ids.length;
      }
    }
    const componentWidth = Math.max((layers.length - 1) * LAYER_GAP, 0);
    const componentHeight = Math.max((widestLayer - 1) * ROW_GAP, 0) + 120;

    if (cursorX + componentWidth > worldWidth - NODE_MARGIN && cursorX > NODE_MARGIN) {
      cursorX = NODE_MARGIN;
      cursorY += currentRowHeight + COMPONENT_GAP;
      currentRowHeight = 0;
    }

    for (let depth = 0; depth < layers.length; depth += 1) {
      const ids = layers[depth];
      const sortedIds = [...ids].sort((a, b) => {
        const aNode = nodesById.get(a);
        const bNode = nodesById.get(b);
        if (aNode?.y !== undefined && bNode?.y !== undefined && aNode.y !== bNode.y) {
          return aNode.y - bNode.y;
        }
        if (aNode?.x !== undefined && bNode?.x !== undefined && aNode.x !== bNode.x) {
          return aNode.x - bNode.x;
        }
        return compareIds(a, b);
      });

      const layerHeight = Math.max((sortedIds.length - 1) * ROW_GAP, 0);
      const maxLayerBaseY = Math.max(NODE_MARGIN, worldHeight - NODE_MARGIN - layerHeight);
      const layerBaseY = clamp(
        cursorY + (componentHeight - layerHeight) / 2,
        NODE_MARGIN,
        maxLayerBaseY,
      );

      for (let index = 0; index < sortedIds.length; index += 1) {
        const id = sortedIds[index];
        positions.set(id, {
          x: Math.max(NODE_MARGIN, cursorX + depth * LAYER_GAP),
          y: Math.max(NODE_MARGIN, layerBaseY + index * ROW_GAP),
        });
      }
    }

    cursorX += componentWidth + COMPONENT_GAP;
    currentRowHeight = Math.max(currentRowHeight, componentHeight);
  }

  return positions;
}

/** Computes deterministic force-directed layout positions for topology nodes. */
export function computeForceLayout(
  nodes: AutoLayoutNode[],
  edges: AutoLayoutEdge[],
  width: number,
  height: number,
): Map<string, { x: number; y: number }> {
  if (nodes.length === 0) {
    return new Map();
  }

  const { worldWidth, worldHeight } = computeWorldBounds(nodes.length, width, height);

  if (nodes.length === 1) {
    const [single] = nodes;
    return new Map([
      [
        single.id,
        {
          x: single.pinned
            ? (single.x ?? worldWidth / 2)
            : clamp(single.x ?? worldWidth / 2, NODE_MARGIN, worldWidth - NODE_MARGIN),
          y: single.pinned
            ? (single.y ?? worldHeight / 2)
            : clamp(single.y ?? worldHeight / 2, NODE_MARGIN, worldHeight - NODE_MARGIN),
        },
      ],
    ]);
  }

  if (nodes.every((node) => node.pinned)) {
    const needsSeed = nodes.some((node) => node.x === undefined || node.y === undefined);
    const seedPositions = needsSeed
      ? computeLayerSeedPositions(nodes, edges, worldWidth, worldHeight)
      : null;

    return new Map(
      nodes.map((node, index) => {
        const seeded = seedPositions?.get(node.id);
        return [
          node.id,
          {
            x: node.x ?? seeded?.x ?? fallbackCoordinate(index, worldWidth, 'x'),
            y: node.y ?? seeded?.y ?? fallbackCoordinate(index, worldHeight, 'y'),
          },
        ];
      }),
    );
  }

  const seedPositions = computeLayerSeedPositions(nodes, edges, worldWidth, worldHeight);

  const orderedNodes = [...nodes].sort((a, b) => compareIds(a.id, b.id));
  const simulationNodes: ForceNode[] = orderedNodes.map((node, index) => {
    const seeded = seedPositions.get(node.id);
    const x = node.x ?? seeded?.x ?? fallbackCoordinate(index, worldWidth, 'x');
    const y = node.y ?? seeded?.y ?? fallbackCoordinate(index, worldHeight, 'y');

    return {
      id: node.id,
      pinned: Boolean(node.pinned),
      x,
      y,
      fx: node.pinned ? x : undefined,
      fy: node.pinned ? y : undefined,
    };
  });

  const knownNodeIds = new Set(simulationNodes.map((node) => node.id));
  const simulationEdges: ForceEdge[] = edges
    .filter((edge) => knownNodeIds.has(edge.source) && knownNodeIds.has(edge.target))
    .map((edge) => ({
      source: edge.source,
      target: edge.target,
    }))
    .sort((a, b) => compareIds(a.source, b.source) || compareIds(a.target, b.target));

  const simulation = forceSimulation(simulationNodes)
    .force(
      'link',
      forceLink<ForceNode, ForceEdge>(simulationEdges)
        .id((node) => node.id)
        .distance(210)
        .strength(0.7),
    )
    .force('charge', forceManyBody().strength(-280))
    .force('center', forceCenter(worldWidth / 2, worldHeight / 2))
    .force('collide', forceCollide(104))
    .stop();

  const alphaMin = simulation.alphaMin();
  for (let i = 0; i < MAX_SIMULATION_TICKS && simulation.alpha() >= alphaMin; i += 1) {
    simulation.tick();
  }

  simulation.stop();

  return new Map(
    simulationNodes.map((node) => [
      node.id,
      {
        x: node.pinned
          ? (node.x ?? worldWidth / 2)
          : clamp(node.x ?? worldWidth / 2, NODE_MARGIN, worldWidth - NODE_MARGIN),
        y: node.pinned
          ? (node.y ?? worldHeight / 2)
          : clamp(node.y ?? worldHeight / 2, NODE_MARGIN, worldHeight - NODE_MARGIN),
      },
    ]),
  );
}
