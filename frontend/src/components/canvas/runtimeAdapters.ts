/**
 * Defines runtime adapters behavior for the topology canvas.
 * Documents how canonical topology data is projected into the interactive view layer.
 */
import type { Device, DeviceStatus, Link } from '../../types/api';
import {
  type AlertDTO,
  type AlertStatus,
  buildAlertStatusByDeviceMap,
  type DeviceMetricsDTO,
  isPrometheusUnavailable,
  type LinkMetricsDTO,
  type OperationalStatus,
  type PrimaryHealth,
  type PrometheusStatusPayload,
  type RuntimeFlag,
  type RuntimeReason,
  type SnapshotPayload,
} from '../../types/metrics';
import {
  type DeviceMonitoringState,
  resolveDeviceMonitoringState,
  sanitizeDeviceMetricsForDisplay,
} from '../deviceVisualState';
import { buildThroughputLabel, normalizeInterfaceName } from './canvasHelpers';

/** Describes the runtime device model contract used by the topology canvas. */
export interface RuntimeDeviceModel {
  device: Device;
  monitoringState: DeviceMonitoringState;
  metrics: DeviceMetricsDTO | null;
  alertStatus: AlertStatus;
  runtimeStatus: OperationalStatus | null;
  primaryHealth: PrimaryHealth | null;
  runtimeFlags: RuntimeFlag[];
}

/** Describes the runtime link model contract used by the topology canvas. */
export interface RuntimeLinkModel {
  link: Link;
  sourceDeviceStatus: DeviceStatus | 'unknown';
  targetDeviceStatus: DeviceStatus | 'unknown';
  metrics: LinkMetricsDTO | null;
  metricsUsable: boolean;
  metricsStatus: LinkMetricsDTO['metrics_status'] | null;
  metricsReason: RuntimeReason | null;
  throughputLabel: string | undefined;
  utilization: number | null;
}

/** Describes the runtime state contract used by the topology canvas. */
export interface RuntimeState {
  prometheusDown: boolean;
  firingAlerts: AlertDTO[];
  devicesById: Map<string, RuntimeDeviceModel>;
  linksById: Map<string, RuntimeLinkModel>;
  interfaceMetricsByDeviceId: Map<string, Map<string, LinkMetricsDTO>>;
}

interface BuildRuntimeStateParams {
  devices: Device[];
  links: Link[];
  snapshot: SnapshotPayload | null;
  alerts: AlertDTO[];
  prometheusStatus: PrometheusStatusPayload | null;
}

/** Count active alerts from runtime state for the topology canvas. */
export function countActiveAlertsFromRuntimeState(
  runtimeState: RuntimeState,
  alerts: AlertDTO[],
): number {
  const runtimeDevicesById = new Map<string, RuntimeDeviceModel>();
  let normalizedFiringCount = 0;
  for (const entry of runtimeState.devicesById.values()) {
    if (entry.runtimeStatus !== null) {
      runtimeDevicesById.set(entry.device.id, entry);
      normalizedFiringCount += entry.metrics?.firing_alert_count ?? 0;
    }
  }

  if (runtimeDevicesById.size === 0) {
    let firingCount = 0;
    for (let index = 0; index < alerts.length; index += 1) {
      if (alerts[index].state === 'firing') {
        firingCount += 1;
      }
    }
    return firingCount;
  }

  let fallbackFiringCount = 0;
  for (let index = 0; index < alerts.length; index += 1) {
    const alert = alerts[index];
    if (alert.state === 'firing' && !runtimeDevicesById.has(alert.device_id)) {
      fallbackFiringCount += 1;
    }
  }
  return normalizedFiringCount + fallbackFiringCount;
}

