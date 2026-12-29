/**
 * Defines topology composition cache behavior for the topology canvas.
 * Documents how canonical topology data is projected into the interactive view layer.
 */
import type { SnapGrid } from '@xyflow/react';

import type { Device, Link, LinkRouteMap } from '../../types/api';
import type { AlertDTO, PrometheusStatusPayload, SnapshotPayload } from '../../types/metrics';
import {
  type ComposeCanvasTopologyInput,
  type ComposeCanvasTopologyResult,
  composeCanvasTopology,
} from './topologyComposer';

type PositionMap = Map<string, { x: number; y: number; pinned?: boolean }>;
type ComputedPositionMap = Map<string, { x: number; y: number }>;

/** Describes the canvas topology composition cache key contract used by the topology canvas. */
export interface CanvasTopologyCompositionCacheKey {
  signature: string;
  runtimeIdentity?: string | null;
  runtimeVersion?: number | null;
  runtimeSnapshot?: SnapshotPayload | null;
  runtimeSnapshotAuthoritative?: boolean;
  openDeviceMenu: unknown;
  openEdgeMenu: unknown;
  openSelfLinkDetails?: unknown;
  onLinkRouteCommit?: unknown;
}

/** Describes the build canvas topology composition cache key input contract used by the topology canvas. */
export interface BuildCanvasTopologyCompositionCacheKeyInput {
  mapKey: string;
  topologySignature: string;
  topologyVersion?: string;
  topologyEtag?: string | null;
  schemaVersion?: number;
  devices: Device[];
  links: Link[];
  linkRoutes?: LinkRouteMap;
  savedPositions: PositionMap;
  computedPositions: ComputedPositionMap;
  currentPositions: PositionMap;
  explicitPositions: Map<string, { x: number; y: number }>;
  editMode: boolean;
  snapGrid: SnapGrid | null;
  placementDeviceIds: Set<string>;
  runtimeIdentity?: string;
  runtimeVersion?: number;
  runtimeSnapshot?: SnapshotPayload | null;
  runtimeSnapshotAuthoritative?: boolean;
  alerts: AlertDTO[];
  prometheusStatus: PrometheusStatusPayload | null;
  openDeviceMenu: unknown;
  openEdgeMenu: unknown;
  openSelfLinkDetails?: unknown;
  onLinkRouteCommit?: unknown;
}

/** Describes the canvas topology composer contract used by the topology canvas. */
export type CanvasTopologyComposer = (
  input: ComposeCanvasTopologyInput,
) => ComposeCanvasTopologyResult;

interface CanvasTopologyCompositionCache {
  compose: (
    input: ComposeCanvasTopologyInput,
    key: CanvasTopologyCompositionCacheKey,
  ) => ComposeCanvasTopologyResult;
  clear: () => void;
}

interface SortedStringCacheEntry {
  size: number;
  values: string[];
}

interface AlertSignatureSnapshot {
  device_id: string;
  severity: AlertDTO['severity'];
  alert_name: string;
  state: AlertDTO['state'];
  summary: string;
}

interface AlertSignatureCacheEntry {
  entries: AlertSignatureSnapshot[];
  sortedSignatures: string[];
}

const sortedMapKeysCache = new WeakMap<object, SortedStringCacheEntry>();
const sortedSetValuesCache = new WeakMap<object, SortedStringCacheEntry>();
const sortedAlertSignaturesCache = new WeakMap<AlertDTO[], AlertSignatureCacheEntry>();

function compareCodeUnit(left: string, right: string): number {
  return left < right ? -1 : left > right ? 1 : 0;
}

// sortedRecordEntries makes object-like tag metadata stable for cache signatures.
function sortedRecordEntries(record: Record<string, string> | undefined): string[][] {
  const entries = Object.entries(record ?? {});
  if (entries.length > 1) {
    entries.sort(([left], [right]) => compareCodeUnit(left, right));
  }
  return entries;
}

