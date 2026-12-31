/**
 * Native React Stat panel renderer supporting numeric reducers, label extraction
 * (`text_mode: 'name'` + `label_field` + `renameByRegex`), value mappings (including `> 0`),
 * ascending/inverted thresholds, Shape-Plus-Hue StatusGlyph, and optional mini SVG sparkline.
 */
import { useMemo } from 'react';
import type { DashboardPanel } from '../../../../api/monitoringDashboards';
import type { MetricsSeriesPoint } from '../../../../api/monitoringDatasources';
import { useTheme } from '../../../../contexts/ThemeContext';
import { StatusGlyph } from '../../../ui';
import { readEChartsThemeTokens } from '../../charts/echartsTheme';
import type { PanelDataResult } from '../panelDataFetcher';
import {
  applyRenameByRegex,
  applyValueMappings,
  evaluateThreshold,
  resolveSemanticColor,
} from '../thresholds';
import { formatUnitValue, reduceSeriesValue } from '../unitFormat';
import { formatLegendTemplate } from '../variableInterpolation';

export interface StatPanelProps {
  panel: DashboardPanel;
  data: PanelDataResult;
  height?: number;
  onDrilldown?: (params: Record<string, string>) => void;
}

interface StatTile {
  key: string;
  displayText: string;
  subtitle?: string;
  semantic: ReturnType<typeof resolveSemanticColor> | null;
  points: MetricsSeriesPoint[];
  drilldownParams: Record<string, string>;
}

