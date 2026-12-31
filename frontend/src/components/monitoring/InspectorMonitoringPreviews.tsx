/**
 * Memoized, lazy-loaded History (1h sparklines) and Recent Logs (24h list) previews
 * for DeviceDetailsPanel and LinkDetailsPanel. Accepts strictly primitive props so live
 * Canvas WebSocket updates never re-render sparklines or re-trigger fetches.
 */
import { memo, useCallback, useEffect, useRef, useState } from 'react';
import {
  DatasourceNotConfiguredError,
  type MetricsSeriesPoint,
  queryMonitoringMetrics,
} from '../../api/monitoringDatasources';
import {
  type LogEntryDTO,
  type LogSeverity,
  queryMonitoringLogs,
  VictoriaLogsNotConfiguredError,
} from '../../api/monitoringLogs';
import { MaterialIcon } from '../MaterialIcon';
import {
  Badge,
  Button,
  InlineNotice,
  type OperationalGlyphStatus,
  Skeleton,
  StatusGlyph,
} from '../ui';
import {
  BUILTIN_DASHBOARD_UIDS,
  buildDeviceMetricsPromQL,
  escapeRegexLiteral,
  type MetricsTemplateId,
  type MonitoringDrilldownInput,
} from './drilldown';
import { type ChartColorSlot, InlineSparkline } from './InlineSparkline';
import type { MetricUnitHint } from './MetricsPreviewChart';

const ONE_HOUR_MS = 3_600_000;
const TWENTY_FOUR_HOURS_MS = 86_400_000;
const SPARKLINE_MAX_DATA_POINTS = 60;
const RECENT_LOGS_LIMIT = 15;

export interface DevicePreviewBaseProps {
  deviceId: string;
  hostname?: string;
  ip?: string;
  vendor?: string;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
}

export interface LinkPreviewBaseProps extends DevicePreviewBaseProps {
  interfaceName?: string;
}

interface SparklineCardSpec {
  id: MetricsTemplateId;
  label: string;
  unit: MetricUnitHint;
  colorSlot: ChartColorSlot;
  minFloor?: number;
  maxCeil?: number;
}

interface SparklineSlotState {
  points: MetricsSeriesPoint[];
  error: string | null;
}

const DEVICE_SPARKLINE_SPECS: readonly SparklineCardSpec[] = [
  { id: 'device_cpu', label: 'CPU', unit: 'percent', colorSlot: 1, minFloor: 0, maxCeil: 100 },
  {
    id: 'device_memory',
    label: 'Memory',
    unit: 'percent',
    colorSlot: 2,
    minFloor: 0,
    maxCeil: 100,
  },
  { id: 'device_temperature', label: 'Temperature', unit: 'celsius', colorSlot: 3 },
  { id: 'device_voltage', label: 'Voltage', unit: 'volts', colorSlot: 4 },
];

const LINK_SPARKLINE_SPECS: readonly SparklineCardSpec[] = [
  { id: 'interface_rx_traffic', label: 'RX Traffic', unit: 'bps', colorSlot: 1, minFloor: 0 },
  { id: 'interface_tx_traffic', label: 'TX Traffic', unit: 'bps', colorSlot: 2, minFloor: 0 },
];

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === 'AbortError';
}

function errorMessage(error: unknown, fallback: string): string {
  return error instanceof Error && error.message ? error.message : fallback;
}

function formatLogTime(timestamp: string): string {
  const date = new Date(timestamp);
  if (Number.isNaN(date.getTime())) {
    return timestamp;
  }
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}

function severityMeta(severity: LogSeverity): {
  glyph: OperationalGlyphStatus;
  shortLabel: string;
  className: string;
} {
  switch (severity) {
    case 'critical':
      return { glyph: 'critical', shortLabel: 'CRIT', className: 'text-status-critical' };
    case 'error':
      return { glyph: 'down', shortLabel: 'ERR', className: 'text-status-down' };
    case 'warning':
      return { glyph: 'warning', shortLabel: 'WARN', className: 'text-warning' };
    case 'info':
      return { glyph: 'ok', shortLabel: 'INFO', className: 'text-on-bg-secondary' };
    default:
      return { glyph: 'unknown', shortLabel: 'DBG', className: 'text-on-bg-muted' };
  }
}

interface HistoryPreviewBaseProps extends LinkPreviewBaseProps {
  specs: readonly SparklineCardSpec[];
  requireInterface?: boolean;
}

