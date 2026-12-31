/**
 * Lazy drag-and-resize 24-column Monitoring Dashboard Builder grid powered by react-grid-layout@3.1.0.
 *
 * Imports `./dashboardBuilder.css` and `react-grid-layout` exclusively inside this module so
 * Canvas and View modes never load the grid-layout-vendor chunk or builder stylesheet.
 */
import { type KeyboardEvent, useCallback, useMemo, useState } from 'react';
import { GridLayout, type Layout, useContainerWidth, verticalCompactor } from 'react-grid-layout';
import type { DashboardPanel } from '../../../../api/monitoringDashboards';
import { MaterialIcon } from '../../../MaterialIcon';
import { Badge, Button, EmptyState, IconButton } from '../../../ui';
import { DashboardPanelCard } from '../DashboardPanelCard';
import type { PanelDataContext } from '../panelDataFetcher';
import type { PanelQueryScheduler } from '../panelQueryScheduler';
import {
  GRID_COLS,
  GRID_ROW_HEIGHT,
  getVisiblePanels,
  hasLayoutChanged,
  MAX_PANELS,
  PANEL_DRAG_HANDLE_CLASS,
  reconcileGridLayout,
  toGridLayoutItems,
} from './builderLayout';
import './dashboardBuilder.css';

export interface DashboardBuilderGridProps {
  panels: DashboardPanel[];
  context: PanelDataContext;
  refreshGeneration?: number;
  syncGroup?: string;
  scheduler?: PanelQueryScheduler;
  onBrushRange?: (startIso: string, endIso: string) => void;
  onLayoutChange: (nextPanels: DashboardPanel[]) => void;
  onEditPanel: (panel: DashboardPanel) => void;
  onDuplicatePanel: (panel: DashboardPanel) => void;
  onDeletePanel: (panel: DashboardPanel) => void;
  onToggleRowCollapse: (rowId: string) => void;
  onRenameRow: (rowId: string, title: string) => void;
  onDeleteRow: (rowId: string) => void;
  onAddPanel?: () => void;
  onAddRow?: () => void;
}

const GRID_CONFIG = {
  cols: GRID_COLS,
  rowHeight: GRID_ROW_HEIGHT,
  margin: [12, 12] as [number, number],
  containerPadding: [0, 0] as [number, number],
};

const DRAG_CONFIG = {
  enabled: true,
  handle: `.${PANEL_DRAG_HANDLE_CLASS}`,
  cancel: 'button,input,select,textarea,a,[data-no-drag="true"]',
};

const RESIZE_CONFIG = {
  enabled: true,
  handles: ['se', 'e', 's'] as Array<'se' | 'e' | 's'>,
};

