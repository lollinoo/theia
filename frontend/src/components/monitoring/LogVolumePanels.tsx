/**
 * Renders the stacked Log Volume Histogram (with click/pointer-drag time-window zoom and
 * matte tooltip) and the Top Breakdown horizontal bar gauge (Topics / Devices / Severities).
 * Strictly uses --theia-* CSS custom properties with zero external charting dependencies.
 */
import { useCallback, useMemo, useState } from 'react';
import type {
  LogAggregationsResponse,
  LogHistogramGroupBy,
  LogHistogramResponse,
  LogSeverity,
  LogStatBucket,
} from '../../api/monitoringLogs';
import {
  Button,
  type OperationalGlyphStatus,
  Sheet,
  SheetHeader,
  Skeleton,
  StatusGlyph,
} from '../ui';

export type BreakdownMode = 'topics' | 'devices' | 'severities';

export interface LogVolumePanelsProps {
  histogram: LogHistogramResponse | null;
  aggregations: LogAggregationsResponse | null;
  groupBy: LogHistogramGroupBy;
  onGroupByChange: (next: LogHistogramGroupBy) => void;
  loading: boolean;
  isZoomed: boolean;
  onZoomRange: (startIso: string, endIso: string) => void;
  onResetZoom: () => void;
  onFilterTopic: (topic: string) => void;
  onFilterSeverity: (severity: LogSeverity) => void;
  onFilterDevice: (deviceId: string) => void;
}

const SEVERITY_CSS_VAR: Record<string, string> = {
  critical: 'var(--theia-status-critical)',
  error: 'var(--theia-status-down)',
  warning: 'var(--theia-status-warning)',
  info: 'var(--theia-info)',
  debug: 'var(--theia-status-unknown)',
};

const SEVERITY_GLYPH: Record<LogSeverity, OperationalGlyphStatus> = {
  critical: 'critical',
  error: 'down',
  warning: 'warning',
  info: 'probing',
  debug: 'unknown',
};

const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function isFilterableDeviceId(key: string): boolean {
  const trimmed = key.trim();
  return trimmed.length > 0 && trimmed.toLowerCase() !== 'other' && UUID_PATTERN.test(trimmed);
}

const SERIES_PALETTE = [
  'var(--theia-primary)',
  'var(--theia-info)',
  'var(--theia-area-secondary)',
  'var(--theia-area-tertiary)',
  'var(--theia-status-warning)',
  'var(--theia-status-critical)',
  'var(--theia-status-probing)',
  'var(--theia-status-unknown)',
];

function colorForSeries(key: string, index: number, isSeverity: boolean): string {
  if (isSeverity) {
    return SEVERITY_CSS_VAR[key.toLowerCase()] ?? 'var(--theia-status-unknown)';
  }
  return SERIES_PALETTE[index % SERIES_PALETTE.length];
}

function formatBucketLabel(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return iso;
  }
  return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
}

