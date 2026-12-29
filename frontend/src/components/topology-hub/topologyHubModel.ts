/**
 * Defines topology hub model behavior for the topology hub.
 * Keeps saved-map and area workflows separate from the live canvas surface.
 */
import type { Area, CanvasMap, Device, Link } from '../../types/api';
import type { SnapshotPayload } from '../../types/metrics';
import {
  type DeviceVisualStatus,
  resolveDeviceMonitoringState,
  resolveDeviceOperationalStatusState,
  resolveDeviceVisualState,
} from '../deviceVisualState';

/** Describes the topology hub aggregate contract used by the topology hub. */
export interface TopologyHubAggregate {
  totalDevices: number;
  activeLinks: number;
  degradedDevices: number;
  healthPercentage: number;
}

/** Describes the topology hub area model contract used by the topology hub. */
export interface TopologyHubAreaModel {
  area: Area;
  deviceCount: number;
  activeLinkCount: number;
  degradedDeviceCount: number;
  degradedLinkCount: number;
  healthPercentage: number;
  healthLabel: 'Healthy' | 'Needs attention';
}

/** Describes the topology hub model contract used by the topology hub. */
export interface TopologyHubModel {
  aggregate: TopologyHubAggregate;
  areas: TopologyHubAreaModel[];
  attentionDevices: Device[];
  unassignedDevices: Device[];
  maps: CanvasMap[];
}

/** Describes the build topology hub model input contract used by the topology hub. */
export interface BuildTopologyHubModelInput {
  devices: Device[];
  areas: Area[];
  links: Link[];
  snapshot: SnapshotPayload | null;
  maps: CanvasMap[];
}

const attentionVisualStatuses = new Set<DeviceVisualStatus>([
  'critical',
  'degraded',
  'down',
  'probing',
  'unknown',
]);

function isDeviceDegraded(device: Device, snapshot: SnapshotPayload | null): boolean {
  const runtimeDevice = snapshot?.devices?.[device.id];
  const monitoringState = resolveDeviceMonitoringState(device);
  const visualState = runtimeDevice
    ? resolveDeviceVisualState(device, runtimeDevice, monitoringState)
    : resolveDeviceOperationalStatusState(device, monitoringState);

  return attentionVisualStatuses.has(visualState.dotStatus);
}

function healthPercentage(deviceCount: number, degradedDeviceCount: number): number {
  if (deviceCount === 0) {
    return 100;
  }

  return Math.round(((deviceCount - degradedDeviceCount) / deviceCount) * 100);
}

function isKnownInterfaceDegraded(status: string | undefined): boolean {
  const normalized = status?.trim().toLowerCase();
  return Boolean(normalized && normalized !== 'unknown' && normalized !== 'up');
}

function isLinkDegraded(link: Link, snapshot: SnapshotPayload | null): boolean {
  const runtimeLink = snapshot?.links?.[link.id];
  return (
    runtimeLink?.metrics_status === 'partial' ||
    runtimeLink?.metrics_status === 'unavailable' ||
    isKnownInterfaceDegraded(link.source_if_oper_status) ||
    isKnownInterfaceDegraded(link.target_if_oper_status)
  );
}

/** Builds topology hub model for the topology hub in O(D + L + A) time. */
export function buildTopologyHubModel({
  devices,
  areas,
  links,
  snapshot,
  maps,
}: BuildTopologyHubModelInput): TopologyHubModel {
  const degradedDevices: Device[] = [];
  const unassignedDevices: Device[] = [];
  const devicesByAreaId = new Map<string, Device[]>();
  const degradedCountByAreaId = new Map<string, number>();
  const areaIdsByDeviceId = new Map<string, string[]>();

  for (const device of devices) {
    const degraded = isDeviceDegraded(device, snapshot);
    if (degraded) {
      degradedDevices.push(device);
    }

    const rawAreaIds = device.area_ids;
    if (!rawAreaIds || rawAreaIds.length === 0) {
      unassignedDevices.push(device);
      continue;
    }

    const uniqueAreaIds = rawAreaIds.length === 1 ? rawAreaIds : Array.from(new Set(rawAreaIds));
    areaIdsByDeviceId.set(device.id, uniqueAreaIds);

    for (const areaId of uniqueAreaIds) {
      const areaDevices = devicesByAreaId.get(areaId);
      if (areaDevices) {
        areaDevices.push(device);
      } else {
        devicesByAreaId.set(areaId, [device]);
      }

      if (degraded) {
        degradedCountByAreaId.set(areaId, (degradedCountByAreaId.get(areaId) ?? 0) + 1);
      }
    }
  }

  const activeLinkCountByAreaId = new Map<string, number>();
  const degradedLinkCountByAreaId = new Map<string, number>();

  for (const link of links) {
    const sourceAreas = areaIdsByDeviceId.get(link.source_device_id);
    const targetAreas = areaIdsByDeviceId.get(link.target_device_id);
    if (!sourceAreas && !targetAreas) {
      continue;
    }

    const touchedAreas = new Set<string>();
    if (sourceAreas) {
      for (const areaId of sourceAreas) {
        touchedAreas.add(areaId);
      }
    }
    if (targetAreas) {
      for (const areaId of targetAreas) {
        touchedAreas.add(areaId);
      }
    }

    const degraded = isLinkDegraded(link, snapshot);
    for (const areaId of touchedAreas) {
      activeLinkCountByAreaId.set(areaId, (activeLinkCountByAreaId.get(areaId) ?? 0) + 1);
      if (degraded) {
        degradedLinkCountByAreaId.set(areaId, (degradedLinkCountByAreaId.get(areaId) ?? 0) + 1);
      }
    }
  }

  const areaModels = areas.map((area) => {
    const areaDevices = devicesByAreaId.get(area.id);
    const actualDeviceCount = areaDevices?.length ?? 0;
    const deviceCount = area.device_count;
    const degradedDeviceCount = degradedCountByAreaId.get(area.id) ?? 0;
    const activeLinkCount = activeLinkCountByAreaId.get(area.id) ?? 0;
    const degradedLinkCount = degradedLinkCountByAreaId.get(area.id) ?? 0;
    const healthLabel: TopologyHubAreaModel['healthLabel'] =
      degradedDeviceCount > 0 || degradedLinkCount > 0 ? 'Needs attention' : 'Healthy';

    const effectiveDeviceCount = Math.max(deviceCount, actualDeviceCount);

    return {
      area,
      deviceCount,
      activeLinkCount,
      degradedDeviceCount,
      degradedLinkCount,
      healthPercentage: healthPercentage(effectiveDeviceCount, degradedDeviceCount),
      healthLabel,
    };
  });

  return {
    aggregate: {
      totalDevices: devices.length,
      activeLinks: links.length,
      degradedDevices: degradedDevices.length,
      healthPercentage: healthPercentage(devices.length, degradedDevices.length),
    },
    areas: areaModels,
    attentionDevices: degradedDevices,
    unassignedDevices,
    maps,
  };
}
