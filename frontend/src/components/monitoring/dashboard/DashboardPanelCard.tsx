/**
 * Flat Pine Spec Sheet dashboard panel card with IntersectionObserver viewport lazy-loading,
 * off-screen auto-refresh pause + catch-up on re-entry, PanelQueryScheduler bounded concurrency,
 * Skeleton/Error+Retry/EmptyState handling, Explorer handoffs, and dispatch to all 9 panels.
 */
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { DashboardPanel } from '../../../api/monitoringDashboards';
import type { LogDirection } from '../../../api/monitoringLogs';
import { MaterialIcon } from '../../MaterialIcon';
import { Button, EmptyState, IconButton, InlineNotice, Sheet, Skeleton } from '../../ui';
import { fetchPanelData, type PanelDataContext, type PanelDataResult } from './panelDataFetcher';
import { defaultPanelQueryScheduler, type PanelQueryScheduler } from './panelQueryScheduler';
import { BarChartPanel } from './panels/BarChartPanel';
import { BarGaugePanel } from './panels/BarGaugePanel';
import { GaugePanel } from './panels/GaugePanel';
import { HeatmapPanel } from './panels/HeatmapPanel';
import { LogsPanel } from './panels/LogsPanel';
import { StateTimelinePanel } from './panels/StateTimelinePanel';
import { StatPanel } from './panels/StatPanel';
import { TablePanel } from './panels/TablePanel';
import { TimeSeriesPanel } from './panels/TimeSeriesPanel';

export interface DashboardPanelCardProps {
  panel: DashboardPanel;
  context: PanelDataContext;
  refreshGeneration?: number;
  syncGroup?: string;
  scheduler?: PanelQueryScheduler;
  onBrushRange?: (startIso: string, endIso: string) => void;
  onOpenMetricsExplorer?: (panel: DashboardPanel) => void;
  onOpenLogsExplorer?: (panel: DashboardPanel) => void;
  onDrilldown?: (panel: DashboardPanel, params: Record<string, string>) => void;
  onLogsFilter?: (params: Record<string, string>) => void;
  editMode?: boolean;
  duplicateDisabled?: boolean;
  dragHandleClassName?: string;
  onEditPanel?: (panel: DashboardPanel) => void;
  onDuplicatePanel?: (panel: DashboardPanel) => void;
  onDeletePanel?: (panel: DashboardPanel) => void;
}

function isAbortError(err: unknown): boolean {
  return (
    typeof err === 'object' &&
    err !== null &&
    'name' in err &&
    (err as { name?: unknown }).name === 'AbortError'
  );
}

function isResultEmpty(panel: DashboardPanel, result: PanelDataResult | null): boolean {
  if (!result) return true;
  if (panel.type === 'stat' && result.logsSummary !== undefined) {
    return false;
  }
  if (panel.type === 'logs') {
    return !result.logsEntries || result.logsEntries.length === 0;
  }
  if (result.kind === 'logs') {
    if (result.logsHistogram) return result.logsHistogram.series.length === 0;
    if (result.logsAggregations) {
      return (
        result.logsAggregations.summary.filtered === 0 &&
        result.logsAggregations.top_topics.length === 0 &&
        result.logsAggregations.top_devices.length === 0
      );
    }
    if (result.logsSummary) return false;
    return !result.logsEntries || result.logsEntries.length === 0;
  }
  return result.metricsResults.every((r) => r.series.length === 0);
}

