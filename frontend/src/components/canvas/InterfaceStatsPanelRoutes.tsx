/**
 * Defines interface stats panel routes behavior for the topology canvas.
 * Documents how canonical topology data is projected into the interactive view layer.
 */
import { useCallback, useEffect, useMemo, useState } from 'react';

import { fetchDeviceInterfaces } from '../../api/client';
import type { Device, InterfaceInfo, Link } from '../../types/api';
import { registerSessionResetHandler } from '../../utils/sessionReset';
import { DeviceInterfaceStatsPanel, InterfaceStatsPanel } from '../InterfaceStatsPanel';
import { buildDeviceInterfacePanelModel, buildLinkInterfacePanelModel } from './panelAdapters';
import type { RuntimeDeviceModel, RuntimeState } from './runtimeAdapters';

const MAX_CACHED_DEVICES = 64;
const INTERFACE_CACHE_TTL_MS = 30_000;
const EMPTY_LINKS: Link[] = [];

interface CachedInterfacesEntry {
  interfaces: InterfaceInfo[];
  fetchedAt: number;
}

const deviceInterfacesCache = new Map<string, CachedInterfacesEntry>();

/** Clears the bounded per-device interface cache (invoked on auth session reset and tests). */
export function clearDeviceInterfacesCache(): void {
  deviceInterfacesCache.clear();
}

registerSessionResetHandler(clearDeviceInterfacesCache);

function peekCachedDeviceInterfaces(deviceId: string): InterfaceInfo[] | null {
  const entry = deviceInterfacesCache.get(deviceId);
  if (!entry) return null;
  if (Date.now() - entry.fetchedAt > INTERFACE_CACHE_TTL_MS) {
    return null;
  }
  return entry.interfaces;
}

function readCachedDeviceInterfaces(deviceId: string): InterfaceInfo[] | null {
  const entry = deviceInterfacesCache.get(deviceId);
  if (!entry) return null;
  if (Date.now() - entry.fetchedAt > INTERFACE_CACHE_TTL_MS) {
    deviceInterfacesCache.delete(deviceId);
    return null;
  }
  // Refresh LRU order on hit.
  deviceInterfacesCache.delete(deviceId);
  deviceInterfacesCache.set(deviceId, entry);
  return entry.interfaces;
}

function writeCachedDeviceInterfaces(deviceId: string, interfaces: InterfaceInfo[]): void {
  deviceInterfacesCache.delete(deviceId);
  deviceInterfacesCache.set(deviceId, { interfaces, fetchedAt: Date.now() });
  while (deviceInterfacesCache.size > MAX_CACHED_DEVICES) {
    const oldestKey = deviceInterfacesCache.keys().next().value;
    if (oldestKey === undefined) break;
    deviceInterfacesCache.delete(oldestKey);
  }
}

function deviceEndpointLabel(device: Device): string {
  return device.tags?.display_name || device.sys_name || device.hostname || device.ip || device.id;
}

function useDeviceInterfaces(
  deviceId: string,
  enabled = true,
  refreshNonce = 0,
): {
  interfaces: InterfaceInfo[];
  loading: boolean;
  error: boolean;
} {
  const [state, setState] = useState(() => {
    const cached = enabled ? peekCachedDeviceInterfaces(deviceId) : null;
    return {
      deviceId,
      enabled,
      refreshNonce,
      interfaces: cached ?? ([] as InterfaceInfo[]),
      loading: enabled && cached === null,
      error: false,
    };
  });

  const cachedSync =
    state.deviceId === deviceId && state.enabled === enabled && state.refreshNonce === refreshNonce
      ? null
      : enabled
        ? peekCachedDeviceInterfaces(deviceId)
        : null;

  const currentState =
    state.deviceId === deviceId && state.enabled === enabled && state.refreshNonce === refreshNonce
      ? state
      : {
          deviceId,
          enabled,
          refreshNonce,
          interfaces: cachedSync ?? ([] as InterfaceInfo[]),
          loading: enabled && cachedSync === null,
          error: false,
        };

  useEffect(() => {
    if (!enabled) {
      deviceInterfacesCache.delete(deviceId);
      setState({
        deviceId,
        enabled,
        refreshNonce,
        interfaces: [],
        loading: false,
        error: false,
      });
      return;
    }

    const cached = readCachedDeviceInterfaces(deviceId);
    if (cached !== null) {
      setState({
        deviceId,
        enabled,
        refreshNonce,
        interfaces: cached,
        loading: false,
        error: false,
      });
      return;
    }

    const controller = new AbortController();
    let stale = false;
    setState({
      deviceId,
      enabled,
      refreshNonce,
      interfaces: [],
      loading: true,
      error: false,
    });

    fetchDeviceInterfaces(deviceId, controller.signal)
      .then((nextInterfaces) => {
        if (stale || controller.signal.aborted) return;
        writeCachedDeviceInterfaces(deviceId, nextInterfaces);
        setState({
          deviceId,
          enabled,
          refreshNonce,
          interfaces: nextInterfaces,
          loading: false,
          error: false,
        });
      })
      .catch(() => {
        if (stale || controller.signal.aborted) return;
        setState({
          deviceId,
          enabled,
          refreshNonce,
          interfaces: [],
          loading: false,
          error: true,
        });
      });

    return () => {
      stale = true;
      controller.abort();
    };
  }, [deviceId, enabled, refreshNonce]);

  return {
    interfaces: currentState.interfaces,
    loading: currentState.loading,
    error: currentState.error,
  };
}

