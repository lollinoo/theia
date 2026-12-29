/**
 * Renders link details panel UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { deleteLink, fetchDeviceInterfaces, updateLink } from '../api/client';
import type { Device, DeviceInterface, InterfaceInfo, Link } from '../types/api';
import { InterfaceSelect } from './LinkInterfaceSelect';
import { formatBandwidth } from './linkSemantics';

interface LinkDetailsPanelProps {
  link: Link;
  devices: Device[];
  onUpdated: () => void;
  onDeleted: () => void;
  onClose: () => void;
  readOnly?: boolean;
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

  const protocolBadgeColor =
    link.discovery_protocol === 'lldp'
      ? 'bg-primary/20 text-primary border-primary/30'
      : link.discovery_protocol === 'cdp'
        ? 'bg-status-up/20 text-status-up border-status-up/30'
        : 'bg-elevated text-on-bg-secondary border-outline-subtle';
  const pendingDiscoveryNotice = (
    <p className="rounded-lg border border-status-probing/30 bg-status-probing/10 px-3 py-2 text-xs text-status-probing">
      Port assignments are still resolving while probing completes. Missing ports will refresh
      automatically.
    </p>
  );

  return (
    <div className="space-y-5 p-4 transition-colors duration-200">
      {/* Link summary */}
      <div className="rounded-lg bg-surface-high p-3 space-y-2">
        <div className="space-y-0.5">
          <p className="text-sm font-medium text-on-bg truncate">
            {sourceDeviceLabel}
            <span className="text-on-bg-secondary font-normal">:{sourceSummaryIfName}</span>
          </p>
          <p className="text-xs text-on-bg-secondary px-1">↕</p>
          <p className="text-sm font-medium text-on-bg truncate">
            {targetDeviceLabel}
            <span className="text-on-bg-secondary font-normal">:{targetSummaryIfName}</span>
          </p>
        </div>
        <div className="flex items-center gap-2">
          <span
            className={`inline-block rounded border px-2 py-0.5 text-xs font-medium ${protocolBadgeColor}`}
          >
            {link.discovery_protocol || 'manual'}
          </span>
          <span className="text-xs text-on-bg-secondary">ID {link.id.slice(0, 8)}</span>
        </div>
      </div>

      {readOnly ? (
        <div className="space-y-4">
          <div className="grid grid-cols-1 gap-3">
            <div className="rounded-lg bg-surface-high p-3 space-y-2">
              <p className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
                Source Endpoint
              </p>
              <p className="text-sm font-medium text-on-bg">{sourceDeviceLabel}</p>
              <div className="grid grid-cols-2 gap-3 text-xs">
                <div>
                  <p className="text-on-bg-secondary">Port</p>
                  <p className="mt-0.5 font-mono text-on-bg">{sourceSummaryIfName}</p>
                </div>
                <div>
                  <p className="text-on-bg-secondary">Status</p>
                  <p className="mt-0.5 font-mono text-on-bg">{sourceStatusLabel}</p>
                </div>
                <div>
                  <p className="text-on-bg-secondary">Speed</p>
                  <p className="mt-0.5 font-mono text-on-bg">{sourceSpeedLabel}</p>
                </div>
              </div>
            </div>

            <div className="rounded-lg bg-surface-high p-3 space-y-2">
              <p className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
                Target Endpoint
              </p>
              <p className="text-sm font-medium text-on-bg">{targetDeviceLabel}</p>
              <div className="grid grid-cols-2 gap-3 text-xs">
                <div>
                  <p className="text-on-bg-secondary">Port</p>
                  <p className="mt-0.5 font-mono text-on-bg">{targetSummaryIfName}</p>
                </div>
                <div>
                  <p className="text-on-bg-secondary">Status</p>
                  <p className="mt-0.5 font-mono text-on-bg">{targetStatusLabel}</p>
                </div>
                <div>
                  <p className="text-on-bg-secondary">Speed</p>
                  <p className="mt-0.5 font-mono text-on-bg">{targetSpeedLabel}</p>
                </div>
              </div>
            </div>
          </div>

          {autoDiscoveryPending ? (
            pendingDiscoveryNotice
          ) : (
            <p className="rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-xs text-on-bg-secondary">
              Enter edit mode to change ports or delete this link.
            </p>
          )}
        </div>
      ) : !isEditing ? (
        /* View mode */
        <>
          {autoDiscoveryPending && pendingDiscoveryNotice}
          <button
            type="button"
            onClick={() => setEditing(true)}
            className="w-full rounded-lg bg-surface-high px-4 py-2 text-sm font-medium text-on-bg transition-colors hover:bg-elevated"
          >
            Edit Ports
          </button>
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
          <p className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
            Edit Port Assignments
          </p>

          <div className="space-y-1">
            <p className="text-xs text-on-bg-secondary">
              Source:{' '}
              {sourceDevice?.tags?.display_name || sourceDevice?.hostname || link.source_device_id}
            </p>
            {sourceIsVirtual ? (
              <p className="rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-xs italic text-on-bg-secondary">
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

          <div className="space-y-1">
            <p className="text-xs text-on-bg-secondary">
              Target:{' '}
              {targetDevice?.tags?.display_name || targetDevice?.hostname || link.target_device_id}
            </p>
            {targetIsVirtual ? (
              <p className="rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-xs italic text-on-bg-secondary">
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

          {saveError && (
            <p className="rounded-lg border border-status-down/30 bg-status-down/10 px-3 py-2 text-xs text-status-down">
              {saveError}
            </p>
          )}

          <div className="flex gap-2">
            <button
              type="button"
              onClick={() => {
                setEditing(false);
                setSourceIfName(link.source_if_name);
                setTargetIfName(link.target_if_name);
                setSaveError(null);
              }}
              className="flex-1 rounded-lg bg-surface-high px-4 py-2 text-sm font-medium text-on-bg transition-colors hover:bg-elevated"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={
                saving ||
                sourceLoading ||
                targetLoading ||
                (!sourceIsVirtual && !sourceIfName) ||
                (!targetIsVirtual && !targetIfName)
              }
              className="flex-1 rounded-lg bg-primary px-4 py-2 text-sm font-medium text-white transition-colors hover:bg-primary/90 disabled:cursor-not-allowed disabled:opacity-50"
            >
              {saving ? 'Saving...' : 'Save'}
            </button>
          </div>
        </form>
      )}

      {!readOnly && (
        <div className="mt-6 space-y-3">
          {deleteError && (
            <p
              role="alert"
              className="rounded-lg border border-status-down/30 bg-status-down/10 px-3 py-2 text-xs text-status-down"
            >
              {deleteError}
            </p>
          )}
          {!confirmDelete ? (
            <button
              type="button"
              onClick={() => {
                setDeleteError(null);
                setConfirmDelete(true);
              }}
              className="w-full rounded-lg border border-status-down/30 bg-status-down/10 px-4 py-2 text-sm font-medium text-status-down transition-colors hover:bg-status-down/20"
            >
              Delete Link
            </button>
          ) : (
            <div className="space-y-2 rounded-lg border border-status-down/30 bg-status-down/10 p-3">
              <p className="text-sm text-status-down">Delete this link?</p>
              <div className="flex gap-2">
                <button
                  type="button"
                  onClick={() => setConfirmDelete(false)}
                  className="flex-1 rounded-lg bg-surface-high px-3 py-1.5 text-xs text-on-bg hover:bg-elevated"
                >
                  Cancel
                </button>
                <button
                  type="button"
                  disabled={deleting}
                  onClick={() => {
                    void handleDelete();
                  }}
                  className="flex-1 rounded-lg bg-status-down px-3 py-1.5 text-xs font-medium text-white hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-50"
                >
                  {deleting ? 'Deleting...' : 'Confirm Delete'}
                </button>
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
