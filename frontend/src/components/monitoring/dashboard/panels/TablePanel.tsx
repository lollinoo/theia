/**
 * Native React sortable instant Table panel renderer supporting seriesToRows, organize,
 * sortBy, renameByRegex, limit transformations, per-column overrides, threshold status pills,
 * and optional row-click drill-down.
 */
import { useMemo, useState } from 'react';
import type { DashboardPanel, PanelFieldOverride } from '../../../../api/monitoringDashboards';
import { useTheme } from '../../../../contexts/ThemeContext';
import { Badge, StatusGlyph } from '../../../ui';
import { readEChartsThemeTokens } from '../../charts/echartsTheme';
import type { PanelDataResult } from '../panelDataFetcher';
import {
  applyTransformations,
  applyValueMappings,
  evaluateThreshold,
  resolveSemanticColor,
  type TableCellValue,
  type TableFrameRow,
} from '../thresholds';
import { formatUnitValue } from '../unitFormat';
import { formatLegendTemplate } from '../variableInterpolation';

export interface TablePanelProps {
  panel: DashboardPanel;
  data: PanelDataResult;
  height?: number;
  onDrilldown?: (params: Record<string, string>) => void;
}

interface SortState {
  column: string;
  direction: 'asc' | 'desc';
}

function findColumnOverride(
  overrides: PanelFieldOverride[] | undefined,
  colName: string,
): PanelFieldOverride | undefined {
  if (!overrides || overrides.length === 0) return undefined;
  for (const ov of overrides) {
    if (ov.matcher.id === 'byName' && ov.matcher.value === colName) {
      return ov;
    }
    if (ov.matcher.id === 'byRegexp' && ov.matcher.value.length <= 256) {
      try {
        if (new RegExp(ov.matcher.value).test(colName)) {
          return ov;
        }
      } catch {
        // Ignore invalid override regex.
      }
    }
  }
  return undefined;
}

function isNumericColumn(rows: TableFrameRow[], column: string): boolean {
  for (const row of rows) {
    const val = row[column];
    if (val !== null && val !== undefined && val !== '') {
      return typeof val === 'number';
    }
  }
  return false;
}

