/**
 * Virtualized NOC Log Explorer with full mikrotik-logs.json parity plus ADR-0007 capabilities:
 * multi-scope picker, RBAC-gated System Logs toggle, time presets/custom/zoom, severity & topic
 * filtering, include/exclude regex, Saved Queries, CSV/JSON export, 3 clickable KPI cards,
 * stacked volume histogram, Top Breakdown bar gauge, and 2,000-entry capped Live Tail.
 */
import { type FormEvent, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  DatasourceNotConfiguredError,
  type MonitoringDatasource,
  queryMonitoringRawLogs,
} from '../../api/monitoringDatasources';
import {
  createSavedLogQuery,
  deleteSavedLogQuery,
  exportMonitoringLogs,
  fetchMonitoringLogAggregations,
  fetchMonitoringLogHistogram,
  fetchSavedLogQueries,
  type LogAggregationsResponse,
  type LogDirection,
  type LogEntryDTO,
  type LogExportFormat,
  type LogHistogramGroupBy,
  type LogHistogramResponse,
  type LogQueryFilter,
  type LogSeverity,
  type LogSummaryCounts,
  queryMonitoringLogs,
  type SavedLogQuery,
  VictoriaLogsNotConfiguredError,
} from '../../api/monitoringLogs';
import { useAuth } from '../../contexts/AuthContext';
import { adaptAreaColor, useTheme } from '../../contexts/ThemeContext';
import type { Area, CanvasMap, Device } from '../../types/api';
import { MaterialIcon } from '../MaterialIcon';
import { ModalDialog } from '../ModalDialog';
import {
  Badge,
  Button,
  EmptyState,
  FormField,
  IconButton,
  InlineNotice,
  Input,
  type OperationalGlyphStatus,
  Select,
  Sheet,
  StatusBadge,
  StatusGlyph,
  Textarea,
} from '../ui';
import { escapeRegexLiteral, type MonitoringDrilldownTarget } from './drilldown';
import { LogStreamTable } from './LogStreamTable';
import { LogVolumePanels } from './LogVolumePanels';
import { useLogLiveTail } from './useLogLiveTail';

type ScopeType = 'fleet' | 'devices' | 'areas' | 'map' | 'vendor';
type TimePreset = '15m' | '1h' | '6h' | '24h' | '7d' | '30d' | '90d' | 'custom';
type PopoverId = 'devices' | 'areas' | 'customTime' | 'topics' | 'saved';

const MAX_CUSTOM_RANGE_MS = 90 * 24 * 60 * 60 * 1000;
const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function logEntryIdentityKey(entry: LogEntryDTO): string {
  return `${entry.timestamp}|${entry.stream_id ?? ''}|${entry.device_id ?? entry.source_ip ?? ''}|${entry.severity}|${entry.topic}|${entry.message}`;
}

const TIME_PRESET_MS: Record<Exclude<TimePreset, 'custom'>, number> = {
  '15m': 15 * 60 * 1000,
  '1h': 60 * 60 * 1000,
  '6h': 6 * 60 * 60 * 1000,
  '24h': 24 * 60 * 60 * 1000,
  '7d': 7 * 24 * 60 * 60 * 1000,
  '30d': 30 * 24 * 60 * 60 * 1000,
  '90d': 90 * 24 * 60 * 60 * 1000,
};

const STEP_OPTIONS = ['auto', '30s', '1m', '2m', '5m', '10m', '15m', '30m', '1h', '2h'] as const;

const AUTO_REFRESH_OPTIONS = [
  { value: 'off', label: 'Off', ms: 0 },
  { value: '15s', label: '15s', ms: 15_000 },
  { value: '30s', label: '30s', ms: 30_000 },
  { value: '1m', label: '1m', ms: 60_000 },
  { value: '5m', label: '5m', ms: 300_000 },
] as const;

const DEFAULT_ROUTEROS_TOPICS = [
  'system',
  'interface',
  'firewall',
  'dhcp',
  'dns',
  'wireless',
  'ppp',
  'pppoe',
  'l2tp',
  'ipsec',
  'bgp',
  'ospf',
  'route',
  'ssh',
  'account',
  'caps',
  'health',
  'script',
  'ups',
  'wireguard',
  'ntp',
  'certificate',
  'hotspot',
  'raw',
];

const SEVERITY_PILLS: Array<{
  id: LogSeverity;
  label: string;
  glyph: OperationalGlyphStatus;
  activeClass: string;
}> = [
  {
    id: 'critical',
    label: 'Critical',
    glyph: 'critical',
    activeClass: 'border-status-critical-border bg-status-critical-bg text-status-critical',
  },
  {
    id: 'error',
    label: 'Error',
    glyph: 'down',
    activeClass: 'border-status-down-border bg-status-down-bg text-status-down',
  },
  {
    id: 'warning',
    label: 'Warning',
    glyph: 'warning',
    activeClass: 'border-status-warning-border bg-status-warning-bg text-warning',
  },
  {
    id: 'info',
    label: 'Info',
    glyph: 'probing',
    activeClass: 'border-info-border bg-info-bg text-info',
  },
  {
    id: 'debug',
    label: 'Debug',
    glyph: 'unknown',
    activeClass: 'border-outline-strong bg-surface-container-high text-on-bg',
  },
];

const PAGE_LIMIT = 200;

export interface LogExplorerProps {
  devices: Device[];
  areas: Area[];
  savedMaps: CanvasMap[];
  selectedAreaId: string | null;
  selectedMapId: string | null;
  initialTarget?: MonitoringDrilldownTarget | null;
  datasources?: MonitoringDatasource[];
}

function pickDefaultLogsDatasource(items: MonitoringDatasource[]): string {
  const def = items.find((d) => d.is_default);
  if (def) return def.id;
  const sys = items.find((d) => d.is_system);
  if (sys) return sys.id;
  return items[0]?.id ?? '';
}

