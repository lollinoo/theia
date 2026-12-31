/**
 * Renders device details panel UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { type ReactNode, useEffect, useMemo, useRef, useState } from 'react';
import type { DeviceAddressReachabilityResult } from '../api/client';
import type { Device } from '../types/api';
import { type DeviceMetricsDTO, formatUptime } from '../types/metrics';
import { MaterialIcon } from './MaterialIcon';
import {
  BUILTIN_DASHBOARD_UIDS,
  type MonitoringAccess,
  type MonitoringDrilldownInput,
} from './monitoring/drilldown';
import {
  DeviceHistoryPreview,
  DeviceRecentLogsPreview,
} from './monitoring/InspectorMonitoringPreviews';
import { Button, InlineNotice, StatusBadge, type TabOption, Tabs } from './ui';

type InspectorTab = 'overview' | 'history' | 'logs';

interface DeviceDetailsPanelProps {
  device: Device;
  detailMetrics: DeviceMetricsDTO | null;
  interfaceStats?: ReactNode;
  onCheckAddressReachability?: (deviceId: string) => Promise<DeviceAddressReachabilityResult[]>;
  onPromoteAddress?: (addressId: string) => Promise<void>;
  addressReachabilityState?: DeviceAddressReachabilityPanelState;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
  monitoringAccess?: MonitoringAccess;
}

const percentFormatter = new Intl.NumberFormat('en-US', { maximumFractionDigits: 2 });
const utcTimestampFormatter = new Intl.DateTimeFormat('en-US', {
  month: 'short',
  day: 'numeric',
  year: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false,
  timeZone: 'UTC',
  timeZoneName: 'short',
});

function formatEmpty(value: string | number | null | undefined): string {
  if (value === null || value === undefined || value === '') return '-';
  return String(value);
}

function formatPercent(value: number | null | undefined): string {
  if (value === null || value === undefined) return '-';
  return `${percentFormatter.format(value)}%`;
}

function formatTemperature(value: number | null | undefined): string {
  return value === null || value === undefined ? '-' : `${value} C`;
}

function formatReachable(value: DeviceMetricsDTO['network_reachable']): string {
  if (value === 'true') return 'yes';
  if (value === 'false') return 'no';
  return 'unknown';
}

function formatTimestamp(value: string | null | undefined): string {
  if (!value) return '-';
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) return value;
  return utcTimestampFormatter.format(parsed);
}

function formatProbePorts(ports: number[] | null | undefined): string {
  return ports && ports.length > 0 ? ports.join(', ') : '-';
}

export interface DeviceAddressReachabilityPanelState {
  results: DeviceAddressReachabilityResult[];
  loading: boolean;
  error: string | null;
}

function portReachabilityLabel(result: DeviceAddressReachabilityResult | undefined): string {
  if (!result) {
    return '';
  }

  const ports = result.reachable_ports ?? [];
  if (ports.length === 0) {
    return result.reachable ? 'reachable' : 'unreachable';
  }

  const allReachable = ports.every((probe) => probe.reachable);
  const allUnreachable = ports.every((probe) => !probe.reachable);

  if (allReachable) {
    return 'reachable';
  }
  if (allUnreachable) {
    return 'unreachable';
  }
  return 'partially reachable';
}

function portReachabilityClass(result: DeviceAddressReachabilityResult | undefined): string {
  if (!result) {
    return 'text-on-bg-secondary';
  }

  const label = portReachabilityLabel(result);
  if (label === 'reachable') {
    return 'text-status-up';
  }
  if (label === 'unreachable') {
    return 'text-status-down';
  }
  return 'text-warning';
}

function portReachabilityRows(
  result: DeviceAddressReachabilityResult | undefined,
): Array<{ port: number; status: string; reachable: boolean }> {
  if (!result || result.reachable_ports.length === 0) {
    return [];
  }

  return result.reachable_ports.map((probe) => ({
    port: probe.port,
    reachable: probe.reachable,
    status: probe.reachable ? 'up' : 'down',
  }));
}

function portStatusClass(reachable: boolean): string {
  return reachable ? 'text-status-up' : 'text-status-down';
}

function renderPortRows(rows: Array<{ port: number; status: string; reachable: boolean }>) {
  return rows.map((row) => (
    <div
      key={`${row.port}`}
      className="flex items-center justify-between gap-3 text-xs text-on-bg-secondary"
    >
      <span>Port {row.port}</span>
      <span className={`font-mono ${portStatusClass(row.reachable)}`}>{row.status}</span>
    </div>
  ));
}

function addressResultKey(result: DeviceAddressReachabilityResult): string {
  return result.address_id || result.address;
}

function reachabilityStatus(
  result: DeviceAddressReachabilityResult | undefined,
  isProbing = false,
): {
  label: string;
  className: string;
} {
  if (isProbing) {
    return { label: 'probing', className: 'text-warning' };
  }
  if (!result) {
    return { label: 'not checked', className: 'text-on-bg-secondary' };
  }
  return { label: portReachabilityLabel(result), className: portReachabilityClass(result) };
}

function actionErrorMessage(error: unknown): string {
  return error instanceof Error ? error.message : 'Address action failed';
}

function DetailRow({
  label,
  value,
  valueClassName = 'text-on-bg',
}: {
  label: string;
  value: string;
  valueClassName?: string;
}) {
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)] items-baseline gap-3 border-b border-outline/70 py-1.5 last:border-b-0">
      <span className="min-w-0 text-xs text-on-bg-secondary">{label}</span>
      <span
        className={`min-w-0 break-words text-right font-mono text-xs font-medium theia-tabular ${valueClassName}`}
      >
        {value}
      </span>
    </div>
  );
}

function reachabilityClass(value: DeviceMetricsDTO['network_reachable']): string {
  if (value === 'true') return 'text-status-up';
  if (value === 'false') return 'text-status-down';
  return 'text-on-bg-secondary';
}

function metricHealthClass(value: DeviceMetricsDTO['health']): string {
  switch (value) {
    case 'healthy':
      return 'text-status-up';
    case 'warning':
      return 'text-warning';
    case 'critical':
      return 'text-status-down';
    default:
      return 'text-on-bg-secondary';
  }
}

/** Renders the DeviceDetailsPanel component within the UI component boundary. */
export function DeviceDetailsPanel({
  device,
  detailMetrics,
  interfaceStats,
  onCheckAddressReachability,
  onPromoteAddress,
  addressReachabilityState,
  onOpenMonitoring,
  monitoringAccess,
}: DeviceDetailsPanelProps) {
  const [tabState, setTabState] = useState<{ id: string; tab: InspectorTab }>({
    id: device.id,
    tab: 'overview',
  });
  const [interfacesExpanded, setInterfacesExpanded] = useState(false);
  const [internalAddressReachability, setInternalAddressReachability] = useState<
    DeviceAddressReachabilityResult[]
  >([]);
  const [internalAddressReachabilityLoading, setInternalAddressReachabilityLoading] =
    useState(false);
  const [promotingAddressId, setPromotingAddressId] = useState<string | null>(null);
  const [internalAddressActionError, setInternalAddressActionError] = useState<string | null>(null);
  const addressReachabilityRequestRef = useRef(0);
  const addressPromotionRequestRef = useRef(0);
  const promotingRef = useRef(false);
  const mountedRef = useRef(true);
  const isAddressReachabilityControlled = addressReachabilityState !== undefined;
  const isAddressReachabilityControlledRef = useRef(isAddressReachabilityControlled);

  useEffect(() => {
    isAddressReachabilityControlledRef.current = isAddressReachabilityControlled;
  }, [isAddressReachabilityControlled]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      addressReachabilityRequestRef.current += 1;
      addressPromotionRequestRef.current += 1;
      promotingRef.current = false;
    };
  }, []);

  const addressReachability = isAddressReachabilityControlled
    ? addressReachabilityState.results
    : internalAddressReachability;
  const addressReachabilityLoading = isAddressReachabilityControlled
    ? addressReachabilityState.loading
    : internalAddressReachabilityLoading;
  const addressReachabilityError = isAddressReachabilityControlled
    ? addressReachabilityState.error
    : null;
  const addressActionError = internalAddressActionError ?? addressReachabilityError;
  const deviceLabel =
    device.tags?.display_name || device.sys_name || device.hostname || device.ip || device.id;
  const modelLabel = [device.vendor, device.hardware_model].filter(Boolean).join(' ');
  const canOpenMetrics = Boolean(
    onOpenMonitoring && device.device_type !== 'virtual' && (monitoringAccess?.metrics ?? true),
  );
  const canOpenLogs = Boolean(
    onOpenMonitoring && device.device_type !== 'virtual' && (monitoringAccess?.logs ?? true),
  );
  const tabs = useMemo<TabOption<InspectorTab>[]>(() => {
    const next: TabOption<InspectorTab>[] = [{ id: 'overview', label: 'Overview' }];
    if (canOpenMetrics) next.push({ id: 'history', label: 'History' });
    if (canOpenLogs) next.push({ id: 'logs', label: 'Recent Logs' });
    return next;
  }, [canOpenLogs, canOpenMetrics]);
  const rawActiveTab: InspectorTab = tabState.id === device.id ? tabState.tab : 'overview';
  const activeTab: InspectorTab = tabs.some((tab) => tab.id === rawActiveTab)
    ? rawActiveTab
    : 'overview';
  const handleTabChange = (tab: InspectorTab) => setTabState({ id: device.id, tab });

  const reachabilityByKey = new Map(
    addressReachability.flatMap((result) => [
      [addressResultKey(result), result],
      [result.address, result],
    ]),
  );

  useEffect(() => {
    setTabState((prev) => (prev.id === device.id ? prev : { id: device.id, tab: 'overview' }));
    addressReachabilityRequestRef.current += 1;
    addressPromotionRequestRef.current += 1;
    promotingRef.current = false;
    if (!isAddressReachabilityControlled) {
      setInternalAddressReachability([]);
      setInternalAddressReachabilityLoading(false);
    }
    setInternalAddressActionError(null);
    setPromotingAddressId(null);
  }, [device.id]);

  async function handleCheckAddressReachability() {
    if (!onCheckAddressReachability) return;
    const requestId = addressReachabilityRequestRef.current + 1;
    addressReachabilityRequestRef.current = requestId;
    setInternalAddressActionError(null);
    if (!isAddressReachabilityControlledRef.current) {
      setInternalAddressReachabilityLoading(true);
      setInternalAddressReachability([]);
    }
    try {
      const results = await onCheckAddressReachability(device.id);
      if (mountedRef.current && addressReachabilityRequestRef.current === requestId) {
        if (!isAddressReachabilityControlledRef.current) {
          setInternalAddressReachability(results);
        }
      }
    } catch (error) {
      if (mountedRef.current && addressReachabilityRequestRef.current === requestId) {
        if (!isAddressReachabilityControlledRef.current) {
          setInternalAddressActionError(actionErrorMessage(error));
        }
      }
    } finally {
      if (mountedRef.current && addressReachabilityRequestRef.current === requestId) {
        if (!isAddressReachabilityControlledRef.current) {
          setInternalAddressReachabilityLoading(false);
        }
      }
    }
  }

  async function handlePromoteAddress(addressId: string) {
    if (!onPromoteAddress || promotingRef.current) return;
    const requestId = addressPromotionRequestRef.current + 1;
    addressPromotionRequestRef.current = requestId;
    promotingRef.current = true;
    setInternalAddressActionError(null);
    setPromotingAddressId(addressId);
    try {
      await onPromoteAddress(addressId);
    } catch (error) {
      if (mountedRef.current && addressPromotionRequestRef.current === requestId) {
        setInternalAddressActionError(actionErrorMessage(error));
      }
    } finally {
      if (addressPromotionRequestRef.current === requestId) {
        promotingRef.current = false;
        if (mountedRef.current) {
          setPromotingAddressId(null);
        }
      }
    }
  }

  return (
    <div>
      {tabs.length > 1 && (
        <Tabs
          tabs={tabs}
          activeId={activeTab}
          onChange={handleTabChange}
          ariaLabel="Device details sections"
          className="mb-3"
        />
      )}

      {activeTab === 'history' && canOpenMetrics ? (
        <DeviceHistoryPreview
          deviceId={device.id}
          hostname={device.hostname}
          ip={device.ip}
          vendor={device.vendor}
          onOpenMonitoring={onOpenMonitoring}
        />
      ) : activeTab === 'logs' && canOpenLogs ? (
        <DeviceRecentLogsPreview
          deviceId={device.id}
          hostname={device.hostname}
          ip={device.ip}
          vendor={device.vendor}
          onOpenMonitoring={onOpenMonitoring}
        />
      ) : (
        <div className="divide-y divide-outline">
          <section className="space-y-3 pb-4">
            <h3 className="text-xs font-semibold text-on-bg-secondary">Device Summary</h3>
            <div>
              <p className="text-base font-semibold tracking-tight text-on-bg">{deviceLabel}</p>
              <p className="mt-0.5 font-mono text-xs theia-tabular text-on-bg-secondary">
                {formatEmpty(device.ip)}
              </p>
            </div>
            <div className="grid grid-cols-2 gap-3 border-t border-outline/70 pt-2.5 text-xs">
              <div>
                <p className="text-on-bg-secondary">Model</p>
                <p className="mt-0.5 font-medium text-on-bg">{modelLabel || '-'}</p>
              </div>
              <div>
                <p className="text-on-bg-secondary">Metrics</p>
                <p className="mt-0.5 font-mono font-medium text-on-bg">
                  {formatEmpty(device.metrics_source)}
                </p>
              </div>
            </div>
            {(canOpenMetrics || canOpenLogs) && onOpenMonitoring && (
              <div className="flex flex-wrap items-center gap-2 pt-1">
                {canOpenMetrics && (
                  <Button
                    size="xs"
                    variant="secondary"
                    leftIcon={<MaterialIcon name="grid_4x4" size={14} />}
                    onClick={() =>
                      onOpenMonitoring({
                        tab: 'dashboards',
                        dashboardUid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
                        deviceId: device.id,
                        hostname: device.hostname,
                        ip: device.ip,
                        vendor: device.vendor,
                      })
                    }
                  >
                    Open Dashboard
                  </Button>
                )}
                {canOpenMetrics && (
                  <Button
                    size="xs"
                    variant="secondary"
                    leftIcon={<MaterialIcon name="speed" size={14} />}
                    onClick={() =>
                      onOpenMonitoring({
                        tab: 'metrics',
                        deviceId: device.id,
                        hostname: device.hostname,
                        ip: device.ip,
                        vendor: device.vendor,
                      })
                    }
                  >
                    View Metrics
                  </Button>
                )}
                {canOpenLogs && (
                  <Button
                    size="xs"
                    variant="secondary"
                    leftIcon={<MaterialIcon name="description" size={14} />}
                    onClick={() =>
                      onOpenMonitoring({
                        tab: 'logs',
                        deviceId: device.id,
                        hostname: device.hostname,
                        ip: device.ip,
                        vendor: device.vendor,
                      })
                    }
                  >
                    View Logs
                  </Button>
                )}
              </div>
            )}
          </section>

          <section className="space-y-2 py-4">
            <h3 className="text-xs font-semibold text-on-bg-secondary">Device Notes</h3>
            <p className="whitespace-pre-wrap text-xs leading-relaxed text-on-bg">
              {device.notes?.trim() ? device.notes : 'No notes saved.'}
            </p>
          </section>

          {device.addresses.length > 0 && (
            <section className="space-y-3 py-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="text-xs font-semibold text-on-bg-secondary">Addresses</h3>
                {onCheckAddressReachability && (
                  <Button
                    size="xs"
                    variant="secondary"
                    onClick={() => void handleCheckAddressReachability()}
                    disabled={addressReachabilityLoading}
                    loading={addressReachabilityLoading}
                  >
                    {addressReachabilityLoading
                      ? 'Checking address reachability'
                      : 'Check address reachability'}
                  </Button>
                )}
              </div>
              {addressActionError && <InlineNotice tone="error">{addressActionError}</InlineNotice>}
              <div className="divide-y divide-outline/70 border-y border-outline/70">
                {device.addresses.map((address) => {
                  const key = address.id || address.address;
                  const result =
                    reachabilityByKey.get(key) ?? reachabilityByKey.get(address.address);
                  const status = reachabilityStatus(result, addressReachabilityLoading);
                  const portRows = addressReachabilityLoading ? [] : portReachabilityRows(result);
                  return (
                    <div key={key} className="py-2.5">
                      <div className="flex items-start justify-between gap-3">
                        <div className="min-w-0">
                          <p className="break-all font-mono text-xs font-medium theia-tabular text-on-bg">
                            {address.address}
                          </p>
                          <p className="mt-0.5 text-[11px] text-on-bg-secondary">
                            {address.label || address.role || 'address'}
                          </p>
                        </div>
                        <span className={`shrink-0 text-xs font-medium ${status.className}`}>
                          {status.label}
                        </span>
                      </div>
                      <div className="mt-2 flex items-center justify-between gap-3 text-xs">
                        <span className="text-on-bg-secondary">Ports</span>
                        <span className="font-mono theia-tabular text-on-bg">
                          {formatProbePorts(result?.probe_ports ?? address.probe_ports)}
                        </span>
                      </div>
                      {portRows.length > 0 && (
                        <div className="mt-2 space-y-1 text-xs">{renderPortRows(portRows)}</div>
                      )}
                      {result?.error && (
                        <p className="mt-2 break-words text-xs text-status-down">{result.error}</p>
                      )}
                      {!address.is_primary && onPromoteAddress && address.id && (
                        <Button
                          size="xs"
                          variant="secondary"
                          aria-label={`Use ${address.address} as primary`}
                          onClick={() => void handlePromoteAddress(address.id)}
                          disabled={promotingAddressId !== null}
                          className="mt-2"
                        >
                          Use as primary
                        </Button>
                      )}
                    </div>
                  );
                })}
              </div>
            </section>
          )}

          <section className="space-y-3 py-4" data-testid="device-detail-runtime">
            <div className="flex items-center justify-between gap-2">
              <h3 className="text-xs font-semibold text-on-bg-secondary">Live Detail Telemetry</h3>
              <StatusBadge
                status={detailMetrics?.freshness === 'fresh' ? 'ok' : 'unknown'}
                label={detailMetrics?.freshness ?? 'unknown'}
                mono
              />
            </div>
            {detailMetrics ? (
              <div>
                <DetailRow label="Operational status" value={detailMetrics.operational_status} />
                <DetailRow label="Primary health" value={detailMetrics.primary_health} />
                <DetailRow label="Reachability" value={detailMetrics.reachability} />
                <DetailRow
                  label="Network reachable"
                  value={formatReachable(detailMetrics.network_reachable)}
                  valueClassName={reachabilityClass(detailMetrics.network_reachable)}
                />
                <DetailRow
                  label="SNMP reachable"
                  value={formatReachable(detailMetrics.snmp_reachable)}
                  valueClassName={reachabilityClass(detailMetrics.snmp_reachable)}
                />
                <DetailRow label="Metrics status" value={detailMetrics.metrics_status} />
                <DetailRow
                  label="Metric health"
                  value={detailMetrics.health}
                  valueClassName={metricHealthClass(detailMetrics.health)}
                />
                <DetailRow
                  label="Expected interval"
                  value={
                    detailMetrics.expected_poll_interval_seconds != null
                      ? `${detailMetrics.expected_poll_interval_seconds}s`
                      : '-'
                  }
                />
                <DetailRow
                  label="Last poll"
                  value={formatTimestamp(detailMetrics.last_polled_at)}
                />
                <DetailRow
                  label="Runtime uptime"
                  value={
                    detailMetrics.uptime_secs != null
                      ? formatUptime(detailMetrics.uptime_secs)
                      : '-'
                  }
                />
                <DetailRow label="CPU" value={formatPercent(detailMetrics.cpu_percent)} />
                <DetailRow label="Memory" value={formatPercent(detailMetrics.mem_percent)} />
                <DetailRow
                  label="Temperature"
                  value={formatTemperature(detailMetrics.temp_celsius)}
                />
                <DetailRow label="Active alerts" value={String(detailMetrics.firing_alert_count)} />
              </div>
            ) : (
              <p className="text-xs text-on-bg-secondary">
                No live telemetry available for this device.
              </p>
            )}
          </section>

          {interfaceStats && (
            <section className="pt-4">
              <button
                type="button"
                aria-label={`Interfaces ${interfacesExpanded ? 'Hide' : 'Show'}`}
                aria-expanded={interfacesExpanded}
                aria-controls="device-interface-stats"
                onClick={() => setInterfacesExpanded((value) => !value)}
                className="flex w-full items-center justify-between gap-3 rounded-md px-1 py-1.5 text-left transition-colors hover:bg-surface-container focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
              >
                <span className="flex min-w-0 items-center gap-2">
                  <MaterialIcon
                    name="expand_more"
                    size={18}
                    className={`text-on-bg-secondary transition-transform duration-150 ${interfacesExpanded ? '' : '-rotate-90'}`}
                  />
                  <span className="text-xs font-semibold text-on-bg">Interfaces</span>
                </span>
                <span className="text-xs font-medium text-on-bg-secondary">
                  {interfacesExpanded ? 'Hide' : 'Show'}
                </span>
              </button>
              {interfacesExpanded && (
                <div id="device-interface-stats" className="mt-2 border-t border-outline pt-2">
                  {interfaceStats}
                </div>
              )}
            </section>
          )}
        </div>
      )}
    </div>
  );
}
