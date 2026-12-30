/**
 * Renders bulk edit panel UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import {
  checkPrometheusHealth,
  deleteDevice,
  fetchAreas,
  removeDeviceFromCanvasMap,
  updateCanvasMapDeviceAreas,
  updateDevice,
} from '../api/client';
import { ServerError, ValidationError } from '../api/errors';
import type { Area, Device } from '../types/api';
import { createAsyncStaleGuard } from '../utils/asyncStaleGuard';
import { AreaMultiSelect } from './forms/AreaMultiSelect';
import {
  type BulkEditModel,
  buildBulkUpdatePayload,
  createBulkEditModel,
} from './forms/bulkEditModels';
import { DEFAULT_BULK_CONCURRENCY, mapWithConcurrency } from './forms/concurrency';
import { formatPrometheusOptionLabel } from './forms/deviceFormModels';
import { VendorSelect } from './forms/VendorSelect';

interface BulkEditPanelProps {
  devices: Device[];
  areas?: Area[];
  mapContext?: { mapId: string; mapName: string };
  onDevicesUpdated: (updated: Device[]) => void;
  onDevicesDeleted: () => void;
  onPartialDevicesDeleted?: (deletedIds: string[]) => void;
}

type BulkDeleteAction = 'remove-from-map' | 'delete-everywhere';

function formatBulkError(err: unknown, fallback: string): string {
  if (err instanceof ServerError) {
    return err.correlationId
      ? `Something went wrong (ref: ${err.correlationId})`
      : 'Something went wrong';
  }
  if (err instanceof ValidationError) {
    return err.message;
  }
  return err instanceof Error ? err.message : fallback;
}

function formatPerDeviceError(reason: unknown): string {
  if (reason instanceof ServerError) {
    return reason.correlationId ? `server error (ref: ${reason.correlationId})` : 'server error';
  }
  if (reason instanceof ValidationError) {
    return reason.message;
  }
  return reason instanceof Error ? reason.message : 'failed';
}

function buildDevicesEditSignature(devices: Device[]): string {
  return devices
    .map(
      (device) =>
        `${device.id}\u0001${device.vendor || ''}\u0001${device.metrics_source || 'snmp'}\u0001${[...(device.area_ids ?? [])].sort().join(',')}`,
    )
    .join('\u0000');
}

/** Renders the BulkEditPanel component within the UI component boundary. */
export function BulkEditPanel({
  devices,
  areas: providedAreas,
  mapContext,
  onDevicesUpdated,
  onDevicesDeleted,
  onPartialDevicesDeleted,
}: BulkEditPanelProps) {
  const [loadedAreas, setLoadedAreas] = useState<Area[]>([]);
  const [prometheusAvailable, setPrometheusAvailable] = useState<boolean | null>(null);

  const selectionKey = useMemo(() => devices.map((device) => device.id).join('|'), [devices]);
  const devicesEditSignature = useMemo(() => buildDevicesEditSignature(devices), [devices]);

  const mountedRef = useRef(true);
  const selectionKeyRef = useRef(selectionKey);
  const lastSyncedSelectionKeyRef = useRef(selectionKey);
  const lastSyncedSignatureRef = useRef(devicesEditSignature);
  const pendingPartialDeleteSelectionKeyRef = useRef<string | null>(null);
  const operationGenerationRef = useRef(0);
  const savedTimerRef = useRef<number | null>(null);
  const inFlightRef = useRef(false);

  const [baselineModel, setBaselineModel] = useState<BulkEditModel>(() =>
    createBulkEditModel(devices),
  );
  const [model, setModel] = useState<BulkEditModel>(() => createBulkEditModel(devices));

  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);

  const [confirmDelete, setConfirmDelete] = useState<BulkDeleteAction | null>(null);
  const [deleteLoading, setDeleteLoading] = useState(false);
  const [deleteProgress, setDeleteProgress] = useState(0);

  function clearSavedTimer() {
    if (savedTimerRef.current !== null) {
      window.clearTimeout(savedTimerRef.current);
      savedTimerRef.current = null;
    }
  }

  useLayoutEffect(() => {
    selectionKeyRef.current = selectionKey;
  }, [selectionKey]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      operationGenerationRef.current += 1;
      inFlightRef.current = false;
      clearSavedTimer();
    };
  }, []);

  // Load reference data (areas + Prometheus availability)
  useEffect(() => {
    if (providedAreas) {
      setLoadedAreas([]);
      return;
    }
    const staleGuard = createAsyncStaleGuard();
    const controller = new AbortController();
    fetchAreas(controller.signal)
      .then((nextAreas) => {
        staleGuard.run(() => setLoadedAreas(nextAreas));
      })
      .catch(() => {
        /* non-fatal */
      });
    return () => {
      staleGuard.cancel();
      controller.abort();
    };
  }, [providedAreas]);

  useEffect(() => {
    const staleGuard = createAsyncStaleGuard();
    const controller = new AbortController();
    checkPrometheusHealth(controller.signal)
      .then((result) => {
        staleGuard.run(() => setPrometheusAvailable(result.enabled !== false && result.available));
      })
      .catch(() => {
        staleGuard.run(() => setPrometheusAvailable(false));
      });
    return () => {
      staleGuard.cancel();
      controller.abort();
    };
  }, []);

  const areas = providedAreas ?? loadedAreas;
  const hasChanges = model.areaIds.dirty || model.metricsSource.dirty || model.vendor.dirty;
  const prometheusDisabled = prometheusAvailable !== true;

  useEffect(() => {
    if (lastSyncedSelectionKeyRef.current !== selectionKey) {
      const preservePartialDeleteError =
        pendingPartialDeleteSelectionKeyRef.current === selectionKey;
      pendingPartialDeleteSelectionKeyRef.current = null;
      lastSyncedSelectionKeyRef.current = selectionKey;
      lastSyncedSignatureRef.current = devicesEditSignature;
      operationGenerationRef.current += 1;
      inFlightRef.current = false;
      clearSavedTimer();
      const nextModel = createBulkEditModel(devices);
      setBaselineModel(nextModel);
      setModel(nextModel);
      setSaving(false);
      if (!preservePartialDeleteError) {
        setSaveError(null);
      }
      setSaved(false);
      setConfirmDelete(null);
      setDeleteLoading(false);
      setDeleteProgress(0);
      return;
    }

    if (!hasChanges && lastSyncedSignatureRef.current !== devicesEditSignature) {
      lastSyncedSignatureRef.current = devicesEditSignature;
      const nextModel = createBulkEditModel(devices);
      setBaselineModel(nextModel);
      setModel(nextModel);
    }
  }, [devices, devicesEditSignature, hasChanges, selectionKey]);

  function isCurrentSelection(targetSelectionKey: string, targetGeneration: number): boolean {
    return (
      mountedRef.current &&
      selectionKeyRef.current === targetSelectionKey &&
      operationGenerationRef.current === targetGeneration
    );
  }

  async function handleSave() {
    if (!hasChanges || inFlightRef.current || devices.length === 0) return;

    const targetDevices = devices;
    const targetSelectionKey = selectionKey;
    const targetGeneration = operationGenerationRef.current + 1;
    operationGenerationRef.current = targetGeneration;
    const saveModel = model;

    inFlightRef.current = true;
    clearSavedTimer();
    setSaving(true);
    setSaveError(null);
    setSaved(false);

    try {
      const mapScopedAreaEdit = Boolean(mapContext && saveModel.areaIds.dirty);
      const globalModel = mapScopedAreaEdit
        ? { ...saveModel, areaIds: { ...saveModel.areaIds, dirty: false } }
        : saveModel;
      const hasGlobalChanges =
        globalModel.areaIds.dirty || globalModel.metricsSource.dirty || globalModel.vendor.dirty;

      const succeededGlobalDevices: Device[] = [];
      const errors: string[] = [];

      if (hasGlobalChanges) {
        const results = await mapWithConcurrency(
          targetDevices,
          DEFAULT_BULK_CONCURRENCY,
          (device) => updateDevice(device.id, buildBulkUpdatePayload(device, globalModel)),
        );
        if (!isCurrentSelection(targetSelectionKey, targetGeneration)) return;

        for (let i = 0; i < results.length; i += 1) {
          const result = results[i];
          if (result.status === 'fulfilled') {
            succeededGlobalDevices.push(result.value);
          } else {
            const device = targetDevices[i];
            errors.push(`${device.hostname || device.ip}: ${formatPerDeviceError(result.reason)}`);
          }
        }
      }

      let updatedDevices: Device[] = [...succeededGlobalDevices];
      let mapAreasError: string | null = null;

      if (mapScopedAreaEdit && mapContext) {
        const areaTargetDevices = hasGlobalChanges ? succeededGlobalDevices : targetDevices;
        if (areaTargetDevices.length > 0) {
          try {
            await updateCanvasMapDeviceAreas(mapContext.mapId, {
              device_ids: areaTargetDevices.map((device) => device.id),
              area_ids: saveModel.areaIds.value,
            });
            if (!isCurrentSelection(targetSelectionKey, targetGeneration)) return;
            updatedDevices = areaTargetDevices.map((device) => ({
              ...device,
              area_ids: [...saveModel.areaIds.value],
            }));
          } catch (mapErr) {
            if (!isCurrentSelection(targetSelectionKey, targetGeneration)) return;
            mapAreasError = formatBulkError(mapErr, 'Failed to update map areas');
          }
        }
      }

      const errorParts: string[] = [];
      if (errors.length > 0) {
        errorParts.push(
          `${errors.length} of ${targetDevices.length} updates failed:\n${errors.join('\n')}`,
        );
      }
      if (mapAreasError) {
        errorParts.push(
          hasGlobalChanges && succeededGlobalDevices.length > 0
            ? `Device settings updated, but map area update failed: ${mapAreasError}`
            : mapAreasError,
        );
      }

      if (errorParts.length > 0) {
        setSaveError(errorParts.join('\n'));
      }

      if (updatedDevices.length > 0) {
        onDevicesUpdated(updatedDevices);
      }

      if (errorParts.length === 0 && updatedDevices.length > 0) {
        const nextModel = createBulkEditModel(updatedDevices);
        lastSyncedSignatureRef.current = buildDevicesEditSignature(updatedDevices);
        setBaselineModel(nextModel);
        setModel(nextModel);
        setSaved(true);
        clearSavedTimer();
        savedTimerRef.current = window.setTimeout(() => {
          savedTimerRef.current = null;
          if (mountedRef.current) {
            setSaved(false);
          }
        }, 2000);
      } else if (errors.length === 0 && mapAreasError !== null && hasGlobalChanges) {
        // Global fields succeeded for every selected device; clear their dirty flags while keeping map areas dirty for retry.
        const updatedBaseline = createBulkEditModel(succeededGlobalDevices);
        setBaselineModel(updatedBaseline);
        setModel((current) => ({
          ...current,
          vendor: updatedBaseline.vendor,
          metricsSource: updatedBaseline.metricsSource,
        }));
      }
    } catch (err) {
      if (!isCurrentSelection(targetSelectionKey, targetGeneration)) return;
      setSaveError(formatBulkError(err, 'Bulk update failed'));
    } finally {
      if (isCurrentSelection(targetSelectionKey, targetGeneration)) {
        inFlightRef.current = false;
        setSaving(false);
      }
    }
  }

  async function handleBulkDelete(action: BulkDeleteAction) {
    if (inFlightRef.current || devices.length === 0) return;

    const targetDevices = devices;
    const targetSelectionKey = selectionKey;
    const targetGeneration = operationGenerationRef.current + 1;
    operationGenerationRef.current = targetGeneration;

    inFlightRef.current = true;
    setDeleteLoading(true);
    setDeleteProgress(0);
    setSaveError(null);

    let completed = 0;
    const results = await mapWithConcurrency(targetDevices, DEFAULT_BULK_CONCURRENCY, (device) => {
      const request =
        action === 'remove-from-map' && mapContext
          ? removeDeviceFromCanvasMap(mapContext.mapId, device.id)
          : deleteDevice(device.id);
      return request.then(() => {
        completed += 1;
        if (isCurrentSelection(targetSelectionKey, targetGeneration)) {
          setDeleteProgress(completed);
        }
        return device.id;
      });
    });

    if (!isCurrentSelection(targetSelectionKey, targetGeneration)) return;

    inFlightRef.current = false;
    const succeededIds: string[] = [];
    let failureCount = 0;
    for (const result of results) {
      if (result.status === 'fulfilled') {
        succeededIds.push(result.value);
      } else {
        failureCount += 1;
      }
    }

    if (failureCount > 0) {
      setSaveError(
        `${failureCount} of ${targetDevices.length} ${
          action === 'remove-from-map' ? 'map removals' : 'deletes'
        } failed`,
      );
      setDeleteLoading(false);
      setConfirmDelete(null);
      if (succeededIds.length > 0) {
        const succeededSet = new Set(succeededIds);
        pendingPartialDeleteSelectionKeyRef.current = targetDevices
          .filter((device) => !succeededSet.has(device.id))
          .map((device) => device.id)
          .join('|');
        onPartialDevicesDeleted?.(succeededIds);
      }
      return;
    }

    setDeleteLoading(false);
    setConfirmDelete(null);
    onDevicesDeleted();
  }

  return (
    <div className="space-y-6 p-4 transition-colors duration-200">
      {/* Selection summary */}
      <div className="flex items-center gap-3 rounded-lg bg-primary/10 border border-primary/20 px-4 py-3">
        <span className="flex h-8 min-w-[32px] items-center justify-center rounded-full bg-primary/20 px-2 text-sm font-bold text-primary">
          {devices.length}
        </span>
        <div>
          <p className="text-sm font-medium text-on-bg">devices selected</p>
          <p className="text-xs text-on-bg-secondary mt-0.5">
            Changes apply to all selected devices
          </p>
        </div>
      </div>

      {/* Area assignment */}
      <AreaMultiSelect
        areas={areas}
        selectedAreaIds={model.areaIds.value}
        mixed={model.areaIds.mixed && !model.areaIds.dirty}
        hideSelectWhenAllAssigned
        containerClassName="space-y-2"
        selectClassName="w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none"
        onChange={(nextAreaIds) => {
          setModel((current) => ({
            ...current,
            areaIds: {
              value: nextAreaIds,
              mixed: false,
              dirty: true,
            },
          }));
        }}
      />

      {/* Vendor */}
      <VendorSelect
        value={model.vendor.value}
        mixed={model.vendor.mixed && !model.vendor.dirty}
        emptyOptionLabel="-- Select vendor --"
        showHelpText={false}
        containerClassName="space-y-2"
        selectClassName="w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none"
        onChange={(vendorValue) => {
          setModel((current) => ({
            ...current,
            vendor: {
              value: vendorValue,
              mixed: false,
              dirty: true,
            },
          }));
        }}
      />

      {/* Metrics Source */}
      <div className="space-y-2">
        <div className="flex items-center justify-between">
          <p className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
            Metrics Source
          </p>
          {model.metricsSource.mixed && !model.metricsSource.dirty && (
            <span className="text-xs text-on-bg-muted italic">Mixed</span>
          )}
        </div>
        {prometheusAvailable === false && (
          <p className="rounded-lg border border-warning/30 bg-warning/10 px-3 py-2 text-xs text-warning">
            Prometheus is not configured or unreachable. Only SNMP Direct is available.
          </p>
        )}
        <select
          value={model.metricsSource.value}
          onChange={(e) => {
            const val = e.target.value;
            if (val === '') {
              setModel((current) => ({
                ...current,
                metricsSource: baselineModel.metricsSource,
              }));
              return;
            }
            if (
              (val === 'prometheus' || val === 'prometheus_snmp_fallback') &&
              prometheusAvailable !== true
            ) {
              return;
            }

            setModel((current) => ({
              ...current,
              metricsSource: {
                value: val as BulkEditModel['metricsSource']['value'],
                mixed: false,
                dirty: true,
              },
            }));
          }}
          className="w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none"
        >
          <option value="">-- Keep current --</option>
          <option value="snmp">SNMP Direct</option>
          <option value="prometheus" disabled={prometheusDisabled}>
            {formatPrometheusOptionLabel('Prometheus', prometheusAvailable)}
          </option>
          <option value="prometheus_snmp_fallback" disabled={prometheusDisabled}>
            {formatPrometheusOptionLabel('Prometheus + SNMP Fallback', prometheusAvailable)}
          </option>
        </select>
      </div>

      {/* Save */}
      {saveError && (
        <p
          role="alert"
          className="rounded-lg border border-status-down/30 bg-status-down/10 px-3 py-2 text-xs text-status-down whitespace-pre-line"
        >
          {saveError}
        </p>
      )}

      <button
        type="button"
        disabled={saving || deleteLoading || !hasChanges}
        onClick={() => {
          void handleSave();
        }}
        className="w-full rounded-lg bg-surface-high px-4 py-2 text-sm font-medium text-on-bg transition-colors hover:bg-elevated disabled:cursor-not-allowed disabled:opacity-50"
      >
        {saving ? 'Applying...' : saved ? 'Saved' : `Apply to ${devices.length} Devices`}
      </button>

      {/* Bulk Delete */}
      <div className="mt-6 space-y-3">
        {mapContext && confirmDelete === null && (
          <div className="space-y-2 rounded-lg border border-outline-subtle bg-surface-container px-3 py-3">
            <p className="text-xs text-on-bg-secondary">
              Removes selected devices only from {mapContext.mapName}. Inventory and other maps are
              kept.
            </p>
            <button
              type="button"
              disabled={saving || deleteLoading}
              onClick={() => setConfirmDelete('remove-from-map')}
              className="w-full rounded-lg bg-surface-high px-4 py-2 text-sm font-medium text-on-bg transition-colors hover:bg-elevated disabled:cursor-not-allowed disabled:opacity-50"
            >
              Remove {devices.length} devices from this map
            </button>
          </div>
        )}

        {confirmDelete === 'remove-from-map' && mapContext && (
          <div className="space-y-2 rounded-lg border border-outline-subtle bg-surface-container p-3">
            <p className="text-sm text-on-bg">
              Remove {devices.length} devices from {mapContext.mapName}?
            </p>
            {deleteLoading && (
              <div className="h-1.5 w-full rounded-full bg-primary/20">
                <div
                  className="h-1.5 rounded-full bg-primary transition-[width] duration-300"
                  style={{
                    width: `${devices.length > 0 ? (deleteProgress / devices.length) * 100 : 0}%`,
                  }}
                />
              </div>
            )}
            <div className="flex gap-2">
              <button
                type="button"
                onClick={() => setConfirmDelete(null)}
                disabled={deleteLoading}
                className="flex-1 rounded-lg bg-surface-high px-3 py-1.5 text-xs text-on-bg hover:bg-elevated disabled:opacity-50"
              >
                Cancel
              </button>
              <button
                type="button"
                disabled={deleteLoading}
                onClick={() => {
                  void handleBulkDelete('remove-from-map');
                }}
                className="flex-1 rounded-lg bg-primary px-3 py-1.5 text-xs font-medium text-on-primary hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-50"
              >
                {deleteLoading
                  ? `Removing ${deleteProgress}/${devices.length}...`
                  : 'Confirm remove from map'}
              </button>
            </div>
          </div>
        )}

        {confirmDelete === null && (
          <button
            type="button"
            disabled={saving || deleteLoading}
            onClick={() => setConfirmDelete('delete-everywhere')}
            className="w-full rounded-lg border border-status-down/30 bg-status-down/10 px-4 py-2 text-sm font-medium text-status-down transition-colors hover:bg-status-down/20 disabled:cursor-not-allowed disabled:opacity-50"
          >
            Delete {devices.length} devices everywhere
          </button>
        )}

        {confirmDelete === 'delete-everywhere' && (
          <div className="space-y-2 rounded-lg border border-status-down/30 bg-status-down/10 p-3">
            <p className="text-sm text-status-down">
              Delete {devices.length} devices everywhere? This cannot be undone.
            </p>
            {deleteLoading && (
              <div className="h-1.5 w-full rounded-full bg-status-down/20">
                <div
                  className="h-1.5 rounded-full bg-status-down transition-[width] duration-300"
                  style={{
                    width: `${devices.length > 0 ? (deleteProgress / devices.length) * 100 : 0}%`,
                  }}
                />
              </div>
            )}
            <div className="flex gap-2">
              <button
                type="button"
                onClick={() => setConfirmDelete(null)}
                disabled={deleteLoading}
                className="flex-1 rounded-lg bg-surface-high px-3 py-1.5 text-xs text-on-bg hover:bg-elevated disabled:opacity-50"
              >
                Cancel
              </button>
              <button
                type="button"
                disabled={deleteLoading}
                onClick={() => {
                  void handleBulkDelete('delete-everywhere');
                }}
                className="flex-1 rounded-lg bg-status-down px-3 py-1.5 text-xs font-medium text-white hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-50"
              >
                {deleteLoading
                  ? `Deleting ${deleteProgress}/${devices.length}...`
                  : 'Confirm delete everywhere'}
              </button>
            </div>
          </div>
        )}
      </div>

      {/* Selected devices list */}
      <div className="space-y-2">
        <p className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
          Selected Devices
        </p>
        <div className="space-y-1 max-h-48 overflow-y-auto">
          {devices.map((d) => (
            <div
              key={d.id}
              className="flex items-center gap-2 rounded-lg bg-surface-high px-3 py-1.5 text-xs"
            >
              <span
                className={`h-1.5 w-1.5 rounded-full flex-none ${d.status === 'up' ? 'bg-status-up' : d.status === 'down' ? 'bg-status-down' : 'bg-on-bg-muted'}`}
              />
              <span className="text-on-bg truncate">
                {d.tags?.display_name || d.sys_name || d.hostname || d.ip}
              </span>
              <span className="text-on-bg-muted ml-auto flex-none">{d.ip}</span>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
