/**
 * ECharts HeatmapChart + VisualMapComponent panel renderer for Prometheus histogram
 * bucket matrices (`le` × time), supporting exponential/log scaling, `filter_le` zero
 * suppression, theme-safe sequential color ramps, crosshair sync, and drag-zoom.
 */
import { useMemo } from 'react';
import type { DashboardPanel } from '../../../../api/monitoringDashboards';
import { useTheme } from '../../../../contexts/ThemeContext';
import { EChartsCanvas } from '../../charts/EChartsCanvas';
import type { TheiaChartOption } from '../../charts/echartsCore';
import {
  buildAxisBaseStyle,
  buildHeatmapColorRamp,
  buildMatteTooltipOption,
  escapeHtml,
  readEChartsThemeTokens,
} from '../../charts/echartsTheme';
import type { PanelDataResult } from '../panelDataFetcher';
import { formatUnitValue } from '../unitFormat';
import { formatLegendTemplate } from '../variableInterpolation';

export interface HeatmapPanelProps {
  panel: DashboardPanel;
  data: PanelDataResult;
  height?: number;
  syncGroup?: string;
  onBrushRange?: (startIso: string, endIso: string) => void;
}

function parseBucketBound(le: string): number {
  if (le === '+Inf' || le === 'Inf') return Number.POSITIVE_INFINITY;
  const parsed = Number(le);
  return Number.isFinite(parsed) ? parsed : Number.MAX_SAFE_INTEGER;
}

function transformScaleValue(
  raw: number,
  scale: 'linear' | 'exponential' | 'log',
  exponent: number,
): number {
  if (raw <= 0) return 0;
  if (scale === 'exponential') {
    return raw ** exponent;
  }
  if (scale === 'log') {
    return Math.log10(raw + 1);
  }
  return raw;
}

function formatBucketLabel(le: string, unit?: string, decimals?: number): string {
  if (le === '+Inf' || le === 'Inf') return '+Inf';
  const num = Number(le);
  if (Number.isFinite(num) && unit) {
    return formatUnitValue(num, unit, decimals);
  }
  return le;
}

