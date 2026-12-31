/**
 * Pure-SVG multi-series preview chart for Metrics Explorer (Milestone 3).
 * Uses ResizeObserver, strictly --theia-* CSS variables (zero hex literals),
 * gap-aware polylines, constant-value padding, pointer crosshair + matte tooltip
 * (zero backdrop-blur), clickable legend toggles, and instant-vector horizontal bars.
 */
import { type PointerEvent, useEffect, useMemo, useRef, useState } from 'react';
import type { MetricsSeries } from '../../api/monitoringDatasources';
import { EmptyState, InlineNotice, Sheet } from '../ui';

export const MAX_CHART_SERIES = 20;

const SERIES_STROKE_VARS = [
  'var(--theia-primary)',
  'var(--theia-info)',
  'var(--theia-area-secondary)',
  'var(--theia-area-tertiary)',
  'var(--theia-status-warning)',
  'var(--theia-status-critical)',
  'var(--theia-status-probing)',
  'var(--theia-status-unknown)',
] as const;

export type MetricUnitHint = 'percent' | 'bps' | 'celsius' | 'volts' | 'number';

export interface MetricsPreviewChartProps {
  series: MetricsSeries[];
  resultType: 'matrix' | 'vector' | 'scalar';
  query?: string;
  loading?: boolean;
}

/** Infers a compact display unit from query text or metric names. */
export function inferMetricUnitHint(
  query: string | undefined,
  series: MetricsSeries[],
): MetricUnitHint {
  const sampleMetric = series[0]?.metric.__name__ ?? '';
  const combined = `${query ?? ''} ${sampleMetric}`.toLowerCase();

  if (combined.includes('percent') || combined.includes('_pct')) {
    return 'percent';
  }
  if (combined.includes('bytes_total') && (combined.includes('* 8') || combined.includes('*8'))) {
    return 'bps';
  }
  if (combined.includes('speed_bps') || combined.includes('_bps')) {
    return 'bps';
  }
  if (combined.includes('temperature_celsius') || combined.includes('_celsius')) {
    return 'celsius';
  }
  if (combined.includes('voltage_volts') || combined.includes('_volts')) {
    return 'volts';
  }
  return 'number';
}

/** Formats a numeric sample value using the inferred unit hint. */
export function formatMetricValue(value: number | null, unit: MetricUnitHint): string {
  if (value === null || !Number.isFinite(value)) {
    return '—';
  }

  const abs = Math.abs(value);

  if (unit === 'percent') {
    return `${abs >= 100 ? value.toFixed(0) : value.toFixed(1)}%`;
  }
  if (unit === 'celsius') {
    return `${value.toFixed(1)} °C`;
  }
  if (unit === 'volts') {
    return `${value.toFixed(2)} V`;
  }
  if (unit === 'bps') {
    if (abs >= 1e9) return `${(value / 1e9).toFixed(2)} Gbps`;
    if (abs >= 1e6) return `${(value / 1e6).toFixed(2)} Mbps`;
    if (abs >= 1e3) return `${(value / 1e3).toFixed(1)} Kbps`;
    return `${value.toFixed(0)} bps`;
  }

  if (abs >= 1e9) return `${(value / 1e9).toFixed(2)}G`;
  if (abs >= 1e6) return `${(value / 1e6).toFixed(2)}M`;
  if (abs >= 1e3) return `${(value / 1e3).toFixed(1)}K`;
  if (abs === 0) return '0';
  if (abs < 0.01) return value.toExponential(1);
  if (Number.isInteger(value)) return value.toLocaleString();
  return value.toFixed(2);
}

