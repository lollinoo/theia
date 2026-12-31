/**
 * ECharts CustomChart State Timeline panel renderer for horizontal state swimlanes.
 * Coalesces consecutive identical states (`merge_values`), maps RFC 2863 ifOperStatus
 * codes 1..7, and supports synchronized crosshair and drag-zoom brush.
 */
import { useMemo } from 'react';
import type { DashboardPanel } from '../../../../api/monitoringDashboards';
import { useTheme } from '../../../../contexts/ThemeContext';
import { EChartsCanvas } from '../../charts/EChartsCanvas';
import type { TheiaChartOption } from '../../charts/echartsCore';
import {
  buildAxisBaseStyle,
  buildMatteTooltipOption,
  type EChartsResolvedTokens,
  escapeHtml,
  readEChartsThemeTokens,
} from '../../charts/echartsTheme';
import type { PanelDataResult } from '../panelDataFetcher';
import { applyValueMappings, evaluateThreshold, resolveSemanticColor } from '../thresholds';
import { formatUnitValue } from '../unitFormat';
import { formatLegendTemplate } from '../variableInterpolation';

export interface StateTimelinePanelProps {
  panel: DashboardPanel;
  data: PanelDataResult;
  height?: number;
  syncGroup?: string;
  onBrushRange?: (startIso: string, endIso: string) => void;
}

interface StateSegment {
  rowIndex: number;
  rowLabel: string;
  startMs: number;
  endMs: number;
  rawValue: number | null;
  stateLabel: string;
  color: string;
}

const RFC2863_STATUS: Record<number, { label: string; colorKey: string }> = {
  1: { label: 'Up', colorKey: 'ok' },
  2: { label: 'Down', colorKey: 'down' },
  3: { label: 'Testing', colorKey: 'probing' },
  4: { label: 'Unknown', colorKey: 'unknown' },
  5: { label: 'Dormant', colorKey: 'warning' },
  6: { label: 'NotPresent', colorKey: 'unknown' },
  7: { label: 'LowerLayerDown', colorKey: 'critical' },
};

function resolveStateMeta(
  value: number | null,
  panel: DashboardPanel,
  tokens: EChartsResolvedTokens,
): { label: string; color: string } {
  const opts = panel.options ?? {};
  const mapped = applyValueMappings(value, opts.value_mappings);
  if (mapped.matched) {
    const colorHex = mapped.color
      ? resolveSemanticColor(mapped.color, tokens).hex
      : resolveSemanticColor(evaluateThreshold(value, opts.thresholds)?.color, tokens).hex;
    const label =
      mapped.text.trim().length > 0
        ? mapped.text
        : value === null
          ? 'No data'
          : formatUnitValue(value, opts.unit, opts.decimals);
    return { label, color: colorHex };
  }

  if (typeof value === 'number' && Number.isInteger(value) && RFC2863_STATUS[value]) {
    const entry = RFC2863_STATUS[value];
    return {
      label: entry.label,
      color: resolveSemanticColor(entry.colorKey, tokens).hex,
    };
  }

  const step = evaluateThreshold(value, opts.thresholds);
  return {
    label: value === null ? 'No data' : String(value),
    color: resolveSemanticColor(step?.color, tokens).hex,
  };
}

