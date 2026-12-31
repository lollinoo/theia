/**
 * Renders link details panel UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { deleteLink, fetchDeviceInterfaces, updateLink } from '../api/client';
import type { Device, DeviceInterface, InterfaceInfo, Link } from '../types/api';
import { InterfaceSelect } from './LinkInterfaceSelect';
import { formatBandwidth } from './linkSemantics';
import { MaterialIcon } from './MaterialIcon';
import {
  BUILTIN_DASHBOARD_UIDS,
  type MonitoringAccess,
  type MonitoringDrilldownInput,
} from './monitoring/drilldown';
import {
  LinkHistoryPreview,
  LinkRecentLogsPreview,
} from './monitoring/InspectorMonitoringPreviews';
import { Badge, Button, InlineNotice, Sheet, SpecRow, type TabOption, Tabs } from './ui';

type InspectorTab = 'overview' | 'history' | 'logs';

interface LinkDetailsPanelProps {
  link: Link;
  devices: Device[];
  onUpdated: () => void;
  onDeleted: () => void;
  onClose: () => void;
  readOnly?: boolean;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
  monitoringAccess?: MonitoringAccess;
}

type InterfaceLabelInfo = Pick<DeviceInterface, 'if_name' | 'if_descr'>;

// If value matches an if_name exactly, keep it. If it only matches an if_descr
// (e.g. LLDP-discovered "ether4- uplink potenza centro" vs SNMP if_name "ether4"),
// return the canonical if_name so the dropdown pre-selects the right option.
function resolveIfName(value: string, ifaces: InterfaceLabelInfo[]): string {
  if (!value) return value;
  if (ifaces.some((i) => i.if_name === value)) return value;
  const byDescr = ifaces.find((i) => i.if_descr === value);
  return byDescr ? byDescr.if_name : value;
}

function displayIfName(value: string, ifaces: InterfaceLabelInfo[], pending = false): string {
  return resolveIfName(value, ifaces) || (pending ? 'Pending discovery' : '—');
}

/** Renders the LinkDetailsPanel component within the UI component boundary. */
export function LinkDetailsPanel({
  link,
  devices,
  onUpdated,
  onDeleted,
  onClose: _onClose,
  readOnly = false,
  onOpenMonitoring,
  monitoringAccess,
}: LinkDetailsPanelProps) {
  const deviceMap = new Map(devices.map((d) => [d.id, d]));
  const sourceDevice = deviceMap.get(link.source_device_id);
  const targetDevice = deviceMap.get(link.target_device_id);

  const sourceIsVirtual = sourceDevice?.device_type === 'virtual';
  const targetIsVirtual = targetDevice?.device_type === 'virtual';
  const autoDiscoveryPending =
    (link.discovery_protocol === 'lldp' || link.discovery_protocol === 'cdp') &&
    (!link.source_if_name || !link.target_if_name);
  const sourceDeviceLabel =
    sourceDevice?.tags?.display_name ||
    sourceDevice?.sys_name ||
    sourceDevice?.hostname ||
    link.source_device_id;
  const targetDeviceLabel =
    targetDevice?.tags?.display_name ||
    targetDevice?.sys_name ||
    targetDevice?.hostname ||
    link.target_device_id;
  const sourceSummaryIfName = displayIfName(
    link.source_if_name,
    sourceDevice?.interfaces ?? [],
    autoDiscoveryPending && !link.source_if_name,
  );
  const targetSummaryIfName = displayIfName(
    link.target_if_name,
    targetDevice?.interfaces ?? [],
    autoDiscoveryPending && !link.target_if_name,
  );
  const sourceSpeedLabel = sourceIsVirtual ? 'Virtual link' : formatBandwidth(link.source_if_speed);
  const targetSpeedLabel = targetIsVirtual ? 'Virtual link' : formatBandwidth(link.target_if_speed);
  const sourceStatusLabel = sourceIsVirtual ? 'virtual' : link.source_if_oper_status || 'unknown';
  const targetStatusLabel = targetIsVirtual ? 'virtual' : link.target_if_oper_status || 'unknown';
  const drilldownDevice = !sourceIsVirtual
    ? sourceDevice
    : !targetIsVirtual
      ? targetDevice
      : undefined;
  const drilldownDeviceId = !sourceIsVirtual
    ? link.source_device_id
    : !targetIsVirtual
      ? link.target_device_id
      : undefined;
  const drilldownSummaryIfName = !sourceIsVirtual ? sourceSummaryIfName : targetSummaryIfName;
  const drilldownRawIfName = !sourceIsVirtual ? link.source_if_name : link.target_if_name;
  const drilldownInterfaceName =
    drilldownSummaryIfName !== '—' && drilldownSummaryIfName !== 'Pending discovery'
      ? drilldownSummaryIfName
      : drilldownRawIfName || undefined;
  const canOpenMetrics = Boolean(
    onOpenMonitoring && drilldownDeviceId && (monitoringAccess?.metrics ?? true),
  );
  const canOpenLogs = Boolean(
    onOpenMonitoring && drilldownDeviceId && (monitoringAccess?.logs ?? true),
  );
  const tabs = useMemo<TabOption<InspectorTab>[]>(() => {
    const next: TabOption<InspectorTab>[] = [{ id: 'overview', label: 'Overview' }];
    if (canOpenMetrics) next.push({ id: 'history', label: 'History' });
    if (canOpenLogs) next.push({ id: 'logs', label: 'Recent Logs' });
    return next;
  }, [canOpenLogs, canOpenMetrics]);

  const [tabState, setTabState] = useState<{ id: string; tab: InspectorTab }>({
    id: link.id,
    tab: 'overview',
  });
  const rawActiveTab: InspectorTab = tabState.id === link.id ? tabState.tab : 'overview';
  const activeTab: InspectorTab = tabs.some((tab) => tab.id === rawActiveTab)
    ? rawActiveTab
    : 'overview';
  const handleTabChange = (tab: InspectorTab) => setTabState({ id: link.id, tab });
  const [editing, setEditing] = useState(false);
  const [sourceIfName, setSourceIfName] = useState(link.source_if_name);
  const [targetIfName, setTargetIfName] = useState(link.target_if_name);
  const [sourceInterfaces, setSourceInterfaces] = useState<InterfaceInfo[]>([]);
  const [targetInterfaces, setTargetInterfaces] = useState<InterfaceInfo[]>([]);
  const [sourceLoading, setSourceLoading] = useState(false);
  const [targetLoading, setTargetLoading] = useState(false);
  const [sourceError, setSourceError] = useState<string | null>(null);
  const [targetError, setTargetError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const isEditing = editing && !readOnly;

  const mountedRef = useRef(true);
  const activeLinkIdRef = useRef(link.id);
  const savingRef = useRef(false);
  const deletingRef = useRef(false);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  // Load interfaces when entering edit mode (skip for virtual nodes — they have no interfaces)
  useEffect(() => {
    if (!isEditing) {
      setSourceLoading(false);
      setTargetLoading(false);
      return;
    }

    const controller = new AbortController();
    let stale = false;

    if (link.source_device_id && !sourceIsVirtual) {
      setSourceInterfaces([]);
      setSourceError(null);
      setSourceLoading(true);
      fetchDeviceInterfaces(link.source_device_id, controller.signal)
        .then((ifaces) => {
          if (stale || controller.signal.aborted) return;
          setSourceInterfaces(ifaces);
          setSourceIfName((prev) => resolveIfName(prev, ifaces));
        })
        .catch((err) => {
          if (stale || controller.signal.aborted) return;
          setSourceInterfaces([]);
          setSourceError(err instanceof Error ? err.message : 'Failed to load source ports.');
        })
        .finally(() => {
          if (!stale && !controller.signal.aborted) setSourceLoading(false);
        });
    } else {
      setSourceInterfaces([]);
      setSourceError(null);
      setSourceLoading(false);
    }

    if (link.target_device_id && !targetIsVirtual) {
      setTargetInterfaces([]);
      setTargetError(null);
      setTargetLoading(true);
      fetchDeviceInterfaces(link.target_device_id, controller.signal)
        .then((ifaces) => {
          if (stale || controller.signal.aborted) return;
          setTargetInterfaces(ifaces);
          setTargetIfName((prev) => resolveIfName(prev, ifaces));
        })
        .catch((err) => {
          if (stale || controller.signal.aborted) return;
          setTargetInterfaces([]);
          setTargetError(err instanceof Error ? err.message : 'Failed to load target ports.');
        })
        .finally(() => {
          if (!stale && !controller.signal.aborted) setTargetLoading(false);
        });
    } else {
      setTargetInterfaces([]);
      setTargetError(null);
      setTargetLoading(false);
    }

    return () => {
      stale = true;
      controller.abort();
    };
  }, [
    isEditing,
    link.id,
    link.source_device_id,
    link.target_device_id,
    sourceIsVirtual,
    targetIsVirtual,
  ]);

  useLayoutEffect(() => {
    activeLinkIdRef.current = link.id;
  }, [link.id]);

  // Reset edit state only when switching to a different link (keep drafts alive across WS port updates).
  useEffect(() => {
    setTabState((prev) => (prev.id === link.id ? prev : { id: link.id, tab: 'overview' }));
    savingRef.current = false;
    deletingRef.current = false;
    setEditing(false);
    setSourceIfName(link.source_if_name);
    setTargetIfName(link.target_if_name);
    setSourceInterfaces([]);
    setTargetInterfaces([]);
    setSourceError(null);
    setTargetError(null);
    setSaving(false);
    setSaveError(null);
    setConfirmDelete(false);
    setDeleting(false);
    setDeleteError(null);
  }, [link.id]);

  // Keep view-mode port values synced with live WS updates when the user is not actively editing.
  useEffect(() => {
    if (editing) return;
    setSourceIfName(link.source_if_name);
    setTargetIfName(link.target_if_name);
  }, [editing, link.source_if_name, link.target_if_name]);

  useEffect(() => {
    if (!readOnly) return;
    setEditing(false);
    setSaveError(null);
    setDeleteError(null);
    setConfirmDelete(false);
  }, [readOnly]);

  async function handleSave(e: React.FormEvent) {
    e.preventDefault();
    if (readOnly || savingRef.current || saving) return;

    const effectiveSourceIfName = sourceIsVirtual ? '' : sourceIfName;
    const effectiveTargetIfName = targetIsVirtual ? '' : targetIfName;

    if (
      !sourceIsVirtual &&
      !targetIsVirtual &&
      link.source_device_id === link.target_device_id &&
      effectiveSourceIfName !== '' &&
      effectiveSourceIfName === effectiveTargetIfName
    ) {
      setSaveError('Source and target port cannot be the same.');
      return;
    }

    const targetLinkId = link.id;
    savingRef.current = true;
    setSaving(true);
    setSaveError(null);
    try {
      await updateLink(targetLinkId, {
        source_if_name: effectiveSourceIfName,
        target_if_name: effectiveTargetIfName,
      });
      if (!mountedRef.current || activeLinkIdRef.current !== targetLinkId) return;
      onUpdated();
    } catch (err) {
      if (!mountedRef.current || activeLinkIdRef.current !== targetLinkId) return;
      setSaveError(err instanceof Error ? err.message : 'Failed to update link.');
    } finally {
      if (activeLinkIdRef.current === targetLinkId) {
        savingRef.current = false;
        if (mountedRef.current) {
          setSaving(false);
        }
      }
    }
  }

  async function handleDelete() {
    if (readOnly || deletingRef.current || deleting) return;
    const targetLinkId = link.id;
    deletingRef.current = true;
    setDeleting(true);
    setDeleteError(null);
    try {
      await deleteLink(targetLinkId);
      if (!mountedRef.current || activeLinkIdRef.current !== targetLinkId) return;
      onDeleted();
    } catch (err) {
      if (!mountedRef.current || activeLinkIdRef.current !== targetLinkId) return;
      setDeleteError(err instanceof Error ? err.message : 'Failed to delete link.');
      setConfirmDelete(false);
    } finally {
      if (activeLinkIdRef.current === targetLinkId) {
        deletingRef.current = false;
        if (mountedRef.current) {
          setDeleting(false);
        }
      }
    }
  }

  const protocolBadgeTone =
    link.discovery_protocol === 'lldp'
      ? 'primary'
      : link.discovery_protocol === 'cdp'
        ? 'ok'
        : 'neutral';
  const pendingDiscoveryNotice = (
    <InlineNotice tone="info">
      Port assignments are still resolving while probing completes. Missing ports will refresh
      automatically.
    </InlineNotice>
  );

  return (
    <div>
      {tabs.length > 1 && (
        <Tabs
          tabs={tabs}
          activeId={activeTab}
          onChange={handleTabChange}
          ariaLabel="Link details sections"
          className="mb-3"
        />
      )}

      {activeTab === 'history' && canOpenMetrics && drilldownDeviceId ? (
        <LinkHistoryPreview
          deviceId={drilldownDeviceId}
          hostname={drilldownDevice?.hostname}
          ip={drilldownDevice?.ip}
          vendor={drilldownDevice?.vendor}
          interfaceName={drilldownInterfaceName}
          onOpenMonitoring={onOpenMonitoring}
        />
      ) : activeTab === 'logs' && canOpenLogs && drilldownDeviceId ? (
        <LinkRecentLogsPreview
          deviceId={drilldownDeviceId}
          hostname={drilldownDevice?.hostname}
          ip={drilldownDevice?.ip}
          vendor={drilldownDevice?.vendor}
          interfaceName={drilldownInterfaceName}
          onOpenMonitoring={onOpenMonitoring}
        />
      ) : (
        <div className="space-y-4">
          {/* Link summary */}
          <Sheet padded className="space-y-3">
            <div className="space-y-1">
              <p className="truncate text-sm font-semibold text-on-bg">
                {sourceDeviceLabel}
                <span className="font-mono text-xs font-normal text-on-bg-secondary">
                  :{sourceSummaryIfName}
                </span>
              </p>
              <p className="px-1 font-mono text-[11px] text-on-bg-muted" aria-hidden="true">
                ↕
              </p>
              <p className="truncate text-sm font-semibold text-on-bg">
                {targetDeviceLabel}
                <span className="font-mono text-xs font-normal text-on-bg-secondary">
                  :{targetSummaryIfName}
                </span>
              </p>
            </div>
            <div className="flex items-center justify-between gap-2 border-t border-outline pt-2.5">
              <Badge tone={protocolBadgeTone} mono>
                {link.discovery_protocol || 'manual'}
              </Badge>
              <span className="font-mono text-[11px] theia-tabular text-on-bg-muted">
                ID {link.id.slice(0, 8)}
              </span>
            </div>
            {(canOpenMetrics || canOpenLogs) && drilldownDeviceId && onOpenMonitoring && (
              <div className="flex flex-wrap items-center gap-2 border-t border-outline pt-2.5">
                {canOpenMetrics && (
                  <Button
                    size="xs"
                    variant="secondary"
                    leftIcon={<MaterialIcon name="grid_4x4" size={14} />}
                    onClick={() =>
                      onOpenMonitoring({
                        tab: 'dashboards',
                        dashboardUid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
                        deviceId: drilldownDeviceId,
                        hostname: drilldownDevice?.hostname,
                        ip: drilldownDevice?.ip,
                        vendor: drilldownDevice?.vendor,
                        interfaceName: drilldownInterfaceName,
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
                        deviceId: drilldownDeviceId,
                        hostname: drilldownDevice?.hostname,
                        ip: drilldownDevice?.ip,
                        vendor: drilldownDevice?.vendor,
                        interfaceName: drilldownInterfaceName,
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
                        deviceId: drilldownDeviceId,
                        hostname: drilldownDevice?.hostname,
                        ip: drilldownDevice?.ip,
                        vendor: drilldownDevice?.vendor,
                        interfaceName: drilldownInterfaceName,
                      })
                    }
                  >
                    View Logs
                  </Button>
                )}
              </div>
            )}
          </Sheet>

          {readOnly ? (
            <div className="space-y-3">
              <Sheet padded className="space-y-2">
                <h3 className="text-xs font-semibold text-on-bg">Source Endpoint</h3>
                <p className="text-sm font-medium text-on-bg">{sourceDeviceLabel}</p>
                <div className="pt-1">
                  <SpecRow label="Port" value={sourceSummaryIfName} mono />
                  <SpecRow label="Status" value={sourceStatusLabel} mono />
                  <SpecRow label="Speed" value={sourceSpeedLabel} mono />
                </div>
              </Sheet>

              <Sheet padded className="space-y-2">
                <h3 className="text-xs font-semibold text-on-bg">Target Endpoint</h3>
                <p className="text-sm font-medium text-on-bg">{targetDeviceLabel}</p>
                <div className="pt-1">
                  <SpecRow label="Port" value={targetSummaryIfName} mono />
                  <SpecRow label="Status" value={targetStatusLabel} mono />
                  <SpecRow label="Speed" value={targetSpeedLabel} mono />
                </div>
              </Sheet>

              {autoDiscoveryPending ? (
                pendingDiscoveryNotice
              ) : (
                <InlineNotice tone="info">
                  Enter edit mode to change ports or delete this link.
                </InlineNotice>
              )}
            </div>
          ) : !isEditing ? (
            /* View mode */
            <>
              {autoDiscoveryPending && pendingDiscoveryNotice}
              <Button variant="secondary" className="w-full" onClick={() => setEditing(true)}>
                Edit Ports
              </Button>
            </>
          ) : (
            /* Edit mode */
            <form
              onSubmit={(e) => {
                void handleSave(e);
              }}
              className="space-y-4"
            >
              {autoDiscoveryPending && pendingDiscoveryNotice}
              <h3 className="border-b border-outline pb-2 text-xs font-semibold text-on-bg">
                Edit Port Assignments
              </h3>

              <div className="space-y-1.5">
                <p className="text-xs text-on-bg-secondary">
                  Source:{' '}
                  <span className="font-medium text-on-bg">
                    {sourceDevice?.tags?.display_name ||
                      sourceDevice?.hostname ||
                      link.source_device_id}
                  </span>
                </p>
                {sourceIsVirtual ? (
                  <p className="rounded-md border border-outline-subtle bg-surface-container px-3 py-2 text-xs italic text-on-bg-secondary">
                    (virtual node — no interface)
                  </p>
                ) : (
                  <InterfaceSelect
                    label="Source Port"
                    interfaces={sourceInterfaces}
                    value={sourceIfName}
                    onChange={setSourceIfName}
                    loading={sourceLoading}
                    error={sourceError}
                  />
                )}
              </div>

              <div className="space-y-1.5">
                <p className="text-xs text-on-bg-secondary">
                  Target:{' '}
                  <span className="font-medium text-on-bg">
                    {targetDevice?.tags?.display_name ||
                      targetDevice?.hostname ||
                      link.target_device_id}
                  </span>
                </p>
                {targetIsVirtual ? (
                  <p className="rounded-md border border-outline-subtle bg-surface-container px-3 py-2 text-xs italic text-on-bg-secondary">
                    (virtual node — no interface)
                  </p>
                ) : (
                  <InterfaceSelect
                    label="Target Port"
                    interfaces={targetInterfaces}
                    value={targetIfName}
                    onChange={setTargetIfName}
                    loading={targetLoading}
                    error={targetError}
                  />
                )}
              </div>

              {saveError && <InlineNotice tone="error">{saveError}</InlineNotice>}

              <div className="flex gap-2 border-t border-outline pt-3">
                <Button
                  variant="secondary"
                  className="flex-1"
                  onClick={() => {
                    setEditing(false);
                    setSourceIfName(link.source_if_name);
                    setTargetIfName(link.target_if_name);
                    setSaveError(null);
                  }}
                >
                  Cancel
                </Button>
                <Button
                  type="submit"
                  variant="primary"
                  className="flex-1"
                  loading={saving}
                  disabled={
                    saving ||
                    sourceLoading ||
                    targetLoading ||
                    (!sourceIsVirtual && !sourceIfName) ||
                    (!targetIsVirtual && !targetIfName)
                  }
                >
                  {saving ? 'Saving...' : 'Save'}
                </Button>
              </div>
            </form>
          )}

          {!readOnly && (
            <div className="space-y-3 border-t border-outline pt-4">
              {deleteError && <InlineNotice tone="error">{deleteError}</InlineNotice>}
              {!confirmDelete ? (
                <Button
                  variant="secondary"
                  className="w-full border-status-down/40 text-status-down hover:bg-status-down/10"
                  onClick={() => {
                    setDeleteError(null);
                    setConfirmDelete(true);
                  }}
                >
                  Delete Link
                </Button>
              ) : (
                <div className="space-y-3 rounded-lg border border-status-down/45 bg-status-down/10 p-3">
                  <p className="text-xs font-medium text-status-down">Delete this link?</p>
                  <div className="flex gap-2">
                    <Button
                      variant="secondary"
                      size="sm"
                      className="flex-1"
                      onClick={() => setConfirmDelete(false)}
                    >
                      Cancel
                    </Button>
                    <Button
                      variant="danger"
                      size="sm"
                      className="flex-1"
                      loading={deleting}
                      onClick={() => {
                        void handleDelete();
                      }}
                    >
                      {deleting ? 'Deleting...' : 'Confirm Delete'}
                    </Button>
                  </div>
                </div>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
