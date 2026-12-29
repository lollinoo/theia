/**
 * Defines edge builder behavior for the topology canvas.
 * Documents how canonical topology data is projected into the interactive view layer.
 */
import type { Device, Link } from '../../types/api';
import type { AlertDTO, AlertStatus } from '../../types/metrics';
import type { DeviceNode } from '../DeviceCard';
import type { LinkEdgeType } from '../LinkEdge';
import { buildLinkTelemetryBadges, type LinkEdgeData } from '../linkSemantics';
import { type HandleSide } from './canvasHelpers';

function normalizeLinkValue(value: string): string {
  return value.trim().toLowerCase();
}

function extractPhysicalInterfaceAnchor(name: string): string {
  const normalized = normalizeLinkValue(name);
  if (!normalized) return '';

  const virtualHints = [
    'vlan',
    'vrf',
    'vpn',
    'bridge',
    'br-',
    'bond',
    'loopback',
    'lo',
    'gre',
    'eoip',
    'wg',
    'wireguard',
    'pppoe',
    'ppp',
    'sstp',
    'ovpn',
    'l2tp',
    'vxlan',
    'veth',
    'tap',
    'tun',
  ];
  if (virtualHints.some((hint) => normalized.includes(hint))) {
    return '';
  }

  const physicalPatterns = [
    'ether',
    'eth',
    'sfp-sfpplus',
    'sfp',
    'qsfp',
    'ens',
    'eno',
    'enp',
    'gigabitethernet',
    'tengigabitethernet',
    'fastethernet',
    'ge-',
    'xe-',
    'et-',
  ];
  for (const pattern of physicalPatterns) {
    const idx = normalized.indexOf(pattern);
    if (idx < 0) continue;
    let anchor = normalized.slice(idx);
    const stop = anchor.search(/[^a-z0-9\-/]/);
    if (stop >= 0) anchor = anchor.slice(0, stop);
    anchor = anchor.replace(/^[-/\s]+|[-/\s]+$/g, '');
    if (/\d/.test(anchor)) return anchor;
  }

  if (/^(gi|te|fo|port)/.test(normalized) && /\d/.test(normalized)) {
    return normalized;
  }

  return '';
}

function isCompletePhysicalLink(link: Link): boolean {
  return (
    extractPhysicalInterfaceAnchor(link.source_if_name) !== '' &&
    extractPhysicalInterfaceAnchor(link.target_if_name) !== ''
  );
}

interface LinkVisibilityMeta {
  link: Link;
  isCompletePhysical: boolean;
  score: number;
  pairKey: string;
  groupKey: string;
}

function buildPairKey(sourceDeviceId: string, targetDeviceId: string): string {
  return sourceDeviceId <= targetDeviceId
    ? `${sourceDeviceId}-${targetDeviceId}`
    : `${targetDeviceId}-${sourceDeviceId}`;
}

function computeLinkVisibilityMeta(link: Link): LinkVisibilityMeta {
  const pairKey = buildPairKey(link.source_device_id, link.target_device_id);
  const sourceAnchor = extractPhysicalInterfaceAnchor(link.source_if_name);
  const targetAnchor = extractPhysicalInterfaceAnchor(link.target_if_name);
  const isCompletePhysical = sourceAnchor !== '' && targetAnchor !== '';

  let score = 0;
  if (link.discovery_protocol === 'lldp') score += 100;
  if (sourceAnchor) score += 50;
  if (targetAnchor) score += 40;
  if (link.source_if_name) score += 20;
  if (link.target_if_name) score += 20;

  let groupKey: string;
  if (sourceAnchor && targetAnchor) {
    const orderedAnchors =
      sourceAnchor <= targetAnchor
        ? `${sourceAnchor}|${targetAnchor}`
        : `${targetAnchor}|${sourceAnchor}`;
    groupKey = `${pairKey}|phy|${orderedAnchors}`;
  } else if (sourceAnchor) {
    groupKey = `${pairKey}|phy|${sourceAnchor}`;
  } else if (targetAnchor) {
    groupKey = `${pairKey}|phy|${targetAnchor}`;
  } else {
    const leftRaw = `${link.source_device_id}:${normalizeLinkValue(link.source_if_name)}`;
    const rightRaw = `${link.target_device_id}:${normalizeLinkValue(link.target_if_name)}`;
    groupKey = `${pairKey}|raw|${leftRaw <= rightRaw ? `${leftRaw}|${rightRaw}` : `${rightRaw}|${leftRaw}`}`;
  }

  return { link, isCompletePhysical, score, pairKey, groupKey };
}

