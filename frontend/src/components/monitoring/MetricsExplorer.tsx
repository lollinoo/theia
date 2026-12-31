/**
 * Native PromQL Metrics Explorer (Milestone 3).
 * Supports Visual Builder <-> Raw PromQL two-way sync, searchable metric & label autocomplete,
 * contextual drill-down hydration with 8 canonical quick templates, Range/Instant execution,
 * pure-SVG MetricsPreviewChart, sortable Result Table, and Open Matching Logs jump.
 */
import {
  type KeyboardEvent,
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from 'react';
import { fetchCanvasMapBootstrap } from '../../api/client';
import {
  DatasourceNotConfiguredError,
  fetchMonitoringMetricLabels,
  fetchMonitoringMetricLabelValues,
  type MetricsQueryResponse,
  type MetricsQueryType,
  type MonitoringDatasource,
  queryMonitoringMetrics,
} from '../../api/monitoringDatasources';
import type { Area, CanvasMap, Device } from '../../types/api';
import { MaterialIcon } from '../MaterialIcon';
import { Badge, Button, IconButton, InlineNotice, Input, Select, Sheet, Textarea } from '../ui';
import {
  buildDeviceMetricsPromQL,
  METRICS_TEMPLATES,
  type MetricsTemplateId,
  type MonitoringDrilldownInput,
  type MonitoringDrilldownTarget,
} from './drilldown';
import {
  formatMetricValue,
  formatSeriesLabel,
  inferMetricUnitHint,
  MetricsPreviewChart,
} from './MetricsPreviewChart';
import {
  buildPromQLFromState,
  explainQueryPlan,
  formatPromQL,
  groupMetricNames,
  type PromQLAggregation,
  type PromQLBuilderState,
  type PromQLFilterOp,
  type PromQLRateFn,
  type PromQLRateWindow,
  parsePromQLToBuilderState,
} from './promqlBuilder';

export interface MetricsExplorerProps {
  devices: Device[];
  areas: Area[];
  savedMaps: CanvasMap[];
  datasources: MonitoringDatasource[];
  datasourcesLoading: boolean;
  initialTarget?: MonitoringDrilldownTarget | null;
  canReadLogs: boolean;
  onOpenLogs?: (target: MonitoringDrilldownInput) => void;
}

type EditorMode = 'builder' | 'raw';
type MetricsTimePreset = '15m' | '1h' | '6h' | '24h' | '7d' | '30d' | '90d' | 'custom';
type SortColumn = 'series' | 'latest' | 'min' | 'avg' | 'max' | 'samples';
type SortDir = 'asc' | 'desc';

const TIME_PRESET_MS: Record<Exclude<MetricsTimePreset, 'custom'>, number> = {
  '15m': 15 * 60 * 1000,
  '1h': 60 * 60 * 1000,
  '6h': 6 * 60 * 60 * 1000,
  '24h': 24 * 60 * 60 * 1000,
  '7d': 7 * 24 * 60 * 60 * 1000,
  '30d': 30 * 24 * 60 * 60 * 1000,
  '90d': 90 * 24 * 60 * 60 * 1000,
};

const STEP_OPTIONS = ['auto', '15s', '30s', '1m', '5m', '15m', '1h'] as const;
const MAX_POINTS_OPTIONS = [200, 600, 1200] as const;

const DEFAULT_BUILDER_STATE: PromQLBuilderState = {
  metric: 'theia_device_cpu_utilization_percent',
  filters: [],
  rateFn: 'none',
  rateWindow: '5m',
  aggregation: 'none',
  groupBy: [],
};

interface ActiveScopeContext {
  label: string;
  deviceId?: string;
  deviceIds?: string[];
  hostname?: string;
  ip?: string;
  interfaceName?: string;
  areaId?: string;
  mapId?: string;
  vendor?: string;
}

interface ResultTableRow {
  id: string;
  seriesLabel: string;
  metric: Record<string, string>;
  latest: number | null;
  min: number | null;
  avg: number | null;
  max: number | null;
  samples: number;
}

function pickDefaultMetricsDatasource(items: MonitoringDatasource[]): string {
  const def = items.find((d) => d.is_default);
  if (def) return def.id;
  const sys = items.find((d) => d.is_system);
  if (sys) return sys.id;
  return items[0]?.id ?? '';
}

/** Renders the native PromQL Metrics Explorer workspace. */
export function MetricsExplorer({
  devices,
  areas,
  savedMaps,
  datasources,
  datasourcesLoading,
  initialTarget,
  canReadLogs,
  onOpenLogs,
}: MetricsExplorerProps) {
  const metricListId = useId();
  const rawTextareaRef = useRef<HTMLTextAreaElement | null>(null);

  const metricsDatasources = useMemo(
    () => datasources.filter((d) => d.kind === 'metrics'),
    [datasources],
  );
  const [selectedDatasourceId, setSelectedDatasourceId] = useState<string>(() =>
    pickDefaultMetricsDatasource(metricsDatasources),
  );

  // Reconcile selected datasource when datasources list loads or updates.
  useEffect(() => {
    if (metricsDatasources.length === 0) {
      setSelectedDatasourceId('');
      return;
    }
    if (!metricsDatasources.some((d) => d.id === selectedDatasourceId)) {
      setSelectedDatasourceId(pickDefaultMetricsDatasource(metricsDatasources));
    }
  }, [metricsDatasources, selectedDatasourceId]);

  const selectedDatasource = useMemo(
    () => metricsDatasources.find((d) => d.id === selectedDatasourceId) ?? null,
    [metricsDatasources, selectedDatasourceId],
  );

  // Editor state
  const [mode, setMode] = useState<EditorMode>('builder');
  const [builderState, setBuilderState] = useState<PromQLBuilderState>(DEFAULT_BUILDER_STATE);
  const [groupByText, setGroupByText] = useState<string>(() =>
    DEFAULT_BUILDER_STATE.groupBy.join(', '),
  );
  const [rawQuery, setRawQuery] = useState<string>(() =>
    buildPromQLFromState(DEFAULT_BUILDER_STATE),
  );
  const [unparseableWarning, setUnparseableWarning] = useState(false);

  // Scope & template state
  const [activeScope, setActiveScope] = useState<ActiveScopeContext | null>(null);
  const [emptyScopeNotice, setEmptyScopeNotice] = useState<string | null>(null);
  const [activeTemplateId, setActiveTemplateId] = useState<MetricsTemplateId | null>('device_cpu');

  // Query controls
  const [queryType, setQueryType] = useState<MetricsQueryType>('range');
  const [timePreset, setTimePreset] = useState<MetricsTimePreset>('1h');
  const [customRange, setCustomRange] = useState<{ start: string; end: string } | null>(null);
  const [step, setStep] = useState<string>('auto');
  const [maxDataPoints, setMaxDataPoints] = useState<number>(600);

  // Autocomplete metadata state
  const [metricNames, setMetricNames] = useState<string[]>([]);
  const [availableLabels, setAvailableLabels] = useState<string[]>([]);
  const [labelValueCache, setLabelValueCache] = useState<Record<string, string[]>>({});
  const labelValuesAbortRef = useRef<Record<string, AbortController>>({});

  // Execution state
  const [running, setRunning] = useState(false);
  const [result, setResult] = useState<MetricsQueryResponse | null>(null);
  const [executedQuery, setExecutedQuery] = useState<string>('');
  const [error, setError] = useState<string | null>(null);
  const [notConfigured, setNotConfigured] = useState(false);

  // Table sort state
  const [sortCol, setSortCol] = useState<SortColumn>('latest');
  const [sortDir, setSortDir] = useState<SortDir>('desc');

  const queryAbortRef = useRef<AbortController | null>(null);
  const mapBootstrapAbortRef = useRef<AbortController | null>(null);
  const lastAppliedRequestIdRef = useRef<number | null>(null);
  const lastWindowRef = useRef<{ start: string; end: string } | null>(null);

  const groupedMetrics = useMemo(() => groupMetricNames(metricNames), [metricNames]);

  const resolveWindow = useCallback(
    (override?: { start?: string; end?: string }): { start: string; end: string } => {
      if (override?.start && override?.end) {
        return { start: override.start, end: override.end };
      }
      if (timePreset === 'custom' && customRange) {
        return customRange;
      }
      const now = Date.now();
      const duration = TIME_PRESET_MS[timePreset === 'custom' ? '1h' : timePreset];
      return {
        start: new Date(now - duration).toISOString(),
        end: new Date(now).toISOString(),
      };
    },
    [customRange, timePreset],
  );

  // Fetch metric names (__name__) whenever datasource changes.
  useEffect(() => {
    if (!selectedDatasourceId || (selectedDatasource && !selectedDatasource.configured)) {
      setMetricNames([]);
      return;
    }
    const controller = new AbortController();
    void fetchMonitoringMetricLabelValues(
      { datasource_id: selectedDatasourceId, label: '__name__' },
      { signal: controller.signal },
    )
      .then((res) => {
        if (!controller.signal.aborted) {
          setMetricNames(res.values);
        }
      })
      .catch(() => {
        // Non-blocking autocomplete fallback.
      });
    return () => controller.abort();
  }, [selectedDatasource, selectedDatasourceId]);

  // Fetch available label names for the currently selected metric.
  useEffect(() => {
    const metric = builderState.metric.trim();
    if (
      !selectedDatasourceId ||
      !metric ||
      (selectedDatasource && !selectedDatasource.configured)
    ) {
      setAvailableLabels([]);
      return;
    }
    const controller = new AbortController();
    void fetchMonitoringMetricLabels(
      { datasource_id: selectedDatasourceId, match: [metric] },
      { signal: controller.signal },
    )
      .then((res) => {
        if (!controller.signal.aborted) {
          setAvailableLabels(res.labels.filter((l) => l !== '__name__'));
        }
      })
      .catch(() => {
        // Non-blocking autocomplete fallback.
      });
    return () => controller.abort();
  }, [builderState.metric, selectedDatasource, selectedDatasourceId]);

  const cancelMapBootstrap = useCallback(() => {
    mapBootstrapAbortRef.current?.abort();
    mapBootstrapAbortRef.current = null;
  }, []);

  // Abort any in-flight query, label-value, or map-bootstrap fetches on unmount and
  // reset lastAppliedRequestIdRef so React.StrictMode remounts cleanly re-hydrate.
  useEffect(() => {
    return () => {
      queryAbortRef.current?.abort();
      queryAbortRef.current = null;
      mapBootstrapAbortRef.current?.abort();
      mapBootstrapAbortRef.current = null;
      lastAppliedRequestIdRef.current = null;
      for (const ctrl of Object.values(labelValuesAbortRef.current)) {
        ctrl.abort();
      }
    };
  }, []);

  const fetchValuesForLabel = useCallback(
    (label: string) => {
      const trimmedLabel = label.trim();
      const metric = builderState.metric.trim();
      if (!trimmedLabel || !selectedDatasourceId) return;
      const cacheKey = `${selectedDatasourceId}|${metric}|${trimmedLabel}`;
      if (labelValueCache[cacheKey]) return;

      labelValuesAbortRef.current[cacheKey]?.abort();
      const controller = new AbortController();
      labelValuesAbortRef.current[cacheKey] = controller;

      void fetchMonitoringMetricLabelValues(
        {
          datasource_id: selectedDatasourceId,
          label: trimmedLabel,
          ...(metric ? { match: [metric] } : {}),
        },
        { signal: controller.signal },
      )
        .then((res) => {
          if (!controller.signal.aborted) {
            setLabelValueCache((prev) => ({ ...prev, [cacheKey]: res.values }));
          }
        })
        .catch(() => {
          // Non-blocking autocomplete fallback.
        });
    },
    [builderState.metric, labelValueCache, selectedDatasourceId],
  );

  const executeQuery = useCallback(
    async (
      exprOverride?: string,
      windowOverride?: { start?: string; end?: string },
      typeOverride?: MetricsQueryType,
    ) => {
      const queryText = (exprOverride ?? rawQuery).trim();
      if (!queryText) {
        setError('Enter a PromQL expression to run.');
        return;
      }

      queryAbortRef.current?.abort();
      const controller = new AbortController();
      queryAbortRef.current = controller;

      const effectiveType = typeOverride ?? queryType;
      const win = resolveWindow(windowOverride);
      lastWindowRef.current = win;

      setRunning(true);
      setError(null);
      setEmptyScopeNotice(null);
      setNotConfigured(false);

      try {
        const res = await queryMonitoringMetrics(
          {
            ...(selectedDatasourceId ? { datasource_id: selectedDatasourceId } : {}),
            query: queryText,
            query_type: effectiveType,
            ...(effectiveType === 'range'
              ? {
                  start: win.start,
                  end: win.end,
                  step,
                  max_data_points: maxDataPoints,
                }
              : {}),
          },
          { signal: controller.signal },
        );
        if (controller.signal.aborted) return;
        setResult(res);
        setExecutedQuery(queryText);
      } catch (err: unknown) {
        if (controller.signal.aborted) return;
        if (err instanceof DatasourceNotConfiguredError) {
          setNotConfigured(true);
          setError(err.message);
        } else {
          setError(err instanceof Error ? err.message : 'Metrics query failed');
        }
      } finally {
        if (queryAbortRef.current === controller) {
          queryAbortRef.current = null;
        }
        if (!controller.signal.aborted) {
          setRunning(false);
        }
      }
    },
    [maxDataPoints, queryType, rawQuery, resolveWindow, selectedDatasourceId, step],
  );

  // Hydrate contextual drill-down target when requestId changes.
  useEffect(() => {
    if (initialTarget?.tab !== 'metrics') return;
    if (lastAppliedRequestIdRef.current === initialTarget.requestId) return;
    lastAppliedRequestIdRef.current = initialTarget.requestId;

    cancelMapBootstrap();

    const buildScopeLabel = (resolvedDeviceIds?: string[]): string => {
      const parts: string[] = [];
      if (initialTarget.hostname) {
        parts.push(initialTarget.hostname);
      } else if (initialTarget.deviceId) {
        const dev = devices.find((d) => d.id === initialTarget.deviceId);
        parts.push(dev?.hostname ?? initialTarget.deviceId);
      } else if (initialTarget.areaId) {
        const area = areas.find((a) => a.id === initialTarget.areaId);
        parts.push(area ? `Area: ${area.name}` : `Area: ${initialTarget.areaId}`);
      } else if (initialTarget.mapId) {
        const map = savedMaps.find((m) => m.id === initialTarget.mapId);
        parts.push(map ? `Map: ${map.name}` : `Map: ${initialTarget.mapId}`);
      } else if (resolvedDeviceIds && resolvedDeviceIds.length > 0) {
        parts.push(`${resolvedDeviceIds.length} devices`);
      } else if (initialTarget.vendor) {
        parts.push(`Vendor: ${initialTarget.vendor}`);
      }
      if (initialTarget.interfaceName) {
        parts.push(initialTarget.interfaceName);
      }
      return parts.join(' • ');
    };

    const nextTemplateId: MetricsTemplateId | null = initialTarget.query?.trim()
      ? null
      : initialTarget.interfaceName?.trim()
        ? 'interface_rx_traffic'
        : 'device_cpu';
    setActiveTemplateId(nextTemplateId);

    if (initialTarget.start && initialTarget.end) {
      setCustomRange({ start: initialTarget.start, end: initialTarget.end });
      setTimePreset('custom');
    }

    const applyEmptyScope = (scopeLabel: string) => {
      queryAbortRef.current?.abort();
      queryAbortRef.current = null;
      setRunning(false);
      setActiveScope({
        label: scopeLabel,
        deviceId: initialTarget.deviceId,
        deviceIds: [],
        hostname: initialTarget.hostname,
        ip: initialTarget.ip,
        interfaceName: initialTarget.interfaceName,
        areaId: initialTarget.areaId,
        mapId: initialTarget.mapId,
        vendor: initialTarget.vendor,
      });
      setResult(null);
      setError(null);
      setEmptyScopeNotice(
        `No monitorable devices found in ${scopeLabel}. Add non-virtual devices to view scoped metrics.`,
      );
    };

    const applyResolvedDrilldown = (resolvedDeviceIds: string[] | undefined) => {
      const label = buildScopeLabel(resolvedDeviceIds);
      const nextScope: ActiveScopeContext | null = label
        ? {
            label,
            deviceId: initialTarget.deviceId,
            deviceIds: resolvedDeviceIds,
            hostname: initialTarget.hostname,
            ip: initialTarget.ip,
            interfaceName: initialTarget.interfaceName,
            areaId: initialTarget.areaId,
            mapId: initialTarget.mapId,
            vendor: initialTarget.vendor,
          }
        : null;
      setActiveScope(nextScope);
      setEmptyScopeNotice(null);

      const nextExpr = buildDeviceMetricsPromQL({
        deviceId: initialTarget.deviceId,
        deviceIds: resolvedDeviceIds,
        interfaceName: initialTarget.interfaceName,
        vendor: initialTarget.vendor,
        query: initialTarget.query,
      });
      setRawQuery(nextExpr);
      const parsed = parsePromQLToBuilderState(nextExpr);
      if (parsed) {
        setBuilderState(parsed);
        setGroupByText(parsed.groupBy.join(', '));
        setUnparseableWarning(false);
      } else {
        setMode('raw');
        setUnparseableWarning(true);
      }

      void executeQuery(
        nextExpr,
        initialTarget.start && initialTarget.end
          ? { start: initialTarget.start, end: initialTarget.end }
          : undefined,
        'range',
      );
    };

    const hasExplicitDeviceIds =
      Array.isArray(initialTarget.deviceIds) && initialTarget.deviceIds.length > 0;
    if (hasExplicitDeviceIds) {
      applyResolvedDrilldown([...initialTarget.deviceIds!]);
      return;
    }

    const hasExplicitQuery = Boolean(initialTarget.query?.trim());

    if (initialTarget.areaId && !initialTarget.deviceId) {
      const areaMatches = devices
        .filter((d) => d.device_type !== 'virtual' && d.area_ids?.includes(initialTarget.areaId!))
        .map((d) => d.id);
      if (areaMatches.length === 0) {
        if (hasExplicitQuery) {
          applyResolvedDrilldown([]);
        } else {
          applyEmptyScope(buildScopeLabel());
        }
        return;
      }
      applyResolvedDrilldown(areaMatches);
      return;
    }

    if (initialTarget.mapId && !initialTarget.deviceId) {
      queryAbortRef.current?.abort();
      queryAbortRef.current = null;
      setRunning(false);
      setResult(null);
      const mapLabel = buildScopeLabel();
      setActiveScope({
        label: mapLabel,
        mapId: initialTarget.mapId,
        vendor: initialTarget.vendor,
      });
      setEmptyScopeNotice(null);
      setError(null);

      const controller = new AbortController();
      mapBootstrapAbortRef.current = controller;
      void fetchCanvasMapBootstrap(initialTarget.mapId, { signal: controller.signal })
        .then((res) => {
          if (controller.signal.aborted) return;
          const mapDeviceIds = (res.topology.devices ?? [])
            .filter((d) => d.device_type !== 'virtual')
            .map((d) => d.id);
          if (mapDeviceIds.length === 0) {
            if (hasExplicitQuery) {
              applyResolvedDrilldown([]);
            } else {
              applyEmptyScope(mapLabel);
            }
            return;
          }
          applyResolvedDrilldown(mapDeviceIds);
        })
        .catch((err: unknown) => {
          if (controller.signal.aborted) return;
          setResult(null);
          setError(err instanceof Error ? err.message : 'Failed to resolve devices for saved map');
        })
        .finally(() => {
          if (mapBootstrapAbortRef.current === controller) {
            mapBootstrapAbortRef.current = null;
          }
        });
      return;
    }

    applyResolvedDrilldown(undefined);
  }, [areas, cancelMapBootstrap, devices, executeQuery, initialTarget, savedMaps]);

  const updateBuilder = (nextState: PromQLBuilderState) => {
    setBuilderState(nextState);
    setUnparseableWarning(false);
    setActiveTemplateId(null);
    const compiled = buildPromQLFromState(nextState);
    if (compiled) {
      setRawQuery(compiled);
    }
  };

  const handleSwitchMode = (nextMode: EditorMode) => {
    if (nextMode === mode) return;
    if (nextMode === 'builder') {
      const parsed = parsePromQLToBuilderState(rawQuery);
      if (parsed) {
        setBuilderState(parsed);
        setGroupByText(parsed.groupBy.join(', '));
        setUnparseableWarning(false);
      } else {
        setUnparseableWarning(true);
      }
    }
    setMode(nextMode);
  };

  const handleSelectTemplate = (templateId: MetricsTemplateId) => {
    // Wait until a pending saved-map bootstrap resolves rather than firing an unfiltered fleet query.
    if (activeScope?.mapId && !activeScope.deviceIds) {
      return;
    }
    cancelMapBootstrap();
    setActiveTemplateId(templateId);
    if (
      (activeScope?.areaId || activeScope?.mapId) &&
      activeScope.deviceIds &&
      activeScope.deviceIds.length === 0
    ) {
      return;
    }
    const nextExpr = buildDeviceMetricsPromQL(
      {
        deviceId: activeScope?.deviceId,
        deviceIds: activeScope?.deviceIds,
        interfaceName: activeScope?.interfaceName,
        vendor: activeScope?.vendor,
      },
      templateId,
    );
    setRawQuery(nextExpr);
    const parsed = parsePromQLToBuilderState(nextExpr);
    if (parsed) {
      setBuilderState(parsed);
      setGroupByText(parsed.groupBy.join(', '));
      setUnparseableWarning(false);
    }
    void executeQuery(nextExpr);
  };

  const handleInsertChip = (snippet: string) => {
    const textarea = rawTextareaRef.current;
    if (!textarea) {
      setRawQuery((prev) => (prev ? `${prev} ${snippet}` : snippet));
      return;
    }
    const start = textarea.selectionStart ?? rawQuery.length;
    const end = textarea.selectionEnd ?? rawQuery.length;
    const next = `${rawQuery.slice(0, start)}${snippet}${rawQuery.slice(end)}`;
    setRawQuery(next);
    setActiveTemplateId(null);
    window.requestAnimationFrame(() => {
      textarea.focus();
      const pos = start + snippet.length;
      textarea.setSelectionRange(pos, pos);
    });
  };

  const handleRawKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if ((event.ctrlKey || event.metaKey) && event.key === 'Enter') {
      event.preventDefault();
      cancelMapBootstrap();
      void executeQuery();
    }
  };

  const handleOpenMatchingLogs = () => {
    if (!onOpenLogs) return;
    const win = lastWindowRef.current ?? resolveWindow();
    onOpenLogs({
      tab: 'logs',
      deviceId: activeScope?.deviceId,
      deviceIds: activeScope?.deviceIds,
      hostname: activeScope?.hostname,
      ip: activeScope?.ip,
      interfaceName: activeScope?.interfaceName,
      areaId: activeScope?.areaId,
      mapId: activeScope?.mapId,
      vendor: activeScope?.vendor,
      start: win.start,
      end: win.end,
    });
  };

  const rangeMs = useMemo(() => {
    if (timePreset === 'custom' && customRange) {
      const diff = Date.parse(customRange.end) - Date.parse(customRange.start);
      return Number.isFinite(diff) && diff > 0 ? diff : TIME_PRESET_MS['1h'];
    }
    return TIME_PRESET_MS[timePreset === 'custom' ? '1h' : timePreset];
  }, [customRange, timePreset]);

  const queryPlanSummary = useMemo(
    () =>
      explainQueryPlan({
        queryType,
        rangeMs,
        step,
        maxDataPoints,
      }),
    [maxDataPoints, queryType, rangeMs, step],
  );

  const unitHint = useMemo(
    () => inferMetricUnitHint(executedQuery || rawQuery, result?.series ?? []),
    [executedQuery, rawQuery, result?.series],
  );

  const totalPoints = useMemo(
    () => (result?.series ?? []).reduce((acc, s) => acc + s.values.length, 0),
    [result?.series],
  );

  // Build sortable result table rows.
  const tableRows = useMemo<ResultTableRow[]>(() => {
    const rows = (result?.series ?? []).map((s, idx) => {
      const nums = s.values
        .map((pt) => pt.value)
        .filter((v): v is number => v !== null && Number.isFinite(v));
      const latest = nums.length > 0 ? nums[nums.length - 1] : null;
      const min = nums.length > 0 ? Math.min(...nums) : null;
      const max = nums.length > 0 ? Math.max(...nums) : null;
      const avg = nums.length > 0 ? nums.reduce((a, b) => a + b, 0) / nums.length : null;
      return {
        id: `${idx}-${formatSeriesLabel(s.metric, idx)}`,
        seriesLabel: formatSeriesLabel(s.metric, idx),
        metric: s.metric,
        latest,
        min,
        avg,
        max,
        samples: s.values.length,
      };
    });

    const dir = sortDir === 'asc' ? 1 : -1;
    rows.sort((a, b) => {
      if (sortCol === 'series') {
        return a.seriesLabel.localeCompare(b.seriesLabel) * dir;
      }
      const va = a[sortCol] ?? Number.NEGATIVE_INFINITY;
      const vb = b[sortCol] ?? Number.NEGATIVE_INFINITY;
      return (va - vb) * dir;
    });
    return rows;
  }, [result?.series, sortCol, sortDir]);

  const toggleSort = (col: SortColumn) => {
    if (sortCol === col) {
      setSortDir((prev) => (prev === 'asc' ? 'desc' : 'asc'));
    } else {
      setSortCol(col);
      setSortDir(col === 'series' ? 'asc' : 'desc');
    }
  };

  const isUnconfigured =
    notConfigured ||
    (!datasourcesLoading && metricsDatasources.length === 0) ||
    (selectedDatasource !== null && !selectedDatasource.configured);

  return (
    <div className="mx-auto flex w-full max-w-[1600px] flex-col gap-3 p-4">
      {/* Top Controls & Query Editor Sheet */}
      <Sheet padded className="space-y-3">
        {/* Row 1: Datasource selector, Scope pill, Range/Instant, Time Presets, Step, Max Pts, Run */}
        <div className="flex flex-wrap items-center gap-2">
          <div className="flex items-center gap-2">
            <Select
              aria-label="Metrics datasource"
              value={selectedDatasourceId}
              onChange={(event) => setSelectedDatasourceId(event.target.value)}
              disabled={metricsDatasources.length === 0}
              className="h-8 w-56 text-xs"
            >
              {metricsDatasources.length === 0 ? (
                <option value="">No metrics datasources</option>
              ) : (
                metricsDatasources.map((ds) => (
                  <option key={ds.id} value={ds.id}>
                    {ds.name}
                    {ds.is_default ? ' (Default)' : ''}
                  </option>
                ))
              )}
            </Select>

            {activeScope && (
              <Badge tone="primary">
                <span>Scope: {activeScope.label}</span>
                <button
                  type="button"
                  aria-label="Clear drill-down scope"
                  onClick={() => {
                    cancelMapBootstrap();
                    setActiveScope(null);
                    setEmptyScopeNotice(null);
                  }}
                  className="ml-0.5 hover:text-on-bg"
                >
                  <MaterialIcon name="close" size={12} />
                </button>
              </Badge>
            )}
          </div>

          <div className="ml-auto flex flex-wrap items-center gap-1.5">
            {/* Range vs Instant segmented toggle */}
            <div
              role="group"
              aria-label="Query evaluation mode"
              className="inline-flex items-center rounded-md border border-outline bg-surface-container p-0.5"
            >
              {(['range', 'instant'] as const).map((t) => (
                <button
                  key={t}
                  type="button"
                  aria-pressed={queryType === t}
                  onClick={() => setQueryType(t)}
                  className={`rounded px-2.5 py-1 text-xs font-medium capitalize transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                    queryType === t
                      ? 'bg-surface font-semibold text-on-bg'
                      : 'text-on-bg-secondary hover:text-on-bg'
                  }`}
                >
                  {t}
                </button>
              ))}
            </div>

            {/* Time presets (range mode) */}
            {queryType === 'range' && (
              <>
                <div
                  role="group"
                  aria-label="Metrics time range presets"
                  className="inline-flex flex-wrap items-center rounded-md border border-outline bg-surface-container p-0.5"
                >
                  {(['15m', '1h', '6h', '24h', '7d', '30d', '90d'] as const).map((preset) => (
                    <button
                      key={preset}
                      type="button"
                      aria-pressed={timePreset === preset}
                      onClick={() => {
                        setTimePreset(preset);
                        setCustomRange(null);
                      }}
                      className={`rounded px-2 py-1 font-mono text-xs theia-tabular transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                        timePreset === preset
                          ? 'bg-surface font-semibold text-on-bg'
                          : 'text-on-bg-secondary hover:text-on-bg'
                      }`}
                    >
                      {preset}
                    </button>
                  ))}
                  {timePreset === 'custom' && customRange && (
                    <span className="rounded bg-surface px-2 py-1 font-mono text-xs font-semibold text-on-bg">
                      Custom
                    </span>
                  )}
                </div>

                <Select
                  aria-label="Query step"
                  value={step}
                  onChange={(event) => setStep(event.target.value)}
                  mono
                  className="h-8 w-24 text-xs"
                >
                  {STEP_OPTIONS.map((opt) => (
                    <option key={opt} value={opt}>
                      {opt === 'auto' ? 'Step: auto' : opt}
                    </option>
                  ))}
                </Select>

                <Select
                  aria-label="Max data points"
                  value={String(maxDataPoints)}
                  onChange={(event) => setMaxDataPoints(Number(event.target.value))}
                  mono
                  className="h-8 w-28 text-xs"
                >
                  {MAX_POINTS_OPTIONS.map((pts) => (
                    <option key={pts} value={pts}>
                      {pts} pts
                    </option>
                  ))}
                </Select>
              </>
            )}

            <Button
              variant="primary"
              size="sm"
              loading={running}
              leftIcon={<MaterialIcon name="speed" size={16} />}
              onClick={() => {
                cancelMapBootstrap();
                void executeQuery();
              }}
            >
              Run Query
            </Button>

            {canReadLogs && onOpenLogs && (
              <Button
                variant="secondary"
                size="sm"
                leftIcon={<MaterialIcon name="description" size={16} />}
                onClick={handleOpenMatchingLogs}
              >
                Open Matching Logs
              </Button>
            )}
          </div>
        </div>

        {/* Row 2: Mode switcher + 8 Canonical quick templates */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-outline pt-3">
          <div
            role="group"
            aria-label="Query editor mode"
            className="inline-flex items-center rounded-md border border-outline bg-surface-container p-0.5"
          >
            <button
              type="button"
              aria-pressed={mode === 'builder'}
              onClick={() => handleSwitchMode('builder')}
              className={`rounded px-2.5 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                mode === 'builder'
                  ? 'bg-surface font-semibold text-on-bg'
                  : 'text-on-bg-secondary hover:text-on-bg'
              }`}
            >
              Visual Builder
            </button>
            <button
              type="button"
              aria-pressed={mode === 'raw'}
              onClick={() => handleSwitchMode('raw')}
              className={`rounded px-2.5 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                mode === 'raw'
                  ? 'bg-surface font-semibold text-on-bg'
                  : 'text-on-bg-secondary hover:text-on-bg'
              }`}
            >
              Raw PromQL
            </button>
          </div>

          <div
            role="group"
            aria-label="Quick metric templates"
            className="flex flex-wrap items-center gap-1"
          >
            {METRICS_TEMPLATES.map((tpl) => {
              const active = activeTemplateId === tpl.id;
              return (
                <button
                  key={tpl.id}
                  type="button"
                  aria-pressed={active}
                  onClick={() => handleSelectTemplate(tpl.id)}
                  className={`rounded-md border px-2 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                    active
                      ? 'border-primary-border bg-primary-soft text-primary'
                      : 'border-outline bg-surface-container text-on-bg-secondary hover:border-outline-strong hover:text-on-bg'
                  }`}
                >
                  {tpl.label}
                </button>
              );
            })}
          </div>
        </div>

        {/* Visual Builder Mode */}
        {mode === 'builder' ? (
          <div className="space-y-3 rounded-lg border border-outline bg-surface-container/40 p-3">
            {unparseableWarning && (
              <InlineNotice tone="info">
                Complex PromQL expression cannot be losslessly edited in Visual Builder; modify a
                field below to replace it or switch back to Raw PromQL.
              </InlineNotice>
            )}

            {/* Metric selector */}
            <div className="grid grid-cols-1 gap-3 md:grid-cols-12">
              <div className="md:col-span-6">
                <label
                  htmlFor="metrics-builder-metric"
                  className="mb-1 block text-xs font-medium text-on-bg-secondary"
                >
                  Metric
                </label>
                <Input
                  id="metrics-builder-metric"
                  list={metricListId}
                  mono
                  value={builderState.metric}
                  onChange={(event) =>
                    updateBuilder({
                      ...builderState,
                      metric: event.target.value,
                      scaleMultiplier: undefined,
                    })
                  }
                  placeholder="theia_device_cpu_utilization_percent"
                  className="h-8 text-xs"
                />
                <datalist id={metricListId}>
                  {groupedMetrics.flatMap((group) =>
                    group.names.map((m) => (
                      <option key={m} value={m}>
                        {group.group}
                      </option>
                    )),
                  )}
                </datalist>
              </div>

              {/* Rate / Increase */}
              <div className="md:col-span-2">
                <label
                  htmlFor="metrics-builder-rate"
                  className="mb-1 block text-xs font-medium text-on-bg-secondary"
                >
                  Range Function
                </label>
                <Select
                  id="metrics-builder-rate"
                  value={builderState.rateFn}
                  onChange={(event) =>
                    updateBuilder({
                      ...builderState,
                      rateFn: event.target.value as PromQLRateFn,
                      scaleMultiplier: undefined,
                    })
                  }
                  className="h-8 text-xs"
                >
                  <option value="none">None</option>
                  <option value="rate">rate</option>
                  <option value="irate">irate</option>
                  <option value="increase">increase</option>
                </Select>
              </div>

              <div className="md:col-span-1">
                <label
                  htmlFor="metrics-builder-window"
                  className="mb-1 block text-xs font-medium text-on-bg-secondary"
                >
                  Window
                </label>
                <Select
                  id="metrics-builder-window"
                  value={builderState.rateWindow}
                  disabled={builderState.rateFn === 'none'}
                  onChange={(event) =>
                    updateBuilder({
                      ...builderState,
                      rateWindow: event.target.value as PromQLRateWindow,
                    })
                  }
                  mono
                  className="h-8 text-xs"
                >
                  <option value="1m">1m</option>
                  <option value="5m">5m</option>
                  <option value="15m">15m</option>
                  <option value="1h">1h</option>
                </Select>
              </div>

              {/* Aggregation */}
              <div className="md:col-span-1">
                <label
                  htmlFor="metrics-builder-agg"
                  className="mb-1 block text-xs font-medium text-on-bg-secondary"
                >
                  Aggregate
                </label>
                <Select
                  id="metrics-builder-agg"
                  value={builderState.aggregation}
                  onChange={(event) =>
                    updateBuilder({
                      ...builderState,
                      aggregation: event.target.value as PromQLAggregation,
                    })
                  }
                  className="h-8 text-xs"
                >
                  <option value="none">None</option>
                  <option value="avg">avg</option>
                  <option value="sum">sum</option>
                  <option value="max">max</option>
                  <option value="min">min</option>
                </Select>
              </div>

              <div className="md:col-span-2">
                <label
                  htmlFor="metrics-builder-groupby"
                  className="mb-1 block text-xs font-medium text-on-bg-secondary"
                >
                  Group By
                </label>
                <Input
                  id="metrics-builder-groupby"
                  mono
                  disabled={builderState.aggregation === 'none'}
                  value={groupByText}
                  onChange={(event) => {
                    const text = event.target.value;
                    setGroupByText(text);
                    updateBuilder({
                      ...builderState,
                      groupBy: text
                        .split(',')
                        .map((s) => s.trim())
                        .filter(Boolean),
                    });
                  }}
                  placeholder="hostname, if_name"
                  className="h-8 text-xs"
                />
              </div>
            </div>

            {/* Label filters */}
            <div className="space-y-2">
              <div className="flex items-center justify-between">
                <span className="text-xs font-medium text-on-bg-secondary">Label Filters</span>
                <Button
                  variant="secondary"
                  size="xs"
                  leftIcon={<MaterialIcon name="add" size={14} />}
                  onClick={() =>
                    updateBuilder({
                      ...builderState,
                      filters: [
                        ...builderState.filters,
                        {
                          id: `f-${Date.now()}-${builderState.filters.length}`,
                          label: availableLabels[0] ?? 'device_id',
                          op: '=',
                          value: '',
                        },
                      ],
                    })
                  }
                >
                  Add filter
                </Button>
              </div>

              {builderState.filters.map((filter, idx) => {
                const valueListId = `label-values-${filter.id}`;
                const cacheKey = `${selectedDatasourceId}|${builderState.metric.trim()}|${filter.label.trim()}`;
                const valueSuggestions = labelValueCache[cacheKey] ?? [];

                return (
                  <div key={filter.id} className="flex flex-wrap items-center gap-2">
                    <Select
                      aria-label={`Filter label ${idx + 1}`}
                      mono
                      value={filter.label}
                      onChange={(event) => {
                        const nextLabel = event.target.value;
                        updateBuilder({
                          ...builderState,
                          filters: builderState.filters.map((item) =>
                            item.id === filter.id ? { ...item, label: nextLabel } : item,
                          ),
                        });
                        fetchValuesForLabel(nextLabel);
                      }}
                      className="h-8 w-44 text-xs"
                    >
                      {!availableLabels.includes(filter.label) && filter.label && (
                        <option value={filter.label}>{filter.label}</option>
                      )}
                      {(availableLabels.length > 0
                        ? availableLabels
                        : ['device_id', 'hostname', 'if_name', 'vendor', 'ip']
                      ).map((label) => (
                        <option key={label} value={label}>
                          {label}
                        </option>
                      ))}
                    </Select>

                    <Select
                      aria-label={`Filter operator ${idx + 1}`}
                      mono
                      value={filter.op}
                      onChange={(event) =>
                        updateBuilder({
                          ...builderState,
                          filters: builderState.filters.map((item) =>
                            item.id === filter.id
                              ? { ...item, op: event.target.value as PromQLFilterOp }
                              : item,
                          ),
                        })
                      }
                      className="h-8 w-20 text-xs"
                    >
                      <option value="=">=</option>
                      <option value="!=">!=</option>
                      <option value="=~">=~</option>
                      <option value="!~">!~</option>
                    </Select>

                    <div className="min-w-[12rem] flex-1">
                      <Input
                        aria-label={`Filter value ${idx + 1}`}
                        list={valueListId}
                        mono
                        value={filter.value}
                        onFocus={() => fetchValuesForLabel(filter.label)}
                        onChange={(event) =>
                          updateBuilder({
                            ...builderState,
                            filters: builderState.filters.map((item) =>
                              item.id === filter.id ? { ...item, value: event.target.value } : item,
                            ),
                          })
                        }
                        placeholder="Value..."
                        className="h-8 text-xs"
                      />
                      <datalist id={valueListId}>
                        {valueSuggestions.map((val) => (
                          <option key={val} value={val} />
                        ))}
                      </datalist>
                    </div>

                    <IconButton
                      variant="ghost"
                      size="sm"
                      aria-label={`Remove filter ${idx + 1}`}
                      onClick={() =>
                        updateBuilder({
                          ...builderState,
                          filters: builderState.filters.filter((item) => item.id !== filter.id),
                        })
                      }
                    >
                      <MaterialIcon name="remove" size={16} />
                    </IconButton>
                  </div>
                );
              })}
            </div>

            {/* Live compiled PromQL preview + explain bar */}
            <div className="flex flex-wrap items-center justify-between gap-2 border-t border-outline pt-2 text-xs">
              <code className="min-w-0 flex-1 truncate font-mono text-on-bg">{rawQuery}</code>
              <span className="shrink-0 font-mono text-[11px] theia-tabular text-on-bg-muted">
                {queryPlanSummary}
              </span>
            </div>
          </div>
        ) : (
          /* Raw PromQL Editor */
          <div className="space-y-2">
            <Textarea
              ref={rawTextareaRef}
              aria-label="PromQL query"
              mono
              rows={3}
              value={rawQuery}
              onChange={(event) => {
                setRawQuery(event.target.value);
                setActiveTemplateId(null);
              }}
              onKeyDown={handleRawKeyDown}
              placeholder="e.g. rate(theia_interface_rx_bytes_total[5m]) * 8"
              className="text-xs"
            />
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-1">
                {availableLabels.slice(0, 6).map((label) => (
                  <button
                    key={label}
                    type="button"
                    onClick={() => handleInsertChip(`${label}=""`)}
                    className="rounded border border-outline bg-surface-container px-1.5 py-0.5 font-mono text-[11px] text-on-bg-secondary hover:border-outline-strong hover:text-on-bg"
                  >
                    +{label}
                  </button>
                ))}
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-mono text-[11px] theia-tabular text-on-bg-muted">
                  {queryPlanSummary}
                </span>
                <Button
                  variant="ghost"
                  size="xs"
                  onClick={() => setRawQuery((curr) => formatPromQL(curr))}
                >
                  Format
                </Button>
              </div>
            </div>
          </div>
        )}
      </Sheet>

      {/* Unconfigured or error notices */}
      {isUnconfigured && (
        <InlineNotice tone="info" title="Metrics datasource is not configured">
          Configure <span className="font-mono text-on-bg">THEIA_VICTORIAMETRICS_URL</span> on the
          backend or add an external Prometheus / VictoriaMetrics backend under{' '}
          <strong className="font-semibold text-on-bg">Monitoring → Datasources</strong>.
        </InlineNotice>
      )}

      {emptyScopeNotice && !isUnconfigured && (
        <InlineNotice tone="info" title="No monitorable devices in scope">
          {emptyScopeNotice}
        </InlineNotice>
      )}

      {error && !isUnconfigured && (
        <InlineNotice tone="error" title="Metrics query error">
          {error}
        </InlineNotice>
      )}

      {/* Execution metadata & warnings strip */}
      {result && (
        <div className="space-y-2">
          <div className="flex flex-wrap items-center gap-3 rounded-lg border border-outline bg-surface px-3 py-2 font-mono text-xs theia-tabular text-on-bg-secondary">
            <span>Duration: {result.duration_ms} ms</span>
            {result.step_seconds !== undefined && <span>Step: {result.step_seconds}s</span>}
            <span>Series: {result.series.length}</span>
            <span>Points: {totalPoints.toLocaleString()}</span>
            {result.truncated && <Badge tone="warning">Truncated</Badge>}
          </div>

          {result.warnings && result.warnings.length > 0 && (
            <InlineNotice tone="warning" title="Query warnings">
              {result.warnings.join(' • ')}
            </InlineNotice>
          )}
        </div>
      )}

      {/* Pure-SVG Multi-Series Chart / Instant Vector Bars */}
      <MetricsPreviewChart
        series={result?.series ?? []}
        resultType={result?.result_type ?? (queryType === 'instant' ? 'vector' : 'matrix')}
        query={executedQuery || rawQuery}
        loading={running}
      />

      {/* Sortable Result Table */}
      {result && tableRows.length > 0 && (
        <Sheet>
          <div className="flex items-center justify-between border-b border-outline px-4 py-2.5">
            <h3 className="text-xs font-semibold text-on-bg">
              {result.result_type === 'matrix' ? 'Series Summary' : 'Instant Values'}
            </h3>
            <span className="font-mono text-[11px] theia-tabular text-on-bg-muted">
              {tableRows.length} rows
            </span>
          </div>
          <div className="overflow-x-auto">
            <table className="w-full border-collapse text-left text-xs">
              <thead>
                <tr className="border-b border-outline bg-surface-container/60 text-[11px] font-medium text-on-bg-secondary">
                  {(
                    [
                      ['series', 'Series', 'left'],
                      ['latest', result.result_type === 'matrix' ? 'Latest' : 'Value', 'right'],
                      ['min', 'Min', 'right'],
                      ['avg', 'Avg', 'right'],
                      ['max', 'Max', 'right'],
                      ['samples', 'Samples', 'right'],
                    ] as Array<[SortColumn, string, 'left' | 'right']>
                  ).map(([col, label, align]) => (
                    <th
                      key={col}
                      aria-sort={
                        sortCol === col ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'
                      }
                      className={`px-3 py-2 ${align === 'right' ? 'text-right' : 'text-left'}`}
                    >
                      <button
                        type="button"
                        onClick={() => toggleSort(col)}
                        className="inline-flex items-center gap-1 hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
                      >
                        <span>{label}</span>
                        {sortCol === col && (
                          <MaterialIcon
                            name={sortDir === 'asc' ? 'expand_less' : 'expand_more'}
                            size={14}
                          />
                        )}
                      </button>
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className="divide-y divide-outline">
                {tableRows.map((row) => (
                  <tr key={row.id} className="hover:bg-surface-container/40">
                    <td className="max-w-xl px-3 py-2 font-mono text-xs text-on-bg">
                      <div className="flex flex-wrap items-center gap-1">
                        {row.metric.__name__ && (
                          <span className="font-semibold text-on-bg">{row.metric.__name__}</span>
                        )}
                        {Object.entries(row.metric)
                          .filter(([k]) => k !== '__name__')
                          .sort(([a], [b]) => a.localeCompare(b))
                          .map(([k, v]) => (
                            <Badge key={`${k}=${v}`} tone="neutral" mono>
                              {k}=&quot;{v}&quot;
                            </Badge>
                          ))}
                      </div>
                    </td>
                    <td className="px-3 py-2 text-right font-mono font-medium theia-tabular text-on-bg">
                      {formatMetricValue(row.latest, unitHint)}
                    </td>
                    <td className="px-3 py-2 text-right font-mono theia-tabular text-on-bg-secondary">
                      {formatMetricValue(row.min, unitHint)}
                    </td>
                    <td className="px-3 py-2 text-right font-mono theia-tabular text-on-bg-secondary">
                      {formatMetricValue(row.avg, unitHint)}
                    </td>
                    <td className="px-3 py-2 text-right font-mono theia-tabular text-on-bg-secondary">
                      {formatMetricValue(row.max, unitHint)}
                    </td>
                    <td className="px-3 py-2 text-right font-mono theia-tabular text-on-bg-muted">
                      {row.samples.toLocaleString()}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Sheet>
      )}
    </div>
  );
}
