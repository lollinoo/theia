/**
 * Alert History sub-tab for Monitoring -> Alerts (Milestone 6).
 * Renders a server-paginated (limit=50) timeline of state transitions and notification
 * delivery events with retention badge, time-range/severity/event/device/search filters,
 * and secret-safe detail rendering.
 */
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  type AlertHistoryEntry,
  type AlertHistoryEventType,
  type AlertHistoryResponse,
  type AlertSeverity,
  fetchMonitoringAlertHistory,
} from '../../../api/monitoringAlerts';
import type { Device } from '../../../types/api';
import { MaterialIcon } from '../../MaterialIcon';
import {
  Badge,
  Button,
  EmptyState,
  InlineNotice,
  Input,
  Select,
  Sheet,
  SheetHeader,
  Skeleton,
  StatusBadge,
} from '../../ui';
import { formatAlertTimestamp, severityToStatus } from './alertsFormatting';

export interface AlertHistoryTabProps {
  devices: Device[];
  refreshToken?: number;
}

type HistoryRangeKey = '1h' | '6h' | '24h' | '7d' | '30d' | '90d';

const PAGE_LIMIT = 50;

const RANGE_MS: Record<HistoryRangeKey, number> = {
  '1h': 60 * 60 * 1000,
  '6h': 6 * 60 * 60 * 1000,
  '24h': 24 * 60 * 60 * 1000,
  '7d': 7 * 24 * 60 * 60 * 1000,
  '30d': 30 * 24 * 60 * 60 * 1000,
  '90d': 90 * 24 * 60 * 60 * 1000,
};

const SENSITIVE_DETAIL_KEY_RE = /secret|token|password|passwd|auth|credential|api_key|header/i;

const SAFE_DETAIL_KEYS = [
  'error',
  'message',
  'reason',
  'channel_name',
  'channel_type',
  'status',
  'latency_ms',
  'silence_id',
  'silence_ids',
  'comment',
] as const;

function capitalizeLabel(value: string): string {
  const trimmed = value.trim();
  if (!trimmed) return 'Unknown';
  return trimmed.charAt(0).toUpperCase() + trimmed.slice(1).toLowerCase();
}

function formatNumericValue(value?: number | null): string {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return '—';
  }
  if (Math.abs(value) >= 1000 || Number.isInteger(value)) {
    return value.toLocaleString(undefined, { maximumFractionDigits: 2 });
  }
  return value.toFixed(2);
}

/** Extracts a display-safe summary from an alert history entry's details object (zero secrets). */
function formatSanitizedDetail(entry: AlertHistoryEntry): string {
  const parts: string[] = [];

  if (entry.details && typeof entry.details === 'object') {
    for (const key of SAFE_DETAIL_KEYS) {
      if (SENSITIVE_DETAIL_KEY_RE.test(key)) continue;
      const raw = entry.details[key];
      if (raw === undefined || raw === null || raw === '') continue;
      if (typeof raw === 'string') {
        const clean = raw.replace(/\s+/g, ' ').trim();
        if (clean) {
          parts.push(key === 'error' || key === 'message' ? clean : `${key}: ${clean}`);
        }
      } else if (typeof raw === 'number' && Number.isFinite(raw)) {
        parts.push(key === 'latency_ms' ? `${raw} ms` : `${key}: ${raw}`);
      } else if (typeof raw === 'boolean') {
        parts.push(`${key}: ${raw ? 'yes' : 'no'}`);
      } else if (Array.isArray(raw)) {
        const list = raw
          .filter((item): item is string => typeof item === 'string' && item.trim().length > 0)
          .map((item) => item.trim());
        if (list.length > 0) {
          parts.push(`${key}: ${list.join(', ')}`);
        }
      }
    }
  }

  if (parts.length > 0) {
    const joined = parts.join(' · ');
    return joined.length > 180 ? `${joined.slice(0, 177)}...` : joined;
  }

  if (entry.previous_state && entry.state && entry.previous_state !== entry.state) {
    return `${entry.previous_state} -> ${entry.state}`;
  }

  if (entry.summary) {
    return entry.summary.length > 180 ? `${entry.summary.slice(0, 177)}...` : entry.summary;
  }

  return '—';
}

function renderEventBadge(eventType: AlertHistoryEventType) {
  switch (eventType) {
    case 'firing':
      return <StatusBadge status="down" label="Firing" />;
    case 'resolved':
      return <StatusBadge status="ok" label="Resolved" />;
    case 'silenced':
      return (
        <Badge tone="neutral">
          <MaterialIcon name="block" size={12} />
          <span>Silenced</span>
        </Badge>
      );
    case 'notification_sent':
      return <StatusBadge status="ok" label="Notified" />;
    case 'notification_failed':
      return <StatusBadge status="critical" label="Notify Failed" />;
  }
}