// devicePresentationSignature captures static device fields that affect rendered nodes.
function devicePresentationSignature(devices: Device[]): unknown[] {
  return devices
    .map((device) => ({
      id: device.id,
      hostname: device.hostname,
      ip: device.ip,
      notes: device.notes ?? null,
      device_type: device.device_type,
      poll_class: device.poll_class,
      poll_interval_override: device.poll_interval_override,
      polling_enabled: device.polling_enabled,
      status: device.status,
      sys_name: device.sys_name,
      sys_descr: device.sys_descr,
      hardware_model: device.hardware_model,
      os_version: device.os_version ?? null,
      vendor: device.vendor,
      managed: device.managed,
      tags: sortedRecordEntries(device.tags),
      interfaces: device.interfaces.map((iface) => ({
        id: iface.id,
        if_index: iface.if_index,
        if_name: iface.if_name,
        if_descr: iface.if_descr,
        speed: iface.speed,
        admin_status: iface.admin_status,
        oper_status: iface.oper_status,
      })),
      area_ids: device.area_ids,
      backup_supported: device.backup_supported,
      metrics_source: device.metrics_source,
      prometheus_label_name: device.prometheus_label_name,
      prometheus_label_value: device.prometheus_label_value,
      topology_discovery_mode: device.topology_discovery_mode ?? null,
      effective_topology_discovery_mode: device.effective_topology_discovery_mode ?? null,
      topology_bootstrap_state: device.topology_bootstrap_state ?? null,
      last_topology_discovery_at: device.last_topology_discovery_at ?? null,
      last_topology_discovery_result: device.last_topology_discovery_result ?? null,
      map_visual_color: device.map_visual_color ?? null,
    }))
    .sort((left, right) => compareCodeUnit(left.id, right.id));
}

// linkPresentationSignature captures static link fields that affect rendered edges.
function linkPresentationSignature(links: Link[]): unknown[] {
  return links
    .map((link) => ({
      id: link.id,
      source_device_id: link.source_device_id,
      source_if_name: link.source_if_name,
      target_device_id: link.target_device_id,
      target_if_name: link.target_if_name,
      discovery_protocol: link.discovery_protocol,
      source_if_speed: link.source_if_speed,
      source_if_oper_status: link.source_if_oper_status,
      target_if_speed: link.target_if_speed,
      target_if_oper_status: link.target_if_oper_status,
    }))
    .sort((left, right) => compareCodeUnit(left.id, right.id));
}

// linkRoutePresentationSignature captures ordered waypoint coordinates by canonical link ID.
function linkRoutePresentationSignature(linkRoutes: LinkRouteMap | undefined): unknown[] {
  if (!linkRoutes) {
    return [];
  }
  const entries = Object.entries(linkRoutes);
  if (entries.length === 0) {
    return [];
  }
  const signatures = entries.map(([linkId, route]) => ({
    linkId,
    version: route.version,
    waypoints: route.waypoints.map((waypoint) => ({ x: waypoint.x, y: waypoint.y })),
  }));
  if (signatures.length > 1) {
    signatures.sort((left, right) => compareCodeUnit(left.linkId, right.linkId));
  }
  return signatures;
}

// encodeSignaturePart length-prefixes values so adjacent parts cannot collide.
function encodeSignaturePart(value: unknown): string {
  if (value === undefined) {
    return 'u:';
  }
  if (value === null) {
    return 'n:';
  }

  const encoded = String(value);
  return `${encoded.length}:${encoded}`;
}

// encodeSignatureParts encodes multiple signature values into one stable string.
function encodeSignatureParts(values: unknown[]): string {
  return values.map(encodeSignaturePart).join('');
}

// cachedSortedMapKeys avoids repeated sorting when a position map object is reused.
function cachedSortedMapKeys<T>(map: Map<string, T>): string[] {
  const cached = sortedMapKeysCache.get(map);
  if (
    cached !== undefined &&
    cached.size === map.size &&
    cached.values.every((deviceId) => map.has(deviceId))
  ) {
    return cached.values;
  }

  const values = Array.from(map.keys()).sort(compareCodeUnit);
  sortedMapKeysCache.set(map, { size: map.size, values });
  return values;
}

// cachedSortedSetValues avoids repeated sorting when a placement set object is reused.
function cachedSortedSetValues(values: Set<string>): string[] {
  const cached = sortedSetValuesCache.get(values);
  if (
    cached !== undefined &&
    cached.size === values.size &&
    cached.values.every((deviceId) => values.has(deviceId))
  ) {
    return cached.values;
  }

  const sortedValues = Array.from(values.values()).sort(compareCodeUnit);
  sortedSetValuesCache.set(values, { size: values.size, values: sortedValues });
  return sortedValues;
}