/** Prefers visible links for the topology canvas. */
export function preferVisibleLinks(links: Link[]): Link[] {
  const bestByGroup = new Map<string, LinkVisibilityMeta>();

  for (const link of links) {
    const meta = computeLinkVisibilityMeta(link);
    const existing = bestByGroup.get(meta.groupKey);
    if (!existing || meta.score > existing.score) {
      bestByGroup.set(meta.groupKey, meta);
    }
  }

  const completePhysicalByPair = new Map<string, LinkVisibilityMeta>();
  for (const meta of bestByGroup.values()) {
    if (!meta.isCompletePhysical) continue;
    const existing = completePhysicalByPair.get(meta.pairKey);
    if (!existing || meta.score > existing.score) {
      completePhysicalByPair.set(meta.pairKey, meta);
    }
  }

  const visible: Link[] = [];
  for (const meta of bestByGroup.values()) {
    const preferredPairLink = completePhysicalByPair.get(meta.pairKey);
    if (
      preferredPairLink &&
      preferredPairLink.link.id !== meta.link.id &&
      !meta.isCompletePhysical
    ) {
      continue;
    }
    visible.push(meta.link);
  }

  return visible;
}

/** Builds edge data for the topology canvas. */
export function buildEdgeData(
  link: Link,
  devicesByID: Map<string, Device>,
  existingData?: LinkEdgeData,
  onContextMenu?: (event: MouseEvent | React.MouseEvent<SVGPathElement>, edgeID: string) => void,
  onSelfLinkClick?: (link: Link) => void,
): LinkEdgeData {
  const sourceDevice = devicesByID.get(link.source_device_id);
  const targetDevice = devicesByID.get(link.target_device_id);

  // Use enriched interface data from the link response directly instead of
  // looking up device.interfaces (avoids per-device /interfaces API calls).
  const sourceSpeed = link.source_if_speed > 0 ? link.source_if_speed : 0;
  const targetSpeed = link.target_if_speed > 0 ? link.target_if_speed : 0;
  const sourceIfOperStatus = link.source_if_oper_status || undefined;
  const targetIfOperStatus = link.target_if_oper_status || undefined;

  // Detect virtual link: one side is a virtual device
  const sourceIsVirtual = sourceDevice?.device_type === 'virtual';
  const targetIsVirtual = targetDevice?.device_type === 'virtual';
  const isVirtualLink = sourceIsVirtual || targetIsVirtual;
  const inertVirtualLink =
    (sourceIsVirtual && !sourceDevice?.ip) || (targetIsVirtual && !targetDevice?.ip);

  // For virtual links, use only the real device's interface speed (D-10)
  // Virtual devices have no interfaces, so their speed is always 0
  const telemetryBadges = buildLinkTelemetryBadges({
    sourceSpeed,
    targetSpeed,
    isVirtualLink,
    sourceIsVirtual: !!sourceIsVirtual,
  });

  if (isVirtualLink) {
    const suppressSourceDeviceState = inertVirtualLink && sourceIsVirtual;
    const suppressTargetDeviceState = inertVirtualLink && targetIsVirtual;

    return {
      link,
      ...telemetryBadges,
      inertVirtualLink,
      sourceIsVirtual: !!sourceIsVirtual,
      targetIsVirtual: !!targetIsVirtual,
      onContextMenu,
      onSelfLinkClick: onSelfLinkClick ?? existingData?.onSelfLinkClick,
      route: existingData?.route,
      routeEditable: existingData?.routeEditable,
      routeEditToken: existingData?.routeEditToken,
      onRouteCommit: existingData?.onRouteCommit,
      metrics: existingData?.metrics,
      throughputLabel: existingData?.throughputLabel,
      utilization: existingData?.utilization,
      alertStatus: existingData?.alertStatus ?? 'normal',
      sourceIfStatus: sourceIsVirtual ? undefined : sourceIfOperStatus,
      targetIfStatus: targetIsVirtual ? undefined : targetIfOperStatus,
      sourceDeviceStatus: suppressSourceDeviceState
        ? undefined
        : (existingData?.sourceDeviceStatus ?? sourceDevice?.status),
      targetDeviceStatus: suppressTargetDeviceState
        ? undefined
        : (existingData?.targetDeviceStatus ?? targetDevice?.status),
      sourceDeviceAlertStatus: suppressSourceDeviceState
        ? undefined
        : existingData?.sourceDeviceAlertStatus,
      targetDeviceAlertStatus: suppressTargetDeviceState
        ? undefined
        : existingData?.targetDeviceAlertStatus,
      sourceDeviceHealth: suppressSourceDeviceState ? undefined : existingData?.sourceDeviceHealth,
      targetDeviceHealth: suppressTargetDeviceState ? undefined : existingData?.targetDeviceHealth,
      sourceDevicePrimaryHealth: suppressSourceDeviceState
        ? undefined
        : existingData?.sourceDevicePrimaryHealth,
      targetDevicePrimaryHealth: suppressTargetDeviceState
        ? undefined
        : existingData?.targetDevicePrimaryHealth,
      sourceDeviceReachability: suppressSourceDeviceState
        ? undefined
        : existingData?.sourceDeviceReachability,
      targetDeviceReachability: suppressTargetDeviceState
        ? undefined
        : existingData?.targetDeviceReachability,
      sourceDeviceNetworkReachable: suppressSourceDeviceState
        ? undefined
        : existingData?.sourceDeviceNetworkReachable,
      targetDeviceNetworkReachable: suppressTargetDeviceState
        ? undefined
        : existingData?.targetDeviceNetworkReachable,
      sourceDeviceSnmpReachable: suppressSourceDeviceState
        ? undefined
        : existingData?.sourceDeviceSnmpReachable,
      targetDeviceSnmpReachable: suppressTargetDeviceState
        ? undefined
        : existingData?.targetDeviceSnmpReachable,
    };
  }

  return {
    link,
    ...telemetryBadges,
    sourceIsVirtual: false,
    targetIsVirtual: false,
    onContextMenu,
    onSelfLinkClick: onSelfLinkClick ?? existingData?.onSelfLinkClick,
    route: existingData?.route,
    routeEditable: existingData?.routeEditable,
    routeEditToken: existingData?.routeEditToken,
    onRouteCommit: existingData?.onRouteCommit,
    metrics: existingData?.metrics,
    throughputLabel: existingData?.throughputLabel,
    utilization: existingData?.utilization,
    alertStatus: existingData?.alertStatus ?? 'normal',
    sourceIfStatus: sourceIfOperStatus,
    targetIfStatus: targetIfOperStatus,
    sourceDeviceStatus: existingData?.sourceDeviceStatus ?? sourceDevice?.status,
    targetDeviceStatus: existingData?.targetDeviceStatus ?? targetDevice?.status,
    sourceDeviceAlertStatus: existingData?.sourceDeviceAlertStatus,
    targetDeviceAlertStatus: existingData?.targetDeviceAlertStatus,
    sourceDeviceHealth: existingData?.sourceDeviceHealth,
    targetDeviceHealth: existingData?.targetDeviceHealth,
    sourceDevicePrimaryHealth: existingData?.sourceDevicePrimaryHealth,
    targetDevicePrimaryHealth: existingData?.targetDevicePrimaryHealth,
    sourceDeviceReachability: existingData?.sourceDeviceReachability,
    targetDeviceReachability: existingData?.targetDeviceReachability,
    sourceDeviceNetworkReachable: existingData?.sourceDeviceNetworkReachable,
    targetDeviceNetworkReachable: existingData?.targetDeviceNetworkReachable,
    sourceDeviceSnmpReachable: existingData?.sourceDeviceSnmpReachable,
    targetDeviceSnmpReachable: existingData?.targetDeviceSnmpReachable,
  };
}

