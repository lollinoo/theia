/**
 * Active Incidents sub-tab for Monitoring -> Alerts (Milestone 6).
 * Displays a 4-tile KPI summary strip, filterable Native Alert Incidents table with
 * quick Silence and Metrics/Logs drill-downs, and a conditional read-only External
 * Prometheus Firing Alerts section.
 */
import { useMemo, useState } from 'react';
import type {
  ActiveAlertIncident,
  ActiveAlertsResponse,
  AlertSeverity,
  ExternalPrometheusAlert,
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
  StatusGlyph,
} from '../../ui';
import type { MonitoringDrilldownInput } from '../drilldown';
import {
  formatAlertDuration,
  formatAlertTimestamp,
  incidentStateToStatus,
  severityToStatus,
} from './alertsFormatting';

export interface ActiveIncidentsTabProps {
  data: ActiveAlertsResponse | null;
  loading: boolean;
  error: string | null;
  devices: Device[];
  canManageAlerts: boolean;
  canReadMetrics: boolean;
  canReadLogs: boolean;
  onRefresh: () => void;
  onSilenceIncident: (incident: ActiveAlertIncident) => void;
  onOpenMetrics?: (input: Omit<MonitoringDrilldownInput, 'tab'>) => void;
  onOpenLogs?: (input: Omit<MonitoringDrilldownInput, 'tab'>) => void;
}

type StateFilter = 'all' | 'firing' | 'pending' | 'silenced';
type SeverityFilter = 'all' | AlertSeverity;
type SourceFilter = 'all' | 'native' | 'external';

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

function resolveIncidentTarget(
  incident: ActiveAlertIncident,
  deviceById: Map<string, Device>,
): { primary: string; secondary?: string; hostname?: string } {
  const device = incident.device_id ? deviceById.get(incident.device_id) : undefined;
  const hostname =
    incident.hostname?.trim() ||
    device?.hostname?.trim() ||
    incident.labels.hostname?.trim() ||
    undefined;
  const secondary =
    device?.ip?.trim() ||
    incident.labels.ip?.trim() ||
    incident.labels.instance?.trim() ||
    incident.labels.if_name?.trim() ||
    undefined;

  if (hostname) {
    return {
      primary: hostname,
      secondary: secondary !== hostname ? secondary : undefined,
      hostname,
    };
  }
  if (secondary) {
    return { primary: secondary };
  }
  if (incident.device_id) {
    return { primary: incident.device_id };
  }
  return { primary: 'Fleet' };
}

function resolveExternalTarget(
  alert: ExternalPrometheusAlert,
  deviceById: Map<string, Device>,
): { primary: string; secondary?: string } {
  const device = alert.device_id ? deviceById.get(alert.device_id) : undefined;
  const hostname = alert.hostname?.trim() || device?.hostname?.trim();
  const instance = alert.instance?.trim() || device?.ip?.trim();

  if (hostname) {
    return { primary: hostname, secondary: instance !== hostname ? instance : undefined };
  }
  if (instance) {
    return { primary: instance };
  }
  return { primary: alert.device_id || 'External' };
}

