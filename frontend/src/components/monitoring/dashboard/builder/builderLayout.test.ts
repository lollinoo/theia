/**
 * Unit tests for the pure 24-column Monitoring Dashboard Builder layout engine.
 */
import { describe, expect, it } from 'vitest';
import type { DashboardPanel, DashboardPanelType } from '../../../../api/monitoringDashboards';
import {
  addPanelToLayout,
  addRowToLayout,
  createBlankDashboardDraft,
  createDefaultPanel,
  deletePanelFromLayout,
  duplicatePanelInLayout,
  GRID_COLS,
  getVisiblePanels,
  hasLayoutChanged,
  MAX_PANEL_HEIGHT,
  MAX_PANELS,
  reconcileGridLayout,
  renameRowInLayout,
  toGridLayoutItems,
  toggleRowCollapseInLayout,
} from './builderLayout';

function makePanel(
  id: string,
  overrides: Partial<DashboardPanel> & { y?: number; x?: number; w?: number; h?: number } = {},
): DashboardPanel {
  const { x = 0, y = 0, w = 12, h = 8, ...rest } = overrides;
  return {
    id,
    type: 'timeseries',
    title: `Panel ${id}`,
    grid_pos: rest.grid_pos ?? { x, y, w, h },
    targets: [{ ref_id: 'A', kind: 'metrics', expr: 'up' }],
    ...rest,
  };
}

function makeRow(
  id: string,
  y: number,
  options: { title?: string; collapsed?: boolean } = {},
): DashboardPanel {
  return {
    id,
    type: 'row',
    title: options.title ?? `Row ${id}`,
    collapsed: options.collapsed ?? false,
    grid_pos: { x: 0, y, w: GRID_COLS, h: 1 },
  };
}