/** Returns handle side for the topology canvas. */
export function getHandleSide(
  sourcePosition: { x: number; y: number },
  targetPosition: { x: number; y: number },
  isSelfLoop = false,
): { sourceHandle: HandleSide; targetHandle: HandleSide } {
  if (isSelfLoop) {
    return { sourceHandle: 'right', targetHandle: 'left' };
  }

  const dx = targetPosition.x - sourcePosition.x;
  const dy = targetPosition.y - sourcePosition.y;

  if (Math.abs(dx) >= Math.abs(dy)) {
    return dx >= 0
      ? { sourceHandle: 'right', targetHandle: 'left' }
      : { sourceHandle: 'left', targetHandle: 'right' };
  }

  return dy >= 0
    ? { sourceHandle: 'bottom', targetHandle: 'top' }
    : { sourceHandle: 'top', targetHandle: 'bottom' };
}

/** Builds topology edges for the topology canvas. */
export function buildTopologyEdges(
  links: Link[],
  devicesByID: Map<string, Device>,
  nodes: DeviceNode[],
  existingEdgeDataByID?: Map<string, LinkEdgeData>,
  onContextMenu?: (event: MouseEvent | React.MouseEvent<SVGPathElement>, edgeID: string) => void,
  alerts?: AlertDTO[],
  onSelfLinkClick?: (link: Link) => void,
  options?: { linksAlreadyFiltered?: boolean },
): LinkEdgeType[] {
  const nodesById = new Map<string, DeviceNode>(nodes.map((node) => [node.id, node]));
  const seenPhysicalLinks = new Set<string>();
  const visibleLinks = options?.linksAlreadyFiltered ? links : preferVisibleLinks(links);
  const linkAlertsByDevice = alerts !== undefined ? buildLinkAlertsByDeviceMap(alerts) : null;

  const candidateEdges = visibleLinks
    .filter((link) => {
      if (!nodesById.has(link.source_device_id) || !nodesById.has(link.target_device_id)) {
        return false;
      }

      // Deduplicate only the same physical cable discovered from opposite ends.
      // Distinct parallel uplinks between the same device pair must remain visible.
      const normalizedEndpoints = [
        `${link.source_device_id}:${link.source_if_name}`,
        `${link.target_device_id}:${link.target_if_name}`,
      ].sort();
      const physicalKey = normalizedEndpoints.join('-');
      if (seenPhysicalLinks.has(physicalKey)) {
        return false;
      }
      seenPhysicalLinks.add(physicalKey);
      return true;
    })
    .map((link) => {
      const sourceNode = nodesById.get(link.source_device_id)!;
      const targetNode = nodesById.get(link.target_device_id)!;
      const { sourceHandle, targetHandle } = getHandleSide(
        sourceNode.position,
        targetNode.position,
        link.source_device_id === link.target_device_id,
      );

      const existingData = existingEdgeDataByID?.get(link.id);
      const data = buildEdgeData(link, devicesByID, existingData, onContextMenu, onSelfLinkClick);
      data.alertStatus =
        linkAlertsByDevice !== null
          ? alertStatusForLinkIndexed(link, linkAlertsByDevice)
          : (existingData?.alertStatus ?? 'normal');

      return {
        id: link.id,
        source: link.source_device_id,
        target: link.target_device_id,
        sourceHandle,
        targetHandle,
        type: 'link',
        selectable: true,
        data,
      };
    });

  const candidateEdgesByPair = new Map<string, LinkEdgeType[]>();
  for (const edge of candidateEdges) {
    const pairKey = buildPairKey(edge.source, edge.target);
    const pairEdges = candidateEdgesByPair.get(pairKey) ?? [];
    pairEdges.push(edge);
    candidateEdgesByPair.set(pairKey, pairEdges);
  }

  const filteredEdges: LinkEdgeType[] = [];
  for (const pairEdges of candidateEdgesByPair.values()) {
    const richFlags = pairEdges.map((edge) => {
      const link = edge.data?.link;
      return !link || isCompletePhysicalLink(link) || Boolean(edge.data?.bandwidthLabel);
    });
    const hasRichPhysicalEdge = pairEdges.some(
      (edge, index) => Boolean(edge.data?.link) && richFlags[index],
    );

    const survivingEdges = hasRichPhysicalEdge
      ? pairEdges.filter((_, index) => richFlags[index])
      : pairEdges;

    const indexedEdges =
      survivingEdges[0]?.source === survivingEdges[0]?.target
        ? [...survivingEdges].sort((left, right) => left.id.localeCompare(right.id))
        : survivingEdges;

    indexedEdges.forEach((edge, parallelIndex) => {
      filteredEdges.push({
        ...edge,
        data: {
          ...edge.data!,
          parallelIndex,
        },
      });
    });
  }

  return filteredEdges;
}

