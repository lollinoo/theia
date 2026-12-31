/**
 * Pure 24-column flat-array layout helpers for the Monitoring Dashboard Builder.
 *
 * Preserves collapsed row children and their relative vertical offsets across
 * react-grid-layout drag/resize compaction while keeping runtime dependencies
 * free of react-grid-layout (type-only import) so View and Canvas modes pay 0 KB.
 */
import type { LayoutItem } from 'react-grid-layout';
import type {
  DashboardPanel,
  DashboardPanelType,
  MonitoringDashboard,
  NativeDashboardExportEnvelope,
} from '../../../../api/monitoringDashboards';

export const GRID_COLS = 24;
export const GRID_ROW_HEIGHT = 32;
export const MAX_PANELS = 100;
export const MAX_PANEL_HEIGHT = 48;
export const PANEL_DRAG_HANDLE_CLASS = 'theia-panel-drag-handle';

export interface GridLayoutCoords {
  i: string;
  x: number;
  y: number;
  w: number;
  h: number;
}

function clamp(value: number, min: number, max: number): number {
  if (!Number.isFinite(value)) {
    return min;
  }
  return Math.min(max, Math.max(min, Math.round(value)));
}

function nextUniqueId(panels: ReadonlyArray<DashboardPanel>, prefix: string): string {
  const existing = new Set(panels.map((panel) => panel.id));
  let counter = 1;
  while (existing.has(`${prefix}-${counter}`)) {
    counter += 1;
  }
  return `${prefix}-${counter}`;
}

function getMaxBottomY(panels: ReadonlyArray<DashboardPanel>): number {
  let maxBottom = 0;
  for (const panel of panels) {
    const bottom =
      Math.max(0, Math.round(panel.grid_pos.y)) + Math.max(1, Math.round(panel.grid_pos.h));
    if (bottom > maxBottom) {
      maxBottom = bottom;
    }
  }
  return maxBottom;
}

function defaultPanelSize(type: DashboardPanelType): { w: number; h: number } {
  switch (type) {
    case 'row':
      return { w: GRID_COLS, h: 1 };
    case 'stat':
    case 'gauge':
      return { w: 6, h: 4 };
    case 'table':
    case 'logs':
      return { w: GRID_COLS, h: 10 };
    default:
      return { w: 12, h: 8 };
  }
}

/**
 * Returns panels currently visible on the builder canvas by omitting child
 * panels belonging to any collapsed row section.
 */
export function getVisiblePanels(panels: ReadonlyArray<DashboardPanel>): DashboardPanel[] {
  const visible: DashboardPanel[] = [];
  let inCollapsedRow = false;

  for (const panel of panels) {
    if (panel.type === 'row') {
      inCollapsedRow = panel.collapsed === true;
      visible.push(panel);
      continue;
    }
    if (!inCollapsedRow) {
      visible.push(panel);
    }
  }

  return visible;
}

/**
 * Converts visible dashboard panels into react-grid-layout v3 LayoutItems.
 * Row headers are pinned full-width (24x1, non-resizable); data panels clamp
 * to the 24-column, max-48-row backend bounds.
 */
export function toGridLayoutItems(panels: ReadonlyArray<DashboardPanel>): LayoutItem[] {
  const visible = getVisiblePanels(panels);
  return visible.map((panel) => {
    if (panel.type === 'row') {
      return {
        i: panel.id,
        x: 0,
        y: Math.max(0, Math.round(panel.grid_pos.y)),
        w: GRID_COLS,
        h: 1,
        minW: GRID_COLS,
        maxW: GRID_COLS,
        minH: 1,
        maxH: 1,
        isResizable: false,
      };
    }

    const w = clamp(panel.grid_pos.w, 1, GRID_COLS);
    const x = clamp(panel.grid_pos.x, 0, GRID_COLS - w);
    const y = Math.max(0, Math.round(panel.grid_pos.y));
    const h = clamp(panel.grid_pos.h, 1, MAX_PANEL_HEIGHT);

    return {
      i: panel.id,
      x,
      y,
      w,
      h,
      minW: 3,
      maxW: GRID_COLS,
      minH: 2,
      maxH: MAX_PANEL_HEIGHT,
      isResizable: true,
    };
  });
}

/**
 * Reconciles a flat `spec.panels` array with updated react-grid-layout coordinates.
 *
 * - Hidden children of collapsed rows are preserved with their relative `offsetY`
 *   from their owning row header.
 * - Visible items are sorted top-to-bottom so dragging a panel across a row
 *   divider naturally re-parents it into that row's section.
 */
