/**
 * ECharts BarChart panel renderer supporting vertical, horizontal, stacked,
 * and scalar/categorical bar series with Pine Spec Sheet tokens.
 */
import { useMemo } from 'react';
import type { DashboardPanel } from '../../../../api/monitoringDashboards';
import { useTheme } from '../../../../contexts/ThemeContext';
import { EChartsCanvas } from '../../charts/EChartsCanvas';
import type { TheiaChartOption } from '../../charts/echartsCore';
import {
  buildAxisBaseStyle,
  buildMatteTooltipOption,
  escapeHtml,
  readEChartsThemeTokens,
  withAlpha,
} from '../../charts/echartsTheme';
import type { PanelDataResult } from '../panelDataFetcher';
import { formatUnitValue, reduceSeriesValue } from '../unitFormat';
import { formatLegendTemplate } from '../variableInterpolation';

export interface BarChartPanelProps {
  panel: DashboardPanel;
  data: PanelDataResult;
  height?: number;
  syncGroup?: string;
  onBrushRange?: (startIso: string, endIso: string) => void;
}

/** Renders a vertical, horizontal, or stacked ECharts BarChart panel. */
export function BarChartPanel({
  panel,
  data,
  height = 240,
  syncGroup,
  onBrushRange,
}: BarChartPanelProps) {
  const { resolvedTheme } = useTheme();
  const tokens = useMemo(() => readEChartsThemeTokens(resolvedTheme), [resolvedTheme]);
  const opts = panel.options ?? {};
  const horizontal = opts.bar_orientation === 'horizontal';
  const isTimeSeries = data.metricsResults.some((t) => t.series.some((s) => s.values.length > 1));
  const isTimeAxis = isTimeSeries && !horizontal;

  const chartOption = useMemo<TheiaChartOption>(() => {
    const axisBase = buildAxisBaseStyle(tokens);
    const isStacked = opts.stacking === 'normal' || opts.stacking === 'percent';
    const fillOpacity =
      typeof opts.fill_opacity === 'number'
        ? Math.max(0.2, Math.min(1, opts.fill_opacity / 100))
        : 0.85;

    // Check if we have multi-point time series or single-point categorical bars
    const allTargets = data.metricsResults;

    if (isTimeAxis) {
      let colorIdx = 0;
      const series = allTargets.flatMap((targetRes) =>
        targetRes.series.map((s) => {
          const name = formatLegendTemplate(targetRes.target.legend_format, s.metric, colorIdx);
          const color = tokens.chartPalette[colorIdx % tokens.chartPalette.length];
          colorIdx += 1;
          return {
            name,
            type: 'bar' as const,
            stack: isStacked ? 'total' : undefined,
            barMaxWidth: 28,
            itemStyle: {
              color: withAlpha(color, fillOpacity),
              borderColor: color,
              borderWidth: 1,
            },
            data: s.values.map((pt) => [pt.timestampMs, pt.value]),
          };
        }),
      );

      return {
        animation: false,
        grid: { top: 12, left: 10, right: 12, bottom: 10, containLabel: true },
        tooltip: {
          ...buildMatteTooltipOption(tokens),
          trigger: 'axis',
        },
        xAxis: { type: 'time', ...axisBase },
        yAxis: {
          type: 'value',
          min: opts.min,
          max: opts.max,
          ...axisBase,
          axisLabel: {
            ...axisBase.axisLabel,
            formatter: (v: number) => formatUnitValue(v, opts.unit, opts.decimals),
          },
        },
        series,
      };
    }

    // Categorical bars (instant vectors or horizontal bars)
    const categories: string[] = [];
    const values: Array<{
      value: number;
      itemStyle: { color: string; borderColor: string; borderWidth: number };
    }> = [];
    let colorIdx = 0;

    for (const targetRes of allTargets) {
      for (const s of targetRes.series) {
        const label = formatLegendTemplate(targetRes.target.legend_format, s.metric, colorIdx);
        const val = reduceSeriesValue(s.values, opts.reduce_calc ?? 'lastNotNull') ?? 0;
        const color = tokens.chartPalette[colorIdx % tokens.chartPalette.length];
        colorIdx += 1;
        categories.push(label);
        values.push({
          value: val,
          itemStyle: {
            color: withAlpha(color, fillOpacity),
            borderColor: color,
            borderWidth: 1,
          },
        });
      }
    }

    const categoryAxis = {
      type: 'category' as const,
      data: categories,
      ...axisBase,
      splitLine: { show: false },
    };

    const valueAxis = {
      type: 'value' as const,
      min: opts.min,
      max: opts.max,
      ...axisBase,
      axisLabel: {
        ...axisBase.axisLabel,
        formatter: (v: number) => formatUnitValue(v, opts.unit, opts.decimals),
      },
    };

    return {
      animation: false,
      grid: { top: 12, left: 10, right: 16, bottom: 10, containLabel: true },
      tooltip: {
        ...buildMatteTooltipOption(tokens),
        trigger: 'axis',
        axisPointer: { type: 'shadow' },
        formatter: (raw: unknown) => {
          const items = Array.isArray(raw) ? raw : [raw];
          return items
            .map((item) => {
              const p = item as { name?: string; value?: number };
              const safeName = escapeHtml(p.name ?? '');
              const safeVal = escapeHtml(
                formatUnitValue(p.value ?? null, opts.unit, opts.decimals),
              );
              return `<div>${safeName}: <strong>${safeVal}</strong></div>`;
            })
            .join('');
        },
      },
      xAxis: horizontal ? valueAxis : categoryAxis,
      yAxis: horizontal ? categoryAxis : valueAxis,
      series: [
        {
          type: 'bar',
          barMaxWidth: 28,
          data: values,
        },
      ],
    };
  }, [data.metricsResults, horizontal, isTimeAxis, opts, tokens]);

  return (
    <div data-testid={`panel-barchart-${panel.id}`} className="h-full w-full">
      <EChartsCanvas
        option={chartOption}
        height={height}
        syncGroup={isTimeAxis ? syncGroup : undefined}
        enableTimeDragZoom={isTimeAxis && Boolean(onBrushRange)}
        onBrushRange={isTimeAxis ? onBrushRange : undefined}
        ariaLabel={`${panel.title} bar chart`}
        testId={`echarts-barchart-${panel.id}`}
      />
    </div>
  );
}