function formatBucketDateTime(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return iso;
  }
  return date.toLocaleString([], {
    month: 'short',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
}

function isLogSeverity(value: string): value is LogSeverity {
  return (
    value === 'critical' ||
    value === 'error' ||
    value === 'warning' ||
    value === 'info' ||
    value === 'debug'
  );
}

/** Renders the 12-column Log Volume stacked histogram and Top Breakdown bar gauge. */
export function LogVolumePanels({
  histogram,
  aggregations,
  groupBy,
  onGroupByChange,
  loading,
  isZoomed,
  onZoomRange,
  onResetZoom,
  onFilterTopic,
  onFilterSeverity,
  onFilterDevice,
}: LogVolumePanelsProps) {
  const [breakdownMode, setBreakdownMode] = useState<BreakdownMode>('topics');
  const [hoveredBucketIndex, setHoveredBucketIndex] = useState<number | null>(null);
  const [dragStartIndex, setDragStartIndex] = useState<number | null>(null);
  const [dragCurrentIndex, setDragCurrentIndex] = useState<number | null>(null);

  const timestamps = histogram?.timestamps ?? [];
  const series = histogram?.series ?? [];
  const stepSeconds = Math.max(1, histogram?.step_seconds ?? 60);

  const bucketTotals = useMemo(() => {
    return timestamps.map((_, idx) => {
      let total = 0;
      for (const s of series) {
        total += s.values[idx] ?? 0;
      }
      return total;
    });
  }, [series, timestamps]);

  const maxBucketTotal = useMemo(() => {
    let max = 0;
    for (const total of bucketTotals) {
      if (total > max) max = total;
    }
    return Math.max(1, max);
  }, [bucketTotals]);

  const commitZoom = useCallback(
    (startIdx: number, endIdx: number) => {
      if (timestamps.length === 0) return;
      const lo = Math.max(0, Math.min(startIdx, endIdx));
      const hi = Math.min(timestamps.length - 1, Math.max(startIdx, endIdx));
      const startIso = timestamps[lo];
      const endAnchor = timestamps[hi];
      if (!startIso || !endAnchor) return;
      const endMs = Date.parse(endAnchor) + stepSeconds * 1000;
      if (!Number.isFinite(endMs)) return;
      onZoomRange(startIso, new Date(endMs).toISOString());
    },
    [onZoomRange, stepSeconds, timestamps],
  );

  const handlePointerUp = useCallback(() => {
    if (dragStartIndex !== null && dragCurrentIndex !== null) {
      commitZoom(dragStartIndex, dragCurrentIndex);
    }
    setDragStartIndex(null);
    setDragCurrentIndex(null);
  }, [commitZoom, dragCurrentIndex, dragStartIndex]);

  const handleLegendClick = useCallback(
    (key: string) => {
      if (!key) return;
      if (groupBy === 'topic') {
        onFilterTopic(key);
      } else if (groupBy === 'severity' && isLogSeverity(key)) {
        onFilterSeverity(key);
      } else if (groupBy === 'device_id' && isFilterableDeviceId(key)) {
        onFilterDevice(key);
      }
    },
    [groupBy, onFilterDevice, onFilterSeverity, onFilterTopic],
  );

  const breakdownBuckets: LogStatBucket[] = useMemo(() => {
    if (!aggregations) return [];
    if (breakdownMode === 'topics') return aggregations.top_topics ?? [];
    if (breakdownMode === 'devices') return aggregations.top_devices ?? [];
    return aggregations.severities ?? [];
  }, [aggregations, breakdownMode]);

  const maxBreakdownCount = useMemo(() => {
    let max = 0;
    for (const bucket of breakdownBuckets) {
      if (bucket.count > max) max = bucket.count;
    }
    return Math.max(1, max);
  }, [breakdownBuckets]);

  const handleBreakdownClick = useCallback(
    (bucket: LogStatBucket) => {
      if (breakdownMode === 'topics' && bucket.key) {
        onFilterTopic(bucket.key);
      } else if (breakdownMode === 'devices' && isFilterableDeviceId(bucket.key)) {
        onFilterDevice(bucket.key);
      } else if (breakdownMode === 'severities' && isLogSeverity(bucket.key)) {
        onFilterSeverity(bucket.key);
      }
    },
    [breakdownMode, onFilterDevice, onFilterSeverity, onFilterTopic],
  );

  const dragLo =
    dragStartIndex !== null && dragCurrentIndex !== null
      ? Math.min(dragStartIndex, dragCurrentIndex)
      : null;
  const dragHi =
    dragStartIndex !== null && dragCurrentIndex !== null
      ? Math.max(dragStartIndex, dragCurrentIndex)
      : null;

  const hoveredTimestamp = hoveredBucketIndex !== null ? timestamps[hoveredBucketIndex] : undefined;

  return (
    <div className="grid grid-cols-1 gap-3 xl:grid-cols-12">
      {/* Stacked Volume Histogram */}
      <Sheet className="flex flex-col xl:col-span-8">
        <SheetHeader
          title="Log Volume"
          description="Click or drag across bars to zoom into a time window."
          actions={
            <div className="flex flex-wrap items-center gap-1.5">
              {isZoomed && (
                <Button variant="subtle" size="xs" onClick={onResetZoom}>
                  Reset zoom
                </Button>
              )}
              <div
                role="group"
                aria-label="Histogram grouping"
                className="inline-flex rounded-md border border-outline bg-surface-container p-0.5"
              >
                {(
                  [
                    { id: 'topic', label: 'Topic' },
                    { id: 'severity', label: 'Severity' },
                    { id: 'device_id', label: 'Device' },
                  ] as const
                ).map((opt) => (
                  <button
                    key={opt.id}
                    type="button"
                    aria-pressed={groupBy === opt.id}
                    onClick={() => onGroupByChange(opt.id)}
                    className={`rounded px-2 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                      groupBy === opt.id
                        ? 'bg-surface text-on-bg'
                        : 'text-on-bg-secondary hover:text-on-bg'
                    }`}
                  >
                    {opt.label}
                  </button>
                ))}
              </div>
            </div>
          }
        />

        <div className="relative flex flex-1 flex-col p-4">
          {loading && !histogram ? (
            <Skeleton className="h-44 w-full" />
          ) : timestamps.length === 0 ? (
            <div className="flex h-44 items-center justify-center text-xs text-on-bg-muted">
              No log volume data for this window.
            </div>
          ) : (
            <>
              <div
                className="relative flex h-44 select-none items-end gap-px border-b border-outline pb-1"
                onPointerUp={handlePointerUp}
                onPointerLeave={() => {
                  setHoveredBucketIndex(null);
                  if (dragStartIndex !== null) {
                    handlePointerUp();
                  }
                }}
              >
                {timestamps.map((ts, idx) => {
                  const total = bucketTotals[idx] ?? 0;
                  const heightPct = total > 0 ? Math.max(2, (total / maxBucketTotal) * 100) : 0;
                  const inBrush =
                    dragLo !== null && dragHi !== null && idx >= dragLo && idx <= dragHi;

                  return (
                    <button
                      key={ts}
                      type="button"
                      aria-label={`${formatBucketDateTime(ts)}: ${total} logs`}
                      onPointerDown={(event) => {
                        event.preventDefault();
                        setDragStartIndex(idx);
                        setDragCurrentIndex(idx);
                      }}
                      onPointerEnter={() => {
                        setHoveredBucketIndex(idx);
                        if (dragStartIndex !== null) {
                          setDragCurrentIndex(idx);
                        }
                      }}
                      onFocus={() => setHoveredBucketIndex(idx)}
                      onBlur={() => setHoveredBucketIndex((curr) => (curr === idx ? null : curr))}
                      onKeyDown={(event) => {
                        if (event.key === 'Enter' || event.key === ' ') {
                          event.preventDefault();
                          commitZoom(idx, idx);
                        }
                      }}
                      className={`group relative flex h-full min-w-[3px] flex-1 flex-col justify-end rounded-t-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-focus-ring ${
                        inBrush
                          ? 'border-x border-primary-border bg-primary-soft'
                          : 'hover:bg-surface-container'
                      }`}
                    >
                      {total > 0 && (
                        <span
                          className="flex w-full flex-col-reverse overflow-hidden rounded-t-[2px]"
                          style={{ height: `${heightPct}%` }}
                        >
                          {series.map((s, sIdx) => {
                            const val = s.values[idx] ?? 0;
                            if (val <= 0) return null;
                            const segPct = (val / total) * 100;
                            return (
                              <span
                                key={s.key}
                                style={{
                                  height: `${segPct}%`,
                                  backgroundColor: colorForSeries(
                                    s.key,
                                    sIdx,
                                    groupBy === 'severity',
                                  ),
                                }}
                              />
                            );
                          })}
                        </span>
                      )}
                    </button>
                  );
                })}

                {hoveredBucketIndex !== null && hoveredTimestamp && (
                  <div
                    role="tooltip"
                    className="pointer-events-none absolute right-2 top-2 z-20 w-56 rounded-lg border border-outline-strong bg-elevated p-2.5 text-xs shadow-floating"
                  >
                    <div className="flex items-center justify-between gap-2 border-b border-outline pb-1">
                      <span className="font-mono text-[11px] theia-tabular text-on-bg-secondary">
                        {formatBucketDateTime(hoveredTimestamp)}
                      </span>
                      <span className="font-mono font-semibold theia-tabular text-on-bg">
                        {(bucketTotals[hoveredBucketIndex] ?? 0).toLocaleString()}
                      </span>
                    </div>
                    <div className="mt-1.5 space-y-1">
                      {series
                        .map((s, sIdx) => ({
                          key: s.key,
                          label: s.label || s.key,
                          value: s.values[hoveredBucketIndex] ?? 0,
                          color: colorForSeries(s.key, sIdx, groupBy === 'severity'),
                        }))
                        .filter((item) => item.value > 0)
                        .sort((a, b) => b.value - a.value)
                        .slice(0, 6)
                        .map((item) => (
                          <div key={item.key} className="flex items-center justify-between gap-2">
                            <span className="flex min-w-0 items-center gap-1.5 truncate text-on-bg-secondary">
                              <span
                                aria-hidden="true"
                                className="h-2 w-2 shrink-0 rounded-[2px]"
                                style={{ backgroundColor: item.color }}
                              />
                              <span className="truncate">{item.label}</span>
                            </span>
                            <span className="font-mono theia-tabular text-on-bg">
                              {item.value.toLocaleString()}
                            </span>
                          </div>
                        ))}
                    </div>
                  </div>
                )}
              </div>

              {/* X-axis tick labels */}
              <div className="mt-1.5 flex items-center justify-between font-mono text-[11px] theia-tabular text-on-bg-muted">
                <span>{formatBucketLabel(timestamps[0] ?? '')}</span>
                {timestamps.length > 2 && (
                  <span>
                    {formatBucketLabel(timestamps[Math.floor(timestamps.length / 2)] ?? '')}
                  </span>
                )}
                <span>{formatBucketLabel(timestamps[timestamps.length - 1] ?? '')}</span>
              </div>

              {/* Interactive legend */}
              {series.length > 0 && (
                <div className="mt-3 flex flex-wrap items-center gap-1.5">
                  {series.map((s, idx) => {
                    const severityKey =
                      groupBy === 'severity' && isLogSeverity(s.key) ? s.key : null;
                    const seriesColor = colorForSeries(s.key, idx, groupBy === 'severity');
                    const canFilter =
                      groupBy === 'topic'
                        ? Boolean(s.key)
                        : groupBy === 'severity'
                          ? severityKey !== null
                          : groupBy === 'device_id'
                            ? isFilterableDeviceId(s.key)
                            : false;

                    return (
                      <button
                        key={s.key || `series-${idx}`}
                        type="button"
                        disabled={!canFilter}
                        onClick={() => handleLegendClick(s.key)}
                        className="inline-flex items-center gap-1.5 rounded border border-outline bg-surface-container px-2 py-0.5 text-xs text-on-bg-secondary transition-colors hover:border-outline-strong hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring disabled:cursor-default disabled:opacity-75 disabled:hover:border-outline disabled:hover:text-on-bg-secondary"
                      >
                        {severityKey ? (
                          <span
                            className="inline-flex shrink-0 items-center"
                            style={{ color: seriesColor }}
                          >
                            <StatusGlyph status={SEVERITY_GLYPH[severityKey]} size={10} />
                          </span>
                        ) : (
                          <span
                            aria-hidden="true"
                            className="h-2 w-2 shrink-0 rounded-[2px]"
                            style={{ backgroundColor: seriesColor }}
                          />
                        )}
                        <span className="max-w-[10rem] truncate">{s.label || s.key}</span>
                        <span className="font-mono text-[11px] theia-tabular text-on-bg-muted">
                          {s.total.toLocaleString()}
                        </span>
                      </button>
                    );
                  })}
                </div>
              )}
            </>
          )}
        </div>
      </Sheet>

      {/* Top Breakdown Bar Gauge */}
      <Sheet className="flex flex-col xl:col-span-4">
        <SheetHeader
          title="Top Breakdown"
          actions={
            <div
              role="group"
              aria-label="Breakdown dimension"
              className="inline-flex rounded-md border border-outline bg-surface-container p-0.5"
            >
              {(
                [
                  { id: 'topics', label: 'Topics' },
                  { id: 'devices', label: 'Devices' },
                  { id: 'severities', label: 'Severities' },
                ] as const
              ).map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  aria-pressed={breakdownMode === opt.id}
                  onClick={() => setBreakdownMode(opt.id)}
                  className={`rounded px-2 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                    breakdownMode === opt.id
                      ? 'bg-surface text-on-bg'
                      : 'text-on-bg-secondary hover:text-on-bg'
                  }`}
                >
                  {opt.label}
                </button>
              ))}
            </div>
          }
        />

        <div className="flex-1 p-4">
          {loading && !aggregations ? (
            <div className="space-y-2.5">
              <Skeleton className="h-6 w-full" />
              <Skeleton className="h-6 w-5/6" />
              <Skeleton className="h-6 w-4/6" />
              <Skeleton className="h-6 w-3/6" />
            </div>
          ) : breakdownBuckets.length === 0 ? (
            <div className="flex h-44 items-center justify-center text-xs text-on-bg-muted">
              No breakdown entries for this window.
            </div>
          ) : (
            <div className="space-y-2">
              {breakdownBuckets.slice(0, 10).map((bucket, idx) => {
                const widthPct = Math.max(2, (bucket.count / maxBreakdownCount) * 100);
                const severityKey =
                  breakdownMode === 'severities' && isLogSeverity(bucket.key) ? bucket.key : null;
                const fill = colorForSeries(bucket.key, idx, breakdownMode === 'severities');
                const canFilter =
                  breakdownMode === 'topics'
                    ? Boolean(bucket.key)
                    : breakdownMode === 'devices'
                      ? isFilterableDeviceId(bucket.key)
                      : severityKey !== null;

                return (
                  <button
                    key={bucket.key || `bucket-${idx}`}
                    type="button"
                    disabled={!canFilter}
                    onClick={() => handleBreakdownClick(bucket)}
                    className="group block w-full rounded-md text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring disabled:cursor-default disabled:opacity-75"
                  >
                    <div className="mb-1 flex items-baseline justify-between gap-2 text-xs">
                      <span className="inline-flex min-w-0 items-center gap-1.5 truncate font-medium text-on-bg group-hover:text-primary group-disabled:group-hover:text-on-bg">
                        {severityKey && (
                          <span
                            className="inline-flex shrink-0 items-center"
                            style={{ color: fill }}
                          >
                            <StatusGlyph status={SEVERITY_GLYPH[severityKey]} size={10} />
                          </span>
                        )}
                        <span className="truncate">{bucket.label || bucket.key}</span>
                        {bucket.extra?.ip && (
                          <span className="font-mono text-[11px] theia-tabular text-on-bg-muted">
                            {bucket.extra.ip}
                          </span>
                        )}
                      </span>
                      <span className="shrink-0 font-mono text-[11px] theia-tabular text-on-bg-secondary">
                        {bucket.count.toLocaleString()}
                      </span>
                    </div>
                    <div className="h-2 w-full overflow-hidden rounded-sm bg-surface-container">
                      <div
                        className="h-full rounded-sm transition-all"
                        style={{ width: `${widthPct}%`, backgroundColor: fill }}
                      />
                    </div>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      </Sheet>
    </div>
  );
}
