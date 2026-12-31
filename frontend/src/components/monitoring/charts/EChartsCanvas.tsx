/**
 * Reusable, React.StrictMode-safe ECharts Canvas wrapper with ResizeObserver 0x0 gating,
 * ref-counted crosshair sync groups, and Grafana-style pointer drag-to-zoom plus datazoom hooks.
 */
import { useEffect, useRef, useState } from 'react';
import {
  connectChartGroup,
  disconnectChartGroup,
  type EChartsInstance,
  initChart,
  type TheiaChartOption,
} from './echartsCore';

export interface EChartsCanvasProps {
  option: TheiaChartOption;
  height?: number | string;
  className?: string;
  syncGroup?: string;
  enableTimeDragZoom?: boolean;
  onBrushRange?: (startIso: string, endIso: string) => void;
  ariaLabel: string;
  testId?: string;
}

interface DragSelection {
  startX: number;
  currentX: number;
}

interface DataZoomEventPayload {
  startValue?: unknown;
  endValue?: unknown;
  batch?: Array<{
    startValue?: unknown;
    endValue?: unknown;
  }>;
}

const MIN_DRAG_ZOOM_PX = 8;
// Reject category indices (0..N) and bogus epoch timestamps prior to 2000-01-01T00:00:00Z.
const MIN_VALID_EPOCH_MS = 946_684_800_000;

function hasNonTimePrimaryXAxis(option: TheiaChartOption): boolean {
  const xAxis = option.xAxis;
  if (!xAxis) return false;
  const primary = Array.isArray(xAxis) ? xAxis[0] : xAxis;
  if (!primary || typeof primary !== 'object' || !('type' in primary)) return false;
  const axisType = (primary as { type?: unknown }).type;
  return typeof axisType === 'string' && axisType !== 'time';
}

function toEpochMs(value: unknown): number | null {
  if (typeof value === 'number' && Number.isFinite(value)) {
    return value >= MIN_VALID_EPOCH_MS ? value : null;
  }
  if (typeof value === 'string' && value.trim().length > 0) {
    const parsed = Date.parse(value);
    if (Number.isFinite(parsed) && parsed >= MIN_VALID_EPOCH_MS) {
      return parsed;
    }
  }
  return null;
}

function resolvePixelToEpochMs(
  chart: EChartsInstance,
  pixelX: number,
  option: TheiaChartOption,
): number | null {
  if (hasNonTimePrimaryXAxis(option)) {
    return null;
  }
  try {
    const raw = chart.convertFromPixel({ xAxisIndex: 0 }, pixelX);
    if (Array.isArray(raw)) {
      return toEpochMs(raw[0]);
    }
    return toEpochMs(raw);
  } catch {
    return null;
  }
}