function runtimeFlagAlertName(flag: RuntimeFlag): string {
  switch (flag) {
    case 'deadline_missed':
      return 'PollingDeadlineMissed';
    case 'overloaded':
      return 'PollingOverloaded';
    case 'background_pending':
      return 'BackgroundPollingPending';
    case 'partial_telemetry':
      return 'PartialTelemetry';
    case 'degraded_risk':
      return 'PollingDegradedRisk';
    case 'persistence_lagging':
      return 'PersistenceLagging';
  }
}

function shouldCountWarningHealth(runtimeDevice: RuntimeDeviceModel): boolean {
  const metrics = runtimeDevice.metrics;
  if (metrics?.health !== 'warning') {
    return false;
  }
  return (
    runtimeDevice.primaryHealth === 'snmp_degraded' ||
    runtimeDevice.primaryHealth === 'up_stale' ||
    metrics.reachability === 'soft_down' ||
    metrics.freshness === 'stale' ||
    metrics.metrics_status === 'partial' ||
    runtimeDevice.runtimeFlags.length > 0
  );
}

/**
 * Counts active firing and runtime-synthesized alerts in O(N + E + A) without
 * allocating or sorting AlertsPanel view models. Matches `buildAlertsPanelModel().activeAlertCount`.
 */
export function countCanvasActiveAlerts(runtimeState: RuntimeState, alerts: AlertDTO[]): number {
  const runtimeDevicesById = new Map<string, RuntimeDeviceModel>();
  let normalizedFiringTotal = 0;
  for (const entry of runtimeState.devicesById.values()) {
    if (entry.runtimeStatus !== null) {
      runtimeDevicesById.set(entry.device.id, entry);
      normalizedFiringTotal += entry.metrics?.firing_alert_count ?? 0;
    }
  }

  const runtimeAlertsAvailable = runtimeDevicesById.size > 0;
  const firingAlertsByDeviceId = new Map<string, AlertDTO[]>();
  const seen = new Set<string>();
  let panelFiringCount = 0;
  let fallbackFiringCount = 0;
  let totalFiringCount = 0;

  for (let index = 0; index < alerts.length; index += 1) {
    const alert = alerts[index];
    if (alert.state !== 'firing') {
      continue;
    }
    totalFiringCount += 1;
    if (runtimeAlertsAvailable) {
      if (runtimeDevicesById.has(alert.device_id)) {
        const list = firingAlertsByDeviceId.get(alert.device_id);
        if (list) {
          list.push(alert);
        } else {
          firingAlertsByDeviceId.set(alert.device_id, [alert]);
        }
      } else {
        fallbackFiringCount += 1;
        panelFiringCount += 1;
        seen.add(`${alert.device_id}:${alert.alert_name}`);
      }
    } else {
      panelFiringCount += 1;
      seen.add(`${alert.device_id}:${alert.alert_name}`);
    }
  }

  if (runtimeAlertsAvailable) {
    for (const entry of runtimeDevicesById.values()) {
      if (entry.alertStatus === 'normal') {
        continue;
      }
      const normalizedCount = entry.metrics?.firing_alert_count ?? 0;
      if (normalizedCount <= 0) {
        continue;
      }
      const rawAlerts = firingAlertsByDeviceId.get(entry.device.id);
      if (!rawAlerts || rawAlerts.length === 0) {
        panelFiringCount += 1;
        seen.add(
          `${entry.device.id}:${entry.alertStatus === 'down' ? 'RuntimeDown' : 'RuntimeDegraded'}`,
        );
      } else {
        const take = Math.min(rawAlerts.length, normalizedCount);
        panelFiringCount += take;
        for (let index = 0; index < take; index += 1) {
          const alert = rawAlerts[index];
          seen.add(`${alert.device_id}:${alert.alert_name}`);
        }
      }
    }
  }

  const addDerivedAlert = (key: string) => {
    if (!seen.has(key)) {
      seen.add(key);
      panelFiringCount += 1;
    }
  };

  for (const runtimeDevice of runtimeState.devicesById.values()) {
    const metrics = runtimeDevice.metrics;
    if (!metrics || runtimeDevice.runtimeStatus === 'unmonitored') {
      continue;
    }
    const deviceId = runtimeDevice.device.id;
    const deviceUnreachable =
      runtimeDevice.primaryHealth === 'unreachable' ||
      metrics.reachability === 'hard_down' ||
      metrics.primary_reason === 'device_unreachable';

    if (runtimeDevice.primaryHealth === 'quarantined') {
      addDerivedAlert(`${deviceId}:DeviceQuarantined`);
    } else if (deviceUnreachable) {
      addDerivedAlert(`${deviceId}:DeviceUnreachable`);
    } else if (
      runtimeDevice.primaryHealth === 'snmp_degraded' ||
      metrics.reachability === 'soft_down' ||
      metrics.snmp_reachable === 'false'
    ) {
      addDerivedAlert(`${deviceId}:SNMPDegraded`);
    } else if (metrics.reachability === 'unknown') {
      addDerivedAlert(`${deviceId}:ReachabilityUnknown`);
    }

    if (metrics.health === 'critical' && !deviceUnreachable) {
      addDerivedAlert(`${deviceId}:DeviceHealthCritical`);
    } else if (shouldCountWarningHealth(runtimeDevice)) {
      addDerivedAlert(`${deviceId}:DeviceHealthWarning`);
    }

    if (runtimeDevice.primaryHealth === 'up_stale' || metrics.freshness === 'stale') {
      addDerivedAlert(`${deviceId}:TelemetryStale`);
    } else if (runtimeDevice.primaryHealth === 'probing' || metrics.freshness === 'awaiting_poll') {
      addDerivedAlert(`${deviceId}:AwaitingPoll`);
    }

    for (let index = 0; index < runtimeDevice.runtimeFlags.length; index += 1) {
      addDerivedAlert(`${deviceId}:${runtimeFlagAlertName(runtimeDevice.runtimeFlags[index])}`);
    }

    if (
      metrics.metrics_status === 'unavailable' &&
      metrics.metrics_reason !== 'ok' &&
      metrics.metrics_reason !== 'device_unreachable' &&
      metrics.metrics_reason !== 'unmonitored'
    ) {
      addDerivedAlert(`${deviceId}:TelemetryUnavailable`);
    } else if (
      metrics.metrics_status === 'partial' &&
      !runtimeDevice.runtimeFlags.includes('partial_telemetry')
    ) {
      addDerivedAlert(`${deviceId}:PartialTelemetry`);
    }
  }

  for (const runtimeLink of runtimeState.linksById.values()) {
    if (runtimeLink.metricsStatus === 'unavailable') {
      addDerivedAlert(
        `${runtimeLink.link.source_device_id}:${runtimeLink.link.id}:LinkTelemetryUnavailable`,
      );
    } else if (runtimeLink.metricsStatus === 'partial') {
      addDerivedAlert(
        `${runtimeLink.link.source_device_id}:${runtimeLink.link.id}:LinkTelemetryPartial`,
      );
    }
  }

  const runtimeStateCount = runtimeAlertsAvailable
    ? normalizedFiringTotal + fallbackFiringCount
    : totalFiringCount;
  return Math.max(runtimeStateCount, panelFiringCount);
}