export function reconcileGridLayout(
  panels: ReadonlyArray<DashboardPanel>,
  nextLayout: ReadonlyArray<GridLayoutCoords>,
): DashboardPanel[] {
  const hiddenChildrenByRow = new Map<string, Array<{ panel: DashboardPanel; offsetY: number }>>();
  const visiblePanels: DashboardPanel[] = [];

  let activeCollapsedRow: DashboardPanel | null = null;
  for (const panel of panels) {
    if (panel.type === 'row') {
      visiblePanels.push(panel);
      if (panel.collapsed === true) {
        activeCollapsedRow = panel;
        hiddenChildrenByRow.set(panel.id, []);
      } else {
        activeCollapsedRow = null;
      }
      continue;
    }

    if (activeCollapsedRow) {
      const offsetY = Math.max(1, Math.round(panel.grid_pos.y - activeCollapsedRow.grid_pos.y));
      hiddenChildrenByRow.get(activeCollapsedRow.id)?.push({ panel, offsetY });
    } else {
      visiblePanels.push(panel);
    }
  }

  const layoutById = new Map<string, GridLayoutCoords>();
  for (const item of nextLayout) {
    layoutById.set(item.i, item);
  }

  const updatedVisible = visiblePanels.map((panel, index) => {
    const nextItem = layoutById.get(panel.id);
    if (!nextItem) {
      return { panel, index };
    }

    if (panel.type === 'row') {
      return {
        index,
        panel: {
          ...panel,
          grid_pos: {
            x: 0,
            y: Math.max(0, Math.round(nextItem.y)),
            w: GRID_COLS,
            h: 1,
          },
        },
      };
    }

    const w = clamp(nextItem.w, 1, GRID_COLS);
    const x = clamp(nextItem.x, 0, GRID_COLS - w);
    const y = Math.max(0, Math.round(nextItem.y));
    const h = clamp(nextItem.h, 1, MAX_PANEL_HEIGHT);

    return {
      index,
      panel: {
        ...panel,
        grid_pos: { x, y, w, h },
      },
    };
  });

  updatedVisible.sort((a, b) => {
    if (a.panel.grid_pos.y !== b.panel.grid_pos.y) {
      return a.panel.grid_pos.y - b.panel.grid_pos.y;
    }
    const aRowOrder = a.panel.type === 'row' ? 0 : 1;
    const bRowOrder = b.panel.type === 'row' ? 0 : 1;
    if (aRowOrder !== bRowOrder) {
      return aRowOrder - bRowOrder;
    }
    if (a.panel.grid_pos.x !== b.panel.grid_pos.x) {
      return a.panel.grid_pos.x - b.panel.grid_pos.x;
    }
    return a.index - b.index;
  });

  const reconciled: DashboardPanel[] = [];
  let cursor = 0;

  while (cursor < updatedVisible.length) {
    const current = updatedVisible[cursor].panel;

    if (current.type === 'row' && current.collapsed === true) {
      // Collect any contiguous collapsed rows and check whether visible data panels
      // were dragged immediately after them (with no expanded row in between).
      const collapsedGroup: DashboardPanel[] = [];
      while (
        cursor < updatedVisible.length &&
        updatedVisible[cursor].panel.type === 'row' &&
        updatedVisible[cursor].panel.collapsed === true
      ) {
        collapsedGroup.push(updatedVisible[cursor].panel);
        cursor += 1;
      }

      const trailingVisibleData: DashboardPanel[] = [];
      while (cursor < updatedVisible.length && updatedVisible[cursor].panel.type !== 'row') {
        trailingVisibleData.push(updatedVisible[cursor].panel);
        cursor += 1;
      }

      if (trailingVisibleData.length > 0) {
        // Keep visible data panels ahead of the collapsed row(s) so dragging a panel
        // below a collapsed row never silently swallows it into the collapsed section.
        const anchorY = collapsedGroup[0].grid_pos.y;
        const minDataY = Math.min(...trailingVisibleData.map((p) => p.grid_pos.y));
        const shiftDataY = anchorY - minDataY;
        let maxDataBottom = anchorY;

        for (const dataPanel of trailingVisibleData) {
          const nextY = Math.max(0, dataPanel.grid_pos.y + shiftDataY);
          const bottom = nextY + Math.max(1, Math.round(dataPanel.grid_pos.h));
          if (bottom > maxDataBottom) {
            maxDataBottom = bottom;
          }
          reconciled.push({
            ...dataPanel,
            grid_pos: {
              ...dataPanel.grid_pos,
              y: nextY,
            },
          });
        }

        let nextRowY = maxDataBottom;
        for (const collapsedRow of collapsedGroup) {
          const placedRow: DashboardPanel = {
            ...collapsedRow,
            grid_pos: {
              ...collapsedRow.grid_pos,
              y: nextRowY,
            },
          };
          reconciled.push(placedRow);
          const hiddenChildren = hiddenChildrenByRow.get(collapsedRow.id) ?? [];
          for (const { panel: child, offsetY } of hiddenChildren) {
            reconciled.push({
              ...child,
              grid_pos: {
                ...child.grid_pos,
                y: placedRow.grid_pos.y + offsetY,
              },
            });
          }
          nextRowY += 1;
        }
      } else {
        for (const collapsedRow of collapsedGroup) {
          reconciled.push(collapsedRow);
          const hiddenChildren = hiddenChildrenByRow.get(collapsedRow.id) ?? [];
          for (const { panel: child, offsetY } of hiddenChildren) {
            reconciled.push({
              ...child,
              grid_pos: {
                ...child.grid_pos,
                y: collapsedRow.grid_pos.y + offsetY,
              },
            });
          }
        }
      }
      continue;
    }

    reconciled.push(current);
    cursor += 1;
  }

  return reconciled;
}