function HistoryPreviewBase({
  deviceId,
  hostname,
  ip,
  vendor,
  interfaceName,
  onOpenMonitoring,
  specs,
  requireInterface = false,
}: HistoryPreviewBaseProps) {
  const trimmedInterface = interfaceName?.trim() || undefined;
  const missingInterface = requireInterface && !trimmedInterface;

  const [refreshTick, setRefreshTick] = useState(0);
  const [loading, setLoading] = useState(!missingInterface);
  const [notConfigured, setNotConfigured] = useState(false);
  const [slots, setSlots] = useState<Record<string, SparklineSlotState>>({});
  const prevTargetKeyRef = useRef(`${deviceId}\0${trimmedInterface ?? ''}`);

  const handleRefresh = useCallback(() => {
    setRefreshTick((tick) => tick + 1);
  }, []);

  useEffect(() => {
    const targetKey = `${deviceId}\0${trimmedInterface ?? ''}`;
    if (prevTargetKeyRef.current !== targetKey) {
      prevTargetKeyRef.current = targetKey;
      setSlots({});
    }

    if (missingInterface) {
      setLoading(false);
      setNotConfigured(false);
      setSlots({});
      return;
    }

    const controller = new AbortController();
    const now = Date.now();
    const start = new Date(now - ONE_HOUR_MS).toISOString();
    const end = new Date(now).toISOString();

    setLoading(true);
    setNotConfigured(false);

    void Promise.allSettled(
      specs.map((spec) =>
        queryMonitoringMetrics(
          {
            query: buildDeviceMetricsPromQL(
              {
                deviceId,
                ...(trimmedInterface ? { interfaceName: trimmedInterface } : {}),
              },
              spec.id,
            ),
            query_type: 'range',
            start,
            end,
            max_data_points: SPARKLINE_MAX_DATA_POINTS,
          },
          { signal: controller.signal },
        ),
      ),
    ).then((results) => {
      if (controller.signal.aborted) {
        return;
      }

      const rejected = results.filter(
        (res): res is PromiseRejectedResult => res.status === 'rejected',
      );
      if (
        rejected.length === results.length &&
        rejected.every((res) => res.reason instanceof DatasourceNotConfiguredError)
      ) {
        setNotConfigured(true);
        setSlots({});
        setLoading(false);
        return;
      }

      const nextSlots: Record<string, SparklineSlotState> = {};
      results.forEach((res, idx) => {
        const spec = specs[idx];
        if (res.status === 'fulfilled') {
          nextSlots[spec.id] = {
            points: res.value.series[0]?.values ?? [],
            error: null,
          };
        } else if (!isAbortError(res.reason)) {
          nextSlots[spec.id] = {
            points: [],
            error: errorMessage(res.reason, 'Failed to load metric'),
          };
        }
      });

      setSlots(nextSlots);
      setLoading(false);
    });

    return () => {
      controller.abort();
    };
  }, [deviceId, trimmedInterface, missingInterface, refreshTick, specs]);

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs font-medium text-on-bg-secondary">Last 1h</span>
        {!missingInterface && (
          <Button
            size="xs"
            variant="ghost"
            onClick={handleRefresh}
            disabled={loading}
            leftIcon={<MaterialIcon name="refresh" size={14} />}
          >
            Refresh
          </Button>
        )}
      </div>

      {missingInterface ? (
        <InlineNotice tone="info">
          Port name is not resolved yet. Historical link traffic will appear once discovery
          completes.
        </InlineNotice>
      ) : notConfigured ? (
        <InlineNotice tone="info">Metrics datasource is not configured.</InlineNotice>
      ) : (
        <div className="space-y-2.5">
          {specs.map((spec) => {
            const slot = slots[spec.id];
            return (
              <InlineSparkline
                key={spec.id}
                label={spec.label}
                points={slot?.points ?? []}
                unit={spec.unit}
                colorSlot={spec.colorSlot}
                minFloor={spec.minFloor}
                maxCeil={spec.maxCeil}
                loading={loading}
                error={slot?.error ?? null}
              />
            );
          })}
        </div>
      )}

      {onOpenMonitoring && (
        <div className="flex flex-wrap items-center gap-2 pt-1">
          <Button
            size="xs"
            variant="secondary"
            leftIcon={<MaterialIcon name="grid_4x4" size={14} />}
            onClick={() =>
              onOpenMonitoring({
                tab: 'dashboards',
                dashboardUid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
                deviceId,
                hostname,
                ip,
                vendor,
                ...(trimmedInterface ? { interfaceName: trimmedInterface } : {}),
              })
            }
          >
            Open Device Dashboard
          </Button>
          <Button
            size="xs"
            variant="secondary"
            leftIcon={<MaterialIcon name="speed" size={14} />}
            onClick={() =>
              onOpenMonitoring({
                tab: 'metrics',
                deviceId,
                hostname,
                ip,
                vendor,
                ...(trimmedInterface ? { interfaceName: trimmedInterface } : {}),
              })
            }
          >
            Open in Metrics Explorer
          </Button>
        </div>
      )}
    </div>
  );
}