/** Builds a concise, deterministic display label for a time series. */
export function formatSeriesLabel(metric: Record<string, string>, index: number): string {
  const name = metric.__name__ ?? '';
  const preferredKeys = ['hostname', 'if_name', 'device_id', 'sensor_name', 'instance', 'job'];
  const entries = Object.entries(metric)
    .filter(([k]) => k !== '__name__')
    .sort(([a], [b]) => {
      const ia = preferredKeys.indexOf(a);
      const ib = preferredKeys.indexOf(b);
      if (ia !== -1 && ib !== -1) return ia - ib;
      if (ia !== -1) return -1;
      if (ib !== -1) return 1;
      return a.localeCompare(b);
    });

  if (entries.length === 0) {
    return name || `series_${index + 1}`;
  }

  const labelSummary = entries
    .slice(0, 3)
    .map(([k, v]) => `${k}="${v}"`)
    .join(', ');
  return name ? `${name}{${labelSummary}}` : `{${labelSummary}}`;
}

function formatAxisTime(tsMs: number, spanMs: number): string {
  const date = new Date(tsMs);
  if (Number.isNaN(date.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  if (spanMs >= 36 * 3600_000) {
    return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
  }
  return `${pad(date.getHours())}:${pad(date.getMinutes())}${spanMs <= 15 * 60_000 ? `:${pad(date.getSeconds())}` : ''}`;
}

function formatTooltipTimestamp(tsMs: number): string {
  const date = new Date(tsMs);
  if (Number.isNaN(date.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}

const PLOT_HEIGHT = 260;
const PADDING = { top: 16, right: 16, bottom: 28, left: 68 };

/** Renders either a pure-SVG multi-series line plot (range) or horizontal bar summary (instant). */
export function MetricsPreviewChart({
  series,
  resultType,
  query,
  loading = false,
}: MetricsPreviewChartProps) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const [containerWidth, setContainerWidth] = useState(720);
  const [hiddenIndices, setHiddenIndices] = useState<Set<number>>(() => new Set());
  const [hoverTs, setHoverTs] = useState<number | null>(null);

  // Reset hidden series & hover state when a new result arrives.
  useEffect(() => {
    setHiddenIndices(new Set());
    setHoverTs(null);
  }, [series, resultType]);

  const unitHint = useMemo(() => inferMetricUnitHint(query, series), [query, series]);
  const truncatedSeries = series.length > MAX_CHART_SERIES;
  const plottedSeries = useMemo(() => series.slice(0, MAX_CHART_SERIES), [series]);
  const isInstantResult = resultType === 'vector' || resultType === 'scalar';
  const hasRangeContainer = !isInstantResult && plottedSeries.length > 0;

  // Observe container width cleanly (gracefully skipped in environments without ResizeObserver).
  useEffect(() => {
    if (!hasRangeContainer) {
      return;
    }
    const el = containerRef.current;
    if (!el || typeof ResizeObserver === 'undefined') {
      return;
    }
    const updateWidth = () => {
      const next = Math.round(el.getBoundingClientRect().width);
      if (next > 120) {
        setContainerWidth(next);
      }
    };
    updateWidth();
    const observer = new ResizeObserver(updateWidth);
    observer.observe(el);
    return () => observer.disconnect();
  }, [hasRangeContainer]);

  const toggleSeries = (idx: number) => {
    setHiddenIndices((prev) => {
      const next = new Set(prev);
      if (next.has(idx)) {
        next.delete(idx);
      } else {
        next.add(idx);
      }
      return next;
    });
  };

  // Range matrix pure-SVG multi-series line chart data (always computed before early return to satisfy Rules of Hooks).
  const chartData = useMemo(() => {
    if (isInstantResult) return null;
    const visibleIndices: number[] = [];
    const timestampsSet = new Set<number>();
    let minTs = Number.POSITIVE_INFINITY;
    let maxTs = Number.NEGATIVE_INFINITY;
    let minVal = Number.POSITIVE_INFINITY;
    let maxVal = Number.NEGATIVE_INFINITY;

    plottedSeries.forEach((s, idx) => {
      if (hiddenIndices.has(idx)) return;
      visibleIndices.push(idx);
      for (const pt of s.values) {
        timestampsSet.add(pt.timestampMs);
        if (pt.timestampMs < minTs) minTs = pt.timestampMs;
        if (pt.timestampMs > maxTs) maxTs = pt.timestampMs;
        if (pt.value !== null && Number.isFinite(pt.value)) {
          if (pt.value < minVal) minVal = pt.value;
          if (pt.value > maxVal) maxVal = pt.value;
        }
      }
    });

    const sortedTimestamps = Array.from(timestampsSet).sort((a, b) => a - b);
    const hasPoints =
      sortedTimestamps.length > 0 &&
      Number.isFinite(minVal) &&
      Number.isFinite(maxVal) &&
      Number.isFinite(minTs) &&
      Number.isFinite(maxTs);

    if (!hasPoints) {
      return null;
    }

    // Pad constant-value series so horizontal lines sit centered cleanly.
    let yMin = minVal;
    let yMax = maxVal;
    if (yMin === yMax) {
      const pad = Math.max(1, Math.abs(yMin) * 0.1);
      yMin -= pad;
      yMax += pad;
    } else {
      const span = yMax - yMin;
      yMin -= span * 0.05;
      yMax += span * 0.05;
    }

    // Pad single-timestamp series so it centers horizontally.
    let xMin = minTs;
    let xMax = maxTs;
    if (xMin === xMax) {
      xMin -= 30_000;
      xMax += 30_000;
    }

    return {
      visibleIndices,
      sortedTimestamps,
      xMin,
      xMax,
      yMin,
      yMax,
    };
  }, [hiddenIndices, isInstantResult, plottedSeries]);

  const innerWidth = Math.max(120, containerWidth - PADDING.left - PADDING.right);
  const innerHeight = PLOT_HEIGHT - PADDING.top - PADDING.bottom;

  const scaleX = (tsMs: number): number => {
    if (!chartData) return PADDING.left;
    return (
      PADDING.left + ((tsMs - chartData.xMin) / (chartData.xMax - chartData.xMin)) * innerWidth
    );
  };

  const scaleY = (val: number): number => {
    if (!chartData) return PADDING.top + innerHeight;
    return (
      PADDING.top +
      innerHeight -
      ((val - chartData.yMin) / (chartData.yMax - chartData.yMin)) * innerHeight
    );
  };

  const hoverDetails = useMemo(() => {
    if (hoverTs === null || !chartData) return null;
    const rows: Array<{
      idx: number;
      label: string;
      stroke: string;
      value: number | null;
      cy: number | null;
    }> = [];

    for (const idx of chartData.visibleIndices) {
      const s = plottedSeries[idx];
      const match = s.values.find((pt) => pt.timestampMs === hoverTs);
      const val = match?.value ?? null;
      const cy =
        val !== null && Number.isFinite(val)
          ? PADDING.top +
            innerHeight -
            ((val - chartData.yMin) / (chartData.yMax - chartData.yMin)) * innerHeight
          : null;
      rows.push({
        idx,
        label: formatSeriesLabel(s.metric, idx),
        stroke: SERIES_STROKE_VARS[idx % SERIES_STROKE_VARS.length],
        value: val,
        cy,
      });
    }

    const cx =
      PADDING.left + ((hoverTs - chartData.xMin) / (chartData.xMax - chartData.xMin)) * innerWidth;
    return { tsMs: hoverTs, cx, rows };
  }, [chartData, hoverTs, innerHeight, innerWidth, plottedSeries]);

  const yTicks = useMemo(() => {
    if (!chartData) return [];
    const count = 4;
    const ticks: number[] = [];
    for (let i = 0; i <= count; i += 1) {
      ticks.push(chartData.yMin + ((chartData.yMax - chartData.yMin) * i) / count);
    }
    return ticks;
  }, [chartData]);

  const xTicks = useMemo(() => {
    if (!chartData) return [];
    const count = Math.min(5, Math.max(2, Math.floor(innerWidth / 120)));
    const ticks: number[] = [];
    for (let i = 0; i <= count; i += 1) {
      ticks.push(chartData.xMin + ((chartData.xMax - chartData.xMin) * i) / count);
    }
    return ticks;
  }, [chartData, innerWidth]);

  // Instant vector / scalar horizontal bar summary.
  if (isInstantResult) {
    const items = plottedSeries.map((s, idx) => {
      const latest = s.values[s.values.length - 1];
      return {
        idx,
        label: formatSeriesLabel(s.metric, idx),
        value: latest?.value ?? null,
        stroke: SERIES_STROKE_VARS[idx % SERIES_STROKE_VARS.length],
      };
    });
    const maxAbs = items.reduce(
      (acc, item) => (item.value !== null ? Math.max(acc, Math.abs(item.value)) : acc),
      0,
    );

    return (
      <Sheet padded className="space-y-3" data-testid="metrics-preview-chart">
        <div className="flex items-center justify-between gap-2">
          <h3 className="text-xs font-semibold text-on-bg">Instant Value Summary</h3>
          <span className="font-mono text-[11px] theia-tabular text-on-bg-muted">
            {series.length} {series.length === 1 ? 'series' : 'series'}
          </span>
        </div>

        {truncatedSeries && (
          <InlineNotice tone="info">
            Showing the first {MAX_CHART_SERIES} of {series.length} returned series. Refine your
            selector or aggregation to narrow the result set.
          </InlineNotice>
        )}

        {items.length === 0 ? (
          <EmptyState
            icon="speed"
            title={loading ? 'Running query...' : 'No instant values returned'}
            description="Run a PromQL query or adjust your label filters to inspect live metric values."
          />
        ) : (
          <div className="space-y-2">
            {items.map((item) => {
              const pct =
                item.value !== null && maxAbs > 0
                  ? Math.max(2, Math.min(100, (Math.abs(item.value) / maxAbs) * 100))
                  : 0;
              return (
                <div key={`${item.idx}-${item.label}`} className="space-y-1">
                  <div className="flex items-baseline justify-between gap-3 text-xs">
                    <span className="min-w-0 truncate font-mono text-on-bg-secondary">
                      {item.label}
                    </span>
                    <span className="shrink-0 font-mono font-medium theia-tabular text-on-bg">
                      {formatMetricValue(item.value, unitHint)}
                    </span>
                  </div>
                  <div className="h-2 w-full overflow-hidden rounded bg-surface-container">
                    <div
                      className="h-full rounded transition-[width] duration-150 motion-reduce:transition-none"
                      style={{
                        width: `${pct}%`,
                        backgroundColor: item.stroke,
                      }}
                    />
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </Sheet>
    );
  }

  const handlePointerMove = (event: PointerEvent<SVGSVGElement>) => {
    if (!chartData || chartData.sortedTimestamps.length === 0) return;
    const rect = event.currentTarget.getBoundingClientRect();
    const relX = rect.width > 0 ? ((event.clientX - rect.left) / rect.width) * containerWidth : 0;
    if (relX < PADDING.left || relX > PADDING.left + innerWidth) {
      setHoverTs(null);
      return;
    }
    const targetTs =
      chartData.xMin + ((relX - PADDING.left) / innerWidth) * (chartData.xMax - chartData.xMin);

    // Binary search nearest timestamp.
    const tsList = chartData.sortedTimestamps;
    let lo = 0;
    let hi = tsList.length - 1;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (tsList[mid] < targetTs) lo = mid + 1;
      else hi = mid;
    }
    let best = tsList[lo];
    if (lo > 0 && Math.abs(tsList[lo - 1] - targetTs) < Math.abs(best - targetTs)) {
      best = tsList[lo - 1];
    }
    setHoverTs(best);
  };

  return (
    <Sheet padded className="space-y-3" data-testid="metrics-preview-chart">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-xs font-semibold text-on-bg">Time-Series Preview</h3>
        <span className="font-mono text-[11px] theia-tabular text-on-bg-muted">
          {series.length} {series.length === 1 ? 'series' : 'series'}
        </span>
      </div>

      {truncatedSeries && (
        <InlineNotice tone="info">
          Plotted the first {MAX_CHART_SERIES} of {series.length} returned series. Use a narrower
          selector or aggregation to inspect additional series.
        </InlineNotice>
      )}

      {plottedSeries.length === 0 ? (
        <EmptyState
          icon="speed"
          title={loading ? 'Running query...' : 'No time-series data returned'}
          description="Execute a PromQL query or broaden your time range to inspect metrics."
        />
      ) : (
        <>
          <div ref={containerRef} className="relative w-full">
            {chartData ? (
              <svg
                role="img"
                aria-label="Metrics time-series chart"
                width={containerWidth}
                height={PLOT_HEIGHT}
                viewBox={`0 0 ${containerWidth} ${PLOT_HEIGHT}`}
                onPointerMove={handlePointerMove}
                onPointerLeave={() => setHoverTs(null)}
                className="block w-full select-none overflow-visible"
              >
                {/* Horizontal grid lines & Y-axis labels */}
                {yTicks.map((val) => {
                  const y = scaleY(val);
                  return (
                    <g key={`y-${val.toFixed(6)}`}>
                      <line
                        x1={PADDING.left}
                        x2={PADDING.left + innerWidth}
                        y1={y}
                        y2={y}
                        stroke="var(--theia-outline)"
                        strokeDasharray="2 3"
                        strokeWidth={1}
                      />
                      <text
                        x={PADDING.left - 8}
                        y={y + 3.5}
                        textAnchor="end"
                        fill="var(--theia-text-muted)"
                        className="font-mono text-[10px] theia-tabular"
                      >
                        {formatMetricValue(val, unitHint)}
                      </text>
                    </g>
                  );
                })}

                {/* X-axis baseline & time ticks */}
                <line
                  x1={PADDING.left}
                  x2={PADDING.left + innerWidth}
                  y1={PADDING.top + innerHeight}
                  y2={PADDING.top + innerHeight}
                  stroke="var(--theia-outline)"
                  strokeWidth={1}
                />
                {xTicks.map((ts, i) => {
                  const x = scaleX(ts);
                  return (
                    <text
                      key={`x-${Math.round(ts)}`}
                      x={x}
                      y={PLOT_HEIGHT - 8}
                      textAnchor={i === 0 ? 'start' : i === xTicks.length - 1 ? 'end' : 'middle'}
                      fill="var(--theia-text-muted)"
                      className="font-mono text-[10px] theia-tabular"
                    >
                      {formatAxisTime(ts, chartData.xMax - chartData.xMin)}
                    </text>
                  );
                })}

                {/* Series polylines with NaN/null gap breaks */}
                {chartData.visibleIndices.map((idx) => {
                  const s = plottedSeries[idx];
                  const stroke = SERIES_STROKE_VARS[idx % SERIES_STROKE_VARS.length];
                  const segments: string[] = [];
                  const isolatedDots: Array<{ x: number; y: number }> = [];
                  let currentSegment: Array<{ x: number; y: number }> = [];

                  const flushSegment = () => {
                    if (currentSegment.length === 1) {
                      isolatedDots.push(currentSegment[0]);
                    } else if (currentSegment.length > 1) {
                      const d = currentSegment
                        .map(
                          (pt, pIdx) =>
                            `${pIdx === 0 ? 'M' : 'L'}${pt.x.toFixed(1)},${pt.y.toFixed(1)}`,
                        )
                        .join(' ');
                      segments.push(d);
                    }
                    currentSegment = [];
                  };

                  for (const pt of s.values) {
                    if (pt.value === null || !Number.isFinite(pt.value)) {
                      flushSegment();
                    } else {
                      currentSegment.push({ x: scaleX(pt.timestampMs), y: scaleY(pt.value) });
                    }
                  }
                  flushSegment();

                  return (
                    <g key={`series-${idx}`}>
                      {segments.map((d) => (
                        <path
                          key={`seg-${d}`}
                          d={d}
                          fill="none"
                          stroke={stroke}
                          strokeWidth={1.75}
                          strokeLinejoin="round"
                          strokeLinecap="round"
                        />
                      ))}
                      {isolatedDots.map((dot) => (
                        <circle
                          key={`dot-${dot.x.toFixed(1)}-${dot.y.toFixed(1)}`}
                          cx={dot.x}
                          cy={dot.y}
                          r={2.5}
                          fill={stroke}
                        />
                      ))}
                    </g>
                  );
                })}

                {/* Vertical pointer crosshair & highlighted points */}
                {hoverDetails && (
                  <g>
                    <line
                      x1={hoverDetails.cx}
                      x2={hoverDetails.cx}
                      y1={PADDING.top}
                      y2={PADDING.top + innerHeight}
                      stroke="var(--theia-outline-strong)"
                      strokeWidth={1}
                    />
                    {hoverDetails.rows.map(
                      (row) =>
                        row.cy !== null && (
                          <circle
                            key={`hover-dot-${row.idx}`}
                            cx={hoverDetails.cx}
                            cy={row.cy}
                            r={3.5}
                            fill={row.stroke}
                            stroke="var(--theia-surface)"
                            strokeWidth={1.5}
                          />
                        ),
                    )}
                  </g>
                )}
              </svg>
            ) : (
              <div className="flex h-[260px] items-center justify-center rounded-lg border border-outline bg-surface-container/40 text-xs text-on-bg-muted">
                All series are hidden. Click a legend item below to show it again.
              </div>
            )}

            {/* Opaque matte pointer tooltip */}
            {hoverDetails && (
              <div
                role="tooltip"
                className="pointer-events-none absolute top-2 z-20 max-w-xs rounded-lg border border-outline-strong bg-elevated px-3 py-2 text-xs shadow-floating"
                style={{
                  left:
                    hoverDetails.cx > containerWidth * 0.62
                      ? Math.max(8, hoverDetails.cx - 240)
                      : Math.min(containerWidth - 220, hoverDetails.cx + 12),
                }}
              >
                <div className="mb-1 border-b border-outline pb-1 font-mono text-[11px] font-semibold theia-tabular text-on-bg">
                  {formatTooltipTimestamp(hoverDetails.tsMs)}
                </div>
                <div className="space-y-1">
                  {hoverDetails.rows.slice(0, 8).map((row) => (
                    <div key={`tip-${row.idx}`} className="flex items-center justify-between gap-3">
                      <span className="flex min-w-0 items-center gap-1.5">
                        <span
                          aria-hidden="true"
                          className="h-2 w-2 shrink-0 rounded-full"
                          style={{ backgroundColor: row.stroke }}
                        />
                        <span className="truncate font-mono text-[11px] text-on-bg-secondary">
                          {row.label}
                        </span>
                      </span>
                      <span className="shrink-0 font-mono text-[11px] font-medium theia-tabular text-on-bg">
                        {formatMetricValue(row.value, unitHint)}
                      </span>
                    </div>
                  ))}
                  {hoverDetails.rows.length > 8 && (
                    <div className="font-mono text-[10px] text-on-bg-muted">
                      +{hoverDetails.rows.length - 8} more series
                    </div>
                  )}
                </div>
              </div>
            )}
          </div>

          {/* Clickable legend pills */}
          <div
            role="group"
            aria-label="Chart series legend"
            className="flex flex-wrap items-center gap-1.5 border-t border-outline pt-2.5"
          >
            {plottedSeries
              .map((s, idx) => ({
                idx,
                stroke: SERIES_STROKE_VARS[idx % SERIES_STROKE_VARS.length],
                label: formatSeriesLabel(s.metric, idx),
              }))
              .map((item) => {
                const hidden = hiddenIndices.has(item.idx);
                return (
                  <button
                    key={`legend-${item.idx}-${item.label}`}
                    type="button"
                    aria-pressed={!hidden}
                    onClick={() => toggleSeries(item.idx)}
                    className={`inline-flex max-w-[260px] items-center gap-1.5 rounded border px-2 py-0.5 font-mono text-[11px] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                      hidden
                        ? 'border-outline bg-surface text-on-bg-muted opacity-55'
                        : 'border-outline bg-surface-container text-on-bg hover:border-outline-strong'
                    }`}
                  >
                    <span
                      aria-hidden="true"
                      className="h-2 w-2 shrink-0 rounded-full"
                      style={{ backgroundColor: item.stroke }}
                    />
                    <span className="truncate">{item.label}</span>
                  </button>
                );
              })}
          </div>
        </>
      )}
    </Sheet>
  );
}
