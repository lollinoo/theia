/**
 * ECharts TimeSeries panel renderer supporting lines, bars, points, stacking, dual Y-axes,
 * threshold markLine/markArea, crosshair sync, drag-zoom brush, and interactive HTML legend.
 */
import { useMemo, useState } from 'react';
import type {
  DashboardPanel,
  PanelFieldOverride,
  PanelTarget,
} from '../../../../api/monitoringDashboards';
import type { MetricsSeriesPoint } from '../../../../api/monitoringDatasources';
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
import { resolveSemanticColor } from '../thresholds';
import { computeSeriesStats, formatUnitValue, type SeriesStats } from '../unitFormat';
import { formatLegendTemplate } from '../variableInterpolation';

export interface TimeSeriesPanelProps {
  panel: DashboardPanel;
  data: PanelDataResult;
  height?: number;
  syncGroup?: string;
  onBrushRange?: (startIso: string, endIso: string) => void;
}

interface PreparedSeries {
  id: string;
  name: string;
  refId: string;
  axisSide: 'left' | 'right';
  unit: string | undefined;
  decimals: number | undefined;
  color: string;
  points: MetricsSeriesPoint[];
  stats: SeriesStats;
}

function matchOverride(override: PanelFieldOverride, refId: string, seriesName: string): boolean {
  const value = override.matcher?.value ?? '';
  if (!value) return false;
  switch (override.matcher.id) {
    case 'byFrameRefID':
      return refId === value;
    case 'byName':
      return seriesName === value;
    case 'byRegexp': {
      if (value.length > 256) return false;
      try {
        return new RegExp(value).test(seriesName);
      } catch {
        return false;
      }
    }
    default:
      return false;
  }
}

function resolveOverrides(
  overrides: PanelFieldOverride[] | undefined,
  refId: string,
  seriesName: string,
): Partial<PanelFieldOverride> {
  if (!overrides || overrides.length === 0) return {};
  const merged: Partial<PanelFieldOverride> = {};
  for (const override of overrides) {
    if (matchOverride(override, refId, seriesName)) {
      if (override.axis_side) merged.axis_side = override.axis_side;
      if (override.unit !== undefined) merged.unit = override.unit;
      if (override.color !== undefined) merged.color = override.color;
      if (override.title !== undefined) merged.title = override.title;
      if (override.decimals !== undefined) merged.decimals = override.decimals;
    }
  }
  return merged;
}