// positionMapSignature captures position and pinned state for cache invalidation.
function positionMapSignature(map: PositionMap | ComputedPositionMap): string {
  const parts = [`size:${map.size}`];
  for (const deviceId of cachedSortedMapKeys(map)) {
    const position = map.get(deviceId);
    if (position === undefined) {
      continue;
    }
    parts.push(
      encodeSignatureParts([
        deviceId,
        position.x,
        position.y,
        'pinned' in position ? position.pinned === true : false,
      ]),
    );
  }
  return parts.join('|');
}

// placementSignature captures which devices participate in layout placement.
function placementSignature(deviceIds: Set<string>): string {
  const parts = [`size:${deviceIds.size}`];
  for (const deviceId of cachedSortedSetValues(deviceIds)) {
    parts.push(encodeSignaturePart(deviceId));
  }
  return parts.join('|');
}

// encodeAlertSignature captures alert fields that affect canvas presentation.
function encodeAlertSignature(alert: AlertDTO): string {
  return encodeSignatureParts([
    alert.device_id,
    alert.severity,
    alert.alert_name,
    alert.state,
    alert.summary,
  ]);
}

// cachedSortedAlertSignatures keeps alert signature sorting cheap across repeated renders.
function cachedSortedAlertSignatures(alerts: AlertDTO[]): string[] {
  const cached = sortedAlertSignaturesCache.get(alerts);
  if (cached !== undefined && cached.entries.length === alerts.length) {
    let matches = true;
    for (let index = 0; index < alerts.length; index += 1) {
      const alert = alerts[index];
      const entry = cached.entries[index];
      if (
        entry.device_id !== alert.device_id ||
        entry.severity !== alert.severity ||
        entry.alert_name !== alert.alert_name ||
        entry.state !== alert.state ||
        entry.summary !== alert.summary
      ) {
        matches = false;
        break;
      }
    }
    if (matches) {
      return cached.sortedSignatures;
    }
  }

  const entries: AlertSignatureSnapshot[] = new Array(alerts.length);
  const sortedSignatures: string[] = new Array(alerts.length);
  for (let index = 0; index < alerts.length; index += 1) {
    const alert = alerts[index];
    entries[index] = {
      device_id: alert.device_id,
      severity: alert.severity,
      alert_name: alert.alert_name,
      state: alert.state,
      summary: alert.summary,
    };
    sortedSignatures[index] = encodeAlertSignature(alert);
  }
  if (sortedSignatures.length > 1) {
    sortedSignatures.sort(compareCodeUnit);
  }
  sortedAlertSignaturesCache.set(alerts, { entries, sortedSignatures });
  return sortedSignatures;
}

// alertSignature captures alert presentation inputs for cache invalidation.
function alertSignature(alerts: AlertDTO[]): string {
  const parts = [`size:${alerts.length}`];
  for (const alertSignatureValue of cachedSortedAlertSignatures(alerts)) {
    parts.push(alertSignatureValue);
  }
  return parts.join('|');
}

// prometheusStatusSignature captures Prometheus availability inputs for runtime presentation.
function prometheusStatusSignature(status: PrometheusStatusPayload | null): string {
  if (status === null) {
    return 'null';
  }

  return encodeSignatureParts([status.enabled ?? null, status.available, status.error ?? null]);
}

// normalizedRuntimeIdentity treats blank runtime identities as absent.
function normalizedRuntimeIdentity(
  input: BuildCanvasTopologyCompositionCacheKeyInput,
): string | null {
  if (input.runtimeIdentity !== undefined && input.runtimeIdentity !== '') {
    return input.runtimeIdentity;
  }
  return null;
}

// normalizedRuntimeVersion normalizes missing runtime versions for key comparison.
function normalizedRuntimeVersion(
  input: BuildCanvasTopologyCompositionCacheKeyInput,
): number | null {
  return input.runtimeVersion ?? null;
}

// runtimeSignature prefers backend runtime identifiers and falls back to snapshot identity.
function runtimeSignature(input: BuildCanvasTopologyCompositionCacheKeyInput): string {
  const runtimeIdentity = normalizedRuntimeIdentity(input);
  const runtimeVersion = normalizedRuntimeVersion(input);

  if (runtimeIdentity !== null || runtimeVersion !== null) {
    return encodeSignatureParts(['runtime', runtimeIdentity, runtimeVersion]);
  }

  return 'snapshot-ref';
}

// hasServerTopologyIdentifier reports whether backend topology identity can replace local signatures.
function hasServerTopologyIdentifier(input: BuildCanvasTopologyCompositionCacheKeyInput): boolean {
  return (
    (input.topologyEtag !== undefined &&
      input.topologyEtag !== null &&
      input.topologyEtag !== '') ||
    (input.topologyVersion !== undefined && input.topologyVersion !== '')
  );
}