/** Renders a sortable instant-vector Table panel with threshold status pills and row drilldown. */
export function TablePanel({ panel, data, height = 240, onDrilldown }: TablePanelProps) {
  const { resolvedTheme } = useTheme();
  const tokens = useMemo(() => readEChartsThemeTokens(resolvedTheme), [resolvedTheme]);
  const opts = panel.options ?? {};
  const [sortState, setSortState] = useState<SortState | null>(null);

  const allSeries = useMemo(() => {
    const multiTarget = data.metricsResults.length > 1;
    let idx = 0;
    return data.metricsResults.flatMap((res) =>
      res.series.map((series) => {
        const currentIdx = idx;
        idx += 1;
        if (!multiTarget || 'Metric' in series.metric) {
          return series;
        }
        const metricLabel = res.target.legend_format?.trim()
          ? formatLegendTemplate(res.target.legend_format, series.metric, currentIdx)
          : series.metric.__name__ || res.refId;
        return {
          ...series,
          metric: { ...series.metric, Metric: metricLabel },
        };
      }),
    );
  }, [data.metricsResults]);

  const frame = useMemo(
    () => applyTransformations(allSeries, opts.transformations, opts.reduce_calc ?? 'lastNotNull'),
    [allSeries, opts.reduce_calc, opts.transformations],
  );

  const sortedRows = useMemo(() => {
    if (!sortState) return frame.rows;
    const { column, direction } = sortState;
    const dir = direction === 'desc' ? -1 : 1;
    return [...frame.rows].sort((a, b) => {
      const av = a[column];
      const bv = b[column];
      if (av === bv) return 0;
      if (av === null || av === undefined) return 1;
      if (bv === null || bv === undefined) return -1;
      if (typeof av === 'number' && typeof bv === 'number') {
        return (av - bv) * dir;
      }
      return String(av).localeCompare(String(bv)) * dir;
    });
  }, [frame.rows, sortState]);

  const numericColumns = useMemo(() => {
    const set = new Set<string>();
    for (const col of frame.columns) {
      if (isNumericColumn(frame.rows, col)) {
        set.add(col);
      }
    }
    return set;
  }, [frame.columns, frame.rows]);

  const handleHeaderClick = (column: string) => {
    setSortState((prev) => {
      if (prev && prev.column === column) {
        return { column, direction: prev.direction === 'asc' ? 'desc' : 'asc' };
      }
      return { column, direction: numericColumns.has(column) ? 'desc' : 'asc' };
    });
  };

  const handleRowClick = (row: TableFrameRow) => {
    if (!onDrilldown) return;
    const params: Record<string, string> = {};
    for (const [k, v] of Object.entries(row)) {
      if (v !== null && v !== undefined && String(v).trim().length > 0) {
        params[k] = String(v);
      }
    }
    onDrilldown(params);
  };

  const renderCell = (value: TableCellValue, col: string) => {
    const ov = findColumnOverride(panel.overrides, col);
    const isValueCol = col === frame.valueColumn;
    const unit = ov?.unit ?? (isValueCol ? opts.unit : undefined);
    const decimals = ov?.decimals ?? opts.decimals;
    const thresholds = ov?.thresholds ?? (isValueCol ? opts.thresholds : undefined);

    if (typeof value === 'number') {
      const mapped = applyValueMappings(value, opts.value_mappings);
      const step = evaluateThreshold(value, thresholds);
      const colorKey = mapped.color ?? step?.color;
      const formatted =
        mapped.matched && mapped.text.trim().length > 0
          ? mapped.text
          : formatUnitValue(value, unit, decimals);

      if (colorKey) {
        const sem = resolveSemanticColor(colorKey, tokens);
        return (
          <Badge tone={sem.tone} mono>
            <StatusGlyph status={sem.glyph} size={9} />
            <span>{formatted}</span>
          </Badge>
        );
      }
      return <span className="font-mono theia-tabular text-on-bg">{formatted}</span>;
    }

    if (value === null || value === undefined || value === '') {
      return <span className="font-mono text-on-bg-muted">—</span>;
    }

    const mapped = applyValueMappings(value, opts.value_mappings);
    const displayText = mapped.matched && mapped.text.trim().length > 0 ? mapped.text : value;
    if (mapped.matched && mapped.color) {
      const sem = resolveSemanticColor(mapped.color, tokens);
      return (
        <Badge tone={sem.tone} mono>
          <StatusGlyph status={sem.glyph} size={9} />
          <span>{displayText}</span>
        </Badge>
      );
    }

    return <span className="truncate text-on-bg">{displayText}</span>;
  };

  return (
    <div
      data-testid={`panel-table-${panel.id}`}
      className="w-full overflow-auto"
      style={{ maxHeight: `${Math.max(160, height)}px` }}
    >
      <table className="w-full border-collapse text-left text-xs">
        <thead className="sticky top-0 z-10 border-b border-outline bg-surface-container">
          <tr>
            {frame.columns.map((col) => {
              const ov = findColumnOverride(panel.overrides, col);
              const headerTitle = ov?.title?.trim() || col;
              const isNum = numericColumns.has(col);
              const isSorted = sortState?.column === col;
              return (
                <th
                  key={col}
                  className={`whitespace-nowrap px-2.5 py-1.5 font-medium text-on-bg-secondary ${
                    isNum ? 'text-right' : 'text-left'
                  }`}
                >
                  <button
                    type="button"
                    onClick={() => handleHeaderClick(col)}
                    className={`inline-flex items-center gap-1 hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                      isNum ? 'flex-row-reverse' : ''
                    }`}
                  >
                    <span>{headerTitle}</span>
                    {isSorted && (
                      <span className="font-mono text-[10px] text-primary">
                        {sortState.direction === 'asc' ? '▲' : '▼'}
                      </span>
                    )}
                  </button>
                </th>
              );
            })}
          </tr>
        </thead>
        <tbody className="divide-y divide-outline/60">
          {sortedRows.map((row, rowIdx) => {
            const stableKey =
              frame.columns.map((c) => String(row[c] ?? '')).join('|') + `:${rowIdx}`;
            return (
              <tr
                key={stableKey}
                onClick={onDrilldown ? () => handleRowClick(row) : undefined}
                className={`bg-surface transition-colors hover:bg-surface-container ${
                  onDrilldown ? 'cursor-pointer' : ''
                }`}
              >
                {frame.columns.map((col) => {
                  const isNum = numericColumns.has(col);
                  return (
                    <td
                      key={col}
                      className={`max-w-[16rem] truncate px-2.5 py-1.5 ${
                        isNum ? 'text-right font-mono theia-tabular' : 'text-left'
                      }`}
                    >
                      {renderCell(row[col] ?? null, col)}
                    </td>
                  );
                })}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
