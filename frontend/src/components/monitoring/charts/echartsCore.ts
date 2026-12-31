/**
 * Tree-shaken ECharts Canvas core registering strictly the 14 modules required by
 * Theia Milestone 4 dashboards, plus ref-counted crosshair group synchronization.
 */
import {
  BarChart,
  type BarSeriesOption,
  CustomChart,
  type CustomSeriesOption,
  GaugeChart,
  type GaugeSeriesOption,
  HeatmapChart,
  type HeatmapSeriesOption,
  LineChart,
  type LineSeriesOption,
} from 'echarts/charts';
import {
  AxisPointerComponent,
  type AxisPointerComponentOption,
  DataZoomComponent,
  type DataZoomComponentOption,
  GridComponent,
  type GridComponentOption,
  LegendComponent,
  type LegendComponentOption,
  MarkAreaComponent,
  type MarkAreaComponentOption,
  MarkLineComponent,
  type MarkLineComponentOption,
  TooltipComponent,
  type TooltipComponentOption,
  VisualMapComponent,
  type VisualMapComponentOption,
} from 'echarts/components';
import * as echarts from 'echarts/core';
import { CanvasRenderer } from 'echarts/renderers';

echarts.use([
  LineChart,
  BarChart,
  GaugeChart,
  HeatmapChart,
  CustomChart,
  GridComponent,
  TooltipComponent,
  LegendComponent,
  AxisPointerComponent,
  DataZoomComponent,
  MarkLineComponent,
  MarkAreaComponent,
  VisualMapComponent,
  CanvasRenderer,
]);

export type TheiaChartOption = echarts.ComposeOption<
  | LineSeriesOption
  | BarSeriesOption
  | GaugeSeriesOption
  | HeatmapSeriesOption
  | CustomSeriesOption
  | GridComponentOption
  | TooltipComponentOption
  | LegendComponentOption
  | AxisPointerComponentOption
  | DataZoomComponentOption
  | MarkLineComponentOption
  | MarkAreaComponentOption
  | VisualMapComponentOption
>;

export type EChartsInstance = echarts.ECharts;

const connectedGroupRefCounts = new Map<string, number>();

/** Initializes (or reuses) a Canvas-backed ECharts instance on a DOM node. */
export function initChart(dom: HTMLElement): EChartsInstance {
  return echarts.getInstanceByDom(dom) ?? echarts.init(dom, undefined, { renderer: 'canvas' });
}

/**
 * Registers a chart membership in a synchronized crosshair group and connects the group.
 * Ref-counted so disconnecting one unmounting panel does not sever remaining sibling panels.
 */
export function connectChartGroup(groupId: string): void {
  const trimmed = groupId.trim();
  if (!trimmed) return;
  const nextCount = (connectedGroupRefCounts.get(trimmed) ?? 0) + 1;
  connectedGroupRefCounts.set(trimmed, nextCount);
  echarts.connect(trimmed);
}

/** Decrements a crosshair group's ref-count and disconnects only when the last member leaves. */
export function disconnectChartGroup(groupId: string): void {
  const trimmed = groupId.trim();
  if (!trimmed) return;
  const current = connectedGroupRefCounts.get(trimmed) ?? 0;
  if (current <= 1) {
    connectedGroupRefCounts.delete(trimmed);
    echarts.disconnect(trimmed);
    return;
  }
  connectedGroupRefCounts.set(trimmed, current - 1);
}

/** Returns the active member count for a synchronized crosshair group (for tests/diagnostics). */
export function getChartGroupCount(groupId: string): number {
  return connectedGroupRefCounts.get(groupId.trim()) ?? 0;
}

export { echarts };