describe('builderLayout', () => {
  describe('getVisiblePanels', () => {
    it('omits children under collapsed rows while keeping rows and expanded children', () => {
      const panels: DashboardPanel[] = [
        makePanel('top-1', { y: 0, h: 4 }),
        makeRow('row-open', 4, { collapsed: false }),
        makePanel('open-1', { y: 5, h: 4 }),
        makeRow('row-closed', 9, { collapsed: true }),
        makePanel('hidden-1', { y: 10, h: 4 }),
        makePanel('hidden-2', { y: 14, h: 6 }),
        makeRow('row-after', 10, { collapsed: false }),
        makePanel('after-1', { y: 11, h: 4 }),
      ];

      expect(getVisiblePanels(panels).map((p) => p.id)).toEqual([
        'top-1',
        'row-open',
        'open-1',
        'row-closed',
        'row-after',
        'after-1',
      ]);
    });
  });

  describe('toGridLayoutItems', () => {
    it('pins rows full-width non-resizable and clamps data panels to backend bounds', () => {
      const panels: DashboardPanel[] = [
        makeRow('row-1', -3, { collapsed: false }),
        makePanel('p-clamped', {
          grid_pos: { x: 20, y: 1.4, w: 30, h: 99 },
        }),
        makeRow('row-closed', 50, { collapsed: true }),
        makePanel('hidden', { y: 51, h: 4 }),
      ];

      const items = toGridLayoutItems(panels);
      expect(items.map((item) => item.i)).toEqual(['row-1', 'p-clamped', 'row-closed']);
      expect(items[0]).toMatchObject({
        i: 'row-1',
        x: 0,
        y: 0,
        w: GRID_COLS,
        h: 1,
        minW: GRID_COLS,
        maxW: GRID_COLS,
        minH: 1,
        maxH: 1,
        isResizable: false,
      });
      expect(items[1]).toMatchObject({
        i: 'p-clamped',
        x: 0,
        y: 1,
        w: GRID_COLS,
        h: MAX_PANEL_HEIGHT,
        minW: 3,
        maxW: GRID_COLS,
        minH: 2,
        maxH: MAX_PANEL_HEIGHT,
        isResizable: true,
      });
    });
  });

  describe('reconcileGridLayout', () => {
    it('preserves collapsed row children and shifts them by their relative offset when the row moves', () => {
      const panels: DashboardPanel[] = [
        makeRow('row-a', 0, { collapsed: true }),
        makePanel('child-1', { x: 0, y: 1, w: 12, h: 4 }),
        makePanel('child-2', { x: 12, y: 3, w: 12, h: 6 }),
        makeRow('row-b', 1, { collapsed: false }),
        makePanel('open-1', { x: 0, y: 2, w: 24, h: 6 }),
      ];

      const next = reconcileGridLayout(panels, [
        { i: 'row-b', x: 0, y: 0, w: GRID_COLS, h: 1 },
        { i: 'open-1', x: 0, y: 1, w: GRID_COLS, h: 6 },
        { i: 'row-a', x: 0, y: 7, w: GRID_COLS, h: 1 },
      ]);

      expect(next.map((p) => p.id)).toEqual(['row-b', 'open-1', 'row-a', 'child-1', 'child-2']);
      expect(next.find((p) => p.id === 'row-a')?.grid_pos).toEqual({
        x: 0,
        y: 7,
        w: GRID_COLS,
        h: 1,
      });
      // Relative offsets preserved: child-1 was +1 (0->1), child-2 was +3 (0->3)
      expect(next.find((p) => p.id === 'child-1')?.grid_pos).toEqual({
        x: 0,
        y: 8,
        w: 12,
        h: 4,
      });
      expect(next.find((p) => p.id === 'child-2')?.grid_pos).toEqual({
        x: 12,
        y: 10,
        w: 12,
        h: 6,
      });
    });

    it('re-parents a dragged panel across a row divider in flat array order', () => {
      const panels: DashboardPanel[] = [
        makeRow('row-1', 0),
        makePanel('p-1', { x: 0, y: 1, w: 12, h: 6 }),
        makeRow('row-2', 7),
        makePanel('p-2', { x: 0, y: 8, w: 12, h: 6 }),
      ];

      const next = reconcileGridLayout(panels, [
        { i: 'row-1', x: 0, y: 0, w: GRID_COLS, h: 1 },
        { i: 'row-2', x: 0, y: 1, w: GRID_COLS, h: 1 },
        { i: 'p-1', x: 12, y: 2, w: 12, h: 6 },
        { i: 'p-2', x: 0, y: 2, w: 12, h: 6 },
      ]);

      expect(next.map((p) => p.id)).toEqual(['row-1', 'row-2', 'p-2', 'p-1']);
      expect(next.find((p) => p.id === 'p-1')?.grid_pos).toEqual({ x: 12, y: 2, w: 12, h: 6 });
    });

    it('places a row divider ahead of a data panel sharing the same y coordinate and keeps missing items unchanged', () => {
      const panels: DashboardPanel[] = [
        makePanel('p-1', { x: 0, y: 0, w: 12, h: 4 }),
        makeRow('row-1', 4),
      ];

      const next = reconcileGridLayout(panels, [{ i: 'row-1', x: 4, y: 0, w: 10, h: 5 }]);

      expect(next.map((p) => p.id)).toEqual(['row-1', 'p-1']);
      expect(next[0].grid_pos).toEqual({ x: 0, y: 0, w: GRID_COLS, h: 1 });
      expect(next[1].grid_pos).toEqual({ x: 0, y: 0, w: 12, h: 4 });
    });

    it('prevents dragging a visible panel below a collapsed row from swallowing it into the collapsed section', () => {
      const panels: DashboardPanel[] = [
        makePanel('p-top', { x: 0, y: 0, w: 12, h: 4 }),
        makeRow('row-closed', 4, { collapsed: true }),
        makePanel('hidden-1', { x: 0, y: 5, w: 12, h: 6 }),
      ];

      // Simulate RGL placing p-top below row-closed.
      const next = reconcileGridLayout(panels, [
        { i: 'row-closed', x: 0, y: 0, w: GRID_COLS, h: 1 },
        { i: 'p-top', x: 0, y: 1, w: 12, h: 4 },
      ]);

      // p-top must remain visible ahead of row-closed, and hidden-1 keeps its +1 offset below row-closed.
      expect(next.map((p) => p.id)).toEqual(['p-top', 'row-closed', 'hidden-1']);
      expect(getVisiblePanels(next).map((p) => p.id)).toEqual(['p-top', 'row-closed']);
      expect(next.find((p) => p.id === 'p-top')?.grid_pos.y).toBe(0);
      expect(next.find((p) => p.id === 'row-closed')?.grid_pos.y).toBe(4);
      expect(next.find((p) => p.id === 'hidden-1')?.grid_pos.y).toBe(5);
    });
  });

  describe('hasLayoutChanged', () => {
    it('returns false for identical ordered tuples and true on coordinate, order, or length diffs', () => {
      const base = [makePanel('p-1', { x: 0, y: 0, w: 12, h: 8 }), makePanel('p-2', { y: 8 })];
      const sameCoords = [
        makePanel('p-1', { x: 0, y: 0, w: 12, h: 8, title: 'Renamed' }),
        makePanel('p-2', { y: 8 }),
      ];
      expect(hasLayoutChanged(base, sameCoords)).toBe(false);

      const moved = [makePanel('p-1', { x: 6, y: 0, w: 12, h: 8 }), makePanel('p-2', { y: 8 })];
      expect(hasLayoutChanged(base, moved)).toBe(true);

      expect(hasLayoutChanged(base, [base[1], base[0]])).toBe(true);
      expect(hasLayoutChanged(base, [base[0]])).toBe(true);
    });
  });

  describe('toggleRowCollapseInLayout', () => {
    it('collapses an expanded row while ensuring children sit below row.y', () => {
      const panels: DashboardPanel[] = [
        makeRow('row-1', 2, { collapsed: false }),
        makePanel('c-above', { x: 0, y: 1, w: 12, h: 4 }),
        makePanel('c-below', { x: 12, y: 5, w: 12, h: 4 }),
        makeRow('row-2', 9, { collapsed: false }),
      ];

      const collapsed = toggleRowCollapseInLayout(panels, 'row-1');
      expect(collapsed[0].collapsed).toBe(true);
      expect(collapsed[1].grid_pos.y).toBe(3);
      expect(collapsed[2].grid_pos.y).toBe(5);
      expect(collapsed[3].grid_pos.y).toBe(9);
    });

    it('expands a collapsed row and shifts downstream rows down without overlap', () => {
      const panels: DashboardPanel[] = [
        makeRow('row-1', 0, { collapsed: true }),
        makePanel('c-1', { x: 0, y: 0, w: 12, h: 4 }),
        makePanel('c-2', { x: 12, y: 2, w: 12, h: 6 }),
        makeRow('row-2', 1, { collapsed: false }),
        makePanel('down-1', { x: 0, y: 2, w: 24, h: 5 }),
      ];

      const expanded = toggleRowCollapseInLayout(panels, 'row-1');
      expect(expanded[0].collapsed).toBe(false);
      // c-1 was y=0 <= row.y=0, so both children shift by +1 -> c-1 y=1..5, c-2 y=3..9 (maxChildBottom=9)
      expect(expanded[1].grid_pos.y).toBe(1);
      expect(expanded[2].grid_pos.y).toBe(3);
      const maxChildBottom = Math.max(
        expanded[1].grid_pos.y + expanded[1].grid_pos.h,
        expanded[2].grid_pos.y + expanded[2].grid_pos.h,
      );
      expect(expanded[3].grid_pos.y).toBe(9);
      expect(expanded[3].grid_pos.y).toBeGreaterThanOrEqual(maxChildBottom);
      expect(expanded[4].grid_pos.y).toBe(10);
    });

    it('keeps downstream y coordinates idempotent across repeated collapse/expand cycles', () => {
      const initial: DashboardPanel[] = [
        makeRow('row-1', 0, { collapsed: false }),
        makePanel('c-1', { x: 0, y: 1, w: 12, h: 4 }),
        makePanel('c-2', { x: 12, y: 3, w: 12, h: 6 }),
        makeRow('row-2', 9, { collapsed: false }),
        makePanel('down-1', { x: 0, y: 10, w: 24, h: 5 }),
      ];

      let current = initial;
      for (let cycle = 0; cycle < 3; cycle += 1) {
        current = toggleRowCollapseInLayout(current, 'row-1');
        expect(current[0].collapsed).toBe(true);
        current = toggleRowCollapseInLayout(current, 'row-1');
        expect(current[0].collapsed).toBe(false);
        expect(current.find((p) => p.id === 'row-2')?.grid_pos.y).toBe(9);
        expect(current.find((p) => p.id === 'down-1')?.grid_pos.y).toBe(10);
      }
    });

    it('leaves layout unchanged for unknown or empty rows', () => {
      const panels = [makeRow('row-empty', 0, { collapsed: true })];
      expect(toggleRowCollapseInLayout(panels, 'missing')).toEqual(panels);
      const expanded = toggleRowCollapseInLayout(panels, 'row-empty');
      expect(expanded[0].collapsed).toBe(false);
    });
  });

  describe('createDefaultPanel', () => {
    it.each<[DashboardPanelType, number, number]>([
      ['row', GRID_COLS, 1],
      ['stat', 6, 4],
      ['gauge', 6, 4],
      ['table', GRID_COLS, 10],
      ['logs', GRID_COLS, 10],
      ['timeseries', 12, 8],
      ['barchart', 12, 8],
      ['bargauge', 12, 8],
      ['state-timeline', 12, 8],
      ['heatmap', 12, 8],
    ])('assigns expected default size for %s (%ix%i)', (type, expectedW, expectedH) => {
      const existing = [makePanel('panel-1', { y: 0, h: 6 })];
      const created = createDefaultPanel(existing, type, 'ds-vm');

      expect(created.type).toBe(type);
      expect(created.grid_pos).toEqual({ x: 0, y: 6, w: expectedW, h: expectedH });
      if (type === 'row') {
        expect(created.id).toBe('row-1');
        expect(created.collapsed).toBe(false);
        expect(created.targets).toBeUndefined();
      } else if (type === 'logs') {
        expect(created.id).toBe('panel-2');
        expect(created.datasource_uid).toBe('ds-vm');
        expect(created.targets).toEqual([
          {
            ref_id: 'A',
            kind: 'logs',
            format: 'logs',
            log_query: { mode: 'stream', source_type: 'syslog', limit: 200 },
          },
        ]);
      } else {
        expect(created.id).toBe('panel-2');
        expect(created.datasource_uid).toBe('ds-vm');
        expect(created.targets?.[0]?.format).toBe(
          type === 'table' ? 'table' : type === 'heatmap' ? 'heatmap' : 'time_series',
        );
      }
    });
  });

  describe('addPanelToLayout & addRowToLayout', () => {
    it('appends panels and rows with trimmed titles and respects MAX_PANELS', () => {
      let layout = addPanelToLayout([], makePanel('panel-1', { y: 0, h: 5 }));
      layout = addRowToLayout(layout, '  Interfaces  ');
      layout = addRowToLayout(layout, '   ');

      expect(layout).toHaveLength(3);
      expect(layout[1]).toMatchObject({
        id: 'row-1',
        type: 'row',
        title: 'Interfaces',
        grid_pos: { x: 0, y: 5, w: GRID_COLS, h: 1 },
      });
      expect(layout[2]).toMatchObject({
        id: 'row-2',
        type: 'row',
        title: 'New Row',
        grid_pos: { x: 0, y: 6, w: GRID_COLS, h: 1 },
      });

      const full = Array.from({ length: MAX_PANELS }, (_, idx) => makePanel(`p-${idx}`));
      expect(addPanelToLayout(full, makePanel('overflow'))).toHaveLength(MAX_PANELS);
      expect(addRowToLayout(full, 'Overflow Row')).toHaveLength(MAX_PANELS);
    });

    it('inserts a newly added data panel before a trailing collapsed row so it remains immediately visible', () => {
      const panels: DashboardPanel[] = [
        makeRow('row-open', 0, { collapsed: false }),
        makePanel('p-1', { x: 0, y: 1, w: 12, h: 6 }),
        makeRow('row-closed', 7, { collapsed: true }),
        makePanel('hidden-1', { x: 0, y: 8, w: 12, h: 4 }),
      ];

      const next = addPanelToLayout(panels, makePanel('p-new', { x: 0, y: 12, w: 12, h: 8 }));
      expect(next.map((p) => p.id)).toEqual(['row-open', 'p-1', 'p-new', 'row-closed', 'hidden-1']);
      expect(getVisiblePanels(next).map((p) => p.id)).toEqual([
        'row-open',
        'p-1',
        'p-new',
        'row-closed',
      ]);
      expect(next.find((p) => p.id === 'p-new')?.grid_pos.y).toBe(7);
      expect(next.find((p) => p.id === 'row-closed')?.grid_pos.y).toBe(15);
      expect(next.find((p) => p.id === 'hidden-1')?.grid_pos.y).toBe(16);
    });

    it('walks past 2+ contiguous trailing collapsed rows so newly added data panels stay visible', () => {
      const panels: DashboardPanel[] = [
        makeRow('row-open', 0, { collapsed: false }),
        makePanel('p-1', { x: 0, y: 1, w: 12, h: 6 }),
        makeRow('row-closed-1', 7, { collapsed: true }),
        makePanel('hidden-1', { x: 0, y: 8, w: 12, h: 4 }),
        makeRow('row-closed-2', 8, { collapsed: true }),
        makePanel('hidden-2', { x: 0, y: 9, w: 12, h: 5 }),
      ];

      const next = addPanelToLayout(panels, makePanel('p-new', { x: 0, y: 14, w: 12, h: 8 }));
      expect(next.map((p) => p.id)).toEqual([
        'row-open',
        'p-1',
        'p-new',
        'row-closed-1',
        'hidden-1',
        'row-closed-2',
        'hidden-2',
      ]);
      expect(getVisiblePanels(next).map((p) => p.id)).toEqual([
        'row-open',
        'p-1',
        'p-new',
        'row-closed-1',
        'row-closed-2',
      ]);
      expect(next.find((p) => p.id === 'p-new')?.grid_pos.y).toBe(7);
      expect(next.find((p) => p.id === 'row-closed-1')?.grid_pos.y).toBe(15);
      expect(next.find((p) => p.id === 'hidden-1')?.grid_pos.y).toBe(16);
      expect(next.find((p) => p.id === 'row-closed-2')?.grid_pos.y).toBe(16);
      expect(next.find((p) => p.id === 'hidden-2')?.grid_pos.y).toBe(17);
    });
  });

  describe('duplicatePanelInLayout', () => {
    it('deep-clones a data panel immediately after the source with unique ID and offset y', () => {
      const source = makePanel('panel-1', {
        title: 'CPU Load',
        x: 6,
        y: 2,
        w: 12,
        h: 6,
        targets: [{ ref_id: 'A', kind: 'metrics', expr: 'cpu_usage' }],
      });
      const row = makeRow('row-1', 0);
      const next = duplicatePanelInLayout([row, source], 'panel-1');

      expect(next).toHaveLength(3);
      expect(next[2].id).toBe('panel-2');
      expect(next[2].title).toBe('CPU Load (Copy)');
      expect(next[2].grid_pos).toEqual({ x: 6, y: 8, w: 12, h: 6 });

      // Mutating clone targets must not mutate the source panel.
      next[2].targets![0].expr = 'mutated';
      expect(source.targets![0].expr).toBe('cpu_usage');

      // Ignores row dividers, missing IDs, and MAX_PANELS overflow.
      expect(duplicatePanelInLayout([row, source], 'row-1')).toHaveLength(2);
      expect(duplicatePanelInLayout([row, source], 'missing')).toHaveLength(2);
      const full = Array.from({ length: MAX_PANELS }, (_, idx) => makePanel(`p-${idx}`));
      expect(duplicatePanelInLayout(full, 'p-0')).toHaveLength(MAX_PANELS);
    });
  });

  describe('deletePanelFromLayout', () => {
    it('removes only the row divider so children are non-destructively promoted', () => {
      const panels = [
        makeRow('row-1', 0),
        makePanel('child-1', { y: 1 }),
        makePanel('child-2', { y: 9 }),
      ];

      const afterRowDelete = deletePanelFromLayout(panels, 'row-1');
      expect(afterRowDelete.map((p) => p.id)).toEqual(['child-1', 'child-2']);

      const afterPanelDelete = deletePanelFromLayout(afterRowDelete, 'child-1');
      expect(afterPanelDelete.map((p) => p.id)).toEqual(['child-2']);
    });
  });

  describe('renameRowInLayout', () => {
    it('trims and updates row titles while ignoring blank titles and data panels', () => {
      const panels = [makeRow('row-1', 0, { title: 'Old' }), makePanel('p-1', { title: 'Keep' })];

      expect(renameRowInLayout(panels, 'row-1', '  Network  ')[0].title).toBe('Network');
      expect(renameRowInLayout(panels, 'row-1', '   ')[0].title).toBe('Old');
      expect(renameRowInLayout(panels, 'p-1', 'New Title')[1].title).toBe('Keep');
    });
  });

  describe('createBlankDashboardDraft', () => {
    it('returns an unsaved blank custom dashboard template', () => {
      const draft = createBlankDashboardDraft();
      expect(draft).toEqual({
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
      });
    });
  });
});
