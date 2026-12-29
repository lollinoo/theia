/**
 * Exercises link edge render component behavior so refactors preserve the documented contract.
 */
import { act, fireEvent, render, screen } from '@testing-library/react';
import type { CSSProperties, ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import LinkEdge from './LinkEdge';
import { LinkLabelLayer } from './LinkLabelLayer';
import { clearLinkLabelRegistry, getLinkLabelSnapshot } from './linkLabelRegistry';

const flowState = vi.hoisted(() => ({
  internalNodes: {} as Record<string, unknown>,
  listeners: new Set<() => void>(),
  screenToFlowPosition: vi.fn((position: { x: number; y: number }) => position),
  getBezierPath: vi.fn((_options?: unknown) => ['M0 0 C0 0 10 10 10 10', 48, 24] as const),
  baseEdgeRender: vi.fn(),
}));

const MAP_A_OWNER = { mapId: 'map-a', generation: 1 } as const;
const MAP_B_OWNER = { mapId: 'map-b', generation: 2 } as const;
const MAP_A_REVISIT_OWNER = { mapId: 'map-a', generation: 3 } as const;
const MAP_A_EDIT_TOKEN = { owner: MAP_A_OWNER, actionEpoch: 0 } as const;
const MAP_B_EDIT_TOKEN = { owner: MAP_B_OWNER, actionEpoch: 0 } as const;
const MAP_A_REVISIT_EDIT_TOKEN = {
  owner: MAP_A_REVISIT_OWNER,
  actionEpoch: 0,
} as const;

vi.mock('@xyflow/react', async () => {
  const { useRef, useSyncExternalStore } = await import('react');

  const getStoreState = () => ({
    nodeLookup: new Map(Object.entries(flowState.internalNodes)),
    get transform(): never {
      throw new Error('LinkEdge must not subscribe to viewport transform');
    },
  });

  return {
    BaseEdge: ({ id, path, style }: { id: string; path: string; style?: CSSProperties }) => {
      flowState.baseEdgeRender(id);
      return <path data-testid={id} d={path} style={style} />;
    },
    EdgeLabelRenderer: ({ children }: { children: ReactNode }) => <>{children}</>,
    getBezierPath: (options: unknown) => flowState.getBezierPath(options),
    useReactFlow: () => ({ screenToFlowPosition: flowState.screenToFlowPosition }),
    useStore: <T,>(
      selector: (state: ReturnType<typeof getStoreState>) => T,
      equalityFn?: (a: T, b: T) => boolean,
    ): T => {
      const sliceRef = useRef<{ initialized: boolean; value: T }>({
        initialized: false,
        value: undefined as T,
      });

      const getSnapshot = () => {
        const next = selector(getStoreState());
        if (sliceRef.current.initialized) {
          const isEqual = equalityFn
            ? equalityFn(sliceRef.current.value, next)
            : Object.is(sliceRef.current.value, next);
          if (isEqual) {
            return sliceRef.current.value;
          }
        }
        sliceRef.current.initialized = true;
        sliceRef.current.value = next;
        return next;
      };

      return useSyncExternalStore(
        (listener) => {
          flowState.listeners.add(listener);
          return () => flowState.listeners.delete(listener);
        },
        getSnapshot,
        getSnapshot,
      );
    },
  };
});

function mockInternalNode(
  id: string,
  x: number,
  y: number,
  width = 100,
  height = 60,
  data: Record<string, unknown> = {},
) {
  return {
    id,
    data,
    measured: { width, height },
    internals: { positionAbsolute: { x, y } },
  };
}

function EdgeFixture({
  overrides = {},
  dataOverrides = {},
  onClick,
}: {
  overrides?: Record<string, unknown>;
  dataOverrides?: Record<string, unknown>;
  onClick?: () => void;
}) {
  return (
    <>
      {/* biome-ignore lint/a11y/useKeyWithClickEvents: This test-only SVG observes pointer click bubbling; it is not an interactive control. */}
      <svg onClick={onClick}>
        <LinkEdge
          {...({
            id: 'edge-1',
            source: 'dev-1',
            target: 'dev-2',
            sourceX: 0,
            sourceY: 0,
            targetX: 100,
            targetY: 100,
            sourcePosition: 'right',
            targetPosition: 'left',
            selected: false,
            data: {
              link: {
                source_device_id: 'dev-1',
                target_device_id: 'dev-2',
              },
              bandwidthLabel: '1 Gbps',
              speedLabel: 'SPD 1 Gbps',
              negotiationState: 'matched',
              speedMismatch: false,
              sourceDeviceStatus: 'up',
              targetDeviceStatus: 'up',
              sourceIfStatus: 'up',
              targetIfStatus: 'up',
              routeEditToken: MAP_A_EDIT_TOKEN,
              ...dataOverrides,
            },
            ...overrides,
          } as never)}
        />
      </svg>
      <LinkLabelLayer />
    </>
  );
}

function renderEdge(
  overrides: Record<string, unknown> = {},
  dataOverrides: Record<string, unknown> = {},
  onClick?: () => void,
) {
  return render(
    <EdgeFixture overrides={overrides} dataOverrides={dataOverrides} onClick={onClick} />,
  );
}

function updateInternalNode(id: string, node: unknown) {
  act(() => {
    flowState.internalNodes = { ...flowState.internalNodes, [id]: node };
    for (const listener of flowState.listeners) listener();
  });
}

function mockPointerCapture(element: Element) {
  const setPointerCapture = vi.fn();
  const releasePointerCapture = vi.fn();
  const hasPointerCapture = vi.fn(() => true);
  Object.assign(element, {
    setPointerCapture,
    releasePointerCapture,
    hasPointerCapture,
  });
  return { setPointerCapture, releasePointerCapture, hasPointerCapture };
}

function installAnimationFrameQueue() {
  let nextFrameId = 1;
  const frames = new Map<number, FrameRequestCallback>();
  vi.stubGlobal(
    'requestAnimationFrame',
    vi.fn((callback: FrameRequestCallback) => {
      const frameId = nextFrameId;
      nextFrameId += 1;
      frames.set(frameId, callback);
      return frameId;
    }),
  );
  vi.stubGlobal(
    'cancelAnimationFrame',
    vi.fn((frameId: number) => {
      frames.delete(frameId);
    }),
  );
  return {
    flush() {
      const pending = [...frames.values()];
      frames.clear();
      act(() => {
        for (const callback of pending) callback(0);
      });
    },
  };
}

describe('LinkEdge render', () => {
  beforeEach(() => {
    flowState.screenToFlowPosition.mockReset();
    flowState.screenToFlowPosition.mockImplementation((position) => position);
    flowState.getBezierPath.mockClear();
    flowState.baseEdgeRender.mockClear();
    flowState.listeners.clear();
    flowState.internalNodes = {
      'dev-1': mockInternalNode('dev-1', 0, 0),
      'dev-2': mockInternalNode('dev-2', 300, 0),
    };
  });

  afterEach(() => {
    act(() => {
      clearLinkLabelRegistry();
    });
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('shows stacked rate and throughput badges without a standalone AUTO pill', () => {
    renderEdge({}, { throughputLabel: 'TX: 500M / RX: 300M' });

    expect(screen.getByText('1 Gbps')).toBeInTheDocument();
    expect(screen.getByText('TX: 500M / RX: 300M')).toBeInTheDocument();
    expect(screen.queryByText('SPD 1 Gbps')).not.toBeInTheDocument();
    expect(screen.queryByText('AUTO')).not.toBeInTheDocument();
    expect(screen.getByTestId('edge-1')).toHaveStyle({
      stroke: 'var(--color-status-up)',
      strokeOpacity: '0.72',
    });
  });

  it('hides rate and throughput badges for the complete route editing session', async () => {
    const dataOverrides = {
      routeEditable: true,
      onRouteCommit: vi.fn(),
      route: { version: 1 as const, waypoints: [{ x: 170, y: 90 }] },
      throughputLabel: 'TX: 500M / RX: 300M',
    };
    const { rerender } = renderEdge({ selected: true }, dataOverrides);

    expect(screen.queryByText('1 Gbps')).not.toBeInTheDocument();
    expect(screen.queryByText('TX: 500M / RX: 300M')).not.toBeInTheDocument();
    expect(getLinkLabelSnapshot()).toEqual([]);

    await act(async () => {
      rerender(<EdgeFixture overrides={{ selected: false }} dataOverrides={dataOverrides} />);
    });

    expect(screen.getByText('1 Gbps')).toBeInTheDocument();
    expect(screen.getByText('TX: 500M / RX: 300M')).toBeInTheDocument();
  });

  it('keeps the transparent pointer hit target out of the button accessibility tree', () => {
    const { container } = renderEdge({}, { onContextMenu: vi.fn() });
    const hitTarget = container.querySelector('path.cursor-pointer');

    expect(hitTarget).not.toBeNull();
    expect(hitTarget).not.toHaveAttribute('role', 'button');
    expect(hitTarget).toHaveAttribute('tabindex', '-1');
    expect(hitTarget).toHaveAttribute('aria-label', 'Link edge-1');
  });

  it('renders the transparent hit path above every painted edge path', () => {
    const { container } = renderEdge({ selected: true });
    const paths = [...container.querySelectorAll('path')];
    const hitTarget = container.querySelector('path.cursor-pointer');

    expect(hitTarget).not.toBeNull();
    expect(paths.at(-1)).toBe(hitTarget);
  });

  it('preserves the existing edge click below the four-pixel route-drag threshold', () => {
    const onClick = vi.fn();
    const onRouteCommit = vi.fn();
    const { container } = renderEdge(
      { selected: true },
      { routeEditable: true, onRouteCommit },
      onClick,
    );
    const hitTarget = container.querySelector('path.cursor-pointer') as SVGPathElement;

    act(() => {
      fireEvent.pointerDown(hitTarget, { pointerId: 4, clientX: 150, clientY: 30 });
      fireEvent.pointerMove(hitTarget, { pointerId: 4, clientX: 153.9, clientY: 30 });
      fireEvent.pointerUp(hitTarget, { pointerId: 4, clientX: 153.9, clientY: 30 });
      fireEvent.click(hitTarget);
    });

    expect(onClick).toHaveBeenCalledTimes(1);
    expect(onRouteCommit).not.toHaveBeenCalled();
    expect(flowState.screenToFlowPosition).not.toHaveBeenCalled();
    expect(screen.queryByRole('button', { name: /Move waypoint/ })).not.toBeInTheDocument();
  });

  it('clears a pending press that leaves the edge before the drag threshold', () => {
    const onRouteCommit = vi.fn();
    const { container } = renderEdge({ selected: true }, { routeEditable: true, onRouteCommit });
    const hitTarget = container.querySelector('path.cursor-pointer') as SVGPathElement;
    mockPointerCapture(hitTarget);

    act(() => {
      fireEvent.pointerDown(hitTarget, { pointerId: 31, clientX: 150, clientY: 30 });
      fireEvent.pointerLeave(hitTarget, { pointerId: 31, clientX: 152, clientY: 30 });
      fireEvent.pointerDown(hitTarget, { pointerId: 31, clientX: 200, clientY: 57 });
      fireEvent.pointerMove(hitTarget, { pointerId: 31, clientX: 204, clientY: 57 });
    });

    expect(flowState.screenToFlowPosition).toHaveBeenNthCalledWith(
      1,
      { x: 200, y: 57 },
      { snapToGrid: false },
    );
    expect(flowState.screenToFlowPosition).toHaveBeenNthCalledWith(
      2,
      { x: 204, y: 57 },
      { snapToGrid: false },
    );

    act(() => {
      fireEvent.pointerUp(hitTarget, { pointerId: 31, clientX: 204, clientY: 57 });
    });
    expect(onRouteCommit).toHaveBeenCalledOnce();
  });

  it('inserts, selects, and drags one waypoint when movement reaches four pixels', () => {
    const onRouteCommit = vi.fn();
    flowState.screenToFlowPosition.mockImplementation(({ x, y }) => ({ x: x - 10, y: y + 5 }));
    const { container } = renderEdge({ selected: true }, { routeEditable: true, onRouteCommit });
    const hitTarget = container.querySelector('path.cursor-pointer') as SVGPathElement;
    const capture = mockPointerCapture(hitTarget);

    act(() => {
      fireEvent.pointerDown(hitTarget, { pointerId: 11, clientX: 150, clientY: 30 });
      fireEvent.pointerMove(hitTarget, { pointerId: 11, clientX: 154, clientY: 30 });
    });

    const handle = screen.getByRole('button', {
      name: 'Move waypoint 1 for link edge-1',
    });
    expect(handle).toHaveAttribute('aria-pressed', 'true');
    expect(handle).toHaveStyle({
      transform: 'translate(-50%, -50%) translate(144px, 35px)',
    });
    expect(capture.setPointerCapture).toHaveBeenCalledWith(11);
    expect(onRouteCommit).not.toHaveBeenCalled();
    expect(flowState.screenToFlowPosition).toHaveBeenNthCalledWith(
      1,
      { x: 150, y: 30 },
      { snapToGrid: false },
    );
    expect(flowState.screenToFlowPosition).toHaveBeenNthCalledWith(
      2,
      { x: 154, y: 30 },
      { snapToGrid: false },
    );

    act(() => {
      fireEvent.pointerUp(hitTarget, { pointerId: 11, clientX: 154, clientY: 30 });
    });

    expect(onRouteCommit).toHaveBeenCalledTimes(1);
    expect(onRouteCommit).toHaveBeenCalledWith(
      'edge-1',
      {
        version: 1,
        waypoints: [{ x: 144, y: 35 }],
      },
      MAP_A_EDIT_TOKEN,
    );
    expect(capture.releasePointerCapture).toHaveBeenCalledWith(11);
  });

  it('preserves the next edge click when selection changes after a waypoint drag', async () => {
    const onClick = vi.fn();
    const onRouteCommit = vi.fn();
    const view = render(
      <EdgeFixture
        overrides={{ selected: true }}
        dataOverrides={{ routeEditable: true, onRouteCommit }}
        onClick={onClick}
      />,
    );
    const hitTarget = view.container.querySelector('path.cursor-pointer') as SVGPathElement;
    mockPointerCapture(hitTarget);

    act(() => {
      fireEvent.pointerDown(hitTarget, { pointerId: 21, clientX: 150, clientY: 30 });
      fireEvent.pointerMove(hitTarget, { pointerId: 21, clientX: 154, clientY: 30 });
      fireEvent.pointerUp(hitTarget, { pointerId: 21, clientX: 154, clientY: 30 });
    });
    expect(onRouteCommit).toHaveBeenCalledOnce();

    await act(async () => {
      view.rerender(
        <EdgeFixture
          overrides={{ selected: false }}
          dataOverrides={{ routeEditable: true, onRouteCommit }}
          onClick={onClick}
        />,
      );
    });
    const unselectedHitTarget = view.container.querySelector(
      'path.cursor-pointer',
    ) as SVGPathElement;
    act(() => {
      fireEvent.pointerDown(unselectedHitTarget, {
        pointerId: 22,
        clientX: 150,
        clientY: 30,
      });
      fireEvent.pointerUp(unselectedHitTarget, {
        pointerId: 22,
        clientX: 150,
        clientY: 30,
      });
      fireEvent.click(unselectedHitTarget);
    });

    expect(onClick).toHaveBeenCalledOnce();
  });

  it('abandons a path draft on lost pointer capture and preserves the next edge click', () => {
    const onClick = vi.fn();
    const onRouteCommit = vi.fn();
    const { container } = renderEdge(
      { selected: true },
      { routeEditable: true, onRouteCommit },
      onClick,
    );
    const hitTarget = container.querySelector('path.cursor-pointer') as SVGPathElement;
    const capture = mockPointerCapture(hitTarget);
    const initialPath = screen.getByTestId('edge-1').getAttribute('d');

    act(() => {
      fireEvent.pointerDown(hitTarget, { pointerId: 32, clientX: 150, clientY: 30 });
      fireEvent.pointerMove(hitTarget, { pointerId: 32, clientX: 160, clientY: 40 });
    });
    expect(screen.getByRole('button', { name: /Move waypoint 1/ })).toBeInTheDocument();
    expect(screen.getByTestId('edge-1').getAttribute('d')).not.toBe(initialPath);

    capture.hasPointerCapture.mockReturnValue(false);
    act(() => {
      fireEvent.lostPointerCapture(hitTarget, { pointerId: 32 });
      fireEvent.click(hitTarget);
    });

    expect(onRouteCommit).not.toHaveBeenCalled();
    expect(screen.queryByRole('button', { name: /Move waypoint/ })).not.toBeInTheDocument();
    expect(screen.getByTestId('edge-1').getAttribute('d')).toBe(initialPath);
    expect(onClick).toHaveBeenCalledOnce();
  });

  it.each(['leave', 'cancel'] as const)(
    'abandons an active path draft on pointer %s and preserves the next edge click',
    (interruption) => {
      const onClick = vi.fn();
      const onRouteCommit = vi.fn();
      const { container } = renderEdge(
        { selected: true },
        { routeEditable: true, onRouteCommit },
        onClick,
      );
      const hitTarget = container.querySelector('path.cursor-pointer') as SVGPathElement;
      const capture = mockPointerCapture(hitTarget);

      act(() => {
        fireEvent.pointerDown(hitTarget, { pointerId: 33, clientX: 150, clientY: 30 });
        fireEvent.pointerMove(hitTarget, { pointerId: 33, clientX: 160, clientY: 40 });
        if (interruption === 'leave') {
          fireEvent.pointerLeave(hitTarget, { pointerId: 33, clientX: 160, clientY: 40 });
        } else {
          fireEvent.pointerCancel(hitTarget, { pointerId: 33, clientX: 160, clientY: 40 });
        }
        fireEvent.click(hitTarget);
      });

      expect(onRouteCommit).not.toHaveBeenCalled();
      expect(screen.queryByRole('button', { name: /Move waypoint/ })).not.toBeInTheDocument();
      expect(capture.releasePointerCapture).toHaveBeenCalledWith(33);
      expect(onClick).toHaveBeenCalledOnce();
    },
  );

  it('selects an off-center waypoint press without moving or committing it', () => {
    const onRouteCommit = vi.fn();
    renderEdge(
      { selected: true },
      {
        routeEditable: true,
        onRouteCommit,
        route: { version: 1, waypoints: [{ x: 170, y: 90 }] },
      },
    );
    const initialPath = screen.getByTestId('edge-1').getAttribute('d');
    const handle = screen.getByRole('button', {
      name: 'Move waypoint 1 for link edge-1',
    });
    const capture = mockPointerCapture(handle);

    act(() => {
      fireEvent.pointerDown(handle, { pointerId: 41, clientX: 178, clientY: 98 });
      fireEvent.pointerUp(handle, { pointerId: 41, clientX: 178, clientY: 98 });
    });

    expect(onRouteCommit).not.toHaveBeenCalled();
    expect(screen.getByTestId('edge-1').getAttribute('d')).toBe(initialPath);
    expect(handle).toHaveStyle({
      transform: 'translate(-50%, -50%) translate(170px, 90px)',
    });
    expect(capture.releasePointerCapture).toHaveBeenCalledWith(41);
  });

  it('preserves the waypoint grab offset when a handle drag crosses the threshold', () => {
    const frames = installAnimationFrameQueue();
    const onRouteCommit = vi.fn();
    renderEdge(
      { selected: true },
      {
        routeEditable: true,
        onRouteCommit,
        route: { version: 1, waypoints: [{ x: 170, y: 90 }] },
      },
    );
    const handle = screen.getByRole('button', {
      name: 'Move waypoint 1 for link edge-1',
    });
    mockPointerCapture(handle);

    act(() => {
      fireEvent.pointerDown(handle, { pointerId: 42, clientX: 178, clientY: 98 });
      fireEvent.pointerMove(handle, { pointerId: 42, clientX: 188, clientY: 108 });
    });
    frames.flush();

    expect(handle).toHaveStyle({
      transform: 'translate(-50%, -50%) translate(180px, 100px)',
    });

    act(() => {
      fireEvent.pointerUp(handle, { pointerId: 42, clientX: 188, clientY: 108 });
    });
    expect(onRouteCommit).toHaveBeenCalledWith(
      'edge-1',
      {
        version: 1,
        waypoints: [{ x: 180, y: 100 }],
      },
      MAP_A_EDIT_TOKEN,
    );
    expect(flowState.screenToFlowPosition.mock.calls).not.toHaveLength(0);
    for (const call of flowState.screenToFlowPosition.mock.calls) {
      expect(call[1]).toEqual({ snapToGrid: false });
    }
  });

  it('coalesces existing-handle movement into a local path and commits once on pointer-up', () => {
    const frames = installAnimationFrameQueue();
    const onRouteCommit = vi.fn();
    renderEdge(
      { selected: true },
      {
        routeEditable: true,
        onRouteCommit,
        route: { version: 1, waypoints: [{ x: 170, y: 90 }] },
      },
    );
    const initialPath = screen.getByTestId('edge-1').getAttribute('d');
    const handle = screen.getByRole('button', {
      name: 'Move waypoint 1 for link edge-1',
    });
    const capture = mockPointerCapture(handle);
    const labelSnapshot = getLinkLabelSnapshot();

    act(() => {
      fireEvent.pointerDown(handle, { pointerId: 12, clientX: 170, clientY: 90 });
      fireEvent.pointerMove(handle, { pointerId: 12, clientX: 180, clientY: 100 });
      fireEvent.pointerMove(handle, { pointerId: 12, clientX: 190, clientY: 115 });
    });

    expect(requestAnimationFrame).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('edge-1').getAttribute('d')).toBe(initialPath);
    frames.flush();
    expect(screen.getByTestId('edge-1').getAttribute('d')).not.toBe(initialPath);
    expect(handle).toHaveStyle({
      transform: 'translate(-50%, -50%) translate(190px, 115px)',
    });
    expect(onRouteCommit).not.toHaveBeenCalled();
    expect(getLinkLabelSnapshot()).toBe(labelSnapshot);

    act(() => {
      fireEvent.pointerUp(handle, { pointerId: 12, clientX: 190, clientY: 115 });
    });

    expect(onRouteCommit).toHaveBeenCalledTimes(1);
    expect(onRouteCommit).toHaveBeenCalledWith(
      'edge-1',
      {
        version: 1,
        waypoints: [{ x: 190, y: 115 }],
      },
      MAP_A_EDIT_TOKEN,
    );
    expect(capture.setPointerCapture).toHaveBeenCalledWith(12);
    expect(capture.releasePointerCapture).toHaveBeenCalledWith(12);
  });

  it.each(['lost capture', 'cancel'] as const)(
    'abandons an existing waypoint draft on pointer %s without committing',
    (interruption) => {
      const frames = installAnimationFrameQueue();
      const onRouteCommit = vi.fn();
      renderEdge(
        { selected: true },
        {
          routeEditable: true,
          onRouteCommit,
          route: { version: 1, waypoints: [{ x: 170, y: 90 }] },
        },
      );
      const initialPath = screen.getByTestId('edge-1').getAttribute('d');
      const handle = screen.getByRole('button', {
        name: 'Move waypoint 1 for link edge-1',
      });
      const capture = mockPointerCapture(handle);

      act(() => {
        fireEvent.pointerDown(handle, { pointerId: 34, clientX: 170, clientY: 90 });
        fireEvent.pointerMove(handle, { pointerId: 34, clientX: 190, clientY: 110 });
      });
      frames.flush();
      expect(handle).toHaveStyle({
        transform: 'translate(-50%, -50%) translate(190px, 110px)',
      });

      if (interruption === 'lost capture') {
        capture.hasPointerCapture.mockReturnValue(false);
      }
      act(() => {
        if (interruption === 'lost capture') {
          fireEvent.lostPointerCapture(handle, { pointerId: 34 });
        } else {
          fireEvent.pointerCancel(handle, { pointerId: 34, clientX: 190, clientY: 110 });
        }
      });

      expect(onRouteCommit).not.toHaveBeenCalled();
      expect(screen.getByTestId('edge-1').getAttribute('d')).toBe(initialPath);
      expect(screen.getByRole('button', { name: /Move waypoint 1/ })).toHaveStyle({
        transform: 'translate(-50%, -50%) translate(170px, 90px)',
      });
    },
  );

  it('double-clicks a selected editable path to insert and commit a stationary waypoint', () => {
    const onRouteCommit = vi.fn();
    const { container } = renderEdge({ selected: true }, { routeEditable: true, onRouteCommit });
    const hitTarget = container.querySelector('path.cursor-pointer') as SVGPathElement;

    act(() => {
      fireEvent.doubleClick(hitTarget, { clientX: 200, clientY: 57 });
    });

    expect(onRouteCommit).toHaveBeenCalledTimes(1);
    const [edgeId, route] = onRouteCommit.mock.calls[0] as [
      string,
      { waypoints: { x: number; y: number }[] },
    ];
    expect(edgeId).toBe('edge-1');
    expect(route.waypoints).toHaveLength(1);
    expect(route.waypoints[0]?.x).toBeCloseTo(200, 3);
    expect(route.waypoints[0]?.y).toBeCloseTo(57, 3);
    expect(flowState.screenToFlowPosition).toHaveBeenCalledWith(
      { x: 200, y: 57 },
      { snapToGrid: false },
    );
  });

  it('cancels a stale keyboard commit when double-click immediately commits the combined route', () => {
    vi.useFakeTimers();
    const onRouteCommit = vi.fn();
    const { container } = renderEdge(
      { selected: true },
      {
        routeEditable: true,
        onRouteCommit,
        route: { version: 1, waypoints: [{ x: 170, y: 90 }] },
      },
    );
    const handle = screen.getByRole('button', {
      name: 'Move waypoint 1 for link edge-1',
    });
    const hitTarget = container.querySelector('path.cursor-pointer') as SVGPathElement;

    act(() => {
      fireEvent.keyDown(handle, { key: 'ArrowRight' });
    });
    expect(onRouteCommit).not.toHaveBeenCalled();

    act(() => {
      fireEvent.doubleClick(hitTarget, { clientX: 200, clientY: 57 });
    });
    expect(onRouteCommit).toHaveBeenCalledOnce();
    expect(onRouteCommit.mock.calls[0]?.[1]).toMatchObject({
      version: 1,
      waypoints: expect.arrayContaining([{ x: 171, y: 90 }]),
    });

    act(() => {
      vi.advanceTimersByTime(180);
    });
    expect(onRouteCommit).toHaveBeenCalledOnce();
  });

  it('discards a pending keyboard draft when route ownership changes from map A to map B', () => {
    vi.useFakeTimers();
    const onRouteCommit = vi.fn();
    const route = { version: 1 as const, waypoints: [{ x: 170, y: 90 }] };
    const { rerender } = renderEdge(
      { selected: true },
      { routeEditable: true, route, routeEditToken: MAP_A_EDIT_TOKEN, onRouteCommit },
    );
    const handle = screen.getByRole('button', { name: 'Move waypoint 1 for link edge-1' });

    act(() => {
      fireEvent.keyDown(handle, { key: 'ArrowRight' });
    });
    expect(handle).toHaveStyle({
      transform: 'translate(-50%, -50%) translate(171px, 90px)',
    });

    rerender(
      <EdgeFixture
        overrides={{ selected: true }}
        dataOverrides={{
          routeEditable: true,
          route,
          routeEditToken: MAP_B_EDIT_TOKEN,
          onRouteCommit,
        }}
      />,
    );
    act(() => {
      vi.advanceTimersByTime(180);
    });

    expect(onRouteCommit).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: /Move waypoint 1/ })).toHaveStyle({
      transform: 'translate(-50%, -50%) translate(170px, 90px)',
    });
  });

  it('does not revive an old map A keyboard edit after switching through B to a new A owner', () => {
    vi.useFakeTimers();
    const onRouteCommit = vi.fn();
    const route = { version: 1 as const, waypoints: [{ x: 170, y: 90 }] };
    const { rerender } = renderEdge(
      { selected: true },
      { routeEditable: true, route, routeEditToken: MAP_A_EDIT_TOKEN, onRouteCommit },
    );

    act(() => {
      fireEvent.keyDown(screen.getByRole('button', { name: /Move waypoint 1/ }), {
        key: 'ArrowRight',
      });
    });
    rerender(
      <EdgeFixture
        overrides={{ selected: true }}
        dataOverrides={{
          routeEditable: true,
          route,
          routeEditToken: MAP_B_EDIT_TOKEN,
          onRouteCommit,
        }}
      />,
    );
    rerender(
      <EdgeFixture
        overrides={{ selected: true }}
        dataOverrides={{
          routeEditable: true,
          route,
          routeEditToken: MAP_A_REVISIT_EDIT_TOKEN,
          onRouteCommit,
        }}
      />,
    );
    act(() => {
      vi.advanceTimersByTime(180);
    });

    expect(onRouteCommit).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: /Move waypoint 1/ })).toHaveStyle({
      transform: 'translate(-50%, -50%) translate(170px, 90px)',
    });
  });

  it('keeps reset automatic authoritative over an older pending keyboard edit', () => {
    vi.useFakeTimers();
    const onRouteCommit = vi.fn();
    const route = { version: 1 as const, waypoints: [{ x: 170, y: 90 }] };
    const resetToken = { owner: MAP_A_OWNER, actionEpoch: 1 } as const;
    const { rerender } = renderEdge(
      { selected: true },
      { routeEditable: true, route, routeEditToken: MAP_A_EDIT_TOKEN, onRouteCommit },
    );
    const manualPath = screen.getByTestId('edge-1').getAttribute('d');

    act(() => {
      fireEvent.keyDown(screen.getByRole('button', { name: /Move waypoint 1/ }), {
        key: 'ArrowRight',
      });
      onRouteCommit('edge-1', null, resetToken);
    });
    rerender(
      <EdgeFixture
        overrides={{ selected: true }}
        dataOverrides={{ routeEditable: true, routeEditToken: resetToken, onRouteCommit }}
      />,
    );
    act(() => {
      vi.advanceTimersByTime(180);
    });

    expect(onRouteCommit).toHaveBeenCalledOnce();
    expect(onRouteCommit).toHaveBeenCalledWith('edge-1', null, resetToken);
    expect(screen.queryByRole('button', { name: /Move waypoint/ })).not.toBeInTheDocument();
    expect(screen.getByTestId('edge-1')).not.toHaveAttribute('d', manualPath);
  });

  it('allows a newer keyboard edit after an older action token is invalidated', () => {
    vi.useFakeTimers();
    const onRouteCommit = vi.fn();
    const route = { version: 1 as const, waypoints: [{ x: 170, y: 90 }] };
    const newerToken = { owner: MAP_A_OWNER, actionEpoch: 1 } as const;
    const { rerender } = renderEdge(
      { selected: true },
      { routeEditable: true, route, routeEditToken: MAP_A_EDIT_TOKEN, onRouteCommit },
    );

    act(() => {
      fireEvent.keyDown(screen.getByRole('button', { name: /Move waypoint 1/ }), {
        key: 'ArrowRight',
      });
    });
    rerender(
      <EdgeFixture
        overrides={{ selected: true }}
        dataOverrides={{
          routeEditable: true,
          route,
          routeEditToken: newerToken,
          onRouteCommit,
        }}
      />,
    );
    act(() => {
      fireEvent.keyDown(screen.getByRole('button', { name: /Move waypoint 1/ }), {
        key: 'ArrowDown',
      });
      vi.advanceTimersByTime(180);
    });

    expect(onRouteCommit).toHaveBeenCalledOnce();
    expect(onRouteCommit).toHaveBeenCalledWith(
      'edge-1',
      { version: 1, waypoints: [{ x: 170, y: 91 }] },
      newerToken,
    );
  });

  it('commits automatic routing after deleting the final waypoint', () => {
    vi.useFakeTimers();
    const onRouteCommit = vi.fn();
    renderEdge(
      { selected: true },
      {
        routeEditable: true,
        onRouteCommit,
        route: { version: 1, waypoints: [{ x: 170, y: 90 }] },
      },
    );
    const handle = screen.getByRole('button', {
      name: 'Move waypoint 1 for link edge-1',
    });

    act(() => {
      fireEvent.keyDown(handle, { key: 'Delete' });
      vi.advanceTimersByTime(179);
    });
    expect(onRouteCommit).not.toHaveBeenCalled();

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(onRouteCommit).toHaveBeenCalledOnce();
    expect(onRouteCommit).toHaveBeenCalledWith('edge-1', null, MAP_A_EDIT_TOKEN);
  });

  it('moves focus to the stable edge target after deleting the final waypoint', () => {
    vi.useFakeTimers();
    const { container } = renderEdge(
      { selected: true },
      {
        routeEditable: true,
        onRouteCommit: vi.fn(),
        route: { version: 1, waypoints: [{ x: 170, y: 90 }] },
      },
    );
    const handle = screen.getByRole('button', {
      name: 'Move waypoint 1 for link edge-1',
    });
    const hitTarget = container.querySelector('path.cursor-pointer');
    expect(hitTarget).not.toBeNull();

    act(() => {
      handle.focus();
      fireEvent.keyDown(handle, { key: 'Delete' });
    });

    expect(hitTarget).toHaveFocus();
    expect(screen.queryByRole('button', { name: /Move waypoint/ })).not.toBeInTheDocument();
  });

  it('hides waypoint controls unless the edge is selected, enabled, and persistable', () => {
    const route = { version: 1, waypoints: [{ x: 170, y: 90 }] };
    const unselected = renderEdge(
      { selected: false },
      { routeEditable: true, route, onRouteCommit: vi.fn() },
    );
    expect(screen.queryByRole('button', { name: /Move waypoint/ })).not.toBeInTheDocument();
    unselected.unmount();

    renderEdge({ selected: true }, { routeEditable: false, route, onRouteCommit: vi.fn() });
    expect(screen.queryByRole('button', { name: /Move waypoint/ })).not.toBeInTheDocument();

    renderEdge({ selected: true }, { routeEditable: true, route });
    expect(screen.queryByRole('button', { name: /Move waypoint/ })).not.toBeInTheDocument();
  });

  it('uses the historical XYFlow Bezier for an unedited non-self link', () => {
    renderEdge();

    expect(flowState.getBezierPath).toHaveBeenCalledWith({
      sourceX: 0,
      sourceY: 0,
      sourcePosition: 'right',
      targetX: 100,
      targetY: 100,
      targetPosition: 'left',
    });
    expect(screen.getByTestId('edge-1')).toHaveAttribute('d', 'M0 0 C0 0 10 10 10 10');
  });

  it('uses waypoint geometry only after a route is present', () => {
    renderEdge(
      { selected: true },
      {
        routeEditable: true,
        onRouteCommit: vi.fn(),
        route: { version: 1, waypoints: [{ x: 210, y: 125 }] },
      },
    );

    expect(screen.getByTestId('edge-1')).not.toHaveAttribute('d', 'M0 0 C0 0 10 10 10 10');
  });

  it('selects and edits automatic and manual self-link routes through shared controls', () => {
    vi.useFakeTimers();
    const onRouteCommit = vi.fn();
    const selfLinkData = {
      link: { source_device_id: 'dev-1', target_device_id: 'dev-1' },
      routeEditable: true,
      routeEditToken: MAP_A_EDIT_TOKEN,
      onRouteCommit,
    };
    const { container, rerender } = renderEdge(
      {
        selected: true,
        source: 'dev-1',
        target: 'dev-1',
        sourceX: 100,
        sourceY: 20,
        targetX: 0,
        targetY: 20,
      },
      selfLinkData,
    );
    const automaticPath = screen.getByTestId('edge-1').getAttribute('d');
    const hitTarget = container.querySelector('path.cursor-pointer') as SVGPathElement;
    expect(screen.queryByRole('button', { name: /Move waypoint/ })).not.toBeInTheDocument();

    act(() => {
      fireEvent.doubleClick(hitTarget, { clientX: 180, clientY: -40 });
    });
    expect(onRouteCommit).toHaveBeenCalledOnce();
    const manualRoute = onRouteCommit.mock.calls[0]?.[1] as {
      version: 1;
      waypoints: Array<{ x: number; y: number }>;
    };
    expect(manualRoute.waypoints).toEqual([{ x: 180, y: -40 }]);
    expect(onRouteCommit.mock.calls[0]?.[2]).toBe(MAP_A_EDIT_TOKEN);

    rerender(
      <EdgeFixture
        overrides={{
          selected: true,
          source: 'dev-1',
          target: 'dev-1',
          sourceX: 100,
          sourceY: 20,
          targetX: 0,
          targetY: 20,
        }}
        dataOverrides={{ ...selfLinkData, route: manualRoute }}
      />,
    );
    const manualPath = screen.getByTestId('edge-1').getAttribute('d');
    expect(manualPath).not.toBe(automaticPath);
    const waypoint = screen.getByRole('button', {
      name: 'Move waypoint 1 for link edge-1',
    });
    expect(waypoint).toHaveStyle({
      transform: 'translate(-50%, -50%) translate(180px, -40px)',
    });

    onRouteCommit.mockClear();
    act(() => {
      fireEvent.keyDown(waypoint, { key: 'ArrowDown' });
      vi.advanceTimersByTime(180);
    });
    expect(onRouteCommit).toHaveBeenCalledWith(
      'edge-1',
      { version: 1, waypoints: [{ x: 180, y: -39 }] },
      MAP_A_EDIT_TOKEN,
    );
  });

  it('recomputes manual-route anchors when an endpoint moves without moving waypoints', () => {
    renderEdge(
      { selected: true },
      {
        routeEditable: true,
        onRouteCommit: vi.fn(),
        route: { version: 1, waypoints: [{ x: 210, y: 125 }] },
      },
    );
    const firstPath = screen.getByTestId('edge-1').getAttribute('d');
    const handle = screen.getByRole('button', {
      name: 'Move waypoint 1 for link edge-1',
    });
    expect(handle).toHaveStyle({
      transform: 'translate(-50%, -50%) translate(210px, 125px)',
    });

    updateInternalNode('dev-2', mockInternalNode('dev-2', 460, 140));

    expect(screen.getByTestId('edge-1').getAttribute('d')).not.toBe(firstPath);
    expect(handle).toHaveStyle({
      transform: 'translate(-50%, -50%) translate(210px, 125px)',
    });
  });

  it('does not add parallel-lane curvature to automatic links', () => {
    const base = renderEdge({ id: 'edge-base' }, { parallelIndex: 0 });
    const basePath = base.getByTestId('edge-base').getAttribute('d');
    base.unmount();

    const parallel = renderEdge({ id: 'edge-parallel' }, { parallelIndex: 5 });
    const parallelPath = parallel.getByTestId('edge-parallel').getAttribute('d');

    expect(basePath).toBe('M0 0 C0 0 10 10 10 10');
    expect(parallelPath).toBe(basePath);
  });

  it('keeps the existing self-loop geometry and context menu behavior', () => {
    const onContextMenu = vi.fn();
    const { container } = renderEdge(
      {
        id: 'edge-loop',
        source: 'dev-1',
        target: 'dev-1',
        sourceX: 236,
        sourceY: 120,
        targetX: 76,
        targetY: 120,
      },
      { onContextMenu },
    );

    const path = screen.getByTestId('edge-loop').getAttribute('d');
    expect(path).toMatch(/^M 236,120 C /);
    expect(path).not.toContain(' L ');
    fireEvent.contextMenu(container.querySelector('path.cursor-pointer') as SVGPathElement);
    expect(onContextMenu).toHaveBeenCalledWith(expect.anything(), 'edge-loop');
  });

  it('keeps warning mismatches amber instead of green', () => {
    renderEdge(
      { id: 'edge-2' },
      {
        bandwidthLabel: '100 Mbps',
        speedLabel: 'SPD 1 Gbps',
        negotiationState: 'mismatch',
        speedMismatch: true,
      },
    );

    expect(screen.getByTestId('edge-2-badge-rate-warning')).toHaveTextContent('!');
    expect(screen.getByTestId('edge-2')).toHaveStyle({
      stroke: 'var(--color-edge-warning)',
      strokeOpacity: '0.96',
    });
  });

  it('keeps critical operational links prominent without adding a halo layer', () => {
    renderEdge({ id: 'edge-critical' }, { alertStatus: 'down' });

    expect(screen.getByTestId('edge-critical')).toHaveStyle({
      stroke: 'var(--color-edge-critical)',
      strokeOpacity: '0.96',
    });
    expect(screen.queryByTestId('edge-critical-halo')).not.toBeInTheDocument();
  });

  it('does not hide base telemetry when an edge is visually muted', () => {
    renderEdge(
      { id: 'edge-3' },
      {
        emphasis: 'muted',
        throughputLabel: 'TX: 500M / RX: 300M',
        negotiationState: 'partial',
      },
    );

    expect(screen.getByText('1 Gbps')).toBeInTheDocument();
    expect(screen.getByText('TX: 500M / RX: 300M')).toBeInTheDocument();
  });

  it('renders virtual-to-physical up rate badges with the up tone', () => {
    renderEdge(
      { id: 'edge-4' },
      {
        sourceIsVirtual: true,
        targetIsVirtual: false,
        negotiationState: 'not_applicable',
        targetIfStatus: 'up',
      },
    );

    expect(screen.getByTestId('edge-4-badge-rate')).toHaveClass('border-status-up/35');
  });

  it('renders thicker active strokes while keeping TX/RX telemetry visible on the edge', () => {
    renderEdge({ id: 'edge-thick', selected: true }, { throughputLabel: 'TX: 500M / RX: 300M' });

    expect(screen.getByText('1 Gbps')).toBeInTheDocument();
    expect(screen.getByText('TX: 500M / RX: 300M')).toBeInTheDocument();
    expect(screen.getByTestId('edge-thick')).toHaveStyle({ strokeWidth: '10.75' });
  });

  it('uses the canvas readability scale variable for zoom-resilient telemetry badge pills', () => {
    renderEdge({ id: 'edge-readable' }, { throughputLabel: 'TX: 500M / RX: 300M' });

    expect(screen.getByTestId('edge-readable-badge-stack').style.transform).toContain(
      'scale(var(--theia-link-badge-readability-scale, 1))',
    );

    for (const badgeKey of ['rate', 'throughput']) {
      expect(screen.getByTestId(`edge-readable-badge-${badgeKey}`)).toHaveClass(
        'min-h-7',
        'px-2.5',
        'py-1.5',
        'text-[11px]',
        'leading-none',
      );
    }
  });

  it('keeps telemetry badges visible during canvas interaction without paint-heavy badge chrome', () => {
    renderEdge(
      { id: 'edge-interactive' },
      { interactionMode: 'interactive', throughputLabel: 'TX: 500M / RX: 300M' },
    );

    expect(screen.getByTestId('edge-interactive-badge-stack')).toHaveClass(
      'topology-render-contained',
      'transition-none',
    );
    expect(screen.getByText('1 Gbps')).toBeInTheDocument();
    expect(screen.getByText('TX: 500M / RX: 300M')).toBeInTheDocument();
    expect(screen.getByTestId('edge-interactive-badge-rate')).not.toHaveClass('shadow-pill');
    expect(screen.getByTestId('edge-interactive')).toHaveStyle({ transition: 'none' });
  });

  it('passes parallelIndex into computeLinkBadgeAnchor so parallel automatic links do not overlap', () => {
    const proto = SVGElement.prototype as unknown as {
      getTotalLength?: () => number;
      getPointAtLength?: (length: number) => { x: number; y: number };
    };
    const originalGetTotalLength = proto.getTotalLength;
    const originalGetPointAtLength = proto.getPointAtLength;
    proto.getTotalLength = () => 240;
    proto.getPointAtLength = (length: number) => ({ x: length, y: 120 });

    try {
      render(
        <>
          <svg>
            <LinkEdge
              {...({
                id: 'edge-p0',
                source: 'dev-1',
                target: 'dev-2',
                sourceX: 0,
                sourceY: 0,
                targetX: 240,
                targetY: 0,
                sourcePosition: 'right',
                targetPosition: 'left',
                selected: false,
                data: {
                  bandwidthLabel: '1 Gbps',
                  parallelIndex: 0,
                  sourceDeviceStatus: 'up',
                  targetDeviceStatus: 'up',
                },
              } as never)}
            />
            <LinkEdge
              {...({
                id: 'edge-p1',
                source: 'dev-1',
                target: 'dev-2',
                sourceX: 0,
                sourceY: 0,
                targetX: 240,
                targetY: 0,
                sourcePosition: 'right',
                targetPosition: 'left',
                selected: false,
                data: {
                  bandwidthLabel: '1 Gbps',
                  parallelIndex: 1,
                  sourceDeviceStatus: 'up',
                  targetDeviceStatus: 'up',
                },
              } as never)}
            />
          </svg>
          <LinkLabelLayer />
        </>,
      );

      const p0Transform = screen.getByTestId('edge-p0-badge-stack').style.transform;
      const p1Transform = screen.getByTestId('edge-p1-badge-stack').style.transform;
      expect(p0Transform).toContain('translate(120px, 120px)');
      expect(p1Transform).not.toBe(p0Transform);
    } finally {
      if (originalGetTotalLength === undefined) {
        delete proto.getTotalLength;
      } else {
        proto.getTotalLength = originalGetTotalLength;
      }
      if (originalGetPointAtLength === undefined) {
        delete proto.getPointAtLength;
      } else {
        proto.getPointAtLength = originalGetPointAtLength;
      }
    }
  });

  it('skips SVG path badge measurement while editing a route', () => {
    const getTotalLength = vi.fn(() => 240);
    const proto = SVGElement.prototype as unknown as {
      getTotalLength?: () => number;
      getPointAtLength?: (length: number) => { x: number; y: number };
    };
    const originalGetTotalLength = proto.getTotalLength;
    const originalGetPointAtLength = proto.getPointAtLength;
    proto.getTotalLength = getTotalLength;
    proto.getPointAtLength = (length: number) => ({ x: length, y: 120 });

    try {
      const frames = installAnimationFrameQueue();
      renderEdge(
        { selected: true },
        {
          routeEditable: true,
          onRouteCommit: vi.fn(),
          route: { version: 1, waypoints: [{ x: 170, y: 90 }] },
        },
      );
      const handle = screen.getByRole('button', { name: 'Move waypoint 1 for link edge-1' });
      mockPointerCapture(handle);

      act(() => {
        fireEvent.pointerDown(handle, { pointerId: 50, clientX: 170, clientY: 90 });
        fireEvent.pointerMove(handle, { pointerId: 50, clientX: 190, clientY: 110 });
      });
      frames.flush();

      expect(getTotalLength).not.toHaveBeenCalled();
    } finally {
      if (originalGetTotalLength === undefined) {
        delete proto.getTotalLength;
      } else {
        proto.getTotalLength = originalGetTotalLength;
      }
      if (originalGetPointAtLength === undefined) {
        delete proto.getPointAtLength;
      } else {
        proto.getPointAtLength = originalGetPointAtLength;
      }
    }
  });

  it('ignores endpoint node telemetry updates without re-rendering automatic or manual routes', async () => {
    const autoView = renderEdge();
    expect(flowState.getBezierPath).toHaveBeenCalledTimes(1);
    const autoRendersBefore = flowState.baseEdgeRender.mock.calls.length;

    // Non-geometric node updates on automatic route must not trigger LinkEdge re-renders.
    updateInternalNode(
      'dev-1',
      mockInternalNode('dev-1', 0, 0, 100, 60, {
        runtime: { metrics: { cpu_percent: 88, uptime_secs: 9999 } },
        editMode: true,
        highlighted: true,
      }),
    );
    expect(flowState.baseEdgeRender.mock.calls.length).toBe(autoRendersBefore);
    expect(flowState.getBezierPath).toHaveBeenCalledTimes(1);

    await act(async () => {
      autoView.unmount();
    });

    // Manual route must also ignore telemetry/metadata updates while keeping geometry reactive.
    const manualView = render(
      <EdgeFixture
        overrides={{ id: 'edge-manual', selected: false }}
        dataOverrides={{
          route: { version: 1, waypoints: [{ x: 170, y: 90 }] },
        }}
      />,
    );
    const pathBefore = manualView.getByTestId('edge-manual').getAttribute('d');
    const manualRendersBefore = flowState.baseEdgeRender.mock.calls.length;
    const callsBefore = flowState.getBezierPath.mock.calls.length;

    updateInternalNode(
      'dev-2',
      mockInternalNode('dev-2', 300, 0, 100, 60, {
        runtime: { metrics: { cpu_percent: 91, uptime_secs: 12345 } },
        selected: true,
        highlighted: true,
      }),
    );
    expect(flowState.baseEdgeRender.mock.calls.length).toBe(manualRendersBefore);
    expect(manualView.getByTestId('edge-manual').getAttribute('d')).toBe(pathBefore);
    // Automatic getBezierPath is skipped completely for manual routes.
    expect(flowState.getBezierPath.mock.calls.length).toBe(callsBefore);
  });

  it.each(['editModeExit', 'deselect'] as const)(
    'cancels a pending keyboard route commit when %s disables route editing within 180ms',
    async (exitReason) => {
      vi.useFakeTimers();
      const onRouteCommit = vi.fn();
      const route = { version: 1 as const, waypoints: [{ x: 170, y: 90 }] };
      const { rerender } = renderEdge(
        { selected: true },
        { routeEditable: true, route, routeEditToken: MAP_A_EDIT_TOKEN, onRouteCommit },
      );

      act(() => {
        fireEvent.keyDown(screen.getByRole('button', { name: 'Move waypoint 1 for link edge-1' }), {
          key: 'ArrowRight',
        });
      });

      await act(async () => {
        rerender(
          <EdgeFixture
            overrides={{ selected: exitReason !== 'deselect' }}
            dataOverrides={{
              routeEditable: exitReason !== 'editModeExit',
              route,
              routeEditToken: MAP_A_EDIT_TOKEN,
              onRouteCommit,
            }}
          />,
        );
      });

      act(() => {
        vi.advanceTimersByTime(180);
      });

      expect(onRouteCommit).not.toHaveBeenCalled();
    },
  );

  it('retains the committed waypoint route visually until async parent route prop reconciles', () => {
    const frames = installAnimationFrameQueue();
    const onRouteCommit = vi.fn();
    const initialRoute = { version: 1 as const, waypoints: [{ x: 170, y: 90 }] };
    const { rerender } = renderEdge(
      { selected: true },
      { routeEditable: true, onRouteCommit, route: initialRoute },
    );
    const initialPath = screen.getByTestId('edge-1').getAttribute('d');
    const handle = screen.getByRole('button', { name: 'Move waypoint 1 for link edge-1' });
    mockPointerCapture(handle);

    act(() => {
      fireEvent.pointerDown(handle, { pointerId: 61, clientX: 170, clientY: 90 });
      fireEvent.pointerMove(handle, { pointerId: 61, clientX: 200, clientY: 120 });
    });
    frames.flush();

    act(() => {
      fireEvent.pointerUp(handle, { pointerId: 61, clientX: 200, clientY: 120 });
    });

    // Parent has not updated data.route yet (async commit), so handle must NOT snap back to (170, 90).
    expect(onRouteCommit).toHaveBeenCalledOnce();
    expect(screen.getByTestId('edge-1').getAttribute('d')).not.toBe(initialPath);
    expect(handle).toHaveStyle({
      transform: 'translate(-50%, -50%) translate(200px, 120px)',
    });

    // Once parent reconciles data.route (e.g. rollback or confirmed route), draft clears cleanly.
    const confirmedRoute = { version: 1 as const, waypoints: [{ x: 205, y: 125 }] };
    rerender(
      <EdgeFixture
        overrides={{ selected: true }}
        dataOverrides={{ routeEditable: true, onRouteCommit, route: confirmedRoute }}
      />,
    );
    expect(handle).toHaveStyle({
      transform: 'translate(-50%, -50%) translate(205px, 125px)',
    });
  });

  it('updates badge tooltip when negotiationTitle changes with unchanged bandwidthLabel and tone', async () => {
    const { rerender } = renderEdge(
      { id: 'edge-title' },
      {
        bandwidthLabel: '1 Gbps',
        negotiationState: 'mismatch',
        speedMismatch: true,
        negotiationTitle: 'Negotiation mismatch: 10 Gbps vs 1 Gbps.',
      },
    );

    expect(screen.getByTestId('edge-title-badge-rate')).toHaveAttribute(
      'title',
      'Negotiation mismatch: 10 Gbps vs 1 Gbps.',
    );

    await act(async () => {
      rerender(
        <EdgeFixture
          overrides={{ id: 'edge-title' }}
          dataOverrides={{
            bandwidthLabel: '1 Gbps',
            negotiationState: 'mismatch',
            speedMismatch: true,
            negotiationTitle: 'Negotiation mismatch: 25 Gbps vs 1 Gbps.',
          }}
        />,
      );
    });

    expect(screen.getByTestId('edge-title-badge-rate')).toHaveAttribute(
      'title',
      'Negotiation mismatch: 25 Gbps vs 1 Gbps.',
    );
  });

  it('updates context menu handler when onContextMenu prop changes', () => {
    const firstHandler = vi.fn();
    const secondHandler = vi.fn();
    const { container, rerender } = renderEdge({ id: 'edge-ctx' }, { onContextMenu: firstHandler });

    rerender(
      <EdgeFixture
        overrides={{ id: 'edge-ctx' }}
        dataOverrides={{ onContextMenu: secondHandler }}
      />,
    );

    fireEvent.contextMenu(container.querySelector('path.cursor-pointer') as SVGPathElement);
    expect(firstHandler).not.toHaveBeenCalled();
    expect(secondHandler).toHaveBeenCalledWith(expect.anything(), 'edge-ctx');
  });
});
