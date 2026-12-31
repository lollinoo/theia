/**
 * Renders dashboard UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { deleteDevice, fetchDeviceCredentialProfiles, fetchOrphanDevices } from '../api/client';
import { adaptAreaColor, useTheme } from '../contexts/ThemeContext';
import type { Area, Device } from '../types/api';
import type { SnapshotPayload } from '../types/metrics';
import { BackupHistoryTable } from './dashboard/BackupHistoryTable';
import { BackupPanel } from './dashboard/BackupPanel';
import { BulkBackupPanel } from './dashboard/BulkBackupPanel';
import { ConfigViewer } from './dashboard/ConfigViewer';
import { DeviceTable } from './dashboard/DeviceTable';
import { type FilterOption, FilterSelect } from './dashboard/FilterSelect';
import {
  applyRuntimeOverlayToDeviceRows,
  buildStaticDeviceRows,
  type RuntimeDeviceRow,
} from './dashboard/runtimeDeviceRows';
import { SSHCredentialForm } from './dashboard/SSHCredentialForm';
import { VendorSettingsPanel } from './dashboard/VendorSettingsPanel';
import { MaterialIcon } from './MaterialIcon';
import { ModalDialog } from './ModalDialog';
import type { MonitoringAccess, MonitoringDrilldownInput } from './monitoring/drilldown';
import { SidePanel } from './SidePanel';
import { Badge, Button, EmptyState, InlineNotice } from './ui';

type PanelType =
  | { kind: 'ssh-credentials'; deviceId: string }
  | { kind: 'backup'; deviceId: string }
  | { kind: 'backup-history'; deviceId: string }
  | { kind: 'config-viewer'; deviceId: string }
  | { kind: 'vendor-settings' }
  | { kind: 'bulk-backup' };

type DeviceInventoryScope = 'all' | 'unassigned';

interface DashboardProps {
  devices: Device[];
  areas: Area[];
  snapshot: SnapshotPayload | null;
  selectedAreaId?: string | null;
  onAreaSelect?: (areaId: string | null) => void;
  onOpenMap?: () => void;
  loading?: boolean;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
  monitoringAccess?: MonitoringAccess;
}

/** Renders the Dashboard component within the UI component boundary. */
export function Dashboard({
  devices,
  areas,
  snapshot,
  selectedAreaId,
  onAreaSelect,
  onOpenMap,
  loading = false,
  onOpenMonitoring,
  monitoringAccess,
}: DashboardProps) {
  const { resolvedTheme } = useTheme();
  const [panel, setPanel] = useState<PanelType | null>(null);
  const [inventoryScope, setInventoryScope] = useState<DeviceInventoryScope>('all');
  const [orphanDevices, setOrphanDevices] = useState<Device[]>([]);
  const [orphanLoading, setOrphanLoading] = useState(false);
  const [orphanError, setOrphanError] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<Device | null>(null);
  const [deleteLoading, setDeleteLoading] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const deleteInFlightRef = useRef(false);

  // Current credential profile ID for the open ssh-credentials panel.
  // Fetched via fetchDeviceCredentialProfiles when the panel opens (Option A: live source of truth
  // after ssh_profile_id removal — avoids stale field dependency).
  const [sshPanelProfileId, setSSHPanelProfileId] = useState<string | undefined>(undefined);
  const sshProfileRequestSeqRef = useRef(0);

  // Filters
  const [statusFilter, setStatusFilter] = useState<string>('all');
  const [typeFilter, setTypeFilter] = useState<string>('all');
  const [areaFilter, setAreaFilter] = useState<string>('all');
  const [search, setSearch] = useState('');

  useEffect(() => {
    if (inventoryScope !== 'unassigned') {
      return;
    }

    let cancelled = false;
    setOrphanLoading(true);
    setOrphanError(null);
    void fetchOrphanDevices()
      .then((devicesData) => {
        if (!cancelled) {
          setOrphanDevices(devicesData);
        }
      })
      .catch((error) => {
        if (!cancelled) {
          const message =
            error instanceof Error ? error.message : 'Failed to load unassigned devices';
          setOrphanError(message);
          setOrphanDevices([]);
        }
      })
      .finally(() => {
        if (!cancelled) {
          setOrphanLoading(false);
        }
      });

    return () => {
      cancelled = true;
    };
  }, [inventoryScope]);

  useEffect(() => {
    if (selectedAreaId === undefined) {
      return;
    }
    setAreaFilter(selectedAreaId ?? 'all');
  }, [selectedAreaId]);

  const handleAreaFilterChange = (value: string) => {
    setAreaFilter(value);
    if (onAreaSelect && value !== 'unassigned') {
      onAreaSelect(value === 'all' ? null : value);
    }
  };

  const clearFilters = () => {
    setStatusFilter('all');
    setTypeFilter('all');
    handleAreaFilterChange('all');
    setSearch('');
  };

  const areaMap = useMemo(() => {
    const map = new Map<string, Area>();
    for (const a of areas) map.set(a.id, a);
    return map;
  }, [areas]);

  const activeDevices = inventoryScope === 'unassigned' ? orphanDevices : devices;
  const activeSnapshot = inventoryScope === 'unassigned' ? null : snapshot;
  const activeLoading = inventoryScope === 'unassigned' ? orphanLoading : loading;

  const staticRows = useMemo(
    () => buildStaticDeviceRows(activeDevices, areaMap),
    [activeDevices, areaMap],
  );

  const previousRowsRef = useRef<RuntimeDeviceRow[]>([]);
  const rows = useMemo(() => {
    const prevRows = previousRowsRef.current;
    const prevById = new Map<string, RuntimeDeviceRow>();
    for (const row of prevRows) {
      prevById.set(row.id, row);
    }
    const nextRows = applyRuntimeOverlayToDeviceRows(staticRows, activeSnapshot, prevById);
    if (
      nextRows.length === prevRows.length &&
      nextRows.every((row, index) => row === prevRows[index])
    ) {
      return prevRows;
    }
    return nextRows;
  }, [activeSnapshot, staticRows]);

  useEffect(() => {
    previousRowsRef.current = rows;
  }, [rows]);

  const panelDeviceId = panel && 'deviceId' in panel ? panel.deviceId : null;
  const activePanelDevice = useMemo(
    () => (panelDeviceId ? (activeDevices.find((d) => d.id === panelDeviceId) ?? null) : null),
    [activeDevices, panelDeviceId],
  );

  useEffect(() => {
    if (panelDeviceId && !activePanelDevice) {
      sshProfileRequestSeqRef.current += 1;
      setPanel(null);
    }
  }, [activePanelDevice, panelDeviceId]);

  const filteredRows = useMemo(() => {
    const normalizedSearch = search.trim().toLowerCase();
    return rows.filter((row) => {
      if (statusFilter !== 'all' && row.statusState.dotStatus !== statusFilter) return false;
      if (typeFilter !== 'all' && row.deviceType !== typeFilter) return false;
      if (inventoryScope === 'all' && areaFilter !== 'all') {
        if (areaFilter === 'unassigned') {
          if (row.areaIds.length) return false;
        } else if (!row.areaIds.includes(areaFilter)) {
          return false;
        }
      }
      if (normalizedSearch && !row.searchText.includes(normalizedSearch)) {
        return false;
      }
      return true;
    });
  }, [areaFilter, inventoryScope, rows, search, statusFilter, typeFilter]);

  const types = useMemo(
    () => [...new Set(activeDevices.map((d) => d.device_type))].sort(),
    [activeDevices],
  );

  const statusOptions: FilterOption[] = useMemo(
    () => [
      { value: 'all', label: 'All' },
      { value: 'up', label: 'Up' },
      { value: 'down', label: 'Down' },
      { value: 'probing', label: 'Probing' },
      { value: 'unknown', label: 'Unknown' },
      { value: 'polling_disabled', label: 'Polling off' },
      { value: 'unmonitored', label: 'Unmonitored' },
    ],
    [],
  );

  const typeOptions: FilterOption[] = useMemo(
    () => [{ value: 'all', label: 'All' }, ...types.map((t) => ({ value: t, label: t }))],
    [types],
  );

  const areaOptions: FilterOption[] = useMemo(
    () => [
      { value: 'all', label: 'All' },
      ...areas.map((a) => ({
        value: a.id,
        label: a.name,
        color: adaptAreaColor(a.color, resolvedTheme),
      })),
      { value: 'unassigned', label: 'Unassigned' },
    ],
    [areas, resolvedTheme],
  );

  async function handleConfirmPermanentDelete() {
    if (!deleteTarget || deleteLoading || deleteInFlightRef.current) {
      return;
    }

    deleteInFlightRef.current = true;
    setDeleteLoading(true);
    setDeleteError(null);
    try {
      const deletedID = deleteTarget.id;
      await deleteDevice(deletedID);
      setOrphanDevices((current) => current.filter((device) => device.id !== deletedID));
      setDeleteTarget(null);
    } catch (error) {
      const message = error instanceof Error ? error.message : 'Failed to delete device';
      setDeleteError(message);
    } finally {
      deleteInFlightRef.current = false;
      setDeleteLoading(false);
    }
  }

  const handleClosePanel = useCallback(() => {
    sshProfileRequestSeqRef.current += 1;
    setPanel(null);
  }, []);

  const handleSSHCredentials = useCallback((device: Device) => {
    // Fetch current credential profile assignment when opening the panel
    // (Option A: live source of truth after ssh_profile_id removal)
    setSSHPanelProfileId(undefined);
    setPanel({ kind: 'ssh-credentials', deviceId: device.id });
    const seq = ++sshProfileRequestSeqRef.current;
    void fetchDeviceCredentialProfiles(device.id)
      .then((profiles) => {
        // Guard against stale fetch: only apply if the request is still latest
        if (sshProfileRequestSeqRef.current === seq) {
          const nonWinbox = profiles.find((p) => !p.is_winbox);
          setSSHPanelProfileId((nonWinbox ?? profiles[0])?.profile_id);
        }
      })
      .catch(() => {
        /* non-fatal — panel starts with no selection */
      });
  }, []);

  const handleBackup = useCallback((device: Device) => {
    setPanel({ kind: 'backup', deviceId: device.id });
  }, []);

  const handleBackupHistory = useCallback((device: Device) => {
    setPanel({ kind: 'backup-history', deviceId: device.id });
  }, []);

  const handleViewConfig = useCallback((device: Device) => {
    setPanel({ kind: 'config-viewer', deviceId: device.id });
  }, []);

  const handleDeletePermanently = useCallback((device: Device) => {
    setDeleteError(null);
    setDeleteTarget(device);
  }, []);

  const panelTitle = panel
    ? panel.kind === 'ssh-credentials'
      ? 'SSH Credentials'
      : panel.kind === 'backup'
        ? 'Backup'
        : panel.kind === 'backup-history'
          ? 'Backup History'
          : panel.kind === 'bulk-backup'
            ? 'Backup All Devices'
            : panel.kind === 'vendor-settings'
              ? 'Vendor Settings'
              : 'Configuration'
    : '';

  return (
    <div className="flex h-full flex-col bg-bg">
      {/* Filter bar */}
      <div
        data-testid="devices-filter-bar"
        className="relative z-30 flex flex-wrap items-center gap-2.5 bg-surface px-4 py-2.5"
      >
        <div className="inline-flex rounded-md border border-outline bg-surface-container p-0.5 text-xs">
          <button
            type="button"
            aria-label="Show all devices"
            aria-pressed={inventoryScope === 'all'}
            onClick={() => setInventoryScope('all')}
            className={`rounded px-2.5 py-1 font-medium transition-colors ${
              inventoryScope === 'all'
                ? 'bg-primary text-on-primary'
                : 'text-on-bg-secondary hover:text-on-bg'
            }`}
          >
            All
          </button>
          <button
            type="button"
            aria-label="Show unassigned devices"
            aria-pressed={inventoryScope === 'unassigned'}
            onClick={() => setInventoryScope('unassigned')}
            className={`rounded px-2.5 py-1 font-medium transition-colors ${
              inventoryScope === 'unassigned'
                ? 'bg-primary text-on-primary'
                : 'text-on-bg-secondary hover:text-on-bg'
            }`}
          >
            Unassigned
          </button>
        </div>
        <FilterSelect
          value={statusFilter}
          onChange={setStatusFilter}
          options={statusOptions}
          label="Status"
        />
        <FilterSelect
          value={typeFilter}
          onChange={setTypeFilter}
          options={typeOptions}
          label="Type"
        />
        {inventoryScope === 'all' && (
          <FilterSelect
            value={areaFilter}
            onChange={handleAreaFilterChange}
            options={areaOptions}
            label="Area"
          />
        )}

        <div
          data-testid="devices-search-field"
          className="flex h-8 min-w-[min(26rem,100%)] flex-[2_1_24rem] items-center gap-2 rounded-md border border-outline bg-surface-container px-2.5 transition-colors hover:border-outline-strong focus-within:border-primary focus-within:ring-2 focus-within:ring-focus-ring"
        >
          <MaterialIcon name="search" size={15} className="pointer-events-none text-on-bg-muted" />
          <input
            type="text"
            placeholder="Search devices..."
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            className="h-full min-w-0 flex-1 bg-transparent text-xs text-on-bg placeholder:text-on-bg-muted outline-none"
          />
        </div>

        <Button
          variant="secondary"
          size="sm"
          leftIcon={<MaterialIcon name="map" size={15} />}
          onClick={onOpenMap}
        >
          Open map
        </Button>

        <Button
          variant="primary"
          size="sm"
          leftIcon={<MaterialIcon name="backup" size={15} />}
          onClick={() => setPanel({ kind: 'bulk-backup' })}
        >
          Backup All
        </Button>

        <Button variant="secondary" size="sm" onClick={() => setPanel({ kind: 'vendor-settings' })}>
          Vendor Settings
        </Button>

        <Badge mono>
          {filteredRows.length} / {activeDevices.length}
        </Badge>
        {orphanError && inventoryScope === 'unassigned' && (
          <InlineNotice tone="error" className="w-full">
            {orphanError}
          </InlineNotice>
        )}
      </div>

      {/* Table */}
      <div className="flex-1 overflow-auto border-t border-outline px-4 py-3">
        {activeDevices.length === 0 ? (
          activeLoading ? (
            /* D-16: Skeleton loading rows */
            <SkeletonTable />
          ) : inventoryScope === 'unassigned' ? (
            <EmptyUnassignedState />
          ) : (
            <EmptyMapState />
          )
        ) : filteredRows.length === 0 ? (
          <EmptyState
            icon="search"
            title="No devices match your filters"
            description="Adjust the active status, type, area, or search query to inspect inventory rows."
            action={
              <Button variant="secondary" size="sm" onClick={clearFilters}>
                Clear filters
              </Button>
            }
          />
        ) : (
          <div
            data-testid="dashboard-table"
            className="overflow-hidden rounded-xl border border-outline bg-surface"
          >
            <DeviceTable
              rows={filteredRows}
              areaMap={areaMap}
              resolvedTheme={resolvedTheme}
              onSSHCredentials={handleSSHCredentials}
              onBackup={handleBackup}
              onBackupHistory={handleBackupHistory}
              onViewConfig={handleViewConfig}
              onDeletePermanently={
                inventoryScope === 'unassigned' ? handleDeletePermanently : undefined
              }
              onOpenMonitoring={onOpenMonitoring}
              monitoringAccess={monitoringAccess}
            />
          </div>
        )}
      </div>

      {/* Side panel */}
      <SidePanel
        open={panel !== null && (!panelDeviceId || activePanelDevice !== null)}
        onClose={handleClosePanel}
        title={panelTitle}
      >
        {panel?.kind === 'ssh-credentials' && activePanelDevice && (
          <SSHCredentialForm
            key={activePanelDevice.id}
            deviceId={activePanelDevice.id}
            currentProfileId={sshPanelProfileId}
            onProfileChanged={(profileId) => {
              // Invalidate any in-flight profile fetch so late responses cannot overwrite the user's save.
              sshProfileRequestSeqRef.current += 1;
              setSSHPanelProfileId(profileId);
            }}
          />
        )}
        {panel?.kind === 'backup' && activePanelDevice && (
          <BackupPanel key={activePanelDevice.id} device={activePanelDevice} />
        )}
        {panel?.kind === 'backup-history' && activePanelDevice && (
          <BackupHistoryTable
            key={activePanelDevice.id}
            deviceId={activePanelDevice.id}
            onViewConfig={() => setPanel({ kind: 'config-viewer', deviceId: activePanelDevice.id })}
          />
        )}
        {panel?.kind === 'config-viewer' && activePanelDevice && (
          <ConfigViewer key={activePanelDevice.id} deviceId={activePanelDevice.id} />
        )}
        {panel?.kind === 'bulk-backup' && (
          <BulkBackupPanel devices={activeDevices} snapshot={activeSnapshot} />
        )}
        {panel?.kind === 'vendor-settings' && <VendorSettingsPanel />}
      </SidePanel>

      <DeleteOrphanDeviceDialog
        device={deleteTarget}
        deleting={deleteLoading}
        error={deleteError}
        onClose={() => {
          if (!deleteLoading) {
            setDeleteTarget(null);
            setDeleteError(null);
          }
        }}
        onDelete={() => {
          void handleConfirmPermanentDelete();
        }}
      />
    </div>
  );
}