/**
 * Compares two panel arrays by ordered `(id, x, y, w, h)` tuples so entering
 * Edit Mode or initial RGL mount never falsely marks the draft dirty.
 */
export function hasLayoutChanged(
  prev: ReadonlyArray<DashboardPanel>,
  next: ReadonlyArray<DashboardPanel>,
): boolean {
  if (prev.length !== next.length) {
    return true;
  }
  for (let i = 0; i < prev.length; i += 1) {
    const a = prev[i];
    const b = next[i];
    if (
      a.id !== b.id ||
      a.grid_pos.x !== b.grid_pos.x ||
      a.grid_pos.y !== b.grid_pos.y ||
      a.grid_pos.w !== b.grid_pos.w ||
      a.grid_pos.h !== b.grid_pos.h
    ) {
      return true;
    }
  }
  return false;
}

/**
 * Toggles a row header's `collapsed` state in a flat panel array.
 *
 * - Collapsing preserves child relative offsets (`y >= row.y + 1`).
 * - Expanding anchors children below the row and shifts all downstream panels
 *   downward by the children's vertical span so nothing overlaps.
 */
export function toggleRowCollapseInLayout(
  panels: ReadonlyArray<DashboardPanel>,
  rowId: string,
): DashboardPanel[] {
  const rowIdx = panels.findIndex((panel) => panel.id === rowId && panel.type === 'row');
  if (rowIdx === -1) {
    return [...panels];
  }

  const row = panels[rowIdx];
  let nextRowIdx = panels.length;
  for (let i = rowIdx + 1; i < panels.length; i += 1) {
    if (panels[i].type === 'row') {
      nextRowIdx = i;
      break;
    }
  }

  const isExpanding = row.collapsed === true;
  const children = panels.slice(rowIdx + 1, nextRowIdx);

  if (!isExpanding) {
    const nextPanels = [...panels];
    nextPanels[rowIdx] = { ...row, collapsed: true };
    for (let i = rowIdx + 1; i < nextRowIdx; i += 1) {
      const child = panels[i];
      if (child.grid_pos.y <= row.grid_pos.y) {
        nextPanels[i] = {
          ...child,
          grid_pos: {
            ...child.grid_pos,
            y: row.grid_pos.y + 1,
          },
        };
      }
    }
    return nextPanels;
  }

  const nextPanels = [...panels];
  nextPanels[rowIdx] = { ...row, collapsed: false };

  if (children.length === 0) {
    return nextPanels;
  }

  let minChildY = Number.POSITIVE_INFINITY;
  for (const child of children) {
    if (child.grid_pos.y < minChildY) {
      minChildY = child.grid_pos.y;
    }
  }
  const childShiftY = minChildY <= row.grid_pos.y ? row.grid_pos.y + 1 - minChildY : 0;

  let maxChildBottom = row.grid_pos.y + 1;
  for (let i = rowIdx + 1; i < nextRowIdx; i += 1) {
    const child = panels[i];
    const adjustedY = child.grid_pos.y + childShiftY;
    const childBottom = adjustedY + Math.max(1, Math.round(child.grid_pos.h));
    if (childBottom > maxChildBottom) {
      maxChildBottom = childBottom;
    }
    if (childShiftY > 0) {
      nextPanels[i] = {
        ...child,
        grid_pos: {
          ...child.grid_pos,
          y: adjustedY,
        },
      };
    }
  }

  if (nextRowIdx < panels.length) {
    let minDownstreamY = Number.POSITIVE_INFINITY;
    for (let i = nextRowIdx; i < panels.length; i += 1) {
      if (panels[i].grid_pos.y < minDownstreamY) {
        minDownstreamY = panels[i].grid_pos.y;
      }
    }
    const shiftY = Math.max(0, maxChildBottom - minDownstreamY);
    if (shiftY > 0) {
      for (let i = nextRowIdx; i < panels.length; i += 1) {
        const downstream = panels[i];
        nextPanels[i] = {
          ...downstream,
          grid_pos: {
            ...downstream.grid_pos,
            y: downstream.grid_pos.y + shiftY,
          },
        };
      }
    }
  }

  return nextPanels;
}

