/**
 * Pure-SVG inline sparkline for Device and Link inspector History previews.
 * Uses zero ECharts and zero ResizeObserver so Canvas bundle size and FPS remain unaffected.
 */
import { memo, useMemo } from 'react';
import type { MetricsSeriesPoint } from '../../api/monitoringDatasources';
import { Skeleton } from '../ui';
import { formatMetricValue, type MetricUnitHint } from './MetricsPreviewChart';

export type ChartColorSlot = 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8;

export interface InlineSparklineProps {
  label: string;
  points: ReadonlyArray<MetricsSeriesPoint>;
  unit: MetricUnitHint;
  colorSlot?: ChartColorSlot;
  loading?: boolean;
  error?: string | null;
  emptyLabel?: string;
  minFloor?: number;
  maxCeil?: number;
}

const VIEW_WIDTH = 240;
const VIEW_HEIGHT = 56;
const PAD_TOP = 4;
const PAD_BOTTOM = 4;
const PLOT_BASELINE = VIEW_HEIGHT - PAD_BOTTOM;
const INNER_HEIGHT = VIEW_HEIGHT - PAD_TOP - PAD_BOTTOM;

type SparklineSegment =
  | { kind: 'dot'; key: string; x: number; y: number }
  | { kind: 'line'; key: string; lineD: string; areaD: string };

interface SparklineGeometry {
  min: number;
  avg: number;
  latest: number;
  segments: SparklineSegment[];
  lastPoint: { x: number; y: number };
}

function buildSparklineGeometry(
  points: ReadonlyArray<MetricsSeriesPoint>,
  minFloor?: number,
  maxCeil?: number,
): SparklineGeometry | null {
  let min = Number.POSITIVE_INFINITY;
  let max = Number.NEGATIVE_INFINITY;
  let sum = 0;
  let count = 0;
  let latest = Number.NaN;
  let tMin = Number.POSITIVE_INFINITY;
  let tMax = Number.NEGATIVE_INFINITY;

  const rawSegments: Array<Array<{ ts: number; val: number }>> = [];
  let current: Array<{ ts: number; val: number }> = [];

  for (const pt of points) {
    if (pt.value === null || !Number.isFinite(pt.value) || !Number.isFinite(pt.timestampMs)) {
      if (current.length > 0) {
        rawSegments.push(current);
        current = [];
      }
      continue;
    }

    const val = pt.value;
    const ts = pt.timestampMs;
    if (val < min) min = val;
    if (val > max) max = val;
    if (ts < tMin) tMin = ts;
    if (ts > tMax) tMax = ts;
    sum += val;
    count += 1;
    latest = val;
    current.push({ ts, val });
  }
  if (current.length > 0) {
    rawSegments.push(current);
  }

  if (count === 0) {
    return null;
  }

  let yMin = min;
  let yMax = max;
  if (yMin === yMax) {
    const pad = Math.max(Math.abs(yMin) * 0.1, 1);
    yMin = minFloor !== undefined ? Math.max(minFloor, yMin - pad) : yMin - pad;
    yMax = maxCeil !== undefined ? Math.min(maxCeil, yMax + pad) : yMax + pad;
    if (yMin === yMax) {
      yMin -= 1;
      yMax += 1;
    }
  }

  const ySpan = yMax - yMin;
  const tSpan = tMax - tMin;
  const scaleX = (ts: number): number =>
    tSpan === 0 ? VIEW_WIDTH / 2 : ((ts - tMin) / tSpan) * VIEW_WIDTH;
  const scaleY = (val: number): number =>
    PAD_TOP + INNER_HEIGHT - ((val - yMin) / ySpan) * INNER_HEIGHT;

  const segments: SparklineSegment[] = [];
  let lastPoint = { x: VIEW_WIDTH / 2, y: PLOT_BASELINE };

  for (const seg of rawSegments) {
    if (seg.length === 1) {
      const x = scaleX(seg[0].ts);
      const y = scaleY(seg[0].val);
      segments.push({ kind: 'dot', key: `dot-${seg[0].ts}-${x.toFixed(1)}`, x, y });
      lastPoint = { x, y };
      continue;
    }

    const coords = seg.map((pt) => ({ x: scaleX(pt.ts), y: scaleY(pt.val) }));
    const lineD = coords
      .map((pt, idx) => `${idx === 0 ? 'M' : 'L'}${pt.x.toFixed(1)},${pt.y.toFixed(1)}`)
      .join(' ');
    const first = coords[0];
    const last = coords[coords.length - 1];
    const areaD = `M${first.x.toFixed(1)},${PLOT_BASELINE} ${coords
      .map((pt) => `L${pt.x.toFixed(1)},${pt.y.toFixed(1)}`)
      .join(' ')} L${last.x.toFixed(1)},${PLOT_BASELINE} Z`;

    segments.push({
      kind: 'line',
      key: `line-${seg[0].ts}-${seg[seg.length - 1].ts}`,
      lineD,
      areaD,
    });
    lastPoint = last;
  }

  return {
    min,
    avg: sum / count,
    latest,
    segments,
    lastPoint,
  };
}