function toDatetimeLocalValue(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(
    date.getHours(),
  )}:${pad(date.getMinutes())}`;
}

function arraysEqual(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false;
  const setA = new Set(a);
  return b.every((item) => setA.has(item));
}

/** Renders the complete NOC Log Explorer workspace. */
export function LogExplorer({
  devices,
  areas,
  savedMaps,
  selectedAreaId,
  selectedMapId,
  initialTarget = null,
  datasources = [],
}: LogExplorerProps) {
  const { hasPermission } = useAuth();
  const { resolvedTheme } = useTheme();
  const canViewSystemLogs = hasPermission('monitoring:system:read');
  const canShareQueries = hasPermission('dashboards:write') || hasPermission('datasources:manage');

  const logDatasources = useMemo(() => datasources.filter((d) => d.kind === 'logs'), [datasources]);
  const [selectedDatasourceId, setSelectedDatasourceId] = useState<string>(() =>
    pickDefaultLogsDatasource(logDatasources),
  );

  useEffect(() => {
    if (logDatasources.length === 0) {
      setSelectedDatasourceId('');
      return;
    }
    if (!logDatasources.some((d) => d.id === selectedDatasourceId)) {
      setSelectedDatasourceId(pickDefaultLogsDatasource(logDatasources));
    }
  }, [logDatasources, selectedDatasourceId]);

  const selectedLogsDatasource = useMemo(
    () => logDatasources.find((d) => d.id === selectedDatasourceId) ?? null,
    [logDatasources, selectedDatasourceId],
  );
  const isLokiDatasource = selectedLogsDatasource?.type === 'loki';
  const [lokiQueryInput, setLokiQueryInput] = useState('{job=~".+"}');
  const [lokiQuery, setLokiQuery] = useState('{job=~".+"}');

  // Scope & filter state
  const [scopeType, setScopeType] = useState<ScopeType>('fleet');
  const [selectedDeviceIds, setSelectedDeviceIds] = useState<string[]>([]);
  const [selectedAreaIds, setSelectedAreaIds] = useState<string[]>(() =>
    selectedAreaId ? [selectedAreaId] : [],
  );
  const [scopeMapId, setScopeMapId] = useState<string>(selectedMapId ?? savedMaps[0]?.id ?? '');
  const [selectedVendor, setSelectedVendor] = useState<string>('');
  const [includeSystemLogs, setIncludeSystemLogs] = useState(false);

  const [severities, setSeverities] = useState<LogSeverity[]>([]);
  const [topics, setTopics] = useState<string[]>([]);
  const [sourceIp, setSourceIp] = useState('');
  const [includeRegexInput, setIncludeRegexInput] = useState('');
  const [excludeRegexInput, setExcludeRegexInput] = useState('');
  const [includeRegex, setIncludeRegex] = useState('');
  const [excludeRegex, setExcludeRegex] = useState('');

  // Time & refresh state
  const [timePreset, setTimePreset] = useState<TimePreset>('1h');
  const [appliedCustomRange, setAppliedCustomRange] = useState<{
    start: string;
    end: string;
  } | null>(null);
  const [draftCustomStart, setDraftCustomStart] = useState('');
  const [draftCustomEnd, setDraftCustomEnd] = useState('');
  const [customRangeError, setCustomRangeError] = useState<string | null>(null);
  const [zoomRange, setZoomRange] = useState<{ start: string; end: string } | null>(null);
  const [step, setStep] = useState<string>('5m');
  const [groupBy, setGroupBy] = useState<LogHistogramGroupBy>('topic');
  const [direction, setDirection] = useState<LogDirection>('desc');
  const [autoRefresh, setAutoRefresh] = useState<string>('off');
  const [refreshTick, setRefreshTick] = useState(0);
  const [liveTailActive, setLiveTailActive] = useState(false);

  // Popover / modal state
  const [openPopover, setOpenPopover] = useState<PopoverId | null>(null);
  const [deviceSearch, setDeviceSearch] = useState('');
  const [topicSearch, setTopicSearch] = useState('');
  const [saveModalOpen, setSaveModalOpen] = useState(false);
  const [saveName, setSaveName] = useState('');
  const [saveDescription, setSaveDescription] = useState('');
  const [saveShared, setSaveShared] = useState(false);
  const [savingQuery, setSavingQuery] = useState(false);
  const [saveQueryError, setSaveQueryError] = useState<string | null>(null);

  // Data state
  const [entries, setEntries] = useState<LogEntryDTO[]>([]);
  const [hasMore, setHasMore] = useState(false);
  const [summary, setSummary] = useState<LogSummaryCounts | null>(null);
  const [histogram, setHistogram] = useState<LogHistogramResponse | null>(null);
  const [aggregations, setAggregations] = useState<LogAggregationsResponse | null>(null);
  const [savedQueries, setSavedQueries] = useState<SavedLogQuery[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [exportingFormat, setExportingFormat] = useState<LogExportFormat | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notConfigured, setNotConfigured] = useState(false);

  const queryAbortRef = useRef<AbortController | null>(null);
  const loadMoreAbortRef = useRef<AbortController | null>(null);
  const activeWindowRef = useRef<{ start: string; end: string } | null>(null);
  const popoverRefs = useRef<Partial<Record<PopoverId, HTMLDivElement | null>>>({});
  const lastAppliedRequestIdRef = useRef<number | null>(null);

  // Automatically disable Live Tail when switching to a Loki datasource.
  useEffect(() => {
    if (isLokiDatasource && liveTailActive) {
      setLiveTailActive(false);
    }
  }, [isLokiDatasource, liveTailActive]);

  // Hydrate contextual drill-down target synchronously on new requestId.
  useEffect(() => {
    if (initialTarget?.tab !== 'logs') return;
    if (lastAppliedRequestIdRef.current === initialTarget.requestId) return;
    lastAppliedRequestIdRef.current = initialTarget.requestId;

    setLiveTailActive(false);
    setZoomRange(null);

    if (initialTarget.deviceIds && initialTarget.deviceIds.length > 0) {
      setScopeType('devices');
      setSelectedDeviceIds(initialTarget.deviceIds);
      setSourceIp('');
    } else if (initialTarget.deviceId) {
      setScopeType('devices');
      setSelectedDeviceIds([initialTarget.deviceId]);
      setSourceIp('');
    } else if (initialTarget.areaId) {
      setScopeType('areas');
      setSelectedAreaIds([initialTarget.areaId]);
      setSourceIp(initialTarget.ip ?? '');
    } else if (initialTarget.mapId) {
      setScopeType('map');
      setScopeMapId(initialTarget.mapId);
      setSourceIp(initialTarget.ip ?? '');
    } else if (initialTarget.vendor) {
      setScopeType('vendor');
      setSelectedVendor(initialTarget.vendor);
      setSourceIp(initialTarget.ip ?? '');
    } else {
      setScopeType('fleet');
      setSourceIp(initialTarget.ip ?? '');
    }

    if (initialTarget.query?.trim()) {
      const trimmed = initialTarget.query.trim();
      setIncludeRegexInput(trimmed);
      setIncludeRegex(trimmed);
      setLokiQueryInput(trimmed);
      setLokiQuery(trimmed);
    } else if (initialTarget.interfaceName?.trim()) {
      const escaped = escapeRegexLiteral(initialTarget.interfaceName.trim());
      setIncludeRegexInput(escaped);
      setIncludeRegex(escaped);
    } else {
      setIncludeRegexInput('');
      setIncludeRegex('');
    }

    if (initialTarget.start && initialTarget.end) {
      setAppliedCustomRange({ start: initialTarget.start, end: initialTarget.end });
      setTimePreset('custom');
    }
  }, [initialTarget]);

  // Debounce regex inputs (300ms)
  useEffect(() => {
    const timer = window.setTimeout(() => {
      setIncludeRegex(includeRegexInput.trim());
    }, 300);
    return () => window.clearTimeout(timer);
  }, [includeRegexInput]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setExcludeRegex(excludeRegexInput.trim());
    }, 300);
    return () => window.clearTimeout(timer);
  }, [excludeRegexInput]);

  // Keep map default synced if savedMaps load after mount.
  useEffect(() => {
    if (!scopeMapId && (selectedMapId || savedMaps[0]?.id)) {
      setScopeMapId(selectedMapId ?? savedMaps[0]?.id ?? '');
    }
  }, [savedMaps, scopeMapId, selectedMapId]);

  // Close active popover on Escape or outside pointerdown.
  useEffect(() => {
    if (openPopover === null) return;
    const closePopover = () => {
      if (openPopover === 'customTime') {
        setDraftCustomStart(
          appliedCustomRange ? toDatetimeLocalValue(appliedCustomRange.start) : '',
        );
        setDraftCustomEnd(appliedCustomRange ? toDatetimeLocalValue(appliedCustomRange.end) : '');
        setCustomRangeError(null);
      }
      setOpenPopover(null);
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        closePopover();
      }
    };
    const handlePointerDown = (event: PointerEvent) => {
      const container = popoverRefs.current[openPopover];
      if (container && event.target instanceof Node && !container.contains(event.target)) {
        closePopover();
      }
    };
    document.addEventListener('keydown', handleKeyDown);
    document.addEventListener('pointerdown', handlePointerDown);
    return () => {
      document.removeEventListener('keydown', handleKeyDown);
      document.removeEventListener('pointerdown', handlePointerDown);
    };
  }, [appliedCustomRange, openPopover]);

  // Load saved queries on mount.
  useEffect(() => {
    const controller = new AbortController();
    void fetchSavedLogQueries({ signal: controller.signal })
      .then((items) => {
        if (!controller.signal.aborted) {
          setSavedQueries(items);
        }
      })
      .catch(() => {
        // Non-blocking: saved queries dropdown stays empty if unavailable.
      });
    return () => controller.abort();
  }, []);

  const activeFilter = useMemo<LogQueryFilter>(() => {
    const filter: LogQueryFilter = {};
    // Omit datasource_id only when the bundled system datasource is also the active default;
    // otherwise send its explicit ID so switching back from an external default routes to bundled VL.
    if (
      selectedLogsDatasource &&
      !(selectedLogsDatasource.is_system && selectedLogsDatasource.is_default)
    ) {
      filter.datasource_id = selectedLogsDatasource.id;
    }
    if (canViewSystemLogs && !isLokiDatasource && includeSystemLogs) {
      filter.source_type = 'all';
    }
    if (scopeType === 'devices' && selectedDeviceIds.length > 0) {
      filter.device_ids = selectedDeviceIds;
    } else if (scopeType === 'areas' && selectedAreaIds.length > 0) {
      filter.area_ids = selectedAreaIds;
    } else if (scopeType === 'map' && scopeMapId) {
      filter.map_id = scopeMapId;
    } else if (scopeType === 'vendor' && selectedVendor) {
      filter.vendors = [selectedVendor];
    }
    if (severities.length > 0) filter.severities = severities;
    if (topics.length > 0) filter.topics = topics;
    if (sourceIp.trim()) filter.source_ip = sourceIp.trim();
    if (includeRegex) filter.include_regex = includeRegex;
    if (excludeRegex) filter.exclude_regex = excludeRegex;
    return filter;
  }, [
    canViewSystemLogs,
    excludeRegex,
    includeRegex,
    includeSystemLogs,
    isLokiDatasource,
    scopeMapId,
    scopeType,
    selectedAreaIds,
    selectedDeviceIds,
    selectedLogsDatasource,
    selectedVendor,
    severities,
    sourceIp,
    topics,
  ]);

  const resolveTimeWindow = useCallback((): { start: string; end: string } => {
    if (zoomRange) {
      return zoomRange;
    }
    if (timePreset === 'custom' && appliedCustomRange) {
      return appliedCustomRange;
    }
    const now = Date.now();
    const duration = TIME_PRESET_MS[timePreset === 'custom' ? '1h' : timePreset];
    return {
      start: new Date(now - duration).toISOString(),
      end: new Date(now).toISOString(),
    };
  }, [appliedCustomRange, timePreset, zoomRange]);

  const liveTail = useLogLiveTail({
    enabled: liveTailActive && !isLokiDatasource,
    filter: activeFilter,
  });

  // Fetch query + histogram + aggregations whenever filters/window/refresh change (paused in Live Tail).
  useEffect(() => {
    if (liveTailActive && !isLokiDatasource) {
      queryAbortRef.current?.abort();
      loadMoreAbortRef.current?.abort();
      setLoading(false);
      setLoadingMore(false);
      return;
    }

    queryAbortRef.current?.abort();
    loadMoreAbortRef.current?.abort();
    setLoadingMore(false);

    const controller = new AbortController();
    queryAbortRef.current = controller;

    const { start, end } = resolveTimeWindow();
    activeWindowRef.current = { start, end };
    setLoading(true);
    setError(null);
    setNotConfigured(false);

    // Loki datasources use POST /api/v1/monitoring/query/logs (never structured VictoriaLogs endpoints).
    if (isLokiDatasource && selectedLogsDatasource) {
      const effectiveLogQL = lokiQuery.trim() || '{job=~".+"}';
      void queryMonitoringRawLogs(
        {
          datasource_id: selectedLogsDatasource.id,
          query: effectiveLogQL,
          start,
          end,
          limit: PAGE_LIMIT,
          direction,
        },
        { signal: controller.signal },
      )
        .then((rawRes) => {
          if (controller.signal.aborted) return;
          setEntries(rawRes.entries ?? []);
          setHasMore(Boolean(rawRes.has_more));
          setSummary(null);
          setHistogram(null);
          setAggregations(null);
        })
        .catch((err: unknown) => {
          if (controller.signal.aborted) return;
          if (
            err instanceof VictoriaLogsNotConfiguredError ||
            err instanceof DatasourceNotConfiguredError
          ) {
            setNotConfigured(true);
            setError(err.message);
          } else {
            setError(err instanceof Error ? err.message : 'Failed to load Loki logs');
          }
        })
        .finally(() => {
          if (!controller.signal.aborted) {
            setLoading(false);
          }
        });

      return () => {
        controller.abort();
        loadMoreAbortRef.current?.abort();
      };
    }

    void Promise.all([
      queryMonitoringLogs(
        {
          ...activeFilter,
          start,
          end,
          limit: PAGE_LIMIT,
          direction,
          include_summary: false,
        },
        { signal: controller.signal },
      ),
      fetchMonitoringLogHistogram(
        {
          ...activeFilter,
          start,
          end,
          step,
          group_by: groupBy,
          max_series: 8,
        },
        { signal: controller.signal },
      ),
      fetchMonitoringLogAggregations(
        {
          ...activeFilter,
          start,
          end,
          top_limit: 10,
          facet_limit: 50,
        },
        { signal: controller.signal },
      ),
    ])
      .then(([queryRes, histRes, aggRes]) => {
        if (controller.signal.aborted) return;
        setEntries(queryRes.entries ?? []);
        setHasMore(Boolean(queryRes.has_more));
        setSummary(aggRes.summary ?? histRes.summary ?? queryRes.summary ?? null);
        setHistogram(histRes);
        setAggregations(aggRes);
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return;
        if (
          err instanceof VictoriaLogsNotConfiguredError ||
          err instanceof DatasourceNotConfiguredError
        ) {
          setNotConfigured(true);
          setError(err.message);
        } else {
          setError(err instanceof Error ? err.message : 'Failed to load logs');
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) {
          setLoading(false);
        }
      });

    return () => {
      controller.abort();
      loadMoreAbortRef.current?.abort();
    };
  }, [
    activeFilter,
    direction,
    groupBy,
    isLokiDatasource,
    liveTailActive,
    lokiQuery,
    refreshTick,
    resolveTimeWindow,
    selectedLogsDatasource,
    step,
  ]);

  // Auto-refresh interval (suspended during Live Tail).
  useEffect(() => {
    if (liveTailActive || autoRefresh === 'off') {
      return;
    }
    const option = AUTO_REFRESH_OPTIONS.find((opt) => opt.value === autoRefresh);
    if (!option || option.ms <= 0) {
      return;
    }
    const timer = window.setInterval(() => {
      setRefreshTick((t) => t + 1);
    }, option.ms);
    return () => window.clearInterval(timer);
  }, [autoRefresh, liveTailActive]);

  const handleLoadMore = useCallback(async () => {
    if (loadingMore || entries.length === 0) return;
    const activeWindow = activeWindowRef.current ?? resolveTimeWindow();
    const anchor = entries[entries.length - 1]?.timestamp;
    if (!anchor) {
      setHasMore(false);
      return;
    }

    const windowStartMs = Date.parse(activeWindow.start);
    const windowEndMs = Date.parse(activeWindow.end);
    const anchorMs = Date.parse(anchor);
    if (
      !Number.isFinite(windowStartMs) ||
      !Number.isFinite(windowEndMs) ||
      !Number.isFinite(anchorMs)
    ) {
      setHasMore(false);
      return;
    }

    // Nudge the inclusive VictoriaLogs boundary by 1ms and ensure nextStart < nextEnd.
    const nextStartMs = direction === 'asc' ? anchorMs + 1 : windowStartMs;
    const nextEndMs = direction === 'desc' ? anchorMs - 1 : windowEndMs;
    if (nextStartMs >= nextEndMs) {
      setHasMore(false);
      return;
    }

    loadMoreAbortRef.current?.abort();
    const controller = new AbortController();
    loadMoreAbortRef.current = controller;

    setLoadingMore(true);
    try {
      const res =
        isLokiDatasource && selectedLogsDatasource
          ? await queryMonitoringRawLogs(
              {
                datasource_id: selectedLogsDatasource.id,
                query: lokiQuery.trim() || '{job=~".+"}',
                start: new Date(nextStartMs).toISOString(),
                end: new Date(nextEndMs).toISOString(),
                limit: PAGE_LIMIT,
                direction,
              },
              { signal: controller.signal },
            )
          : await queryMonitoringLogs(
              {
                ...activeFilter,
                start: new Date(nextStartMs).toISOString(),
                end: new Date(nextEndMs).toISOString(),
                limit: PAGE_LIMIT,
                direction,
                include_summary: false,
              },
              { signal: controller.signal },
            );
      if (controller.signal.aborted) return;

      const seen = new Set(entries.map(logEntryIdentityKey));
      const fresh: LogEntryDTO[] = [];
      for (const item of res.entries ?? []) {
        const key = logEntryIdentityKey(item);
        if (!seen.has(key)) {
          seen.add(key);
          fresh.push(item);
        }
      }

      if (fresh.length === 0) {
        setHasMore(false);
      } else {
        setEntries((prev) => [...prev, ...fresh]);
        setHasMore(Boolean(res.has_more));
      }
    } catch (err: unknown) {
      if (controller.signal.aborted) return;
      setError(
        err instanceof Error
          ? err.message
          : direction === 'desc'
            ? 'Failed to load older logs'
            : 'Failed to load newer logs',
      );
    } finally {
      if (!controller.signal.aborted) {
        setLoadingMore(false);
      }
    }
  }, [
    activeFilter,
    direction,
    entries,
    isLokiDatasource,
    loadingMore,
    lokiQuery,
    resolveTimeWindow,
    selectedLogsDatasource,
  ]);

  const handleExport = useCallback(
    async (format: LogExportFormat) => {
      setExportingFormat(format);
      setError(null);
      try {
        const { start, end } = activeWindowRef.current ?? resolveTimeWindow();
        const result = await exportMonitoringLogs({
          ...activeFilter,
          start,
          end,
          format,
          direction,
        });
        const url = URL.createObjectURL(result.blob);
        const link = document.createElement('a');
        try {
          link.href = url;
          link.download = result.filename;
          document.body.appendChild(link);
          link.click();
        } finally {
          link.remove();
          window.setTimeout(() => URL.revokeObjectURL(url), 1000);
        }
      } catch (err: unknown) {
        setError(err instanceof Error ? err.message : `Failed to export ${format.toUpperCase()}`);
      } finally {
        setExportingFormat(null);
      }
    },
    [activeFilter, direction, resolveTimeWindow],
  );

  const toggleSeverity = useCallback((sev: LogSeverity) => {
    setSeverities((prev) =>
      prev.includes(sev) ? prev.filter((item) => item !== sev) : [...prev, sev],
    );
  }, []);

  const toggleTopic = useCallback((topic: string) => {
    setTopics((prev) =>
      prev.includes(topic) ? prev.filter((item) => item !== topic) : [...prev, topic],
    );
  }, []);

  const handleFilterDevice = useCallback((deviceId: string) => {
    const trimmed = deviceId.trim();
    if (!trimmed || trimmed.toLowerCase() === 'other' || !UUID_PATTERN.test(trimmed)) {
      return;
    }
    setScopeType('devices');
    setSelectedDeviceIds((prev) => (prev.includes(trimmed) ? prev : [...prev, trimmed]));
  }, []);

  const handleFilterSourceIp = useCallback((ip: string) => {
    setSourceIp(ip);
  }, []);

  const handleSaveQuery = async (event: FormEvent) => {
    event.preventDefault();
    if (!saveName.trim()) {
      setSaveQueryError('Query name is required.');
      return;
    }
    setSavingQuery(true);
    setSaveQueryError(null);
    try {
      const created = await createSavedLogQuery({
        name: saveName.trim(),
        description: saveDescription.trim(),
        is_shared: canShareQueries ? saveShared : false,
        filters: {
          ...activeFilter,
          scope_type: scopeType,
          range_preset: timePreset,
          step,
          group_by: groupBy,
        },
      });
      setSavedQueries((prev) => [created, ...prev]);
      setSaveModalOpen(false);
      setSaveName('');
      setSaveDescription('');
      setSaveShared(false);
    } catch (err: unknown) {
      setSaveQueryError(err instanceof Error ? err.message : 'Failed to save query');
    } finally {
      setSavingQuery(false);
    }
  };

  const handleApplySavedQuery = useCallback(
    (query: SavedLogQuery) => {
      const f = query.filters ?? {};
      const nextScope: ScopeType =
        f.scope_type ??
        (f.device_ids?.length
          ? 'devices'
          : f.area_ids?.length
            ? 'areas'
            : f.map_id
              ? 'map'
              : f.vendors?.length
                ? 'vendor'
                : 'fleet');
      setScopeType(nextScope);
      setSelectedDeviceIds(f.device_ids ?? []);
      setSelectedAreaIds(f.area_ids ?? []);
      if (f.map_id) setScopeMapId(f.map_id);
      setSelectedVendor(f.vendors?.[0] ?? '');
      setSeverities(f.severities ?? []);
      setTopics(f.topics ?? []);
      setSourceIp(f.source_ip ?? '');
      setIncludeRegexInput(f.include_regex ?? '');
      setIncludeRegex(f.include_regex ?? '');
      setExcludeRegexInput(f.exclude_regex ?? '');
      setExcludeRegex(f.exclude_regex ?? '');
      setIncludeSystemLogs(
        canViewSystemLogs && (f.source_type === 'all' || f.source_type === 'theia_backend'),
      );
      if (f.range_preset && f.range_preset in TIME_PRESET_MS) {
        setTimePreset(f.range_preset as TimePreset);
        setZoomRange(null);
      }
      if (f.step) setStep(f.step);
      if (f.group_by) setGroupBy(f.group_by);
      setOpenPopover(null);
    },
    [canViewSystemLogs],
  );

  const handleDeleteSavedQuery = useCallback(async (queryId: string) => {
    try {
      await deleteSavedLogQuery(queryId);
      setSavedQueries((prev) => prev.filter((item) => item.id !== queryId));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : 'Failed to delete saved query');
    }
  }, []);

  const availableVendors = useMemo(() => {
    const set = new Set<string>();
    for (const d of devices) {
      if (d.vendor) set.add(d.vendor);
    }
    for (const v of aggregations?.facets.vendors ?? []) {
      if (v) set.add(v);
    }
    return Array.from(set).sort((a, b) => a.localeCompare(b));
  }, [aggregations?.facets.vendors, devices]);

  const availableTopics = useMemo(() => {
    const set = new Set<string>(DEFAULT_ROUTEROS_TOPICS);
    for (const t of aggregations?.facets.topics ?? []) {
      if (t) set.add(t);
    }
    for (const t of topics) {
      if (t) set.add(t);
    }
    return Array.from(set).sort((a, b) => a.localeCompare(b));
  }, [aggregations?.facets.topics, topics]);

  const filteredDevices = useMemo(() => {
    const q = deviceSearch.trim().toLowerCase();
    if (!q) return devices;
    return devices.filter(
      (d) => d.hostname.toLowerCase().includes(q) || d.ip.toLowerCase().includes(q),
    );
  }, [deviceSearch, devices]);

  const filteredTopics = useMemo(() => {
    const q = topicSearch.trim().toLowerCase();
    if (!q) return availableTopics;
    return availableTopics.filter((t) => t.toLowerCase().includes(q));
  }, [availableTopics, topicSearch]);

  const liveTailBadge = useMemo(() => {
    switch (liveTail.status) {
      case 'live':
        return { status: 'ok' as const, label: 'Live' };
      case 'connecting':
        return { status: 'probing' as const, label: 'Connecting' };
      case 'reconnecting':
        return { status: 'probing' as const, label: 'Reconnecting' };
      case 'paused':
        return { status: 'warning' as const, label: 'Paused' };
      case 'error':
        return { status: 'down' as const, label: 'Error' };
      default:
        return { status: 'unknown' as const, label: 'Idle' };
    }
  }, [liveTail.status]);

  const displayEntries = liveTailActive ? liveTail.entries : entries;
  const isNotConfiguredState = liveTailActive ? liveTail.isNotConfigured : notConfigured;
  const activeError = liveTailActive ? liveTail.error : error;

  const isCritErrActive = arraysEqual(severities, ['critical', 'error']);
  const isWarnActive = arraysEqual(severities, ['warning']);

  return (
    <div className="mx-auto flex w-full max-w-[1600px] flex-col gap-3 p-4">
      {/* Scope, Time & Live Tail Toolbar */}
      <Sheet padded className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          {/* Logs Datasource selector (when log datasources are available) */}
          {logDatasources.length > 0 && (
            <Select
              aria-label="Logs datasource"
              value={selectedDatasourceId}
              onChange={(event) => setSelectedDatasourceId(event.target.value)}
              className="h-8 w-48 text-xs"
            >
              {logDatasources.map((ds) => (
                <option key={ds.id} value={ds.id}>
                  {ds.name}
                  {ds.is_default ? ' (Default)' : ''}
                </option>
              ))}
            </Select>
          )}

          {/* Scope selector (VictoriaLogs structured mode) */}
          {!isLokiDatasource && (
            <div className="flex flex-wrap items-center gap-2">
              <Select
                aria-label="Log scope"
                value={scopeType}
                onChange={(event) => setScopeType(event.target.value as ScopeType)}
                className="h-8 w-44 text-xs"
              >
                <option value="fleet">Fleet (All Devices)</option>
                <option value="devices">Device(s)</option>
                <option value="areas">Area(s)</option>
                <option value="map">Saved Map</option>
                <option value="vendor">Vendor</option>
              </Select>

              {scopeType === 'devices' && (
                <div
                  ref={(el) => {
                    popoverRefs.current.devices = el;
                  }}
                  className="relative"
                >
                  <Button
                    variant="secondary"
                    size="sm"
                    aria-expanded={openPopover === 'devices'}
                    rightIcon={<MaterialIcon name="expand_more" size={16} />}
                    onClick={() =>
                      setOpenPopover((curr) => (curr === 'devices' ? null : 'devices'))
                    }
                  >
                    {selectedDeviceIds.length > 0
                      ? `${selectedDeviceIds.length} device${selectedDeviceIds.length === 1 ? '' : 's'}`
                      : 'Select devices'}
                  </Button>
                  {openPopover === 'devices' && (
                    <div className="absolute left-0 top-full z-30 mt-1 w-72 rounded-lg border border-outline-strong bg-elevated p-2 shadow-floating">
                      <Input
                        value={deviceSearch}
                        onChange={(event) => setDeviceSearch(event.target.value)}
                        placeholder="Filter hostname or IP..."
                        className="mb-2 h-8 text-xs"
                      />
                      <div className="max-h-56 space-y-0.5 overflow-y-auto">
                        {filteredDevices.map((device) => {
                          const checked = selectedDeviceIds.includes(device.id);
                          return (
                            <label
                              key={device.id}
                              className="flex cursor-pointer items-center gap-2 rounded px-2 py-1.5 text-xs hover:bg-surface-container"
                            >
                              <input
                                type="checkbox"
                                checked={checked}
                                onChange={() =>
                                  setSelectedDeviceIds((prev) =>
                                    checked
                                      ? prev.filter((id) => id !== device.id)
                                      : [...prev, device.id],
                                  )
                                }
                                className="h-3.5 w-3.5 rounded border-outline accent-primary"
                              />
                              <span className="min-w-0 flex-1 truncate text-on-bg">
                                {device.hostname}
                              </span>
                              <span className="font-mono text-[11px] theia-tabular text-on-bg-muted">
                                {device.ip}
                              </span>
                            </label>
                          );
                        })}
                        {filteredDevices.length === 0 && (
                          <p className="px-2 py-3 text-center text-xs text-on-bg-muted">
                            No matching devices.
                          </p>
                        )}
                      </div>
                      <div className="mt-2 flex items-center justify-between border-t border-outline pt-2">
                        <Button variant="ghost" size="xs" onClick={() => setSelectedDeviceIds([])}>
                          Clear
                        </Button>
                        <Button variant="secondary" size="xs" onClick={() => setOpenPopover(null)}>
                          Done
                        </Button>
                      </div>
                    </div>
                  )}
                </div>
              )}

              {scopeType === 'areas' && (
                <div
                  ref={(el) => {
                    popoverRefs.current.areas = el;
                  }}
                  className="relative"
                >
                  <Button
                    variant="secondary"
                    size="sm"
                    aria-expanded={openPopover === 'areas'}
                    rightIcon={<MaterialIcon name="expand_more" size={16} />}
                    onClick={() => setOpenPopover((curr) => (curr === 'areas' ? null : 'areas'))}
                  >
                    {selectedAreaIds.length > 0
                      ? `${selectedAreaIds.length} area${selectedAreaIds.length === 1 ? '' : 's'}`
                      : 'Select areas'}
                  </Button>
                  {openPopover === 'areas' && (
                    <div className="absolute left-0 top-full z-30 mt-1 w-64 rounded-lg border border-outline-strong bg-elevated p-2 shadow-floating">
                      <div className="max-h-56 space-y-0.5 overflow-y-auto">
                        {areas.map((area) => {
                          const checked = selectedAreaIds.includes(area.id);
                          return (
                            <label
                              key={area.id}
                              className="flex cursor-pointer items-center gap-2 rounded px-2 py-1.5 text-xs hover:bg-surface-container"
                            >
                              <input
                                type="checkbox"
                                checked={checked}
                                onChange={() =>
                                  setSelectedAreaIds((prev) =>
                                    checked
                                      ? prev.filter((id) => id !== area.id)
                                      : [...prev, area.id],
                                  )
                                }
                                className="h-3.5 w-3.5 rounded border-outline accent-primary"
                              />
                              <span
                                aria-hidden="true"
                                className="h-2.5 w-2.5 shrink-0 rounded-[2px]"
                                style={{
                                  backgroundColor: adaptAreaColor(area.color, resolvedTheme),
                                }}
                              />
                              <span className="min-w-0 flex-1 truncate text-on-bg">
                                {area.name}
                              </span>
                            </label>
                          );
                        })}
                        {areas.length === 0 && (
                          <p className="px-2 py-3 text-center text-xs text-on-bg-muted">
                            No areas available.
                          </p>
                        )}
                      </div>
                      <div className="mt-2 flex items-center justify-between border-t border-outline pt-2">
                        <Button variant="ghost" size="xs" onClick={() => setSelectedAreaIds([])}>
                          Clear
                        </Button>
                        <Button variant="secondary" size="xs" onClick={() => setOpenPopover(null)}>
                          Done
                        </Button>
                      </div>
                    </div>
                  )}
                </div>
              )}

              {scopeType === 'map' && (
                <Select
                  aria-label="Saved map scope"
                  value={scopeMapId}
                  onChange={(event) => setScopeMapId(event.target.value)}
                  className="h-8 w-44 text-xs"
                >
                  {savedMaps.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.name}
                    </option>
                  ))}
                </Select>
              )}

              {scopeType === 'vendor' && (
                <Select
                  aria-label="Vendor scope"
                  value={selectedVendor}
                  onChange={(event) => setSelectedVendor(event.target.value)}
                  className="h-8 w-40 text-xs"
                >
                  <option value="">All vendors</option>
                  {availableVendors.map((v) => (
                    <option key={v} value={v}>
                      {v}
                    </option>
                  ))}
                </Select>
              )}

              {canViewSystemLogs && !isLokiDatasource && (
                <label className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-md border border-outline bg-surface-container px-2.5 text-xs font-medium text-on-bg-secondary hover:border-outline-strong hover:text-on-bg">
                  <input
                    type="checkbox"
                    checked={includeSystemLogs}
                    onChange={(event) => setIncludeSystemLogs(event.target.checked)}
                    className="h-3.5 w-3.5 rounded border-outline accent-primary"
                  />
                  <span>System Logs</span>
                </label>
              )}
            </div>
          )}

          {/* Time controls & Live Tail */}
          <div className="ml-auto flex flex-wrap items-center gap-1.5">
            {!liveTailActive && (
              <>
                <div
                  role="group"
                  aria-label="Time range presets"
                  className="inline-flex flex-wrap items-center rounded-md border border-outline bg-surface-container p-0.5"
                >
                  {(['15m', '1h', '6h', '24h', '7d', '30d', '90d'] as const).map((preset) => (
                    <button
                      key={preset}
                      type="button"
                      aria-pressed={!zoomRange && timePreset === preset}
                      onClick={() => {
                        setZoomRange(null);
                        setTimePreset(preset);
                      }}
                      className={`rounded px-2 py-1 font-mono text-xs theia-tabular transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                        !zoomRange && timePreset === preset
                          ? 'bg-surface font-semibold text-on-bg'
                          : 'text-on-bg-secondary hover:text-on-bg'
                      }`}
                    >
                      {preset}
                    </button>
                  ))}
                  <div
                    ref={(el) => {
                      popoverRefs.current.customTime = el;
                    }}
                    className="relative"
                  >
                    <button
                      type="button"
                      aria-expanded={openPopover === 'customTime'}
                      onClick={() => {
                        if (openPopover === 'customTime') {
                          setDraftCustomStart(
                            appliedCustomRange
                              ? toDatetimeLocalValue(appliedCustomRange.start)
                              : '',
                          );
                          setDraftCustomEnd(
                            appliedCustomRange ? toDatetimeLocalValue(appliedCustomRange.end) : '',
                          );
                          setCustomRangeError(null);
                          setOpenPopover(null);
                        } else {
                          const win = appliedCustomRange ?? resolveTimeWindow();
                          setDraftCustomStart(toDatetimeLocalValue(win.start));
                          setDraftCustomEnd(toDatetimeLocalValue(win.end));
                          setCustomRangeError(null);
                          setOpenPopover('customTime');
                        }
                      }}
                      className={`rounded px-2 py-1 text-xs transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                        timePreset === 'custom' && !zoomRange
                          ? 'bg-surface font-semibold text-on-bg'
                          : 'text-on-bg-secondary hover:text-on-bg'
                      }`}
                    >
                      Custom
                    </button>
                    {openPopover === 'customTime' && (
                      <div className="absolute right-0 top-full z-30 mt-1.5 w-72 space-y-3 rounded-lg border border-outline-strong bg-elevated p-3 shadow-floating">
                        <FormField label="Start" htmlFor="log-custom-start">
                          <Input
                            id="log-custom-start"
                            type="datetime-local"
                            mono
                            value={draftCustomStart}
                            onChange={(event) => {
                              setDraftCustomStart(event.target.value);
                              setCustomRangeError(null);
                            }}
                            className="h-8 text-xs"
                          />
                        </FormField>
                        <FormField label="End" htmlFor="log-custom-end">
                          <Input
                            id="log-custom-end"
                            type="datetime-local"
                            mono
                            value={draftCustomEnd}
                            onChange={(event) => {
                              setDraftCustomEnd(event.target.value);
                              setCustomRangeError(null);
                            }}
                            className="h-8 text-xs"
                          />
                        </FormField>
                        {customRangeError && (
                          <p role="alert" className="text-xs text-status-down">
                            {customRangeError}
                          </p>
                        )}
                        <div className="flex justify-end gap-2">
                          <Button
                            variant="ghost"
                            size="xs"
                            onClick={() => {
                              setDraftCustomStart(
                                appliedCustomRange
                                  ? toDatetimeLocalValue(appliedCustomRange.start)
                                  : '',
                              );
                              setDraftCustomEnd(
                                appliedCustomRange
                                  ? toDatetimeLocalValue(appliedCustomRange.end)
                                  : '',
                              );
                              setCustomRangeError(null);
                              setOpenPopover(null);
                            }}
                          >
                            Cancel
                          </Button>
                          <Button
                            variant="primary"
                            size="xs"
                            onClick={() => {
                              const startMs = Date.parse(draftCustomStart);
                              const endMs = Date.parse(draftCustomEnd);
                              if (!Number.isFinite(startMs) || !Number.isFinite(endMs)) {
                                setCustomRangeError('Enter valid start and end timestamps.');
                                return;
                              }
                              if (startMs >= endMs) {
                                setCustomRangeError('Start time must be before end time.');
                                return;
                              }
                              if (endMs - startMs > MAX_CUSTOM_RANGE_MS) {
                                setCustomRangeError('Custom range cannot exceed 90 days.');
                                return;
                              }
                              setCustomRangeError(null);
                              setAppliedCustomRange({
                                start: new Date(startMs).toISOString(),
                                end: new Date(endMs).toISOString(),
                              });
                              setZoomRange(null);
                              setTimePreset('custom');
                              setOpenPopover(null);
                            }}
                          >
                            Apply
                          </Button>
                        </div>
                      </div>
                    )}
                  </div>
                </div>

                {zoomRange && (
                  <Button variant="subtle" size="xs" onClick={() => setZoomRange(null)}>
                    Clear zoom
                  </Button>
                )}

                <Select
                  aria-label="Histogram step"
                  value={step}
                  onChange={(event) => setStep(event.target.value)}
                  className="h-8 w-24 text-xs"
                  mono
                >
                  {STEP_OPTIONS.map((opt) => (
                    <option key={opt} value={opt}>
                      {opt === 'auto' ? 'Auto' : opt}
                    </option>
                  ))}
                </Select>

                <Select
                  aria-label="Auto refresh interval"
                  value={autoRefresh}
                  onChange={(event) => setAutoRefresh(event.target.value)}
                  className="h-8 w-24 text-xs"
                  mono
                >
                  {AUTO_REFRESH_OPTIONS.map((opt) => (
                    <option key={opt.value} value={opt.value}>
                      {opt.label}
                    </option>
                  ))}
                </Select>

                <IconButton
                  variant="secondary"
                  size="sm"
                  aria-label="Refresh logs"
                  title="Refresh logs"
                  onClick={() => setRefreshTick((t) => t + 1)}
                >
                  <MaterialIcon name="refresh" size={16} />
                </IconButton>
              </>
            )}

            <Button
              variant={liveTailActive ? 'primary' : 'secondary'}
              size="sm"
              disabled={isLokiDatasource}
              title={
                isLokiDatasource
                  ? 'Live Tail is only available on VictoriaLogs datasources'
                  : undefined
              }
              leftIcon={<MaterialIcon name="sync" size={16} />}
              onClick={() => setLiveTailActive((active) => !active)}
            >
              {liveTailActive ? 'Stop Live Tail' : 'Live Tail'}
            </Button>
          </div>
        </div>

        {/* Live Tail Status Strip */}
        {liveTailActive && (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-outline bg-surface-container px-3 py-2">
            <div className="flex flex-wrap items-center gap-2.5">
              <StatusBadge status={liveTailBadge.status} label={liveTailBadge.label} />
              <span className="font-mono text-xs theia-tabular text-on-bg-secondary">
                {liveTail.entries.length.toLocaleString()} / {liveTail.maxEntries.toLocaleString()}{' '}
                buffered
              </span>
            </div>
            <div className="flex items-center gap-1.5">
              {liveTail.status === 'error' ? (
                <Button
                  variant="secondary"
                  size="xs"
                  leftIcon={<MaterialIcon name="refresh" size={14} />}
                  onClick={liveTail.resume}
                >
                  Reconnect
                </Button>
              ) : liveTail.paused ? (
                <Button
                  variant="secondary"
                  size="xs"
                  leftIcon={<MaterialIcon name="sync" size={14} />}
                  onClick={liveTail.resume}
                >
                  Resume
                </Button>
              ) : (
                <Button
                  variant="secondary"
                  size="xs"
                  leftIcon={<MaterialIcon name="block" size={14} />}
                  onClick={liveTail.pause}
                >
                  Pause
                </Button>
              )}
              <Button variant="ghost" size="xs" onClick={liveTail.clear}>
                Clear buffer
              </Button>
            </div>
          </div>
        )}

        {/* Filter Bar: Loki LogQL input OR VictoriaLogs structured filters */}
        {isLokiDatasource ? (
          <div className="flex flex-wrap items-center gap-2 border-t border-outline pt-3">
            <Input
              aria-label="Loki LogQL query"
              mono
              value={lokiQueryInput}
              onChange={(event) => setLokiQueryInput(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === 'Enter') {
                  setLokiQuery(lokiQueryInput.trim() || '{job=~".+"}');
                }
              }}
              placeholder='{job=~".+"}'
              className="h-8 flex-1 text-xs"
            />
            <Button
              variant="primary"
              size="sm"
              leftIcon={<MaterialIcon name="search" size={15} />}
              onClick={() => setLokiQuery(lokiQueryInput.trim() || '{job=~".+"}')}
            >
              Run LogQL
            </Button>
          </div>
        ) : (
          <div className="flex flex-wrap items-center gap-2 border-t border-outline pt-3">
            {/* Severity pills (Shape-Plus-Hue) */}
            <div
              role="group"
              aria-label="Severity filters"
              className="flex flex-wrap items-center gap-1"
            >
              {SEVERITY_PILLS.map((pill) => {
                const active = severities.includes(pill.id);
                return (
                  <button
                    key={pill.id}
                    type="button"
                    aria-pressed={active}
                    onClick={() => toggleSeverity(pill.id)}
                    className={`inline-flex h-8 items-center gap-1.5 rounded-md border px-2.5 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                      active
                        ? pill.activeClass
                        : 'border-outline bg-surface-container text-on-bg-secondary hover:border-outline-strong hover:text-on-bg'
                    }`}
                  >
                    <StatusGlyph status={pill.glyph} size={10} />
                    <span>{pill.label}</span>
                  </button>
                );
              })}
            </div>

            {/* Topic multi-select */}
            <div
              ref={(el) => {
                popoverRefs.current.topics = el;
              }}
              className="relative"
            >
              <Button
                variant="secondary"
                size="sm"
                aria-expanded={openPopover === 'topics'}
                leftIcon={<MaterialIcon name="tune" size={15} />}
                onClick={() => setOpenPopover((curr) => (curr === 'topics' ? null : 'topics'))}
              >
                {topics.length > 0 ? `Topics (${topics.length})` : 'Topics'}
              </Button>
              {openPopover === 'topics' && (
                <div className="absolute left-0 top-full z-30 mt-1 w-64 rounded-lg border border-outline-strong bg-elevated p-2 shadow-floating">
                  <Input
                    value={topicSearch}
                    onChange={(event) => setTopicSearch(event.target.value)}
                    placeholder="Filter topics..."
                    className="mb-2 h-8 text-xs"
                  />
                  <div className="max-h-52 space-y-0.5 overflow-y-auto">
                    {filteredTopics.map((topic) => {
                      const checked = topics.includes(topic);
                      return (
                        <label
                          key={topic}
                          className="flex cursor-pointer items-center gap-2 rounded px-2 py-1 text-xs hover:bg-surface-container"
                        >
                          <input
                            type="checkbox"
                            checked={checked}
                            onChange={() => toggleTopic(topic)}
                            className="h-3.5 w-3.5 rounded border-outline accent-primary"
                          />
                          <span className="font-mono text-on-bg">{topic}</span>
                        </label>
                      );
                    })}
                  </div>
                  <div className="mt-2 flex items-center justify-between border-t border-outline pt-2">
                    <Button variant="ghost" size="xs" onClick={() => setTopics([])}>
                      Clear
                    </Button>
                    <Button variant="secondary" size="xs" onClick={() => setOpenPopover(null)}>
                      Done
                    </Button>
                  </div>
                </div>
              )}
            </div>

            {/* Include & Exclude regex inputs */}
            <div className="flex min-w-[14rem] flex-1 items-center gap-2">
              <Input
                aria-label="Include regex or search"
                mono
                value={includeRegexInput}
                onChange={(event) => setIncludeRegexInput(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Enter') {
                    setIncludeRegex(includeRegexInput.trim());
                  }
                }}
                placeholder="Include regex / search..."
                className="h-8 text-xs"
              />
              <Input
                aria-label="Exclude regex"
                mono
                value={excludeRegexInput}
                onChange={(event) => setExcludeRegexInput(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Enter') {
                    setExcludeRegex(excludeRegexInput.trim());
                  }
                }}
                placeholder="Exclude regex..."
                className="h-8 text-xs"
              />
            </div>

            {/* Saved Queries & Export */}
            <div className="flex flex-wrap items-center gap-1.5">
              <div
                ref={(el) => {
                  popoverRefs.current.saved = el;
                }}
                className="relative"
              >
                <Button
                  variant="secondary"
                  size="sm"
                  aria-expanded={openPopover === 'saved'}
                  leftIcon={<MaterialIcon name="history" size={15} />}
                  onClick={() => setOpenPopover((curr) => (curr === 'saved' ? null : 'saved'))}
                >
                  Saved
                </Button>
                {openPopover === 'saved' && (
                  <div className="absolute right-0 top-full z-30 mt-1 w-72 rounded-lg border border-outline-strong bg-elevated p-2 shadow-floating">
                    <div className="mb-2 flex items-center justify-between border-b border-outline pb-2">
                      <span className="text-xs font-semibold text-on-bg">Saved Queries</span>
                      <Button
                        variant="primary"
                        size="xs"
                        leftIcon={<MaterialIcon name="add" size={14} />}
                        onClick={() => {
                          setOpenPopover(null);
                          setSaveQueryError(null);
                          setSaveModalOpen(true);
                        }}
                      >
                        Save current
                      </Button>
                    </div>
                    <div className="max-h-56 space-y-1 overflow-y-auto">
                      {savedQueries.map((q) => (
                        <div
                          key={q.id}
                          className="flex items-center justify-between gap-1 rounded-md px-2 py-1.5 hover:bg-surface-container"
                        >
                          <button
                            type="button"
                            onClick={() => handleApplySavedQuery(q)}
                            className="min-w-0 flex-1 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
                          >
                            <div className="flex items-center gap-1.5">
                              <span className="truncate text-xs font-medium text-on-bg">
                                {q.name}
                              </span>
                              {q.is_shared && <Badge tone="primary">Shared</Badge>}
                            </div>
                            {q.description && (
                              <p className="truncate text-[11px] text-on-bg-muted">
                                {q.description}
                              </p>
                            )}
                          </button>
                          {q.can_edit && (
                            <IconButton
                              variant="ghost"
                              size="sm"
                              aria-label={`Delete saved query ${q.name}`}
                              onClick={() => void handleDeleteSavedQuery(q.id)}
                            >
                              <MaterialIcon name="delete" size={15} />
                            </IconButton>
                          )}
                        </div>
                      ))}
                      {savedQueries.length === 0 && (
                        <p className="px-2 py-3 text-center text-xs text-on-bg-muted">
                          No saved queries yet.
                        </p>
                      )}
                    </div>
                  </div>
                )}
              </div>

              <Button
                variant="secondary"
                size="sm"
                loading={exportingFormat === 'csv'}
                leftIcon={<MaterialIcon name="download" size={15} />}
                onClick={() => void handleExport('csv')}
              >
                CSV
              </Button>
              <Button
                variant="secondary"
                size="sm"
                loading={exportingFormat === 'json'}
                leftIcon={<MaterialIcon name="download" size={15} />}
                onClick={() => void handleExport('json')}
              >
                JSON
              </Button>
            </div>
          </div>
        )}

        {/* Active removable filter chips */}
        {(topics.length > 0 || sourceIp.trim().length > 0) && (
          <div className="flex flex-wrap items-center gap-1.5">
            {sourceIp.trim() && (
              <Badge tone="primary" mono>
                <span>source_ip={sourceIp.trim()}</span>
                <button
                  type="button"
                  aria-label="Remove source IP filter"
                  onClick={() => setSourceIp('')}
                  className="ml-0.5 hover:text-on-bg"
                >
                  <MaterialIcon name="close" size={12} />
                </button>
              </Badge>
            )}
            {topics.map((topic) => (
              <Badge key={topic} tone="neutral" mono>
                <span>topic={topic}</span>
                <button
                  type="button"
                  aria-label={`Remove topic ${topic}`}
                  onClick={() => toggleTopic(topic)}
                  className="ml-0.5 hover:text-on-bg"
                >
                  <MaterialIcon name="close" size={12} />
                </button>
              </Badge>
            ))}
          </div>
        )}
      </Sheet>

      {/* Error / Unconfigured VictoriaLogs states */}
      {isNotConfiguredState ? (
        <EmptyState
          icon="dns"
          title="VictoriaLogs is not configured"
          description="Configure THEIA_VICTORIALOGS_URL on the backend to enable syslog ingestion, historical log querying, and Live Tail."
        />
      ) : (
        <>
          {activeError && (
            <InlineNotice tone="error" title="Log query error">
              {activeError}
            </InlineNotice>
          )}

          {/* 3 Clickable KPI Stat Cards (Parity w/ mikrotik-logs.json panels 201-203) */}
          {!liveTailActive && !isLokiDatasource && (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <button
                type="button"
                aria-pressed={severities.length === 0}
                onClick={() => setSeverities([])}
                className={`rounded-xl border bg-surface p-4 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                  severities.length === 0
                    ? 'border-primary-border'
                    : 'border-outline hover:border-outline-strong'
                }`}
              >
                <div className="flex items-center justify-between text-xs font-medium text-on-bg-secondary">
                  <span>Filtered Logs</span>
                  <MaterialIcon name="description" size={16} />
                </div>
                <div className="mt-2 font-mono text-2xl font-semibold theia-tabular text-on-bg">
                  {(summary?.filtered ?? 0).toLocaleString()}
                </div>
              </button>

              <button
                type="button"
                aria-pressed={isCritErrActive}
                onClick={() =>
                  setSeverities((prev) =>
                    arraysEqual(prev, ['critical', 'error']) ? [] : ['critical', 'error'],
                  )
                }
                className={`rounded-xl border bg-surface p-4 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                  isCritErrActive
                    ? 'border-status-critical-border bg-status-critical-bg'
                    : 'border-outline hover:border-outline-strong'
                }`}
              >
                <div className="flex items-center justify-between text-xs font-medium text-on-bg-secondary">
                  <span className="inline-flex items-center gap-1.5">
                    <StatusGlyph status="critical" size={10} className="text-status-critical" />
                    <span>Critical / Error Logs</span>
                  </span>
                </div>
                <div className="mt-2 font-mono text-2xl font-semibold theia-tabular text-status-critical">
                  {(summary?.critical_error ?? 0).toLocaleString()}
                </div>
              </button>

              <button
                type="button"
                aria-pressed={isWarnActive}
                onClick={() =>
                  setSeverities((prev) => (arraysEqual(prev, ['warning']) ? [] : ['warning']))
                }
                className={`rounded-xl border bg-surface p-4 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                  isWarnActive
                    ? 'border-status-warning-border bg-status-warning-bg'
                    : 'border-outline hover:border-outline-strong'
                }`}
              >
                <div className="flex items-center justify-between text-xs font-medium text-on-bg-secondary">
                  <span className="inline-flex items-center gap-1.5">
                    <StatusGlyph status="warning" size={10} className="text-warning" />
                    <span>Warning Logs</span>
                  </span>
                </div>
                <div className="mt-2 font-mono text-2xl font-semibold theia-tabular text-warning">
                  {(summary?.warning ?? 0).toLocaleString()}
                </div>
              </button>
            </div>
          )}

          {/* Stacked Volume Histogram + Top Breakdown Bar Gauge */}
          {!liveTailActive && !isLokiDatasource && (
            <LogVolumePanels
              histogram={histogram}
              aggregations={aggregations}
              groupBy={groupBy}
              onGroupByChange={setGroupBy}
              loading={loading}
              isZoomed={zoomRange !== null}
              onZoomRange={(startIso, endIso) => setZoomRange({ start: startIso, end: endIso })}
              onResetZoom={() => setZoomRange(null)}
              onFilterTopic={toggleTopic}
              onFilterSeverity={toggleSeverity}
              onFilterDevice={handleFilterDevice}
            />
          )}

          {/* Virtualized Log Stream Table */}
          <LogStreamTable
            entries={displayEntries}
            loading={liveTailActive ? false : loading}
            loadingMore={loadingMore}
            hasMore={hasMore}
            liveTailActive={liveTailActive}
            direction={direction}
            onDirectionChange={setDirection}
            onLoadMore={() => void handleLoadMore()}
            onFilterDevice={handleFilterDevice}
            onFilterSourceIp={handleFilterSourceIp}
            onFilterTopic={toggleTopic}
          />
        </>
      )}

      {/* Save Query Modal */}
      <ModalDialog
        open={saveModalOpen}
        onClose={() => {
          if (!savingQuery) setSaveModalOpen(false);
        }}
        titleId="save-log-query-title"
        closeDisabled={savingQuery}
      >
        <form onSubmit={(event) => void handleSaveQuery(event)} className="space-y-4">
          <div className="flex items-center justify-between gap-2">
            <h2 id="save-log-query-title" className="text-sm font-semibold text-on-bg">
              Save Log Query
            </h2>
            <IconButton
              variant="ghost"
              size="sm"
              aria-label="Close save query dialog"
              onClick={() => setSaveModalOpen(false)}
              disabled={savingQuery}
            >
              <MaterialIcon name="close" size={18} />
            </IconButton>
          </div>

          {saveQueryError && (
            <InlineNotice tone="error" title="Could not save query">
              {saveQueryError}
            </InlineNotice>
          )}

          <FormField label="Query Name" htmlFor="saved-query-name" required>
            <Input
              id="saved-query-name"
              value={saveName}
              onChange={(event) => setSaveName(event.target.value)}
              placeholder="e.g. Core BGP Flaps"
              required
            />
          </FormField>

          <FormField label="Description" htmlFor="saved-query-description">
            <Textarea
              id="saved-query-description"
              rows={2}
              value={saveDescription}
              onChange={(event) => setSaveDescription(event.target.value)}
              placeholder="Optional notes for operators..."
            />
          </FormField>

          {canShareQueries && (
            <label
              htmlFor="saved-query-shared"
              className="flex cursor-pointer items-center gap-2 text-xs text-on-bg-secondary"
            >
              <input
                id="saved-query-shared"
                type="checkbox"
                checked={saveShared}
                onChange={(event) => setSaveShared(event.target.checked)}
                className="h-4 w-4 rounded border-outline accent-primary"
              />
              <span>Share with all operators</span>
            </label>
          )}

          <div className="flex justify-end gap-2 pt-2">
            <Button
              variant="secondary"
              size="sm"
              onClick={() => setSaveModalOpen(false)}
              disabled={savingQuery}
            >
              Cancel
            </Button>
            <Button type="submit" variant="primary" size="sm" loading={savingQuery}>
              Save query
            </Button>
          </div>
        </form>
      </ModalDialog>
    </div>
  );
}
