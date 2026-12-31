/**
 * Native React ranked horizontal Bar Gauge panel renderer with recessed unfilled track,
 * tabular right-aligned counts, threshold or --theia-chart-1..8 fills, and optional drilldown.
 */
import { useMemo } from 'react';
import type { DashboardPanel } from '../../../../api/monitoringDashboards';
import { useTheme } from '../../../../contexts/ThemeContext';
import { readEChartsThemeTokens } from '../../charts/echartsTheme';
import type { PanelDataResult } from '../panelDataFetcher';
import { evaluateThreshold, resolveSemanticColor } from '../thresholds';
import { formatUnitValue, reduceSeriesValue } from '../unitFormat';
import { formatLegendTemplate } from '../variableInterpolation';

export interface BarGaugePanelProps {
  panel: DashboardPanel;
  data: PanelDataResult;
  height?: number;
  onDrilldown?: (params: Record<string, string>) => void;
}

interface RankedBarItem {
  id: string;
  label: string;
  value: number;
  colorCss: string;
  drilldownParams: Record<string, string>;
}

/** Renders a ranked horizontal Bar Gauge panel for top-N metrics or log aggregations. */
export function BarGaugePanel({ panel, data, height = 220, onDrilldown }: BarGaugePanelProps) {
  const { resolvedTheme } = useTheme();
  const tokens = useMemo(() => readEChartsThemeTokens(resolvedTheme), [resolvedTheme]);
  const opts = panel.options ?? {};

  const items = useMemo<RankedBarItem[]>(() => {
    const out: RankedBarItem[] = [];

    // Logs top_stats (e.g., P206 Top Topics)
    if (data.logsAggregations) {
      const groupBy = panel.targets?.[0]?.log_query?.group_by ?? 'topic';
      const buckets =
        groupBy === 'device_id'
          ? data.logsAggregations.top_devices
          : groupBy === 'severity'
            ? data.logsAggregations.severities
            : data.logsAggregations.top_topics;

      buckets.forEach((bucket, idx) => {
        const step = evaluateThreshold(bucket.count, opts.thresholds);
        const colorCss = step
          ? resolveSemanticColor(step.color, tokens).cssVar
          : `var(--theia-chart-${(idx % 8) + 1})`;
        out.push({
          id: `${bucket.key}:${idx}`,
          label: bucket.label || bucket.key,
          value: bucket.count,
          colorCss,
          drilldownParams: { [groupBy]: bucket.key },
        });
      });

      return out.sort((a, b) => b.value - a.value);
    }

    // Metrics series
    let idx = 0;
    for (const targetRes of data.metricsResults) {
      for (const series of targetRes.series) {
        const val = reduceSeriesValue(series.values, opts.reduce_calc ?? 'lastNotNull');
        if (val === null || !Number.isFinite(val)) continue;
        const label = formatLegendTemplate(targetRes.target.legend_format, series.metric, idx);
        const step = evaluateThreshold(val, opts.thresholds);
        const colorCss = step
          ? resolveSemanticColor(step.color, tokens).cssVar
          : `var(--theia-chart-${(idx % 8) + 1})`;
        out.push({
          id: `${targetRes.refId}:${idx}:${label}`,
          label,
          value: val,
          colorCss,
          drilldownParams: { ...series.metric },
        });
        idx += 1;
      }
    }

    return out.sort((a, b) => b.value - a.value);
  }, [
    data.logsAggregations,
    data.metricsResults,
    opts.reduce_calc,
    opts.thresholds,
    panel.targets,
    tokens,
  ]);

  const maxVal = useMemo(() => {
    if (typeof opts.max === 'number' && Number.isFinite(opts.max) && opts.max > 0) {
      return opts.max;
    }
    let max = 0;
    for (const item of items) {
      if (item.value > max) max = item.value;
    }
    return max > 0 ? max : 1;
  }, [items, opts.max]);

  const showUnfilled = opts.show_unfilled !== false;

  return (
    <div
      data-testid={`panel-bargauge-${panel.id}`}
      className="flex flex-col gap-2 overflow-y-auto pr-1"
      style={{ maxHeight: `${Math.max(140, height)}px` }}
    >
      {items.map((item) => {
        const pct = Math.max(2, Math.min(100, (item.value / maxVal) * 100));
        const formatted = formatUnitValue(
          item.value,
          opts.unit ?? (data.logsAggregations ? 'dec' : undefined),
          opts.decimals ?? (data.logsAggregations ? 0 : undefined),
        );

        const rowContent = (
          <>
            <div className="flex items-center justify-between gap-2 text-xs">
              <span className="truncate font-medium text-on-bg">{item.label}</span>
              <span className="shrink-0 font-mono theia-tabular text-on-bg-secondary">
                {formatted}
              </span>
            </div>
            <div
              className={`h-2 w-full overflow-hidden rounded-sm ${
                showUnfilled ? 'bg-surface-container' : 'bg-transparent'
              }`}
            >
              <div
                className="h-full rounded-sm transition-all"
                style={{
                  width: `${pct}%`,
                  backgroundColor: item.colorCss,
                }}
              />
            </div>
          </>
        );

        if (onDrilldown) {
          return (
            <button
              key={item.id}
              type="button"
              onClick={() => onDrilldown(item.drilldownParams)}
              className="flex w-full flex-col gap-1 rounded px-1 py-0.5 text-left transition-colors hover:bg-surface-container focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
            >
              {rowContent}
            </button>
          );
        }

        return (
          <div key={item.id} className="flex flex-col gap-1 px-1 py-0.5">
            {rowContent}
          </div>
        );
      })}
    </div>
  );
}