function RecentLogsPreviewBase({
  deviceId,
  hostname,
  ip,
  vendor,
  interfaceName,
  onOpenMonitoring,
}: LinkPreviewBaseProps) {
  const trimmedInterface = interfaceName?.trim() || undefined;
  const [refreshTick, setRefreshTick] = useState(0);
  const [loading, setLoading] = useState(true);
  const [notConfigured, setNotConfigured] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [entries, setEntries] = useState<LogEntryDTO[]>([]);

  const handleRefresh = useCallback(() => {
    setRefreshTick((tick) => tick + 1);
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    const now = Date.now();
    const start = new Date(now - TWENTY_FOUR_HOURS_MS).toISOString();
    const end = new Date(now).toISOString();

    setLoading(true);
    setNotConfigured(false);
    setError(null);

    void queryMonitoringLogs(
      {
        device_ids: [deviceId],
        ...(trimmedInterface ? { include_regex: escapeRegexLiteral(trimmedInterface) } : {}),
        start,
        end,
        limit: RECENT_LOGS_LIMIT,
        direction: 'desc',
        include_summary: false,
      },
      { signal: controller.signal },
    )
      .then((res) => {
        if (controller.signal.aborted) {
          return;
        }
        setEntries(res.entries);
        setLoading(false);
      })
      .catch((err) => {
        if (controller.signal.aborted || isAbortError(err)) {
          return;
        }
        if (err instanceof VictoriaLogsNotConfiguredError) {
          setNotConfigured(true);
        } else {
          setError(errorMessage(err, 'Failed to load recent logs'));
        }
        setEntries([]);
        setLoading(false);
      });

    return () => {
      controller.abort();
    };
  }, [deviceId, trimmedInterface, refreshTick]);

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs font-medium text-on-bg-secondary">Last 24h</span>
        <Button
          size="xs"
          variant="ghost"
          onClick={handleRefresh}
          disabled={loading}
          leftIcon={<MaterialIcon name="refresh" size={14} />}
        >
          Refresh
        </Button>
      </div>

      {loading ? (
        <div className="space-y-2">
          <Skeleton className="h-12 w-full" />
          <Skeleton className="h-12 w-full" />
          <Skeleton className="h-12 w-full" />
        </div>
      ) : notConfigured ? (
        <InlineNotice tone="info">Log storage is not configured.</InlineNotice>
      ) : error ? (
        <InlineNotice tone="error">{error}</InlineNotice>
      ) : entries.length === 0 ? (
        <div className="rounded-md border border-outline-subtle bg-surface-container px-3 py-4 text-center text-xs text-on-bg-muted">
          No recent logs in the last 24h.
        </div>
      ) : (
        <div className="max-h-96 divide-y divide-outline/70 overflow-y-auto rounded-md border border-outline-subtle bg-surface-container">
          {entries.map((entry, idx) => {
            const sev = severityMeta(entry.severity);
            return (
              <div
                // biome-ignore lint/suspicious/noArrayIndexKey: same-second RouterOS syslog bursts share timestamp and stream_id in this read-only list
                key={`${entry.timestamp}-${entry.stream_id ?? ''}-${idx}`}
                className="space-y-1 px-2.5 py-2"
              >
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="font-mono text-[11px] theia-tabular text-on-bg-muted">
                    {formatLogTime(entry.timestamp)}
                  </span>
                  <span
                    className={`inline-flex items-center gap-1 font-mono text-[11px] font-semibold ${sev.className}`}
                  >
                    <StatusGlyph status={sev.glyph} size={9} />
                    <span>{sev.shortLabel}</span>
                  </span>
                  {entry.topic && (
                    <Badge tone="neutral" mono>
                      {entry.topic}
                    </Badge>
                  )}
                </div>
                <p className="line-clamp-2 break-words font-mono text-[11px] text-on-bg">
                  {entry.message}
                </p>
              </div>
            );
          })}
        </div>
      )}

      {onOpenMonitoring && (
        <div className="flex flex-wrap items-center gap-2 pt-1">
          <Button
            size="xs"
            variant="secondary"
            leftIcon={<MaterialIcon name="description" size={14} />}
            onClick={() =>
              onOpenMonitoring({
                tab: 'logs',
                deviceId,
                hostname,
                ip,
                vendor,
                ...(trimmedInterface ? { interfaceName: trimmedInterface } : {}),
              })
            }
          >
            Open in Log Explorer
          </Button>
        </div>
      )}
    </div>
  );
}

/** Memoized 1h device telemetry sparklines (CPU, Memory, Temperature, Voltage). */
export const DeviceHistoryPreview = memo(function DeviceHistoryPreview(
  props: DevicePreviewBaseProps,
) {
  return <HistoryPreviewBase {...props} specs={DEVICE_SPARKLINE_SPECS} />;
});

/** Memoized 24h device recent logs preview. */
export const DeviceRecentLogsPreview = memo(function DeviceRecentLogsPreview(
  props: DevicePreviewBaseProps,
) {
  return <RecentLogsPreviewBase {...props} />;
});

/** Memoized 1h link RX/TX traffic sparklines for a resolved interface. */
export const LinkHistoryPreview = memo(function LinkHistoryPreview(props: LinkPreviewBaseProps) {
  return <HistoryPreviewBase {...props} specs={LINK_SPARKLINE_SPECS} requireInterface />;
});

/** Memoized 24h link recent logs preview filtered by device and interface name. */
export const LinkRecentLogsPreview = memo(function LinkRecentLogsPreview(
  props: LinkPreviewBaseProps,
) {
  return <RecentLogsPreviewBase {...props} />;
});