/** Renders the lazy drag-and-resize 24-column builder canvas with collapsible row dividers. */
export function DashboardBuilderGrid({
  panels,
  context,
  refreshGeneration = 0,
  syncGroup,
  scheduler,
  onBrushRange,
  onLayoutChange,
  onEditPanel,
  onDuplicatePanel,
  onDeletePanel,
  onToggleRowCollapse,
  onRenameRow,
  onDeleteRow,
  onAddPanel,
  onAddRow,
}: DashboardBuilderGridProps) {
  const { width, containerRef } = useContainerWidth({ initialWidth: 1200 });
  const [editingRowId, setEditingRowId] = useState<string | null>(null);
  const [editingRowTitle, setEditingRowTitle] = useState('');

  const visiblePanels = useMemo(() => getVisiblePanels(panels), [panels]);
  const layoutItems = useMemo(() => toGridLayoutItems(panels), [panels]);

  // Count child panels per row from the full flat array so collapsed rows display accurate counts.
  const rowChildCounts = useMemo(() => {
    const counts = new Map<string, number>();
    let activeRowId: string | null = null;
    for (const panel of panels) {
      if (panel.type === 'row') {
        activeRowId = panel.id;
        counts.set(panel.id, 0);
      } else if (activeRowId) {
        counts.set(activeRowId, (counts.get(activeRowId) ?? 0) + 1);
      }
    }
    return counts;
  }, [panels]);

  // Commit only on drag/resize stop and guard with structural diff so mounting never dirties state.
  const handleCommitLayout = useCallback(
    (nextLayout: Layout) => {
      const next = reconcileGridLayout(panels, nextLayout);
      if (hasLayoutChanged(panels, next)) {
        onLayoutChange(next);
      }
    },
    [onLayoutChange, panels],
  );

  const startEditingRow = useCallback((row: DashboardPanel) => {
    setEditingRowId(row.id);
    setEditingRowTitle(row.title);
  }, []);

  const cancelEditingRow = useCallback(() => {
    setEditingRowId(null);
    setEditingRowTitle('');
  }, []);

  const commitEditingRow = useCallback(
    (rowId: string) => {
      const trimmed = editingRowTitle.trim();
      if (trimmed.length > 0) {
        onRenameRow(rowId, trimmed);
      }
      setEditingRowId(null);
      setEditingRowTitle('');
    },
    [editingRowTitle, onRenameRow],
  );

  const handleRowInputKeyDown = useCallback(
    (event: KeyboardEvent<HTMLInputElement>, rowId: string) => {
      if (event.key === 'Enter') {
        event.preventDefault();
        commitEditingRow(rowId);
      } else if (event.key === 'Escape') {
        event.preventDefault();
        cancelEditingRow();
      }
    },
    [cancelEditingRow, commitEditingRow],
  );

  if (panels.length === 0) {
    return (
      <div
        ref={containerRef}
        data-testid="dashboard-builder-grid"
        className="theia-dashboard-builder w-full"
      >
        <EmptyState
          icon="grid_4x4"
          title="Empty dashboard"
          description="Add a panel or row to start building your telemetry layout."
          action={
            onAddPanel ? (
              <>
                <Button
                  variant="primary"
                  size="sm"
                  leftIcon={<MaterialIcon name="add" size={16} />}
                  onClick={onAddPanel}
                >
                  Add Panel
                </Button>
                {onAddRow && (
                  <Button
                    variant="secondary"
                    size="sm"
                    leftIcon={<MaterialIcon name="add" size={16} />}
                    onClick={onAddRow}
                  >
                    Add Row
                  </Button>
                )}
              </>
            ) : undefined
          }
        />
      </div>
    );
  }

  return (
    <div
      ref={containerRef}
      data-testid="dashboard-builder-grid"
      className="theia-dashboard-builder w-full"
    >
      <GridLayout
        width={width}
        layout={layoutItems}
        gridConfig={GRID_CONFIG}
        dragConfig={DRAG_CONFIG}
        resizeConfig={RESIZE_CONFIG}
        compactor={verticalCompactor}
        onDragStop={handleCommitLayout}
        onResizeStop={handleCommitLayout}
      >
        {visiblePanels.map((panel) => {
          if (panel.type === 'row') {
            const isCollapsed = panel.collapsed === true;
            const childCount = rowChildCounts.get(panel.id) ?? 0;
            const isEditingTitle = editingRowId === panel.id;

            return (
              <div key={panel.id} className="h-full">
                <div
                  data-testid={`dashboard-builder-row-${panel.id}`}
                  className="flex h-full w-full items-center justify-between gap-2 rounded-lg border border-outline bg-surface px-3"
                >
                  <div className="flex min-w-0 flex-1 items-center gap-1.5">
                    <span
                      aria-hidden="true"
                      title="Drag to reorder row"
                      className={`${PANEL_DRAG_HANDLE_CLASS} inline-flex shrink-0 cursor-grab items-center text-on-bg-muted active:cursor-grabbing select-none`}
                    >
                      <MaterialIcon name="more_vert" size={14} />
                    </span>

                    <IconButton
                      variant="ghost"
                      size="sm"
                      className="h-6 w-6"
                      aria-label={
                        isCollapsed ? `Expand row ${panel.title}` : `Collapse row ${panel.title}`
                      }
                      aria-expanded={!isCollapsed}
                      title={isCollapsed ? 'Expand row' : 'Collapse row'}
                      onClick={() => onToggleRowCollapse(panel.id)}
                    >
                      <MaterialIcon name={isCollapsed ? 'expand_more' : 'expand_less'} size={16} />
                    </IconButton>

                    {isEditingTitle ? (
                      <div className="flex min-w-0 flex-1 items-center gap-1" data-no-drag="true">
                        <input
                          type="text"
                          aria-label="Row title"
                          data-no-drag="true"
                          value={editingRowTitle}
                          onChange={(e) => setEditingRowTitle(e.target.value)}
                          onKeyDown={(e) => handleRowInputKeyDown(e, panel.id)}
                          className="h-6 min-w-0 flex-1 max-w-xs rounded border border-outline-strong bg-surface-container px-2 text-xs font-medium text-on-bg outline-none focus:border-primary"
                        />
                        <IconButton
                          variant="ghost"
                          size="sm"
                          className="h-6 w-6"
                          aria-label="Save row title"
                          title="Save row title"
                          onClick={() => commitEditingRow(panel.id)}
                        >
                          <MaterialIcon name="check" size={14} />
                        </IconButton>
                        <IconButton
                          variant="ghost"
                          size="sm"
                          className="h-6 w-6"
                          aria-label="Cancel row rename"
                          title="Cancel"
                          onClick={cancelEditingRow}
                        >
                          <MaterialIcon name="close" size={14} />
                        </IconButton>
                      </div>
                    ) : (
                      <div className="flex min-w-0 items-center gap-1">
                        <span className="truncate text-xs font-semibold tracking-tight text-on-bg">
                          {panel.title}
                        </span>
                        <IconButton
                          variant="ghost"
                          size="sm"
                          className="h-6 w-6"
                          aria-label={`Rename row ${panel.title}`}
                          title="Rename row"
                          onClick={() => startEditingRow(panel)}
                        >
                          <MaterialIcon name="edit" size={14} />
                        </IconButton>
                      </div>
                    )}
                  </div>

                  <div className="flex shrink-0 items-center gap-1.5">
                    <Badge tone="neutral" mono>
                      {childCount} {childCount === 1 ? 'panel' : 'panels'}
                    </Badge>
                    <IconButton
                      variant="ghost"
                      size="sm"
                      className="h-6 w-6"
                      aria-label={`Delete row ${panel.title}`}
                      title="Remove row divider (keeps panels)"
                      onClick={() => onDeleteRow(panel.id)}
                    >
                      <MaterialIcon name="delete" size={14} />
                    </IconButton>
                  </div>
                </div>
              </div>
            );
          }

          return (
            <div key={panel.id} className="h-full">
              <DashboardPanelCard
                panel={panel}
                context={context}
                refreshGeneration={refreshGeneration}
                syncGroup={syncGroup}
                scheduler={scheduler}
                onBrushRange={onBrushRange}
                editMode
                duplicateDisabled={panels.length >= MAX_PANELS}
                dragHandleClassName={PANEL_DRAG_HANDLE_CLASS}
                onEditPanel={onEditPanel}
                onDuplicatePanel={onDuplicatePanel}
                onDeletePanel={onDeletePanel}
              />
            </div>
          );
        })}
      </GridLayout>
    </div>
  );
}

export default DashboardBuilderGrid;