function normalizeDeviceStatus(status: string | undefined): DeviceStatus | undefined {
  switch (status) {
    case 'up':
    case 'down':
    case 'probing':
    case 'unknown':
      return status;
    default:
      return undefined;
  }
}

function effectiveStatusForRuntimeDevice(
  runtimeDevice: DeviceMetricsDTO | undefined,
): DeviceStatus | undefined {
  return normalizeDeviceStatus(runtimeDevice?.operational_status);
}

function runtimeMonitoringState(
  device: Device,
  runtimeDevice: DeviceMetricsDTO | undefined,
): DeviceMonitoringState {
  return runtimeDevice?.operational_status === 'unmonitored'
    ? 'unmonitored'
    : resolveDeviceMonitoringState(device);
}

function buildInterfaceMetricsLookup(
  runtimeLinks: Record<string, LinkMetricsDTO>,
): Map<string, Map<string, LinkMetricsDTO>> {
  const metricsByDeviceId = new Map<string, Map<string, LinkMetricsDTO>>();

  function setInterfaceMetric(deviceId: string, ifName: string, metric: LinkMetricsDTO) {
    const metricsByIfName = metricsByDeviceId.get(deviceId) ?? new Map<string, LinkMetricsDTO>();
    metricsByIfName.set(normalizeInterfaceName(ifName), metric);
    metricsByDeviceId.set(deviceId, metricsByIfName);
  }

  for (const metric of Object.values(runtimeLinks)) {
    if (!metricsUsable(metric)) {
      continue;
    }

    setInterfaceMetric(metric.source_device_id, metric.source_if_name, metric);
    setInterfaceMetric(metric.target_device_id, metric.target_if_name, metric);
  }

  return metricsByDeviceId;
}