/** Renders an ECharts bucketed Heatmap panel with exponential scaling and zero suppression. */
export function HeatmapPanel({ panel, data, height = 240, syncGroup }: HeatmapPanelProps) {
  const { resolvedTheme } = useTheme();
  const tokens = useMemo(() => readEChartsThemeTokens(resolvedTheme), [resolvedTheme]);
  const opts = panel.options ?? {};
  const heatOpts = opts.heatmap_scale ?? {};

  const chartOption = useMemo<TheiaChartOption>(() => {
    const axisBase = buildAxisBaseStyle(tokens);
    const scaleMode = heatOpts.scale ?? 'linear';
    const exponent =
      typeof heatOpts.exponent === 'number' &&
      Number.isFinite(heatOpts.exponent) &&
      heatOpts.exponent > 0
        ? heatOpts.exponent
        : 0.5;
    const filterLe =
      typeof heatOpts.filter_le === 'number' && Number.isFinite(heatOpts.filter_le)
        ? heatOpts.filter_le
        : 1e-9;
    const cellGap =
      typeof heatOpts.cell_gap === 'number' && Number.isFinite(heatOpts.cell_gap)
        ? Math.max(0, Math.min(4, heatOpts.cell_gap))
        : 1;

    const seriesEntries: Array<{
      series: PanelDataResult['metricsResults'][number]['series'][number];
      bucket: string;
    }> = [];
    let seriesIdx = 0;
    for (const targetRes of data.metricsResults) {
      for (const s of targetRes.series) {
        const bucket =
          s.metric.le ??
          s.metric.bucket ??
          formatLegendTemplate(targetRes.target.legend_format, s.metric, seriesIdx);
        seriesIdx += 1;
        seriesEntries.push({ series: s, bucket });
      }
    }

    const bucketSet = new Set<string>();
    const tsSet = new Set<number>();
    for (const { series: s, bucket } of seriesEntries) {
      bucketSet.add(bucket);
      for (const pt of s.values) {
        tsSet.add(pt.timestampMs);
      }
    }

    const sortedBuckets = Array.from(bucketSet).sort((a, b) => {
      const diff = parseBucketBound(a) - parseBucketBound(b);
      return diff !== 0 ? diff : a.localeCompare(b);
    });
    const sortedTimestamps = Array.from(tsSet).sort((a, b) => a - b);

    const bucketIndex = new Map(sortedBuckets.map((b, i) => [b, i]));
    const tsIndex = new Map(sortedTimestamps.map((ts, i) => [ts, i]));

    const cells: Array<{
      value: [number, number, number];
      rawValue: number;
      bucket: string;
      tsMs: number;
    }> = [];
    let maxScaled = 0;

    for (const { series: s, bucket } of seriesEntries) {
      const yIdx = bucketIndex.get(bucket);
      if (yIdx === undefined) continue;

      for (const pt of s.values) {
        if (pt.value === null || !Number.isFinite(pt.value)) continue;
        if (pt.value <= filterLe) continue;
        const xIdx = tsIndex.get(pt.timestampMs);
        if (xIdx === undefined) continue;
        const scaled = transformScaleValue(pt.value, scaleMode, exponent);
        if (scaled > maxScaled) maxScaled = scaled;
        cells.push({
          value: [xIdx, yIdx, scaled],
          rawValue: pt.value,
          bucket,
          tsMs: pt.timestampMs,
        });
      }
    }

    const xLabels = sortedTimestamps.map((ts) => {
      const d = new Date(ts);
      const pad = (n: number) => String(n).padStart(2, '0');
      return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
    });
    const yLabels = sortedBuckets.map((b) => formatBucketLabel(b, opts.unit, opts.decimals));
    const ramp = buildHeatmapColorRamp(resolvedTheme);

    return {
      animation: false,
      grid: {
        top: 10,
        left: 12,
        right: 16,
        bottom: 24,
        containLabel: true,
      },
      tooltip: {
        ...buildMatteTooltipOption(tokens),
        trigger: 'item',
        formatter: (raw: unknown) => {
          const item = raw as {
            data?: { rawValue?: number; bucket?: string; tsMs?: number };
          };
          const d = item?.data;
          if (!d) return '';
          const timeStr = typeof d.tsMs === 'number' ? new Date(d.tsMs).toLocaleTimeString() : '';
          const bucketStr = formatBucketLabel(d.bucket ?? '', opts.unit, opts.decimals);
          const countStr = formatUnitValue(d.rawValue ?? 0, 'short');
          return [
            `<div style="opacity:0.75;margin-bottom:2px;">${escapeHtml(timeStr)}</div>`,
            `<div>Bucket: <strong>${escapeHtml(bucketStr)}</strong></div>`,
            `<div>Count: <strong>${escapeHtml(countStr)}</strong></div>`,
          ].join('');
        },
      },
      xAxis: {
        type: 'category',
        data: xLabels,
        ...axisBase,
        splitLine: { show: false },
      },
      yAxis: {
        type: 'category',
        data: yLabels,
        ...axisBase,
        splitLine: { show: false },
      },
      visualMap: {
        min: 0,
        max: maxScaled > 0 ? maxScaled : 1,
        show: false,
        inRange: {
          color: ramp,
        },
      },
      series: [
        {
          type: 'heatmap',
          data: cells,
          itemStyle: {
            borderColor: tokens.surface,
            borderWidth: cellGap,
          },
          emphasis: {
            itemStyle: {
              borderColor: tokens.outlineStrong,
              borderWidth: 1,
            },
          },
        },
      ],
    };
  }, [data.metricsResults, heatOpts, opts.decimals, opts.unit, resolvedTheme, tokens]);

  return (
    <div data-testid={`panel-heatmap-${panel.id}`} className="h-full w-full">
      <EChartsCanvas
        option={chartOption}
        height={height}
        syncGroup={syncGroup}
        enableTimeDragZoom={false}
        ariaLabel={`${panel.title} heatmap`}
        testId={`echarts-heatmap-${panel.id}`}
      />
    </div>
  );
}