/** Renders the Active Incidents view with KPI strip, filters, native table, and external alerts. */
export function ActiveIncidentsTab({
  data,
  loading,
  error,
  devices,
  canManageAlerts,
  canReadMetrics,
  canReadLogs,
  onRefresh,
  onSilenceIncident,
  onOpenMetrics,
  onOpenLogs,
}: ActiveIncidentsTabProps) {
  const [search, setSearch] = useState('');
  const [severityFilter, setSeverityFilter] = useState<SeverityFilter>('all');
  const [stateFilter, setStateFilter] = useState<StateFilter>('all');
  const [sourceFilter, setSourceFilter] = useState<SourceFilter>('all');

  const deviceById = useMemo(() => {
    const map = new Map<string, Device>();
    for (const device of devices) {
      map.set(device.id, device);
    }
    return map;
  }, [devices]);

  const counts = data?.counts ?? {
    firing: 0,
    pending: 0,
    silenced: 0,
    external_firing: 0,
  };

  const normalizedSearch = search.trim().toLowerCase();

  const filteredNative = useMemo(() => {
    const list = data?.native ?? [];
    return list.filter((incident) => {
      if (severityFilter !== 'all' && incident.severity !== severityFilter) {
        return false;
      }
      if (stateFilter === 'silenced') {
        if (!incident.silenced) return false;
      } else if (stateFilter !== 'all') {
        if (incident.silenced || incident.state !== stateFilter) return false;
      }
      if (!normalizedSearch) {
        return true;
      }
      const target = resolveIncidentTarget(incident, deviceById);
      const haystack = [
        incident.rule_name,
        incident.rule_uid,
        incident.rule_group,
        incident.summary,
        incident.description ?? '',
        target.primary,
        target.secondary ?? '',
        ...Object.entries(incident.labels).map(([k, v]) => `${k}=${v}`),
      ]
        .join(' ')
        .toLowerCase();
      return haystack.includes(normalizedSearch);
    });
  }, [data?.native, deviceById, normalizedSearch, severityFilter, stateFilter]);

  const filteredExternal = useMemo(() => {
    const list = data?.external ?? [];
    return list.filter((alert) => {
      if (severityFilter !== 'all' && alert.severity.toLowerCase() !== severityFilter) {
        return false;
      }
      if (stateFilter === 'pending' || stateFilter === 'silenced') {
        return false;
      }
      if (!normalizedSearch) {
        return true;
      }
      const target = resolveExternalTarget(alert, deviceById);
      const haystack = [
        alert.alert_name,
        alert.summary,
        target.primary,
        target.secondary ?? '',
        alert.source ?? '',
        ...Object.entries(alert.labels ?? {}).map(([k, v]) => `${k}=${v}`),
      ]
        .join(' ')
        .toLowerCase();
      return haystack.includes(normalizedSearch);
    });
  }, [data?.external, deviceById, normalizedSearch, severityFilter, stateFilter]);

  const hasExternalAlerts = (data?.external.length ?? 0) > 0;
  const showNativeSection = sourceFilter !== 'external';
  const showExternalSection = hasExternalAlerts && sourceFilter !== 'native';

  return (
    <div className="space-y-4">
      {/* 4-tile KPI strip */}
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <div className="rounded-xl border border-outline bg-surface p-3.5">
          <div className="flex items-center justify-between gap-2 text-xs font-medium text-on-bg-secondary">
            <span>Firing</span>
            <StatusGlyph status="down" size={11} className="text-status-down" />
          </div>
          <p className="mt-2 font-mono text-2xl font-semibold text-status-down theia-tabular">
            {counts.firing}
          </p>
        </div>

        <div className="rounded-xl border border-outline bg-surface p-3.5">
          <div className="flex items-center justify-between gap-2 text-xs font-medium text-on-bg-secondary">
            <span>Pending</span>
            <StatusGlyph status="probing" size={11} className="text-status-probing" />
          </div>
          <p className="mt-2 font-mono text-2xl font-semibold text-status-probing theia-tabular">
            {counts.pending}
          </p>
        </div>

        <div className="rounded-xl border border-outline bg-surface p-3.5">
          <div className="flex items-center justify-between gap-2 text-xs font-medium text-on-bg-secondary">
            <span>Silenced</span>
            <MaterialIcon name="block" size={15} className="text-on-bg-secondary" />
          </div>
          <p className="mt-2 font-mono text-2xl font-semibold text-on-bg theia-tabular">
            {counts.silenced}
          </p>
        </div>

        <div className="rounded-xl border border-outline bg-surface p-3.5">
          <div className="flex items-center justify-between gap-2 text-xs font-medium text-on-bg-secondary">
            <span>External Prometheus</span>
            <MaterialIcon name="cloud" size={15} className="text-warning" />
          </div>
          <p className="mt-2 font-mono text-2xl font-semibold text-warning theia-tabular">
            {counts.external_firing}
          </p>
        </div>
      </div>

      {/* Filter bar */}
      <Sheet padded className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <div className="relative min-w-[200px] flex-1">
            <MaterialIcon
              name="search"
              size={16}
              className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-on-bg-muted"
            />
            <Input
              aria-label="Search active incidents"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder="Search rule, summary, device, or label..."
              className="pl-8"
            />
          </div>

          <Select
            aria-label="Filter by severity"
            value={severityFilter}
            onChange={(event) => setSeverityFilter(event.target.value as SeverityFilter)}
            className="w-36"
          >
            <option value="all">All severities</option>
            <option value="critical">Critical</option>
            <option value="warning">Warning</option>
            <option value="info">Info</option>
          </Select>

          <Select
            aria-label="Filter by state"
            value={stateFilter}
            onChange={(event) => setStateFilter(event.target.value as StateFilter)}
            className="w-36"
          >
            <option value="all">All states</option>
            <option value="firing">Firing</option>
            <option value="pending">Pending</option>
            <option value="silenced">Silenced</option>
          </Select>

          <Select
            aria-label="Filter by source"
            value={sourceFilter}
            onChange={(event) => setSourceFilter(event.target.value as SourceFilter)}
            className="w-44"
          >
            <option value="all">All sources</option>
            <option value="native">Native engine</option>
            <option value="external">External Prometheus</option>
          </Select>

          <Button
            variant="secondary"
            size="sm"
            loading={loading}
            leftIcon={<MaterialIcon name="refresh" size={15} />}
            onClick={onRefresh}
          >
            Refresh
          </Button>
        </div>

        {error && (
          <InlineNotice tone="error" title="Failed to load active alerts">
            {error}
          </InlineNotice>
        )}
      </Sheet>

      {/* Native Incidents Table */}
      {showNativeSection && (
        <Sheet>
          <SheetHeader
            title="Native Incidents"
            description="Alerts evaluated continuously by the built-in Theia alerting engine."
            actions={
              <Badge tone="neutral" mono>
                {filteredNative.length} shown
              </Badge>
            }
          />

          {loading && !data ? (
            <div className="space-y-2 p-4">
              <Skeleton className="h-9 w-full" />
              <Skeleton className="h-9 w-full" />
              <Skeleton className="h-9 w-full" />
            </div>
          ) : filteredNative.length === 0 ? (
            <div className="p-4">
              <EmptyState
                icon={data && data.native.length === 0 ? 'check_circle' : 'notifications'}
                title={
                  data && data.native.length === 0
                    ? 'No active native incidents'
                    : 'No matching incidents'
                }
                description={
                  data && data.native.length === 0
                    ? 'All enabled native alert rules are currently healthy.'
                    : 'Adjust the search query or severity/state filters to inspect other incidents.'
                }
              />
            </div>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full border-collapse text-left text-xs">
                <thead>
                  <tr className="border-b border-outline bg-surface-container text-[11px] font-medium text-on-bg-secondary">
                    <th className="px-4 py-2.5">State</th>
                    <th className="px-4 py-2.5">Severity</th>
                    <th className="px-4 py-2.5">Rule &amp; Summary</th>
                    <th className="px-4 py-2.5">Device / Target</th>
                    <th className="px-4 py-2.5 text-right">Value</th>
                    <th className="px-4 py-2.5 text-right">Duration</th>
                    <th className="px-4 py-2.5 text-right">Actions</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-outline">
                  {filteredNative.map((incident) => {
                    const target = resolveIncidentTarget(incident, deviceById);
                    const sinceIso =
                      incident.firing_since ?? incident.pending_since ?? incident.last_eval_at;

                    return (
                      <tr
                        key={incident.id || `${incident.rule_id}:${incident.fingerprint}`}
                        className="hover:bg-surface-container/60"
                      >
                        <td className="px-4 py-3 align-top whitespace-nowrap">
                          {incident.silenced ? (
                            <Badge tone="neutral">
                              <MaterialIcon name="block" size={12} />
                              <span>Silenced</span>
                            </Badge>
                          ) : (
                            <StatusBadge
                              status={incidentStateToStatus(incident.state)}
                              label={capitalizeLabel(incident.state)}
                            />
                          )}
                        </td>

                        <td className="px-4 py-3 align-top whitespace-nowrap">
                          <StatusBadge
                            status={severityToStatus(incident.severity)}
                            label={capitalizeLabel(incident.severity)}
                          />
                        </td>

                        <td className="max-w-md px-4 py-3 align-top">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="font-semibold text-on-bg">{incident.rule_name}</span>
                            <Badge tone="neutral" mono>
                              {incident.kind}
                            </Badge>
                            {incident.is_builtin && <Badge tone="primary">Built-in</Badge>}
                          </div>
                          {incident.summary && (
                            <p className="mt-0.5 text-xs text-on-bg-secondary">
                              {incident.summary}
                            </p>
                          )}
                        </td>

                        <td className="px-4 py-3 align-top whitespace-nowrap">
                          <div className="font-medium text-on-bg">{target.primary}</div>
                          {target.secondary && (
                            <div className="font-mono text-[11px] text-on-bg-muted theia-tabular">
                              {target.secondary}
                            </div>
                          )}
                        </td>

                        <td className="px-4 py-3 text-right align-top font-mono text-on-bg theia-tabular whitespace-nowrap">
                          {formatNumericValue(incident.value)}
                        </td>

                        <td
                          className="px-4 py-3 text-right align-top font-mono text-on-bg-secondary theia-tabular whitespace-nowrap"
                          title={formatAlertTimestamp(sinceIso)}
                        >
                          {formatAlertDuration(sinceIso)}
                        </td>

                        <td className="px-4 py-3 align-top whitespace-nowrap">
                          <div className="flex items-center justify-end gap-1.5">
                            {canManageAlerts && (
                              <Button
                                size="xs"
                                variant="secondary"
                                leftIcon={<MaterialIcon name="block" size={14} />}
                                onClick={() => onSilenceIncident(incident)}
                              >
                                Silence
                              </Button>
                            )}
                            {canReadMetrics && onOpenMetrics && (
                              <Button
                                size="xs"
                                variant="ghost"
                                rightIcon={<MaterialIcon name="open_in_new" size={13} />}
                                onClick={() =>
                                  onOpenMetrics({
                                    deviceId: incident.device_id,
                                    hostname: target.hostname,
                                  })
                                }
                              >
                                Open Metrics
                              </Button>
                            )}
                            {canReadLogs && onOpenLogs && (
                              <Button
                                size="xs"
                                variant="ghost"
                                rightIcon={<MaterialIcon name="open_in_new" size={13} />}
                                onClick={() =>
                                  onOpenLogs({
                                    deviceId: incident.device_id,
                                    hostname: target.hostname,
                                  })
                                }
                              >
                                Open Logs
                              </Button>
                            )}
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </Sheet>
      )}

      {/* Conditional Read-Only External Prometheus Firing Alerts */}
      {showExternalSection && (
        <Sheet>
          <SheetHeader
            title="External Prometheus Firing Alerts"
            description="Read-only alerts reported passively by an external Prometheus instance."
            actions={
              <div className="flex items-center gap-2">
                <Badge tone="neutral">
                  <MaterialIcon name="cloud" size={12} />
                  <span>Read-only</span>
                </Badge>
                <Badge tone="neutral" mono>
                  {filteredExternal.length} shown
                </Badge>
              </div>
            }
          />

          {filteredExternal.length === 0 ? (
            <div className="p-4">
              <EmptyState
                icon="cloud"
                title="No matching external alerts"
                description="External Prometheus alerts are active, but none match the current filters."
              />
            </div>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full border-collapse text-left text-xs">
                <thead>
                  <tr className="border-b border-outline bg-surface-container text-[11px] font-medium text-on-bg-secondary">
                    <th className="px-4 py-2.5">State</th>
                    <th className="px-4 py-2.5">Severity</th>
                    <th className="px-4 py-2.5">Alert &amp; Summary</th>
                    <th className="px-4 py-2.5">Device / Instance</th>
                    <th className="px-4 py-2.5 text-right">Active For</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-outline">
                  {filteredExternal.map((alert, idx) => {
                    const target = resolveExternalTarget(alert, deviceById);
                    return (
                      <tr
                        key={`${alert.alert_name}:${alert.device_id ?? alert.instance ?? idx}`}
                        className="hover:bg-surface-container/60"
                      >
                        <td className="px-4 py-3 align-top whitespace-nowrap">
                          <StatusBadge
                            status={incidentStateToStatus(alert.state)}
                            label={capitalizeLabel(alert.state)}
                          />
                        </td>
                        <td className="px-4 py-3 align-top whitespace-nowrap">
                          <StatusBadge
                            status={severityToStatus(alert.severity)}
                            label={capitalizeLabel(alert.severity)}
                          />
                        </td>
                        <td className="max-w-md px-4 py-3 align-top">
                          <div className="font-semibold text-on-bg">{alert.alert_name}</div>
                          {alert.summary && (
                            <p className="mt-0.5 text-xs text-on-bg-secondary">{alert.summary}</p>
                          )}
                        </td>
                        <td className="px-4 py-3 align-top whitespace-nowrap">
                          <div className="font-medium text-on-bg">{target.primary}</div>
                          {target.secondary && (
                            <div className="font-mono text-[11px] text-on-bg-muted theia-tabular">
                              {target.secondary}
                            </div>
                          )}
                        </td>
                        <td
                          className="px-4 py-3 text-right align-top font-mono text-on-bg-secondary theia-tabular whitespace-nowrap"
                          title={formatAlertTimestamp(alert.active_at)}
                        >
                          {formatAlertDuration(alert.active_at)}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </Sheet>
      )}
    </div>
  );
}