function SkeletonTable() {
  return (
    <table className="w-full text-xs">
      <thead className="sticky top-0 z-10 bg-bg">
        <tr className="text-left text-on-bg-secondary">
          {[
            'Name',
            'IP Address',
            'Status',
            'Area',
            'Vendor',
            'Model',
            'OS Version',
            'Uptime',
            'Actions',
          ].map((h) => (
            <th key={h} className="px-3 py-2 text-[12px] font-semibold uppercase">
              {h}
            </th>
          ))}
        </tr>
      </thead>
      <tbody>
        {[0, 1, 2, 3, 4, 5, 6, 7].map((rowNumber) => (
          <tr key={rowNumber} className={rowNumber % 2 === 0 ? '' : 'bg-surface-high/30'}>
            <td className="px-3 py-2.5">
              <div className="h-4 w-28 bg-surface-high rounded animate-pulse motion-reduce:animate-none" />
            </td>
            <td className="px-3 py-2.5">
              <div className="h-4 w-24 bg-surface-high rounded animate-pulse motion-reduce:animate-none" />
            </td>
            <td className="px-3 py-2.5">
              <div className="h-4 w-14 bg-surface-high rounded animate-pulse motion-reduce:animate-none" />
            </td>
            <td className="px-3 py-2.5">
              <div className="h-4 w-20 bg-surface-high rounded animate-pulse motion-reduce:animate-none" />
            </td>
            <td className="px-3 py-2.5">
              <div className="h-4 w-20 bg-surface-high rounded animate-pulse motion-reduce:animate-none" />
            </td>
            <td className="px-3 py-2.5">
              <div className="h-4 w-8 bg-surface-high rounded animate-pulse motion-reduce:animate-none" />
            </td>
            <td className="px-3 py-2.5">
              <div className="h-4 w-14 bg-surface-high rounded animate-pulse motion-reduce:animate-none" />
            </td>
            <td className="px-3 py-2.5">
              <div className="h-4 w-20 bg-surface-high rounded animate-pulse motion-reduce:animate-none" />
            </td>
            <td className="px-3 py-2.5">
              <div className="h-4 w-24 bg-surface-high rounded animate-pulse motion-reduce:animate-none" />
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function EmptyMapState() {
  return (
    <div className="flex h-40 flex-col items-center justify-center gap-2">
      <p className="text-sm text-on-bg-secondary">No devices in this map</p>
      <p className="text-xs text-on-bg-muted">Add devices from the topology canvas.</p>
    </div>
  );
}

function EmptyUnassignedState() {
  return (
    <div className="flex h-40 flex-col items-center justify-center gap-2">
      <p className="text-sm text-on-bg-secondary">No unassigned devices</p>
      <p className="text-xs text-on-bg-muted">Every device is present in at least one saved map.</p>
    </div>
  );
}

function DeleteOrphanDeviceDialog({
  device,
  deleting,
  error,
  onClose,
  onDelete,
}: {
  device: Device | null;
  deleting: boolean;
  error: string | null;
  onClose: () => void;
  onDelete: () => void;
}) {
  const deviceLabel = device ? device.hostname || device.ip || device.id : '';

  return (
    <ModalDialog
      open={device !== null}
      onClose={onClose}
      titleId="delete-orphan-device-title"
      closeDisabled={deleting}
      overlayClassName="fixed inset-0 z-40 flex items-center justify-center bg-black/40 px-4"
    >
      <div className="flex items-start justify-between gap-3">
        <div>
          <h2 id="delete-orphan-device-title" className="text-base font-semibold text-on-bg">
            Delete device permanently
          </h2>
          <p className="mt-1 text-sm text-on-bg-secondary">{deviceLabel}</p>
        </div>
        <button
          type="button"
          aria-label="Close delete device dialog"
          onClick={onClose}
          disabled={deleting}
          className="rounded-full p-1.5 text-on-bg-secondary transition-colors hover:bg-surface-container hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-bg disabled:pointer-events-none disabled:opacity-50"
        >
          <MaterialIcon name="close" size={18} />
        </button>
      </div>

      <p className="mt-5 text-sm text-on-bg-secondary">
        This permanently deletes {deviceLabel} from the global inventory and cannot be undone. The
        device is not present in any saved map.
      </p>
      {error && (
        <p role="alert" className="mt-3 text-sm text-status-down">
          {error}
        </p>
      )}

      <div className="mt-5 flex justify-end gap-2">
        <button
          type="button"
          onClick={onClose}
          disabled={deleting}
          data-autofocus=""
          className="rounded-lg border border-outline px-3 py-2 text-sm font-medium text-on-bg-secondary transition-colors hover:bg-surface-container hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-bg disabled:pointer-events-none disabled:opacity-50"
        >
          Cancel
        </button>
        <button
          type="button"
          onClick={onDelete}
          disabled={deleting}
          className="rounded-lg bg-status-down px-3 py-2 text-sm font-semibold text-white transition-colors hover:bg-status-down/90 disabled:cursor-not-allowed disabled:opacity-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-bg"
        >
          {deleting ? 'Deleting...' : 'Delete permanently'}
        </button>
      </div>
    </ModalDialog>
  );
}