/** Renders the paginated Alert History timeline tab. */
export function AlertHistoryTab({ devices, refreshToken = 0 }: AlertHistoryTabProps) {
  const [range, setRange] = useState<HistoryRangeKey>('24h');
  const [severity, setSeverity] = useState<'' | AlertSeverity>('');
  const [eventType, setEventType] = useState<'' | AlertHistoryEventType>('');
  const [deviceId, setDeviceId] = useState('');
  const [searchInput, setSearchInput] = useState('');
  const [debouncedSearch, setDebouncedSearch] = useState('');
  const [offset, setOffset] = useState(0);

  const [response, setResponse] = useState<AlertHistoryResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [manualReloadSeq, setManualReloadSeq] = useState(0);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedSearch(searchInput.trim());
      setOffset(0);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [searchInput]);

  const deviceById = useMemo(() => {
    const map = new Map<string, Device>();
    for (const device of devices) {
      map.set(device.id, device);
    }
    return map;
  }, [devices]);

  const sortedDevices = useMemo(
    () =>
      [...devices].sort((a, b) =>
        (a.hostname || a.ip || a.id).localeCompare(b.hostname || b.ip || b.id),
      ),
    [devices],
  );

  const loadHistory = useCallback(
    async (signal?: AbortSignal) => {
      setLoading(true);
      setError(null);
      const now = Date.now();
      const startIso = new Date(now - RANGE_MS[range]).toISOString();
      const endIso = new Date(now).toISOString();

      try {
        const result = await fetchMonitoringAlertHistory(
          {
            start: startIso,
            end: endIso,
            ...(severity ? { severity } : {}),
            ...(eventType ? { event_type: eventType } : {}),
            ...(deviceId ? { device_id: deviceId } : {}),
            ...(debouncedSearch ? { search: debouncedSearch } : {}),
            limit: PAGE_LIMIT,
            offset,
          },
          { signal },
        );
        if (!signal?.aborted) {
          setResponse(result);
        }
      } catch (err: unknown) {
        if (signal?.aborted) return;
        setError(err instanceof Error ? err.message : 'Failed to load alert history');
      } finally {
        if (!signal?.aborted) {
          setLoading(false);
        }
      }
    },
    [debouncedSearch, deviceId, eventType, offset, range, severity],
  );

  useEffect(() => {
    const controller = new AbortController();
    void loadHistory(controller.signal);
    return () => controller.abort();
  }, [loadHistory, manualReloadSeq, refreshToken]);

  const items = response?.items ?? [];
  const total = response?.total ?? 0;
  const retentionDays = response?.retention_days ?? 90;
  const pageStart = items.length === 0 ? 0 : offset + 1;
  const pageEnd = items.length === 0 ? 0 : Math.min(offset + items.length, total);
  const hasPrev = offset > 0;
  const hasNext = offset + PAGE_LIMIT < total;

  return (
    <div className="space-y-4">
      <Sheet padded className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <MaterialIcon name="history" size={18} className="text-on-bg-secondary" />
            <h3 className="text-sm font-semibold text-on-bg">Alert Timeline</h3>
            <Badge tone="neutral" mono>
              Retention: {retentionDays}d
            </Badge>
          </div>

          <Button
            variant="secondary"
            size="sm"
            loading={loading}
            leftIcon={<MaterialIcon name="refresh" size={15} />}
            onClick={() => setManualReloadSeq((seq) => seq + 1)}
          >
            Refresh
          </Button>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Select
            aria-label="Filter history time range"
            value={range}
            onChange={(event) => {
              setRange(event.target.value as HistoryRangeKey);
              setOffset(0);
            }}
            className="w-28"
          >
            <option value="1h">Last 1h</option>
            <option value="6h">Last 6h</option>
            <option value="24h">Last 24h</option>
            <option value="7d">Last 7d</option>
            <option value="30d">Last 30d</option>
            <option value="90d">Last 90d</option>
          </Select>

          <Select
            aria-label="Filter history by severity"
            value={severity}
            onChange={(event) => {
              setSeverity(event.target.value as '' | AlertSeverity);
              setOffset(0);
            }}
            className="w-36"
          >
            <option value="">All severities</option>
            <option value="critical">Critical</option>
            <option value="warning">Warning</option>
            <option value="info">Info</option>
          </Select>

          <Select
            aria-label="Filter history by event type"
            value={eventType}
            onChange={(event) => {
              setEventType(event.target.value as '' | AlertHistoryEventType);
              setOffset(0);
            }}
            className="w-44"
          >
            <option value="">All event types</option>
            <option value="firing">Firing</option>
            <option value="resolved">Resolved</option>
            <option value="silenced">Silenced</option>
            <option value="notification_sent">Notification sent</option>
            <option value="notification_failed">Notification failed</option>
          </Select>

          <Select
            aria-label="Filter history by device"
            value={deviceId}
            onChange={(event) => {
              setDeviceId(event.target.value);
              setOffset(0);
            }}
            className="w-48"
          >
            <option value="">All devices</option>
            {sortedDevices.map((device) => (
              <option key={device.id} value={device.id}>
                {device.hostname || device.ip}
              </option>
            ))}
          </Select>

          <div className="relative min-w-[200px] flex-1">
            <MaterialIcon
              name="search"
              size={16}
              className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-on-bg-muted"
            />
            <Input
              aria-label="Search alert history"
              value={searchInput}
              onChange={(event) => setSearchInput(event.target.value)}
              placeholder="Search rule or summary..."
              className="pl-8"
            />
          </div>
        </div>

        {error && (
          <InlineNotice tone="error" title="Failed to load alert history">
            {error}
          </InlineNotice>
        )}
      </Sheet>

      <Sheet>
        <SheetHeader
          title="History Events"
          description="Chronological record of alert state transitions and notification deliveries."
          actions={
            <Badge tone="neutral" mono>
              {total} total
            </Badge>
          }
        />

        {loading && !response ? (
          <div className="space-y-2 p-4">
            <Skeleton className="h-9 w-full" />
            <Skeleton className="h-9 w-full" />
            <Skeleton className="h-9 w-full" />
          </div>
        ) : (
          <>
            {items.length === 0 ? (
              <div className="p-4">
                <EmptyState
                  icon="history"
                  title="No alert history events"
                  description="No state transitions or notification records matched the selected time window and filters."
                />
              </div>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full border-collapse text-left text-xs">
                  <thead>
                    <tr className="border-b border-outline bg-surface-container text-[11px] font-medium text-on-bg-secondary">
                      <th className="px-4 py-2.5">Timestamp</th>
                      <th className="px-4 py-2.5">Event</th>
                      <th className="px-4 py-2.5">Severity</th>
                      <th className="px-4 py-2.5">Rule</th>
                      <th className="px-4 py-2.5">Device</th>
                      <th className="px-4 py-2.5 text-right">Value</th>
                      <th className="px-4 py-2.5">Detail</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-outline">
                    {items.map((entry) => {
                      const device = entry.device_id ? deviceById.get(entry.device_id) : undefined;
                      const deviceLabel =
                        entry.hostname?.trim() ||
                        device?.hostname?.trim() ||
                        entry.device_id ||
                        '—';

                      return (
                        <tr key={entry.id} className="hover:bg-surface-container/60">
                          <td className="px-4 py-3 align-top font-mono text-on-bg-secondary theia-tabular whitespace-nowrap">
                            {formatAlertTimestamp(entry.created_at)}
                          </td>
                          <td className="px-4 py-3 align-top whitespace-nowrap">
                            {renderEventBadge(entry.event_type)}
                          </td>
                          <td className="px-4 py-3 align-top whitespace-nowrap">
                            <StatusBadge
                              status={severityToStatus(entry.severity)}
                              label={capitalizeLabel(entry.severity)}
                            />
                          </td>
                          <td className="max-w-xs px-4 py-3 align-top">
                            <div className="font-medium text-on-bg">
                              {entry.rule_name || entry.rule_uid || '—'}
                            </div>
                            {entry.summary && (
                              <p className="mt-0.5 truncate text-xs text-on-bg-secondary">
                                {entry.summary}
                              </p>
                            )}
                          </td>
                          <td className="px-4 py-3 align-top text-on-bg whitespace-nowrap">
                            {deviceLabel}
                          </td>
                          <td className="px-4 py-3 text-right align-top font-mono text-on-bg theia-tabular whitespace-nowrap">
                            {formatNumericValue(entry.value)}
                          </td>
                          <td className="max-w-sm px-4 py-3 align-top text-on-bg-secondary">
                            {formatSanitizedDetail(entry)}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}

            {(total > 0 || offset > 0) && (
              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-outline px-4 py-3">
                <span className="font-mono text-xs text-on-bg-secondary theia-tabular">
                  Showing {pageStart}–{pageEnd} of {total}
                </span>
                <div className="flex items-center gap-2">
                  <Button
                    variant="secondary"
                    size="xs"
                    disabled={!hasPrev || loading}
                    onClick={() => setOffset((prev) => Math.max(0, prev - PAGE_LIMIT))}
                  >
                    Previous
                  </Button>
                  <Button
                    variant="secondary"
                    size="xs"
                    disabled={!hasNext || loading}
                    onClick={() => setOffset((prev) => prev + PAGE_LIMIT)}
                  >
                    Next
                  </Button>
                </div>
              </div>
            )}
          </>
        )}
      </Sheet>
    </div>
  );
}
