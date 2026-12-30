/**
 * Defines runtime device rows behavior for the operations dashboard.
 * Keeps table, backup, and device-management responsibilities isolated by module.
 */
import type { Area, Device } from '../../types/api';
import { type DeviceRuntimeDTO, formatUptime, type SnapshotPayload } from '../../types/metrics';
import { registerSessionResetHandler } from '../../utils/sessionReset';
import {
  resolveDeviceMonitoringState,
  resolveDeviceOperationalReadouts,
  resolveDeviceOperationalStatusState,
  resolveDeviceVisualState,
} from '../deviceVisualState';
import { resolveOsVersion } from './parseOsVersion';

const OS_VERSION_CACHE_LIMIT = 2000;
export const osVersionCache = new Map<string, string | null>();

registerSessionResetHandler(() => {
  osVersionCache.clear();
});

/** Caches and resolves OS version for runtime device rows using bounded FIFO eviction. */
export function getCachedOsVersion(osVersion: string | undefined, sysDescr: string): string {
  const normalized = osVersion?.trim();
  if (normalized && normalized !== '<nil>') {
    return normalized;
  }
  const cached = osVersionCache.get(sysDescr);
  if (cached !== undefined) {
    return cached ?? '';
  }
  if (osVersionCache.size >= OS_VERSION_CACHE_LIMIT) {
    const oldestKey = osVersionCache.keys().next().value;
    if (oldestKey !== undefined) {
      osVersionCache.delete(oldestKey);
    }
  }
  const resolved = resolveOsVersion(undefined, sysDescr);
  osVersionCache.set(sysDescr, resolved || null);
  return resolved;
}

/** Static per-device row metadata that only changes when inventory or area definitions change. */
export interface StaticDeviceRow {
  id: string;
  device: Device;
  displayName: string;
  hostname: string;
  ip: string;
  sysName: string;
  deviceType: Device['device_type'];
  vendor: string;
  areaIds: string[];
  modelLabel: string;
  searchText: string;
  areaSortName: string;
  osVersion: string;
  baseMonitoringState: ReturnType<typeof resolveDeviceMonitoringState>;
}

/** Describes the runtime device row contract used by the operations dashboard. */
export interface RuntimeDeviceRow {
  id: string;
  device: Device;
  displayName: string;
  hostname: string;
  ip: string;
  sysName: string;
  deviceType: Device['device_type'];
  vendor: string;
  areaIds: string[];
  modelLabel: string;
  searchText: string;
  statusSortLabel: string;
  areaSortName: string;
  statusState: ReturnType<typeof resolveDeviceVisualState>;
  uptimeSecs: number | null;
  uptimeLabel: string | null;
  osVersion: string;
}

const rowSourceStaticMap = new WeakMap<RuntimeDeviceRow, StaticDeviceRow>();

function runtimeAwareDevice(device: Device, runtime: DeviceRuntimeDTO | null): Device {
  if (
    !runtime ||
    runtime.operational_status === 'unmonitored' ||
    runtime.operational_status === device.status
  ) {
    return device;
  }

  return {
    ...device,
    status: runtime.operational_status,
  };
}

/** Precomputes static per-device fields independently from WebSocket runtime deltas. */
export function buildStaticDeviceRows(
  devices: Device[],
  areaMap?: ReadonlyMap<string, Area>,
): StaticDeviceRow[] {
  return devices.map((device) => {
    const displayName =
      device.tags?.display_name || device.sys_name || device.hostname || device.ip;
    const modelLabel =
      device.hardware_model && device.hardware_model !== 'Unknown'
        ? device.hardware_model
        : device.sys_descr || '';
    const areaIds = device.area_ids ?? [];
    const areaSortName = areaIds[0] && areaMap ? (areaMap.get(areaIds[0])?.name ?? '') : '';

    return {
      id: device.id,
      device,
      displayName,
      hostname: device.hostname,
      ip: device.ip,
      sysName: device.sys_name,
      deviceType: device.device_type,
      vendor: device.vendor,
      areaIds,
      modelLabel,
      searchText: [device.hostname, device.ip, device.sys_name, displayName]
        .filter((value): value is string => Boolean(value))
        .join(' ')
        .toLowerCase(),
      areaSortName,
      osVersion: getCachedOsVersion(device.os_version, device.sys_descr),
      baseMonitoringState: resolveDeviceMonitoringState(device),
    };
  });
}

/**
 * Overlays live WebSocket runtime status and uptime onto static device rows,
 * reusing previous row object references whenever visible runtime fields are unchanged.
 */
export function applyRuntimeOverlayToDeviceRows(
  staticRows: readonly StaticDeviceRow[],
  snapshot: SnapshotPayload | null,
  previousRowsById?: ReadonlyMap<string, RuntimeDeviceRow>,
): RuntimeDeviceRow[] {
  return staticRows.map((staticRow) => {
    const metrics = snapshot?.devices?.[staticRow.id] ?? null;
    const runtimeDevice = runtimeAwareDevice(staticRow.device, metrics);
    const monitoringState =
      metrics?.operational_status === 'unmonitored' ? 'unmonitored' : staticRow.baseMonitoringState;
    const readouts = resolveDeviceOperationalReadouts(runtimeDevice, metrics, monitoringState);
    const statusState = metrics
      ? resolveDeviceVisualState(runtimeDevice, metrics, monitoringState)
      : resolveDeviceOperationalStatusState(runtimeDevice, monitoringState);
    const prev = previousRowsById?.get(staticRow.id);

    if (
      prev &&
      rowSourceStaticMap.get(prev) === staticRow &&
      prev.statusState.dotStatus === statusState.dotStatus &&
      prev.statusState.label === statusState.label &&
      prev.statusState.labelClass === statusState.labelClass &&
      prev.uptimeSecs === readouts.uptimeSecs &&
      prev.device.status === runtimeDevice.status
    ) {
      return prev;
    }

    const row: RuntimeDeviceRow = {
      id: staticRow.id,
      device: runtimeDevice,
      displayName: staticRow.displayName,
      hostname: staticRow.hostname,
      ip: staticRow.ip,
      sysName: staticRow.sysName,
      deviceType: staticRow.deviceType,
      vendor: staticRow.vendor,
      areaIds: staticRow.areaIds,
      modelLabel: staticRow.modelLabel,
      searchText: staticRow.searchText,
      statusSortLabel: statusState.label.toLowerCase(),
      areaSortName: staticRow.areaSortName,
      statusState,
      uptimeSecs: readouts.uptimeSecs,
      uptimeLabel: readouts.uptimeSecs === null ? null : formatUptime(readouts.uptimeSecs),
      osVersion: staticRow.osVersion,
    };
    rowSourceStaticMap.set(row, staticRow);
    return row;
  });
}

/** Builds runtime device rows for the operations dashboard. */
export function buildRuntimeDeviceRows({
  devices,
  snapshot,
  areaMap,
}: {
  devices: Device[];
  snapshot: SnapshotPayload | null;
  areaMap?: ReadonlyMap<string, Area>;
}): RuntimeDeviceRow[] {
  const staticRows = buildStaticDeviceRows(devices, areaMap);
  return applyRuntimeOverlayToDeviceRows(staticRows, snapshot);
}