function metricsUsable(runtimeLink: LinkMetricsDTO | null): boolean {
  if (!runtimeLink) {
    return false;
  }

  return runtimeLink.metrics_status === 'available' || runtimeLink.metrics_status === 'partial';
}

/** Builds runtime state for the topology canvas. */
export function buildRuntimeState({
  devices,
  links,
  snapshot,
  alerts,
  prometheusStatus,
}: BuildRuntimeStateParams): RuntimeState {
  const prometheusDown = isPrometheusUnavailable(prometheusStatus);
  const firingAlerts = alerts.filter((alert) => alert.state === 'firing');
  const alertStatusByDevice = buildAlertStatusByDeviceMap(firingAlerts);
  const devicesById = new Map<string, RuntimeDeviceModel>();
  const interfaceMetricsByDeviceId = buildInterfaceMetricsLookup(snapshot?.links ?? {});

  for (const device of devices) {
    const runtimeMetrics = snapshot?.devices[device.id];
    const monitoringState = runtimeMonitoringState(device, runtimeMetrics);
    const nextStatus = effectiveStatusForRuntimeDevice(runtimeMetrics);
    const runtimeDevice =
      nextStatus && device.status !== nextStatus ? { ...device, status: nextStatus } : device;

    devicesById.set(device.id, {
      device: runtimeDevice,
      monitoringState,
      metrics: sanitizeDeviceMetricsForDisplay(
        runtimeDevice,
        runtimeMetrics ?? null,
        monitoringState,
      ),
      alertStatus: runtimeMetrics?.alert_status ?? alertStatusByDevice.get(device.id) ?? 'normal',
      runtimeStatus: runtimeMetrics?.operational_status ?? null,
      primaryHealth: runtimeMetrics?.primary_health ?? null,
      runtimeFlags: runtimeMetrics?.runtime_flags ?? [],
    });
  }

  const linksById = new Map<string, RuntimeLinkModel>();

  for (const link of links) {
    const sourceDeviceStatus = devicesById.get(link.source_device_id)?.device.status ?? 'unknown';
    const targetDeviceStatus = devicesById.get(link.target_device_id)?.device.status ?? 'unknown';
    const runtimeMetrics = snapshot?.links[link.id] ?? null;
    const usableMetrics = metricsUsable(runtimeMetrics);
    const metrics = usableMetrics ? runtimeMetrics : null;

    linksById.set(link.id, {
      link,
      sourceDeviceStatus,
      targetDeviceStatus,
      metrics,
      metricsUsable: usableMetrics,
      metricsStatus: runtimeMetrics?.metrics_status ?? null,
      metricsReason: runtimeMetrics?.metrics_reason ?? null,
      throughputLabel: metrics ? buildThroughputLabel(metrics) : undefined,
      utilization: metrics?.utilization ?? null,
    });
  }

  return {
    prometheusDown,
    firingAlerts,
    devicesById,
    linksById,
    interfaceMetricsByDeviceId,
  };
}