/** Renders a compact pure-SVG sparkline card with Min/Avg/Latest tabular telemetry. */
export const InlineSparkline = memo(function InlineSparkline({
  label,
  points,
  unit,
  colorSlot = 1,
  loading = false,
  error = null,
  emptyLabel = 'No data',
  minFloor,
  maxCeil,
}: InlineSparklineProps) {
  const geometry = useMemo(
    () => buildSparklineGeometry(points, minFloor, maxCeil),
    [points, minFloor, maxCeil],
  );
  const strokeVar = `var(--theia-chart-${colorSlot}, var(--theia-primary))`;

  return (
    <div className="rounded-md border border-outline-subtle bg-surface-container px-2.5 py-2">
      <div className="mb-1.5 flex items-baseline justify-between gap-2">
        <span className="truncate text-xs font-medium text-on-bg-secondary">{label}</span>
        <span className="shrink-0 font-mono text-xs font-semibold theia-tabular text-on-bg">
          {loading ? '—' : formatMetricValue(geometry?.latest ?? null, unit)}
        </span>
      </div>

      {loading ? (
        <Skeleton className="h-14 w-full" />
      ) : error ? (
        <div className="flex h-14 items-center text-[11px] text-status-down">{error}</div>
      ) : !geometry ? (
        <div className="flex h-14 items-center justify-center text-[11px] text-on-bg-muted">
          {emptyLabel}
        </div>
      ) : (
        <svg
          className="block h-14 w-full"
          viewBox={`0 0 ${VIEW_WIDTH} ${VIEW_HEIGHT}`}
          preserveAspectRatio="none"
          aria-hidden="true"
        >
          {geometry.segments.map((seg) =>
            seg.kind === 'dot' ? (
              <circle key={seg.key} cx={seg.x} cy={seg.y} r={2.25} fill={strokeVar} />
            ) : (
              <g key={seg.key}>
                <path d={seg.areaD} fill={strokeVar} fillOpacity={0.14} stroke="none" />
                <path
                  d={seg.lineD}
                  fill="none"
                  stroke={strokeVar}
                  strokeWidth={1.75}
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  vectorEffect="non-scaling-stroke"
                />
              </g>
            ),
          )}
          <circle cx={geometry.lastPoint.x} cy={geometry.lastPoint.y} r={2.5} fill={strokeVar} />
        </svg>
      )}

      <div className="mt-1.5 flex items-center justify-between gap-2 font-mono text-[11px] theia-tabular text-on-bg-secondary">
        <span>Min {loading ? '—' : formatMetricValue(geometry?.min ?? null, unit)}</span>
        <span>Avg {loading ? '—' : formatMetricValue(geometry?.avg ?? null, unit)}</span>
        <span>Latest {loading ? '—' : formatMetricValue(geometry?.latest ?? null, unit)}</span>
      </div>
    </div>
  );
});