/** Renders a horizontal State Timeline panel using ECharts CustomChart swimlanes. */
export function StateTimelinePanel({
  panel,
  data,
  height = 220,
  syncGroup,
  onBrushRange,
}: StateTimelinePanelProps) {
  const { resolvedTheme } = useTheme();
  const tokens = useMemo(() => readEChartsThemeTokens(resolvedTheme), [resolvedTheme]);
  const opts = panel.options ?? {};

  const { rowLabels, segments } = useMemo(() => {
    const labels: string[] = [];
    const segs: StateSegment[] = [];
    const mergeValues = opts.merge_values !== false;

    for (const targetRes of data.metricsResults) {
      for (const series of targetRes.series) {
        const rowIndex = labels.length;
        const rowLabel = formatLegendTemplate(
          targetRes.target.legend_format,
          series.metric,
          rowIndex,
        );
        labels.push(rowLabel);

        const pts = series.values;
        if (pts.length === 0) continue;

        const defaultStepMs =
          pts.length >= 2 ? Math.max(1000, pts[1].timestampMs - pts[0].timestampMs) : 60_000;

        let currentStart = pts[0].timestampMs;
        let currentVal = pts[0].value;

        for (let i = 1; i < pts.length; i += 1) {
          const pt = pts[i];
          if (!mergeValues || pt.value !== currentVal) {
            const meta = resolveStateMeta(currentVal, panel, tokens);
            segs.push({
              rowIndex,
              rowLabel,
              startMs: currentStart,
              endMs: Math.max(currentStart + 1000, pt.timestampMs),
              rawValue: currentVal,
              stateLabel: meta.label,
              color: meta.color,
            });
            currentStart = pt.timestampMs;
            currentVal = pt.value;
          }
        }

        const lastTs = pts[pts.length - 1].timestampMs;
        const meta = resolveStateMeta(currentVal, panel, tokens);
        segs.push({
          rowIndex,
          rowLabel,
          startMs: currentStart,
          endMs: Math.max(currentStart + defaultStepMs, lastTs + defaultStepMs),
          rawValue: currentVal,
          stateLabel: meta.label,
          color: meta.color,
        });
      }
    }

    return { rowLabels: labels, segments: segs };
  }, [data.metricsResults, opts.merge_values, panel, tokens]);

  const chartOption = useMemo<TheiaChartOption>(() => {
    const axisBase = buildAxisBaseStyle(tokens);
    const rowHeightFactor =
      typeof opts.row_height === 'number' && opts.row_height > 0 && opts.row_height <= 1
        ? opts.row_height
        : 0.85;

    return {
      animation: false,
      grid: {
        top: 10,
        left: 12,
        right: 12,
        bottom: 10,
        containLabel: true,
      },
      tooltip: {
        ...buildMatteTooltipOption(tokens),
        trigger: 'item',
        formatter: (raw: unknown) => {
          const item = raw as { data?: { segment?: StateSegment } };
          const seg = item?.data?.segment;
          if (!seg) return '';
          const durationSec = Math.max(0, Math.round((seg.endMs - seg.startMs) / 1000));
          const swatch = `<span style="display:inline-block;width:8px;height:8px;border-radius:2px;margin-right:6px;background:${escapeHtml(seg.color)};"></span>`;
          const safeRow = escapeHtml(seg.rowLabel);
          const safeState = escapeHtml(seg.stateLabel);
          const safeDuration = escapeHtml(formatUnitValue(durationSec, 'dtdhms'));
          const safeRange = `${escapeHtml(new Date(seg.startMs).toLocaleTimeString())} – ${escapeHtml(new Date(seg.endMs).toLocaleTimeString())}`;
          return [
            `<div style="font-weight:600;margin-bottom:3px;">${safeRow}</div>`,
            `<div>${swatch}<strong>${safeState}</strong> (${safeDuration})</div>`,
            `<div style="opacity:0.75;margin-top:2px;">${safeRange}</div>`,
          ].join('');
        },
      },
      xAxis: {
        type: 'time',
        ...axisBase,
      },
      yAxis: {
        type: 'category',
        data: rowLabels,
        inverse: true,
        ...axisBase,
        splitLine: { show: false },
      },
      series: [
        {
          type: 'custom',
          renderItem: (_params, api) => {
            const rowIndex = Number(api.value(0));
            const startCoord = api.coord([Number(api.value(1)), rowIndex]);
            const endCoord = api.coord([Number(api.value(2)), rowIndex]);
            const bandSize = api.size ? api.size([0, 1]) : [0, 18];
            const bandHeight = Array.isArray(bandSize) ? Number(bandSize[1]) : 18;
            const rectHeight = Math.max(4, bandHeight * rowHeightFactor);
            const width = Math.max(2, endCoord[0] - startCoord[0]);

            return {
              type: 'rect',
              shape: {
                x: startCoord[0],
                y: startCoord[1] - rectHeight / 2,
                width,
                height: rectHeight,
                r: 2,
              },
              style: api.style(),
            };
          },
          encode: {
            x: [1, 2],
            y: 0,
          },
          data: segments.map((seg) => ({
            value: [seg.rowIndex, seg.startMs, seg.endMs],
            itemStyle: { color: seg.color },
            segment: seg,
          })),
        },
      ],
    };
  }, [opts.row_height, rowLabels, segments, tokens]);

  return (
    <div data-testid={`panel-state-timeline-${panel.id}`} className="h-full w-full">
      <EChartsCanvas
        option={chartOption}
        height={height}
        syncGroup={syncGroup}
        enableTimeDragZoom={Boolean(onBrushRange)}
        onBrushRange={onBrushRange}
        ariaLabel={`${panel.title} state timeline`}
        testId={`echarts-state-timeline-${panel.id}`}
      />
    </div>
  );
}
