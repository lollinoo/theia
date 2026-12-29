/**
 * Exercises force-directed auto-layout correctness, dynamic world bounds scaling, and edge-case short-circuits.
 */
import { describe, expect, it } from 'vitest';
import { type AutoLayoutEdge, type AutoLayoutNode, computeForceLayout } from './useAutoLayout';

describe('computeForceLayout', () => {
  it('returns an empty map for empty input and short-circuits single-node graphs', () => {
    expect(computeForceLayout([], [], 1200, 800)).toEqual(new Map());

    const singleUnpinned = computeForceLayout([{ id: 'n1' }], [], 1200, 800);
    expect(singleUnpinned.get('n1')).toEqual({ x: 600, y: 400 });

    const singlePinned = computeForceLayout(
      [{ id: 'n1', x: 42, y: 84, pinned: true }],
      [],
      1200,
      800,
    );
    expect(singlePinned.get('n1')).toEqual({ x: 42, y: 84 });
  });

  it('short-circuits all-pinned graphs while preserving pinned coordinates', () => {
    const nodes: AutoLayoutNode[] = [
      { id: 'a', x: 10, y: 20, pinned: true },
      { id: 'b', x: 500, y: 600, pinned: true },
      { id: 'c', x: -120, y: 1400, pinned: true },
    ];
    const result = computeForceLayout(nodes, [{ source: 'a', target: 'b' }], 1200, 800);
    expect(result.get('a')).toEqual({ x: 10, y: 20 });
    expect(result.get('b')).toEqual({ x: 500, y: 600 });
    expect(result.get('c')).toEqual({ x: -120, y: 1400 });
  });

  it('produces deterministic coordinates regardless of input order', () => {
    const nodes: AutoLayoutNode[] = [
      { id: 'core' },
      { id: 'dist-1' },
      { id: 'dist-2' },
      { id: 'access-1' },
      { id: 'access-2' },
      { id: 'access-3' },
    ];
    const edges: AutoLayoutEdge[] = [
      { source: 'core', target: 'dist-1' },
      { source: 'core', target: 'dist-2' },
      { source: 'dist-1', target: 'access-1' },
      { source: 'dist-1', target: 'access-2' },
      { source: 'dist-2', target: 'access-3' },
    ];

    const forward = computeForceLayout(nodes, edges, 1200, 800);
    const reversed = computeForceLayout([...nodes].reverse(), [...edges].reverse(), 1200, 800);

    for (const node of nodes) {
      expect(reversed.get(node.id)).toEqual(forward.get(node.id));
    }
  });

  it('handles tall layers (>=4 nodes on 720px height) without collapsing overflow nodes onto identical points', () => {
    const nodes: AutoLayoutNode[] = [
      { id: 'hub' },
      ...Array.from({ length: 8 }, (_, index) => ({ id: `leaf-${index}` })),
    ];
    const edges: AutoLayoutEdge[] = nodes
      .slice(1)
      .map((leaf) => ({ source: 'hub', target: leaf.id }));

    const result = computeForceLayout(nodes, edges, 960, 720);
    const coords = Array.from(result.values());
    expect(coords).toHaveLength(nodes.length);

    const uniqueCoords = new Set(coords.map((p) => `${Math.round(p.x)}:${Math.round(p.y)}`));
    expect(uniqueCoords.size).toBe(nodes.length);
  });

  it('scales virtual world bounds dynamically for 60-node graphs so nodes are not crushed onto viewport borders', () => {
    const count = 60;
    const nodes: AutoLayoutNode[] = Array.from({ length: count }, (_, i) => ({
      id: `node-${String(i).padStart(3, '0')}`,
    }));
    const edges: AutoLayoutEdge[] = [];
    for (let i = 1; i < count; i += 1) {
      edges.push({
        source: nodes[Math.floor((i - 1) / 3)].id,
        target: nodes[i].id,
      });
    }

    const result = computeForceLayout(nodes, edges, 1200, 800);
    const points = Array.from(result.values());

    expect(points).toHaveLength(count);
    for (const point of points) {
      expect(Number.isFinite(point.x)).toBe(true);
      expect(Number.isFinite(point.y)).toBe(true);
    }

    // Verify nodes expand past the 1200x800 viewport box rather than piling onto its borders.
    const maxX = Math.max(...points.map((p) => p.x));
    const maxY = Math.max(...points.map((p) => p.y));
    expect(maxX).toBeGreaterThan(1200 - 128);
    expect(maxY).toBeGreaterThan(800 - 128);

    // Ensure zero identical stacked coordinates.
    const distinctKeys = new Set(points.map((p) => `${Math.round(p.x)}:${Math.round(p.y)}`));
    expect(distinctKeys.size).toBe(count);
  });

  it('scales cleanly for 300-node topologies without overlapping border stacks', () => {
    const count = 300;
    const nodes: AutoLayoutNode[] = Array.from({ length: count }, (_, i) => ({
      id: `n-${String(i).padStart(3, '0')}`,
    }));
    const edges: AutoLayoutEdge[] = [];
    for (let i = 1; i < count; i += 1) {
      edges.push({
        source: nodes[Math.floor((i - 1) / 4)].id,
        target: nodes[i].id,
      });
    }

    const result = computeForceLayout(nodes, edges, 1200, 800);
    const points = Array.from(result.values());
    expect(points).toHaveLength(count);

    const distinctKeys = new Set(points.map((p) => `${Math.round(p.x)}:${Math.round(p.y)}`));
    expect(distinctKeys.size).toBe(count);
  });
});