// topologySignatureLayer chooses backend topology identity or local static topology signatures.
function topologySignatureLayer(input: BuildCanvasTopologyCompositionCacheKeyInput): unknown {
  if (hasServerTopologyIdentifier(input)) {
    return {
      etag: input.topologyEtag ?? null,
      version: input.topologyVersion ?? null,
      linkRoutes: linkRoutePresentationSignature(input.linkRoutes),
    };
  }

  return {
    signature: input.topologySignature,
    devices: devicePresentationSignature(input.devices),
    links: linkPresentationSignature(input.links),
    linkRoutes: linkRoutePresentationSignature(input.linkRoutes),
  };
}

// buildCanvasTopologyCompositionCacheKey builds the full cache identity for composed nodes and edges.
export function buildCanvasTopologyCompositionCacheKey(
  input: BuildCanvasTopologyCompositionCacheKeyInput,
): CanvasTopologyCompositionCacheKey {
  const runtimeIdentity = normalizedRuntimeIdentity(input);
  const runtimeVersion = normalizedRuntimeVersion(input);

  return {
    signature: JSON.stringify({
      mapKey: input.mapKey,
      schemaVersion: input.schemaVersion ?? null,
      topology: topologySignatureLayer(input),
      savedPositions: positionMapSignature(input.savedPositions),
      computedPositions: positionMapSignature(input.computedPositions),
      currentPositions: positionMapSignature(input.currentPositions),
      explicitPositions: positionMapSignature(input.explicitPositions),
      editMode: input.editMode,
      snapGrid: input.snapGrid ?? null,
      placementDeviceIds: placementSignature(input.placementDeviceIds),
      runtime: runtimeSignature(input),
      alerts: alertSignature(input.alerts),
      prometheusStatus: prometheusStatusSignature(input.prometheusStatus),
    }),
    runtimeIdentity,
    runtimeVersion,
    runtimeSnapshot: input.runtimeSnapshot ?? null,
    runtimeSnapshotAuthoritative: input.runtimeSnapshotAuthoritative,
    openDeviceMenu: input.openDeviceMenu,
    openEdgeMenu: input.openEdgeMenu,
    openSelfLinkDetails: input.openSelfLinkDetails,
    onLinkRouteCommit: input.onLinkRouteCommit,
  };
}

// cacheKeysEqual compares stable signatures plus callback/runtime identity references.
function cacheKeysEqual(
  previous: CanvasTopologyCompositionCacheKey,
  next: CanvasTopologyCompositionCacheKey,
): boolean {
  if (
    previous.signature !== next.signature ||
    previous.openDeviceMenu !== next.openDeviceMenu ||
    previous.openEdgeMenu !== next.openEdgeMenu ||
    previous.openSelfLinkDetails !== next.openSelfLinkDetails ||
    previous.onLinkRouteCommit !== next.onLinkRouteCommit ||
    previous.runtimeSnapshotAuthoritative !== next.runtimeSnapshotAuthoritative
  ) {
    return false;
  }

  if (
    previous.runtimeSnapshotAuthoritative === false &&
    previous.runtimeSnapshot !== next.runtimeSnapshot
  ) {
    return false;
  }

  if (previous.runtimeIdentity !== null || next.runtimeIdentity !== null) {
    return (
      previous.runtimeIdentity === next.runtimeIdentity &&
      previous.runtimeVersion === next.runtimeVersion
    );
  }
  if (previous.runtimeVersion !== null || next.runtimeVersion !== null) {
    return previous.runtimeVersion === next.runtimeVersion;
  }

  return previous.runtimeSnapshot === next.runtimeSnapshot;
}

// createCanvasTopologyCompositionCache memoizes the last composed topology result.
export function createCanvasTopologyCompositionCache(
  composer: CanvasTopologyComposer = composeCanvasTopology,
): CanvasTopologyCompositionCache {
  let previousKey: CanvasTopologyCompositionCacheKey | null = null;
  let previousResult: ComposeCanvasTopologyResult | null = null;

  return {
    compose(input, key) {
      if (previousKey !== null && previousResult !== null && cacheKeysEqual(previousKey, key)) {
        return previousResult;
      }

      const result = composer(input);
      previousKey = key;
      previousResult = result;
      return result;
    },
    clear() {
      previousKey = null;
      previousResult = null;
    },
  };
}