/** Creates a new default panel positioned at the bottom of the current layout. */
export function createDefaultPanel(
  panels: ReadonlyArray<DashboardPanel>,
  type: DashboardPanelType = 'timeseries',
  defaultDatasourceUid?: string,
): DashboardPanel {
  const y = getMaxBottomY(panels);
  const { w, h } = defaultPanelSize(type);

  if (type === 'row') {
    return {
      id: nextUniqueId(panels, 'row'),
      type: 'row',
      title: 'New Row',
      collapsed: false,
      grid_pos: { x: 0, y, w: GRID_COLS, h: 1 },
    };
  }

  const id = nextUniqueId(panels, 'panel');
  const isLogs = type === 'logs';
  const targetFormat =
    type === 'logs'
      ? 'logs'
      : type === 'table'
        ? 'table'
        : type === 'heatmap'
          ? 'heatmap'
          : 'time_series';

  return {
    id,
    type,
    title: 'New Panel',
    grid_pos: { x: 0, y, w, h },
    ...(defaultDatasourceUid ? { datasource_uid: defaultDatasourceUid } : {}),
    targets: [
      isLogs
        ? {
            ref_id: 'A',
            kind: 'logs',
            format: 'logs',
            log_query: {
              mode: 'stream',
              source_type: 'syslog',
              limit: 200,
            },
          }
        : {
            ref_id: 'A',
            kind: 'metrics',
            expr: '',
            format: targetFormat,
          },
    ],
  };
}

/**
 * Appends a panel to the layout while enforcing `MAX_PANELS`.
 * If one or more contiguous collapsed rows sit at the end of the layout and a
 * data panel is being added, inserts it above the earliest trailing collapsed
 * row so the newly added panel remains visible.
 */
export function addPanelToLayout(
  panels: ReadonlyArray<DashboardPanel>,
  panel: DashboardPanel,
): DashboardPanel[] {
  if (panels.length >= MAX_PANELS) {
    return [...panels];
  }

  if (panel.type !== 'row') {
    let insertIdx = -1;
    for (let i = panels.length - 1; i >= 0; i -= 1) {
      if (panels[i].type === 'row') {
        if (panels[i].collapsed === true) {
          insertIdx = i;
        } else {
          break;
        }
      }
    }

    if (insertIdx !== -1) {
      const prefix = panels.slice(0, insertIdx);
      const suffix = panels.slice(insertIdx);
      const insertY = getMaxBottomY(prefix);
      const insertedPanel: DashboardPanel = {
        ...panel,
        grid_pos: {
          ...panel.grid_pos,
          y: insertY,
        },
      };
      const insertedBottom = insertY + Math.max(1, Math.round(insertedPanel.grid_pos.h));
      const minSuffixY = suffix.reduce(
        (min, item) => Math.min(min, Math.max(0, Math.round(item.grid_pos.y))),
        Number.POSITIVE_INFINITY,
      );
      const shiftY = Number.isFinite(minSuffixY) ? Math.max(0, insertedBottom - minSuffixY) : 0;
      const shiftedSuffix =
        shiftY > 0
          ? suffix.map((item) => ({
              ...item,
              grid_pos: {
                ...item.grid_pos,
                y: Math.max(0, Math.round(item.grid_pos.y)) + shiftY,
              },
            }))
          : suffix;

      return [...prefix, insertedPanel, ...shiftedSuffix];
    }
  }

  return [...panels, panel];
}

/** Appends a full-width collapsible row divider at the bottom of the layout. */
export function addRowToLayout(
  panels: ReadonlyArray<DashboardPanel>,
  title = 'New Row',
): DashboardPanel[] {
  if (panels.length >= MAX_PANELS) {
    return [...panels];
  }
  const row: DashboardPanel = {
    id: nextUniqueId(panels, 'row'),
    type: 'row',
    title: title.trim() || 'New Row',
    collapsed: false,
    grid_pos: {
      x: 0,
      y: getMaxBottomY(panels),
      w: GRID_COLS,
      h: 1,
    },
  };
  return [...panels, row];
}

