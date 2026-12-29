/**
 * Coordinates canvas selection state for the topology canvas.
 * Keeps canvas lifecycle, projected graph state, and cleanup behavior explicit for callers.
 */
import type { ReactFlowInstance } from '@xyflow/react';
import type { Dispatch, SetStateAction } from 'react';
import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';

import type { DeviceNode } from '../DeviceCard';
import type { LinkEdgeType } from '../LinkEdge';
import { isGhostDeviceNode } from './canvasHelpers';
import type { CanvasPanelContent } from './useCanvasMenus';

/** Returns selected canonical device IDs while excluding projected ghost context nodes. */
export function resolveSelectedRealNodeIds(nodes: DeviceNode[]): Set<string> {
  return new Set(
    nodes.filter((node) => node.selected && !isGhostDeviceNode(node)).map((node) => node.id),
  );
}

/** Inputs needed to bridge React Flow selection state into canvas side panels. */
interface UseCanvasSelectionParams {
  nodes: DeviceNode[];
  editMode: boolean;
  reactFlow: ReactFlowInstance<DeviceNode, LinkEdgeType>;
  setPanelContent: Dispatch<SetStateAction<CanvasPanelContent | null>>;
}

/**
 * Owns canvas selection counts and bulk-edit panel activation.
 * Ghost nodes are non-selectable and excluded from real-device bulk operations.
 */
export function useCanvasSelection({
  nodes,
  editMode,
  reactFlow,
  setPanelContent,
}: UseCanvasSelectionParams): {
  selectedNodeCount: number;
  selectedRealNodeIds: Set<string>;
  setSelectedNodeCount: Dispatch<SetStateAction<number>>;
  handleSelectionChange: (selection: { nodes: DeviceNode[] }) => void;
  openBulkEditPanel: () => void;
} {
  const [selectedNodeCount, setSelectedNodeCount] = useState(0);
  const selectedRealNodeIdsRef = useRef<Set<string>>(new Set());
  const selectedRealNodeIds = useMemo(() => {
    const nextSet = resolveSelectedRealNodeIds(nodes);
    const prevSet = selectedRealNodeIdsRef.current;
    if (prevSet.size === nextSet.size) {
      let equal = true;
      for (const id of nextSet) {
        if (!prevSet.has(id)) {
          equal = false;
          break;
        }
      }
      if (equal) {
        return prevSet;
      }
    }
    return nextSet;
  }, [nodes]);

  useLayoutEffect(() => {
    selectedRealNodeIdsRef.current = selectedRealNodeIds;
  }, [selectedRealNodeIds]);

  const openBulkEditPanel = useCallback(() => {
    if (!editMode) return;
    const selectedNodes = reactFlow
      .getNodes()
      .filter((node) => node.selected && !isGhostDeviceNode(node));
    if (selectedNodes.length > 1) {
      setPanelContent({
        type: 'bulkEdit',
        data: { deviceIds: selectedNodes.map((node) => node.id) },
      });
    }
  }, [editMode, reactFlow, setPanelContent]);

  const handleSelectionChange = useCallback(
    ({ nodes: selectedNodes }: { nodes: DeviceNode[] }) => {
      const selectedRealNodes = selectedNodes.filter((node) => !isGhostDeviceNode(node));
      setSelectedNodeCount(selectedRealNodes.length);
      if (selectedRealNodes.length > 1 && editMode) {
        setPanelContent({
          type: 'bulkEdit',
          data: { deviceIds: selectedRealNodes.map((node) => node.id) },
        });
      }
    },
    [editMode, setPanelContent],
  );

  return {
    selectedNodeCount,
    selectedRealNodeIds,
    setSelectedNodeCount,
    handleSelectionChange,
    openBulkEditPanel,
  };
}
