/**
 * Defines canvas panels behavior for the topology canvas.
 * Documents how canonical topology data is projected into the interactive view layer.
 */
import { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react';

import {
  checkDeviceAddressReachability,
  type DeviceAddressPayload,
  type DeviceAddressReachabilityResult,
  fetchDevices,
  updateDevice,
} from '../../api/client';
import type { Area, Device, Link } from '../../types/api';
import type { AlertDTO } from '../../types/metrics';
import type { DeviceNode } from '../DeviceCard';
import type { DeviceAddressReachabilityPanelState } from '../DeviceDetailsPanel';
import {
  resolveDeviceMonitoringState,
  sanitizeDeviceMetricsForDisplay,
} from '../deviceVisualState';
import type { MonitoringAccess, MonitoringDrilldownInput } from '../monitoring/drilldown';
import { buildAlertsPanelModel } from './panelAdapters';
import type { RuntimeState } from './runtimeAdapters';

const LazyAddDevicePanel = lazy(() =>
  import('../AddDevicePanel').then((module) => ({ default: module.AddDevicePanel })),
);
const LazyAlertsPanel = lazy(() =>
  import('../AlertsPanel').then((module) => ({ default: module.AlertsPanel })),
);
const LazyBulkEditPanel = lazy(() =>
  import('../BulkEditPanel').then((module) => ({ default: module.BulkEditPanel })),
);
const LazyDeviceConfigPanel = lazy(() =>
  import('../DeviceConfigPanel').then((module) => ({ default: module.DeviceConfigPanel })),
);
const LazyDeviceDetailsPanel = lazy(() =>
  import('../DeviceDetailsPanel').then((module) => ({ default: module.DeviceDetailsPanel })),
);
const LazyDeviceInterfaceStatsPanelRoute = lazy(() =>
  import('./InterfaceStatsPanelRoutes').then((module) => ({
    default: module.DeviceInterfaceStatsPanelRoute,
  })),
);
const LazyLinkInterfaceStatsPanelRoute = lazy(() =>
  import('./InterfaceStatsPanelRoutes').then((module) => ({
    default: module.LinkInterfaceStatsPanelRoute,
  })),
);
const LazyLinkCreatePanel = lazy(() =>
  import('../LinkCreatePanel').then((module) => ({ default: module.LinkCreatePanel })),
);
const LazyLinkDetailsPanel = lazy(() =>
  import('../LinkDetailsPanel').then((module) => ({ default: module.LinkDetailsPanel })),
);

const emptyAlerts: AlertDTO[] = [];
const emptyAreas: Area[] = [];
const mutationOnlyPanelTypes = new Set(['addDevice', 'create-link', 'bulkEdit']);
const EMPTY_ADDRESS_REACHABILITY_STATE: DeviceAddressReachabilityPanelState = {
  results: [],
  loading: false,
  error: null,
};
const MAX_ADDRESS_REACHABILITY_CACHE_ENTRIES = 32;

const panelSuspenseFallback = <div className="p-4 text-sm text-on-bg-secondary">Loading...</div>;
const interfacesSuspenseFallback = (
  <div className="p-4 text-sm text-on-bg-secondary">Loading interface details...</div>
);

function sameAreaIds(first: string[] = [], second: string[] = []): boolean {
  if (first.length !== second.length) return false;
  const sortedFirst = [...first].sort();
  const sortedSecond = [...second].sort();
  return sortedFirst.every((value, index) => value === sortedSecond[index]);
}

function resolveVirtualSubtype(device: Device): string | undefined {
  return device.device_type === 'virtual' ? (device.tags?.virtual_subtype ?? 'generic') : undefined;
}

function buildPromotedAddressPayloads(device: Device, addressId: string): DeviceAddressPayload[] {
  return device.addresses.map((address) => {
    const promoted = address.id === addressId;
    return {
      address: address.address,
      label: address.label,
      role: promoted ? 'primary' : address.is_primary ? 'other' : address.role,
      is_primary: promoted,
      priority: promoted ? 0 : address.priority,
      probe_ports: address.probe_ports,
    };
  });
}

interface CanvasPanelsProps {
  panelContent: { type: string; data?: unknown } | null;
  setPanelContent: (content: { type: string; data?: unknown } | null) => void;
  alerts?: AlertDTO[];
  devices: Device[];
  topologyLinks: Link[];
  topologyAreas?: Area[];
  loadTopology: (silent?: boolean) => Promise<unknown>;
  requestNewNodePlacement: (deviceId: string) => Promise<void>;
  setDevices: React.Dispatch<React.SetStateAction<Device[]>>;
  setNodes: React.Dispatch<React.SetStateAction<DeviceNode[]>>;
  runtimeState: RuntimeState;
  mapId?: string | null;
  mapName?: string;
  editMode?: boolean;
  mutationBlocked?: boolean;
  onRemoveDeviceFromMap?: (deviceId: string) => void | Promise<void>;
  onSettingsChange?: () => void;
  onWinBoxAvailabilityChange?: (deviceId: string, hasWinboxProfile: boolean) => void;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
  monitoringAccess?: MonitoringAccess;
}

/** Renders the CanvasPanels component within the topology canvas. */
export function CanvasPanels({
  panelContent,
  setPanelContent,
  alerts = emptyAlerts,
  devices,
  topologyLinks,
  topologyAreas = emptyAreas,
  loadTopology,
  requestNewNodePlacement,
  setDevices,
  setNodes,
  runtimeState,
  mapId = null,
  mapName = 'Default',
  editMode = false,
  mutationBlocked = false,
  onRemoveDeviceFromMap,
  onSettingsChange,
  onWinBoxAvailabilityChange,
  onOpenMonitoring,
  monitoringAccess,
}: CanvasPanelsProps) {
  const [addressReachabilityByDevice, setAddressReachabilityByDevice] = useState<
    Map<string, DeviceAddressReachabilityPanelState>
  >(new Map());
  const addressReachabilityRequestRef = useRef(new Map<string, number>());
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      addressReachabilityRequestRef.current.clear();
    };
  }, []);

  const isAlertsPanelOpen = panelContent?.type === 'alerts';
  const alertsPanelModel = useMemo(
    () => (isAlertsPanelOpen ? buildAlertsPanelModel({ alerts, runtimeState }) : null),
    [isAlertsPanelOpen, alerts, runtimeState],
  );
  const canOpenAlertsWorkspace = Boolean(
    onOpenMonitoring && (monitoringAccess?.alerts ?? monitoringAccess?.metrics),
  );
  const canManageAlerts = Boolean(monitoringAccess?.manageAlerts);

  const bulkEditDeviceIds = useMemo(() => {
    if (panelContent?.type !== 'bulkEdit') return null;
    const data = panelContent.data as { deviceIds?: string[] } | undefined;
    return data?.deviceIds && data.deviceIds.length > 0 ? data.deviceIds : null;
  }, [panelContent]);

  const bulkEditSelectedDevices = useMemo(() => {
    if (!bulkEditDeviceIds) return null;
    const devicesById = new Map(devices.map((device) => [device.id, device]));
    const selected = bulkEditDeviceIds
      .map((id) => devicesById.get(id))
      .filter((device): device is Device => device !== undefined);
    return selected.length > 0 ? selected : null;
  }, [bulkEditDeviceIds, devices]);

  function actionErrorMessage(error: unknown): string {
    return error instanceof Error ? error.message : 'Address action failed';
  }

  function updateAddressReachabilityState(
    deviceId: string,
    patch: Partial<DeviceAddressReachabilityPanelState>,
  ) {
    setAddressReachabilityByDevice((prev) => {
      const next = new Map(prev);
      const current = prev.get(deviceId) ?? EMPTY_ADDRESS_REACHABILITY_STATE;
      next.delete(deviceId);
      next.set(deviceId, { ...current, ...patch });
      while (next.size > MAX_ADDRESS_REACHABILITY_CACHE_ENTRIES) {
        const oldestKey = next.keys().next().value;
        if (oldestKey === undefined) break;
        next.delete(oldestKey);
      }
      return next;
    });
  }

  function clearAddressReachabilityState(deviceId: string) {
    addressReachabilityRequestRef.current.set(
      deviceId,
      (addressReachabilityRequestRef.current.get(deviceId) ?? 0) + 1,
    );
    setAddressReachabilityByDevice((prev) => {
      if (!prev.has(deviceId)) return prev;
      const next = new Map(prev);
      next.delete(deviceId);
      return next;
    });
  }

  async function handleCheckAddressReachability(
    deviceId: string,
  ): Promise<DeviceAddressReachabilityResult[]> {
    const requestId = (addressReachabilityRequestRef.current.get(deviceId) ?? 0) + 1;
    addressReachabilityRequestRef.current.set(deviceId, requestId);
    updateAddressReachabilityState(deviceId, { loading: true, error: null });

    try {
      const results = await checkDeviceAddressReachability(deviceId);
      if (
        !mountedRef.current ||
        addressReachabilityRequestRef.current.get(deviceId) !== requestId
      ) {
        return [];
      }

      updateAddressReachabilityState(deviceId, { loading: false, results, error: null });
      return results;
    } catch (error) {
      if (
        !mountedRef.current ||
        addressReachabilityRequestRef.current.get(deviceId) !== requestId
      ) {
        return [];
      }

      updateAddressReachabilityState(deviceId, {
        loading: false,
        error: actionErrorMessage(error),
      });
      return Promise.reject(error);
    }
  }

  if (mutationBlocked && panelContent && mutationOnlyPanelTypes.has(panelContent.type)) {
    return (
      <p role="status" className="p-4 text-sm text-on-bg-secondary">
        Manual changes are paused while Bootstrap-Once owns the map.
      </p>
    );
  }

  return (
    <Suspense fallback={panelSuspenseFallback}>
      {panelContent?.type === 'interfaceStats' &&
        (() => {
          const data = panelContent.data as { linkId?: string } | undefined;
          const link = data?.linkId
            ? topologyLinks.find((candidate) => candidate.id === data.linkId)
            : undefined;
          if (link) {
            const currentSource = devices.find((d) => d.id === link.source_device_id);
            const currentTarget = devices.find((d) => d.id === link.target_device_id);
            if (!currentSource || !currentTarget)
              return <div className="text-on-bg-secondary text-sm">No data available.</div>;
            return (
              <LazyLinkInterfaceStatsPanelRoute
                link={link}
                sourceDevice={currentSource}
                targetDevice={currentTarget}
                runtimeState={runtimeState}
              />
            );
          }
          return <div className="text-on-bg-secondary text-sm">No data available.</div>;
        })()}
      {isAlertsPanelOpen && alertsPanelModel && (
        <LazyAlertsPanel
          model={alertsPanelModel}
          onOpenAlertsWorkspace={
            canOpenAlertsWorkspace
              ? () => onOpenMonitoring?.({ tab: 'alerts', alertSubTab: 'active' })
              : undefined
          }
          canManageAlerts={canManageAlerts}
          onSilenceDevice={
            canOpenAlertsWorkspace && canManageAlerts
              ? (deviceId) =>
                  onOpenMonitoring?.({
                    tab: 'alerts',
                    alertSubTab: 'silences',
                    silenceDeviceId: deviceId,
                  })
              : undefined
          }
        />
      )}
      {panelContent?.type === 'deviceDetails' &&
        (() => {
          const data = panelContent.data as { deviceId?: string } | undefined;
          const device = data?.deviceId
            ? devices.find((candidate) => candidate.id === data.deviceId)
            : undefined;
          if (!device) return null;
          const addressReachabilityState =
            addressReachabilityByDevice.get(device.id) ?? EMPTY_ADDRESS_REACHABILITY_STATE;
          return (
            <LazyDeviceDetailsPanel
              device={device}
              detailMetrics={runtimeState.devicesById.get(device.id)?.metrics ?? null}
              onCheckAddressReachability={handleCheckAddressReachability}
              addressReachabilityState={addressReachabilityState}
              onOpenMonitoring={onOpenMonitoring}
              monitoringAccess={monitoringAccess}
              onPromoteAddress={
                mutationBlocked
                  ? undefined
                  : async (addressId) => {
                      const address = device.addresses.find(
                        (candidate) => candidate.id === addressId,
                      );
                      if (!address) return;
                      await updateDevice(device.id, {
                        ip: address.address,
                        addresses: buildPromotedAddressPayloads(device, addressId),
                      });
                      if (!mountedRef.current) return;
                      clearAddressReachabilityState(device.id);
                      await loadTopology(true);
                    }
              }
              interfaceStats={
                device.device_type !== 'virtual' ? (
                  <Suspense fallback={interfacesSuspenseFallback}>
                    <LazyDeviceInterfaceStatsPanelRoute
                      device={device}
                      runtimeState={runtimeState}
                      links={topologyLinks}
                    />
                  </Suspense>
                ) : undefined
              }
            />
          );
        })()}
      {panelContent?.type === 'addDevice' && (
        <LazyAddDevicePanel
          areas={topologyAreas}
          devices={devices}
          mapContext={mapId ? { mapId } : undefined}
          onDeviceAdded={(deviceId) => {
            setPanelContent(null);
            void requestNewNodePlacement(deviceId);
          }}
        />
      )}
      {panelContent?.type === 'create-link' && (
        <LazyLinkCreatePanel
          devices={devices}
          onCreated={() => {
            setPanelContent(null);
            void loadTopology(true);
          }}
          onClose={() => setPanelContent(null)}
          onRefreshDevices={async () => {
            const refreshedDevices = await fetchDevices();
            if (mountedRef.current) {
              setDevices(refreshedDevices);
            }
          }}
          initialSourceDeviceId={
            (panelContent.data as { initialSourceDeviceId?: string })?.initialSourceDeviceId
          }
          initialTargetDeviceId={
            (panelContent.data as { initialTargetDeviceId?: string })?.initialTargetDeviceId
          }
        />
      )}
      {panelContent?.type === 'link-details' &&
        (() => {
          const data = panelContent.data as { link?: Link; readOnly?: boolean } | undefined;
          if (data?.link) {
            const liveLink =
              topologyLinks.find((candidate) => candidate.id === data.link!.id) ?? data.link;
            return (
              <LazyLinkDetailsPanel
                link={liveLink}
                readOnly={!editMode || mutationBlocked}
                devices={devices}
                onOpenMonitoring={onOpenMonitoring}
                monitoringAccess={monitoringAccess}
                onUpdated={() => {
                  setPanelContent(null);
                  void loadTopology(true);
                }}
                onDeleted={() => {
                  setPanelContent(null);
                  void loadTopology(true);
                }}
                onClose={() => setPanelContent(null)}
              />
            );
          }
          return null;
        })()}
      {panelContent?.type === 'deviceConfig' &&
        (() => {
          const data = panelContent.data as { deviceId?: string } | undefined;
          const device = data?.deviceId
            ? devices.find((candidate) => candidate.id === data.deviceId)
            : undefined;
          if (device) {
            return (
              <LazyDeviceConfigPanel
                device={device}
                readOnly={!editMode || mutationBlocked}
                isVirtual={device.device_type === 'virtual'}
                areas={topologyAreas}
                mapContext={mapId && onRemoveDeviceFromMap ? { mapId, mapName } : undefined}
                onRemoveFromMap={onRemoveDeviceFromMap}
                onDeviceUpdated={(updated) => {
                  const ipChanged = device.ip !== updated.ip;
                  const mapScopedAreaChanged =
                    Boolean(mapId && onRemoveDeviceFromMap) &&
                    !sameAreaIds(device.area_ids ?? [], updated.area_ids ?? []);
                  clearAddressReachabilityState(updated.id);
                  setDevices((prev) => prev.map((d) => (d.id === updated.id ? updated : d)));
                  setNodes((prev) =>
                    prev.map((n) =>
                      n.id === updated.id
                        ? {
                            ...n,
                            data: {
                              ...n.data,
                              device: updated,
                              runtime: {
                                ...n.data.runtime,
                                status: ipChanged ? updated.status : n.data.runtime.status,
                                monitoringState: resolveDeviceMonitoringState(updated),
                                metrics: ipChanged
                                  ? null
                                  : sanitizeDeviceMetricsForDisplay(
                                      updated,
                                      n.data.runtime.metrics,
                                      resolveDeviceMonitoringState(updated),
                                    ),
                              },
                              isVirtual: updated.device_type === 'virtual',
                              subtype: resolveVirtualSubtype(updated),
                            },
                          }
                        : n,
                    ),
                  );
                  setPanelContent({
                    type: 'deviceConfig',
                    data: { deviceId: updated.id },
                  });
                  if (mapScopedAreaChanged) {
                    void loadTopology(true);
                  }
                }}
                onDeviceDeleted={() => {
                  clearAddressReachabilityState(device.id);
                  setPanelContent(null);
                  void loadTopology(true);
                }}
                onSettingsChange={onSettingsChange}
                onWinBoxAvailabilityChange={(hasWinboxProfile) => {
                  onWinBoxAvailabilityChange?.(device.id, hasWinboxProfile);
                }}
              />
            );
          }
          return null;
        })()}
      {panelContent?.type === 'bulkEdit' && bulkEditDeviceIds && bulkEditSelectedDevices && (
        <LazyBulkEditPanel
          devices={bulkEditSelectedDevices}
          areas={topologyAreas}
          mapContext={mapId ? { mapId, mapName } : undefined}
          onDevicesUpdated={(updatedDevices) => {
            const updatedMap = new Map(updatedDevices.map((d) => [d.id, d]));
            for (const updated of updatedDevices) {
              clearAddressReachabilityState(updated.id);
            }
            setDevices((prev) => prev.map((d) => updatedMap.get(d.id) ?? d));
            setNodes((nds) =>
              nds.map((n) => {
                const u = updatedMap.get(n.id);
                if (!u) return n;
                const ipChanged = n.data.device.ip !== u.ip;
                const nextMonitoringState = resolveDeviceMonitoringState(u);
                return {
                  ...n,
                  data: {
                    ...n.data,
                    device: u,
                    runtime: {
                      ...n.data.runtime,
                      status: ipChanged ? u.status : n.data.runtime.status,
                      monitoringState: nextMonitoringState,
                      metrics: ipChanged
                        ? null
                        : sanitizeDeviceMetricsForDisplay(
                            u,
                            n.data.runtime.metrics,
                            nextMonitoringState,
                          ),
                    },
                    isVirtual: u.device_type === 'virtual',
                    subtype: resolveVirtualSubtype(u),
                  },
                };
              }),
            );
            // Re-open bulk panel with fresh device data
            setPanelContent({
              type: 'bulkEdit',
              data: { deviceIds: bulkEditDeviceIds },
            });
          }}
          onPartialDevicesDeleted={(deletedIds) => {
            const deletedSet = new Set(deletedIds);
            for (const deletedId of deletedIds) {
              clearAddressReachabilityState(deletedId);
            }
            const remainingIds = bulkEditDeviceIds.filter((id) => !deletedSet.has(id));
            setPanelContent(
              remainingIds.length > 0
                ? {
                    type: 'bulkEdit',
                    data: { deviceIds: remainingIds },
                  }
                : null,
            );
            void loadTopology(true);
          }}
          onDevicesDeleted={() => {
            for (const id of bulkEditDeviceIds) {
              clearAddressReachabilityState(id);
            }
            setPanelContent(null);
            void loadTopology(true);
          }}
        />
      )}
    </Suspense>
  );
}