function buildSparklinePath(points: MetricsSeriesPoint[], width: number, height: number): string {
  const valid = points.filter(
    (p): p is { timestampMs: number; value: number } =>
      typeof p.value === 'number' && Number.isFinite(p.value),
  );
  if (valid.length < 2) return '';
  let min = valid[0].value;
  let max = valid[0].value;
  for (const pt of valid) {
    if (pt.value < min) min = pt.value;
    if (pt.value > max) max = pt.value;
  }
  const span = max - min || 1;
  return valid
    .map((pt, idx) => {
      const x = (idx / (valid.length - 1)) * width;
      const y = height - ((pt.value - min) / span) * (height - 4) - 2;
      return `${idx === 0 ? 'M' : 'L'}${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(' ');
}

/** Renders a Stat KPI dashboard panel using Pine Spec Sheet tabular typography and StatusGlyph. */
export function StatPanel({ panel, data, onDrilldown }: StatPanelProps) {
  const { resolvedTheme } = useTheme();
  const tokens = useMemo(() => readEChartsThemeTokens(resolvedTheme), [resolvedTheme]);
  const opts = panel.options ?? {};

  const tiles = useMemo<StatTile[]>(() => {
    // Handle structured logs count summary panels (e.g., P201-P203, fleet-syslog-errors)
    if (data.kind === 'logs' && data.logsSummary) {
      const target = panel.targets?.[0];
      const severities = target?.log_query?.severities ?? [];
      let countVal = data.logsSummary.filtered;
      if (severities.includes('critical') || severities.includes('error')) {
        countVal = data.logsSummary.critical_error;
      } else if (severities.includes('warning')) {
        countVal = data.logsSummary.warning;
      } else if (severities.length === 1) {
        const sev = severities[0] as keyof typeof data.logsSummary.by_severity;
        countVal = data.logsSummary.by_severity?.[sev] ?? data.logsSummary.filtered;
      }

      const mapped = applyValueMappings(countVal, opts.value_mappings);
      const step = evaluateThreshold(countVal, opts.thresholds);
      const colorKey = mapped.color ?? step?.color;
      const semantic = colorKey ? resolveSemanticColor(colorKey, tokens) : null;

      return [
        {
          key: 'logs-summary',
          displayText:
            mapped.matched && mapped.text.trim().length > 0
              ? mapped.text
              : formatUnitValue(countVal, opts.unit ?? 'dec', opts.decimals ?? 0),
          subtitle: undefined,
          semantic,
          points: [],
          drilldownParams: {},
        },
      ];
    }

    const entries = data.metricsResults.flatMap((targetRes) =>
      targetRes.series.map((series, idx) => ({ targetRes, series, idx })),
    );

    if (entries.length === 0) {
      const mapped = applyValueMappings(null, opts.value_mappings);
      const semantic = mapped.color ? resolveSemanticColor(mapped.color, tokens) : null;
      return [
        {
          key: 'empty',
          displayText: mapped.matched && mapped.text.trim().length > 0 ? mapped.text : '—',
          subtitle: undefined,
          semantic,
          points: [],
          drilldownParams: {},
        },
      ];
    }

    const textMode = opts.text_mode ?? 'auto';
    const labelField = opts.label_field?.trim();
    const isMulti = entries.length > 1;

    return entries.map(({ targetRes, series, idx }, globalIdx) => {
      const drilldownParams: Record<string, string> = {};
      for (const [k, v] of Object.entries(series.metric)) {
        if (k !== '__name__' && v.trim().length > 0) {
          drilldownParams[k] = v;
        }
      }

      if (textMode === 'name' || labelField) {
        const rawLabel =
          (labelField ? series.metric[labelField] : undefined) ??
          formatLegendTemplate(targetRes.target.legend_format, series.metric, globalIdx);
        const renamed = applyRenameByRegex(rawLabel, opts.transformations);
        const mapped = applyValueMappings(renamed, opts.value_mappings);
        const semantic = mapped.color ? resolveSemanticColor(mapped.color, tokens) : null;
        return {
          key: `${targetRes.refId}:${idx}`,
          displayText:
            mapped.matched && mapped.text.trim().length > 0 ? mapped.text : renamed || '—',
          subtitle: undefined,
          semantic,
          points: series.values,
          drilldownParams,
        };
      }

      const numericVal = reduceSeriesValue(series.values, opts.reduce_calc ?? 'lastNotNull');
      const mapped = applyValueMappings(numericVal, opts.value_mappings);
      const step = evaluateThreshold(numericVal, opts.thresholds);
      const colorKey = mapped.color ?? step?.color;
      const semantic = colorKey ? resolveSemanticColor(colorKey, tokens) : null;
      const unit = targetRes.target.unit ?? opts.unit;
      const displayText =
        mapped.matched && mapped.text.trim().length > 0
          ? mapped.text
          : formatUnitValue(numericVal, unit, opts.decimals);

      const subtitle =
        isMulti || textMode === 'value_and_name'
          ? formatLegendTemplate(targetRes.target.legend_format, series.metric, globalIdx)
          : undefined;

      return {
        key: `${targetRes.refId}:${idx}`,
        displayText,
        subtitle,
        semantic,
        points: series.values,
        drilldownParams,
      };
    });
  }, [data, opts, panel.targets, tokens]);

  const isClickable = Boolean(onDrilldown);

  const renderTile = (tile: StatTile, compact: boolean) => {
    const sparkPath =
      opts.graph_mode === 'area' && tile.points.length >= 2
        ? buildSparklinePath(tile.points, 220, compact ? 24 : 36)
        : '';

    const content = (
      <>
        <div className="flex flex-1 flex-col items-start justify-center gap-1">
          {compact && tile.subtitle && (
            <span className="max-w-full truncate text-[11px] font-medium text-on-bg-secondary">
              {tile.subtitle}
            </span>
          )}
          <div className="flex items-center gap-2">
            {tile.semantic && (
              <span style={{ color: tile.semantic.cssVar }}>
                <StatusGlyph status={tile.semantic.glyph} size={compact ? 10 : 12} />
              </span>
            )}
            <span
              className={`font-mono font-semibold tracking-tight theia-tabular text-on-bg ${
                compact ? 'text-lg' : 'text-2xl'
              }`}
              style={tile.semantic ? { color: tile.semantic.cssVar } : undefined}
            >
              {tile.displayText}
            </span>
          </div>
          {!compact && tile.subtitle && (
            <span className="truncate text-xs text-on-bg-secondary">{tile.subtitle}</span>
          )}
        </div>

        {sparkPath && (
          <svg
            viewBox={`0 0 220 ${compact ? 24 : 36}`}
            preserveAspectRatio="none"
            aria-hidden="true"
            className={`${compact ? 'h-6' : 'h-9'} w-full overflow-visible`}
          >
            <path
              d={sparkPath}
              fill="none"
              stroke={tile.semantic?.cssVar ?? 'var(--theia-chart-1)'}
              strokeWidth={1.5}
              vectorEffect="non-scaling-stroke"
            />
          </svg>
        )}
      </>
    );

    if (isClickable) {
      return (
        <button
          key={tile.key}
          type="button"
          onClick={() => onDrilldown?.(tile.drilldownParams)}
          className={`flex h-full w-full flex-col justify-between gap-1.5 rounded-lg text-left transition-colors hover:bg-surface-container focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
            compact ? 'border border-outline bg-surface-container/50 p-2' : 'min-h-[72px] px-1 py-1'
          }`}
        >
          {content}
        </button>
      );
    }

    return (
      <div
        key={tile.key}
        className={`flex h-full flex-col justify-between gap-1.5 ${
          compact
            ? 'rounded-lg border border-outline bg-surface-container/50 p-2'
            : 'min-h-[72px] px-1 py-1'
        }`}
      >
        {content}
      </div>
    );
  };

  if (tiles.length > 1) {
    return (
      <div
        data-testid={`panel-stat-${panel.id}`}
        className="grid h-full grid-cols-2 gap-2 overflow-auto"
      >
        {tiles.map((tile) => renderTile(tile, true))}
      </div>
    );
  }

  return (
    <div data-testid={`panel-stat-${panel.id}`} className="h-full">
      {renderTile(tiles[0], false)}
    </div>
  );
}