function formatAxisTime(tsMs: number): string {
  const d = new Date(tsMs);
  if (Number.isNaN(d.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function calcLabel(calc: string): string {
  switch (calc) {
    case 'lastNotNull':
    case 'last':
      return 'Last';
    case 'mean':
    case 'avg':
      return 'Mean';
    case 'max':
      return 'Max';
    case 'min':
      return 'Min';
    case 'sum':
      return 'Sum';
    default:
      return calc;
  }
}

function statForCalc(stats: SeriesStats, calc: string): number | null {
  switch (calc) {
    case 'last':
      return stats.last;
    case 'mean':
    case 'avg':
      return stats.mean;
    case 'max':
      return stats.max;
    case 'min':
      return stats.min;
    case 'sum':
      return stats.sum;
    default:
      return stats.lastNotNull;
  }
}

/** Renders a TimeSeries dashboard panel using ECharts Canvas and an interactive HTML legend. */
export function TimeSeriesPanel({
  panel,
  data,
  height = 240,
  syncGroup,
  onBrushRange,
}: TimeSeriesPanelProps) {
  const { resolvedTheme } = useTheme();
  const [hiddenIds, setHiddenIds] = useState<Set<string>>(() => new Set());
  const opts = panel.options ?? {};

  const tokens = useMemo(() => readEChartsThemeTokens(resolvedTheme), [resolvedTheme]);

  const preparedSeries = useMemo<PreparedSeries[]>(() => {
    const out: PreparedSeries[] = [];
    let colorIdx = 0;

    // Logs histogram series (e.g., P205 Logs by Topic)
    if (data.logsHistogram && data.logsHistogram.series.length > 0) {
      const timestamps = data.logsHistogram.timestamps.map((iso) => Date.parse(iso));
      for (const histSeries of data.logsHistogram.series) {
        const points: MetricsSeriesPoint[] = histSeries.values.map((v, i) => ({
          timestampMs: Number.isFinite(timestamps[i]) ? timestamps[i] : i * 1000,
          value: Number.isFinite(v) ? v : 0,
        }));
        const color = tokens.chartPalette[colorIdx % tokens.chartPalette.length];
        colorIdx += 1;
        out.push({
          id: `log:${histSeries.key}:${colorIdx}`,
          name: histSeries.label || histSeries.key,
          refId: 'A',
          axisSide: 'left',
          unit: opts.unit ?? 'dec',
          decimals: opts.decimals ?? 0,
          color,
          points,
          stats: computeSeriesStats(points),
        });
      }
      return out;
    }

    // Metrics targets
    for (const targetRes of data.metricsResults) {
      const target: PanelTarget = targetRes.target;
      targetRes.series.forEach((series, idx) => {
        const rawName = formatLegendTemplate(target.legend_format, series.metric, colorIdx);
        const ov = resolveOverrides(panel.overrides, targetRes.refId, rawName);
        const axisSide: 'left' | 'right' =
          (ov.axis_side || target.axis_side) === 'right' ? 'right' : 'left';
        const defaultColor = tokens.chartPalette[colorIdx % tokens.chartPalette.length];
        const color = ov.color ? resolveSemanticColor(ov.color, tokens).hex : defaultColor;
        const unit =
          ov.unit ??
          target.unit ??
          (axisSide === 'right' ? opts.right_y_axis?.unit : opts.left_y_axis?.unit) ??
          opts.unit;
        const decimals =
          ov.decimals ??
          (axisSide === 'right' ? opts.right_y_axis?.decimals : opts.left_y_axis?.decimals) ??
          opts.decimals;

        colorIdx += 1;
        out.push({
          id: `${targetRes.refId}:${idx}:${rawName}`,
          name: ov.title?.trim() || rawName,
          refId: targetRes.refId,
          axisSide,
          unit,
          decimals,
          color,
          points: series.values,
          stats: computeSeriesStats(series.values),
        });
      });
    }

    return out;
  }, [data.logsHistogram, data.metricsResults, opts, panel.overrides, tokens]);

  const hasRightAxis = useMemo(
    () => preparedSeries.some((s) => s.axisSide === 'right'),
    [preparedSeries],
  );

  const chartOption = useMemo<TheiaChartOption>(() => {
    const axisBase = buildAxisBaseStyle(tokens);
    const drawStyle = opts.draw_style ?? (data.logsHistogram ? 'bars' : 'line');
    const isStacked = opts.stacking === 'normal' || opts.stacking === 'percent';
    const fillOpacity =
      typeof opts.fill_opacity === 'number'
        ? Math.max(0, Math.min(100, opts.fill_opacity)) / 100
        : isStacked
          ? 0.35
          : 0.1;
    const lineWidth = typeof opts.line_width === 'number' ? opts.line_width : 1.5;

    const leftUnit = opts.left_y_axis?.unit ?? opts.unit;
    const leftDecimals = opts.left_y_axis?.decimals ?? opts.decimals;
    const rightUnit =
      opts.right_y_axis?.unit ??
      preparedSeries.find((s) => s.axisSide === 'right')?.unit ??
      opts.unit;
    const rightDecimals = opts.right_y_axis?.decimals ?? opts.decimals;

    // Build optional threshold markLine / markArea on the first visible series
    const thresholdSteps = (opts.thresholds?.steps ?? []).filter(
      (s) => typeof s.value === 'number' && Number.isFinite(s.value),
    );
    const thresholdStyle = opts.thresholds?.style ?? 'off';

    const markLineData =
      thresholdStyle === 'line' || thresholdStyle === 'area'
        ? thresholdSteps.map((step) => ({
            yAxis: step.value as number,
            lineStyle: {
              color: resolveSemanticColor(step.color, tokens).hex,
              type: 'dashed' as const,
              width: 1,
            },
            label: { show: false },
          }))
        : [];

    const markAreaData: Array<
      [{ yAxis: number; itemStyle: { color: string } }, { yAxis: number | 'max' }]
    > =
      thresholdStyle === 'area' && thresholdSteps.length > 0
        ? thresholdSteps.map((step, i) => {
            const nextStep = thresholdSteps[i + 1];
            const colorHex = resolveSemanticColor(step.color, tokens).hex;
            return [
              {
                yAxis: step.value as number,
                itemStyle: { color: withAlpha(colorHex, 0.12) },
              },
              {
                yAxis: nextStep ? (nextStep.value as number) : 'max',
              },
            ];
          })
        : [];

    const visibleSeries = preparedSeries.filter((s) => !hiddenIds.has(s.id));

    const seriesOptions = visibleSeries.map((s, idx) => {
      const dataPoints = s.points.map((pt) => [pt.timestampMs, pt.value]);
      const attachThresholds = idx === 0 && (markLineData.length > 0 || markAreaData.length > 0);

      if (drawStyle === 'bars') {
        return {
          name: s.name,
          type: 'bar' as const,
          yAxisIndex: s.axisSide === 'right' && hasRightAxis ? 1 : 0,
          stack: isStacked ? 'total' : undefined,
          barMaxWidth: 24,
          itemStyle: {
            color: withAlpha(s.color, Math.max(0.55, fillOpacity || 0.8)),
            borderColor: s.color,
            borderWidth: 1,
          },
          data: dataPoints,
          ...(attachThresholds && markLineData.length > 0
            ? { markLine: { symbol: 'none', silent: true, data: markLineData } }
            : {}),
        };
      }

      return {
        name: s.name,
        type: 'line' as const,
        yAxisIndex: s.axisSide === 'right' && hasRightAxis ? 1 : 0,
        stack: isStacked ? 'total' : undefined,
        showSymbol: drawStyle === 'points',
        symbolSize: drawStyle === 'points' ? 4 : 3,
        smooth: false,
        connectNulls: Boolean(opts.span_nulls),
        lineStyle: {
          color: s.color,
          width: drawStyle === 'points' ? 0 : lineWidth,
        },
        itemStyle: {
          color: s.color,
        },
        areaStyle:
          fillOpacity > 0 && drawStyle !== 'points'
            ? { color: withAlpha(s.color, fillOpacity) }
            : undefined,
        data: dataPoints,
        ...(attachThresholds && markLineData.length > 0
          ? { markLine: { symbol: 'none', silent: true, data: markLineData } }
          : {}),
        ...(attachThresholds && markAreaData.length > 0
          ? { markArea: { silent: true, data: markAreaData } }
          : {}),
      };
    });

    const yAxes: NonNullable<TheiaChartOption['yAxis']> = [
      {
        type: 'value',
        name: opts.left_y_axis?.label,
        nameTextStyle: { color: tokens.textMuted, fontFamily: tokens.fontMono, fontSize: 10 },
        min: opts.left_y_axis?.min ?? opts.min,
        max: opts.left_y_axis?.max ?? opts.max,
        ...axisBase,
        axisLabel: {
          ...axisBase.axisLabel,
          formatter: (val: number) => formatUnitValue(val, leftUnit, leftDecimals),
        },
      },
    ];

    if (hasRightAxis) {
      yAxes.push({
        type: 'value',
        position: 'right',
        name: opts.right_y_axis?.label,
        nameTextStyle: { color: tokens.textMuted, fontFamily: tokens.fontMono, fontSize: 10 },
        min: opts.right_y_axis?.min,
        max: opts.right_y_axis?.max,
        ...axisBase,
        splitLine: { show: false },
        axisLabel: {
          ...axisBase.axisLabel,
          formatter: (val: number) => formatUnitValue(val, rightUnit, rightDecimals),
        },
      });
    }

    const tooltipSeriesByName = new Map(visibleSeries.map((s) => [s.name, s]));

    return {
      animation: false,
      grid: {
        top: 12,
        left: 10,
        right: hasRightAxis ? 14 : 12,
        bottom: 8,
        containLabel: true,
      },
      tooltip: {
        ...buildMatteTooltipOption(tokens),
        trigger: opts.tooltip?.mode === 'none' ? 'none' : 'axis',
        axisPointer: {
          type: 'line',
          lineStyle: { color: tokens.outlineStrong, width: 1 },
        },
        formatter: (rawParams: unknown) => {
          const items = Array.isArray(rawParams) ? rawParams : [rawParams];
          if (items.length === 0) return '';
          const first = items[0] as { axisValue?: number };
          const header =
            typeof first?.axisValue === 'number' ? new Date(first.axisValue).toLocaleString() : '';
          const rows = items.map((item) => {
            const p = item as {
              seriesName?: string;
              color?: string;
              value?: [number, number | null] | number | null;
            };
            const val = Array.isArray(p.value) ? p.value[1] : p.value;
            const meta = p.seriesName ? tooltipSeriesByName.get(p.seriesName) : undefined;
            const formatted = formatUnitValue(
              typeof val === 'number' ? val : null,
              meta?.unit ?? opts.unit,
              meta?.decimals ?? opts.decimals,
            );
            const swatchColor = escapeHtml(p.color ?? tokens.primary);
            const safeSeriesName = escapeHtml(p.seriesName ?? '');
            const safeFormatted = escapeHtml(formatted);
            const swatch = `<span style="display:inline-block;width:8px;height:8px;border-radius:2px;margin-right:6px;background:${swatchColor};"></span>`;
            return `<div style="display:flex;justify-content:space-between;gap:12px;"><span>${swatch}${safeSeriesName}</span><strong>${safeFormatted}</strong></div>`;
          });
          return `<div style="margin-bottom:4px;opacity:0.75;">${escapeHtml(header)}</div>${rows.join('')}`;
        },
      },
      xAxis: {
        type: 'time',
        ...axisBase,
        axisLabel: {
          ...axisBase.axisLabel,
          formatter: (val: number) => formatAxisTime(val),
        },
      },
      yAxis: yAxes,
      series: seriesOptions,
    };
  }, [data.logsHistogram, hasRightAxis, hiddenIds, opts, preparedSeries, tokens]);

  const toggleSeries = (id: string) => {
    setHiddenIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) {
        next.delete(id);
      } else {
        next.add(id);
      }
      return next;
    });
  };

  const showLegend = opts.legend?.show !== false && preparedSeries.length > 0;
  const legendCalcs =
    opts.legend?.calcs && opts.legend.calcs.length > 0
      ? opts.legend.calcs
      : opts.legend?.display_mode === 'table'
        ? ['lastNotNull', 'mean', 'max']
        : [];
  const isRightLegend = showLegend && opts.legend?.placement === 'right';
  const chartHeight = showLegend && !isRightLegend ? Math.max(140, height - 56) : height;

  return (
    <div
      className={`flex h-full min-h-0 ${isRightLegend ? 'flex-row gap-3' : 'flex-col gap-2'}`}
      data-testid={`panel-timeseries-${panel.id}`}
    >
      <div className="min-w-0 flex-1">
        <EChartsCanvas
          option={chartOption}
          height={chartHeight}
          syncGroup={syncGroup}
          enableTimeDragZoom={Boolean(onBrushRange)}
          onBrushRange={onBrushRange}
          ariaLabel={`${panel.title} time series chart`}
          testId={`echarts-timeseries-${panel.id}`}
        />
      </div>

      {showLegend && (
        <div
          className={`overflow-auto border-outline text-[11px] ${
            isRightLegend ? 'w-52 shrink-0 border-l pl-2.5' : 'max-h-24 border-t pt-1.5'
          }`}
        >
          {opts.legend?.display_mode === 'table' && legendCalcs.length > 0 ? (
            <table className="w-full border-collapse text-left">
              <thead>
                <tr className="text-[10px] uppercase tracking-wider text-on-bg-muted">
                  <th className="py-0.5 pr-2 font-medium">Series</th>
                  {legendCalcs.map((calc) => (
                    <th key={calc} className="py-0.5 pl-2 text-right font-medium">
                      {calcLabel(calc)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className="divide-y divide-outline/50">
                {preparedSeries.map((s) => {
                  const hidden = hiddenIds.has(s.id);
                  return (
                    <tr
                      key={s.id}
                      className={`cursor-pointer transition-opacity hover:bg-surface-container ${
                        hidden ? 'opacity-40' : ''
                      }`}
                      onClick={() => toggleSeries(s.id)}
                    >
                      <td className="max-w-[14rem] truncate py-0.5 pr-2 text-on-bg-secondary">
                        <span className="inline-flex items-center gap-1.5">
                          <span
                            aria-hidden="true"
                            className="inline-block h-2 w-2 shrink-0 rounded-[2px]"
                            style={{ backgroundColor: s.color }}
                          />
                          <span className="truncate">{s.name}</span>
                        </span>
                      </td>
                      {legendCalcs.map((calc) => (
                        <td
                          key={calc}
                          className="whitespace-nowrap py-0.5 pl-2 text-right font-mono theia-tabular text-on-bg"
                        >
                          {formatUnitValue(statForCalc(s.stats, calc), s.unit, s.decimals)}
                        </td>
                      ))}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          ) : (
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
              {preparedSeries.map((s) => {
                const hidden = hiddenIds.has(s.id);
                return (
                  <button
                    key={s.id}
                    type="button"
                    onClick={() => toggleSeries(s.id)}
                    className={`inline-flex max-w-[16rem] items-center gap-1.5 rounded px-1 py-0.5 text-left transition-opacity hover:bg-surface-container ${
                      hidden ? 'opacity-40 line-through' : 'text-on-bg-secondary'
                    }`}
                  >
                    <span
                      aria-hidden="true"
                      className="inline-block h-2 w-2 shrink-0 rounded-[2px]"
                      style={{ backgroundColor: s.color }}
                    />
                    <span className="truncate">{s.name}</span>
                    {legendCalcs.length > 0 && (
                      <span className="font-mono theia-tabular text-on-bg">
                        {formatUnitValue(statForCalc(s.stats, legendCalcs[0]), s.unit, s.decimals)}
                      </span>
                    )}
                  </button>
                );
              })}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