/** Renders a Canvas-backed ECharts visualization with safe lifecycle and time brush zoom. */
export function EChartsCanvas({
  option,
  height = 240,
  className = '',
  syncGroup,
  enableTimeDragZoom = false,
  onBrushRange,
  ariaLabel,
  testId,
}: EChartsCanvasProps) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const chartRef = useRef<EChartsInstance | null>(null);
  const optionRef = useRef<TheiaChartOption>(option);
  optionRef.current = option;
  const onBrushRangeRef = useRef(onBrushRange);
  onBrushRangeRef.current = onBrushRange;

  const dragRef = useRef<DragSelection | null>(null);
  const [dragSelection, setDragSelection] = useState<DragSelection | null>(null);

  // Mount, ResizeObserver (0x0-guarded), datazoom listener, and StrictMode-safe dispose.
  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;

    const chart = initChart(el);
    chartRef.current = chart;

    let rafId: number | null = null;
    const scheduleResize = () => {
      if (rafId !== null) return;
      rafId = requestAnimationFrame(() => {
        rafId = null;
        const rect = el.getBoundingClientRect();
        if (rect.width <= 0 || rect.height <= 0) {
          return;
        }
        chart.resize();
      });
    };

    let observer: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      observer = new ResizeObserver(scheduleResize);
      observer.observe(el);
    }

    const handleDataZoom = (rawEvent: unknown) => {
      const handler = onBrushRangeRef.current;
      if (!handler || !rawEvent || typeof rawEvent !== 'object') return;
      const event = rawEvent as DataZoomEventPayload;
      const entry = Array.isArray(event.batch) && event.batch.length > 0 ? event.batch[0] : event;
      const startMs = toEpochMs(entry?.startValue);
      const endMs = toEpochMs(entry?.endValue);
      if (startMs === null || endMs === null || endMs <= startMs) {
        return;
      }
      handler(new Date(startMs).toISOString(), new Date(endMs).toISOString());
      chart.dispatchAction({ type: 'dataZoom', start: 0, end: 100 });
    };

    chart.on('datazoom', handleDataZoom);

    return () => {
      if (rafId !== null) {
        cancelAnimationFrame(rafId);
      }
      observer?.disconnect();
      chart.off('datazoom', handleDataZoom);
      chart.dispose();
      if (chartRef.current === chart) {
        chartRef.current = null;
      }
    };
  }, []);

  // Apply ECharts option updates cleanly (default animation: false for dense dashboards).
  useEffect(() => {
    const chart = chartRef.current;
    if (!chart) return;
    const nextOption: TheiaChartOption =
      option.animation === undefined ? { animation: false, ...option } : option;
    chart.setOption(nextOption, { notMerge: true, lazyUpdate: true });
  }, [option]);

  // Ref-counted crosshair sync group membership.
  useEffect(() => {
    const chart = chartRef.current;
    const trimmedGroup = syncGroup?.trim() ?? '';
    if (!chart || !trimmedGroup) return;

    chart.group = trimmedGroup;
    connectChartGroup(trimmedGroup);

    return () => {
      chart.group = '';
      disconnectChartGroup(trimmedGroup);
    };
  }, [syncGroup]);

  // Grafana-style pointer drag-to-zoom on the plot grid via ZRender (no BrushComponent bloat).
  useEffect(() => {
    const chart = chartRef.current;
    if (!chart || !enableTimeDragZoom || !onBrushRange) {
      dragRef.current = null;
      setDragSelection(null);
      return;
    }

    const zr = chart.getZr();
    if (!zr) return;

    const finishDrag = (endX: number) => {
      const current = dragRef.current;
      dragRef.current = null;
      setDragSelection(null);
      if (!current) return;

      const loX = Math.min(current.startX, endX);
      const hiX = Math.max(current.startX, endX);
      if (hiX - loX < MIN_DRAG_ZOOM_PX) {
        return;
      }

      const startMs = resolvePixelToEpochMs(chart, loX, optionRef.current);
      const endMs = resolvePixelToEpochMs(chart, hiX, optionRef.current);
      if (startMs === null || endMs === null || endMs <= startMs) {
        return;
      }

      onBrushRangeRef.current?.(new Date(startMs).toISOString(), new Date(endMs).toISOString());
    };

    const handleMouseDown = (event: { offsetX?: number; offsetY?: number }) => {
      const x = event.offsetX;
      const y = event.offsetY;
      if (typeof x !== 'number' || typeof y !== 'number') return;
      if (!chart.containPixel('grid', [x, y])) return;
      const next: DragSelection = { startX: x, currentX: x };
      dragRef.current = next;
      setDragSelection(next);
    };

    const handleMouseMove = (event: { offsetX?: number }) => {
      const current = dragRef.current;
      if (!current || typeof event.offsetX !== 'number') return;
      const next: DragSelection = { startX: current.startX, currentX: event.offsetX };
      dragRef.current = next;
      setDragSelection(next);
    };

    const handleMouseUp = (event: { offsetX?: number }) => {
      const current = dragRef.current;
      if (!current) return;
      finishDrag(typeof event.offsetX === 'number' ? event.offsetX : current.currentX);
    };

    const handleGlobalOut = () => {
      const current = dragRef.current;
      if (!current) return;
      finishDrag(current.currentX);
    };

    zr.on('mousedown', handleMouseDown);
    zr.on('mousemove', handleMouseMove);
    zr.on('mouseup', handleMouseUp);
    zr.on('globalout', handleGlobalOut);

    return () => {
      zr.off('mousedown', handleMouseDown);
      zr.off('mousemove', handleMouseMove);
      zr.off('mouseup', handleMouseUp);
      zr.off('globalout', handleGlobalOut);
      dragRef.current = null;
      setDragSelection(null);
    };
  }, [enableTimeDragZoom, onBrushRange]);

  const overlayLeft = dragSelection ? Math.min(dragSelection.startX, dragSelection.currentX) : 0;
  const overlayWidth = dragSelection ? Math.abs(dragSelection.currentX - dragSelection.startX) : 0;

  return (
    <div
      className={`relative w-full select-none ${className}`}
      style={{ height: typeof height === 'number' ? `${height}px` : height }}
      data-testid={testId}
    >
      <div ref={containerRef} role="img" aria-label={ariaLabel} className="h-full w-full" />
      {dragSelection && overlayWidth >= 2 && (
        <div
          aria-hidden="true"
          data-testid="echarts-drag-zoom-overlay"
          className="pointer-events-none absolute inset-y-0 z-10 border-x border-primary-border bg-primary-soft"
          style={{
            left: `${overlayLeft}px`,
            width: `${overlayWidth}px`,
          }}
        />
      )}
    </div>
  );
}