/** Deep-clones a data panel with a unique ID and inserts it immediately after the source. */
export function duplicatePanelInLayout(
  panels: ReadonlyArray<DashboardPanel>,
  panelId: string,
): DashboardPanel[] {
  if (panels.length >= MAX_PANELS) {
    return [...panels];
  }
  const sourceIdx = panels.findIndex((panel) => panel.id === panelId);
  if (sourceIdx === -1) {
    return [...panels];
  }
  const source = panels[sourceIdx];
  if (source.type === 'row') {
    return [...panels];
  }

  const cloned = JSON.parse(JSON.stringify(source)) as DashboardPanel;
  cloned.id = nextUniqueId(panels, 'panel');
  cloned.title = `${source.title} (Copy)`;
  cloned.grid_pos = {
    ...source.grid_pos,
    y: source.grid_pos.y + Math.max(1, Math.round(source.grid_pos.h)),
  };

  return [...panels.slice(0, sourceIdx + 1), cloned, ...panels.slice(sourceIdx + 1)];
}

/**
 * Removes a panel by ID. For a row header, removes only the divider so its
 * children are non-destructively promoted into the preceding section.
 */
export function deletePanelFromLayout(
  panels: ReadonlyArray<DashboardPanel>,
  panelId: string,
): DashboardPanel[] {
  return panels.filter((panel) => panel.id !== panelId);
}

/** Renames an existing row header in place. */
export function renameRowInLayout(
  panels: ReadonlyArray<DashboardPanel>,
  rowId: string,
  title: string,
): DashboardPanel[] {
  const trimmed = title.trim();
  if (!trimmed) {
    return [...panels];
  }
  return panels.map((panel) =>
    panel.id === rowId && panel.type === 'row' ? { ...panel, title: trimmed } : panel,
  );
}

/** Replaces a single panel in place by ID. */
export function updatePanelInLayout(
  panels: ReadonlyArray<DashboardPanel>,
  updated: DashboardPanel,
): DashboardPanel[] {
  return panels.map((panel) => (panel.id === updated.id ? updated : panel));
}

/** Normalizes panel coordinates and caps panel count before persisting to the backend. */
export function normalizePanelsForSave(panels: ReadonlyArray<DashboardPanel>): DashboardPanel[] {
  return panels.slice(0, MAX_PANELS).map((panel) => {
    if (panel.type === 'row') {
      return {
        ...panel,
        grid_pos: {
          x: 0,
          y: Math.max(0, Math.round(panel.grid_pos.y)),
          w: GRID_COLS,
          h: 1,
        },
      };
    }

    const w = clamp(panel.grid_pos.w, 1, GRID_COLS);
    const x = clamp(panel.grid_pos.x, 0, GRID_COLS - w);
    const y = Math.max(0, Math.round(panel.grid_pos.y));
    const h = clamp(panel.grid_pos.h, 1, MAX_PANEL_HEIGHT);

    return {
      ...panel,
      grid_pos: { x, y, w, h },
    };
  });
}

/** Creates an unsaved in-memory blank dashboard draft so discarding creates zero DB rows. */
export function createBlankDashboardDraft(): MonitoringDashboard {
  return {
    id: '',
    uid: '',
    title: 'New Dashboard',
    description: '',
    folder: 'Custom',
    tags: [],
    is_builtin: false,
    builtin_version: 0,
    schema_version: 1,
    created_at: '',
    updated_at: '',
    spec: {
      time_range: { from: 'now-1h', to: 'now' },
      refresh: '30s',
      timezone: 'browser',
      variables: [],
      panels: [],
    },
  };
}

/** Triggers a browser JSON download for a native Theia dashboard export envelope. */
export function downloadDashboardEnvelope(
  envelope: NativeDashboardExportEnvelope,
  fallbackSlug?: string,
): void {
  const rawSlug = envelope.dashboard.uid || fallbackSlug || 'dashboard';
  const safeSlug = rawSlug.replace(/[^a-zA-Z0-9_-]+/g, '-').replace(/^-+|-+$/g, '') || 'dashboard';
  const blob = new Blob([JSON.stringify(envelope, null, 2)], { type: 'application/json' });
  const url = URL.createObjectURL(blob);
  try {
    const anchor = document.createElement('a');
    anchor.href = url;
    anchor.download = `${safeSlug}.theia-dashboard.json`;
    document.body.appendChild(anchor);
    anchor.click();
    anchor.remove();
  } finally {
    URL.revokeObjectURL(url);
  }
}