/** Pre-lowercased firing link alert indexed by device ID. */
export interface IndexedLinkAlert {
  severity: AlertDTO['severity'];
  lowerSummary: string;
}

/** Indexes firing link alerts by device ID once so edge updates run in O(E + A). */
export function buildLinkAlertsByDeviceMap(alerts: AlertDTO[]): Map<string, IndexedLinkAlert[]> {
  const alertsByDevice = new Map<string, IndexedLinkAlert[]>();
  for (let index = 0; index < alerts.length; index += 1) {
    const alert = alerts[index];
    if (
      alert.state !== 'firing' ||
      (alert.alert_name !== 'LinkDown' && alert.alert_name !== 'HighLinkUtilization')
    ) {
      continue;
    }
    const entry: IndexedLinkAlert = {
      severity: alert.severity,
      lowerSummary: alert.summary.toLowerCase(),
    };
    const existing = alertsByDevice.get(alert.device_id);
    if (existing) {
      existing.push(entry);
    } else {
      alertsByDevice.set(alert.device_id, [entry]);
    }
  }
  return alertsByDevice;
}

/** Resolves alert status for one link against a pre-indexed link alert map. */
export function alertStatusForLinkIndexed(
  link: Link,
  linkAlertsByDevice: ReadonlyMap<string, IndexedLinkAlert[]>,
): AlertStatus {
  const sourceAlerts = linkAlertsByDevice.get(link.source_device_id);
  const targetAlerts =
    link.target_device_id === link.source_device_id
      ? undefined
      : linkAlertsByDevice.get(link.target_device_id);
  if (!sourceAlerts && !targetAlerts) {
    return 'normal';
  }

  const sourceIfName = (link.source_if_name ?? '').toLowerCase();
  const targetIfName = (link.target_if_name ?? '').toLowerCase();
  const matchAny = !sourceIfName && !targetIfName;

  let status: AlertStatus = 'normal';
  const inspectAlerts = (entries: IndexedLinkAlert[] | undefined): boolean => {
    if (!entries) {
      return false;
    }
    for (let index = 0; index < entries.length; index += 1) {
      const entry = entries[index];
      const matches =
        matchAny ||
        (sourceIfName !== '' && entry.lowerSummary.includes(sourceIfName)) ||
        (targetIfName !== '' && entry.lowerSummary.includes(targetIfName));
      if (!matches) {
        continue;
      }
      if (entry.severity === 'critical') {
        status = 'down';
        return true;
      }
      if (entry.severity === 'warning') {
        status = 'degraded';
      }
    }
    return false;
  };

  if (inspectAlerts(sourceAlerts) || inspectAlerts(targetAlerts)) {
    return 'down';
  }
  return status;
}

/** Alert status for link state in the topology canvas. */
export function alertStatusForLink(link: Link, alerts: AlertDTO[]): AlertStatus {
  const sourceIfName = (link.source_if_name ?? '').toLowerCase();
  const targetIfName = (link.target_if_name ?? '').toLowerCase();
  const matchAny = !sourceIfName && !targetIfName;
  let status: AlertStatus = 'normal';

  for (let index = 0; index < alerts.length; index += 1) {
    const alert = alerts[index];
    if (
      (alert.device_id !== link.source_device_id && alert.device_id !== link.target_device_id) ||
      alert.state !== 'firing' ||
      (alert.alert_name !== 'LinkDown' && alert.alert_name !== 'HighLinkUtilization')
    ) {
      continue;
    }
    const summary = alert.summary.toLowerCase();
    const matches =
      matchAny ||
      (sourceIfName !== '' && summary.includes(sourceIfName)) ||
      (targetIfName !== '' && summary.includes(targetIfName));
    if (!matches) {
      continue;
    }
    if (alert.severity === 'critical') {
      return 'down';
    }
    if (alert.severity === 'warning') {
      status = 'degraded';
    }
  }

  return status;
}