/** Renders the DeviceInterfaceStatsPanelRoute component within the topology canvas. */
export function DeviceInterfaceStatsPanelRoute({
  device,
  runtimeState,
  links = EMPTY_LINKS,
}: {
  device: Device;
  runtimeState: RuntimeState;
  links?: Link[];
}) {
  const [refreshNonce, setRefreshNonce] = useState(0);
  const { interfaces, loading, error } = useDeviceInterfaces(
    device.id,
    device.polling_enabled !== false,
    refreshNonce,
  );

  const handleRefresh = useCallback(() => {
    deviceInterfacesCache.delete(device.id);
    setRefreshNonce((nonce) => nonce + 1);
  }, [device.id]);

  const runtimeDevice = runtimeState.devicesById.get(device.id);
  const deviceInterfaceMetrics = runtimeState.interfaceMetricsByDeviceId.get(device.id);
  const prometheusDown = runtimeState.prometheusDown;

  const model = useMemo(() => {
    const scopedRuntimeState: RuntimeState = {
      prometheusDown,
      firingAlerts: [],
      devicesById: runtimeDevice ? new Map([[device.id, runtimeDevice]]) : new Map(),
      linksById: new Map(),
      interfaceMetricsByDeviceId: deviceInterfaceMetrics
        ? new Map([[device.id, deviceInterfaceMetrics]])
        : new Map(),
    };

    return buildDeviceInterfacePanelModel({
      device,
      runtimeState: scopedRuntimeState,
      loadingInterfaces: loading,
      interfaces,
      links,
    });
  }, [device, runtimeDevice, deviceInterfaceMetrics, prometheusDown, loading, interfaces, links]);

  if (error) {
    return (
      <div className="p-4 text-sm text-on-bg-secondary">Unable to load interface details.</div>
    );
  }

  return <DeviceInterfaceStatsPanel model={model} onRefresh={handleRefresh} />;
}

/** Renders the LinkInterfaceStatsPanelRoute component within the topology canvas. */
export function LinkInterfaceStatsPanelRoute({
  link,
  sourceDevice,
  targetDevice,
  runtimeState,
}: {
  link: Link;
  sourceDevice: Device;
  targetDevice: Device;
  runtimeState: RuntimeState;
}) {
  const sourceEnabled = sourceDevice.device_type !== 'virtual';
  const targetEnabled = targetDevice.device_type !== 'virtual';
  const source = useDeviceInterfaces(sourceDevice.id, sourceEnabled);
  const target = useDeviceInterfaces(targetDevice.id, targetEnabled);

  const runtimeSource = runtimeState.devicesById.get(sourceDevice.id);
  const runtimeTarget = runtimeState.devicesById.get(targetDevice.id);
  const runtimeLink = runtimeState.linksById.get(link.id);
  const prometheusDown = runtimeState.prometheusDown;

  const model = useMemo(() => {
    const devicesById = new Map<string, RuntimeDeviceModel>();
    if (runtimeSource) {
      devicesById.set(sourceDevice.id, runtimeSource);
    }
    if (runtimeTarget) {
      devicesById.set(targetDevice.id, runtimeTarget);
    }
    const scopedRuntimeState: RuntimeState = {
      prometheusDown,
      firingAlerts: [],
      devicesById,
      linksById: runtimeLink ? new Map([[link.id, runtimeLink]]) : new Map(),
      interfaceMetricsByDeviceId: new Map(),
    };

    return buildLinkInterfacePanelModel({
      link,
      sourceDevice,
      targetDevice,
      sourceInterfaces: source.interfaces,
      targetInterfaces: target.interfaces,
      runtimeState: scopedRuntimeState,
    });
  }, [
    link,
    sourceDevice,
    targetDevice,
    source.interfaces,
    target.interfaces,
    runtimeSource,
    runtimeTarget,
    runtimeLink,
    prometheusDown,
  ]);

  const sourceFailed = sourceEnabled && source.error;
  const targetFailed = targetEnabled && target.error;
  const allEnabledFailed =
    (sourceEnabled || targetEnabled) &&
    (!sourceEnabled || sourceFailed) &&
    (!targetEnabled || targetFailed);

  if (allEnabledFailed) {
    return (
      <div className="p-4 text-sm text-on-bg-secondary">Unable to load interface details.</div>
    );
  }

  if ((sourceEnabled && source.loading) || (targetEnabled && target.loading)) {
    return <div className="p-4 text-sm text-on-bg-secondary">Loading interface details...</div>;
  }

  const failedDeviceLabels: string[] = [];
  if (sourceFailed) {
    failedDeviceLabels.push(deviceEndpointLabel(sourceDevice));
  }
  if (targetFailed) {
    failedDeviceLabels.push(deviceEndpointLabel(targetDevice));
  }

  return (
    <>
      {failedDeviceLabels.length > 0 && (
        <div
          role="alert"
          className="mx-4 mt-4 rounded-lg border border-warning/40 bg-warning/10 px-3 py-2 text-xs text-warning"
        >
          Unable to load interface details for {failedDeviceLabels.join(', ')}. Showing fallback
          link metadata.
        </div>
      )}
      <InterfaceStatsPanel model={model} />
    </>
  );
}