/** Renders a viewport-lazy, concurrency-scheduled dashboard panel card dispatching to all 9 renderers. */
export function DashboardPanelCard({
  panel,
  context,
  refreshGeneration = 0,
  syncGroup,
  scheduler = defaultPanelQueryScheduler,
  onBrushRange,
  onOpenMetricsExplorer,
  onOpenLogsExplorer,
  onDrilldown,
  onLogsFilter,
  editMode,
  duplicateDisabled,
  dragHandleClassName,
  onEditPanel,
  onDuplicatePanel,
  onDeletePanel,
}: DashboardPanelCardProps) {
  const cardRef = useRef<HTMLDivElement | null>(null);
  const [hasEnteredViewport, setHasEnteredViewport] = useState(
    () => typeof IntersectionObserver === 'undefined',
  );
  const [isVisible, setIsVisible] = useState(() => typeof IntersectionObserver === 'undefined');

  const [data, setData] = useState<PanelDataResult | null>(null);
  const [loading, setLoading] = useState(false);
  const [loadingMoreLogs, setLoadingMoreLogs] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [retryToken, setRetryToken] = useState(0);

  const configuredLogsDirection: LogDirection = panel.options?.logs_options?.sort_order ?? 'desc';
  const configuredLogsLimit: number =
    panel.options?.logs_options?.page_size ?? panel.targets?.[0]?.log_query?.limit ?? 200;

  const [logsDirection, setLogsDirection] = useState<LogDirection>(configuredLogsDirection);
  const [logsLimit, setLogsLimit] = useState<number>(configuredLogsLimit);

  // Track the exact fetch key last completed/in-flight so scroll re-entry does not refetch unchanged data.
  const lastFetchedKeyRef = useRef<string | null>(null);
  const inFlightKeyRef = useRef<string | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const prevConfiguredLogsDirectionRef = useRef<LogDirection>(configuredLogsDirection);
  const prevConfiguredLogsLimitRef = useRef<number>(configuredLogsLimit);

  useEffect(() => {
    setLogsDirection(configuredLogsDirection);
  }, [configuredLogsDirection]);

  useEffect(() => {
    setLogsLimit(configuredLogsLimit);
  }, [configuredLogsLimit]);

  useEffect(() => {
    if (typeof IntersectionObserver === 'undefined') {
      setHasEnteredViewport(true);
      setIsVisible(true);
      return;
    }
    const el = cardRef.current;
    if (!el) return;

    const observer = new IntersectionObserver(
      (entries) => {
        const entry = entries[0];
        if (!entry) return;
        setIsVisible(entry.isIntersecting);
        if (entry.isIntersecting) {
          setHasEnteredViewport(true);
        }
      },
      { rootMargin: '200px 0px' },
    );

    observer.observe(el);
    return () => {
      observer.disconnect();
    };
  }, []);

  const contextKey = useMemo(
    () =>
      JSON.stringify({
        startIso: context.startIso,
        endIso: context.endIso,
        stepSeconds: context.stepSeconds,
        variableValues: context.variableValues,
        dsCount: context.datasources?.length ?? 0,
      }),
    [
      context.datasources?.length,
      context.endIso,
      context.startIso,
      context.stepSeconds,
      context.variableValues,
    ],
  );

  // Include only query-affecting fields so visual-only edits (title, unit, thresholds, legend,
  // overrides) re-render immediately from cached data without triggering a network refetch.
  const panelQuerySignature = useMemo(
    () =>
      JSON.stringify({
        id: panel.id,
        type: panel.type,
        datasource_uid: panel.datasource_uid ?? '',
        targets: panel.targets ?? [],
        logs_sort_order: configuredLogsDirection,
        logs_page_size: configuredLogsLimit,
      }),
    [
      configuredLogsDirection,
      configuredLogsLimit,
      panel.datasource_uid,
      panel.id,
      panel.targets,
      panel.type,
    ],
  );

  const fetchKey = `${contextKey}:${panelQuerySignature}:${refreshGeneration}:${retryToken}:${logsDirection}`;

  const runFetch = useCallback(
    (
      limitOverride?: number,
      directionOverride?: LogDirection,
      isLoadMore = false,
      keyForFetch?: string,
    ) => {
      abortRef.current?.abort();
      const controller = new AbortController();
      abortRef.current = controller;
      if (!isLoadMore && keyForFetch) {
        inFlightKeyRef.current = keyForFetch;
      }

      if (isLoadMore) {
        setLoadingMoreLogs(true);
      } else {
        setLoading(true);
      }
      setError(null);

      void scheduler
        .schedule(
          (signal) =>
            fetchPanelData(panel, context, signal, {
              logsLimit: limitOverride ?? logsLimit,
              logsDirection: directionOverride ?? logsDirection,
            }),
          controller.signal,
        )
        .then((result) => {
          if (controller.signal.aborted) return;
          setData(result);
          if (!isLoadMore && keyForFetch) {
            lastFetchedKeyRef.current = keyForFetch;
          }
        })
        .catch((err: unknown) => {
          if (controller.signal.aborted || isAbortError(err)) return;
          setError(err instanceof Error ? err.message : 'Failed to load panel telemetry');
        })
        .finally(() => {
          if (abortRef.current === controller) {
            inFlightKeyRef.current = null;
          }
          if (!controller.signal.aborted) {
            setLoading(false);
            setLoadingMoreLogs(false);
          }
        });
    },
    [context, logsDirection, logsLimit, panel, scheduler],
  );

  // Trigger query when in viewport and query inputs or refreshGeneration change;
  // skip redundant refetches on viewport re-entry if already current, and pause
  // auto-refresh ticks while off-screen without aborting in-flight requests on scroll.
  useEffect(() => {
    const directionChanged = prevConfiguredLogsDirectionRef.current !== configuredLogsDirection;
    const limitChanged = prevConfiguredLogsLimitRef.current !== configuredLogsLimit;
    prevConfiguredLogsDirectionRef.current = configuredLogsDirection;
    prevConfiguredLogsLimitRef.current = configuredLogsLimit;

    if (!hasEnteredViewport) return;
    if (!isVisible) {
      return;
    }
    // Wait for the queued setLogsDirection state update so we don't fire a stale-direction fetch.
    if (directionChanged && logsDirection !== configuredLogsDirection) {
      return;
    }
    if (lastFetchedKeyRef.current === fetchKey || inFlightKeyRef.current === fetchKey) {
      return;
    }
    runFetch(limitChanged ? configuredLogsLimit : undefined, undefined, false, fetchKey);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hasEnteredViewport, isVisible, fetchKey]);

  // Abort any in-flight request only on unmount and clear refs so StrictMode remounts cleanly re-fetch.
  useEffect(() => {
    return () => {
      abortRef.current?.abort();
      abortRef.current = null;
      inFlightKeyRef.current = null;
    };
  }, []);

  const handleLoadMoreLogs = useCallback(() => {
    const nextLimit = logsLimit + (panel.options?.logs_options?.page_size ?? 200);
    setLogsLimit(nextLimit);
    runFetch(nextLimit, logsDirection, true);
  }, [logsDirection, logsLimit, panel.options?.logs_options?.page_size, runFetch]);

  const handlePanelDrilldown = useCallback(
    (params: Record<string, string>) => {
      onDrilldown?.(panel, params);
    },
    [onDrilldown, panel],
  );

  const primaryKind = panel.targets?.[0]?.kind ?? (panel.type === 'logs' ? 'logs' : 'metrics');
  const bodyHeight = Math.max(120, (panel.grid_pos?.h ?? 6) * 32 - 44);
  const empty = !loading && !error && isResultEmpty(panel, data);

  const renderPanelContent = () => {
    if (!hasEnteredViewport || (loading && data === null)) {
      return (
        <div className="flex h-full flex-col justify-center gap-2 p-2" data-testid="panel-skeleton">
          <Skeleton className="h-5 w-1/3" />
          <Skeleton className="h-24 w-full" />
        </div>
      );
    }

    if (error) {
      return (
        <div className="p-2">
          <InlineNotice
            tone="error"
            title="Panel query failed"
            action={
              <Button
                variant="secondary"
                size="xs"
                leftIcon={<MaterialIcon name="refresh" size={14} />}
                onClick={() => setRetryToken((t) => t + 1)}
              >
                Retry
              </Button>
            }
          >
            {error}
          </InlineNotice>
        </div>
      );
    }

    if (empty || !data) {
      return (
        <div className="flex h-full items-center justify-center p-2">
          <EmptyState
            icon={primaryKind === 'logs' ? 'description' : 'speed'}
            title="No telemetry data"
            description="No samples matched the active filters and time range."
          />
        </div>
      );
    }

    switch (panel.type) {
      case 'timeseries':
        return (
          <TimeSeriesPanel
            panel={panel}
            data={data}
            height={bodyHeight}
            syncGroup={syncGroup}
            onBrushRange={onBrushRange}
          />
        );
      case 'stat':
        return (
          <StatPanel
            panel={panel}
            data={data}
            height={bodyHeight}
            onDrilldown={panel.drilldown && onDrilldown ? handlePanelDrilldown : undefined}
          />
        );
      case 'gauge':
        return <GaugePanel panel={panel} data={data} height={bodyHeight} />;
      case 'state-timeline':
        return (
          <StateTimelinePanel
            panel={panel}
            data={data}
            height={bodyHeight}
            syncGroup={syncGroup}
            onBrushRange={onBrushRange}
          />
        );
      case 'table':
        return (
          <TablePanel
            panel={panel}
            data={data}
            height={bodyHeight}
            onDrilldown={panel.drilldown && onDrilldown ? handlePanelDrilldown : undefined}
          />
        );
      case 'heatmap':
        return (
          <HeatmapPanel
            panel={panel}
            data={data}
            height={bodyHeight}
            syncGroup={syncGroup}
            onBrushRange={onBrushRange}
          />
        );
      case 'barchart':
        return (
          <BarChartPanel
            panel={panel}
            data={data}
            height={bodyHeight}
            syncGroup={syncGroup}
            onBrushRange={onBrushRange}
          />
        );
      case 'bargauge':
        return (
          <BarGaugePanel
            panel={panel}
            data={data}
            height={bodyHeight}
            onDrilldown={panel.drilldown && onDrilldown ? handlePanelDrilldown : undefined}
          />
        );
      case 'logs':
        return (
          <LogsPanel
            panel={panel}
            data={data}
            loading={loading}
            loadingMore={loadingMoreLogs}
            direction={logsDirection}
            onDirectionChange={setLogsDirection}
            onLoadMore={handleLoadMoreLogs}
            onDrilldown={
              onLogsFilter ?? (panel.drilldown && onDrilldown ? handlePanelDrilldown : undefined)
            }
            onOpenLogExplorer={onOpenLogsExplorer ? () => onOpenLogsExplorer(panel) : undefined}
          />
        );
      default:
        return null;
    }
  };

  return (
    <div ref={cardRef} data-testid={`dashboard-panel-card-${panel.id}`} className="h-full">
      <Sheet className="flex h-full flex-col overflow-hidden rounded-xl border border-outline bg-surface">
        <div className="flex shrink-0 items-center justify-between gap-2 border-b border-outline px-3 py-2">
          <div
            className={
              editMode
                ? `flex min-w-0 flex-1 items-center gap-1.5 ${dragHandleClassName ?? ''} cursor-grab active:cursor-grabbing select-none`
                : 'flex min-w-0 items-center gap-1.5'
            }
          >
            {editMode && (
              <MaterialIcon name="more_vert" size={14} className="shrink-0 text-on-bg-muted" />
            )}
            <h3 className="truncate text-xs font-semibold text-on-bg">{panel.title}</h3>
            {panel.description && (
              <span
                title={panel.description}
                className="inline-flex shrink-0 text-on-bg-muted hover:text-on-bg-secondary"
              >
                <MaterialIcon name="info" size={14} />
              </span>
            )}
            {loading && data !== null && (
              <span role="status" className="font-mono text-[10px] text-on-bg-muted">
                Updating…
              </span>
            )}
          </div>

          <div className="flex shrink-0 items-center gap-0.5">
            {editMode ? (
              <>
                <IconButton
                  variant="ghost"
                  size="sm"
                  className="h-6 w-6"
                  aria-label="Edit panel"
                  title="Edit panel"
                  onClick={() => onEditPanel?.(panel)}
                >
                  <MaterialIcon name="edit" size={14} />
                </IconButton>
                <IconButton
                  variant="ghost"
                  size="sm"
                  className="h-6 w-6"
                  disabled={duplicateDisabled}
                  aria-label="Duplicate panel"
                  title={duplicateDisabled ? 'Maximum of 100 panels reached' : 'Duplicate panel'}
                  onClick={() => onDuplicatePanel?.(panel)}
                >
                  <MaterialIcon name="content_copy" size={14} />
                </IconButton>
                <IconButton
                  variant="ghost"
                  size="sm"
                  className="h-6 w-6"
                  aria-label="Delete panel"
                  title="Delete panel"
                  onClick={() => onDeletePanel?.(panel)}
                >
                  <MaterialIcon name="delete" size={14} />
                </IconButton>
              </>
            ) : (
              <>
                {primaryKind === 'metrics' && onOpenMetricsExplorer && (
                  <IconButton
                    variant="ghost"
                    size="sm"
                    className="h-6 w-6"
                    aria-label="Open in Explorer"
                    title="Open in Explorer"
                    onClick={() => onOpenMetricsExplorer(panel)}
                  >
                    <MaterialIcon name="open_in_new" size={14} />
                  </IconButton>
                )}
                {onOpenLogsExplorer && (
                  <IconButton
                    variant="ghost"
                    size="sm"
                    className="h-6 w-6"
                    aria-label="Open Matching Logs"
                    title="Open Matching Logs"
                    onClick={() => onOpenLogsExplorer(panel)}
                  >
                    <MaterialIcon name="description" size={14} />
                  </IconButton>
                )}
              </>
            )}
          </div>
        </div>

        <div className="min-h-0 flex-1 p-2.5">{renderPanelContent()}</div>
      </Sheet>
    </div>
  );
}
